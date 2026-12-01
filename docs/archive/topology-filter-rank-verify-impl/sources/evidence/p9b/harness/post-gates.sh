#!/usr/bin/env bash
# post-gates.sh: what is rerun on the final trees besides the gates, one heavy job after the other:
# the off-path dumps, the complete retry-dumps P9c against P9a and P9b against P9c, the mutation rows of the changed lines.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
task=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
export TMPDIR=$root/tmp VC015_MEMORY_MAX=16G
P9A=188a426f9 P9C=c3bef561a P9B=e39182339
step() { echo "== $(date -u +%H:%M:%S) $*"; }
cd "$root"
# the harness runs in the worktrees the symlinks p9a, p9b (gates) and prechecks (tip) point to
git -C gates checkout -q --detach $P9B
rm -f tip/pkg/scheduler/actions/allocate/zz_*_test.go; git -C tip checkout -q -- .; git -C tip checkout -q --detach $P9C
for tree in p9a prechecks p9b; do
    step "off-path base vs $tree"
    rm -rf out/s4-off-$tree
    P9_WITH_KINDS=1 scripts/off-dump.sh s4-off-$tree base $tree > out/s4-off-$tree.log 2>&1
    echo "   identical chunks: $(grep -c ': identical' out/s4-off-$tree/off-dump-summary.txt), different: $(grep -c 'DIFFERENT' out/s4-off-$tree/off-dump-summary.txt)"
done
step "retry-dump p9a vs prechecks, all families"
rm -rf out/s4-p9c-vs-p9a
P9_WITH_NOMINATED=1 scripts/retry-dump.sh s4-p9c-vs-p9a p9a prechecks > out/s4-p9c-vs-p9a.log 2>&1
echo "   identical: $(grep -c 'identical' out/s4-p9c-vs-p9a/retry-dump-summary.txt), different: $(grep -c 'DIFFERENT' out/s4-p9c-vs-p9a/retry-dump-summary.txt)"
step "retry-dump prechecks vs p9b, all families"
rm -rf out/s4-p9b-vs-p9c
P9_WITH_KINDS=1 P9_WITH_NOMINATED=1 scripts/retry-dump.sh s4-p9b-vs-p9c prechecks p9b > out/s4-p9b-vs-p9c.log 2>&1
echo "   identical: $(grep -c 'identical' out/s4-p9b-vs-p9c/retry-dump-summary.txt), different: $(grep -c 'DIFFERENT' out/s4-p9b-vs-p9c/retry-dump-summary.txt)"
pattern='TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial|TestFreeResources'
for x in a c b; do
    case $x in a) tip=$P9A;; c) tip=$P9C;; b) tip=$P9B;; esac
    step "mutation rows of the changed lines, P9$x at $tip"
    git -C tip checkout -q --detach $tip
    python3 "$task/tools/mutation-check.py" "$root/tip" "$root/mut/changed-p9$x-s3.json" "$pattern" > out/mutation-changed-p9$x.log 2>&1
    echo "   exit $?; $(tail -3 out/mutation-changed-p9$x.log | tr '\n' ' ' | cut -c1-300)"
    git -C tip status --short | head -3
done
step "done"
