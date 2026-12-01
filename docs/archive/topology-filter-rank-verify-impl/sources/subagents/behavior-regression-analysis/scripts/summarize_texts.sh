#!/usr/bin/env bash
# Condenses logs/texts-*.log into logs/texts-summary.txt: one block per (log, scenario) with the
# written PodScheduled conditions, the PodGroup condition, the PodGroup event and the counters.
# "<HN>" abbreviates the HyperNode summary, which is the same string in every run of these scenarios:
#   HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
out="$here/../logs/texts-summary.txt"
: > "$out"
for f in texts-base-unmodified texts-proto-off texts-proto-p2-ties texts-proto-p3-rank texts-proto-p3p4-rank-fit texts-proto-c-rank-fit-retry texts-proto-d-rank-fit-retry-scope; do
  [ -e "$here/../logs/$f.log" ] || continue
  echo "################ $f" >> "$out"
  grep -E 'switches:|=== RUN   TestBeh015UserVisibleTexts/|after allocate: task|decision record|plugin callbacks|metric changed|nodes that preempt|POD |PODGROUP|EVENT: Warning Unsched|binds' "$here/../logs/$f.log" \
    | sed -e 's/^ *zz_beh015_texts_test.go:[0-9]*: //' \
          -e 's/HyperNode: 4\/6 hyperNodes available: tier-3 0\/1 (1 networkTopology); tier-2 0\/1 (1 networkTopology); tier-1 4\/4/<HN>/g' >> "$out"
done
wc -l "$out"
