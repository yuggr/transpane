package main

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type selfTester struct {
	repo     string
	exe      string
	tmp      string
	tmpRoot  *os.Root
	stdout   io.Writer
	checks   int
	failures []string
	prepErr  error
}

func cmdSelftest(stdout, stderr io.Writer) int {
	repo, err := repoRoot()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "selftest: %v\n", err)
		return 2
	}
	exe, err := os.Executable()
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "selftest: executable: %v\n", err)
		return 2
	}
	tmp, err := os.MkdirTemp("", "transpane-quality-*")
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "selftest: mktemp: %v\n", err)
		return 2
	}
	defer func() { _ = os.RemoveAll(tmp) }()

	tmpRoot, err := os.OpenRoot(tmp)
	if err != nil {
		_, _ = fmt.Fprintf(stderr, "selftest: open tmp root: %v\n", err)
		return 2
	}
	defer func() { _ = tmpRoot.Close() }()

	st := &selfTester{repo: repo, exe: exe, tmp: tmp, tmpRoot: tmpRoot, stdout: stdout}
	if err := st.setupSandbox(); err != nil {
		_, _ = fmt.Fprintf(stderr, "selftest: setup: %v\n", err)
		return 2
	}
	st.runAll()
	return st.finish()
}

func (s *selfTester) setupSandbox() error {
	repoR, err := os.OpenRoot(s.repo)
	if err != nil {
		return err
	}
	defer func() { _ = repoR.Close() }()

	for _, name := range []string{".golangci.yml", ".golangci-advisory.yml", "mise.toml"} {
		raw, err := repoR.ReadFile(name)
		if err != nil {
			return err
		}
		if err := s.write(name, string(raw)); err != nil {
			return err
		}
	}
	if err := s.write("go.mod", "module github.com/yuggr/transpane\n\ngo 1.27.4\n"); err != nil {
		return err
	}
	if err := s.write("cmd/main.go", "package main\n\nfunc main() {}\n"); err != nil {
		return err
	}
	return s.write("fixture/clean.go", "package fixture\n\nfunc Clean(n int) int { return n + 1 }\n")
}

func (s *selfTester) runAll() {
	code, out := s.lintRequired(s.tmp)
	s.check("clean project passes the required gate", code == 0, out)

	s.verifyRealBaselines()
	s.verifyCognitiveCases()
	s.verifyRenameAndBaselineCases()
	s.verifyDepguardCases()
	s.verifyAdvisoryAndFileLength()
	s.verifyOmenFailureCases()
	s.verifyRealRepository()
}

func (s *selfTester) finish() int {
	if s.prepErr != nil && len(s.failures) == 0 {
		s.recordFail("fixture sandbox cleanup", fmt.Sprintf("fixture precondition failed: %v", s.prepErr))
	}
	_, _ = fmt.Fprintf(s.stdout, "\n%d/%d checks passed\n", s.checks-len(s.failures), s.checks)
	if len(s.failures) > 0 {
		_, _ = fmt.Fprintf(s.stdout, "failed: %s\n", strings.Join(s.failures, ", "))
		return 1
	}
	return 0
}

func (s *selfTester) check(name string, cond bool, detail string) {
	if s.prepErr != nil {
		s.recordFail(name, fmt.Sprintf("fixture precondition failed: %v", s.prepErr))
		return
	}
	if cond {
		s.checks++
		_, _ = fmt.Fprintf(s.stdout, "PASS %s\n", name)
		return
	}
	s.recordFail(name, detail)
}

func (s *selfTester) recordFail(name, detail string) {
	s.checks++
	s.failures = append(s.failures, name)
	_, _ = fmt.Fprintf(s.stdout, "FAIL %s\n", name)
	trimmed := strings.TrimSpace(detail)
	if len(trimmed) > 1500 {
		trimmed = trimmed[:1500]
	}
	if trimmed != "" {
		_, _ = fmt.Fprintf(s.stdout, "     %s\n", trimmed)
	}
}

func (s *selfTester) failPrecondition(op, target string, err error) {
	if err != nil && s.prepErr == nil {
		s.prepErr = fmt.Errorf("%s %s: %w", op, target, err)
	}
}

