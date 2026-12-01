#!/usr/bin/env bash
# run-restart.sh: as run-sessions.sh for P9b, with a scheduler restart before every session but the first
# (new action, new unschedulable job cache), into <scratch>/out-restart/.
source "$(dirname "$0")/lib.sh"
mkdir -p $S/out-restart
build p9b
for family in sub queue anti; do
    for arm in off on onoff; do
        out=$S/out-restart/sess-p9b-$arm-c0-d0-$family-s3.jsonl
        REGR_RESTART=1 REGR_FAMILY=$family REGR_SEED=3 REGR_N=90 REGR_ARM=$arm REGR_CACHE=0 REGR_DELETE=0 REGR_SESSIONS=5 REGR_KEYSETS=0,3 REGR_OUT=$out run_test p9b 'TestP9RegrSessions$'
        echo "restart p9b $arm $family: $(wc -l <"$out") sessions"
    done
done
