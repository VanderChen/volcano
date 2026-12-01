#!/usr/bin/env bash
# Common settings of the regression analyst's runs (task 015, P5).
# Host limits (workspace AGENTS.md): one heavy command at a time, bounded Go
# parallelism, every test process under a hard memory cap, <= 960 sessions
# per process, no run while the host is above the watermark or the disk is full.
set -euo pipefail
WS=${WORKSPACE}
S=$WS/.015-p5-regr-scratch          # scratch: worktrees base, p5; bin/, out/
E=$WS/issues/features/015-topology-filter-rank-verify-impl-IP/evidence/p5/regression-review
export GOFLAGS=-p=4 GOMAXPROCS=8
# rand.Seed is a no-op from Go 1.24 on unless asked for: the seeded runs need it.
export GODEBUG=randseednop=0
PKG=pkg/scheduler/actions/allocate
mkdir -p "$S/bin" "$S/out"

wait_for_quiet_host() {
    local limit=$(( $(nproc) * 85 / 100 )) load
    while :; do
        load="$(cut -d' ' -f1 /proc/loadavg)"
        if (( ${load%.*} < limit )) \
            && (( $(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo) )) \
            && (( $(df --output=pcent / | tail -1 | tr -dc 0-9) < 85 )); then
            return 0
        fi
        echo "load average ${load} (limit ${limit}), available memory below 15% or root disk above 85%; waiting" >&2
        sleep 60
    done
}

capped() { # capped <command...>: 16G hard cap, 30 minutes
    wait_for_quiet_host
    systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 30m "$@"
}

build() { # build <tree>: copies the harness into the worktree and builds the test binary once
    local tree=$1
    cp "$E"/zz_p5regr_*_test.go "$E"/zz_p5regr_test.go "$S/$tree/$PKG/"
    (cd "$S/$tree" && capped go test -c -o "$S/bin/$tree.test" ./$PKG/)
}

run_test() { # run_test <tree> <test regexp>; the environment selects the scenarios
    local tree=$1 name=$2
    (cd "$S/$tree/$PKG" && capped "$S/bin/$tree.test" -test.run "$name" -test.timeout 25m >"$S/out/last-run.log" 2>&1) \
        || { echo "FAILED: $tree $name (exit $?)"; tail -5 "$S/out/last-run.log"; return 1; }
}
