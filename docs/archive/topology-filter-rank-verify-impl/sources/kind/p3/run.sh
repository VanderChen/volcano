#!/usr/bin/env bash
# Usage: PHASE=<phase> run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>'
#
# Runs the HyperNode search scenarios of P3 against the cluster vc-015-<phase>
# with the given scheduler image and allocate arguments, and stores what it
# observes under results-<phase>/<label>/.
#
# Topology: six workers in three racks of two nodes (tier 1) inside one zone
# (tier 2). Every worker has 4 slots (extended resource). Two pods that are not
# part of any job occupy 2 slots of the first node of rack a and 1 slot of the
# first node of rack b, so the racks score differently: a, then b, then c.
#
#   fits-best   a gang of 2 pods x 2 slots fits every rack        -> rack a
#   best-fails  as fits-best, but the second node of rack a is
#               tainted, so the gang does not fit there           -> rack b
#   subgroups   3 partitions of 2 pods x 2 slots, each partition
#               in one rack, the job in the zone                  -> racks a, b and c,
#               no partition split over two racks
#   no-fit      a gang of 2 pods x 3 slots that fits no rack, for
#               a different reason in each rack                   -> stays pending;
#               the messages on the PodGroup and the pods are recorded
#   pvc         one pod x 2 slots with a claim that binds on first
#               use                                               -> rack a, claim bound
#   leftover    an elastic job of a pod x 5 slots, which fits no node
#               and is tried first, and a pod x 2 slots           -> the small pod runs
#               in rack b; what the large pod reports is recorded
#   releasing   a gang of 2 pods x 3 slots; the best-scored rack
#               in which it fits has room for the second pod only
#               once a pod that is terminating has gone            -> waits for rack c
#               although rack b has room now; once the terminating
#               pod is removed rack b scores best and the job runs
#               there. What the pods report while waiting is recorded
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p3a}"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
label="$1"; scheduler_tag="$2"; arguments="$3"
out="${here}/results-${PHASE}/${label}"
# SCENARIOS selects scenarios to run again; what the others recorded is kept.
scenarios="${SCENARIOS:-fits-best best-fails subgroups no-fit pvc releasing leftover}"
want() { [[ " ${scenarios} " == *" $1 "* ]]; }
if [[ -z "${SCENARIOS:-}" ]]; then rm -rf "${out}"; fi
mkdir -p "${out}"
slot="vc015.volcano.sh/slot"
repeats="${REPEATS:-3}"

log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/run.log"; }
scheduler_logs() { kubectl -n volcano-system logs deploy/volcano-scheduler --since-time="$1" 2>/dev/null || true; }

workers=($(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort))
racks=(a a b b c c)
rack_of() {
    local i
    for i in "${!workers[@]}"; do
        if [[ "${workers[$i]}" == "$1" ]]; then echo "rack-${racks[$i]}"; return; fi
    done
    echo "none"
}

# --- topology, capacity and occupants (idempotent) -----------------------------
log "prepare: slots, racks ${workers[*]}, occupants"
# Whatever an interrupted run left behind would take slots of this one.
kubectl delete job.batch.volcano.sh --all --wait=true >/dev/null 2>&1 || true
kubectl delete pod occupant-terminating --force --grace-period=0 >/dev/null 2>&1 || true
kubectl delete pvc vc015-data --wait=true >/dev/null 2>&1 || true
kubectl wait --for=delete pod -l volcano.sh/job-name --timeout=90s >/dev/null 2>&1 || true
for node in "${workers[@]}"; do
    kubectl label node "${node}" vc015/usable=true --overwrite >/dev/null
    kubectl taint node "${node}" vc015/blocked- >/dev/null 2>&1 || true
    kubectl patch node "${node}" --subresource=status --type=json \
        -p "[{\"op\":\"add\",\"path\":\"/status/capacity/${slot//\//~1}\",\"value\":\"4\"}]" >/dev/null
