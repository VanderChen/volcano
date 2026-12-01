#!/usr/bin/env bash
# run-traffic.sh <variant> : runs of 20 consecutive sessions on one scheduler cache, without and with the argument.
# 6 scenarios x 8 argument sets x 20 sessions = 960 sessions per process.
#   main     the pods a session binds run before the next one; without and with the unschedulable job cache; seeds 21, 22
#   binding  bound pods stay in the state Binding (the window before the pod update); seed 23
#   delete   an occupant pod is deleted after session 8; seed 24
#   base     e39182339 without the argument, the scenarios of main seed 21 (off path over 20 sessions)
#   churn    an occupant pod is deleted after every session (churn1), or deleted and back a session later (churn2); seed 26
#   forget   with the unschedulable job cache, whose records expire every 5 sessions (as after maxSkipDuration); seed 25
#   switch   the argument is switched off / on after session 8; restart of the scheduler before session 9; seed 21
# Argument sets (bit mask: 1 tie, 2 rank, 4 fit, 8 sg, 16 queue, 32 retry, 64 usable region):
#   G1 = rank; tie+rank; rank+fit; tie+rank+fit; tie+rank+fit+sg; tie+rank+fit+sg+queue; all six; all but the tie-break
#   G2 = rank+retry; tie+rank+retry; tie+rank+fit+retry; tie+rank+sg+retry; tie+rank+sg; rank+fit+sg; rank+fit+sg+queue; rank+fit+retry
# Family anti runs G1 with the usable region (each set + 64).
source "$(dirname "$0")/lib.sh"
variant=$1
log=$E/runs/traffic-$variant.txt
: >"$log"
G1=2,3,6,7,15,31,63,62
G1R=66,67,70,71,79,95,127,126
G2=34,35,39,43,11,14,30,38
masks_of() { # masks_of <family> <group>
    if [[ $2 == G2 ]]; then echo $G2; elif [[ $1 == anti ]]; then echo $G1R; else echo $G1; fi
}
run() { # run <tree> <arm> <family> <seed> <group> <skip> <cache> <tag> [extra...]
    local tree=$1 arm=$2 family=$3 seed=$4 group=$5 skip=$6 cache=$7 tag=$8
    shift 8
    "$E"/run-sessions.sh $tree $arm $family $seed "$(masks_of $family $group)" 20 6 REGR_BRIEF=1 REGR_CACHE=$cache REGR_SKIP=$skip \
        TAG=$tag-$group-c$cache-k$skip "$@" | tee -a "$log"
}
for family in tight sub kinds queue anti; do
    case $variant in
    main)
        for group in G1 G2; do for seed in 21 22; do for skip in 0 6 12 18 24; do for cache in 0 1; do for arm in off on; do
            run p5 $arm $family $seed $group $skip $cache tr REGR_RUN=1
        done; done; done; done; done ;;
    binding)
        for skip in 0 6 12; do for arm in off on; do
            run p5 $arm $family 23 G1 $skip 0 trbind
        done; done ;;
    delete)
        for skip in 0 6 12; do for cache in 0 1; do for arm in off on; do
            run p5 $arm $family 24 G1 $skip $cache trdel REGR_RUN=1 REGR_DELETE=8
        done; done; done ;;
    churn)
        for skip in 0 6 12 18; do for mode in 1 2; do for arm in off on; do
            run p5 $arm $family 26 G1 $skip 0 trchurn$mode REGR_RUN=1 REGR_CHURN=$mode
        done; done; done ;;
    forget)
        for skip in 0 6 12; do for arm in off on; do
            run p5 $arm $family 25 G1 $skip 1 trforget REGR_RUN=1 REGR_FORGET=5
        done; done ;;
    base)
        for skip in 0 6 12; do for cache in 0 1; do
            run base off $family 21 G1 $skip $cache tr REGR_RUN=1
        done; done ;;
    switch)
        for skip in 0 6 12; do for cache in 0 1; do
            run p5 on $family 21 G1 $skip $cache tronoff REGR_RUN=1 REGR_SWITCH=8
            run p5 off $family 21 G1 $skip $cache troffon REGR_RUN=1 REGR_SWITCH=8
            run p5 on $family 21 G1 $skip $cache trrestart REGR_RUN=1 REGR_RESTART=9
            run p5 off $family 21 G1 $skip $cache trrestart REGR_RUN=1 REGR_RESTART=9
        done; done ;;
    esac
done
