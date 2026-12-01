#!/usr/bin/env bash
# Usage: PHASE=p7 run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>' '<group-topology-affinity arguments as JSON or {}>'
#
# Runs the scenarios of P7b (the usable region of required PodGroup
# anti-affinity) and of P8 (the node filter of the queue in the node view)
# against the cluster vc-015-<phase> with the given scheduler image and
# arguments, and stores what it observes under results-<phase>/<label>/.
# SCENARIOS selects scenarios; without it all of them run.
#
# lib.sh describes the capacity (8 slots per worker, 6 per pod of a job, so a
# node holds one pod), the two topologies and the aliases of the nodes. The
# K numbers are the Kind cases of the design (task 004, final-design §11.2); HB
# numbers are the variants of the reported defect in the unit tests.
#
# Scenarios of P7b, in the topology hb (four zones of two racks of one node,
# under one region). The PodGroup "anchor" (label app=inference) runs one pod in
# zone a. The jobs under test carry the same label and a required anti-affinity
# term to it at the zone tier, unless said otherwise.
#
#   hb         zone d is filled by pods that belong to no job, so the cluster is
#              the one of the report: zones a (occupied by the anchor), b, c. A
#              job of 4 pods needs the four nodes of zones b and c.
#                k1    every pod a SubGroup that must fit a rack    K1 (HB1)
#                k2a   no SubGroup policy                           K2(a) (HB2)
#                k2b   as k1, the job must fit the region           K2(b) (HB3)
#                hb4   as k2a, the job must fit the region          (HB4)
#                hb5   SubGroups of two pods that must fit a zone   (HB5)
#                hb6   as k1, the job prefers one zone (soft)       (HB6)
#                k2c   as k1, without region-1                      K2(c) (HB1n)
#                k2d   as k2a, without region-1                     K2(d) (HB2n)
#                no-tier   2 pods, the term names tier 3, without region-1:
#                      no node has a HyperNode of that tier above it
#                no-term-no-region   as k2c without the term: placed by
#                      every configuration; shows what is recorded for a
#                      job whose pods have no common HyperNode
#              and two jobs that no configuration can place:
#                k3    as k1, the job must fit one zone             K3
#                five  5 pods, 4 nodes outside zone a have room
#              and a job of 2 pods whose PodGroup asks for more resources
#              than a zone has (minResources), so that it is placed in the
#              region although its pods may share a zone:
#                record   where the placement is recorded
#   controls   jobs that are placed without the usable region:
#                fit-one, fit-one-zone   2 pods with the term; zone b is the fuller free zone
#                preferred, preferred-span   a preferred term only
#                no-term, no-term-span   no term
#   empty      every zone is occupied by a PodGroup the job must avoid       (scenario 4)
#   churn      updates of the PodGroup and the pods of a job that stays
#              pending, and the duration of a session, over 20 sessions      K5/K9/K13
#   mutual     two jobs with the term to each other, in both orders and
#              created together; zone d is free                              K6
#   recover    a job placed across zones b and c loses a pod, gets more
#              pods, and the scheduler restarts                              K10
#   nominated  the pods of k2a are created behind a scheduling gate and
#              nominated to a free node of zone a, or to the nodes of
#              zones b and c, before the gate is removed. The lines of the
#              scheduler log about a nominated node that is not used are
#              counted.                                                      K18, K19
#   irregular  k1 while a node is a member of two racks, so the HyperNodes
#              are not a tree; then the extra rack is removed, and added
#              again. The lines of the scheduler log that say the usable
#              region is not applied are counted over the sessions.
#   cache      with the unschedulable job cache (alpha feature gate): a job
#              stays pending because of the term; the PodGroup it avoids is
#              then deleted, and the seconds until the job runs are recorded
#                fit-one  2 pods; zones a, b, c are occupied, zone b is freed
#                span     5 pods; zone a is occupied and is freed
#   grow       jobs that change after they were placed
#                g1  a job of 2 pods with the term is placed in zone b, the
#                    fuller free zone; then it gets 2 more pods (zone c is free)
#                g2  the job of k2d (without region-1) is placed across zones
#                    b and c; a pod is deleted and created again, the
#                    scheduler restarts, another pod is created again, zone d
#                    is freed and a fifth pod is added
#
# Scenario of P8, in the topology racks (two zones of two racks of two nodes)
# and with the nodegroup plugin in place of group-topology-affinity:
#
#   queue      the queue "team" is limited to the nodes of the node group
#              team; a job of 2 pods must share a rack                       K31
#                q-excluded  the best-scored rack has no node of the group
#                q-pending   the job fits no rack the queue can use
#                q-partial   a rack that is fuller as a whole and emptier
#                            where the queue can use it
#                q-none      no node carries a group, the queue is "default"
#   queue-cache  with the unschedulable job cache: the job of 2 pods fits no
#              rack. In rack 1 the node of the group is full and the other
#              node is free, so the rack has the resources as a whole and
#              none where the queue can use them; rack 2 has room for one
#              pod. After the job has been pending for 20 seconds the pod
#              that fills the node of the group in rack 1 is deleted, and
#              the seconds until the job runs are recorded. A job stays in
#              the cache for at most a minute without a matching event.
#
# Scenario of both, in the topology hb and with both plugins:
#
#   stack      the job has the term to the anchor in zone a and is in the
#              queue team; zone d is full
#                s-fit   3 pods; the nodes of the group are b1, b2 and c1
#                s-none  1 pod; the only node of the group is a2, in the
#                        zone the job must avoid
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p7}"
label="$1"; scheduler_tag="$2"; arguments="$3"; plugin_arguments="$4"
out="${here}/results-${PHASE}/${label}"
all_scenarios="hb controls empty churn mutual recover nominated irregular cache grow queue queue-cache stack"
scenarios="${SCENARIOS:-${all_scenarios}}"
want() { [[ " ${scenarios} " == *" $1 "* ]]; }
if [[ -z "${SCENARIOS:-}" ]]; then rm -rf "${out}"; fi
mkdir -p "${out}"
# shellcheck source=lib.sh
source "${here}/lib.sh"
# How long a job may take to run before it is recorded as not placed. A job
# that can be placed runs within three seconds.
pending_after=12

