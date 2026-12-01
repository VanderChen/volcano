#!/usr/bin/env bash
# Usage: selftest/report-tables.sh [<results directory>]
#
# Prints, as Markdown, the tables of subagents/p5-kind-report.md that are read
# straight from the records of a run of verify.sh (results-p5 unless given):
# the scheduler pods of every configuration, the summaries by job, and the
# write traffic. It reads only; it is not part of the verification.
set -uo pipefail
export LC_ALL=C
here="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
results="${1:-${here}/results-p5}"
field() { sed -n "s/.* $1=\([^ ]*\).*/\1/p" <<<" $2" | sed -n 1p; }
row() { grep -E "^$2 " "${results}/$1" 2>/dev/null | tail -n 1; }
plain() { tr '_' ' '; }
labels="$(awk '{ print $1 }' "${results}/plan.txt")"

echo "### Scheduler pods"
echo
echo "| Configuration | Image | Scheduler pods | Binary in the pod = binary of the image (sha256, first 16) | Restarts (start / end of every pod) | Options the scheduler logged | Cache gate, -v |"
echo "| --- | --- | --- | --- | --- | --- | --- |"
for label in ${labels}; do
    environment="${results}/${label}/environment.txt"
    [[ -s "${environment}" ]] || continue
    line="$(grep -E "^${label} " "${results}/plan.txt" | tail -n 1)"
    pod="$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "${environment}" | sort -u | cut -c1-16 | paste -sd' ' -)"
    image="$(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "${environment}" | sort -u | cut -c1-16 | paste -sd' ' -)"
    starts="$(grep -c '^scheduler pod: .* restarts=0$' "${environment}")"
    ends="$(cat "${results}/${label}"/instance-*.txt 2>/dev/null | grep -c '^scheduler at the end: .* restarts=0 ')"
    options="$(sed -n 's/^search options the scheduler logged: //p' "${environment}" | sort -u | sed -E 's/deterministicTieBreak/tie/; s/hyperNodeRankVerify/rank/; s/hyperNodeFitBound/fit/; s/subGroupJobRankVerify/sgRank/; s/hyperNodeQueueNodeFilter/queue/; s/subJobOrderRetry/retry/; s/hyperNodeDecisionRecord/record/; s/ \(they are logged when one is on\)//' | paste -sd'/' -)"
    echo "| \`${label}\` | \`$(sed -n 's/^image: volcanosh\/vc-scheduler://p' "${environment}" | sort -u | cut -c1-20 | paste -sd' ' -)\` | $(grep -c '^--- instance ' "${environment}") | \`${pod}\` $([[ "${pod}" == "${image}" ]] && echo "= image" || echo "≠ image \`${image}\`") | ${starts} × 0 / ${ends} × 0 | ${options} | $(field cache "${line}"), $(field verbosity "${line}") |"
done
echo
echo "### Pod of every scheduler instance (name, UID)"
echo
echo '```text'
for label in ${labels}; do
    [[ -s "${results}/${label}/environment.txt" ]] || continue
    awk -v label="${label}" '/^--- instance / { n = $3 } /^scheduler pod: / { printf "%-15s instance %-3s %s %s\n", label, n, $3, $4 }' "${results}/${label}/environment.txt"
done
echo '```'
echo
echo "### The part \"Search:\" by job and configuration"
echo
with="on-fit on on-all on-random on-cache on-v3"
echo "| Job | $(for label in ${with}; do printf '`%s` | ' "${label}"; done)"
echo "| --- | $(for label in ${with}; do printf -- '--- | '; done)"
for spec in pending.txt:c01 pending.txt:c00 pending.txt:cfit pending.txt:csg pending.txt:cnt pending.txt:c10 pending.txt:k13 pending.txt:cvj wait.txt:c07a wait.txt:c07b region.txt:c03 queue.txt:c04 launcher.txt:cbf; do
    file="${spec%%:*}"; job="${spec##*:}"
    printf '| %s |' "${job}"
    for label in ${with}; do
        line="$(row "${label}/${file}" "${job}")"
        if [[ -z "${line}" ]]; then printf ' — |'; else printf ' %s |' "$(field search "${line}" | plain | sed -E 's/no placement //; s/ failed verification/ f/g; s/ skipped by resources/ s/g')"; fi
    done
    echo
