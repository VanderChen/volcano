#!/usr/bin/env bash
# Helpers of the P7b/P8 Kind verification, sourced by run.sh and toggle.sh.
# The caller sets PHASE, here (this directory), out (the directory of its
# results), scheduler_tag (the image tag of the scheduler) and arguments (the
# arguments of the allocate action as JSON).
#
# Capacity is modelled with the extended resource vc015.volcano.sh/slot: every
# worker has 8 slots. A pod of a job under test asks for 6 slots unless said
# otherwise, so a node holds one of them, as in the unit tests of P7b (8 cards
# per node, 6 per task).
#
# Two topologies are used, both over the eight workers in the order of their
# names. The alias of a node is what the results show instead of its name.
#
#   hb      region-1 (tier 3) > zone-a..zone-d (tier 2) > rack-a1..rack-d2
#           (tier 1) > one node per rack. Aliases a1 a2 b1 b2 c1 c2 d1 d2.
#           hb-no-region is the same without region-1: the zones have no
#           common HyperNode. hb-irregular is hb with one more HyperNode,
#           rack-x, that holds the node c1 as rack-c1 does, so the HyperNodes
#           are not a tree.
#   racks   zone-1, zone-2 (tier 2) > rack-1..rack-4 (tier 1) > two nodes per
#           rack. Aliases 1a 1b 2a 2b 3a 3b 4a 4b.

# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
slot="vc015.volcano.sh/slot"
slots_per_node=8
manifests="${here}/manifests"
mkdir -p "${manifests}" "${out}"

log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/run.log"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }
scheduler_pod() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running -o jsonpath='{.items[0].metadata.name}'
}
scheduler_logs() { kubectl -n volcano-system logs "$(scheduler_pod)" --since-time="$1" 2>/dev/null || true; }
# strip_log: a line of the scheduler log without severity, date, process and source position.
strip_log() { sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ [a-zA-Z_]+\.go:[0-9]+\] /\1 /'; }

workers=($(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort))
aliases=(a1 a2 b1 b2 c1 c2 d1 d2)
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
no_uid() { sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g'; }

# --- capacity and topology ------------------------------------------------------
capacity() {
    local node ready want
    for node in "${workers[@]}"; do
        kubectl patch node "${node}" --subresource=status --type=json \
            -p "[{\"op\":\"add\",\"path\":\"/status/capacity/${slot//\//~1}\",\"value\":\"${slots_per_node}\"}]" >/dev/null
        kubectl label node "${node}" volcano.sh/nodegroup-name- >/dev/null 2>&1 || true
    done
    want="$(printf "${slots_per_node}%.0s" "${workers[@]}")"
    for _ in $(seq 1 60); do
        ready="$(kubectl get node "${workers[@]}" -o jsonpath="{range .items[*]}{.status.allocatable.vc015\.volcano\.sh/slot}{end}")"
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
    # topology hb|hb-no-region|hb-irregular|racks: replaces the HyperNodes.
    local name="$1" file="${manifests}/topology-$1.yaml" zone wanted existing stale i
    if [[ "${current_topology}" == "${name}" ]]; then return; fi
    case "${name}" in
    hb|hb-no-region|hb-irregular)
        aliases=(a1 a2 b1 b2 c1 c2 d1 d2)
        {
            for i in "${!workers[@]}"; do hypernode "rack-${aliases[$i]}" 1 rack Node "${workers[$i]}"; done
            for zone in a b c d; do hypernode "zone-${zone}" 2 zone HyperNode "rack-${zone}1" "rack-${zone}2"; done
            if [[ "${name}" != hb-no-region ]]; then hypernode region-1 3 region HyperNode zone-a zone-b zone-c zone-d; fi
            # The node c1 is a member of rack-c1 and of rack-x, which has no parent.
            if [[ "${name}" == hb-irregular ]]; then hypernode rack-x 1 rack Node "${workers[4]}"; fi
        } > "${file}" ;;
    racks)
        aliases=(1a 1b 2a 2b 3a 3b 4a 4b)
        {
            for i in 1 2 3 4; do hypernode "rack-${i}" 1 rack Node "${workers[$(( 2 * i - 2 ))]}" "${workers[$(( 2 * i - 1 ))]}"; done
            hypernode zone-1 2 zone HyperNode rack-1 rack-2
            hypernode zone-2 2 zone HyperNode rack-3 rack-4
        } > "${file}" ;;
    *) echo "unknown topology ${name}" >&2; return 1 ;;
    esac
    wanted="$(sed -n 's/^  name: //p' "${file}" | sed 's|^|hypernode.topology.volcano.sh/|' | sort)"
    existing="$(kubectl get hypernode -o name | sort)"
    for stale in $(comm -23 <(echo "${existing}") <(echo "${wanted}")); do
        kubectl delete "${stale}" --wait=true >/dev/null
    done
    kubectl apply -f "${file}" >/dev/null
    current_topology="${name}"
    # The scheduler follows HyperNodes without a restart; give it a few sessions.
    sleep 5
}
show_topology() {
    kubectl get hypernode -o json | jq -r '.items | sort_by(-.spec.tier, .metadata.name)[] | "    tier " + (.spec.tier | tostring) + " " + .metadata.name + ": " + ([.spec.members[].selector.exactMatch.name] | join(" "))' | aliased
}

