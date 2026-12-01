#!/usr/bin/env bash
# Usage: PHASE=p7 toggle.sh <label> <scheduler-image-tag> <base-image-tag>
#
# Turns antiaffinity.usable-region.enable on and off through the scheduler
# ConfigMap only, without restarting the scheduler, around a job that needs two
# free zones (the job k2a of run.sh: 4 pods, no SubGroup policy, a required
# anti-affinity term at the zone tier to the PodGroup that runs in zone a; zone d
# is filled, so the pods need the four nodes of zones b and c). Then goes back
# to the unmodified scheduler. Design cases K30 and K12.
#
#   1  argument off (after a restart)        the job stays pending
#   2  argument on, ConfigMap only           the job runs across zones b and c
#   3  argument off, ConfigMap only          the running pods stay
#   4    one pod is deleted and created again
#   5    two pods, one in each zone, are deleted and created again
#   6  argument on, ConfigMap only           the two pods run again
#   7  the unmodified scheduler image         the running pods stay
#   8    one pod is deleted and created again
#   9    two pods, one in each zone, are deleted and created again
#
# The name, UID and restart count of the scheduler pod are recorded: they must
# not change from step 1 to step 6.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p7}"
label="$1"; scheduler_tag="$2"; base_tag="$3"; arguments='{}'
out="${here}/results-${PHASE}/${label}"
rm -rf "${out}"; mkdir -p "${out}"
# shellcheck source=lib.sh
source "${here}/lib.sh"
on='{"antiaffinity.usable-region.enable": true}'
off='{}'
say() { echo "$*" | tee -a "${out}/toggle.txt"; }
messages() {
    # messages <step>: what the PodGroup and the pods that do not run report.
    # The PodGroup keeps its last Unschedulable condition when all pods run, so
    # nothing is recorded then.
    if [[ "$(running_pods tog)" == 4 ]]; then echo "# $1: all pods run" >> "${out}/toggle-reported.txt"; return; fi
    { echo "# $1"; reported_once tog | no_uid | aliased | grep -v -e '"phase":"Running"' -e '"type":"Scheduled"' || true; } >> "${out}/toggle-reported.txt"
}
uids() { kubectl get pods -l vc015/job=tog --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name}={.metadata.uid} {end}'; }
configure() {
    # configure <arguments of group-topology-affinity>: changes the ConfigMap and
    # waits until the running scheduler has loaded it. Prints the seconds it took.
    local since t0
    since="$(now)"; t0="$(date +%s)"
    render_conf scheduler-conf.tmpl.yaml "$1" | kubectl apply -f - >/dev/null 2>&1
    for _ in $(seq 1 150); do
        if scheduler_logs "${since}" | grep -q 'Successfully loaded Scheduler conf'; then
            echo "$(( $(date +%s) - t0 ))"; return
        fi
        sleep 2
    done
    echo timeout
}
loaded() {
    # loaded: the arguments of group-topology-affinity in the configuration the scheduler loaded last.
    kubectl -n volcano-system logs "$(scheduler_pod)" | grep -A40 'Successfully loaded Scheduler conf' | grep -A1 'name: group-topology-affinity' | tail -1 | sed -E 's/.*\] +//'
}
tog=(name=tog tasks=4 app=inference term=required)
state() { echo "$(placement tog) pods: $(pod_nodes tog)"; }
one_pod() {
    # one_pod <step>: deletes pod tog-0 and creates it again.
    local seconds
    recreate_pod 0 "${tog[@]}"
    seconds="$(wait_running tog 4 20)"; sleep 2
    say "$1 pod tog-0 deleted and created again: $(state) seconds=${seconds}"
    messages "$1 pod tog-0 deleted and created again"
}
two_pods() {
    # two_pods <step>: deletes a pod in zone b and a pod in zone c and creates them again.
    local seconds in_b in_c
    in_b="$(pod_nodes tog | tr ' ' '\n' | sed -n 's/^tog-\([0-9]*\)=b.$/\1/p' | sed -n 1p)"
    in_c="$(pod_nodes tog | tr ' ' '\n' | sed -n 's/^tog-\([0-9]*\)=c.$/\1/p' | sed -n 1p)"
    if [[ -z "${in_b}" || -z "${in_c}" ]]; then
        say "$1 the job has no pod in zone b or in zone c: $(state); step not run"
        return
    fi
    kubectl delete pod "tog-${in_b}" "tog-${in_c}" --wait=true --timeout=60s >/dev/null
    group "${tog[@]}" "only=${in_b},${in_c}" | kubectl create -f - >/dev/null
    seconds="$(wait_running tog 4 20)"; sleep 2
    say "$1 pods tog-${in_b} (zone b) and tog-${in_c} (zone c) deleted and created again: $(state) seconds=${seconds}"
    messages "$1 pods tog-${in_b} and tog-${in_c} deleted and created again"
}

