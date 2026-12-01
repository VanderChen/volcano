#!/usr/bin/env bash
# run-dump.sh <tree> <off|on> <family> <seed> [scenarios=240]
# One process: <scenarios> x 4 argument sets = at most 960 sessions.
source "$(dirname "$0")/lib.sh"
tree=$1 arm=$2 family=$3 seed=$4 n=${5:-240}
retry=0; [[ $arm == on ]] && retry=1
out=$S/out/dump-$tree-$arm-$family-s$seed.jsonl
REGR_FAMILY=$family REGR_SEED=$seed REGR_N=$n REGR_RETRY=$retry REGR_OUT=$out run_test "$tree" 'TestP9RegrDump$'
echo "$tree $arm $family seed=$seed: $(wc -l <"$out") sessions, $(sha256sum "$out" | cut -c1-16)"
