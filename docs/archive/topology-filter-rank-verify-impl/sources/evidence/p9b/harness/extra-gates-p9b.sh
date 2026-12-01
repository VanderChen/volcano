#!/usr/bin/env bash
# extra-gates-p9b.sh <worktree> <base> <tip> <log>: what gates.sh does not list for P9b - per commit, vet and tests of
# the plugin packages P9b touches and of metrics and conf; at the tip gofmt, the build of pkg and cmd, and the touched
# plugin packages with -race -shuffle=on.
set -uo pipefail
worktree=$1 base=$2 tip=$3 log=$4
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR=${WORKSPACE}/.015-p9-scratch/tmp
P=./pkg/scheduler/plugins
pkgs="$P/ $P/predicates/ $P/capacity/ $P/proportion/ $P/nodeorder/ $P/binpack/ $P/nodegroup/ $P/gang/ $P/sla/ ./pkg/scheduler/conf/"
cd "$worktree" || exit 2
{
  for commit in $(git rev-list --reverse "$base..$tip"); do
    git checkout -q --detach "$commit" || exit 1
    echo "== commit $(git log --format='%h %s' -1): go vet, go test -count=1 $pkgs"
    go vet $pkgs; echo "vet exit $?"
    systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- go test -count=1 $pkgs 2>&1 | grep -E '^(ok|FAIL|---|panic|\?)'
    # metrics alone: its TestQueueResourceMetric and the tests of plugins/proportion both listen on port 8081 (before P9)
    go vet ./pkg/scheduler/metrics/; echo "vet metrics exit $?"
    systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- go test -count=1 ./pkg/scheduler/metrics/ 2>&1 | grep -E '^(ok|FAIL|---|panic|\?)'
  done
  echo "== tip $(git rev-parse --short HEAD): gofmt -l pkg/ cmd/"
  gofmt -l pkg/ cmd/
  echo "(end of gofmt output)"
  echo "== tip: go build ./pkg/... ./cmd/..."
  go build ./pkg/... ./cmd/...; echo "exit $?"
  echo "== tip: go test -race -shuffle=on -count=1 of the plugin packages P9b touches"
  systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- go test -race -shuffle=on -count=1 $P/ $P/predicates/ $P/capacity/ $P/proportion/ $P/nodeorder/ $P/binpack/ $P/nodegroup/ $P/gang/ $P/sla/ $P/network-topology-aware/ $P/group-topology-affinity/ 2>&1 | grep -E '^(ok|FAIL|---|panic|-test.shuffle)'
  echo "== git status"
  git status --short
  echo "== done"
} > "$log" 2>&1
