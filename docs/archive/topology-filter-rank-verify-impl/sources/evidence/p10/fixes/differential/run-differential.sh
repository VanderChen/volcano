#!/usr/bin/env bash
# run-differential.sh <base worktree> <tip worktree> <out directory>
#
# The differential of the P10 fix round: the base a3f12ac8e against the tip of
# the fixes, session by session, with the deterministic tie-break in every set
# of arguments (without it two runs of one tree differ).
#
# 1. The benchmark workloads of the package (zz_p10_bench_dump_test.go, one
#    process of 108 sessions), and the same on the base a second time: two
#    runs of one binary must agree, or the workload is not comparable.
# 2. Random scenarios of the generator of the P5 harness
#    (evidence/p5/harness/zz_p5_gen_test.go, TestP5Dump): what every session
#    leaves and writes, the callback counts and the hash of the V(5) log, in
#    chunks of 160 scenarios, in two passes:
#    - "off": the four argument sets without subGroupJobRankVerifyEnable
#      (tie, tie+rank, tie+fit, tie+rank+fit), 640 sessions per process;
#    - "on": the two sets with it (tie+rank+fit+sg, and those with the queue
#      node filter), 320 sessions per process. The line "Save operations:"
#      of statement.go is left out of the logs that are hashed: the tip
#      logs it, at verbosity 4, when it remembers the first trial in which a
#      job waits (framework.SaveOperations logs it).
#
# Both files are copied into pkg/scheduler/actions/allocate of the two scratch
# worktrees, one test binary is built per tree, and every process runs under
# MemoryMax=16G. Identical dumps are deleted; only the summary is kept.
set -uo pipefail
base=$1 tip=$2 out=$3
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
scratch="$(cd "$(dirname "$out")" && pwd)"
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR="${scratch}/tmp"
mkdir -p "$out" "$TMPDIR" "${scratch}/bin"
summary=$out/summary.txt
: > "$summary"
wait_for_quiet_host() {
    local load mem_ok disk_total disk_avail
    while :; do
        load="$(cut -d' ' -f1 /proc/loadavg)"
        mem_ok="$(awk '/MemAvailable/ {a=$2} /MemTotal/ {t=$2} END {print (100*a >= 15*t)}' /proc/meminfo)"
        read -r disk_total disk_avail < <(df -k --output=size,avail / | tail -1)
        if (( ${load%.*} < 27 )) && (( mem_ok )) && (( 100 * disk_avail >= 15 * disk_total )); then
            return 0
        fi
        echo "load ${load}, memory ok ${mem_ok}: waiting" >&2
        sleep 60
    done
}
capped() { systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 1800 "$@"; }
dir_of() { if [[ $1 == base ]]; then echo "$base"; else echo "$tip"; fi; }
for tree in base tip; do
    dir="$(dir_of "$tree")"
    cp "$here/zz_p10_bench_dump_test.go" "$here/../../../p5/harness/zz_p5_gen_test.go" "$dir/pkg/scheduler/actions/allocate/"
    wait_for_quiet_host
    (cd "$dir" && capped go test -c -o "${scratch}/bin/allocate-$tree.test" ./pkg/scheduler/actions/allocate/) || exit 2
    rm -f "$dir/pkg/scheduler/actions/allocate/zz_p10_bench_dump_test.go" "$dir/pkg/scheduler/actions/allocate/zz_p5_gen_test.go"
    echo "built $tree at $(git -C "$dir" rev-parse --short HEAD)" >> "$summary"
