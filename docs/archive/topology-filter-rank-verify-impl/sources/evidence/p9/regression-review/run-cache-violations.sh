#!/usr/bin/env bash
# run-cache-violations.sh: the runs of five WITH the unschedulable job cache again (P9b at 8a9fab394, worktree p9b2),
# to count the violations in every session; the first analysis listed them for one family and seed only.
source "$(dirname "$0")/lib.sh"
build p9b2
for family in sub queue anti; do
    for seed in 1 2; do
        for arm in off on; do
            "$E"/run-sessions.sh p9b2 $arm 1 2 $family $seed
        done
    done
done
