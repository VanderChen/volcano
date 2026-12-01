#!/usr/bin/env bash
# Usage: PHASE=p6 run.sh <label> <scheduler-image-tag> '<allocate arguments as JSON or {}>'
#
# Runs the scenarios of P6 (ranking the job-level HyperNodes of a job with
# SubGroups) against the cluster vc-015-p6 with the given scheduler image and
# allocate arguments, and stores what it observes under results-p6/<label>/.
# lib.sh describes the two topologies. A SubGroup is 2 pods of 2 slots that
# must share a rack (tier 1) unless said otherwise; "the job" is hard at the
# zone (tier 2) unless said otherwise.
#
#   zones      even topology, 4 slots taken in zone-1 (all of node 1a1) and 2
#              in zone-2 (on 2a1). A job of 3 SubGroups fits no rack and fits
#              both zones; zone-1 is the fuller one. Run with the job hard at
#              the zone (zhard), hard at the region (zregion), soft (zsoft)
#              and without topology of its own (znone)              -> zone-1
#   bestfails  as zones, with node 1a2 tainted: zone-1 keeps 12 free slots,
#              as many as the job asks for, but only rack-1b can take
#              SubGroups, and it holds two of the three             -> zone-2
#   nofit      as bestfails, with node 2a2 tainted as well: no zone holds
#              three SubGroups                                      -> pending;
#              what the PodGroup and the pods report is recorded, and how
#              often the PodGroup is written in 20 s
#   pvc        as zones (zhard); the first pod mounts a claim that binds on
#              first use (local-path). Run with zone-1 the fuller zone
#              (pvcfirst: the job goes to the first zone by name) and with
#              the occupants swapped (pvclast: it goes to the last one);
#              whether the claim binds and all pods run is recorded
#   plain      as zones; a job of 2 pods without SubGroups, hard at the rack
#              (plainrack) and soft (plainsoft)                     -> rack-1a
#   waits      even topology. rack-1a: 2 slots taken on node 1a1, and a pod that
#              is terminating (it ignores the signal) holds all of node 1a2.
#              rack-1b: 2 slots taken on node 1b1. zone-2 is full. A job of 2
#              SubGroups of 1 pod fits rack-1b now; in rack-1a one SubGroup
#              fits now and the other one once the terminating pod has gone.
#              rack-1a is the fuller rack                           -> bound in rack-1b,
#              also when the racks are ranked: rack-1a is ranked first, the
#              job can only wait there, and a candidate that makes the job
#              ready is preferred (before that fix the job waited in rack-1a:
#              R1 of the regression review). Then the terminating pod is
#              removed and the time until the job runs is recorded
#   waits-all  even topology. On the second node of every rack a terminating
#              pod holds 3 of the 4 slots; the first node has 1 slot taken, in
#              rack-2b 2. A job of 2 SubGroups (job "waitsall") fits no rack.
#              In either zone each SubGroup has one pod that fits now and one
#              that fits once a terminating pod has gone, so the job can only
#              wait, wherever it is tried. zone-2 is the fuller zone and the
#              last one by name. In zone-1 a SubGroup fills each rack exactly
#              (score 100 twice); in zone-2 it fills rack-2a and would
#              overfill rack-2b (100 and 0)                         -> the job waits
#              in zone-1 when every zone is tried, and in zone-2, the
#              best-ranked zone, when the zones are ranked (after a trial in
#              each zone found no zone that makes the job ready). Then the
#              terminating pods are removed, those of zone-2 first, and where
#              the job runs is recorded; with the zones ranked it runs in
#              zone-2 in whatever order the scheduler sees the pods go
#   differs    uneven topology. zone-1: 10 of 16 slots taken in both racks.
#              zone-2: 12 of 16 taken in two racks, 9 of 16 in the other two.
#              A job of 2 SubGroups. In zone-1 a SubGroup fills a rack to
#              14/16; in zone-2 to 16/16. As a whole zone-1 is fuller (20/32
#              against 42/64)                                       -> zone-2 when
#              every zone is tried, zone-1 when the zones are ranked
#   elastic    as differs, with a job of 4 SubGroups that needs 2 of them.
#              zone-1 has room for 2 SubGroups, zone-2 for 4       -> 8 pods run
#              in zone-2 when every zone is tried; 4 run in zone-1 and 4 stay
#              pending when the zones are ranked
#   ghost      not part of the default list, and not about P6: the HyperNodes
#              rack-2c and rack-2d of the uneven topology are deleted while
#              zone-2 still lists them, then the even topology is applied.
#              The job of "zones" is created                        -> the scheduler
#              still tries it in rack-2c and rack-2d, which have no nodes,
#              until it is restarted (the unmodified scheduler does the same)
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p6}"
label="$1"; scheduler_tag="$2"; arguments="$3"
out="${here}/results-${PHASE}/${label}"
# SCENARIOS selects scenarios to run again; what the others recorded is kept.
scenarios="${SCENARIOS:-zones bestfails nofit pvc plain waits waits-all differs elastic}"
want() { [[ " ${scenarios} " == *" $1 "* ]]; }
if [[ -z "${SCENARIOS:-}" ]]; then rm -rf "${out}"; fi
repeats="${REPEATS:-2}"
# shellcheck source=lib.sh
source "${here}/lib.sh"

