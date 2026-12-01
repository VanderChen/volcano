#!/usr/bin/env bash
# Usage: run_probe015.sh <base|proto> <label> <go test -run regex> [ENV=VALUE ...]
# Runs probes of issue 015 in a throwaway worktree WITHOUT writing into it: the probe files and the
# harness of issue 004 (probes/common) are added to pkg/scheduler/actions/allocate with `go test -overlay`.
#   base : probes/ + 004 probes/common
#   proto: the same + probes-proto/
#   both : + 004 probe dirs listed in $EXTRA_004_DIRS and single files listed in $EXTRA_FILES (comma separated)
# Log: ../logs/<label>.log. Memory is capped (the 004 harness leaks about 1 MB per session).
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
scratch=${WORKSPACE}/.015-beh-scratch
p004=${WORKSPACE}/issues/features/004-topology-scheduling-refactor-reexamination-IP/probes
which="$1"; label="$2"; run="$3"; shift 3
wt="$scratch/$which"
dest="$wt/pkg/scheduler/actions/allocate"
dirs=("$p004/common" "$here/../probes")
[ "$which" = proto ] && dirs+=("$here/../probes-proto")
IFS=',' read -r -a extra <<< "${EXTRA_004_DIRS:-}"
for d in "${extra[@]}"; do [ -n "$d" ] && dirs+=("$p004/$d"); done
IFS="," read -r -a extra_files <<< "${EXTRA_FILES:-}"
overlay="$scratch/overlay-$label.json"
{
  echo '{"Replace":{'
  first=1
  for d in "${dirs[@]}"; do
    for f in "$d"/*_test.go; do
      [ -e "$f" ] || continue
      [ $first -eq 1 ] || echo ','
      first=0
      printf '"%s":"%s"' "$dest/$(basename "$f")" "$f"
    done
  done
  for f in "${extra_files[@]}"; do [ -n "$f" ] && { [ $first -eq 1 ] || echo ","; first=0; printf "\"%s\":\"%s\"" "$dest/$(basename "$f")" "$f"; }; done
  echo "}}"
} > "$overlay"
log="$here/../logs/$label.log"
{
  echo "# label=$label worktree=$wt commit=$(git -C "$wt" rev-parse HEAD) dirty=$(git -C "$wt" status --short | wc -l)"
  echo "# env: ${*:-<none>}"
  echo "# overlay dirs: ${dirs[*]}"
  echo "# overlay extra files: ${EXTRA_FILES:-<none>}"
  echo "# cmd: go test -overlay <json> ./pkg/scheduler/actions/allocate/ -count=1 -run '$run' -v ${GOTEST_EXTRA:-}"
  echo "# start: $(date -u +%FT%TZ)"
} > "$log"
cd "$wt"
( ulimit -v 40000000; env GOTMPDIR="$scratch/gotmp" TMPDIR="$scratch/tmp" "$@" go test -overlay "$overlay" ./pkg/scheduler/actions/allocate/ -count=1 -run "$run" -v ${GOTEST_EXTRA:-} ) >> "$log" 2>&1
rc=$?
echo "# end: $(date -u +%FT%TZ) exit=$rc" >> "$log"
rm -f "$overlay"
exit $rc