done
echo
echo "(f = failed verification, s = skipped by resources; — = the scenario does not run in the configuration; none = no part. Without the argument every cell is none.)"
echo
echo "### Write traffic of the pending jobs (K3)"
echo
echo "PodGroup writes since the creation / in the sessions observed, pod writes since the creation / in the sessions observed."
echo
jobs="c01 c00 cfit csg cnt c10 k13 cvj"
echo "| Configuration | Sessions | $(for job in ${jobs}; do printf '%s | ' "${job}"; done)"
echo "| --- | --- | $(for job in ${jobs}; do printf -- '--- | '; done)"
for label in ${labels}; do
    [[ -s "${results}/${label}/pending-writes.txt" ]] || continue
    printf '| `%s` | %s |' "${label}" "$(field sessions "$(row "${label}/pending-writes.txt" c01)")"
    for job in ${jobs}; do
        line="$(row "${label}/pending-writes.txt" "${job}")"
        printf ' %s/%s, %s/%s |' "$(field podgroup-writes "${line}")" "$(field podgroup-writes-in-the-window "${line}")" "$(field pod-writes "${line}")" "$(field pod-writes-in-the-window "${line}")"
    done
    echo
done
echo
echo "### After the extra occupant of n4 is deleted (K4) and after the scheduler pod is replaced (K12): PodGroup writes/pod writes"
echo
echo "| Configuration | Step | $(for job in ${jobs}; do printf '%s | ' "${job}"; done)"
echo "| --- | --- | $(for job in ${jobs}; do printf -- '--- | '; done)"
for label in ${labels}; do
    for step in pending-k4.txt:K4 restart.txt:K12; do
        file="${step%%:*}"
        [[ -s "${results}/${label}/${file}" ]] || continue
        printf '| `%s` | %s |' "${label}" "${step##*:}"
        for job in ${jobs}; do line="$(row "${label}/${file}" "${job}")"; printf ' %s/%s |' "$(field podgroup-writes "${line}")" "$(field pod-writes "${line}")"; done
        echo
    done
done
echo
echo "### A job behind a job that can only wait (K15, case c14)"
echo
echo "| Configuration | Sessions | Rack c14a waits in, by session | Changes | Summary of c14b, by session | PodGroup of c14b: writes since the creation / in the sessions | Pods of c14b | Pods of c14a | Sessions the cache left c14b out |"
echo "| --- | --- | --- | --- | --- | --- | --- | --- | --- |"
for label in ${labels}; do
    [[ -s "${results}/${label}/wait-c14.txt" ]] || continue
    a="$(row "${label}/wait-c14.txt" c14a)"; b="$(row "${label}/wait-c14.txt" c14b)"
    echo "| \`${label}\` | $(field sessions "${b}") | \`$(field racks-of-c14a "${b}")\` | $(field changes-of-rack "${b}") | \`$(field summaries-of-c14b "${b}")\` | $(field podgroup-writes "${b}") / **$(field podgroup-writes-in-the-window "${b}")** | $(field pod-writes "${b}") / $(field pod-writes-in-the-window "${b}") | $(field pod-writes "${a}") / $(field pod-writes-in-the-window "${a}") | $(field skipped-sessions "$(row "${label}/wait.txt" c14b)") |"
done
echo
echo "### The job with a launcher (scenario launcher)"
echo
echo "| Configuration | Sessions | Message counts an Allocated task | backfill gave the launcher a node (sessions, node) | Summary in the condition | Summary in the scheduler log | PodGroup / pod writes in the sessions |"
echo "| --- | --- | --- | --- | --- | --- | --- |"
for label in ${labels}; do
    [[ -s "${results}/${label}/launcher-state.txt" ]] || continue
    s="$(row "${label}/launcher-state.txt" cbf)"; l="$(row "${label}/launcher.txt" cbf)"
    echo "| \`${label}\` | $(field sessions "${s}") | $(field allocated-in-the-message "${s}") | $(field backfill-gave-the-launcher-a-node "${s}"), $(field on "${s}") | $(field search "${l}" | plain) | $(field log-summaries "${l}" | plain) | $(field podgroup-writes-in-the-window "${s}") / $(field pod-writes-in-the-window "${s}") |"
done
echo
echo "### Log volume per session with the pending jobs (K10)"
echo
echo "| Configuration | -v | Sessions | Lines | Bytes | Selected | Summaries | Job tables | SubJob tables |"
echo "| --- | --- | --- | --- | --- | --- | --- | --- | --- |"
for label in ${labels}; do
    [[ -s "${results}/${label}/pending-window.txt" ]] || continue
    line="$(cat "${results}/${label}/pending-window.txt")"
    echo "| \`${label}\` | $(field verbosity "$(grep -E "^${label} " "${results}/plan.txt" | tail -n 1)") | $(field sessions "${line}") | $(field log-lines-per-session "${line}") | $(field log-bytes-per-session "${line}") | $(field selected-per-session "${line}") | $(field not-found-per-session "${line}") | $(field job-tables-per-session "${line}") | $(field subjob-tables-per-session "${line}") |"
done
