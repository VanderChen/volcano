#!/usr/bin/env bash
# Helpers of the P9 Kind verification (the retry with other orders of the
# SubGroups), sourced by run.sh and toggle.sh. The caller sets PHASE, here
# (this directory), out (the directory of its results), scheduler_tag (the
# image tag of the scheduler), arguments (the arguments of the allocate action
# as JSON) and plugin_arguments (those of group-topology-affinity).
#
# Capacity is modelled with the extended resource vc015.volcano.sh/slot, as in
# the earlier phases: every worker has 16 slots, and pods that are bound by
# nodeName ("occupants") leave free what a scenario asks for. The scheduler
# scores a rack by how full it is after a SubGroup is placed, so a SubGroup
# that may choose takes the rack with the fewest free slots that holds it.
#
# The eight workers, in the order of their names, are n1 .. n8 in the results.
# They are arranged in one of three topologies:
#
#   main  region-1 (tier 3) > zone-1, zone-2 (tier 2) > rack-1 .. rack-8
#         (tier 1), one node per rack: rack-<i> holds n<i>. zone-1 has rack-1
#         .. rack-6 and zone-2 has rack-7 and rack-8.
#   pair  zone-1 (tier 2) > rack-1 (tier 1) > n1 and n2. The other workers are
#         in no HyperNode. This is the topology of the design case K39.
#   hb    region-1 > zone-a .. zone-d > rack-a1 .. rack-d2, one node per rack:
#         a1 a2 b1 b2 c1 c2 d1 d2 are n1 .. n8. This is the topology of the
#         usable region scenarios of P7b.
#
# Pods select nodes by "pools", which are node labels that stay for the whole
# run: pool a is n1, pool b is n2, pool ab is n1 and n2, pool zb is n3 and n4
# (zone-b of the topology hb), pool r5 is n1 .. n5 (five of the six racks of
# zone-1 of the topology main).

# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
# The records are sorted the same way wherever the scripts run.
export LC_ALL=C
slot="vc015.volcano.sh/slot"
slots_per_node=16
pool_label="vc015.volcano.sh/pool"
manifests="${here}/manifests"
mkdir -p "${manifests}" "${out}"

