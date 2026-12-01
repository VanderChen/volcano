#!/usr/bin/env bash
# Usage: PHASE=p5 [CACHE=on] [VERBOSITY=3] run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>' '<group-topology-affinity arguments as JSON or {}>'
#
# Runs the scenarios of P5 (the decision record of the search for a HyperNode,
# allocate argument hyperNodeDecisionRecordEnable: a job for which no HyperNode
# is found reports a part "Search:" in the Unschedulable condition and event of
# its PodGroup) against the cluster vc-015-p5 with the given scheduler image
# and arguments, and stores what it observes under results-p5/<label>/. CACHE=on
# runs the scheduler with the UnschedulableJobCache feature gate, VERBOSITY=3
# at the verbosity of the chart (4 unless given). lib.sh describes the
# topologies, the slots and the pools. K<n> are the checks of the regression
# review (subagents/p5-regression-review.md §5.3), c<nn> its hand-made cases.
#
# A worker has 8 slots. "free 1=3 2=3" stands for 3 free slots on n1, 3 on n2
# and none elsewhere. Unless said otherwise a job has no SubGroups, its pods
# must share a rack (hard, tier 1) and it needs all its pods.
#
#   pending  topology quad. rack-0: n1 and n2 have 3 slots free; rack-1: n3 has
#            4 and n4 has 3 (an occupant of 4 and an extra one of 1); rack-2
#            and rack-3 are free; pool p is rack-0 and rack-3; rack-3 is
#            tainted. Eight jobs that no HyperNode holds are pending together
#            (none of them waits, so none changes what another one sees):
#              c01   2 pods x 4 slots that select pool p (case c01): rack-0 and
#                    rack-1 lack the room, rack-2 has nodes the pods do not
#                    select, rack-3 is tainted
#              c00   3 pods x 6: no rack has 18 slots (case c00)
#              cfit  3 pods x 5: rack-2 and rack-3 have 16 slots, and room for
#                    two of the pods: left out by the fit bound, tried without
#              csg   2 SubGroups of 2 pods x 4 that select pool p, a rack each,
#                    the job in a zone (case c02): the candidates of the job
#                    are the four racks and the two zones
#              cnt   as csg without network topology of the job: its
#                    candidates are the racks, the zones, the region and the
#                    cluster, four tiers
#              c10   2 pods x 2 with minResources of 20 slots (case c10)
#              k13   2 SubGroups of 2 pods x 9, a rack each, without network
#                    topology of the job, with names as long as they can be:
#                    no rack holds a SubGroup, and the message, which names a
#                    SubGroup and four tiers twice, is about 1 kB long (K13)
#              cvj   a Volcano Job of 2 pods x 4 that select pool p; its
#                    controller copies the message into an event of the Job
#            Recorded: what the PodGroups, their events and the pods report
#            (K2, K5, K13); how often the PodGroups and the pods are written
#            from their creation and in 20 sessions or more of an unchanged
#            cluster, by a watch, and their metadata.resourceVersion before and
#            after these sessions (K3); the log and the metrics of these
#            sessions (K9, K10).
#            Then the extra occupant of n4 is deleted, so that rack-1 holds c01
#            by its resources and fails verification, while the reason of the
#            last rack by name stays (K4).
#   restart  only together with pending, before its jobs are deleted: the
#            scheduler pod is replaced; writes of the PodGroups and pods (K12)
#   wait     topology two (rack-0 = n1 n2, rack-1 = n3 n4), terminating pods
#            that are kept by a finalizer and ignore the signal:
#              c07a  n1 has a terminating pod of 4 and no room, n2 4 free: the
#                    job of 2 pods x 4 waits, no summary
#              c07b  n1 a terminating pod of 2 and no room, n2 4 free: what is
#                    released is not enough
#              c14   both racks full; a terminating pod of 4 slots on n1 and
#                    one of 8 on n3. c14a (1 pod x 4) can only wait, in either
#                    rack. c14b (2 pods x 2 that select nodes no rack has) is
#                    created after it and never placed. 20 sessions or more:
#                    writes of both PodGroups and their pods, the summaries of
#                    c14b and the rack c14a waits in, session by session (K15)
#   elastic  topology two, free 1=4 2=4. c06: 3 pods x 4 of which 2 are enough:
#            ready with a pod left (K6)
#   placed   topology quad, free 1=4 3=5 5=6 7=7; pool one is n3. Jobs the
#            search places: rhard (2 SubGroups of 2 pods x 2, a rack each, the
#            job in a zone), rsoft (the same, soft), rnone (the same without
#            network topology), rplain (2 pods x 2 in a rack), rsoftp (2 pods x
#            2, soft), rgang (2 pods x 2 without network topology that select
#            pool one: not placed by HyperNode). Recorded: the nodes, and the
#            lines "Selected hyperNode for job"
#   region   topology quad; PodGroup "anchor" (label app=inference) runs on n1
#            (zone-0); zone-0 is free, the nodes of zone-1 have 2 slots. c03: 2
#            pods x 4, hard in the region, required PodGroup anti-affinity at
#            the zone tier to app=inference (case c03, K14)
#   queue    topology quad, with the nodegroup plugin; the queue "team" can use
#            n4 .. n8. free 1=8 2=8 3=8 4=3 5=3 6=3. c04: 2 pods x 4 of the
#            queue team (case c04, K14)
#   launcher topology quad and the layout of pending after the extra occupant
#            was deleted (rack-1 has 4 and 4 slots free); pool l is n5. cbf: 2
#            pods x 4 that select pool p, as c01, and one pod without resource
#            requests that selects pool l (a launcher); the job needs all
#            three. The allocate action leaves pods without requests to the
#            backfill action, which gives the launcher a node in every
#            session; the job is not ready, so the pod stays Allocated in the
#            session and is not bound. Recorded: whether the message of the
#            PodGroup counts an Allocated task and holds the part "Search:"
#            (second pass of the code review: the rule that hides the part for
#            a job with Pipelined or Allocated tasks must not count tasks
#            without requests), 10 sessions or more. It runs last of the
#            scenarios with the usual actions (see launcher_scenario)
#   preempt  topology quad; the actions are "enqueue, allocate, gangpreempt"
#            and then "enqueue, allocate, preempt". Every worker is full: n1
#            and n2 by the two pods of vlow (low priority, preemptable; they
#            ignore the termination signal for 12 s), the others by occupants.
#              k11g  2 pods x 4, high priority, in a rack: gangpreempt
#              k11p  2 SubGroups of 1 pod x 4 without network topology, high
#                    priority, minResources 8 slots: preempt (which leaves out
#                    jobs with network topology)
#            Recorded: every state of the PodGroup of the preemptor and its
#            events: is "Search:" reported together with Pipelined tasks (K11)
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p5}"
label="$1"; scheduler_tag="$2"; arguments="$3"; plugin_arguments="$4"
out="${here}/results-${PHASE}/${label}"
cache="${CACHE:-off}"
verbosity="${VERBOSITY:-4}"
all_scenarios="pending restart placed region wait elastic queue launcher preempt"
# SCENARIOS selects the scenarios. With SCENARIOS_KEEP=1 what the label recorded
# before is kept (to run single scenarios again while developing the scripts).
scenarios="${SCENARIOS:-${all_scenarios}}"
want() { [[ " ${scenarios} " == *" $1 "* ]]; }
if [[ -z "${SCENARIOS_KEEP:-}" ]]; then rm -rf "${out}"; fi
# shellcheck source=lib.sh
source "${here}/lib.sh"
# How many sessions of an unchanged cluster are observed at least (K3, K15).
window="${WINDOW:-20}"
default_actions="${actions}"

