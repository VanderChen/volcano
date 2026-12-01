#!/usr/bin/env bash
# Usage: against.sh <results of another run> [<results of this run>]
#
# Compares what two runs of verify.sh recorded, configuration by configuration
# and scenario by scenario: where the jobs ran, the candidates that were tried
# and the one that was chosen, what the PodGroup and the pods of "nofit"
# report, whether the claim of "pvc" bound, where the job of "waits-all"
# waited and ran, the warnings, and the toggle. Run numbers, seconds, node
# names within a rack and the order of equally ranked candidates are left out.
# The second directory defaults to results-p6 next to this script.
#
# Prints one line per comparison: "same:", "DIFFERENT:" (followed by the
# difference) or "only in ...:". It always exits with 0: which differences are
# expected depends on what changed between the two commits.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
if [[ $# -lt 1 ]]; then echo "usage: $0 <results of another run> [<results of this run>]" >&2; exit 2; fi
other="$(cd "$1" && pwd)"
this="$(cd "${2:-${here}/results-p6}" && pwd)"
labels=(base base-key off alone rank on on-all)

commit() { sed -n 's/^p6: \([0-9a-f]\{9\}\).*/\1/p' "$1/commits.txt" 2>/dev/null || true; }
echo "# $(basename "${other}") ($(commit "${other}")) against $(basename "${this}") ($(commit "${this}"))"

# jobs <file>: one line per job and distinct result.
jobs_view() {
    { grep -E '^[a-z]+ run=' "$1" || true; } |
        sed -E 's/ run=[0-9]+ seconds=[0-9a-z]+//; s/ nodes: .*//; s/ ranked=[^ ]*//; s/ pod-with-the-claim:.*//; s/ racks=[^ ]*//' | sort -u
}
released_view() { sed -E 's/ run=[0-9]+//; s/ all running after [0-9a-z]+ s;//; s/ nodes: .*//' "$1" | sort -u; }
sessions_view() { sed -E 's/ run=[0-9]+ sessions-that-searched=[0-9]+//; s/x[0-9]+//g' "$1" | sort -u; }
nofit_view() { sed -n '1,3p' "$1" | sed -E 's/  +/ /g'; tail -1 "$1" | sed -E 's/sessions that searched for the job: [0-9]+; //'; }
ghost_view() { sed -n '1s/ seconds=[0-9a-z]*//p' "$1"; }
options_view() { grep -E "^log lines 'Argument" "$1" || true; }
toggle_view() {
    sed -n -E 's/.*(candidates of the job tried: [0-9]+ \([^)]*\)).*/\1/p; s/^ *(warnings since this change: [0-9]+) .*/\1/p; s/.*(warnings since it started: [0-9]+).*/\1/p; s/^(distinct reports of trun and tpend over the states: .*)/\1/p; s/.*(restarts=[0-9]+).*/\1/p' "$1"
}
check() {
    # check <description> <view function> <file relative to the results>
    local description="$1" view="$2" file="$3"
    if [[ -f "${other}/${file}" && -f "${this}/${file}" ]]; then
        if diff <("${view}" "${other}/${file}") <("${view}" "${this}/${file}") >/dev/null; then
            echo "same: ${description}"
        else
            echo "DIFFERENT: ${description}"
            diff <("${view}" "${other}/${file}") <("${view}" "${this}/${file}") | grep -E '^[<>]' | cut -c1-300 | sed 's/^/    /' || true
        fi
    elif [[ -f "${other}/${file}" ]]; then
        echo "only in $(basename "${other}"): ${description}"
    elif [[ -f "${this}/${file}" ]]; then
        echo "only in $(basename "${this}"): ${description}"
    fi
}

for label in "${labels[@]}"; do
    for scenario in zones bestfails plain waits waits-all differs elastic pvc; do
        check "${label}, ${scenario}: where the jobs ran, candidates tried and chosen" jobs_view "${label}/${scenario}.txt"
    done
    check "${label}, waits: once the terminating pod is removed" released_view "${label}/waits-released.txt"
    check "${label}, waits-all: once the terminating pods are removed" released_view "${label}/waits-all-released.txt"
    check "${label}, waits-all: the zone the job was left in while it waited" sessions_view "${label}/waits-all-sessions.txt"
    check "${label}, nofit: what the PodGroup and the pods report (byte for byte, node names as racks)" cat "${label}/nofit-reported.txt"
    check "${label}, nofit: pods, phase, writes of the PodGroup, trials per session" nofit_view "${label}/nofit.txt"
    check "${label}, ghost: where the job ran and which candidates were tried" ghost_view "${label}/ghost.txt"
    check "${label}: warnings logged" options_view "${label}/options.txt"
done
check "toggle: candidates of the probe job tried, warnings, restarts, distinct reports" toggle_view toggle/toggle.txt