# --- helpers of the scenarios ---------------------------------------------------
fresh_second() { sleep 1.1; now; }
job_log() {
    # job_log <since> <job>: what the scheduler logged about the HyperNodes of the job, each text once.
    scheduler_logs "$1" | { grep -F "\"default/$2\"" || true; } |
        { grep -E 'Leave out hyperNodes in which the job can use no node|HyperNode screening for job|No hyperNode gradient for job|Ranked hyperNodes for job|Allocate job to hyperNode success' || true; } |
        strip_log | awk '{ line = $0; sub(/^[0-9:.]+ /, "", line); if (!seen[line]++) print }' | cut -c1-900 | sed -n '1,10p'
}
tried() {
    # tried <since> <job>: the HyperNodes in which the scheduler tried to place pods of the job.
    scheduler_logs "$1" | { grep 'Try to allocate resource for tasks in subJob' || true; } | { grep -F "job=\"default/$2\"" || true; } |
        { grep -o 'hyperNode="[^"]*"' || true; } | cut -d'"' -f2 | sort -u | tr '\n' ',' | sed 's/,$//'
}
ensure_anchor() {
    if [[ "$(running_pods anchor)" != 1 ]]; then
        submit anchor name=anchor tasks=1 slots=1 app=inference node=a1
        wait_running anchor 1 >/dev/null
    fi
}
pending_evidence() {
    # pending_evidence <file prefix> <job> <since>: what a job that is not placed reports.
    { report "$2" 3; events "$2"; } > "${out}/$1-reported.txt"
    job_log "$3" "$2" > "${out}/$1-scheduler.log"
    echo "tried: $(tried "$3" "$2")" >> "${out}/$1-scheduler.log"
}
place() {
    # place <result file> <id> <runs> <arguments of group>...: creates the job
    # "job" that many times and records where its pods run.
    local file="$1" id="$2" runs="$3" run since seconds tasks=1 argument; shift 3
    for argument in "$@"; do
        if [[ "${argument%%=*}" == tasks ]]; then tasks="${argument#*=}"; fi
    done
    for (( run = 1; run <= runs; run++ )); do
        since="$(fresh_second)"
        submit "${file}-${id}" name=job "$@"
        seconds="$(wait_running job "${tasks}" "${pending_after}")"
        sleep 2
        echo "${id} run=${run} $(placement job) seconds=${seconds} pods: $(pod_nodes job)" | tee -a "${out}/${file}.txt"
        if [[ "${run}" == 1 ]]; then
            if [[ "${seconds}" == timeout ]]; then
                pending_evidence "${file}-${id}" job "${since}"
            else
                job_log "${since}" job > "${out}/${file}-${id}-scheduler.log"
            fi
        fi
        delete_groups job
    done
}
watch_updates() {
    # watch_updates <file> <kubectl get arguments>...: writes a line to the file
    # for the first state of every object and for every later update of it.
    local file="$1"; shift
    kubectl get "$@" --watch -o jsonpath='{.metadata.name} {.metadata.resourceVersion}{"\n"}' > "${file}" 2>/dev/null &
    echo $!
}
event_count() {
    # event_count <job>: how many times events of the PodGroup and its pods were recorded.
    local uids
    uids="$({ kubectl get podgroup "$1" -o jsonpath='{.metadata.uid}{"\n"}'; kubectl get pods -l "vc015/job=$1" -o jsonpath='{range .items[*]}{.metadata.uid}{"\n"}{end}'; } | jq -R . | jq -sc .)"
    kubectl get events -o json | jq --argjson uids "${uids}" '[.items[] | select(.involvedObject.uid as $uid | $uids | index($uid)) | (.count // .series.count // 1)] | add // 0'
}
churn() {
    # churn <id> <job>: updates of the PodGroup and of the pods of a job that
    # stays pending over 20 sessions, and how long a session takes.
    local id="$1" job="$2" sessions=20 since podgroup_watch pods_watch pods updates pod_updates durations seen events_before events_after
    sleep 6
    pods="$(kubectl get pods -l "vc015/job=${job}" --no-headers | wc -l)"
    events_before="$(event_count "${job}")"
    since="$(fresh_second)"
    podgroup_watch="$(watch_updates "${out}/churn-${id}-podgroup.watch" podgroup "${job}")"
    pods_watch="$(watch_updates "${out}/churn-${id}-pods.watch" pods -l "vc015/job=${job}")"
    for _ in $(seq 1 120); do
        seen="$(scheduler_logs "${since}" | grep -c 'End scheduling' || true)"
        if (( seen >= sessions )); then break; fi
        sleep 1
    done
    kill "${podgroup_watch}" "${pods_watch}" 2>/dev/null || true
    sleep 1
    events_after="$(event_count "${job}")"
    updates=$(( $(wc -l < "${out}/churn-${id}-podgroup.watch") - 1 ))
    pod_updates=$(( $(wc -l < "${out}/churn-${id}-pods.watch") - pods ))
    # The duration of a session: from "Start scheduling" to "End scheduling".
    durations="$(scheduler_logs "${since}" | { grep -E 'Start scheduling|End scheduling' || true; } | awk '
        { split($2, t, ":"); at = t[1] * 3600 + t[2] * 60 + t[3] }
        /Start scheduling/ { start = at; open = 1 }
        /End scheduling/ && open { d = (at - start) * 1000; sum += d; n++; if (d > max) max = d; open = 0 }
        END { if (n) printf "mean-session-ms=%.2f max-session-ms=%.2f", sum / n, max }')"
    echo "${id} sessions=${seen} podgroup-updates=${updates} pod-updates=${pod_updates} event-count-before=${events_before} event-count-after=${events_after} ${durations} phases: $(phases "${job}")" |
        tee -a "${out}/churn.txt"
    rm -f "${out}/churn-${id}-podgroup.watch" "${out}/churn-${id}-pods.watch"
}

