#!/usr/bin/env bash
# Usage: PHASE=p5 toggle.sh <label> <image tag of P5> <image tag of the commit before P5> <image tag of the unmodified scheduler>
#
# Turns hyperNodeDecisionRecordEnable off and on through the scheduler
# ConfigMap only, without restarting the scheduler, while jobs are pending
# (K7), gives it a value that is no boolean (K1), and then rolls the image of
# the scheduler back to the commit before P5 and to the unmodified scheduler
# with the key left in the ConfigMap (K8). The other allocate arguments are
# deterministicTieBreakEnable, hyperNodeRankVerifyEnable and
# hyperNodeFitBoundEnable throughout.
#
# Topology quad and the layout of the scenario pending of run.sh: rack-0 (n1,
# n2) has 3 and 3 slots free, rack-1 (n3, n4) 4 and 3 (an occupant and an extra
# one of 1 slot on n4), rack-2 and rack-3 are free; pool p is rack-0 and
# rack-3, pool q is rack-1; rack-3 is tainted.
#
#   tp1   2 pods x 4 that select pool p, in a rack (the job c01 of run.sh):
#         pending, "no placement found, 2 failed verification, 2 skipped by resources"
#   tp2   3 pods x 6 in a rack (the job c00): pending, "no placement exists"
#   tsch  2 pods x 4 that select pool q, in a rack: pending with a summary,
#         until the extra occupant of n4 is deleted in step 1; then it runs in
#         rack-1, and its PodGroup keeps the Unschedulable condition it had
#
#   1   the argument on (after a restart); the extra occupant is deleted, tsch runs
#   2   the argument removed, ConfigMap only
#   3   the argument on, ConfigMap only
#   4   the argument "maybe" (no boolean), ConfigMap only
#   5   the argument on, ConfigMap only
#   6   the image of the commit before P5, the ConfigMap as it is (a new scheduler pod)
#   7   the unmodified image, the ConfigMap as it is (a new scheduler pod)
#
# After every step: how long the scheduler took to read the change, its pod
# (name, UID and restart count must not change from step 1 to step 5), the
# summary in the Unschedulable condition of every PodGroup, how often the
# PodGroups and the pods were written since the step began, the sessions and
# the warnings about the argument since the scheduler read the change, the
# warning and error lines that name the key, the lines in which the scheduler
# prints its configuration at its start and that name the key, error lines,
# and what the metrics of the record count (twice, 6 s apart).
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p5}"
label="$1"; scheduler_tag="$2"; before_tag="$3"; base_tag="$4"
out="${here}/results-${PHASE}/${label}"
rm -rf "${out}"
others='"deterministicTieBreakEnable": true, "hyperNodeRankVerifyEnable": true, "hyperNodeFitBoundEnable": true'
on="{${others}, \"hyperNodeDecisionRecordEnable\": true}"
off="{${others}}"
notbool="{${others}, \"hyperNodeDecisionRecordEnable\": \"maybe\"}"
arguments="${on}"; plugin_arguments='{}'
# shellcheck source=lib.sh
source "${here}/lib.sh"
: > "${out}/toggle.txt"
say() { echo "$*" | tee -a "${out}/toggle.txt"; }
jobs_of_toggle="tp1 tp2 tsch"

