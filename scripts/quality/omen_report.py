#!/usr/bin/env python3
"""Aggregate Omen 5.1.0 diagnostics for a base/head pair.

Diagnostics are reported, never used as a merge gate. A broken measurement is
reported as FAILED and exits 2; a metric that cannot be measured is reported as
NOT MEASURED and never presented as a value.

Scope matches the #9 report: production Go under cmd/ and internal/, excluding
*_test.go, Python, fixtures and generated code (there is no generated Go code).
"""

from __future__ import annotations

import argparse
import json
import math
import os
import subprocess
import sys
from dataclasses import dataclass, field

OMEN_VERSION = "5.1.0"
PRODUCTION_PREFIXES = ("cmd/", "internal/")


class MeasurementError(RuntimeError):
    pass


@dataclass
class Complexity:
    functions: int = 0
    maximum: int = 0
    p95: int = 0
    total: int = 0
    over_15: int = 0
    entries: dict[tuple[str, str], int] = field(default_factory=dict)


@dataclass
class Clones:
    groups: int = 0
    duplicated_lines: int = 0
    longest: int = 0


@dataclass
class FileLines:
    maximum: int = 0
    maximum_file: str = ""
    over_400: list[tuple[int, str]] = field(default_factory=list)
    over_600: list[tuple[int, str]] = field(default_factory=list)


def run(cmd: list[str], cwd: str) -> str:
    try:
        completed = subprocess.run(
            cmd, cwd=cwd, capture_output=True, text=True, check=False
        )
    except OSError as exc:
        raise MeasurementError(f"{' '.join(cmd)} could not run: {exc}") from exc
    if completed.returncode != 0:
        detail = (completed.stderr or completed.stdout).strip()
        raise MeasurementError(
            f"{' '.join(cmd)} failed (exit {completed.returncode}): {detail[:500]}"
        )
    return completed.stdout


def omen_version() -> str:
    out = run(["omen", "--version"], ".")
    return out.strip().split()[-1]


def is_production_go(path: str) -> bool:
    return (
        path.endswith(".go")
        and not path.endswith("_test.go")
        and path.startswith(PRODUCTION_PREFIXES)
        and not {"vendor", "testdata"}.intersection(path.split("/"))
    )


def nearest_rank(values: list[int], percentile: int) -> int:
    if not values:
        return 0
    ordered = sorted(values)
    rank = max(1, math.ceil(percentile / 100 * len(ordered)))
    return ordered[rank - 1]


def report_items(command: str, root: str, key: str) -> list[dict]:
    raw = run(["omen", command, "-p", ".", "-f", "json"], root)
    try:
        payload = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise MeasurementError(f"omen {command} returned invalid JSON: {exc}") from exc
    if not isinstance(payload, dict) or not isinstance(payload.get(key), list):
        raise MeasurementError(f"omen {command} is missing the {key} array")
    if not all(isinstance(item, dict) for item in payload[key]):
        raise MeasurementError(f"omen {command} returned invalid {key} entries")
    return payload[key]


def measure_complexity(root: str) -> Complexity:
    files = report_items("complexity", root, "files")
    scores: list[int] = []
    result = Complexity()
    for file_entry in files:
        path = file_entry.get("file")
        if not isinstance(path, str):
            raise MeasurementError("omen complexity returned invalid file path")
        if file_entry.get("language") != "Go" or not is_production_go(path):
            continue
        functions = file_entry.get("functions")
        if not isinstance(functions, list):
            raise MeasurementError(f"omen complexity is missing functions for {path}")
        for function in functions:
            if not isinstance(function, dict) or not isinstance(function.get("metrics"), dict):
                raise MeasurementError(f"omen complexity returned invalid function for {path}")
            score = function["metrics"].get("cognitive")
            name = function.get("name")
            if type(score) is not int or score < 0 or not isinstance(name, str) or not name:
                raise MeasurementError(
                    f"omen complexity returned invalid cognitive/name for {path}"
                )
            scores.append(score)
            result.entries[(path, name)] = score
    if not scores:
        raise MeasurementError("omen complexity found no production Go functions")

    result.functions = len(scores)
    result.maximum = max(scores)
    result.p95 = nearest_rank(scores, 95)
    result.total = sum(scores)
    result.over_15 = sum(1 for score in scores if score > 15)
    return result


