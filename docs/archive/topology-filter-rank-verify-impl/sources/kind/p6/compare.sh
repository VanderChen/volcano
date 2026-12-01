#!/usr/bin/env bash
# Usage: PHASE=p6 compare.sh
#        PHASE=p6 RESULTS=<results of an earlier run> compare.sh
#
# Prints what run.sh and toggle.sh recorded for the configurations of
# verify.sh side by side and checks it against what P6 is meant to do:
#
#   base      unmodified scheduler, no arguments
#   base-key  unmodified scheduler, both new keys set   -> as base (the keys are ignored)
#   off       P6, no arguments                           -> as base
#   alone     P6, subGroupJobRankVerifyEnable only       -> as off, one warning
#   rank      P6, hyperNodeRankVerifyEnable only         -> jobs with SubGroups as off
#   on        P6, both                                   -> only the best-ranked candidate
#             of a job with SubGroups is tried when the job fits it; another zone
#             in "differs" and "elastic"; the claim of "pvc" binds; a candidate
#             that makes the job ready is preferred to a better-ranked one in
#             which it can only wait ("waits"); a job that can only wait
#             waits in the best-ranked candidate ("waits-all")
#   on-all    P6, both plus hyperNodeFitBoundEnable and deterministicTieBreakEnable -> as on
#
# A line that starts with "same:" or "as expected:" passes; one that starts
# with "DIFFERENT:" or "NOT AS EXPECTED:" fails, and the script exits with 1.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE=p6}"
results="${RESULTS:-${here}/results-${PHASE}}"
status=0
labels=(base base-key off alone rank on on-all)
have() { [[ -f "${results}/$1/$2" ]]; }

# outcome <label> <scenario> [<job>]: where the jobs of the scenario ran, one
# line per job and distinct result, without run number, seconds and node names.
outcome() {
    { grep -E "^${3:-[a-z]+} run=" "${results}/$1/$2.txt" || true; } |
        sed -E 's/ run=[0-9]+ seconds=[0-9a-z]+//; s/ tried=.*//' | sort -u
}
# searched <label> <scenario> [<job>]: the candidates the job was tried in, in
# the first session, and the one it was placed in. The rank itself is left
# out: equally scored candidates are in random order.
searched() {
    { grep -E "^${3:-[a-z]+} run=" "${results}/$1/$2.txt" || true; } |
        sed -E 's/^([a-z]+) run=.* (tried=[^ ]*) (chosen=[^ ]*) (ranked=[^ ]*).*/\1 \2 \3/' | sort -u
}
# shown <label> <scenario>: outcome, candidates tried, the one chosen and the
# rank, one line per job and distinct result.
shown() {
    { grep -E "^[a-z]+ run=" "${results}/$1/$2.txt" || true; } |
        sed -E 's/ run=[0-9]+ seconds=[0-9a-z]+//; s/ nodes: .*//; s/ claim=.*(tried=)/ \1/; s/ chosen-was-tried-last=.*//' | sort -u
}
# tried_count <label> <scenario> <job>: the number of candidates, per distinct result.
tried_count() {
    searched "$1" "$2" "$3" | sed -E 's/.* tried=([^ ]*) .*/\1/' | awk -F, '{ print ($1 == "none" ? 0 : NF) }' | sort -u | paste -sd/ -
}
field() { sed -E "s/.* $1=([^ ]*).*/\1/"; }
pvc_view() {
    # pvc_view <label> <job>
    { grep -E "^$2 run=" "${results}/$1/pvc.txt" || true; } |
        sed -E 's/ run=[0-9]+ seconds=[0-9a-z]+//; s/ racks=[^ ]*//; s/ tried=[^ ]*//; s/ ranked=[^ ]*//; s/ pod-with-the-claim:.*//' | sort -u
}
same() {
    # same <description> <file a> <file b>
    if diff "$2" "$3" >/dev/null; then echo "same: $1"; else echo "DIFFERENT: $1"; diff "$2" "$3" | cut -c1-330 | head -8 || true; status=1; fi
}
expect() {
    # expect <description> <actual> <expected>
    if [[ "$2" == "$3" ]]; then echo "as expected: $1: $2"; else echo "NOT AS EXPECTED: $1: $2 (expected $3)"; status=1; fi
}

echo "# Configurations"
for label in "${labels[@]}" toggle; do
    have "${label}" environment.txt || continue
    echo "${label}: $(sed -n 's/^image: //p' "${results}/${label}/environment.txt"); binary in the pod $(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${results}/${label}/environment.txt" | cut -c1-16), in the local image $(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "${results}/${label}/environment.txt" | cut -c1-16); arguments $(sed -n 's/^ *arguments: \(.*\)$/\1/p' "${results}/${label}/environment.txt" | sed -n 1p)"
    expect "${label}: the binary in the pod is the one of the local image" \
        "$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${results}/${label}/environment.txt")" \
        "$(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "${results}/${label}/environment.txt")"