done
for _ in $(seq 1 60); do
    ready="$(kubectl get node "${workers[@]}" -o jsonpath="{range .items[*]}{.status.allocatable.vc015\.volcano\.sh/slot}{end}")"
    [[ "${ready}" == "444444" ]] && break
    sleep 1
done
for rack in a b c; do
    members=""
    for i in "${!workers[@]}"; do
        if [[ "${racks[$i]}" == "${rack}" ]]; then
            members+=$'\n'"  - type: Node"$'\n'"    selector:"$'\n'"      exactMatch:"$'\n'"        name: ${workers[$i]}"
        fi
    done
    kubectl apply -f - >/dev/null <<YAML
apiVersion: topology.volcano.sh/v1alpha1
kind: HyperNode
metadata:
  name: rack-${rack}
spec:
  tier: 1
  tierName: rack
  members:${members}
YAML
done
kubectl apply -f - >/dev/null <<YAML
apiVersion: topology.volcano.sh/v1alpha1
kind: HyperNode
metadata:
  name: zone-1
spec:
  tier: 2
  tierName: zone
  members:
  - {type: HyperNode, selector: {exactMatch: {name: rack-a}}}
  - {type: HyperNode, selector: {exactMatch: {name: rack-b}}}
  - {type: HyperNode, selector: {exactMatch: {name: rack-c}}}
YAML
occupant() {
    # occupant <name> <node> <slots>: a pod outside the scheduler that holds slots.
    kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: $1
  namespace: default
spec:
  nodeName: $2
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
    resources:
      requests: {${slot}: "$3"}
      limits: {${slot}: "$3"}
YAML
}
occupant occupant-a "${workers[0]}" 2
occupant occupant-b "${workers[2]}" 1
kubectl wait --for=condition=Ready pod/occupant-a pod/occupant-b --timeout=120s >/dev/null

log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}"
sed "s|__ALLOCATE_ARGUMENTS__|${arguments}|" "${here}/scheduler-conf.tmpl.yaml" | kubectl apply -f - >/dev/null 2>&1
kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=volcanosh/vc-scheduler:${scheduler_tag}" >/dev/null
kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
sleep 8
{
    echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}')"
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}{end}'
    # The image ID reported by the node is the digest of the import, not the
    # local image ID, so the binary itself is compared as well.
    echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec deploy/volcano-scheduler -- sha256sum /vc-scheduler | cut -d' ' -f1)"
    echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
    echo "scheduler configuration:"
    kubectl -n volcano-system exec deploy/volcano-scheduler -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
    echo "racks:"
    for i in "${!workers[@]}"; do
        echo "    rack-${racks[$i]} ${workers[$i]} slots=$(kubectl get node "${workers[$i]}" -o jsonpath="{.status.allocatable.vc015\.volcano\.sh/slot}")"
    done
    echo "occupants:"
    kubectl get pod occupant-a occupant-b -o jsonpath='{range .items[*]}    {.metadata.name} on {.spec.nodeName}: {.spec.containers[0].resources.requests}{"\n"}{end}'
} > "${out}/environment.txt"

