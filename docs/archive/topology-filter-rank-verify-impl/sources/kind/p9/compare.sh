#!/usr/bin/env bash
# Usage: PHASE=p9 compare.sh
#
# Prints what run.sh and toggle.sh recorded for the configurations of verify.sh
# side by side, configurations with the same record together, and checks
#   - that every scheduler pod ran the binary of the image it was given, with
#     the arguments it was given, and was not restarted,
#   - that without subJobOrderRetryEnable nothing of the retry is logged or
#     counted, and that the unmodified scheduler with the argument and the
#     changed schedulers without it record what the unmodified scheduler records,
#   - what the argument is expected to change, and what it must not change,
#   - that the counter of the retry equals what the scheduler logged.
# Every check prints "ok" or "NOT AS EXPECTED"; the last line is
# "RESULT: everything is as expected" or "RESULT: <n> deviations", and the
# exit status is 1 if a check is not ok.
#
# The expectations of the configuration "on" (P9a with only the argument) are
# those of the table test of the repository (order_retry_test.go,
# TestAllocateOrderRetry) for the same jobs, with the candidates that the
# topology of the cluster adds (a second zone, the region). Where the design
# (final-design/README.md §11.2) names another number, both are printed. The
# configurations of P9c (prechecks that leave candidates out of the retry) and
# the configurations with the other arguments must place the jobs on the same
# nodes, by the same candidate and the same retries in it; what they change in
# the other candidates is printed, and for P9c checked against the design where
# the design says it (K4, K23).
#
# The configurations of P9b (p9b-*) take SubGroups of one policy whose pods are
# the same to the scheduler to be of one kind. Their expectations are those of
# P9c, except where a job has SubGroups of a kind: K36 (three retries, one, two
# and four of the narrow SubGroups first), K5 (one retry, then the SubGroup
# that is blocked again has only its own kind before it), K32 (three kinds of
# eight) and the scenarios kind1, reader, kind1c, fallback, skip and limit, which
# are about kinds. They follow from the rule in order_retry.go (promotedSubJobs)
# and the table tests of the P9b branch.
#
# A record of a job is "<running pods>/<pods> on <pod>=<node>,... (<HyperNode
# recorded for the job>) <HyperNode>:<retries>:<end reason>,...".
set -uo pipefail
export LC_ALL=C
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PHASE="${PHASE:-p9}"
results="${here}/results-${PHASE}"
status=0
deviations=0
unmodified=(base base-key)
without=(base base-key off p9c-off p9b-off)
with=(on on-all p9c-on p9c-on-all p9b-on p9b-on-all)
every=(base base-key off on on-all p9c-off p9c-on p9c-on-all p9b-off p9b-on p9b-on-all)
# The configurations with the argument other than "on", those with the
# prechecks of P9c, and those with the kinds of P9b.
others=(on-all p9c-on p9c-on-all p9b-on p9b-on-all)
prechecked=(p9c-on p9c-on-all p9b-on p9b-on-all)
kinds_of_p9b=(p9b-on p9b-on-all)

dir() { echo "${results}/$1"; }
have() { [[ -s "$(dir "$1")/$2" ]]; }
planned() {
    # planned <label> [<scenario>]: whether verify.sh set out to run the configuration (and the scenario in it).
    local line
    line="$(grep -E "^$1 " "${results}/plan.txt" 2>/dev/null | tail -n 1)"
    [[ -n "${line}" ]] || return 1
    [[ -z "${2:-}" || " ${line#*scenarios: } " == *" $2 "* ]]
}
field() { sed -n "s/.* $1=\([^ ]*\).*/\1/p" <<<" $2" | sed -n 1p; }
ok() { echo "ok: $*"; }
bad() { echo "NOT AS EXPECTED: $*"; status=1; deviations=$(( deviations + 1 )); }
note() { echo "note: $*"; }
rows() { grep -E "^($3) " "$(dir "$1")/$2" 2>/dev/null || true; }   # rows <label> <file> <ids>
count() { grep -c . <<<"$1" || true; }
section() { echo; echo "## $*"; }
is() {
    # is <description> <label> <file> <ids> <key> <pattern>: the value of the
    # key matches the pattern (an extended regular expression for the whole
    # value) in every record of the ids.
    local description="$1" label="$2" file="$3" ids="$4" key="$5" pattern="$6" lines line wrong=""
    have "${label}" "${file}" || return 0
    lines="$(rows "${label}" "${file}" "${ids}")"
    if [[ -z "${lines}" ]]; then bad "${label}: ${description}: no record of ${ids} in ${file}"; return 0; fi
    while IFS= read -r line; do
        if ! grep -qxE -e "${pattern}" <<<"$(field "${key}" "${line}")"; then wrong+="${line}"$'\n'; fi
    done <<<"${lines}"
    if [[ -z "${wrong}" ]]; then
        ok "${label}: ${description} ($(count "${lines}") records, ${key}=$(while IFS= read -r line; do field "${key}" "${line}"; done <<<"${lines}" | sort -u | paste -sd'|' - | cut -c1-160))"
    else
        bad "${label}: ${description}: ${key} is not ${pattern}"; cut -c1-330 <<<"${wrong}" | sed -n '1,4{/./s/^/    /p}'
    fi
}
short() {
    # short <record>: the record of a job without what differs between runs.
    echo "$(field running "$1") on $(field on "$1") ($(field annotation "$1")) $(field ends "$1")"
}
grouped() {
    # grouped <file> <id> <formatter> <label>...: what the configurations recorded for the id.
    local file="$1" id="$2" format="$3" label cell line; shift 3
    local -A by_cell=(); local order=()
    for label in "$@"; do
        have "${label}" "${file}" || continue
        cell="$(rows "${label}" "${file}" "${id}" | while IFS= read -r line; do "${format}" "${line}"; done | uniq -c | awk '{ n = $1; $1 = ""; printf "%s%dx%s", sep, n, $0; sep = "; " }')"
        [[ -n "${cell}" ]] || continue
        if [[ -z "${by_cell[${cell}]:-}" ]]; then order+=("${cell}"); fi
        by_cell["${cell}"]+="${by_cell[${cell}]:+, }${label}"
    done
    for cell in "${order[@]}"; do printf '    %-34s %s\n' "${by_cell[${cell}]}:" "${cell}"; done
}
table() {
    # table <file> <formatter> <id>...
    local file="$1" format="$2" id; shift 2
    for id in "$@"; do echo "  ${id}"; grouped "${file}" "${id}" "${format}" "${every[@]}"; done
}
normal() {
    # normal <file>: the records of a result file without what differs between runs.
    local line
    while IFS= read -r line; do
        echo "${line%% *} run=$(field run "${line}") $(field running "${line}") on=$(field on "${line}") annotation=$(field annotation "${line}") phase=$(field phase "${line}") retry-lines=$(field retry-lines "${line}") ends=$(field ends "${line}")"
    done < "$1"
}
same() {
    # same <description> <label> <label> <file> [<normalizer>]
    local a b normalizer="${5:-normal}"
    if ! have "$2" "$4" || ! have "$3" "$4"; then return 0; fi
    a="$("${normalizer}" "$(dir "$2")/$4")"; b="$("${normalizer}" "$(dir "$3")/$4")"
    if [[ "${a}" == "${b}" ]]; then ok "$3 = $2: $1"; else bad "$3 differs from $2: $1"; diff <(echo "${a}") <(echo "${b}") | cut -c1-300 | sed -n '1,8s/^/    /p'; fi
}
verbatim() { cat "$1"; }

echo "# P9 Kind verification: comparison of the configurations"
echo "results: ${results}"
cat "${results}/commits.txt" 2>/dev/null | sed 's/^/    /'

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
    if [[ -z "${missing}" ]]; then ok "${label}: every scenario recorded a result (${rest#*scenarios: })"; else bad "${label}: no result of:${missing}"; fi
done < "${results}/plan.txt"

# --- the scheduler that ran ------------------------------------------------------
section "Scheduler binaries, arguments and restarts"
declare -A binary=()
for label in "${every[@]}" toggle; do
    file="$(dir "${label}")/environment.txt"
    [[ -s "${file}" ]] || continue
    in_pod="$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${file}" | sort -u)"
    in_image="$(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "${file}" | sort -u)"
    instances="$(grep -c '^--- instance ' "${file}")"
    binary["${label}"]="${in_pod}"
    if [[ -n "${in_pod}" && "${in_pod}" == "${in_image}" && "$(count "${in_pod}")" == 1 ]]; then
        ok "${label}: the ${instances} scheduler pods ran the binary of their image $(sed -n 's/^image: //p' "${file}" | sort -u | paste -sd, -) (sha256 ${in_pod:0:16}...)"
    else
        bad "${label}: binary in the pod(s) [${in_pod//$'\n'/ }] and in the image [${in_image//$'\n'/ }]"
    fi
    # Every instance ends with the pod it started with, not restarted, and alone.
    wrong=""
    for end in "$(dir "${label}")"/instance-*.txt; do
        [[ -s "${end}" ]] || continue
        if ! grep -q '^scheduler at the end: [^ ]* uid=[^ ]* restarts=0 ' "${end}" || [[ "$(sed -n 's/^scheduler pods in the cluster at the end, terminating ones included: //p' "${end}")" == *,* ]] || ! grep -q '^log follower alive at the end: yes' "${end}"; then
            wrong+=" $(basename "${end}")"
        fi
    done
    ends="$(ls "$(dir "${label}")"/instance-*.txt 2>/dev/null | wc -l)"
    if [[ -z "${wrong}" && "${ends}" == "${instances}" ]]; then
        ok "${label}: ${instances} scheduler pods, each alone, not restarted, its log followed to its end"
    else
        bad "${label}: scheduler pods restarted, not alone, or their log was not followed to the end:${wrong} (${ends} of ${instances} instances recorded their end)"
    fi
done
same_binary() {
    # same_binary <label> <label> <yes|no>
    [[ -n "${binary[$1]:-}" && -n "${binary[$2]:-}" ]] || return 0
    if [[ "$3" == yes && "${binary[$1]}" == "${binary[$2]}" ]] || [[ "$3" == no && "${binary[$1]}" != "${binary[$2]}" ]]; then
        ok "$1 and $2 ran $([[ "$3" == yes ]] && echo "the same binary" || echo "different binaries")"
    else
        bad "$1 and $2 were expected to run $([[ "$3" == yes ]] && echo "the same binary" || echo "different binaries")"
    fi
}
same_binary base base-key yes
same_binary off on yes
same_binary off on-all yes
same_binary off toggle yes
same_binary base off no
same_binary p9c-off p9c-on yes
same_binary p9c-off p9c-on-all yes
same_binary base p9c-off no
same_binary off p9c-off no
same_binary p9b-off p9b-on yes
same_binary p9b-off p9b-on-all yes
same_binary base p9b-off no
same_binary off p9b-off no
same_binary p9c-off p9b-off no
options() {
    # options <label>: the search options the scheduler logged at the start of its instances, each once.
    sed -n 's/^search options the scheduler logged: //p' "$(dir "$1")/environment.txt" 2>/dev/null | sort -u
}
for label in "${without[@]}"; do
    [[ -s "$(dir "${label}")/environment.txt" ]] || continue
    if [[ "$(options "${label}")" == "none (they are logged when one is on)" ]]; then
        ok "${label}: the scheduler logged no search option"
    else
        bad "${label}: the scheduler logged search options: $(options "${label}" | paste -sd'|' -)"
    fi
