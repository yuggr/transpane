#!/usr/bin/env bash
# Compare maintainability diagnostics between the PR base and head with the
# pinned Omen version. Values never fail the build; a broken measurement does.
# See docs/quality-gate.md.
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/../.." && pwd)
cd "$repo_root"

base_ref=${BASE_REF:-}
head_ref=${HEAD_REF:-HEAD}

if [[ -z "$base_ref" || "$base_ref" =~ ^0+$ ]]; then
  if git rev-parse --verify --quiet origin/main >/dev/null; then
    base_ref=origin/main
  else
    base_ref=main
  fi
fi

if ! base_sha=$(git merge-base "$base_ref" "$head_ref" 2>/dev/null); then
  echo "diagnostics: cannot find a merge base for $base_ref and $head_ref" >&2
  exit 2
fi
head_sha=$(git rev-parse "$head_ref")

if ! git diff --quiet || ! git diff --cached --quiet; then
  echo "diagnostics: warning: working tree is dirty; complexity uses committed $head_ref" >&2
fi

tmp=$(mktemp -d)
cleanup() {
  git worktree remove --force "$tmp/risk" 2>/dev/null || true
  rm -rf "$tmp"
}
trap cleanup EXIT

mkdir -p "$tmp/base" "$tmp/head"
git archive "$base_sha" | tar -x -C "$tmp/base"
git archive "$head_sha" | tar -x -C "$tmp/head"

# Omen diff always compares against the checkout HEAD. Use exactly the same
# committed head as the archived metrics, including on PR merge checkouts.
git worktree add --quiet --detach "$tmp/risk" "$head_sha"

python3 "$script_dir/omen_report.py" \
  --base "$tmp/base" \
  --head "$tmp/head" \
  --repo "$tmp/risk" \
  --base-sha "$base_sha" \
  --head-sha "$head_sha"