# --- helpers --------------------------------------------------------------------
wait_running() {
    # wait_running <job> <pods> [<limit>]: seconds until all pods of the job run,
    # or "timeout" after the limit (90 seconds unless given).
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 "${3:-90}"); do
        if [[ "$(kubectl get pods -l "volcano.sh/job-name=$1" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l)" == "$2" ]]; then
            echo "$(( $(date +%s) - t0 ))"; return
        fi
        sleep 1
    done
    echo "timeout"
}
placement() {
    # placement <job>: "pod partition node rack" per pod, sorted by pod name.
    kubectl get pods -l "volcano.sh/job-name=$1" \
        -o jsonpath='{range .items[*]}{.metadata.name} {.metadata.labels.volcano\.sh/partition-id} {.spec.nodeName}{"\n"}{end}' | sort |
        while read -r pod partition node; do
            if [[ -z "${node}" ]]; then node="${partition}"; partition="-"; fi
            echo "${pod} ${partition} ${node:-none} $(rack_of "${node:-none}")"
        done
}
podgroup_of() { kubectl get podgroup -o name | { grep "/$1-" || true; } | sed -n '1p' | cut -d/ -f2; }
search_log() {
    # search_log <since> <job>: the HyperNodes the scheduler tried for this instance
    # of the job (its PodGroup name contains the UID of the job) and the one it chose.
    scheduler_logs "$1" | grep -F "default/$(podgroup_of "$2")" |
        grep -e 'Try to allocate resource for job in hyperNode' -e 'Try to allocate resource for tasks in subJob' \
             -e 'Allocate job to hyperNode success' -e 'Allocate subJob to hyperNode success' |
        sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ [a-z_]+\.go:[0-9]+\] /\1 /' | cut -c1-230 || true
}
delete_job() {
    kubectl delete job.batch.volcano.sh "$1" --wait=true >/dev/null
    kubectl wait --for=delete pod -l "volcano.sh/job-name=$1" --timeout=60s >/dev/null 2>&1 || true
}
rack_job() {
    # rack_job <name> <replicas> <slots> [<node selector entry>]
    sed "s|__NAME__|$1|; s|__REPLICAS__|$2|g; s|__SLOTS__|$3|g; s|__NODE_SELECTOR__|${4:-}|" "${here}/rack-job.tmpl.yaml" | kubectl apply -f - >/dev/null
}
scenario() {
    # scenario <name> <job> <pods> <create command...>: runs the job $repeats times.
    local name="$1" job="$2" pods="$3"; shift 3
    echo "run seconds-until-running racks-used partitions-split-over-racks" > "${out}/${name}.txt"
    : > "${out}/${name}-placement.txt"; : > "${out}/${name}-scheduler.log"
    local run started seconds used
    for run in $(seq 1 "${repeats}"); do
        started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
        "$@"
        seconds="$(wait_running "${job}" "${pods}")"
        placement "${job}" > "${out}/${name}.tmp"
        used="$(awk '{print $4}' "${out}/${name}.tmp" | sort -u | tr '\n' ',' | sed 's/,$//')"
        split="$(awk '{print $2, $4}' "${out}/${name}.tmp" | sort -u | awk '{print $1}' | uniq -d | wc -l)"
        echo "${run} ${seconds} ${used} ${split}" | tee -a "${out}/${name}.txt"
        { echo "# run ${run}: pod partition node rack"; cat "${out}/${name}.tmp"; } >> "${out}/${name}-placement.txt"
        if [[ "${run}" == 1 ]]; then
            # The phase of the PodGroup follows the pods with a delay.
            for _ in $(seq 1 30); do
                [[ "$(kubectl get podgroup "$(podgroup_of "${job}")" -o jsonpath='{.status.phase}' 2>/dev/null)" == "Running" ]] && break
                sleep 1
            done
            kubectl get podgroup -o json | jq -c --arg job "${job}" '.items[] | select(.metadata.name | startswith($job + "-")) | {annotations: (.metadata.annotations // {} | with_entries(select(.key | test("hypernode|topology")))), phase: .status.phase}' \
                > "${out}/${name}-podgroup.json" || true
        fi
        { echo "# run ${run}"; search_log "${started}" "${job}"; } >> "${out}/${name}-scheduler.log"
        rm -f "${out}/${name}.tmp"
        delete_job "${job}"
    done
}

# --- scenarios ------------------------------------------------------------------
if want fits-best; then
log "fits-best"
scenario fits-best rack-job 2 rack_job rack-job 2 2
fi

if want best-fails; then
log "best-fails: taint ${workers[1]} (second node of rack a)"
kubectl taint node "${workers[1]}" vc015/blocked=true:NoSchedule >/dev/null
scenario best-fails rack-job 2 rack_job rack-job 2 2
kubectl taint node "${workers[1]}" vc015/blocked- >/dev/null
fi