done
for label in on p9c-on p9b-on; do
    [[ -s "$(dir "${label}")/environment.txt" ]] || continue
    if [[ "$(options "${label}")" == 'deterministicTieBreak=false hyperNodeRankVerify=false hyperNodeFitBound=false subGroupJobRankVerify=false hyperNodeQueueNodeFilter=false subJobOrderRetry=true' ]]; then
        ok "${label}: the scheduler logged subJobOrderRetry=true and every other search option false"
    else
        bad "${label}: search options the scheduler logged: $(options "${label}" | paste -sd'|' -)"
    fi
done
for label in on-all p9c-on-all p9b-on-all; do
    [[ -s "$(dir "${label}")/environment.txt" ]] || continue
    all='deterministicTieBreak=true hyperNodeRankVerify=true hyperNodeFitBound=true subGroupJobRankVerify=true hyperNodeQueueNodeFilter=true subJobOrderRetry=true'
    control='deterministicTieBreak=true hyperNodeRankVerify=true hyperNodeFitBound=true subGroupJobRankVerify=true hyperNodeQueueNodeFilter=true subJobOrderRetry=false'
    logged="$(options "${label}")"
    if [[ "${logged}" == "${all}" || "${logged}" == "$(printf '%s\n%s' "${control}" "${all}" | sort)" ]]; then
        ok "${label}: the scheduler logged every search option true$(grep -q 'subJobOrderRetry=false' <<<"${logged}" && echo ", and subJobOrderRetry=false in the control of the scenario region")"
    else
        bad "${label}: search options the scheduler logged: $(paste -sd'|' - <<<"${logged}")"
    fi
done
# P9b takes SubGroups for kinds only while every plugin that filters or scores
# declares which labels and annotations of a pod it reads, and the retry says
# so in the log when one does not. With the plugins of these scenarios it must
# not say so, except in the scheduler pod of the scenario fallback, which runs
# one more plugin.
for label in p9b-off "${kinds_of_p9b[@]}"; do
    ls "$(dir "${label}")"/instance-*.txt >/dev/null 2>&1 || continue
    wrong=""; plain=0; extra=0
    for end in "$(dir "${label}")"/instance-*.txt; do
        n="$(sed -n 's/^log lines of the retry about a plugin that does not declare what it reads of a pod: //p' "${end}")"
        if grep -q '^instance [0-9]*: .*, extra plugin ' "${end}"; then
            extra=$(( extra + 1 ))
            if [[ ! "${n}" =~ ^[1-9][0-9]*$ ]]; then wrong+=" $(basename "${end}" .txt): an extra plugin and ${n:-no count of} such lines;"; fi
        else
            plain=$(( plain + 1 ))
            if [[ "${n}" != 0 ]]; then wrong+=" $(basename "${end}" .txt): ${n:-no count of} such lines;"; fi
        fi
    done
    if [[ -z "${wrong}" ]]; then
        ok "${label}: the retry does not report a plugin that does not declare what it reads of a pod in the ${plain} scheduler pods with the plugins of the scenarios$(if (( extra > 0 )); then echo ", and reports one in the ${extra} with an extra plugin"; fi)"
    else
        bad "${label}: log lines of the retry about a plugin that does not declare what it reads of a pod:${wrong}"
    fi
done

# --- the retry in the log and in the counter ---------------------------------------
section "The retry in the log and in the counters of the retry"
for label in "${every[@]}" toggle; do
    ls "$(dir "${label}")"/instance-*.txt >/dev/null 2>&1 || continue
    lines=0; counted=0; trials=0; mismatch=""; summary=""
    for end in "$(dir "${label}")"/instance-*.txt; do
        n="$(sed -n 's/^log lines of the retry (V3 summaries and V4 details): //p' "${end}")"
        lines=$(( lines + ${n:-0} ))
        logged="$(sed -n 's/^    log //p' "${end}" | sort)"
        metric="$(sed -n 's/^    metric //p' "${end}" | sort)"
        counted=$(( counted + $(awk '{ s += $2 } END { print s + 0 }' <<<"${metric}") ))
        if [[ "${logged}" != "${metric}" ]]; then mismatch+=" $(basename "${end}" .txt): log [${logged//$'\n'/, }] counter [${metric//$'\n'/, }];"; fi
        # The counter of the trials, where the scheduler has one: the trials that were logged.
        trials_logged="$(sed -n 's/^trials of the retry in the log (V4): //p' "${end}")"
        trials_counted="$(sed -n 's/^counter volcano_subjob_order_retry_trials_total: //p' "${end}")"
        if [[ "${trials_counted:-absent}" != absent ]]; then
            trials=$(( trials + trials_counted ))
            if [[ "${trials_counted}" != "${trials_logged}" ]]; then mismatch+=" $(basename "${end}" .txt): ${trials_logged} trials in the log, counter ${trials_counted};"; fi
        fi
    done
    summary="$(cat "$(dir "${label}")"/instance-*.txt | sed -n 's/^    log //p' | awk '{ s[$1] += $2 } END { for (r in s) printf "%s=%d ", r, s[r] }')"
    case " ${without[*]} " in
    *" ${label} "*)
        if [[ "${lines}" == 0 && "${counted}" == 0 && "${trials}" == 0 ]]; then
            ok "${label}: no log line of the retry and no count in any scheduler pod"
        else
            bad "${label}: ${lines} log lines of the retry, counter of the candidates ${counted}, of the trials ${trials}, without the argument"
        fi ;;
    *)
        if [[ -z "${mismatch}" && "${counted}" -gt 0 ]]; then
            ok "${label}: in every scheduler pod the counter equals the summaries in the log, by end reason (${summary% })$(if (( trials > 0 )); then echo ", and the counter of the trials the retries in the log (${trials})"; fi)"
        else
            bad "${label}: the counter and the summaries in the log differ, or nothing was counted:${mismatch:- counter ${counted}}"
        fi ;;
    esac
done

# --- jobs that need another order ---------------------------------------------------
section "Jobs that need another order of their SubGroups (K4, K34, K37, K38, K36, K35, K23)"
echo "record: <runs>x <running>/<pods> on <pod>=<node>,... (<HyperNode of the job>) <HyperNode>:<retries>:<end reason>,..."
for scenario in k4 k34 k37 k38 k36 k35 k23; do table "${scenario}.txt" short "${scenario}"; done
declare -A pods=([k4]=2 [k34]=3 [k37]=3 [k38]=3 [k36]=10 [k35]=3 [k23]=2)
for scenario in k4 k34 k37 k38 k36 k35 k23; do
    for label in "${without[@]}"; do
        is "${scenario} is not placed" "${label}" "${scenario}.txt" "${scenario}" running "0/${pods[${scenario}]}"
        is "${scenario}: nothing of the retry is logged" "${label}" "${scenario}.txt" "${scenario}" retry-lines 0
    done
    for label in "${with[@]}"; do
        is "${scenario} runs" "${label}" "${scenario}.txt" "${scenario}" running "${pods[${scenario}]}/${pods[${scenario}]}"
    done
done
front=front_subgroup_unplaced
# The configuration with only the argument: the placement, the candidates that
# were tried again, their retries and how they ended.
is "k4: y on n1, x on n2" on k4.txt k4 on 'x-0=n2,y-0=n1'
is "k4: placed in zone-1" on k4.txt k4 annotation zone-1
is "k4: one retry in zone-1, which works; one in each rack" on k4.txt k4 ends "rack-1:1:step_bound,rack-2:1:${front},zone-1:1:succeeded"
is "k4: the retry handles y first" on k4.txt k4 orders '1:first=worker-1:placed'
is "k34: p on n1, both pods of f on n2" on k34.txt k34 on 'f-0=n2,f-1=n2,p-0=n1'
is "k34: one retry in zone-1, which works; one in each rack" on k34.txt k34 ends "rack-1:1:step_bound,rack-2:1:${front},zone-1:1:succeeded"
is "k34: the retry handles p first, then f" on k34.txt k34 orders '1:first=worker-1,worker-0:placed'
for scenario in k37 k38; do
    is "${scenario}: y on n1, x on n2, w on n3" on "${scenario}.txt" "${scenario}" on 'w-0=n3,x-0=n2,y-0=n1'
    is "${scenario}: placed in zone-1" on "${scenario}.txt" "${scenario}" annotation zone-1
    is "${scenario}: three retries in zone-1, of which the third works" on "${scenario}.txt" "${scenario}" ends "rack-1:2:step_bound,rack-2:2:${front},rack-3:1:${front},zone-1:3:succeeded"
    is "${scenario}: y first, x blocked; x and y first, y blocked again; y moves before x" on "${scenario}.txt" "${scenario}" orders '1:first=y-2:blocked=x-1;2:first=x-1,y-2:blocked=y-2;3:first=y-2,x-1:placed'
done
is "k36: a-wide on n5 and n6" on k36.txt k36 on 'a-wide-0=n[56],a-wide-1=n[56],b-narrow-0=n[1-4],.*'
is "k36: four retries in zone-1, of which the fourth works (the design: three, with SubGroups of the same kind)" on k36.txt k36 ends 'zone-1:4:succeeded'
is "k36: every retry handles one more SubGroup of b-narrow first" on k36.txt k36 orders '1:first=b-narrow-3:blocked=b-narrow-2;2:first=b-narrow-2,b-narrow-3:blocked=b-narrow-1;3:first=b-narrow-1,b-narrow-2,b-narrow-3:blocked=b-narrow-0;4:first=b-narrow-0,b-narrow-1,b-narrow-2,b-narrow-3:placed'
is "k35: y on n1, x on n2, w on n3 (not on n7)" on k35.txt k35 on 'w-0=n3,x-0=n2,y-0=n1'
is "k35: placed in zone-1, not in the region" on k35.txt k35 annotation zone-1
is "k35: the racks and zone-1 are tried again to their end; the region is not" on k35.txt k35 ends "rack-1:2:step_bound,rack-2:2:${front},rack-3:1:${front},rack-7:1:${front},zone-1:3:succeeded(,zone-2:1:${front})?"
is "k23: y on n1, x on n7 or n8" on k23.txt k23 on 'x-0=n[78],y-0=n1'
is "k23: placed in the region" on k23.txt k23 annotation region-1
is "k23: one retry in every narrower candidate; rack-7, rack-8 and zone-2 end with the first SubGroup unplaced" on k23.txt k23 ends "rack-1:1:step_bound,rack-7:1:${front},rack-8:1:${front},region-1:1:succeeded,zone-1:1:step_bound,zone-2:1:${front}"
# The other configurations with the argument: the same placement and the same
# winning candidate; what the other arguments, or the prechecks of P9c, change
# in the other candidates is printed above.
winner() { echo "$(field winner "$1"):$(sed -n "s/.*[=,]$(field winner "$1"):\([0-9]*\):succeeded.*/\1/p" <<<",$(field ends "$1")")"; }
for scenario in k4 k34 k37 k38 k35; do
    have on "${scenario}.txt" || continue
    for label in "${others[@]}"; do
        have "${label}" "${scenario}.txt" || continue
        a="$(rows on "${scenario}.txt" "${scenario}" | while IFS= read -r line; do echo "$(field running "${line}") $(field on "${line}") $(field annotation "${line}") $(winner "${line}") $(field orders "${line}")"; done | sort -u)"
        b="$(rows "${label}" "${scenario}.txt" "${scenario}" | while IFS= read -r line; do echo "$(field running "${line}") $(field on "${line}") $(field annotation "${line}") $(winner "${line}") $(field orders "${line}")"; done | sort -u)"
        if [[ "${a}" == "${b}" ]]; then ok "${label} = on: ${scenario}: same nodes, same candidate, same retries in it (${b})"; else bad "${label} differs from on: ${scenario}"; diff <(echo "${a}") <(echo "${b}") | cut -c1-300 | sed -n '1,6s/^/    /p'; fi
    done
