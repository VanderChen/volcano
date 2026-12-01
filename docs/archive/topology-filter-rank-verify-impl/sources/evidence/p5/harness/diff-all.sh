#!/usr/bin/env bash
# diff-all.sh <label>: the differential of the tip without and with the decision record (TestP5Differential), for the
# argument sets that rank the HyperNodes (tie+rank, tie+rank+fit, tie+rank+fit+sg, all), into out/<label>/.
# A scenario is four pairs of sessions: 120 scenarios in a process.
set -uo pipefail
root=${WORKSPACE}/.015-p5-scratch
label=$1
out=$root/out/$label
mkdir -p "$out"
run() { # name seed total env...
    local name=$1 seed=$2 total=$3; shift 3
    $root/scripts/run-chunks.sh tip TestP5Differential "$out/diff-$name-seed$seed.txt" "$seed" "$total" 120 P5_KEYSETS=1,3,4,5 "$@"
    echo "diff-$name-seed$seed: exit $?"
    rm -f "$out"/diff-$name-seed$seed.txt.dump.*
}
retry=subJobOrderRetryEnable
for seed in 1 2; do run single "$seed" 480 P5_JOBS=1 P5_TERMINATING=1; done
run multi 11 480 P5_JOBS=3 P5_TERMINATING=1
run strict 21 240 P5_JOBS=1 P5_TERMINATING=1 P5_STRICT=1
run noterminating 31 240 P5_JOBS=1 P5_TERMINATING=0
run priority 41 240 P5_JOBS=2 P5_TERMINATING=1 P5_PRIORITY=1
run retry-single 51 480 P5_JOBS=1 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry
run retry-multi 52 240 P5_JOBS=3 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry
run retry-strict 53 240 P5_JOBS=1 P5_TERMINATING=1 P5_STRICT=1 P5_EXTRA_KEYS=$retry
run retry-priority 54 240 P5_JOBS=2 P5_TERMINATING=1 P5_PRIORITY=1 P5_EXTRA_KEYS=$retry