# --- preparation ----------------------------------------------------------------
log "prepare: ${workers[*]}"
# Whatever an interrupted run left behind would take slots of this one.
kubectl delete pod -l vc015/job --wait=false >/dev/null 2>&1 || true
kubectl delete podgroup -l vc015/group=true --wait=false >/dev/null 2>&1 || true
kubectl delete pod -l vc015/occupant=true --wait=false >/dev/null 2>&1 || true
kubectl wait --for=delete pod -l vc015/job --timeout=120s >/dev/null 2>&1 || true
kubectl wait --for=delete pod -l vc015/occupant=true --timeout=120s >/dev/null 2>&1 || true
capacity
if [[ -z "${SCENARIOS:-}" || ! -f "${out}/environment.txt" ]]; then
    {
        echo "cluster: ${CLUSTER_NAME}, kubernetes $(kubectl version -o json | jq -r .serverVersion.gitVersion), architecture $(kubectl get node "${workers[0]}" -o jsonpath='{.status.nodeInfo.architecture}'), $(kubectl get nodes --no-headers | wc -l) nodes of which ${#workers[@]} workers"
        echo "scheduler image ${scheduler_tag}, allocate arguments ${arguments}, group-topology-affinity arguments ${plugin_arguments}"
        echo "workers, their slots, and their aliases in the topologies hb and racks:"
        racks_aliases=(1a 1b 2a 2b 3a 3b 4a 4b)
        for i in "${!workers[@]}"; do
            echo "    ${workers[$i]} slots=$(kubectl get node "${workers[$i]}" -o jsonpath="{.status.allocatable.vc015\.volcano\.sh/slot}") hb=${aliases[$i]} racks=${racks_aliases[$i]}"
        done
    } > "${out}/environment.txt"
fi
log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}, group-topology-affinity arguments ${plugin_arguments}"

p7_setup() {
    topology hb
    scheduler scheduler-conf.tmpl.yaml "${plugin_arguments}"
    ensure_anchor
}
required=(tasks=4 app=inference term=required)

# --- hb: the reported defect and its variants -----------------------------------
if want hb; then
log "hb"
p7_setup
occupants d1:3 d2:3 | tee "${out}/hb-occupants.txt"
show_topology > "${out}/hb-topology.txt"
: > "${out}/hb.txt"
place hb k1 2 "${required[@]}" subgroups=rack
place hb k2a 2 "${required[@]}"
place hb k2b 2 "${required[@]}" mode=hard tier=3 subgroups=rack
place hb hb4 2 "${required[@]}" mode=hard tier=3
place hb hb5 2 "${required[@]}" subgroups=zone
place hb hb6 2 "${required[@]}" mode=soft tier=2 subgroups=rack
place hb k3 2 "${required[@]}" mode=hard tier=2 subgroups=rack
place hb five 2 "${required[@]}" tasks=5
place hb record 3 tasks=2 app=inference term=required minslots=20
log "hb: without region-1"
topology hb-no-region
show_topology > "${out}/hb-topology-no-region.txt"
place hb k2c 2 "${required[@]}" subgroups=rack
place hb k2d 2 "${required[@]}"
# A term at the tier of the region, which no node has above it now.
place hb no-tier 1 tasks=2 app=inference term=required termtier=3
# What is recorded for a job without the term whose pods are in two zones.
place hb no-term-no-region 2 tasks=4 subgroups=rack
topology hb
fi

