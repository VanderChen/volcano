#!/usr/bin/env bash
# Usage: PHASE=p9 run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>' '<group-topology-affinity arguments as JSON or {}>'
#
# Runs the scenarios of P9 (when the search finds no HyperNode for a job with
# SubGroups, the job is tried again with other orders of its SubGroups;
# allocate argument subJobOrderRetryEnable) against the cluster vc-015-p9 with
# the given scheduler image and arguments, and stores what it observes under
# results-p9/<label>/. lib.sh describes the topologies, the slots and the pools.
# K<n> are the cases of the design (final-design/README.md §11.2).
#
# Unless said otherwise the topology is "main", a job has no network topology
# of its own (its candidates are every rack, every zone, the region and the
# cluster), a SubGroup is one pod that must fit a rack, and the job needs all
# its pods. "free 1=4 2=5" stands for 4 free slots on n1, 5 on n2 and none
# elsewhere. A SubGroup that may choose takes the rack with the fewest free
# slots that holds it.
#
#   k4       K4, the example of the design §2.3. free 1=1 2=16. x (1 slot, any
#            node) is handled first and takes rack-1; y (1 slot, pool a = n1)
#            has no room. With y first: y on n1, x on n2.       off: pending; on: runs
#   k34      K34, design §4.5.4. free 1=4 2=5. SubGroup f has two pods of 2
#            slots and is placed with one; its second pod selects n2. SubGroup
#            p is one pod of 3 slots that selects n1. f's first pod takes
#            rack-1, p has no room, and f's second pod cannot join the first.
#            With p first: p on n1, f on n2.                    off: pending; on: runs
#   k37      K37. free 1=4 2=5 3=6, pods of 4 slots, so a rack holds one. w may
#            use every node, x pool ab (n1, n2), y pool a (n1); handled in that
#            order; three policies.  search [w x y]: w n1, x n2, y blocked;
#            retry 1 [y w x]: x blocked; retry 2 [x y w]: y blocked again and
#            moves before x; retry 3 [y x w]: y n1, x n2, w n3.  off: pending; on: runs
#   k38      K38: as k37, but w and y may use the zone (tier 2) and only x needs
#            a rack: in retry 2 x goes before y for its narrower limit, and y
#            then moves before x.                               off: pending; on: runs
#   k36      K36, a Volcano Job (the pods carry volcano.sh/task-index). free
#            1=8 2=8 3=8 4=8 5=4 6=4, pods of 4 slots. Task a-wide: one
#            SubGroup of 2 pods that may use the zone, handled first. Task
#            b-narrow: 4 SubGroups of 2 pods that need a rack each. a-wide
#            takes one of the four racks that hold two pods, and the last of
#            the others has none. The job fits with a-wide on n5 and n6. The
#            PodGroup of a Volcano Job has minResources (40 slots), so the
#            racks and zone-2 are no candidates.                off: pending; on: runs
#   k35      K35. As k37 with 4 slots free on n7 (zone-2) as well. The region
#            has a placement after one retry (y n1, w n7, x n2), zone-1 after
#            three (as k37). The candidates are tried again from the narrowest
#            tier on, each to its end, so the job is placed in zone-1 with w on
#            n3.                                                off: pending; on: runs in zone-1
#   k23      K23. free 1=1 7=16 8=16, the job of k4. rack-1 and zone-1 hold one
#            of the two pods; rack-7, rack-8 and zone-2 have no node for y.
#            The job fits the region only: y on n1, x on n7 or n8.
#                                                               off: pending; on: runs
#   k5       K5. free 1=2 2=16. f (2 slots, any node), p and q (2 slots each,
#            pool a = n1): p and q do not both fit n1, in any order. The job is
#            tried again in every session; 20 sessions are observed: what the
#            PodGroup and the pods report, how often they are written, and the
#            retries of every candidate in every session.       pending everywhere
#   k24      K24, elastic jobs. free 1=2 2=2. k24a: three SubGroups of one pod
#            (2 slots), of which the job needs two. k24b: two SubGroups of two
#            pods that are placed with one each (minMember 2 of 4 pods). The
#            search places what the job needs; the rest has no room.
#                                                               2 pods run, no retry at all
#   regress  jobs the search places. free 1=4 2=5 7=6 8=6. rhard, rsoft, rnone:
#            two SubGroups of 2 pods x 2 slots, the job hard at the zone, soft,
#            and without topology. rplain: 2 pods x 2 slots without SubGroups,
#            hard at the rack. rgang: the same without topology.
#                                                               same nodes everywhere, no retry at all
#   pvc      the job of k4 whose pod x mounts a claim that binds on first use
#            (local-path). The trials that are given up allocate x to n1; the
#            trial that is kept allocates it to n2.  off: pending; on: the claim binds on n2, pods run
#   redo     the job of k4 as a Volcano Job. Once it runs, its pods are deleted
#            and the controller creates them again: pod x, pod y, then both.
#                                                               on: the pods run again every time
#   k32      K32 (trend only). free 1=7 2=16 3=16. 24 SubGroups of one pod of 1
#            slot in three policies; the 8 of the third policy select pool a
#            (n1), which holds 7. minResources 24 slots: a candidate with
#            fewer free slots is not tried, so the racks are no candidates.
#            20 sessions: the retries of every candidate and the time of the
#            allocate action.                                   pending everywhere
#   k33      K33, with the unschedulable job cache. free 1=1: the job of k4 has
#            no room for x. After a while the occupant of n2 is deleted.
#                                                               off: pending before and after; on: runs within about 2 sessions
#   k33c     with the unschedulable job cache, the second case of K33: a job
#            that the prechecks of P9c leave out of the retry. free 3=2: x (1
#            slot, any node) takes n3; y and z (1 slot each, pool a = n1) have
#            no room, as n1 is full. The job asks for 3 slots and 2 are free,
#            so with P9c no candidate is tried again; without the prechecks the
#            retry is tried and ends at y. After a while the occupant of n1 is
#            deleted, and the job fits as the search handles it.
#                                                               runs within about 2 sessions of the deletion; cached before it
#                                                               where no trial of the retry was made
#   k39      K39, with the unschedulable job cache, topology "pair". free 1=4
#            2=8, pods of 4 slots: a may use both nodes, b and c pool a (n1),
#            which holds one pod. 10 sessions are observed; then the occupant
#            of n1 is deleted, and the three pods fit.          on: tried again in every session, never skipped by the cache
#   region   topology "hb", with a PodGroup "anchor" (label app=inference) that
#            runs on n1 (zone-a). free 1=16 2=16 3=14 4=14 5=16 6=16 (zone-d is
#            full). Job ur: pods of 10 slots, so a node holds one; two SubGroups
#            of the policy prefill, then two of decode, which select pool zb
#            (n3, n4 = zone-b); required PodGroup anti-affinity at the zone
#            tier to app=inference. It must run in zone-b and zone-c, which only
#            the usable region (antiaffinity.usable-region.enable) tries
#            together, and there prefill takes zone-b, the fuller one, first.
#                                                               runs only with the usable region and the retry
#
# SubGroups of the same kind (P9b: SubGroups of one policy whose pods are the
# same to the scheduler are taken to be interchangeable; of the labels of a pod
# only the keys count that a selector or a plugin reads):
#   kind1    a Volcano Job of 6 SubGroups of one pod of 10 slots, one task, so
#            the pods differ only in what the controller writes
#            (volcano.sh/task-index, volcano.sh/partition-id, the name). The
#            pods select pool r5 (n1 .. n5). free 1=10 2=11 3=12 4=13 5=14
#            6=16: five SubGroups take n1 .. n5 in that order and the sixth has
#            no rack, although rack-6 has the room: the job is one rack short.
#            minResources of the PodGroup is 60 slots, so the candidates are
#            zone-1, the region and the cluster. 14 sessions are observed.
#                                                               pending everywhere. Every SubGroup a kind of its own
#                                                               (P9a, P9c): 5 retries in every candidate, in every
#                                                               session. One kind (P9b): no trial of the retry
#   reader   only together with kind1, while its job is pending: a pod that is
#            bound to n8 and holds no slots gets a preferred pod anti-affinity
#            term whose selector reads the label volcano.sh/task-index; 9
#            sessions are observed with the pod and 9 after it is deleted.
#                                                               P9b: 6 kinds while the pod exists (as P9c), one after
#   kind1x   the control of kind1 for a configuration with other arguments: the
#            job of kind1 with the arguments of the configuration without
#            subJobOrderRetryEnable, 9 sessions. The ranked search names another
#            pod in the message of the PodGroup than the unmodified scheduler,
#            so what the job reports is compared with this control.
#                                                               pending; reports what kind1 reports with the retry
#   kind1c   the job of kind1 with the unschedulable job cache, 10 sessions.
#                                                               P9c: tried again, never cached. P9b: no trial, so
#                                                               recorded in the cache as without the argument
#   fallback the scheduler runs with one more plugin, FALLBACK_PLUGIN (usage):
#            it registers a predicate and a node score and does not declare
#            which labels and annotations of a pod it reads. Without a source
#            of metrics it passes every node and scores every node 0. Then the
#            job of kind1 (id kind1f, 9 sessions), the job of k36 (id k36f) and
#            the job of skip (id skipf).
#                                                               P9b: every SubGroup is a kind of its own: the
#                                                               numbers of P9c (kind1f 5 retries, k36f 4 retries,
#                                                               skipf runs after 3 retries)
#   skip     the known limit of P9b in the user guide, its second mechanism:
#            the SubGroups of a kind that go first double, so the orders with
#            a number of them in between are not made. free 1=6 2=7 3=8, 21
#            slots for a job of 21. Policy p: three SubGroups of one pod of 2
#            slots, handled first. Policy w: five SubGroups of one pod of 3
#            slots (pods w-0 .. w-4, SubGroups w-3 .. w-7). The search fills
#            n1 with p and has no room for the last w. With one, then two of
#            the w first the last of the others has no room; with three of
#            them first the job fits (w-2 w-3 on n1; w-4 p-0 p-1 on n2; p-2
#            w-0 w-1 on n3). Nothing here depends on a random choice.
#                                                               P9a, P9c: runs after three retries. P9b: after two
#                                                               of the w, four go first: seven retries in every
#                                                               candidate, in every session, and the job stays pending
#   limit    the known limit of P9b in the user guide, its first mechanism:
#            orders that differ only within a kind are tried once. Topology
#            "pair", with the unschedulable job cache; meant for the
#            configurations with
#            deterministicTieBreakEnable. free 1=6 2=4, both nodes in rack-1.
#            Two SubGroups of two pods, a-0 and b-0 of 3 slots and a-1 and b-1
#            of 2 slots; the scheduler handles a-0 before a-1. The job fits
#            only with a-0 and b-0 on n1. No plugin scores the two nodes, so a
#            pod that fits both takes the one its tie key prefers, which
#            depends on the UID of the pod and changes with every session
#            that tries the job (the tie round). The SubGroup that is handled
#            first decides: with a first the job fits when a-0 prefers n1 and
#            a-1 prefers n2, with b first when b-0 and b-1 do. LIMIT_ATTEMPTS
#            (6) jobs are created one after the other; each may take 20
#            seconds.
#                                                               P9c: 2 kinds; where a first fails, b first is tried
#                                                               in the same session. P9b: one kind, no trial, the
#                                                               job waits for a session in which a first works
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p9}"
label="$1"; scheduler_tag="$2"; arguments="$3"; plugin_arguments="$4"
out="${here}/results-${PHASE}/${label}"
all_scenarios="k4 k34 k37 k38 k36 k35 k23 k5 k24 regress pvc redo kind1 reader skip k32 fallback k33 k33c kind1c k39 limit region kind1x"
# SCENARIOS selects the scenarios. With SCENARIOS_KEEP=1 what the label recorded
# before is kept (to run single scenarios again while developing the scripts).
scenarios="${SCENARIOS:-${all_scenarios}}"
want() { [[ " ${scenarios} " == *" $1 "* ]]; }
if [[ -z "${SCENARIOS_KEEP:-}" ]]; then rm -rf "${out}"; fi
# k4 and pvc are run twice where the allocate arguments have the retry, and
# once where they have not (the job stays pending there, which takes its time
# limit); k5 is run once. REPEATS and REPEATS_K5 override that.
if [[ "$(jq -r '.subJobOrderRetryEnable // false' <<<"${arguments}")" == true ]]; then repeats="${REPEATS:-2}"; else repeats="${REPEATS:-1}"; fi
repeats_k5="${REPEATS_K5:-1}"
# shellcheck source=lib.sh
source "${here}/lib.sh"
# How long a job may take to run before it is recorded as not placed. A job
# that can be placed runs within a few seconds; a Volcano Job takes longer,
# because its controller creates the PodGroup and the pods.
pending_after=12
vcjob_pending_after=20

