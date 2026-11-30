"""Regression tests for Omen's report contract and exact-head diagnostics."""

import contextlib
import io
import json
import os
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

import omen_report as report


class ReportTests(unittest.TestCase):
    def test_malformed_reports_are_not_zero_measurements(self):
        cases = [
            (report.measure_clones, {}),
            (report.measure_clones, {"groups": {}}),
            (report.measure_clones, {"groups": [{"instances": None}]}),
            (report.measure_clones, {"groups": [{"instances": [{"file": "internal/a.go"}]}]}),
            (
                report.measure_complexity,
                {
                    "files": [
                        {
                            "language": "Go",
                            "file": "cmd/a.go",
                            "functions": [{"name": "Main", "metrics": {}}],
                        }
                    ]
                },
            ),
            (
                report.measure_complexity,
                {
                    "files": [
                        {
                            "language": "Go",
                            "file": "cmd/a.go",
                            "functions": [{"name": "Main", "metrics": {"cognitive": "0"}}],
                        }
                    ]
                },
            ),
        ]
        for measure, payload in cases:
            with (
                self.subTest(payload=payload),
                patch.object(report, "run", return_value=json.dumps(payload)),
                self.assertRaises(report.MeasurementError),
            ):
                measure(".")

    def test_invalid_schema_exits_failed_without_fabricated_metrics(self):
        with (
            patch.object(sys, "argv", ["report", "--base", ".", "--head", "."]),
            patch.object(report, "omen_version", return_value="5.1.0"),
            patch.object(report, "run", return_value='{"files": []}'),
            contextlib.redirect_stdout(io.StringIO()) as output,
        ):
            self.assertEqual(report.main(), 2)
        self.assertIn("Status: FAILED", output.getvalue())
        self.assertNotIn("Cognitive max", output.getvalue())

    def test_missing_binary_is_a_measurement_error(self):
        with (
            patch.object(subprocess, "run", side_effect=FileNotFoundError("omen")),
            self.assertRaises(report.MeasurementError),
        ):
            report.run(["omen", "--version"], ".")

    def test_mixed_clone_group_keeps_production_duplicates(self):
        payload = {
            "groups": [
                {
                    "instances": [
                        {"file": "internal/a.go", "lines": 10},
                        {"file": "internal/b.go", "lines": 10},
                        {"file": "src/example.py", "lines": 20},
                        {"file": "internal/testdata/example.go", "lines": 30},
                    ]
                },
                {
                    "instances": [
                        {"file": "internal/c.go", "lines": 10},
                        {"file": "internal/c_test.go", "lines": 10},
                    ]
                },
            ]
        }
        with patch.object(report, "run", return_value=json.dumps(payload)):
            clones = report.measure_clones(".")
        self.assertEqual((clones.groups, clones.duplicated_lines, clones.longest), (1, 10, 10))

    def test_production_scope_excludes_vendor_and_fixtures(self):
        for path in (
            "internal/testdata/a.go",
            "internal/vendor/x/a.go",
            "internal/a_test.go",
            "src/a.go",
        ):
            with self.subTest(path=path):
                self.assertFalse(report.is_production_go(path))
        self.assertTrue(report.is_production_go("internal/monitor/loop.go"))

    def test_diagnose_uses_requested_head_and_removes_worktree(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)

            def git(*args):
                return subprocess.check_output(["git", "-C", directory, *args], text=True).strip()

            git("init", "-q")
            scripts = root / "scripts/quality"
            scripts.mkdir(parents=True)
            for name in ("diagnose.sh", "omen_report.py"):
                shutil.copy(Path(__file__).with_name(name), scripts / name)
            (root / "cmd").mkdir()
            (root / "internal").mkdir()
            (root / "cmd/a.go").write_text("package main\nfunc main() {}\n")
            (root / "internal/a.go").write_text("package internal\n")
            git("add", ".")

            def commit(message):
                git(
                    "-c",
                    "user.name=Test",
                    "-c",
                    "user.email=test@example.invalid",
                    "commit",
                    "-qm",
                    message,
                    "--allow-empty",
                )
                return git("rev-parse", "HEAD")

            base = commit("base")
            head = commit("requested head")
            tip = commit("different current checkout")
            fakebin = root / "fakebin"
            fakebin.mkdir()
            fake = fakebin / "omen"
            fake.write_text(
                f"#!{sys.executable}\n"
                + """import json, os, subprocess, sys
command = sys.argv[1]
if command == "--version":
    print("omen 5.1.0")
elif command == "complexity":
    function = {"name": "main", "metrics": {"cognitive": 0}}
    file = {"language": "Go", "file": "cmd/a.go", "functions": [function]}
    print(json.dumps({"files": [file]}))
elif command == "clones":
    print('{"groups": []}')
elif command == "diff":
    actual = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    if actual != os.environ["EXPECTED_HEAD"]:
        sys.exit("wrong checkout for risk")
    print('{"level": "low", "score": 0.25}')
"""
            )
            fake.chmod(0o755)
            env = dict(
                os.environ,
                PATH=f"{fakebin}:{os.environ['PATH']}",
                BASE_REF=base,
                HEAD_REF=head,
                EXPECTED_HEAD=head,
            )
            completed = subprocess.run(
                ["bash", str(scripts / "diagnose.sh")], env=env, capture_output=True, text=True
            )
            self.assertEqual(completed.returncode, 0, completed.stderr + completed.stdout)
            self.assertIn("low (0.25)", completed.stdout)
            self.assertIn(f"Head: `{head}`", completed.stdout)
            self.assertEqual(git("rev-parse", "HEAD"), tip)
            self.assertEqual(git("worktree", "list", "--porcelain").count("worktree "), 1)


if __name__ == "__main__":
    unittest.main()
