#!/usr/bin/env bash
# final-gates.sh: the gates of the three final tips, one heavy job after the other.
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
task=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
export TMPDIR=$root/tmp VC015_MEMORY_MAX=16G
P9A=188a426f9 P9C=c3bef561a P9B=e39182339 BASE=1a520955f
step() { echo "== $(date -u +%H:%M:%S) $*"; }
cd "$root"
step "gates P9a $BASE..$P9A"
"$task/tools/gates.sh" "$root/gates" $BASE $P9A "$task/evidence/p9/gates-p9a.log"; echo "exit $?"
step "extra gates P9a"
scripts/extra-gates.sh "$root/gates" $BASE $P9A "$task/evidence/p9/gates-p9a-extra.log"; echo "exit $?"
step "gates P9c $P9A..$P9C"
"$task/tools/gates.sh" "$root/gates" $P9A $P9C "$task/evidence/p9/gates-p9c.log"; echo "exit $?"
step "extra gates P9c"
scripts/extra-gates.sh "$root/gates" $P9A $P9C "$task/evidence/p9/gates-p9c-extra.log"; echo "exit $?"
step "gates P9b $P9C..$P9B"
"$task/tools/gates.sh" "$root/gates" $P9C $P9B "$task/evidence/p9b/gates-p9b.log"; echo "exit $?"
step "extra gates P9b"
scripts/extra-gates-p9b.sh "$root/gates" $P9C $P9B "$task/evidence/p9b/gates-p9b-extra.log"; echo "exit $?"
step "forced-on P9a"
P9_EVIDENCE=p9 scripts/forced.sh p9a "$root/gates" $P9A; echo "exit $?"
step "forced-on P9c"
P9_EVIDENCE=p9 scripts/forced.sh p9c "$root/gates" $P9C; echo "exit $?"
step "forced-on P9b"
P9_EVIDENCE=p9b scripts/forced.sh p9b "$root/gates" $P9B; echo "exit $?"
step "done"