def measure_clones(root: str) -> Clones:
    groups = report_items("clones", root, "groups")
    result = Clones()
    for group in groups:
        instances = group.get("instances")
        if not isinstance(instances, list) or not all(isinstance(i, dict) for i in instances):
            raise MeasurementError("omen clones returned invalid instances")
        group_lines = []
        for instance in instances:
            path, lines = instance.get("file"), instance.get("lines")
            if not isinstance(path, str) or type(lines) is not int or lines < 0:
                raise MeasurementError("omen clones returned invalid file/lines")
            if is_production_go(path):
                group_lines.append(lines)
        # A mixed group can still contain real production duplication. Exclude
        # out-of-scope instances, rather than discarding the whole group.
        if len(group_lines) < 2:
            continue
        result.groups += 1
        result.duplicated_lines += sum(group_lines) - max(group_lines)
        result.longest = max(result.longest, max(group_lines))
    return result


def count_lines(path: str) -> int:
    with open(path, "r", encoding="utf-8", errors="replace") as handle:
        lines = handle.read().splitlines()
    while lines and not lines[-1].strip():
        lines.pop()
    return len(lines)


def measure_file_lines(root: str) -> FileLines:
    result = FileLines()
    for directory in ("cmd", "internal"):
        base = os.path.join(root, directory)
        if not os.path.isdir(base):
            raise MeasurementError(f"{directory}/ is missing under {root}")
        for current, dirs, files in os.walk(base):
            dirs[:] = sorted(d for d in dirs if d not in {"vendor", "testdata"})
            for name in sorted(files):
                if not name.endswith(".go") or name.endswith("_test.go"):
                    continue
                full = os.path.join(current, name)
                rel = os.path.relpath(full, root).replace(os.sep, "/")
                count = count_lines(full)
                if count > result.maximum:
                    result.maximum = count
                    result.maximum_file = rel
                if count > 600:
                    result.over_600.append((count, rel))
                elif count > 400:
                    result.over_400.append((count, rel))
    result.over_400.sort(reverse=True)
    result.over_600.sort(reverse=True)
    return result


def measure_change_risk(repo: str, base_sha: str) -> dict[str, object]:
    raw = run(["omen", "diff", "-p", ".", "-t", base_sha, "-f", "json"], repo)
    try:
        payload = json.loads(raw)
    except json.JSONDecodeError as exc:
        raise MeasurementError(f"omen diff returned invalid JSON: {exc}") from exc
    if not isinstance(payload, dict):
        raise MeasurementError("omen diff returned an unexpected payload")
    return payload


def signed(value: int) -> str:
    return f"{value:+d}" if value else "0"


def delta_int(base: int, head: int) -> str:
    return signed(head - base)


def delta_count(base: int, head: int) -> str:
    return signed(head - base)


def format_change_risk(risk: dict[str, object] | None, error: str | None) -> str:
    if error is not None:
        return f"NOT MEASURED ({error})"
    if not risk:
        return "NOT MEASURED"
    level = risk.get("level", "unknown")
    score = risk.get("score")
    if isinstance(score, (int, float)):
        return f"{level} ({score:.2f})"
    return str(level)


def top_functions(head: Complexity, base: Complexity, limit: int = 10) -> list[str]:
    rows = []
    for (path, name), score in sorted(
        head.entries.items(), key=lambda item: (-item[1], item[0][0], item[0][1])
    )[:limit]:
        previous = base.entries.get((path, name))
        if previous is None:
            change = "new"
        elif previous == score:
            change = "0"
        else:
            change = signed(score - previous)
        rows.append(f"| `{path}` | `{name}` | {score} | {previous if previous is not None else '—'} | {change} |")
    return rows