done
# One scheduler from the first job to the last: the pod that was the only
# scheduler pod when the scenarios started is the only one at the end, and
# every job has the record of its search in the log of that pod.
for label in "${labels[@]}"; do
    have "${label}" environment.txt && have "${label}" options.txt || continue
    expect "${label}: scheduler pods in the cluster when the scenarios started / at the end" \
        "$(sed -n 's/^scheduler pods in the cluster, terminating ones included: //p' "${results}/${label}/environment.txt") / $(sed -n 's/^scheduler pods in the cluster at the end, terminating ones included: //p' "${results}/${label}/options.txt")" \
        "$(sed -n 's/^scheduler pod: //p' "${results}/${label}/environment.txt") / $(sed -n 's/^scheduler pod: //p' "${results}/${label}/environment.txt")"
    expect "${label}: jobs without a record of their search, of $(cat "${results}/${label}"/*.txt | { grep -cE '^[a-z]+ run=[0-9]+ seconds=' || true; }) jobs" \
        "$(cat "${results}/${label}"/*.txt | { grep -cE '^[a-z]+ run=[0-9]+ seconds=.* tried=none ' || true; })" 0
done
binary() { sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${results}/$1/environment.txt"; }
for label in base-key; do have "${label}" environment.txt && expect "${label} runs the binary of base" "$(binary "${label}")" "$(binary base)"; done
for label in alone rank on on-all toggle; do have "${label}" environment.txt && expect "${label} runs the binary of off" "$(binary "${label}")" "$(binary off)"; done
expect "off does not run the binary of base" "$([[ "$(binary off)" != "$(binary base)" ]] && echo different)" different

echo
echo "# Where the jobs ran, and the candidates of the job that were tried in the first session"
for scenario in zones bestfails plain waits waits-all differs elastic; do
    echo "## ${scenario}"
    for label in "${labels[@]}"; do
        have "${label}" "${scenario}.txt" || continue
        shown "${label}" "${scenario}" | sed "s/^/${label}: /"
    done
    for label in "${labels[@]}"; do
        have "${label}" "${scenario}-released.txt" || continue
        sed "s/^/${label}: /" "${results}/${label}/${scenario}-released.txt"
    done
    [[ "${scenario}" == waits-all ]] || continue
    for label in "${labels[@]}"; do
        have "${label}" waits-all-sessions.txt || continue
        sed "s/^/${label}: /" "${results}/${label}/waits-all-sessions.txt"
    done
done
echo "## pvc"
for label in "${labels[@]}"; do
    have "${label}" pvc.txt || continue
    { pvc_view "${label}" pvcfirst; pvc_view "${label}" pvclast; } | sed "s/^/${label}: /"
done
echo "## nofit"
for label in "${labels[@]}"; do
    have "${label}" nofit.txt || continue
    echo "${label}: $(sed -n '1,5p' "${results}/${label}/nofit.txt" | paste -sd';' - | sed 's/  */ /g'); $(tail -1 "${results}/${label}/nofit.txt"); sha256 of what the PodGroup and the pods report: $(sha256sum < "${results}/${label}/nofit-reported.txt" | cut -c1-16)"
done
echo "## ghost (not about P6): HyperNodes deleted while their parent lists them"
for label in "${labels[@]}"; do
    have "${label}" ghost.txt || continue
    sed "s/^/${label}: /" "${results}/${label}/ghost.txt" | cut -c1-260
done
echo "## options and warnings logged by the scheduler"
for label in "${labels[@]}"; do
    have "${label}" options.txt || continue
    echo "${label}: $(grep -E '^(sessions|log lines|restarts)' "${results}/${label}/options.txt" | sed -E "s/log lines '([^']*)'/'\1'/" | paste -sd';' -)"
done