# --- pods that hold slots without being part of a job ---------------------------
occupants() {
    # occupants <alias>:<slots>...: replaces the occupants. They are bound by
    # nodeName, so no scheduler places them and they belong to no PodGroup.
    kubectl delete pod -l vc015/occupant=true --wait=true --timeout=90s >/dev/null 2>&1 || true
    local spec
    for spec in "$@"; do
        kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: occupant-${spec%%:*}
  namespace: default
  labels: {vc015/occupant: "true"}
spec:
  nodeName: $(node_of "${spec%%:*}")
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
    resources:
      requests: {${slot}: "${spec##*:}"}
      limits: {${slot}: "${spec##*:}"}
YAML
    done
    if [[ $# -gt 0 ]]; then
        kubectl wait --for=condition=Ready pod -l vc015/occupant=true --timeout=120s >/dev/null
    fi
    echo "occupants: ${*:-none}"
}

# --- the scheduler --------------------------------------------------------------
current_scheduler=""
render_conf() {
    # render_conf <template> <arguments of group-topology-affinity>
    sed "s|__ALLOCATE_ARGUMENTS__|${arguments}|; s|__GROUP_TOPOLOGY_AFFINITY_ARGUMENTS__|$2|" "${here}/$1"
}
scheduler_identity() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name} uid={.metadata.uid} restarts={.status.containerStatuses[0].restartCount} image={.spec.containers[0].image}{end}'
}
restart_scheduler() {
    local previous
    previous="$(scheduler_pod)"
    kubectl -n volcano-system rollout restart deploy/volcano-scheduler >/dev/null
    kubectl -n volcano-system rollout status deploy/volcano-scheduler --timeout=180s >/dev/null
    kubectl -n volcano-system wait --for=delete "pod/${previous}" --timeout=120s >/dev/null 2>&1 || true
    sleep 8
}
scheduler() {
    # scheduler <configuration template> [<arguments of group-topology-affinity> [on]]:
    # applies the configuration, the image and the flags and restarts the
    # scheduler, unless it runs with them already. "on" enables the
    # unschedulable job cache (feature gate UnschedulableJobCache), in which a
    # job stays for at most a minute without a matching event; the default of
    # the scheduler is 5 minutes. Records what runs in environment.txt.
    local conf="$1" plugin_arguments="${2:-{\}}" cache="${3:-off}" key args options
    key="${scheduler_tag}|${conf}|${plugin_arguments}|${cache}"
    if [[ "${current_scheduler}" == "${key}" ]]; then return; fi
    render_conf "${conf}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1
    args="$(kubectl -n volcano-system get deploy volcano-scheduler -o json |
        jq -c '[.spec.template.spec.containers[0].args[] | select((startswith("--feature-gates=") or startswith("--unschedulable-job-cache-max-skip-duration=")) | not)]')"
    if [[ "${cache}" == on ]]; then
        args="$(jq -c '. + ["--feature-gates=UnschedulableJobCache=true", "--unschedulable-job-cache-max-skip-duration=1m"]' <<<"${args}")"
    fi
    kubectl -n volcano-system patch deploy volcano-scheduler --type=json \
        -p "[{\"op\":\"replace\",\"path\":\"/spec/template/spec/containers/0/args\",\"value\":${args}}]" >/dev/null
    kubectl -n volcano-system set image deploy/volcano-scheduler "volcano-scheduler=volcanosh/vc-scheduler:${scheduler_tag}" >/dev/null
    restart_scheduler
    current_scheduler="${key}"
    {
        echo "--- ${conf}, arguments of group-topology-affinity ${plugin_arguments}, unschedulable job cache ${cache}"
        kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
            -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name} on {.spec.nodeName}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}args: {.spec.containers[0].args}{"\n"}{end}'
        # The image ID reported by the node is the digest of the import, not the
        # local image ID, so the binary itself is compared as well.
        echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec "$(scheduler_pod)" -- sha256sum /vc-scheduler | cut -d' ' -f1)"
        echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
        # The options of the allocate action as the scheduler read them. It logs
        # them when they change, so nothing is logged while all are off.
        options="$(kubectl -n volcano-system logs "$(scheduler_pod)" 2>/dev/null | { grep 'Search options of the allocate action changed' || true; } | tail -n 1 | sed -E 's/^.*Search options of the allocate action changed" //')"
        echo "search options the scheduler logged: ${options:-none (they are logged when one is on)}"
        echo "scheduler configuration:"
        kubectl -n volcano-system exec "$(scheduler_pod)" -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
    } >> "${out}/environment.txt"
}