log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}, group-topology-affinity arguments ${plugin_arguments}, cache ${cache}, verbosity ${verbosity}, scenarios: ${scenarios}"
delete_all_jobs
no_occupants
capacity

# --- helpers --------------------------------------------------------------------
current_instance=""
ensure_scheduler() {
    # ensure_scheduler <topology> [<note>]: the scheduler runs with the
    # topology, the actions and the extra plugin that are set; it is restarted
    # if it does not.
    local key="$1|${actions}|${extra_plugin}"
    if [[ "${current_instance}" == "${key}" ]]; then return; fi
    delete_all_jobs
    topology "$1"
    scheduler "${arguments}" "${2:-}"
    current_instance="${key}"
}
begin() {
    # begin <scenario>: empties what the scenario recorded before.
    log "$1"
    rm -f "${out}/$1.txt" "${out}/$1"-*
}
start_watches() {
    # start_watches <prefix>: writes a line "<name> <resourceVersion>" to
    # <prefix>.podgroups.watch for the first state of every PodGroup of the
    # namespace and for every later update of it, and to <prefix>.pods.watch
    # for the pods of the jobs.
    : > "$1.podgroups.watch"; : > "$1.pods.watch"
    kubectl get podgroup --watch -o jsonpath='{.metadata.name} {.metadata.resourceVersion}{"\n"}' > "$1.podgroups.watch" 2>/dev/null &
    watch_pids+=($!)
    kubectl get pods -l vc015/job --watch -o jsonpath='{.metadata.name} {.metadata.resourceVersion}{"\n"}' > "$1.pods.watch" 2>/dev/null &
    watch_pids+=($!)
    sleep 2
}
position() { wc -l < "$1"; }
writes() {
    # writes <watch file> <pattern of the names> [<position> [<position>]]: the
    # updates of the objects: the lines between the positions, or else all
    # lines but the first one of every object.
    if [[ -n "${2:-}" && -n "${3:-}" ]]; then
        sed -n "$(( $3 + 1 )),${4:-\$}p" "$1" | { grep -cE "^$2 " || true; }
    else
        awk -v pattern="^$2\$" '$1 ~ pattern { n++; if (!seen[$1]++) objects++ } END { print n - objects + 0 }' "$1"
    fi
}
pod_pattern() {
    # pod_pattern <id>: the pattern of the names of the pods of the job.
    local name; name="$(podgroup_of "$1")"
    if [[ "$1" == cvj ]]; then echo "cvj-w-[0-9]+"; else echo "${name}-[a-z]+-[0-9]+"; fi
}
unschedulable_events() {
    # unschedulable_events <id>: "<event objects>/<sum of their counts>" of the
    # Unschedulable events of the PodGroup of the job.
    job_events "$1" | jq -rs '[.[] | select(.kind == "PodGroup" and .reason == "Unschedulable")] | (length | tostring) + "/" + (map(.count) | add // 0 | tostring)'
}
event_matches() {
    # event_matches <id>: whether an Unschedulable event of the PodGroup has
    # the message of its Unschedulable condition: yes, no, or none without
    # such a condition.
    local message; message="$(unschedulable_message "$1" | no_uid | aliased)"
    if [[ -z "${message}" ]]; then echo none; return; fi
    if [[ "$(job_events "$1" | jq -rs --arg message "${message}" '[.[] | select(.kind == "PodGroup" and .reason == "Unschedulable" and .message == $message)] | length')" -gt 0 ]]; then echo yes; else echo no; fi
}
summaries() {
    # summaries <search log>: "<sessions>x<summary>|..." of the summaries the
    # scheduler logged (verbosity 4), or "none".
    local value
    value="$(sed -n 's/^s[0-9]* none //p' "$1" | sort | uniq -c | awk '{ n = $1; $1 = ""; sub(/^ /, ""); gsub(/ /, "_"); printf "%s%dx%s", (NR > 1 ? "|" : ""), n, $0 }')"
    echo "${value:-none}"
}
record_text() {
    # record_text <file> <id> <mark> [<mark>]: appends what the job reports to
    # <file>.txt (one record), <file>-reported.txt (the conditions of the
    # PodGroup and of the pods) and <file>-events.txt (the events, without
    # their counts), and what the scheduler logged about its search to
    # <file>-search.log.
    local file="$1" id="$2" since="$3" until="${4:-}" tmp message last
    tmp="${out}/${file}.search.tmp"
    search_log "${id}" "${since}" ${until:+"${until}"} > "${tmp}"
    message="$(unschedulable_message "${id}")"
    echo "${id} $(placement "${id}") unschedulable-condition=$([[ -n "${message}" ]] && echo yes || echo no) search=$(search_of <<<"${message}" | encoded)" \
        "message-bytes=$(printf '%s' "${message}" | wc -c) event-of-the-message=$(event_matches "${id}") unschedulable-events=$(unschedulable_events "${id}")" \
        "sessions=$(sessions "${since}" ${until:+"${until}"}) searched-sessions=$(awk '$2 == "trial" || $2 == "none" || $2 == "selected" || $2 == "round" { print $1 }' "${tmp}" | sort -u | wc -l)" \
        "skipped-sessions=$(awk '$2 == "skipped" { print $1 }' "${tmp}" | sort -u | wc -l) selected-lines=$(grep -c '^s[0-9]* selected ' "${tmp}" || true)" \
        "log-summaries=$(summaries "${tmp}")" | tee -a "${out}/${file}.txt"
    { echo "# ${id}"; reported "${id}"; } >> "${out}/${file}-reported.txt"
    # Not the events of the kubelet and of the binding of a pod, which name nodes and times.
    { echo "# ${id}"; job_events "${id}" | jq -c 'select(.kind != "Pod" or .reason == "FailedScheduling") | del(.count)' | sort -u; } >> "${out}/${file}-events.txt"
    { echo "# ${id}: events, <kind> <name> <reason>: <event objects>, sum of their counts"; job_events "${id}" | jq -rs 'map({key: (.kind + " " + (.name | if length > 40 then .[0:40] + "..." else . end) + " " + .reason), count}) | group_by(.key)[] | "    " + .[0].key + ": " + (length | tostring) + " events, count " + (map(.count) | add | tostring)'; } >> "${out}/${file}-event-counts.txt"
    {
        echo "# ${id}: the first two sessions and the last one of $(sessions "${since}" ${until:+"${until}"})"
        last="$(awk 'END { print $1 }' "${tmp}")"
        { grep -E "^(s1|s2|${last:-s0}) " "${tmp}" || echo "(nothing was logged for the job)"; } | cut -c1-600
    } >> "${out}/${file}-search.log"
    rm -f "${tmp}"
}
window_marks() {
    # window_marks: waits for ${window} whole sessions or more and prints the
    # marks of the first and the last of them.
    local start end
    start="$(mark)"
    wait_sessions "${start}" $(( window + 2 ))
    end="$(mark)"
    whole_sessions "${start}" "${end}"
}
log_volume() {
    # log_volume <mark> <mark>: what the scheduler logged in that part of its
    # log, per session: lines, bytes, and the lines of the decision record.
    local n; n="$(sessions "$1" "$2")"
    scheduler_logs "$1" "$2" | awk -v n="${n}" -v selected="${selected_line}" -v none="${not_found_line}" -v job="${job_table_line}" -v subjob="${subjob_table_line}" '
        { lines++; bytes += length($0) + 1 }
        index($0, selected) { s++ } index($0, none) { f++ } index($0, job) { j++ } index($0, subjob) { u++ }
        END { if (n == 0) n = 1; printf "sessions=%d log-lines-per-session=%.1f log-bytes-per-session=%.0f selected-per-session=%.2f not-found-per-session=%.2f job-tables-per-session=%.2f subjob-tables-per-session=%.2f\n", n, lines / n, bytes / n, s / n, f / n, j / n, u / n }'
}

