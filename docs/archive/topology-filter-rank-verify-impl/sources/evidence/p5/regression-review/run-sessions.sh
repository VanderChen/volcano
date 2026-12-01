#!/usr/bin/env bash
# run-sessions.sh <tree> <arm off|on> <family> <seed> <masks> <sessions> <scenarios> [name=value ...]
# One process: <scenarios> x <number of masks> x <sessions> must stay <= 960.
# Extra name=value pairs are passed as environment (REGR_CACHE=1, REGR_RUN=1, REGR_SWITCH=n,
# REGR_RESTART=n, REGR_DELETE=n, REGR_LOG=1, REGR_V=3, REGR_SKIP=n, TAG=text for the file name).
source "$(dirname "$0")/lib.sh"
tree=$1 arm=$2 family=$3 seed=$4 masks=$5 sessions=$6 n=$7
shift 7
TAG=""
for pair in "$@"; do export "$pair"; done
out=$S/out/sess-$tree-$arm-$family-s$seed${TAG:+-$TAG}.jsonl
REGR_FAMILY=$family REGR_SEED=$seed REGR_N=$n REGR_ARM=$arm REGR_MASKS=$masks REGR_SESSIONS=$sessions REGR_OUT=$out \
    run_test "$tree" 'TestP5RegrSessions$'
echo "$tree $arm $family seed=$seed masks=$masks sessions=$sessions ${TAG}: $(wc -l <"$out") sessions, $(sha256sum "$out" | cut -c1-16)"
