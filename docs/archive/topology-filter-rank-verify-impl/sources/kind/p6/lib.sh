#!/usr/bin/env bash
# Helpers of the P6 Kind verification, sourced by run.sh and toggle.sh. The
# caller sets PHASE, here (this directory), out (the directory of its results),
# scheduler_tag (the image tag of the scheduler) and arguments (the arguments
# of the allocate action as JSON).
#
# Capacity is modelled with the extended resource vc015.volcano.sh/slot, as in
# P3 and P4. The eight workers, in the order of their names, are arranged in
# one of two topologies. Both have region-1 (tier 3) above zone-1 and zone-2
# (tier 2). The alias of a node is what the results show instead of its name:
# zone, rack and position in the rack.
#
#   even     zone-1: rack-1a, rack-1b; zone-2: rack-2a, rack-2b (tier 1); two
#            nodes per rack with 4 slots each. Aliases 1a1 1a2 1b1 1b2 2a1 2a2
#            2b1 2b2.
#   uneven   zone-1: rack-1a, rack-1b with two nodes of 8 slots each; zone-2:
#            rack-2a .. rack-2d with one node of 16 slots each. Every rack has
#            16 slots; zone-2 has twice the slots of zone-1. This is the shape
#            of the unit test TestAllocateForJobSubGroupScores. Aliases 1a1 1a2
#            1b1 1b2 2a1 2b1 2c1 2d1.

# shellcheck source=../common/env.sh
source "${here}/../common/env.sh"
slot="vc015.volcano.sh/slot"
manifests="${here}/manifests"
mkdir -p "${manifests}" "${out}"

log() { echo "=== $(date -u +%H:%M:%S) $* ===" | tee -a "${out}/run.log"; }
now() { date -u +%Y-%m-%dT%H:%M:%SZ; }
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
# scheduler_logs <mark>: the log of the scheduler since the mark.
scheduler_logs() { tail -n "+$(( $1 + 1 ))" "${scheduler_log_file}"; }
# strip_log: a line of the scheduler log without severity, date, process and source position.
strip_log() { sed -E 's/^[IWE][0-9]+ ([0-9:.]+) +[0-9]+ [a-zA-Z_]+\.go:[0-9]+\] /\1 /'; }
no_uid() { sed -E 's/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g'; }

