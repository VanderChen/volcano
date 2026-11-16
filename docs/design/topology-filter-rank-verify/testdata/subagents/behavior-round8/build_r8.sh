#!/usr/bin/env bash
# Usage: build_r8.sh <output-binary> [replacement-of-scope_repair.go]
#
# Builds the allocate test binary of a worktree with probe files added through
# `go test -overlay`. Nothing is written into the worktree, so several builds
# and runs can go on side by side.
#
#   VC_R8_WORKTREE  worktree (default /tmp/vc-r8-bh, the round-8 prototype)
#   VC_R8_DIRS      probe directories under ../../probes (default: all the
#                   round-8 prototype needs)
#   VC_R8_EXTRA     directories with the probes of this analysis, relative to
#                   this folder (default "probes")
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
probes="$(cd "$here/../../probes" && pwd)"
worktree="${VC_R8_WORKTREE:-/tmp/vc-r8-bh}"
dirs="${VC_R8_DIRS:-common history prototype prototype2 prototype2-ext prototype3 termination}"
extra="${VC_R8_EXTRA:-probes}"
pkg="$worktree/pkg/scheduler/actions/allocate"
out="$1"
replace="${2:-}"

mkdir -p "$here/gotmp"
overlay="$here/gotmp/overlay-$$.json"
{
  printf '{"Replace":{'
  first=1
  for dir in $dirs; do
    for f in "$probes/$dir"/*_test.go; do
      [ -e "$f" ] || continue
      [ $first -eq 1 ] || printf ','
      first=0
      printf '"%s":"%s"' "$pkg/$(basename "$f")" "$f"
    done
  done
  for dir in $extra; do
    for f in "$here/$dir"/*_test.go; do
      [ -e "$f" ] || continue
      printf ',"%s":"%s"' "$pkg/$(basename "$f")" "$f"
    done
  done
  if [ -n "$replace" ]; then
    printf ',"%s":"%s"' "$pkg/scope_repair.go" "$replace"
  fi
  printf '}}\n'
} > "$overlay"

cd "$worktree"
GOTMPDIR="$here/gotmp" GOFLAGS=-buildvcs=false go test -c -overlay "$overlay" -o "$out" ./pkg/scheduler/actions/allocate/
rm -f "$overlay"