log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/run.log"; }
scheduler_pod() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running -o jsonpath='{.items[0].metadata.name}'
}
# The log of the scheduler is followed into a file from the start of the pod:
# at this verbosity the kubelet rotates the log within minutes, and "kubectl
# logs" then returns only what was written since the rotation. A position in
# the file (mark) stands for a point in time.
scheduler_log_file="${TMPDIR:-${out}}/scheduler-$(basename "${out}").log"
scheduler_log_pid=""
stop_scheduler_log() {
    if [[ -n "${scheduler_log_pid}" ]]; then kill "${scheduler_log_pid}" 2>/dev/null || true; wait "${scheduler_log_pid}" 2>/dev/null || true; fi
    scheduler_log_pid=""
}
start_scheduler_log() {
    stop_scheduler_log
    : > "${scheduler_log_file}"
    kubectl -n volcano-system logs -f "$(scheduler_pod)" > "${scheduler_log_file}" 2>/dev/null &
    scheduler_log_pid=$!
    sleep 2
}
trap 'stop_scheduler_log; rm -f "${scheduler_log_file}"' EXIT
# mark: the current position in the log of the scheduler.
mark() { wc -l < "${scheduler_log_file}"; }
# scheduler_logs <mark> [<mark>]: the log of the scheduler since the mark, up to the second one.
scheduler_logs() {
    if [[ -n "${2:-}" ]]; then
        sed -n "$(( $1 + 1 )),${2}p" "${scheduler_log_file}"
    else
        tail -n "+$(( $1 + 1 ))" "${scheduler_log_file}"
    fi
}
# whole_sessions <mark> <mark>: the marks of the part of the log between the two
# marks that holds whole sessions only: from the first session that is opened
# after the first mark to the last one that is opened before the second.
whole_sessions() {
    awk -v a="$1" -v b="$2" 'NR > a && NR <= b && /Open Session/ { if (!first) first = NR; last = NR }
        END { if (first && last > first) print first - 1, last - 1; else print a, a }' "${scheduler_log_file}"
}
# sessions <mark> [<mark>]: the sessions the scheduler opened in that part of its log.
sessions() { scheduler_logs "$@" | grep -c 'Open Session' || true; }
# strip_log: a line of the scheduler log without severity, date, process and source position.
strip_log() { sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ [a-zA-Z_]+\.go:[0-9]+\] /\1 /'; }
no_uid() { sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g'; }
# The log lines of the retry. The summary of a candidate was "Tried job in
# hyperNode again with other orders of its subJobs" in the first commits of P9a
# and is "Retry of job in hyperNode with other orders of its subJobs ended"
# after the review; the counter was volcano_subjob_order_retries_total and is
# volcano_subjob_order_retry_candidates_total, next to
# volcano_subjob_order_retry_trials_total. The scripts read both.
retry_lines='with other orders of its subJobs|with another order of its subJobs'
retry_summary='"(Tried job in hyperNode again with other orders of its subJobs|Retry of job in hyperNode with other orders of its subJobs ended)"'
retry_trial='"Try job in hyperNode again with another order of its subJobs"'
retry_counter='volcano_subjob_order_(retries|retry_candidates)_total'
# P9b (order_retry_kinds.go): "A plugin that filters or scores does not declare
# the pod labels and annotations it reads; every subJob is a kind of its own in
# the retry with other orders".
undeclared_line='does not declare the pod labels and annotations it reads'

mapfile -t workers < <(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort)
if [[ "${#workers[@]}" != 8 ]]; then echo "expected 8 workers, found ${#workers[@]}" >&2; exit 1; fi
aliases=(n1 n2 n3 n4 n5 n6 n7 n8)
node_of() {
    local i
    for i in "${!aliases[@]}"; do
        if [[ "${aliases[$i]}" == "$1" ]]; then echo "${workers[$i]}"; return; fi
    done
    echo "no node has the alias $1" >&2; return 1
}
alias_of() {
    local i
    for i in "${!workers[@]}"; do
        if [[ "${workers[$i]}" == "$1" ]]; then echo "${aliases[$i]}"; return; fi
    done
    echo "-"
}
# aliased: replaces the names of the workers by <alias> in what it reads. The
# name of the first worker is a prefix of the others, hence the reverse order.
aliased() {
    local script="" i
    for (( i = ${#workers[@]} - 1; i >= 0; i-- )); do script+="s/${workers[$i]}/<${aliases[$i]}>/g;"; done
    sed -E "${script}"
}

# --- capacity, pools and topology -----------------------------------------------
capacity() {
    # Every worker gets its slots and the labels of its pools.
    local i node ready want pools
    for i in "${!workers[@]}"; do
        node="${workers[$i]}"
        kubectl patch node "${node}" --subresource=status --type=json \
            -p "[{\"op\":\"add\",\"path\":\"/status/capacity/${slot//\//~1}\",\"value\":\"${slots_per_node}\"}]" >/dev/null
        case "${aliases[$i]}" in
        n1) pools="a ab r5" ;;
        n2) pools="b ab r5" ;;
        n3|n4) pools="zb r5" ;;
        n5) pools="r5" ;;
        *) pools="" ;;
        esac
        for pool in a b ab zb r5; do
            if [[ " ${pools} " == *" ${pool} "* ]]; then
                kubectl label node "${node}" "${pool_label}-${pool}=true" --overwrite >/dev/null
            else
                kubectl label node "${node}" "${pool_label}-${pool}-" >/dev/null 2>&1 || true
            fi
        done
    done
    want="$(printf "${slots_per_node} %.0s" "${workers[@]}")"
    for _ in $(seq 1 60); do
        ready="$(kubectl get node "${workers[@]}" -o jsonpath="{range .items[*]}{.status.allocatable.vc015\.volcano\.sh/slot}{' '}{end}")"
        [[ "${ready}" == "${want}" ]] && return
        sleep 1
    done
    echo "the workers do not report ${slots_per_node} slots: ${ready}" >&2; return 1
}
hypernode() {
    # hypernode <name> <tier> <tier name> <Node|HyperNode> <member>...
    local name="$1" tier="$2" tier_name="$3" type="$4" member; shift 4
    printf -- '---\napiVersion: topology.volcano.sh/v1alpha1\nkind: HyperNode\nmetadata:\n  name: %s\nspec:\n  tier: %s\n  tierName: %s\n  members:\n' "${name}" "${tier}" "${tier_name}"
    for member in "$@"; do
        printf -- '  - type: %s\n    selector:\n      exactMatch:\n        name: %s\n' "${type}" "${member}"
    done
}
current_topology=""
topology() {
    # topology main|pair|hb: replaces the HyperNodes. The caller restarts the
    # scheduler afterwards (scheduler): a scheduler that sees a HyperNode
    # deleted while its parent still lists it keeps an entry without nodes for
    # it (seen in the P6 verification, with the unmodified scheduler as well).
    local name="$1" file="${manifests}/topology-$1.yaml" wanted existing stale i zone
    if [[ "${current_topology}" == "${name}" ]]; then return; fi
    case "${name}" in
    main)
        {
            for i in 1 2 3 4 5 6 7 8; do hypernode "rack-${i}" 1 rack Node "${workers[$(( i - 1 ))]}"; done
            hypernode zone-1 2 zone HyperNode rack-1 rack-2 rack-3 rack-4 rack-5 rack-6
            hypernode zone-2 2 zone HyperNode rack-7 rack-8
            hypernode region-1 3 region HyperNode zone-1 zone-2
        } > "${file}" ;;
    pair)
        {
            hypernode rack-1 1 rack Node "${workers[0]}" "${workers[1]}"
            hypernode zone-1 2 zone HyperNode rack-1
        } > "${file}" ;;
    hb)
        {
            i=0
            for zone in a b c d; do
                hypernode "rack-${zone}1" 1 rack Node "${workers[$i]}"
                hypernode "rack-${zone}2" 1 rack Node "${workers[$(( i + 1 ))]}"
                i=$(( i + 2 ))
            done
            for zone in a b c d; do hypernode "zone-${zone}" 2 zone HyperNode "rack-${zone}1" "rack-${zone}2"; done
            hypernode region-1 3 region HyperNode zone-a zone-b zone-c zone-d
        } > "${file}" ;;
    *) echo "unknown topology ${name}" >&2; return 1 ;;
    esac
    # The HyperNodes that stay are updated before the others are deleted.
    kubectl apply -f "${file}" >/dev/null
    sleep 2
    wanted="$(sed -n 's/^  name: //p' "${file}" | sed 's|^|hypernode.topology.volcano.sh/|' | sort)"
    existing="$(kubectl get hypernode -o name | sort)"
    for stale in $(comm -23 <(echo "${existing}") <(echo "${wanted}")); do
        kubectl delete "${stale}" --wait=true >/dev/null
    done
    current_topology="${name}"
}
show_topology() {
    kubectl get hypernode -o json | jq -r '.items | sort_by(-.spec.tier, .metadata.name)[] | "    tier " + (.spec.tier | tostring) + " " + .metadata.name + ": " + ([.spec.members[].selector.exactMatch.name] | join(" "))' | aliased
    local i
    for i in "${!workers[@]}"; do
        echo "    <${aliases[$i]}> = ${workers[$i]}, $(kubectl get node "${workers[$i]}" -o jsonpath="{.status.allocatable.vc015\.volcano\.sh/slot}") slots, pools: $(kubectl get node "${workers[$i]}" -o json | jq -r --arg prefix "${pool_label}-" '[.metadata.labels | keys[] | select(startswith($prefix)) | ltrimstr($prefix)] | join(" ")')"
    done
}