done
for label in "${others[@]}"; do
    is "k36: a-wide on n5 and n6" "${label}" k36.txt k36 on 'a-wide-0=n[56],a-wide-1=n[56],b-narrow-0=n[1-4],.*'
    is "k36: placed by the retry in zone-1" "${label}" k36.txt k36 winner zone-1
    is "k23: y on n1, x on n7 or n8" "${label}" k23.txt k23 on 'x-0=n[78],y-0=n1'
    is "k23: placed by the retry in the region" "${label}" k23.txt k23 ends '.*region-1:1:succeeded.*'
done
# K36 where every SubGroup is a kind of its own (P9a, P9c): four retries.
for label in on-all p9c-on p9c-on-all; do
    is "k36: four retries in zone-1, of which the fourth works" "${label}" k36.txt k36 ends 'zone-1:4:succeeded'
done
# K36 with kinds (P9b), which is the design's K36: the four narrow SubGroups are
# one kind and a-wide is another. One of them is handled first, then two, then
# all four: the one that was blocked and one more from the end of the order.
for label in "${kinds_of_p9b[@]}"; do
    is "k36: three retries in zone-1, of which the third works (the design's number)" "${label}" k36.txt k36 ends 'zone-1:3:succeeded'
    is "k36: one, two and four of the narrow SubGroups are handled first" "${label}" k36.txt k36 orders '1:first=b-narrow-3:blocked=b-narrow-2;2:first=b-narrow-2,b-narrow-3:blocked=b-narrow-1;3:first=b-narrow-1,b-narrow-0,b-narrow-2,b-narrow-3:placed'
    is "k36: two kinds" "${label}" k36.txt k36 kinds 2
    is "k36: the step bound is 4 (1 for a-wide, 1 + 2 for the four narrow SubGroups)" "${label}" k36.txt k36 max-steps 4
done
# The jobs whose SubGroups are all different kinds have as many kinds as
# SubGroups with P9b as well. (The records of the earlier commits have no kinds.)
declare -A subgroups=([k4]=2 [k34]=2 [k37]=3 [k38]=3 [k35]=3 [k23]=2)
for label in "${kinds_of_p9b[@]}"; do
    for scenario in k4 k34 k37 k38 k35 k23; do
        is "${scenario}: every SubGroup is a kind of its own: ${subgroups[${scenario}]} kinds, step bound ${subgroups[${scenario}]}" "${label}" "${scenario}.txt" "${scenario}" kinds "${subgroups[${scenario}]}"
        is "${scenario}: the step bound is the number of SubGroups" "${label}" "${scenario}.txt" "${scenario}" max-steps "${subgroups[${scenario}]}"
    done
done
# K23: no narrower candidate has more than one retry, in any configuration with the argument.
for label in "${with[@]}"; do
    have "${label}" k23.txt || continue
    most="$(field ends "$(rows "${label}" k23.txt k23)" | tr ',' '\n' | { grep -v ':succeeded$' || true; } | awk -F: '{ if ($(NF - 1) + 0 > m) m = $(NF - 1) + 0 } END { print m + 0 }')"
    reasons="$(field ends "$(rows "${label}" k23.txt k23)" | tr ',' '\n' | { grep -v ':succeeded$' || true; } | awk -F: '{ print $NF }' | sort | uniq -c | awk '{ printf "%s%s x%s", sep, $2, $1; sep = ", " }')"
    if (( most <= 1 )); then ok "${label}: k23: at most ${most} retry in a narrower candidate (${reasons:-none was tried again})"; else bad "${label}: k23: ${most} retries in a narrower candidate"; fi
done
# With the prechecks of P9c the narrower candidates of k4 are as the design's
# K4 has them: not tried again, or ended at the first SubGroup after one retry.
# Without them (P9a) rack-1 is tried again once and ends at the step bound.
precheck='capacity_short|count_short|same_usable_nodes'
entries() {
    # entries <label> <file> <ids>: the "<HyperNode>:<retries>:<end reason>" of the records, one per line.
    rows "$1" "$2" "$3" | while IFS= read -r line; do field ends "${line}"; done | tr ',|' '\n\n' | sed -E 's/^[0-9]+x//' | { grep -v '^none$' || true; }
}
for label in "${prechecked[@]}"; do
    have "${label}" k4.txt || continue
    wrong="$(entries "${label}" k4.txt k4 | { grep -v ':succeeded$' || true; } | { grep -vE ":1:${front}\$|:0:(${precheck})\$" || true; } | sort -u | paste -sd' ' -)"
    if [[ -z "${wrong}" ]]; then
        ok "${label}: k4: every narrower candidate is left out by a precheck or ends at the first SubGroup after one retry ($(entries "${label}" k4.txt k4 | { grep -v ':succeeded$' || true; } | sort -u | paste -sd' ' -))"
    else
        bad "${label}: k4: narrower candidates that were tried again otherwise: ${wrong}"
    fi
done
if have on k4.txt; then
    note "on: k4: narrower candidates: $(entries on k4.txt k4 | { grep -v ':succeeded$' || true; } | sort -u | paste -sd' ' -). The design's K4 has them not tried again or ended at the first SubGroup; rack-1 ends at the step bound after one retry without the capacity precheck of P9c."
fi
# A candidate that a precheck leaves out has no retry, in every record.
for label in "${prechecked[@]}"; do
    planned "${label}" || continue
    wrong=""; skipped=0
    for file in k4 k34 k37 k38 k36 k35 k23 pvc k5 k32 region; do
        have "${label}" "${file}.txt" || continue
        wrong+="$(entries "${label}" "${file}.txt" '[a-z0-9-]+' | { grep -E ":[1-9][0-9]*:(${precheck})\$" || true; })"
        skipped=$(( skipped + $(entries "${label}" "${file}.txt" '[a-z0-9-]+' | { grep -cE ":0:(${precheck})\$" || true; }) ))
    done
    if [[ -z "${wrong}" ]] && { (( skipped > 0 )) || ! have "${label}" k4.txt; }; then
        ok "${label}: the candidates that a precheck leaves out have no retry (${skipped} such entries in the records)"
    else
        bad "${label}: candidates with a precheck as end reason and retries, or no candidate left out by a precheck (${skipped}): ${wrong//$'\n'/ }"
    fi
done
# The winning candidate is never tried again beyond the step bound, anywhere.
echo "  design and observed number of retries in the candidate that places the job:"
echo "    k4 design 1; k34 design: not named; k37 design 3; k38 design 3; k36 design 3 (promoted set 1, 2, 4), which needs the kinds of P9b; k23 design: at most 1 in a narrower candidate"
for label in "${with[@]}"; do
    line=""
    for scenario in k4 k34 k37 k38 k36 k35 k23; do
        have "${label}" "${scenario}.txt" || continue
        line+=" ${scenario}=$(rows "${label}" "${scenario}.txt" "${scenario}" | while IFS= read -r record; do winner "${record}"; done | sort -u | paste -sd'|' -)"
    done
    [[ -n "${line}" ]] && echo "    ${label}:${line}"
done

# --- K5 ---------------------------------------------------------------------------
section "K5: a job that fits nowhere and is tried again, 20 sessions"
k5_short() {
    echo "$(field running "$1") sessions=$(field sessions "$1") searched=$(field searched-sessions "$1") with-retries=$(field sessions-with-retries "$1") max-retries=$(field max-retries "$1") max-steps=$(field max-steps "$1") kinds=$(field kinds "$1") over-bound=$(field over-bound "$1")" \
        "trials/session=$(field trials-per-session "$1") podgroup-updates=$(field podgroup-updates "$1") pod-updates=$(field pod-updates "$1") events=$(field events-count-before "$1")->$(field events-count-after "$1") distinct-samples=$(field distinct-samples "$1")"
}
table k5.txt k5_short k5
k5_ends() { field ends "$1"; }
echo "  the candidates that were tried again, per session (<sessions>x<HyperNode>:<retries>:<end reason>,...)"
grouped k5.txt k5 k5_ends "${every[@]}"
for label in "${every[@]}"; do
    is "k5 stays pending" "${label}" k5.txt k5 running 0/3
    is "k5: the PodGroup is not written in 20 sessions" "${label}" k5.txt k5 podgroup-version-unchanged yes
    is "k5: no update of the PodGroup in a watch over the 20 sessions" "${label}" k5.txt k5 podgroup-updates 0
    is "k5: every sample of what the PodGroup and the pods report is the same" "${label}" k5.txt k5 distinct-samples 1
done
for label in "${without[@]}"; do
    is "k5: no retry" "${label}" k5.txt k5 summaries 0
done
for label in "${with[@]}"; do
    have "${label}" k5.txt || continue
    is "k5: no candidate has more retries than the step bound" "${label}" k5.txt k5 over-bound 0
    wrong=""
    while IFS= read -r line; do
        [[ -n "${line}" ]] || continue
        if (( $(field sessions-with-retries "${line}") < 20 || $(field sessions-with-retries "${line}") != $(field searched-sessions "${line}") )); then wrong+=" run=$(field run "${line}")"; fi
    done <<<"$(rows "${label}" k5.txt k5)"
    if [[ -z "${wrong}" ]]; then ok "${label}: k5: the job is tried again in every session that searches for it, 20 or more"; else bad "${label}: k5: sessions without a retry:${wrong}"; fi
