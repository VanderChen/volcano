#!/usr/bin/env bash
# forced.sh <label> <worktree> <commit>: the forced-on suites of the retry on a detached worktree, one after the other,
# into evidence/${P9_EVIDENCE:-p9}/suite-forced-<label>-{1..4}.log. Each run is capped and waits for a quiet host (the tool does both).
set -uo pipefail
label=$1 worktree=$2 commit=$3
task=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
export TMPDIR=${WORKSPACE}/.015-p9-scratch/tmp VC015_MEMORY_MAX=16G
git -C "$worktree" checkout -q --detach "$commit" || exit 2
i=0
for fields in \
    'orderRetry: true' \
    'deterministicTieBreak: true, rankVerify: true, orderRetry: true' \
    'deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true, queueNodeFilter: true, orderRetry: true' \
    'deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true, queueNodeFilter: true'; do
    i=$((i + 1))
    log=$task/evidence/${P9_EVIDENCE:-p9}/suite-forced-$label-$i.log
    echo "# forced: searchOptions{$fields} on $(git -C "$worktree" rev-parse --short HEAD); go test -count=1 ./pkg/scheduler/..." > "$log"
    "$task/tools/go-test-with-options.sh" "$worktree" "$fields" -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^(ok|FAIL|---|    ---|        ---|panic)' >> "$log"
    echo "$label-$i: $(grep -c '^ok' "$log") ok, $(grep -c '^FAIL' "$log") FAIL packages, $(grep -c -- '--- FAIL' "$log") failing tests and subtests"
done
