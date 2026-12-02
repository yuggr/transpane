package main

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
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

func TestSelftestPreconditionFailureNeverPasses(t *testing.T) {
	t.Parallel()

	newTester := func(t *testing.T) (*selfTester, *bytes.Buffer) {
		t.Helper()
		tmp := t.TempDir()
		r, err := os.OpenRoot(tmp)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		var buf bytes.Buffer
		return &selfTester{tmp: tmp, tmpRoot: r, stdout: &buf}, &buf
	}

	t.Run("failed rename fails subsequent check even when cond is true", func(t *testing.T) {
		t.Parallel()
		st, buf := newTester(t)
		st.mustRename("missing.go", "moved.go")
		st.check("move passes", true, "")
		if code := st.finish(); code != 1 {
			t.Fatalf("finish() = %d, want 1\n%s", code, buf.String())
		}
		if strings.Contains(buf.String(), "PASS move passes") {
			t.Fatalf("unexpected PASS after precondition failure:\n%s", buf.String())
		}
	})

	t.Run("failed trailing remove fails selftest", func(t *testing.T) {
		t.Parallel()
		st, buf := newTester(t)
		st.check("initial ok", true, "")
		st.mustRemove("nonexistent.go")
		if code := st.finish(); code != 1 {
			t.Fatalf("finish() = %d, want 1\n%s", code, buf.String())
		}
		if !strings.Contains(buf.String(), "FAIL ") {
			t.Fatalf("expected FAIL in output:\n%s", buf.String())
		}
	})

	t.Run("failed removeAll fails subsequent check", func(t *testing.T) {
		t.Parallel()
		st, buf := newTester(t)
		st.mustRemoveAll("../escape")
		st.check("after removeAll", true, "")
		if code := st.finish(); code != 1 {
			t.Fatalf("finish() = %d, want 1\n%s", code, buf.String())
		}
		if strings.Contains(buf.String(), "PASS after removeAll") {
			t.Fatalf("unexpected PASS after removeAll failure:\n%s", buf.String())
		}
	})

	t.Run("failed write fails subsequent check", func(t *testing.T) {
		t.Parallel()
		st, buf := newTester(t)
		if err := st.tmpRoot.MkdirAll("blocked", 0o750); err != nil {
			t.Fatal(err)
		}
		st.mustWrite("blocked", "package x\n")
		st.check("after write", true, "")
		if code := st.finish(); code != 1 {
			t.Fatalf("finish() = %d, want 1\n%s", code, buf.String())
		}
		if strings.Contains(buf.String(), "PASS after write") {
			t.Fatalf("unexpected PASS after write failure:\n%s", buf.String())
		}
	})
}