wait_for() {
    # wait_for <mark> <pattern>: seconds until the scheduler logs the pattern.
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 150); do
        # Not "grep -q": it ends at the first match, the writer of the pipe is
        # killed by SIGPIPE, and with pipefail the pipeline then counts as failed.
        if [[ "$(scheduler_logs "$1" | grep -cE "$2" || true)" -gt 0 ]]; then echo "$(( $(date +%s) - t0 ))"; return 0; fi
        sleep 2
    done
    echo "timeout"; return 1
}
position() { wc -l < "$1"; }
writes_since() {
    # writes_since <watch file> <pattern of the names> <position>
    sed -n "$(( $3 + 1 )),\$p" "$1" | { grep -cE "^$2 " || true; }
}
groups_at=0; pods_at=0
begin_step() { groups_at="$(position "${out}/toggle.podgroups.watch")"; pods_at="$(position "${out}/toggle.pods.watch")"; }
state() {
    # state <step> <description> <mark> [<mark>]: what the PodGroups report,
    # what was written since the step began (begin_step), and what the
    # scheduler logged since the first mark; the sessions and the warnings are
    # counted from the second mark, the moment the scheduler had read the
    # change (the first one unless given).
    local step="$1" description="$2" since="$3" read="${4:-$3}" job line="" first second
    for job in ${jobs_of_toggle}; do
        line+=" | ${job}: $(placement "${job}" | sed -E 's/ on=[^ ]*//; s/ annotation=[^ ]*//') search=$(unschedulable_message "${job}" | search_of | encoded)"
        line+=" podgroup-writes=$(writes_since "${out}/toggle.podgroups.watch" "${job}" "${groups_at}") pod-writes=$(writes_since "${out}/toggle.pods.watch" "${job}-p-[0-9]+" "${pods_at}")"
    done
    first="$(decisions)"; sleep 6; second="$(decisions)"
    say "step=${step} ${description}${line} | sessions=$(sessions "${read}") ignored-warnings=$(scheduler_logs "${read}" | grep -c "${ignored_line}" || true)" \
        "unparsed-warnings=$(scheduler_logs "${read}" | grep -cE "${unparsed_line}" || true) warnings-and-errors-with-the-key=$(scheduler_logs "${since}" | grep -E '^[WE][0-9]{4} ' | grep -c "hyperNodeDecisionRecord" || true)" \
        "lines-of-the-configuration-with-the-key=$(scheduler_logs "${since}" | grep -E '^I[0-9]{4} .* scheduler\.go:[0-9]+\] +arguments: ' | grep -c "hyperNodeDecisionRecord" || true)" \
        "error-lines=$(scheduler_logs "${since}" | grep -cE '^E[0-9]{4} |^panic:|^fatal error:' || true) decisions=${first} decisions-6s-later=${second}"
    for job in ${jobs_of_toggle}; do { echo "# step ${step}: ${job}"; reported "${job}"; } >> "${out}/toggle-reported.txt"; done
    {
        echo "# step ${step}: lines of the scheduler about the argument (5 at most)"
        scheduler_logs "${since}" | { grep -E "${options_line}|${ignored_line}|${unparsed_line}" || true; } | strip_log | awk '{ line = $0; sub(/^[0-9:.]+ /, "", line); if (!seen[line]++) print }' | cut -c1-400 | sed -n '1,5p'
    } >> "${out}/toggle-scheduler.log"
}
configure() {
    # configure <step> <on|off|notbool>: changes the ConfigMap and waits until
    # the running scheduler has read the argument and two sessions more.
    local step="$1" switch="$2" since seconds pattern read
    begin_step
    since="$(mark)"
    case "${switch}" in
    on) render_conf "${on}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1; pattern="${options_line}.*hyperNodeDecisionRecord=true" ;;
    off) render_conf "${off}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1; pattern="${options_line}.*hyperNodeDecisionRecord=false" ;;
    notbool) render_conf "${notbool}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1; pattern="${unparsed_line}" ;;
    esac
    seconds="$(wait_for "${since}" "${pattern}")" || true
    read="$(mark)"
    wait_sessions "${read}" 6
    state "${step}" "switch=${switch} how=configmap read-after=${seconds}s scheduler: $(scheduler_identity)" "${since}" "${read}"
}
roll() {
    # roll <step> <image tag> <name>: replaces the image of the scheduler; the
    # ConfigMap keeps the argument.
    local step="$1"
    begin_step
    scheduler_tag="$2"
    scheduler "${on}" "toggle: image $3, the argument left in the ConfigMap"
    wait_sessions 0 8
    state "${step}" "switch=on how=image-$3 read-after=-s scheduler: $(scheduler_identity)" 0
}

log "prepare"
delete_all_jobs
no_occupants
capacity
topology quad
{ pools "p=n1 n2 n7 n8" "q=n3 n4"; taints n7 n8; free 1=3 2=3 3=4 4=4 5=8 6=8 7=8 8=8; extra n4:1; } | tee "${out}/toggle-setup.txt"
scheduler "${on}" "toggle"
: > "${out}/toggle-reported.txt"; : > "${out}/toggle-scheduler.log"
: > "${out}/toggle.podgroups.watch"; : > "${out}/toggle.pods.watch"
kubectl get podgroup --watch -o jsonpath='{.metadata.name} {.metadata.resourceVersion}{"\n"}' > "${out}/toggle.podgroups.watch" 2>/dev/null &
watch_pids+=($!)
kubectl get pods -l vc015/job --watch -o jsonpath='{.metadata.name} {.metadata.resourceVersion}{"\n"}' > "${out}/toggle.pods.watch" 2>/dev/null &
watch_pids+=($!)
sleep 2
submit name=tp1 mode=hard tier=1 pod=p:-:0:4:p pod=p:-:0:4:p
submit name=tp2 mode=hard tier=1 pod=p:-:0:6 pod=p:-:0:6 pod=p:-:0:6
submit name=tsch mode=hard tier=1 pod=p:-:0:4:q pod=p:-:0:4:q
sleep 10
say "scheduler before: $(scheduler_identity)"
say "tsch while it is pending: $(placement tsch) search=$(unschedulable_message tsch | search_of | encoded)"
{ echo "# before step 1: tsch while it is pending"; reported tsch; } >> "${out}/toggle-reported.txt"

log "step 1: the extra occupant is deleted, tsch runs"
begin_step
release_extra n4
say "tsch runs after $(wait_running tsch 2 60) s"
wait_sessions "$(mark)" 6
state 1 "switch=on how=restart read-after=-s scheduler: $(scheduler_identity)" 0
log "the argument off, on, no boolean, on through the ConfigMap"
configure 2 off
configure 3 on
configure 4 notbool
configure 5 on
say "scheduler after step 5: $(scheduler_identity)"
say "sessions since the scheduler started: $(sessions 0); log lines '${options_line}': $(scheduler_logs 0 | grep -c "${options_line}" || true)"
log "the image is rolled back with the argument left in the ConfigMap"
roll 6 "${before_tag}" before
roll 7 "${base_tag}" unmodified
say "scheduler after step 7: $(scheduler_identity)"

finish_instance
stop_watches
rm -f "${out}/toggle.podgroups.watch" "${out}/toggle.pods.watch"
delete_all_jobs
no_occupants >/dev/null
capacity
log "done: ${out}"
