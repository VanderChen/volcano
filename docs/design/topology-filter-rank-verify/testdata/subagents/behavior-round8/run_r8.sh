#!/usr/bin/env bash
# Usage: run_r8.sh <binary> <TestName> <log-file> [VAR=value ...]
#
# Runs ONE test of a binary built by build_r8.sh in its own process, with the
# address space capped: the upstream test harness keeps about 1 MB per
# scheduler session.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
worktree="${VC_R8_WORKTREE:-/tmp/vc-r8-bh}"
bin="$(cd "$(dirname "$1")" && pwd)/$(basename "$1")"
name="$2"
log="$3"
shift 3
mkdir -p "$here/gotmp" "$(dirname "$log")"
cd "$worktree/pkg/scheduler/actions/allocate"
ulimit -v 32000000
env TMPDIR="$here/gotmp" "$@" "$bin" -test.run "^${name}\$" -test.v -test.count=1 -test.timeout 60m > "$log" 2>&1