# --- jobs that no HyperNode holds, pending together ----------------------------------
k13_name="k13-a-job-with-subgroups-and-with-a-name-that-is-as-long-as-the-name-of-a-pod-group-can-be-so-that-the-message-of-its-pod-group-is-about-one-kilobyte-long-and-the-event-of-the-pod-group-has-to-hold-all-of-it-0123456789-0123456789-0123456789-01234567"
k13_policy="the-policy-of-the-workers-of-the-job-with-the-long-name-which-has-a-long-name-as-well-so-that-the-name-of-a-subgroup-of-the-job-adds-what-the-message-lacks-to-be-longer-than-one-kilobyte-0123456789-0123456789"
pending_jobs="c01 c00 cfit csg cnt c10 k13 cvj"
if want pending; then
    ensure_scheduler quad
    begin pending
    { pools "p=n1 n2 n7 n8"; taints n7 n8; free 1=3 2=3 3=4 4=4 5=8 6=8 7=8 8=8; extra n4:1; } | tee "${out}/pending-setup.txt"
    start_watches "${out}/pending"
    created="$(mark)"
    decisions_created="$(decisions)"
    submit name=c01 mode=hard tier=1 pod=p:-:0:4:p pod=p:-:0:4:p
    submit name=c00 mode=hard tier=1 pod=p:-:0:6 pod=p:-:0:6 pod=p:-:0:6
    submit name=cfit mode=hard tier=1 pod=p:-:0:5 pod=p:-:0:5 pod=p:-:0:5
    submit name=csg mode=hard tier=2 policy=w:1:2:2 pod=a:w:0:4:p pod=a:w:0:4:p pod=b:w:1:4:p pod=b:w:1:4:p
    submit name=c10 mode=hard tier=1 minslots=20 pod=p:-:0:2 pod=p:-:0:2
    submit name=cnt policy=w:1:2:2 pod=a:w:0:4:p pod=a:w:0:4:p pod=b:w:1:4:p pod=b:w:1:4:p
    submit id=k13 name="${k13_name}" policy="${k13_policy}:1:2:2:k13w" pod=a:k13w:0:9 pod=a:k13w:0:9 pod=b:k13w:1:9 pod=b:k13w:1:9 2>/dev/null
    submit_vcjob name=cvj replicas=2 slots=4 mode=hard tier=1 pool=p
    # The controller creates the pods of the Volcano Job; the jobs are seen,
    # enqueued and searched a few times before the sessions that are counted.
    wait_pods cvj 2
    sleep 10
    for job in ${pending_jobs}; do reported "${job}"; done > "${out}/pending.before.tmp"
    versions() {
        # versions <id>: metadata.resourceVersion of the PodGroup of the job and of its pods.
        echo "$(kubectl get podgroup "$(podgroup_of "$1")" -o jsonpath='{.metadata.resourceVersion}')/$(kubectl get pods -l "vc015/job=$1" --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.resourceVersion},{end}')"
    }
    for job in ${pending_jobs}; do echo "${job} $(versions "${job}")"; done > "${out}/pending.versions.tmp"
    groups_before="$(position "${out}/pending.podgroups.watch")"; pods_before="$(position "${out}/pending.pods.watch")"
    decisions_before="$(decisions)"
    read -r from until <<<"$(window_marks)"
    groups_after="$(position "${out}/pending.podgroups.watch")"; pods_after="$(position "${out}/pending.pods.watch")"
    decisions_after="$(decisions)"
    for job in ${pending_jobs}; do reported "${job}"; done > "${out}/pending.after.tmp"
    echo "window $(log_volume "${from}" "${until}") reports-unchanged=$(cmp -s "${out}/pending.before.tmp" "${out}/pending.after.tmp" && echo yes || echo NO)" \
        "decisions-at-creation=${decisions_created} decisions-before=${decisions_before} decisions-after=${decisions_after}" | tee "${out}/pending-window.txt"
    for job in ${pending_jobs}; do
        group="$(podgroup_of "${job}")"; pods="$(pod_pattern "${job}")"
        echo "${job} sessions=$(sessions "${from}" "${until}")" \
            "podgroup-writes=$(writes "${out}/pending.podgroups.watch" "${group}") podgroup-writes-in-the-window=$(writes "${out}/pending.podgroups.watch" "${group}" "${groups_before}" "${groups_after}")" \
            "pod-writes=$(writes "${out}/pending.pods.watch" "${pods}") pod-writes-in-the-window=$(writes "${out}/pending.pods.watch" "${pods}" "${pods_before}" "${pods_after}")" \
            "resource-versions-before=$(awk -v job="${job}" '$1 == job { print $2 }' "${out}/pending.versions.tmp") resource-versions-after=$(versions "${job}")" | tee -a "${out}/pending-writes.txt"
        record_text pending "${job}" "${from}" "${until}"
    done
    {
        echo "# cvj: events of the Volcano Job"
        job_events cvj | jq -c 'select(.kind == "Job") | del(.count)' | sort -u
    } > "${out}/pending-vcjob-events.txt"
    echo "cvj job-events-pending=$(job_events cvj | jq -rs '[.[] | select(.kind == "Job" and .reason == "PodGroupPending")] | length')" \
        "with-the-summary=$(job_events cvj | jq -rs '[.[] | select(.kind == "Job" and .reason == "PodGroupPending" and (.message | contains("; Search: ")))] | length')" \
        "with-the-message-of-the-podgroup=$(message="$(unschedulable_message cvj | no_uid | aliased)"; job_events cvj | jq -rs --arg message "${message}" '[.[] | select(.kind == "Job" and .reason == "PodGroupPending" and (.message | endswith(", reason: " + $message)))] | length')" |
        tee "${out}/pending-vcjob.txt"
    {
        echo "# k13: the message of the Unschedulable condition of the PodGroup ($(unschedulable_message k13 | tr -d '\n' | wc -c) bytes) and of its Unschedulable events"
        unschedulable_message k13 | no_uid | aliased | sed 's/^/condition: /'
        job_events k13 | jq -r 'select(.kind == "PodGroup" and .reason == "Unschedulable") | "event (" + (.message | utf8bytelength | tostring) + " bytes): " + .message'
    } > "${out}/pending-k13.txt"
    rm -f "${out}/pending.before.tmp" "${out}/pending.after.tmp" "${out}/pending.versions.tmp"

    # K4: rack-1 comes to hold c01 by its resources; the last rack by name is untouched.
    log "pending: the extra occupant of n4 is deleted"
    groups_before="$(position "${out}/pending.podgroups.watch")"; pods_before="$(position "${out}/pending.pods.watch")"
    for job in ${pending_jobs}; do echo "${job} $(unschedulable_message "${job}" | search_of | encoded)"; done > "${out}/pending.k4.tmp"
    since="$(mark)"
    release_extra n4
    wait_sessions "${since}" 10
    for job in ${pending_jobs}; do
        group="$(podgroup_of "${job}")"; pods="$(pod_pattern "${job}")"
        echo "${job} podgroup-writes=$(writes "${out}/pending.podgroups.watch" "${group}" "${groups_before}") pod-writes=$(writes "${out}/pending.pods.watch" "${pods}" "${pods_before}")" \
            "search-before=$(awk -v job="${job}" '$1 == job { print $2 }' "${out}/pending.k4.tmp") search-after=$(unschedulable_message "${job}" | search_of | encoded)" | tee -a "${out}/pending-k4.txt"
        { echo "# ${job} after the extra occupant of n4 was deleted"; reported "${job}"; } >> "${out}/pending-k4-reported.txt"
    done
    rm -f "${out}/pending.k4.tmp"

    if want restart; then
        # K12: the scheduler pod is replaced while the jobs are pending.
        log "restart"
        rm -f "${out}/restart.txt" "${out}/restart"-*
        groups_before="$(position "${out}/pending.podgroups.watch")"; pods_before="$(position "${out}/pending.pods.watch")"
        scheduler "${arguments}" "restarted with the jobs of the scenario pending"
        wait_sessions 0 12
        for job in ${pending_jobs}; do
            group="$(podgroup_of "${job}")"; pods="$(pod_pattern "${job}")"
            echo "${job} sessions=$(sessions 0) podgroup-writes=$(writes "${out}/pending.podgroups.watch" "${group}" "${groups_before}") pod-writes=$(writes "${out}/pending.pods.watch" "${pods}" "${pods_before}")" \
                "search=$(unschedulable_message "${job}" | search_of | encoded)" | tee -a "${out}/restart.txt"
            { echo "# ${job} after the scheduler was restarted"; reported "${job}"; } >> "${out}/restart-reported.txt"
        done
    fi
    stop_watches
    rm -f "${out}/pending.podgroups.watch" "${out}/pending.pods.watch"
    delete_job ${pending_jobs}
    taints
