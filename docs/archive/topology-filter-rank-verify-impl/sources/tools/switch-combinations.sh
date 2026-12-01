#!/usr/bin/env bash
# Usage: switch-combinations.sh <volcano-worktree> <out-dir>
#
# P10: runs the unit tests of the scheduler (./pkg/scheduler/...) on the final
# stack with the search options of the allocate action forced on, one
# combination after the other (go-test-with-options.sh: a build overlay; the
# worktree is not modified), and writes one log per combination plus a summary
# of the packages and tests that fail. A failure is expected only in tests of
# pkg/scheduler/actions/allocate that assert the behaviour without an option
# or compare the two; the summary lists the failing top-level tests so that
# this can be checked.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
worktree="$(cd "$1" && pwd)"
out="$2"
mkdir -p "${out}"
out="$(cd "${out}" && pwd)"

all="deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true, queueNodeFilter: true, orderRetry: true, decisionRecord: true"
combinations=(
    "tie|deterministicTieBreak: true"
    "rank|rankVerify: true"
    "fit|fitBound: true"
    "sg-alone|subGroupJobRank: true"
    "queue|queueNodeFilter: true"
    "retry|orderRetry: true"
    "record-alone|decisionRecord: true"
    "core|deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true"
    "all-but-record|deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true, queueNodeFilter: true, orderRetry: true"
    "all|${all}"
)
{
    echo "# switch combinations on $(git -C "${worktree}" rev-parse HEAD), $(date -u +%Y-%m-%dT%H:%M:%SZ)"
    echo "# label | packages ok | packages FAIL | failing top-level tests | failing tests and subtests"
} > "${out}/SUMMARY.txt"
for combination in "${combinations[@]}"; do
    label="${combination%%|*}"
    fields="${combination#*|}"
    log="${out}/${label}.log"
    echo "=== $(date -u +%H:%M:%S) ${label}: ${fields}"
    "${here}/go-test-with-options.sh" "${worktree}" "${fields}" -count=1 ./pkg/scheduler/... > "${log}" 2>&1 || true
    ok="$(grep -c '^ok' "${log}" || true)"
    failed_packages="$(grep '^FAIL[[:space:]]' "${log}" | awk '{print $2}' | sort -u | tr '\n' ' ')"
    top="$(grep -E '^--- FAIL: ' "${log}" | awk '{print $3}' | sort -u)"
    {
        echo "${label} | ${ok} | ${failed_packages:-none} | $(echo "${top}" | grep -c . || true) | $(grep -cE '^\s*--- FAIL: ' "${log}" || true)"
        echo "${top}" | sed 's/^/    /'
    } >> "${out}/SUMMARY.txt"
done
echo "=== $(date -u +%H:%M:%S) done"
