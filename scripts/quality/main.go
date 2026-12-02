// Command quality runs Transpane's maintainability advisory checks, Omen
// base/head diagnostics, and synthetic quality-gate self-tests without Python
// or shell scripts.
package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type cmdResult struct {
	stdout   string
	stderr   string
	exitCode int
}

type cmdRunner func(dir string, env []string, name string, args ...string) (cmdResult, error)

func defaultRunCmd(dir string, env []string, name string, args ...string) (cmdResult, error) {
	cmd := exec.Command(name, args...) //nolint:gosec // single centralized runner for pinned local dev/CI tools
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err := cmd.Run()
	res := cmdResult{
		stdout: outBuf.String(),
		stderr: errBuf.String(),
	}
	if err == nil {
		return res, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		res.exitCode = exitErr.ExitCode()
		return res, nil
	}
	return res, err
}

func main() {
	if filepath.Base(os.Args[0]) == "omen" {
		if mode := os.Getenv("TRANSPANE_FAKE_OMEN"); mode != "" {
			os.Exit(runFakeOmen(mode, os.Args[1:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(runCLI(os.Args[1:], os.Stdout, os.Stderr))
}

func runCLI(args []string, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		_, _ = fmt.Fprintln(stderr, "usage: quality <advisory-lint|file-lines|omen-report|diagnose|selftest> [args...]")
		return 2
	}
	switch args[0] {
	case "advisory-lint":
		return cmdAdvisoryLint(args[1:], stdout, stderr, defaultRunCmd)
	case "file-lines":
		return cmdFileLines(args[1:], stdout, stderr)
	case "omen-report":
		return cmdOmenReport(args[1:], stdout, stderr, defaultRunCmd)
	case "diagnose":
		return cmdDiagnose(args[1:], stdout, stderr, defaultRunCmd)
	case "selftest":
		return cmdSelftest(stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "quality: unknown subcommand %q\n", args[0])
		return 2
	}
}

func repoRoot() (string, error) {
	if _, file, _, ok := runtime.Caller(0); ok {
		root := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			return root, nil
		}
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	cur := wd
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return cur, nil
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", fmt.Errorf("cannot locate repository root from %s", wd)
		}
		cur = parent
	}
}

func appendStepSummary(content string) error {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return nil
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // GitHub Actions step summary path
	if err != nil {
		return err
	}
	_, writeErr := io.WriteString(f, content)
	closeErr := f.Close()
	if writeErr != nil {
		return writeErr
	}
	return closeErr
}

// runFakeOmen emulates the omen CLI during selftest and unit tests without
// needing python3 or /bin/sh helper scripts.
func runFakeOmen(mode string, args []string, stdout, stderr io.Writer) int {
	sub := ""
	if len(args) > 0 {
		sub = args[0]
	}
	switch mode {
	case "wrong-version":
		if sub == "--version" {
			_, _ = fmt.Fprintln(stdout, "omen 0.0.0")
			return 0
		}
		return 1
	case "fail-commands":
		if sub == "--version" {
			_, _ = fmt.Fprintln(stdout, "omen "+omenVersionPin)
			return 0
		}
		return 1
	case "partial-diff-fail":
		return fakeOmenPartial(sub, stdout)
	case "test-diagnose":
		return fakeOmenDiagnose(sub, stdout, stderr)
	default:
		_, _ = fmt.Fprintf(stderr, "unknown fake omen mode: %s\n", mode)
		return 1
	}
}

func fakeOmenPartial(sub string, stdout io.Writer) int {
	switch sub {
	case "--version":
		_, _ = fmt.Fprintln(stdout, "omen "+omenVersionPin)
		return 0
	case "complexity":
		_, _ = fmt.Fprintln(stdout, `{"files":[{"language":"Go","file":"internal/cli/cli.go","functions":[{"name":"Use","metrics":{"cognitive":1}}]}]}`)
		return 0
	case "clones":
		_, _ = fmt.Fprintln(stdout, `{"groups":[]}`)
		return 0
	default:
		return 1
	}
}

func fakeOmenDiagnose(sub string, stdout, stderr io.Writer) int {
	switch sub {
	case "--version":
		_, _ = fmt.Fprintln(stdout, "omen "+omenVersionPin)
		return 0
	case "complexity":
		_, _ = fmt.Fprintln(stdout, `{"files":[{"language":"Go","file":"cmd/a.go","functions":[{"name":"main","metrics":{"cognitive":0}}]}]}`)
		return 0
	case "clones":
		_, _ = fmt.Fprintln(stdout, `{"groups":[]}`)
		return 0
	case "diff":
		res, err := defaultRunCmd(".", nil, "git", "rev-parse", "HEAD")
		if err != nil || res.exitCode != 0 {
			_, _ = fmt.Fprintln(stderr, "git rev-parse HEAD failed")
			return 1
		}
		if strings.TrimSpace(res.stdout) != os.Getenv("EXPECTED_HEAD") {
			_, _ = fmt.Fprintln(stderr, "wrong checkout for risk")
			return 1
		}
		_, _ = fmt.Fprintln(stdout, `{"level":"low","score":0.25}`)
		return 0
	default:
		return 1
	}
}
