#!/usr/bin/env bash
# Usage: hypernode.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>'
#
# HyperNode scenario of P2: four racks of one worker each tie as the HyperNode
# of a job that must fit into one rack. The same PodGroup (same namespace and
# name) is submitted and deleted several times. With random choices the job
# lands in different racks; with the deterministic tie-break it lands in the
# same rack every time. Results go to results/<label>/hypernode*.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PHASE=p2
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
label="$1"; scheduler_tag="$2"; arguments="$3"
out="${here}/results/${label}"
mkdir -p "${out}"
submissions="${HYPERNODE_SUBMISSIONS:-8}"
log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/hypernode-run.log"; }
scheduler_logs() { kubectl -n volcano-system logs deploy/volcano-scheduler --since-time="$1" 2>/dev/null || true; }

workers=($(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort))
log "create one rack per worker: ${workers[*]}"
for i in "${!workers[@]}"; do
    kubectl apply -f - >/dev/null <<YAML
apiVersion: topology.volcano.sh/v1alpha1
kind: HyperNode
metadata:
  name: vc015-rack-${i}
spec:
  tier: 1
  tierName: rack
  members:
  - type: Node
    selector:
      exactMatch:
        name: ${workers[$i]}
YAML
done

log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}, network-topology-aware enabled"
sed "s|__ALLOCATE_ARGUMENTS__|${arguments}|" "${here}/scheduler-conf-topology.tmpl.yaml" | kubectl apply -f - >/dev/null 2>&1
kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=volcanosh/vc-scheduler:${scheduler_tag}" >/dev/null
kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
sleep 5
{
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}{end}'
    echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec deploy/volcano-scheduler -- sha256sum /vc-scheduler | cut -d' ' -f1)"
    echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
    echo "scheduler configuration:"
    kubectl -n volcano-system exec deploy/volcano-scheduler -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
    echo "racks:"
    kubectl get hypernodes -o jsonpath='{range .items[*]}    {.metadata.name} tier={.spec.tier} node={.spec.members[0].selector.exactMatch.name}{"\n"}{end}'
    echo "CPU and memory requested on the workers (equal requests make the racks tie):"
    for node in "${workers[@]}"; do
        echo "    ${node}: $(kubectl get pods -A --field-selector="spec.nodeName=${node}" -o jsonpath='{range .items[*]}{.spec.containers[*].resources.requests}{end}')"
    done
} > "${out}/hypernode-environment.txt"

echo "submission seconds-until-running node rack tie-rounds-logged" > "${out}/hypernode.txt"
: > "${out}/hypernode-scheduler.log"
for i in $(seq 1 "${submissions}"); do
    started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"; t0="$(date +%s)"
    kubectl apply -f "${here}/hypernode-job.yaml" >/dev/null
    seconds="timeout"
    for _ in $(seq 1 60); do
        if [[ "$(kubectl get pod fixed-0 -o jsonpath='{.status.phase}' 2>/dev/null)" == "Running" ]]; then seconds="$(( $(date +%s) - t0 ))"; break; fi
        sleep 1
    done
    node="$(kubectl get pod fixed-0 -o jsonpath='{.spec.nodeName}' 2>/dev/null || true)"
    rack="$(kubectl get hypernodes -o jsonpath="{range .items[?(@.spec.members[0].selector.exactMatch.name=='${node}')]}{.metadata.name}{end}" 2>/dev/null || true)"
    scheduler_logs "${started}" | grep -F -e 'job="default/fixed"' -e 'Binding Task <default/fixed-0>' > "${out}/hypernode-${i}.tmp" || true
    rounds="$(grep -o 'tieRound=[0-9]*' "${out}/hypernode-${i}.tmp" | cut -d= -f2 | tr '\n' ',' || true)"
    echo "${i} ${seconds} ${node:-none} ${rack:-none} ${rounds:-n/a}" | tee -a "${out}/hypernode.txt"
    grep 'tieRound=\|Binding Task' "${out}/hypernode-${i}.tmp" | cut -c1-220 | head -12 >> "${out}/hypernode-scheduler.log" || true
    rm -f "${out}/hypernode-${i}.tmp"
    kubectl delete -f "${here}/hypernode-job.yaml" --wait=true >/dev/null
    kubectl wait --for=delete pod/fixed-0 --timeout=60s >/dev/null 2>&1 || true
done
{
    echo "racks used by ${submissions} submissions of the same PodGroup:"
    awk 'NR>1 {print $4}' "${out}/hypernode.txt" | sort | uniq -c
} | tee "${out}/hypernode-summary.txt"
kubectl delete hypernodes --all >/dev/null
log "done: ${out}"