compare_all() {
    # compare_all <a> <b> <scenarios>: where the jobs ran and what was tried.
    local a="$1" b="$2" scenario
    for scenario in $3; do
        have "${a}" "${scenario}.txt" && have "${b}" "${scenario}.txt" || continue
        same "${scenario}: where the jobs ran, ${a} and ${b}" <(outcome "${a}" "${scenario}") <(outcome "${b}" "${scenario}")
    done
}
compare_search() {
    local a="$1" b="$2" scenario
    for scenario in $3; do
        have "${a}" "${scenario}.txt" && have "${b}" "${scenario}.txt" || continue
        same "${scenario}: candidates tried and chosen, ${a} and ${b}" <(searched "${a}" "${scenario}") <(searched "${b}" "${scenario}")
    done
}
compare_nofit() {
    have "$1" nofit-reported.txt && have "$2" nofit-reported.txt || return 0
    same "nofit: what the PodGroup and the pods report, $1 and $2 (byte for byte, node names as racks)" "${results}/$1/nofit-reported.txt" "${results}/$2/nofit-reported.txt"
}
compare_pvc() {
    have "$1" pvc.txt && have "$2" pvc.txt || return 0
    same "pvc: pods running, claim, volume, $1 and $2" <(pvc_view "$1" pvcfirst; pvc_view "$1" pvclast) <(pvc_view "$2" pvcfirst; pvc_view "$2" pvclast)
}
# --- waits-all: the job can only wait, in whichever zone -------------------------
# per_run <label> <file> <field>: the distinct values of the field over the runs.
per_run() { { grep -E '^waitsall run=' "${results}/$1/$2" || true; } | field "$3" | sort -u | paste -sd, -; }
# waiting_in <label>: the candidates the sessions left the job in while it
# waited, over all runs, without the number of sessions.
waiting_in() { { grep -E '^waitsall run=' "${results}/$1/waits-all-sessions.txt" || true; } | field left-in | sed -E 's/x[0-9]+//g' | tr ',' '\n' | sort -u | paste -sd, -; }
# waitsall_view <label>: where the job waited and where it ran once the
# terminating pods were removed, one line per distinct result.
waitsall_view() {
    echo "waited in: $(waiting_in "$1")"
    sed -E 's/ run=[0-9]+//; s/ all running after [0-9a-z]+ s;//; s/ nodes: .*//' "${results}/$1/waits-all-released.txt" | sort -u
}
compare_waitsall() {
    have "$1" waits-all-released.txt && have "$2" waits-all-released.txt || return 0
    same "waits-all: the zone the job waits in, and where it runs once the terminating pods are removed, $1 and $2" <(waitsall_view "$1") <(waitsall_view "$2")
}
every="zones bestfails plain waits waits-all differs elastic"

echo
echo "# base against base-key: the unmodified scheduler ignores the new keys"
compare_all base base-key "${every}"; compare_search base base-key "${every}"; compare_nofit base base-key; compare_pvc base base-key
echo
echo "# base against off: the changed scheduler without arguments"
compare_all base off "${every}"; compare_search base off "${every}"; compare_nofit base off; compare_pvc base off; compare_waitsall base off
if have base ghost.txt && have off ghost.txt; then
    same "ghost: where the job ran and which candidates were tried, base and off" \
        <(sed -n '1s/ seconds=[0-9a-z]*//p' "${results}/base/ghost.txt") <(sed -n '1s/ seconds=[0-9a-z]*//p' "${results}/off/ghost.txt")
fi
echo
echo "# off against alone: subGroupJobRankVerifyEnable without hyperNodeRankVerifyEnable is ignored"
compare_all off alone "${every}"; compare_search off alone "${every}"; compare_nofit off alone; compare_pvc off alone; compare_waitsall off alone
if have alone options.txt; then
    expect "alone: warnings logged (one scheduler start, $(sed -n 's/^sessions since the scheduler started: \([0-9]*\) .*/\1/p' "${results}/alone/options.txt") sessions)" \
        "$(sed -n "s/^log lines 'Argument subGroupJobRankVerifyEnable of action allocate is ignored': //p" "${results}/alone/options.txt")" 1
fi
for label in base base-key off rank on on-all; do
    have "${label}" options.txt || continue
    expect "${label}: warnings logged" "$(sed -n "s/^log lines 'Argument subGroupJobRankVerifyEnable of action allocate is ignored': //p" "${results}/${label}/options.txt")" 0
done
echo
echo "# off against rank: hyperNodeRankVerifyEnable alone still tries a job with SubGroups in every candidate"
compare_all off rank "${every}"; compare_nofit off rank; compare_waitsall off rank
compare_search off rank "zones bestfails waits waits-all differs elastic"
if have rank plain.txt; then
    expect "plain: candidates tried for a job without SubGroups, off / rank" "$(tried_count off plain plainrack) / $(tried_count rank plain plainrack)" "4 / 1"
