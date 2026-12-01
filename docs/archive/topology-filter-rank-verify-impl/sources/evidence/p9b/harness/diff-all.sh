#!/usr/bin/env bash
# diff-all.sh <label>: the on/off differentials on bin/allocate-$P9_TREE.test (default tip), into out/<label>/.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
label=$1
out=$root/out/$label
mkdir -p "$out"
run() { # name seed env...
    local name=$1 seed=$2; shift 2
    # P9_RUNS=<regex> runs only the runs whose "<name>-<seed>" matches it.
    if [[ -n "${P9_RUNS:-}" && ! "$name-$seed" =~ $P9_RUNS ]]; then return; fi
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
# Jobs of which the first SubGroup is nominated to a node.
if [[ -n "${P9_WITH_NOMINATED:-}" ]]; then
    run nominated 61 P9_JOBS=1 P9_TERMINATING=1 P9_NOMINATED=1
    run nominatedmulti 62 P9_JOBS=3 P9_TERMINATING=1 P9_NOMINATED=1
fi
# Scenarios in which SubGroups of one kind and ties among the nodes are common (for the kinds of P9b).
if [[ -n "${P9_WITH_KINDS:-}" ]]; then
    for seed in 51 52; do run kinds "$seed" P9_JOBS=1 P9_TERMINATING=1 P9_KINDS_FAMILY=1; done
    run kindsstrict 53 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1 P9_KINDS_FAMILY=1
    run kindsmulti 54 P9_JOBS=3 P9_TERMINATING=1 P9_KINDS_FAMILY=1
    run mixed 55 P9_JOBS=1 P9_TERMINATING=1 P9_KINDS_FAMILY=2
    run mixedstrict 56 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1 P9_KINDS_FAMILY=2
    run mixedmulti 57 P9_JOBS=3 P9_TERMINATING=1 P9_KINDS_FAMILY=2
fi