workers=($(kubectl get nodes --no-headers -l '!node-role.kubernetes.io/control-plane' -o custom-columns=NAME:.metadata.name | sort))
if [[ "${#workers[@]}" != 8 ]]; then echo "expected 8 workers, found ${#workers[@]}" >&2; exit 1; fi
aliases=(1a1 1a2 1b1 1b2 2a1 2a2 2b1 2b2)
node_slots=(4 4 4 4 4 4 4 4)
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
# racked: replaces the names of the workers by "a node of rack-<rack>": which
# node of a rack a trial that was released used is random.
racked() {
    local script="" i
    for (( i = ${#workers[@]} - 1; i >= 0; i-- )); do script+="s/${workers[$i]}/<a node of rack-${aliases[$i]:0:2}>/g;"; done
    sed -E "${script}"
}

# --- capacity and topology ------------------------------------------------------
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
    # topology even|uneven: sets the slots of the workers and replaces the
    # HyperNodes. No pod may hold slots when the capacity shrinks, so the jobs
    # and the occupants are deleted first.
    local name="$1" file="${manifests}/topology-$1.yaml" wanted existing stale i ready want
    if [[ "${current_topology}" == "${name}" ]]; then return; fi
    delete_all_jobs
    occupants
    untaint
    case "${name}" in
    even)
        aliases=(1a1 1a2 1b1 1b2 2a1 2a2 2b1 2b2); node_slots=(4 4 4 4 4 4 4 4)
        {
            hypernode rack-1a 1 rack Node "${workers[0]}" "${workers[1]}"
            hypernode rack-1b 1 rack Node "${workers[2]}" "${workers[3]}"
            hypernode rack-2a 1 rack Node "${workers[4]}" "${workers[5]}"
            hypernode rack-2b 1 rack Node "${workers[6]}" "${workers[7]}"
            hypernode zone-1 2 zone HyperNode rack-1a rack-1b
            hypernode zone-2 2 zone HyperNode rack-2a rack-2b
            hypernode region-1 3 region HyperNode zone-1 zone-2
        } > "${file}" ;;
    uneven)
        aliases=(1a1 1a2 1b1 1b2 2a1 2b1 2c1 2d1); node_slots=(8 8 8 8 16 16 16 16)
        {
            hypernode rack-1a 1 rack Node "${workers[0]}" "${workers[1]}"
            hypernode rack-1b 1 rack Node "${workers[2]}" "${workers[3]}"
            hypernode rack-2a 1 rack Node "${workers[4]}"
            hypernode rack-2b 1 rack Node "${workers[5]}"
            hypernode rack-2c 1 rack Node "${workers[6]}"
            hypernode rack-2d 1 rack Node "${workers[7]}"
            hypernode zone-1 2 zone HyperNode rack-1a rack-1b
            hypernode zone-2 2 zone HyperNode rack-2a rack-2b rack-2c rack-2d
            hypernode region-1 3 region HyperNode zone-1 zone-2
        } > "${file}" ;;
    *) echo "unknown topology ${name}" >&2; return 1 ;;
    esac
    for i in "${!workers[@]}"; do
        kubectl patch node "${workers[$i]}" --subresource=status --type=json \
            -p "[{\"op\":\"add\",\"path\":\"/status/capacity/${slot//\//~1}\",\"value\":\"${node_slots[$i]}\"}]" >/dev/null
    done
    want="$(printf '%s ' "${node_slots[@]}")"
    for _ in $(seq 1 60); do
        ready="$(kubectl get node "${workers[@]}" -o jsonpath="{range .items[*]}{.status.allocatable.vc015\.volcano\.sh/slot}{' '}{end}")"
        [[ "${ready}" == "${want}" ]] && break
        sleep 1
    done
    if [[ "${ready}" != "${want}" ]]; then echo "the workers do not report the slots ${want}: ${ready}" >&2; return 1; fi
    # The HyperNodes that stay are updated before the others are deleted: a
    # scheduler that sees a HyperNode deleted while its parent still lists it
    # keeps an entry without nodes for it and tries every job in it (observed
    # with the unmodified scheduler as well; see the report). run.sh and
    # toggle.sh also restart the scheduler after the first topology is in place.
    kubectl apply -f "${file}" >/dev/null
    sleep 3
    wanted="$(sed -n 's/^  name: //p' "${file}" | sed 's|^|hypernode.topology.volcano.sh/|' | sort)"
    existing="$(kubectl get hypernode -o name | sort)"
    for stale in $(comm -23 <(echo "${existing}") <(echo "${wanted}")); do
        kubectl delete "${stale}" --wait=true >/dev/null
    done
    current_topology="${name}"
    # The scheduler follows HyperNodes and node capacity without a restart; give it a few sessions.
    sleep 6
}
show_topology() {
    kubectl get hypernode -o json | jq -r '.items | sort_by(-.spec.tier, .metadata.name)[] | "    tier " + (.spec.tier | tostring) + " " + .metadata.name + ": " + ([.spec.members[].selector.exactMatch.name] | join(" "))' | aliased
    local i
    for i in "${!workers[@]}"; do
        echo "    <${aliases[$i]}> = ${workers[$i]}, $(kubectl get node "${workers[$i]}" -o jsonpath="{.status.allocatable.vc015\.volcano\.sh/slot}") slots"
    done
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
        # The scheduler must have seen them before a job is created.
        sleep 3
    fi
    echo "occupants: ${*:-none}"
}
terminating() {
    # terminating <alias>:<slots>...: pods that hold the slots and ignore the
    # termination signal. They are deleted at once, so they keep running, and
    # holding their slots, for as long as they are terminating (an hour at
    # most).
    local spec
    for spec in "$@"; do
        kubectl apply -f - >/dev/null <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: occupant-terminating-${spec%%:*}
  namespace: default
  labels: {vc015/terminating: "true"}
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
    echo "terminating: $*"
}
remove_terminating() {
    # remove_terminating [<alias>...]: removes the terminating pods at once:
    # those on the named nodes first, in that order, then all others.
    local alias
    for alias in "$@"; do
        kubectl delete pod "occupant-terminating-${alias}" --force --grace-period=0 >/dev/null 2>&1 || true
    done
    kubectl delete pod -l vc015/terminating=true --force --grace-period=0 >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/terminating=true --timeout=60s >/dev/null 2>&1 || true
}
taint() {
    # taint <alias>...: the pods of the jobs do not tolerate the taint.
    local alias
    for alias in "$@"; do
        kubectl taint node "$(node_of "${alias}")" vc015/blocked=true:NoSchedule --overwrite >/dev/null
    done
    sleep 2
    echo "tainted: $*"
}
untaint() {
    local node
    for node in "${workers[@]}"; do
        kubectl taint node "${node}" vc015/blocked- >/dev/null 2>&1 || true
    done
}

