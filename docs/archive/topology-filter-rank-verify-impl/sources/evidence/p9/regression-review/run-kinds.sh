#!/usr/bin/env bash
# run-kinds.sh: the family in which SubGroups of one kind are common, for the
# trees that differ in it (P9c: every SubGroup a kind of its own; P9b: kinds),
# with and without the argument, and without it on 1a520955f.
source "$(dirname "$0")/lib.sh"
for seed in ${SEEDS:-1 2 3 4 5 6 7 8 9 10}; do
    "$E"/run-dump.sh base off kinds $seed
    for tree in p9a p9c p9b; do
        for arm in off on; do
            "$E"/run-dump.sh $tree $arm kinds $seed
        done
    done
done
