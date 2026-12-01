#!/usr/bin/env bash
# Usage: PHASE=p5 compare.sh
#
# Prints what run.sh and toggle.sh recorded for the configurations of verify.sh
# side by side and checks it against what P5 (the decision record of the search
# for a HyperNode, allocate argument hyperNodeDecisionRecordEnable) is expected
# to do, check by check of the regression review (K1 .. K15,
# subagents/p5-regression-review.md §5.3):
#   - every scheduler pod ran the binary of the image it was given, with the
#     arguments it was given, and was not restarted;
#   - without the argument, and with the argument alone, nothing of the record
#     is reported, logged or exported, and the changed scheduler records what
#     the scheduler before P5 records with the same other arguments: texts,
#     events, pod conditions, writes, nodes, kinds of log lines, metric families;
#   - with the argument (and hyperNodeRankVerifyEnable) every job for which no
#     HyperNode is found reports the summary that is expected for it, the
#     message without the part "Search:" is the message of the scheduler before
#     P5, byte for byte, and the pods report what they report without it;
#   - the PodGroups and pods are written as often as without the argument,
#     except where the reviews say they are not (K4, K15), which is measured;
#   - the metrics, the log lines, the ConfigMap switch and the rollback.
# Every check prints "ok" or "NOT AS EXPECTED"; the last line is
# "RESULT: everything is as expected" or "RESULT: <n> deviations", and the
# exit status is 1 if a check is not ok. "note" lines are measurements that
# are reported and not judged.
#
# The expected summaries are derived from the cases of the regression review
# (evidence/p5/regression-review/zz_p5regr_cases_test.go and
# runs/cases-session1.txt) for the layouts of run.sh, which reproduce them with
# slots in place of CPUs. Four expectations depend on the commit under test
# and are read from expect.env (EXPECT_ENV names another file).
set -uo pipefail
export LC_ALL=C
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PHASE="${PHASE:-p5}"
results="${RESULTS:-${here}/results-${PHASE}}"
# shellcheck source=expect.env
source "${EXPECT_ENV:-${here}/expect.env}"
status=0
deviations=0
# The configurations in which the argument is in effect, and for each
# configuration the one it is compared with: the scheduler before P5 (for
# base-key and alone the unmodified one) with the same other arguments.
with=(on-fit on on-all on-random on-cache on-v3)
declare -A twin=([off]=before [on-fit]=before [on]=before-rank [on-all]=before-all [on-random]=before-rank [on-cache]=before-cache [on-v3]=before-v3 [base-key]=base [alone]=base [preempt]=preempt-before)
compared=(off on-fit on on-all on-random on-cache on-v3 base-key alone)
every=(base base-key before off on-fit before-rank on before-all on-all on-random before-cache on-cache alone before-v3 on-v3)
ranked=(before off on-fit before-rank on before-all on-all on-random before-v3 on-v3)
pending_jobs="c01 c00 cfit csg cnt c10 k13 cvj"
families_of_the_record="volcano_hypernode_search_candidates,volcano_hypernode_search_candidates_left_out,volcano_hypernode_search_decisions_total,volcano_hypernode_search_trials,volcano_hypernode_search_winner_rank"

dir() { echo "${results}/$1"; }
have() { [[ -s "$(dir "$1")/$2" ]]; }
planned() {
    # planned <label> [<scenario>]: whether verify.sh set out to run the configuration (and the scenario in it).
    local line
    line="$(grep -E "^$1 " "${results}/plan.txt" 2>/dev/null | tail -n 1)"
    [[ -n "${line}" ]] || return 1
    [[ -z "${2:-}" || " ${line#*scenarios: } " == *" $2 "* ]]
}
plan_of() { grep -E "^$1 " "${results}/plan.txt" 2>/dev/null | tail -n 1; }
field() { sed -n "s/.* $1=\([^ ]*\).*/\1/p" <<<" $2" | sed -n 1p; }
ok() { echo "ok: $*"; }
bad() { echo "NOT AS EXPECTED: $*"; status=1; deviations=$(( deviations + 1 )); }
note() { echo "note: $*"; }
section() { echo; echo "## $*"; }
row() { grep -E "^$3 " "$(dir "$1")/$2" 2>/dev/null | tail -n 1; }   # row <label> <file> <id>
value() { field "$4" "$(row "$1" "$2" "$3")"; }                        # value <label> <file> <id> <key>
plain() { tr '_' ' '; }
is_with() { [[ " ${with[*]} " == *" $1 "* ]]; }
fitted() { [[ " on-fit on-all on-cache on-v3 toggle preempt " == *" $1 "* ]]; }
cached() { [[ "$1" == *-cache ]]; }
# Without hyperNodeFitBoundEnable the job cfit is tried in the two racks that
# have the resources for it in all and room for two of its three pods. What its
# pods report then changes from session to session in an unchanged cluster:
# without hyperNodeRankVerifyEnable the reason of the rack that was tried last,
# with it the node that a pod "can possibly be assigned to", which follows the
# tie round. The pods are written in every session, by the unmodified scheduler
# and by the scheduler before P5 as well. Their writes and texts are reported
# and not compared in these configurations.
unfitted() { [[ " base base-key alone before-rank on on-random " == *" $1 "* ]]; }
unstable() { unfitted "$1" && [[ "$2" == cfit ]]; }
cfit_pods() { if unfitted "$1"; then grep -vE '^\{"pod":"cfit-|^\{"kind":"Pod","name":"cfit-' || true; else cat; fi; }
expect() {
    # expect <description> <actual> <expected>
    if [[ "$2" == "$3" ]]; then ok "$1 ($2)"; else bad "$1: expected $3, is $2"; fi
}
matches() {
    # matches <description> <actual> <extended regular expression for the whole value>
    if grep -qxE -e "$3" <<<"$2"; then ok "$1 ($2)"; else bad "$1: $2 is not $3"; fi
}
within() {
    # within <description> <actual> <low> <high>
    if [[ "$2" =~ ^-?[0-9]+$ ]] && (( $2 >= $3 && $2 <= $4 )); then ok "$1 ($2, expected $3..$4)"; else bad "$1: $2 is not within $3..$4"; fi
}