log "scheduler image ${scheduler_tag}, allocate arguments ${arguments}"
delete_all_jobs
# The scheduler starts with the even topology in place, and follows the change
# to the uneven one, which only adds and updates HyperNodes.
topology even
scheduler
started_at="$(date +%s)"

# --- helpers --------------------------------------------------------------------
tried() {
    # tried <search log of the first session>: the candidates the job was tried
    # in, in order, and the one it was placed in.
    local file="$1" candidates chosen
    candidates="$(sed -n 's/^try job in //p' "${file}" | paste -sd, -)"
    chosen="$(sed -n 's/^job -> //p' "${file}" | paste -sd, -)"
    echo "tried=${candidates:-none} chosen=${chosen:-none} ranked=$(sed -n 's/^rank job: //p' "${file}" | sed 's/, /,/g' | paste -sd'|' -)"
}
run_job() {
    # run_job <file> <job> <pods expected to run> <limit in seconds> <arguments of group>...
    # Creates the job $repeats times and records where it runs and what the
    # scheduler tried for it in the first session that searched for it.
    local file="$1" job="$2" pods="$3" limit="$4"; shift 4
    local run since seconds
    for run in $(seq 1 "${repeats}"); do
        since="$(mark)"
        submit "name=${job}" "$@"
        seconds="$(wait_running "${job}" "${pods}" "${limit}")"
        # The phase of the PodGroup and the annotation follow the pods.
        sleep 4
        search_log "${since}" "${job}" > "${out}/${file}.search.tmp"
        first_session < "${out}/${file}.search.tmp" | first_visit > "${out}/${file}.first.tmp"
        echo "${job} run=${run} seconds=${seconds} $(placement "${job}") $(tried "${out}/${file}.first.tmp") nodes: $(pod_nodes "${job}")" | tee -a "${out}/${file}.txt"
        { echo "# ${job} run ${run}: the first session that searched for the job"; cat "${out}/${file}.first.tmp"; } >> "${out}/${file}-scheduler.log"
        echo "${job} run=${run} sessions-that-searched=$(sed -n 's/^s\([0-9]*\) .*/\1/p' "${out}/${file}.search.tmp" | sort -un | tail -1)" >> "${out}/${file}-sessions.txt"
        rm -f "${out}/${file}.search.tmp" "${out}/${file}.first.tmp"
        delete_job "${job}"
    done
}
begin() {
    # begin <scenario>: empties what the scenario recorded before.
    local suffix
    log "$1"
    rm -f "${out}/$1.txt"
    for suffix in occupants.txt scheduler.log sessions.txt reported.txt released.txt samples.txt events.txt; do
        rm -f "${out}/$1-${suffix}"
    done
}

# --- scenarios in the even topology ---------------------------------------------
if want zones || want bestfails || want nofit || want pvc || want plain || want waits || want waits-all; then
    topology even
    { echo "topology even:"; show_topology; } >> "${out}/environment.txt"
fi

