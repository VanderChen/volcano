#!/usr/bin/env bash
# Usage: PHASE=<phase> compare.sh <label-a> <label-b>
#
# Compares what run.sh recorded for two configurations: the racks each scenario
# used, the PodGroup annotations, the messages of the job that fits nowhere, and
# the HyperNodes the scheduler tried and chose (without times and UIDs).
#
# The last comparison is expected to differ between a configuration that tries
# every HyperNode and one that ranks them and stops at the first that works:
# set EXPECT_FEWER_TRIALS=1 to compare only the HyperNode that was chosen.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
: "${PHASE:?set PHASE, for example PHASE=p3a}"
a="${here}/results-${PHASE}/$1"; b="${here}/results-${PHASE}/$2"
status=0
check() {
    # check <description> <file a> <file b>
    if diff "$2" "$3" >/dev/null; then echo "same: $1"; else echo "DIFFERENT: $1"; diff "$2" "$3" | head -12 || true; status=1; fi
}
without_seconds() { awk '{ $2 = ""; print }' "$1"; }
# releasing_view <results dir>: what the releasing scenario recorded, with the
# rack in place of a node name (which node of a rack a discarded trial used is
# random), without the number of samples that showed a line and without the
# seconds until the job ran.
releasing_view() {
    local nodes_to_racks
    nodes_to_racks="$(awk '$1 ~ /^rack-/ && $3 ~ /^slots=/ { printf "s/\\b%s\\b/%s/g;", $2, $1 }' "$1/environment.txt")"
    sed -E "${nodes_to_racks}" "$1/releasing.txt" | sed -E 's/^[0-9]+ //; s/running after [0-9a-z]+s in/running in/' | sort -u
}
without_time_and_uid() { sed -E 's/^[0-9:.]+ //; s/[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}/<uid>/g' "$1"; }
for scenario in fits-best best-fails subgroups; do
    check "${scenario}: racks used per run" <(without_seconds "${a}/${scenario}.txt") <(without_seconds "${b}/${scenario}.txt")
    check "${scenario}: racks per pod" <(awk '{print $1, $2, $4}' "${a}/${scenario}-placement.txt") <(awk '{print $1, $2, $4}' "${b}/${scenario}-placement.txt")
    check "${scenario}: PodGroup annotations and phase" "${a}/${scenario}-podgroup.json" "${b}/${scenario}-podgroup.json"
done
check "no-fit: messages on the PodGroup and the pods, pod phases, PodGroup updates" "${a}/no-fit.txt" "${b}/no-fit.txt"
if [[ -f "${a}/pvc.txt" && -f "${b}/pvc.txt" ]]; then
    check "pvc: rack, claim phase, volume on the node of the pod" <(without_seconds "${a}/pvc.txt") <(without_seconds "${b}/pvc.txt")
    check "releasing: what is reported while waiting, and the rack the job runs in afterwards" \
        <(releasing_view "${a}") <(releasing_view "${b}")
fi
if [[ -f "${a}/leftover.txt" && -f "${b}/leftover.txt" ]]; then
    check "leftover: rack of the small pod, and what the large pod reports" "${a}/leftover.txt" "${b}/leftover.txt"
fi
# chosen <log>: the HyperNode chosen for the job in each run.
chosen() { without_time_and_uid "$1" | grep -e '^#' -e 'Allocate job to hyperNode success' || true; }
for scenario in fits-best best-fails subgroups no-fit; do
    if [[ -n "${EXPECT_FEWER_TRIALS:-}" ]]; then
        check "${scenario}: HyperNodes chosen ($(grep -vc '^#' "${a}/${scenario}-scheduler.log") log lines of trials in $1, $(grep -vc '^#' "${b}/${scenario}-scheduler.log") in $2)" \
            <(chosen "${a}/${scenario}-scheduler.log") <(chosen "${b}/${scenario}-scheduler.log")
    else
        check "${scenario}: HyperNodes tried and chosen ($(grep -vc '^#' "${b}/${scenario}-scheduler.log") log lines)" \
            <(without_time_and_uid "${a}/${scenario}-scheduler.log") <(without_time_and_uid "${b}/${scenario}-scheduler.log")
    fi
done
exit "${status}"
