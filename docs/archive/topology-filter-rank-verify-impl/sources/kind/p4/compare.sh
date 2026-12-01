#!/usr/bin/env bash
# Usage: PHASE=<phase> compare.sh <label>...
#
# Prints what run.sh recorded for the given configurations side by side, and
# checks that the first two (the unmodified scheduler and the changed one with
# the argument off) recorded the same.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p4}"
results="${here}/results-${PHASE}"
status=0

# reported <file>: the condition of the PodGroup and the reasons of the pods,
# without the number of samples and with the rack in place of a node name
# (which node a discarded trial used is random among the nodes of a rack).
reported() {
    local nodes_to_racks
    nodes_to_racks="$(awk '$1 ~ /^rack-/ && $3 ~ /^slots=/ { printf "s/\\b%s\\b/a node of %s/g;", $2, $1 }' "$(dirname "$1")/environment.txt")"
    grep -E '^[0-9]+ \{' "$1" | sed -E 's/^[0-9]+ //' | sed -E "${nodes_to_racks}" | sort -u
}
first_events() { grep '^event ' "$1" | grep -v 'pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable$' || true; }
seconds() { sed -n 's/^seconds from the deletion until both pods run: \([0-9a-z]*\) .*; \(.*\)$/\1s, \2/p' "$1"; }

for scenario in fits short short-mixed no-gang cache-short cache-total; do
    echo "## ${scenario}"
    for label in "$@"; do
        dir="${results}/${label}"
        case "${scenario}" in
        fits)
            echo "${label}: $(awk 'NR > 1 { printf "run %s: %s pods in %s; ", $1, $3, $4 }' "${dir}/fits.txt")" ;;
        short|short-mixed)
            echo "${label}:"
            reported "${dir}/${scenario}.txt" | sed 's/^/    /'
            echo "    $(sed -n 1p "${dir}/${scenario}-scheduler.log")" ;;
        no-gang)
            echo "${label}: $(sed -n 's/^running-pods racks-used: \([0-9]*\) .*/\1 pod runs/p' "${dir}/no-gang.txt"); pending pod: $(grep '^{' "${dir}/no-gang.txt" | jq -r '.reason + ": " + (.message | sub(".*Node: "; ""))' | sed -E 's/rack-[abc]/rack-<x>/')" ;;
        cache-short|cache-total)
            echo "${label}: $(seconds "${dir}/${scenario}.txt")"
            first_events "${dir}/${scenario}.txt" | sed -E 's/vc-015-[a-z0-9]+-worker[0-9]*/<node>/; s/^/    /' | cut -c1-330 ;;
        esac
    done
done

a="${results}/$1"; b="${results}/$2"
echo "## $1 against $2"
check() {
    if diff "$2" "$3" >/dev/null; then echo "same: $1"; else echo "DIFFERENT: $1"; diff "$2" "$3" | head -8 || true; status=1; fi
}
check "fits: pods and racks per run" <(awk '{print $1, $3, $4}' "${a}/fits.txt") <(awk '{print $1, $3, $4}' "${b}/fits.txt")
for scenario in short short-mixed; do
    check "${scenario}: what the PodGroup and the pods report" <(reported "${a}/${scenario}.txt") <(reported "${b}/${scenario}.txt")
done
check "no-gang: number of pods that run" <(sed -n 's/^running-pods racks-used: \([0-9]*\) .*/\1/p' "${a}/no-gang.txt") <(sed -n 's/^running-pods racks-used: \([0-9]*\) .*/\1/p' "${b}/no-gang.txt")
exit "${status}"