if want zones; then
    begin zones
    occupants 1a1:4 2a1:2 | tee "${out}/zones-occupants.txt"
    run_job zones zhard 6 60 groups=3 mode=hard tier=2
    run_job zones zregion 6 60 groups=3 mode=hard tier=3
    run_job zones zsoft 6 60 groups=3 mode=soft tier=1
    run_job zones znone 6 60 groups=3
fi

if want bestfails; then
    begin bestfails
    { occupants 1a1:4 2a1:2; taint 1a2; } | tee "${out}/bestfails-occupants.txt"
    run_job bestfails bestfails 6 60 groups=3 mode=hard tier=2
    untaint
fi

if want nofit; then
    begin nofit
    { occupants 1a1:4 2a1:2; taint 1a2 2a2; } | tee "${out}/nofit-occupants.txt"
    since="$(mark)"
    submit name=nofit groups=3 mode=hard tier=2
    sleep 12
    : > "${out}/nofit.samples.tmp"
    for _ in $(seq 1 6); do
        reported nofit >> "${out}/nofit.samples.tmp"
        sleep 3
    done
    # Every sample must report the same; the number of samples is not compared.
    sort "${out}/nofit.samples.tmp" | uniq -c | sed -E 's/^ *([0-9]+) /\1 samples: /' > "${out}/nofit-samples.txt"
    # What is compared between configurations: the distinct lines, with the
    # rack in place of a node name (which node of a rack a released trial used
    # is random, and changes from session to session).
    racked < "${out}/nofit.samples.tmp" | sort -u > "${out}/nofit-reported.txt"
    rm -f "${out}/nofit.samples.tmp"
    {
        echo "pods of the job: $(kubectl get pods -l vc015/job=nofit --no-headers | awk '{print $3}' | sort | uniq -c | tr '\n' ' ')"
        echo "phase of the PodGroup: $(kubectl get podgroup nofit -o jsonpath='{.status.phase}'), annotation: $(annotation nofit)"
        # Writes of the PodGroup while the job is pending: the resourceVersion
        # before and after 20 scheduling cycles (the period is 1 s), and the
        # MODIFIED events of a watch over the same time.
        before="$(kubectl get podgroup nofit -o jsonpath='{.metadata.resourceVersion}')"
        ( timeout 22 kubectl get pods -l vc015/job=nofit --watch-only --output-watch-events -o jsonpath='{.type}{"\n"}' 2>/dev/null | grep -c MODIFIED > "${out}/nofit.podwatch.tmp" || true ) &
        updates="$(timeout 22 kubectl get podgroup nofit --watch-only --output-watch-events -o jsonpath='{.type}{"\n"}' 2>/dev/null | grep -c MODIFIED || true)"
        wait
        after="$(kubectl get podgroup nofit -o jsonpath='{.metadata.resourceVersion}')"
        echo "resourceVersion of the PodGroup unchanged over 22 s: $([[ "${before}" == "${after}" ]] && echo yes || echo "NO (${before} -> ${after})"); MODIFIED events in a watch of 22 s: ${updates}"
        echo "MODIFIED events of the 6 pods in the same 22 s: $(cat "${out}/nofit.podwatch.tmp")"
        rm -f "${out}/nofit.podwatch.tmp"
        echo "events of the PodGroup and its pods (reason x count):"
        job_events nofit | racked | jq -rs 'map({key: (.kind + " " + .name + " " + .reason + ": " + (.message | .[0:150])), count}) | group_by(.key)[] | "    " + (length | tostring) + " events, count " + (map(.count) | add | tostring) + ": " + .[0].key' | no_uid
    } | tee "${out}/nofit.txt"
    search_log "${since}" nofit > "${out}/nofit.search.tmp"
    { echo "# nofit: the first session that searched for the job"; first_session < "${out}/nofit.search.tmp"; } > "${out}/nofit-scheduler.log"
    # How many candidates the job is tried in per session, over all sessions.
    echo "sessions that searched for the job: $(sed -n 's/^s\([0-9]*\) .*/\1/p' "${out}/nofit.search.tmp" | sort -un | tail -1); trials of the job per session: $(grep -c ' try job in ' "${out}/nofit.search.tmp" | awk -v s="$(sed -n 's/^s\([0-9]*\) .*/\1/p' "${out}/nofit.search.tmp" | sort -un | tail -1)" '{printf "%.1f", $1 / s}')" | tee -a "${out}/nofit.txt"
    rm -f "${out}/nofit.search.tmp"
    delete_job nofit
    untaint
