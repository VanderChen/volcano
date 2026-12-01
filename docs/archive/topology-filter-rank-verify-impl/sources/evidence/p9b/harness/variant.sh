#!/usr/bin/env bash
# variant.sh: the experiment G2 (scratch only, nothing committed): the rule of P9b with a bisection of the sizes between
# the last size and the doubled one when a doubled promoted set ends the retry (variant/order_retry.go).
# Measured on the analyst's family 'kinds' (two policies with the same pods per job; 10 seeds x 240 scenarios x 4
# argument sets) for P9c, P9b and the variant, and on the implementer's families (variant against P9b).
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
task=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
E=$task/evidence/p9/regression-review
P9C=c3bef561a P9B=e39182339
A=pkg/scheduler/actions/allocate
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR=$root/tmp
capped() { systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 1500 "$@"; }
step() { echo "== $(date -u +%H:%M:%S) $*"; }
W=$root/tip
out=$root/out/variant
mkdir -p "$out"
clean() { rm -f $W/$A/zz_*_test.go; git -C $W checkout -q -- . ; }
build() { # <commit> <variant: yes|no> <harness: regr|p9> <binary>
    clean
    git -C $W checkout -q --detach "$1" || exit 2
    [[ $2 == yes ]] && cp $root/variant/order_retry.go $W/$A/order_retry.go
    if [[ $3 == regr ]]; then cp $E/zz_p9regr_test.go $E/zz_p9regr_cases_test.go $W/$A/; else cp $root/harness/zz_p9_gen_test.go $root/harness/zz_p9_diff_test.go $W/$A/; fi
    (cd $W && capped go test -c -o "$root/bin/$4" ./$A/) || { echo "build of $4 failed"; exit 2; }
}
step "the retry tests of P9b with the variant (which rows change)"
clean; git -C $W checkout -q --detach $P9B; cp $root/variant/order_retry.go $W/$A/order_retry.go
(cd $W && capped go test -count=1 -run 'TestAllocateOrderRetry' ./$A/ 2>&1 | grep -E '^(ok|FAIL|---|    ---|        ---)' | head -60) > "$out/unit-tests-variant.txt"
cat "$out/unit-tests-variant.txt" | head -30
step "builds"
build $P9C no regr regr-p9c.test
build $P9B no regr regr-p9b.test
build $P9B yes regr regr-variant.test
build $P9B yes p9 allocate-bisect.test
clean; git -C $W checkout -q --detach $P9B
ln -sfn tip $root/bisect
step "the analyst's family kinds: specs, then P9c, P9b and the variant with the argument"
cd $W/$A
for seed in 1 2 3 4 5 6 7 8 9 10; do
    REGR_FAMILY=kinds REGR_SEED=$seed REGR_N=240 REGR_OUT=$out/specs-kinds-s$seed.jsonl capped $root/bin/regr-p9b.test -test.run 'TestP9RegrScenarios$' > $out/last.log 2>&1 || echo "specs seed $seed failed"
    for tree in p9c p9b variant; do
        REGR_FAMILY=kinds REGR_SEED=$seed REGR_N=240 REGR_RETRY=1 REGR_OUT=$out/dump-$tree-on-kinds-s$seed.jsonl capped $root/bin/regr-$tree.test -test.run 'TestP9RegrDump$' > $out/last.log 2>&1 || echo "dump $tree seed $seed failed"
    done
    echo "seed $seed: $(wc -l < $out/dump-p9c-on-kinds-s$seed.jsonl) / $(wc -l < $out/dump-p9b-on-kinds-s$seed.jsonl) / $(wc -l < $out/dump-variant-on-kinds-s$seed.jsonl) sessions"
done
step "done with the analyst's family"
step "the implementer's families: the variant against P9b (retry on in both)"
cd $root
P9_WITH_KINDS=1 P9_WITH_NOMINATED=1 scripts/retry-dump.sh variant-vs-p9b p9b bisect > out/variant-vs-p9b.log 2>&1
grep -c 'identical' out/variant-vs-p9b/retry-dump-summary.txt; grep -c 'DIFFERENT' out/variant-vs-p9b/retry-dump-summary.txt
clean; git -C $W checkout -q --detach $P9B
step "done"