# --- the summaries ---------------------------------------------------------------
verdict='(failed verification|skipped by resources|not selected|not evaluated)'
counts="[0-9]+ ${verdict}(, [0-9]+ ${verdict})*"
tier_name='[A-Za-z0-9.-]+'
# With more than 8 tiers, or more than 512 bytes, the widest tiers are counted in front ("3 wider tiers not listed; ",
# a3f12ac8e); the reviewed tip 9b972fccd counted the tiers it left out at the end ("; and 2 more tiers").
summary_re="no placement (found|exists), (no hyperNode is available|([0-9]+ wider tiers? not listed; )?${tier_name}: ${counts}(; ${tier_name}: ${counts})*(; and [0-9]+ more tiers)?)"
strip_search() { sed -E "s/; Search: ${summary_re}//g"; }
tiers_in_order() {
    # tiers_in_order "<tier>: <counts>; <tier>: <counts>...", written from the
    # narrowest tier to the widest: in the order of expect.env.
    if [[ "${SEARCH_TIER_ORDER}" == widest-first ]]; then
        awk -F'; ' '{ for (i = NF; i >= 1; i--) printf "%s%s", $i, (i > 1 ? "; " : "\n") }' <<<"$1"
    else
        echo "$1"
    fi
}
half="2 failed verification, 2 skipped by resources"
expected() {
    # expected <label> <job> [k4]: the summary the job is expected to report
    # in the configuration ("none": no part "Search:"); with k4: after the
    # extra occupant of n4 was deleted.
    local label="$1" job="$2" state="${3:-}" kind="found" tiers=""
    if ! is_with "${label}" && [[ "${label}" != toggle ]]; then echo none; return; fi
    case "${job}" in
    c01|tp1) tiers="rack: ${half}"; if [[ "${state}" == k4 ]]; then tiers="rack: 3 failed verification, 1 skipped by resources"; fi ;;
    c00|tp2) kind=exists; tiers="rack: 4 skipped by resources" ;;
    cbf) tiers="rack: 3 failed verification, 1 skipped by resources" ;;
    cfit) if fitted "${label}"; then kind=exists; tiers="rack: 4 skipped by resources"; else tiers="rack: ${half}"; fi ;;
    csg) tiers="rack: ${half}; zone: 1 failed verification, 1 skipped by resources" ;;
    cnt) tiers="rack: ${half}; zone: 1 failed verification, 1 skipped by resources; region: 1 failed verification; tier-4: 1 failed verification" ;;
    c10) echo "no placement exists, no hyperNode is available"; return ;;
    k13) kind=exists; tiers="rack: 4 skipped by resources; zone: 2 skipped by resources; region: 1 skipped by resources; tier-4: 1 skipped by resources" ;;
    cvj) tiers="rack: 2 failed verification" ;;
    c07a) echo none; return ;;
    c07b) kind=exists; tiers="rack: 2 skipped by resources" ;;
    c03)
        case "${label}" in
        on-all) kind=exists; tiers="rack: 2 skipped by resources; zone: 1 skipped by resources; region: 1 skipped by resources" ;;
        on-fit) kind=exists; tiers="rack: 2 skipped by resources; zone: 1 skipped by resources" ;;
        *) tiers="rack: 2 skipped by resources; zone: 1 failed verification" ;;
        esac ;;
    c04) if [[ "${label}" == on-all ]]; then kind=exists; tiers="rack: 3 skipped by resources"; else tiers="rack: ${half}"; fi ;;
    *) echo "?"; return ;;
    esac
    echo "no placement ${kind}, $(tiers_in_order "${tiers}")"
}
adds_up() {
    # adds_up: for a message it reads: whether, tier by tier, the counts of the
    # part "Search:" add up to the HyperNodes that the part "HyperNode:"
    # reports as available. Prints "yes", "no: <tier> <sum> of <available>", or
    # "-" for a message without counts.
    awk '{
        if (!match($0, /; Search: no placement (found|exists), /)) { print "-"; exit }
        search = substr($0, RSTART + RLENGTH)
        if (!match($0, /HyperNode: [0-9]+\/[0-9]+ hyperNodes available( \([^)]*\))?: /)) { print "no: no part HyperNode:"; exit }
        tiers = substr($0, RSTART + RLENGTH)
        n = split(tiers, part, "; ")
        for (i = 1; i <= n; i++) {
            if (part[i] !~ /^[A-Za-z0-9.-]+ [0-9]+\/[0-9]+( \(.*\))?$/) break
            split(part[i], word, " "); split(word[2], number, "/"); available[word[1]] = number[1]
        }
        if (search ~ /^no hyperNode is available/) {
            for (t in available) if (available[t] != 0) { print "no: " t " has " available[t] " available"; exit }
            print "yes"; exit
        }
        n = split(search, part, "; "); checked = 0
        for (i = 1; i <= n; i++) {
            if (i == 1 && part[i] ~ /^[0-9]+ wider tiers? not listed$/) continue
            if (part[i] !~ /^[A-Za-z0-9.-]+: [0-9]+ /) break
            t = part[i]; sub(/:.*/, "", t); rest = part[i]; sub(/^[^:]*: /, "", rest)
            sum = 0; m = split(rest, c, ", ")
            for (j = 1; j <= m; j++) { split(c[j], w, " "); sum += w[1] }
            if (!(t in available) || sum != available[t]) { print "no: " t " " sum " of " (t in available ? available[t] : "none"); exit }
            checked++
        }
        print (checked > 0 ? "yes" : "no: no tier")
    }'
}
sections_of() {
    # sections_of <file> <id>...: the sections "# <id>..." of the file (all without ids).
    local file="$1"; shift
    if [[ $# -eq 0 ]]; then cat "${file}"; return; fi
    awk -v ids=" $* " '/^# / { id = $2; sub(/:$/, "", id); keep = index(ids, " " id " ") > 0 } keep' "${file}"
}
# settled: without the event of a PodGroup whose pods did not exist yet (the
# controller of a Volcano Job creates them after the PodGroup; whether a
# session falls in between is a matter of timing).
settled() { grep -vE '"reason":"Unschedulable","message":"0/0 tasks in gang unschedulable: pod group is not ready, [0-9]+ minAvailable"' || true; }
same_text() {
    # same_text <description> <label> <other label> <file> [<id>...]: the file
    # of the label without the parts "Search:" is the file of the other label.
    local description="$1" a="$2" b="$3" file="$4" left right; shift 4
    if ! have "${a}" "${file}" || ! have "${b}" "${file}"; then return 0; fi
    left="$(sections_of "$(dir "${a}")/${file}" "$@" | strip_search | settled | cfit_pods "${a}" | uniq)"; right="$(sections_of "$(dir "${b}")/${file}" "$@" | settled | cfit_pods "${a}" | uniq)"
    if [[ "${left}" == "${right}" ]]; then
        ok "${a} without \"Search:\" = ${b}: ${description} ($(grep -c . <<<"${left}") lines, $(sections_of "$(dir "${a}")/${file}" "$@" | grep -c '; Search: ' || true) with the part in ${a}, $(grep -c '; Search: ' <<<"${right}" || true) in ${b})"
    else
        bad "${a} without \"Search:\" differs from ${b}: ${description}"; diff <(echo "${left}") <(echo "${right}") | cut -c1-420 | sed -n '1,6s/^/    /p'
    fi
}
grouped() {
    # grouped <file> <id> <key>... : the values of the keys of the record of
    # the id, configurations with the same values together.
    local file="$1" id="$2" label cell line key; shift 2
    local -A by_cell=(); local order=()
    for label in "${every[@]}" preempt-before preempt; do
        have "${label}" "${file}" || continue
        line="$(row "${label}" "${file}" "${id}")"
        [[ -n "${line}" ]] || continue
        cell=""
        for key in "$@"; do cell+="${cell:+ }${key}=$(field "${key}" "${line}")"; done
        if [[ -z "${by_cell[${cell}]:-}" ]]; then order+=("${cell}"); fi
        by_cell["${cell}"]+="${by_cell[${cell}]:+, }${label}"
    done
    for cell in "${order[@]}"; do printf '    %-58s %s\n' "${by_cell[${cell}]}:" "$(plain <<<"${cell}" | cut -c1-400)"; done
}

echo "# P5 Kind verification: comparison of the configurations"
echo "results: ${results}"
cat "${results}/commits.txt" 2>/dev/null | sed 's/^/    /'
echo "expectations that depend on the commit: SEARCH_TIER_ORDER=${SEARCH_TIER_ORDER} SEARCH_WITH_PIPELINED=${SEARCH_WITH_PIPELINED} SEARCH_OF_READY_JOB=${SEARCH_OF_READY_JOB} SEARCH_WITH_REQUESTLESS_ALLOCATED=${SEARCH_WITH_REQUESTLESS_ALLOCATED}"

# --- what ran ------------------------------------------------------------------
section "Configurations that ran"
if [[ ! -s "${results}/plan.txt" ]]; then bad "no configuration was run (no plan.txt)"; fi
if [[ -n "${FAILED_CONFIGS:-}" ]]; then bad "configurations whose script failed:${FAILED_CONFIGS}"; fi
while read -r label rest; do
    [[ -n "${label}" ]] || continue
    missing=""
    for scenario in ${rest#*scenarios: }; do
        if ! have "${label}" "${scenario}.txt"; then missing+=" ${scenario}"; fi
    done
    if [[ -z "${missing}" ]]; then ok "${label}: every scenario left its record (${rest#*scenarios: })"; else bad "${label}: no record of${missing}"; fi
done < "${results}/plan.txt"

# --- the scheduler pods ---------------------------------------------------------
section "Scheduler pods: image, binary, arguments, restarts"
options_expected() {
    # options_expected <label>: the options the scheduler of the configuration is expected to log.
    local line arguments image key name text="" any=0 value
    line="$(plan_of "$1")"; arguments="$(field arguments "${line}")"; image="$(field image "${line}")"
    for key in deterministicTieBreak hyperNodeRankVerify hyperNodeFitBound subGroupJobRankVerify hyperNodeQueueNodeFilter subJobOrderRetry; do
        if [[ "${arguments}" == *"\"${key}Enable\":true"* ]]; then value=true; any=1; else value=false; fi
        text+="${text:+ }${key}=${value}"
    done
    if [[ "${image}" == dev-015-p5 ]]; then
        if [[ "${arguments}" == *'"hyperNodeDecisionRecordEnable":true'* && "${arguments}" == *'"hyperNodeRankVerifyEnable":true'* ]]; then text+=" hyperNodeDecisionRecord=true"; else text+=" hyperNodeDecisionRecord=false"; fi
    fi
    if [[ "${image}" != dev-* || "${any}" == 0 ]]; then echo "none (they are logged when one is on)"; else echo "${text}"; fi
}
while read -r label rest; do
    [[ -n "${label}" && "${label}" != toggle ]] || continue
    environment="$(dir "${label}")/environment.txt"
    if [[ ! -s "${environment}" ]]; then bad "${label}: no environment.txt"; continue; fi
    image="$(field image "${label} ${rest}")"
    instances="$(grep -c '^--- instance ' "${environment}")"
    wrong=""
    [[ "$(grep -c "^image: volcanosh/vc-scheduler:${image}\$" "${environment}")" == "${instances}" ]] || wrong+=" image"
    [[ "$(grep -c 'restarts=0$' <(grep '^scheduler pod: ' "${environment}"))" == "${instances}" ]] || wrong+=" restarts-at-the-start"
    pod_sums="$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${environment}" | sort -u)"; image_sums="$(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "${environment}" | sort -u)"
    [[ -n "${pod_sums}" && "${pod_sums}" == "${image_sums}" && "$(grep -c . <<<"${pod_sums}")" == 1 ]] || wrong+=" sha256"
    [[ "$(sed -n 's/^search options the scheduler logged: //p' "${environment}" | sort -u)" == "$(options_expected "${label}")" ]] || wrong+=" options"
    [[ "$(grep -c "verbosity $(field verbosity "${label} ${rest}")," <(grep '^--- instance ' "${environment}"))" == "${instances}" ]] || wrong+=" verbosity"
    if [[ "$(field cache "${label} ${rest}")" == on ]]; then gates="${instances}"; else gates=0; fi
    [[ "$(grep -c 'feature-gates=UnschedulableJobCache=true' <(grep '^args: ' "${environment}"))" == "${gates}" ]] || wrong+=" cache-gate"
    ends=0
    for file in "$(dir "${label}")"/instance-*.txt; do
        [[ -s "${file}" ]] || continue
        ends=$(( ends + 1 )); n="${file##*instance-}"; n="${n%.txt}"
        uid_start="$(awk -v n="${n}" '/^--- instance / { on = ($3 == n ":") } on && /^scheduler pod: / { print $4 }' "${environment}")"
        end="$(sed -n 's/^scheduler at the end: //p' "${file}")"
        [[ -n "${uid_start}" && "${end}" == *" ${uid_start} restarts=0 image=volcanosh/vc-scheduler:${image}" ]] || wrong+=" pod-at-the-end-of-instance-${n}"
        [[ "$(sed -n 's/^scheduler pods in the cluster at the end, terminating ones included: //p' "${file}")" != *,* ]] || wrong+=" two-pods-in-instance-${n}"
        grep -q '^log follower alive at the end: yes' "${file}" || wrong+=" log-follower-of-instance-${n}"
        [[ "$(sed -n 's/^log lines of the record: .* inconsistent=//p' "${file}")" == 0 ]] || wrong+=" inconsistent-record-in-instance-${n}"
    done
    [[ "${ends}" == "${instances}" ]] || wrong+=" instances-finished(${ends}/${instances})"
    summary="${instances} scheduler pods, image ${image}, sha256 of /vc-scheduler ${pod_sums:0:16}, options: $(options_expected "${label}")"
    if [[ -z "${wrong}" ]]; then ok "${label}: ${summary}; each ran the binary of its image, was the only scheduler pod and was not restarted"; else bad "${label}: ${summary}: wrong:${wrong}"; fi
done < "${results}/plan.txt"
sums="$(for label in "${every[@]}" preempt-before preempt; do
    planned "${label}" && [[ -s "$(dir "${label}")/environment.txt" ]] && echo "$(field image "$(plan_of "${label}")") $(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "$(dir "${label}")/environment.txt" | sort -u | paste -sd, -)"
done | sort -u)"
echo "${sums}" | sed 's/^/    binary of image /'
expect "the three images hold three different binaries" "$(awk '{ print $2 }' <<<"${sums}" | sort -u | grep -c .)" "$(awk '{ print $1 }' <<<"${sums}" | sort -u | grep -c .)"
errors=""
for label in "${every[@]}" preempt-before preempt; do
    for file in "$(dir "${label}")"/instance-*.txt; do
        [[ -s "${file}" ]] || continue
        n="$(sed -n 's/^error lines (klog severity E) and panics: //p' "${file}")"
        if [[ "${n}" != 0 ]]; then errors+="${label}/$(basename "${file}" .txt)=${n} "; fi
    done
done
note "error lines in the scheduler logs (instances with any): ${errors:-none}"
for label in "${every[@]}" preempt-before preempt; do
    for file in "$(dir "${label}")"/instance-*.txt; do
        [[ -s "${file}" ]] || continue
        sed -n '/^error lines/,/^series of the record at the start/p' "${file}" | sed '1d;$d'
    done
done | sed -E 's/^ +[0-9]+ [0-9:.]+ /    /' | sort | uniq -c | sort -rn | sed -n '1,6p'

# --- K1: the argument alone -------------------------------------------------------
section "K1: the argument without hyperNodeRankVerifyEnable; warnings"
for label in "${every[@]}" preempt-before preempt; do
    planned "${label}" || continue
    ignored=""; unparsed=0
    for file in "$(dir "${label}")"/instance-*.txt; do
        [[ -s "${file}" ]] || continue
        ignored+="${ignored:+,}$(sed -n "s/^log lines 'Argument .* is ignored': //p" "${file}")"
        unparsed=$(( unparsed + $(sed -n "s/^log lines 'Could not parse argument .*': //p" "${file}") ))
    done
    if [[ "${label}" == alone ]]; then
        matches "alone: the warning that the argument is ignored is logged once by every scheduler pod (instances: ${ignored})" "${ignored}" '1(,1)*'
        sed -n '/is ignored.: 1$/{n;p;}' "$(dir alone)/instance-1.txt" 2>/dev/null | sed -n '1p'
    else
        matches "${label}: no warning that the argument is ignored" "${ignored}" '0(,0)*'
    fi
    expect "${label}: no warning that the argument cannot be parsed" "${unparsed}" 0
done

# --- the texts ---------------------------------------------------------------------
section "K2, K5, K13, K14: what the jobs for which no HyperNode is found report"
echo "  the part \"Search:\" of the Unschedulable condition of the PodGroup, by job"
for job in ${pending_jobs}; do echo "  ${job}"; grouped pending.txt "${job}" search; done
for job in c07a c07b; do echo "  ${job}"; grouped wait.txt "${job}" running search; done
echo "  c03 (usable region)"; grouped region.txt c03 search
echo "  c04 (queue that is limited to some nodes)"; grouped queue.txt c04 search
check_summary() {
    # check_summary <label> <file> <job>: the summary of the job is the expected one.
    local label="$1" file="$2" job="$3" line search want logged
    have "${label}" "${file}" || return 0
    line="$(row "${label}" "${file}" "${job}")"
    if [[ -z "${line}" ]]; then bad "${label}: no record of ${job} in ${file}"; return 0; fi
    search="$(field search "${line}" | plain)"; want="$(expected "${label}" "${job}")"
    logged="$(field log-summaries "${line}" | tr '|' '\n' | sed -E 's/^[0-9]+x//' | plain | sort -u | paste -sd'|' -)"
    if cached "${label}"; then
        # A job that the cache leaves out reports the short text until it is searched again.
        if [[ ( "${search}" == "${want}" || "${search}" == none ) && ( "${logged}" == "${want}" || "${logged}" == none ) ]]; then
            ok "${label}: ${job} reports \"${search}\"; the summaries the scheduler logged: ${logged} (searched in $(field searched-sessions "${line}") sessions, left out by the cache in $(field skipped-sessions "${line}"))"
        else
            bad "${label}: ${job} reports \"${search}\" and the scheduler logged \"${logged}\"; expected \"${want}\" or, while the cache leaves it out, none"
        fi
    elif [[ "${search}" == "${want}" ]]; then
        ok "${label}: ${job} reports \"${search}\""
    else
        bad "${label}: ${job} reports \"${search}\", expected \"${want}\""
    fi
    if [[ "${search}" != none ]] && ! grep -qxE -e "${summary_re}" <<<"${search}"; then bad "${label}: the summary of ${job} does not have the form of the user guide: ${search}"; fi
    if is_with "${label}" && [[ "$(field verbosity "$(plan_of "${label}")")" == 4 && "${want}" != none ]] && ! cached "${label}" && [[ "${logged}" != "${want}" ]]; then
        bad "${label}: the scheduler logged \"${logged}\" for ${job} in the sessions observed, expected only \"${want}\""
    fi
}
for label in "${every[@]}"; do
    planned "${label}" || continue
    for job in ${pending_jobs}; do check_summary "${label}" pending.txt "${job}"; done
    for job in c07a c07b; do check_summary "${label}" wait.txt "${job}"; done
    check_summary "${label}" region.txt c03
    check_summary "${label}" queue.txt c04
done
section "The part \"Search:\" appears nowhere without the argument, and in no pod"
for label in "${every[@]}" preempt-before preempt; do
    planned "${label}" || continue
    files="$(ls "$(dir "${label}")"/*-reported.txt "$(dir "${label}")"/*-events.txt "$(dir "${label}")"/*-messages.txt 2>/dev/null)"
    [[ -n "${files}" ]] || continue
    # shellcheck disable=SC2086
    total="$(cat ${files} | grep -c 'Search: ' || true)"
    # shellcheck disable=SC2086
    in_pods="$(cat ${files} | grep -E '^\{"pod":|^\{"kind":"Pod"' | grep -c 'Search: ' || true)"
    if is_with "${label}" || [[ "${label}" == preempt ]]; then
        expect "${label}: no pod condition and no pod event holds the part (lines with the part: ${total})" "${in_pods}" 0
    else
        expect "${label}: no condition and no event holds the part" "${total}" 0
    fi
done
section "The counts of every summary add up to the HyperNodes the part \"HyperNode:\" reports as available"
for label in "${with[@]}"; do
    planned "${label}" || continue
    total=0; wrong=""
    while IFS= read -r message; do
        [[ "${message}" == *"; Search: "* ]] || continue
        total=$(( total + 1 ))
        answer="$(adds_up <<<"${message}")"
        if [[ "${answer}" != yes ]]; then wrong+="${answer} in: ${message:0:300}"$'\n'; fi
    done < <(cat "$(dir "${label}")"/*-reported.txt 2>/dev/null | { grep '^{"podgroup":"condition","type":"Unschedulable"' || true; } | jq -r '.message' | sort -u)
    if [[ "${total}" == 0 ]]; then bad "${label}: no Unschedulable condition with a summary"
    elif [[ -z "${wrong}" ]]; then ok "${label}: ${total} distinct messages with a summary, tier by tier"
    else bad "${label}: counts that do not add up"; sed -n '1,4s/^/    /p' <<<"${wrong}"; fi
done

section "K2: the message without the part \"Search:\" is the message of the scheduler before P5; the pods report the same"
for label in "${compared[@]}"; do
    planned "${label}" && planned "${twin[${label}]}" || continue
    other="${twin[${label}]}"
    same_text "pending: conditions of the PodGroups and of the pods" "${label}" "${other}" pending-reported.txt
    same_text "pending: events of the PodGroups, the pods and the Volcano Job" "${label}" "${other}" pending-events.txt
    same_text "pending, after the extra occupant was deleted: conditions" "${label}" "${other}" pending-k4-reported.txt
    same_text "restart: conditions" "${label}" "${other}" restart-reported.txt
    same_text "launcher: conditions" "${label}" "${other}" launcher-reported.txt
    same_text "launcher: events" "${label}" "${other}" launcher-events.txt
    same_text "region: conditions" "${label}" "${other}" region-reported.txt c03
    same_text "region: events" "${label}" "${other}" region-events.txt c03
    same_text "wait: conditions of c07a, c07b and c14b" "${label}" "${other}" wait-reported.txt c07a c07b c14b
    same_text "wait: events of c07b and c14b" "${label}" "${other}" wait-events.txt c07b c14b
    same_text "queue: conditions" "${label}" "${other}" queue-reported.txt
    same_text "queue: events" "${label}" "${other}" queue-events.txt
    same_text "elastic: conditions" "${label}" "${other}" elastic-reported.txt
    same_text "elastic: events" "${label}" "${other}" elastic-events.txt
done

section "K13: a message of about 1 kB; the event of the PodGroup holds the whole message of the condition"
for label in "${every[@]}"; do
    planned "${label}" pending || continue
    wrong=""
    for job in ${pending_jobs}; do unstable "${label}" "${job}" || [[ "$(value "${label}" pending.txt "${job}" event-of-the-message)" == yes ]] || wrong+=" ${job}"; done
    if [[ -z "${wrong}" ]]; then ok "${label}: every PodGroup has an Unschedulable event with the message of its Unschedulable condition (bytes: $(for job in ${pending_jobs}; do printf '%s=%s ' "${job}" "$(value "${label}" pending.txt "${job}" message-bytes)"; done))"
    else bad "${label}: no Unschedulable event with the message of the condition for:${wrong}"; fi
    if is_with "${label}" && ! cached "${label}"; then
        within "${label}: bytes of the message of k13" "$(value "${label}" pending.txt k13 message-bytes)" 950 1300
        expect "${label}: the event of k13 holds as many bytes as the condition" "$(sed -n 's/^event (\([0-9]*\) bytes): .*/\1/p' "$(dir "${label}")/pending-k13.txt" | sort -u | paste -sd, -)" "$(value "${label}" pending.txt k13 message-bytes)"
    fi
done
section "The event of the Volcano Job (PodGroupPending) carries the summary (regression review S5)"
for label in "${every[@]}"; do
    planned "${label}" pending || continue
    line="$(row "${label}" pending-vcjob.txt cvj)"
    if is_with "${label}" && ! cached "${label}"; then
        within "${label}: PodGroupPending events of the Volcano Job with the part \"Search:\"" "$(field with-the-summary "${line}")" 1 9
        within "${label}: PodGroupPending events that end with the message of the PodGroup" "$(field with-the-message-of-the-podgroup "${line}")" 1 9
    elif ! is_with "${label}"; then
        expect "${label}: PodGroupPending events of the Volcano Job with the part \"Search:\" (events: $(field job-events-pending "${line}"))" "$(field with-the-summary "${line}")" 0
    else
        note "${label}: PodGroupPending events of the Volcano Job: $(field job-events-pending "${line}"), with the part: $(field with-the-summary "${line}")"
    fi
done

# --- write traffic -------------------------------------------------------------------
section "K3: writes of the PodGroups and pods of jobs that stay pending in an unchanged cluster"
echo "  <job>: PodGroup writes since its creation / in the sessions observed, pod writes since their creation / in the sessions observed; events of the PodGroup: objects/sum of counts"
for label in "${every[@]}"; do
    planned "${label}" pending || continue
    printf '    %-13s sessions=%-3s' "${label}" "$(value "${label}" pending-writes.txt c01 sessions)"
    for job in ${pending_jobs}; do
        line="$(row "${label}" pending-writes.txt "${job}")"
        printf ' %s: %s/%s %s/%s ev %s;' "${job}" "$(field podgroup-writes "${line}")" "$(field podgroup-writes-in-the-window "${line}")" "$(field pod-writes "${line}")" "$(field pod-writes-in-the-window "${line}")" "$(value "${label}" pending.txt "${job}" unschedulable-events)"
    done
    echo
done
for label in "${every[@]}"; do
    planned "${label}" pending || continue
    sessions="$(value "${label}" pending-writes.txt c01 sessions)"
    within "${label}: sessions observed" "${sessions}" 20 60
    wrong=""
    for job in ${pending_jobs}; do
        line="$(row "${label}" pending-writes.txt "${job}")"
        if unstable "${label}" "${job}"; then
            [[ "$(field podgroup-writes-in-the-window "${line}")" == 0 ]] || wrong+=" ${job}"
            note "${label}: the pods of ${job} were written $(field pod-writes-in-the-window "${line}") times in these sessions (without hyperNodeFitBoundEnable what they report changes from session to session; the unmodified scheduler and the scheduler before P5 do the same)"
            continue
        fi
        [[ "$(field podgroup-writes-in-the-window "${line}")" == 0 && "$(field pod-writes-in-the-window "${line}")" == 0 ]] || wrong+=" ${job}"
    done
    if [[ -z "${wrong}" ]]; then ok "${label}: no PodGroup and no pod of the pending jobs was written in ${sessions} sessions of an unchanged cluster$(unfitted "${label}" && echo " (but the pods of cfit, see the note)")"
    else bad "${label}: written in an unchanged cluster:${wrong}"; fi
    wrong=""
    for job in ${pending_jobs}; do
        line="$(row "${label}" pending-writes.txt "${job}")"
        a="$(field resource-versions-before "${line}")"; b="$(field resource-versions-after "${line}")"
        if unstable "${label}" "${job}"; then a="${a%%/*}"; b="${b%%/*}"; fi
        [[ -n "${a}" && "${a}" == "${b}" ]] || wrong+=" ${job}(${a} -> ${b})"
    done
    if [[ -z "${wrong}" ]]; then ok "${label}: metadata.resourceVersion of every PodGroup and of every pod is the same before and after these sessions$(unfitted "${label}" && echo " (but the pods of cfit)")"
    else bad "${label}: metadata.resourceVersion changed in an unchanged cluster:${wrong}"; fi
    if ! unfitted "${label}"; then expect "${label}: what the PodGroups and pods report is the same before and after these sessions" "$(field reports-unchanged "$(cat "$(dir "${label}")/pending-window.txt" 2>/dev/null)")" yes; fi
    if ! cached "${label}"; then
        wrong=""
        for job in ${pending_jobs}; do
            events="$(value "${label}" pending.txt "${job}" unschedulable-events)"
            # The PodGroup of the Volcano Job can have one more event, of the time before its pods existed.
            if [[ "${job}" == cvj ]]; then objects='[12]'; else objects=1; fi
            [[ "${events%%/*}" =~ ^${objects}$ && "${events##*/}" -ge 2 ]] || wrong+=" ${job}=${events}"
        done
        if [[ -z "${wrong}" ]]; then ok "${label}: every PodGroup has one Unschedulable event object whose count grows"; else bad "${label}: Unschedulable events of the PodGroups, objects/count:${wrong}"; fi
    fi
done
for label in "${compared[@]}"; do
    planned "${label}" pending && planned "${twin[${label}]}" pending || continue
    other="${twin[${label}]}"; wrong=""
    for job in ${pending_jobs}; do
        a="$(row "${label}" pending-writes.txt "${job}")"; b="$(row "${other}" pending-writes.txt "${job}")"
        if [[ "${job}" == cvj ]]; then
            # The PodGroup of the Volcano Job is written once more when a session falls between its creation and that of its pods.
            d=$(( $(field podgroup-writes "${a}") - $(field podgroup-writes "${b}") )); d="${d#-}"
            (( d <= 1 )) && [[ "$(field pod-writes "${a}")" == "$(field pod-writes "${b}")" ]] || wrong+=" ${job}($(field podgroup-writes "${a}")/$(field pod-writes "${a}") against $(field podgroup-writes "${b}")/$(field pod-writes "${b}"))"
            continue
        fi
        if unstable "${label}" "${job}"; then
            [[ "$(field podgroup-writes "${a}")" == "$(field podgroup-writes "${b}")" ]] || wrong+=" ${job}($(field podgroup-writes "${a}") against $(field podgroup-writes "${b}") PodGroup writes)"
            continue
        fi
        [[ "$(field podgroup-writes "${a}")" == "$(field podgroup-writes "${b}")" && "$(field pod-writes "${a}")" == "$(field pod-writes "${b}")" ]] || wrong+=" ${job}($(field podgroup-writes "${a}")/$(field pod-writes "${a}") against $(field podgroup-writes "${b}")/$(field pod-writes "${b}"))"
    done
    if [[ -z "${wrong}" ]]; then ok "${label} = ${other}: PodGroup and pod writes of every pending job since its creation$(unfitted "${label}" && echo " (but the pod writes of cfit)")"
    else bad "${label} differs from ${other}: PodGroup/pod writes since the creation:${wrong}"; fi
done

section "K4: a pod of another workload is deleted; rack-1 moves from \"skipped by resources\" to \"failed verification\" for c01"
echo "  <job>: PodGroup writes/pod writes after the deletion, summary before -> after"
for label in "${every[@]}"; do
    have "${label}" pending-k4.txt || continue
    printf '    %-13s' "${label}"
    for job in ${pending_jobs}; do line="$(row "${label}" pending-k4.txt "${job}")"; printf ' %s: %s/%s;' "${job}" "$(field podgroup-writes "${line}")" "$(field pod-writes "${line}")"; done
    echo
done
for label in "${every[@]}"; do
    have "${label}" pending-k4.txt || continue
    line="$(row "${label}" pending-k4.txt c01)"
    if cached "${label}"; then
        note "${label}: c01: PodGroup writes $(field podgroup-writes "${line}"), pod writes $(field pod-writes "${line}") (the deletion wakes the job in the cache; compared with ${twin[${label}]:-its twin} below)"
    elif is_with "${label}"; then
        expect "${label}: c01: the PodGroup is written once (W1 of the regression review)" "$(field podgroup-writes "${line}")" 1
        expect "${label}: c01: no pod is written" "$(field pod-writes "${line}")" 0
        expect "${label}: c01: the summary after the deletion" "$(field search-after "${line}" | plain)" "$(expected "${label}" c01 k4)"
        expect "${label}: c01: the summary before the deletion" "$(field search-before "${line}" | plain)" "$(expected "${label}" c01)"
    else
        expect "${label}: c01: neither the PodGroup nor a pod is written (PodGroup/pod writes)" "$(field podgroup-writes "${line}")/$(field pod-writes "${line}")" 0/0
    fi
done
for label in "${compared[@]}"; do
    have "${label}" pending-k4.txt && have "${twin[${label}]}" pending-k4.txt || continue
    other="${twin[${label}]}"; more=""; wrong=""
    for job in ${pending_jobs}; do
        a="$(row "${label}" pending-k4.txt "${job}")"; b="$(row "${other}" pending-k4.txt "${job}")"
        unstable "${label}" "${job}" || [[ "$(field pod-writes "${a}")" == "$(field pod-writes "${b}")" ]] || wrong+=" ${job}"
        if [[ "$(field podgroup-writes "${a}")" != "$(field podgroup-writes "${b}")" ]]; then more+=" ${job}($(field podgroup-writes "${b}")->$(field podgroup-writes "${a}"))"; fi
    done
    if [[ -z "${wrong}" ]]; then ok "${label} = ${other}: pod writes of every pending job after the deletion"; else bad "${label} differs from ${other}: pod writes after the deletion:${wrong}"; fi
    if is_with "${label}" && ! cached "${label}"; then
        note "${label}: PodGroups written more often than in ${other} after the deletion (their summary changed, the rest of the message did not):${more:- none}"
        for job in ${pending_jobs}; do
            a="$(row "${label}" pending-k4.txt "${job}")"; b="$(row "${other}" pending-k4.txt "${job}")"
            delta=$(( $(field podgroup-writes "${a}") - $(field podgroup-writes "${b}") ))
            if [[ "$(field search-before "${a}")" == "$(field search-after "${a}")" ]]; then want=0; else want="0|1"; fi
            grep -qxE -e "${want}" <<<"${delta}" || bad "${label}: ${job}: ${delta} PodGroup writes more than in ${other}; its summary went from $(field search-before "${a}" | plain) to $(field search-after "${a}" | plain)"
        done
    elif [[ -n "${more}" ]]; then
        bad "${label} differs from ${other}: PodGroup writes after the deletion:${more}"
    else
        ok "${label} = ${other}: PodGroup writes of every pending job after the deletion"
    fi
done

section "K12: the scheduler pod is replaced while the jobs are pending"
echo "  <job>: PodGroup writes/pod writes after the restart"
for label in "${every[@]}"; do
    have "${label}" restart.txt || continue
    printf '    %-13s' "${label}"
    for job in ${pending_jobs}; do line="$(row "${label}" restart.txt "${job}")"; printf ' %s: %s/%s;' "${job}" "$(field podgroup-writes "${line}")" "$(field pod-writes "${line}")"; done
    echo
done
for label in "${compared[@]}"; do
    have "${label}" restart.txt && have "${twin[${label}]}" restart.txt || continue
    other="${twin[${label}]}"; wrong=""
    for job in ${pending_jobs}; do
        a="$(row "${label}" restart.txt "${job}")"; b="$(row "${other}" restart.txt "${job}")"
        [[ "$(field podgroup-writes "${a}")/$(field pod-writes "${a}")" == "$(field podgroup-writes "${b}")/$(field pod-writes "${b}")" ]] || wrong+=" ${job}($(field podgroup-writes "${a}")/$(field pod-writes "${a}") against $(field podgroup-writes "${b}")/$(field pod-writes "${b}"))"
        if is_with "${label}" && ! cached "${label}"; then
            want="$(expected "${label}" "${job}")"; if [[ "${job}" == c01 ]]; then want="$(expected "${label}" c01 k4)"; fi
            case "${job}" in csg|cnt|cvj) ;; *) [[ "$(field search "${a}" | plain)" == "${want}" ]] || bad "${label}: ${job} reports \"$(field search "${a}" | plain)\" after the restart, expected \"${want}\"" ;; esac
        fi
    done
    if [[ -z "${wrong}" ]]; then ok "${label} = ${other}: PodGroup and pod writes of every pending job after the restart"
    else bad "${label} differs from ${other}: PodGroup/pod writes after the restart:${wrong}"; fi