log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}, group-topology-affinity arguments ${plugin_arguments}, scenarios: ${scenarios}"
delete_all_jobs
no_occupants
capacity

# --- helpers --------------------------------------------------------------------
current_instance=""
ensure_scheduler() {
    # ensure_scheduler <topology> <on|off> [<allocate arguments> [<note>]]:
    # the scheduler runs with the topology, with or without the unschedulable
    # job cache, with the arguments and with the extra plugin, if one is set
    # (extra_plugin of lib.sh); it is restarted if it does not.
    local key="$1|$2|${3:-${arguments}}|${extra_plugin}"
    if [[ "${current_instance}" == "${key}" ]]; then return; fi
    delete_all_jobs
    topology "$1"
    scheduler "$2" "${3:-${arguments}}" "${4:-}"
    current_instance="${key}"
}
begin() {
    # begin <scenario>: empties what the scenario recorded before.
    log "$1"
    rm -f "${out}/$1.txt" "${out}/$1"-*
}
winner_of() { awk '$2 == "end" && $5 == "endReason=succeeded" { h = $3 } END { print h }' "$1"; }
retry_count() { grep -cE '^s[0-9]+ (retry|failed|end) ' "$1" || true; }
last_summary_session() { awk '$2 == "end" { s = $1 } END { print s }' "$1"; }
record_job() {
    # record_job <file> <id> <job> <run> <seconds> <mark>: appends what the job
    # and the scheduler report to <file>.txt, and the log of the retry of the
    # session that placed the job (or of the last session with a retry) to
    # <file>-retry.log.
    local file="$1" id="$2" job="$3" run="$4" seconds="$5" since="$6" tmp winner session tried
    tmp="${out}/${file}.retry.tmp"
    retry_log "${job}" "${since}" > "${tmp}"
    winner="$(winner_of "${tmp}")"
    session="$(last_summary_session "${tmp}")"
    # The first candidate of that session in which a retry was made: the narrowest one.
    tried="$(awk -v s="${session}" '$1 == s && $2 == "end" && $4 != "retries=0" { print $3; exit }' "${tmp}")"
    echo "${id} run=${run} seconds=${seconds} $(placement "${job}") retry-lines=$(retry_count "${tmp}") ends=$(ends_of "${tmp}")" \
        "winner=${winner:--} orders=$(if [[ -n "${winner}" ]]; then orders_of "${tmp}" "${winner}"; else echo none; fi)" \
        "trials-in-that-session=$(if [[ -n "${session}" ]]; then grep -c "^${session} trial " "${tmp}" || true; else echo -; fi)" \
        "sessions=$(sessions "${since}")" \
        "kinds=$(if [[ -n "${session}" ]]; then summary_values "${tmp}" kinds "${session}"; else echo -; fi)" \
        "max-steps=$(if [[ -n "${session}" ]]; then summary_values "${tmp}" maxSteps "${session}"; else echo -; fi)" \
        "tried-first=${tried:--} its-orders=$(if [[ -n "${tried}" ]]; then orders_of "${tmp}" "${tried}" "${session}"; else echo none; fi)" | tee -a "${out}/${file}.txt"
    {
        echo "# ${id} run ${run}: the session of the last retry (of $(sessions "${since}") sessions since the job was created)"
        if [[ -n "${session}" ]]; then grep "^${session} " "${tmp}" || true; else echo "(no retry was logged for the job)"; fi
    } >> "${out}/${file}-retry.log"
    if [[ "${seconds}" == timeout && "${run}" == 1 ]]; then
        { echo "# ${id}: what the PodGroup and the pods report"; reported "${job}"; } >> "${out}/${file}-reported.txt"
    fi
    rm -f "${tmp}"
}
place() {
    # place <file> <id> <runs> <pods expected to run> <arguments of job>...:
    # creates the job that many times and records where its pods run and what
    # the retry did. The name of the job is the argument name=.
    local file="$1" id="$2" runs="$3" pods="$4" run since seconds job="" argument; shift 4
    for argument in "$@"; do
        if [[ "${argument%%=*}" == name ]]; then job="${argument#*=}"; fi
    done
    for run in $(seq 1 "${runs}"); do
        since="$(mark)"
        submit "$@"
        seconds="$(wait_running "${job}" "${pods}" "${pending_after}")"
        # The phase of the PodGroup and the annotation follow the pods.
        sleep 3
        record_job "${file}" "${id}" "${job}" "${run}" "${seconds}" "${since}"
        delete_job "${job}"
    done
}
watch_updates() {
    # watch_updates <file> <kubectl get arguments>...: writes a line to the file
    # for the first state of every object and for every later update of it.
    local file="$1"; shift
    kubectl get "$@" --watch -o jsonpath='{.metadata.name} {.metadata.resourceVersion}{"\n"}' > "${file}" 2>/dev/null &
    echo $!
}
wait_sessions() {
    # wait_sessions <mark> <n>: until the scheduler has opened n sessions since the mark.
    for _ in $(seq 1 180); do
        if (( $(sessions "$1") >= $2 )); then return; fi
        sleep 1
    done
}
session_stats() {
    # session_stats <retry log> <sessions>: what the sessions of a job that
    # stays pending did: in how many the job was tried, in how many it was left
    # out by the cache, and the retries.
    local file="$1" total="$2"
    echo "sessions=${total} searched-sessions=$(awk '$2 == "trial" { print $1 }' "${file}" | sort -u | wc -l)" \
        "skipped-sessions=$(awk '$2 == "skipped" { print $1 }' "${file}" | sort -u | wc -l)" \
        "sessions-with-retries=$(awk '$2 == "end" { print $1 }' "${file}" | sort -u | wc -l)" \
        "summaries=$(grep -c '^s[0-9]* end ' "${file}" || true)" \
        "max-retries=$(awk '$2 == "end" { r = $4; sub(/^retries=/, "", r); if (r + 0 > m) m = r + 0 } END { print m + 0 }' "${file}")" \
        "max-steps=$(awk '$2 == "end" { r = $8; sub(/^maxSteps=/, "", r); if (r + 0 > m) m = r + 0 } END { print m + 0 }' "${file}")" \
        "kinds=$(awk '$2 == "end" { r = $7; sub(/^kinds=/, "", r); print r }' "${file}" | sort -un | paste -sd, -)" \
        "over-bound=$(over_bound "${file}")" \
        "trials-per-session=$(awk -v n="${total}" '$2 == "trial" { t++ } END { if (n > 0) printf "%.1f", t / n; else printf "-" }' "${file}")"
}
distinct_ends() {
    # distinct_ends <retry log>: the distinct sets of summaries of a session, "|" between them.
    local file="$1" session sets=""
    for session in $(awk '$2 == "end" { print $1 }' "${file}" | sort -u); do
        sets+="$(ends_of "${file}" "${session}")"$'\n'
    done
    { grep . <<<"${sets}" || true; } | sort | uniq -c | awk '{ printf "%s%sx%s", (NR > 1 ? "|" : ""), $1, $2 } END { if (NR == 0) printf "none"; printf "\n" }'
}
k4_job=(policy=worker:1:1:2 pod=x:worker:0:1 pod=y:worker:1:1:a)
k37_job=(policy=w:1:1:1 policy=x:1:1:1 policy=y:1:1:1 pod=w:w:0:4 pod=x:x:1:4:ab pod=y:y:2:4:a)
# kind1, kind1c and kind1f: six SubGroups of one task of a Volcano Job, a pod of
# 10 slots each, that select pool r5 (n1 .. n5). The racks of the pool differ
# in their free slots, so that the SubGroups take them in the order n1 .. n5
# and what the job reports does not depend on a random choice.
kind1_free=(1=10 2=11 3=12 4=13 5=14 6=16)
kind1_job=(slots=10 task=w:6:1:1:r5)
# skip and skipf: three SubGroups of a pod of 2 slots, then five of a pod of 3 slots.
skip_free=(1=6 2=7 3=8)
skip_job=(policy=p:1:1:3 policy=w:1:1:5 pod=p:p:0:2 pod=p:p:1:2 pod=p:p:2:2 pod=w:w:3:3 pod=w:w:4:3 pod=w:w:5:3 pod=w:w:6:3 pod=w:w:7:3)
wait_pods() {
    # wait_pods <job> <n>: until the job has n pods.
    for _ in $(seq 1 40); do
        if (( $(all_pods "$1") >= $2 )); then return; fi
        sleep 1
    done
}
task_attempts() {
    # task_attempts <job> <mark> <mark>: how often the scheduler began to place
    # the tasks of a SubGroup of the job in that part of its log.
    scheduler_logs "$2" "$3" | { grep 'Try to allocate resource for tasks in subJob' || true; } | { grep -c "job=\"default/$(podgroup_of "$1")\"" || true; }
}
observe_pending() {
    # observe_pending <job> <sessions>: what the scheduler does with a job that
    # stays pending in the next <sessions> whole sessions or more: the retries
    # (session_stats), how often it began to place the tasks of a SubGroup, the
    # time of the allocate action and the trials that the retry counted. The
    # two counters are read before the first and after the last of these
    # sessions, so they can cover a session more than the log does.
    local job="$1" n="$2" start end from until count file="${out}/observe.retry.tmp"
    local latency_before count_before latency_after count_after trials_before trials_after
    start="$(mark)"
    read -r latency_before count_before <<<"$(allocate_latency)"
    trials_before="$(trials_counter)"
    wait_sessions "${start}" $(( n + 2 ))
    end="$(mark)"
    read -r latency_after count_after <<<"$(allocate_latency)"
    trials_after="$(trials_counter)"
    read -r from until <<<"$(whole_sessions "${start}" "${end}")"
    retry_log "${job}" "${from}" "${until}" > "${file}"
    count="$(sessions "${from}" "${until}")"
    echo "$(placement "${job}" | sed -E 's/ on=[^ ]*//') $(session_stats "${file}" "${count}")" \
        "task-attempts-per-session=$(task_attempts "${job}" "${from}" "${until}" | awk -v n="${count}" '{ if (n > 0) printf "%.1f", $1 / n; else printf "-" }')" \
        "allocate-action-ms-per-session=$(awk -v a="${latency_before}" -v b="${latency_after}" -v c="${count_before}" -v d="${count_after}" 'BEGIN { if (d > c) printf "%.3f", (b - a) / (d - c); else printf "-" }')" \
        "trials-counted=$(( trials_after - trials_before ))" \
        "ends=$(distinct_ends "${file}")"
    rm -f "${file}"
}