done
is "k5: three SubGroups are three kinds, and the step bound is 3" on k5.txt k5 kinds 3
is "k5: the step bound is 3" on k5.txt k5 max-steps 3
is "k5: at most 2 retries in a candidate" on k5.txt k5 max-retries 2
is "k5: the same candidates, retries and ends in every session" on k5.txt k5 ends "[0-9]+x<cluster-top-hypernode>:2:step_bound,rack-1:2:step_bound,rack-2:1:${front},region-1:2:step_bound,zone-1:2:step_bound"
# With kinds (P9b) p and q are one kind and f is another. With p and q first, q
# is blocked again and has only p, which is of its kind, before it: the retry
# ends after one trial (the row "a job that fits nowhere" of the table test).
# rack-1 has not the free slots (the precheck of P9c), and in rack-2 the retry
# ends at p, which goes first and has no node there.
blocked_again=promoted_subgroup_blocked_again
for label in "${kinds_of_p9b[@]}"; do
    is "k5: p and q are one kind, f is another" "${label}" k5.txt k5 kinds 2
    is "k5: the step bound is 3 (1 for f, 1 + 1 for p and q)" "${label}" k5.txt k5 max-steps 3
    is "k5: at most 1 retry in a candidate" "${label}" k5.txt k5 max-retries 1
    is "k5: the same candidates, retries and ends in every session" "${label}" k5.txt k5 ends "[0-9]+x<cluster-top-hypernode>:1:${blocked_again},rack-1:0:capacity_short,rack-2:1:${front},region-1:1:${blocked_again},zone-1:1:${blocked_again}"
done
# What the job reports, with the argument and without it.
k5_reported() { grep -v '^#' "$1" | sort -u; }
for pair in "base base-key" "base off" "off on" "off on-all" "off p9c-off" "off p9c-on" "off p9c-on-all" "off p9b-off" "off p9b-on" "off p9b-on-all"; do
    read -r a b <<<"${pair}"
    same "k5: the conditions of the PodGroup and the messages of the pods" "${a}" "${b}" k5-reported.txt k5_reported
    same "k5: the events of the PodGroup and the pods (reason and message)" "${a}" "${b}" k5-events.txt k5_reported
done
if have off k5.txt; then
    echo "  what the job reports without the argument (off):"
    k5_reported "$(dir off)/k5-reported.txt" | cut -c1-420 | sed 's/^/    /'
fi
# Updates of the pods: the argument must not add any.
for label in "${with[@]}"; do
    have "${label}" k5.txt && have off k5.txt || continue
    most_off="$(rows off k5.txt k5 | while IFS= read -r line; do field pod-updates "${line}"; done | sort -n | tail -n 1)"
    most="$(rows "${label}" k5.txt k5 | while IFS= read -r line; do field pod-updates "${line}"; done | sort -n | tail -n 1)"
    if (( most <= most_off + 2 )); then ok "${label}: k5: ${most} updates of the pods in 20 sessions (off: ${most_off})"; else bad "${label}: k5: ${most} updates of the pods in 20 sessions, off: ${most_off}"; fi
done

# --- K24 --------------------------------------------------------------------------
section "K24: elastic jobs that the search makes ready"
k24_short() { echo "$(field running "$1") ($(field annotation "$1")) retry-lines=$(field retry-lines "$1") summaries=$(field summaries "$1") searched-sessions=$(field searched-sessions "$1") of $(field sessions "$1")"; }
table k24.txt k24_short k24a k24b
for label in "${every[@]}"; do
    is "k24a: two of the three pods run" "${label}" k24.txt k24a running 2/3
    is "k24b: two of the four pods run" "${label}" k24.txt k24b running 2/4
    is "k24: nothing of the retry is logged" "${label}" k24.txt 'k24a|k24b' retry-lines 0
    is "k24: the scheduler goes on searching for the pods that are left" "${label}" k24.txt 'k24a|k24b' searched-sessions '[1-9][0-9]*'
done

# --- regression ---------------------------------------------------------------------
section "Jobs that the search places (regression)"
table regress.txt short rhard rsoft rnone rplain rgang
for label in "${every[@]}"; do
    is "the jobs with SubGroups run on n1 and n2, a SubGroup on each" "${label}" regress.txt 'rhard|rsoft|rnone' on 's-0=n1,s-1=n1,t-0=n2,t-1=n2'
    is "rplain runs on n1" "${label}" regress.txt rplain on 's-0=n1,s-1=n1'
    is "rgang runs" "${label}" regress.txt rgang running 2/2
    is "nothing of the retry is logged for a job the search places" "${label}" regress.txt 'rhard|rsoft|rnone|rplain|rgang' retry-lines 0
done
regress_normal() {
    local line
    while IFS= read -r line; do
        if [[ "${line%% *}" == rgang ]]; then echo "rgang $(field running "${line}")"; else echo "${line%% *} $(field running "${line}") $(field on "${line}") $(field annotation "${line}")"; fi
    done < "$1"
}
for label in base-key off on on-all p9c-off p9c-on p9c-on-all; do
    same "the jobs that the search places: nodes and HyperNode of the job (rgang: pods running)" base "${label}" regress.txt regress_normal
done

# --- a claim --------------------------------------------------------------------------
section "A claim that binds on first use, in a job that the retry places"
for label in "${every[@]}"; do
    have "${label}" pvc-claim.txt || continue
    for run in 1 2; do
        record="$(grep -E "^pvc run=${run} " "$(dir "${label}")/pvc.txt" || true)"
        claim="$(grep -E "^pvc run=${run} " "$(dir "${label}")/pvc-claim.txt" || true)"
        [[ -n "${record}" ]] && printf '    %-12s run %s: %s | %s\n' "${label}:" "${run}" "$(short "${record}")" "${claim#pvc run=* }"
    done
done
for label in "${without[@]}"; do
    is "pvc is not placed" "${label}" pvc.txt pvc running 0/2
    is "pvc: the claim stays pending" "${label}" pvc-claim.txt pvc claim Pending
done
for label in "${with[@]}"; do
    is "pvc runs" "${label}" pvc.txt pvc running 2/2
    is "pvc: y on n1, x on n2" "${label}" pvc.txt pvc on 'x-0=n2,y-0=n1'
    is "pvc: the claim is bound" "${label}" pvc-claim.txt pvc claim Bound
    is "pvc: the volume is on the node of the pod" "${label}" pvc-claim.txt pvc volume-on-the-node-of-the-pod yes
    is "pvc: the volume is on n2, where the trial that is kept put the pod" "${label}" pvc-claim.txt pvc volume-on n2
done

# --- pods created again ------------------------------------------------------------------
section "Pods of a job that the retry placed are deleted and created again (Volcano Job)"
redo_short() { echo "$(field running "$1") on $(field on "$1") created-again=$(field pods-created-again "$1") seconds=$(field seconds "$1") retry-lines=$(field retry-lines "$1") $(field ends "$1")"; }
table redo.txt redo_short placed x-deleted y-deleted both-deleted
for label in "${with[@]}"; do
    is "redo: placed by the retry" "${label}" redo.txt placed running 2/2
    is "redo: pod x is created again and runs" "${label}" redo.txt x-deleted running 2/2
    is "redo: one pod was created again" "${label}" redo.txt 'x-deleted|y-deleted' pods-created-again 1
    is "redo: pod y is created again and runs" "${label}" redo.txt y-deleted running 2/2
    is "redo: both pods are created again and run" "${label}" redo.txt both-deleted running 2/2
    is "redo: both pods were created again" "${label}" redo.txt both-deleted pods-created-again 2
    is "redo: the two new pods are placed by the retry again" "${label}" redo.txt both-deleted ends '.*:succeeded.*'
done

# --- K32 ----------------------------------------------------------------------------------
section "K32: a job of 24 SubGroups that fits nowhere, 20 sessions (trend only)"
k32_short() {
    echo "$(field running "$1") sessions=$(field sessions "$1") with-retries=$(field sessions-with-retries "$1") max-retries=$(field max-retries "$1") max-steps=$(field max-steps "$1") kinds=$(field kinds "$1") over-bound=$(field over-bound "$1")" \
        "trials/session=$(field trials-per-session "$1") task-attempts/session=$(field task-attempts-per-session "$1") allocate-ms/session=$(field allocate-action-ms-per-session "$1") session-ms=$(field session-ms "$1")"
}
table k32.txt k32_short k32
k32_ends() { field ends "$1"; }
echo "  the candidates that were tried again, per session:"
grouped k32.txt k32 k32_ends "${every[@]}"
for label in "${every[@]}"; do
    is "k32 stays pending" "${label}" k32.txt k32 running 0/24
done
for label in "${without[@]}"; do
    is "k32: no retry" "${label}" k32.txt k32 summaries 0
done
for label in "${with[@]}"; do
    is "k32: at least one candidate is tried again (the scenario is valid)" "${label}" k32.txt k32 summaries '[1-9][0-9]*'
    is "k32: no candidate has more retries than the step bound" "${label}" k32.txt k32 over-bound 0
done
is "k32: 24 SubGroups are 24 kinds" on k32.txt k32 kinds 24
is "k32: 24 SubGroups are 24 kinds" p9c-on k32.txt k32 kinds 24
# With kinds (P9b) the eight SubGroups of a policy are one kind. The eight that
# select n1 go first, the eighth of them is blocked again and has only its own
# kind before it: one retry in a candidate.
is "k32: three kinds of eight SubGroups" p9b-on k32.txt k32 kinds 3
is "k32: the step bound is 12 (1 + 3 for each kind)" p9b-on k32.txt k32 max-steps 12
is "k32: one retry in a candidate" p9b-on k32.txt k32 max-retries 1
is "k32: every candidate ends when the SubGroup that is blocked again cannot move" p9b-on k32.txt k32 ends "[0-9]+x<cluster-top-hypernode>:1:${blocked_again},region-1:1:${blocked_again},zone-1:1:${blocked_again}"
if have off k32.txt; then
    for label in "${with[@]}"; do
        have "${label}" k32.txt || continue
        echo "    ${label} against off: task attempts per session x$(awk -v a="$(field task-attempts-per-session "$(rows off k32.txt k32)")" -v b="$(field task-attempts-per-session "$(rows "${label}" k32.txt k32)")" 'BEGIN { if (a > 0) printf "%.1f", b / a; else printf "?" }')," \
            "time of the allocate action per session x$(awk -v a="$(field allocate-action-ms-per-session "$(rows off k32.txt k32)")" -v b="$(field allocate-action-ms-per-session "$(rows "${label}" k32.txt k32)")" 'BEGIN { if (a > 0) printf "%.1f", b / a; else printf "?" }')" \
            "($(field allocate-action-ms-per-session "$(rows off k32.txt k32)") -> $(field allocate-action-ms-per-session "$(rows "${label}" k32.txt k32)") ms)"
    done
fi
# What the kinds of P9b save for this job: fewer trials than with P9c.
fewer() {
    # fewer <description> <label> <label> <file> <id> <key>: the value of the first label is below that of the second.
    local a b
    have "$2" "$4" && have "$3" "$4" || return 0
    a="$(field "$6" "$(rows "$2" "$4" "$5")")"; b="$(field "$6" "$(rows "$3" "$4" "$5")")"
    if awk -v a="${a}" -v b="${b}" 'BEGIN { exit !(a ~ /^[0-9.]+$/ && b ~ /^[0-9.]+$/ && a + 0 < b + 0) }'; then ok "$2 against $3: $1 ($6: ${a} against ${b})"; else bad "$2 against $3: $1: $6 is ${a:-missing} against ${b:-missing}"; fi
}
fewer "k32: fewer trials of the job in a session" p9b-on p9c-on k32.txt k32 trials-per-session
fewer "k32: the tasks of a SubGroup are placed less often in a session" p9b-on p9c-on k32.txt k32 task-attempts-per-session

