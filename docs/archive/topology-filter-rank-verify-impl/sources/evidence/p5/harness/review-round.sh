#!/usr/bin/env bash
# review-round.sh <tip>: everything that is rerun on the tip of the review round after the gates, one step after the
# other: extra gates, forced-on suites, the two differentials against the base, the mutation list.
# (post-rebase.sh with the tip as an argument, the label of the dumps, and the build cache of the mutation run in the
# scratch directory instead of /var/tmp.)
set -uo pipefail
root=${WORKSPACE}/.015-p5-scratch
T=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
E=$T/evidence/p5
base=e39182339 tip=$1
export VC015_GOCACHE_DIR=$root/tmp
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR=$root/tmp
cap() { systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 1800 "$@"; }
quiet() {
    local limit=$(( $(nproc) * 85 / 100 )) load
    while :; do
        load="$(cut -d' ' -f1 /proc/loadavg)"
        if (( ${load%.*} < limit )) && (( $(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo) )); then return 0; fi
        echo "load average ${load} or available memory below 15%; waiting"; sleep 60
    done
}
step() { quiet; echo "=== $(date -u +%H:%M:%S) $*"; }

step extra gates
$root/scripts/extra-gates.sh $root/gates $base $tip $E/gates-p5-extra.log; echo "exit $?"

step forced-on suites
git -C $root/gates checkout -q --detach $tip
forced() {
    local name=$1 fields=$2 log=$E/suite-forced-p5-$1.log
    quiet
    { echo "# forced: searchOptions{$fields} on $tip; go test -count=1 ./pkg/scheduler/..."
      VC015_MEMORY_MAX=16G timeout 2400 $T/tools/go-test-with-options.sh $root/gates "$fields" -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^\s*(--- FAIL|FAIL|ok|panic)'; } > $log
    echo "$name: $(grep -c '^ok' $log) ok, $(grep -c '^FAIL\s' $log) packages FAIL, $(grep -c -- '--- FAIL' $log) failing tests and subtests"
}
all='deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true, queueNodeFilter: true, orderRetry: true'
forced 1 'deterministicTieBreak: true, rankVerify: true, decisionRecord: true'
forced 1-without-record 'deterministicTieBreak: true, rankVerify: true'
forced 2 "$all, decisionRecord: true"
forced 2-without-record "$all"

step harness binaries
rm -f $root/bin/allocate-base.test $root/bin/allocate-tip.test
git -C $root/base checkout -q --detach $base && cp $E/harness/zz_p5_gen_test.go $root/base/pkg/scheduler/actions/allocate/
git -C $root/tip checkout -q --detach $tip && cp $E/harness/zz_p5_gen_test.go $E/harness/zz_p5_diff_test.go $root/tip/pkg/scheduler/actions/allocate/
(cd $root/base && cap go test -c -o $root/bin/allocate-base.test ./pkg/scheduler/actions/allocate/); rc=$?; echo "base $(git -C $root/base rev-parse --short HEAD): exit $rc"
(cd $root/tip && cap go test -c -o $root/bin/allocate-tip.test ./pkg/scheduler/actions/allocate/); rc=$?; echo "tip $(git -C $root/tip rev-parse --short HEAD): exit $rc"
ls -la $root/bin

if [[ -x $root/bin/allocate-base.test && -x $root/bin/allocate-tip.test ]]; then
    step off-path differential
    rm -rf $root/out/review
    $root/scripts/off-dump.sh review > $root/out/off-dump-review.stdout 2>&1; echo "exit $?"
    step on/off differential
    $root/scripts/diff-all.sh review > $root/out/diff-all-review.stdout 2>&1; echo "exit $?"
fi

step mutation list
# P5_MUTATION_LIST and P5_MUTATION_LOG name another list and log: the rows that are rerun after a change.
git -C $root/mut checkout -q --detach $tip
timeout 9000 uv run --no-project python $T/tools/mutation-check.py $root/mut ${P5_MUTATION_LIST:-$E/mutations-p5.json} \
    'TestParseArgs|TestAllocateForJobFitErrors|TestAllocateRankVerifySubGroupJobFitErrors|TestLayerVerdicts|TestSearchSummary|TestAllocateDecisionRecord' > ${P5_MUTATION_LOG:-$E/mutation-check-p5.log} 2>&1
echo "exit $?"
git -C $root/mut status --short
step done
