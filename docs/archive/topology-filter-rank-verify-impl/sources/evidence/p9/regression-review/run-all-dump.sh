#!/usr/bin/env bash
# run-all-dump.sh: the single-session dumps of every tree and arm, one process
# after the other. 3 families x 5 seeds x 240 scenarios x 4 argument sets =
# 14,400 sessions per tree and arm, 960 per process.
source "$(dirname "$0")/lib.sh"
for family in sub queue anti; do
    for seed in 1 2 3 4 5; do
        for tree in base p9a p9c p9b; do
            for arm in off on; do
                "$E"/run-dump.sh $tree $arm $family $seed
            done
        done
    done
done
