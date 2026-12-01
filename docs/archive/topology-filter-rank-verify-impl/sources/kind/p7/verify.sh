#!/usr/bin/env bash
# Usage: verify.sh <worktree of P7b> <worktree of P8> [<worktree of P8 before the review fixes>]
#
# The whole Kind verification of P7b (the usable region of required PodGroup
# anti-affinity) and P8 (the node filter of the queue in the node view) in one
# command: creates the cluster vc-015-p7 (one control-plane node and eight
# workers), builds the scheduler of both worktrees, runs every configuration,
# compares them and deletes the cluster and the two images, also when a step
# fails. Results of an earlier run are kept under another name.
#
#   base      unmodified scheduler                                  every scenario
#   base-key  unmodified scheduler, the new arguments set           hb controls empty queue queue-cache stack
#   off       P7b, argument off                                     every scenario
#   on        P7b, antiaffinity.usable-region.enable                every scenario but queue, queue-cache
#   on-all    P7b, the usable region and the four search options    every scenario but queue, queue-cache
#   toggle    P7b, the argument changed by the ConfigMap only; then the unmodified scheduler (toggle.sh)
#   p8-off    P8, hyperNodeQueueNodeFilterEnable off                queue queue-cache stack
#   p8-on     P8, hyperNodeQueueNodeFilterEnable                    queue queue-cache stack
#   p8-on-all P8, every argument of the stack on                    hb controls queue queue-cache stack
#
#   p8-prefix-on  only with the third worktree: that scheduler with
#             hyperNodeQueueNodeFilterEnable                        queue-cache
#
# The four search options are hyperNodeRankVerifyEnable, hyperNodeFitBoundEnable,
# deterministicTieBreakEnable and subGroupJobRankVerifyEnable.
#
# ONLY_SCENARIOS="<scenario>..." creates the cluster again and runs only these
# scenarios, in the configurations that have them, adding to the results of the
# full run of the same commits.
#
# The unmodified scheduler is volcanosh/vc-scheduler:<BASE_TAG>, which must
# exist locally together with the controller and webhook images of that tag
# (BASE_TAG defaults to the starting commit of task 015).
#
# The host is shared: the kubeconfig of the cluster and the temporary files are
# kept in a directory of their own (VC015_SCRATCH, by default
# .015-p7-kind-scratch at the root of the workspace), not in ~/.kube or /tmp.
# KEEP_CLUSTER=1 leaves the cluster and the images for inspection.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ $# -lt 2 || $# -gt 3 ]]; then echo "usage: $0 <worktree of P7b> <worktree of P8> [<worktree of P8 before the review fixes>]" >&2; exit 2; fi
p7b="$(cd "$1" && pwd)"; p8="$(cd "$2" && pwd)"
p8_before=""; if [[ $# -eq 3 ]]; then p8_before="$(cd "$3" && pwd)"; fi
export PHASE=p7
base_tag="${BASE_TAG:-2006640ed881e632119eedb9d3fac82819402301}"
scratch="${VC015_SCRATCH:-$(cd "${here}/../../../../.." && pwd)/.015-p7-kind-scratch}"
export VC015_KUBECONFIG_DIR="${VC015_KUBECONFIG_DIR:-${scratch}/kube}"
export TMPDIR="${scratch}/tmp"
mkdir -p "${TMPDIR}"
export KIND_CONFIG="${here}/kind-config.yaml"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
p8_tag="${IMAGE_TAG}-p8"
p8_before_tag="${IMAGE_TAG}-p8-prefix"
results="${here}/results-${PHASE}"

say() { echo "=== $(date -u +%H:%M:%S) $* ==="; }
cleanup() {
    status=$?
    if [[ "${KEEP_CLUSTER:-}" == 1 ]]; then
        say "KEEP_CLUSTER=1: cluster ${CLUSTER_NAME} and the images are left; delete them with PHASE=${PHASE} ${here}/../common/cluster.sh down"
        exit "${status}"
    fi
    say "cleanup (exit status ${status})"
    "${here}/../common/cluster.sh" down 2>&1 | tail -2 || true
    docker rmi "volcanosh/vc-scheduler:${IMAGE_TAG}" "volcanosh/vc-scheduler:${p8_tag}" 2>&1 | sed 's/^/    /' || true
    if [[ -n "${p8_before}" ]]; then docker rmi "volcanosh/vc-scheduler:${p8_before_tag}" 2>&1 | sed 's/^/    /' || true; fi
    rm -rf "${TMPDIR}"
    rmdir "${VC015_KUBECONFIG_DIR}" 2>/dev/null || true
    {
        echo "kind get clusters: $(kind get clusters 2>&1 | tr '\n' ' ')"
        echo "images of the task: $(docker images --format '{{.Repository}}:{{.Tag}}' | grep -E "vc-scheduler:${IMAGE_TAG}" | tr '\n' ' ')"
    } | tee -a "${results}/cleanup.txt"
    exit "${status}"
}

# ONLY_SCENARIOS="<scenario>..." runs these scenarios again, or for the first
# time, in the configurations that have them, and adds what they record to the
# results that are there; "toggle" stands for toggle.sh.
only="${ONLY_SCENARIOS:-}"
up_log="${results}/cluster-up.log"
if [[ -n "${only}" ]]; then
    if [[ ! -f "${results}/commits.txt" ]]; then echo "ONLY_SCENARIOS needs the results of a full run in ${results}" >&2; exit 2; fi
    up_log="${results}/cluster-up-${only// /-}.log"
    {
        echo "p7b: $(git -C "${p7b}" rev-parse HEAD) $(git -C "${p7b}" log -1 --format=%s)"
        echo "p8: $(git -C "${p8}" rev-parse HEAD) $(git -C "${p8}" log -1 --format=%s)"
    } > "${results}/commits-${only// /-}.txt"
    if ! diff <(sed -n '1,2p' "${results}/commits.txt") "${results}/commits-${only// /-}.txt" >/dev/null; then
        echo "the worktrees are not at the commits of the results in ${results}/commits.txt" >&2; exit 2
    fi
fi
if [[ -z "${only}" && -e "${results}" ]]; then
    previous="${results}-superseded-$(sed -n 's/^p7b: \([0-9a-f]\{9\}\).*/\1/p' "${results}/commits.txt" 2>/dev/null || true)-$(date -u +%Y%m%dT%H%M%SZ)"
    say "keep the results of the earlier run as ${previous}"
    mv "${results}" "${previous}"
fi
mkdir -p "${results}"
if [[ -z "${only}" ]]; then
    {
        echo "p7b: $(git -C "${p7b}" rev-parse HEAD) $(git -C "${p7b}" log -1 --format=%s)"
        echo "p8: $(git -C "${p8}" rev-parse HEAD) $(git -C "${p8}" log -1 --format=%s)"
        echo "base: volcanosh/vc-scheduler:${base_tag}"
        echo "worktrees clean: p7b $([[ -z "$(git -C "${p7b}" status --porcelain)" ]] && echo yes || echo NO), p8 $([[ -z "$(git -C "${p8}" status --porcelain)" ]] && echo yes || echo NO)"
        if [[ -n "${p8_before}" ]]; then echo "p8 before the review fixes (label p8-prefix-on): $(git -C "${p8_before}" rev-parse HEAD) $(git -C "${p8_before}" log -1 --format=%s)"; fi
    } | tee "${results}/commits.txt"
fi
trap cleanup EXIT

if kind get clusters 2>/dev/null | grep -qx "${CLUSTER_NAME}"; then
    say "delete the cluster ${CLUSTER_NAME} that an earlier run left"
    "${here}/../common/cluster.sh" down 2>&1 | tail -1
fi
say "cluster ${CLUSTER_NAME} and the scheduler of P7b (log: ${up_log})"
"${here}/../common/cluster.sh" up "${p7b}" "${base_tag}" > "${up_log}" 2>&1
say "the scheduler of P8 as volcanosh/vc-scheduler:${p8_tag}"
{
    echo "=== build volcanosh/vc-scheduler:${p8_tag} from ${p8} @ $(git -C "${p8}" rev-parse --short HEAD) ==="
    make -C "${p8}" vc-scheduler-image TAG="${p8_tag}" FORCE_REBUILD=true
    kind load docker-image "volcanosh/vc-scheduler:${p8_tag}" --name "${CLUSTER_NAME}"
    if [[ -n "${p8_before}" ]]; then
        echo "=== build volcanosh/vc-scheduler:${p8_before_tag} from ${p8_before} @ $(git -C "${p8_before}" rev-parse --short HEAD) ==="
        make -C "${p8_before}" vc-scheduler-image TAG="${p8_before_tag}" FORCE_REBUILD=true
        kind load docker-image "volcanosh/vc-scheduler:${p8_before_tag}" --name "${CLUSTER_NAME}"
        echo "local image id of volcanosh/vc-scheduler:${p8_before_tag}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${p8_before_tag}")"
    fi
    echo "local image id of volcanosh/vc-scheduler:${IMAGE_TAG}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${IMAGE_TAG}")"
    echo "local image id of volcanosh/vc-scheduler:${p8_tag}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${p8_tag}")"
    echo "local image id of volcanosh/vc-scheduler:${base_tag}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${base_tag}")"
    kubectl get nodes -o wide
} >> "${up_log}" 2>&1