# --- pods that hold slots without being part of a job ---------------------------
occupant() {
    # occupant <alias> <slots>: the manifest of the pod that holds the slots on the node.
    cat <<YAML
---
apiVersion: v1
kind: Pod
metadata:
  name: occupant-$1
  namespace: default
  labels: {vc015/occupant: "true"}
spec:
  nodeName: $(node_of "$1")
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
    resources:
      requests: {${slot}: "$2"}
      limits: {${slot}: "$2"}
YAML
}
free() {
    # free <n>=<slots>...: leaves that many slots free on the workers with
    # these numbers and none on the others. The occupants are bound by
    # nodeName, so no scheduler places them and they belong to no PodGroup.
    # Only the occupants that differ from those in place are replaced; what is
    # in place is read from the cluster, so the function keeps no state.
    local -A want=() occupied=(); local alias spec slots name created="" removed=()
    for alias in "${aliases[@]}"; do want["${alias}"]="${slots_per_node}"; done
    for spec in "$@"; do want["n${spec%%=*}"]=$(( slots_per_node - ${spec##*=} )); done
    # An occupant that release deleted may still be terminating.
    for _ in $(seq 1 60); do
        if [[ -z "$(kubectl get pods -l vc015/occupant=true -o json | jq -r '.items[] | select(.metadata.deletionTimestamp != null) | .metadata.name')" ]]; then break; fi
        sleep 1
    done
    while read -r name slots; do
        if [[ -n "${name}" ]]; then occupied["${name#occupant-}"]="${slots}"; fi
    done < <(kubectl get pods -l vc015/occupant=true -o json | jq -r --arg slot "${slot}" '.items[] | .metadata.name + " " + .spec.containers[0].resources.requests[$slot]')
    for alias in "${aliases[@]}"; do
        if [[ "${occupied[${alias}]:-0}" != "${want[${alias}]}" && "${occupied[${alias}]:-0}" != 0 ]]; then removed+=("occupant-${alias}"); fi
    done
    if (( ${#removed[@]} > 0 )); then kubectl delete pod "${removed[@]}" --wait=true --timeout=120s >/dev/null 2>&1 || true; fi
    for alias in "${aliases[@]}"; do
        slots="${want[${alias}]}"
        if [[ "${occupied[${alias}]:-0}" == "${slots}" ]]; then continue; fi
        if (( slots > 0 )); then created+="$(occupant "${alias}" "${slots}")"$'\n'; fi
    done
    if [[ -n "${created}" ]]; then
        kubectl apply -f - >/dev/null <<<"${created}"
        kubectl wait --for=condition=Ready pod -l vc015/occupant=true --timeout=180s >/dev/null
    fi
    if [[ -n "${created}" || ${#removed[@]} -gt 0 ]]; then
        # The scheduler must have seen the change before a job is created.
        sleep 3
    fi
    echo "free slots: ${*:-none} (the other workers are full)"
}
release() {
    # release <n>: deletes the occupant of the worker without waiting.
    kubectl delete pod "occupant-n$1" --wait=false >/dev/null
}
reader() {
    # reader <alias> <label key>: the manifest of a pod on the node that holds
    # no slots and is bound by nodeName, like an occupant, and whose preferred
    # pod anti-affinity selects the pods that have the label. No plugin of the
    # configuration scores nodes by pod affinity and the term is not required,
    # so the pod changes nothing for the pods the scheduler places, except
    # that a selector in the cluster now reads that label key.
    cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: reader
  namespace: default
  labels: {vc015/reader: "true"}
spec:
  nodeName: $(node_of "$1")
  terminationGracePeriodSeconds: 0
  affinity:
    podAntiAffinity:
      preferredDuringSchedulingIgnoredDuringExecution:
      - weight: 1
        podAffinityTerm:
          topologyKey: kubernetes.io/hostname
          labelSelector:
            matchExpressions:
            - {key: "$2", operator: Exists}
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
YAML
}
no_reader() {
    kubectl delete pod -l vc015/reader=true --wait=true --timeout=120s >/dev/null 2>&1 || true
}
no_occupants() {
    kubectl delete pod -l vc015/occupant=true --wait=true --timeout=180s >/dev/null 2>&1 || true
}

# --- the scheduler --------------------------------------------------------------
# extra_plugin: a plugin that is enabled in addition to those of the template,
# without arguments, in the tier of the plugins that filter and score (none
# unless set). The scenario "fallback" sets it.
extra_plugin=""
render_conf() {
    # render_conf <arguments of allocate> <arguments of group-topology-affinity>
    local extra='/__EXTRA_PLUGINS__/d'
    if [[ -n "${extra_plugin}" ]]; then extra="s|__EXTRA_PLUGINS__|- name: ${extra_plugin}|"; fi
    sed "s|__ALLOCATE_ARGUMENTS__|$1|; s|__GROUP_TOPOLOGY_AFFINITY_ARGUMENTS__|$2|; ${extra}" "${here}/scheduler-conf.tmpl.yaml"
}
scheduler_identity() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name} uid={.metadata.uid} restarts={.status.containerStatuses[0].restartCount} image={.spec.containers[0].image}{end}'
}
# scheduler_pods: every scheduler pod in the cluster, also one that is
# terminating, as "<name>,<name>".
scheduler_pods() {
    kubectl -n volcano-system get pods -l app=volcano-scheduler --no-headers -o custom-columns=NAME:.metadata.name | sort | paste -sd, -
}
scrape() {
    # scrape: the series of the scheduler that the checks read, from its
    # metrics endpoint through the proxy of the API server.
    kubectl get --raw "/api/v1/namespaces/volcano-system/pods/$(scheduler_pod):8080/proxy/metrics" 2>/dev/null |
        { grep -E '^volcano_(subjob_order_retr[a-z_]*_total|action_scheduling_latency_milliseconds_(sum|count)\{action="allocate"\}|e2e_scheduling_latency_milliseconds_(sum|count))' || true; } | sort
}
allocate_latency() {
    # allocate_latency: "<sum of milliseconds> <sessions>" of the allocate action so far.
    scrape | awk '/^volcano_action_scheduling_latency_milliseconds_sum/ { sum = $2 } /^volcano_action_scheduling_latency_milliseconds_count/ { count = $2 } END { printf "%s %s\n", sum + 0, count + 0 }'
}
trials_counter() {
    # trials_counter: the trials the retry counted so far (0 where the scheduler has no such counter).
    scrape | awk '/^volcano_subjob_order_retry_trials_total / { trials = $2 } END { printf "%d\n", trials + 0 }'
}
restart_scheduler() {
    # restart_scheduler <image tag> <on|off>: replaces the scheduler pod by a
    # new one with the image, with or without the unschedulable job cache
    # (feature gate UnschedulableJobCache; a job stays in the cache for at most
    # a minute without a matching event, where the default is 5 minutes), and
    # returns when that pod is the only scheduler pod left.
    #
    # The Deployment is changed once. Changing it twice in a row creates a pod
    # that is deleted as it starts and can go on scheduling for its grace
    # period next to the new scheduler (seen in the P6 verification).
    local before pods="" args
    before="$(scheduler_pods)"
    args="$(kubectl -n volcano-system get deploy volcano-scheduler -o json |
        jq -c '[.spec.template.spec.containers[0].args[] | select((startswith("--feature-gates=") or startswith("--unschedulable-job-cache-max-skip-duration=")) | not)]')"
    if [[ "$2" == on ]]; then
        args="$(jq -c '. + ["--feature-gates=UnschedulableJobCache=true", "--unschedulable-job-cache-max-skip-duration=1m"]' <<<"${args}")"
    fi
    kubectl -n volcano-system patch deploy/volcano-scheduler --type=strategic -p "{\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"vc015/restarted-at\":\"$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)\"}},\"spec\":{\"containers\":[{\"name\":\"volcano-scheduler\",\"image\":\"volcanosh/vc-scheduler:$1\",\"args\":${args}}]}}}}" >/dev/null
    kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
    for _ in $(seq 1 120); do
        pods="$(scheduler_pods)"
        if [[ -n "${pods}" && "${pods}" != *,* && "${pods}" != "${before}" ]]; then break; fi
        sleep 1
    done
    if [[ -z "${pods}" || "${pods}" == *,* || "${pods}" == "${before}" ]]; then
        echo "the scheduler was not replaced by exactly one new pod: before ${before}, now ${pods}" >&2
        return 1
    fi
    sleep 8
}
instance=0
instance_description=""
finish_instance() {
    # finish_instance: records what the scheduler pod that is being followed
    # logged and counted about the retry, and its identity at its end.
    if [[ -z "${scheduler_log_pid}" ]]; then return 0; fi
    sleep 2
    local file="${out}/instance-${instance}.txt" reason
    scrape > "${out}/metrics-${instance}.txt"
    { grep -E "${retry_summary}" "${scheduler_log_file}" || true; } | strip_log > "${out}/retry-summaries-${instance}.log"
    {
        echo "instance ${instance}: ${instance_description}"
        echo "scheduler at the end: $(scheduler_identity)"
        echo "scheduler pods in the cluster at the end, terminating ones included: $(scheduler_pods)"
        echo "log follower alive at the end: $(kill -0 "${scheduler_log_pid}" 2>/dev/null && echo yes || echo no); lines followed: $(wc -l < "${scheduler_log_file}")"
        echo "sessions: $(grep -c 'Open Session' "${scheduler_log_file}" || true)"
        echo "log lines 'Search options of the allocate action changed': $(grep -c 'Search options of the allocate action changed' "${scheduler_log_file}" || true)"
        { grep 'Search options of the allocate action changed' "${scheduler_log_file}" || true; } | strip_log | sed 's/^/    /'
        echo "log lines of the retry (V3 summaries and V4 details): $(grep -cE "${retry_lines}" "${scheduler_log_file}" || true)"
        echo "retry summaries in the log by end reason:"
        sed -n 's/.* endReason="\([^"]*\)".*/\1/p' "${out}/retry-summaries-${instance}.log" | sort | uniq -c | awk '{ printf "    log %s %s\n", $2, $1 }'
        echo "counter of the candidates ($(grep -oE "^${retry_counter}" "${out}/metrics-${instance}.txt" | sort -u | paste -sd, -)) by end_reason:"
        sed -nE "s/^${retry_counter}\{end_reason=\"([^\"]*)\"\} (.*)\$/    metric \2 \3/p" "${out}/metrics-${instance}.txt"
        # The counter of the trials exists after the review of P9a only.
        echo "trials of the retry in the log (V4): $(grep -cE "${retry_trial}" "${scheduler_log_file}" || true)"
        echo "counter volcano_subjob_order_retry_trials_total: $(sed -n 's/^volcano_subjob_order_retry_trials_total \(.*\)$/\1/p' "${out}/metrics-${instance}.txt" | grep . || echo absent)"
        echo "skips of the unschedulable job cache in the log: $(grep -c 'suppressed by unschedulable-job cache' "${scheduler_log_file}" || true)"
        # P9b: the retry says so (V4) when a plugin that filters or scores does
        # not declare what it reads of a pod, and then takes every SubGroup
        # for a kind of its own.
        echo "log lines of the retry about a plugin that does not declare what it reads of a pod: $(grep -c "${undeclared_line}" "${scheduler_log_file}" || true)"
    } > "${file}"
    stop_scheduler_log
}
scheduler() {
    # scheduler [<on|off> [<allocate arguments> [<note>]]]: applies the
    # configuration and the image ${scheduler_tag}, restarts the scheduler with
    # or without the unschedulable job cache, follows its log from the start
    # and records what runs in environment.txt. The arguments of the allocate
    # action are ${arguments} unless given.
    local cache="${1:-off}" allocate_arguments="${2:-${arguments}}" note="${3:-}" options
    finish_instance
    render_conf "${allocate_arguments}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1
    restart_scheduler "${scheduler_tag}" "${cache}"
    instance=$(( instance + 1 ))
    instance_description="topology ${current_topology}, unschedulable job cache ${cache}, allocate arguments ${allocate_arguments}, group-topology-affinity arguments ${plugin_arguments}${extra_plugin:+, extra plugin ${extra_plugin}}${note:+, ${note}}"
    start_scheduler_log
    sleep 3
    options="$({ grep 'Search options of the allocate action changed' "${scheduler_log_file}" || true; } | tail -n 1 | sed -E 's/^.*Search options of the allocate action changed" //')"
    {
        echo "--- instance ${instance}: ${instance_description}"
        echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}'), $(kubectl get nodes --no-headers | wc -l) nodes"
        echo "scheduler pods in the cluster, terminating ones included: $(scheduler_pods)"
        kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
            -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name} uid={.metadata.uid}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}args: {.spec.containers[0].args}{"\n"}{end}'
        # The image ID reported by the node is the digest of the import, not the
        # local image ID, so the binary itself is compared as well.
        echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec "$(scheduler_pod)" -- sha256sum /vc-scheduler | cut -d' ' -f1)"
        echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
        # The options of the allocate action as the scheduler read them. It logs
        # them when they change, so nothing is logged while all are off.
        echo "search options the scheduler logged: ${options:-none (they are logged when one is on)}"
        echo "scheduler configuration:"
        kubectl -n volcano-system exec "$(scheduler_pod)" -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
        echo "topology ${current_topology}:"
        show_topology
    } >> "${out}/environment.txt"
}

# --- jobs: pods and the PodGroup they name --------------------------------------
job() {
    # job <key>=<value>...: prints the manifest of the pods of a job and of its
    # PodGroup. The PodGroup comes last, so that the scheduler sees a job only
    # when all of its pods exist.
    #   name=<name>      name of the PodGroup
    #   min=<n>          minMember (the number of pods)
    #   mode=hard|soft tier=<n>
    #                    network topology of the job (none)
    #   minslots=<n>     minResources of the PodGroup, in slots (none)
    #   app=<value>      label app of the PodGroup
    #   avoid=<value>    required PodGroup anti-affinity, at the zone tier, to
    #                    the PodGroups with that label app
    #   policy=<name>:<tier>:<size>:<min>
    #                    a SubGroup policy for the pods with role=<name>, one
    #                    SubGroup for each value of their label index; a
    #                    SubGroup must fit a HyperNode of the tier (hard) and is
    #                    placed with <size> of its pods; the job needs <min> of
    #                    the SubGroups. The scheduler handles the SubGroups of a
    #                    job in the order of their index, across policies.
    #   pod=<name>:<policy>:<index>:<slots>[:<pool>[:<claim>]]
    #                    a pod <job>-<name>-<i>, where <i> counts the pods of
    #                    that name: the scheduler handles the pods of a SubGroup
    #                    in that order. It has role=<policy> and index=<index>,
    #                    asks for the slots, selects the nodes of the pool, and
    #                    mounts the claim <job>-<claim>, which is created with
    #                    the storage class "standard" and binds on first use.
    local name="" min="" mode="" tier="" minslots="" app="" avoid=""
    local policies=() pods=() argument
    for argument in "$@"; do
        case "${argument%%=*}" in
        name|min|mode|tier|minslots|app|avoid) printf -v "${argument%%=*}" '%s' "${argument#*=}" ;;
        policy) policies+=("${argument#*=}") ;;
        pod) pods+=("${argument#*=}") ;;
        *) echo "job: unknown argument ${argument}" >&2; return 1 ;;
        esac
    done
    local -A count=() claimed=()
    local pod pod_name policy index slots pool claim i
    for pod in "${pods[@]}"; do
        IFS=: read -r pod_name policy index slots pool claim <<<"${pod}"
        if [[ -n "${claim}" && -z "${claimed[${claim}]:-}" ]]; then
            claimed["${claim}"]=1
            cat <<YAML
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: ${name}-${claim}
  namespace: default
  labels: {vc015/job: ${name}}
