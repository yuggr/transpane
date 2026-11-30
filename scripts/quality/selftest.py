#!/usr/bin/env python3
"""Prove the quality gate detects synthetic violations and stays quiet for
normal changes. Runs the real golangci-lint configuration against a temporary
module; no fixture is compiled into the product.

Covers: new threshold violations, body-only changes, violations outside the
changed file, moves, normal additions, baseline maintenance/improvement,
dependency boundaries, advisory warnings with exit 0, and file-length warnings.
"""

from __future__ import annotations

import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

REPO = Path(__file__).resolve().parents[2]
QUALITY = REPO / "scripts" / "quality"

failures: list[str] = []
checks = 0


def check(name: str, condition: bool, detail: str = "") -> None:
    global checks
    checks += 1
    if condition:
        print(f"PASS {name}")
        return
    failures.append(name)
    print(f"FAIL {name}")
    if detail:
        print(f"     {detail.strip()[:1500]}")


def run(cmd: list[str], cwd: Path, env: dict[str, str] | None = None) -> tuple[int, str]:
    merged = os.environ.copy()
    merged.pop("GITHUB_STEP_SUMMARY", None)
    if env:
        merged.update(env)
    completed = subprocess.run(
        cmd, cwd=cwd, capture_output=True, text=True, env=merged, check=False
    )
    return completed.returncode, (completed.stdout + completed.stderr).strip()


def go_func(name: str, depth: int, tail: int, extra: int = 0) -> str:
    """Function whose cognitive complexity is depth*(depth+1)/2 + tail."""
    lines = [f"func {name}(a int) int {{", "\ttotal := 0"]
    indent = "\t"
    for level in range(depth):
        lines.append(f"{indent}if a > {level} {{")
        indent += "\t"
        lines.append(f"{indent}total++")
    for _ in range(depth):
        indent = indent[:-1]
        lines.append(f"{indent}}}")
    for index in range(tail):
        lines.append(f"\tif a < {100 + index} {{")
        lines.append("\t\ttotal++")
        lines.append("\t}")
    for index in range(extra):
        lines.append(f"\ttotal += {index}")
    lines += ["\treturn total", "}"]
    return "\n".join(lines) + "\n"


def write(path: Path, body: str) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    path.write_text(body, encoding="utf-8")


def lint_required(root: Path) -> tuple[int, str]:
    return run(
        ["golangci-lint", "run", "-c", str(root / ".golangci.yml"), "./..."], root
    )


def baseline_source(name: str, receiver: str, score: int, package_name: str) -> str:
    body = go_func(name, 5, score - 15)
    if receiver:
        body = f"type {receiver} struct{{}}\n\n" + body.replace(
            f"func {name}(", f"func (r *{receiver}) {name}("
        )
    call = f"new({receiver}).{name}" if receiver else name
    body += f"\nfunc UseBaseline(a int) int {{ return {call}(a) }}\n"
    return f"package {package_name}\n\n" + body


def verify_real_baselines(root: Path) -> None:
    """Exercise every real exclusion, including same-name new packages."""
    entries = [
        ("monitor", "Monitor", "translationLoop", 16),
        ("monitor", "Monitor", "translateSegment", 16),
        ("protection", "", "SplitProtected", 38),
        ("transcript", "", "discoverCodex", 43),
        ("transcript", "Reader", "scanFile", 16),
        ("tui", "", "markdownCodeLines", 19),
    ]
    for package, receiver, name, ceiling in entries:
        path = root / "internal" / package / "baseline.go"
        other = root / "internal" / "newpackage" / "baseline.go"


        for score, allowed in ((ceiling, True), (ceiling - 1, True), (ceiling + 1, False)):
            write(path, baseline_source(name, receiver, score, package))
            code, out = lint_required(root)
            check(f"real baseline {name}: {score} {'passes' if allowed else 'fails'}",
                  code == 0 if allowed else code == 1 and name in out and "gocognit" in out, out)
        write(path, baseline_source(name, receiver, ceiling, package))
        moved = path.with_name("moved.go")
        path.rename(moved)
        code, out = lint_required(root)
        check(f"real baseline {name}: move within package passes", code == 0, out)
        moved.unlink()
        write(other, baseline_source(name, receiver, ceiling, "newpackage"))
        code, out = lint_required(root)
        check(f"real baseline {name}: same name in new package fails",
              code == 1 and name in out and "gocognit" in out, out)
        other.unlink()