# --- the unschedulable job cache --------------------------------------------------------------
section "K33 and K39: the unschedulable job cache"
cache_short() {
    echo "$(field running "$1") sessions=$(field sessions "$1") searched=$(field searched-sessions "$1") skipped-by-the-cache=$(field skipped-sessions "$1") with-retries=$(field sessions-with-retries "$1") max-retries=$(field max-retries "$1") over-bound=$(field over-bound "$1") $(field ends "$1")"
}
after_short() { echo "$(field running "$1") on $(field on "$1") seconds=$(field seconds "$1") placed-in-session=$(field placed-in-session "$1") skipped-since=$(field skipped-sessions-since "$1") $(field ends "$1")"; }
for scenario in k33 k39; do
    echo "  ${scenario} while it does not fit"; grouped "${scenario}.txt" "${scenario} before:" cache_short "${every[@]}"
    echo "  ${scenario} after the occupant is deleted"; grouped "${scenario}.txt" "${scenario} after-[a-z0-9-]*:" after_short "${every[@]}"
done
k33c_short() { echo "$(cache_short "$1") | the first session that searched for it: $(field first-search-ends "$1")"; }
echo "  k33c while it does not fit"; grouped k33c.txt "k33c before:" k33c_short "${every[@]}"
echo "  k33c after the occupant is deleted"; grouped k33c.txt "k33c after-[a-z0-9-]*:" after_short "${every[@]}"
within() {
    # within <description> <label> <file> <ids> <key> <limit>: the value is a number of at most the limit.
    local value
    have "$2" "$3" || return 0
    value="$(field "$5" "$(rows "$2" "$3" "$4")")"
    if [[ "${value}" =~ ^[0-9]+$ ]] && (( value <= $6 )); then ok "$2: $1 ($5=${value})"; else bad "$2: $1: $5=${value}, expected at most $6"; fi
}
for label in off p9c-off; do
    is "k33 is not placed while the occupant is there" "${label}" k33.txt 'k33 before:' running 0/2
    is "k33 is not placed after the occupant is deleted either: it needs another order" "${label}" k33.txt 'k33 after-[a-z0-9-]*:' running 0/2
    is "k39 is not placed while the occupant is there" "${label}" k39.txt 'k39 before:' running 0/3
    is "k39 runs after the occupant is deleted" "${label}" k39.txt 'k39 after-[a-z0-9-]*:' running 3/3
done
for label in on p9c-on p9b-on; do
    is "k33 is not placed while the occupant is there" "${label}" k33.txt 'k33 before:' running 0/2
    is "k33 runs after the occupant is deleted" "${label}" k33.txt 'k33 after-[a-z0-9-]*:' running 2/2
    is "k33 is placed by the retry" "${label}" k33.txt 'k33 after-[a-z0-9-]*:' ends '.*:succeeded.*'
    within "k33 is placed within 3 sessions of the deletion" "${label}" k33.txt 'k33 after-[a-z0-9-]*:' placed-in-session 3
    is "k39 is not placed while the occupant is there" "${label}" k39.txt 'k39 before:' running 0/3
    is "k39: at least one candidate is tried again (the scenario is valid)" "${label}" k39.txt 'k39 before:' summaries '[1-9][0-9]*'
    is "k39 is never left out by the cache" "${label}" k39.txt 'k39 before:' skipped-sessions 0
    is "k39: no candidate has more retries than the step bound" "${label}" k39.txt 'k39 before:' over-bound 0
    is "k39 runs after the occupant is deleted" "${label}" k39.txt 'k39 after-[a-z0-9-]*:' running 3/3
    within "k39 is placed within 3 sessions of the deletion" "${label}" k39.txt 'k39 after-[a-z0-9-]*:' placed-in-session 3
    if have "${label}" k39.txt; then
        line="$(rows "${label}" k39.txt "k39 before:")"
        if (( $(field searched-sessions "${line}") >= $(field sessions "${line}") - 1 )); then
            ok "${label}: k39 is searched in every session ($(field searched-sessions "${line}") of $(field sessions "${line}"))"
        else
            bad "${label}: k39 is searched in $(field searched-sessions "${line}") of $(field sessions "${line}") sessions"
        fi
    fi
done
# K33 before the occupant is deleted. Where trials of the retry were made (P9a:
# every candidate is tried again) the job must not be cached. With the
# prechecks of P9c no trial is made, as no candidate has the free slots: the
# design accepts both for such a job (cached and woken by the deletion, or
# searched in every session), so it is only recorded.
if have on k33.txt; then
    line="$(rows on k33.txt "k33 before:")"
    if [[ "$(field max-retries "${line}")" == 0 ]]; then
        note "on: k33: no trial of the retry was made before the deletion ($(field ends "${line}")); searched in $(field searched-sessions "${line}") of $(field sessions "${line}") sessions, left out by the cache in $(field skipped-sessions "${line}")"
    else
        is "k33 is tried again in the sessions before" on k33.txt 'k33 before:' summaries '[1-9][0-9]*'
        is "k33, which was tried again, is never left out by the cache" on k33.txt 'k33 before:' skipped-sessions 0
        if (( $(field searched-sessions "${line}") >= $(field sessions "${line}") - 1 )); then
            ok "on: k33 is searched in every session ($(field searched-sessions "${line}") of $(field sessions "${line}"))"
        else
            bad "on: k33 is searched in $(field searched-sessions "${line}") of $(field sessions "${line}") sessions"
        fi
    fi
fi
for label in p9c-on p9b-on; do
    have "${label}" k33.txt || continue
    line="$(rows "${label}" k33.txt "k33 before:")"
    note "${label}: k33 before the deletion: most retries in a candidate $(field max-retries "${line}") ($(field ends "${line}")); searched in $(field searched-sessions "${line}") of $(field sessions "${line}") sessions, left out by the cache in $(field skipped-sessions "${line}")"
done
# k33c, the second case of K33: no candidate has the free slots for the job.
# Without the prechecks (P9a) every candidate is tried again and ends at the
# first SubGroup, so the job is not cached. With the prechecks of P9c no trial
# is made: the job is cached, and the resources that are released wake it.
# Without the argument the job is cached as well; when it is looked at again
# after the deletion is recorded, not checked: that is not about the retry.
for label in off on p9c-on p9b-on; do
    is "k33c is not placed while the occupant is there" "${label}" k33c.txt 'k33c before:' running 0/3
    is "k33c runs after the occupant is deleted" "${label}" k33c.txt 'k33c after-[a-z0-9-]*:' running 3/3
done
is "k33c is tried again in every candidate, and the retry ends at the first SubGroup" on k33c.txt 'k33c before:' ends "[0-9]+x<cluster-top-hypernode>:1:${front},rack-3:1:${front},region-1:1:${front},zone-1:1:${front}"
is "k33c, which was tried again, is never left out by the cache" on k33c.txt 'k33c before:' skipped-sessions 0
within "k33c is placed within 3 sessions of the deletion" on k33c.txt 'k33c after-[a-z0-9-]*:' placed-in-session 3
for label in p9c-on p9b-on; do
    is "k33c: the prechecks leave every candidate out, without a trial" "${label}" k33c.txt 'k33c before:' first-search-ends "[^,:]+:0:(${precheck})(,[^,:]+:0:(${precheck}))*"
    is "k33c, of which no candidate was tried again, is cached" "${label}" k33c.txt 'k33c before:' skipped-sessions '[1-9][0-9]*'
    within "k33c is placed within 3 sessions of the deletion: the resources that are released wake it" "${label}" k33c.txt 'k33c after-[a-z0-9-]*:' placed-in-session 3
done
if have off k33c.txt; then
    line="$(rows off k33c.txt "k33c before:")"; after="$(rows off k33c.txt "k33c after-[a-z0-9-]*:")"
    note "off: k33c without the argument: left out by the cache in $(field skipped-sessions "${line}") of $(field sessions "${line}") sessions before the deletion; after it the pods run after $(field seconds "${after}") s, in session $(field placed-in-session "${after}") (left out by the cache in $(field skipped-sessions-since "${after}") sessions since the deletion)"
fi
for label in on p9c-on p9b-on; do
    have "${label}" k33c.txt && echo "    ${label}: k33c runs $(field seconds "$(rows "${label}" k33c.txt "k33c after-[a-z0-9-]*:")") s after the deletion, in session $(field placed-in-session "$(rows "${label}" k33c.txt "k33c after-[a-z0-9-]*:")")"
done
for label in off p9c-off; do
    for scenario in k33 k39; do
        have "${label}" "${scenario}.txt" || continue
        line="$(rows "${label}" "${scenario}.txt" "${scenario} before:")"
        note "${label}: ${scenario} without the retry: searched in $(field searched-sessions "${line}") of $(field sessions "${line}") sessions, left out by the cache in $(field skipped-sessions "${line}")"
    done
done

# --- the usable region ---------------------------------------------------------------------------
section "The usable region of required PodGroup anti-affinity together with the retry"
table region.txt short ur ur-without-the-retry
for label in base off on p9c-on; do
    is "ur is not placed without the usable region" "${label}" region.txt ur running 0/4
done
for label in on-all p9c-on-all p9b-on-all; do
    is "ur runs with the usable region and the retry" "${label}" region.txt ur running 4/4
    is "ur: decode in zone-b (n3, n4), prefill in zone-c (n5, n6)" "${label}" region.txt ur on 'd-0=n[34],d-1=n[34],p-0=n[56],p-1=n[56]'
    is "ur is placed by the retry" "${label}" region.txt ur ends '.*:succeeded.*'
    is "ur is not placed with the usable region and without the retry" "${label}" region.txt ur-without-the-retry running 0/4
    is "ur without the retry: nothing of the retry is logged" "${label}" region.txt ur-without-the-retry retry-lines 0
done

# --- SubGroups of one kind (P9b) -----------------------------------------------------------------------
section "kind1: a Volcano Job of six SubGroups of one task that is one rack short"
pending_short() {
    echo "$(field running "$1") sessions=$(field sessions "$1") with-retries=$(field sessions-with-retries "$1") max-retries=$(field max-retries "$1") max-steps=$(field max-steps "$1") kinds=$(field kinds "$1") over-bound=$(field over-bound "$1")" \
        "trials/session=$(field trials-per-session "$1") task-attempts/session=$(field task-attempts-per-session "$1") allocate-ms/session=$(field allocate-action-ms-per-session "$1") trials-counted=$(field trials-counted "$1") | $(field ends "$1")"
}
# of_three <retries>:<end reason>: the three candidates of the job, each with that end, in every session.
of_three() { printf '[0-9]+x<cluster-top-hypernode>:%s,region-1:%s,zone-1:%s' "$1" "$1" "$1"; }
echo "  kind1 (after the bar: <sessions>x<HyperNode>:<retries>:<end reason>,... of a session)"
grouped kind1.txt "kind1 alone:" pending_short "${every[@]}"
for label in "${every[@]}"; do
    is "kind1 stays pending" "${label}" kind1.txt 'kind1 alone:' running 0/6
    is "kind1: no candidate has more retries than the step bound" "${label}" kind1.txt 'kind1 alone:' over-bound 0
