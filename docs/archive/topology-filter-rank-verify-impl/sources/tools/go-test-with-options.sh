#!/usr/bin/env bash
# Usage: go-test-with-options.sh <volcano-worktree> '<searchOptions fields>' <go test arguments...>
#
# Runs `go test` in the worktree with the search options of the allocate action
# forced on, whatever the scheduler configuration of a test says. It is how
# task 015 runs the existing unit tests and benchmarks on the new code paths.
#
# The worktree is not modified and the production code has no hook for this:
# the script builds with `go test -overlay`, replacing allocate.go by a copy in
# which parseArguments starts from the given options instead of from the zero
# value. Options that a test sets explicitly through its configuration still
# win, because the arguments are read after the starting value.
#
# Example:
#   go-test-with-options.sh ../../../volcano-015 'deterministicTieBreak: true' ./pkg/scheduler/... -count=1
set -euo pipefail
# Host resource limits (workspace AGENTS.md): bounded build and test parallelism,
# and no heavy job while the host is already loaded.
export GOFLAGS="${GOFLAGS:--p=4}"
export GOMAXPROCS="${GOMAXPROCS:-8}"
# A hard memory cap for everything this script starts: a runaway test process
# is killed inside its cgroup (exit status 137) instead of stalling the host.
if [[ -z "${VC015_CAPPED:-}" ]]; then
    exec env VC015_CAPPED=1 systemd-run --scope -q -p MemoryMax="${VC015_MEMORY_MAX:-24G}" -p MemorySwapMax=0 -- "$0" "$@"
fi
wait_for_quiet_host() {
    # Watermark: 85% of the CPUs and 85% of the memory of the host.
    local limit=$(( $(nproc) * 85 / 100 )) load
    while :; do
        load="$(cut -d' ' -f1 /proc/loadavg)"
        if (( ${load%.*} < limit )) && (( $(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo) )); then
            return 0
        fi
        echo "load average ${load} (limit ${limit}) or available memory below 15%; waiting" >&2
        sleep 60
    done
}
wait_for_quiet_host
# The root disk: trim the Go build cache when it is large, stop when the disk is nearly full.
"$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)/disk-guard.sh"
worktree="$(cd "$1" && pwd)"
fields="$2"
shift 2
source_file="${worktree}/pkg/scheduler/actions/allocate/allocate.go"
marker='options := searchOptions{}'
if [[ "$(grep -cF "${marker}" "${source_file}")" != "1" ]]; then
    echo "expected exactly one '${marker}' in ${source_file}" >&2
    exit 2
fi
tmp="$(mktemp -d)"
trap 'rm -rf "${tmp}"' EXIT
sed "s|${marker}|options := searchOptions{${fields}}|" "${source_file}" > "${tmp}/allocate.go"
printf '{"Replace": {"%s": "%s"}}\n' "${source_file}" "${tmp}/allocate.go" > "${tmp}/overlay.json"
cd "${worktree}"
go test -overlay "${tmp}/overlay.json" "$@"
