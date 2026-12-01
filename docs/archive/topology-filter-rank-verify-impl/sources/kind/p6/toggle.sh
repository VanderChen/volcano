#!/usr/bin/env bash
# Usage: PHASE=p6 toggle.sh <label> <scheduler image tag>
#
# Changes the arguments of the allocate action through the scheduler ConfigMap
# only, while one job with SubGroups is pending and another one runs with pods
# left over, and checks that the running scheduler follows without a restart,
# that what the two jobs report stays the same, and how often the scheduler
# warns about subGroupJobRankVerifyEnable without hyperNodeRankVerifyEnable.
#
#   on      both arguments (the scheduler is restarted once, to start from here)
#   rank    hyperNodeRankVerifyEnable only
#   on      both
#   alone   subGroupJobRankVerifyEnable only: ignored, with one warning
#   on      both
#   alone   again: ignored, with one more warning
#   on      both
#
# Even topology, 4 slots taken on node 1a1 and 2 on node 2a1, as in the
# scenario "zones" of run.sh.
#
#   trun    2 SubGroups of 2 pods x 3 slots, of which the job needs 1, hard at
#           the zone. It runs with one SubGroup in rack-1b or rack-2b; the
#           other SubGroup fits no rack of that zone and stays pending.
#   tpend   2 SubGroups of 2 pods x 3 slots, hard at the zone. It needs both;
#           no zone has two racks that take such a SubGroup, so it is pending.
#   tprobe  created and deleted in every state: 1 SubGroup of 2 pods x 1 slot,
#           hard at the zone. It fits every rack, so the candidates of the job
#           are the four racks: all of them are tried unless the job-level
#           candidates are ranked, in which case only the best one is.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p6}"
label="$1"; scheduler_tag="$2"
out="${here}/results-${PHASE}/${label}"
rm -rf "${out}"
both='{"hyperNodeRankVerifyEnable": true, "subGroupJobRankVerifyEnable": true}'
rank_only='{"hyperNodeRankVerifyEnable": true}'
alone='{"subGroupJobRankVerifyEnable": true}'
arguments="${both}"
# shellcheck source=lib.sh
source "${here}/lib.sh"
: > "${out}/toggle.txt"
: > "${out}/toggle-reported.txt"
say() { echo "$*" | tee -a "${out}/toggle.txt"; }
warning='Argument subGroupJobRankVerifyEnable of action allocate is ignored'
changed='Search options of the allocate action changed'

# wait_for <mark> <pattern>: seconds until the scheduler logs the pattern.
wait_for() {
    local t0; t0="$(date +%s)"
    for _ in $(seq 1 150); do
        if scheduler_logs "$1" | grep -Eq "$2"; then echo "$(( $(date +%s) - t0 ))"; return 0; fi
        sleep 2
    done
    echo "timeout"; return 1
}
probe() {
    local since
    since="$(mark)"
    submit name=tprobe groups=1 slots=1 mode=hard tier=2
    wait_running tprobe 2 60 >/dev/null
    sleep 2
    search_log "${since}" tprobe | first_session | first_visit > "${out}/probe.tmp"
    say "    tprobe: $(placement tprobe | cut -d' ' -f1-3); candidates of the job tried: $(grep -c '^try job in ' "${out}/probe.tmp" || true) ($(sed -n 's/^try job in //p' "${out}/probe.tmp" | paste -sd, -)); ranked: $(sed -n 's/^rank job: //p' "${out}/probe.tmp" | paste -sd'|' -)"
    rm -f "${out}/probe.tmp"
    delete_job tprobe
}
state() {
    # state <description>: what the two jobs report, and how a new job is searched.
    sleep 6
    { echo "## trun"; reported trun; echo "## tpend"; reported tpend; } | racked > "${out}/state.tmp"
    { echo "# $1"; cat "${out}/state.tmp"; } >> "${out}/toggle-reported.txt"
    say "    trun: $(placement trun), restarts of its containers: $(kubectl get pods -l vc015/job=trun -o jsonpath='{range .items[*]}{.status.containerStatuses[0].restartCount}{" "}{end}')"
    say "    tpend: $(placement tpend)"
    say "    sha256 of what trun and tpend report: $(sha256sum < "${out}/state.tmp" | cut -c1-16)"
    rm -f "${out}/state.tmp"
    probe
}
step() {
    # step <description> <arguments> <pattern of the options the scheduler must log>
    local since seconds
    since="$(mark)"
    render_conf "$2" | kubectl apply -f - >/dev/null 2>&1
    seconds="$(wait_for "${since}" "${changed}.*$3")" || true
    say "$1: arguments $2 -> logged after ${seconds}s"
    scheduler_logs "${since}" | grep -E "${changed}" | strip_log | cut -c1-220 | sed 's/^/    /' | tee -a "${out}/toggle.txt"
    state "$1"
    say "    warnings since this change: $(scheduler_logs "${since}" | grep -c "${warning}" || true) in $(scheduler_logs "${since}" | grep -c 'Open Session' || true) sessions"
}

topology even
occupants 1a1:4 2a1:2 | tee "${out}/toggle-occupants.txt"
scheduler
started=0
started_at="$(date +%s)"
submit name=trun groups=2 need=1 slots=3 mode=hard tier=2
wait_running trun 2 60 >/dev/null
submit name=tpend groups=2 slots=3 mode=hard tier=2
sleep 10

say "scheduler before: $(scheduler_identity)"
say "on (after a restart): arguments ${both}"
scheduler_logs "${started}" | grep -E "${changed}" | strip_log | cut -c1-220 | sed 's/^/    /' | tee -a "${out}/toggle.txt"
state "on (after a restart)"
step "rank" "${rank_only}" 'hyperNodeRankVerify=true.*subGroupJobRankVerify=false'
step "on" "${both}" 'hyperNodeRankVerify=true.*subGroupJobRankVerify=true'
step "alone" "${alone}" 'hyperNodeRankVerify=false.*subGroupJobRankVerify=false'
step "on" "${both}" 'hyperNodeRankVerify=true.*subGroupJobRankVerify=true'
step "alone" "${alone}" 'hyperNodeRankVerify=false.*subGroupJobRankVerify=false'
step "on" "${both}" 'hyperNodeRankVerify=true.*subGroupJobRankVerify=true'
say "scheduler after:  $(scheduler_identity)"
say "sessions since the scheduler started: $(scheduler_logs "${started}" | grep -c 'Open Session') in $(( $(date +%s) - started_at )) s (the period is 1 s); warnings since it started: $(scheduler_logs "${started}" | grep -c "${warning}" || true)"
scheduler_logs "${started}" | grep "${warning}" | strip_log | sed 's/^/    /' | tee -a "${out}/toggle.txt" || true
say "distinct reports of trun and tpend over the states: $(awk '/^# /{if (block != "") print block; block=""; next} {block = block $0 "|"} END{print block}' "${out}/toggle-reported.txt" | sort -u | wc -l) (of $(grep -c '^# ' "${out}/toggle-reported.txt") states)"

delete_all_jobs
occupants >/dev/null
