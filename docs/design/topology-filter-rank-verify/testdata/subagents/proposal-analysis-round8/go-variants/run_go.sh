#!/usr/bin/env bash
# Usage: run_go.sh <prototype worktree> <test name> [log file]
# Runs one round-8 analyst probe against the prototype without writing into the worktree:
# the variant of scope_repair.go and all probe files are supplied through `go test -overlay`.
# Go's temporary files go to ./gotmp (removed afterwards), not to /tmp.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
worktree="$1"; name="$2"; log="${3:-/dev/stdout}"
case "$log" in /*) ;; *) log="$PWD/$log" ;; esac
task="$(cd "$here/../../.." && pwd)"
# make_variants.py must have been run once before (it writes scope_repair.go and overlay.json).
[ -f "$here/overlay.json" ] || (cd "$here" && uv run --no-project python make_variants.py "$worktree" "$task" >/dev/null)
tmp="$here/gotmp-$name"
mkdir -p "$tmp"
trap 'rm -rf "$tmp"' EXIT
ulimit -v 32000000
cd "$worktree"
GOTMPDIR="$tmp" TMPDIR="$tmp" GOFLAGS=-buildvcs=false go test -overlay "$here/overlay.json" ./pkg/scheduler/actions/allocate/ \
  -count=1 -run "^${name}\$" -v -timeout 60m > "$log" 2>&1
