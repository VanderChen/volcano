#!/usr/bin/env bash
# Usage: bench-compare.sh <out-dir> <base-worktree> <changed-worktree> '<searchOptions fields>' <rounds> <go test bench arguments...>
#
# Runs the same Go benchmarks on three builds in turn, <rounds> times:
#   base  the base worktree
#   off   the changed worktree, as it is (every search option off)
#   on    the changed worktree with the given search options forced on
#         (go-test-with-options.sh); skipped when the fields are empty
# Alternating the builds spreads drift of the shared host over all of them.
# Writes base.txt, off.txt, on.txt and benchstat comparisons into <out-dir>.
#
# Example:
#   bench-compare.sh perf/go-bench/p2 /tmp/base ../../../volcano-015 'deterministicTieBreak: true' 6 \
#       -bench 'BenchmarkAllocateWithHyperNodeSearch/.*/.*/racks=64$' -benchtime=1x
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
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
out="$1"; base="$(cd "$2" && pwd)"; changed="$(cd "$3" && pwd)"; fields="$4"; rounds="$5"
shift 5
mkdir -p "${out}"
out="$(cd "${out}" && pwd)"
package=./pkg/scheduler/actions/allocate/
benchstat="${BENCHSTAT:-/tmp/vc015-bin/benchstat}"

header() {
    echo "# $1"
    echo "# $(go version); $(nproc) CPUs; $(date -u +%Y-%m-%dT%H:%M:%SZ); load average $(cut -d' ' -f1-3 /proc/loadavg)"
    echo "# arguments: $2"
}
header "base: ${base} @ $(git -C "${base}" rev-parse --short HEAD)" "$*" > "${out}/base.txt"
header "off: ${changed} @ $(git -C "${changed}" rev-parse --short HEAD)$(git -C "${changed}" diff --quiet || echo ' + uncommitted changes'), search options off" "$*" > "${out}/off.txt"
if [[ -n "${fields}" ]]; then
    header "on: same build as off with searchOptions{${fields}} forced on" "$*" > "${out}/on.txt"
fi

keep() { grep -v '^[IEW][0-9]\{4\} ' || true; }
for round in $(seq 1 "${rounds}"); do
    echo "round ${round}/${rounds}" >&2
    (cd "${base}" && go test "${package}" -run '^$' -count=1 "$@" 2>&1 | keep) >> "${out}/base.txt"
    (cd "${changed}" && go test "${package}" -run '^$' -count=1 "$@" 2>&1 | keep) >> "${out}/off.txt"
    if [[ -n "${fields}" ]]; then
        ("${here}/go-test-with-options.sh" "${changed}" "${fields}" "${package}" -run '^$' -count=1 "$@" 2>&1 | keep) >> "${out}/on.txt"
    fi
done
echo "# load average at end: $(cut -d' ' -f1-3 /proc/loadavg)" >> "${out}/off.txt"

cd "${out}"
"${benchstat}" base.txt off.txt > benchstat-base-vs-off.txt
if [[ -n "${fields}" ]]; then
    "${benchstat}" base.txt on.txt > benchstat-base-vs-on.txt
fi
grep -A40 'sec/op' benchstat-base-vs-off.txt | sed -n '1,40p'
