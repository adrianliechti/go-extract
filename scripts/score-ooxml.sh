#!/usr/bin/env bash
#
# Score converter output against the corpus ground truth.
#
# For each source document that has a matching ground-truth Markdown file,
# convert it and report whether the output is identical, close, or divergent.
# Trailing whitespace is normalised on both sides before comparison.
#
# Usage: scripts/score-ooxml.sh [corpus-root] [ext ...]

set -uo pipefail

ROOT="${1:-internal/pdf/testdata/external/test_documents}"
ROOT="${ROOT%/}"
shift || true
EXTS=("$@")
if [ ${#EXTS[@]} -eq 0 ]; then
  EXTS=(docx xlsx pptx)
fi

if [ ! -d "$ROOT/ground_truth" ]; then
  echo "no ground_truth under $ROOT" >&2
  echo "fetch the corpus first with 'task corpus-xberg'" >&2
  exit 1
fi

work_dir=$(mktemp -d) || exit 1
trap 'rm -rf "$work_dir"' EXIT
BIN="$work_dir/ooxml2md"
go build -o "$BIN" ./cmd/ooxml2md || exit 1

norm() { sed -e 's/[[:space:]]*$//' -e '/^$/N;/^\n$/D' "$1"; }

sorted_words() { tr -cs '[:alnum:]' '\n' < "$1" | sed '/^$/d' | sort; }

total=0; identical=0; close=0; diverged=0; failed=0; skipped=0
declare -a problems=()

for ext in "${EXTS[@]}"; do
  gtdir="$ROOT/ground_truth/$ext"
  [ -d "$gtdir" ] || continue

  # Score each reference once. Prefer the format's own input directory,
  # then matching vendored format directories, then other unique copies.
  find -H "$ROOT" -type f -iname "*.$ext" -not -path "*/.git/*" > "$work_dir/sources" || exit 1
  for gt in "$gtdir"/*.md; do
    [ -f "$gt" ] || continue
    base=$(basename "$gt" .md)
    src=""
    rank=0
    ambiguous=0
    while IFS= read -r candidate; do
      [ "${candidate##*/}" = "$base.$ext" ] || continue
      case "$candidate" in
        "$ROOT/$ext/$base.$ext") src="$candidate"; ambiguous=0; break ;;
        */"$ext/$base.$ext") priority=2 ;;
        *) priority=1 ;;
      esac
      if [ "$priority" -gt "$rank" ]; then
        src="$candidate"
        rank=$priority
        ambiguous=0
      elif [ "$priority" -eq "$rank" ] && ! cmp -s "$src" "$candidate"; then
        ambiguous=1
      fi
    done < "$work_dir/sources"
    if [ -z "$src" ] || [ "$ambiguous" = 1 ]; then
      skipped=$((skipped + 1))
      problems+=("SKIP      $ext/$base (no unique source)")
      continue
    fi

    total=$((total + 1))
    if ! "$BIN" -quiet "$src" > "$work_dir/out.md" 2>"$work_dir/errors.txt"; then
      failed=$((failed + 1))
      problems+=("FAIL      $ext/$base: $(head -1 "$work_dir/errors.txt")")
      continue
    fi

    if diff -q <(norm "$work_dir/out.md") <(norm "$gt") >/dev/null 2>&1; then
      identical=$((identical + 1))
      continue
    fi

    # Count repeated words too. Compare directly on both macOS and Linux.
    sorted_words "$work_dir/out.md" > "$work_dir/got"
    sorted_words "$gt" > "$work_dir/want"
    if cmp -s "$work_dir/got" "$work_dir/want"; then
      close=$((close + 1))
      problems+=("FORMAT    $ext/$base: same words, different layout")
    else
      diverged=$((diverged + 1))
      got=$(awk 'END {print NR}' "$work_dir/got")
      want=$(awk 'END {print NR}' "$work_dir/want")
      problems+=("CONTENT   $ext/$base: $got words vs $want expected")
    fi
  done
done

printf '\n== ooxml ground-truth score ==\n'
printf 'compared:  %d\n' "$total"
printf 'identical: %d\n' "$identical"
printf 'format:    %d  (same words, layout differs)\n' "$close"
printf 'content:   %d  (word content differs)\n' "$diverged"
printf 'failed:    %d\n' "$failed"
printf 'skipped:   %d\n' "$skipped"

if [ ${#problems[@]} -gt 0 ]; then
  printf '\n-- details --\n'
  printf '%s\n' "${problems[@]}" | sort | sed -n '1,60p'
fi

[ "$total" -gt 0 ] && [ "$failed" -eq 0 ]
