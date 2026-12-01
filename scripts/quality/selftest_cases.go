package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type realBaselineEntry struct {
	pkg      string
	receiver string
	name     string
	ceiling  int
}

func (s *selfTester) verifyRealBaselines() {
	entries := []realBaselineEntry{
		{pkg: "monitor", receiver: "Monitor", name: "translationLoop", ceiling: 16},
		{pkg: "monitor", receiver: "Monitor", name: "translateSegment", ceiling: 16},
		{pkg: "protection", name: "SplitProtected", ceiling: 38},
		{pkg: "transcript", name: "discoverCodex", ceiling: 43},
		{pkg: "transcript", receiver: "Reader", name: "scanFile", ceiling: 16},
		{pkg: "tui", name: "markdownCodeLines", ceiling: 19},
	}
	for _, entry := range entries {
		s.verifyOneRealBaseline(entry)
	}
}

func (s *selfTester) verifyOneRealBaseline(e realBaselineEntry) {
	rel := filepath.Join("internal", e.pkg, "baseline.go")
	moved := filepath.Join("internal", e.pkg, "moved.go")
	other := filepath.Join("internal", "newpackage", "baseline.go")

	scoreCases := []struct {
		score   int
		allowed bool
	}{
		{e.ceiling, true},
		{e.ceiling - 1, true},
		{e.ceiling + 1, false},
	}
	for _, tc := range scoreCases {
		s.mustWrite(rel, baselineSource(e.name, e.receiver, tc.score, e.pkg))
		code, out := s.lintRequired(s.tmp)
		label := "fails"
		ok := code == 1 && strings.Contains(out, e.name) && strings.Contains(out, "gocognit")
		if tc.allowed {
			label = "passes"
			ok = code == 0
		}
		s.check(fmt.Sprintf("real baseline %s: %d %s", e.name, tc.score, label), ok, out)
	}

	s.mustWrite(rel, baselineSource(e.name, e.receiver, e.ceiling, e.pkg))
	_ = s.tmpRoot.Rename(rel, moved)
	code, out := s.lintRequired(s.tmp)
	s.check(fmt.Sprintf("real baseline %s: move within package passes", e.name), code == 0, out)
	s.remove(moved)

	s.mustWrite(other, baselineSource(e.name, e.receiver, e.ceiling, "newpackage"))
	code, out = s.lintRequired(s.tmp)
	s.check(
		fmt.Sprintf("real baseline %s: same name in new package fails", e.name),
		code == 1 && strings.Contains(out, e.name) && strings.Contains(out, "gocognit"),
		out,
	)
	s.remove(other)
}

func (s *selfTester) verifyCognitiveCases() {
	// 1. A new function above the ceiling fails.
	s.mustWrite("fixture/cognitive.go", "package fixture\n\n"+goFunc("CognitiveNew", 5, 2, 0))
	code, out := s.lintRequired(s.tmp)
	s.check("new cognitive violation is detected", code != 0 && strings.Contains(out, "CognitiveNew") && strings.Contains(out, "gocognit"), out)
	s.remove("fixture/cognitive.go")

	// 2. Only the body changes; the declaration line is identical.
	s.mustWrite("fixture/body.go", "package fixture\n\n"+goFunc("BodyOnly", 5, 0, 0))
	code, out = s.lintRequired(s.tmp)
	s.check("body-only change at 15 does not fail", code == 0, out)
	s.mustWrite("fixture/body.go", "package fixture\n\n"+goFunc("BodyOnly", 5, 2, 0))
	code, out = s.lintRequired(s.tmp)
	s.check("body-only change above 15 is detected", code != 0 && strings.Contains(out, "BodyOnly"), out)
	s.remove("fixture/body.go")

	// 3. The violation is in an untouched file.
	s.mustWrite("fixture/untouched.go", "package fixture\n\n"+goFunc("Untouched", 5, 2, 0))
	s.mustWrite("fixture/changed.go", "package fixture\n\nfunc Changed(n int) int { return n + 2 }\n")
	code, out = s.lintRequired(s.tmp)
	s.check("violation outside the changed file is reported", code != 0 && strings.Contains(out, "untouched.go") && strings.Contains(out, "Untouched"), out)
	s.remove("fixture/untouched.go")
	s.remove("fixture/changed.go")

	// 4. Moving a file does not hide a clean file or a violation.
	s.mustWrite("fixture/moved/clean.go", "package fixture\n\nfunc MovedClean(n int) int { return n + 3 }\n")
	s.remove("fixture/clean.go")
	code, out = s.lintRequired(s.tmp)
	s.check("clean file move does not create a false positive", code == 0, out)
	s.mustWrite("fixture/moved/cognitive.go", "package fixture\n\n"+goFunc("MovedBad", 5, 2, 0))
	code, out = s.lintRequired(s.tmp)
	s.check("moved violating file is still detected", code != 0 && strings.Contains(out, "MovedBad"), out)
	_ = os.RemoveAll(filepath.Join(s.tmp, "fixture", "moved"))
	s.mustWrite("fixture/clean.go", "package fixture\n\nfunc Clean(n int) int { return n + 1 }\n")
}

