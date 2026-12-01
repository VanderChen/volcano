#!/usr/bin/env bash
# Common settings of the regression analyst's runs (task 015, P9).
# Host limits (workspace AGENTS.md): one heavy command at a time, bounded Go
# parallelism, every test process under a hard memory cap, <= 1,000 sessions
# per process, no run while the host is above the watermark.
set -euo pipefail
WS=${WORKSPACE}
S=$WS/.015-p9-regr-scratch          # scratch: worktrees base, p9a, p9c, p9b; bin/, out/
E=$WS/issues/features/015-topology-filter-rank-verify-impl-IP/evidence/p9/regression-review
export GOFLAGS=-p=4 GOMAXPROCS=8
PKG=pkg/scheduler/actions/allocate

wait_for_quiet_host() {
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

capped() { # capped <command...>: 16G hard cap, 30 minutes
    wait_for_quiet_host
    systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 30m "$@"
}

build() { # build <tree>: copies the harness into the worktree and builds the test binary
    local tree=$1
    cp "$E"/zz_p9regr_test.go "$S/$tree/$PKG/"
    cp "$E"/zz_p9regr_cases_test.go "$S/$tree/$PKG/"
    (cd "$S/$tree" && capped go test -c -o "$S/bin/$tree.test" ./$PKG/)
}

run_test() { # run_test <tree> <test regexp>; the environment selects the scenarios
    local tree=$1 name=$2
    (cd "$S/$tree/$PKG" && capped "$S/bin/$tree.test" -test.run "$name" -test.timeout 25m >"$S/out/last-run.log" 2>&1) \
        || { echo "FAILED: $tree $name (exit $?)"; tail -5 "$S/out/last-run.log"; return 1; }
}
