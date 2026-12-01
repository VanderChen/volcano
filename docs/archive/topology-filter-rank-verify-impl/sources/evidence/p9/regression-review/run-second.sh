#!/usr/bin/env bash
# run-second.sh: the runs on the tips of 11:26 UTC (worktrees p9a2, p9c2, p9b2): single-session dumps of the
# families sub, queue, anti (seeds 1-5) and kinds (seeds 1-10), with and without the argument.
source "$(dirname "$0")/lib.sh"
for family in sub queue anti kinds; do
    seeds="1 2 3 4 5"; [[ $family == kinds ]] && seeds="1 2 3 4 5 6 7 8 9 10"
    for seed in $seeds; do
        for tree in p9a2 p9c2 p9b2; do
            for arm in off on; do
                "$E"/run-dump.sh $tree $arm $family $seed
            done
        done
    done
done
