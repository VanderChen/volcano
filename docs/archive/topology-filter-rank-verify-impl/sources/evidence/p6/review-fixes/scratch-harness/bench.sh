#!/usr/bin/env bash
# bench.sh <before|after> '<searchOptions fields>' <count> <bench pattern>
# Runs BenchmarkAllocateWithHyperNodeSearch with the search options forced, like tools/go-test-with-options.sh.
# "before" replaces rank_verify.go and the benchmark file by those of 0edb15aad (the search before the review fixes).
set -euo pipefail
W=${WORKSPACE}/volcano-015
A=$W/pkg/scheduler/actions/allocate
which="$1"; fields="$2"; count="$3"; pattern="$4"
d=$W/.scratch/bench-overlay-$which
mkdir -p "$d"
sed "s|options := searchOptions{}|options := searchOptions{${fields}}|" "$A/allocate.go" > "$d/allocate.go"
if [ "$which" = before ]; then
  printf '{"Replace": {"%s": "%s", "%s": "%s", "%s": "%s"}}\n' "$A/allocate.go" "$d/allocate.go" "$A/rank_verify.go" "$W/.scratch/before/rank_verify.go" "$A/hypernode_search_benchmark_test.go" "$W/.scratch/before/hypernode_search_benchmark_test.go" > "$d/overlay.json"
else
  printf '{"Replace": {"%s": "%s"}}\n' "$A/allocate.go" "$d/allocate.go" > "$d/overlay.json"
fi
cd "$W"
go test -overlay "$d/overlay.json" -run '^$' -bench "$pattern" -benchtime=3x -count="$count" ./pkg/scheduler/actions/allocate/ 2>&1 | grep -E '^Benchmark|^FAIL|^ok|panic|Error' || true