fi

# --- jobs that the search places -----------------------------------------------------
if want placed; then
    ensure_scheduler quad
    begin placed
    { pools "one=n3"; free 1=4 3=5 5=6 7=7; } | tee "${out}/placed-setup.txt"
    place() {
        # place <id> <pods> <arguments of job>...
        local id="$1" pods="$2" since seconds tmp="${out}/placed.search.tmp"; shift 2
        since="$(mark)"
        submit "name=${id}" "$@"
        seconds="$(wait_running "${id}" "${pods}" 30)"
        # The phase of the PodGroup and the annotation follow the pods.
        sleep 3
        search_log "${id}" "${since}" > "${tmp}"
        echo "${id} seconds=${seconds} $(placement "${id}") selected-lines=$(grep -c '^s[0-9]* selected ' "${tmp}" || true)" \
            "summary-lines=$(grep -c '^s[0-9]* none ' "${tmp}" || true) selected=$(awk '$2 == "selected" { $1 = $2 = ""; sub(/^ +/, ""); gsub(/ /, ";"); print; exit }' "${tmp}" | grep . || echo -)" \
            "unschedulable-condition=$([[ -n "$(unschedulable_message "${id}")" ]] && echo yes || echo no)" | tee -a "${out}/placed.txt"
        { echo "# ${id}"; { grep -E ' (selected|none) ' "${tmp}" || echo "(no line of the decision record)"; } | cut -c1-500; } >> "${out}/placed-search.log"
        { echo "# ${id}: the line of the scheduler"; scheduler_logs "${since}" | { grep -F "${selected_line}" || true; } | { grep -F "job=\"default/${id}\"" || true; } | strip_log | aliased | cut -c1-900; } >> "${out}/placed-lines.log"
        rm -f "${tmp}"
        delete_job "${id}"
    }
    subgroups=(policy=w:1:2:2 pod=s:w:0:2 pod=s:w:0:2 pod=t:w:1:2 pod=t:w:1:2)
    place rhard 4 mode=hard tier=2 "${subgroups[@]}"
    place rsoft 4 mode=soft tier=1 "${subgroups[@]}"
    place rnone 4 "${subgroups[@]}"
    place rplain 2 mode=hard tier=1 pod=s:-:0:2 pod=s:-:0:2
    place rsoftp 2 mode=soft tier=1 pod=s:-:0:2 pod=s:-:0:2
    place rgang 2 pod=s:-:0:2:one pod=s:-:0:2:one
