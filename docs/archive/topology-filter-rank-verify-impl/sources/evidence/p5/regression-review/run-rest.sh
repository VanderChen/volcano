#!/usr/bin/env bash
# run-rest.sh: everything after run-factorial.sh and run-traffic.sh main, one process after the other:
# rebuild, the cases with a later action that pipelines the job, the exported metric series, the old scheduler given the key,
# the warning over 20 sessions, then the traffic variants and the cost counts.
source "$(dirname "$0")/lib.sh"
build p5
build base
# the cases, a later action of the session pipelines the job the allocate action did not place (emulation)
for arm in off on; do "$E"/run-sessions.sh p5 $arm cases 1 3,7 1 15 REGR_PIPELINE=1 TAG=casespipe; done
# the series the registry exports
REGR_OUT=$S/out/metric-series-p5.jsonl run_test p5 'TestP5RegrMetricSeries$'
REGR_OUT=$S/out/metric-series-base.jsonl run_test base 'TestP5RegrMetricSeries$'
# e39182339 given the key (a rollback that leaves the key in the ConfigMap): against e39182339 without it
for arm in off on; do "$E"/run-sessions.sh base $arm tight 31 1,3,7,15,31,63,35,11 1 120 REGR_LOG=1 REGR_V=3 TAG=basekey; done
# the argument without hyperNodeRankVerifyEnable over 20 sessions: the warning is logged once
for arm in off on; do "$E"/run-sessions.sh p5 $arm tight 32 0,1,5,13,29,61,4,8 20 6 REGR_RUN=1 REGR_BRIEF=1 REGR_LOG=1 REGR_V=3 TAG=alone; done
for variant in churn forget delete binding base switch; do
    "$E"/run-traffic.sh $variant >/dev/null
    echo "traffic $variant: $(wc -l <"$E/runs/traffic-$variant.txt") processes, $(grep -c FAILED "$E/runs/traffic-$variant.txt" || true) failed"
done
"$E"/run-cost.sh >/dev/null
echo "cost: $(wc -l <"$E/runs/cost.txt") processes, $(grep -c FAILED "$E/runs/cost.txt" || true) failed"