func (s *selfTester) write(rel, body string) error {
	if parent := filepath.Dir(rel); parent != "." {
		if err := s.tmpRoot.MkdirAll(parent, 0o750); err != nil {
			return err
		}
	}
	f, err := s.tmpRoot.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	_, wErr := io.WriteString(f, body)
	cErr := f.Close()
	if wErr != nil {
		return wErr
	}
	return cErr
}

func (s *selfTester) mustWrite(rel, body string) {
	if s.prepErr != nil {
		return
	}
	s.failPrecondition("write", rel, s.write(rel, body))
}

func (s *selfTester) mustRename(oldRel, newRel string) {
	if s.prepErr != nil {
		return
	}
	s.failPrecondition("rename", oldRel+" -> "+newRel, s.tmpRoot.Rename(oldRel, newRel))
}

func (s *selfTester) mustRemove(rel string) {
	if s.prepErr != nil {
		return
	}
	s.failPrecondition("remove", rel, s.tmpRoot.Remove(rel))
}

func (s *selfTester) mustRemoveAll(rel string) {
	if s.prepErr != nil {
		return
	}
	s.failPrecondition("removeAll", rel, s.tmpRoot.RemoveAll(rel))
}

func (s *selfTester) runCmd(dir string, extraEnv map[string]string, name string, args ...string) (int, string) {
	if s.prepErr != nil {
		return -1, s.prepErr.Error()
	}
	env := filteredEnv(extraEnv)
	res, err := defaultRunCmd(dir, env, name, args...)
	if err != nil {
		return -1, err.Error()
	}
	return res.exitCode, strings.TrimSpace(res.stdout + res.stderr)
}

func filteredEnv(extra map[string]string) []string {
	base := os.Environ()
	out := make([]string, 0, len(base)+len(extra))
	for _, entry := range base {
		k, _, _ := strings.Cut(entry, "=")
		if k == "GITHUB_STEP_SUMMARY" {
			continue
		}
		if _, replaced := extra[k]; replaced {
			continue
		}
		out = append(out, entry)
	}
	for k, v := range extra {
		out = append(out, k+"="+v)
	}
	return out
}

func (s *selfTester) lintRequired(root string) (int, string) {
	return s.runCmd(root, nil, "golangci-lint", "run", "-c", filepath.Join(root, ".golangci.yml"), "./...")
}

func (s *selfTester) lintWithConfig(configPath string) (int, string) {
	return s.runCmd(s.tmp, nil, "golangci-lint", "run", "-c", configPath, "./...")
}

// goFunc builds a synthetic Go function with cognitive complexity
// depth*(depth+1)/2 + tail.
func goFunc(name string, depth, tail, extra int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "func %s(a int) int {\n\ttotal := 0\n", name)
	indent := "\t"
	for level := range depth {
		fmt.Fprintf(&b, "%sif a > %d {\n", indent, level)
		indent += "\t"
		fmt.Fprintf(&b, "%stotal++\n", indent)
	}
	for range depth {
		indent = indent[:len(indent)-1]
		fmt.Fprintf(&b, "%s}\n", indent)
	}
	for idx := range tail {
		fmt.Fprintf(&b, "\tif a < %d {\n\t\ttotal++\n\t}\n", 100+idx)
	}
	for idx := range extra {
		fmt.Fprintf(&b, "\ttotal += %d\n", idx)
	}
	b.WriteString("\treturn total\n}\n")
	return b.String()
}

func baselineSource(name, receiver string, score int, pkg string) string {
	body := goFunc(name, 5, score-15, 0)
	call := name
	if receiver != "" {
		body = fmt.Sprintf("type %s struct{}\n\n", receiver) + strings.Replace(
			body,
			fmt.Sprintf("func %s(", name),
			fmt.Sprintf("func (r *%s) %s(", receiver, name),
			1,
		)
		call = fmt.Sprintf("new(%s).%s", receiver, name)
	}
	return fmt.Sprintf("package %s\n\n%s\nfunc UseBaseline(a int) int { return %s(a) }\n", pkg, body, call)
}
