#!/usr/bin/env bash
# Report production Go file length. Warnings only: >400 lines is a warning,
# >600 lines requires a design review. Exit 0 on findings, non-zero only when
# the scan itself fails. See docs/quality-gate.md.
set -euo pipefail

script_dir=$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")" && pwd)
repo_root=$(cd -- "$script_dir/../.." && pwd)
root=${1:-$repo_root}
cd "$root"

if [[ ! -d cmd || ! -d internal ]]; then
  echo "file-length check: cmd/ or internal/ is missing under $root" >&2
  exit 2
fi

lines_at_or_below_400=()
warnings=()
design_reviews=()

while IFS= read -r -d '' file; do
  case "$file" in
    *_test.go|*/vendor/*|*/testdata/*) continue ;;
  esac
  # Count lines after stripping trailing blank lines (the #9 definition).
  count=$(awk '{ line[NR] = $0 } END { for (i = NR; i >= 1; i--) if (line[i] !~ /^[[:space:]]*$/) { print i; exit } print 0 }' "$file")
  rel=${file#./}
  if (( count > 600 )); then
    design_reviews+=("$count	$rel")
  elif (( count > 400 )); then
    warnings+=("$count	$rel")
  fi
done < <(find cmd internal -type f -name '*.go' -print0 | sort -z)

report="file length (production Go, trailing blank lines excluded): ${#warnings[@]} file(s) >400, ${#design_reviews[@]} file(s) >600"
printf '%s\n' "$report"

if ((${#warnings[@]})); then
  echo "WARN: >400 lines"
  printf '%s\n' "${warnings[@]}" | sort -rn
fi
if ((${#design_reviews[@]})); then
  echo "DESIGN REVIEW: >600 lines"
  printf '%s\n' "${design_reviews[@]}" | sort -rn
fi

if [[ -n "${GITHUB_STEP_SUMMARY:-}" ]]; then
  {
    echo "### File length (non-blocking)"
    echo
    echo "$report"
    echo
    if ((${#warnings[@]})); then
      echo "| lines | file |"
      echo "|---:|---|"
      printf '%s\n' "${warnings[@]}" | sort -rn | while IFS=$'\t' read -r n f; do echo "| $n | \`$f\` |"; done
      echo
    fi
    if ((${#design_reviews[@]})); then
      echo "**Design review required (>600 lines):**"
      echo
      echo "| lines | file |"
      echo "|---:|---|"
      printf '%s\n' "${design_reviews[@]}" | sort -rn | while IFS=$'\t' read -r n f; do echo "| $n | \`$f\` |"; done
      echo
    fi
  } >> "$GITHUB_STEP_SUMMARY"
fi

exit 0