done

# --- K15 -----------------------------------------------------------------------------
section "K15 (R1 of the regression review): a job behind a job that can only wait, case c14"
echo "  c14a can only wait, in rack-0 or rack-1; c14b is searched after it and is never placed. Per session: the rack c14a"
echo "  waits in; the summary of c14b: A = one rack skipped by resources, B = both fail verification, - = none logged."
echo "  Harness of the regression review, 20 sessions, PodGroup writes of the second job without -> with the argument:"
echo "  1 -> 11 with the tie-break, 1 -> 10..14 with ties at random, 2 -> 2 with the cache (the first write included)."
for label in "${every[@]}"; do
    have "${label}" wait-c14.txt || continue
    a="$(row "${label}" wait-c14.txt c14a)"; b="$(row "${label}" wait-c14.txt c14b)"
    printf '    %-13s sessions=%s c14a waits in %s (%s changes), PodGroup %s/%s, pods %s/%s | c14b %s (%s changes), PodGroup %s/%s, pods %s/%s, events %s\n' "${label}" "$(field sessions "${b}")" \
        "$(field racks-of-c14a "${b}")" "$(field changes-of-rack "${b}")" "$(field podgroup-writes "${a}")" "$(field podgroup-writes-in-the-window "${a}")" "$(field pod-writes "${a}")" "$(field pod-writes-in-the-window "${a}")" \
        "$(field summaries-of-c14b "${b}")" "$(field changes-of-summary "${b}")" "$(field podgroup-writes "${b}")" "$(field podgroup-writes-in-the-window "${b}")" "$(field pod-writes "${b}")" "$(field pod-writes-in-the-window "${b}")" \
        "$(value "${label}" wait.txt c14b unschedulable-events)"
