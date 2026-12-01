#!/usr/bin/env bash
# run-extra.sh: (1) the cache cases with every other argument on (argument set "all"), on 1a520955f and P9b;
# (2) the replay of the kinds scenario that P9b loses with pods of one size, with every log line of the retry;
# (3) the checksums of what the action logs without the argument, 1a520955f (twice) against P9b, at -v=4 and -v=3.
source "$(dirname "$0")/lib.sh"
for tree in base p9b; do
    REGR_KEYSETS=3 REGR_CACHE=1 REGR_OUT=$E/runs/cache-cases-$tree-all.txt run_test $tree 'TestP9RegrCacheCases$'
done
for tree in p9c p9b; do
    REGR_FAMILY=kinds REGR_SEED=8 REGR_SKIP=79 REGR_N=1 REGR_KEYSETS=0 REGR_RETRY=1 REGR_V=4 REGR_KEEP_LINES=1 REGR_OUT=$S/out/replay-kinds-s8-79-$tree.json run_test $tree 'TestP9RegrOffLogs$'
done
for v in 4 3; do
    for family in sub queue anti kinds; do
        for run in base base-again p9b; do
            tree=${run%-again}
            REGR_FAMILY=$family REGR_SEED=11 REGR_N=120 REGR_RETRY=0 REGR_V=$v REGR_OUT=$S/out/offlogs-$run-v$v-$family.jsonl run_test $tree 'TestP9RegrOffLogs$'
        done
        echo "off logs -v=$v $family: base $(sha256sum <$S/out/offlogs-base-v$v-$family.jsonl | cut -c1-16) again $(sha256sum <$S/out/offlogs-base-again-v$v-$family.jsonl | cut -c1-16) p9b $(sha256sum <$S/out/offlogs-p9b-v$v-$family.jsonl | cut -c1-16)"
    done
done
