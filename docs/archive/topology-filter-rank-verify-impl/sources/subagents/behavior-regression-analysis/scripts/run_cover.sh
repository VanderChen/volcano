#!/usr/bin/env bash
# For each switch combination, measure which functions of the prototype's new path
# the EXISTING tests of ./pkg/scheduler/... reach. It answers "do the existing tests
# really run through rank->verify / fit bound / retry / usable region when the switch is on".
# Output: ../logs/cover-<label>.func.txt (go tool cover -func, filtered). Raw profiles are deleted.
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
scratch=${WORKSPACE}/.015-beh-scratch
wt="$scratch/proto"
retry=(VC_PROBE_REPAIR_RULE=double VC_PROBE_REPAIR_KEY=limit-recent VC_PROBE_REPAIR_DEDUP=1 VC_PROBE_REPAIR_STOP=1 VC_PROBE_REPAIR_PRECHECK=nodes)
for spec in "a-proto-off:" "b-rank-fit:VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1" \
            "c-rank-fit-retry:VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 ${retry[*]}" \
            "d-rank-fit-retry-scope:VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 ${retry[*]} VC_PROBE_SCOPE_UNION=1"; do
  label="${spec%%:*}"; envs="${spec#*:}"
  prof="$scratch/cover-$label.out"
  out="$here/../logs/cover-$label.func.txt"
  ( cd "$wt" && env GOTMPDIR="$scratch/gotmp" TMPDIR="$scratch/tmp" $envs go test ./pkg/scheduler/... -count=1 \
      -coverpkg=volcano.sh/volcano/pkg/scheduler/actions/allocate,volcano.sh/volcano/pkg/scheduler/framework \
      -coverprofile="$prof" > "$scratch/cover-$label.log" 2>&1 ); rc=$?
  {
    echo "# label=$label env: ${envs:-<none>}"
    echo "# cmd: go test ./pkg/scheduler/... -count=1 -coverpkg=<allocate>,<framework> -coverprofile=...; exit=$rc"
    echo "# failed tests in this instrumented run:"; grep -E "^--- FAIL|^FAIL" "$scratch/cover-$label.log"
    echo "# coverage of the prototype's new-path functions and of the paths they replace:"
    ( cd "$wt" && go tool cover -func="$prof" ) | grep -E 'rank_verify.go|scope_repair.go|probe_scope.go|allocate.go:.*(allocateForJob|allocateForSubJob|selectBestHyperNodeFor|allocateFromNomination|FilterGradientsByMinResource|prioritizeNodes|allocateResourcesForTasks)'
  } > "$out"
  rm -f "$prof" "$scratch/cover-$label.log"
  echo "$label exit=$rc"
done
