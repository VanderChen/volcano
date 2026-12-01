#!/usr/bin/env bash
# Usage: selftest/fabricate-launcher.sh <results directory> [hidden]
#
# Adds records of the scenario "launcher" of run.sh (a job with a pod without
# resource requests, which the backfill action gives a node) to results that
# were made before the scenario existed: for every configuration that runs it,
# the records of the job cbf are derived from those of c01 after the extra
# occupant was deleted, which has the same workers in the same layout. With
# "hidden" the PodGroup of cbf reports no part "Search:" where the argument is
# in effect, as 8f3f6bd99 is expected to do. The records are fabricated: they
# stand for expectations, not for observations.
set -euo pipefail
results="$(cd "$1" && pwd)"
hidden="${2:-}"
export LC_ALL=C
summary="no placement found, rack: 3 failed verification, 1 skipped by resources"
for label in before off on-fit before-rank on before-all on-all on-random; do
    dir="${results}/${label}"
    [[ -s "${dir}/pending-k4-reported.txt" ]] || continue
    case "${label}" in on-fit|on|on-all|on-random) with=1 ;; *) with=0 ;; esac
    sed -i -E "/^${label} /s/\$/ launcher/" "${results}/plan.txt"
    # The conditions: those of c01, with a launcher that is Allocated in the session.
    {
        echo "# cbf"
        awk '/^# / { keep = ($2 == "c01") ; next } keep' "${dir}/pending-k4-reported.txt" |
            sed -E 's/"c01-p-/"cbf-p-/g; s/Node: c01-p-/Node: cbf-p-/; s|2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable|3/3 tasks in gang unschedulable: pod group is not ready, 1 Allocated, 2 Pending, 3 minAvailable|' |
            { if [[ -n "${hidden}" ]]; then sed -E "s/; Search: ${summary}//"; else cat; fi; }
        echo '{"pod":"cbf-l-0","phase":"Pending","nominated":"","status":"False","reason":"Schedulable","message":"Pod default/cbf-l-0 can possibly be assigned to <n5>, once minAvailable is satisfied"}'
    } > "${dir}/launcher-reported.txt"
    message="$(grep '^{"podgroup":"condition","type":"Unschedulable"' "${dir}/launcher-reported.txt" | jq -r '.message')"
    { echo "# cbf"; jq -cn --arg message "${message}" '{kind: "PodGroup", name: "cbf", reason: "Unschedulable", message: $message}'; } > "${dir}/launcher-events.txt"
    search=none; logged=none
    if [[ "${with}" == 1 ]]; then
        logged="11x$(tr ' ' '_' <<<"${summary}")"
        if [[ -z "${hidden}" ]]; then search="$(tr ' ' '_' <<<"${summary}")"; fi
    fi
    echo "cbf running=0/3 on=- annotation=- phase=Inqueue unschedulable-condition=yes search=${search} message-bytes=$(printf '%s' "${message}" | wc -c) event-of-the-message=yes unschedulable-events=1/20 sessions=11 searched-sessions=11 skipped-sessions=0 selected-lines=0 log-summaries=${logged}" > "${dir}/launcher.txt"
    echo "cbf sessions=11 allocated-in-the-message=1 backfill-gave-the-launcher-a-node=11 on=n5 launcher-phase=Pending launcher-node=- podgroup-writes=1 podgroup-writes-in-the-window=0 pod-writes=3 pod-writes-in-the-window=0 launcher-writes-in-the-window=0" > "${dir}/launcher-state.txt"
done