# --- the scheduler --------------------------------------------------------------
render_conf() { sed "s|__ALLOCATE_ARGUMENTS__|$1|" "${here}/scheduler-conf.tmpl.yaml"; }
scheduler_identity() {
    kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
        -o jsonpath='{range .items[*]}{.metadata.name} uid={.metadata.uid} restarts={.status.containerStatuses[0].restartCount} image={.spec.containers[0].image}{end}'
}
# scheduler_pods: every scheduler pod in the cluster, also one that is
# terminating, as "<name>,<name>".
scheduler_pods() {
    kubectl -n volcano-system get pods -l app=volcano-scheduler --no-headers -o custom-columns=NAME:.metadata.name | sort | paste -sd, -
}
restart_scheduler() {
    # restart_scheduler <image tag>: replaces the scheduler pod by a new one
    # with the image, and returns when that pod is the only scheduler pod left.
    #
    # The Deployment is changed once. Changing it twice in a row (the image,
    # then a restart) creates a pod that is deleted as it starts; its container
    # can miss the signal, and then it runs, and schedules, until the end of its
    # grace period of 30 s, next to the new scheduler. The jobs it places leave
    # no record in the log that is followed (seen in a run of verify.sh: see
    # results-p6-superseded-c9478ca04-partial-20261129T2338Z/README.txt).
    local before pods=""
    before="$(scheduler_pods)"
    kubectl -n volcano-system patch deploy/volcano-scheduler --type=strategic -p "{\"spec\":{\"template\":{\"metadata\":{\"annotations\":{\"vc015/restarted-at\":\"$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)\"}},\"spec\":{\"containers\":[{\"name\":\"volcano-scheduler\",\"image\":\"volcanosh/vc-scheduler:$1\"}]}}}}" >/dev/null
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
scheduler() {
    # scheduler: applies the configuration with ${arguments} and the image
    # ${scheduler_tag}, restarts the scheduler, follows its log from the start
    # and records what runs in environment.txt.
    render_conf "${arguments}" | kubectl apply -f - >/dev/null 2>&1
    restart_scheduler "${scheduler_tag}"
    start_scheduler_log
    {
        echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}'), $(kubectl get nodes --no-headers | wc -l) nodes"
        echo "scheduler pods in the cluster, terminating ones included: $(scheduler_pods)"
        kubectl -n volcano-system get pod -l app=volcano-scheduler --field-selector=status.phase=Running \
            -o jsonpath='{range .items[*]}scheduler pod: {.metadata.name}{"\n"}image: {.spec.containers[0].image}{"\n"}imageID: {.status.containerStatuses[0].imageID}{"\n"}args: {.spec.containers[0].args}{"\n"}{end}'
        # The image ID reported by the node is the digest of the import, not the
        # local image ID, so the binary itself is compared as well.
        echo "sha256 of /vc-scheduler in the pod:         $(kubectl -n volcano-system exec "$(scheduler_pod)" -- sha256sum /vc-scheduler | cut -d' ' -f1)"
        echo "sha256 of /vc-scheduler in the local image: $(docker run --rm --entrypoint sha256sum "volcanosh/vc-scheduler:${scheduler_tag}" /vc-scheduler | cut -d' ' -f1)"
        echo "scheduler configuration:"
        kubectl -n volcano-system exec "$(scheduler_pod)" -- cat /volcano.scheduler/volcano-scheduler.conf | sed 's/^/    /'
    } > "${out}/environment.txt"
}