# --- jobs that need another order ------------------------------------------------
if want k4; then
    ensure_scheduler main off
    begin k4
    free 1=1 2=16 | tee "${out}/k4-setup.txt"
    place k4 k4 "${repeats}" 2 name=k4 "${k4_job[@]}"
fi

if want k34; then
    ensure_scheduler main off
    begin k34
    free 1=4 2=5 | tee "${out}/k34-setup.txt"
    place k34 k34 1 3 name=k34 policy=worker:1:1:2 pod=f:worker:0:2 pod=f:worker:0:2:b pod=p:worker:1:3:a
fi

if want k37; then
    ensure_scheduler main off
    begin k37
    free 1=4 2=5 3=6 | tee "${out}/k37-setup.txt"
    place k37 k37 1 3 name=k37 "${k37_job[@]}"
fi

if want k38; then
    ensure_scheduler main off
    begin k38
    free 1=4 2=5 3=6 | tee "${out}/k38-setup.txt"
    place k38 k38 1 3 name=k38 policy=w:2:1:1 policy=x:1:1:1 policy=y:2:1:1 pod=w:w:0:4 pod=x:x:1:4:ab pod=y:y:2:4:a
fi

if want k36; then
    ensure_scheduler main off
    begin k36
    free 1=8 2=8 3=8 4=8 5=4 6=4 | tee "${out}/k36-setup.txt"
    since="$(mark)"
    submit_vcjob name=k36 slots=4 task=a-wide:1:2:2 task=b-narrow:4:2:1
    seconds="$(wait_running k36 10 "${vcjob_pending_after}")"
    sleep 3
    record_job k36 k36 k36 1 "${seconds}" "${since}"
    {
        echo "labels of the pod k36-b-narrow-3: $(kubectl get pod k36-b-narrow-3 -o json 2>/dev/null | jq -c '.metadata.labels | with_entries(select(.key | startswith("volcano.sh/")))' | no_uid)"
        echo "PodGroup: minMember $(kubectl get podgroup "$(podgroup_of k36)" -o jsonpath='{.spec.minMember}'), minResources $(kubectl get podgroup "$(podgroup_of k36)" -o jsonpath='{.spec.minResources}'), SubGroup policies $(kubectl get podgroup "$(podgroup_of k36)" -o json | jq -c '[.spec.subGroupPolicy[] | {name, subGroupSize, minSubGroups, matchLabelKeys, tier: .networkTopology.highestTierAllowed}]')"
    } > "${out}/k36-job.txt"
    delete_job k36