# --- controls: jobs that are placed without the usable region --------------------
if want controls; then
log "controls"
p7_setup
: > "${out}/controls.txt"
occupants d1:3 d2:3 b1:2 | tee "${out}/controls-occupants.txt"
place controls fit-one 3 tasks=2 app=inference term=required subgroups=rack
place controls fit-one-zone 3 tasks=2 app=inference term=required mode=hard tier=2
occupants d1:3 d2:3 | tee -a "${out}/controls-occupants.txt"
place controls preferred 3 tasks=2 app=inference term=preferred mode=hard tier=2
place controls preferred-span 3 tasks=4 app=inference term=preferred
place controls no-term 3 tasks=2 mode=hard tier=2
place controls no-term-span 3 tasks=4 subgroups=rack
fi

# --- empty: no zone is left ------------------------------------------------------
if want empty; then
log "empty"
p7_setup
occupants | tee "${out}/empty-occupants.txt"
for zone in b c d; do
    submit "anchor-${zone}" "name=anchor-${zone}" tasks=1 slots=1 app=inference "node=${zone}1"
done
for zone in b c d; do wait_running "anchor-${zone}" 1 >/dev/null; done
: > "${out}/empty.txt"
place empty plain 1 "${required[@]}"
place empty subgroups 1 "${required[@]}" subgroups=rack
submit empty-plain name=job "${required[@]}"
churn empty job
delete_groups job anchor-b anchor-c anchor-d
fi

# --- churn: a job that stays pending, over 20 sessions ---------------------------
if want churn; then
log "churn"
p7_setup
occupants d1:3 d2:3 | tee "${out}/churn-occupants.txt"
submit hb-k3 name=job "${required[@]}" mode=hard tier=2 subgroups=rack
churn k3 job
delete_groups job
submit hb-five name=job "${required[@]}" tasks=5
churn five job
delete_groups job
fi

# --- mutual: two jobs that must avoid each other ---------------------------------
mutual() {
    # mutual <id> <order> <arguments of group>...: creates the jobs mx and my,
    # mx first, my first or both together, and records where they run.
    local id="$1" order="$2" first second shared; shift 2
    case "${order}" in
    x-first) first=mx; second=my ;;
    y-first) first=my; second=mx ;;
    esac
    group name=mx "$@" > "${manifests}/mutual-${id}-mx.yaml"
    group name=my "$@" > "${manifests}/mutual-${id}-my.yaml"
    if [[ "${order}" == together ]]; then
        kubectl apply -f "${manifests}/mutual-${id}-mx.yaml" -f "${manifests}/mutual-${id}-my.yaml" >/dev/null
        sleep "${pending_after}"
    else
        kubectl apply -f "${manifests}/mutual-${id}-${first}.yaml" >/dev/null
        wait_running "${first}" "${tasks}" "${pending_after}" >/dev/null
        kubectl apply -f "${manifests}/mutual-${id}-${second}.yaml" >/dev/null
        wait_running "${second}" "${tasks}" "${pending_after}" >/dev/null
    fi
    sleep 2
    shared="$(comm -12 <(pod_nodes mx | tr ' ' '\n' | sed -n 's/.*=\(.\).*/\1/p' | sort -u) <(pod_nodes my | tr ' ' '\n' | sed -n 's/.*=\(.\).*/\1/p' | sort -u) | tr '\n' '+' | sed 's/+$//')"
    echo "${id} order=${order} mx: $(placement mx) | my: $(placement my) | zones-shared=${shared:-none}" | tee -a "${out}/mutual.txt"
    if [[ "$(running_pods mx)" != "${tasks}" || "$(running_pods my)" != "${tasks}" ]]; then
        { echo "# ${id} order=${order}"; reported_once mx | no_uid | aliased; reported_once my | no_uid | aliased; } >> "${out}/mutual-reported.txt"
    fi
    delete_groups mx my
}
if want mutual; then
log "mutual"
p7_setup
occupants | tee "${out}/mutual-occupants.txt"
: > "${out}/mutual.txt"; : > "${out}/mutual-reported.txt"
tasks=2
for order in x-first y-first together; do mutual small "${order}" tasks=2 app=mutual term=required; done
tasks=4
for order in x-first x-first y-first together; do mutual span "${order}" tasks=4 app=mutual term=required subgroups=zone; done
for order in x-first y-first together; do mutual plain "${order}" tasks=4 app=mutual term=required; done
fi

