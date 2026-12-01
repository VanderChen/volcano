#!/usr/bin/env bash
# run-cost.sh: counts (no time) for pending jobs with many candidate HyperNodes, without and with the argument,
# on e39182339 and 9b972fccd: task attempts, heap objects and bytes allocated while the action runs, the heap a
# session leaves, and the log lines at verbosity 0, 3 (chart default) and 4.
# Construction (zz_p5regr_cases_test.go, regrCostScenario): 4 zones x 16 racks x 4 nodes = 64 racks; jobs of 4 pods
# of 4 CPUs that must share a rack; kinds verify (every rack is tried and fails), skip (no rack is tried),
# place (the last rack by name has room for two jobs). 5 consecutive sessions per argument set (tie+rank, tie+rank+fit).
source "$(dirname "$0")/lib.sh"
log=$E/runs/cost.txt
: >"$log"
export REGR_COST_ZONES=4 REGR_COST_RACKS=16 REGR_COST_NODES=4 REGR_COST_PODS=4
for kind in verify skip place; do
    for jobs in 1 20 200; do
        for v in 0 3 4; do
            for run in "base off" "p5 off" "p5 on"; do
                set -- $run
                REGR_COST_KIND=$kind REGR_COST_JOBS=$jobs "$E"/run-sessions.sh "$1" "$2" cost 1 3,7 5 1 REGR_ALLOCS=1 REGR_LOG=1 REGR_V=$v REGR_BRIEF=1 \
                    TAG=cost-$kind-j$jobs-v$v | tee -a "$log"
            done
        done
    done
done
