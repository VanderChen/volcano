#!/usr/bin/env bash
# Helpers of the P5 Kind verification (the decision record of the search for a
# HyperNode, allocate argument hyperNodeDecisionRecordEnable), sourced by
# run.sh and toggle.sh. The caller sets PHASE, here (this directory), out (the
# directory of its results), scheduler_tag (the image tag of the scheduler),
# arguments (the arguments of the allocate action as JSON) and plugin_arguments
# (those of group-topology-affinity); cache (on|off: the UnschedulableJobCache
# feature gate), verbosity (-v of the scheduler) and actions are optional.
#
# Capacity is modelled with the extended resource vc015.volcano.sh/slot, as in
# the earlier phases: every worker has 8 slots (the nodes of the cases of the
# regression review have 8 CPUs), and pods that are bound by nodeName
# ("occupants") leave free what a scenario asks for. The scheduler scores a
# HyperNode by how full it is after the pods are placed.
#
# The eight workers, in the order of their names, are n1 .. n8 in the results.
# They are arranged in one of two topologies:
#
#   quad  region-0 (tier 3) > zone-0, zone-1 (tier 2) > rack-0 .. rack-3
#         (tier 1), two nodes per rack: rack-0 = n1 n2, rack-1 = n3 n4 (zone-0),
#         rack-2 = n5 n6, rack-3 = n7 n8 (zone-1).
#   two   zone-0 (tier 2) > rack-0 = n1 n2, rack-1 = n3 n4 (tier 1). The other
#         workers are in no HyperNode. This is the topology of the cases c06,
#         c07 and c14 of the regression review.
#
# Pods select nodes by "pools", which are node labels (pools); a pool that no
# node has stands for "nodes that no rack has".

# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
# The records are sorted the same way wherever the scripts run.
export LC_ALL=C
slot="vc015.volcano.sh/slot"
slots_per_node=8
pool_label="vc015.volcano.sh/pool"
taint_key="vc015.volcano.sh/taint"
group_label="volcano.sh/nodegroup-name"
finalizer="vc015.volcano.sh/hold"
record_key="hyperNodeDecisionRecordEnable"
manifests="${here}/manifests"
cache="${cache:-off}"
verbosity="${verbosity:-4}"
actions="${actions:-enqueue, allocate, backfill}"
mkdir -p "${manifests}" "${out}"

log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/run.log"; }
scheduler_pod() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running -o jsonpath='{.items[0].metadata.name}'
}
# The log of the scheduler is followed into a file from the start of the pod:
# at verbosity 4 the kubelet rotates the log within minutes, and "kubectl
# logs" then returns only what was written since the rotation. A position in
# the file (mark) stands for a point in time.
scheduler_log_file="${TMPDIR:-${out}}/scheduler-$(basename "${out}").log"
scheduler_log_pid=""
watch_pids=()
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
stop_watches() {
    local pid
    for pid in "${watch_pids[@]}"; do kill "${pid}" 2>/dev/null || true; wait "${pid}" 2>/dev/null || true; done
    watch_pids=()
}
trap 'stop_scheduler_log; stop_watches; rm -f "${scheduler_log_file}"' EXIT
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
wait_sessions() {
    # wait_sessions <mark> <n>: until the scheduler has opened n sessions since the mark.
    for _ in $(seq 1 240); do
        if (( $(sessions "$1") >= $2 )); then return 0; fi
        sleep 1
    done
    echo "the scheduler did not open $2 sessions in 240 s" >&2
}
# strip_log: a line of the scheduler log without severity, date, process and source position.
strip_log() { sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ [a-zA-Z_]+\.go:[0-9]+\] /\1 /'; }
no_uid() { sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g'; }
# The log lines and the metrics of the decision record.
selected_line='"Selected hyperNode for job"'
not_found_line='"No hyperNode found for job"'
job_table_line='"Verdicts of the candidate hyperNodes of job"'
subjob_table_line='"Verdicts of the candidate hyperNodes of subJob"'
inconsistent_line='"Decision record of (job|subJob) is inconsistent"'
ignored_line="Argument ${record_key} of action allocate is ignored"
unparsed_line="Could not parse argument: .* for key ${record_key}"
options_line='Search options of the allocate action changed'
record_metrics='volcano_hypernode_search_'
# log_kinds: the kinds of lines of a scheduler log, "<source file>: <text
# without what differs from line to line>", with their numbers.
log_kinds() {
    sed -E 's/^[IWE][0-9]+ [0-9:.]+ +[0-9]+ ([a-zA-Z_]+\.go):[0-9]+\] /\1: /' |
        awk '{
            file = $1; line = $0; sub(/^[^ ]+ /, "", line)
            if (substr(line, 1, 1) == "\"") { rest = substr(line, 2); kind = "\"" substr(rest, 1, index(rest, "\"")) }
            else {
                gsub(/<[^>]*>/, "<>", line); gsub(/[0-9a-f]+-[0-9a-f-]+/, "X", line); gsub(/[0-9]+(\.[0-9]+)?/, "N", line)
                n = split(line, w, " "); kind = w[1]
                for (i = 2; i <= n && i <= 5; i++) kind = kind " " w[i]
            }
            count[file " " kind]++
        } END { for (k in count) print count[k], k }' | sort -k2
}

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