# --- jobs: a PodGroup and the pods that name it ---------------------------------
group() {
    # group <key>=<value>...: prints the manifest of a PodGroup and its pods.
    #   name       name of the PodGroup; the pods are <name>-<index>
    #   tasks      number of pods (1)
    #   slots      slots a pod asks for (6)
    #   min        minMember (the number of pods)
    #   app        value of the label "app" of the PodGroup, which the terms select
    #   term       required|preferred|none: PodGroup anti-affinity to the
    #              PodGroups with the same label "app" (none)
    #   termtier   tier of the term (2, the zone)
    #   mode,tier  network topology of the job: hard|soft and highestTierAllowed
    #   subgroups  none: no SubGroup policy
    #              rack: every pod is a SubGroup that must fit a rack (tier 1);
    #                    the first half are of the policy prefill, the others decode
    #              zone: SubGroups of two pods that must each fit a zone (tier 2)
    #   node       comma-separated aliases; pod <index> selects the node of entry <index>
    #   gate       non-empty: the pods are created with a scheduling gate
    #   minslots   minResources of the PodGroup, in slots
    #   queue      queue of the PodGroup (default)
    #   only       comma-separated indexes: print these pods only, without the PodGroup
    local name="" tasks=1 slots=6 min="" app="" term=none termtier=2 mode="" tier="" subgroups=none node="" gate="" queue=default only="" minslots=""
    local argument i role index selected half
    for argument in "$@"; do
        case "${argument%%=*}" in
        name|tasks|slots|min|app|term|termtier|mode|tier|subgroups|node|gate|queue|only|minslots) printf -v "${argument%%=*}" '%s' "${argument#*=}" ;;
        *) echo "group: unknown argument ${argument}" >&2; return 1 ;;
        esac
    done
    half=$(( tasks / 2 ))
    if [[ -z "${only}" ]]; then
        cat <<YAML
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata:
  name: ${name}
  namespace: default
  labels: {vc015/group: "true"${app:+, app: ${app}}}
spec:
  minMember: ${min:-${tasks}}
  queue: ${queue}