fi

# --- the usable region (case c03) ----------------------------------------------------
if want region; then
    ensure_scheduler quad
    begin region
    { pools "a1=n1"; free 1=8 2=8 3=8 4=8 5=2 6=2 7=2 8=2; } | tee "${out}/region-setup.txt"
    submit name=anchor app=inference pod=p:-:0:1:a1
    echo "anchor: $(wait_running anchor 1 30) s, $(placement anchor)" | tee -a "${out}/region-setup.txt"
    sleep 3
    since="$(mark)"
    submit name=c03 mode=hard tier=3 avoid=inference pod=p:-:0:4 pod=p:-:0:4
    sleep 6
    wait_sessions "${since}" 10
    record_text region c03 "${since}"
    delete_job c03 anchor
fi

# --- jobs that wait, and jobs behind them ---------------------------------------------
if want wait; then
    ensure_scheduler two
    begin wait
    waiting() {
        # waiting <id> <arguments of job>...: the job, 8 sessions or more after it was created.
        local id="$1" since; shift
        since="$(mark)"
        submit "name=${id}" "$@"
        sleep 6
        wait_sessions "${since}" 10
        record_text wait "${id}" "${since}"
        delete_job "${id}"
    }
    { echo "# c07a"; free 1=4 2=4; terminating n1:4; } | tee -a "${out}/wait-setup.txt"
    waiting c07a mode=hard tier=1 pod=p:-:0:4 pod=p:-:0:4
    remove_terminating
    { echo "# c07b"; free 1=2 2=4; terminating n1:2; } | tee -a "${out}/wait-setup.txt"
    waiting c07b mode=hard tier=1 pod=p:-:0:4 pod=p:-:0:4
    remove_terminating

    # K15, case c14: a job behind a job that can only wait.
    { echo "# c14"; free 1=4 3=8; terminating n1:4 n3:8; } | tee -a "${out}/wait-setup.txt"
    start_watches "${out}/wait"
    submit name=c14a mode=hard tier=1 pod=p:-:0:4
    # The scheduler orders jobs of one priority by their creation time, in seconds.
    sleep 2
    submit name=c14b mode=hard tier=1 pod=p:-:0:2:x pod=p:-:0:2:x
    sleep 10
    groups_before="$(position "${out}/wait.podgroups.watch")"; pods_before="$(position "${out}/wait.pods.watch")"
    read -r from until <<<"$(window_marks)"
    groups_after="$(position "${out}/wait.podgroups.watch")"; pods_after="$(position "${out}/wait.pods.watch")"
    search_log c14a "${from}" "${until}" > "${out}/wait.c14a.tmp"
    search_log c14b "${from}" "${until}" > "${out}/wait.c14b.tmp"
    n="$(sessions "${from}" "${until}")"
    # Session by session: the rack c14a waits in (0, 1, or - when it was not
    # placed), and the summary of c14b: A = a rack is skipped by resources, B =
    # both racks fail verification, - = no summary (none is logged without the
    # argument, and none for a job the cache leaves out).
    racks="$(awk -v n="${n}" '$2 == "placed" { s = substr($1, 2) + 0; sub(/^rack-/, "", $3); rack[s] = $3 } END { for (i = 1; i <= n; i++) printf "%s", (i in rack ? rack[i] : "-"); printf "\n" }' "${out}/wait.c14a.tmp")"
    letters="$(awk -v n="${n}" '$2 == "none" { s = substr($1, 2) + 0; letter[s] = ($0 ~ /skipped by resources/ ? "A" : ($0 ~ /: 2 failed verification$/ ? "B" : "?")) } END { for (i = 1; i <= n; i++) printf "%s", (i in letter ? letter[i] : "-"); printf "\n" }' "${out}/wait.c14b.tmp")"
    first="$(scheduler_logs "${from}" "${until}" | awk '/Open Session/ { session++; seen = 0; next } session && !seen && /job="default\/c14[ab]"/ { seen = 1; if ($0 ~ /job="default\/c14a"/) a++ } END { print a + 0 }')"
    for job in c14a c14b; do
        pods="$(pod_pattern "${job}")"
        echo "${job} sessions=${n}" \
            "podgroup-writes=$(writes "${out}/wait.podgroups.watch" "${job}") podgroup-writes-in-the-window=$(writes "${out}/wait.podgroups.watch" "${job}" "${groups_before}" "${groups_after}")" \
            "pod-writes=$(writes "${out}/wait.pods.watch" "${pods}") pod-writes-in-the-window=$(writes "${out}/wait.pods.watch" "${pods}" "${pods_before}" "${pods_after}")" \
            "racks-of-c14a=${racks} changes-of-rack=$(awk '{ n = 0; for (i = 2; i <= length($0); i++) if (substr($0, i, 1) != substr($0, i - 1, 1)) n++; print n }' <<<"${racks}")" \
            "summaries-of-c14b=${letters} changes-of-summary=$(awk '{ n = 0; for (i = 2; i <= length($0); i++) if (substr($0, i, 1) != substr($0, i - 1, 1)) n++; print n }' <<<"${letters}")" \
            "sessions-with-c14a-first=${first}" | tee -a "${out}/wait-c14.txt"
        record_text wait "${job}" "${from}" "${until}"
    done
    {
        echo "# c14b: the Unschedulable condition of the PodGroup, sampled every second for 12 s (distinct messages)"
        for _ in $(seq 1 12); do unschedulable_message c14b; sleep 1; done | sort | uniq -c
    } > "${out}/wait-c14-samples.txt"
    stop_watches
    rm -f "${out}"/wait.*.tmp "${out}/wait.podgroups.watch" "${out}/wait.pods.watch"
    delete_job c14a c14b
    remove_terminating