# --- jobs: pods and the PodGroup they name --------------------------------------
group() {
    # group <key>=<value>...: prints the manifest of the pods of a job and of
    # its PodGroup. The PodGroup comes last, so that the scheduler sees a job
    # only when all of its pods exist.
    #   name      name of the PodGroup; the pods are <name>-<SubGroup>-<index>
    #   groups    number of SubGroups (0: the job has no SubGroup policy)
    #   size      pods of a SubGroup, or of a job without SubGroups (2)
    #   slots     slots a pod asks for (2)
    #   need      SubGroups the job needs to run (all of them)
    #   mode,tier network topology of the job: hard|soft and highestTierAllowed
    #             (none when mode is empty)
    #   gtier     tier a SubGroup must fit (1, the rack); always hard
    #   claim     name of a PersistentVolumeClaim the first pod mounts; it is
    #             created with the storage class "standard", which binds on
    #             first use
    local name="" groups=0 size=2 slots=2 need="" mode="" tier="" gtier=1 claim=""
    local argument g i total
    for argument in "$@"; do
        case "${argument%%=*}" in
        name|groups|size|slots|need|mode|tier|gtier|claim) printf -v "${argument%%=*}" '%s' "${argument#*=}" ;;
        *) echo "group: unknown argument ${argument}" >&2; return 1 ;;
        esac
    done
    need="${need:-${groups}}"
    if [[ -n "${claim}" ]]; then
        cat <<YAML
apiVersion: v1
kind: PersistentVolumeClaim
metadata:
  name: ${claim}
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
    for (( g = 0; g < (groups > 0 ? groups : 1); g++ )); do
        for (( i = 0; i < size; i++ )); do
            cat <<YAML
apiVersion: v1
kind: Pod
metadata:
  name: ${name}-${g}-${i}
  namespace: default
  labels: {vc015/job: ${name}, role: worker, index: "${g}"}
  annotations: {scheduling.k8s.io/group-name: ${name}}
spec:
  schedulerName: volcano
  restartPolicy: Never
  terminationGracePeriodSeconds: 0
  containers:
  - name: main
    image: ${WORKLOAD_IMAGE}
    imagePullPolicy: IfNotPresent
    command: ["sleep", "36000"]
    resources:
      requests: {${slot}: "${slots}"}
      limits: {${slot}: "${slots}"}
YAML
            if [[ -n "${claim}" && "${g}${i}" == "00" ]]; then
                cat <<YAML
    volumeMounts:
    - {name: data, mountPath: /data}
  volumes:
  - name: data
    persistentVolumeClaim: {claimName: ${claim}}
YAML
            fi
            echo "---"
        done
    done
    total=$(( (groups > 0 ? need : 1) * size ))
    cat <<YAML
apiVersion: scheduling.volcano.sh/v1beta1
kind: PodGroup
metadata:
  name: ${name}
  namespace: default
  labels: {vc015/group: "true"}
spec:
  minMember: ${total}
  minResources: {${slot}: "$(( total * slots ))"}
  queue: default
