#!/usr/bin/env bash
# run.sh <dir> <timeout> <command...>: one heavy command under the host limits
# of the workspace AGENTS.md (watermark check, bounded Go parallelism, hard
# memory cap, timeout). Temporary files stay in the scratch directory.
set -uo pipefail
scratch="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
dir=$1 limit=$2
shift 2
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR="${scratch}/tmp" VC015_GOCACHE_DIR="${scratch}/tmp"
mkdir -p "${TMPDIR}"
while :; do
    load="$(cut -d' ' -f1 /proc/loadavg)"
    mem_ok="$(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo)"
    read -r total avail < <(df -k --output=size,avail / | tail -1)
    if (( ${load%.*} < 27 )) && (( mem_ok )) && (( 100 * avail >= 15 * total )); then
        break
    fi
    echo "run.sh: load ${load}, memory ok ${mem_ok}, disk avail ${avail}/${total}: waiting" >&2
    sleep 60
done
cd "${dir}" || exit 2
exec systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout "${limit}" "$@"
