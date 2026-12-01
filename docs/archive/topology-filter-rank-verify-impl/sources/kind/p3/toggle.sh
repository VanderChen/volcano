#!/usr/bin/env bash
# Usage: PHASE=<phase> toggle.sh <label> <scheduler image tag>
#
# Changes hyperNodeRankVerifyEnable through the scheduler ConfigMap only, while
# a job that fits no rack stays pending, and checks that the running scheduler
# follows without a restart and that what the pending job reports stays the
# same: on, key removed, on, a value that is not a boolean, on.
# In every state a job that fits every rack is run once; the number of racks the
# scheduler tries for it tells which search is in use (three racks: all of them
# are tried; one rack: the best-scored one is tried and kept).
# Expects the topology and the occupants that run.sh leaves behind.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p3b}"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
label="$1"; scheduler_tag="$2"
out="${here}/results-${PHASE}/${label}"
mkdir -p "${out}"
: > "${out}/toggle.txt"
: > "${out}/toggle-pending-messages.txt"
say() { echo "$*" | tee -a "${out}/toggle.txt"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }
identity() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name} uid={.metadata.uid} restarts={.status.containerStatuses[0].restartCount} image={.spec.containers[0].image} {end}'
}
configure() { sed "s|__ALLOCATE_ARGUMENTS__|$1|" "${here}/scheduler-conf.tmpl.yaml" | kubectl apply -f - >/dev/null 2>&1; }
logs_since() { kubectl -n volcano-system logs deploy/volcano-scheduler --since-time="$1" 2>/dev/null || true; }
# wait_for <since> <pattern>: seconds until the scheduler logs the pattern.
wait_for() {
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 150); do
        if logs_since "$1" | grep -q "$2"; then echo "$(( $(date +%s) - t0 ))"; return 0; fi
        sleep 2
    done
    echo "timeout"; return 1
}
rack_job() {
    # rack_job <name> <replicas> <slots> [<node selector entry>]
    sed "s|__NAME__|$1|; s|__REPLICAS__|$2|g; s|__SLOTS__|$3|g; s|__NODE_SELECTOR__|${4:-}|" "${here}/rack-job.tmpl.yaml" | kubectl apply -f - >/dev/null
}
podgroup_of() { kubectl get podgroup -o name | { grep "/$1-" || true; } | sed -n '1p' | cut -d/ -f2; }
pending_messages() {
    {
        kubectl get podgroup -o json | jq -c '.items[] | select(.metadata.name | startswith("nofit-")) | .status.conditions[]? | {podgroup: "condition", type, status, reason, message}'
        kubectl get pods -l volcano.sh/job-name=nofit -o json | jq -c '.items[] | {pod: .metadata.name, phase: .status.phase} + (.status.conditions[]? | select(.type == "PodScheduled") | {reason, message})'
    } | sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g' | sort
}
probe() {
    # probe: runs a job that fits every rack and reports the racks tried for it.
    local t0 pods podgroup tried rack
    kubectl delete job.batch.volcano.sh probe --wait=true >/dev/null 2>&1 || true
    since="$(now)"
    rack_job probe 2 1
    t0="$(date +%s)"
    for _ in $(seq 1 90); do
        pods="$(kubectl get pods -l volcano.sh/job-name=probe --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l)"
        [[ "${pods}" == 2 ]] && break
        sleep 1
    done
    podgroup="$(podgroup_of probe)"
    tried="$(logs_since "${since}" | grep -F "default/${podgroup}" | grep -c 'Try to allocate resource for job in hyperNode' || true)"
    rack="$(logs_since "${since}" | grep -F "default/${podgroup}" | grep 'Allocate job to hyperNode success' | grep -o 'hyperNode="[a-z0-9-]*"' | sed -n '1p' || true)"
    say "    probe job: ${pods}/2 pods running after $(( $(date +%s) - t0 ))s; racks tried: ${tried}; chosen: ${rack}"
    kubectl delete job.batch.volcano.sh probe --wait=true >/dev/null
    kubectl wait --for=delete pod -l volcano.sh/job-name=probe --timeout=60s >/dev/null 2>&1 || true
}
state() {
    # state <description>: what the pending job reports and how a job is placed.
    sleep 6
    pending_messages > "${out}/toggle.tmp"
    { echo "# $1"; cat "${out}/toggle.tmp"; } >> "${out}/toggle-pending-messages.txt"
    say "    pending job: $(kubectl get pods -l volcano.sh/job-name=nofit --no-headers | awk '{print $3}' | sort | uniq -c | tr '\n' ' '); sha256 of its messages: $(sha256sum < "${out}/toggle.tmp" | cut -c1-16)"
    rm -f "${out}/toggle.tmp"
    probe
}
step() {
    # step <description> <arguments> <expected value of the option>
    local since seconds
    since="$(now)"
    configure "$2"
    seconds="$(wait_for "${since}" "Search options of the allocate action changed.*hyperNodeRankVerify=$3")" || true
    say "$1: arguments $2 -> option $3 logged after ${seconds}s"
    logs_since "${since}" | grep "Search options of the allocate action changed.*hyperNodeRankVerify=$3" | sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ /\1 /' | cut -c1-220 | sed -n '1p' | tee -a "${out}/toggle.txt"
    if [[ "$2" == *'"yes"'* ]]; then
        logs_since "${since}" | grep 'Could not parse argument' | sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ /\1 /' | cut -c1-220 | sed -n '1p' | tee -a "${out}/toggle.txt"
    fi
    state "$1"
}

