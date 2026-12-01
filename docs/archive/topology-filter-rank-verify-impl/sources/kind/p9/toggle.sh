#!/usr/bin/env bash
# Usage: PHASE=p9 toggle.sh <label> <scheduler image tag>
#
# Turns subJobOrderRetryEnable on and off through the scheduler ConfigMap only,
# without restarting the scheduler, while one job runs and another one, which
# needs another order of its SubGroups, is pending or running. Design cases K30
# (rollout and rollback by the ConfigMap) and K12 (pods of a placed job are
# created again after the argument is turned off).
#
# Topology "main", free 1=1 2=16 7=4 (see lib.sh).
#
#   trun   2 pods of 2 slots without SubGroups, hard at the rack. The search
#          places it on n7, which it fills. Its pods must stay as they are.
#   tpend  the job of the scenario k4 of run.sh as a Volcano Job: x (1 slot,
#          any node) is handled first and takes rack-1; y (1 slot, pool a = n1)
#          has no room. With y first: y on n1, x on n2.
#
#   1    argument off (after a restart)        tpend is pending
#   2    argument on, ConfigMap only           tpend runs
#   3x   pod x of tpend is deleted; the controller creates it again
#   3y   the same for pod y
#   3b   the same for both pods
#   4    argument off, ConfigMap only          the running pods stay
#   5x   pod x of tpend is deleted and created again
#   5y   the same for pod y
#   5b   the same for both pods                tpend is pending again
#   6    argument on, ConfigMap only           tpend runs again
#
# The name, UID and restart count of the scheduler pod are recorded: they must
# not change from step 1 to step 6. The counter of the retry is read after
# every step: it must move only while the argument is on.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p9}"
label="$1"; scheduler_tag="$2"
out="${here}/results-${PHASE}/${label}"
rm -rf "${out}"
on='{"subJobOrderRetryEnable": true}'
off='{}'
arguments="${off}"; plugin_arguments='{}'
# shellcheck source=lib.sh
source "${here}/lib.sh"
: > "${out}/toggle.txt"
say() { echo "$*" | tee -a "${out}/toggle.txt"; }
changed='Search options of the allocate action changed'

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
uids() { kubectl get pods -l "vc015/job=$1" --sort-by=.metadata.name -o jsonpath='{range .items[*]}{.metadata.name}={.metadata.uid}/{.status.containerStatuses[0].restartCount} {end}'; }
counter() {
    # counter: the counter of the retry, "<end reason>=<n>,...", or "none".
    local value
    value="$(scrape | sed -nE "s/^${retry_counter}\{end_reason=\"([^\"]*)\"\} (.*)\$/\2=\3/p" | paste -sd, -)"
    echo "${value:-none}"
}
trun_pods=""
state() {
    # state <step> <description> <mark>: what the two jobs are, and what the
    # retry logged for tpend since the mark.
    local step="$1" description="$2" since="$3" session
    retry_log tpend "${since}" > "${out}/toggle.retry.tmp"
    say "step=${step} ${description} tpend: $(placement tpend) retry-lines=$(retry_count "${out}/toggle.retry.tmp") ends=$(ends_of "${out}/toggle.retry.tmp")" \
        "| trun: $(placement trun) trun-pods-unchanged=$([[ "$(uids trun)" == "${trun_pods}" ]] && echo yes || echo NO) | counter=$(counter)"
    { echo "# step ${step}: ${description}"; reported tpend; } >> "${out}/toggle-reported.txt"
    {
        echo "# step ${step}: ${description}: the session of the last retry"
        session="$(awk '$2 == "end" { s = $1 } END { print s }' "${out}/toggle.retry.tmp")"
        if [[ -n "${session}" ]]; then grep "^${session} " "${out}/toggle.retry.tmp" || true; else echo "(no retry was logged for the job)"; fi
    } >> "${out}/toggle-retry.log"
    rm -f "${out}/toggle.retry.tmp"
}
retry_count() { grep -cE '^s[0-9]+ (retry|failed|end) ' "$1" || true; }
configure() {
    # configure <step> <on|off>: changes the ConfigMap and waits until the
    # running scheduler has read the argument, and for the pods of tpend.
    local step="$1" switch="$2" since t0 seconds running pattern
    since="$(mark)"; t0="$(date +%s)"
    if [[ "${switch}" == on ]]; then
        render_conf "${on}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1
        pattern="${changed}.*subJobOrderRetry=true"
    else
        render_conf "${off}" "${plugin_arguments}" | kubectl apply -f - >/dev/null 2>&1
        pattern="${changed}.*subJobOrderRetry=false"
    fi
    seconds="$(wait_for "${since}" "${pattern}")" || true
    scheduler_logs "${since}" | { grep -E "${changed}" || true; } | strip_log | cut -c1-260 | sed 's/^/    /' | tee -a "${out}/toggle.txt"
    running="-"
    if [[ "${switch}" == on ]]; then
        running="$(wait_running tpend 2 60)"
        if [[ "${running}" != timeout ]]; then running=$(( $(date +%s) - t0 )); fi
    fi
    sleep 4
    state "${step}" "switch=${switch} how=configmap read-after=${seconds}s all-pods-of-tpend-run-after=${running}s scheduler: $(scheduler_identity)" "${since}"
}
again() {
    # again <step> <switch> <pod>...: deletes the pods of tpend; the controller
    # of the Volcano Job creates them again.
    local step="$1" switch="$2" since before seconds; shift 2
    since="$(mark)"; before="$(uids tpend)"
    kubectl delete pod "$@" --wait=true --timeout=60s >/dev/null
    seconds="$(wait_running tpend 2 20)"
    sleep 3
    state "${step}" "switch=${switch} deleted=$(IFS=,; echo "$*") seconds=${seconds} pods-created-again=$(comm -13 <(tr ' ' '\n' <<<"${before}" | sort) <(uids tpend | tr ' ' '\n' | sort) | grep -c . || true)" "${since}"
}

log "prepare"
delete_all_jobs
no_occupants
capacity
topology main
free 1=1 2=16 7=4 | tee "${out}/toggle-setup.txt"
scheduler off "${off}" "toggle"
: > "${out}/toggle-reported.txt"; : > "${out}/toggle-retry.log"
started=0
submit name=trun mode=hard tier=1 pod=s:-:0:2 pod=s:-:0:2
wait_running trun 2 60 >/dev/null
trun_pods="$(uids trun)"
since="$(mark)"
submit_vcjob name=tpend slots=1 task=a-x:1:1:1 task=b-y:1:1:1:a
seconds="$(wait_running tpend 2 20)"
sleep 3

log "argument off, on, off, on through the ConfigMap"
say "scheduler before: $(scheduler_identity)"
state 1 "switch=off how=restart seconds=${seconds}" "${since}"
configure 2 on
again 3x on tpend-a-x-0
again 3y on tpend-b-y-0
again 3b on tpend-a-x-0 tpend-b-y-0
configure 4 off
again 5x off tpend-a-x-0
again 5y off tpend-b-y-0
again 5b off tpend-a-x-0 tpend-b-y-0
configure 6 on
say "scheduler after: $(scheduler_identity)"
say "sessions since the scheduler started: $(sessions "${started}"); log lines '${changed}': $(scheduler_logs "${started}" | grep -c "${changed}" || true)"

finish_instance
delete_all_jobs
no_occupants >/dev/null
log "done: ${out}"
