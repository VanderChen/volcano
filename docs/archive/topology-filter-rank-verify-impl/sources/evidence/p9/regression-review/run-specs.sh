#!/usr/bin/env bash
# run-specs.sh <family> <seed> [scenarios=240]: writes the scenarios themselves (no session is run).
source "$(dirname "$0")/lib.sh"
family=$1 seed=$2 n=${3:-240}
REGR_FAMILY=$family REGR_SEED=$seed REGR_N=$n REGR_OUT=$S/out/specs-$family-s$seed.jsonl run_test base 'TestP9RegrScenarios$'