YAML
    if [[ -n "${mode}" ]]; then
        echo "  networkTopology: {mode: ${mode}, highestTierAllowed: ${tier}}"
    fi
    if (( groups > 0 )); then
        cat <<YAML
  subGroupPolicy:
  - name: worker
    labelSelector: {matchLabels: {role: worker}}
    matchLabelKeys: ["index"]
    subGroupSize: ${size}
    minSubGroups: ${need}
    networkTopology: {mode: hard, highestTierAllowed: ${gtier}}
YAML
    fi
}
submit() {
    # submit <arguments of group>...: writes manifests/<name>.yaml and applies it.
    local argument name=""
    for argument in "$@"; do
        if [[ "${argument%%=*}" == name ]]; then name="${argument#*=}"; fi
    done
    group "$@" > "${manifests}/${name}.yaml"
    kubectl apply -f "${manifests}/${name}.yaml" >/dev/null
}
delete_job() {
    # delete_job <name>...: deletes the pods, the PodGroup and the claims of
    # the jobs and waits for the pods to be gone.
    local name
    for name in "$@"; do
        kubectl delete pod -l "vc015/job=${name}" --wait=false >/dev/null 2>&1 || true
        kubectl delete podgroup "${name}" --ignore-not-found --wait=false >/dev/null 2>&1 || true
    done
    for name in "$@"; do
        kubectl wait --for=delete pod -l "vc015/job=${name}" --timeout=90s >/dev/null 2>&1 || true
        kubectl delete pvc -l "vc015/job=${name}" --wait=true --timeout=90s >/dev/null 2>&1 || true
    done
    # The scheduler must have seen the pods go before the next job is created,
    # and the log of the next job is read from the next full second on.
    sleep 3
}
job_events() {
    # job_events <job> [<object name>...]: the events of the PodGroup, the pods
    # and the claims of this instance of the job (selected by UID, so that an
    # earlier job of the same name does not count), or of the named objects
    # among them, as JSON lines {kind, name, reason, message, count}.
    local job="$1" uids; shift
    uids="$({ kubectl get pods,pvc -l "vc015/job=${job}" -o json; kubectl get podgroup "${job}" -o json; } 2>/dev/null |
        jq -c --args '[.items[]?, (select(.kind == "PodGroup")) | select(($ARGS.positional | length) == 0 or (.metadata.name as $name | $ARGS.positional | index($name))) | .metadata.uid]' "$@" | jq -sc 'add')"
    kubectl get events -o json | jq -c --argjson uids "${uids}" '.items[] | select(.involvedObject.uid as $uid | $uids | index($uid)) | {kind: .involvedObject.kind, name: .involvedObject.name, reason, message, count: (.count // 1)}'
}
delete_all_jobs() {
    remove_terminating
    kubectl delete pod -l vc015/job --wait=false >/dev/null 2>&1 || true
    kubectl delete podgroup -l vc015/group=true --wait=false >/dev/null 2>&1 || true
    kubectl wait --for=delete pod -l vc015/job --timeout=90s >/dev/null 2>&1 || true
    kubectl delete pvc -l vc015/job --wait=true --timeout=90s >/dev/null 2>&1 || true
}

