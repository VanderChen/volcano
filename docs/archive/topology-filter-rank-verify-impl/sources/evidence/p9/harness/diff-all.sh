#!/usr/bin/env bash
# diff-all.sh <label>: the on/off differentials on bin/allocate-$P9_TREE.test (default tip), into out/<label>/.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
label=$1
out=$root/out/$label
mkdir -p "$out"
run() { # name seed env...
    local name=$1 seed=$2; shift 2
    "$root/scripts/run-chunks.sh" "$root/bin/allocate-${P9_TREE:-tip}.test" TestP9Differential "$out/diff-$name-seed$seed.txt" "$seed" 800 80 "$@"
    echo "diff-$name-seed$seed: exit $?"
}
for seed in 1 2 3 4 5; do run single "$seed" P9_JOBS=1 P9_TERMINATING=1; done
for seed in 11 12 13; do run multi "$seed" P9_JOBS=3 P9_TERMINATING=1; done
for seed in 21 22 23; do run strict "$seed" P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1; done
run noterminating 31 P9_JOBS=1 P9_TERMINATING=0
# With the priority plugin ordering the subJobs, pods of different priority among the SubGroups, and half of the
# SubGroups with a pod more than they are placed with (Finding 1 of the code review).
for seed in 41 42; do run priority "$seed" P9_JOBS=1 P9_TERMINATING=1 P9_PRIORITY=1; done
run prioritymulti 43 P9_JOBS=3 P9_TERMINATING=1 P9_PRIORITY=1