done
for label in "${without[@]}"; do
    is "kind1: no retry" "${label}" kind1.txt 'kind1 alone:' summaries 0
    is "kind1: the retry counts no trial" "${label}" kind1.txt 'kind1 alone:' trials-counted 0
done
# Every SubGroup a kind of its own (P9a, P9c): the SubGroup without a rack goes
# first, then the one that has none in that order, and so on: five retries in
# each of the three candidates, in every session.
for label in on on-all p9c-on p9c-on-all; do
    is "kind1: six SubGroups are six kinds" "${label}" kind1.txt 'kind1 alone:' kinds 6
    is "kind1: the step bound is 6" "${label}" kind1.txt 'kind1 alone:' max-steps 6
    is "kind1: five retries in every candidate, in every session" "${label}" kind1.txt 'kind1 alone:' ends "$(of_three 5:step_bound)"
    is "kind1: the retry counts its trials" "${label}" kind1.txt 'kind1 alone:' trials-counted '[1-9][0-9]*'
done
# One kind (P9b): every order is the order of the search, so no trial is made.
for label in "${kinds_of_p9b[@]}"; do
    is "kind1: the six SubGroups are one kind, although the controller numbers their pods" "${label}" kind1.txt 'kind1 alone:' kinds 1
    is "kind1: the step bound is 4 (1 + 3 for a kind of six)" "${label}" kind1.txt 'kind1 alone:' max-steps 4
    is "kind1: no retry in any candidate" "${label}" kind1.txt 'kind1 alone:' max-retries 0
    is "kind1: every candidate ends without a trial, in every session" "${label}" kind1.txt 'kind1 alone:' ends "$(of_three "0:${blocked_again}")"
    is "kind1: the retry counts no trial" "${label}" kind1.txt 'kind1 alone:' trials-counted 0
done
equal() {
    # equal <description> <label> <label> <file> <id> <key>: both labels recorded the same value.
    local a b
    have "$2" "$4" && have "$3" "$4" || return 0
    a="$(field "$6" "$(rows "$2" "$4" "$5")")"; b="$(field "$6" "$(rows "$3" "$4" "$5")")"
    if [[ -n "${a}" && "${a}" == "${b}" ]]; then ok "$2 = $3: $1 ($6=${a})"; else bad "$2 differs from $3: $1: $6 is ${a:-missing} against ${b:-missing}"; fi
}
# What the job costs: with kinds what it costs without the argument.
equal "kind1: as many trials of the job in a session as without the argument" p9b-on off kind1.txt 'kind1 alone:' trials-per-session
equal "kind1: the tasks of a SubGroup are placed as often in a session as without the argument" p9b-on off kind1.txt 'kind1 alone:' task-attempts-per-session
fewer "kind1: fewer trials of the job in a session" p9b-on p9c-on kind1.txt 'kind1 alone:' trials-per-session
fewer "kind1: the tasks of a SubGroup are placed less often in a session" p9b-on p9c-on kind1.txt 'kind1 alone:' task-attempts-per-session
if have off kind1.txt; then
    for label in "${with[@]}"; do
        have "${label}" kind1.txt || continue
        echo "    ${label} against off: task attempts per session x$(awk -v a="$(field task-attempts-per-session "$(rows off kind1.txt 'kind1 alone:')")" -v b="$(field task-attempts-per-session "$(rows "${label}" kind1.txt 'kind1 alone:')")" 'BEGIN { if (a > 0) printf "%.1f", b / a; else printf "?" }')," \
            "time of the allocate action per session x$(awk -v a="$(field allocate-action-ms-per-session "$(rows off kind1.txt 'kind1 alone:')")" -v b="$(field allocate-action-ms-per-session "$(rows "${label}" kind1.txt 'kind1 alone:')")" 'BEGIN { if (a > 0) printf "%.1f", b / a; else printf "?" }')" \
            "($(field allocate-action-ms-per-session "$(rows off kind1.txt 'kind1 alone:')") -> $(field allocate-action-ms-per-session "$(rows "${label}" kind1.txt 'kind1 alone:')") ms)"
    done
fi
# The time of the allocate action is a measurement on a shared host: it is
# only asked to be nearer to the time without the argument than to the time
# with every SubGroup a kind of its own.
if have off kind1.txt && have p9b-on kind1.txt && have p9c-on kind1.txt; then
    a="$(field allocate-action-ms-per-session "$(rows off kind1.txt 'kind1 alone:')")"
    b="$(field allocate-action-ms-per-session "$(rows p9b-on kind1.txt 'kind1 alone:')")"
    c="$(field allocate-action-ms-per-session "$(rows p9c-on kind1.txt 'kind1 alone:')")"
    if awk -v a="${a}" -v b="${b}" -v c="${c}" 'BEGIN { exit !(a ~ /^[0-9.]+$/ && b ~ /^[0-9.]+$/ && c ~ /^[0-9.]+$/ && b + 0 < (a + c) / 2) }'; then
        ok "p9b-on: kind1: the allocate action takes about what it takes without the argument (off ${a} ms, p9b-on ${b} ms, p9c-on ${c} ms per session)"
    else
        bad "p9b-on: kind1: the time of the allocate action per session is not nearer to off than to p9c-on: off ${a} ms, p9b-on ${b} ms, p9c-on ${c} ms"
    fi
fi
# What the job reports is what it reports with the unmodified scheduler, where
# the configuration has no other argument than the retry. With the other
# arguments the search names another pod in the message of the PodGroup, so the
# job is compared with the control kind1x: the same arguments without the retry.
for label in base-key off on p9c-off p9c-on p9b-off p9b-on; do
    same "kind1: the conditions of the PodGroup and the messages of the pods" base "${label}" kind1-reported.txt k5_reported
done
echo "  kind1 with the other arguments of the configuration and without the retry (the control kind1x)"
grouped kind1x.txt "kind1 without-the-retry:" pending_short "${every[@]}"
for label in on-all p9c-on-all p9b-on-all; do
    have "${label}" kind1.txt || continue
    is "kind1x, the control without the retry, stays pending" "${label}" kind1x.txt 'kind1 without-the-retry:' running 0/6
    is "kind1x: no retry" "${label}" kind1x.txt 'kind1 without-the-retry:' summaries 0
    if have "${label}" kind1x-reported.txt && [[ "$(k5_reported "$(dir "${label}")/kind1-reported.txt")" == "$(k5_reported "$(dir "${label}")/kind1x-reported.txt")" ]]; then
        ok "${label}: kind1: the job reports what it reports with the same arguments without the retry"
    else
        bad "${label}: kind1: the job reports something else than with the same arguments without the retry (or the control recorded nothing)"; diff <(k5_reported "$(dir "${label}")/kind1x-reported.txt" 2>/dev/null) <(k5_reported "$(dir "${label}")/kind1-reported.txt") | cut -c1-300 | sed -n '1,6s/^/    /p'
    fi
    if have base kind1-reported.txt; then
        note "${label}: kind1: with the other arguments the job reports $(diff <(k5_reported "$(dir base)/kind1-reported.txt") <(k5_reported "$(dir "${label}")/kind1-reported.txt") | grep -c '^>' || true) of $(k5_reported "$(dir "${label}")/kind1-reported.txt" | wc -l) lines otherwise than with the unmodified scheduler (the pod that the message of the PodGroup names), with the retry and without it"
    fi
done
# With kinds and the other arguments the job costs what it costs without the retry.
for label in "${kinds_of_p9b[@]}"; do
    have "${label}" kind1x.txt && have "${label}" kind1.txt || continue
    a="$(field task-attempts-per-session "$(rows "${label}" kind1.txt 'kind1 alone:')")"; b="$(field task-attempts-per-session "$(rows "${label}" kind1x.txt 'kind1 without-the-retry:')")"
    if [[ -n "${a}" && "${a}" == "${b}" ]]; then ok "${label}: kind1: the tasks of a SubGroup are placed as often in a session as with the same arguments without the retry (${a})"; else bad "${label}: kind1: task attempts per session ${a:-missing}, with the same arguments without the retry ${b:-missing}"; fi
done
if have base kind1-reported.txt; then
    echo "  what the job reports with the unmodified scheduler (base):"
    k5_reported "$(dir base)/kind1-reported.txt" | cut -c1-420 | sed 's/^/    /'
fi

section "reader: a selector in the cluster reads the label by which the controller numbers the pods"
echo "  kind1 while a pod exists whose pod anti-affinity selects by volcano.sh/task-index"
grouped reader.txt "kind1 with-the-reader:" pending_short "${every[@]}"
echo "  kind1 after that pod is deleted"
grouped reader.txt "kind1 after-the-reader:" pending_short "${every[@]}"
for label in "${with[@]}"; do
    is "kind1 stays pending while the reader exists and after" "${label}" reader.txt 'kind1 (with|after)-the-reader:' running 0/6
    is "kind1: no candidate has more retries than the step bound" "${label}" reader.txt 'kind1 (with|after)-the-reader:' over-bound 0
done
# P9b: the SubGroups have one pod each and differ in that label, which is now
# read: they are kinds of their own, and the retry does what it does with P9c.
for label in "${kinds_of_p9b[@]}"; do
    is "reader: the six SubGroups are six kinds while the label is read" "${label}" reader.txt 'kind1 with-the-reader:' kinds 6
    is "reader: the step bound is 6" "${label}" reader.txt 'kind1 with-the-reader:' max-steps 6
    is "reader: five retries in every candidate, in every session" "${label}" reader.txt 'kind1 with-the-reader:' ends "$(of_three 5:step_bound)"
    is "reader: one kind again after the pod is deleted" "${label}" reader.txt 'kind1 after-the-reader:' kinds 1
    is "reader: no retry after the pod is deleted" "${label}" reader.txt 'kind1 after-the-reader:' max-retries 0
    is "reader: every candidate ends without a trial after the pod is deleted" "${label}" reader.txt 'kind1 after-the-reader:' ends "$(of_three "0:${blocked_again}")"
    is "reader: the retry counts no trial after the pod is deleted" "${label}" reader.txt 'kind1 after-the-reader:' trials-counted 0
done
# P9a, P9c: the pod changes nothing.
for label in on on-all p9c-on p9c-on-all; do
    is "reader: six kinds and five retries in every candidate with the pod and without" "${label}" reader.txt 'kind1 (with|after)-the-reader:' ends "$(of_three 5:step_bound)"
