#!/usr/bin/env bash
# run-second-rest.sh: on the tips of 11:26 UTC (worktrees p9a2, p9c2, p9b2): multi-session runs, cache cases, cost
# constructions, the replay of kinds s8/79, and the checksums of the log without the argument at -v=3 (P9b tip).
source "$(dirname "$0")/lib.sh"
"$E"/run-all-sessions.sh p9b2
for tree in p9a2 p9c2 p9b2; do
    REGR_KEYSETS=0 REGR_CACHE=1 REGR_OUT=$E/runs/cache-cases-$tree.txt run_test $tree 'TestP9RegrCacheCases$'
    REGR_KEYSETS=0 REGR_CACHE=0 REGR_OUT=$E/runs/cache-cases-$tree-without-cache.txt run_test $tree 'TestP9RegrCacheCases$'
    REGR_KEYSETS=0,3 REGR_OUT=$E/runs/cost-$tree.md run_test $tree 'TestP9RegrCost$'
    echo "cases and cost $tree done"
done
REGR_KEYSETS=3 REGR_CACHE=1 REGR_OUT=$E/runs/cache-cases-p9b2-all.txt run_test p9b2 'TestP9RegrCacheCases$'
REGR_FAMILY=kinds REGR_SEED=8 REGR_SKIP=79 REGR_N=1 REGR_KEYSETS=0 REGR_RETRY=1 REGR_V=4 REGR_KEEP_LINES=1 REGR_OUT=$S/out/replay-kinds-s8-79-p9b2.json run_test p9b2 'TestP9RegrOffLogs$'
for family in sub queue anti kinds; do
    REGR_FAMILY=$family REGR_SEED=11 REGR_N=120 REGR_RETRY=0 REGR_V=3 REGR_OUT=$S/out/offlogs-p9b2-v3-$family.jsonl run_test p9b2 'TestP9RegrOffLogs$'
done
echo "off logs p9b2 done"