# --- what is observed -----------------------------------------------------------
running_pods() { kubectl get pods -l "vc015/job=$1" --field-selector=status.phase=Running --no-headers 2>/dev/null | wc -l; }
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
    # placement <job>: "running=<running>/<pods> zones=<zones used> racks=<racks
    # used> split=<SubGroups spread over more than one rack> annotation=<HyperNode>
    # phase=<phase of the PodGroup>". Zones and racks are those of the pods
    # that have a node.
    local job="$1" total running pod group node alias zones="" racks="" pairs=""
    total="$(kubectl get pods -l "vc015/job=${job}" --no-headers 2>/dev/null | wc -l)"
    running="$(running_pods "${job}")"
    while read -r pod group node; do
        [[ -z "${node}" ]] && continue
        alias="$(alias_of "${node}")"
        zones+="zone-${alias:0:1}"$'\n'
        racks+="rack-${alias:0:2}"$'\n'
        pairs+="${group} rack-${alias:0:2}"$'\n'
    done < <(kubectl get pods -l "vc015/job=${job}" -o jsonpath='{range .items[*]}{.metadata.name} {.metadata.labels.index} {.spec.nodeName}{"\n"}{end}')
    echo "running=${running}/${total} zones=$(sort -u <<<"${zones}" | sed '/^$/d' | paste -sd, -) racks=$(sort -u <<<"${racks}" | sed '/^$/d' | paste -sd, -)" \
        "split=$(sort -u <<<"${pairs}" | sed '/^$/d' | awk '{print $1}' | uniq -d | wc -l) annotation=$(annotation "${job}") phase=$(kubectl get podgroup "${job}" -o jsonpath='{.status.phase}' 2>/dev/null)"
}
search_log() {
    # search_log <mark> <job>: what the scheduler logged about the search for
    # the job since the mark, one line per event, prefixed with the number of the
    # session among the sessions that searched for the job:
    #   s<n> rank job: <HyperNode>=<score>, ...     the candidates of the job were ranked
    #   s<n> try job in <HyperNode>                 the job is tried in a candidate
    #   s<n> job -> <HyperNode>                     the job is placed in the candidate
    #   s<n> rank <SubGroup> in <HyperNode>: ...    the candidates of a SubGroup were ranked
    #   s<n> try <SubGroup> in <HyperNode>
    #   s<n> <SubGroup> -> <HyperNode>
    local since="$1" job="$2"
    scheduler_logs "${since}" | awk -v job="default/${job}" '
        function field(name,    pattern, value) {
            pattern = name "=\"[^\"]*\""
            if (match($0, pattern)) { value = substr($0, RSTART + length(name) + 2, RLENGTH - length(name) - 3); return value }
            return ""
        }
        function short(subjob) { return substr(subjob, length(job) + 2) }
        /Open Session/ { session++; counted = 0; next }
        {
            j = field("job"); s = field("subJob")
            if (j != job && index(s, job "/") != 1) next
            line = ""
            if ($0 ~ /"Ranked hyperNodes for job"/) line = "rank job: " field("ranked")
            else if ($0 ~ /"Try to allocate resource for job in hyperNode"/) line = "try job in " field("hyperNode")
            else if ($0 ~ /"Allocate job to hyperNode success"/) line = "job -> " field("hyperNode")
            else if ($0 ~ /"Ranked hyperNodes for subJob"/) line = "rank " short(s) " in " field("within") ": " field("ranked")
            else if ($0 ~ /"Try to allocate resource for tasks in subJob"/) line = "try " short(s) " in " field("hyperNode")
            else if ($0 ~ /"Allocate subJob to hyperNode success"/) line = short(s) " -> " field("hyperNode")
            if (line == "") next
            if (!counted) { searched++; counted = 1 }
            print "s" searched " " line
        }'
}
job_level() { grep -E '^s[0-9]+ (rank job|try job|job ->)' || true; }
first_session() { grep -E '^s1 ' | sed 's/^s1 //' || true; }
# first_visit: the lines of a session up to the first placement of the job.
first_visit() { awk '{ print } /^job -> / { exit }'; }
reported() {
    # reported <job>: the conditions of the PodGroup and what the pods report.
    {
        kubectl get podgroup "$1" -o json | jq -c '.status.conditions[]? | {podgroup: "condition", type, status, reason, message}'
        kubectl get pods -l "vc015/job=$1" -o json | jq -c '.items | sort_by(.metadata.name)[] | {pod: .metadata.name, phase: .status.phase} + ((.status.conditions // [])[] | select(.type == "PodScheduled") | {reason, message})'
    } | no_uid
}
