#!/usr/bin/env bash
# extra-gates.sh <scratch worktree> <base> <tip> <log>: what tools/gates.sh does not run for P5 — for every commit the
# tests of the packages that P5 touches and gates.sh does not test (metrics, cache, conf); at the tip gofmt and a build of
# everything under pkg/ and cmd/. One command after the other, each under a memory cap.
set -uo pipefail
worktree=$1 base=$2 tip=$3 log=$4
export GOFLAGS=-p=4 GOMAXPROCS=8
cap() { systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 1800 "$@"; }
cd "$worktree" || exit 2
{
    echo "== extra gates $base..$tip: the packages that P5 touches and tools/gates.sh does not test for every commit"
    echo "== (pkg/scheduler/cache is not vetted: go vet reports unkeyed fields in its tests at the base already)"
    for commit in $(git rev-list --reverse "$base..$tip"); do
        git checkout -q --detach "$commit" || exit 2
        echo "== commit $(git log -1 --format='%h %s')"
        cap go build ./pkg/scheduler/... ./cmd/scheduler/... && echo "built"
        cap go vet ./pkg/scheduler/metrics/ ./pkg/scheduler/conf/ && echo "vetted metrics conf"
        cap go test -count=1 ./pkg/scheduler/metrics/ ./pkg/scheduler/cache/ ./pkg/scheduler/conf/ 2>&1 | grep -E '^(ok|FAIL|---|panic|\?)'
    done
    echo "== head $(git rev-parse --short HEAD): gofmt -l pkg/ cmd/"
    gofmt -l pkg/ cmd/
    echo "== go build ./pkg/... ./cmd/..."
    cap go build ./pkg/... ./cmd/... && echo "built"
    echo "== git status"
    git status --short
    echo "== done"
} > "$log" 2>&1