done
compare() { # label file-base file-tip
    if cmp -s "$2" "$3"; then verdict=identical; else verdict=DIFFERENT; fi
    echo "$1: $verdict, $(stat -c %s "$2") bytes, sha256 $(sha256sum "$2" | cut -c1-16) / $(sha256sum "$3" | cut -c1-16), $(grep -cE "^(## |### (bench|test)/)" "$2") sessions" >> "$summary"
    if [[ $verdict == identical ]]; then rm -f "$2" "$3"; fi
}
echo "# benchmark workloads, six argument sets" >> "$summary"
for run in base base-again tip; do
    tree=${run%-again}
    wait_for_quiet_host
    dir="$(dir_of "$tree")"
    (cd "$dir/pkg/scheduler/actions/allocate" && P10_OUT="$out/bench-$run.dump" capped "${scratch}/bin/allocate-$tree.test" -test.run '^TestP10BenchDump$' -test.count=1 2>&1 | grep -E '^(sessions|ok|PASS|FAIL|---|panic)' | sed "s/^/bench $run: /" >> "$summary")
done
cp "$out/bench-base.dump" "$out/bench-base.copy"
cp "$out/bench-base.dump.sampled" "$out/bench-base.copy.sampled"
compare "benchmark workloads, the base twice" "$out/bench-base.copy" "$out/bench-base-again.dump"
compare "benchmark workloads, the base against the tip" "$out/bench-base.dump" "$out/bench-tip.dump"
echo "# the workload whose racks have 128 nodes, of which a pod evaluates a sample: two runs of one binary differ" >> "$summary"
compare "sampled workload, the base twice" "$out/bench-base.copy.sampled" "$out/bench-base-again.dump.sampled"
compare "sampled workload, the base against the tip" "$out/bench-base.dump.sampled" "$out/bench-tip.dump.sampled"
rm -f "$out"/bench-*.sampled
run() { # name seed scenarios chunk env...
    local name=$1 seed=$2 scenarios=$3 chunk=$4 skip n pass tree dir; shift 4
    local sets=()
    echo "# $name: seed $seed, $scenarios scenarios, $*" >> "$summary"
    for pass in off on; do
        if [[ $pass == off ]]; then sets=(P5_KEYSETS=0,1,2,3); else sets=(P5_KEYSETS=4,5 "P5_DROP_LINE=statement.go] Save operations: "); fi
        for (( skip = 0; skip < scenarios; skip += chunk )); do
            n=$(( scenarios - skip < chunk ? scenarios - skip : chunk ))
            for tree in base tip; do
                wait_for_quiet_host
                dir="$(dir_of "$tree")"
                (cd "$dir/pkg/scheduler/actions/allocate" && env "$@" "${sets[@]}" P5_SEED="$seed" P5_SKIP="$skip" P5_N="$n" P5_OUT="$out/$name-$pass-$tree.dump.$skip" \
                    systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 1800 "${scratch}/bin/allocate-$tree.test" -test.run '^TestP5Dump$' -test.count=1 2>&1 \
                    | grep -E '^(FAIL|---|panic)' | sed "s/^/$name $pass $tree $skip: /" >> "$summary")
            done
            compare "$name $pass seed $seed scenarios $skip..$(( skip + n - 1 ))" "$out/$name-$pass-base.dump.$skip" "$out/$name-$pass-tip.dump.$skip"
        done
    done
}
retry=subJobOrderRetryEnable
record=hyperNodeDecisionRecordEnable
run single 201 480 160 P5_JOBS=1 P5_TERMINATING=1
run multi 202 320 160 P5_JOBS=3 P5_TERMINATING=1
run noterminating 203 160 160 P5_JOBS=2 P5_TERMINATING=0
run priority 204 160 160 P5_JOBS=2 P5_TERMINATING=1 P5_PRIORITY=1
run retry 205 320 160 P5_JOBS=1 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry
run retry-multi 206 160 160 P5_JOBS=3 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry
run record 207 320 160 P5_JOBS=1 P5_TERMINATING=1 P5_EXTRA_KEYS=$record
run record-retry-multi 208 160 160 P5_JOBS=3 P5_TERMINATING=1 P5_EXTRA_KEYS=$retry,$record
echo "# done: $(grep -c ': identical' "$summary") identical, $(grep -c ': DIFFERENT' "$summary") different" >> "$summary"
cat "$summary"
