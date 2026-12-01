#!/usr/bin/env bash
# Usage: run-case.sh <volcano-worktree> <label> <case.yaml>
#
# Runs one benchmark case with the framework of the given worktree against the
# task 015 cluster and stores under results/<label>/<case>-<time>/:
#   test.log            output of the framework's test and report
#   metrics-before.txt  scheduler /metrics before the case
#   metrics-after.txt   scheduler /metrics after the case
#   scheduler.log       scheduler log lines written during the case
#   environment.txt     images, configuration and host load
# <label> names what is measured, for example "base-2006640ed".
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
source "${here}/env.sh"
worktree="$(cd "$1" && pwd)"
label="$2"
case_file="$(cd "$(dirname "$3")" && pwd)/$(basename "$3")"
case_name="$(basename "${case_file}" .yaml)"
out="${here}/results/${label}/${case_name}-$(date -u +%Y%m%dT%H%M%SZ)"
mkdir -p "${out}"

scheduler_pod() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler -o jsonpath='{.items[0].metadata.name}'
}
scrape() {
    kubectl get --raw "/api/v1/namespaces/volcano-system/pods/$(scheduler_pod):8080/proxy/metrics" > "$1"
}

{
    echo "label: ${label}"
    echo "case: ${case_name}"
    echo "framework worktree: ${worktree} @ $(git -C "${worktree}" rev-parse HEAD)"
    echo "kubernetes: $(kubectl version -o json | jq -r .serverVersion.gitVersion)"
    echo "nodes: $(kubectl get nodes --no-headers | wc -l), hypernodes: $(kubectl get hypernodes --no-headers | wc -l)"
    kubectl -n volcano-system get pod -l app=volcano-scheduler \
        -o jsonpath='{range .items[*]}scheduler image: {.spec.containers[0].image}{"\n"}scheduler imageID: {.status.containerStatuses[0].imageID}{"\n"}{end}'
    echo "scheduler configuration:"
    kubectl -n volcano-system exec deploy/volcano-scheduler -- cat /volcano.scheduler/volcano-scheduler-configmap | sed 's/^/    /'
    echo "host load average before: $(cut -d' ' -f1-3 /proc/loadavg)"
} > "${out}/environment.txt"

started="$(date -u +%Y-%m-%dT%H:%M:%SZ)"
scrape "${out}/metrics-before.txt"
set +e
make -C "${worktree}/benchmark" test-config SCENARIO=gang CONFIG="${case_file}" > "${out}/test.log" 2>&1
rc=$?
set -e
scrape "${out}/metrics-after.txt"
# The framework writes its report next to its own logs; keep this run's copy.
report="$(find "${worktree}/benchmark/results" -name 'report-*.json' -newer "${out}/metrics-before.txt" | sort | tail -1)"
if [[ -n "${report}" ]]; then
    cp "${report}" "${out}/"
fi
kubectl -n volcano-system get pods -o custom-columns=NAME:.metadata.name,RESTARTS:.status.containerStatuses[0].restartCount,STARTED:.status.startTime --no-headers > "${out}/volcano-pods-after.txt"
kubectl -n volcano-system logs "$(scheduler_pod)" --since-time="${started}" > "${out}/scheduler.log" 2>/dev/null || true
echo "host load average after: $(cut -d' ' -f1-3 /proc/loadavg)" >> "${out}/environment.txt"
echo "test exit code: ${rc}" >> "${out}/environment.txt"
echo "${out}"
exit "${rc}"
