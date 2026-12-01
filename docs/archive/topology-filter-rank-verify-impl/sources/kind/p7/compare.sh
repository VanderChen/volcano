#!/usr/bin/env bash
# Usage: PHASE=p7 compare.sh
#
# Prints what run.sh and toggle.sh recorded for the configurations of verify.sh
# side by side, configurations with the same record together, and checks
#   - that every scheduler pod ran the binary of the image it was given,
#   - that the unmodified scheduler records the same with and without the new
#     arguments, and the changed schedulers the same with the arguments off,
#   - what the arguments are expected to change, and what they must not change.
# Every check prints "ok" or "NOT AS EXPECTED"; the exit status is 1 if a check
# is not ok. A record is "<runs>x <running pods>/<pods> <zones or racks used>
# (<HyperNode recorded for the job>)"; the nodes are random among equal ones, so
# node sets are compared, not which pod runs where.
set -uo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
PHASE="${PHASE:-p7}"
results="${here}/results-${PHASE}"
prefix="${LABEL_PREFIX:-}"
status=0
unmodified=(base base-key)
off_labels=(base base-key off)
on_labels=(on on-all p8-on-all)
p7_labels=(base base-key off on on-all p8-on-all)
queue_off=(base base-key off p8-off)
queue_on=(p8-on p8-on-all)
queue_labels=(base base-key off p8-off p8-on p8-on-all)