fi

if want k35; then
    ensure_scheduler main off
    begin k35
    free 1=4 2=5 3=6 7=4 | tee "${out}/k35-setup.txt"
    place k35 k35 1 3 name=k35 "${k37_job[@]}"
fi

if want k23; then
    ensure_scheduler main off
    begin k23
    free 1=1 7=16 8=16 | tee "${out}/k23-setup.txt"
    place k23 k23 1 2 name=k23 "${k4_job[@]}"
fi

# --- a job that fits nowhere and is tried again in every session ------------------
if want k5; then
    ensure_scheduler main off
    begin k5
    free 1=2 2=16 | tee "${out}/k5-setup.txt"
    for run in $(seq 1 "${repeats_k5}"); do
        submit name=k5 policy=worker:1:1:3 pod=f:worker:0:2 pod=p:worker:1:2:a pod=q:worker:2:2:a
        # The job is seen, enqueued and searched a few times before the 20 sessions.
        sleep 8
        start="$(mark)"
        events_before="$(job_events k5 | jq -s 'map(.count) | add // 0')"
        version_before="$(kubectl get podgroup k5 -o jsonpath='{.metadata.resourceVersion}')"
        podgroup_watch="$(watch_updates "${out}/k5.podgroup.watch" podgroup k5)"
        pods_watch="$(watch_updates "${out}/k5.pods.watch" pods -l vc015/job=k5)"
        : > "${out}/k5.samples.tmp"
        samples=0
        while (( $(sessions "${start}") < 22 && samples < 40 )); do
            samples=$(( samples + 1 ))
            reported k5 > "${out}/k5.sample.tmp"
            echo "sample ${samples} sha256=$(sha256sum < "${out}/k5.sample.tmp" | cut -c1-16)" >> "${out}/k5.samples.tmp"
            sed "s/^/${samples} /" "${out}/k5.sample.tmp" >> "${out}/k5.samples.tmp"
            sleep 2
        done
        wait_sessions "${start}" 22
        end="$(mark)"
        kill "${podgroup_watch}" "${pods_watch}" 2>/dev/null || true
        wait "${podgroup_watch}" "${pods_watch}" 2>/dev/null || true
        version_after="$(kubectl get podgroup k5 -o jsonpath='{.metadata.resourceVersion}')"
        events_after="$(job_events k5 | jq -s 'map(.count) | add // 0')"
        # The sessions that lie between the two marks as a whole: 20 or more.
        read -r start end <<<"$(whole_sessions "${start}" "${end}")"
        retry_log k5 "${start}" "${end}" > "${out}/k5.retry.tmp"
        echo "k5 run=${run} $(placement k5) $(session_stats "${out}/k5.retry.tmp" "$(sessions "${start}" "${end}")")" \
            "podgroup-version-unchanged=$([[ "${version_before}" == "${version_after}" ]] && echo yes || echo "NO(${version_before}->${version_after})")" \
            "podgroup-updates=$(( $(wc -l < "${out}/k5.podgroup.watch") - 1 )) pod-updates=$(( $(wc -l < "${out}/k5.pods.watch") - 3 ))" \
            "events-count-before=${events_before} events-count-after=${events_after}" \
            "samples=${samples} distinct-samples=$(grep '^sample ' "${out}/k5.samples.tmp" | awk '{ print $3 }' | sort -u | wc -l)" \
            "ends=$(distinct_ends "${out}/k5.retry.tmp")" | tee -a "${out}/k5.txt"
        # What is compared between configurations: the distinct lines that the
        # samples reported, and the distinct events.
        { echo "# k5 run ${run}"; { grep -v '^sample ' "${out}/k5.samples.tmp" || true; } | sed -E 's/^[0-9]+ //' | sort -u; } >> "${out}/k5-reported.txt"
        { echo "# k5 run ${run}"; job_events k5 | jq -r '.kind + " " + .name + " " + .reason + ": " + .message' | sort -u; } >> "${out}/k5-events.txt"
        { echo "# k5 run ${run}: events, reason x count"; job_events k5 | jq -rs 'map({key: (.kind + " " + .name + " " + .reason), count}) | group_by(.key)[] | "    " + .[0].key + ": " + (length | tostring) + " events, count " + (map(.count) | add | tostring)'; } >> "${out}/k5-event-counts.txt"
        {
            echo "# k5 run ${run}: the first two of the sessions"
            grep -E '^s[12] ' "${out}/k5.retry.tmp" || echo "(nothing was logged for the job)"
        } >> "${out}/k5-retry.log"
        rm -f "${out}/k5.retry.tmp" "${out}/k5.samples.tmp" "${out}/k5.sample.tmp" "${out}/k5.podgroup.watch" "${out}/k5.pods.watch"
        delete_job k5
    done
