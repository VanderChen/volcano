#!/usr/bin/env bash
# Usage: verify.sh <worktree of P6>
#
# The whole Kind verification of P6 (subGroupJobRankVerifyEnable: ranking the
# job-level HyperNodes of a job with SubGroups) in one command: creates the
# cluster vc-015-p6 (one control-plane node and eight workers), builds the
# scheduler of the worktree as volcanosh/vc-scheduler:dev-015-p6, runs every
# configuration, compares them and deletes the cluster and the image, also
# when a step fails. Results of an earlier run are kept under another name.
#
#   base      unmodified scheduler, arguments {}                       every scenario, ghost
#   base-key  unmodified scheduler, both new keys set                  zones nofit differs elastic
#   off       P6, arguments {}                                         every scenario, ghost
#   alone     P6, subGroupJobRankVerifyEnable only                     every scenario
#   rank      P6, hyperNodeRankVerifyEnable only (as before P6)        every scenario
#   on        P6, hyperNodeRankVerifyEnable and subGroupJobRankVerifyEnable   every scenario
#   on-all    P6, both plus hyperNodeFitBoundEnable and deterministicTieBreakEnable   every scenario
#   toggle    P6, the arguments changed by the ConfigMap only (toggle.sh)
#
# run.sh describes the scenarios, compare.sh what is expected of them. The
# script exits with 0 only when every configuration ran and compare.sh found
# everything as expected; results-p6/compare.txt has the details.
#
# The unmodified scheduler is volcanosh/vc-scheduler:<BASE_TAG>, which must
# exist locally together with the controller and webhook images of that tag
# (BASE_TAG defaults to the starting commit of task 015).
#
# The host is shared: the kubeconfig of the cluster and the temporary files are
# kept in a directory of their own (VC015_SCRATCH, by default
# .015-p6-kind-scratch at the root of the workspace), not in ~/.kube or /tmp.
# KEEP_CLUSTER=1 leaves the cluster and the image for inspection.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ $# -ne 1 ]]; then echo "usage: $0 <worktree of P6>" >&2; exit 2; fi
worktree="$(cd "$1" && pwd)"
export PHASE=p6
base_tag="${BASE_TAG:-2006640ed881e632119eedb9d3fac82819402301}"
scratch="${VC015_SCRATCH:-$(cd "${here}/../../../../.." && pwd)/.015-p6-kind-scratch}"
export VC015_KUBECONFIG_DIR="${VC015_KUBECONFIG_DIR:-${scratch}/kube}"
export TMPDIR="${scratch}/tmp"
mkdir -p "${TMPDIR}"
export KIND_CONFIG="${here}/kind-config.yaml"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
results="${here}/results-${PHASE}"
failed=""

say() { echo "=== $(date -u +%H:%M:%S) $* ==="; }
cleanup() {
    status=$?
    if [[ "${KEEP_CLUSTER:-}" == 1 ]]; then
        say "KEEP_CLUSTER=1: cluster ${CLUSTER_NAME} and the image are left; delete them with PHASE=${PHASE} VC015_KUBECONFIG_DIR=${VC015_KUBECONFIG_DIR} ${here}/../common/cluster.sh down and docker rmi volcanosh/vc-scheduler:${IMAGE_TAG}"
        exit "${status}"
    fi
    say "cleanup (exit status ${status})"
    "${here}/../common/cluster.sh" down 2>&1 | tail -2 || true
    docker rmi "volcanosh/vc-scheduler:${IMAGE_TAG}" 2>&1 | sed 's/^/    /' || true
    rm -rf "${TMPDIR}"
    rmdir "${VC015_KUBECONFIG_DIR}" 2>/dev/null || true
    rmdir "${scratch}" 2>/dev/null || true
    {
        echo "kind get clusters: $(kind get clusters 2>&1 | tr '\n' ' ')"
        echo "images of the phase: $(docker images --format '{{.Repository}}:{{.Tag}}' | { grep -E "vc-scheduler:${IMAGE_TAG}$" || true; } | tr '\n' ' ')"
        echo "kubeconfig of the cluster: $([[ -e "${KUBECONFIG}" ]] && echo "still there: ${KUBECONFIG}" || echo removed)"
    } | tee "${results}/cleanup.txt"
    exit "${status}"
}

