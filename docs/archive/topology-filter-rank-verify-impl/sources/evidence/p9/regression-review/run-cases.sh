#!/usr/bin/env bash
# run-cases.sh: the hand-made cases for the unschedulable job cache on every tree (argument set tie), and the
# cost constructions on the P9 trees (argument sets tie and all). Outputs are small and kept in runs/.
source "$(dirname "$0")/lib.sh"
for tree in base p9a p9c p9b; do
    REGR_KEYSETS=0 REGR_CACHE=1 REGR_OUT=$E/runs/cache-cases-$tree.txt run_test $tree 'TestP9RegrCacheCases$'
    REGR_KEYSETS=0 REGR_CACHE=0 REGR_OUT=$E/runs/cache-cases-$tree-without-cache.txt run_test $tree 'TestP9RegrCacheCases$'
    echo "cache cases $tree done"
done
for tree in p9a p9c p9b; do
    REGR_KEYSETS=0,3 REGR_OUT=$E/runs/cost-$tree.md run_test $tree 'TestP9RegrCost$'
    echo "cost $tree done"
done