done
echo "  (writes: since the creation / in the sessions observed)"
for label in "${every[@]}"; do
    have "${label}" wait-c14.txt || continue
    b="$(row "${label}" wait-c14.txt c14b)"; sessions="$(field sessions "${b}")"
    within "${label}: sessions observed" "${sessions}" 20 60
    expect "${label}: c14a is searched before c14b in every session" "$(field sessions-with-c14a-first "${b}")" "${sessions}"
    expect "${label}: no pod of c14b is written in these sessions" "$(field pod-writes-in-the-window "${b}")" 0
    expect "${label}: c14a waits in a rack in every session" "$(field racks-of-c14a "${b}" | tr -d '01' | wc -c)" 1
    writes="$(field podgroup-writes-in-the-window "${b}")"
    held="$(value "${label}" wait.txt c14b skipped-sessions)"
    if cached "${label}"; then note "${label}: the cache of unschedulable jobs left c14b out in ${held} of ${sessions} sessions (searched in $(value "${label}" wait.txt c14b searched-sessions))"; fi
    if ! is_with "${label}"; then
        expect "${label}: the PodGroup of c14b is not written in these sessions" "${writes}" 0
    elif cached "${label}" && [[ "${held}" == "${sessions}" ]]; then
        expect "${label}: the PodGroup of c14b is not written in these sessions (the cache holds the job, which is not searched)" "${writes}" 0
    else
        changes="$(field changes-of-rack "${b}")"
        if [[ "${changes}" == 0 ]]; then
            bad "${label}: c14a did not change the rack it waits in, so the case was not produced"
        else
            per20=$(( (writes * 20 + sessions / 2) / sessions ))
            if (( per20 >= 4 && per20 <= 16 )); then
                ok "${label}: the PodGroup of c14b is written ${writes} times in ${sessions} sessions (${per20} per 20 sessions) where it is not written without the argument: R1 as documented (harness: 10 changes in 20 sessions with the tie-break, 9..13 at random)"
            else
                bad "${label}: the PodGroup of c14b is written ${writes} times in ${sessions} sessions (${per20} per 20 sessions): outside the neighbourhood of the harness (4..16)"
            fi
            delta=$(( writes - $(field changes-of-summary "${b}") )); delta="${delta#-}"
            within "${label}: writes of the PodGroup of c14b minus changes of its summary in the log" "${delta}" 0 2
            matches "${label}: the summary of c14b follows the rack c14a waits in (A with rack-0, B with rack-1)" "$(paste -d' ' <(field racks-of-c14a "${b}" | fold -w1) <(field summaries-of-c14b "${b}" | fold -w1) | sort -u | paste -sd, -)" '0 A,1 B|0 A|1 B'
        fi
    fi
