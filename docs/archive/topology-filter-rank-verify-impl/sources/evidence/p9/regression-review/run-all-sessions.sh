#!/usr/bin/env bash
# run-all-sessions.sh <tree>: the multi-session runs of one tree, one process after the other.
source "$(dirname "$0")/lib.sh"
tree=$1
for family in ${FAMILIES:-sub queue anti}; do
    for seed in ${SEEDS:-1 2}; do
        for delete in 0 2; do
            for arm in off on onoff; do
                "$E"/run-sessions.sh $tree $arm 0 $delete $family $seed
            done
        done
        for arm in off on; do
            "$E"/run-sessions.sh $tree $arm 1 2 $family $seed
        done
    done
done