def main() -> int:
    tmp = Path(tempfile.mkdtemp(prefix="transpane-quality-"))
    try:
        for name in (".golangci.yml", ".golangci-advisory.yml"):
            shutil.copy(REPO / name, tmp / name)
        # The mise shim for golangci-lint needs a tool version; give the
        # temporary module the same pinned tool file as the repository.
        shutil.copy(REPO / "mise.toml", tmp / "mise.toml")
        write(tmp / "go.mod", "module github.com/yuggr/transpane\n\ngo 1.27.4\n")
        write(tmp / "cmd" / "main.go", "package main\n\nfunc main() {}\n")

        fixture = tmp / "fixture"
        write(fixture / "clean.go", "package fixture\n\nfunc Clean(n int) int { return n + 1 }\n")

        code, out = lint_required(tmp)
        check("clean project passes the required gate", code == 0, out)

        verify_real_baselines(tmp)

        # 1. A new function above the ceiling fails.
        write(fixture / "cognitive.go", "package fixture\n\n" + go_func("CognitiveNew", 5, 2))
        code, out = lint_required(tmp)
        check(
            "new cognitive violation is detected",
            code != 0 and "CognitiveNew" in out and "gocognit" in out,
            out,
        )
        (fixture / "cognitive.go").unlink()

        # 2. Only the body changes; the declaration line is identical.
        before = go_func("BodyOnly", 5, 0)
        after = go_func("BodyOnly", 5, 2)
        write(fixture / "body.go", "package fixture\n\n" + before)
        code, out = lint_required(tmp)
        check("body-only change at 15 does not fail", code == 0, out)
        write(fixture / "body.go", "package fixture\n\n" + after)
        code, out = lint_required(tmp)
        check(
            "body-only change above 15 is detected",
            code != 0 and "BodyOnly" in out,
            out,
        )
        (fixture / "body.go").unlink()

        # 3. The violation is in a file that has no "changed" content.
        write(fixture / "untouched.go", "package fixture\n\n" + go_func("Untouched", 5, 2))
        write(fixture / "changed.go", "package fixture\n\nfunc Changed(n int) int { return n + 2 }\n")
        code, out = lint_required(tmp)
        check(
            "violation outside the changed file is reported",
            code != 0 and "untouched.go" in out and "Untouched" in out,
            out,
        )
        (fixture / "untouched.go").unlink()
        (fixture / "changed.go").unlink()

        # 4. Moving a file does not hide a clean file or a violation.
        write(fixture / "moved" / "clean.go", "package fixture\n\nfunc MovedClean(n int) int { return n + 3 }\n")
        (fixture / "clean.go").unlink()
        code, out = lint_required(tmp)
        check("clean file move does not create a false positive", code == 0, out)
        write(fixture / "moved" / "cognitive.go", "package fixture\n\n" + go_func("MovedBad", 5, 2))
        code, out = lint_required(tmp)
        check(
            "moved violating file is still detected",
            code != 0 and "MovedBad" in out,
            out,
        )
        shutil.rmtree(fixture / "moved")
        write(fixture / "clean.go", "package fixture\n\nfunc Clean(n int) int { return n + 1 }\n")

        # 4b. Renaming a normal function does not falsely fail. Renaming a
        # baselined over-limit function needs a reviewed baseline update.
        write(fixture / "rename.go", "package fixture\n\n" + go_func("BeforeRename", 5, 0))
        code, out = lint_required(tmp)
        check("function rename baseline state passes", code == 0, out)
        write(fixture / "rename.go", "package fixture\n\n" + go_func("AfterRename", 5, 0))
        code, out = lint_required(tmp)
        check("renaming a clean function does not create a false positive", code == 0, out)
        (fixture / "rename.go").unlink()
        baseline_config = tmp / "baseline.yml"
        write(
            baseline_config,
            """version: "2"
linters:
  default: none
  enable: [gocognit]
  settings:
    gocognit:
      min-complexity: 15
  exclusions:
    rules:
      - linters: [gocognit]
        text: 'complexity (1[6-9]|20) of func `BaselineKept`'
""",
        )
        write(fixture / "baseline.go", "package fixture\n\n" + go_func("BaselineKept", 5, 5))
        code, out = run(
            ["golangci-lint", "run", "-c", str(baseline_config), "./..."], tmp
        )
        check("baseline function passes before rename", code == 0, out)
        write(fixture / "baseline.go", "package fixture\n\n" + go_func("RenamedKept", 5, 5))
        code, out = run(
            ["golangci-lint", "run", "-c", str(baseline_config), "./..."], tmp
        )
        check(
            "renaming a baselined function requires a baseline update",
            code != 0 and "RenamedKept" in out,
            out,
        )
        (fixture / "baseline.go").unlink()

        # 5. A reviewed baseline allows maintenance/improvement, not worsening.
        write(
            baseline_config,
            """version: "2"
linters:
  default: none
  enable: [gocognit]
  settings:
    gocognit:
      min-complexity: 15
  exclusions:
    rules:
      - linters: [gocognit]
        text: 'complexity (1[6-9]|20) of func `BaselineKept`'
""",
        )
        write(fixture / "baseline.go", "package fixture\n\n" + go_func("BaselineKept", 5, 5))
        code, out = run(
            ["golangci-lint", "run", "-c", str(baseline_config), "./..."], tmp
        )
        check("baseline violation at its current value passes", code == 0, out)
        write(fixture / "baseline.go", "package fixture\n\n" + go_func("BaselineKept", 5, 2))
        code, out = run(
            ["golangci-lint", "run", "-c", str(baseline_config), "./..."], tmp
        )
        check("baseline improvement passes", code == 0, out)
        write(fixture / "baseline.go", "package fixture\n\n" + go_func("BaselineKept", 5, 6))
        code, out = run(
            ["golangci-lint", "run", "-c", str(baseline_config), "./..."], tmp
        )
        check(
            "existing baseline worsening is detected",
            code != 0 and "BaselineKept" in out,
            out,
        )
        (fixture / "baseline.go").unlink()

        # 6. A normal addition at the ceiling (15) passes.
        write(fixture / "normal.go", "package fixture\n\n" + go_func("NormalAdded", 5, 0))
        code, out = lint_required(tmp)
        check("normal addition at the ceiling passes", code == 0, out)
        (fixture / "normal.go").unlink()

        # 7. Dependency boundaries. Each internal package may import only the
        # packages listed in its depguard allow list; unlisted packages and
        # subpackages are denied by the blanket deny rule.
        for name in (
            "domain",
            "cli",
            "cache",
            "config",
            "transcript",
            "protection",
            "monitor",
            "tui",
            "newpkg",
            "configx",
        ):
            write(tmp / "internal" / name / f"{name}.go", f"package {name}\n")
        write(tmp / "internal" / "config" / "sub" / "sub.go", "package sub\n")

        def probe_import(directory: str, package: str, target: str) -> tuple[int, str]:
            probe = tmp / directory / "probe.go"
            probe.write_text(
                f'package {package}\n\nimport _ "github.com/yuggr/transpane/internal/{target}"\n',
                encoding="utf-8",
            )
            code, out = lint_required(tmp)
            probe.unlink()
            return code, out

        code, out = probe_import("internal/cli", "cli", "domain")
        check("declared downward dependency passes", code == 0, out)

        code, out = probe_import("internal/cli", "cli", "newpkg")
        check("unrestricted composition root may import a new package", code == 0, out)

        code, out = probe_import("internal/domain", "domain", "cli")
        check(
            "dependency boundary violation is detected",
            code != 0 and "depguard" in out and "internal/cli" in out,
            out,
        )

        code, out = probe_import("internal/cache", "cache", "config")
        check("allowed dependency in a shared rule passes", code == 0, out)

        code, out = probe_import("internal/cache", "cache", "transcript")
        check(
            "sibling dependency outside the allow list is detected",
            code != 0 and "depguard" in out and "internal/transcript" in out,
            out,
        )

        code, out = probe_import("internal/cache", "cache", "newpkg")
        check(
            "new internal package is denied by default",
            code != 0 and "depguard" in out and "internal/newpkg" in out,
            out,
        )

        code, out = probe_import("internal/cache", "cache", "config/sub")
        check(
            "unlisted subpackage is denied by default",
            code != 0 and "depguard" in out and "internal/config/sub" in out,
            out,
        )

        code, out = probe_import("internal/newpkg", "newpkg", "tui")
        check("package without a rule is outside source-side checking", code == 0, out)

        code, out = probe_import("internal/cache", "cache", "configx")
        check(
            "exact allow does not match a prefix sibling",
            code != 0 and "depguard" in out and "internal/configx" in out,
            out,
        )

        code, out = probe_import("internal/transcript", "transcript", "protection")
        check("explicit same-layer dependency passes", code == 0, out)

        code, out = probe_import("cmd", "main", "monitor")
        check(
            "cmd thin boundary is detected",
            code != 0 and "depguard" in out and "internal/monitor" in out,
            out,
        )

        # 8. Advisory checks warn but the wrapper exits 0.
        advisory = go_func("AdvisoryWarn", 0, 15, extra=26)
        write(fixture / "advisory.go", "package fixture\n\n" + advisory)
        code, out = run(
            ["golangci-lint", "run", "-c", str(tmp / ".golangci-advisory.yml"), "./..."],
            tmp,
        )
        check(
            "advisory linters report gocyclo and funlen",
            code == 1 and "gocyclo" in out and "funlen" in out,
            out,
        )
        code, out = run(
            [
                "bash",
                str(QUALITY / "lint-advisory.sh"),
                str(tmp),
            ],
            REPO,
            env={"QUALITY_ADVISORY_CONFIG": str(tmp / ".golangci-advisory.yml")},
        )
        check(
            "advisory wrapper turns findings into exit 0",
            code == 0 and "gocyclo" in out,
            out,
        )
        (fixture / "advisory.go").unlink()

        # 9. File-length warnings are advisory; >400 warns, >600 needs design review.
        line_root = tmp / "linecheck"
        for directory in ("cmd", "internal"):
            (line_root / directory).mkdir(parents=True)
        write(line_root / "cmd" / "at400.go", "package main\n" + "// x\n" * 399)
        write(line_root / "cmd" / "at401.go", "package main\n" + "// x\n" * 400)
        write(line_root / "internal" / "at601.go", "package internal\n" + "// x\n" * 600)
        code, out = run(["bash", str(QUALITY / "file-lines.sh"), str(line_root)], REPO)
        check(
            "file-length warnings separate 400 and 600 thresholds",
            code == 0
            and "1 file(s) >400, 1 file(s) >600" in out
            and "WARN" in out
            and "DESIGN REVIEW" in out,
            out,
        )

        # 10. Measurement failures are distinct from successful diagnostics.
        fakebin = tmp / "fakebin"
        fakebin.mkdir()
        fake_omen = fakebin / "omen"
        write(
            fake_omen,
            "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'omen 0.0.0'; exit 0; fi\nexit 1\n",
        )
        fake_omen.chmod(0o755)
        code, out = run(
            [
                sys.executable,
                str(QUALITY / "omen_report.py"),
                "--base",
                str(tmp),
                "--head",
                str(tmp),
                "--repo",
                str(tmp),
            ],
            REPO,
            env={"PATH": f"{fakebin}:{os.environ.get('PATH', '')}"},
        )
        check(
            "wrong Omen version is a measurement failure",
            code == 2 and "FAILED" in out and "does not match" in out,
            out,
        )
        write(
            fake_omen,
            "#!/bin/sh\nif [ \"$1\" = \"--version\" ]; then echo 'omen 5.1.0'; exit 0; fi\nexit 1\n",
        )
        code, out = run(
            [
                sys.executable,
                str(QUALITY / "omen_report.py"),
                "--base",
                str(tmp),
                "--head",
                str(tmp),
                "--repo",
                str(tmp),
            ],
            REPO,
            env={"PATH": f"{fakebin}:{os.environ.get('PATH', '')}"},
        )
        check(
            "Omen command failure exits 2 without fabricated values",
            code == 2 and "FAILED" in out and "Cognitive max" not in out,
            out,
        )
        # A fake that succeeds for complexity/clones but fails for diff proves
        # NOT MEASURED is distinct from FAILED without needing a real Omen.
        partialbin = tmp / "partialbin"
        partialbin.mkdir()
        partial_omen = partialbin / "omen"
        write(
            partial_omen,
            """#!/bin/sh
case "$1" in
  --version) echo 'omen 5.1.0' ;;
  complexity) echo '{"files":[{"language":"Go","file":"internal/cli/cli.go","functions":[{"name":"Use","metrics":{"cognitive":1}}]}]}' ;;
  clones) echo '{"groups":[]}' ;;
  *) exit 1 ;;
esac
""",
        )
        partial_omen.chmod(0o755)
        code, out = run(
            [
                sys.executable,
                str(QUALITY / "omen_report.py"),
                "--base",
                str(tmp),
                "--head",
                str(tmp),
                "--repo",
                str(tmp),
                "--base-sha",
                "0000000000000000000000000000000000000000",
            ],
            REPO,
            env={"PATH": f"{partialbin}:{os.environ.get('PATH', '')}"},
        )
        check(
            "unavailable change risk is NOT MEASURED, not a failure",
            code == 0 and "NOT MEASURED" in out and "Status: OK" in out,
            out,
        )

        # 11. The real repository still passes the required gate.
        code, out = lint_required(REPO)
        check("repository passes the required gate", code == 0, out)
        code, out = run(["bash", str(QUALITY / "lint-advisory.sh")], REPO)
        check("repository advisory run exits 0", code == 0, out)
        code, out = run(["bash", str(QUALITY / "file-lines.sh")], REPO)
        check("repository file-length run exits 0", code == 0, out)
    finally:
        shutil.rmtree(tmp, ignore_errors=True)

    print(f"\n{checks - len(failures)}/{checks} checks passed")
    if failures:
        print("failed: " + ", ".join(failures))
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