dir() { echo "${results}/${prefix}$1"; }
have() { [[ -f "$(dir "$1")/$2" ]]; }
field() { sed -n "s/.* $1=\([^ |;]*\).*/\1/p" <<<"$2" | sed -n 1p; }
short() { echo "$(field running "$1") $(field domains "$1") ($(field annotation "$1"))"; }
ok() { echo "ok: $*"; }
bad() { echo "NOT AS EXPECTED: $*"; status=1; }
rows() { grep -E "^($3) " "$(dir "$1")/$2" 2>/dev/null || true; }   # rows <label> <file> <ids>
count() { grep -c . <<<"$1" || true; }
every() {
    # every <description> <label> <file> <ids> <pattern>: every line of the ids matches the pattern.
    local lines; lines="$(rows "$2" "$3" "$4")"
    if ! have "$2" "$3"; then return; fi
    if [[ -n "${lines}" && "$(count "${lines}")" == "$(grep -cE -e "$5" <<<"${lines}")" ]]; then
        ok "$2: $1 ($(count "${lines}") records)"
    else
        bad "$2: $1"; grep -vE -e "$5" <<<"${lines}" | cut -c1-200 | sed -n '1,4s/^/    /p'
    fi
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
    for cell in "${order[@]}"; do printf '    %-36s %s\n' "${by_cell[${cell}]}:" "${cell}"; done
}
table() {
    # table <file> <formatter> <labels as one word> <id>...
    local file="$1" format="$2" labels="$3" id; shift 3
    for id in "$@"; do echo "  ${id}"; grouped "${file}" "${id}" "${format}" ${labels}; done
}
message() {
    # message <label> <file>: the message of the Unschedulable condition of the PodGroup, nodes anonymous.
    message_of "$(dir "$1")/$2"
}
message_of() {
    # The message names the pod that found no node. Which pod that is depends on
    # the order of the pods of the job, and pods that are created in the same
    # second are ordered by their UIDs, so the index of the pod is left out.
    { grep '"podgroup"' "$1" 2>/dev/null || true; } | sed -E 's/^[0-9]+ //' | jq -r 'select(.type == "Unschedulable") | .message' |
        sed -E 's/<[a-d1-4][a-d1-4]>/<node>/g; s/(Node: [a-z]+)-[0-9]+:/\1-<n>:/g' | sort -u
}
messages() {
    # messages <file> <label>...: the messages, configurations with the same message together.
    local file="$1" label text; shift
    local -A by_text=(); local order=()
    for label in "$@"; do
        have "${label}" "${file}" || continue
        text="$(message "${label}" "${file}")"
        [[ -n "${text}" ]] || continue
        if [[ -z "${by_text[${text}]:-}" ]]; then order+=("${text}"); fi
        by_text["${text}"]+="${by_text[${text}]:+, }${label}"
    done
    for text in "${order[@]}"; do echo "    ${by_text[${text}]}:"; sed 's/^/        /' <<<"${text}"; done
}
# Jobs whose nodes are random among equal ones: only the number of running pods is compared.
random_ids=" preferred preferred-span no-term-span no-term-no-region record "
normal() {
    # normal <file>: the records of a result file without what differs between runs.
    local line id
    while IFS= read -r line; do
        id="${line%% *}"
        if [[ "${random_ids}" == *" ${id} "* ]]; then
            echo "${id} run=$(field run "${line}") $(field running "${line}")"
        else
            echo "${id} run=$(field run "${line}") $(field running "${line}") $(field domains "${line}") $(field nodes "${line}") $(field annotation "${line}") $(field tried "${line}")"
        fi
    done < "$1"
}
mutual_short() { echo "mx $(sed -n 's/.* mx: running=\([^ ]*\) domains=\([^ ]*\).*/\1 \2/p' <<<"$1"), my $(sed -n 's/.* my: running=\([^ ]*\) domains=\([^ ]*\).*/\1 \2/p' <<<"$1"), zones shared: $(field zones-shared "$1")"; }
mutual_normal() { sed -E 's/^([a-z]+) order=([a-z-]+) mx: running=([0-9\/]+) .* my: running=([0-9\/]+) .* zones-shared=(.*)$/\1 \2 mx=\3 my=\4 shared=\5/' "$1"; }
same() {
    # same <description> <label> <label> <file> [<normalizer>]
    local a b normalizer="${5:-normal}"
    if ! have "$2" "$4" || ! have "$3" "$4"; then return; fi
    a="$("${normalizer}" "$(dir "$2")/$4")"; b="$("${normalizer}" "$(dir "$3")/$4")"
    if [[ "${a}" == "${b}" ]]; then ok "$2 = $3: $1"; else bad "$2 differs from $3: $1"; diff <(echo "${a}") <(echo "${b}") | cut -c1-300 | sed -n '1,8s/^/    /p'; fi
}
same_messages() {
    # same_messages <label> <label>: the PodGroups of the jobs that are not placed report the same.
    local file name differ=0 n=0
    for file in "$(dir "$1")"/*-reported.txt; do
        name="$(basename "${file}")"
        [[ -f "${file}" && -f "$(dir "$2")/${name}" ]] || continue
        n=$(( n + 1 ))
        if [[ "$(message "$1" "${name}")" != "$(message "$2" "${name}")" ]]; then
            differ=1; echo "    ${name}:"; diff <(message "$1" "${name}") <(message "$2" "${name}") | cut -c1-600 | sed -n '1,4s/^/        /p'
        fi
    done
    if [[ "${n}" == 0 ]]; then return; fi
    if [[ "${differ}" == 0 ]]; then ok "$1 = $2: message of the PodGroup of every job that is not placed (${n} jobs)"; else bad "$1 differs from $2: message of the PodGroup of a job that is not placed"; fi
}

echo "## configurations"
for label in base base-key off on on-all toggle p8-off p8-on p8-on-all p8-prefix-on; do
    file="$(dir "${label}")/environment.txt"
    [[ -f "${file}" ]] || continue
    echo "${label}: $(sed -n 2p "${file}")"
    pods="$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${file}")"
    images="$(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "${file}")"
    echo "    images: $(sed -n 's/^image: //p' "${file}" | sort | uniq -c | awk '{ printf "%s%s (%d scheduler pods)", sep, $2, $1; sep = ", " }')"
    echo "    imageIDs: $(sed -n 's/^imageID: .*@sha256:\(.\{12\}\).*/\1/p' "${file}" | sort | uniq -c | awk '{ printf "%s%s… (%d)", sep, $2, $1; sep = ", " }')"
    echo "    search options the scheduler logged: $(sed -n 's/^search options the scheduler logged: //p' "${file}" | sort -u | paste -sd'|' | sed 's/|/ | /g')"
    if [[ -n "${pods}" && "${pods}" == "${images}" ]]; then
        ok "${label}: /vc-scheduler in each of the $(count "${pods}") scheduler pods has the sha256 of the local image: $(sort -u <<<"${pods}" | tr '\n' ' ')"
    else
        bad "${label}: /vc-scheduler in a scheduler pod differs from the local image"
    fi
done

echo
echo "## hb: a job that needs the nodes of two free zones (zone a is occupied, zone d is full)"
table hb.txt short "${p7_labels[*]}" k1 k2a k2b hb4 hb5 hb6 k2c k2d k3 five record no-tier no-term-no-region
defect="k1|k2a|k2b|hb4|hb5|hb6|k2c|k2d"
for label in "${off_labels[@]}"; do
    every "the eight variants of the defect are not placed" "${label}" hb.txt "${defect}" ' running=0/4 '
    every "the job whose PodGroup asks for more than a zone has is not placed" "${label}" hb.txt record ' running=0/2 '
done
for label in "${on_labels[@]}"; do
    every "the eight variants of the defect run on the four nodes of zones b and c" "${label}" hb.txt "${defect}" ' running=4/4 domains=b\+c nodes=b1,b2,c1,c2 '
    every "with a region the placement is recorded in region-1" "${label}" hb.txt "k1|k2a|k2b|hb4|hb5|hb6" ' annotation=region-1 '
    every "the job whose PodGroup asks for more than a zone has runs outside zone a and is recorded where its pods are" "${label}" hb.txt record ' running=2/2 domains=(b nodes=b1,b2 annotation=zone-b|c nodes=c1,c2 annotation=zone-c|b\+c nodes=[bc][12],[bc][12] annotation=region-1) '
done
for label in "${p7_labels[@]}"; do
    every "the job that must fit one zone and the job of 5 pods are not placed" "${label}" hb.txt "k3|five" ' running=0/[45] '
    every "the job whose term names a tier that no node has above it is not placed" "${label}" hb.txt no-tier ' running=0/2 '
    every "the job without the term runs" "${label}" hb.txt no-term-no-region ' running=4/4 '
done
# With subGroupJobRankVerifyEnable (on-all, p8-on-all) the candidate HyperNodes
# of a job with SubGroups are ranked before the job is tried in them.
for label in on-all p8-on-all; do
    have "${label}" hb.txt || continue
    every "the jobs with SubGroups and the term run on the four nodes of zones b and c, with subGroupJobRankVerifyEnable" "${label}" hb.txt "k1|k2b|hb5|hb6|k2c" ' running=4/4 domains=b\+c nodes=b1,b2,c1,c2 '
    if grep -q '^search options the scheduler logged: .*subGroupJobRankVerify=true' "$(dir "${label}")/environment.txt" && ! grep '^search options the scheduler logged: ' "$(dir "${label}")/environment.txt" | grep -qv 'subGroupJobRankVerify=true'; then
        ok "${label}: every scheduler pod logged subGroupJobRankVerify=true"
    else
        bad "${label}: a scheduler pod did not log subGroupJobRankVerify=true"
    fi
    if grep -q 'Ranked hyperNodes for job' "$(dir "${label}")/hb-k1-scheduler.log"; then
        ok "${label}: the scheduler logged a rank of the HyperNodes of the job k1, which has SubGroups: $(grep -c 'Ranked hyperNodes for job' "$(dir "${label}")/hb-k1-scheduler.log") distinct lines"
    else
        bad "${label}: no rank of the HyperNodes of the job k1 in the log"
    fi
done
for label in on; do
    have "${label}" hb-k1-scheduler.log || continue
    if grep -q 'Ranked hyperNodes for job' "$(dir "${label}")/hb-k1-scheduler.log"; then bad "${label}: a rank of the HyperNodes of the job k1 without the option"; else ok "${label}: no rank of the HyperNodes of the job k1 without the option"; fi
done
echo "  what the PodGroup reports while the job is not placed:"
for id in k1 k2a k3 five; do echo "  ${id}"; messages "hb-${id}-reported.txt" "${p7_labels[@]}"; done

echo
echo "## controls: jobs that are placed without the usable region"
table controls.txt short "${p7_labels[*]}" fit-one fit-one-zone preferred preferred-span no-term no-term-span
for label in "${p7_labels[@]}"; do
    every "a job with the term that fits a free zone runs in zone b, the fuller one" "${label}" controls.txt "fit-one|fit-one-zone" ' running=2/2 domains=b nodes=b1,b2 annotation=zone-b '
    every "a job with a preferred term only runs outside zone a" "${label}" controls.txt preferred ' running=2/2 domains=[bc] '
    every "a job without a term that must fit a zone runs in zone a, the fullest" "${label}" controls.txt no-term ' running=2/2 domains=a nodes=a1,a2 annotation=zone-a '
    every "the jobs that may use several zones run" "${label}" controls.txt "preferred-span|no-term-span" ' running=4/4 '
done

echo
echo "## empty: every zone is occupied by a PodGroup the job must avoid"
table empty.txt short "${p7_labels[*]}" plain subgroups
for label in "${p7_labels[@]}"; do every "not placed" "${label}" empty.txt "plain|subgroups" ' running=0/4 '; done
echo "  what the PodGroup reports:"
for id in plain subgroups; do echo "  ${id}"; messages "empty-${id}-reported.txt" "${p7_labels[@]}"; done

echo
echo "## churn: a job that stays pending, over 20 sessions"
churn_short() { echo "PodGroup updates $(field podgroup-updates "$1"), pod updates $(field pod-updates "$1"), events $(( $(field event-count-after "$1") - $(field event-count-before "$1") )), session $(field mean-session-ms "$1") ms on average"; }
table churn.txt churn_short "${p7_labels[*]} p8-off p8-on" empty k3 five q-pending
for label in "${p7_labels[@]}" p8-off p8-on; do every "the PodGroup is not updated" "${label}" churn.txt "empty|k3|five|q-pending" ' podgroup-updates=0 '; done

echo
echo "## mutual: two jobs with the term to each other (zone d is free)"
for id in small span plain; do
    for order in x-first y-first together; do
        echo "  ${id}, ${order}"
        for label in "${p7_labels[@]}"; do
            have "${label}" mutual.txt || continue
            printf '    %-12s %s\n' "${label}:" "$(grep "^${id} order=${order} " "$(dir "${label}")/mutual.txt" | while IFS= read -r line; do mutual_short "${line}"; done | paste -sd'|' | sed 's/|/ | /g')"
        done
    done
done
for label in "${p7_labels[@]}"; do
    every "the two jobs never share a zone" "${label}" mutual.txt "small|span|plain" ' zones-shared=none$'
    every "two jobs of 2 pods run in a zone each" "${label}" mutual.txt small ' mx: running=2/2 .* my: running=2/2 '
done
for label in "${off_labels[@]}"; do every "jobs of 4 pods, which need two zones, are not placed" "${label}" mutual.txt "span|plain" ' mx: running=0/4 .* my: running=0/4 '; done
for label in "${on_labels[@]}"; do every "jobs of 4 pods run in two zones each" "${label}" mutual.txt "span|plain" ' mx: running=4/4 .* my: running=4/4 '; done

echo
echo "## recover: a job across zones b and c loses a pod, gets more pods, the scheduler restarts"
for label in "${p7_labels[@]}"; do
    have "${label}" recover.txt || continue
    echo "  ${label}"
    grep -v '^scheduler ' "$(dir "${label}")/recover.txt" | sed -E 's/ seconds=[0-9a-z]+//; s/ pods: .*//; s/^/    /' | cut -c1-200
    if grep -q 'were not run' "$(dir "${label}")/recover.txt"; then continue; fi
    if grep -E 'domains=[a-d+]*a' "$(dir "${label}")/recover.txt" >/dev/null; then bad "${label}: a pod of the job runs in zone a"; else ok "${label}: no pod of the job runs in zone a at any step"; fi
    if [[ "$(grep -c 'while only zone a has room: running=\(4/5\|6/7\) ' "$(dir "${label}")/recover.txt")" == 2 ]]; then
        ok "${label}: a pod that is added while only zone a has room stays pending"
    else
        bad "${label}: a pod that is added while only zone a has room"
    fi
    if [[ "$(grep -c -e 'created again: running=4/4 ' -e 'created again after the restart: running=5/5 ' -e 'zone d freed: running=5/5 ' -e 'added after the restart: running=6/6 ' -e 'pods replaced: none' "$(dir "${label}")/recover.txt")" == 5 ]]; then
        ok "${label}: pods that are created again or added run again, before and after the restart, and the restart replaces no pod"
    else
        bad "${label}: pods that are created again or added"
    fi
done
for label in "${off_labels[@]}"; do every "the job is not placed" "${label}" recover.txt "placed:" ' running=0/4 '; done

echo
echo "## nominated: pods nominated to nodes before the scheduler sees them"
nominated_short() { echo "$(short "$1"), pods on their nominated node $(field pods-on-their-nominated-node "$1"); log lines about a nominated node that is not used: $(field log-lines "$1"), naming $(field log-pods "$1") pods, reason $(field log-reasons "$1")"; }
table nominated.txt nominated_short "${p7_labels[*]}" k18 k19
for label in "${off_labels[@]}"; do every "not placed, and no log line about a nominated node that is not used" "${label}" nominated.txt "k18|k19" ' running=0/4 .* log-lines=0 '; done
for label in "${on_labels[@]}"; do
    every "pods nominated to a free node of zone a run in zones b and c" "${label}" nominated.txt k18 ' running=4/4 domains=b\+c .* pods-on-their-nominated-node=0/4 '
    every "the scheduler logs for each of the 4 pods that the nominated node is not used, with the reason podGroupAntiAffinity" "${label}" nominated.txt k18 ' log-lines=[1-9][0-9]* log-pods=4 log-reasons=podGroupAntiAffinity '
    every "pods nominated to the nodes of zones b and c run on them, and nothing is logged about them" "${label}" nominated.txt k19 ' running=4/4 domains=b\+c .* pods-on-their-nominated-node=4/4 log-lines=0 '
done
for label in "${on_labels[@]}"; do
    have "${label}" nominated-k18-scheduler.log && sed -n '1s/^/    /p' "$(dir "${label}")/nominated-k18-scheduler.log" | cut -c1-240
done

echo
echo "## irregular: a node is a member of two racks"
for label in "${p7_labels[@]}"; do
    have "${label}" irregular.txt || continue
    echo "  ${label}"
    sed -E 's/ seconds=[0-9a-z]+//; s/^/    /' "$(dir "${label}")/irregular.txt"
    sed -n '1s/^/    /p' "$(dir "${label}")/irregular-scheduler.log" | cut -c1-200
done
for label in "${p7_labels[@]}"; do every "not placed while the HyperNodes are not a tree" "${label}" irregular.txt "k1 with rack-x:" ' running=0/4 '; done
for label in "${off_labels[@]}"; do every "not placed after the extra rack is removed either" "${label}" irregular.txt "k1 after rack-x is removed:" ' running=0/4 '; done
for label in "${on_labels[@]}"; do
    every "placed once the extra rack is removed" "${label}" irregular.txt "k1 after rack-x is removed:" ' running=4/4 domains=b\+c '
    every "the scheduler logs once, over 10 sessions or more, that the usable region is not applied" "${label}" irregular.txt "k1 with rack-x:" ' log-lines=1 sessions=[1-9][0-9]$'
    every "and once more when the HyperNodes stop being a tree again" "${label}" irregular.txt "rack-x again:" ' running=4/4 .* log-lines=1 sessions=[0-9]+$'
done
for label in "${off_labels[@]}"; do every "nothing is logged about the usable region" "${label}" irregular.txt "k1 with rack-x:|rack-x again:" ' log-lines=0 '; done

echo
echo "## cache: the unschedulable job cache; the PodGroup a pending job avoids is deleted"
cache_short() { echo "before $(sed -n 's/.* before: running=\([^ ]*\).*/\1/p' <<<"$1"), skipped by the cache $(field skipped-by-the-cache-in-10s "$1") times in 10 s; after the deletion $(sed -n 's/.* deleted: running=\([^ ]*\) domains=\([^ ]*\).*/\1 \2/p' <<<"$1") after $(field seconds-from-the-deletion "$1") s"; }
table cache.txt cache_short "${p7_labels[*]}" fit-one span
for label in "${p7_labels[@]}"; do every "a job of 2 pods runs in the freed zone within 5 seconds" "${label}" cache.txt fit-one ' deleted: running=2/2 domains=b .* seconds-from-the-deletion=[0-5]$'; done
for label in "${off_labels[@]}"; do every "a job of 5 pods is still not placed: it needs more than one zone" "${label}" cache.txt span ' deleted: running=0/5 '; done
for label in "${on_labels[@]}"; do every "a job of 5 pods runs within 5 seconds, using the freed zone" "${label}" cache.txt span ' deleted: running=5/5 .* seconds-from-the-deletion=[0-5]$'; done

echo
echo "## grow: jobs that change after they were placed"
for label in "${p7_labels[@]}"; do
    have "${label}" grow.txt || continue
    echo "  ${label}"
    sed -E 's/ seconds=[0-9a-z]+//; s/ pods: .*//; s/^/    /' "$(dir "${label}")/grow.txt" | cut -c1-200
done
for label in "${p7_labels[@]}"; do
    every "the job of 2 pods is placed in zone b" "${label}" grow.txt "g1 placed:" ' running=2/2 domains=b nodes=b1,b2 annotation=zone-b '
done
for label in "${off_labels[@]}"; do every "the job of k2d is not placed" "${label}" grow.txt "g2 placed:" ' running=0/4 '; done
for label in "${on_labels[@]}"; do
    have "${label}" grow.txt || continue
    every "the job of k2d runs in zones b and c" "${label}" grow.txt "g2 placed:" ' running=4/4 domains=b\+c nodes=b1,b2,c1,c2 '
    every "its pods that are created again run in zones b and c again, before and after a restart of the scheduler" "${label}" grow.txt "g2 pod grow-[01] deleted and created again( after the restart)?:" ' running=4/4 domains=b\+c nodes=b1,b2,c1,c2 '
    every "a fifth pod runs in zone d once it is free" "${label}" grow.txt "g2 zone d freed and pod grow-4 added:" ' running=5/5 domains=b\+c\+d '
done

echo
echo "## queue: the queue team is limited to the nodes of a node group (topology racks)"
queue_short() { echo "$(short "$1") tried $(field tried "$1")"; }
table queue.txt queue_short "${queue_labels[*]}" q-excluded q-pending q-partial q-none
for label in "${queue_off[@]}"; do
    every "the rack without a node of the group is tried; the job runs in rack 2" "${label}" queue.txt q-excluded ' running=2/2 domains=2 nodes=2a,2b annotation=rack-2 .* tried=rack-1,rack-2,rack-3,rack-4$'
    every "the job that fits no rack of the group is tried in every rack" "${label}" queue.txt q-pending ' running=0/2 .* tried=rack-1,rack-2,rack-3,rack-4$'
    every "the rack that is fuller as a whole is chosen: rack 1" "${label}" queue.txt q-partial ' running=2/2 domains=1 nodes=1a,1a annotation=rack-1 '
done
for label in "${queue_on[@]}"; do
    every "the rack without a node of the group is not tried; the job runs in rack 2" "${label}" queue.txt q-excluded ' running=2/2 domains=2 nodes=2a,2b annotation=rack-2 .* tried=(rack-[123],?)+$'
    every "the job that fits no rack of the group is not tried in rack 4" "${label}" queue.txt q-pending ' running=0/2 .* tried=(rack-[123],?)*$'
    every "the rack that is fuller on the nodes of the group is chosen: rack 2" "${label}" queue.txt q-partial ' running=2/2 domains=2 nodes=2a,2a annotation=rack-2 '
done
for label in "${queue_labels[@]}"; do
    every "a job of a queue without node group runs in rack 4, the fullest" "${label}" queue.txt q-none ' running=2/2 domains=4 nodes=4a,4b annotation=rack-4 '
done
echo "  what the PodGroup of q-pending reports:"
messages queue-q-pending-reported.txt "${queue_labels[@]}"

echo
echo "## queue-cache: the queue filter with the unschedulable job cache; the pod that fills the queue's node of rack 1 is deleted"
queue_cache_short() { echo "before $(sed -n 's/.* before: running=\([^ ]*\).*/\1/p' <<<"$1"), skipped by the cache $(field skipped-by-the-cache-in-10s "$1") times in 10 s, tried in $(field tried-before "$1"); after the deletion $(sed -n 's/.* deleted: running=\([^ ]*\) domains=\([^ ]*\) nodes=\([^ ]*\).*/\1 on \3/p' <<<"$1") after $(field seconds-from-the-deletion "$1") s"; }
table queue-cache.txt queue_cache_short "${queue_labels[*]} p8-prefix-on" r1
for label in "${queue_labels[@]}"; do
    every "the job is in the cache while it is pending" "${label}" queue-cache.txt r1 ' before: running=0/2 .* skipped-by-the-cache-in-10s=[1-9]'
    every "the job runs on the freed node within 5 seconds" "${label}" queue-cache.txt r1 ' deleted: running=2/2 domains=1 nodes=1a,1a .* seconds-from-the-deletion=[0-5] '
done
for label in "${queue_off[@]}"; do every "rack 1 is tried while the job is pending" "${label}" queue-cache.txt r1 ' tried-before=rack-1,rack-2 '; done
for label in p8-on; do every "rack 1 is not tried while the job is pending" "${label}" queue-cache.txt r1 ' tried-before=rack-2 '; done
# The scheduler of P8 before the review fixes, with the option: the defect the fix is for.
every "the commit before the fix waits for the maximum skip time of the cache (30 seconds or more)" p8-prefix-on queue-cache.txt r1 ' skipped-by-the-cache-in-10s=[1-9].* seconds-from-the-deletion=([3-9][0-9]|timeout) '

echo
echo "## stack: the job has the term and its queue is limited to a node group (topology hb, both plugins)"
stack_labels=(base base-key off on on-all p8-off p8-on p8-on-all)
table stack.txt short "${stack_labels[*]}" s-fit s-none
for label in base base-key off p8-off p8-on; do every "without the usable region the job of 3 pods, which needs two zones, is not placed" "${label}" stack.txt s-fit ' running=0/3 '; done
for label in "${on_labels[@]}"; do every "the job of 3 pods runs on the nodes of the group outside zone a" "${label}" stack.txt s-fit ' running=3/3 domains=b\+c nodes=b1,b2,c1 annotation=region-1 '; done
for label in "${stack_labels[@]}"; do every "the job whose queue can only use a node of zone a is not placed" "${label}" stack.txt s-none ' running=0/1 '; done
echo "  what the PodGroup of s-none reports, and the HyperNodes it was tried in:"
messages stack-s-none-reported.txt "${stack_labels[@]}"
for label in "${stack_labels[@]}"; do
    have "${label}" stack-s-none-scheduler.log && printf '    %-12s %s\n' "${label}:" "$(grep '^tried:' "$(dir "${label}")/stack-s-none-scheduler.log")"
done

if have toggle toggle.txt; then
    echo
    echo "## toggle: the argument changed by the ConfigMap only, then the unmodified scheduler"
    file="$(dir toggle)/toggle.txt"
    sed -E 's/ pods: [^;]*//; s/^/    /' "${file}" | cut -c1-260
    if [[ "$(grep '^scheduler: ' "${file}" | sed -n '1,4p' | sort -u | wc -l)" == 1 ]] && grep '^scheduler: ' "${file}" | sed -n 1p | grep -q 'restarts=0 '; then
        ok "toggle: the same scheduler pod, not restarted, from step 1 to step 6"
    else
        bad "toggle: the scheduler pod changed between step 1 and step 6"
    fi
    step() { grep -E "^$1 " "${file}" | grep -qE -e "$2" && ok "toggle: step $1: $3" || bad "toggle: step $1: $3"; }
    step 1 ' running=0/4 ' "argument off: the job is not placed"
    step 2 ' running=4/4 domains=b\+c ' "argument on by the ConfigMap: the job runs in zones b and c"
    step 3 ' running=4/4 .* pods replaced: none' "argument off by the ConfigMap: the pods stay"
    step 4 ' running=4/4 domains=b\+c ' "argument off: one pod that is created again runs again"
    step 5 ' running=2/4 ' "argument off: two pods of two zones that are created again stay pending"
    step 6 ' running=4/4 domains=b\+c ' "argument on by the ConfigMap: the two pods run"
    step 7 ' running=4/4 .* pods replaced: none' "unmodified scheduler: the pods stay"
    step 8 ' running=4/4 domains=b\+c ' "unmodified scheduler: one pod that is created again runs again"
    step 9 ' running=2/4 ' "unmodified scheduler: two pods of two zones that are created again stay pending"
fi

echo
echo "## the unmodified scheduler ignores the new arguments, and the changed schedulers do the same with the arguments off"
for pair in "base base-key" "base off"; do
    read -r a b <<<"${pair}"
    for file in hb.txt controls.txt empty.txt nominated.txt irregular.txt grow.txt queue.txt queue-cache.txt stack.txt; do same "${file%.txt}" "${a}" "${b}" "${file}"; done
    same mutual "${a}" "${b}" mutual.txt mutual_normal
    same_messages "${a}" "${b}"
done
same "queue" base p8-off queue.txt
same "queue-cache" base p8-off queue-cache.txt
same "stack" base p8-off stack.txt
same "queue: message of the PodGroup of q-pending" base p8-off queue-q-pending-reported.txt "message_of"
echo
echo "## the search options and the P8 build on top of the usable region"
for b in on-all p8-on-all; do
    for file in hb.txt controls.txt empty.txt nominated.txt irregular.txt stack.txt; do same "${file%.txt}" on "${b}" "${file}"; done
    same mutual on "${b}" mutual.txt mutual_normal
done
# With hyperNodeRankVerifyEnable the racks are tried from the best score down, so
# the racks that are tried differ between p8-on and p8-on-all; the placement must not.
queue_placement() { normal "$1" | awk '{ print $1, $2, $3, $4, $5, $6 }'; }
same "queue: where the jobs run" p8-on p8-on-all queue.txt queue_placement
echo
if [[ "${status}" == 0 ]]; then echo "every check is ok"; else echo "some checks are NOT AS EXPECTED"; fi
exit "${status}"
