#!/usr/bin/env bash
# usage: run_r7.sh <up0|up> <label> <test-regex> [ENV=VAL ...]
# Copies probes/common + the round-7 probe into the worktree, runs one test
# process under ulimit, deletes exactly the copied files.
set -u
HERE="$(cd "$(dirname "$0")" && pwd)"
T="$(cd "$HERE/../.." && pwd)"
WT="/tmp/vc-r7-bh-$1"; LABEL="$2"; RE="$3"; shift 3
DST="$WT/pkg/scheduler/actions/allocate"
FILES=("$T/probes/common/zz_probe_harness_test.go" "$T/probes/common/zz_probe_baseline_test.go" "$HERE/zz_probe_r7_behavior_test.go")
COPIED=()
for f in "${FILES[@]}"; do cp "$f" "$DST/"; COPIED+=("$DST/$(basename "$f")"); done
mkdir -p "$HERE/logs" "$HERE/gotmp"
LOG="$HERE/logs/$LABEL.log"
( cd "$WT" && ulimit -v 20000000 && env GOTMPDIR="$HERE/gotmp" "$@" go test ./pkg/scheduler/actions/allocate/ -run "$RE" -count=1 -v 2>&1 ) | grep -v '^I1\|^E1\|^W1' > "$LOG"
echo "exit=${PIPESTATUS[0]}" >> "$LOG"
for f in "${COPIED[@]}"; do rm -f "$f"; done
grep -E '^\s+zz_probe_r7|^(=== RUN|--- |PASS|FAIL|ok|exit=)|\.go:[0-9]+:' "$LOG" | grep -v '=== RUN' | cut -c1-1500