done
# The job reports the same while the label is read.
for label in "${with[@]}"; do
    have "${label}" reader-reported.txt && have "${label}" kind1-reported.txt || continue
    if [[ "$(k5_reported "$(dir "${label}")/reader-reported.txt")" == "$(k5_reported "$(dir "${label}")/kind1-reported.txt")" ]]; then
        ok "${label}: reader: the job reports what it reported before the pod existed"
    else
        bad "${label}: reader: the job reports something else while the pod exists"; diff <(k5_reported "$(dir "${label}")/kind1-reported.txt") <(k5_reported "$(dir "${label}")/reader-reported.txt") | cut -c1-300 | sed -n '1,6s/^/    /p'
    fi
done

section "kind1c: the job of kind1 and the unschedulable job cache"
echo "  kind1c while it does not fit"; grouped kind1c.txt "kind1c before:" k33c_short "${every[@]}"
for label in "${every[@]}"; do
    is "kind1c stays pending" "${label}" kind1c.txt 'kind1c before:' running 0/6
done
# Every SubGroup a kind of its own: trials of the retry are made in every
# session, so the job is not cached.
for label in on p9c-on; do
    is "kind1c is tried again in every candidate" "${label}" kind1c.txt 'kind1c before:' ends "$(of_three 5:step_bound)"
    is "kind1c, which was tried again, is never left out by the cache" "${label}" kind1c.txt 'kind1c before:' skipped-sessions 0
done
# One kind (P9b): no trial is made, and the job is recorded as without the
# argument: cached where it is cached without the argument.
if have p9b-on kind1c.txt; then
    line="$(rows p9b-on kind1c.txt 'kind1c before:')"
    is "kind1c: no trial of the retry in the first session that searched for the job" p9b-on kind1c.txt 'kind1c before:' first-search-ends "<cluster-top-hypernode>:0:${blocked_again},region-1:0:${blocked_again},zone-1:0:${blocked_again}"
    is "kind1c: no retry in the sessions after" p9b-on kind1c.txt 'kind1c before:' max-retries 0
    if have off kind1c.txt; then
        reference="$(rows off kind1c.txt 'kind1c before:')"
        if (( $(field skipped-sessions "${reference}") > 0 )); then
            if (( $(field skipped-sessions "${line}") > 0 )); then
                ok "p9b-on: kind1c is cached, as without the argument (left out by the cache in $(field skipped-sessions "${line}") of $(field sessions "${line}") sessions; off: $(field skipped-sessions "${reference}") of $(field sessions "${reference}"))"
            else
                bad "p9b-on: kind1c is not cached (searched in $(field searched-sessions "${line}") of $(field sessions "${line}") sessions), where it is without the argument (left out in $(field skipped-sessions "${reference}") of $(field sessions "${reference}"))"
            fi
        elif (( $(field skipped-sessions "${line}") == 0 )); then
            ok "p9b-on: kind1c is searched in every session, as without the argument (the scenario does not show the cache: the job is not cached without the argument either)"
        else
            bad "p9b-on: kind1c is left out by the cache in $(field skipped-sessions "${line}") sessions, where it is searched in every session without the argument"
        fi
    fi
fi

section "fallback: a plugin that filters and scores and does not declare what it reads of a pod"
echo "  kind1f, the job of kind1"; grouped fallback.txt "kind1f pending:" pending_short "${every[@]}"
table fallback.txt short k36f skipf
for label in "${kinds_of_p9b[@]}"; do
    is "kind1f stays pending" "${label}" fallback.txt 'kind1f pending:' running 0/6
    is "kind1f: every SubGroup is a kind of its own: six kinds" "${label}" fallback.txt 'kind1f pending:' kinds 6
    is "kind1f: the step bound is 6" "${label}" fallback.txt 'kind1f pending:' max-steps 6
    is "kind1f: five retries in every candidate, in every session" "${label}" fallback.txt 'kind1f pending:' ends "$(of_three 5:step_bound)"
    is "k36f runs" "${label}" fallback.txt k36f running 10/10
    is "k36f: a-wide on n5 and n6" "${label}" fallback.txt k36f on 'a-wide-0=n[56],a-wide-1=n[56],b-narrow-0=n[1-4],.*'
    is "k36f: four retries in zone-1, as where every SubGroup is a kind of its own" "${label}" fallback.txt k36f ends 'zone-1:4:succeeded'
    is "k36f: every retry handles one more SubGroup of b-narrow first" "${label}" fallback.txt k36f orders '1:first=b-narrow-3:blocked=b-narrow-2;2:first=b-narrow-2,b-narrow-3:blocked=b-narrow-1;3:first=b-narrow-1,b-narrow-2,b-narrow-3:blocked=b-narrow-0;4:first=b-narrow-0,b-narrow-1,b-narrow-2,b-narrow-3:placed'
    is "k36f: five kinds" "${label}" fallback.txt k36f kinds 5
    is "k36f: the step bound is 5" "${label}" fallback.txt k36f max-steps 5
    is "skipf runs: with every SubGroup a kind of its own the retry places the job of skip" "${label}" fallback.txt skipf running 8/8
    is "skipf: placed in zone-1 by the third retry" "${label}" fallback.txt skipf ends 'rack-1:0:capacity_short,rack-2:0:capacity_short,rack-3:0:capacity_short,zone-1:3:succeeded'
    is "skipf: one, two and three of the SubGroups of w go first" "${label}" fallback.txt skipf orders '1:first=w-7:blocked=w-6;2:first=w-6,w-7:blocked=w-5;3:first=w-5,w-6,w-7:placed'
    is "skipf: eight kinds" "${label}" fallback.txt skipf kinds 8
done
# The numbers of P9c for the same job.
if have p9b-on fallback.txt && have p9c-on kind1.txt; then
    costs() { echo "kinds=$(field kinds "$1") max-steps=$(field max-steps "$1") max-retries=$(field max-retries "$1") trials-per-session=$(field trials-per-session "$1") task-attempts-per-session=$(field task-attempts-per-session "$1") ends=$(field ends "$1" | sed -E 's/(^|\|)[0-9]+x/\1/g')"; }
    a="$(costs "$(rows p9c-on kind1.txt 'kind1 alone:')")"; b="$(costs "$(rows p9b-on fallback.txt 'kind1f pending:')")"
    if [[ "${a}" == "${b}" ]]; then ok "p9b-on with the extra plugin = p9c-on: the job of kind1: ${b}"; else bad "p9b-on with the extra plugin differs from p9c-on for the job of kind1: [${b}] against [${a}]"; fi
fi

section "skip: the SubGroups of a kind that go first double, so some orders are not made (the known limit of P9b, second mechanism)"
table skip.txt short skip
for label in "${without[@]}"; do
    is "skip is not placed" "${label}" skip.txt skip running 0/8
    is "skip: nothing of the retry is logged" "${label}" skip.txt skip retry-lines 0
done
# Every SubGroup a kind of its own (P9a, P9c): one, two, then three of the
# SubGroups of w go first, and with three the job fits.
for label in on on-all p9c-on p9c-on-all; do
    is "skip runs" "${label}" skip.txt skip running 8/8
    is "skip: w-2 w-3 on n1; w-4 p-0 p-1 on n2; p-2 w-0 w-1 on n3" "${label}" skip.txt skip on 'p-0=n2,p-1=n2,p-2=n3,w-0=n3,w-1=n3,w-2=n1,w-3=n1,w-4=n2'
    is "skip: placed in zone-1 by the third retry" "${label}" skip.txt skip ends '(.*,)?zone-1:3:succeeded'
    is "skip: one, two and three of the SubGroups of w go first" "${label}" skip.txt skip orders '1:first=w-7:blocked=w-6;2:first=w-6,w-7:blocked=w-5;3:first=w-5,w-6,w-7:placed'
    is "skip: eight kinds, step bound 8" "${label}" skip.txt skip kinds 8
done
for label in p9c-on p9c-on-all; do
    is "skip: the racks are left out by the capacity" "${label}" skip.txt skip ends 'rack-1:0:capacity_short,rack-2:0:capacity_short,rack-3:0:capacity_short,zone-1:3:succeeded'
done
# With kinds (P9b): after two of the SubGroups of w the four that are left of
# them at the front are two more than tried, and the order with three first
# is never made. The retry goes on to its step bound, in zone-1, in the region
# and in the cluster, in every session, and the job is not placed. The orders
# are those of the rule (promotedSubJobs in order_retry.go), worked out for
# this job before the first run.
for label in "${kinds_of_p9b[@]}"; do
    is "skip is not placed with kinds" "${label}" skip.txt skip running 0/8
    is "skip: two kinds" "${label}" skip.txt skip kinds 2
    is "skip: the step bound is 7 (1 + 2 for the three of p, 1 + 3 for the five of w)" "${label}" skip.txt skip max-steps 7
    is "skip: seven retries in zone-1, in the region and in the cluster, to the step bound" "${label}" skip.txt skip ends '<cluster-top-hypernode>:7:step_bound,rack-1:0:capacity_short,rack-2:0:capacity_short,rack-3:0:capacity_short,region-1:7:step_bound,zone-1:7:step_bound'
    is "skip: the first candidate that is tried again is zone-1" "${label}" skip.txt skip tried-first zone-1
    is "skip: after two of the SubGroups of w, four go first; three never do" "${label}" skip.txt skip its-orders '1:first=w-7:blocked=w-6;2:first=w-6,w-7:blocked=w-5;3:first=w-5,w-4,w-6,w-7:blocked=w-3;4:first=w-3,w-5,w-4,w-6,w-7:blocked=p-2;5:first=p-2,w-3,w-5,w-4,w-6,w-7:blocked=p-1;6:first=p-1,p-2,w-3,w-5,w-4,w-6,w-7:blocked=w-7;7:first=w-7,p-1,p-2,w-3,w-5,w-4,w-6:blocked=w-6'
done
for label in "${kinds_of_p9b[@]}"; do
    have "${label}" skip.txt || continue
    reference="p9c-${label#p9b-}"
    if have "${reference}" skip.txt; then
        note "${label}: skip: $(field running "$(rows "${label}" skip.txt skip)") pods run, where ${reference} has $(field running "$(rows "${reference}" skip.txt skip)"): a job that the retry places when every SubGroup is a kind of its own and does not place with kinds; $(field trials-in-that-session "$(rows "${label}" skip.txt skip)") trials of the job in a session"
    fi
done

