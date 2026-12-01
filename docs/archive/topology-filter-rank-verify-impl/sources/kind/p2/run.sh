#!/usr/bin/env bash
# Usage: run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>'
#
# Runs the P2 scenarios K14 and K27 against the cluster vc-015-p2 with the given
# scheduler image and allocate arguments, and stores what it observes under
# results/<label>/. Run it once per configuration:
#   run.sh base    <base tag>    '{}'                                     unmodified scheduler
#   run.sh off     dev-015-p2    '{}'                                     changed scheduler, option off
#   run.sh on      dev-015-p2    '{"deterministicTieBreakEnable": true}'  changed scheduler, option on
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PHASE=p2
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
label="$1"; scheduler_tag="$2"; arguments="$3"
out="${here}/results/${label}"
rm -rf "${out}"
mkdir -p "${out}"
slot="vc015.volcano.sh/slot"
jobs="${K14_JOBS:-6}"
replicas="${K27_REPLICAS:-6}"

log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/run.log"; }
scheduler_logs() { kubectl -n volcano-system logs deploy/volcano-scheduler --since-time="$1" 2>/dev/null || true; }

workers=($(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort))
ties_a="${workers[0]}"; ties_b="${workers[1]}"
spread=("${workers[1]}" "${workers[2]}" "${workers[3]}")
denied="${workers[3]}"

log "prepare nodes: ties on ${ties_a} (pinned) and ${ties_b}; spread on ${spread[*]}, bindings to ${denied} rejected"
for node in "${ties_a}" "${ties_b}"; do
    kubectl label node "${node}" vc015/scenario=ties --overwrite >/dev/null
    kubectl patch node "${node}" --subresource=status --type=json \
        -p "[{\"op\":\"add\",\"path\":\"/status/capacity/${slot//\//~1}\",\"value\":\"4\"}]" >/dev/null
done
kubectl label node "${ties_a}" vc015/pinned=true --overwrite >/dev/null
for _ in $(seq 1 60); do
    ready="$(kubectl get node "${ties_a}" "${ties_b}" -o jsonpath="{range .items[*]}{.status.allocatable.vc015\.volcano\.sh/slot} {end}")"
    [[ "${ready}" == "4 4 " ]] && break
    sleep 1
done
for node in "${spread[@]}"; do
    kubectl label node "${node}" vc015/spread=true --overwrite >/dev/null
done
kubectl apply -f - >/dev/null <<YAML
apiVersion: scheduling.k8s.io/v1
kind: PriorityClass
metadata:
  name: vc015-first
value: 1000
YAML

log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}"
sed "s|__ALLOCATE_ARGUMENTS__|${arguments}|" "${here}/scheduler-conf.tmpl.yaml" | kubectl apply -f - >/dev/null 2>&1
kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=volcanosh/vc-scheduler:${scheduler_tag}" >/dev/null
kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
sleep 5
{
    echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${ties_a}" -o jsonpath='{.status.nodeInfo.architecture}')"
    kubectl -n volcano-system get pod -l app=volcano-scheduler \
        -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}{end}'
    # The image ID reported by the node is the digest of the import, not the
    # local image ID, so the binary itself is compared as well.
    echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec deploy/volcano-scheduler -- sha256sum /vc-scheduler | cut -d' ' -f1)"
    echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
    echo "binary knows deterministicTieBreakEnable:   $(kubectl -n volcano-system exec deploy/volcano-scheduler -- grep -c deterministicTieBreakEnable /vc-scheduler 2>/dev/null || true)"
    echo "scheduler configuration:"
    kubectl -n volcano-system exec deploy/volcano-scheduler -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
    echo "slots: $(kubectl get node "${ties_a}" "${ties_b}" -o jsonpath="{range .items[*]}{.metadata.name}={.status.allocatable.vc015\.volcano\.sh/slot} {end}")"
} > "${out}/environment.txt"
cat "${out}/environment.txt" >> "${out}/run.log"