done
for label in "${compared[@]}"; do
    have "${label}" wait-c14.txt && have "${twin[${label}]}" wait-c14.txt || continue
    other="${twin[${label}]}"
    a="$(row "${label}" wait-c14.txt c14b)"; b="$(row "${other}" wait-c14.txt c14b)"
    expect "${label} = ${other}: pod writes of c14b since their creation" "$(field pod-writes "${a}")" "$(field pod-writes "${b}")"
    if ! is_with "${label}" || { cached "${label}" && [[ "$(value "${label}" wait.txt c14b skipped-sessions)" == "$(field sessions "${a}")" ]]; }; then expect "${label} = ${other}: PodGroup writes of c14b since its creation" "$(field podgroup-writes "${a}")" "$(field podgroup-writes "${b}")"; fi
    a="$(row "${label}" wait-c14.txt c14a)"; b="$(row "${other}" wait-c14.txt c14a)"
    note "${label} / ${other}: c14a, the job that waits (written as its pod is nominated to another node, with and without the argument): PodGroup writes in the sessions observed $(field podgroup-writes-in-the-window "${a}") / $(field podgroup-writes-in-the-window "${b}"), pod writes $(field pod-writes-in-the-window "${a}") / $(field pod-writes-in-the-window "${b}"), changes of rack $(field changes-of-rack "${a}") / $(field changes-of-rack "${b}")"
done