spec:
  accessModes: ["ReadWriteOnce"]
  storageClassName: standard
  resources:
    requests: {storage: 16Mi}
---
YAML
        fi
    done
    for pod in "${pods[@]}"; do
        IFS=: read -r pod_name policy index slots pool claim <<<"${pod}"
        i="${count[${pod_name}]:-0}"
        count["${pod_name}"]=$(( i + 1 ))
        cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: ${name}-${pod_name}-${i}
  namespace: default
  labels: {vc015/job: ${name}, role: "${policy/#-/none}", index: "${index}"}
  annotations: {scheduling.k8s.io/group-name: ${name}}
spec:
  schedulerName: volcano
  restartPolicy: Never
  terminationGracePeriodSeconds: 0
YAML
        if [[ -n "${pool}" ]]; then
            echo "  nodeSelector: {${pool_label}-${pool}: \"true\"}"
        fi
        cat <<YAML
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
    resources:
      requests: {${slot}: "${slots}"}
      limits: {${slot}: "${slots}"}
YAML
        if [[ -n "${claim}" ]]; then
            cat <<YAML
    volumeMounts:
    - {name: data, mountPath: /data}
  volumes:
  - name: data
    persistentVolumeClaim: {claimName: ${name}-${claim}}
YAML
        fi
        echo "---"
    done
    cat <<YAML
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata:
  name: ${name}
  namespace: default
  labels: {vc015/group: "true"${app:+, app: ${app}}}