if want subgroups; then
log "subgroups"
subgroup_job() { kubectl apply -f "${here}/subgroup-job.yaml" >/dev/null; }
scenario subgroups subgroups 6 subgroup_job
fi

if want no-fit; then
log "no-fit: taint ${workers[3]} (second node of rack b), ${workers[5]} (second node of rack c) not selectable"
kubectl taint node "${workers[3]}" vc015/blocked=true:NoSchedule >/dev/null
kubectl label node "${workers[5]}" vc015/usable- >/dev/null
started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
rack_job nofit 2 3 'vc015/usable: "true"'
sleep 12
: > "${out}/no-fit-samples.txt"
for sample in $(seq 1 6); do
    {
        kubectl get podgroup -o json | jq -c '.items[] | select(.metadata.name | startswith("nofit-")) | .status.conditions[]? | {podgroup: "condition", type, status, reason, message}'
        kubectl get pods -l volcano.sh/job-name=nofit -o json | jq -c '.items[] | {pod: .metadata.name, phase: .status.phase} + (.status.conditions[]? | select(.type == "PodScheduled") | {reason, message})'
    } | sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g' >> "${out}/no-fit-samples.txt"
    sleep 3
done
# The node names differ between clusters only by the cluster name, which is the same here.
sort "${out}/no-fit-samples.txt" | uniq -c | sed 's/^ *//' > "${out}/no-fit.txt"
rm -f "${out}/no-fit-samples.txt"
echo "pods of the job: $(kubectl get pods -l volcano.sh/job-name=nofit --no-headers | awk '{print $3}' | sort | uniq -c | tr '\n' ' ')" | tee -a "${out}/no-fit.txt"
search_log "${started}" nofit | sed -n '1,24p' > "${out}/no-fit-scheduler.log"
# A resourceVersion is a revision of the whole store, so updates are counted by watching.
podgroup="$(kubectl get podgroup -o name | grep '/nofit-')"
updates="$(timeout 20 kubectl get "${podgroup}" --watch-only --output-watch-events -o jsonpath='{.type}{"\n"}' 2>/dev/null | grep -c MODIFIED || true)"
echo "updates of the PodGroup in 20s while the job is pending: ${updates}" | tee -a "${out}/no-fit.txt"
delete_job nofit
kubectl taint node "${workers[3]}" vc015/blocked- >/dev/null
kubectl label node "${workers[5]}" vc015/usable=true --overwrite >/dev/null
fi

if want pvc; then
log "pvc"
pvc_job() { kubectl apply -f "${here}/pvc-job.yaml" >/dev/null; }
echo "run seconds-until-running rack claim-phase volume-node-is-pod-node" > "${out}/pvc.txt"
: > "${out}/pvc-scheduler.log"
for run in $(seq 1 "${repeats}"); do
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    pvc_job
    seconds="$(wait_running pvc-job 1 45)"
    node="$(kubectl get pods -l volcano.sh/job-name=pvc-job -o jsonpath='{.items[0].spec.nodeName}')"
    volume="$(kubectl get pvc vc015-data -o jsonpath='{.spec.volumeName}')"
    volume_node="$(kubectl get pv "${volume}" -o jsonpath='{.spec.nodeAffinity.required.nodeSelectorTerms[0].matchExpressions[0].values[0]}' 2>/dev/null || true)"
    echo "${run} ${seconds} $(rack_of "${node}") $(kubectl get pvc vc015-data -o jsonpath='{.status.phase}') $([[ "${volume_node}" == "${node}" ]] && echo yes || echo no)" | tee -a "${out}/pvc.txt"
    { echo "# run ${run}"; search_log "${started}" pvc-job; } >> "${out}/pvc-scheduler.log"
    delete_job pvc-job
    kubectl delete pvc vc015-data --wait=true >/dev/null
done
fi