# --- K6 ------------------------------------------------------------------------------
section "K6: an elastic job that is ready with a pod left (case c06)"
grouped elastic-c06.txt c06 unschedulable-events-after-4s unschedulable-events-after-16s events-of-the-ready-job their-count search-of-the-ready-job
grouped elastic.txt c06 running phase unschedulable-condition
for label in "${every[@]}"; do
    have "${label}" elastic-c06.txt || continue
    line="$(row "${label}" elastic-c06.txt c06)"; record="$(row "${label}" elastic.txt c06)"
    expect "${label}: two of the three pods run, the PodGroup is Running" "$(field running "${record}") $(field phase "${record}")" "2/3 Running"
    expect "${label}: the PodGroup has no Unschedulable condition" "$(field unschedulable-condition "${record}")" no
    expect "${label}: one Unschedulable event of the PodGroup that says \"pod group is ready\", recorded once" "$(field events-of-the-ready-job "${line}")/$(field their-count "${line}")" 1/1
    expect "${label}: no further Unschedulable event once the pods run (events after 4 s and after 16 s)" "$(field unschedulable-events-after-16s "${line}")" "$(field unschedulable-events-after-4s "${line}")"
    search="$(field search-of-the-ready-job "${line}" | plain)"
    if is_with "${label}" && [[ "${SEARCH_OF_READY_JOB}" == yes ]]; then
        if fitted "${label}"; then want="no placement exists, rack: 1 skipped by resources"; else want="no placement found, rack: 1 failed verification"; fi
        expect "${label}: that event carries the summary of the second search" "${search}" "${want}"
    else
        expect "${label}: that event carries no summary" "${search}" none
    fi
done

# --- jobs that are placed --------------------------------------------------------------
section "Jobs that the search places: nodes, and the line \"Selected hyperNode for job\""
for job in rhard rsoft rnone rplain rsoftp rgang; do echo "  ${job}"; grouped placed.txt "${job}" running on annotation selected-lines summary-lines; done
for label in "${every[@]}"; do
    have "${label}" placed.txt || continue
    wrong=""
    for job in rhard rsoft rnone; do [[ "$(value "${label}" placed.txt "${job}" running)" == 4/4 ]] || wrong+=" ${job}"; done
    for job in rplain rsoftp rgang; do [[ "$(value "${label}" placed.txt "${job}" running)" == 2/2 ]] || wrong+=" ${job}"; done
    if [[ -z "${wrong}" ]]; then ok "${label}: the six jobs run with all their pods"; else bad "${label}: not running with all pods:${wrong}"; fi
    lines=""; for job in rhard rsoft rnone rplain rsoftp rgang; do lines+="${lines:+ }${job}=$(value "${label}" placed.txt "${job}" selected-lines)/$(value "${label}" placed.txt "${job}" summary-lines)"; done
    if is_with "${label}"; then
        expect "${label}: one line \"Selected hyperNode for job\" for every job that is placed by HyperNode, none for rgang; no summary of an unplaced job (lines/summaries)" "${lines}" "rhard=1/0 rsoft=1/0 rnone=1/0 rplain=1/0 rsoftp=1/0 rgang=0/0"
    else
        expect "${label}: no line of the record" "${lines}" "rhard=0/0 rsoft=0/0 rnone=0/0 rplain=0/0 rsoftp=0/0 rgang=0/0"
    fi
done
reference=""
for label in "${ranked[@]}"; do
    have "${label}" placed.txt || continue
    nodes="$(for job in rhard rsoft rnone rplain rsoftp rgang; do echo "${job} $(value "${label}" placed.txt "${job}" on) $(value "${label}" placed.txt "${job}" annotation)"; done)"
    if [[ -z "${reference}" ]]; then reference="${nodes}"; first="${label}"; continue; fi
    if [[ "${nodes}" == "${reference}" ]]; then ok "${label} = ${first}: the nodes of every pod and the HyperNode recorded for every job"; else bad "${label} differs from ${first}: nodes of the placed jobs"; diff <(echo "${reference}") <(echo "${nodes}") | sed -n '1,6s/^/    /p'; fi
done
for label in base-key alone; do
    have "${label}" placed.txt && have base placed.txt || continue
    expect "${label} = base: the nodes of every pod and the HyperNode recorded for every job" "$(for job in rhard rsoft rnone rplain rsoftp rgang; do echo "${job} $(value "${label}" placed.txt "${job}" on) $(value "${label}" placed.txt "${job}" annotation)"; done | paste -sd';' -)" \
        "$(for job in rhard rsoft rnone rplain rsoftp rgang; do echo "${job} $(value base placed.txt "${job}" on) $(value base placed.txt "${job}" annotation)"; done | paste -sd';' -)"
done

# --- K9 ------------------------------------------------------------------------------
section "K9: metrics"
for label in "${every[@]}" preempt-before preempt; do
    planned "${label}" || continue
    starts=""; ends=""; names=""; labels=""; wrong=""
    for file in "$(dir "${label}")"/instance-*.txt; do
        [[ -s "${file}" ]] || continue
        start="$(sed -n 's/^series of the record at the start: \([0-9]*\) (PodGroups in the namespace default at the start: \(.*\))$/\1 \2/p' "${file}")"
        # Before the first search: only where no job was there when the scheduler started.
        if [[ "${start#* }" == 0 ]]; then starts+="${starts:+,}${start%% *}"; fi
        ends+="${ends:+,}$(sed -n 's/^series of the record at the end: //p' "${file}")"
        names+="$(sed -n 's/^families of the record at the end: //p' "${file}" | tr ',' '\n')"$'\n'
        labels+="$(sed -n 's/^labels of the series of the record: //p' "${file}")"$'\n'
        if is_with "${label}" || [[ "${label}" == preempt ]]; then
            selected="$(sed -n 's/^log lines of the record: selected=\([0-9]*\) .*/\1/p' "${file}")"
            none="$(sed -n 's/^log lines of the record: .* not-found=\([0-9]*\) .*/\1/p' "${file}")"
            counted="$(sed -n 's/^decisions counted: //p' "${file}")"
            placed="$(tr ',' '\n' <<<"${counted}" | sed -n 's/^job\/placed=//p')"; missed=$(( $(tr ',' '\n' <<<"${counted}" | sed -n 's/^job\/not_found=//p') + $(tr ',' '\n' <<<"${counted}" | sed -n 's/^job\/no_placement=//p') + 0 ))
            left="$(sed -n 's/^PodGroups in the namespace default at the end: //p' "${file}")"
            slack=$(( 2 * ${left:-0} ))
            d=$(( selected - ${placed:-0} )); d="${d#-}"
            (( d <= slack )) || wrong+=" $(basename "${file}" .txt):selected-lines=${selected},placed=${placed:-0}"
            if [[ "$(field verbosity "$(plan_of "${label}")")" == 4 ]]; then
                d=$(( none - missed )); d="${d#-}"
                (( d <= slack )) || wrong+=" $(basename "${file}" .txt):summary-lines=${none},not-placed=${missed}"
            fi
        fi
    done
    matches "${label}: no series of the record before the first search (schedulers that started without a job: ${starts:-none})" "${starts:-0}" '0(,0)*'
    if is_with "${label}" || [[ "${label}" == preempt ]]; then
        expect "${label}: the families of the record, over the scheduler pods of the configuration (the rank of the winner is observed once a job is placed)" "$(sort -u <<<"${names}" | grep -v '^none$' | grep . | paste -sd, -)" "${families_of_the_record}"
        expect "${label}: the labels of their series (le: the buckets of the histograms)" "$(sort -u <<<"${labels}" | grep . | paste -sd'|' -)" "le,result,unit"
        if [[ -z "${wrong}" ]]; then ok "${label}: decisions with result \"placed\" of jobs = lines \"Selected hyperNode for job\"$([[ "$(field verbosity "$(plan_of "${label}")")" == 4 ]] && echo ", decisions of jobs that are not placed = lines \"No hyperNode found for job\""), in every scheduler pod"
        else bad "${label}: the counter of the decisions and the log disagree:${wrong}"; fi
    else
        matches "${label}: no series of the record at the end of any scheduler pod (${ends})" "${ends}" '0(,0)*'
    fi
done
for label in "${with[@]}"; do
    have "${label}" pending-window.txt || continue
    line="$(cat "$(dir "${label}")/pending-window.txt")"; sessions="$(field sessions "${line}")"
    count() { tr ',' '\n' <<<"$1" | sed -n "s|^$2=||p" | grep . || echo 0; }
    before="$(field decisions-before "${line}")"; after="$(field decisions-after "${line}")"
    moved=$(( $(count "${after}" job/not_found) + $(count "${after}" job/no_placement) - $(count "${before}" job/not_found) - $(count "${before}" job/no_placement) ))
    if cached "${label}"; then
        note "${label}: decisions of jobs counted in ${sessions} sessions with 8 pending jobs: ${moved} (the cache leaves jobs out)"
    else
        within "${label}: decisions of jobs counted in ${sessions} sessions and up to four more with 8 pending jobs" "${moved}" $(( 8 * sessions )) $(( 8 * (sessions + 4) ))
        expect "${label}: no series of the record when the jobs were created" "$(field decisions-at-creation "${line}")" none
    fi
done
for label in "${with[@]}"; do
    have "${label}" pending-window.txt || continue
    cached "${label}" && continue
    # The searches of the SubGroups, which are made again in every trial of a job, are counted in the metrics and not in the message.
    after="$(field decisions-after "$(cat "$(dir "${label}")/pending-window.txt")")"
    jobs="$(tr ',' '\n' <<<"${after}" | awk -F= '/^job\// { n += $2 } END { print n + 0 }')"; subjobs="$(tr ',' '\n' <<<"${after}" | awk -F= '/^subjob\// { n += $2 } END { print n + 0 }')"
    if (( subjobs > jobs )); then ok "${label}: searches of SubGroups are counted apart from those of jobs (unit=\"subjob\" ${subjobs}, unit=\"job\" ${jobs}, with the 8 pending jobs)"; else bad "${label}: decisions with unit=\"subjob\" ${subjobs}, with unit=\"job\" ${jobs}"; fi
