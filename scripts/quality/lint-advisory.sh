#!/usr/bin/env bash
# Run the advisory linters. Findings are warnings (exit 0); only a broken
# tool/configuration is an error. See docs/quality-gate.md.
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/../.." && pwd)
root=${1:-$repo_root}
cd "$root"
config=${QUALITY_ADVISORY_CONFIG:-$repo_root/.golangci-advisory.yml}

set +e
output=$(golangci-lint run -c "$config" ./... 2>&1)
code=$?
set -e

case "$code" in
  0)
    output="advisory lint: no findings"
    ;;
  1)
    # golangci-lint exits 1 when it reports issues; that is a warning here.
    ;;
  *)
    printf 'advisory lint: golangci-lint failed (exit %d)\n%s\n' "$code" "$output" >&2
    exit "$code"
    ;;
esac

printf '%s\n' "$output"

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    echo "### Advisory lint (non-blocking)"
    echo
    if [[ "$code" -eq 0 ]]; then
      echo "No advisory findings."
    else
      echo '```text'
      printf '%s\n' "$output"
      echo '```'
    fi
    echo
  } >> "$GITHUB_STEP_SUMMARY"
fi

exit 0