fi
echo
echo "# rank against on: the job-level candidates of a job with SubGroups are ranked"
compare_all rank on "zones bestfails plain waits"; compare_search rank on plain; compare_nofit rank on; compare_nofit off on
if have on waits.txt && have rank waits.txt; then
    # R1 of the regression review: the rank puts first a rack in which the job
    # can only wait for a pod that is terminating. What is required is that a
    # job that is bound without the argument is bound with it.
    expect "waits: pods running while a pod is terminating, rank / on (R1 of the regression review when on is 0/2)" \
        "$(outcome rank waits | field running | paste -sd, -) / $(outcome on waits | field running | paste -sd, -)" "2/2 / 2/2"
    # The racks are ranked rack-1a (where the job can only wait), rack-1b. The
    # trial in rack-1a is discarded and the one in rack-1b, which makes the job
    # ready, is kept.
    for label in on on-all; do
        have "${label}" waits.txt || continue
        expect "waits, ${label}: candidates tried in the first session / rack the job runs in" \
            "$(searched "${label}" waits | field tried | paste -sd'|' -) / $(outcome "${label}" waits | field racks | paste -sd'|' -)" "rack-1a,rack-1b / rack-1b"
    done
fi
for label in on on-all; do
    have "${label}" waits-all.txt || continue
    # No zone makes the job ready. The zones are ranked zone-2, zone-1; the
    # trials in both are discarded, and the one in zone-2 is made again and kept.
    expect "waits-all, ${label}: pods running while the pods are terminating" "$(per_run "${label}" waits-all.txt running)" "0/4"
    expect "waits-all, ${label}: the best-ranked zone" "$({ grep -E '^waitsall run=' "${results}/${label}/waits-all.txt" || true; } | field ranked | sed -E 's/=.*//' | sort -u | paste -sd, -)" "zone-2"
    expect "waits-all, ${label}: candidates tried in the first session / the zone it left the job in" "$(per_run "${label}" waits-all.txt tried | tr ',' ' ') / $(per_run "${label}" waits-all.txt chosen)" "zone-2 zone-1 zone-2 / zone-2"
    expect "waits-all, ${label}: the zone the job was left in, over all sessions while it waited" "$(waiting_in "${label}")" "zone-2"
    expect "waits-all, ${label}: where the job runs once the terminating pods are removed, over the runs ($({ grep -cE '^waitsall run=' "${results}/${label}/waits-all-released.txt" || true; }) runs)" \
        "$(per_run "${label}" waits-all-released.txt running) $(per_run "${label}" waits-all-released.txt zones) $(per_run "${label}" waits-all-released.txt racks | tr ',' '+')" "4/4 zone-2 rack-2a+rack-2b"
done
if have on zones.txt; then
    for job in zhard zregion zsoft znone; do
        expect "zones/${job}: candidates tried, rank / on" "$(tried_count rank zones "${job}") / $(tried_count on zones "${job}")" "2 / 1"
    done
    expect "bestfails: candidates tried, rank / on" "$(tried_count rank bestfails bestfails) / $(tried_count on bestfails bestfails)" "2 / 2"
    expect "bestfails: order in which on tried the zones" "$(searched on bestfails | field tried | sort -u | paste -sd/ -)" "zone-1,zone-2"
    expect "differs: zone of the job, rank / on" "$(outcome rank differs | field zones | paste -sd, -) / $(outcome on differs | field zones | paste -sd, -)" "zone-2 / zone-1"
    expect "differs: candidates tried, rank / on" "$(tried_count rank differs differs) / $(tried_count on differs differs)" "2 / 1"
    expect "elastic: pods running and zone, rank / on" \
        "$(outcome rank elastic | field running | paste -sd, -) $(outcome rank elastic | field zones | paste -sd, -) / $(outcome on elastic | field running | paste -sd, -) $(outcome on elastic | field zones | paste -sd, -)" \
        "8/8 zone-2 / 4/8 zone-1"
    expect "nofit: trials of the job per session, rank / on" "$(sed -n 's/.*trials of the job per session: //p' "${results}/rank/nofit.txt") / $(sed -n 's/.*trials of the job per session: //p' "${results}/on/nofit.txt")" "2.0 / 2.0"
fi
for label in "${labels[@]}"; do
    have "${label}" nofit.txt || continue
    expect "nofit, ${label}: the PodGroup is not written while the job is pending" "$(sed -n 's/^resourceVersion of the PodGroup unchanged over 22 s: \([a-zA-Z]*\).*MODIFIED events in a watch of 22 s: \([0-9]*\)$/\1 \2/p' "${results}/${label}/nofit.txt")" "yes 0"