fi

# --- elastic jobs that the search makes ready --------------------------------------
if want k24; then
    ensure_scheduler main off
    begin k24
    free 1=2 2=2 | tee "${out}/k24-setup.txt"
    elastic() {
        # elastic <id> <pods of the job> <arguments of job>...: the job runs
        # with two pods; the scheduler goes on searching for the rest.
        local id="$1" since seconds until; shift
        since="$(mark)"
        submit "name=${id}" "$@"
        seconds="$(wait_running "${id}" 2 "${pending_after}")"
        # The pods the job does not need are searched for in every session.
        sleep 10
        until="$(mark)"
        retry_log "${id}" "${since}" "${until}" > "${out}/k24.retry.tmp"
        echo "${id} run=1 seconds=${seconds} $(placement "${id}") retry-lines=$(retry_count "${out}/k24.retry.tmp") $(session_stats "${out}/k24.retry.tmp" "$(sessions "${since}" "${until}")")" | tee -a "${out}/k24.txt"
        { echo "# ${id}: what the PodGroup and the pods report"; reported "${id}"; } >> "${out}/k24-reported.txt"
        rm -f "${out}/k24.retry.tmp"
        delete_job "${id}"
    }
    elastic k24a min=2 policy=worker:1:1:2 pod=s:worker:0:2 pod=t:worker:1:2 pod=u:worker:2:2
    elastic k24b min=2 policy=worker:1:1:2 pod=s:worker:0:2 pod=s:worker:0:2 pod=t:worker:1:2 pod=t:worker:1:2
fi

# --- jobs that the search places ---------------------------------------------------
if want regress; then
    ensure_scheduler main off
    begin regress
    free 1=4 2=5 7=6 8=6 | tee "${out}/regress-setup.txt"
    subgroups=(policy=worker:1:2:2 pod=s:worker:0:2 pod=s:worker:0:2 pod=t:worker:1:2 pod=t:worker:1:2)
    place regress rhard 1 4 name=rhard mode=hard tier=2 "${subgroups[@]}"
    place regress rsoft 1 4 name=rsoft mode=soft tier=1 "${subgroups[@]}"
    place regress rnone 1 4 name=rnone "${subgroups[@]}"
    place regress rplain 1 2 name=rplain mode=hard tier=1 pod=s:-:0:2 pod=s:-:0:2
    place regress rgang 1 2 name=rgang pod=s:-:0:2 pod=s:-:0:2
fi

# --- a claim that binds on first use ----------------------------------------------
if want pvc; then
    ensure_scheduler main off
    begin pvc
    free 1=1 2=16 | tee "${out}/pvc-setup.txt"
    # Twice where the retry is on: where the racks of a SubGroup are not ranked,
    # a SubGroup is tried in every rack and its trial in the best rack is
    # replayed, in the retry as in the search, and what that leaves of the
    # volume of the pod depends on the order of the racks.
    for run in $(seq 1 "${repeats}"); do
        since="$(mark)"
        submit name=pvc policy=worker:1:1:2 pod=x:worker:0:1::data pod=y:worker:1:1:a
        # The volume is provisioned after the pod is bound to its node.
        seconds="$(wait_running pvc 2 30)"
        sleep 3
        record_job pvc pvc pvc "${run}" "${seconds}" "${since}"
        node="$(kubectl get pod pvc-x-0 -o jsonpath='{.spec.nodeName}')"
        volume="$(kubectl get pvc pvc-data -o jsonpath='{.spec.volumeName}')"
        volume_node=""
        if [[ -n "${volume}" ]]; then
            volume_node="$(kubectl get pv "${volume}" -o jsonpath='{.spec.nodeAffinity.required.nodeSelectorTerms[0].matchExpressions[0].values[0]}' 2>/dev/null || true)"
        fi
        echo "pvc run=${run} claim=$(kubectl get pvc pvc-data -o jsonpath='{.status.phase}') selected-node=$(alias_of "$(kubectl get pvc pvc-data -o jsonpath='{.metadata.annotations.volume\.kubernetes\.io/selected-node}')")" \
            "volume-on=$(alias_of "${volume_node}") pod-with-the-claim: phase=$(kubectl get pod pvc-x-0 -o jsonpath='{.status.phase}') node=$(alias_of "${node}")" \
            "volume-on-the-node-of-the-pod=$([[ -n "${node}" && "${volume_node}" == "${node}" ]] && echo yes || echo no)" | tee -a "${out}/pvc-claim.txt"
        {
            echo "# pvc run ${run}: events of the pod with the claim and of the claim"
            job_events pvc | jq -r 'select(.name == "pvc-x-0" or .kind == "PersistentVolumeClaim") | .kind + " " + .reason + ": " + (.message | .[0:220])' |
                sed -E 's/kube-api-access-[a-z0-9]+/kube-api-access-<id>/; s/pvc-<uid>/<volume>/g' | sort -u
        } >> "${out}/pvc-events.txt"
        {
            echo "# pvc run ${run}: what the scheduler logged about the volumes of the pod with the claim (each text once, 12 at most)"
            scheduler_logs "${since}" | { grep -F 'pvc-x-0' || true; } | { grep -iE 'volume|claim|pvc-data' || true; } | strip_log | aliased | no_uid |
                awk '{ line = $0; sub(/^[0-9:.]+ /, "", line); if (!seen[line]++) print }' | cut -c1-400 | sed -n '1,12p'
        } >> "${out}/pvc-scheduler.log"
        delete_job pvc
    done
fi