if [[ -e "${results}" ]]; then
    previous="${results}-superseded-$(sed -n 's/^p6: \([0-9a-f]\{9\}\).*/\1/p' "${results}/commits.txt" 2>/dev/null || true)-$(date -u +%Y%m%dT%H%M%SZ)"
    say "keep the results of the earlier run as ${previous}"
    mv "${results}" "${previous}"
fi
mkdir -p "${results}"
{
    echo "p6: $(git -C "${worktree}" rev-parse HEAD) $(git -C "${worktree}" log -1 --format=%s)"
    echo "base: volcanosh/vc-scheduler:${base_tag}"
    echo "worktree clean: $([[ -z "$(git -C "${worktree}" status --porcelain)" ]] && echo yes || echo NO)"
    echo "started: $(date -u +%Y-%m-%dT%H:%M:%SZ)"
} | tee "${results}/commits.txt"
trap cleanup EXIT

say "cluster ${CLUSTER_NAME} and the scheduler of P6 (log: ${results}/cluster-up.log)"
"${here}/../common/cluster.sh" up "${worktree}" "${base_tag}" > "${results}/cluster-up.log" 2>&1
{
    echo "local image id of volcanosh/vc-scheduler:${base_tag}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${base_tag}")"
    kubectl get nodes -o wide
} >> "${results}/cluster-up.log" 2>&1

rank='"hyperNodeRankVerifyEnable": true'
subgroup='"subGroupJobRankVerifyEnable": true'
others='"hyperNodeFitBoundEnable": true, "deterministicTieBreakEnable": true'
run() {
    # run <label> <scenarios or "all"> <image tag> <allocate arguments>
    say "$1"
    if [[ "$2" == all ]]; then
        "${here}/run.sh" "$1" "$3" "$4" > "${results}/$1.log" 2>&1 || { failed+=" $1"; say "$1 FAILED; see ${results}/$1.log"; }
    else
        SCENARIOS="$2" "${here}/run.sh" "$1" "$3" "$4" > "${results}/$1.log" 2>&1 || { failed+=" $1"; say "$1 FAILED; see ${results}/$1.log"; }
    fi
}
# "ghost" (a HyperNode deleted while its parent lists it) is not about P6; it is
# run for the unmodified scheduler and for P6 without arguments, last, because
# it leaves the scheduler with stale HyperNodes until the next restart.
every="zones bestfails nofit pvc plain waits waits-all differs elastic"
run base "${every} ghost" "${base_tag}" '{}'
run base-key "zones nofit differs elastic" "${base_tag}" "{${rank}, ${subgroup}}"
run off "${every} ghost" "${IMAGE_TAG}" '{}'
run alone all "${IMAGE_TAG}" "{${subgroup}}"
run rank all "${IMAGE_TAG}" "{${rank}}"
run on all "${IMAGE_TAG}" "{${rank}, ${subgroup}}"
run on-all all "${IMAGE_TAG}" "{${rank}, ${subgroup}, ${others}}"
say "toggle"
"${here}/toggle.sh" toggle "${IMAGE_TAG}" > "${results}/toggle.log" 2>&1 || { failed+=" toggle"; say "toggle FAILED; see ${results}/toggle.log"; }

say "compare"
compared=0
"${here}/compare.sh" > "${results}/compare.txt" 2>&1 || compared=$?
grep -E '^(DIFFERENT|NOT AS EXPECTED|RESULT)' "${results}/compare.txt" || true
echo "finished: $(date -u +%Y-%m-%dT%H:%M:%SZ)" >> "${results}/commits.txt"
if [[ -n "${failed}" ]]; then say "configurations that failed to run:${failed}"; exit 1; fi
if [[ "${compared}" != 0 ]]; then say "compare.sh found results that are not as expected; see ${results}/compare.txt"; exit 1; fi
say "everything is as expected; see ${results}/compare.txt"
