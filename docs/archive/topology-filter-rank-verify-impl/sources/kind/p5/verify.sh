#!/usr/bin/env bash
# Usage: verify.sh <worktree of P5> <worktree of the commit before P5>
#
# The whole Kind verification of P5 (the decision record of the search for a
# HyperNode; allocate argument hyperNodeDecisionRecordEnable, which takes
# effect together with hyperNodeRankVerifyEnable) in one command: creates the
# cluster vc-015-p5 (one control-plane node and eight workers), builds the
# scheduler of the two worktrees, runs every configuration, compares them
# (compare.sh -> results-p5/compare.txt, which ends with the line "RESULT: ...")
# and deletes the cluster, the images it built, their build cache and the
# kubeconfig, also when a step fails or the script is interrupted
# (results-p5/cleanup.txt). The exit status is 0 only if every configuration
# ran and every check is as expected. Results of an earlier run are kept under
# another name.
#
#   label           scheduler    allocate arguments              scenarios
#   base            unmodified   none                            pending placed
#   base-key        unmodified   the argument                    pending placed
#   before          before P5    tie rank fit                    pending restart placed region wait elastic queue launcher
#   off             P5           tie rank fit                    as before
#   on-fit          P5           tie rank fit + the argument     as before
#   before-rank     before P5    tie rank                        pending placed region wait elastic launcher
#   on              P5           tie rank + the argument         as before-rank
#   before-all      before P5    every argument of the stack     pending placed region wait queue launcher
#   on-all          P5           the same + the argument         as before-all
#   on-random       P5           rank + the argument             pending placed wait launcher
#   before-cache    before P5    tie rank fit, with the cache    pending restart wait
#   on-cache        P5           the same + the argument         as before-cache
#   alone           P5           the argument alone              pending placed
#   before-v3       before P5    tie rank fit, at -v=3           pending placed
#   on-v3           P5           the same + the argument         as before-v3
#   preempt-before  before P5    tie rank fit                    preempt
#   preempt         P5           tie rank fit + the argument     preempt
#   toggle          P5, then before P5, then unmodified: the argument is changed
#                   through the ConfigMap only, then the image is rolled back
#                   with the key left in the ConfigMap (toggle.sh)
#
# "tie" is deterministicTieBreakEnable, "rank" hyperNodeRankVerifyEnable, "fit"
# hyperNodeFitBoundEnable; "every argument of the stack" is these three with
# subGroupJobRankVerifyEnable, hyperNodeQueueNodeFilterEnable and
# subJobOrderRetryEnable, and with antiaffinity.usable-region.enable of the
# plugin group-topology-affinity. "With the cache" is the feature gate
# UnschedulableJobCache. The scheduler runs at -v=4 unless said (the chart
# installs it with -v=3). A configuration "before-*" is the scheduler of the
# commit P5 starts from with the arguments of the configuration "on-*" of the
# same name but the new one; "on" is compared with "before-rank", "on-fit" and
# "off" with "before", "on-random" with "before-rank" (it differs from "on" in
# the tie-break). run.sh describes the scenarios, toggle.sh the last
# configuration, compare.sh the expectations; expect.env holds the
# expectations that depend on the commit under test.
#
# The unmodified scheduler is volcanosh/vc-scheduler:<BASE_TAG>, which must
# exist locally together with the controller and webhook images of that tag
# (BASE_TAG defaults to the starting commit of task 015). The images are built
# with ../common/build-scheduler-image.sh, which bounds the compiler.
#
# The host is shared (workspace AGENTS.md, "Host Resource Limits"):
#   - The cluster has 9 nodes. It is not created while another Kind node runs
#     on the host, while the load or the memory of the host is above the
#     watermark, while inotify instances are short, or while the root file
#     system has less than VC015_MIN_FREE_GB (40) GB free; the script waits for
#     up to VC015_PREFLIGHT_WAIT seconds (1800) and then gives up. What is free
#     on the root file system is recorded again in cleanup.txt.
#   - The kubeconfig of the cluster and the temporary files are kept in a
#     directory of their own (VC015_SCRATCH, by default .015-p5-kind-scratch at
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
if [[ $# -ne 2 ]]; then echo "usage: $0 <worktree of P5> <worktree of the commit before P5>" >&2; exit 2; fi
p5="$(cd "$1" && pwd)"
before="$(cd "$2" && pwd)"
export PHASE=p5
base_tag="${BASE_TAG:-2006640ed881e632119eedb9d3fac82819402301}"
scratch="${VC015_SCRATCH:-$(cd "${here}/../../../../.." && pwd)/.015-p5-kind-scratch}"
export VC015_KUBECONFIG_DIR="${VC015_KUBECONFIG_DIR:-${scratch}/kube}"
export TMPDIR="${scratch}/tmp"
mkdir -p "${TMPDIR}"
export KIND_CONFIG="${here}/kind-config.yaml"
# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
before_tag="${IMAGE_TAG}-before"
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
        if (( others > 0 )); then
            reason="${others} other Kind nodes on the host: this cluster is created only when there is none"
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
# The records of the Docker build cache, to remove at the end those that the
# builds of this run added.
cache_records() { docker buildx du --verbose 2>/dev/null | awk '$1 == "ID:" { print $2 }' | sort; }
cache_added="${TMPDIR}/build-cache-added.txt"
: > "${cache_added}"

created=0
cleanup() {
    status=$?
    trap - EXIT INT TERM
    say "cleanup (exit status ${status})"
    if [[ "${created}" == 1 ]] || cluster_exists; then
        "${here}/../common/cluster.sh" down 2>&1 | tail -2 || true
    fi
    for tag in "${IMAGE_TAG}" "${before_tag}"; do
        if docker image inspect "volcanosh/vc-scheduler:${tag}" >/dev/null 2>&1; then
            docker rmi "volcanosh/vc-scheduler:${tag}" 2>&1 | sed 's/^/    /' || true
        fi
    done
    # A record that others of the list depend on is removed only after them, so the list is gone through three times.
    if [[ -s "${cache_added}" ]]; then
        for _ in 1 2 3; do
            while read -r record; do
                docker buildx prune --force --filter "id=${record}" >/dev/null 2>&1 || true
            done < <(comm -12 <(sort -u "${cache_added}") <(cache_records))
        done
    fi
    left="$(comm -12 <(sort -u "${cache_added}" 2>/dev/null) <(cache_records) | wc -l)"
    added="$(sort -u "${cache_added}" 2>/dev/null | wc -l)"
    rm -f "${KUBECONFIG}" "${scratch}/release"
    rm -rf "${TMPDIR}"
    rmdir "${VC015_KUBECONFIG_DIR}" 2>/dev/null || true
    mkdir -p "${results}"
    {
        echo "cleanup at $(date -u +%Y-%m-%dT%H:%M:%SZ), exit status of the run ${status}"
        echo "kind get clusters: $(kind get clusters 2>&1 | tr '\n' ' ')"
        echo "Kind nodes on the host: $(docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l)"
        echo "docker images | grep ${IMAGE_TAG}: $(docker images --format '{{.Repository}}:{{.Tag}}' | { grep -F "${IMAGE_TAG}" || true; } | tr '\n' ' ')"
        echo "unmodified images still there: $(for image in vc-scheduler vc-controller-manager vc-webhook-manager; do docker image inspect "volcanosh/${image}:${base_tag}" >/dev/null 2>&1 && printf '%s ' "${image}"; done)"
        echo "records of the Docker build cache that the builds of this run added: ${added}; still there after the cleanup: ${left}"
        echo "kubeconfig ${KUBECONFIG}: $([[ -e "${KUBECONFIG}" ]] && echo "still there" || echo removed)"
        echo "temporary directory ${TMPDIR}: $([[ -e "${TMPDIR}" ]] && echo "still there" || echo removed)"
        echo "kubectl followers (logs -f, --watch) on the host: $(pgrep -f "kubectl.*(logs -f|--watch)" | wc -l)"
        echo "root file system at the end: $(df -h / | tail -n 1 | awk '{ print $2 ", " $3 " used, " $4 " available, " $5 }')"
    } | tee -a "${results}/cleanup.txt"
    exit "${status}"
}

if [[ -e "${results}" ]]; then
    previous="${results}-superseded-$(sed -n 's/^p5: \([0-9a-f]\{9\}\).*/\1/p' "${results}/commits.txt" 2>/dev/null || true)-$(date -u +%Y%m%dT%H%M%SZ)"
    say "keep the results of the earlier run as ${previous}"
    mv "${results}" "${previous}"
fi
mkdir -p "${results}"
{
    echo "p5: $(git -C "${p5}" rev-parse HEAD) $(git -C "${p5}" log -1 --format=%s)"
    echo "before: $(git -C "${before}" rev-parse HEAD) $(git -C "${before}" log -1 --format=%s)"
    echo "base: volcanosh/vc-scheduler:${base_tag}"
    echo "worktrees clean: p5 $([[ -z "$(git -C "${p5}" status --porcelain)" ]] && echo yes || echo NO), before $([[ -z "$(git -C "${before}" status --porcelain)" ]] && echo yes || echo NO)"
    echo "commits of p5 on before: $(git -C "${p5}" rev-list --count "$(git -C "${before}" rev-parse HEAD)..HEAD"), before is an ancestor of p5: $(git -C "${p5}" merge-base --is-ancestor "$(git -C "${before}" rev-parse HEAD)" HEAD && echo yes || echo NO)"
    echo "expectations (expect.env): $(grep -vE '^(#|$)' "${here}/expect.env" | paste -sd' ' -)"
    echo "started: $(date -u +%Y-%m-%dT%H:%M:%SZ)${only_configs:+, only the configurations ${only_configs}}${only_scenarios:+, only the scenarios ${only_scenarios}}${VC015_HOLD:+, VC015_HOLD=${VC015_HOLD}}"
} | tee "${results}/commits.txt"
# The source files of the allocate action: compare.sh compares the kinds of the
# log lines of these files between the schedulers.
ls "${p5}/pkg/scheduler/actions/allocate" | grep '\.go$' | grep -v '_test\.go$' > "${results}/allocate-files.txt"
( cd "${here}" && sha256sum verify.sh run.sh lib.sh toggle.sh compare.sh expect.env scheduler-conf.tmpl.yaml kind-config.yaml ) > "${results}/scripts-during-the-run.sha256"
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
say "cluster ${CLUSTER_NAME} and the scheduler of P5 (log: ${up_log})"
created=1
cache_before="$(cache_records)"
"${here}/../common/cluster.sh" up "${p5}" "${base_tag}" >> "${up_log}" 2>&1
comm -13 <(echo "${cache_before}") <(cache_records) >> "${cache_added}"
{
    # One image is built at a time.
    echo "=== build volcanosh/vc-scheduler:${before_tag} from ${before} @ $(git -C "${before}" rev-parse --short HEAD) ==="
    cache_before="$(cache_records)"
    "${here}/../common/build-scheduler-image.sh" "${before}" "${before_tag}"
    comm -13 <(echo "${cache_before}") <(cache_records) >> "${cache_added}"
    kind load docker-image "volcanosh/vc-scheduler:${before_tag}" --name "${CLUSTER_NAME}"
    for tag in "${IMAGE_TAG}" "${before_tag}" "${base_tag}"; do
        echo "local image id of volcanosh/vc-scheduler:${tag}: $(docker image inspect --format '{{.Id}}' "volcanosh/vc-scheduler:${tag}"); sha256 of its /vc-scheduler: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${tag}" /vc-scheduler | cut -d' ' -f1)"
    done
    echo "records of the Docker build cache added by the two builds: $(sort -u "${cache_added}" | wc -l)"
    kubectl get nodes -o wide
} >> "${up_log}" 2>&1
say "the cluster is up: $(kubectl get nodes --no-headers | wc -l) nodes, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion)"

if [[ -n "${VC015_HOLD:-}" ]]; then
    say "VC015_HOLD: the cluster stays for ${VC015_HOLD} s or until ${scratch}/release exists"
    echo "    export PHASE=p5 VC015_KUBECONFIG_DIR=${VC015_KUBECONFIG_DIR} TMPDIR=${TMPDIR} KUBECONFIG=${KUBECONFIG}"
    deadline=$(( $(date +%s) + VC015_HOLD ))
    while (( $(date +%s) < deadline )) && [[ ! -e "${scratch}/release" ]]; do sleep 5; done
    say "VC015_HOLD: over"
    exit 0
fi

record='"hyperNodeDecisionRecordEnable": true'
tie='"deterministicTieBreakEnable": true'
rank='"hyperNodeRankVerifyEnable": true'
fit='"hyperNodeFitBoundEnable": true'
rest='"subGroupJobRankVerifyEnable": true, "hyperNodeQueueNodeFilterEnable": true, "subJobOrderRetryEnable": true'
usable_region='{"antiaffinity.usable-region.enable": true}'
main="pending restart placed region wait elastic queue launcher"
failed=""
: > "${results}/plan.txt"
selected() {
    # selected <label>: whether the configuration runs.
    [[ -z "${only_configs}" || " ${only_configs} " == *" $1 "* ]]
}
run() {
    # run <label> <scenarios> <image tag> <allocate arguments> <group-topology-affinity arguments> [<cache on|off> [<verbosity>]]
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
    echo "${label} image=$3 cache=${6:-off} verbosity=${7:-4} arguments=$(tr -d ' ' <<<"$4") plugin-arguments=$(tr -d ' ' <<<"$5") scenarios: ${scenarios}" >> "${results}/plan.txt"
    say "${label} (${scenarios})"
    if ! SCENARIOS="${scenarios}" CACHE="${6:-off}" VERBOSITY="${7:-4}" "${here}/run.sh" "${label}" "$3" "$4" "$5" > "${results}/${label}.log" 2>&1; then
        say "${label} FAILED; see ${results}/${label}.log"
        failed+=" ${label}"
    fi
}
run base "pending placed" "${base_tag}" '{}' '{}'
run base-key "pending placed" "${base_tag}" "{${record}}" '{}'
run before "${main}" "${before_tag}" "{${tie}, ${rank}, ${fit}}" '{}'
run off "${main}" "${IMAGE_TAG}" "{${tie}, ${rank}, ${fit}}" '{}'
run on-fit "${main}" "${IMAGE_TAG}" "{${tie}, ${rank}, ${fit}, ${record}}" '{}'
run before-rank "pending placed region wait elastic launcher" "${before_tag}" "{${tie}, ${rank}}" '{}'
run on "pending placed region wait elastic launcher" "${IMAGE_TAG}" "{${tie}, ${rank}, ${record}}" '{}'
run before-all "pending placed region wait queue launcher" "${before_tag}" "{${tie}, ${rank}, ${fit}, ${rest}}" "${usable_region}"
run on-all "pending placed region wait queue launcher" "${IMAGE_TAG}" "{${tie}, ${rank}, ${fit}, ${rest}, ${record}}" "${usable_region}"
run on-random "pending placed wait launcher" "${IMAGE_TAG}" "{${rank}, ${record}}" '{}'
run before-cache "pending restart wait" "${before_tag}" "{${tie}, ${rank}, ${fit}}" '{}' on
run on-cache "pending restart wait" "${IMAGE_TAG}" "{${tie}, ${rank}, ${fit}, ${record}}" '{}' on
run alone "pending placed" "${IMAGE_TAG}" "{${record}}" '{}'
run before-v3 "pending placed" "${before_tag}" "{${tie}, ${rank}, ${fit}}" '{}' off 3
run on-v3 "pending placed" "${IMAGE_TAG}" "{${tie}, ${rank}, ${fit}, ${record}}" '{}' off 3
run preempt-before "preempt" "${before_tag}" "{${tie}, ${rank}, ${fit}}" '{}'
run preempt "preempt" "${IMAGE_TAG}" "{${tie}, ${rank}, ${fit}, ${record}}" '{}'
if selected toggle && [[ -z "${only_scenarios}" || " ${only_scenarios} " == *" toggle "* ]]; then
    echo "toggle image=${IMAGE_TAG} cache=off verbosity=4 arguments=- plugin-arguments={} scenarios: toggle" >> "${results}/plan.txt"
    say "toggle"
    if ! "${here}/toggle.sh" toggle "${IMAGE_TAG}" "${before_tag}" "${base_tag}" > "${results}/toggle.log" 2>&1; then
        say "toggle FAILED; see ${results}/toggle.log"
        failed+=" toggle"
    fi
fi
echo "finished: $(date -u +%Y-%m-%dT%H:%M:%SZ); configurations that failed:${failed:- none}" | tee -a "${results}/commits.txt"

say "compare"
compared=0
FAILED_CONFIGS="${failed}" "${here}/compare.sh" > "${results}/compare.txt" 2>&1 || compared=1
grep -c '^ok: ' "${results}/compare.txt" | sed 's/^/checks that are ok: /' || true
grep '^NOT AS EXPECTED' "${results}/compare.txt" || true
tail -n 1 "${results}/compare.txt"
if [[ -n "${failed}" || "${compared}" != 0 ]]; then exit 1; fi