fi

# --- an elastic job that is ready with a pod left ------------------------------------
if want elastic; then
    ensure_scheduler two
    begin elastic
    free 1=4 2=4 | tee "${out}/elastic-setup.txt"
    since="$(mark)"
    submit name=c06 min=2 mode=hard tier=1 pod=p:-:0:4 pod=p:-:0:4 pod=p:-:0:4
    seconds="$(wait_running c06 2 30)"
    sleep 4
    events_first="$(unschedulable_events c06)"
    # The pod that is left is searched for in every session.
    sleep 12
    ready="$(job_events c06 | jq -rs '[.[] | select(.kind == "PodGroup" and .reason == "Unschedulable" and (.message | contains("pod group is ready")))]')"
    echo "c06 seconds=${seconds} unschedulable-events-after-4s=${events_first} unschedulable-events-after-16s=$(unschedulable_events c06)" \
        "events-of-the-ready-job=$(jq -r 'length' <<<"${ready}") their-count=$(jq -r 'map(.count) | add // 0' <<<"${ready}")" \
        "search-of-the-ready-job=$(jq -r '.[0].message // ""' <<<"${ready}" | search_of | encoded)" | tee "${out}/elastic-c06.txt"
    record_text elastic c06 "${since}"
    delete_job c06
fi

