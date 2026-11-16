#!/usr/bin/env bash
# Usage: run.sh <up|dev> <log name> <go test -run regex>
# Runs probes through `go test -overlay`, so no file is written into the worktree.
set -euo pipefail
S="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
P="$(cd "$S/../../probes" && pwd)"
which="$1"; log="$2"; shift 2
if [ "$which" = up ]; then
  wt=/tmp/vc-r7-sc-up; dirs="common history prototype baseline-dra prototype-dra prototype-ext prototype2 prototype2-ext prototype3 prototype3-ext nomination nomination-proto budget"
else
  wt=/tmp/vc-r7-sc-dev; dirs="common history nomination nomination-proto prototype prototype2 relations-dev114"
fi
dest="$wt/pkg/scheduler/actions/allocate"
ov="$S/overlay-$which.json"
{
  echo '{"Replace":{'
  first=1
  for d in $dirs; do for f in "$P/$d"/*_test.go; do
    [ $first = 1 ] || echo ','; first=0
    printf '"%s/%s":"%s"' "$dest" "$(basename "$f")" "$f"
  done; done
  for f in "$S/$which"/*_test.go; do
    [ -e "$f" ] || continue
    echo ','; printf '"%s/%s":"%s"' "$dest" "$(basename "$f")" "$f"
  done
  echo '}}'
} > "$ov"
mkdir -p "$S/gotmp"
export GOTMPDIR="$S/gotmp" TMPDIR="$S/gotmp"
cd "$wt"
( ulimit -v 20000000; go test -overlay "$ov" ./pkg/scheduler/actions/allocate/ -count=1 -v "$@" ) > "$S/logs/$log" 2>&1 || echo "exit=$?" >> "$S/logs/$log"
tail -n 3 "$S/logs/$log"
