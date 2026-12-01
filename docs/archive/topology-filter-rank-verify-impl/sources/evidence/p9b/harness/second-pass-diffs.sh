#!/usr/bin/env bash
# second-pass-diffs.sh: the differentials after the second pass of the code review, one process after the other.
# Binaries: bin/allocate-{base,p9aold,p9a,p9cold,prechecks,p9bold,p9b}.test (1a520955f, d942869d7, dbaa872e8, 079edaa8e,
# 4dd951947, 2c3ac7a5c, the P9b wip tree).
set -uo pipefail
root=${WORKSPACE}/.015-p9-scratch
cd "$root"
export TMPDIR=$root/tmp
step() { echo "== $(date -u +%H:%M:%S) $*"; }
# 1. the argument off, against the base
for tree in p9a prechecks p9b; do
    step "off-path base vs $tree"
    rm -rf out/s2-off-$tree
    P9_WITH_KINDS=1 scripts/off-dump.sh s2-off-$tree base $tree > out/s2-off-$tree.log 2>&1
    echo "   identical chunks: $(grep -c ': identical' out/s2-off-$tree/off-dump-summary.txt), different: $(grep -c 'DIFFERENT' out/s2-off-$tree/off-dump-summary.txt)"
done
# 2. P9c against P9a with nominated SubGroups: before the fix of S2-2 (old tips), and after it (all families)
step "retry-dump p9aold vs p9cold, nominated families (before F2)"
rm -rf out/s2-p9c-vs-p9a-before
P9_ONLY=nominated P9_WITH_NOMINATED=1 scripts/retry-dump.sh s2-p9c-vs-p9a-before p9aold p9cold > out/s2-p9c-vs-p9a-before.log 2>&1
step "retry-dump p9a vs prechecks, all families with nominated (after F2)"
rm -rf out/s2-p9c-vs-p9a
P9_WITH_NOMINATED=1 scripts/retry-dump.sh s2-p9c-vs-p9a p9a prechecks > out/s2-p9c-vs-p9a.log 2>&1
# 3. P9b against P9c: E8 before the fix of S2-3 (old tips, shuffled families), and after it (all families)
step "retry-dump p9cold vs p9bold, shuffled families (E8 before F3)"
rm -rf out/s2-p9b-vs-p9c-before
P9_ONLY=shuffled P9_WITH_KINDS=1 scripts/retry-dump.sh s2-p9b-vs-p9c-before p9cold p9bold > out/s2-p9b-vs-p9c-before.log 2>&1
step "retry-dump prechecks vs p9b, all families (after F3)"
rm -rf out/s2-p9b-vs-p9c
P9_WITH_KINDS=1 P9_WITH_NOMINATED=1 scripts/retry-dump.sh s2-p9b-vs-p9c prechecks p9b > out/s2-p9b-vs-p9c.log 2>&1
# 4. on against off, per branch
step "on/off p9a"
rm -rf out/s2-onoff-p9a
P9_WITH_NOMINATED=1 P9_TREE=p9a scripts/diff-all.sh s2-onoff-p9a > out/s2-onoff-p9a.log 2>&1
step "on/off prechecks"
rm -rf out/s2-onoff-p9c
P9_WITH_NOMINATED=1 P9_TREE=prechecks scripts/diff-all.sh s2-onoff-p9c > out/s2-onoff-p9c.log 2>&1
step "on/off p9b"
rm -rf out/s2-onoff-p9b
P9_KINDS=1 P9_WITH_KINDS=1 P9_WITH_NOMINATED=1 P9_TREE=p9b scripts/diff-all.sh s2-onoff-p9b > out/s2-onoff-p9b.log 2>&1
step "done"
