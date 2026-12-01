#!/usr/bin/env bash
# Usage: PHASE=<phase> run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>'
#
# Runs the fit bound scenarios of P4 against the cluster vc-015-<phase> with the
# given scheduler image and allocate arguments, and stores what it observes
# under results-<phase>/<label>/.
#
# Topology: six workers in three racks of two nodes (tier 1) inside one zone
# (tier 2). Every worker has 4 slots (extended resource). Pods that are not part
# of any job occupy slots; each scenario sets them. The job of every scenario
# but the first is a gang of 2 pods x 3 slots that must share one rack, so a
# rack holds it only when both of its nodes have 3 slots free.
#
#   fits         occupants as in P3 (2 slots in rack a, 1 in rack b);
#                a gang of 2 pods x 2 slots                         -> runs in rack a
#   short        2 slots are taken on the second node of every
#                rack: a rack has 6 slots free, as many as the
#                gang requests, and room for one of its pods        -> stays pending;
#                what the PodGroup and the pods report is recorded,
#                and how many trials the scheduler made
#   short-mixed  as short in racks a and b; rack c is empty and
#                both of its nodes are tainted                      -> stays pending;
#                the reason reported is that of rack c
#   no-gang      as short, with a scheduler configuration without
#                the gang plugin                                    -> one pod runs
#   cache-short  as short, with the unschedulable job cache; after
#                the job has been pending for a while the occupant
#                of rack b is deleted                               -> runs in rack b;
#                the seconds from the deletion are recorded
#   cache-total  with the unschedulable job cache; 3 slots are taken
#                on both nodes of rack a, so its total is too small
#                for the gang; the nodes of racks b and c do not
#                carry the label the pods select. After a while the
#                occupants of rack a are deleted                    -> runs in rack a;
#                the seconds from the deletion are recorded
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p4}"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
label="$1"; scheduler_tag="$2"; arguments="$3"
out="${here}/results-${PHASE}/${label}"
# SCENARIOS selects scenarios to run again; what the others recorded is kept.
scenarios="${SCENARIOS:-fits short short-mixed no-gang cache-short cache-total}"
want() { [[ " ${scenarios} " == *" $1 "* ]]; }
if [[ -z "${SCENARIOS:-}" ]]; then rm -rf "${out}"; fi
mkdir -p "${out}"
slot="vc015.volcano.sh/slot"
# How long a job may stay in the unschedulable job cache without a matching
# event. The default of the scheduler is 5 minutes.
max_skip="${MAX_SKIP:-2m}"
max_skip_seconds=120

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

# --- topology and capacity (idempotent) -----------------------------------------
log "prepare: slots, racks ${workers[*]}"
# Whatever an interrupted run left behind would take slots of this one.
kubectl delete job.batch.volcano.sh --all --wait=true >/dev/null 2>&1 || true
kubectl delete pod -l vc015/occupant=true --force --grace-period=0 >/dev/null 2>&1 || true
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