done
if planned alone && planned base; then
    # The scheduler of P5 without any argument exports what the unmodified one exports and what the phases before P5 added.
    left="$(cat "$(dir alone)"/families-*.txt 2>/dev/null | sort -u)"; right="$(cat "$(dir base)"/families-*.txt 2>/dev/null | sort -u)"
    more="$(comm -23 <(echo "${left}") <(echo "${right}"))"; less="$(comm -13 <(echo "${left}") <(echo "${right}"))"
    expect "alone: metric families of the unmodified scheduler that it does not export" "${less:-none}" none
    if planned before; then
        unknown="$(comm -23 <(echo "${more}") <(cat "$(dir before)"/families-*.txt 2>/dev/null | sort -u) | grep . || true)"
        expect "alone: metric families that neither the unmodified scheduler nor the scheduler before P5 exports (more than the unmodified one: $(paste -sd, - <<<"${more}" | grep . || echo none))" "${unknown:-none}" none
    fi
fi
for pair in "off before" "base-key base"; do
    read -r a b <<<"${pair}"
    planned "${a}" && planned "${b}" || continue
    left="$(cat "$(dir "${a}")"/families-*.txt 2>/dev/null | sort -u)"; right="$(cat "$(dir "${b}")"/families-*.txt 2>/dev/null | sort -u)"
    if [[ -n "${left}" && "${left}" == "${right}" ]]; then ok "${a} = ${b}: the metric families the scheduler exports ($(grep -c . <<<"${left}"))"
    else bad "${a} differs from ${b}: metric families"; diff <(echo "${right}") <(echo "${left}") | sed -n '1,6s/^/    /p'; fi
done

# --- K10 -----------------------------------------------------------------------------
section "K10: the log at verbosity 3 and 4"
echo "  in the sessions observed with the 8 pending jobs, per session:"
for label in "${every[@]}"; do
    have "${label}" pending-window.txt || continue
    line="$(cat "$(dir "${label}")/pending-window.txt")"
    printf '    %-13s -v=%s lines %-7s bytes %-8s selected %-5s not-found %-5s job-tables %-6s subjob-tables %s\n' "${label}" "$(field verbosity "$(plan_of "${label}")")" "$(field log-lines-per-session "${line}")" "$(field log-bytes-per-session "${line}")" \
        "$(field selected-per-session "${line}")" "$(field not-found-per-session "${line}")" "$(field job-tables-per-session "${line}")" "$(field subjob-tables-per-session "${line}")"
done
record_lines() {
    # record_lines <label>: "selected=<n> not-found=<n> job-tables=<n> subjob-tables=<n>" over the scheduler pods of the configuration.
    cat "$(dir "$1")"/instance-*.txt 2>/dev/null | sed -n 's/^log lines of the record: //p' | awk '{ for (i = 1; i <= 4; i++) { split($i, f, "="); sum[i] += f[2]; name[i] = f[1] } } END { for (i = 1; i <= 4; i++) printf "%s%s=%d", (i > 1 ? " " : ""), name[i], sum[i]; printf "\n" }'
}
for label in "${every[@]}" preempt-before; do
    planned "${label}" || continue
    lines="$(record_lines "${label}")"
    if ! is_with "${label}"; then
        expect "${label}: no line of the record in any scheduler log" "${lines}" "selected=0 not-found=0 job-tables=0 subjob-tables=0"
    elif [[ "$(field verbosity "$(plan_of "${label}")")" == 3 ]]; then
        placed_lines=0; for job in rhard rsoft rnone rplain rsoftp rgang; do placed_lines=$(( placed_lines + $(value "${label}" placed.txt "${job}" selected-lines) )); done
        expect "${label} (-v=3): the lines of the record are those of the placed jobs, one each, and nothing else" "${lines}" "selected=${placed_lines} not-found=0 job-tables=0 subjob-tables=0"
    else
        matches "${label} (-v=4): lines \"Selected hyperNode for job\", summaries of unplaced jobs and tables" "${lines}" 'selected=[1-9][0-9]* not-found=[1-9][0-9]* job-tables=[1-9][0-9]* subjob-tables=[1-9][0-9]*'
    fi
done
volume() { field "$2" "$(cat "$(dir "$1")/pending-window.txt" 2>/dev/null)"; }
close_to() {
    # close_to <description> <a> <b> <percent>
    if awk -v a="$2" -v b="$3" -v p="$4" 'BEGIN { d = a - b; if (d < 0) d = -d; exit !(b > 0 && 100 * d <= p * b) }'; then ok "$1 ($2 against $3)"; else bad "$1: $2 against $3, more than $4% apart"; fi
}
if have off pending-window.txt && have before pending-window.txt; then
    close_to "off = before (-v=4): log lines per session with the pending jobs" "$(volume off log-lines-per-session)" "$(volume before log-lines-per-session)" 2
    close_to "off = before (-v=4): log bytes per session with the pending jobs" "$(volume off log-bytes-per-session)" "$(volume before log-bytes-per-session)" 2
fi
if have on-v3 pending-window.txt && have before-v3 pending-window.txt; then
    close_to "on-v3 = before-v3: log lines per session with the pending jobs (a job that stays pending logs nothing at -v=3)" "$(volume on-v3 log-lines-per-session)" "$(volume before-v3 log-lines-per-session)" 2
    close_to "on-v3 = before-v3: log bytes per session with the pending jobs" "$(volume on-v3 log-bytes-per-session)" "$(volume before-v3 log-bytes-per-session)" 2
fi
if have on-fit pending-window.txt && have before pending-window.txt; then
    note "on-fit against before (-v=4), per session with the 8 pending jobs: lines $(volume on-fit log-lines-per-session) against $(volume before log-lines-per-session), bytes $(volume on-fit log-bytes-per-session) against $(volume before log-bytes-per-session)"
    expect "on-fit (-v=4): one summary line for each of the 8 pending jobs in every session" "$(volume on-fit not-found-per-session)" 8.00
fi
kinds() {
    # kinds <label>: the kinds of log lines of the source files of the allocate action, over the scheduler pods of the configuration.
    cat "$(dir "$1")"/log-kinds-*.txt 2>/dev/null | sed -E 's/^[0-9]+ //' | awk 'NR == FNR { file[$1 ":"] = 1; next } ($1 in file)' "${results}/allocate-files.txt" - |
        sed -E 's/ hyperNodeDecisionRecord=(true|false)//' | sort -u
}
for pair in "off before"; do
    read -r a b <<<"${pair}"
    planned "${a}" && planned "${b}" || continue
    left="$(kinds "${a}")"; right="$(kinds "${b}")"
    if [[ -n "${left}" && "${left}" == "${right}" ]]; then ok "${a} = ${b}: the kinds of log lines of the allocate action ($(grep -c . <<<"${left}") kinds)"
    else bad "${a} differs from ${b}: kinds of log lines of the allocate action"; diff <(echo "${right}") <(echo "${left}") | sed -n '1,8s/^/    /p'; fi
done
if planned on-fit && planned before; then
    added="$(comm -13 <(kinds before) <(kinds on-fit))"
    expect "on-fit against before: the kinds of log lines of the allocate action that are new" "$(sed -E 's/^[^ ]+ //' <<<"${added}" | sort -u | paste -sd'|' -)" '"No hyperNode found for job"|"Selected hyperNode for job"|"Verdicts of the candidate hyperNodes of job"|"Verdicts of the candidate hyperNodes of subJob"'
fi

# --- K11 -----------------------------------------------------------------------------
section "K11 (M1 of the code review, R2 of the regression review): a later action of the session pipelines the job"
for job in k11g k11p; do echo "  ${job}"; grouped preempt.txt "${job}" variant running messages messages-with-pipelined messages-with-search messages-with-pipelined-and-search messages-with-pipelined-and-exists search-without-pipelined log-summaries; done
for label in preempt-before preempt; do
    have "${label}" preempt.txt || continue
    for job in k11g k11p; do
        line="$(row "${label}" preempt.txt "${job}")"
        if [[ -z "${line}" ]]; then bad "${label}: no record of ${job}"; continue; fi
        expect "${label}: ${job} runs with both pods after the victims were evicted ($(field variant "${line}"), $(field seconds "${line}") s)" "$(field running "${line}")" 2/2
        matches "${label}: ${job} runs in rack-0, on the nodes of the victims (which of the two nodes is a tie)" "$(field on "${line}") $(field annotation "${line}")" '[a-z]-0=n[12],[a-z]-[01]=n[12] rack-0'
        within "${label}: ${job}: messages of its PodGroup that count Pipelined tasks" "$(field messages-with-pipelined "${line}")" 1 9
        if [[ "${label}" == preempt-before ]]; then
            expect "${label}: ${job}: messages with the part \"Search:\"" "$(field messages-with-search "${line}")" 0
        elif [[ "${SEARCH_WITH_PIPELINED}" == yes ]]; then
            within "${label}: ${job}: messages that count Pipelined tasks and hold the part \"Search:\" (expected at this commit: the defect M1; with \"no placement exists\": $(field messages-with-pipelined-and-exists "${line}"))" "$(field messages-with-pipelined-and-search "${line}")" 1 9
        else
            expect "${label}: ${job}: no message counts Pipelined tasks and holds the part \"Search:\"" "$(field messages-with-pipelined-and-search "${line}")" 0
        fi
        if [[ "${label}" == preempt ]]; then
            matches "${label}: ${job}: the allocate action found no HyperNode and logged \"no placement exists\" in the session in which the later action evicted the victims" "$(field log-summaries "${line}" | plain)" '1xno placement exists, .*'
            # One victim holds a whole node, which has room for both pods of the preemptor: one eviction can do.
            within "${label}: ${job}: victims evicted" "$(field evictions "${line}")" 1 2
        fi
    done