const syntheticBaselineYAML = `version: "2"
linters:
  default: none
  enable: [gocognit]
  settings:
    gocognit:
      min-complexity: 15
  exclusions:
    rules:
      - linters: [gocognit]
        text: 'complexity (1[6-9]|20) of func ` + "`BaselineKept`" + `'
`

func (s *selfTester) verifyRenameAndBaselineCases() {
	// 4b. Renaming a clean function vs a baselined function.
	s.mustWrite("fixture/rename.go", "package fixture\n\n"+goFunc("BeforeRename", 5, 0, 0))
	code, out := s.lintRequired(s.tmp)
	s.check("function rename baseline state passes", code == 0, out)
	s.mustWrite("fixture/rename.go", "package fixture\n\n"+goFunc("AfterRename", 5, 0, 0))
	code, out = s.lintRequired(s.tmp)
	s.check("renaming a clean function does not create a false positive", code == 0, out)
	s.remove("fixture/rename.go")

	s.mustWrite("baseline.yml", syntheticBaselineYAML)
	cfg := filepath.Join(s.tmp, "baseline.yml")

	s.mustWrite("fixture/baseline.go", "package fixture\n\n"+goFunc("BaselineKept", 5, 5, 0))
	code, out = s.lintWithConfig(cfg)
	s.check("baseline function passes before rename", code == 0, out)
	s.mustWrite("fixture/baseline.go", "package fixture\n\n"+goFunc("RenamedKept", 5, 5, 0))
	code, out = s.lintWithConfig(cfg)
	s.check("renaming a baselined function requires a baseline update", code != 0 && strings.Contains(out, "RenamedKept"), out)
	s.remove("fixture/baseline.go")

	// 5. Reviewed baseline allows maintenance/improvement, not worsening.
	s.mustWrite("fixture/baseline.go", "package fixture\n\n"+goFunc("BaselineKept", 5, 5, 0))
	code, out = s.lintWithConfig(cfg)
	s.check("baseline violation at its current value passes", code == 0, out)
	s.mustWrite("fixture/baseline.go", "package fixture\n\n"+goFunc("BaselineKept", 5, 2, 0))
	code, out = s.lintWithConfig(cfg)
	s.check("baseline improvement passes", code == 0, out)
	s.mustWrite("fixture/baseline.go", "package fixture\n\n"+goFunc("BaselineKept", 5, 6, 0))
	code, out = s.lintWithConfig(cfg)
	s.check("existing baseline worsening is detected", code != 0 && strings.Contains(out, "BaselineKept"), out)
	s.remove("fixture/baseline.go")

	// 6. Normal addition at the ceiling (15) passes.
	s.mustWrite("fixture/normal.go", "package fixture\n\n"+goFunc("NormalAdded", 5, 0, 0))
	code, out = s.lintRequired(s.tmp)
	s.check("normal addition at the ceiling passes", code == 0, out)
	s.remove("fixture/normal.go")
}

type depguardCase struct {
	name    string
	dir     string
	pkg     string
	target  string
	allowed bool
}

func (s *selfTester) verifyDepguardCases() {
	pkgs := []string{"domain", "cli", "cache", "config", "transcript", "protection", "monitor", "tui", "newpkg", "configx"}
	for _, name := range pkgs {
		s.mustWrite(filepath.Join("internal", name, name+".go"), fmt.Sprintf("package %s\n", name))
	}
	s.mustWrite("internal/config/sub/sub.go", "package sub\n")

	cases := []depguardCase{
		{"declared downward dependency passes", "internal/cli", "cli", "domain", true},
		{"unrestricted composition root may import a new package", "internal/cli", "cli", "newpkg", true},
		{"dependency boundary violation is detected", "internal/domain", "domain", "cli", false},
		{"allowed dependency in a shared rule passes", "internal/cache", "cache", "config", true},
		{"sibling dependency outside the allow list is detected", "internal/cache", "cache", "transcript", false},
		{"new internal package is denied by default", "internal/cache", "cache", "newpkg", false},
		{"unlisted subpackage is denied by default", "internal/cache", "cache", "config/sub", false},
		{"package without a rule is outside source-side checking", "internal/newpkg", "newpkg", "tui", true},
		{"exact allow does not match a prefix sibling", "internal/cache", "cache", "configx", false},
		{"explicit same-layer dependency passes", "internal/transcript", "transcript", "protection", true},
		{"cmd thin boundary is detected", "cmd", "main", "monitor", false},
	}
	for _, tc := range cases {
		probe := filepath.Join(tc.dir, "probe.go")
		src := fmt.Sprintf("package %s\n\nimport _ \"github.com/yuggr/transpane/internal/%s\"\n", tc.pkg, tc.target)
		s.mustWrite(probe, src)
		code, out := s.lintRequired(s.tmp)
		s.remove(probe)
		ok := code == 0
		if !tc.allowed {
			ok = code != 0 && strings.Contains(out, "depguard") && strings.Contains(out, "internal/"+tc.target)
		}
		s.check(tc.name, ok, out)
	}
}

