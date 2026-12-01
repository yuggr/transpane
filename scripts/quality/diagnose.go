package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

func cmdDiagnose(args []string, stdout, stderr io.Writer, run cmdRunner) int {
	fs := flag.NewFlagSet("diagnose", flag.ContinueOnError)
	fs.SetOutput(stderr)
	repoFlag := fs.String("repo", "", "repository root")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	repo := *repoFlag
	if repo == "" {
		var err error
		repo, err = repoRoot()
		if err != nil {
			_, _ = fmt.Fprintf(stderr, "diagnostics: %v\n", err)
			return 2
		}
	}
	return runDiagnose(repo, os.Getenv("BASE_REF"), os.Getenv("HEAD_REF"), stdout, stderr, run)
}

func isAllZeros(s string) bool {
	if s == "" {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] != '0' {
			return false
		}
	}
	return true
}

func resolveBaseRef(repo, baseRef string, run cmdRunner) string {
	if baseRef != "" && !isAllZeros(baseRef) {
		return baseRef
	}
	res, err := run(repo, nil, "git", "rev-parse", "--verify", "--quiet", "origin/main")
	if err == nil && res.exitCode == 0 {
		return "origin/main"
	}
	return "main"
}

func runDiagnose(repo, baseRef, headRef string, stdout, stderr io.Writer, run cmdRunner) int {
	if headRef == "" {
		headRef = "HEAD"
	}
	baseRef = resolveBaseRef(repo, baseRef, run)

	baseSHA, headSHA, err := resolveCompareSHAs(repo, baseRef, headRef, run)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "diagnostics: %v\n", err)
		return 2
	}
	warnIfDirty(repo, headRef, stderr, run)

	tmp, err := os.MkdirTemp("", "transpane-diagnose-*")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "diagnostics: mktemp: %v\n", err)
		return 2
	}
	riskDir := filepath.Join(tmp, "risk")
	defer func() {
		_, _ = run(repo, nil, "git", "worktree", "remove", "--force", riskDir)
		_ = os.RemoveAll(tmp)
	}()

	baseDir := filepath.Join(tmp, "base")
	headDir := filepath.Join(tmp, "head")
	if err := prepareDiagnoseTrees(repo, baseSHA, headSHA, baseDir, headDir, riskDir, run); err != nil {
		_, _ = fmt.Fprintf(stderr, "diagnostics: %v\n", err)
		return 2
	}

	opts := omenReportOptions{
		base:    baseDir,
		head:    headDir,
		repo:    riskDir,
		baseSHA: baseSHA,
		headSHA: headSHA,
	}
	return runOmenReport(opts, stdout, run)
}

func resolveCompareSHAs(repo, baseRef, headRef string, run cmdRunner) (baseSHA, headSHA string, err error) {
	mb, err := run(repo, nil, "git", "merge-base", baseRef, headRef)
	if err != nil || mb.exitCode != 0 {
		return "", "", fmt.Errorf("cannot find a merge base for %s and %s", baseRef, headRef)
	}
	hr, err := run(repo, nil, "git", "rev-parse", headRef)
	if err != nil || hr.exitCode != 0 {
		return "", "", fmt.Errorf("cannot resolve head ref %s", headRef)
	}
	return strings.TrimSpace(mb.stdout), strings.TrimSpace(hr.stdout), nil
}

func warnIfDirty(repo, headRef string, stderr io.Writer, run cmdRunner) {
	d1, e1 := run(repo, nil, "git", "diff", "--quiet")
	d2, e2 := run(repo, nil, "git", "diff", "--cached", "--quiet")
	if e1 != nil || d1.exitCode != 0 || e2 != nil || d2.exitCode != 0 {
		_, _ = fmt.Fprintf(stderr, "diagnostics: warning: working tree is dirty; complexity uses committed %s\n", headRef)
	}
}

func prepareDiagnoseTrees(repo, baseSHA, headSHA, baseDir, headDir, riskDir string, run cmdRunner) error {
	if err := exportGitTree(repo, baseSHA, baseDir); err != nil {
		return fmt.Errorf("export base %s: %w", baseSHA, err)
	}
	if err := exportGitTree(repo, headSHA, headDir); err != nil {
		return fmt.Errorf("export head %s: %w", headSHA, err)
	}
	// Omen diff always compares against the checkout HEAD. Use exactly the same
	// committed head as the archived metrics, including on PR merge checkouts.
	wt, err := run(repo, nil, "git", "worktree", "add", "--quiet", "--detach", riskDir, headSHA)
	if err != nil {
		return fmt.Errorf("git worktree add %s: %w", headSHA, err)
	}
	if wt.exitCode != 0 {
		return fmt.Errorf("git worktree add %s failed (exit %d): %s", headSHA, wt.exitCode, strings.TrimSpace(wt.stderr))
	}
	return nil
}

func exportGitTree(repo, sha, dest string) error {
	if err := os.MkdirAll(dest, 0o750); err != nil {
		return err
	}
	cmd := exec.Command("git", "archive", sha) //nolint:gosec // sha resolved by git merge-base / rev-parse
	cmd.Dir = repo
	var errBuf bytes.Buffer
	cmd.Stderr = &errBuf
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	extractErr := extractTar(pipe, dest)
	if extractErr != nil {
		_ = cmd.Process.Kill()
	}
	waitErr := cmd.Wait()
	if extractErr != nil {
		return extractErr
	}
	if waitErr != nil {
		detail := strings.TrimSpace(errBuf.String())
		if detail != "" {
			return fmt.Errorf("git archive %s: %w (%s)", sha, waitErr, detail)
		}
		return fmt.Errorf("git archive %s: %w", sha, waitErr)
	}
	return nil
}

func extractTar(r io.Reader, dest string) error {
	root, err := os.OpenRoot(dest)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()

	tr := tar.NewReader(r)
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		if err := extractTarEntry(root, tr, hdr); err != nil {
			return err
		}
	}
}

func extractTarEntry(root *os.Root, tr *tar.Reader, hdr *tar.Header) error {
	rel := filepath.Clean(hdr.Name)
	if rel == "." || rel == "" {
		return nil
	}
	if !filepath.IsLocal(rel) {
		return fmt.Errorf("tar entry path %q escapes destination", hdr.Name)
	}
	switch hdr.Typeflag {
	case tar.TypeDir:
		return root.MkdirAll(rel, 0o750)
	case tar.TypeReg:
		return writeTarFile(root, tr, rel)
	default:
		// Ignore pax global headers and symlinks when exporting for static analysis.
		return nil
	}
}

func writeTarFile(root *os.Root, tr *tar.Reader, rel string) error {
	if parent := filepath.Dir(rel); parent != "." {
		if err := root.MkdirAll(parent, 0o750); err != nil {
			return err
		}
	}
	f, err := root.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(f, tr)
	closeErr := f.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