# --- recover: a job across zones loses a pod, grows, and the scheduler restarts ---
if want recover; then
log "recover"
p7_setup
occupants d1:3 d2:3 | tee "${out}/recover-occupants.txt"
rec=(name=rec "${required[@]}")
step() { echo "$*" | tee -a "${out}/recover.txt"; }
: > "${out}/recover.txt"
submit recover "${rec[@]}"
seconds="$(wait_running rec 4 "${pending_after}")"
sleep 2
step "placed: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
if [[ "${seconds}" == timeout ]]; then
    step "the job is not placed in this configuration, so the steps below, which need a job that runs across zones, were not run"
    report rec 2 > "${out}/recover-reported.txt"
else
    uids() { kubectl get pods -l vc015/job=rec --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name}={.metadata.uid} {end}'; }
    recreate_pod 1 "${rec[@]}"
    seconds="$(wait_running rec 4 "${pending_after}")"; sleep 2
    step "pod rec-1 deleted and created again: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
    # Zones b and c are full and zone d is filled by the occupants: only the
    # nodes of zone a have room for one more pod.
    add_pod 4 "${rec[@]}" tasks=5
    seconds="$(wait_running rec 5 "${pending_after}")"; sleep 2
    step "pod rec-4 added while only zone a has room: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
    reported_once rec | no_uid | aliased | grep -e '"podgroup"' -e '"rec-4"' > "${out}/recover-added-reported.txt" || true
    occupants | tee -a "${out}/recover-occupants.txt"
    seconds="$(wait_running rec 5 "${pending_after}")"; sleep 2
    step "zone d freed: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
    before="$(uids)"
    step "scheduler before the restart: $(scheduler_identity)"
    restart_scheduler
    step "scheduler after the restart:  $(scheduler_identity)"
    sleep 5
    step "after the restart: $(placement rec) pods: $(pod_nodes rec); pods replaced: $([[ "$(uids)" == "${before}" ]] && echo none || echo some)"
    recreate_pod 2 "${rec[@]}"
    seconds="$(wait_running rec 5 "${pending_after}")"; sleep 2
    step "pod rec-2 deleted and created again after the restart: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
    add_pod 5 "${rec[@]}" tasks=6
    seconds="$(wait_running rec 6 "${pending_after}")"; sleep 2
    step "pod rec-5 added after the restart: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
    # Now only zone a has room again.
    add_pod 6 "${rec[@]}" tasks=7
    seconds="$(wait_running rec 7 "${pending_after}")"; sleep 2
    step "pod rec-6 added while only zone a has room: $(placement rec) seconds=${seconds} pods: $(pod_nodes rec)"
fi
delete_groups rec
fi

