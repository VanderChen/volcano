#!/usr/bin/env bash
# Usage: toggle.sh <label>
#
# Changes deterministicTieBreakEnable through the scheduler ConfigMap only,
# while a job that cannot be placed stays pending, and checks that the running
# scheduler follows without a restart: on, key removed, on again, a value that
# is not a boolean, on again. Then restarts the scheduler with the option on to
# show that the tie rounds, which are kept in memory, start over.
# Expects the changed scheduler image to be deployed (run.sh off|on leaves it).
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PHASE=p2
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
label="$1"
out="${here}/results/${label}"
mkdir -p "${out}"
: > "${out}/toggle.txt"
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
# job_rounds: the tie rounds logged for the pending job in the log on stdin, in order.
job_rounds() { grep -F 'job="default/stuck-' | grep -o 'tieRound=[0-9]*' | cut -d= -f2 | tr '\n' ' ' || true; }
rounds() { logs_since "$1" | job_rounds; }
# span <rounds...>: a short form of a list of rounds.
span() {
    if [[ $# -eq 0 ]]; then echo "none"; elif [[ $# -le 4 ]]; then echo "$*"; else echo "$1 $2 ... ${*: -1} ($# sessions)"; fi
}
observe() {
    # observe <since>: the rounds the scheduler logged for the pending job
    # before and after it logged that its options changed.
    sleep 8
    logs_since "$1" > "${out}/toggle.tmp"
    local changed before after
    changed="$(grep -n 'Search options of the allocate action changed' "${out}/toggle.tmp" | tail -1 | cut -d: -f1 || true)"
    changed="${changed:-0}"
    before="$(head -n "${changed}" "${out}/toggle.tmp" | job_rounds)"
    after="$(tail -n "+$((changed + 1))" "${out}/toggle.tmp" | job_rounds)"
    rm -f "${out}/toggle.tmp"
    # shellcheck disable=SC2086
    say "    tie rounds of the pending job, logged until the scheduler loaded the change: $(span ${before})"
    # shellcheck disable=SC2086
    say "    tie rounds of the pending job, logged in the 8s after it: $(span ${after})"
}

kubectl apply -f - >/dev/null <<YAML
apiVersion: batch.volcano.sh/v1alpha1
kind: Job
metadata:
  name: stuck
  namespace: default
spec:
  schedulerName: volcano
  minAvailable: 1
  queue: default
  tasks:
  - name: main
    replicas: 1
    template:
      spec:
        terminationGracePeriodSeconds: 0
        nodeSelector:
          vc015/scenario: ties
        containers:
        - name: main
          image: ${WORKLOAD_IMAGE}
          imagePullPolicy: IfNotPresent
          command: ["sleep", "3600"]
          resources:
            requests: {vc015.volcano.sh/slot: "8"}
            limits: {vc015.volcano.sh/slot: "8"}
YAML

step() {
    # step <description> <arguments> <expected value of the option>
    local since seconds
    since="$(now)"
    configure "$2"
    seconds="$(wait_for "${since}" "Search options of the allocate action changed.*deterministicTieBreak=$3")" || true
    say "$1: arguments $2 -> option $3 logged after ${seconds}s"
    logs_since "${since}" | grep 'Search options of the allocate action changed\|Could not parse argument' | sort -u -k4 | cut -c1-200 | head -3 | tee -a "${out}/toggle.txt"
    observe "${since}"
}

# Start from a known state: the option on and the rounds of the job advancing.
configure '{"deterministicTieBreakEnable": true}'
for _ in $(seq 1 150); do
    [[ -n "$(rounds "$(date -u -d '-4 seconds' +%Y-%m-%dT%H:%M:%SZ)")" ]] && break
    sleep 2
done
say "scheduler before: $(identity)"
say "option on: tie rounds of the pending job logged in the last 4s: $(rounds "$(date -u -d '-4 seconds' +%Y-%m-%dT%H:%M:%SZ)")"
step "remove the key" '{}' false
step "set the key again" '{"deterministicTieBreakEnable": true}' true
step "set a value that is not a boolean" '{"deterministicTieBreakEnable": 1}' false
step "set the key again" '{"deterministicTieBreakEnable": true}' true
say "scheduler after:  $(identity)"

since="$(now)"
previous="$(kubectl -n volcano-system get pod -l app=volcano-scheduler -o jsonpath='{.items[0].metadata.name}')"
kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
kubectl -n volcano-system wait --for=delete "pod/${previous}" --timeout=120s >/dev/null 2>&1 || true
say "restart the scheduler with the option on"
say "scheduler after the restart: $(identity)"
observe "${since}"
kubectl get pod stuck-main-0 -o jsonpath='pending pod: {.metadata.name} phase={.status.phase} node={.spec.nodeName}{"\n"}' | tee -a "${out}/toggle.txt"
kubectl delete job.batch.volcano.sh stuck --wait=true >/dev/null