if want releasing; then
log "releasing: a terminating pod holds 2 slots of ${workers[4]} (first node of rack c)"
kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: occupant-terminating
  namespace: default
spec:
  nodeName: ${workers[4]}
  # The container ignores the termination signal, so the pod keeps running,
  # and holding its slots, for as long as it is terminating.
  terminationGracePeriodSeconds: 3600
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sh", "-c", "trap '' TERM; while true; do sleep 1; done"]
    resources:
      requests: {${slot}: "2"}
      limits: {${slot}: "2"}
YAML
kubectl wait --for=condition=Ready pod/occupant-terminating --timeout=120s >/dev/null
kubectl delete pod occupant-terminating --wait=false >/dev/null
sleep 5
started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
rack_job releasing 2 3
sleep 12
: > "${out}/releasing-samples.txt"
for sample in $(seq 1 4); do
    {
        kubectl get podgroup -o json | jq -c '.items[] | select(.metadata.name | startswith("releasing-")) | {podgroup: "phase", phase: .status.phase}'
        kubectl get pods -l volcano.sh/job-name=releasing -o json | jq -c '.items[] | {pod: .metadata.name, phase: .status.phase, node: (.spec.nodeName // ""), nominated: (.status.nominatedNodeName // "")} + (.status.conditions[]? | select(.type == "PodScheduled") | {reason, message})'
    } | sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g' >> "${out}/releasing-samples.txt"
    sleep 3
done
{
    echo "# while the pod on ${workers[4]} is terminating (4 samples):"
    sort "${out}/releasing-samples.txt" | uniq -c | sed 's/^ *//'
} > "${out}/releasing.txt"
rm -f "${out}/releasing-samples.txt"
# sed reads its whole input: head would end the pipeline early and fail it.
search_log "${started}" releasing | { grep -v 'Try to allocate resource for tasks in subJob' || true; } | sed -n '1,12p' > "${out}/releasing-scheduler.log"
kubectl delete pod occupant-terminating --force --grace-period=0 >/dev/null 2>&1
seconds="$(wait_running releasing 2)"
placement releasing > "${out}/releasing.tmp"
echo "# after the terminating pod is removed: running after ${seconds}s in $(awk '{print $4}' "${out}/releasing.tmp" | sort -u | tr '\n' ',' | sed 's/,$//')" | tee -a "${out}/releasing.txt"
rm -f "${out}/releasing.tmp"
delete_job releasing
fi

if want leftover; then
log "leftover"
echo "run rack-of-the-small-pod reason-and-message-of-the-large-pod" > "${out}/leftover.txt"
: > "${out}/leftover-scheduler.log"
for run in $(seq 1 "${repeats}"); do
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    kubectl apply -f "${here}/leftover-job.yaml" >/dev/null
    wait_running leftover 1 >/dev/null
    sleep 6
    small_rack="$(rack_of "$(kubectl get pod leftover-small-0 -o jsonpath='{.spec.nodeName}')")"
    large="$(kubectl get pod leftover-large-0 -o json | jq -r '.status.phase + " " + (.status.conditions[]? | select(.type == "PodScheduled") | .reason + ": " + .message)')"
    echo "${run} ${small_rack} ${large}" | tee -a "${out}/leftover.txt"
    # The condition is rewritten by every session; from the second one on the
    # job is held to its rack. The events keep what the first session reported.
    kubectl get events --field-selector "involvedObject.uid=$(kubectl get pod leftover-large-0 -o jsonpath='{.metadata.uid}')" -o json |
        jq -r '.items | sort_by(.metadata.creationTimestamp)[] | "    event " + .reason + ": " + .message' | awk '!seen[$0]++' | sed -n '1,4p' | tee -a "${out}/leftover.txt"
    { echo "# run ${run}"; search_log "${started}" leftover | sed -n '1,12p'; } >> "${out}/leftover-scheduler.log"
    delete_job leftover
done
fi

log "done: ${out}"
