#!/usr/bin/env bash
# Usage: run_traces.sh <test binary> <worktree> <out file> <first case> <cases> <cases per process> <variants> <cache: 1|0>
# Runs TestP6Trace in processes of at most 3,000 sessions each (sessions leak memory).
set -euo pipefail
binary="$1"; worktree="$2"; out="$3"; first="$4"; total="$5"; chunk="$6"; variants="$7"; cache="$8"
rm -f "${out}"
cd "${worktree}/pkg/scheduler/actions/allocate"
for (( start = first; start < first + total; start += chunk )); do
    count=$(( start + chunk > first + total ? first + total - start : chunk ))
    P6_OUT="${out}" P6_FIRST="${start}" P6_COUNT="${count}" P6_VARIANTS="${variants}" P6_CACHE="${cache}" \
        "${binary}" -test.run 'TestP6Trace$' -test.count=1 > "${out}.log" 2>&1 || { echo "FAILED at ${start}"; tail -5 "${out}.log"; exit 1; }
done
rm -f "${out}.log"
echo "done: ${out}: $(grep -c '^## case .* variant' "${out}") blocks, sha256 $(sha256sum "${out}" | cut -c1-16)"
