package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == "omen" {
		if mode := os.Getenv("TRANSPANE_FAKE_OMEN"); mode != "" {
			os.Exit(runFakeOmen(mode, os.Args[1:], os.Stdout, os.Stderr))
		}
	}
	os.Exit(m.Run())
}

func stubRunner(stdout string) cmdRunner {
	return func(string, []string, string, ...string) (cmdResult, error) {
		return cmdResult{stdout: stdout}, nil
	}
}

func TestMalformedReportsAreNotZeroMeasurements(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		kind    string
		payload string
	}{
		{"clones empty object", "clones", `{}`},
		{"clones non-array groups", "clones", `{"groups": {}}`},
		{"clones null instances", "clones", `{"groups": [{"instances": null}]}`},
		{"clones missing lines", "clones", `{"groups": [{"instances": [{"file": "internal/a.go"}]}]}`},
		{"clones float lines", "clones", `{"groups": [{"instances": [{"file": "internal/a.go", "lines": 1.5}]}]}`},
		{"clones trailing garbage", "clones", `{"groups": []} trailing`},
		{"complexity missing cognitive", "complexity", `{"files": [{"language": "Go", "file": "cmd/a.go", "functions": [{"name": "Main", "metrics": {}}]}]}`},
		{"complexity string cognitive", "complexity", `{"files": [{"language": "Go", "file": "cmd/a.go", "functions": [{"name": "Main", "metrics": {"cognitive": "0"}}]}]}`},
		{"complexity bool cognitive", "complexity", `{"files": [{"language": "Go", "file": "cmd/a.go", "functions": [{"name": "Main", "metrics": {"cognitive": true}}]}]}`},
		{"complexity negative cognitive", "complexity", `{"files": [{"language": "Go", "file": "cmd/a.go", "functions": [{"name": "Main", "metrics": {"cognitive": -1}}]}]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var err error
			if tc.kind == "clones" {
				_, err = measureClones(stubRunner(tc.payload), ".")
			} else {
				_, err = measureComplexity(stubRunner(tc.payload), ".")
			}
			var mErr *measurementError
			if !errors.As(err, &mErr) {
				t.Fatalf("expected measurementError, got %v", err)
			}
		})
	}
}

func TestInvalidSchemaExitsFailedWithoutFabricatedMetrics(t *testing.T) {
	t.Parallel()
	runner := func(_ string, _ []string, _ string, args ...string) (cmdResult, error) {
		if len(args) > 0 && args[0] == "--version" {
			return cmdResult{stdout: "omen " + omenVersionPin + "\n"}, nil
		}
		return cmdResult{stdout: `{"files": []}`}, nil
	}
	var out bytes.Buffer
	code := runOmenReport(omenReportOptions{base: ".", head: "."}, &out, runner)
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	text := out.String()
	if !strings.Contains(text, "Status: FAILED") {
		t.Fatalf("missing FAILED status: %s", text)
	}
	if strings.Contains(text, "Cognitive max") {
		t.Fatalf("fabricated metric in failed output: %s", text)
	}
}

func TestMissingBinaryIsAMeasurementError(t *testing.T) {
	t.Parallel()
	runner := func(string, []string, string, ...string) (cmdResult, error) {
		return cmdResult{}, os.ErrNotExist
	}
	_, err := runOmenExec(runner, ".", "--version")
	var mErr *measurementError
	if !errors.As(err, &mErr) {
		t.Fatalf("expected measurementError, got %v", err)
	}
}

func TestMixedCloneGroupKeepsProductionDuplicates(t *testing.T) {
	t.Parallel()
	payload := `{
		"groups": [
			{
				"instances": [
					{"file": "internal/a.go", "lines": 10},
					{"file": "internal/b.go", "lines": 10},
					{"file": "src/example.py", "lines": 20},
					{"file": "internal/testdata/example.go", "lines": 30}
				]
			},
			{
				"instances": [
					{"file": "internal/c.go", "lines": 10},
					{"file": "internal/c_test.go", "lines": 10}
				]
			}
		]
	}`
	clones, err := measureClones(stubRunner(payload), ".")
	if err != nil {
		t.Fatalf("measureClones: %v", err)
	}
	if clones.groups != 1 || clones.duplicatedLines != 10 || clones.longest != 10 {
		t.Fatalf("got %+v, want {groups:1 duplicatedLines:10 longest:10}", clones)
	}
}

func TestProductionScopeExcludesVendorAndFixtures(t *testing.T) {
	t.Parallel()
	excluded := []string{
		"internal/testdata/a.go",
		"internal/vendor/x/a.go",
		"internal/a_test.go",
		"src/a.go",
		"scripts/quality/main.go",
	}
	for _, path := range excluded {
		if isProductionGo(path) {
			t.Errorf("isProductionGo(%q) = true, want false", path)
		}
	}
	if !isProductionGo("internal/monitor/loop.go") {
		t.Error("isProductionGo(internal/monitor/loop.go) = false, want true")
	}
}

func TestFileLinesThresholdsAndSummary(t *testing.T) {
	tmp := t.TempDir()
	r, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	writeFile := func(rel, content string) {
		t.Helper()
		if err := r.MkdirAll(filepath.Dir(rel), 0o750); err != nil {
			t.Fatal(err)
		}
		f, err := r.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(content)
		_ = f.Close()
	}

	writeFile("cmd/at400.go", "package main\n"+strings.Repeat("// x\n", 399)+"\n\n")
	writeFile("cmd/at401.go", "package main\n"+strings.Repeat("// x\n", 400))
	writeFile("internal/at601.go", "package internal\n"+strings.Repeat("// x\n", 600))
	writeFile("internal/ignore_test.go", "package internal\n"+strings.Repeat("// x\n", 700))

	summaryPath := filepath.Join(tmp, "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summaryPath)

	var out, errBuf bytes.Buffer
	code := cmdFileLines([]string{tmp}, &out, &errBuf)
	if code != 0 {
		t.Fatalf("cmdFileLines exit = %d, stderr = %s", code, errBuf.String())
	}
	if !strings.Contains(out.String(), "1 file(s) >400, 1 file(s) >600") {
		t.Fatalf("unexpected stdout:\n%s", out.String())
	}
	summary, err := r.ReadFile("summary.md")
	if err != nil {
		t.Fatalf("read summary: %v", err)
	}
	if !strings.Contains(string(summary), "Design review required (>600 lines)") {
		t.Fatalf("missing design review section in summary:\n%s", string(summary))
	}
}

func TestAdvisoryLintExitCodeMapping(t *testing.T) {
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	t.Setenv("QUALITY_ADVISORY_CONFIG", ".golangci-advisory.yml")

	cases := []struct {
		name     string
		toolExit int
		wantExit int
		wantText string
	}{
		{"clean", 0, 0, "advisory lint: no findings"},
		{"warnings become exit 0", 1, 0, "gocyclo finding"},
		{"tool error stays non-zero", 2, 2, "failed (exit 2)"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runner := func(string, []string, string, ...string) (cmdResult, error) {
				return cmdResult{stdout: "gocyclo finding\n", exitCode: tc.toolExit}, nil
			}
			var out, errBuf bytes.Buffer
			got := cmdAdvisoryLint([]string{"."}, &out, &errBuf, runner)
			if got != tc.wantExit {
				t.Fatalf("exit = %d, want %d", got, tc.wantExit)
			}
			combined := out.String() + errBuf.String()
			if !strings.Contains(combined, tc.wantText) {
				t.Fatalf("output %q does not contain %q", combined, tc.wantText)
			}
		})
	}
}

func TestDiagnoseUsesRequestedHeadAndRemovesWorktree(t *testing.T) {
	tmp := t.TempDir()
	r, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = r.Close() }()

	git := func(args ...string) string {
		t.Helper()
		res, runErr := defaultRunCmd(tmp, nil, "git", args...)
		if runErr != nil || res.exitCode != 0 {
			t.Fatalf("git %v failed: err=%v code=%d out=%s err=%s", args, runErr, res.exitCode, res.stdout, res.stderr)
		}
		return strings.TrimSpace(res.stdout)
	}

	git("init", "-q")
	if err := r.MkdirAll("cmd", 0o750); err != nil {
		t.Fatal(err)
	}
	if err := r.MkdirAll("internal", 0o750); err != nil {
		t.Fatal(err)
	}
	writeFile := func(rel, content string) {
		f, err := r.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = f.WriteString(content)
		_ = f.Close()
	}
	writeFile("cmd/a.go", "package main\nfunc main() {}\n")
	writeFile("internal/a.go", "package internal\n")
	git("add", ".")

	commit := func(msg string) string {
		git("-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", msg, "--allow-empty")
		return git("rev-parse", "HEAD")
	}
	base := commit("base")
	head := commit("requested head")
	tip := commit("different current checkout")

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	fakebin := filepath.Join(tmp, "fakebin")
	if err := os.MkdirAll(fakebin, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(exe, filepath.Join(fakebin, "omen")); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", fakebin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TRANSPANE_FAKE_OMEN", "test-diagnose")
	t.Setenv("EXPECTED_HEAD", head)

	var out, errBuf bytes.Buffer
	code := runDiagnose(tmp, base, head, &out, &errBuf, defaultRunCmd)
	if code != 0 {
		t.Fatalf("runDiagnose exit = %d\nstdout=%s\nstderr=%s", code, out.String(), errBuf.String())
	}
	if !strings.Contains(out.String(), "low (0.25)") {
		t.Fatalf("missing change risk in output:\n%s", out.String())
	}
	if !strings.Contains(out.String(), "Head: `"+head+"`") {
		t.Fatalf("missing requested head in output:\n%s", out.String())
	}
	if gotTip := git("rev-parse", "HEAD"); gotTip != tip {
		t.Fatalf("checkout HEAD changed to %s, want %s", gotTip, tip)
	}
	worktrees := git("worktree", "list", "--porcelain")
	if strings.Count(worktrees, "worktree ") != 1 {
		t.Fatalf("leftover worktree:\n%s", worktrees)
	}
}
