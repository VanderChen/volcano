#!/usr/bin/env bash
# Usage: bench-matrix.sh <out-dir> <base-worktree> <changed-worktree> <configs-file> <rounds> <go test bench arguments...>
#
# Runs the same Go benchmarks of pkg/scheduler/actions/allocate on the base
# worktree and on the changed worktree under several sets of search options,
# <rounds> times, alternating the builds so that drift of the shared host is
# spread over all of them.
#
# <configs-file> has one configuration per line, "<label>|<searchOptions fields>":
#   off|
#   rank|rankVerify: true
#   rank-fit|rankVerify: true, fitBound: true
# An empty field list runs the changed worktree as it is (every option off).
# Options are forced on with go-test-with-options.sh (a build overlay; the
# worktrees are not modified).
#
# Writes <out-dir>/base.txt, <out-dir>/<label>.txt, and benchstat comparisons
# of every configuration against base (benchstat-base-vs-<label>.txt) and
# against the first configuration (benchstat-<first>-vs-<label>.txt).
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
out="$1"; base="$(cd "$2" && pwd)"; changed="$(cd "$3" && pwd)"; configs="$4"; rounds="$5"
shift 5
mkdir -p "${out}"
out="$(cd "${out}" && pwd)"
package=./pkg/scheduler/actions/allocate/
benchstat="${BENCHSTAT:-/tmp/vc015-bin/benchstat}"

labels=(); fields=()
while IFS='|' read -r label field; do
    [[ -z "${label}" || "${label}" == \#* ]] && continue
    labels+=("${label}"); fields+=("${field}")
done < "${configs}"

header() {
    echo "# $1"
    echo "# $(go version); $(nproc) CPUs; $(date -u +%Y-%m-%dT%H:%M:%SZ); load average $(cut -d' ' -f1-3 /proc/loadavg)"
    echo "# arguments: $2"
}
changed_at="$(git -C "${changed}" rev-parse --short HEAD)$(git -C "${changed}" diff --quiet || echo ' + uncommitted changes')"
header "base: ${base} @ $(git -C "${base}" rev-parse --short HEAD)" "$*" > "${out}/base.txt"
for i in "${!labels[@]}"; do
    header "${labels[$i]}: ${changed} @ ${changed_at}, searchOptions{${fields[$i]}}" "$*" > "${out}/${labels[$i]}.txt"
done

keep() { grep -v '^[IEW][0-9]\{4\} ' || true; }
for round in $(seq 1 "${rounds}"); do
    echo "round ${round}/${rounds} $(date -u +%H:%M:%S) load $(cut -d' ' -f1 /proc/loadavg)" >&2
    (cd "${base}" && go test "${package}" -run '^$' -count=1 "$@" 2>&1 | keep) >> "${out}/base.txt"
    for i in "${!labels[@]}"; do
        if [[ -z "${fields[$i]}" ]]; then
            (cd "${changed}" && go test "${package}" -run '^$' -count=1 "$@" 2>&1 | keep) >> "${out}/${labels[$i]}.txt"
        else
            ("${here}/go-test-with-options.sh" "${changed}" "${fields[$i]}" "${package}" -run '^$' -count=1 "$@" 2>&1 | keep) >> "${out}/${labels[$i]}.txt"
        fi
    done
done
echo "# load average at end: $(cut -d' ' -f1-3 /proc/loadavg)" >> "${out}/base.txt"

cd "${out}"
for i in "${!labels[@]}"; do
    "${benchstat}" base.txt "${labels[$i]}.txt" > "benchstat-base-vs-${labels[$i]}.txt"
    if [[ "$i" != 0 ]]; then
        "${benchstat}" "${labels[0]}.txt" "${labels[$i]}.txt" > "benchstat-${labels[0]}-vs-${labels[$i]}.txt"
    fi
done
echo "written to ${out}"
