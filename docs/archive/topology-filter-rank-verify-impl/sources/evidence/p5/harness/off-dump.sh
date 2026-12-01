#!/usr/bin/env bash
# off-dump.sh <label>: dumps what every scenario leaves and writes without the argument of the decision record on the
# starting commit (tree base) and on the tip (tree tip), and with the argument and without hyperNodeRankVerifyEnable on
# the tip, and compares the dumps chunk by chunk. Identical dumps are not kept.
# Adapted from evidence/p9/harness/off-dump.sh.
set -uo pipefail
root=${WORKSPACE}/.015-p5-scratch
label=$1
out=$root/out/$label
mkdir -p "$out"
summary=$out/off-dump-summary.txt
: > "$summary"
run() { # name seed total chunk "<env of base>" "<env of tip>" env...
    local name=$1 seed=$2 total=$3 chunk=$4 envbase=$5 envtip=$6; shift 6
    $root/scripts/run-chunks.sh base TestP5Dump "$out/off-base-$name-seed$seed.log" "$seed" "$total" "$chunk" "$@" $envbase
    echo "off-base-$name-seed$seed: exit $? $(grep -c '^ok\|^PASS' "$out/off-base-$name-seed$seed.log") chunks passed, $(grep -h '^sessions' "$out/off-base-$name-seed$seed.log" | awk '{s+=$2} END {print s}') sessions" >> "$summary"
    $root/scripts/run-chunks.sh tip TestP5Dump "$out/off-tip-$name-seed$seed.log" "$seed" "$total" "$chunk" "$@" $envtip
    echo "off-tip-$name-seed$seed: exit $? $(grep -c '^ok\|^PASS' "$out/off-tip-$name-seed$seed.log") chunks passed, $(grep -h '^sessions' "$out/off-tip-$name-seed$seed.log" | awk '{s+=$2} END {print s}') sessions" >> "$summary"
    for (( skip = 0; skip < total; skip += chunk )); do
        fa="$out/off-base-$name-seed$seed.log.dump.$skip" fb="$out/off-tip-$name-seed$seed.log.dump.$skip"
        if cmp -s "$fa" "$fb"; then verdict=identical; else verdict=DIFFERENT; fi
        echo "$name seed $seed scenarios $skip..$(( skip + chunk - 1 < total ? skip + chunk - 1 : total - 1 )): $verdict, $(stat -c %s "$fa") bytes, sha256 $(sha256sum "$fa" | cut -c1-16) / $(sha256sum "$fb" | cut -c1-16), $(grep -c '^## ' "$fa") sessions" >> "$summary"
        if [[ $verdict == identical ]]; then rm -f "$fa" "$fb"; fi
    done
}
retry=subJobOrderRetryEnable
record=hyperNodeDecisionRecordEnable
ignored='P5_DROP_LINE=hyperNodeDecisionRecordEnable of action allocate is ignored'
echo "# the argument off: the six argument sets of the P9 harness (tie, tie+rank, tie+fit, tie+rank+fit, tie+rank+fit+sg, all)" >> "$summary"
run single 101 480 160 "" "" P5_JOBS=1 P5_TERMINATING=1
run multi 102 480 160 "" "" P5_JOBS=3 P5_TERMINATING=1
run noterminating 103 320 160 "" "" P5_JOBS=2 P5_TERMINATING=0
run priority 104 320 160 "" "" P5_JOBS=2 P5_TERMINATING=1 P5_PRIORITY=1
echo "# the argument off, with the retry (subJobOrderRetryEnable) in every set" >> "$summary"
run retry-single 105 480 160 "" "" P5_JOBS=1 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry
run retry-multi 106 320 160 "" "" P5_JOBS=3 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry
run retry-priority 107 320 160 "" "" P5_JOBS=2 P5_TERMINATING=1 P5_PRIORITY=1 P5_EXTRA_KEYS=$retry
echo "# the argument on the tip without hyperNodeRankVerifyEnable (sets tie and tie+fit), against the starting commit without it;" >> "$summary"
echo "# the warning that the argument is ignored is left out of the logs that are compared" >> "$summary"
run ignored-single 111 480 480 "P5_KEYSETS=0,2" "P5_KEYSETS=0,2 P5_EXTRA_KEYS=$record" P5_JOBS=1 P5_TERMINATING=1 "$ignored"
run ignored-multi 112 480 480 "P5_KEYSETS=0,2" "P5_KEYSETS=0,2 P5_EXTRA_KEYS=$record" P5_JOBS=3 P5_TERMINATING=1 "$ignored"
run ignored-retry 113 480 480 "P5_KEYSETS=0,2 P5_EXTRA_KEYS=$retry" "P5_KEYSETS=0,2 P5_EXTRA_KEYS=$retry,$record" P5_JOBS=2 P5_TERMINATING=1 "$ignored"
cat "$summary"