fi

if want pvc; then
    begin pvc
    pvc_job() {
        # pvc_job <job>: runs the job with a claim and records whether the claim
        # binds, all pods run, and whether the candidate the job was placed in
        # was the last one it was tried in.
        local job="$1" run since seconds node volume volume_node last_tried chosen
        for run in $(seq 1 "${repeats}"); do
            since="$(mark)"
            submit "name=${job}" groups=3 mode=hard tier=2 claim=vc015-data
            seconds="$(wait_running "${job}" 6 45)"
            sleep 2
            node="$(kubectl get pod "${job}-0-0" -o jsonpath='{.spec.nodeName}')"
            volume="$(kubectl get pvc vc015-data -o jsonpath='{.spec.volumeName}')"
            volume_node="$(kubectl get pv "${volume}" -o jsonpath='{.spec.nodeAffinity.required.nodeSelectorTerms[0].matchExpressions[0].values[0]}' 2>/dev/null || true)"
            search_log "${since}" "${job}" > "${out}/pvc.search.tmp"
            first_session < "${out}/pvc.search.tmp" | first_visit > "${out}/pvc.first.tmp"
            last_tried="$(sed -n 's/^try job in //p' "${out}/pvc.first.tmp" | tail -1)"
            chosen="$(sed -n 's/^job -> //p' "${out}/pvc.first.tmp" | tail -1)"
            echo "${job} run=${run} seconds=${seconds} $(placement "${job}") claim=$(kubectl get pvc vc015-data -o jsonpath='{.status.phase}') volume-on-the-node-of-the-pod=$([[ -n "${node}" && "${volume_node}" == "${node}" ]] && echo yes || echo no)" \
                "$(tried "${out}/pvc.first.tmp") chosen-was-tried-last=$([[ "${chosen}" == "${last_tried}" ]] && echo yes || echo no)" \
                "pod-with-the-claim: phase=$(kubectl get pod "${job}-0-0" -o jsonpath='{.status.phase}') node=$(alias_of "${node}")" | tee -a "${out}/pvc.txt"
            { echo "# ${job} run ${run}: the first session that searched for the job"; cat "${out}/pvc.first.tmp"; } >> "${out}/pvc-scheduler.log"
            job_events "${job}" "${job}-0-0" vc015-data | jq -r '.kind + " " + .reason + ": " + (.message | .[0:200])' |
                aliased | no_uid | sed -E 's/kube-api-access-[a-z0-9]+/kube-api-access-<id>/; s/pvc-<uid>/<volume>/g' | sort -u | sed "s/^/    ${job} run ${run}: /" >> "${out}/pvc-events.txt"
            rm -f "${out}/pvc.search.tmp" "${out}/pvc.first.tmp"
            delete_job "${job}"
        done
    }
    # zone-1 is the fuller zone and the first one by name.
    occupants 1a1:4 2a1:2 | tee "${out}/pvc-occupants.txt"
    pvc_job pvcfirst
    # zone-2 is the fuller zone and the last one by name.
    occupants 1a1:2 2a1:4 | tee -a "${out}/pvc-occupants.txt"
    pvc_job pvclast
fi

if want plain; then
    begin plain
    occupants 1a1:4 2a1:2 | tee "${out}/plain-occupants.txt"
    run_job plain plainrack 2 60 groups=0 mode=hard tier=1
    run_job plain plainsoft 2 60 groups=0 mode=soft tier=1
fi