YAML
        if [[ -n "${minslots}" ]]; then
            echo "  minResources: {${slot}: \"${minslots}\"}"
        fi
        if [[ -n "${mode}" ]]; then
            echo "  networkTopology: {mode: ${mode}, highestTierAllowed: ${tier}}"
        fi
        case "${subgroups}" in
        rack)
            cat <<YAML
  subGroupPolicy:
  - name: prefill
    labelSelector: {matchLabels: {role: prefill}}
    matchLabelKeys: ["index"]
    subGroupSize: 1
    minSubGroups: ${half}
    networkTopology: {mode: hard, highestTierAllowed: 1}
  - name: decode
    labelSelector: {matchLabels: {role: decode}}
    matchLabelKeys: ["index"]
    subGroupSize: 1
    minSubGroups: $(( tasks - half ))
    networkTopology: {mode: hard, highestTierAllowed: 1}
YAML
            ;;
        zone)
            cat <<YAML
  subGroupPolicy:
  - name: worker
    labelSelector: {matchLabels: {role: worker}}
    matchLabelKeys: ["index"]
    subGroupSize: 2
    minSubGroups: ${half}
    networkTopology: {mode: hard, highestTierAllowed: 2}
YAML
            ;;
        esac
        case "${term}" in
        required)
            cat <<YAML
  topologyAffinity:
    podGroupAntiAffinity:
      required:
      - podGroupSelector: {matchLabels: {app: ${app}}}
        topologyTier: ${termtier}
YAML
            ;;
        preferred)
            cat <<YAML
  topologyAffinity:
    podGroupAntiAffinity:
      preferred:
      - podGroupSelector: {matchLabels: {app: ${app}}}
        topologyTier: ${termtier}
        weight: 100
YAML
            ;;
        esac
    fi
    IFS=, read -r -a selected <<<"${node}"
    for (( i = 0; i < tasks; i++ )); do
        if [[ -n "${only}" && ",${only}," != *",${i},"* ]]; then continue; fi
        role=worker; index="${i}"
        case "${subgroups}" in
        rack) if (( i < half )); then role=prefill; else role=decode; fi ;;
        zone) index=$(( i / 2 )) ;;
        esac
        cat <<YAML
---
apiVersion: v1
kind: Pod
metadata:
  name: ${name}-${i}
  namespace: default
  labels: {vc015/job: ${name}, role: ${role}, index: "${index}"}
  annotations: {scheduling.k8s.io/group-name: ${name}}
spec:
  schedulerName: volcano
  restartPolicy: Never
  terminationGracePeriodSeconds: 0
YAML
        if [[ -n "${selected[$i]:-}" ]]; then
            echo "  nodeSelector: {kubernetes.io/hostname: $(node_of "${selected[$i]}")}"
        fi
        if [[ -n "${gate}" ]]; then
            echo "  schedulingGates: [{name: vc015.volcano.sh/hold}]"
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
    # submit <manifest> <arguments of group>...: writes manifests/<manifest>.yaml and applies it.
    local manifest="${manifests}/$1.yaml"; shift
    group "$@" > "${manifest}"
    kubectl apply -f "${manifest}" >/dev/null
}
delete_groups() {
    # delete_groups <name>...: deletes the pods and the PodGroups and waits for the pods to be gone.
    local name
    for name in "$@"; do
        kubectl delete pod -l "vc015/job=${name}" --wait=false >/dev/null 2>&1 || true
        kubectl delete podgroup "${name}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
    done
    for name in "$@"; do
        kubectl wait --for=delete pod -l "vc015/job=${name}" --timeout=90s >/dev/null 2>&1 || true
    done
}
recreate_pod() {
    # recreate_pod <index> <arguments of group>...: deletes the pod with the index
    # and creates it again, as a controller would.
    local index="$1" name argument; shift
    for argument in "$@"; do
        if [[ "${argument%%=*}" == name ]]; then name="${argument#*=}"; fi
    done
    kubectl delete pod "${name}-${index}" --wait=true --timeout=60s >/dev/null
    group "$@" "only=${index}" | kubectl create -f - >/dev/null
}
add_pod() {
    # add_pod <index> <arguments of group>...: creates one more pod of the job.
    local index="$1"; shift
    group "$@" "only=${index}" | kubectl create -f - >/dev/null
}

