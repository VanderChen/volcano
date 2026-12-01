#!/usr/bin/env bash
# run-flip.sh: the constructed worst case for the write traffic in a changing cluster, and the noise of the sets
# with ties at random.
# Construction (regrCostScenario, kind flip): 4 zones x 16 racks x 4 nodes; every rack lacks the room for one pod of
# the job by its resources; the pods select nodes that no rack has. REGR_COST_JOBS pending jobs of 4 pods of 4 CPUs
# that must share a rack. After every session one occupant pod is deleted (REGR_CHURN=1): its rack then holds the
# job by its resources, is tried and fails verification. 20 sessions, sets tie+rank and tie+rank+fit.
source "$(dirname "$0")/lib.sh"
build p5
log=$E/runs/flip.txt
: >"$log"
export REGR_COST_ZONES=4 REGR_COST_RACKS=16 REGR_COST_NODES=4 REGR_COST_PODS=4 REGR_COST_KIND=flip
for jobs in 1 20 100; do
    for arm in off on; do
        REGR_COST_JOBS=$jobs "$E"/run-sessions.sh p5 $arm cost 1 3,7 20 1 REGR_RUN=1 REGR_CHURN=1 REGR_BRIEF=1 TAG=flip-j$jobs | tee -a "$log"
        REGR_COST_JOBS=$jobs "$E"/run-sessions.sh p5 $arm cost 1 3,7 20 1 REGR_RUN=1 REGR_CHURN=2 REGR_BRIEF=1 TAG=flip2-j$jobs | tee -a "$log"
    done
done
# noise of the sets with ties at random: the arm without the argument a second time
unset REGR_COST_ZONES REGR_COST_RACKS REGR_COST_NODES REGR_COST_PODS REGR_COST_KIND
for family in tight sub; do
    for skip in 0 6 12 18 24; do
        "$E"/run-sessions.sh p5 off $family 21 2,3,6,7,15,31,63,62 20 6 REGR_BRIEF=1 REGR_CACHE=0 REGR_SKIP=$skip REGR_RUN=1 TAG=noise-G1-c0-k$skip | tee -a "$log"
    done
done
