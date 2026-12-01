#!/usr/bin/env bash
# run-factorial.sh: single sessions, every scenario under every set of the six other action arguments (64 sets),
# on e39182339 without the argument and on 9b972fccd without and with it; logs at verbosity 3 summarised.
# 15 scenarios x 64 sets = 960 sessions per process. Family anti also with the plugin argument of the usable region.
# Then the sets with hyperNodeRankVerifyEnable and deterministicTieBreakEnable in more scenarios (120 x 8 sets).
source "$(dirname "$0")/lib.sh"
log=$E/runs/factorial.txt
: >"$log"
for family in sub queue anti kinds tight; do
    for seed in 1 2 3 4; do
        for run in "base off" "p5 off" "p5 on"; do
            set -- $run
            "$E"/run-sessions.sh "$1" "$2" $family $seed all6 1 15 REGR_LOG=1 REGR_V=3 TAG=fact | tee -a "$log"
        done
    done
done
region=$(seq -s, 64 127)
for seed in 5 6; do
    for run in "base off" "p5 off" "p5 on"; do
        set -- $run
        "$E"/run-sessions.sh "$1" "$2" anti $seed "$region" 1 15 REGR_LOG=1 REGR_V=3 TAG=factreg | tee -a "$log"
    done
done
for family in sub queue anti kinds tight; do
    for seed in 11 12; do
        masks=3,7,15,31,63,35,11,23
        [[ $family == anti ]] && masks=67,71,79,95,127,99,75,87
        for run in "base off" "p5 off" "p5 on"; do
            set -- $run
            "$E"/run-sessions.sh "$1" "$2" $family $seed $masks 1 120 REGR_LOG=1 REGR_V=3 TAG=key | tee -a "$log"
        done
    done
done