section "limit: orders that differ only within a kind are tried once (the known limit of P9b, first mechanism)"
# LIMIT_KINDS_P9B: how many kinds the two SubGroups of the job are with P9b. They
# have the same pods in the same order, a pod of 3 slots and a pod of 2: one
# kind by the rule of the user guide of the P9b branch.
limit_kinds="${LIMIT_KINDS_P9B:-1}"
limit_short() {
    echo "$(field running "$1") on $(field on "$1") seconds=$(field seconds "$1") placed-by=$(field placed-by "$1") in-searched-session=$(field placed-in-searched-session "$1") searched=$(field searched-sessions "$1") skipped-by-the-cache=$(field skipped-sessions "$1") tie-rounds=$(field tie-rounds "$1")" \
        "retry-trials=$(field retry-trials "$1") kinds=$(field kinds "$1") first-search=$(field first-search-ends "$1") placing-session=$(field placing-session-ends "$1")"
}
limit_count() { rows "$1" limit.txt lim | { grep -cE -e "$2" || true; }; }   # limit_count <label> <pattern>
for label in "${every[@]}"; do
    have "${label}" limit.txt || continue
    echo "  ${label}"
    rows "${label}" limit.txt lim | while IFS= read -r line; do echo "    attempt $(field attempt "${line}"): $(limit_short "${line}")"; done
    attempts="$(limit_count "${label}" ' attempt=')"
    echo "    ${label}: ${attempts} jobs: $(limit_count "${label}" ' placed-by=search ') placed by the search ($(limit_count "${label}" ' placed-by=search .* placed-in-searched-session=1 ') in the first session that searched for them), $(limit_count "${label}" ' placed-by=retry ') placed by another order ($(limit_count "${label}" ' placed-by=retry .* placed-in-searched-session=1 ') in the first session), $(limit_count "${label}" ' seconds=timeout ') not placed within 20 s ($(limit_count "${label}" ' seconds=timeout .* skipped-sessions=[1-9]') of them left out by the cache meanwhile)"
    # A job that is placed has the only placement there is.
    wrong="$(rows "${label}" limit.txt lim | { grep ' running=4/4 ' || true; } | { grep -v ' on=a-0=n1,a-1=n2,b-0=n1,b-1=n2 ' || true; })"
    if [[ -z "${wrong}" ]]; then ok "${label}: limit: the jobs that are placed have a-0 and b-0 on n1 and a-1 and b-1 on n2 ($(limit_count "${label}" ' running=4/4 ') of ${attempts})"; else bad "${label}: limit: a job is placed otherwise"; cut -c1-200 <<<"${wrong}" | sed -n '1,3s/^/    /p'; fi
done
# Every SubGroup a kind of its own (P9a, P9c): where the order of the search
# does not place the job, the other order is tried in the same session, and
# when that fails too the job is searched again in the next session.
for label in on-all p9c-on-all; do
    is "limit: the two SubGroups are two kinds" "${label}" limit.txt lim kinds '2|-'
    is "limit: every job is placed within 20 s" "${label}" limit.txt lim running 4/4
    is "limit: a job that was tried again is not left out by the cache" "${label}" limit.txt lim skipped-sessions 0
    have "${label}" limit.txt || continue
    if (( $(limit_count "${label}" ' placed-by=retry ') > 0 )); then
        note "${label}: limit: $(limit_count "${label}" ' placed-by=retry ') of $(limit_count "${label}" ' attempt=') jobs were placed by the order with the other SubGroup first, in a session in which the order of the search did not place them: the order of two SubGroups with the same pods matters here"
    else
        note "${label}: limit: no job was placed by the other order in this run, so the run does not show that the order of the two SubGroups matters (a job is placed by the search in its first session in about one case of four, and by the other order in about three of sixteen)"
    fi
done
for label in "${kinds_of_p9b[@]}"; do
    have "${label}" limit.txt || continue
    if [[ "${limit_kinds}" == 1 ]]; then
        is "limit: the two SubGroups are one kind" "${label}" limit.txt lim kinds '1|-'
        is "limit: no trial of the retry is made" "${label}" limit.txt lim retry-trials 0
        is "limit: no job is placed by another order" "${label}" limit.txt lim placed-by 'search|-'
        if (( $(limit_count "${label}" ' summaries=[1-9]') > 0 )); then
            note "${label}: limit: in $(limit_count "${label}" ' summaries=[1-9]') of $(limit_count "${label}" ' attempt=') jobs the order of the search did not place the job in its first session and the other order was not tried; $(limit_count "${label}" ' seconds=timeout ') of them were not placed within 20 s"
        else
            note "${label}: limit: the search placed every job in its first session, so the run shows nothing about the other order"
        fi
    else
        is "limit: the two SubGroups are ${limit_kinds} kinds" "${label}" limit.txt lim kinds "${limit_kinds}|-"
        is "limit: every job is placed within 20 s" "${label}" limit.txt lim running 4/4
        note "${label}: limit: the two SubGroups are not one kind with this commit, so the other order is tried as with P9c: the job of the user guide's known limit is not a case of it here"
    fi
done

# --- the argument without and with ------------------------------------------------------------------
section "Without the argument: the same records as the unmodified scheduler"
# The two racks of k24 are equally full, so which pod runs on which node is random there.
without_nodes() {
    local line
    while IFS= read -r line; do
        echo "${line%% *} $(field running "${line}") annotation=$(field annotation "${line}") retry-lines=$(field retry-lines "${line}") summaries=$(field summaries "${line}")"
    done < "$1"
}
kind1_normal() {
    local line
    while IFS= read -r line; do
        echo "kind1 $(field running "${line}") summaries=$(field summaries "${line}") trials-per-session=$(field trials-per-session "${line}") task-attempts-per-session=$(field task-attempts-per-session "${line}")"
    done < "$1"
}
# k4 is run twice where the allocate arguments have the retry and once where
# they have not (run.sh), also where the scheduler ignores the argument
# (base-key). What both configurations have is compared: the first record of
# each.
first_record() { normal <(sed -n 1p "$1"); }
records() { grep -c . "$(dir "$1")/$2" 2>/dev/null || true; }
for label in base-key off p9c-off p9b-off; do
    same "k4 (the first record of each; base has $(records base k4.txt), ${label} has $(records "${label}" k4.txt))" base "${label}" k4.txt first_record
    for file in k34.txt k37.txt k38.txt k36.txt k35.txt k23.txt pvc.txt region.txt; do
        same "${file%.txt}" base "${label}" "${file}"
    done
    same "k24 (pods running, HyperNode of the job, no retry)" base "${label}" k24.txt without_nodes
    same "kind1 (pending, no retry, as many trials and task attempts in a session)" base "${label}" kind1.txt kind1_normal
done
same "k32" off p9c-off k32.txt

# --- the ConfigMap ----------------------------------------------------------------------------------
section "The argument changed by the ConfigMap only (toggle)"
toggle="$(dir toggle)/toggle.txt"
if [[ -s "${toggle}" ]]; then
    sed 's/^/    /' "${toggle}" | cut -c1-420
    step() { grep -E "^step=$1 " "${toggle}" || true; }
    trun() { sed -n 's/.*| trun: \(.*\) | counter=.*/\1/p' <<<"$1"; }
    toggled() {
        # toggled <description> <step> <key> <pattern>
        local line value
        line="$(step "$2")"
        if [[ "$3" != counter ]]; then line="${line%%| trun:*}"; fi
        value="$(field "$3" "${line}")"
        if [[ -n "${line}" ]] && grep -qxE -e "$4" <<<"${value}"; then ok "toggle: step $2: $1 ($3=${value})"; else bad "toggle: step $2: $1: $3=${value:-<no record>}, expected $4"; fi
    }
    before="$(sed -n 's/^scheduler before: //p' "${toggle}")"; after="$(sed -n 's/^scheduler after: //p' "${toggle}")"
    if [[ -n "${before}" && "${before}" == "${after}" && "${before}" == *" restarts=0 "* ]]; then
        ok "toggle: the same scheduler pod from the first step to the last, not restarted (${before})"
    else
        bad "toggle: the scheduler pod changed or was restarted: before [${before}] after [${after}]"
    fi
    if [[ "$(grep -c '^step=' "${toggle}")" == 10 && "$(grep '^step=' "${toggle}" | grep -c 'trun-pods-unchanged=yes')" == 10 && "$(grep '^step=' "${toggle}" | while IFS= read -r line; do field running "$(trun "${line}")"; done | sort -u)" == 2/2 ]]; then
        ok "toggle: the pods of the job that runs stay as they are in all 10 steps (same UIDs, no container restart)"
    else
        bad "toggle: the pods of the job that runs changed, or a step is missing ($(grep -c '^step=' "${toggle}") of 10 steps)"
    fi
    toggled "without the argument the job is pending" 1 running 0/2
    toggled "without the argument nothing of the retry is logged" 1 retry-lines 0
    toggled "without the argument nothing is counted" 1 counter none
    toggled "the argument is read from the ConfigMap" 2 read-after '[0-9]+s'
    toggled "with the argument the job runs" 2 running 2/2
    toggled "the job is placed by the retry in zone-1" 2 ends '.*zone-1:1:succeeded.*'
    toggled "argument on: pod x is created again and runs" 3x running 2/2
    toggled "argument on: pod y is created again and runs" 3y running 2/2
    toggled "argument on: both pods are created again and run" 3b running 2/2
    toggled "argument on: the two new pods are placed by the retry" 3b ends '.*:succeeded.*'
    toggled "the argument is turned off through the ConfigMap" 4 read-after '[0-9]+s'
    toggled "argument off: the pods that run stay" 4 running 2/2
    toggled "argument off: pod x is created again and runs" 5x running 2/2
    toggled "argument off: pod y is created again and runs" 5y running 2/2
    toggled "argument off: both pods are created again and stay pending" 5b running 0/2
    toggled "argument off: nothing of the retry is logged" 5b retry-lines 0
    toggled "the argument is turned on again through the ConfigMap" 6 read-after '[0-9]+s'
    toggled "argument on again: the job runs" 6 running 2/2
    toggled "argument on again: the job is placed by the retry" 6 ends '.*:succeeded.*'
    # The counter moves only while the argument is on.
    counter() { sed -n 's/.* counter=\(.*\)$/\1/p' <<<"$(step "$1")"; }
    if [[ "$(counter 3b)" != none && "$(counter 3b)" == "$(counter 4)" && "$(counter 4)" == "$(counter 5x)" && "$(counter 5x)" == "$(counter 5y)" && "$(counter 5y)" == "$(counter 5b)" && "$(counter 6)" != "$(counter 5b)" ]]; then
        ok "toggle: the counter does not move while the argument is off (steps 4 to 5b: $(counter 4)) and moves again after it is turned on (step 6: $(counter 6))"
    else
        bad "toggle: the counter by step: 3b [$(counter 3b)] 4 [$(counter 4)] 5x [$(counter 5x)] 5y [$(counter 5y)] 5b [$(counter 5b)] 6 [$(counter 6)]"
    fi
    echo "  seconds from the change of the ConfigMap until the scheduler logged the new search options: $(grep -o 'read-after=[0-9a-z]*' "${toggle}" | cut -d= -f2 | paste -sd' ' -); until all pods of the job ran: $(grep -o 'all-pods-of-tpend-run-after=[0-9a-z-]*' "${toggle}" | cut -d= -f2 | paste -sd' ' -)"
elif planned toggle; then
    bad "toggle recorded nothing"
fi

echo
if (( deviations == 0 )); then echo "RESULT: everything is as expected"; else echo "RESULT: ${deviations} deviations"; fi
exit "${status}"