if want waits; then
    begin waits
    { occupants 1a1:2 1b1:2 2a1:4 2a2:4 2b1:4 2b2:4; terminating 1a2:4; } | tee "${out}/waits-occupants.txt"
    for run in $(seq 1 "${repeats}"); do
        since="$(mark)"
        submit name=waits groups=2 size=1 mode=hard tier=2
        seconds="$(wait_running waits 2 20)"
        sleep 4
        search_log "${since}" waits > "${out}/waits.search.tmp"
        first_session < "${out}/waits.search.tmp" | first_visit > "${out}/waits.first.tmp"
        echo "waits run=${run} seconds=${seconds} $(placement waits) $(tried "${out}/waits.first.tmp") nodes: $(pod_nodes waits)" | tee -a "${out}/waits.txt"
        { echo "# waits run ${run}: the first session that searched for the job"; cat "${out}/waits.first.tmp"; } >> "${out}/waits-scheduler.log"
        { echo "# waits run ${run}, while the pod on 1a2 is terminating"; reported waits | aliased; } >> "${out}/waits-reported.txt"
        rm -f "${out}/waits.search.tmp" "${out}/waits.first.tmp"
        if [[ "${run}" == "${repeats}" ]]; then
            # The last instance is kept while the terminating pod is removed.
            before="$(running_pods waits)"
            remove_terminating
            seconds="$(wait_running waits 2 60)"
            sleep 2
            echo "waits after-the-terminating-pod-is-removed: pods running before ${before}/2; all running after ${seconds} s; $(placement waits)" | tee -a "${out}/waits-released.txt"
        fi
        delete_job waits
    done
    remove_terminating
fi

if want waits-all; then
    begin waits-all
    occupants 1a1:1 1b1:1 2a1:1 2b1:2 | tee "${out}/waits-all-occupants.txt"
    for run in $(seq 1 "${repeats}"); do
        terminating 1a2:3 1b2:3 2a2:3 2b2:3 | sed "s/^/run ${run}: /" | tee -a "${out}/waits-all-occupants.txt"
        since="$(mark)"
        submit name=waitsall groups=2 mode=hard tier=2
        seconds="$(wait_running waitsall 4 20)"
        sleep 4
        search_log "${since}" waitsall > "${out}/waits-all.search.tmp"
        first_session < "${out}/waits-all.search.tmp" | first_visit > "${out}/waits-all.first.tmp"
        echo "waitsall run=${run} seconds=${seconds} $(placement waitsall) $(tried "${out}/waits-all.first.tmp") nodes: $(pod_nodes waitsall)" | tee -a "${out}/waits-all.txt"
        { echo "# waitsall run ${run}: the first session that searched for the job"; cat "${out}/waits-all.first.tmp"; } >> "${out}/waits-all-scheduler.log"
        # The job is searched for again in every session while it waits: the
        # candidate each session left it in.
        echo "waitsall run=${run} sessions-that-searched=$(sed -n 's/^s\([0-9]*\) .*/\1/p' "${out}/waits-all.search.tmp" | sort -un | tail -1)" \
            "left-in=$(sed -n 's/^s[0-9]* job -> //p' "${out}/waits-all.search.tmp" | sort | uniq -c | awk '{ printf "%s%sx%s", (NR > 1 ? "," : ""), $2, $1 }')" | tee -a "${out}/waits-all-sessions.txt"
        { echo "# waitsall run ${run}, while the pods are terminating"; reported waitsall | aliased; } >> "${out}/waits-all-reported.txt"
        rm -f "${out}/waits-all.search.tmp" "${out}/waits-all.first.tmp"
        before="$(running_pods waitsall)"
        remove_terminating 2a2 2b2
        seconds="$(wait_running waitsall 4 60)"
        sleep 4
        echo "waitsall run=${run} after-the-terminating-pods-are-removed: pods running before ${before}/4; all running after ${seconds} s; $(placement waitsall) nodes: $(pod_nodes waitsall)" | tee -a "${out}/waits-all-released.txt"
        delete_job waitsall
    done
    remove_terminating
fi

# --- scenarios in the uneven topology -------------------------------------------
if want differs || want elastic; then
    topology uneven
    { echo "topology uneven:"; show_topology; } >> "${out}/environment.txt"
fi

if want differs; then
    begin differs
    occupants 1a1:5 1a2:5 1b1:5 1b2:5 2a1:12 2b1:12 2c1:9 2d1:9 | tee "${out}/differs-occupants.txt"
    run_job differs differs 4 60 groups=2 mode=hard tier=2
fi