func buildFakeGolangciLint(t *testing.T, dir string) string {
	t.Helper()
	srcDir := filepath.Join(dir, "fakelintsrc")
	if err := os.MkdirAll(srcDir, 0o750); err != nil {
		t.Fatal(err)
	}
	src := `package main

import (
	"os"
	"strconv"
)

func main() {
	code, err := strconv.Atoi(os.Getenv("FAKE_LINT_EXIT"))
	if err != nil {
		os.Exit(2)
	}
	os.Exit(code)
}
`
	if err := os.WriteFile(filepath.Join(srcDir, "main.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeBinDir := filepath.Join(dir, "fakebin")
	if err := os.MkdirAll(fakeBinDir, 0o750); err != nil {
		t.Fatal(err)
	}
	outBin := filepath.Join(fakeBinDir, "golangci-lint")
	res, err := defaultRunCmd(srcDir, nil, "go", "build", "-o", outBin, "main.go")
	if err != nil || res.exitCode != 0 {
		t.Fatalf("build fake golangci-lint failed: err=%v code=%d out=%s err=%s", err, res.exitCode, res.stdout, res.stderr)
	}
	return fakeBinDir
}

func TestCompiledBinaryExitCodes(t *testing.T) {
	repo, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	tmp := t.TempDir()
	bin := filepath.Join(tmp, "quality")
	res, err := defaultRunCmd(repo, nil, "go", "build", "-o", bin, "./scripts/quality")
	if err != nil || res.exitCode != 0 {
		t.Fatalf("go build quality failed: err=%v code=%d out=%s err=%s", err, res.exitCode, res.stdout, res.stderr)
	}

	fakeBinDir := buildFakeGolangciLint(t, tmp)
	if err := os.Symlink(bin, filepath.Join(fakeBinDir, "omen")); err != nil {
		t.Fatal(err)
	}
	fakePath := fakeBinDir + string(os.PathListSeparator) + os.Getenv("PATH")

	// Exit 0: normal file-lines run on the real repository.
	res, err = defaultRunCmd(repo, filteredEnv(nil), bin, "file-lines")
	if err != nil || res.exitCode != 0 {
		t.Fatalf("file-lines exit = %d (err=%v), want 0\n%s%s", res.exitCode, err, res.stdout, res.stderr)
	}

	// Exit 1: selftest failure.
	res, err = defaultRunCmd(repo, filteredEnv(map[string]string{"PATH": fakePath, "FAKE_LINT_EXIT": "1"}), bin, "selftest")
	if err != nil || res.exitCode != 1 {
		t.Fatalf("selftest failure exit = %d (err=%v), want 1\n%s%s", res.exitCode, err, res.stdout, res.stderr)
	}

	// Exit 2: measurement / execution errors across subcommands.
	exit2Cases := []struct {
		name string
		env  map[string]string
		args []string
	}{
		{"unknown subcommand", nil, []string{"unknown-subcommand"}},
		{"file-lines missing cmd", nil, []string{"file-lines", tmp}},
		{"advisory-lint tool failure", map[string]string{"PATH": fakePath, "FAKE_LINT_EXIT": "2"}, []string{"advisory-lint"}},
		{"omen-report wrong version", map[string]string{"PATH": fakePath, "TRANSPANE_FAKE_OMEN": "wrong-version"}, []string{"omen-report", "--base", tmp, "--head", tmp}},
		{"diagnose invalid ref", map[string]string{"BASE_REF": "nonexistent-ref-for-exit-test"}, []string{"diagnose", "--repo", repo}},
	}
	for _, tc := range exit2Cases {
		res, err = defaultRunCmd(repo, filteredEnv(tc.env), bin, tc.args...)
		if err != nil || res.exitCode != 2 {
			t.Errorf("%s: exit = %d (err=%v), want 2\n%s%s", tc.name, res.exitCode, err, res.stdout, res.stderr)
		}
	}
}

func TestMiseTaskExitCodeContract(t *testing.T) {
	if _, err := exec.LookPath("mise"); err != nil {
		t.Skip("mise not in PATH")
	}
	repo, err := repoRoot()
	if err != nil {
		t.Fatal(err)
	}
	repoR, err := os.OpenRoot(repo)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = repoR.Close() }()

	miseRaw, err := repoR.ReadFile("mise.toml")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(miseRaw), "go run ./scripts/quality") {
		t.Fatalf("mise.toml must not use go run for quality tasks (crushes exit code 2 to 1)")
	}

	// Exit 0 through real mise run quality:advisory (also builds dist/quality).
	res, err := defaultRunCmd(repo, filteredEnv(nil), "mise", "run", "quality:advisory")
	if err != nil || res.exitCode != 0 {
		t.Fatalf("mise run quality:advisory exit = %d (err=%v), want 0\n%s%s", res.exitCode, err, res.stdout, res.stderr)
	}

	// Non-1 tool error preserved through real mise run quality:advisory
	// (golangci-lint exits 3 on missing config; go run would crush this to 1).
	tmp := t.TempDir()
	missingCfg := filepath.Join(tmp, "missing-advisory.yml")
	res, err = defaultRunCmd(repo, filteredEnv(map[string]string{"QUALITY_ADVISORY_CONFIG": missingCfg}), "mise", "run", "quality:advisory")
	if err != nil || res.exitCode != 3 {
		t.Fatalf("mise run quality:advisory missing config exit = %d (err=%v), want 3\n%s%s", res.exitCode, err, res.stdout, res.stderr)
	}

	// Exit 2 through real mise x -- ./dist/quality diagnose when BASE_REF is invalid.
	res, err = defaultRunCmd(repo, filteredEnv(map[string]string{"BASE_REF": "nonexistent-ref-for-exit-test"}), "mise", "x", "--", "./dist/quality", "diagnose")
	if err != nil || res.exitCode != 2 {
		t.Fatalf("mise x diagnose failure exit = %d (err=%v), want 2\n%s%s", res.exitCode, err, res.stdout, res.stderr)
	}

	// Exit 0 / 1 / 2 through real mise run invoking the compiled quality binary,
	// passing paths via environment variables so spaces or quotes never break TOML/shell parsing.
	fakeBinDir := buildFakeGolangciLint(t, tmp)
	fakePath := fakeBinDir + string(os.PathListSeparator) + os.Getenv("PATH")
	distBin := filepath.Join(repo, "dist", "quality")

	tmpR, err := os.OpenRoot(tmp)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tmpR.Close() }()

	spacedBin, spacedOKRoot, spacedErrRoot := setupSpacedFixture(t, repoR, tmpR, tmp)

	workDir := filepath.Join(tmp, "work with spaces")
	if err := tmpR.MkdirAll("work with spaces", 0o750); err != nil {
		t.Fatal(err)
	}
	const taskCfg = `[tasks.ok]
run = '"$QUALITY_BIN" file-lines "$QUALITY_OK_ROOT"'

[tasks.selftest_fail]
run = '"$QUALITY_BIN" selftest'

[tasks.measure_err]
run = '"$QUALITY_BIN" file-lines "$QUALITY_ERR_ROOT"'
`
	if err := writeRootFile(tmpR, filepath.Join("work with spaces", "mise.toml"), []byte(taskCfg), 0o600); err != nil {
		t.Fatal(err)
	}
	miseBaseEnv := map[string]string{
		"MISE_STATE_DIR":            filepath.Join(tmp, "mise-state"),
		"MISE_CONFIG_DIR":           filepath.Join(tmp, "mise-config"),
		"MISE_GLOBAL_CONFIG_FILE":   filepath.Join(tmp, "no-global.toml"),
		"MISE_CEILING_PATHS":        tmp,
		"MISE_TRUSTED_CONFIG_PATHS": workDir,
		"QUALITY_BIN":               distBin,
		"QUALITY_OK_ROOT":           repo,
		"QUALITY_ERR_ROOT":          tmp,
	}

	miseCases := []struct {
		name     string
		task     string
		extraEnv map[string]string
		wantExit int
	}{
		{"repo ok", "ok", nil, 0},
		{"selftest failure", "selftest_fail", map[string]string{"PATH": fakePath, "FAKE_LINT_EXIT": "1"}, 1},
		{"measurement error", "measure_err", nil, 2},
		{"spaced paths ok", "ok", map[string]string{"QUALITY_BIN": spacedBin, "QUALITY_OK_ROOT": spacedOKRoot}, 0},
		{"spaced paths error", "measure_err", map[string]string{"QUALITY_BIN": spacedBin, "QUALITY_ERR_ROOT": spacedErrRoot}, 2},
	}
	for _, tc := range miseCases {
		envMap := map[string]string{}
		for k, v := range miseBaseEnv {
			envMap[k] = v
		}
		for k, v := range tc.extraEnv {
			envMap[k] = v
		}
		res, err = defaultRunCmd(workDir, filteredEnv(envMap), "mise", "run", tc.task)
		if err != nil || res.exitCode != tc.wantExit {
			t.Errorf("%s (mise run %s): exit = %d (err=%v), want %d\n%s%s", tc.name, tc.task, res.exitCode, err, tc.wantExit, res.stdout, res.stderr)
		}
	}
}