def main() -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--base", required=True, help="base source tree")
    parser.add_argument("--head", required=True, help="head source tree")
    parser.add_argument("--repo", default=".", help="git checkout for omen diff")
    parser.add_argument("--base-sha", default="", help="base commit")
    parser.add_argument("--head-sha", default="", help="head commit")
    args = parser.parse_args()

    lines: list[str] = ["## Maintainability diagnostics (Omen)", ""]
    lines.append(
        "Scope: production Go in `cmd/` and `internal/`; `_test.go`, Python, "
        "testdata and generated code are excluded. Change risk covers the whole repository (Omen diff has no file filter). Diagnostics do not block merges."
    )
    lines.append("")
    if args.base_sha or args.head_sha:
        lines.append(f"Base: `{args.base_sha or 'unknown'}`  Head: `{args.head_sha or 'unknown'}`")
        lines.append("")

    try:
        version = omen_version()
        if version != OMEN_VERSION:
            raise MeasurementError(
                f"omen version {version} does not match the pinned {OMEN_VERSION}"
            )
        base_complexity = measure_complexity(args.base)
        head_complexity = measure_complexity(args.head)
        base_clones = measure_clones(args.base)
        head_clones = measure_clones(args.head)
        base_lines = measure_file_lines(args.base)
        head_lines = measure_file_lines(args.head)
    except MeasurementError as exc:
        lines.append(f"**Status: FAILED** — {exc}")
        lines.append("")
        lines.append("No diagnostic value is reported for a failed measurement.")
        print("\n".join(lines))
        return 2

    risk: dict[str, object] | None = None
    risk_error: str | None = None
    if args.base_sha:
        try:
            risk = measure_change_risk(args.repo, args.base_sha)
        except MeasurementError as exc:
            risk_error = str(exc).replace("|", "\\|")

    lines.append("**Status: OK**")
    lines.append("")
    lines.append("| Metric | Base | Head | Delta |")
    lines.append("|---|---:|---:|---:|")
    lines.append(
        f"| Cognitive max | {base_complexity.maximum} | {head_complexity.maximum} | "
        f"{delta_int(base_complexity.maximum, head_complexity.maximum)} |"
    )
    lines.append(
        f"| Cognitive p95 | {base_complexity.p95} | {head_complexity.p95} | "
        f"{delta_int(base_complexity.p95, head_complexity.p95)} |"
    )
    lines.append(
        f"| Cognitive total | {base_complexity.total} | {head_complexity.total} | "
        f"{delta_int(base_complexity.total, head_complexity.total)} |"
    )
    lines.append(
        f"| Functions | {base_complexity.functions} | {head_complexity.functions} | "
        f"{delta_count(base_complexity.functions, head_complexity.functions)} |"
    )
    lines.append(
        f"| Functions >15 | {base_complexity.over_15} | {head_complexity.over_15} | "
        f"{delta_count(base_complexity.over_15, head_complexity.over_15)} |"
    )
    lines.append(
        f"| Max file lines | {base_lines.maximum} | {head_lines.maximum} | "
        f"{delta_int(base_lines.maximum, head_lines.maximum)} |"
    )
    lines.append(
        f"| Files >400 lines | {len(base_lines.over_400) + len(base_lines.over_600)} | "
        f"{len(head_lines.over_400) + len(head_lines.over_600)} | "
        f"{delta_count(len(base_lines.over_400) + len(base_lines.over_600), len(head_lines.over_400) + len(head_lines.over_600))} |"
    )
    lines.append(
        f"| Files >600 lines | {len(base_lines.over_600)} | {len(head_lines.over_600)} | "
        f"{delta_count(len(base_lines.over_600), len(head_lines.over_600))} |"
    )
    lines.append(
        f"| Clone groups | {base_clones.groups} | {head_clones.groups} | "
        f"{delta_count(base_clones.groups, head_clones.groups)} |"
    )
    lines.append(
        f"| Duplicated lines | {base_clones.duplicated_lines} | {head_clones.duplicated_lines} | "
        f"{delta_int(base_clones.duplicated_lines, head_clones.duplicated_lines)} |"
    )
    lines.append(
        f"| Change risk | — | {format_change_risk(risk, risk_error)} | — |"
    )
    lines.append("")

    lines.append("Not measured: TDG score and historical churn are not used by this gate.")
    lines.append("")
    lines.append("### Top cognitive functions (head, Omen)")
    lines.append("")
    lines.append("| File | Function | Head | Base | Delta |")
    lines.append("|---|---|---:|---:|---:|")
    lines.extend(top_functions(head_complexity, base_complexity))
    lines.append("")

    if head_lines.over_600:
        lines.append("Design review required (>600 lines):")
        lines.append("")
        for count, path in head_lines.over_600:
            lines.append(f"- `{path}` ({count} lines)")
        lines.append("")

    print("\n".join(lines))
    return 0


if __name__ == "__main__":
    sys.exit(main())