# --- what is observed -----------------------------------------------------------
running_pods() { kubectl get pods -l "vc015/job=$1" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l; }
wait_running() {
    # wait_running <job> <pods> [<limit>]: seconds until that many pods of the
    # job run, or "timeout" after the limit (60 seconds unless given).
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 "${3:-60}"); do
        if [[ "$(running_pods "$1")" == "$2" ]]; then echo "$(( $(date +%s) - t0 ))"; return; fi
        sleep 1
    done
    echo "timeout"
}
annotation() {
    # annotation <podgroup>: the HyperNode the scheduler recorded for the job, or "-".
    local value
    value="$(kubectl get podgroup "$1" -o jsonpath='{.metadata.annotations.volcano\.sh/job-allocated-hypernode}' 2>/dev/null || true)"
    echo "${value:--}"
}
pod_nodes() {
    # pod_nodes <job>: "<pod>=<alias of its node>" for the pods that have a node, by name.
    local pod node
    kubectl get pods -l "vc015/job=$1" --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeName}{"\n"}{end}' |
        while read -r pod node; do
            if [[ -n "${node}" ]]; then echo -n "${pod}=$(alias_of "${node}") "; fi
        done
}
placement() {
    # placement <job>: "running=<running>/<pods> domains=<zones or racks used> nodes=<aliases> annotation=<HyperNode>".
    # A domain is the first character of an alias: the zone in the topology hb, the rack in racks.
    local job="$1" total running node nodes="" domains=""
    total="$(kubectl get pods -l "vc015/job=${job}" --no-headers 2>/dev/null | wc -l)"
    running="$(running_pods "${job}")"
    for node in $(kubectl get pods -l "vc015/job=${job}" --field-selector=status.phase=Running -o jsonpath='{range .items[*]}{.spec.nodeName}{"\n"}{end}'); do
        nodes+="$(alias_of "${node}")"$'\n'
    done
    domains="$(cut -c1 <<<"${nodes}" | { grep . || true; } | sort -u | tr '\n' '+' | sed 's/+$//')"
    nodes="$({ grep . <<<"${nodes}" || true; } | sort | tr '\n' ',' | sed 's/,$//')"
    echo "running=${running}/${total} domains=${domains:--} nodes=${nodes:--} annotation=$(annotation "${job}")"
}
reported_once() {
    # reported_once <job>: the conditions of the PodGroup and what its pods report, as JSON lines.
    kubectl get podgroup "$1" -o json | jq -c '.status.conditions[]? | {podgroup: "condition", type, status, reason, message}'
    kubectl get pods -l "vc015/job=$1" -o json | jq -c '.items | sort_by(.metadata.name)[] | {pod: .metadata.name, phase: .status.phase} + ((.status.conditions // [])[] | select(.type == "PodScheduled") | {reason, message})'
}
report() {
    # report <job> [<samples>]: what the PodGroup and the pods report, with how
    # often each line was seen in the samples (4 unless given), 3 seconds apart.
    local samples="" i
    for (( i = 0; i < ${2:-4}; i++ )); do
        samples+="$(reported_once "$1" | no_uid | aliased)"$'\n'
        sleep 3
    done
    { grep . <<<"${samples}" || true; } | sort | uniq -c | sed 's/^ *//'
}
phases() { kubectl get pods -l "vc015/job=$1" --no-headers 2>/dev/null | awk '{print $3}' | sort | uniq -c | tr '\n' ' '; }
events() {
    # events <job>: the distinct scheduling events of the PodGroup and of its pods, oldest first.
    # They are selected by UID: other scenarios use the same names.
    local uids
    uids="$({ kubectl get podgroup "$1" -o jsonpath='{.metadata.uid}{"\n"}'; kubectl get pods -l "vc015/job=$1" -o jsonpath='{range .items[*]}{.metadata.uid}{"\n"}{end}'; } | jq -R . | jq -sc .)"
    kubectl get events -o json | jq -r --argjson uids "${uids}" '.items | sort_by(.metadata.creationTimestamp)[]
        | select(.involvedObject.uid as $uid | $uids | index($uid))
        | "event " + .involvedObject.kind + "/" + .involvedObject.name + " " + .reason + ": " + .message' | no_uid | aliased | awk '!seen[$0]++'
}
sessions_since() { scheduler_logs "$1" | grep -c 'Open Session' || true; }
