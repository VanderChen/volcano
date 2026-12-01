#!/usr/bin/env bash
# Usage: run_suite.sh <label> <base|proto> <switch-set: off|b|c|d|ties|rank|scope|retry|p6|p6all> [packages...]
# p6/p6all need scripts/proto-p6-env.patch in the prototype worktree (adds VC_PROBE_SUBGROUP_JOB_TOPK).
# Runs the existing scheduler unit tests of the start commit 2006640ed in a throwaway worktree,
# with the prototype switches of issue 004 forced on through environment variables.
# Logs go to ../logs/suite-<label>.log. Nothing is written into the worktree.
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
scratch=${WORKSPACE}/.015-beh-scratch
label="$1"; wt="$scratch/$2"; set="$3"; shift 3
pkgs=("$@"); [ ${#pkgs[@]} -eq 0 ] && pkgs=(./pkg/scheduler/...)
retry=(VC_PROBE_REPAIR_RULE=double VC_PROBE_REPAIR_KEY=limit-recent VC_PROBE_REPAIR_DEDUP=1 VC_PROBE_REPAIR_STOP=1 VC_PROBE_REPAIR_PRECHECK=nodes)
case "$set" in
  off) envs=() ;;
  b)   envs=(VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1) ;;
  c)   envs=(VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 "${retry[@]}") ;;
  d)   envs=(VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 "${retry[@]}" VC_PROBE_SCOPE_UNION=1) ;;
  ties)   envs=(VC_PROBE_DETERMINISTIC=1) ;;
  rank)   envs=(VC_PROBE_RANK_THEN_VERIFY=1) ;;
  scope)  envs=(VC_PROBE_SCOPE_UNION=1) ;;
  retry)  envs=("${retry[@]}") ;;
  p6)     envs=(VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_SUBGROUP_JOB_TOPK=1) ;;
  p6all)  envs=(VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 "${retry[@]}" VC_PROBE_SCOPE_UNION=1 VC_PROBE_SUBGROUP_JOB_TOPK=1) ;;
  *) echo "unknown switch set $set" >&2; exit 2 ;;
esac
log="$here/../logs/suite-$label.log"
mkdir -p "$scratch/gotmp" "$scratch/tmp"
{
  echo "# label=$label worktree=$wt commit=$(git -C "$wt" rev-parse HEAD) dirty=$(git -C "$wt" status --short | wc -l)"
  echo "# env: ${envs[*]:-<none>}"
  echo "# cmd: go test ${pkgs[*]} -count=1 ${GOTEST_EXTRA:-}"
  echo "# start: $(date -u +%FT%TZ) go=$(go version)"
} > "$log"
cd "$wt"
env GOTMPDIR="$scratch/gotmp" TMPDIR="$scratch/tmp" "${envs[@]}" go test "${pkgs[@]}" -count=1 ${GOTEST_EXTRA:-} >> "$log" 2>&1
rc=$?
echo "# end: $(date -u +%FT%TZ) exit=$rc" >> "$log"
exit $rc