spec:
  minMember: ${min:-${#pods[@]}}
  queue: default
YAML
    if [[ -n "${minslots}" ]]; then
        echo "  minResources: {${slot}: \"${minslots}\"}"
    fi
    if [[ -n "${mode}" ]]; then
        echo "  networkTopology: {mode: ${mode}, highestTierAllowed: ${tier}}"
    fi
    if (( ${#policies[@]} > 0 )); then
        echo "  subGroupPolicy:"
        local policy_name policy_tier size policy_min
        for policy in "${policies[@]}"; do
            IFS=: read -r policy_name policy_tier size policy_min <<<"${policy}"
            cat <<YAML
  - name: "${policy_name}"
    labelSelector: {matchLabels: {role: "${policy_name}"}}
    matchLabelKeys: ["index"]
    subGroupSize: ${size}
    minSubGroups: ${policy_min}
    networkTopology: {mode: hard, highestTierAllowed: ${policy_tier}}
YAML
        done
    fi
    if [[ -n "${avoid}" ]]; then
        cat <<YAML
  topologyAffinity:
    podGroupAntiAffinity:
      required:
      - podGroupSelector: {matchLabels: {app: ${avoid}}}
        topologyTier: 2
YAML
    fi
}
vcjob() {
    # vcjob <key>=<value>...: prints the manifest of a Volcano Job. The
    # controller creates its PodGroup, <name>-<uid>, with a SubGroup policy for
    # every task, and its pods, <name>-<task>-<i>, with the labels
    # volcano.sh/task-index and volcano.sh/partition-id.
    #   name=<name>
    #   slots=<n>        slots a pod asks for (1)
    #   task=<name>:<partitions>:<size>:<tier>[:<pool>]
    #                    a task of <partitions> x <size> pods; every partition
    #                    is a SubGroup of <size> pods that must fit a HyperNode
    #                    of the tier (hard), and the job needs all of them. The
    #                    scheduler handles the SubGroups in the order of their
    #                    partition number and, for the same number, of the
    #                    names of the tasks.
    local name="" slots=1 tasks=() argument task task_name partitions size tier pool total=0
    for argument in "$@"; do
        case "${argument%%=*}" in
        name|slots) printf -v "${argument%%=*}" '%s' "${argument#*=}" ;;
        task) tasks+=("${argument#*=}") ;;
        *) echo "vcjob: unknown argument ${argument}" >&2; return 1 ;;
        esac
    done
    for task in "${tasks[@]}"; do
        IFS=: read -r task_name partitions size tier pool <<<"${task}"
        total=$(( total + partitions * size ))
    done
    cat <<YAML
apiVersion: batch.volcano.sh/v1alpha1
kind: Job
metadata:
  name: ${name}
  namespace: default
  labels: {vc015/vcjob: "true"}
spec:
  schedulerName: volcano
  queue: default
  minAvailable: ${total}
  tasks:
YAML
    for task in "${tasks[@]}"; do
        IFS=: read -r task_name partitions size tier pool <<<"${task}"
        cat <<YAML
  - name: ${task_name}
    replicas: $(( partitions * size ))
    partitionPolicy:
      totalPartitions: ${partitions}
      partitionSize: ${size}
      minPartitions: ${partitions}
      networkTopology: {mode: hard, highestTierAllowed: ${tier}}
    template:
      metadata:
        labels: {vc015/job: ${name}}
      spec:
        restartPolicy: Never
        terminationGracePeriodSeconds: 0
YAML
        if [[ -n "${pool}" ]]; then
            echo "        nodeSelector: {${pool_label}-${pool}: \"true\"}"
        fi
        cat <<YAML
        containers:
        - name: main
          image: ${WORKLOAD_IMAGE}
          imagePullPolicy: IfNotPresent
          command: ["sleep", "36000"]
          resources:
            requests: {${slot}: "${slots}"}
            limits: {${slot}: "${slots}"}
YAML
    done
}
submit() {
    # submit <arguments of job>...: writes manifests/<name>.yaml and applies it.
    local argument name=""
    for argument in "$@"; do
        if [[ "${argument%%=*}" == name ]]; then name="${argument#*=}"; fi
    done
    job "$@" > "${manifests}/${name}.yaml"
    kubectl apply -f "${manifests}/${name}.yaml" >/dev/null
}
submit_vcjob() {
    # submit_vcjob <arguments of vcjob>...: writes manifests/<name>.yaml and applies it.
    local argument name=""
    for argument in "$@"; do
        if [[ "${argument%%=*}" == name ]]; then name="${argument#*=}"; fi
    done
    vcjob "$@" > "${manifests}/${name}.yaml"
    kubectl apply -f "${manifests}/${name}.yaml" >/dev/null
}
delete_job() {
    # delete_job <name>...: deletes the Volcano Jobs, pods, PodGroups and
    # claims of the jobs and waits for the pods to be gone.
    local name
    for name in "$@"; do
        kubectl delete jobs.batch.volcano.sh "${name}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
        kubectl delete pod -l "vc015/job=${name}" --wait=false >/dev/null 2>&1 || true
        kubectl delete podgroup "${name}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
    done
    for name in "$@"; do
        kubectl wait --for=delete pod -l "vc015/job=${name}" --timeout=90s >/dev/null 2>&1 || true
        # The controller of a Volcano Job can create a pod again while the Job is being deleted.
        if [[ -n "$(kubectl get pods -l "vc015/job=${name}" -o name 2>/dev/null)" ]]; then
            sleep 2
            kubectl delete pod -l "vc015/job=${name}" --wait=true --timeout=90s >/dev/null 2>&1 || true
        fi
        kubectl delete pvc -l "vc015/job=${name}" --wait=true --timeout=90s >/dev/null 2>&1 || true
    done
    # The scheduler must have seen the pods go before the next job is created.
    sleep 3
}
delete_all_jobs() {
    no_reader
    kubectl delete jobs.batch.volcano.sh -l vc015/vcjob=true --wait=false >/dev/null 2>&1 || true
    kubectl delete pod -l vc015/job --wait=false >/dev/null 2>&1 || true
    kubectl delete podgroup -l vc015/group=true --wait=false >/dev/null 2>&1 || true
    kubectl wait --for=delete jobs.batch.volcano.sh -l vc015/vcjob=true --timeout=90s >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/job --timeout=90s >/dev/null 2>&1 || true
    kubectl delete pod -l vc015/job --wait=true --timeout=90s >/dev/null 2>&1 || true
    kubectl delete pvc -l vc015/job --wait=true --timeout=90s >/dev/null 2>&1 || true
}

# --- what is observed -----------------------------------------------------------
podgroup_of() {
    # podgroup_of <job>: the name of the PodGroup of the job: the job itself, or
    # <job>-<uid> for a Volcano Job.
    local name
    name="$(kubectl get pods -l "vc015/job=$1" -o jsonpath='{.items[0].metadata.annotations.scheduling\.k8s\.io/group-name}' 2>/dev/null || true)"
    echo "${name:-$1}"
}
running_pods() { kubectl get pods -l "vc015/job=$1" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l; }
all_pods() { kubectl get pods -l "vc015/job=$1" --no-headers 2>/dev/null | wc -l; }
wait_running() {
    # wait_running <job> <pods> [<limit>]: seconds until that many pods of the
    # job run, or "timeout" after the limit (60 seconds unless given).
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 "${3:-60}"); do
        if [[ "$(running_pods "$1")" -ge "$2" ]]; then echo "$(( $(date +%s) - t0 ))"; return; fi
        sleep 1
    done
    echo "timeout"
}
annotation() {
    # annotation <job>: the HyperNode the scheduler recorded for the job, or "-".
    local value
    value="$(kubectl get podgroup "$(podgroup_of "$1")" -o jsonpath='{.metadata.annotations.volcano\.sh/job-allocated-hypernode}' 2>/dev/null || true)"
    echo "${value:--}"
}
pod_nodes() {
    # pod_nodes <job>: "<pod without the name of the job>=<alias of its node>,..." for
    # the pods that have a node, by name; "-" when none has.
    local pod node list=""
    while read -r pod node; do
        if [[ -n "${node}" ]]; then list+="${list:+,}${pod#"$1"-}=$(alias_of "${node}")"; fi
    done < <(kubectl get pods -l "vc015/job=$1" --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeName}{"\n"}{end}')
    echo "${list:--}"
}
placement() {
    # placement <job>: "running=<running>/<pods> on=<pod>=<node>,... annotation=<HyperNode>
    # phase=<phase of the PodGroup>".
    echo "running=$(running_pods "$1")/$(all_pods "$1") on=$(pod_nodes "$1") annotation=$(annotation "$1") phase=$(kubectl get podgroup "$(podgroup_of "$1")" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
}
retry_log() {
    # retry_log <job> <mark> [<mark>]: what the scheduler logged about the
    # trials of the job in that part of its log, one line per event, prefixed
    # with the number of the session among the sessions of that part:
    #   s<n> trial <HyperNode>          a trial of the job in a candidate begins
    #                                   (of the search, or of the retry)
    #   s<n> placed <HyperNode>         the search placed the job in the candidate
    #   s<n> retry <HyperNode> <i> first=<SubGroups>
    #                                   retry <i> in the candidate, with these
    #                                   SubGroups handled first (verbosity 4)
    #   s<n> failed <HyperNode> <i> blocked=<SubGroups> frontUnplaced=<bool>
    #                                   that retry did not place the job
    #   s<n> end <HyperNode> retries=<n> endReason=<reason> promoted=<SubGroups>
    #        kinds=<n> maxSteps=<n>     the summary of the candidate (verbosity 3)
    #   s<n> skipped                    the job was left out by the unschedulable job cache
    #   s<n> round <i>                  the tie round in which the allocate action tries the
    #                                   job in the session (with deterministicTieBreakEnable)
    # A SubGroup is named <policy>-<index>, without the name of the job. What was
    # logged before the first session of that part was opened is left out.
    local job since="$2" until="${3:-}"
    job="default/$(podgroup_of "$1")"
    scheduler_logs "${since}" ${until:+"${until}"} | awk -v job="${job}" '
        function field(name,    pattern) {
            pattern = " " name "=\"[^\"]*\""
            if (match($0, pattern)) return substr($0, RSTART + length(name) + 3, RLENGTH - length(name) - 4)
            return ""
        }
        function number(name,    pattern) {
            pattern = " " name "=[0-9a-z]+"
            if (match($0, pattern)) return substr($0, RSTART + length(name) + 2, RLENGTH - length(name) - 2)
            return ""
        }
        function list(name,    pattern, value) {
            pattern = " " name "=(\\[[^]]*\\]|null)"
            if (!match($0, pattern)) return "?"
            value = substr($0, RSTART + length(name) + 2, RLENGTH - length(name) - 2)
            gsub(/[]["]/, "", value)
            gsub(job "/", "", value)
            if (value == "null" || value == "") return "-"
            return value
        }
        /Open Session/ { session++; next }
        session == 0 { next }
        index($0, "Job <" job "> ") && /suppressed by unschedulable-job cache/ { print "s" session " skipped"; next }
        index($0, "job=\"" job "\"") == 0 { next }
        /"Try to allocate resource for job with tie round"/ { print "s" session " round " number("tieRound"); next }
        /"Try to allocate resource for job in hyperNode"/ { print "s" session " trial " field("hyperNode"); next }
        /"Allocate job to hyperNode success"/ { print "s" session " placed " field("hyperNode"); next }
        /"Try job in hyperNode again with another order of its subJobs"/ { print "s" session " retry " field("hyperNode") " " number("retry") " first=" list("first"); next }
        /"Job does not fit hyperNode with another order of its subJobs"/ { print "s" session " failed " field("hyperNode") " " number("retry") " blocked=" list("blocked") " frontUnplaced=" number("frontUnplaced"); next }
        /"(Tried job in hyperNode again with other orders of its subJobs|Retry of job in hyperNode with other orders of its subJobs ended)"/ { print "s" session " end " field("hyperNode") " retries=" number("retries") " endReason=" field("endReason") " promoted=" list("promoted") " kinds=" number("kinds") " maxSteps=" number("maxSteps"); next }
    '
}
ends_of() {
    # ends_of <retry log> [<session>]: "<HyperNode>:<retries>:<end reason>,..."
    # of the summaries of the session (of the last session with a summary
    # unless given), sorted by HyperNode; "none" without a summary.
    local file="$1" session="${2:-}" ends
    if [[ -z "${session}" ]]; then session="$(awk '$2 == "end" { s = $1 } END { print s }' "${file}")"; fi
    ends="$(awk -v s="${session}" '$1 == s && $2 == "end" { sub(/^retries=/, "", $4); sub(/^endReason=/, "", $5); print $3 ":" $4 ":" $5 }' "${file}" | sort | paste -sd, -)"
    echo "${ends:-none}"
}
orders_of() {
    # orders_of <retry log> <HyperNode> [<session>]: what the retries in the
    # candidate handled first and what they could not place, in the session
    # (the last one with a summary unless given): "<i>:first=<SubGroups>:blocked=<SubGroups>;...".
    local file="$1" hypernode="$2" session="${3:-}"
    if [[ -z "${session}" ]]; then session="$(awk '$2 == "end" { s = $1 } END { print s }' "${file}")"; fi
    awk -v s="${session}" -v h="${hypernode}" '
        $1 == s && $3 == h && $2 == "retry" { first[$4] = $5; if ($4 > n) n = $4 }
        $1 == s && $3 == h && $2 == "failed" { blocked[$4] = $5 }
        END {
            for (i = 1; i <= n; i++) printf "%s%d:%s:%s", (i > 1 ? ";" : ""), i, first[i], (i in blocked ? blocked[i] : "placed")
            if (n == 0) printf "none"
            printf "\n"
        }' "${file}"
}
summary_values() {
    # summary_values <retry log> <kinds|maxSteps> [<session>]: the distinct
    # values of the summaries (of the session, if given), "-" without any.
    local values
    values="$(awk -v key="$2" -v s="${3:-}" '$2 == "end" && (s == "" || $1 == s) { for (i = 4; i <= NF; i++) if (index($i, key "=") == 1) print substr($i, length(key) + 2) }' "$1" | sort -un | paste -sd, -)"
    echo "${values:--}"
}
limit_stats() {
    # limit_stats <retry log> <seconds>: what the sessions did with a job of the
    # scenario "limit" since it was created; <seconds> is how long it took to
    # run, or "timeout".
    #   placed-by=search|retry|-     the trial that placed it: one of the search,
    #                                or one of the retry (the session that placed
    #                                it has a summary "succeeded")
    #   searched-sessions, skipped-sessions
    #                                sessions that searched for the job, and
    #                                sessions that left it out by the cache
    #   placed-in-searched-session   which of the sessions that searched for it
    #                                placed it
    #   tie-rounds                   the tie rounds of the sessions that tried it
    #   retry-trials, summaries      retries and summaries of the retry
    #   kinds, max-steps             their distinct values in the summaries
    #   first-search-ends, placing-session-ends
    #                                the summaries of the first session that
    #                                searched for it and of the one that placed it
    #   orders                       the orders of the retry that placed it
    local file="$1" seconds="$2" first last="" by="-" rounds
    first="$(awk '$2 == "trial" { print $1; exit }' "${file}")"
    if [[ "${seconds}" != timeout ]]; then
        last="$(awk '$2 == "placed" { s = $1 } END { print s }' "${file}")"
        if [[ -n "${last}" ]] && grep -q "^${last} end .* endReason=succeeded " "${file}"; then by=retry; else by=search; fi
    fi
    rounds="$(awk '$2 == "round" { print $3 }' "${file}" | paste -sd, -)"
    echo "placed-by=${by}" \
        "searched-sessions=$(awk '$2 == "trial" { print $1 }' "${file}" | sort -u | wc -l) skipped-sessions=$(awk '$2 == "skipped" { print $1 }' "${file}" | sort -u | wc -l)" \
        "placed-in-searched-session=$(if [[ -n "${last}" ]]; then awk -v last="${last}" '$2 == "trial" && !seen[$1]++ { n++; if ($1 == last) { print n; exit } }' "${file}"; else echo -; fi)" \
        "tie-rounds=${rounds:--}" \
        "retry-trials=$(grep -c '^s[0-9]* retry ' "${file}" || true) summaries=$(grep -c '^s[0-9]* end ' "${file}" || true)" \
        "kinds=$(summary_values "${file}" kinds) max-steps=$(summary_values "${file}" maxSteps)" \
        "first-search-ends=$(if [[ -n "${first}" ]]; then ends_of "${file}" "${first}"; else echo none; fi)" \
        "placing-session-ends=$(if [[ -n "${last}" ]]; then ends_of "${file}" "${last}"; else echo -; fi)" \
        "orders=$(if [[ "${by}" == retry ]]; then orders_of "${file}" "$(awk -v s="${last}" '$1 == s && $2 == "end" && $5 == "endReason=succeeded" { print $3 }' "${file}")" "${last}"; else echo none; fi)"
}
over_bound() {
    # over_bound <retry log>: the summaries with more retries than maxSteps.
    awk '$2 == "end" { r = $4; m = $8; sub(/^retries=/, "", r); sub(/^maxSteps=/, "", m); if (r + 0 > m + 0) n++ } END { print n + 0 }' "$1"
}
reported() {
    # reported <job>: the conditions of the PodGroup and what the pods report.
    {
        kubectl get podgroup "$(podgroup_of "$1")" -o json | jq -c '.status.conditions[]? | {podgroup: "condition", type, status, reason, message}'
        kubectl get pods -l "vc015/job=$1" -o json | jq -c '.items | sort_by(.metadata.name)[] | {pod: .metadata.name, phase: .status.phase} + ((.status.conditions // [])[] | select(.type == "PodScheduled") | {reason, message})'
    } | no_uid | aliased
}
job_events() {
    # job_events <job>: the events of the PodGroup, the pods and the claims of
    # this instance of the job (selected by UID, so that an earlier job of the
    # same name does not count), as JSON lines {kind, name, reason, message, count}.
    local job="$1" uids
    uids="$({ kubectl get pods,pvc -l "vc015/job=${job}" -o json; kubectl get podgroup "$(podgroup_of "${job}")" -o json; } 2>/dev/null |
        jq -c '[.items[]?, (select(.kind == "PodGroup")) | .metadata.uid]' | jq -sc 'add')"
    kubectl get events -o json | jq -c --argjson uids "${uids}" '.items[] | select(.involvedObject.uid as $uid | $uids | index($uid)) | {kind: .involvedObject.kind, name: .involvedObject.name, reason, message, count: (.count // .series.count // 1)}' | no_uid | aliased
}