done
for job in k11g k11p; do
    for label in preempt-before preempt; do
        [[ -s "$(dir "${label}")/preempt-${job}-messages.txt" ]] || continue
        echo "  ${label}, ${job}: the messages of the Unschedulable condition, in the order they were written"
        cut -c1-640 "$(dir "${label}")/preempt-${job}-messages.txt" | sed 's/^/    /'
    done
done

# --- a pod without resource requests ---------------------------------------------------
section "Second pass of the code review: a job with a pod without resource requests, which the backfill action gives a node"
echo "  cbf: two pods of 4 slots, as c01 after the extra occupant was deleted, and a launcher without resource requests."
grouped launcher.txt cbf running search log-summaries
grouped launcher-state.txt cbf allocated-in-the-message backfill-gave-the-launcher-a-node on launcher-phase launcher-node podgroup-writes-in-the-window pod-writes-in-the-window launcher-writes-in-the-window
for label in "${every[@]}"; do
    have "${label}" launcher.txt || continue
    line="$(row "${label}" launcher.txt cbf)"; state="$(row "${label}" launcher-state.txt cbf)"; sessions="$(field sessions "${state}")"
    within "${label}: sessions observed" "${sessions}" 10 40
    expect "${label}: no pod of cbf runs; the launcher is Pending and has no node" "$(field running "${line}") $(field launcher-phase "${state}") $(field launcher-node "${state}")" "0/3 Pending -"
    if cached "${label}"; then note "${label}: cbf: $(plain <<<"${state}")"; continue; fi
    within "${label}: the backfill action gave the launcher a node (n5, the node it selects) in every session observed" "$(field backfill-gave-the-launcher-a-node "${state}")" "$(( sessions - 1 ))" "$(( sessions + 1 ))"
    expect "${label}: that node" "$(field on "${state}")" n5
    expect "${label}: the message of the PodGroup counts an Allocated task" "$(field allocated-in-the-message "${state}")" 1
    note "${label}: cbf in ${sessions} sessions of an unchanged cluster: PodGroup writes $(field podgroup-writes-in-the-window "${state}"), pod writes $(field pod-writes-in-the-window "${state}") (of the launcher: $(field launcher-writes-in-the-window "${state}"))"
    search="$(field search "${line}" | plain)"
    logged="$(field log-summaries "${line}" | tr '|' '\n' | sed -E 's/^[0-9]+x//' | plain | sort -u | paste -sd'|' -)"
    if ! is_with "${label}"; then
        expect "${label}: cbf reports no summary" "${search}" none
        continue
    fi
    want="$(expected "${label}" cbf)"
    if [[ "$(field verbosity "$(plan_of "${label}")")" == 4 ]]; then expect "${label}: the allocate action found no HyperNode for cbf and logged its summary in every session" "${logged}" "${want}"; fi
    if [[ "${SEARCH_WITH_REQUESTLESS_ALLOCATED}" == yes ]]; then
        expect "${label}: the PodGroup of cbf reports the summary although the launcher is Allocated" "${search}" "${want}"
    else
        expect "${label}: the PodGroup of cbf reports no summary while the launcher is Allocated (expected at this commit: the finding of the second review pass)" "${search}" none
    fi
done
for label in "${compared[@]}"; do
    have "${label}" launcher-state.txt && have "${twin[${label}]}" launcher-state.txt || continue
    cached "${label}" && continue
    a="$(row "${label}" launcher-state.txt cbf)"; b="$(row "${twin[${label}]}" launcher-state.txt cbf)"
    expect "${label} = ${twin[${label}]}: writes of the PodGroup and of the pods of cbf in the sessions observed (PodGroup/pods)" "$(field podgroup-writes-in-the-window "${a}")/$(field pod-writes-in-the-window "${a}")" "$(field podgroup-writes-in-the-window "${b}")/$(field pod-writes-in-the-window "${b}")"
done

# --- toggle ----------------------------------------------------------------------------
section "K7, K8, K1: the argument changed through the ConfigMap; the image rolled back with the key left"
toggle="$(dir toggle)/toggle.txt"
if planned toggle && [[ ! -s "${toggle}" ]]; then bad "toggle: no record"; fi
if [[ -s "${toggle}" ]]; then
    sed 's/^/    /' "${toggle}" | cut -c1-1100
    step() { grep "^step=$1 " "${toggle}" | tail -n 1; }
    part() { awk -v job="$2" -F' [|] ' '{ for (i = 1; i <= NF; i++) if (index($i, job ": ") == 1) print $i }' <<<"$1"; }   # part <line> <job>
    tail_of() { awk -F' [|] ' '{ print $NF }' <<<"$1"; }
    identity() { sed -n 's/.* scheduler: \([^ ]*\) uid=\([^ ]*\) restarts=\([0-9]*\) .*/\1 \2 \3/p' <<<"$1"; }
    first="$(identity "$(step 1)")"
    for n in 2 3 4 5; do expect "toggle: step ${n}: the scheduler pod of step 1, not restarted" "$(identity "$(step "${n}")")" "${first}"; done
    expect "toggle: restarts of that pod" "${first##* }" 0
    for n in 6 7; do [[ "$(identity "$(step "${n}")")" != "${first}" && -n "$(identity "$(step "${n}")")" ]] && ok "toggle: step ${n}: another scheduler pod ($(sed -n 's/.* image=\([^ ]*\) .*/\1/p' <<<"$(step "${n}")"))" || bad "toggle: step ${n}: the scheduler pod was not replaced"; done
    line="$(step 1)"
    expect "toggle: step 1: tsch runs" "$(field running "$(part "${line}" tsch)") $(field phase "$(part "${line}" tsch)")" "2/2 Running"
    kept="$(field search "$(part "${line}" tsch)")"
    matches "toggle: step 1: the PodGroup of tsch keeps the Unschedulable condition with the summary it had while it was pending" "$(plain <<<"${kept}")" 'no placement found, rack: 2 failed verification, 2 skipped by resources'
    for n in 1 2 3 4 5 6 7; do
        line="$(step "${n}")"
        if [[ -z "${line}" ]]; then bad "toggle: no record of step ${n}"; continue; fi
        case "${n}" in 1|3|5) state=toggle ;; *) state=off ;; esac
        for job in tp1 tp2; do
            search="$(field search "$(part "${line}" "${job}")" | plain)"
            if [[ "${state}" == toggle ]]; then want="$(expected toggle "${job}")"; else want=none; fi
            expect "toggle: step ${n}: the summary of ${job}" "${search}" "${want}"
            if [[ "${n}" != 1 && "${n}" != 7 ]]; then expect "toggle: step ${n}: the PodGroup of ${job} is written once, its pods are not (PodGroup/pod writes)" "$(field podgroup-writes "$(part "${line}" "${job}")")/$(field pod-writes "$(part "${line}" "${job}")")" 1/0; fi
        done
        if [[ "${n}" != 1 ]]; then
            expect "toggle: step ${n}: the PodGroup of tsch, which runs, keeps its Unschedulable condition with the summary and is not written (writes of its running pods, by whomever: $(field pod-writes "$(part "${line}" tsch)"))" "$(field search "$(part "${line}" tsch)") $(field podgroup-writes "$(part "${line}" tsch)")" "${kept} 0"
        fi
        rest="$(tail_of "${line}")"
        case "${n}" in
        2|3|5) matches "toggle: step ${n}: seconds until the scheduler had read the ConfigMap" "$(sed -n 's/.* read-after=\([^ ]*\)s .*/\1/p' <<<"${line}")" '[0-9]+'
            expect "toggle: step ${n}: warnings about the argument since then (ignored/not parsed)" "$(field ignored-warnings "${rest}")/$(field unparsed-warnings "${rest}")" 0/0 ;;
        4) matches "toggle: step 4: seconds until the scheduler had read the ConfigMap" "$(sed -n 's/.* read-after=\([^ ]*\)s .*/\1/p' <<<"${line}")" '[0-9]+'
            within "toggle: step 4: \"Could not parse argument\" in every session since then ($(field sessions "${rest}") sessions)" "$(field unparsed-warnings "${rest}")" $(( $(field sessions "${rest}") - 1 )) $(( $(field sessions "${rest}") + 1 )) ;;
        6|7) expect "toggle: step ${n}: no warning and no error line names the key, no warning about the argument, no error line (lines with the key/ignored/not parsed/errors); the scheduler prints the key with its configuration ($(field lines-of-the-configuration-with-the-key "${rest}") line)" "$(field warnings-and-errors-with-the-key "${rest}")/$(field ignored-warnings "${rest}")/$(field unparsed-warnings "${rest}")/$(field error-lines "${rest}")" 0/0/0/0 ;;
        esac
        if [[ "${n}" == 7 ]]; then
            for job in tp1 tp2; do within "toggle: step 7: writes of the PodGroup of ${job} (once if the unmodified scheduler reports another text; pod writes: $(field pod-writes "$(part "${line}" "${job}")"))" "$(field podgroup-writes "$(part "${line}" "${job}")")" 0 1; done
        fi
        case "${state}/${n}" in
        off/2|off/4) expect "toggle: step ${n}: the series of the record stay, with constant values" "$(field decisions-6s-later "${rest}")" "$(field decisions "${rest}")"
            [[ "$(field decisions "${rest}")" != none ]] || bad "toggle: step ${n}: the series of the record are gone" ;;
        off/6|off/7) expect "toggle: step ${n}: no series of the record" "$(field decisions "${rest}")" none ;;
        toggle/*) [[ "$(field decisions-6s-later "${rest}")" != "$(field decisions "${rest}")" ]] && ok "toggle: step ${n}: the counters of the record move" || bad "toggle: step ${n}: the counters of the record do not move: $(field decisions "${rest}")" ;;
        esac
    done
fi

echo
if [[ "${status}" == 0 ]]; then echo "RESULT: everything is as expected"; else echo "RESULT: ${deviations} deviations"; fi
exit "${status}"
