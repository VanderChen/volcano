#!/usr/bin/env bash
# extra-gates.sh <worktree> <base> <tip> <log>: what gates.sh does not list - the metrics and conf packages per commit,
# gofmt, the build of pkg and cmd, vet of conf and metrics at the tip.
set -uo pipefail
worktree=$1 base=$2 tip=$3 log=$4
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR=${WORKSPACE}/.015-p9-scratch/tmp
cd "$worktree" || exit 2
{
  for commit in $(git rev-list --reverse "$base..$tip"); do
    git checkout -q --detach "$commit" || exit 1
    echo "== commit $(git log --format='%h %s' -1): go test -count=1 ./pkg/scheduler/metrics/ ./pkg/scheduler/conf/"
    systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- go test -count=1 ./pkg/scheduler/metrics/ ./pkg/scheduler/conf/ 2>&1 | grep -E '^(ok|FAIL|---|panic|\?)'
  done
  echo "== tip $(git rev-parse --short HEAD): gofmt -l pkg/ cmd/"
  gofmt -l pkg/ cmd/
  echo "(end of gofmt output)"
  echo "== tip: go build ./pkg/... ./cmd/..."
  go build ./pkg/... ./cmd/...; echo "exit $?"
  echo "== tip: go vet allocate framework conf metrics"
  go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/conf/ ./pkg/scheduler/metrics/; echo "exit $?"
  echo "== git status"
  git status --short
  echo "== done"
} > "$log" 2>&1