func (s *selfTester) verifyAdvisoryAndFileLength() {
	// 8. Advisory checks warn, wrapper exits 0.
	s.mustWrite("fixture/advisory.go", "package fixture\n\n"+goFunc("AdvisoryWarn", 0, 15, 26))
	code, out := s.lintWithConfig(filepath.Join(s.tmp, ".golangci-advisory.yml"))
	s.check("advisory linters report gocyclo and funlen", code == 1 && strings.Contains(out, "gocyclo") && strings.Contains(out, "funlen"), out)

	code, out = s.runCmd(
		s.repo,
		map[string]string{"QUALITY_ADVISORY_CONFIG": filepath.Join(s.tmp, ".golangci-advisory.yml")},
		s.exe, "advisory-lint", s.tmp,
	)
	s.check("advisory wrapper turns findings into exit 0", code == 0 && strings.Contains(out, "gocyclo"), out)
	s.remove("fixture/advisory.go")

	// 9. File-length warnings separate 400 and 600 thresholds.
	s.mustWrite("linecheck/cmd/at400.go", "package main\n"+strings.Repeat("// x\n", 399))
	s.mustWrite("linecheck/cmd/at401.go", "package main\n"+strings.Repeat("// x\n", 400))
	s.mustWrite("linecheck/internal/at601.go", "package internal\n"+strings.Repeat("// x\n", 600))
	code, out = s.runCmd(s.repo, nil, s.exe, "file-lines", filepath.Join(s.tmp, "linecheck"))
	s.check(
		"file-length warnings separate 400 and 600 thresholds",
		code == 0 &&
			strings.Contains(out, "1 file(s) >400, 1 file(s) >600") &&
			strings.Contains(out, "WARN") &&
			strings.Contains(out, "DESIGN REVIEW"),
		out,
	)
}

func (s *selfTester) verifyOmenFailureCases() {
	// 10. Measurement failures are distinct from successful diagnostics.
	fakebin := filepath.Join(s.tmp, "fakebin")
	if err := os.MkdirAll(fakebin, 0o750); err != nil {
		s.check("create fakebin", false, err.Error())
		return
	}
	if err := os.Symlink(s.exe, filepath.Join(fakebin, "omen")); err != nil {
		s.check("symlink fake omen", false, err.Error())
		return
	}
	fakePath := fakebin + string(os.PathListSeparator) + os.Getenv("PATH")

	code, out := s.runCmd(
		s.repo,
		map[string]string{"PATH": fakePath, "TRANSPANE_FAKE_OMEN": "wrong-version"},
		s.exe, "omen-report", "--base", s.tmp, "--head", s.tmp, "--repo", s.tmp,
	)
	s.check("wrong Omen version is a measurement failure", code == 2 && strings.Contains(out, "FAILED") && strings.Contains(out, "does not match"), out)

	code, out = s.runCmd(
		s.repo,
		map[string]string{"PATH": fakePath, "TRANSPANE_FAKE_OMEN": "fail-commands"},
		s.exe, "omen-report", "--base", s.tmp, "--head", s.tmp, "--repo", s.tmp,
	)
	s.check("Omen command failure exits 2 without fabricated values", code == 2 && strings.Contains(out, "FAILED") && !strings.Contains(out, "Cognitive max"), out)

	code, out = s.runCmd(
		s.repo,
		map[string]string{"PATH": fakePath, "TRANSPANE_FAKE_OMEN": "partial-diff-fail"},
		s.exe, "omen-report", "--base", s.tmp, "--head", s.tmp, "--repo", s.tmp,
		"--base-sha", "0000000000000000000000000000000000000000",
	)
	s.check("unavailable change risk is NOT MEASURED, not a failure", code == 0 && strings.Contains(out, "NOT MEASURED") && strings.Contains(out, "Status: OK"), out)
}

func (s *selfTester) verifyRealRepository() {
	// 11. The real repository still passes the required gate.
	code, out := s.lintRequired(s.repo)
	s.check("repository passes the required gate", code == 0, out)
	code, out = s.runCmd(s.repo, nil, s.exe, "advisory-lint")
	s.check("repository advisory run exits 0", code == 0, out)
	code, out = s.runCmd(s.repo, nil, s.exe, "file-lines")
	s.check("repository file-length run exits 0", code == 0, out)
}
