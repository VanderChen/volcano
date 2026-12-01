#!/usr/bin/env bash
# bench-e4.sh <name> <tree> <klog verbosity or ""> '<searchOptions fields>': one single run of the HyperNode search
# benchmark (-benchtime=1x -benchmem) with the options forced.
set -uo pipefail
root=${WORKSPACE}/.015-p5-scratch
T=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
name=$1 tree=$2 verbosity=$3 fields=$4
export GOFLAGS=-p=4 GOMAXPROCS=8 TMPDIR=$root/tmp P5_KLOG_V=$verbosity VC015_MEMORY_MAX=16G
uptime | sed 's/.*load/load/'; free -g | sed -n 2p | awk '{print "mem available GB: "$7}'; df -h / | tail -1 | awk '{print "disk used: "$5}'
timeout 3000 $T/tools/go-test-with-options.sh $root/$tree "$fields" -run '^$' -bench 'BenchmarkAllocateWithHyperNodeSearch' -benchtime=1x -benchmem \
    ./pkg/scheduler/actions/allocate/ > $root/out/bench-$name.txt 2>&1
echo "bench $name: exit $? $(grep -c '^Benchmark' $root/out/bench-$name.txt) rows"