# --- pods of a job that the retry placed are created again ---------------------------
if want redo; then
    ensure_scheduler main off
    begin redo
    free 1=1 2=16 | tee "${out}/redo-setup.txt"
    uids() { kubectl get pods -l vc015/job=redo --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name}={.metadata.uid} {end}'; }
    again() {
        # again <step> <pod>...: deletes the pods; the controller of the Volcano
        # Job creates them again.
        local step="$1" since before seconds; shift
        since="$(mark)"; before="$(uids)"
        kubectl delete pod "$@" --wait=true --timeout=60s >/dev/null
        seconds="$(wait_running redo 2 "${vcjob_pending_after}")"
        sleep 3
        retry_log redo "${since}" > "${out}/redo.retry.tmp"
        echo "${step} deleted=$(IFS=,; echo "$*") seconds=${seconds} $(placement redo) pods-created-again=$(comm -13 <(tr ' ' '\n' <<<"${before}" | sort) <(uids | tr ' ' '\n' | sort) | grep -c . || true)" \
            "retry-lines=$(retry_count "${out}/redo.retry.tmp") ends=$(ends_of "${out}/redo.retry.tmp") job-phase=$(kubectl get jobs.batch.volcano.sh redo -o jsonpath='{.status.state.phase}')" | tee -a "${out}/redo.txt"
        rm -f "${out}/redo.retry.tmp"
    }
    since="$(mark)"
    submit_vcjob name=redo slots=1 task=a-x:1:1:1 task=b-y:1:1:1:a
    seconds="$(wait_running redo 2 "${vcjob_pending_after}")"
    sleep 3
    record_job redo placed redo 1 "${seconds}" "${since}"
    if [[ "${seconds}" != timeout ]]; then
        again x-deleted redo-a-x-0
        again y-deleted redo-b-y-0
        again both-deleted redo-a-x-0 redo-b-y-0
    else
        echo "(the job was not placed, so no pod was deleted)" | tee -a "${out}/redo.txt"
    fi
    delete_job redo
fi

# --- SubGroups of one kind, one rack short (P9b) -------------------------------------
if want kind1; then
    ensure_scheduler main off
    begin kind1
    free "${kind1_free[@]}" | tee "${out}/kind1-setup.txt"
    since="$(mark)"
    submit_vcjob name=kind1 "${kind1_job[@]}"
    # The controller creates the PodGroup and the pods; the job is seen,
    # enqueued and searched a few times before the sessions that are counted.
    wait_pods kind1 6
    sleep 8
    echo "kind1 alone: $(observe_pending kind1 14)" | tee -a "${out}/kind1.txt"
    { echo "# kind1: what the PodGroup and the pods report"; reported kind1; } > "${out}/kind1-reported.txt"
    {
        echo "labels of the pods that the controller wrote (volcano.sh/...):"
        kubectl get pods -l vc015/job=kind1 -o json | jq -r '.items | sort_by(.metadata.name)[] | "    " + .metadata.name + " " + (.metadata.labels | with_entries(select(.key | startswith("volcano.sh/"))) | tojson)' | no_uid
        echo "PodGroup: minMember $(kubectl get podgroup "$(podgroup_of kind1)" -o jsonpath='{.spec.minMember}'), minResources $(kubectl get podgroup "$(podgroup_of kind1)" -o jsonpath='{.spec.minResources}'), SubGroup policies $(kubectl get podgroup "$(podgroup_of kind1)" -o json | jq -c '[.spec.subGroupPolicy[] | {name, subGroupSize, minSubGroups, matchLabelKeys, tier: .networkTopology.highestTierAllowed}]')"
    } > "${out}/kind1-job.txt"
    retry_log kind1 "${since}" > "${out}/kind1.retry.tmp"
    session="$(awk '$2 == "trial" { s = $1 } END { print s }' "${out}/kind1.retry.tmp")"
    {
        echo "# kind1: the last session that searched for the job before this was written"
        if [[ -n "${session}" ]]; then grep "^${session} " "${out}/kind1.retry.tmp" | cut -c1-400; else echo "(nothing was logged for the job)"; fi
    } > "${out}/kind1-retry.log"
    rm -f "${out}/kind1.retry.tmp"
    if want reader; then
        # A selector in the cluster reads the label by which the controller
        # numbers the pods: the SubGroups, which have one pod each, differ in it.
        begin reader
        reader n8 volcano.sh/task-index > "${manifests}/reader.yaml"
        kubectl apply -f "${manifests}/reader.yaml" >/dev/null
        kubectl wait --for=condition=Ready pod/reader --timeout=120s >/dev/null
        { echo "# the pod whose selector reads the label"; kubectl get pod reader -o json | jq -c '{name: .metadata.name, node: .spec.nodeName, phase: .status.phase, podAntiAffinity: .spec.affinity.podAntiAffinity}' | aliased; } > "${out}/reader-pod.txt"
        # The scheduler must have seen the pod.
        sleep 3
        echo "kind1 with-the-reader: $(observe_pending kind1 9)" | tee -a "${out}/reader.txt"
        { echo "# kind1 while the reader exists: what the PodGroup and the pods report"; reported kind1; } > "${out}/reader-reported.txt"
        no_reader
        sleep 3
        echo "kind1 after-the-reader: $(observe_pending kind1 9)" | tee -a "${out}/reader.txt"
    fi
    delete_job kind1
fi

# --- the SubGroups of a kind that go first double (P9b: the known limit, second mechanism) ---
if want skip; then
    ensure_scheduler main off
    begin skip
    free "${skip_free[@]}" | tee "${out}/skip-setup.txt"
    place skip skip 1 8 name=skip "${skip_job[@]}"
fi

# --- a job of many SubGroups that fits nowhere (trend) -------------------------------
if want k32; then
    ensure_scheduler main off
    begin k32
    free 1=7 2=16 3=16 | tee "${out}/k32-setup.txt"
    many=(name=k32 minslots=24 policy=p1:1:1:8 policy=p2:1:1:8 policy=p3:1:1:8)
    for i in $(seq 0 7); do many+=("pod=a${i}:p1:${i}:1"); done
    for i in $(seq 8 15); do many+=("pod=b${i}:p2:${i}:1"); done
    for i in $(seq 16 23); do many+=("pod=c${i}:p3:${i}:1:a"); done
    submit "${many[@]}"
    sleep 8
    start="$(mark)"
    read -r latency_before count_before <<<"$(allocate_latency)"
    wait_sessions "${start}" 22
    end="$(mark)"
    read -r latency_after count_after <<<"$(allocate_latency)"
    read -r start end <<<"$(whole_sessions "${start}" "${end}")"
    retry_log k32 "${start}" "${end}" > "${out}/k32.retry.tmp"
    n="$(sessions "${start}" "${end}")"
    echo "k32 run=1 $(placement k32 | sed -E 's/ on=[^ ]*//') $(session_stats "${out}/k32.retry.tmp" "${n}")" \
        "task-attempts-per-session=$(scheduler_logs "${start}" "${end}" | { grep 'Try to allocate resource for tasks in subJob' || true; } | { grep -c 'job="default/k32"' || true; } | awk -v n="${n}" '{ if (n > 0) printf "%.1f", $1 / n; else printf "-" }')" \
        "allocate-action-ms-per-session=$(awk -v a="${latency_before}" -v b="${latency_after}" -v c="${count_before}" -v d="${count_after}" 'BEGIN { if (d > c) printf "%.3f", (b - a) / (d - c); else printf "-" }')" \
        "allocate-action-sessions=$(( ${count_after%.*} - ${count_before%.*} ))" \
        "session-ms=$(scheduler_logs "${start}" "${end}" | { grep -E 'Start scheduling|End scheduling' || true; } | awk '
            { split($2, t, ":"); at = t[1] * 3600 + t[2] * 60 + t[3] }
            /Start scheduling/ { begin = at; open = 1 }
            /End scheduling/ && open { d = (at - begin) * 1000; sum += d; n++; if (d > max) max = d; open = 0 }
            END { if (n) printf "mean:%.2f,max:%.2f", sum / n, max; else printf "-" }')" \
        "ends=$(distinct_ends "${out}/k32.retry.tmp")" | tee -a "${out}/k32.txt"
    {
        echo "# k32: the summaries of the first of the sessions"
        grep -E '^s1 end ' "${out}/k32.retry.tmp" || echo "(no retry was logged for the job)"
        echo "# k32: the retries of the first candidate that was tried again in that session"
        first="$(awk '$1 == "s1" && $2 == "end" { print $3; exit }' "${out}/k32.retry.tmp")"
        if [[ -n "${first}" ]]; then awk -v h="${first}" '$1 == "s1" && $3 == h && ($2 == "retry" || $2 == "failed")' "${out}/k32.retry.tmp" | cut -c1-400; fi
    } > "${out}/k32-retry.log"
    rm -f "${out}/k32.retry.tmp"
    delete_job k32
