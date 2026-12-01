#!/usr/bin/env bash
# run-chunks.sh <tree> <test> <out file> <seed> <total scenarios> <chunk> [VAR=value ...]
# Runs a scratch test of the P5 harness in chunks, one process after the other
# (at most 960 scheduler sessions in a process), each under a memory cap.
# Adapted from evidence/p9/harness/run-chunks.sh: the scratch directory, and the
# tree is given by name.
set -uo pipefail
root=${WORKSPACE}/.015-p5-scratch
tree=$1 test=$2 out=$3 seed=$4 total=$5 chunk=$6
shift 6
export GOMAXPROCS=8 TMPDIR=$root/tmp
wait_for_quiet_host() {
    local limit=$(( $(nproc) * 85 / 100 )) load
    while :; do
        load="$(cut -d' ' -f1 /proc/loadavg)"
        if (( ${load%.*} < limit )) && (( $(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo) )); then
            return 0
        fi
        echo "load average ${load} (limit ${limit}) or available memory below 15%; waiting" >&2
        sleep 30
    done
}
cd "$root/$tree/pkg/scheduler/actions/allocate" || exit 2
: > "$out"
status=0
for (( skip = 0; skip < total; skip += chunk )); do
    wait_for_quiet_host
    n=$(( total - skip < chunk ? total - skip : chunk ))
    env "$@" P5_SEED="$seed" P5_SKIP="$skip" P5_N="$n" P5_OUT="${out}.dump.${skip}" \
        systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 1800 "$root/bin/allocate-$tree.test" -test.run "^${test}\$" -test.count=1 2>&1 \
        | grep -v '^[IEW][0-9][0-9][0-9][0-9] ' >> "$out"
    code=${PIPESTATUS[0]}
    if (( code != 0 )); then
        echo "chunk at ${skip}: exit ${code}" >> "$out"
        status=1
    fi
done
exit $status
