#!/usr/bin/env bash
# run-sessions.sh <tree> <off|on|onoff> <cache 0|1> <delete after session n|0> <family> <seed> [scenarios=90]
# Consecutive sessions on one scheduler cache: <scenarios> x 2 argument sets (tie; all) x 5 sessions = 900 sessions per process.
source "$(dirname "$0")/lib.sh"
tree=$1 arm=$2 cache=$3 delete=$4 family=$5 seed=$6 n=${7:-90}
out=$S/out/sess-$tree-$arm-c$cache-d$delete-$family-s$seed.jsonl
REGR_FAMILY=$family REGR_SEED=$seed REGR_N=$n REGR_ARM=$arm REGR_CACHE=$cache REGR_DELETE=$delete REGR_SESSIONS=5 REGR_KEYSETS=0,3 REGR_OUT=$out \
    run_test "$tree" 'TestP9RegrSessions$'
echo "$tree $arm cache=$cache delete=$delete $family seed=$seed: $(wc -l <"$out") sessions"