# --- helpers --------------------------------------------------------------------
occupy() {
    # occupy <name> <worker index> <slots>: a pod outside the scheduler that holds slots.
    kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: occupant-$1
  namespace: default
  labels: {vc015/occupant: "true"}
spec:
  nodeName: ${workers[$2]}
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
occupants() {
    # occupants <name>:<worker index>:<slots>...: replaces the occupants.
    kubectl delete pod -l vc015/occupant=true --force --grace-period=0 >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/occupant=true --timeout=60s >/dev/null 2>&1 || true
    local spec name index slots
    for spec in "$@"; do
        IFS=: read -r name index slots <<<"${spec}"
        occupy "${name}" "${index}" "${slots}"
    done
    if [[ $# -gt 0 ]]; then
        kubectl wait --for=condition=Ready pod -l vc015/occupant=true --timeout=120s >/dev/null
    fi
    kubectl get pod -l vc015/occupant=true --sort-by=.metadata.name \
        -o jsonpath='{range .items[*]}    {.metadata.name} on {.spec.nodeName}: {.spec.containers[0].resources.requests}{"\n"}{end}'
}
current_conf=""
scheduler() {
    # scheduler <configuration template> <cache: on|off>: applies the
    # configuration, the image and the flags, and restarts the scheduler.
    local conf="$1" cache="$2" args
    if [[ "${current_conf}" == "${conf}:${cache}" ]]; then return; fi
    sed "s|__ALLOCATE_ARGUMENTS__|${arguments}|" "${here}/${conf}" | kubectl apply -f - >/dev/null 2>&1
    args="$(kubectl -n volcano-system get deploy volcano-scheduler -o json |
        jq -c '[.spec.template.spec.containers[0].args[] | select((startswith("--feature-gates=") or startswith("--unschedulable-job-cache-max-skip-duration=")) | not)]')"
    if [[ "${cache}" == on ]]; then
        args="$(jq -c --arg skip "${max_skip}" '. + ["--feature-gates=UnschedulableJobCache=true", "--unschedulable-job-cache-max-skip-duration=" + $skip]' <<<"${args}")"
    fi
    kubectl -n volcano-system patch deploy volcano-scheduler --type=json \
        -p "[{\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/args\",\"value\":${args}}]" >/dev/null
    kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=volcanosh/vc-scheduler:${scheduler_tag}" >/dev/null
    kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
    kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
    sleep 8
    current_conf="${conf}:${cache}"
    {
        echo "--- ${conf}, unschedulable job cache ${cache}"
        kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
            -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}args: {.spec.containers[0].args}{"\n"}{end}'
        # The image ID reported by the node is the digest of the import, not the
        # local image ID, so the binary itself is compared as well.
        echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec deploy/volcano-scheduler -- sha256sum /vc-scheduler | cut -d' ' -f1)"
        echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
        echo "scheduler configuration:"
        kubectl -n volcano-system exec deploy/volcano-scheduler -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
    } >> "${out}/environment.txt"
}
wait_running() {
    # wait_running <job> <pods> [<limit>]: seconds until that many pods of the
    # job run, or "timeout" after the limit (90 seconds unless given).
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 "${3:-90}"); do
        if [[ "$(kubectl get pods -l "volcano.sh/job-name=$1" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l)" == "$2" ]]; then
            echo "$(( $(date +%s) - t0 ))"; return
        fi
        sleep 1
    done
    echo "timeout"
}
running_racks() {
    # running_racks <job>: "<running pods> <racks they use>"
    local nodes node used=""
    nodes="$(kubectl get pods -l "volcano.sh/job-name=$1" --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.spec.nodeName}{"\n"}{end}')"
    for node in ${nodes}; do used+="$(rack_of "${node}")"$'\n'; done
    echo "$(wc -w <<<"${nodes}") $(sort -u <<<"${used}" | grep . | tr '\n' ',' | sed 's/,$//')"
}
podgroup_of() { kubectl get podgroup -o name | { grep "/$1-" || true; } | sed -n '1p' | cut -d/ -f2; }
report() {
    # report <job>: the condition of the PodGroup and of the pods, with how often
    # each was seen in 6 samples over 18 seconds.
    local samples; samples="$(mktemp)"
    for _ in $(seq 1 6); do
        {
            kubectl get podgroup -o json | jq -c --arg job "$1" '.items[] | select(.metadata.name | startswith($job + "-")) | .status.conditions[]? | {podgroup: "condition", type, status, reason, message}'
            kubectl get pods -l "volcano.sh/job-name=$1" -o json | jq -c '.items[] | {pod: .metadata.name, phase: .status.phase} + (.status.conditions[]? | select(.type == "PodScheduled") | {reason, message})'
        } | sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g' >> "${samples}"
        sleep 3
    done
    sort "${samples}" | uniq -c | sed 's/^ *//'
    rm -f "${samples}"
}
events() {
    # events <job>: the distinct scheduling events of the pods of the job, oldest first.
    local pod
    for pod in $(kubectl get pods -l "volcano.sh/job-name=$1" -o jsonpath='{range .items[*]}{.metadata.name}{"\n"}{end}' | sort); do
        kubectl get events --field-selector "involvedObject.uid=$(kubectl get pod "${pod}" -o jsonpath='{.metadata.uid}')" -o json |
            jq -r --arg pod "${pod}" '.items | sort_by(.metadata.creationTimestamp)[] | "event " + $pod + " " + .reason + ": " + .message' | awk '!seen[$0]++' | sed -n '1,4p'
    done
}
trials() {
    # trials <since> <job> <seconds>: what the scheduler did for the job in one
    # second: trials of HyperNodes, HyperNodes left out, and which they were.
    local lines
    lines="$(scheduler_logs "$1" | grep -F "default/$(podgroup_of "$2")" || true)"
    echo "in $3s: $(grep -c 'Try to allocate resource for tasks in subJob' <<<"${lines}" || true) trials of a HyperNode," \
        "$(grep -c 'Leave out hyperNode' <<<"${lines}" || true) times a HyperNode was left out"
    { grep -e 'Try to allocate resource for tasks in subJob' -e 'Leave out hyperNode' <<<"${lines}" || true; } |
        sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ [a-z_]+\.go:[0-9]+\] /\1 /' | cut -c1-260 | sed -n '1,6p'
}
delete_job() {
    kubectl delete job.batch.volcano.sh "$1" --wait=true >/dev/null
    kubectl wait --for=delete pod -l "volcano.sh/job-name=$1" --timeout=60s >/dev/null 2>&1 || true
}
rack_job() {
    # rack_job <name> <replicas> <slots> [<node selector entry>]
    sed "s|__NAME__|$1|; s|__REPLICAS__|$2|g; s|__SLOTS__|$3|g; s|__NODE_SELECTOR__|${4:-}|" "${here}/rack-job.tmpl.yaml" | kubectl apply -f - >/dev/null
}
pending() {
    # pending <scenario> <job> [<node selector entry>]: creates the gang of 2
    # pods x 3 slots and records what it reports while it stays pending.
    local name="$1" job="$2" started
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    rack_job "${job}" 2 3 "${3:-}"
    sleep 12
    {
        report "${job}"
        events "${job}"
        echo "pods of the job: $(kubectl get pods -l "volcano.sh/job-name=${job}" --no-headers | awk '{print $3}' | sort | uniq -c | tr '\n' ' ')"
    } | tee "${out}/${name}.txt"
    # The log of the last seconds only, so that the count is comparable.
    trials "$(date -u -d '-10 seconds' +%Y-%m-%dT%H:%M:%SZ)" "${job}" 10 | tee "${out}/${name}-scheduler.log"
    : "${started}"
}

