#!/usr/bin/env bash
# Gates of a phase: every commit builds and passes the packages it touches,
# and the tip passes race, shuffle, lint and verify.
#   gates.sh <worktree> <base> <tip> <log>
set -uo pipefail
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
worktree=$1 base=$2 tip=$3 log=$4
cd "$worktree"
pkgs="./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/plugins/gang/ ./pkg/scheduler/plugins/network-topology-aware/ ./pkg/scheduler/plugins/group-topology-affinity/ ./pkg/scheduler/util/ ./pkg/scheduler/api/ ./pkg/scheduler/unschedulable/"
{
  echo "== commits $base..$tip"
  for commit in $(git rev-list --reverse "$base..$tip"); do
    git checkout -q --detach "$commit" || exit 1
    echo "== commit $(git log --format='%h %s' -1)"
    go build ./pkg/scheduler/... ./cmd/scheduler/... && go vet $pkgs && go test -count=1 $pkgs 2>&1 | grep -E '^(ok|FAIL|---|panic)'
  done
  echo "== head $(git rev-parse --short HEAD)"
  echo "== go test -race -count=1 ./pkg/scheduler/..."
  go test -race -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^(ok|FAIL|---|panic)'
  echo "== go test -race -shuffle=on -count=1 allocate framework gang"
  go test -race -shuffle=on -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/plugins/gang/ 2>&1 | grep -E '^(ok|FAIL|---|panic|-test.shuffle)'
  echo "== lint"
  GOTOOLCHAIN=go1.26.11 make lint 2>&1 | tail -4
  echo "== verify"
  GOTOOLCHAIN=go1.26.11 make verify 2>&1 | tail -8
  echo "== git status after verify"
  git status --short
  rm -rf volcano.sh staging/src/volcano.sh/apis/pkg/apis/scheduling/v1beta1/zz_generated.conversion \
    staging/src/volcano.sh/apis/pkg/apis/scheduling/v1beta1/zz_generated.deepcopy \
    staging/src/volcano.sh/apis/pkg/apis/scheduling/zz_generated.deepcopy
  echo "== git status after cleanup"
  git status --short
  echo "== done"
} > "$log" 2>&1