log "prepare"
kubectl delete pod -l vc015/job --wait=false >/dev/null 2>&1 || true
kubectl delete podgroup -l vc015/group=true --wait=false >/dev/null 2>&1 || true
kubectl delete pod -l vc015/occupant=true --wait=false >/dev/null 2>&1 || true
kubectl wait --for=delete pod -l vc015/job --timeout=120s >/dev/null 2>&1 || true
kubectl wait --for=delete pod -l vc015/occupant=true --timeout=120s >/dev/null 2>&1 || true
capacity
topology hb
{
    echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}')"
    echo "scheduler image ${scheduler_tag}, then ${base_tag}; allocate arguments ${arguments}; group-topology-affinity arguments changed through the ConfigMap"
} > "${out}/environment.txt"
scheduler scheduler-conf.tmpl.yaml "${off}"
submit anchor name=anchor tasks=1 slots=1 app=inference node=a1
wait_running anchor 1 >/dev/null
occupants d1:3 d2:3 | tee "${out}/toggle-occupants.txt"
: > "${out}/toggle.txt"; : > "${out}/toggle-reported.txt"

log "argument off, on, off, on through the ConfigMap"
submit toggle "${tog[@]}"
seconds="$(wait_running tog 4 15)"; sleep 2
say "scheduler: $(scheduler_identity)"
say "1 argument off (${off}): $(state) seconds=${seconds}"
messages "1 argument off"

t0="$(date +%s)"
seconds="$(configure "${on}")"
running="$(wait_running tog 4 60)"; sleep 2
say "2 argument on by the ConfigMap, loaded after ${seconds}s ($(loaded)): $(state); all pods run $(( $(date +%s) - t0 - 2 ))s after the change"
say "scheduler: $(scheduler_identity)"
before="$(uids)"

seconds="$(configure "${off}")"
sleep 5
say "3 argument off by the ConfigMap, loaded after ${seconds}s ($(loaded)): $(state); pods replaced: $([[ "$(uids)" == "${before}" ]] && echo none || echo some)"
say "scheduler: $(scheduler_identity)"
one_pod 4
two_pods 5

t0="$(date +%s)"
seconds="$(configure "${on}")"
running="$(wait_running tog 4 60)"; sleep 2
say "6 argument on by the ConfigMap, loaded after ${seconds}s ($(loaded)): $(state); all pods run $(( $(date +%s) - t0 - 2 ))s after the change"
say "scheduler: $(scheduler_identity)"
messages "6 argument on"

log "back to the unmodified scheduler"
before="$(uids)"
scheduler_tag="${base_tag}"
# The ConfigMap was changed behind the back of scheduler(): apply it in any case.
current_scheduler=""
scheduler scheduler-conf.tmpl.yaml "${off}"
sleep 5
say "7 unmodified scheduler ${base_tag} (${off}): $(state); pods replaced: $([[ "$(uids)" == "${before}" ]] && echo none || echo some)"
say "scheduler: $(scheduler_identity)"
one_pod 8
two_pods 9

delete_groups tog anchor
kubectl delete pod -l vc015/occupant=true --wait=false >/dev/null 2>&1 || true
log "done: ${out}"