fi

# --- a plugin that does not declare what it reads of a pod (P9b: the fallback) --------
if want fallback; then
    extra_plugin="${FALLBACK_PLUGIN:-usage}"
    ensure_scheduler main off "" "the fallback: ${extra_plugin} filters and scores and does not declare what it reads of a pod"
    begin fallback
    free "${kind1_free[@]}" | tee "${out}/fallback-setup.txt"
    submit_vcjob name=kind1f "${kind1_job[@]}"
    wait_pods kind1f 6
    sleep 8
    echo "kind1f pending: $(observe_pending kind1f 9)" | tee -a "${out}/fallback.txt"
    { echo "# kind1f: what the PodGroup and the pods report"; reported kind1f; } > "${out}/fallback-reported.txt"
    delete_job kind1f
    free 1=8 2=8 3=8 4=8 5=4 6=4 | tee -a "${out}/fallback-setup.txt"
    since="$(mark)"
    submit_vcjob name=k36f slots=4 task=a-wide:1:2:2 task=b-narrow:4:2:1
    seconds="$(wait_running k36f 10 "${vcjob_pending_after}")"
    sleep 3
    record_job fallback k36f k36f 1 "${seconds}" "${since}"
    delete_job k36f
    free "${skip_free[@]}" | tee -a "${out}/fallback-setup.txt"
    place fallback skipf 1 8 name=skipf "${skip_job[@]}"
    extra_plugin=""
fi

# --- the unschedulable job cache -----------------------------------------------------
pending_stats() {
    # pending_stats <job> <mark> <mark>: what the sessions between the marks did with the job.
    local file="${out}/cache.retry.tmp" from until
    read -r from until <<<"$(whole_sessions "$2" "$3")"
    retry_log "$1" "${from}" "${until}" > "${file}"
    echo "$(session_stats "${file}" "$(sessions "${from}" "${until}")") ends=$(distinct_ends "${file}")"
    rm -f "${file}"
}
released() {
    # released <job> <pods> <mark> <limit>: seconds until the pods of the job
    # run after an occupant was deleted at the mark, and in which session
    # since then the job was placed.
    local job="$1" pods="$2" since="$3" seconds file="${out}/cache.retry.tmp" session
    seconds="$(wait_running "${job}" "${pods}" "$4")"
    sleep 2
    retry_log "${job}" "${since}" > "${file}"
    # The session that placed the job: the last one with a trial of the job.
    session="$(awk '$2 == "trial" || $2 == "placed" { s = $1 } END { print s }' "${file}")"
    if [[ "${seconds}" == timeout ]]; then session=""; fi
    session="${session#s}"
    echo "seconds=${seconds} $(placement "${job}") placed-in-session=${session:--} skipped-sessions-since=$(awk '$2 == "skipped" { print $1 }' "${file}" | sort -u | wc -l) retry-lines=$(retry_count "${file}") ends=$(ends_of "${file}")"
    rm -f "${file}"
}

if want k33; then
    ensure_scheduler main on
    begin k33
    free 1=1 | tee "${out}/k33-setup.txt"
    since="$(mark)"
    submit name=k33 "${k4_job[@]}"
    sleep 4
    start="$(mark)"
    wait_sessions "${start}" 12
    before="$(mark)"
    echo "k33 before: $(placement k33) $(pending_stats k33 "${start}" "${before}")" | tee -a "${out}/k33.txt"
    { echo "# k33 before the occupant of n2 is deleted"; reported k33; } > "${out}/k33-reported.txt"
    release 2
    echo "k33 after-the-occupant-of-n2-is-deleted: $(released k33 2 "${before}" "${pending_after}")" | tee -a "${out}/k33.txt"
    delete_job k33
fi

if want k33c; then
    ensure_scheduler main on
    begin k33c
    free 3=2 | tee "${out}/k33c-setup.txt"
    since="$(mark)"
    submit name=k33c policy=worker:1:1:3 pod=x:worker:0:1 pod=y:worker:1:1:a pod=z:worker:2:1:a
    sleep 4
    start="$(mark)"
    wait_sessions "${start}" 12
    before="$(mark)"
    # What the retry did in the first session that searched for the job: a job
    # that is cached afterwards is not searched in the sessions that are counted.
    retry_log k33c "${since}" "${before}" > "${out}/k33c.first.tmp"
    first="$(awk '$2 == "trial" { print $1; exit }' "${out}/k33c.first.tmp")"
    echo "k33c before: $(placement k33c) $(pending_stats k33c "${start}" "${before}") first-search-ends=$(if [[ -n "${first}" ]]; then ends_of "${out}/k33c.first.tmp" "${first}"; else echo none; fi)" | tee -a "${out}/k33c.txt"
    { echo "# k33c before the occupant of n1 is deleted"; reported k33c; } > "${out}/k33c-reported.txt"
    {
        echo "# k33c: the first session that searched for the job"
        if [[ -n "${first}" ]]; then grep "^${first} " "${out}/k33c.first.tmp" || true; else echo "(nothing was logged for the job)"; fi
        echo "# k33c: the sessions since the job was created, by what they did with it: $(awk '$2 == "trial" { t[$1] = 1 } $2 == "skipped" { k[$1] = 1 } END { for (s in t) a++; for (s in k) b++; printf "searched %d, left out by the cache %d", a, b }' "${out}/k33c.first.tmp")"
    } > "${out}/k33c-retry.log"
    rm -f "${out}/k33c.first.tmp"
    release 1
    # Without a matching event a job stays in the cache for a minute, and is
    # looked at again some time after that.
    echo "k33c after-the-occupant-of-n1-is-deleted: $(released k33c 3 "${before}" 180)" | tee -a "${out}/k33c.txt"
    delete_job k33c
fi