func setupSpacedFixture(t *testing.T, repoR, tmpR *os.Root, tmp string) (binPath, okRoot, errRoot string) {
	t.Helper()
	binBytes, err := repoR.ReadFile(filepath.Join("dist", "quality"))
	if err != nil {
		t.Fatalf("read dist/quality: %v", err)
	}
	if err := writeRootFile(tmpR, filepath.Join("bin with spaces", "quality"), binBytes, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writeRootFile(tmpR, filepath.Join("repo with spaces", "cmd", "a.go"), []byte("package main\nfunc main() {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeRootFile(tmpR, filepath.Join("repo with spaces", "internal", "a.go"), []byte("package internal\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tmpR.MkdirAll("empty with spaces", 0o750); err != nil {
		t.Fatal(err)
	}
	return filepath.Join(tmp, "bin with spaces", "quality"),
		filepath.Join(tmp, "repo with spaces"),
		filepath.Join(tmp, "empty with spaces")
}

func writeRootFile(r *os.Root, rel string, content []byte, perm os.FileMode) error {
	if parent := filepath.Dir(rel); parent != "." {
		if err := r.MkdirAll(parent, 0o750); err != nil {
			return err
		}
	}
	f, err := r.OpenFile(rel, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, perm)
	if err != nil {
		return err
	}
	_, wErr := f.Write(content)
	cErr := f.Close()
	if wErr != nil {
		return wErr
	}
	return cErr
}