{
    echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}')"
    echo "scheduler image ${scheduler_tag}, allocate arguments ${arguments}"
    echo "racks:"
    for i in "${!workers[@]}"; do
        echo "    rack-${racks[$i]} ${workers[$i]} slots=$(kubectl get node "${workers[$i]}" -o jsonpath="{.status.allocatable.vc015\.volcano\.sh/slot}")"
    done
} > "${out}/environment.txt"
log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}"

# --- scenarios ------------------------------------------------------------------
if want fits; then
log "fits"
scheduler scheduler-conf.tmpl.yaml off
occupants a:0:2 b:2:1 | tee "${out}/fits-occupants.txt"
echo "run seconds-until-running running-pods racks-used" > "${out}/fits.txt"
for run in 1 2 3; do
    rack_job fits 2 2
    seconds="$(wait_running fits 2)"
    echo "${run} ${seconds} $(running_racks fits)" | tee -a "${out}/fits.txt"
    delete_job fits
done
fi

if want short; then
log "short"
scheduler scheduler-conf.tmpl.yaml off
occupants a:1:2 b:3:2 c:5:2 | tee "${out}/short-occupants.txt"
pending short short
delete_job short
fi

if want short-mixed; then
log "short-mixed: taint ${workers[4]} and ${workers[5]} (rack c)"
scheduler scheduler-conf.tmpl.yaml off
occupants a:1:2 b:3:2 | tee "${out}/short-mixed-occupants.txt"
kubectl taint node "${workers[4]}" "${workers[5]}" vc015/blocked=true:NoSchedule >/dev/null
pending short-mixed mixed
delete_job mixed
kubectl taint node "${workers[4]}" "${workers[5]}" vc015/blocked- >/dev/null
fi

if want no-gang; then
log "no-gang"
scheduler scheduler-conf-no-gang.tmpl.yaml off
occupants a:1:2 b:3:2 c:5:2 | tee "${out}/no-gang-occupants.txt"
rack_job nogang 2 3
sleep 20
{
    echo "running-pods racks-used: $(running_racks nogang)"
    echo "pods of the job: $(kubectl get pods -l volcano.sh/job-name=nogang --no-headers | awk '{print $3}' | sort | uniq -c | tr '\n' ' ')"
    kubectl get pods -l volcano.sh/job-name=nogang -o json | jq -c '.items[] | select(.status.phase == "Pending") | {pod: .metadata.name} + (.status.conditions[]? | select(.type == "PodScheduled") | {reason, message})'
} | tee "${out}/no-gang.txt"
delete_job nogang
fi

released() {
    # released <scenario> <job> <occupant>...: deletes the occupants and records
    # the seconds until both pods of the job run.
    local name="$1" job="$2" seconds; shift 2
    log "${name}: delete $*"
    kubectl delete pod "$@" --force --grace-period=0 >/dev/null 2>&1
    seconds="$(wait_running "${job}" 2 $(( max_skip_seconds + 60 )))"
    echo "seconds from the deletion until both pods run: ${seconds} (a job stays in the cache for at most ${max_skip} without a matching event); $(running_racks "${job}")" |
        tee -a "${out}/${name}.txt"
}

if want cache-short; then
log "cache-short"
scheduler scheduler-conf.tmpl.yaml on
occupants a:1:2 b:3:2 c:5:2 | tee "${out}/cache-short-occupants.txt"
pending cache-short cshort
released cache-short cshort occupant-b
delete_job cshort
fi

if want cache-total; then
log "cache-total: ${workers[2]} ${workers[3]} (rack b) and ${workers[4]} ${workers[5]} (rack c) are not selectable"
scheduler scheduler-conf.tmpl.yaml on
occupants a1:0:3 a2:1:3 | tee "${out}/cache-total-occupants.txt"
for i in 2 3 4 5; do kubectl label node "${workers[$i]}" vc015/usable- >/dev/null; done
pending cache-total ctotal 'vc015/usable: "true"'
released cache-total ctotal occupant-a1 occupant-a2
delete_job ctotal
for i in 2 3 4 5; do kubectl label node "${workers[$i]}" vc015/usable=true --overwrite >/dev/null; done
fi

kubectl delete pod -l vc015/occupant=true --force --grace-period=0 >/dev/null 2>&1 || true
log "done: ${out}"