if want kind1c; then
    ensure_scheduler main on
    begin kind1c
    free "${kind1_free[@]}" | tee "${out}/kind1c-setup.txt"
    since="$(mark)"
    submit_vcjob name=kind1c "${kind1_job[@]}"
    wait_pods kind1c 6
    sleep 8
    start="$(mark)"
    wait_sessions "${start}" 12
    before="$(mark)"
    # What the retry did in the first session that searched for the job: a job
    # that is cached afterwards is not searched in the sessions that are counted.
    retry_log kind1c "${since}" "${before}" > "${out}/kind1c.first.tmp"
    first="$(awk '$2 == "trial" { print $1; exit }' "${out}/kind1c.first.tmp")"
    echo "kind1c before: $(placement kind1c) $(pending_stats kind1c "${start}" "${before}") first-search-ends=$(if [[ -n "${first}" ]]; then ends_of "${out}/kind1c.first.tmp" "${first}"; else echo none; fi)" \
        "searched-since-created=$(awk '$2 == "trial" { print $1 }' "${out}/kind1c.first.tmp" | sort -u | wc -l) skipped-since-created=$(awk '$2 == "skipped" { print $1 }' "${out}/kind1c.first.tmp" | sort -u | wc -l)" | tee -a "${out}/kind1c.txt"
    { echo "# kind1c: what the PodGroup and the pods report"; reported kind1c; } > "${out}/kind1c-reported.txt"
    {
        echo "# kind1c: the first session that searched for the job"
        if [[ -n "${first}" ]]; then grep "^${first} " "${out}/kind1c.first.tmp" | cut -c1-400; else echo "(nothing was logged for the job)"; fi
    } > "${out}/kind1c-retry.log"
    rm -f "${out}/kind1c.first.tmp"
    delete_job kind1c
fi

if want k39; then
    ensure_scheduler pair on
    begin k39
    free 1=4 2=8 | tee "${out}/k39-setup.txt"
    since="$(mark)"
    submit name=k39 policy=a:1:1:1 policy=b:1:1:1 policy=c:1:1:1 pod=a:a:0:4 pod=b:b:1:4:a pod=c:c:2:4:a
    sleep 4
    start="$(mark)"
    wait_sessions "${start}" 12
    before="$(mark)"
    echo "k39 before: $(placement k39) $(pending_stats k39 "${start}" "${before}")" | tee -a "${out}/k39.txt"
    { echo "# k39 before the occupant of n1 is deleted"; reported k39; } > "${out}/k39-reported.txt"
    {
        echo "# k39: the first of the 10 sessions"
        retry_log k39 "${start}" "${before}" | { grep '^s1 ' || echo "(nothing was logged for the job)"; }
    } > "${out}/k39-retry.log"
    release 1
    # Without a matching event a job stays in the cache for a minute.
    echo "k39 after-the-occupant-of-n1-is-deleted: $(released k39 3 "${before}" 90)" | tee -a "${out}/k39.txt"
    delete_job k39
fi

# --- orders that differ only within a kind are tried once (P9b: the known limit) -------
if want limit; then
    ensure_scheduler pair on
    begin limit
    free 1=6 2=4 | tee "${out}/limit-setup.txt"
    for attempt in $(seq 1 "${LIMIT_ATTEMPTS:-6}"); do
        since="$(mark)"
        submit name=lim policy=worker:1:2:2 pod=a:worker:0:3 pod=a:worker:0:2 pod=b:worker:1:3 pod=b:worker:1:2
        seconds="$(wait_running lim 4 20)"
        sleep 2
        tmp="${out}/limit.retry.tmp"
        retry_log lim "${since}" > "${tmp}"
        echo "lim attempt=${attempt} seconds=${seconds} $(placement lim) sessions=$(sessions "${since}") $(limit_stats "${tmp}" "${seconds}")" | tee -a "${out}/limit.txt"
        # The first session that searched for the job, and the one that placed it.
        first="$(awk '$2 == "trial" { print $1; exit }' "${tmp}")"
        last=""
        if [[ "${seconds}" != timeout ]]; then last="$(awk '$2 == "placed" { s = $1 } END { print s }' "${tmp}")"; fi
        {
            echo "# lim attempt ${attempt}: the first session that searched for the job$(if [[ -n "${last}" && "${last}" != "${first}" ]]; then echo ", and the session that placed it"; fi)"
            if [[ -n "${first}" ]]; then grep "^${first} " "${tmp}" | cut -c1-300; else echo "(nothing was logged for the job)"; fi
            if [[ -n "${last}" && "${last}" != "${first}" ]]; then grep "^${last} " "${tmp}" | cut -c1-300; fi
        } >> "${out}/limit-retry.log"
        if [[ "${seconds}" == timeout && ! -e "${out}/limit-reported.txt" ]]; then
            { echo "# lim attempt ${attempt}, which is not placed: what the PodGroup and the pods report"; reported lim; } > "${out}/limit-reported.txt"
        fi
        rm -f "${tmp}"
        delete_job lim
    done
fi

# --- the usable region of required PodGroup anti-affinity ----------------------------
if want region; then
    region_job=(name=ur app=inference avoid=inference policy=prefill:1:1:2 policy=decode:1:1:2
        pod=p:prefill:0:10 pod=p:prefill:1:10 pod=d:decode:2:10:zb pod=d:decode:3:10:zb)
    region() {
        # region <id>: the anchor runs on n1, then the job is created.
        free 1=16 2=16 3=14 4=14 5=16 6=16 | tee "${out}/region-setup.txt"
        if [[ "$(running_pods anchor)" != 1 ]]; then
            submit name=anchor app=inference pod=p:-:0:1:a
            wait_running anchor 1 30 >/dev/null
        fi
        echo "anchor: $(placement anchor)" >> "${out}/region-setup.txt"
        place region "$1" 1 4 "${region_job[@]}"
    }
    ensure_scheduler hb off
    begin region
    region ur
    # A control where the usable region and the retry are both on: the same
    # arguments without the retry.
    if [[ "$(jq -r '.subJobOrderRetryEnable // false' <<<"${arguments}")" == true && "$(jq -r '."antiaffinity.usable-region.enable" // false' <<<"${plugin_arguments}")" == true ]]; then
        without="$(jq -c 'del(.subJobOrderRetryEnable)' <<<"${arguments}")"
        ensure_scheduler hb off "${without}" "the control of the scenario region: without subJobOrderRetryEnable"
        region ur-without-the-retry
    fi
    delete_job anchor
fi

# --- the control of kind1: the arguments of the configuration without the retry ------
if want kind1x; then
    without="$(jq -c 'del(.subJobOrderRetryEnable)' <<<"${arguments}")"
    ensure_scheduler main off "${without}" "the control of the scenario kind1: without subJobOrderRetryEnable"
    begin kind1x
    free "${kind1_free[@]}" | tee "${out}/kind1x-setup.txt"
    submit_vcjob name=kind1 "${kind1_job[@]}"
    wait_pods kind1 6
    sleep 8
    echo "kind1 without-the-retry: $(observe_pending kind1 9)" | tee -a "${out}/kind1x.txt"
    { echo "# kind1 with the arguments of the configuration without the retry: what the PodGroup and the pods report"; reported kind1; } > "${out}/kind1x-reported.txt"
    delete_job kind1
fi

finish_instance
delete_all_jobs
no_occupants >/dev/null
log "done: ${out}"
