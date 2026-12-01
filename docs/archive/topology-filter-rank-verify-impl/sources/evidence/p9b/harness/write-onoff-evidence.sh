#!/usr/bin/env bash
# write-onoff-evidence.sh: writes the on/off evidence files of the second pass from the outputs in out/.
set -euo pipefail
root=${WORKSPACE}/.015-p9-scratch
task=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP
cd "$root"
part() { # <dir> <file names...>: a directory with links to the given files
    local dir=$1; shift
    rm -rf "tmp/ev-part"; mkdir -p tmp/ev-part
    for f in "$@"; do ln -s "$root/$dir/$f" tmp/ev-part/; done
    echo tmp/ev-part
}
regular15="diff-single-seed1.txt diff-single-seed2.txt diff-single-seed3.txt diff-single-seed4.txt diff-single-seed5.txt diff-multi-seed11.txt diff-multi-seed12.txt diff-multi-seed13.txt diff-strict-seed21.txt diff-strict-seed22.txt diff-strict-seed23.txt diff-noterminating-seed31.txt diff-priority-seed41.txt diff-priority-seed42.txt diff-prioritymulti-seed43.txt"
regular11="diff-single-seed1.txt diff-single-seed2.txt diff-single-seed3.txt diff-single-seed4.txt diff-single-seed5.txt diff-multi-seed11.txt diff-multi-seed12.txt diff-multi-seed13.txt diff-strict-seed21.txt diff-strict-seed22.txt diff-strict-seed23.txt"

# ---- P9a
out=$task/evidence/p9/differential/on-off-p9a-second-pass.txt
{
cat <<'HEAD'
# On/off differential of subJobOrderRetryEnable for P9a after the second pass of the code review and the regression review.
# Harness: evidence/p9b/harness/ (zz_p9_gen_test.go, zz_p9_diff_test.go, diff-all.sh). 800 scenarios per run, 6 argument sets, 12 sessions per
# scenario, 80 scenarios (960 sessions) per process, one process after the other, cap 16G. Logs read at verbosity 4.
# 'PROBLEMS' counts violations of the checks of zz_p9_diff_test.go.
#
# Part A - 15 runs on the tree of dbaa872e8 (F1 applied). Production code of the final tip 188a426f9 differs from it only in searchLeft
#          (the HyperNodes written into the tasks are put back, Part B): 0 problems.
# Part B - the two runs of the families 'nominated' (P9_NOMINATED=1: the first SubGroup of about half of the jobs with SubGroups is nominated
#          to a node, when it has two pods or more) on dbaa872e8: 62 problems in 11 of 1,600 scenarios - a failed retry left
#          task.JobAllocatedHyperNode set by a trial that placed a subJob by its nomination. Fixed (searchLeft.placements).
# Part C - on the tree of 5ec9d5bbf = the production code of the final tip 188a426f9 (only tests and documentation were added after it):
#          the two 'nominated' runs again and three spot runs (single-1, multi-11, priority-41): 0 problems.
HEAD
echo; echo "## Part A: totals over the seeds (tree dbaa872e8)"
python3 scripts/totals.py "$(part out/s2-onoff-p9a $regular15)"
echo; echo "## Part B: the families 'nominated' before the fix (tree dbaa872e8)"
python3 scripts/totals.py "$(part out/s2-onoff-p9a diff-nominated-seed61.txt diff-nominatedmulti-seed62.txt)"
echo "# an example from diff-nominated-seed61.txt: the state of a task after a failed retry, with the argument (the HyperNode after 'in' is empty without it):"
grep -h -m1 'Pending on "" pod "" nominated "[^"]*" in "zone' out/s2-onoff-p9a/diff-nominated-seed61.txt | cut -c1-140 || true
echo; echo "## Part C: totals over the seeds (final tree)"
python3 scripts/totals.py out/s3-onoff-p9a
echo; echo "## Part C: per seed"
for f in out/s3-onoff-p9a/*.txt; do python3 scripts/aggregate.py "$f"; echo; done
} > "$out"
echo "$out: $(wc -c < "$out") bytes"

# ---- P9c
out=$task/evidence/p9/differential/on-off-p9c-second-pass.txt
{
cat <<'HEAD'
# On/off differential of subJobOrderRetryEnable for P9c after the second pass of the code review and the regression review.
# Harness and sizes as for P9a (on-off-p9a-second-pass.txt).
#
# Part A - 11 runs on the tree of 4dd951947 (F1, F2 applied; the run was stopped after them when the 'nominated' families of P9a
#          showed the trace that Part B of the P9a file describes): 0 problems.
# Part B - on the tree of db6dba248 = the production code of the final tip c3bef561a (only tests and documentation were added after it):
#          the runs not made in Part A (noterminating-31, priority-41/42, prioritymulti-43), the two 'nominated' runs and three spot
#          runs (single-1, multi-11, strict-21): 0 problems.
HEAD
echo; echo "## Part A: totals over the seeds (tree 4dd951947)"
python3 scripts/totals.py "$(part out/s2-onoff-p9c-partial $regular11)"
echo; echo "## Part B: totals over the seeds (final tree)"
python3 scripts/totals.py out/s3-onoff-p9c
echo; echo "## Part B: per seed"
for f in out/s3-onoff-p9c/*.txt; do python3 scripts/aggregate.py "$f"; echo; done
} > "$out"
echo "$out: $(wc -c < "$out") bytes"

# ---- P9b
out=$task/evidence/p9b/differential/on-off-p9b.txt
{
cat <<'HEAD'
# On/off differential of subJobOrderRetryEnable for P9b after the second pass of the code review and the regression review.
# Harness: evidence/p9b/harness/ (zz_p9_gen_test.go, zz_p9_diff_test.go, diff-all.sh with P9_KINDS=1 P9_WITH_KINDS=1 P9_WITH_NOMINATED=1).
# 24 runs x 800 scenarios, 6 argument sets, 12 sessions per scenario, 80 scenarios (960 sessions) per process, one process after the
# other, cap 16G. Tree: 35370f0ce = the production code of the final tip e39182339 (only tests and documentation were added after it).
# 'PROBLEMS' counts violations of the checks of zz_p9_diff_test.go; with P9_KINDS=1 the number of kinds may be below the number of
# SubGroups and no retry may make more trials than the step bound of its kinds. There are none.
# Families: those of P9a/P9c, 'kinds*' (SubGroups of a policy have the same pods of one size), 'mixed*' (two pods of different sizes
# per SubGroup), 'nominated*' (a SubGroup nominated to a node).
HEAD
echo; echo "## Totals over the seeds"
python3 scripts/totals.py out/s3-onoff-p9b
echo; echo "## Per seed"
for f in out/s3-onoff-p9b/*.txt; do python3 scripts/aggregate.py "$f"; echo; done
} > "$out"
echo "$out: $(wc -c < "$out") bytes"
