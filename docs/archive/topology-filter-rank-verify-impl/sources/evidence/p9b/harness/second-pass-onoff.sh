#!/usr/bin/env bash
# second-pass-onoff.sh: the on/off differentials on the final trees of the second pass (5ec9d5bbf, db6dba248, 35370f0ce),
# one process after the other. P9a and P9c: the runs that were not made on these trees' predecessors (dbaa872e8,
# 4dd951947, which differ in searchLeft only), and spot runs; P9b: all runs.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
cd "$root"
export TMPDIR=$root/tmp
step() { echo "== $(date -u +%H:%M:%S) $*"; }
step "on/off p9a (final tree): nominated families and three spot runs"
rm -rf out/s3-onoff-p9a
P9_RUNS='^(nominated|nominatedmulti)-|^single-1$|^multi-11$|^priority-41$' P9_WITH_NOMINATED=1 P9_TREE=p9a scripts/diff-all.sh s3-onoff-p9a > out/s3-onoff-p9a.log 2>&1
step "on/off prechecks (final tree): the runs not made on 4dd951947, the nominated families and three spot runs"
rm -rf out/s3-onoff-p9c
P9_RUNS='^(nominated|nominatedmulti|noterminating|priority|prioritymulti)-|^single-1$|^multi-11$|^strict-21$' P9_WITH_NOMINATED=1 P9_TREE=prechecks scripts/diff-all.sh s3-onoff-p9c > out/s3-onoff-p9c.log 2>&1
step "on/off p9b (final tree): all runs"
rm -rf out/s3-onoff-p9b
P9_KINDS=1 P9_WITH_KINDS=1 P9_WITH_NOMINATED=1 P9_TREE=p9b scripts/diff-all.sh s3-onoff-p9b > out/s3-onoff-p9b.log 2>&1
step "retry-dump p9a vs prechecks, nominated families (final trees)"
rm -rf out/s3-p9c-vs-p9a
P9_ONLY=nominated P9_WITH_NOMINATED=1 scripts/retry-dump.sh s3-p9c-vs-p9a p9a prechecks > out/s3-p9c-vs-p9a.log 2>&1
step "retry-dump prechecks vs p9b, nominated families (final trees)"
rm -rf out/s3-p9b-vs-p9c
P9_ONLY=nominated P9_WITH_NOMINATED=1 scripts/retry-dump.sh s3-p9b-vs-p9c prechecks p9b > out/s3-p9b-vs-p9c.log 2>&1
step "done"
