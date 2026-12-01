#!/usr/bin/env bash
# Usage: verify.sh <worktree of P9a> [<worktree of P9c> [<worktree of P9b>]]
#
# The whole Kind verification of P9 (when the search finds no HyperNode for a
# job with SubGroups, the job is tried again with other orders of its
# SubGroups; allocate argument subJobOrderRetryEnable) in one command: creates
# the cluster vc-015-p9 (one control-plane node and eight workers), builds the
# scheduler of the worktrees, runs every configuration, compares them
# (compare.sh -> results-p9/compare.txt, which ends with the line "RESULT: ...")
# and deletes the cluster, the images it built and the kubeconfig, also when a
# step fails or the script is interrupted (results-p9/cleanup.txt). The exit
# status is 0 only if every configuration ran and every check is as expected.
# Results of an earlier run are kept under another name.
#
#   base        unmodified scheduler                                   the scenarios of P9a without the cache, k32 and redo; kind1
#   base-key    unmodified scheduler, subJobOrderRetryEnable set       k4 k5 k24 regress
#   off         P9a, no argument                                       the scenarios of P9a but redo; kind1 skip kind1c
#   on          P9a, subJobOrderRetryEnable                            the scenarios of P9a; kind1 skip
#   on-all      P9a, every argument of the stack and the usable region the scenarios of P9a but the cache
#   toggle      P9a, the argument changed by the ConfigMap only (toggle.sh)
#   p9c-off     P9c, no argument                                       k4 k5 k23 k24 regress
#   p9c-on      P9c, subJobOrderRetryEnable                            the scenarios of P9a; kind1 skip kind1c
#   p9c-on-all  P9c, every argument of the stack and the usable region as on-all, without k24, redo and k32; skip limit
#   p9b-off     P9b, no argument                                       k4 k5 k23 k24 regress kind1
#   p9b-on      P9b, subJobOrderRetryEnable                            the scenarios of P9a but region; kind1 reader skip kind1c fallback
#   p9b-on-all  P9b, every argument of the stack and the usable region as p9c-on-all; kind1 kind1x
#
# "The scenarios of P9a" are k4 k34 k37 k38 k36 k35 k23 k5 k24 regress pvc redo
# k32 k33 k33c k39 region; kind1, reader, kind1x, kind1c, fallback, skip and limit are
# about the kinds of SubGroups of P9b (run.sh describes every scenario). The
# configurations p9c-* run only with the second worktree and p9b-* only with
# the third. "Every argument
# of the stack" is subJobOrderRetryEnable, deterministicTieBreakEnable,
# hyperNodeRankVerifyEnable, hyperNodeFitBoundEnable,
# subGroupJobRankVerifyEnable and hyperNodeQueueNodeFilterEnable; the usable
# region is the argument antiaffinity.usable-region.enable of the plugin
# group-topology-affinity. run.sh describes the scenarios.
#
# The unmodified scheduler is volcanosh/vc-scheduler:<BASE_TAG>, which must
# exist locally together with the controller and webhook images of that tag
# (BASE_TAG defaults to the starting commit of task 015). The images are built
# with ../common/build-scheduler-image.sh, which bounds the compiler.
#
# The host is shared (workspace AGENTS.md, "Host Resource Limits"):
#   - The cluster has 9 nodes. It is not created while other Kind nodes on the
#     host would bring the total above 12, while the load or the memory of the
#     host is above the watermark, while inotify instances are short, or while
#     the root file system has less than VC015_MIN_FREE_GB (40) GB free (the
#     nine nodes and the three images take about 20); the script waits for up
#     to VC015_PREFLIGHT_WAIT seconds (1800) and then gives up. What is free on
#     the root file system is recorded again in cleanup.txt.
#   - The kubeconfig of the cluster and the temporary files are kept in a
#     directory of their own (VC015_SCRATCH, by default .015-p9-kind-scratch at
#     the root of the workspace), not in ~/.kube or /tmp.
#
# While developing the scripts:
#   ONLY_CONFIGS="<label>..."     runs only these configurations
#   ONLY_SCENARIOS="<scenario>..." runs only these scenarios in them
#   VC015_HOLD=<seconds>          creates the cluster and builds the images, then
#                                 waits that long, or until the file
#                                 <VC015_SCRATCH>/release exists, and cleans up.
#                                 run.sh and toggle.sh can be used meanwhile.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ $# -lt 1 || $# -gt 3 ]]; then echo "usage: $0 <worktree of P9a> [<worktree of P9c> [<worktree of P9b>]]" >&2; exit 2; fi
p9a="$(cd "$1" && pwd)"
p9c=""; if [[ $# -ge 2 ]]; then p9c="$(cd "$2" && pwd)"; fi
p9b=""; if [[ $# -ge 3 ]]; then p9b="$(cd "$3" && pwd)"; fi
export PHASE=p9
base_tag="${BASE_TAG:-2006640ed881e632119eedb9d3fac82819402301}"
scratch="${VC015_SCRATCH:-$(cd "${here}/../../../../.." && pwd)/.015-p9-kind-scratch}"
export VC015_KUBECONFIG_DIR="${VC015_KUBECONFIG_DIR:-${scratch}/kube}"
export TMPDIR="${scratch}/tmp"
mkdir -p "${TMPDIR}"
export KIND_CONFIG="${here}/kind-config.yaml"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
p9c_tag="${IMAGE_TAG}-p9c"
p9b_tag="${IMAGE_TAG}-p9b"
results="${here}/results-${PHASE}"
nodes_of_the_cluster=9
only_configs="${ONLY_CONFIGS:-}"
only_scenarios="${ONLY_SCENARIOS:-}"

say() { echo "=== $(date -u +%H:%M:%S) $* ==="; }
# The whole output of kind is read: a reader that stops at the first match
# kills the writer of the pipe, and with pipefail the pipeline counts as failed.
cluster_exists() { [[ -n "$(kind get clusters 2>/dev/null | grep -x "${CLUSTER_NAME}" || true)" ]]; }

for image in "volcanosh/vc-scheduler:${base_tag}" "volcanosh/vc-controller-manager:${base_tag}" "volcanosh/vc-webhook-manager:${base_tag}" "${WORKLOAD_IMAGE}"; do
    if ! docker image inspect "${image}" >/dev/null 2>&1; then echo "the image ${image} does not exist locally" >&2; exit 2; fi
done

other_kind_nodes() {
    # Kind nodes on the host that are not of this cluster.
    docker ps --filter label=io.x-k8s.kind.cluster --format '{{.Label "io.x-k8s.kind.cluster"}}' | { grep -vcx "${CLUSTER_NAME}" || true; }
}
preflight() {
    # Waits until the host has room for the cluster, or gives up.
    local deadline=$(( $(date +%s) + ${VC015_PREFLIGHT_WAIT:-1800} )) reason load limit others inotify inotify_limit free_gb
    limit=$(( $(nproc) * 85 / 100 ))
    while :; do
        reason=""
        load="$(cut -d' ' -f1 /proc/loadavg)"
        others="$(other_kind_nodes)"
        inotify="$(find /proc/[0-9]*/fd -lname anon_inode:inotify 2>/dev/null | wc -l)"
        inotify_limit="$(sysctl -n fs.inotify.max_user_instances)"
        free_gb="$(df -BG --output=avail / | tail -n 1 | tr -dc '0-9')"
        if (( others + nodes_of_the_cluster > 12 )); then
            reason="${others} other Kind nodes on the host: with the ${nodes_of_the_cluster} of this cluster more than 12"
        elif (( ${load%.*} >= limit )); then
            reason="load average ${load} is not below ${limit} (85% of the CPUs)"
        elif (( $(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a < 15*t)}' /proc/meminfo) )); then
            reason="less than 15% of the memory is available"
        elif (( 100 * inotify >= 70 * inotify_limit )); then
            reason="${inotify} inotify instances in use, 70% or more of ${inotify_limit}"
        elif (( free_gb < ${VC015_MIN_FREE_GB:-40} )); then
            reason="${free_gb} GB free on the root file system, less than ${VC015_MIN_FREE_GB:-40}"
        fi
        if [[ -z "${reason}" ]]; then
            echo "host: load average ${load} (limit ${limit}), $(awk '/MemAvailable/ {printf "%.0f GB available", $2/1048576}' /proc/meminfo), ${others} other Kind nodes, ${inotify} of ${inotify_limit} inotify instances, ${free_gb} GB free on / ($(df -h / | tail -n 1 | awk '{ print $5 " used" }'))"
            return 0
        fi
        if (( $(date +%s) >= deadline )); then echo "the host has no room for the cluster: ${reason}" >&2; return 1; fi
        echo "waiting: ${reason}" >&2
        sleep 60
    done
}

created=0
cleanup() {
    status=$?
    trap - EXIT INT TERM
    say "cleanup (exit status ${status})"
    if [[ "${created}" == 1 ]] || cluster_exists; then
        "${here}/../common/cluster.sh" down 2>&1 | tail -2 || true
    fi
    for tag in "${IMAGE_TAG}" "${p9c_tag}" "${p9b_tag}"; do
        if docker image inspect "volcanosh/vc-scheduler:${tag}" >/dev/null 2>&1; then
            docker rmi "volcanosh/vc-scheduler:${tag}" 2>&1 | sed 's/^/    /' || true
        fi
    done
    rm -f "${KUBECONFIG}" "${scratch}/release"
    rm -rf "${TMPDIR}"
    rmdir "${VC015_KUBECONFIG_DIR}" 2>/dev/null || true
    mkdir -p "${results}"
    {
        echo "cleanup at $(date -u +%Y-%m-%dT%H:%M:%SZ), exit status of the run ${status}"
        echo "kind get clusters: $(kind get clusters 2>&1 | tr '\n' ' ')"
        echo "docker images | grep ${IMAGE_TAG}: $(docker images --format '{{.Repository}}:{{.Tag}}' | { grep -F "${IMAGE_TAG}" || true; } | tr '\n' ' ')"
        echo "kubeconfig ${KUBECONFIG}: $([[ -e "${KUBECONFIG}" ]] && echo "still there" || echo removed)"
        echo "temporary directory ${TMPDIR}: $([[ -e "${TMPDIR}" ]] && echo "still there" || echo removed)"
        echo "root file system at the end: $(df -h / | tail -n 1 | awk '{ print $2 ", " $3 " used, " $4 " available, " $5 }')"
    } | tee -a "${results}/cleanup.txt"
    exit "${status}"
}

if [[ -e "${results}" ]]; then
    previous="${results}-superseded-$(sed -n 's/^p9a: \([0-9a-f]\{9\}\).*/\1/p' "${results}/commits.txt" 2>/dev/null || true)-$(date -u +%Y%m%dT%H%M%SZ)"
    say "keep the results of the earlier run as ${previous}"
    mv "${results}" "${previous}"
fi
mkdir -p "${results}"
{
    echo "p9a: $(git -C "${p9a}" rev-parse HEAD) $(git -C "${p9a}" log -1 --format=%s)"
    if [[ -n "${p9c}" ]]; then echo "p9c: $(git -C "${p9c}" rev-parse HEAD) $(git -C "${p9c}" log -1 --format=%s)"; else echo "p9c: not given"; fi
    if [[ -n "${p9b}" ]]; then echo "p9b: $(git -C "${p9b}" rev-parse HEAD) $(git -C "${p9b}" log -1 --format=%s)"; else echo "p9b: not given"; fi
    echo "base: volcanosh/vc-scheduler:${base_tag}"
    echo "worktrees clean: p9a $([[ -z "$(git -C "${p9a}" status --porcelain)" ]] && echo yes || echo NO)$(if [[ -n "${p9c}" ]]; then echo ", p9c $([[ -z "$(git -C "${p9c}" status --porcelain)" ]] && echo yes || echo NO)"; fi)$(if [[ -n "${p9b}" ]]; then echo ", p9b $([[ -z "$(git -C "${p9b}" status --porcelain)" ]] && echo yes || echo NO)"; fi)"
    echo "started: $(date -u +%Y-%m-%dT%H:%M:%SZ)${only_configs:+, only the configurations ${only_configs}}${only_scenarios:+, only the scenarios ${only_scenarios}}${VC015_HOLD:+, VC015_HOLD=${VC015_HOLD}}"
} | tee "${results}/commits.txt"
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

up_log="${results}/cluster-up.log"
if cluster_exists; then
    say "delete the cluster ${CLUSTER_NAME} that an earlier run left"
    "${here}/../common/cluster.sh" down 2>&1 | tail -1
fi
say "check the host"
preflight | tee "${up_log}"
say "cluster ${CLUSTER_NAME} and the scheduler of P9a (log: ${up_log})"
created=1
"${here}/../common/cluster.sh" up "${p9a}" "${base_tag}" >> "${up_log}" 2>&1
{
    # One image is built at a time.
    build() {
        # build <worktree> <tag>
        echo "=== build volcanosh/vc-scheduler:$2 from $1 @ $(git -C "$1" rev-parse --short HEAD) ==="
        "${here}/../common/build-scheduler-image.sh" "$1" "$2"
        kind load docker-image "volcanosh/vc-scheduler:$2" --name "${CLUSTER_NAME}"
        echo "local image id of volcanosh/vc-scheduler:$2: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:$2")"
    }
    if [[ -n "${p9c}" ]]; then build "${p9c}" "${p9c_tag}"; fi
    if [[ -n "${p9b}" ]]; then build "${p9b}" "${p9b_tag}"; fi
    echo "local image id of volcanosh/vc-scheduler:${IMAGE_TAG}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${IMAGE_TAG}")"
    echo "local image id of volcanosh/vc-scheduler:${base_tag}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${base_tag}")"
    kubectl get nodes -o wide
    kubectl get storageclass
} >> "${up_log}" 2>&1
say "the cluster is up: $(kubectl get nodes --no-headers | wc -l) nodes, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion)"

if [[ -n "${VC015_HOLD:-}" ]]; then
    say "VC015_HOLD: the cluster stays for ${VC015_HOLD} s or until ${scratch}/release exists"
    echo "    export PHASE=p9 VC015_KUBECONFIG_DIR=${VC015_KUBECONFIG_DIR} TMPDIR=${TMPDIR} KUBECONFIG=${KUBECONFIG}"
    deadline=$(( $(date +%s) + VC015_HOLD ))
    while (( $(date +%s) < deadline )) && [[ ! -e "${scratch}/release" ]]; do sleep 5; done
    say "VC015_HOLD: over"
    exit 0
fi

retry='"subJobOrderRetryEnable": true'
stack='"deterministicTieBreakEnable": true, "hyperNodeRankVerifyEnable": true, "hyperNodeFitBoundEnable": true, "subGroupJobRankVerifyEnable": true, "hyperNodeQueueNodeFilterEnable": true'
usable_region='{"antiaffinity.usable-region.enable": true}'
needs_retry="k4 k34 k37 k38 k36 k35 k23"
failed=""
: > "${results}/plan.txt"
selected() {
    # selected <label>: whether the configuration runs.
    [[ -z "${only_configs}" || " ${only_configs} " == *" $1 "* ]]
}
run() {
    # run <label> <scenarios> <image tag> <allocate arguments> <group-topology-affinity arguments>
    # A configuration that fails is reported at the end; the others still run.
    local label="$1" scenarios="$2" scenario chosen=""
    selected "${label}" || return 0
    if [[ -n "${only_scenarios}" ]]; then
        for scenario in ${scenarios}; do
            if [[ " ${only_scenarios} " == *" ${scenario} "* ]]; then chosen+="${chosen:+ }${scenario}"; fi
        done
        if [[ -z "${chosen}" ]]; then return 0; fi
        scenarios="${chosen}"
    fi
    echo "${label} image=$3 scenarios: ${scenarios}" >> "${results}/plan.txt"
    say "${label} (${scenarios})"
    if ! SCENARIOS="${scenarios}" "${here}/run.sh" "${label}" "$3" "$4" "$5" > "${results}/${label}.log" 2>&1; then
        say "${label} FAILED; see ${results}/${label}.log"
        failed+=" ${label}"
    fi
}
run base "${needs_retry} k5 k24 regress pvc kind1 region" "${base_tag}" '{}' '{}'
run base-key "k4 k5 k24 regress" "${base_tag}" "{${retry}}" '{}'
run off "${needs_retry} k5 k24 regress pvc kind1 skip k32 k33 k33c kind1c k39 region" "${IMAGE_TAG}" '{}' '{}'
run on "${needs_retry} k5 k24 regress pvc redo kind1 skip k32 k33 k33c k39 region" "${IMAGE_TAG}" "{${retry}}" '{}'
run on-all "${needs_retry} k5 k24 regress pvc redo k32 region" "${IMAGE_TAG}" "{${retry}, ${stack}}" "${usable_region}"
if selected toggle && [[ -z "${only_scenarios}" || " ${only_scenarios} " == *" toggle "* ]]; then
    echo "toggle image=${IMAGE_TAG} scenarios: toggle" >> "${results}/plan.txt"
    say "toggle"
    if ! "${here}/toggle.sh" toggle "${IMAGE_TAG}" > "${results}/toggle.log" 2>&1; then
        say "toggle FAILED; see ${results}/toggle.log"
        failed+=" toggle"
    fi
fi
if [[ -n "${p9c}" ]]; then
    run p9c-off "k4 k5 k23 k24 regress" "${p9c_tag}" '{}' '{}'
    run p9c-on "${needs_retry} k5 k24 regress pvc redo kind1 skip k32 k33 k33c kind1c k39 region" "${p9c_tag}" "{${retry}}" '{}'
    run p9c-on-all "${needs_retry} k5 regress pvc skip limit region" "${p9c_tag}" "{${retry}, ${stack}}" "${usable_region}"
fi
if [[ -n "${p9b}" ]]; then
    run p9b-off "k4 k5 k23 k24 regress kind1" "${p9b_tag}" '{}' '{}'
    run p9b-on "${needs_retry} k5 k24 regress pvc redo kind1 reader skip k32 fallback k33 k33c kind1c k39" "${p9b_tag}" "{${retry}}" '{}'
    run p9b-on-all "${needs_retry} k5 regress pvc kind1 skip limit region kind1x" "${p9b_tag}" "{${retry}, ${stack}}" "${usable_region}"
fi
echo "finished: $(date -u +%Y-%m-%dT%H:%M:%SZ); configurations that failed:${failed:- none}" | tee -a "${results}/commits.txt"

say "compare"
compared=0
FAILED_CONFIGS="${failed}" "${here}/compare.sh" > "${results}/compare.txt" 2>&1 || compared=1
grep -c '^ok: ' "${results}/compare.txt" | sed 's/^/checks that are ok: /' || true
grep '^NOT AS EXPECTED' "${results}/compare.txt" || true
tail -n 1 "${results}/compare.txt"
if [[ -n "${failed}" || "${compared}" != 0 ]]; then exit 1; fi