# --- nominated: pods nominated to nodes before the scheduler sees them -----------
nominate() {
    # nominate <id> <run> <alias>...: creates the job of k2a behind a scheduling
    # gate, nominates pod <i> to the node of the i-th alias and removes the gate.
    local id="$1" run="$2" since seconds i nominated honoured=0 pod node unused reasons; shift 2
    local targets=("$@")
    submit "nominated-${id}" name=nom "${required[@]}" gate=1
    sleep 2
    for i in 0 1 2 3; do
        kubectl patch pod "nom-${i}" --subresource=status --type=merge -p "{\"status\":{\"nominatedNodeName\":\"$(node_of "${targets[$i]}")\"}}" >/dev/null
    done
    sleep 2
    nominated="$(kubectl get pods -l vc015/job=nom --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name}={.status.nominatedNodeName} {end}' | aliased)"
    since="$(fresh_second)"
    kubectl patch pod nom-0 nom-1 nom-2 nom-3 --type=json -p '[{"op":"remove","path":"/spec/schedulingGates"}]' >/dev/null
    seconds="$(wait_running nom 4 "${pending_after}")"; sleep 2
    while read -r pod node; do
        i="${pod##*-}"
        if [[ "${node}" == "$(node_of "${targets[$i]}")" ]]; then honoured=$(( honoured + 1 )); fi
    done < <(kubectl get pods -l vc015/job=nom -o jsonpath='{range .items[*]}{.metadata.name} {.spec.nodeName}{"\n"}{end}')
    # What the scheduler logs (at -v=3) for a nominated node it does not try
    # first because the job may not use it: lines, pods named, reasons given.
    unused="$(scheduler_logs "${since}" | { grep 'Nominated node is not among the nodes the job can use' || true; })"
    reasons="$({ grep -o 'reason="[^"]*"' <<<"${unused}" || true; } | sort -u | cut -d'"' -f2 | tr '\n' ',' | sed 's/,$//')"
    echo "${id} run=${run} nominated-before: ${nominated}| $(placement nom) seconds=${seconds} pods: $(pod_nodes nom)| pods-on-their-nominated-node=${honoured}/4 log-lines=$(grep -c . <<<"${unused}" || true) log-pods=$({ grep -o 'pod="[^"]*"' <<<"${unused}" || true; } | sort -u | grep -c . || true) log-reasons=${reasons:--} nominated-after: $(kubectl get pods -l vc015/job=nom --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name}={.status.nominatedNodeName} {end}' | aliased)" |
        tee -a "${out}/nominated.txt"
    if [[ "${run}" == 1 ]]; then
        scheduler_logs "${since}" | { grep -i 'nominat' || true; } |
            { grep -v -e 'Queues with nominated jobs' -e 'Allocating jobs without NominatedHyperNode' -e 'nominatedHyperNode=""' || true; } |
            strip_log | aliased | cut -c1-400 | sed -n '1,8p' > "${out}/nominated-${id}-scheduler.log"
        if [[ "${seconds}" == timeout ]]; then report nom 2 > "${out}/nominated-${id}-reported.txt"; fi
    fi
    delete_groups nom
}
if want nominated; then
log "nominated"
p7_setup
occupants d1:3 d2:3 | tee "${out}/nominated-occupants.txt"
: > "${out}/nominated.txt"
for run in 1 2; do nominate k18 "${run}" a2 a2 a2 a2; done
for run in 1 2 3; do nominate k19 "${run}" c2 b1 c1 b2; done
fi

# --- irregular: the HyperNodes are not a tree -------------------------------------
if want irregular; then
log "irregular"
p7_setup
occupants d1:3 d2:3 | tee "${out}/irregular-occupants.txt"
: > "${out}/irregular.txt"
topology hb-irregular
show_topology > "${out}/irregular-topology.txt"
not_applied() {
    # not_applied <since>: "log-lines=<lines of the scheduler log that say the
    # usable region is not applied> sessions=<sessions in that time>".
    echo "log-lines=$(scheduler_logs "$1" | grep -c 'the HyperNodes are not a regular tree' || true) sessions=$(scheduler_logs "$1" | grep -c 'End scheduling' || true)"
}
since="$(fresh_second)"
submit hb-k1 name=job "${required[@]}" subgroups=rack
seconds="$(wait_running job 4 "${pending_after}")"; sleep 2
echo "k1 with rack-x: $(placement job) seconds=${seconds} $(not_applied "${since}")" | tee -a "${out}/irregular.txt"
scheduler_logs "${since}" | { grep 'the HyperNodes are not a regular tree' || true; } | strip_log | cut -c1-400 | sed -n '1,3p' > "${out}/irregular-scheduler.log"
if [[ "${seconds}" == timeout ]]; then report job 2 > "${out}/irregular-reported.txt"; fi
topology hb
seconds="$(wait_running job 4 "${pending_after}")"; sleep 2
echo "k1 after rack-x is removed: $(placement job) seconds=${seconds}" | tee -a "${out}/irregular.txt"
# The HyperNodes were a tree for a while; now they are not again.
since="$(fresh_second)"
topology hb-irregular
sleep 8
echo "rack-x again: $(placement job) $(not_applied "${since}")" | tee -a "${out}/irregular.txt"
topology hb
delete_groups job
fi

# --- cache: the unschedulable job cache ---------------------------------------------
cached() {
    # cached <job>: how many times in the last 10 seconds the job was skipped because of the cache.
    scheduler_logs "$(date -u -d '-10 seconds' +%Y-%m-%dT%H:%M:%SZ)" | grep -c -e "Job <default/$1> .*suppressed by unschedulable-job cache" -e "Task <default/$1-[0-9]*> skipped: suppressed by unschedulable-job cache" || true
}
freed() {
    # freed <id> <pods> <PodGroup to delete>: deletes the PodGroup the pending
    # job avoids and records the seconds until the job runs.
    local id="$1" pods="$2" before skipped seconds
    sleep 20
    before="$(placement job)"; skipped="$(cached job)"
    delete_groups "$3"
    seconds="$(wait_running job "${pods}" 90)"; sleep 2
    echo "${id} before: ${before} skipped-by-the-cache-in-10s=${skipped} | $3 deleted: $(placement job) seconds-from-the-deletion=${seconds}" | tee -a "${out}/cache.txt"
}
if want cache; then
log "cache"
topology hb
scheduler scheduler-conf.tmpl.yaml "${plugin_arguments}" on
ensure_anchor
occupants d1:3 d2:3 | tee "${out}/cache-occupants.txt"
: > "${out}/cache.txt"
for zone in b c; do
    submit "anchor-${zone}" "name=anchor-${zone}" tasks=1 slots=1 app=inference "node=${zone}1"
done
for zone in b c; do wait_running "anchor-${zone}" 1 >/dev/null; done
submit cache-fit-one name=job tasks=2 app=inference term=required
freed fit-one 2 anchor-b
delete_groups job anchor-c
submit hb-five name=job "${required[@]}" tasks=5
freed span 5 anchor
delete_groups job
fi

# --- grow: jobs that get more pods, or lose pods, after they were placed -----------
if want grow; then
log "grow"
p7_setup
: > "${out}/grow.txt"
grown() { echo "$*" | tee -a "${out}/grow.txt"; }
# g1: zone b is the fuller free zone, so the job of 2 pods is placed there; zone c is free.
occupants d1:3 d2:3 b1:2 | tee "${out}/grow-occupants.txt"
g1=(name=grow tasks=2 app=inference term=required)
submit grow-g1 "${g1[@]}"
seconds="$(wait_running grow 2 "${pending_after}")"; sleep 2
grown "g1 placed: $(placement grow) seconds=${seconds} pods: $(pod_nodes grow)"
add_pod 2 "${g1[@]}" tasks=4
add_pod 3 "${g1[@]}" tasks=4
seconds="$(wait_running grow 4 "${pending_after}")"; sleep 2
grown "g1 two pods added: $(placement grow) seconds=${seconds} pods: $(pod_nodes grow)"
if [[ "${seconds}" == timeout ]]; then report grow 2 > "${out}/grow-g1-reported.txt"; fi
delete_groups grow
# g2: the job of k2d, whose pods have no common HyperNode once it is placed.
occupants d1:3 d2:3 | tee -a "${out}/grow-occupants.txt"
topology hb-no-region
g2=(name=grow "${required[@]}")
submit grow-g2 "${g2[@]}"
seconds="$(wait_running grow 4 "${pending_after}")"; sleep 2
grown "g2 placed: $(placement grow) seconds=${seconds} pods: $(pod_nodes grow)"
if [[ "${seconds}" == timeout ]]; then
    grown "g2 the job is not placed in this configuration, so the steps below were not run"
else
    recreate_pod 0 "${g2[@]}"
    seconds="$(wait_running grow 4 "${pending_after}")"; sleep 2
    grown "g2 pod grow-0 deleted and created again: $(placement grow) seconds=${seconds} pods: $(pod_nodes grow)"
    if [[ "${seconds}" == timeout ]]; then report grow 2 > "${out}/grow-g2-recreated-reported.txt"; fi
    restart_scheduler
    sleep 5
    grown "g2 after a restart of the scheduler: $(placement grow) pods: $(pod_nodes grow)"
    recreate_pod 1 "${g2[@]}"
    seconds="$(wait_running grow 4 "${pending_after}")"; sleep 2
    grown "g2 pod grow-1 deleted and created again after the restart: $(placement grow) seconds=${seconds} pods: $(pod_nodes grow)"
    if [[ "${seconds}" == timeout ]]; then report grow 2 > "${out}/grow-g2-restarted-reported.txt"; fi
    occupants | tee -a "${out}/grow-occupants.txt"
    add_pod 4 "${g2[@]}" tasks=5
    seconds="$(wait_running grow 5 "${pending_after}")"; sleep 2
    grown "g2 zone d freed and pod grow-4 added: $(placement grow) seconds=${seconds} pods: $(pod_nodes grow)"
    if [[ "${seconds}" == timeout ]]; then report grow 2 > "${out}/grow-g2-added-reported.txt"; fi
fi
delete_groups grow
topology hb
fi

# --- queue: the node filter of the queue (P8) ------------------------------------
node_groups() {
    # node_groups <alias>=<group>...: replaces the node groups of the workers.
    local node spec
    for node in "${workers[@]}"; do kubectl label node "${node}" volcano.sh/nodegroup-name- >/dev/null 2>&1 || true; done
    for spec in "$@"; do
        kubectl label node "$(node_of "${spec%%=*}")" "volcano.sh/nodegroup-name=${spec##*=}" --overwrite >/dev/null
    done
    echo "node groups: ${*:-none}"
}
queue_job() {
    # queue_job <id> <runs> <arguments of group>...: as place, and records the
    # HyperNodes in which the scheduler tried to place pods of the job.
    local id="$1" runs="$2" run since seconds tasks=2; shift 2
    for (( run = 1; run <= runs; run++ )); do
        since="$(fresh_second)"
        submit "queue-${id}" name=job tasks=2 mode=hard tier=1 "$@"
        seconds="$(wait_running job "${tasks}" "${pending_after}")"
        sleep 2
        echo "${id} run=${run} $(placement job) seconds=${seconds} pods: $(pod_nodes job)| tried=$(tried "${since}" job)" | tee -a "${out}/queue.txt"
        if [[ "${run}" == 1 ]]; then
            if [[ "${seconds}" == timeout ]]; then
                pending_evidence "queue-${id}" job "${since}"
            else
                job_log "${since}" job > "${out}/queue-${id}-scheduler.log"
            fi
            scheduler_logs "${since}" | { grep -F '"default/job' || true; } | { grep -E 'Try to allocate resource for tasks in subJob|Leave out hyperNode' || true; } | strip_log |
                awk '{ line = $0; sub(/^[0-9:.]+ /, "", line); if (!seen[line]++) print }' | cut -c1-400 | sed -n '1,12p' >> "${out}/queue-${id}-scheduler.log"
        fi
        delete_groups job
    done
}
if want queue; then
log "queue"
delete_groups anchor
occupants >/dev/null
topology racks
scheduler scheduler-conf-nodegroup.tmpl.yaml
show_topology > "${out}/queue-topology.txt"
kubectl apply -f "${here}/queue-team.yaml" >/dev/null
for _ in $(seq 1 30); do
    [[ "$(kubectl get queue team -o jsonpath='{.status.state}')" == Open ]] && break
    sleep 1
done
: > "${out}/queue.txt"; : > "${out}/queue-setup.txt"
# Rack 4 is the fullest and has no node of the group; rack 2 is the fullest of the others.
{ echo "# q-excluded"; node_groups 1a=team 1b=team 2a=team 2b=team 3a=team 3b=team; occupants 4a:2 2a:1; } | tee -a "${out}/queue-setup.txt"
queue_job q-excluded 3 queue=team
# One node of every rack of the group has room for one pod only; rack 4 is empty.
{ echo "# q-pending"; occupants 1b:4 2b:4 3b:4; } | tee -a "${out}/queue-setup.txt"
queue_job q-pending 1 queue=team
submit queue-q-pending name=job tasks=2 mode=hard tier=1 queue=team
churn q-pending job
delete_groups job
# Racks 1 and 2 have one node of the group each. Rack 1 is the fuller one as a
# whole (8 of 16 slots, all on the other node) and rack 2 the fuller one on
# the node of the group (3 of 8 slots).
{ echo "# q-partial"; node_groups 1a=team 1b=other 2a=team 2b=other 3a=team 3b=team 4a=team 4b=team; occupants 1b:8 2a:3; } | tee -a "${out}/queue-setup.txt"
queue_job q-partial 3 queue=team slots=1
# No node group: the filter of nodegroup keeps every node for the queue default.
{ echo "# q-none"; node_groups; occupants 4a:2 2a:1; } | tee -a "${out}/queue-setup.txt"
queue_job q-none 3 queue=default
# The queue stays: an open queue cannot be deleted, and without the node
# groups and the nodegroup plugin it limits nothing.
node_groups >/dev/null
fi

# --- queue-cache: the queue filter and the unschedulable job cache (P8) -------------
if want queue-cache; then
log "queue-cache"
delete_groups anchor
occupants >/dev/null
topology racks
scheduler scheduler-conf-nodegroup.tmpl.yaml '{}' on
kubectl apply -f "${here}/queue-team.yaml" >/dev/null
for _ in $(seq 1 30); do
    [[ "$(kubectl get queue team -o jsonpath='{.status.state}')" == Open ]] && break
    sleep 1
done
: > "${out}/queue-cache.txt"
# Rack 1: the node of the group, 1a, is full, and the other node is free. Rack
# 2: 5 and 2 slots are free, 7 together, which hold one of the two pods of 3
# slots. Racks 3 and 4 have 4 slots free each, fewer than the job asks for.
{ node_groups 1a=team 1b=other 2a=team 2b=team 3a=team 3b=team 4a=team 4b=team; occupants 1a:8 2a:3 2b:6 3a:6 3b:6 4a:6 4b:6; } | tee "${out}/queue-cache-setup.txt"
since="$(fresh_second)"
submit queue-cache-r1 name=job tasks=2 slots=3 mode=hard tier=1 queue=team
sleep 20
before="$(placement job)"; skipped="$(cached job)"; tried_before="$(tried "${since}" job)"
report job 2 > "${out}/queue-cache-r1-reported.txt"
job_log "${since}" job > "${out}/queue-cache-r1-scheduler.log"
released_at="$(date +%s)"
kubectl delete pod occupant-1a --wait=false >/dev/null
seconds="$(wait_running job 2 90)"
if [[ "${seconds}" != timeout ]]; then seconds=$(( $(date +%s) - released_at )); fi
sleep 2
echo "r1 before: ${before} skipped-by-the-cache-in-10s=${skipped} tried-before=${tried_before:--} | occupant of 1a deleted: $(placement job) seconds-from-the-deletion=${seconds} pods: $(pod_nodes job)" | tee -a "${out}/queue-cache.txt"
delete_groups job
node_groups >/dev/null
fi

# --- stack: the node filters of the queue and of the job together -----------------
if want stack; then
log "stack"
delete_groups anchor
occupants >/dev/null
node_groups >/dev/null
topology hb
scheduler scheduler-conf-stack.tmpl.yaml "${plugin_arguments}"
kubectl apply -f "${here}/queue-team.yaml" >/dev/null
for _ in $(seq 1 30); do
    [[ "$(kubectl get queue team -o jsonpath='{.status.state}')" == Open ]] && break
    sleep 1
done
# The anchor is in the queue default, which uses the nodes without a group.
ensure_anchor
: > "${out}/stack.txt"; : > "${out}/stack-setup.txt"
{ echo "# s-fit"; node_groups b1=team b2=team c1=team; occupants d1:3 d2:3; } | tee -a "${out}/stack-setup.txt"
place stack s-fit 3 tasks=3 app=inference term=required queue=team
{ echo "# s-none"; node_groups a2=team; } | tee -a "${out}/stack-setup.txt"
place stack s-none 1 tasks=1 app=inference term=required queue=team
node_groups >/dev/null
fi

kubectl delete pod -l vc015/occupant=true --wait=false >/dev/null 2>&1 || true
delete_groups anchor
log "done: ${out}"