# --- K14 ---------------------------------------------------------------------
log "K14: ${jobs} jobs, one after the other"
# sessions-tried counts the sessions in which allocate tried to place the job:
# one more than the sessions in which the small pod took the pinned node.
echo "job seconds-until-running small-node large-node sessions-tried highest-tie-round" > "${out}/k14.txt"
for i in $(seq 1 "${jobs}"); do
    name="ties-${i}"
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; t0="$(date +%s)"
    sed "s|__NAME__|${name}|" "${here}/k14-job.tmpl.yaml" | kubectl apply -f - >/dev/null
    seconds="timeout"
    for _ in $(seq 1 120); do
        running="$(kubectl get pods -l "volcano.sh/job-name=${name}" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l)"
        if [[ "${running}" == "2" ]]; then seconds="$(( $(date +%s) - t0 ))"; break; fi
        sleep 1
    done
    small="$(kubectl get pod "${name}-small-0" -o jsonpath='{.spec.nodeName}' 2>/dev/null || true)"
    large="$(kubectl get pod "${name}-large-0" -o jsonpath='{.spec.nodeName}' 2>/dev/null || true)"
    # Kept per job: the sessions that tried it, and the node chosen for each pod
    # in each of them ("Binding Task" is logged before the gang is known to fit).
    scheduler_logs "${started}" | grep -F -e "job=\"default/${name}-" -e "Binding Task <default/${name}-" > "${out}/k14-${name}.tmp" || true
    tried="$(grep -c '"Try to allocate resource" queue=' "${out}/k14-${name}.tmp" || true)"
    round="$(grep -o 'tieRound=[0-9]*' "${out}/k14-${name}.tmp" | cut -d= -f2 | sort -n | tail -1 || true)"
    echo "${name} ${seconds} ${small:-none} ${large:-none} ${tried} ${round:-n/a}" | tee -a "${out}/k14.txt"
    grep 'tieRound=\|"Try to allocate resource" queue=\|Binding Task' "${out}/k14-${name}.tmp" | cut -c1-240 | head -60 >> "${out}/k14-scheduler.log" || true
    rm -f "${out}/k14-${name}.tmp"
    kubectl get podgroup -o custom-columns=NAME:.metadata.name,PHASE:.status.phase --no-headers | grep "^${name}" >> "${out}/k14-podgroups.txt" || true
    kubectl delete job.batch.volcano.sh "${name}" --wait=true >/dev/null
    kubectl wait --for=delete pod -l "volcano.sh/job-name=${name}" --timeout=60s >/dev/null 2>&1 || true
done

# --- K27 ---------------------------------------------------------------------
log "K27: deployment scaled to ${replicas} one pod at a time; bindings to ${denied} rejected"
started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
sed "s|__DENIED_NODE__|${denied}|" "${here}/k27.yaml" | kubectl apply -f - >/dev/null
sleep 3
echo "replicas seconds-until-all-running" > "${out}/k27.txt"
for i in $(seq 1 "${replicas}"); do
    t0="$(date +%s)"
    kubectl scale deploy/spread --replicas="${i}" >/dev/null
    seconds="timeout"
    for _ in $(seq 1 120); do
        running="$(kubectl get pods -l app=spread --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l)"
        if [[ "${running}" == "${i}" ]]; then seconds="$(( $(date +%s) - t0 ))"; break; fi
        sleep 1
    done
    echo "${i} ${seconds}" | tee -a "${out}/k27.txt"
done
kubectl get pods -l app=spread -o custom-columns=POD:.metadata.name,PHASE:.status.phase,NODE:.spec.nodeName --no-headers | sort > "${out}/k27-pods.txt"
scheduler_logs "${started}" > "${out}/k27-scheduler-full.log"
{
    echo "pods per node:"
    awk '{print $3}' "${out}/k27-pods.txt" | sort | uniq -c
    echo "pods on the denied node ${denied}: $(grep -c " ${denied}\$" "${out}/k27-pods.txt" || true)"
    echo "rejected bindings logged by the scheduler: $(grep -c 'Failed to bind pod <default/spread-' "${out}/k27-scheduler-full.log" || true)"
    echo "highest tie round of a spread pod: $(grep -F 'tieRound=' "${out}/k27-scheduler-full.log" | grep -F 'default/podgroup-' | grep -o 'tieRound=[0-9]*' | cut -d= -f2 | sort -n | tail -1)"
} | tee "${out}/k27-summary.txt"
grep 'Failed to bind pod <default/spread-' "${out}/k27-scheduler-full.log" | cut -c1-260 | head -40 > "${out}/k27-scheduler.log" || true
rm -f "${out}/k27-scheduler-full.log"
kubectl delete deploy/spread --wait=true >/dev/null
kubectl delete validatingadmissionpolicybinding/vc015-deny-binding validatingadmissionpolicy/vc015-deny-binding >/dev/null
kubectl wait --for=delete pod -l app=spread --timeout=60s >/dev/null 2>&1 || true
log "done: ${out}"