usable_region='{"antiaffinity.usable-region.enable": true}'
search='"hyperNodeRankVerifyEnable": true, "hyperNodeFitBoundEnable": true, "deterministicTieBreakEnable": true, "subGroupJobRankVerifyEnable": true'
queue_filter='"hyperNodeQueueNodeFilterEnable": true'
p7_scenarios="hb controls empty churn mutual recover nominated irregular cache grow stack"
every_scenario="${p7_scenarios} queue queue-cache"
failed=""
run() {
    # run <label> <scenarios or "all"> <image tag> <allocate arguments> <group-topology-affinity arguments>
    # A configuration that fails is reported at the end; the others still run.
    local scenarios="$2" scenario selected=""
    if [[ -n "${only}" ]]; then
        # Only the scenarios named by ONLY_SCENARIOS, where the configuration runs them.
        if [[ "${scenarios}" == all ]]; then scenarios="${every_scenario}"; fi
        for scenario in ${scenarios}; do
            if [[ " ${only} " == *" ${scenario} "* ]]; then selected+="${selected:+ }${scenario}"; fi
        done
        if [[ -z "${selected}" ]]; then return; fi
        scenarios="${selected}"
    fi
    say "$1${only:+ (${scenarios})}"
    if [[ "${scenarios}" == all ]]; then scenarios=""; fi
    if ! SCENARIOS="${scenarios}" "${here}/run.sh" "$1" "$3" "$4" "$5" >> "${results}/$1.log" 2>&1; then
        say "$1 FAILED; see ${results}/$1.log"
        failed+=" $1"
    fi
}
run base all "${base_tag}" '{}' '{}'
run base-key "hb controls empty queue queue-cache stack" "${base_tag}" "{${queue_filter}}" "${usable_region}"
run off all "${IMAGE_TAG}" '{}' '{}'
run on "${p7_scenarios}" "${IMAGE_TAG}" '{}' "${usable_region}"
run on-all "${p7_scenarios}" "${IMAGE_TAG}" "{${search}}" "${usable_region}"
if [[ -z "${only}" || " ${only} " == *" toggle "* ]]; then
    say "toggle"
    if ! "${here}/toggle.sh" toggle "${IMAGE_TAG}" "${base_tag}" > "${results}/toggle.log" 2>&1; then
        say "toggle FAILED; see ${results}/toggle.log"
        failed+=" toggle"
    fi
fi
run p8-off "queue queue-cache stack" "${p8_tag}" '{}' '{}'
run p8-on "queue queue-cache stack" "${p8_tag}" "{${queue_filter}}" '{}'
run p8-on-all "hb controls queue queue-cache stack" "${p8_tag}" "{${queue_filter}, ${search}}" "${usable_region}"
# A control for queue-cache: the scheduler of P8 before the review fixes, with
# the option, is expected to leave the job pending for the maximum skip time.
if [[ -n "${p8_before}" ]]; then run p8-prefix-on queue-cache "${p8_before_tag}" "{${queue_filter}}" '{}'; fi

say "compare"
compared=0
"${here}/compare.sh" > "${results}/compare.txt" 2>&1 || compared=1
grep -c '^ok: ' "${results}/compare.txt" | sed 's/^/checks that are ok: /'
grep '^NOT AS EXPECTED' "${results}/compare.txt" || true
if [[ -n "${failed}" ]]; then say "configurations that failed:${failed}"; exit 1; fi
if [[ "${compared}" != 0 ]]; then say "some checks are not as expected; see ${results}/compare.txt"; exit 1; fi
say "every configuration ran and every check is ok"
