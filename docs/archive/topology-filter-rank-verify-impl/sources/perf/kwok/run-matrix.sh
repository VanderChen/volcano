#!/usr/bin/env bash
# Usage: run-matrix.sh <framework-worktree> <changed-worktree> <configs-file> <rounds> <case.yaml>...
#
# End-to-end comparison on Kind + KWOK (1 Kind node, KWOK_NODE_COUNT fake nodes):
# the unmodified scheduler against the scheduler of <changed-worktree> under
# several configurations, the same cases for each, <rounds> times, round by
# round so that drift of the host is spread over the configurations.
#
#   <framework-worktree>  a worktree at the task's base commit: its benchmark/
#                         framework drives the test and its images (tagged with
#                         the commit, already built) are the unmodified build
#   <changed-worktree>    the scheduler under test; built once as
#                         volcanosh/vc-scheduler:dev-015-bench
#   <configs-file>        lines "<label>|<base or changed>|<allocate arguments as
#                         a JSON object>|<group-topology-affinity arguments as a
#                         JSON object>"; "#" starts a comment
#
# Environment:
#   VC015_PENDING  a manifest applied before the cases of every configuration
#                  and deleted after them (jobs that stay pending while the
#                  cases run), optional
#
# Results: results/<label>/<case>-<time>/ (run-case.sh); the cluster, the image
# of the changed build and the kubeconfig are removed when the script ends,
# also on failure. Host limits (workspace AGENTS.md): run it alone, no other
# heavy job on the host; it refuses to start next to other Kind nodes.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
# shellcheck source=env.sh
source "${here}/env.sh"
export GOFLAGS="${GOFLAGS:--p=4}" GOMAXPROCS="${GOMAXPROCS:-8}"

framework="$(cd "$1" && pwd)"
changed="$(cd "$2" && pwd)"
configs="$(cd "$(dirname "$3")" && pwd)/$(basename "$3")"
rounds="$4"
shift 4
cases=("$@")
base_tag="$(git -C "${framework}" rev-parse --verify HEAD)"
changed_tag="dev-015-bench"
changed_image="volcanosh/vc-scheduler:${changed_tag}"

log() { echo "=== $(date -u +%H:%M:%S) $* ==="; }

cleanup() {
    local rc=$?
    trap - EXIT INT TERM
    log "cleanup (exit code ${rc})"
    kind delete cluster --name "${CLUSTER_NAME}" 2>&1 | tail -1 || true
    rm -f "${KUBECONFIG}" "${framework}/benchmark/kubeconfig"
    docker image rm "${changed_image}" >/dev/null 2>&1 || true
    {
        echo "kind clusters: $(kind get clusters 2>/dev/null | tr '\n' ' ')"
        echo "images of the changed build: $(docker images --format '{{.Repository}}:{{.Tag}}' | grep -c "${changed_tag}" || true)"
    } | tee "${here}/results/cleanup.txt"
    exit "${rc}"
}
trap cleanup EXIT INT TERM

limit=$(( $(nproc) * 85 / 100 ))
load="$(cut -d' ' -f1 /proc/loadavg)"
if (( ${load%.*} >= limit / 4 )); then
    echo "load average ${load}: a benchmark needs a quiet host (below $(( limit / 4 )))" >&2
    exit 1
fi
if [[ "$(docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l)" != 0 ]]; then
    echo "other Kind nodes are running; the benchmark runs alone" >&2
    exit 1
fi

apply_config() {
    local build="$1" allocate_arguments="$2" affinity_arguments="$3" image
    case "${build}" in
    base) image="volcanosh/vc-scheduler:${base_tag}" ;;
    changed) image="${changed_image}" ;;
    *) echo "unknown build ${build}" >&2; return 1 ;;
    esac
    sed -e "s|__ALLOCATE_ARGUMENTS__|${allocate_arguments}|" \
        -e "s|__GROUP_TOPOLOGY_AFFINITY_ARGUMENTS__|${affinity_arguments}|" \
        "${here}/scheduler-conf-matrix.tmpl.yaml" | kubectl apply -f - >/dev/null
    kubectl -n volcano-system set image deploy/volcano-scheduler "*=${image}" >/dev/null
    kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
    kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=240s >/dev/null
    # The scheduler needs a few sessions to build its cache of 1,000 nodes.
    sleep 20
}

"${here}/setup.sh" "${framework}" cluster load-images load-exporter nodes volcano hypernodes monitoring
"${here}/../../kind/common/build-scheduler-image.sh" "${changed}" "${changed_tag}"
kind load docker-image "${changed_image}" --name "${CLUSTER_NAME}"
mkdir -p "${here}/results"
{
    echo "framework and unmodified build: ${framework} @ ${base_tag}"
    echo "changed build: ${changed} @ $(git -C "${changed}" rev-parse HEAD) as ${changed_image} ($(docker image inspect --format '{{.Id}}' "${changed_image}"))"
    echo "configurations:"
    grep -v '^#' "${configs}" | sed 's/^/    /'
    echo "rounds: ${rounds}; cases: ${cases[*]}; pending manifest: ${VC015_PENDING:-none}"
    echo "KWOK nodes: ${KWOK_NODE_COUNT}, racks: ${TOPOLOGY_RACKS}, spines: ${TOPOLOGY_SPINES}"
    echo "host: $(nproc) CPUs, load average $(cut -d' ' -f1-3 /proc/loadavg)"
} | tee "${here}/results/matrix-$(date -u +%Y%m%dT%H%M%SZ).txt"

for round in $(seq 1 "${rounds}"); do
    while IFS='|' read -r label build allocate_arguments affinity_arguments; do
        [[ -z "${label}" || "${label}" == \#* ]] && continue
        log "round ${round}: ${label} (${build}; allocate ${allocate_arguments}; group-topology-affinity ${affinity_arguments})"
        apply_config "${build}" "${allocate_arguments}" "${affinity_arguments}"
        if [[ -n "${VC015_PENDING:-}" ]]; then
            kubectl apply -f "${VC015_PENDING}" >/dev/null
            sleep 15
        fi
        for case_file in "${cases[@]}"; do
            "${here}/run-case.sh" "${framework}" "${label}" "${case_file}" || log "case ${case_file} failed for ${label}"
        done
        if [[ -n "${VC015_PENDING:-}" ]]; then
            kubectl delete -f "${VC015_PENDING}" --wait=true --timeout=180s >/dev/null || true
        fi
    done < "${configs}"
done

labels=()
while IFS='|' read -r label _; do
    [[ -z "${label}" || "${label}" == \#* ]] && continue
    labels+=("${here}/results/${label}")
done < "${configs}"
uv run --no-project python "${here}/summarize.py" "${labels[@]}" | tee "${here}/results/SUMMARY-matrix.txt"