# --- a queue that is limited to some nodes (case c04) --------------------------------
if want queue; then
    extra_plugin=nodegroup
    ensure_scheduler quad
    begin queue
    team_queue
    { node_groups n4=team n5=team n6=team n7=team n8=team; free 1=8 2=8 3=8 4=3 5=3 6=3; } | tee "${out}/queue-setup.txt"
    since="$(mark)"
    submit name=c04 queue=team mode=hard tier=1 pod=p:-:0:4 pod=p:-:0:4
    sleep 6
    wait_sessions "${since}" 10
    record_text queue c04 "${since}"
    delete_job c04
    node_groups
    extra_plugin=""
fi

# --- a job with a pod without resource requests, which backfill gives a node ----------
# The scenario was added after the last cluster this verification could try
# its scripts on (second pass of the code review), so it runs last of the
# scenarios with the usual actions, and a command of it that fails does not
# end the script: what it could not record is then missing from its records.
launcher_scenario() {
    ensure_scheduler quad
    begin launcher
    { pools "p=n1 n2 n7 n8" "l=n5"; taints n7 n8; free 1=3 2=3 3=4 4=4 5=8 6=8 7=8 8=8; } | tee "${out}/launcher-setup.txt"
    start_watches "${out}/launcher"
    submit name=cbf mode=hard tier=1 pod=p:-:0:4:p pod=p:-:0:4:p pod=l:-:0:0:l
    sleep 8
    groups_before="$(position "${out}/launcher.podgroups.watch")"; pods_before="$(position "${out}/launcher.pods.watch")"
    start="$(mark)"
    wait_sessions "${start}" 12
    read -r from until <<<"$(whole_sessions "${start}" "$(mark)")"
    groups_after="$(position "${out}/launcher.podgroups.watch")"; pods_after="$(position "${out}/launcher.pods.watch")"
    message="$(unschedulable_message cbf)"
    # What the backfill action logs when it gives a pod a node (verbosity 3).
    scheduler_logs "${from}" "${until}" | { grep -F 'Binding Task <default/cbf-l-0> to node' || true; } > "${out}/launcher.backfill.tmp"
    echo "cbf sessions=$(sessions "${from}" "${until}") allocated-in-the-message=$(grep -cE '[0-9]+ Allocated' <<<"${message}" || true)" \
        "backfill-gave-the-launcher-a-node=$(grep -c . "${out}/launcher.backfill.tmp" || true) on=$(sed -E 's/.*to node <([^>]*)>.*/\1/' "${out}/launcher.backfill.tmp" | sort -u | aliased | tr -d '<>' | paste -sd, - | grep . || echo -)" \
        "launcher-phase=$(kubectl get pod cbf-l-0 -o jsonpath='{.status.phase}') launcher-node=$(alias_of "$(kubectl get pod cbf-l-0 -o jsonpath='{.spec.nodeName}')")" \
        "podgroup-writes=$(writes "${out}/launcher.podgroups.watch" cbf) podgroup-writes-in-the-window=$(writes "${out}/launcher.podgroups.watch" cbf "${groups_before}" "${groups_after}")" \
        "pod-writes=$(writes "${out}/launcher.pods.watch" 'cbf-[a-z]+-[0-9]+') pod-writes-in-the-window=$(writes "${out}/launcher.pods.watch" 'cbf-[a-z]+-[0-9]+' "${pods_before}" "${pods_after}")" \
        "launcher-writes-in-the-window=$(writes "${out}/launcher.pods.watch" cbf-l-0 "${pods_before}" "${pods_after}")" | tee "${out}/launcher-state.txt"
    record_text launcher cbf "${from}" "${until}"
    stop_watches
    rm -f "${out}/launcher.podgroups.watch" "${out}/launcher.pods.watch" "${out}/launcher.backfill.tmp"
    delete_job cbf
    taints
}
if want launcher; then
    launcher_scenario || log "launcher: a command of the scenario failed"
