#!/usr/bin/env bash
# table.sh <results directory>: the scenario x configuration table of the report, in Markdown, from the records.
set -uo pipefail
results="$1"
labels=(base base-key off on on-all p9c-off p9c-on p9c-on-all p9b-off p9b-on p9b-on-all)
field() { sed -n "s/.* $1=\([^ ]*\).*/\1/p" <<<" $2" | sed -n 1p; }
rows() { grep -E "^($3) " "${results}/$1/$2" 2>/dev/null || true; }
winner() { local w; w="$(field winner "$1")"; if [[ -n "${w}" && "${w}" != - ]]; then echo " by ${w} after $(sed -n "s/.*[=,]${w}:\([0-9]*\):succeeded.*/\1/p" <<<",$(field ends "$1")")"; fi; }
cell_job() {   # <label> <file> <id>
    local lines line out=""
    lines="$(rows "$1" "$2" "$3")"; [[ -n "${lines}" ]] || { echo "—"; return; }
    while IFS= read -r line; do out+="${out:+; }$(field running "${line}")$(winner "${line}")"; done <<<"${lines}"
    awk -v RS='; ' '!seen[$0]++ { printf "%s%s", sep, $0; sep = "; " } END { print "" }' <<<"${out}" | tr -d '\n'; echo
}
row() { local name="$1"; shift; printf '| %s |' "${name}"; local label; for label in "${labels[@]}"; do printf ' %s |' "$("$@" "${label}")"; done; echo; }
printf '| Scenario |'; for label in "${labels[@]}"; do printf ' %s |' "${label}"; done; echo
printf '| --- |'; for label in "${labels[@]}"; do printf ' --- |'; done; echo
for s in k4 k34 k37 k38 k36 k35 k23; do
    one() { cell_job "$1" "${s}.txt" "${s}"; }; row "${s}" one
done
k5() { local l; l="$(rows "$1" k5.txt k5 | sed -n 1p)"; [[ -n "${l}" ]] && echo "$(field running "${l}"), most retries $(field max-retries "${l}"), kinds $(field kinds "${l}")" || echo "—"; }; row "k5" k5
k24() { local a b; a="$(field running "$(rows "$1" k24.txt k24a)")"; b="$(field running "$(rows "$1" k24.txt k24b)")"; [[ -n "${a}" ]] && echo "${a}, ${b}" || echo "—"; }; row "k24a, k24b" k24
reg() { local l; l="$(rows "$1" regress.txt 'rhard|rsoft|rnone|rplain|rgang' | while IFS= read -r x; do field running "${x}"; done | paste -sd' ' -)"; echo "${l:-—}"; }; row "rhard rsoft rnone rplain rgang" reg
pvc() { local l c; l="$(rows "$1" pvc.txt pvc | while IFS= read -r x; do field running "${x}"; done | sort -u | paste -sd'/' -)"; c="$(rows "$1" pvc-claim.txt pvc | while IFS= read -r x; do echo "$(field claim "${x}")$( [[ "$(field volume-on "${x}")" != - ]] && echo " on $(field volume-on "${x}")")"; done | sort -u | paste -sd'/' -)"; [[ -n "${l}" ]] && echo "${l}, claim ${c}" || echo "—"; }; row "pvc" pvc
redo() { local l; l="$(rows "$1" redo.txt 'placed|x-deleted|y-deleted|both-deleted' | while IFS= read -r x; do field running "${x}"; done | paste -sd' ' -)"; echo "${l:-—}"; }; row "redo (placed, x, y, both)" redo
skip() { cell_job "$1" skip.txt skip; }; row "skip" skip
pend() { local l; l="$(rows "$1" "$2" "$3")"; [[ -n "${l}" ]] && echo "$(field running "${l}"), retries ≤ $(field max-retries "${l}"), kinds $(field kinds "${l}" | sed 's/^$/–/')" || echo "—"; }
k1() { pend "$1" kind1.txt 'kind1 alone:'; }; row "kind1" k1
rd() { local a b; a="$(rows "$1" reader.txt 'kind1 with-the-reader:')"; b="$(rows "$1" reader.txt 'kind1 after-the-reader:')"; [[ -n "${a}" ]] && echo "kinds $(field kinds "${a}") → $(field kinds "${b}")" || echo "—"; }; row "reader (with → after)" rd
k1x() { pend "$1" kind1x.txt 'kind1 without-the-retry:'; }; row "kind1x" k1x
k32() { local l; l="$(rows "$1" k32.txt k32)"; [[ -n "${l}" ]] && echo "$(field running "${l}"), retries ≤ $(field max-retries "${l}"), kinds $(field kinds "${l}" | sed 's/^$/–/')" || echo "—"; }; row "k32" k32
fb() { local a b c; a="$(rows "$1" fallback.txt 'kind1f pending:')"; b="$(rows "$1" fallback.txt k36f)"; c="$(rows "$1" fallback.txt skipf)"; [[ -n "${a}" ]] && echo "kind1f $(field running "${a}") kinds $(field kinds "${a}"); k36f $(field running "${b}")$(winner "${b}"); skipf $(field running "${c}")$(winner "${c}")" || echo "—"; }; row "fallback" fb
cache() { local a b; a="$(rows "$1" "$2.txt" "$2 before:")"; b="$(rows "$1" "$2.txt" "$2 after-[a-z0-9-]*:")"; [[ -n "${a}" ]] || { echo "—"; return; }; echo "$(field running "${a}"), left out $(field skipped-sessions "${a}")/$(field sessions "${a}")$( [[ -n "${b}" ]] && echo " → $(field running "${b}") after $(field seconds "${b}") s")"; }
for s in k33 k33c kind1c k39; do one() { cache "$1" "${s}"; }; row "${s} (before → after)" one; done
lim() { local n; n="$(rows "$1" limit.txt lim | grep -c . || true)"; (( n > 0 )) || { echo "—"; return; }; echo "${n} jobs: $(rows "$1" limit.txt lim | grep -c ' placed-by=search ' || true) by the search, $(rows "$1" limit.txt lim | grep -c ' placed-by=retry ' || true) by another order, $(rows "$1" limit.txt lim | grep -c ' seconds=timeout ' || true) pending"; }; row "limit" lim
ur() { cell_job "$1" region.txt ur; }; row "ur" ur
urc() { cell_job "$1" region.txt ur-without-the-retry; }; row "ur without the retry" urc
