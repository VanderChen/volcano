#!/usr/bin/env bash
# off-dump.sh <label> <treeA> <treeB>: dumps what every scenario leaves without the argument of the retry
# on two trees (bin/allocate-<tree>.test) and compares the dumps chunk by chunk. The dumps are not kept.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
label=$1 a=$2 b=$3
out=$root/out/$label
mkdir -p "$out"
summary=$out/off-dump-summary.txt
: > "$summary"
run() { # name seed total env...
    local name=$1 seed=$2 total=$3; shift 3
    for tree in "$a" "$b"; do
        "$root/scripts/run-chunks.sh" "$root/bin/allocate-$tree.test" TestP9Dump "$out/off-$tree-$name-seed$seed.log" "$seed" "$total" 160 "$@"
        echo "off-$tree-$name-seed$seed: exit $? $(grep -c '^ok\|^PASS' "$out/off-$tree-$name-seed$seed.log") chunks passed" >> "$summary"
    done
    for (( skip = 0; skip < total; skip += 160 )); do
        fa="$out/off-$a-$name-seed$seed.log.dump.$skip" fb="$out/off-$b-$name-seed$seed.log.dump.$skip"
        if cmp -s "$fa" "$fb"; then verdict=identical; else verdict=DIFFERENT; fi
        echo "$name seed $seed scenarios $skip..$(( skip + 159 < total ? skip + 159 : total - 1 )): $verdict, $(stat -c %s "$fa") bytes, sha256 $(sha256sum "$fa" | cut -c1-16) / $(sha256sum "$fb" | cut -c1-16), $(grep -c '^## ' "$fa") sessions" >> "$summary"
        if [[ $verdict == identical ]]; then rm -f "$fa" "$fb"; fi
    done
}
run single 101 480 P9_JOBS=1 P9_TERMINATING=1
run multi 102 480 P9_JOBS=3 P9_TERMINATING=1
run noterminating 103 320 P9_JOBS=2 P9_TERMINATING=0
run priority 104 320 P9_JOBS=2 P9_TERMINATING=1 P9_PRIORITY=1
# Scenarios in which SubGroups of one kind and ties among the nodes are common (for the kinds of P9b).
if [[ -n "${P9_WITH_KINDS:-}" ]]; then
    run kinds 105 320 P9_JOBS=2 P9_TERMINATING=1 P9_KINDS_FAMILY=1
    run mixed 106 320 P9_JOBS=2 P9_TERMINATING=1 P9_KINDS_FAMILY=2
fi
cat "$summary"