# --- capacity, pools, taints, node groups and topology --------------------------
capacity() {
    # Every worker gets its slots; pools, taints and node groups are removed.
    local i node ready want
    for i in "${!workers[@]}"; do
        node="${workers[$i]}"
        kubectl patch node "${node}" --subresource=status --type=json \
            -p "[{\"op\":\"add\",\"path\":\"/status/capacity/${slot//\//~1}\",\"value\":\"${slots_per_node}\"}]" >/dev/null
    done
    pools; taints; node_groups
    want="$(printf "${slots_per_node} %.0s" "${workers[@]}")"
    for _ in $(seq 1 60); do
        ready="$(kubectl get node "${workers[@]}" -o jsonpath="{range .items[*]}{.status.allocatable.vc015\.volcano\.sh/slot}{' '}{end}")"
        [[ "${ready}" == "${want}" ]] && return
        sleep 1
    done
    echo "the workers do not report ${slots_per_node} slots: ${ready}" >&2; return 1
}
pools() {
    # pools <pool>=<alias>,<alias>...: the nodes of every pool; a pool that is
    # not named has no node afterwards.
    local spec pool alias i have want changed=0
    local -A wanted=()
    for spec in "$@"; do
        pool="${spec%%=*}"
        for alias in ${spec#*=}; do wanted["${alias}"]+=" ${pool}"; done
    done
    for i in "${!workers[@]}"; do
        have="$(kubectl get node "${workers[$i]}" -o json | jq -r --arg prefix "${pool_label}-" '[.metadata.labels | keys[] | select(startswith($prefix)) | ltrimstr($prefix)] | sort | join(" ")')"
        want="$(tr ' ' '\n' <<<"${wanted[${aliases[$i]}]:-}" | grep . | sort | paste -sd' ' - || true)"
        if [[ "${have}" == "${want}" ]]; then continue; fi
        changed=1
        for pool in ${have}; do
            if [[ " ${want} " != *" ${pool} "* ]]; then kubectl label node "${workers[$i]}" "${pool_label}-${pool}-" >/dev/null; fi
        done
        for pool in ${want}; do kubectl label node "${workers[$i]}" "${pool_label}-${pool}=true" --overwrite >/dev/null; done
    done
    if [[ "${changed}" == 1 ]]; then sleep 2; fi
    if [[ $# -gt 0 ]]; then echo "pools: $(IFS=';'; echo "$*" | tr ',' ' ')"; fi
}
taints() {
    # taints <alias>...: these workers, and no others, have a taint that the
    # pods of the jobs do not tolerate. Occupants are bound by nodeName.
    local i tainted changed=0
    for i in "${!workers[@]}"; do
        tainted="$(kubectl get node "${workers[$i]}" -o json | jq -r --arg key "${taint_key}" '[.spec.taints[]? | select(.key == $key)] | length')"
        if [[ " $* " == *" ${aliases[$i]} "* ]]; then
            if [[ "${tainted}" == 0 ]]; then kubectl taint node "${workers[$i]}" "${taint_key}=true:NoSchedule" --overwrite >/dev/null; changed=1; fi
        elif [[ "${tainted}" != 0 ]]; then
            kubectl taint node "${workers[$i]}" "${taint_key}-" >/dev/null; changed=1
        fi
    done
    if [[ "${changed}" == 1 ]]; then sleep 2; fi
    if [[ $# -gt 0 ]]; then echo "tainted: $*"; fi
}
node_groups() {
    # node_groups <alias>=<group>...: the node group of these workers (label
    # volcano.sh/nodegroup-name, read by the nodegroup plugin); the others have none.
    local i spec want have changed=0
    for i in "${!workers[@]}"; do
        want=""
        for spec in "$@"; do
            if [[ "${spec%%=*}" == "${aliases[$i]}" ]]; then want="${spec##*=}"; fi
        done
        have="$(kubectl get node "${workers[$i]}" -o json | jq -r --arg key "${group_label}" '.metadata.labels[$key] // ""')"
        if [[ "${have}" == "${want}" ]]; then continue; fi
        changed=1
        if [[ -n "${want}" ]]; then kubectl label node "${workers[$i]}" "${group_label}=${want}" --overwrite >/dev/null
        else kubectl label node "${workers[$i]}" "${group_label}-" >/dev/null; fi
    done
    if [[ "${changed}" == 1 ]]; then sleep 2; fi
    if [[ $# -gt 0 ]]; then echo "node groups: $*"; fi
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
    # topology quad|two: replaces the HyperNodes. The caller restarts the
    # scheduler afterwards (scheduler): a scheduler that sees a HyperNode
    # deleted while its parent still lists it keeps an entry without nodes for
    # it (seen in the P6 verification, with the unmodified scheduler as well).
    local name="$1" file="${manifests}/topology-$1.yaml" wanted existing stale i
    if [[ "${current_topology}" == "${name}" ]]; then return; fi
    case "${name}" in
    quad)
        {
            for i in 0 1 2 3; do hypernode "rack-${i}" 1 rack Node "${workers[$(( 2 * i ))]}" "${workers[$(( 2 * i + 1 ))]}"; done
            hypernode zone-0 2 zone HyperNode rack-0 rack-1
            hypernode zone-1 2 zone HyperNode rack-2 rack-3
            hypernode region-0 3 region HyperNode zone-0 zone-1
        } > "${file}" ;;
    two)
        {
            for i in 0 1; do hypernode "rack-${i}" 1 rack Node "${workers[$(( 2 * i ))]}" "${workers[$(( 2 * i + 1 ))]}"; done
            hypernode zone-0 2 zone HyperNode rack-0 rack-1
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
        echo "    <${aliases[$i]}> = ${workers[$i]}, $(kubectl get node "${workers[$i]}" -o jsonpath="{.status.allocatable.vc015\.volcano\.sh/slot}") slots"
    done
}

# --- pods that hold slots without being part of a job ---------------------------
holder() {
    # holder <pod name> <alias> <slots> <label>: the manifest of a pod that
    # holds the slots on the node. It is bound by nodeName, so no scheduler
    # places it and it belongs to no PodGroup.
    cat <<YAML
---
apiVersion: v1
kind: Pod
metadata:
  name: $1
  namespace: default
  labels: {$4: "true"}
spec:
  nodeName: $(node_of "$2")
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
    resources:
      requests: {${slot}: "$3"}
      limits: {${slot}: "$3"}
YAML
}
no_extras() {
    kubectl delete pod -l vc015/extra=true --wait=true --timeout=120s >/dev/null 2>&1 || true
}
free() {
    # free <n>=<slots>...: leaves that many slots free on the workers with
    # these numbers and none on the others, by one occupant per worker. Only
    # the occupants that differ from those in place are replaced; what is in
    # place is read from the cluster, so the function keeps no state. Extra
    # occupants (extra) are removed; terminating pods (terminating) are not
    # counted: the caller leaves their slots free here.
    local -A want=() occupied=(); local alias spec slots name created="" removed=() had_extras
    for alias in "${aliases[@]}"; do want["${alias}"]="${slots_per_node}"; done
    for spec in "$@"; do want["n${spec%%=*}"]=$(( slots_per_node - ${spec##*=} )); done
    had_extras="$(kubectl get pods -l vc015/extra=true -o name | wc -l)"
    no_extras
    # An occupant that was deleted may still be terminating.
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
        if (( slots > 0 )); then created+="$(holder "occupant-${alias}" "${alias}" "${slots}" vc015/occupant)"$'\n'; fi
    done
    if [[ -n "${created}" ]]; then
        kubectl apply -f - >/dev/null <<<"${created}"
        kubectl wait --for=condition=Ready pod -l vc015/occupant=true --timeout=180s >/dev/null
    fi
    if [[ -n "${created}" || ${#removed[@]} -gt 0 || "${had_extras}" != 0 ]]; then
        # The scheduler must have seen the change before a job is created.
        sleep 3
    fi
    echo "free slots: ${*:-none} (the other workers are full)"
}
extra() {
    # extra <alias>:<slots>...: one more pod that holds slots on the worker,
    # next to its occupant, so that it can be deleted alone (release_extra).
    local spec created=""
    for spec in "$@"; do created+="$(holder "extra-${spec%%:*}" "${spec%%:*}" "${spec##*:}" vc015/extra)"$'\n'; done
    kubectl apply -f - >/dev/null <<<"${created}"
    kubectl wait --for=condition=Ready pod -l vc015/extra=true --timeout=180s >/dev/null
    sleep 3
    echo "extra occupants: $*"
}
release_extra() {
    # release_extra <alias>: deletes the extra occupant of the worker.
    kubectl delete pod "extra-$1" --wait=true --timeout=60s >/dev/null
}
terminating() {
    # terminating <alias>:<slots>...: pods that hold the slots, are deleted at
    # once and stay: they ignore the termination signal for their grace period
    # of an hour, and a finalizer keeps the object. While they run with a
    # deletion timestamp the scheduler counts their slots as being released. (A
    # finalizer alone would not do: the kubelet stops the containers after the
    # grace period and the pod then is Failed or Succeeded, which the scheduler
    # does not count as releasing.)
    local spec
    for spec in "$@"; do
        kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: terminating-${spec%%:*}
  namespace: default
  labels: {vc015/terminating: "true"}
  finalizers: ["${finalizer}"]
spec:
  nodeName: $(node_of "${spec%%:*}")
  terminationGracePeriodSeconds: 3600
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sh", "-c", "trap '' TERM; while true; do sleep 1; done"]
    resources:
      requests: {${slot}: "${spec##*:}"}
      limits: {${slot}: "${spec##*:}"}
YAML
    done
    kubectl wait --for=condition=Ready pod -l vc015/terminating=true --timeout=120s >/dev/null
    kubectl delete pod -l vc015/terminating=true --wait=false >/dev/null
    sleep 5
    echo "terminating: $* ($(kubectl get pods -l vc015/terminating=true -o json | jq -r '[.items[] | .metadata.name + " phase=" + .status.phase + " deletionTimestamp=" + (if .metadata.deletionTimestamp then "set" else "none" end) + " finalizers=" + ((.metadata.finalizers // []) | length | tostring)] | join("; ")'))"
}
remove_terminating() {
    # remove_terminating: removes the terminating pods at once.
    local pod
    for pod in $(kubectl get pods -l vc015/terminating=true -o name 2>/dev/null); do
        kubectl patch "${pod}" --type=merge -p '{"metadata":{"finalizers":null}}' >/dev/null 2>&1 || true
    done
    kubectl delete pod -l vc015/terminating=true --force --grace-period=0 >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/terminating=true --timeout=60s >/dev/null 2>&1 || true
}
no_occupants() {
    remove_terminating
    no_extras
    kubectl delete pod -l vc015/occupant=true --wait=true --timeout=180s >/dev/null 2>&1 || true
}

# --- the scheduler --------------------------------------------------------------
# extra_plugin: "nodegroup" adds the nodegroup plugin to the tier of the
# plugins that filter and score (the scenario "queue" sets it); none unless set.
extra_plugin=""
render_conf() {
    # render_conf <arguments of allocate> <arguments of group-topology-affinity>
    local extra='/__EXTRA_PLUGINS__/d'
    if [[ "${extra_plugin}" == nodegroup ]]; then
        extra='s|__EXTRA_PLUGINS__|- name: nodegroup\n        arguments:\n          strict: false|'
    elif [[ -n "${extra_plugin}" ]]; then
        extra="s|__EXTRA_PLUGINS__|- name: ${extra_plugin}|"
    fi
    sed "s|__ACTIONS__|${actions}|; s|__ALLOCATE_ARGUMENTS__|$1|; s|__GROUP_TOPOLOGY_AFFINITY_ARGUMENTS__|$2|; ${extra}" "${here}/scheduler-conf.tmpl.yaml"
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
metrics_page() {
    # metrics_page: what the scheduler exports, through the proxy of the API server.
    kubectl get --raw "/api/v1/namespaces/volcano-system/pods/$(scheduler_pod):8080/proxy/metrics" 2>/dev/null || true
}
scrape() {
    # scrape: the series of the decision record.
    metrics_page | { grep -E "^${record_metrics}" || true; } | sort
}
families() {
    # families: the metric families of the scheduler, "<name> <type>".
    metrics_page | sed -n 's/^# TYPE \(volcano_[^ ]*\) \(.*\)$/\1 \2/p' | sort
}
decisions() {
    # decisions [<file>]: "<unit>/<result>=<n>,..." of volcano_hypernode_search_decisions_total, or "none".
    local value
    value="$({ if [[ -n "${1:-}" ]]; then cat "$1"; else scrape; fi; } | sed -nE 's/^volcano_hypernode_search_decisions_total\{result="([^"]*)",unit="([^"]*)"\} (.*)$/\2\/\1=\3/p' | sort | paste -sd, -)"
    echo "${value:-none}"
}
restart_scheduler() {
    # restart_scheduler <image tag> <on|off> <verbosity>: replaces the scheduler
    # pod by a new one with the image, with or without the unschedulable job
    # cache (feature gate UnschedulableJobCache; a job stays in the cache for
    # at most 5 minutes without a matching event, which is the default and
    # longer than a scenario, so that no record expires while a job is
    # observed) and with that verbosity, and returns when that pod is the only
    # scheduler pod left.
    #
    # The Deployment is changed once. Changing it twice in a row creates a pod
    # that is deleted as it starts and can go on scheduling for its grace
    # period next to the new scheduler (seen in the P6 verification).
    local before pods="" args
    before="$(scheduler_pods)"
    args="$(kubectl -n volcano-system get deploy volcano-scheduler -o json |
        jq -c --arg v "-v=$3" '[.spec.template.spec.containers[0].args[] | select((startswith("--feature-gates=") or startswith("--unschedulable-job-cache-max-skip-duration=") or startswith("-v=")) | not)] + [$v]')"
    if [[ "$2" == on ]]; then
        args="$(jq -c '. + ["--feature-gates=UnschedulableJobCache=true", "--unschedulable-job-cache-max-skip-duration=5m"]' <<<"${args}")"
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
count_lines() { grep -cE -e "$1" "${scheduler_log_file}" || true; }
finish_instance() {
    # finish_instance: records what the scheduler pod that is being followed
    # logged and counted about the decision record, and its identity at its end.
    if [[ -z "${scheduler_log_pid}" ]]; then return 0; fi
    sleep 2
    local file="${out}/instance-${instance}.txt"
    scrape > "${out}/metrics-${instance}.txt"
    families > "${out}/families-${instance}.txt"
    log_kinds < "${scheduler_log_file}" > "${out}/log-kinds-${instance}.txt"
    {
        echo "instance ${instance}: ${instance_description}"
        echo "scheduler at the end: $(scheduler_identity)"
        echo "scheduler pods in the cluster at the end, terminating ones included: $(scheduler_pods)"
        echo "log follower alive at the end: $(kill -0 "${scheduler_log_pid}" 2>/dev/null && echo yes || echo no); lines followed: $(wc -l < "${scheduler_log_file}"); bytes: $(wc -c < "${scheduler_log_file}")"
        echo "sessions: $(count_lines 'Open Session')"
        echo "log lines '${options_line}': $(count_lines "${options_line}")"
        { grep "${options_line}" "${scheduler_log_file}" || true; } | strip_log | sed 's/^/    /'
        echo "log lines '${ignored_line}': $(count_lines "${ignored_line}")"
        { grep "${ignored_line}" "${scheduler_log_file}" || true; } | strip_log | sed -n '1,3s/^/    /p'
        echo "log lines 'Could not parse argument ... for key ${record_key}': $(count_lines "${unparsed_line}")"
        echo "log lines of the record: selected=$(count_lines "${selected_line}") not-found=$(count_lines "${not_found_line}") job-tables=$(count_lines "${job_table_line}") subjob-tables=$(count_lines "${subjob_table_line}") inconsistent=$(count_lines "${inconsistent_line}")"
        echo "error lines (klog severity E) and panics: $(count_lines '^E[0-9]{4} |^panic:|^fatal error:')"
        { grep -E '^E[0-9]{4} |^panic:|^fatal error:' "${scheduler_log_file}" || true; } | strip_log | no_uid | cut -c1-300 | sort | uniq -c | sed -n '1,6s/^/    /p'
        echo "series of the record at the start: $(grep -c . "${out}/metrics-start-${instance}.txt" 2>/dev/null || true) (PodGroups in the namespace default at the start: $(cat "${out}/podgroups-at-start-${instance}.txt" 2>/dev/null || echo "?"))"
        echo "series of the record at the end: $(grep -c . "${out}/metrics-${instance}.txt" || true)"
        echo "families of the record at the end: $(sed -nE "s/^(${record_metrics}[a-z_]*) .*/\1/p" "${out}/families-${instance}.txt" | paste -sd, - | grep . || echo none)"
        echo "labels of the series of the record: $(grep -oE '[a-z_]+="' "${out}/metrics-${instance}.txt" | tr -d '="' | sort -u | paste -sd, - | grep . || echo none)"
        echo "decisions counted: $(decisions "${out}/metrics-${instance}.txt")"
        echo "skips of the unschedulable job cache in the log: $(count_lines 'suppressed by unschedulable-job cache')"
        echo "PodGroups in the namespace default at the end: $(kubectl get podgroup -n default --no-headers 2>/dev/null | wc -l)"
    } > "${file}"
    stop_scheduler_log
}
scheduler() {
    # scheduler [<allocate arguments> [<note>]]: applies the configuration and
    # the image ${scheduler_tag}, restarts the scheduler with or without the
    # unschedulable job cache (${cache}) at verbosity ${verbosity}, follows its
    # log from the start and records what runs in environment.txt. The
    # arguments of the allocate action are ${arguments} unless given.
    local allocate_arguments="${1:-${arguments}}" note="${2:-}" options
    finish_instance
    render_conf "${allocate_arguments}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1
    restart_scheduler "${scheduler_tag}" "${cache}" "${verbosity}"
    instance=$(( instance + 1 ))
    instance_description="topology ${current_topology}, unschedulable job cache ${cache}, verbosity ${verbosity}, actions ${actions}, allocate arguments ${allocate_arguments}, group-topology-affinity arguments ${plugin_arguments}${extra_plugin:+, extra plugin ${extra_plugin}}${note:+, ${note}}"
    start_scheduler_log
    scrape > "${out}/metrics-start-${instance}.txt"
    kubectl get podgroup -n default --no-headers 2>/dev/null | wc -l > "${out}/podgroups-at-start-${instance}.txt"
    sleep 3
    options="$({ grep "${options_line}" "${scheduler_log_file}" || true; } | tail -n 1 | sed -E "s/^.*${options_line}\" //")"
    {
        echo "--- instance ${instance}: ${instance_description}"
        echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}'), $(kubectl get nodes --no-headers | wc -l) nodes"
        echo "scheduler pods in the cluster, terminating ones included: $(scheduler_pods)"
        kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
            -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name} uid={.metadata.uid} restarts={.status.containerStatuses[0].restartCount}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}args: {.spec.containers[0].args}{"\n"}{end}'
        # The image ID reported by the node is the digest of the import, not the
        # local image ID, so the binary itself is compared as well.
        echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec "$(scheduler_pod)" -- sha256sum /vc-scheduler | cut -d' ' -f1)"
        echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
        # The options of the allocate action as the scheduler read them. It logs
        # them when they change, so nothing is logged while all are off.
        echo "search options the scheduler logged: ${options:-none (they are logged when one is on)}"
        echo "warning that the argument is ignored: $(count_lines "${ignored_line}")"
        echo "series of the record before any job: $(grep -c . "${out}/metrics-start-${instance}.txt" || true)"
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
    #   name=<name>      name of the PodGroup and prefix of the names of the pods
    #   id=<id>          value of the label vc015/job of the pods (the name
    #                    unless given; a label value has at most 63 characters)
    #   min=<n>          minMember (the number of pods)
    #   mode=hard|soft tier=<n>
    #                    network topology of the job (none)
    #   minslots=<n>     minResources of the PodGroup, in slots (none)
    #   app=<value>      label app of the PodGroup
    #   avoid=<value>    required PodGroup anti-affinity, at the zone tier, to
    #                    the PodGroups with that label app
    #   queue=<name>     queue of the PodGroup (default)
    #   prio=<name>      priority class of the PodGroup and of the pods (none)
    #   preemptable=1    the pods carry volcano.sh/preemptable: "true"
    #   stubborn=<s>     the pods ignore the termination signal and have a
    #                    grace period of <s> seconds
    #   policy=<name>:<tier>:<size>:<min>[:<role>]
    #                    a SubGroup policy for the pods with role=<role> (the
    #                    name unless given: a label value has at most 63
    #                    characters), one SubGroup for each value of their
    #                    label index; a SubGroup must fit a HyperNode of the
    #                    tier (hard; no network topology with "-") and is
    #                    placed with <size> of its pods; the job needs <min>
    #                    of the SubGroups.
    #   pod=<name>:<role>:<index>:<slots>[:<pool>]
    #                    a pod <job>-<name>-<i>, where <i> counts the pods of
    #                    that name. It has role=<role> ("-": none) and
    #                    index=<index>, asks for the slots (0: it has no
    #                    resource requests) and selects the nodes of the pool.
    local name="" id="" min="" mode="" tier="" minslots="" app="" avoid="" queue="default" prio="" preemptable="" stubborn=""
    local policies=() pods=() argument
    for argument in "$@"; do
        case "${argument%%=*}" in
        name|id|min|mode|tier|minslots|app|avoid|queue|prio|preemptable|stubborn) printf -v "${argument%%=*}" '%s' "${argument#*=}" ;;
        policy) policies+=("${argument#*=}") ;;
        pod) pods+=("${argument#*=}") ;;
        *) echo "job: unknown argument ${argument}" >&2; return 1 ;;
        esac
    done
    id="${id:-${name}}"
    # Quotes inside ${...:+...} are dropped in a here-document, so the text is built here.
    local marked=""
    if [[ -n "${preemptable}" ]]; then marked=', volcano.sh/preemptable: "true"'; fi
    local -A count=()
    local pod pod_name policy index slots pool i
    for pod in "${pods[@]}"; do
        IFS=: read -r pod_name policy index slots pool <<<"${pod}"
        i="${count[${pod_name}]:-0}"
        count["${pod_name}"]=$(( i + 1 ))
        cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: ${name}-${pod_name}-${i}
  namespace: default
  labels: {vc015/job: ${id}, role: "${policy/#-/none}", index: "${index}"}
  annotations: {scheduling.k8s.io/group-name: ${name}${marked}}
spec:
  schedulerName: volcano
  restartPolicy: Never
  terminationGracePeriodSeconds: ${stubborn:-0}
YAML
        if [[ -n "${prio}" ]]; then echo "  priorityClassName: ${prio}"; fi
        if [[ -n "${pool}" ]]; then echo "  nodeSelector: {${pool_label}-${pool}: \"true\"}"; fi
        cat <<YAML
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: $(if [[ -n "${stubborn}" ]]; then echo "[\"sh\", \"-c\", \"trap '' TERM; while true; do sleep 1; done\"]"; else echo '["sleep", "36000"]'; fi)
YAML
        # A pod of 0 slots has no resource requests at all.
        if [[ "${slots}" != 0 ]]; then
            cat <<YAML
    resources:
      requests: {${slot}: "${slots}"}
      limits: {${slot}: "${slots}"}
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
  queue: ${queue}
YAML
    if [[ -n "${prio}" ]]; then echo "  priorityClassName: ${prio}"; fi
    if [[ -n "${minslots}" ]]; then echo "  minResources: {${slot}: \"${minslots}\"}"; fi
    if [[ -n "${mode}" ]]; then echo "  networkTopology: {mode: ${mode}, highestTierAllowed: ${tier}}"; fi
    if (( ${#policies[@]} > 0 )); then
        echo "  subGroupPolicy:"
        local policy_name policy_tier size policy_min role
        for policy in "${policies[@]}"; do
            IFS=: read -r policy_name policy_tier size policy_min role <<<"${policy}"
            cat <<YAML
  - name: "${policy_name}"
    labelSelector: {matchLabels: {role: "${role:-${policy_name}}"}}
    matchLabelKeys: ["index"]
    subGroupSize: ${size}
    minSubGroups: ${policy_min}
YAML
            if [[ "${policy_tier}" != - ]]; then echo "    networkTopology: {mode: hard, highestTierAllowed: ${policy_tier}}"; fi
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
    # vcjob name=<name> replicas=<n> slots=<n> [mode=hard|soft tier=<n>] [pool=<pool>]:
    # prints the manifest of a Volcano Job of one task "w". The controller
    # creates its PodGroup, <name>-<uid>, and its pods, <name>-w-<i>.
    local name="" replicas=2 slots=1 mode="" tier="" pool="" argument
    for argument in "$@"; do
        case "${argument%%=*}" in
        name|replicas|slots|mode|tier|pool) printf -v "${argument%%=*}" '%s' "${argument#*=}" ;;
        *) echo "vcjob: unknown argument ${argument}" >&2; return 1 ;;
        esac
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
  minAvailable: ${replicas}
YAML
    if [[ -n "${mode}" ]]; then echo "  networkTopology: {mode: ${mode}, highestTierAllowed: ${tier}}"; fi
    cat <<YAML
  tasks:
  - name: w
    replicas: ${replicas}
    template:
      metadata:
        labels: {vc015/job: ${name}}
      spec:
        restartPolicy: Never
        terminationGracePeriodSeconds: 0
YAML
    if [[ -n "${pool}" ]]; then echo "        nodeSelector: {${pool_label}-${pool}: \"true\"}"; fi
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
}
priority_classes() {
    # The priority classes of the scenario "preempt".
    kubectl apply -f - >/dev/null <<YAML
apiVersion: scheduling.k8s.io/v1
kind: PriorityClass
metadata: {name: vc015-high}
value: 1000
---
apiVersion: scheduling.k8s.io/v1
kind: PriorityClass
metadata: {name: vc015-low}
value: 10
YAML
}
team_queue() {
    # The queue "team" is limited to the nodes of the node group "team", which
    # are the nodes with the label volcano.sh/nodegroup-name=team (nodegroup plugin).
    kubectl apply -f - >/dev/null <<YAML
apiVersion: scheduling.volcano.sh/v1beta1
kind: Queue
metadata:
  name: team
spec:
  weight: 1
  reclaimable: false
  affinity:
    nodeGroupAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
      - team
YAML
    for _ in $(seq 1 30); do
        [[ "$(kubectl get queue team -o jsonpath='{.status.state}')" == Open ]] && break
        sleep 1
    done
}
name_of() {
    # name_of <arguments of job or vcjob>...: "<id> <name>".
    local argument name="" id=""
    for argument in "$@"; do
        case "${argument%%=*}" in name) name="${argument#*=}" ;; id) id="${argument#*=}" ;; esac
    done
    echo "${id:-${name}} ${name}"
}
submit() {
    # submit <arguments of job>...: writes manifests/<id>.yaml and applies it.
    local id name
    read -r id name <<<"$(name_of "$@")"
    job "$@" > "${manifests}/${id}.yaml"
    kubectl apply -f "${manifests}/${id}.yaml" >/dev/null
}
submit_vcjob() {
    # submit_vcjob <arguments of vcjob>...: writes manifests/<name>.yaml and applies it.
    local id name
    read -r id name <<<"$(name_of "$@")"
    vcjob "$@" > "${manifests}/${id}.yaml"
    kubectl apply -f "${manifests}/${id}.yaml" >/dev/null
}
delete_job() {
    # delete_job <id>...: deletes the Volcano Jobs, pods and PodGroups of the
    # jobs and waits for the pods to be gone.
    local id
    for id in "$@"; do
        kubectl delete jobs.batch.volcano.sh "${id}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
        kubectl delete -f "${manifests}/${id}.yaml" --ignore-not-found --wait=false >/dev/null 2>&1 || true
        kubectl delete pod -l "vc015/job=${id}" --wait=false >/dev/null 2>&1 || true
    done
    for id in "$@"; do
        kubectl wait --for=delete pod -l "vc015/job=${id}" --timeout=90s >/dev/null 2>&1 || true
        # The controller of a Volcano Job can create a pod again while the Job is being deleted.
        if [[ -n "$(kubectl get pods -l "vc015/job=${id}" -o name 2>/dev/null)" ]]; then
            sleep 2
            kubectl delete pod -l "vc015/job=${id}" --force --grace-period=0 >/dev/null 2>&1 || true
            kubectl wait --for=delete pod -l "vc015/job=${id}" --timeout=90s >/dev/null 2>&1 || true
        fi
    done
    # The scheduler must have seen the pods go before the next job is created.
    sleep 3
}
delete_all_jobs() {
    kubectl delete jobs.batch.volcano.sh -l vc015/vcjob=true --wait=false >/dev/null 2>&1 || true
    kubectl delete pod -l vc015/job --force --grace-period=0 >/dev/null 2>&1 || true
    kubectl delete podgroup -l vc015/group=true --wait=false >/dev/null 2>&1 || true
    kubectl wait --for=delete jobs.batch.volcano.sh -l vc015/vcjob=true --timeout=90s >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/job --timeout=90s >/dev/null 2>&1 || true
    kubectl delete pod -l vc015/job --force --grace-period=0 >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/job --timeout=90s >/dev/null 2>&1 || true
}

# --- what is observed -----------------------------------------------------------
podgroup_of() {
    # podgroup_of <id>: the name of the PodGroup of the job: what its pods
    # name, or the id for a job without pods.
    local name
    name="$(kubectl get pods -l "vc015/job=$1" -o jsonpath='{.items[0].metadata.annotations.scheduling\.k8s\.io/group-name}' 2>/dev/null || true)"
    echo "${name:-$1}"
}
running_pods() { kubectl get pods -l "vc015/job=$1" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l; }
all_pods() { kubectl get pods -l "vc015/job=$1" --no-headers 2>/dev/null | wc -l; }
wait_running() {
    # wait_running <id> <pods> [<limit>]: seconds until that many pods of the
    # job run, or "timeout" after the limit (60 seconds unless given).
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 "${3:-60}"); do
        if [[ "$(running_pods "$1")" -ge "$2" ]]; then echo "$(( $(date +%s) - t0 ))"; return; fi
        sleep 1
    done
    echo "timeout"
}
wait_pods() {
    # wait_pods <id> <n>: until the job has n pods.
    for _ in $(seq 1 40); do
        if (( $(all_pods "$1") >= $2 )); then return; fi
        sleep 1
    done
}
pod_nodes() {
    # pod_nodes <id>: "<pod without the name of the job>=<alias of its node>,..." for
    # the pods that have a node, by name; "-" when none has.
    local pod node list="" prefix
    prefix="$(podgroup_of "$1")"
    while read -r pod node; do
        if [[ -n "${node}" ]]; then pod="${pod#"${prefix}"-}"; list+="${list:+,}${pod#"$1"-}=$(alias_of "${node}")"; fi
    done < <(kubectl get pods -l "vc015/job=$1" --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeName}{"\n"}{end}')
    echo "${list:--}"
}
placement() {
    # placement <id>: "running=<running>/<pods> on=<pod>=<node>,... annotation=<HyperNode
    # recorded for the job> phase=<phase of the PodGroup>".
    local group annotation
    group="$(podgroup_of "$1")"
    annotation="$(kubectl get podgroup "${group}" -o jsonpath='{.metadata.annotations.volcano\.sh/job-allocated-hypernode}' 2>/dev/null || true)"
    echo "running=$(running_pods "$1")/$(all_pods "$1") on=$(pod_nodes "$1") annotation=${annotation:--} phase=$(kubectl get podgroup "${group}" -o jsonpath='{.status.phase}' 2>/dev/null || true)"
}
search_log() {
    # search_log <id> <mark> [<mark>]: what the scheduler logged about the
    # search of the job in that part of its log, one line per event, prefixed
    # with the number of the session among the sessions of that part:
    #   s<n> round <i>             the tie round of the job in the session
    #   s<n> trial <HyperNode>     a trial of the job in a candidate begins
    #   s<n> placed <HyperNode>    the search placed the job in the candidate
    #   s<n> selected <HyperNode> tier=<tier> rank=<rank> candidates=<n> trials=<n> verdicts=<counts>
    #                              the decision record of a job that is placed (verbosity 3)
    #   s<n> none <summary>        the decision record of a job that is not placed (verbosity 4)
    #   s<n> skipped               the job was left out by the unschedulable job cache
    # What was logged before the first session of that part was opened is left out.
    local job since="$2" until="${3:-}"
    job="default/$(podgroup_of "$1")"
    scheduler_logs "${since}" ${until:+"${until}"} | awk -v job="${job}" '
        function field(name,    pattern) {
            pattern = " " name "=\"[^\"]*\""
            if (match($0, pattern)) return substr($0, RSTART + length(name) + 3, RLENGTH - length(name) - 4)
            return ""
        }
        function number(name,    pattern) {
            pattern = " " name "=[0-9a-z.-]+"
            if (match($0, pattern)) return substr($0, RSTART + length(name) + 2, RLENGTH - length(name) - 2)
            return "-"
        }
        /Open Session/ { session++; next }
        session == 0 { next }
        index($0, "Job <" job "> ") && /suppressed by unschedulable-job cache/ { print "s" session " skipped"; next }
        index($0, "job=\"" job "\"") == 0 { next }
        /"Try to allocate resource for job with tie round"/ { print "s" session " round " number("tieRound"); next }
        /"Try to allocate resource for job in hyperNode"/ { print "s" session " trial " field("hyperNode"); next }
        /"Allocate job to hyperNode success"/ { print "s" session " placed " field("hyperNode"); next }
        /"Selected hyperNode for job"/ { v = field("verdicts"); gsub(/ /, "_", v); print "s" session " selected " field("hyperNode") " tier=" field("tier") " rank=" number("rank") " candidates=" number("candidates") " trials=" number("trials") " verdicts=" v; next }
        /"No hyperNode found for job"/ { print "s" session " none " field("search"); next }
    '
}
conditions_of() {
    # conditions_of <id>: the conditions of the PodGroup of the job, as JSON lines.
    kubectl get podgroup "$(podgroup_of "$1")" -o json | jq -c '.status.conditions[]? | {podgroup: "condition", type, status, reason, message}' | no_uid | aliased
}
reported() {
    # reported <id>: the conditions of the PodGroup and what the pods report.
    {
        conditions_of "$1"
        kubectl get pods -l "vc015/job=$1" -o json | jq -c '.items | sort_by(.metadata.name)[] | {pod: .metadata.name, phase: .status.phase, nominated: (.status.nominatedNodeName // "")} + ((.status.conditions // [])[] | select(.type == "PodScheduled") | {status, reason, message})'
    } | no_uid | aliased
}
unschedulable_message() {
    # unschedulable_message <id>: the message of the Unschedulable condition of the PodGroup, or nothing.
    kubectl get podgroup "$(podgroup_of "$1")" -o json | jq -r '.status.conditions[]? | select(.type == "Unschedulable") | .message'
}
job_events() {
    # job_events <id>: the events of the PodGroup, the pods and the Volcano Job
    # of this instance of the job (selected by UID, so that an earlier job of
    # the same name does not count), as JSON lines {kind, name, reason, message, count}.
    local job="$1" uids
    uids="$({ kubectl get pods -l "vc015/job=${job}" -o json || true; kubectl get podgroup "$(podgroup_of "${job}")" -o json || true; kubectl get jobs.batch.volcano.sh "${job}" -o json || true; } 2>/dev/null |
        jq -c '[.items[]?, (select(.kind == "PodGroup" or .kind == "Job")) | .metadata.uid]' | jq -sc 'add // []')"
    kubectl get events -o json | jq -c --argjson uids "${uids}" '.items | sort_by(.involvedObject.kind, .involvedObject.name, .reason, .message)[] | select(.involvedObject.uid as $uid | $uids | index($uid)) | {kind: .involvedObject.kind, name: .involvedObject.name, reason, message, count: (.count // .series.count // 1)}' | no_uid | aliased
}
search_of() {
    # search_of: the part "Search:" of the message it reads, or "none". The
    # part ends before "; Node:", before "; subJob" or with the message.
    local message summary
    message="$(cat)"
    summary="$(sed -nE 's/.*; Search: (no placement (found|exists), .*)$/\1/p' <<<"${message}" | sed -E 's/; (Node|subJob[^:]*): .*$//' | sed -n 1p)"
    echo "${summary:-none}"
}
# encoded: a text as one word of a record (spaces become "_").
encoded() { tr ' ' '_'; }