if want elastic; then
    begin elastic
    occupants 1a1:5 1a2:5 1b1:5 1b2:5 2a1:12 2b1:12 2c1:9 2d1:9 | tee "${out}/elastic-occupants.txt"
    for run in $(seq 1 "${repeats}"); do
        since="$(mark)"
        submit name=elastic groups=4 need=2 mode=hard tier=2
        seconds="$(wait_running elastic 4 60)"
        # The SubGroups the job does not need are placed when the job is
        # visited again, in the same session or in the next ones.
        sleep 12
        search_log "${since}" elastic > "${out}/elastic.search.tmp"
        # The first visit ends when the job is placed; the visits that follow
        # in the same session place the SubGroups the job does not need.
        first_session < "${out}/elastic.search.tmp" | first_visit > "${out}/elastic.first.tmp"
        echo "elastic run=${run} seconds=${seconds} $(placement elastic) $(tried "${out}/elastic.first.tmp") nodes: $(pod_nodes elastic)" | tee -a "${out}/elastic.txt"
        { echo "# elastic run ${run}: the first session that searched for the job"; first_session < "${out}/elastic.search.tmp"; } >> "${out}/elastic-scheduler.log"
        { echo "# elastic run ${run}"; reported elastic; } >> "${out}/elastic-reported.txt"
        rm -f "${out}/elastic.search.tmp" "${out}/elastic.first.tmp"
        delete_job elastic
    done
fi

if want ghost; then
    begin ghost
    topology uneven
    deleted_at="$(mark)"
    kubectl delete hypernode rack-2c rack-2d --wait=true >/dev/null
    sleep 4
    current_topology=""
    topology even
    occupants 1a1:4 2a1:2 | tee "${out}/ghost-occupants.txt"
    since="$(mark)"
    submit name=ghost groups=3 mode=hard tier=2
    seconds="$(wait_running ghost 6 60)"
    sleep 4
    search_log "${since}" ghost | first_session | first_visit > "${out}/ghost.first.tmp"
    {
        echo "ghost seconds=${seconds} $(placement ghost) $(tried "${out}/ghost.first.tmp")"
        echo "HyperNodes in the cluster: $(kubectl get hypernode --no-headers -o custom-columns=NAME:.metadata.name | sort | paste -sd' ' -)"
        echo "what the scheduler logged about rack-2c and rack-2d since they were deleted (lines x message):"
        scheduler_logs "${deleted_at}" | { grep -E 'rack-2c|rack-2d' || true; } | { grep -vE 'HyperNode snapShot|networkTopologyAware hyperNode score' || true; } | strip_log |
            sed -E 's/^[0-9:.]+ //; s/ (job|subJob|parent|taskNum)="?[^ "]*"?//g' | cut -c1-110 | sort | uniq -c | sort -rn | sed -n '1,10p' | sed 's/^ */    /'
    } | tee "${out}/ghost.txt"
    rm -f "${out}/ghost.first.tmp"
    delete_job ghost
fi

# --- what the scheduler logged about its options ---------------------------------
{
    sleep 2
    echo "sessions since the scheduler started: $(grep -c 'Open Session' "${scheduler_log_file}") in $(( $(date +%s) - started_at )) s (the period is 1 s)"
    echo "log lines 'Search options of the allocate action changed': $(grep -c 'Search options of the allocate action changed' "${scheduler_log_file}")"
    grep 'Search options of the allocate action changed' "${scheduler_log_file}" | strip_log | sed 's/^/    /' || true
    echo "log lines 'Argument subGroupJobRankVerifyEnable of action allocate is ignored': $(grep -c 'Argument subGroupJobRankVerifyEnable of action allocate is ignored' "${scheduler_log_file}")"
    grep 'Argument subGroupJobRankVerifyEnable of action allocate is ignored' "${scheduler_log_file}" | strip_log | sed 's/^/    /' || true
    echo "restarts of the scheduler container: $(kubectl -n volcano-system get pod "$(scheduler_pod)" -o jsonpath='{.status.containerStatuses[0].restartCount}')"
    echo "scheduler pods in the cluster at the end, terminating ones included: $(scheduler_pods)"
} | tee "${out}/options.txt"

delete_all_jobs
occupants >/dev/null
log "done: ${out}"