workers=($(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort))
kubectl delete job.batch.volcano.sh --all --wait=true >/dev/null 2>&1 || true
kubectl wait --for=delete pod -l volcano.sh/job-name --timeout=90s >/dev/null 2>&1 || true

# Start from a known state: the scheduler restarted without the key.
configure '{}'
kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=volcanosh/vc-scheduler:${scheduler_tag}" >/dev/null
previous="$(kubectl -n volcano-system get pod -l app=volcano-scheduler -o jsonpath='{.items[0].metadata.name}')"
kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
kubectl -n volcano-system wait --for=delete "pod/${previous}" --timeout=120s >/dev/null 2>&1 || true
sleep 8

# The job that fits no rack, as in run.sh: the second node of rack b is tainted
# and the second node of rack c is not selectable.
kubectl taint node "${workers[3]}" vc015/blocked=true:NoSchedule --overwrite >/dev/null
kubectl label node "${workers[5]}" vc015/usable- >/dev/null
rack_job nofit 2 3 'vc015/usable: "true"'
sleep 12

say "scheduler before: $(identity)"
say "no key (after a restart)"
state "no key"
step "set the key" '{"hyperNodeRankVerifyEnable": true}' true
step "remove the key" '{}' false
step "set the key again" '{"hyperNodeRankVerifyEnable": true}' true
step "set a value that is not a boolean" '{"hyperNodeRankVerifyEnable": "yes"}' false
step "set the key again" '{"hyperNodeRankVerifyEnable": true}' true
say "scheduler after:  $(identity)"
say "distinct sets of messages of the pending job over the six states: $(grep -v '^#' "${out}/toggle-pending-messages.txt" | sort -u | wc -l) lines, $(awk '/^#/{n++} END{print n}' "${out}/toggle-pending-messages.txt") states, $(awk '/^#/{if (block != "") print block; block=""; next} {block = block $0 "|"} END{print block}' "${out}/toggle-pending-messages.txt" | sort -u | wc -l) distinct"

kubectl delete job.batch.volcano.sh nofit --wait=true >/dev/null
kubectl taint node "${workers[3]}" vc015/blocked- >/dev/null
kubectl label node "${workers[5]}" vc015/usable=true --overwrite >/dev/null
