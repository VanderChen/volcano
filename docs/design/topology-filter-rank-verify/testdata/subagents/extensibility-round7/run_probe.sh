#!/usr/bin/env bash
# Runs the round-7 extensibility probes against the main prototype worktree
# without writing into it: test files (and, with TWEAK=1, the tweaked product
# files) are supplied through `go test -overlay`.
#   usage: run_probe.sh '<-run regex>' <logfile> [TWEAK=1]
set -euo pipefail
S="$(cd "$(dirname "$0")" && pwd)"
T="$(cd "$S/../.." && pwd)"
WT=/tmp/vc-r7-ex-up
PKG=$WT/pkg/scheduler/actions/allocate
RUN="$1"; LOG="$2"; TWEAK="${3:-}"
OVERLAY=$S/overlay.json
mkdir -p "$S/gotmp" "$S/tmp" "$S/logs"
{
  echo '{"Replace":{'
  echo "\"$PKG/zz_probe_harness_test.go\":\"$T/probes/common/zz_probe_harness_test.go\","
  echo "\"$PKG/zz_probe_baseline_test.go\":\"$T/probes/common/zz_probe_baseline_test.go\","
  if [ "$TWEAK" = "TWEAK=1" ]; then
    echo "\"$PKG/zz_probe_ext_r7_tweak_test.go\":\"$S/zz_probe_ext_r7_tweak_test.go\","
    for f in $(cd "$S/overlay" && find . -name '*.go' | sed 's#^\./##'); do
      echo "\"$WT/$f\":\"$S/overlay/$f\","
    done
  fi
  echo "\"$PKG/zz_probe_ext_r7_test.go\":\"$S/zz_probe_ext_r7_test.go\""
  echo '}}'
} > "$OVERLAY"
export GOTMPDIR=$S/gotmp TMPDIR=$S/tmp
[ "$TWEAK" = "TWEAK=1" ] && export EXT_R7_TWEAK=1
cd "$WT"
(ulimit -v 20000000; go test -overlay "$OVERLAY" ./pkg/scheduler/actions/allocate/ -run "$RUN" -count=1 -v 2>&1) | grep -v '^I[0-9]\{4\}\|^E[0-9]\{4\}\|^W[0-9]\{4\}' > "$LOG" || true
tail -n 5 "$LOG"
