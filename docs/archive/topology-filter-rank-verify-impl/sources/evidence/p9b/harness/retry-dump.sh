#!/usr/bin/env bash
# retry-dump.sh <label> <treeA> <treeB>: dumps what every scenario leaves WITH the argument of the retry on two
# trees (bin/allocate-<tree>.test) and compares the dumps chunk by chunk, leaving out the lines of the cache
# record and of the callback counts, which the prechecks are meant to change. The dumps are not kept.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
label=$1 a=$2 b=$3
out=$root/out/$label
mkdir -p "$out"
# P9_ONLY=<prefix> runs only the families whose name starts with it and writes a summary of its own.
summary=$out/retry-dump-summary${P9_ONLY:+-$P9_ONLY}.txt
: > "$summary"
# Left out as well: the node in the pod object (Pod.Spec.NodeName) of a task that is Pipelined or Pending. A trial
# writes it and a discard does not clear it (as before this task), so for a task that is not allocated it tells
# which trials were given up, not where the task is.
strip() { grep -v '^  record: \|^  counts ' "$1" | sed -E '/: (Pipelined|Pending) on /s/ pod "[^"]*"/ pod "?"/'; }
raw() { grep -v '^  record: \|^  counts ' "$1"; }
run() { # name seed total env...
    local name=$1 seed=$2 total=$3; shift 3
    if [[ -n "${P9_ONLY:-}" && $name != "$P9_ONLY"* ]]; then return; fi
    for tree in "$a" "$b"; do
        "$root/scripts/run-chunks.sh" "$root/bin/allocate-$tree.test" TestP9Dump "$out/retry-$tree-$name-seed$seed.log" "$seed" "$total" 160 P9_EXTRA_KEYS=subJobOrderRetryEnable "$@"
        echo "retry-$tree-$name-seed$seed: exit $? $(grep -c '^ok\|^PASS' "$out/retry-$tree-$name-seed$seed.log") chunks passed" >> "$summary"
    done
    for (( skip = 0; skip < total; skip += 160 )); do
        fa="$out/retry-$a-$name-seed$seed.log.dump.$skip" fb="$out/retry-$b-$name-seed$seed.log.dump.$skip"
        if cmp -s <(strip "$fa") <(strip "$fb"); then verdict=identical; else verdict=DIFFERENT; fi
        stale=$(diff <(raw "$fa") <(raw "$fb") | grep -c '^>')
        records=$(diff <(grep '^  record: ' "$fa") <(grep '^  record: ' "$fb") | grep -c '^>')
        counts=$(diff <(grep '^  counts ' "$fa") <(grep '^  counts ' "$fb") | grep -c '^>')
        attempts() { grep '^  counts ' "$1" | sed -E 's/.*taskAttempts:([0-9]+).*/\1/' | awk '{s+=$1} END {print s}'; }
        echo "$name seed $seed scenarios $skip..$(( skip + 159 < total ? skip + 159 : total - 1 )): placements, states, messages, nodes $verdict ($(grep -c '^## ' "$fa") sessions); tasks that wait with another stale node in their pod object $stale; sessions with another cache record $records, with other callback counts $counts; task attempts $(attempts "$fa") -> $(attempts "$fb")" >> "$summary"
        if [[ $verdict == identical ]]; then rm -f "$fa" "$fb"; fi
    done
}
run single 201 480 P9_JOBS=1 P9_TERMINATING=1
run multi 202 480 P9_JOBS=3 P9_TERMINATING=1
run strict 203 480 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1
run priority 204 320 P9_JOBS=2 P9_TERMINATING=1 P9_PRIORITY=1
# Jobs of which the first SubGroup is nominated to a node (finding S2-2 of the second pass of the code review).
if [[ -n "${P9_WITH_NOMINATED:-}" ]]; then
    run nominated 211 480 P9_JOBS=1 P9_TERMINATING=1 P9_NOMINATED=1
    run nominatedstrict 212 480 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1 P9_NOMINATED=1
    run nominatedmulti 213 480 P9_JOBS=3 P9_TERMINATING=1 P9_NOMINATED=1
fi
# Scenarios in which SubGroups of one kind and ties among the nodes are common (for the kinds of P9b).
if [[ -n "${P9_WITH_KINDS:-}" ]]; then
    run kinds 205 480 P9_JOBS=1 P9_TERMINATING=1 P9_KINDS_FAMILY=1
    run kindsstrict 206 480 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1 P9_KINDS_FAMILY=1
    run kindsmulti 207 480 P9_JOBS=3 P9_TERMINATING=1 P9_KINDS_FAMILY=1
    run mixed 208 480 P9_JOBS=1 P9_TERMINATING=1 P9_KINDS_FAMILY=2
    run mixedstrict 209 480 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1 P9_KINDS_FAMILY=2
    run mixedmulti 210 480 P9_JOBS=3 P9_TERMINATING=1 P9_KINDS_FAMILY=2
    # As mixed, with the pods of a SubGroup handled in an order that is not the order of their names (E8).
    run shuffled 208 480 P9_JOBS=1 P9_TERMINATING=1 P9_KINDS_FAMILY=3
    run shuffledstrict 209 480 P9_JOBS=1 P9_TERMINATING=1 P9_STRICT=1 P9_KINDS_FAMILY=3
    run shuffledmulti 210 480 P9_JOBS=3 P9_TERMINATING=1 P9_KINDS_FAMILY=3
fi
cat "$summary"
