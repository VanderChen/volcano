#!/usr/bin/env bash
# mut-fix.sh: the three mutation rows of S2-2 that did not compile as first written (P30, P31, P32), rewritten and run on P9c and P9b.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
task=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
export TMPDIR=$root/tmp VC015_MEMORY_MAX=16G
pattern='TestAllocateOrderRetry|TestParseArgs|TestSubJobDecisionsOfATrial|TestFreeResources'
cd "$root"
for x in c:c3bef561a b:e39182339; do
    git -C tip checkout -q --detach ${x#*:}
    python3 "$task/tools/mutation-check.py" "$root/tip" "$root/mut/fix-p9${x%%:*}-s3.json" "$pattern" > out/mutation-fix-p9${x%%:*}.log 2>&1
    echo "P9${x%%:*}: exit $?"
done