done
echo
echo "# pvc: the claim binds on first use"
# Where a unit is tried in every candidate, the trial in the chosen one is
# replayed after the trials in all of them, and the pod is bound with the
# volume state that the last trial left. The candidates are tried in the order
# of their names. Without any argument that holds for the job (zones) and for
# the SubGroup of the pod with the claim (racks: it goes to the first rack by
# name in both jobs), so the claim binds in neither job. With
# hyperNodeRankVerifyEnable alone the SubGroup keeps its trial and only the job
# is replayed: the claim binds when the chosen zone is the last one by name.
for label in base base-key off alone; do
    have "${label}" pvc.txt || continue
    expect "pvc, ${label}: the job goes to the first zone by name (pvcfirst): claim / pods running" "$(pvc_view "${label}" pvcfirst | field claim | paste -sd, -) / $(pvc_view "${label}" pvcfirst | field running | paste -sd, -)" "Pending / 5/6"
    expect "pvc, ${label}: the job goes to the last zone by name (pvclast): claim / pods running" "$(pvc_view "${label}" pvclast | field claim | paste -sd, -) / $(pvc_view "${label}" pvclast | field running | paste -sd, -)" "Pending / 5/6"
done
if have rank pvc.txt; then
    expect "pvc, rank: the job goes to the first zone by name (pvcfirst): claim / pods running" "$(pvc_view rank pvcfirst | field claim | paste -sd, -) / $(pvc_view rank pvcfirst | field running | paste -sd, -)" "Pending / 5/6"
    expect "pvc, rank: the job goes to the last zone by name (pvclast): claim / pods running" "$(pvc_view rank pvclast | field claim | paste -sd, -) / $(pvc_view rank pvclast | field running | paste -sd, -)" "Bound / 6/6"
fi
for label in on on-all; do
    have "${label}" pvc.txt || continue
    for job in pvcfirst pvclast; do
        expect "pvc, ${label}: ${job}: claim / pods running / volume on the node of the pod" \
            "$(pvc_view "${label}" "${job}" | field claim | paste -sd, -) / $(pvc_view "${label}" "${job}" | field running | paste -sd, -) / $(pvc_view "${label}" "${job}" | field volume-on-the-node-of-the-pod | paste -sd, -)" "Bound / 6/6 / yes"
    done
done
echo
echo "# on against on-all: with hyperNodeFitBoundEnable and deterministicTieBreakEnable as well"
compare_all on on-all "${every}"; compare_search on on-all "${every}"; compare_pvc on on-all; compare_waitsall on on-all
if have on-all nofit-reported.txt; then
    # hyperNodeFitBoundEnable changes what a job that is not placed reports (P4), so this is shown, not required to be the same.
    if diff "${results}/on/nofit-reported.txt" "${results}/on-all/nofit-reported.txt" >/dev/null; then
        echo "note: nofit: on and on-all report the same"
    else
        echo "note: nofit: on and on-all report differently ($(diff "${results}/on/nofit-reported.txt" "${results}/on-all/nofit-reported.txt" | grep -c '^[<>]') lines); hyperNodeFitBoundEnable changes what an unplaced job reports (P4)"
    fi
fi

if [[ -f "${results}/toggle/toggle.txt" ]]; then
    echo
    echo "# toggle: the arguments changed through the ConfigMap only"
    sed 's/^/    /' "${results}/toggle/toggle.txt" | cut -c1-400
    expect "toggle: the scheduler pod is the same before and after" "$(sed -n 's/^scheduler before: //p' "${results}/toggle/toggle.txt")" "$(sed -n 's/^scheduler after:  //p' "${results}/toggle/toggle.txt")"
    expect "toggle: distinct reports of the pending and the running job over the states" "$(sed -n 's/^distinct reports of trun and tpend over the states: \([0-9]*\) .*/\1/p' "${results}/toggle/toggle.txt")" 1
    expect "toggle: candidates of the probe job tried, by state" "$(sed -n 's/.*candidates of the job tried: \([0-9]*\) .*/\1/p' "${results}/toggle/toggle.txt" | paste -sd' ' -)" "1 4 1 4 1 4 1"
    expect "toggle: warnings since each change, by state" "$(sed -n 's/^ *warnings since this change: \([0-9]*\) .*/\1/p' "${results}/toggle/toggle.txt" | paste -sd' ' -)" "0 0 1 0 1 0"
    expect "toggle: warnings since the scheduler started ($(sed -n 's/^sessions since the scheduler started: \([0-9]*\) .*/\1/p' "${results}/toggle/toggle.txt") sessions)" "$(sed -n 's/.*warnings since it started: //p' "${results}/toggle/toggle.txt")" 2
fi
echo
if [[ "${status}" == 0 ]]; then echo "RESULT: everything is as expected"; else echo "RESULT: at least one check failed (lines starting with DIFFERENT or NOT AS EXPECTED)"; fi
exit "${status}"