fi

# --- a later action of the session pipelines the job (K11) ----------------------------
if want preempt; then
    begin preempt
    priority_classes
    preemption() {
        # preemption <variant> <id> <arguments of job>...
        local variant="$1" id="$2" since seconds watch states; shift 2
        { echo "# ${variant}"; pools "v=n1 n2"; free 1=8 2=8; } | tee -a "${out}/preempt-setup.txt"
        submit name=vlow prio=vc015-low preemptable=1 stubborn=12 pod=v:-:0:8:v pod=v:-:0:8:v
        echo "vlow: $(wait_running vlow 2 60) s, $(placement vlow)" | tee -a "${out}/preempt-setup.txt"
        sleep 3
        states="${out}/preempt-${id}-states.json"
        kubectl get podgroup --watch --field-selector "metadata.name=${id}" -o json > "${states}.tmp" 2>/dev/null &
        watch=$!; watch_pids+=("${watch}")
        sleep 1
        since="$(mark)"
        submit "name=${id}" prio=vc015-high "$@"
        seconds="$(wait_running "${id}" 2 90)"
        sleep 4
        stop_watches
        # Every state of the PodGroup that the watch saw: phase, and the message of its Unschedulable condition.
        # The watch is stopped while it writes, so its last object can be cut off.
        { jq -c '{version: .metadata.resourceVersion, phase: (.status.phase // ""), unschedulable: ([.status.conditions[]? | select(.type == "Unschedulable") | .message][0] // "")}' "${states}.tmp" 2>/dev/null || true; } | aliased | awk '!seen[$0]++' > "${states}"
        rm -f "${states}.tmp"
        jq -r '.unschedulable' "${states}" | { grep . || true; } | awk '!seen[$0]++' > "${out}/preempt-${id}-messages.txt"
        job_events "${id}" | jq -c 'select(.kind == "PodGroup")' > "${out}/preempt-${id}-events.txt"
        {
            cat "${out}/preempt-${id}-messages.txt"
            jq -r '.message' "${out}/preempt-${id}-events.txt"
        } | awk '!seen[$0]++' > "${out}/preempt.all.tmp"
        search_log "${id}" "${since}" > "${out}/preempt.search.tmp"
        echo "${id} variant=${variant} seconds=${seconds} $(placement "${id}") victims-running=$(running_pods vlow)/$(all_pods vlow)" \
            "states=$(grep -c . "${states}" || true) messages=$(grep -c . "${out}/preempt.all.tmp" || true)" \
            "messages-with-pipelined=$(grep -cE '[0-9]+ Pipelined' "${out}/preempt.all.tmp" || true)" \
            "messages-with-search=$(grep -c '; Search: ' "${out}/preempt.all.tmp" || true)" \
            "messages-with-pipelined-and-search=$(grep -E '[0-9]+ Pipelined' "${out}/preempt.all.tmp" | grep -c '; Search: ' || true)" \
            "messages-with-pipelined-and-exists=$(grep -E '[0-9]+ Pipelined' "${out}/preempt.all.tmp" | grep -c '; Search: no placement exists' || true)" \
            "search-without-pipelined=$({ grep -vE '[0-9]+ Pipelined' "${out}/preempt.all.tmp" || true; } | search_of_each | sort -u | paste -sd'|' - | grep . || echo none)" \
            "evictions=$(scheduler_logs "${since}" | grep -c 'Evicting pod default/vlow' || true)" \
            "selected-lines=$(grep -c '^s[0-9]* selected ' "${out}/preempt.search.tmp" || true) log-summaries=$(summaries "${out}/preempt.search.tmp")" | tee -a "${out}/preempt.txt"
        {
            echo "# ${id} (${variant}): what the scheduler logged about the job and the victims (40 lines at most)"
            scheduler_logs "${since}" | { grep -E "default/${id}|vlow" || true; } | { grep -E "${selected_line}|${not_found_line}|preempt|Preempt|Evict|evict|pipeline|Pipeline" || true; } | strip_log | aliased | no_uid | cut -c1-420 | awk '{ line = $0; sub(/^[0-9:.]+ /, "", line); if (!seen[line]++) print }' | sed -n '1,40p'
        } >> "${out}/preempt-scheduler.log"
        { echo "# ${id} (${variant})"; reported "${id}"; } >> "${out}/preempt-reported.txt"
        rm -f "${out}/preempt.all.tmp" "${out}/preempt.search.tmp"
        delete_job "${id}" vlow
    }
    search_of_each() { local line; while IFS= read -r line; do search_of <<<"${line}" | encoded; done; }
    actions="enqueue, allocate, gangpreempt"
    ensure_scheduler quad "gangpreempt"
    preemption gangpreempt k11g mode=hard tier=1 pod=p:-:0:4 pod=p:-:0:4
    actions="enqueue, allocate, preempt"
    ensure_scheduler quad "preempt"
    preemption preempt k11p minslots=8 policy=w:-:1:2 pod=a:w:0:4 pod=b:w:1:4
    actions="${default_actions}"
fi

finish_instance
delete_all_jobs
no_occupants >/dev/null
capacity
log "done: ${out}"
