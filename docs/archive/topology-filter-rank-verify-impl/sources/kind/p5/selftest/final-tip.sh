#!/usr/bin/env bash
# Usage: selftest/final-tip.sh <results directory>
#
# Rewrites the records of a run on 9b972fccd in place as the final tip of P5 is
# expected to report them (review dispositions S4 and M1):
#   - the tiers of every part "Search:" are listed widest first;
#   - a message that counts Pipelined tasks holds no part "Search:".
# The result is fabricated: it stands for expectations, not for observations.
set -euo pipefail
results="$(cd "$1" && pwd)"
export LC_ALL=C
verdict='(failed verification|skipped by resources|not selected|not evaluated)'
reverse='
function reversed(tiers, sep,    n, part, i, out) {
    n = split(tiers, part, sep); out = ""
    for (i = n; i >= 1; i--) out = out part[i] (i > 1 ? sep : "")
    return out
}'
# Texts: "; Search: no placement found, <tier>: ...; <tier>: ...(; Node: ...| end)".
find "${results}" -type f \( -name '*.txt' -o -name '*.log' -o -name '*.json' \) | while read -r file; do
    awk "${reverse}"'
    {
        line = $0; out = ""
        while (match(line, /Search: no placement (found|exists), /)) {
            out = out substr(line, 1, RSTART + RLENGTH - 1); line = substr(line, RSTART + RLENGTH)
            # The tiers end before "; Node:", "; subJob", a quote, or the end of the line.
            end = length(line) + 1
            if (match(line, /; (Node|subJob)[^:]*: /) && RSTART < end) end = RSTART
            if (match(line, /["\\]/) && RSTART < end) end = RSTART
            tiers = substr(line, 1, end - 1); line = substr(line, end)
            if (tiers ~ /^[A-Za-z0-9.-]+: [0-9]+ /) tiers = reversed(tiers, "; ")
            out = out tiers
        }
        print out line
    }' "${file}" > "${file}.tmp" && mv "${file}.tmp" "${file}"
    # Records: "search=no_placement_found,_<tier>:_...;_<tier>:_..." and "<n>x<summary>|<n>x<summary>".
    awk "${reverse}"'
    function fix(summary,    head, tiers) {
        if (!match(summary, /^([0-9]+x)?no_placement_(found|exists),_/)) return summary
        head = substr(summary, 1, RLENGTH); tiers = substr(summary, RLENGTH + 1)
        if (tiers !~ /^[A-Za-z0-9.-]+:_[0-9]+_/) return summary
        return head reversed(tiers, ";_")
    }
    {
        line = $0; out = ""
        while (match(line, /(search|search-before|search-after|search-of-the-ready-job|search-without-pipelined|log-summaries)=[^ ]*/)) {
            # fix() calls match() as well, so the position is kept.
            start = RSTART; len = RLENGTH
            token = substr(line, start, len); eq = index(token, "=")
            m = split(substr(token, eq + 1), item, "|"); value = ""
            for (j = 1; j <= m; j++) value = value (j > 1 ? "|" : "") fix(item[j])
            out = out substr(line, 1, start - 1) substr(token, 1, eq) value
            line = substr(line, start + len)
        }
        print out line
    }' "${file}" > "${file}.tmp" && mv "${file}.tmp" "${file}"
done
# M1: no part "Search:" next to Pipelined tasks.
for file in "${results}"/preempt/preempt-*-messages.txt "${results}"/preempt/preempt-*-events.txt "${results}"/preempt/preempt-*-states.json; do
    [[ -e "${file}" ]] || continue
    sed -E -i "/[0-9]+ Pipelined/s/; Search: no placement (found|exists), (no hyperNode is available|[A-Za-z0-9.-]+: [0-9]+ ${verdict}(, [0-9]+ ${verdict})*(; [A-Za-z0-9.-]+: [0-9]+ ${verdict}(, [0-9]+ ${verdict})*)*)//g" "${file}"
done
if [[ -e "${results}/preempt/preempt.txt" ]]; then
    awk '{
        for (i = 1; i <= NF; i++) {
            if ($i ~ /^messages-with-pipelined-and-search=/) { split($i, f, "="); removed = f[2]; $i = "messages-with-pipelined-and-search=0" }
            if ($i ~ /^messages-with-pipelined-and-exists=/) $i = "messages-with-pipelined-and-exists=0"
        }
        for (i = 1; i <= NF; i++) if ($i ~ /^messages-with-search=/) { split($i, f, "="); $i = "messages-with-search=" (f[2] - removed) }
        print
    }' "${results}/preempt/preempt.txt" > "${results}/preempt/preempt.txt.tmp" && mv "${results}/preempt/preempt.txt.tmp" "${results}/preempt/preempt.txt"
fi
sed -i 's/^expectations (expect.env): .*/expectations (expect.env): SEARCH_TIER_ORDER=widest-first SEARCH_WITH_PIPELINED=no SEARCH_OF_READY_JOB=yes (fabricated by selftest\/final-tip.sh)/' "${results}/commits.txt" 2>/dev/null || true
