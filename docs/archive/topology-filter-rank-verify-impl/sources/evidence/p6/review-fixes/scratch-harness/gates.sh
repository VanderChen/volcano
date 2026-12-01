#!/usr/bin/env bash
# Gates of the review fixes of P6, run on the checked-out branch. Logs go to .scratch/review-fixes/.
set -uo pipefail
W=${WORKSPACE}/volcano-015
T=${WORKSPACE}/issues/features/015-topology-filter-rank-verify-impl-IP/tools
R=$W/.scratch/review-fixes
D=pkg/scheduler/actions/allocate
B=feat/015-topology-filter-rank-verify-impl-p6-subgroup-job-rank
cd "$W"
tip=$(git rev-parse --short HEAD)
{ echo "tip: $(git rev-parse HEAD)"; git --no-pager log --oneline 6cbb5f4c3..HEAD; } > $R/commits.txt

# a. every commit builds, vets and passes the tests of the packages it touches
{
for c in $(git rev-list --reverse 6cbb5f4c3..HEAD | head -2); do
  git checkout -q "$c"
  echo "== $(git --no-pager log -1 --format='%h %s')"
  echo '$ go build ./pkg/... ./cmd/... && go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/conf/ && go test -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/conf/'
  go build ./pkg/... ./cmd/... && go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/conf/ && go test -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/conf/ 2>&1 | grep -E '^(ok|FAIL|---|\?)'
  echo "(exit ${PIPESTATUS[0]})"
done
git checkout -q "$B"
echo "== $(git --no-pager log -1 --format='%h %s') changes docs only; its tree is tested by the gates"
} > $R/per-commit-build-and-test.log 2>&1

# b. format, build, vet
{
echo '$ gofmt -l pkg/ cmd/'; gofmt -l pkg/ cmd/; echo "(exit $?; no output means no file needs formatting)"; echo
echo '$ go build ./...'; go build ./... 2>&1; echo "(exit $?)"; echo
echo '$ go build ./pkg/... ./cmd/...'; go build ./pkg/... ./cmd/... 2>&1; echo "(exit $?)"; echo
echo '$ git diff --stat 6cbb5f4c3 HEAD -- example/'; git --no-pager diff --stat 6cbb5f4c3 HEAD -- example/; echo "(exit $?)"; echo
echo '$ go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/conf/ ./pkg/scheduler/plugins/gang/'
go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/conf/ ./pkg/scheduler/plugins/gang/ 2>&1; echo "(exit $?)"
} > $R/gate-fmt-build-vet.log 2>&1

# c. tests
{ echo '$ go test -count=1 ./pkg/scheduler/...'; go test -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^(ok|FAIL|---|\?|panic)|^\s+--- FAIL'; echo "(exit ${PIPESTATUS[0]})"; } > $R/gate-test.log 2>&1

# d. race + shuffle
{ echo '$ go test -race -shuffle=on -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/plugins/gang/'; go test -race -shuffle=on -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ ./pkg/scheduler/plugins/gang/ 2>&1 | grep -E '^(ok|FAIL|---|panic|WARNING: DATA RACE)|^\s+--- FAIL|-test.shuffle'; echo "(exit ${PIPESTATUS[0]})"; } > $R/gate-race-shuffle.log 2>&1

# e. lint
{ echo '$ GOTOOLCHAIN=go1.26.11 make lint'; GOTOOLCHAIN=go1.26.11 make lint 2>&1 | tail -15; echo "(exit ${PIPESTATUS[0]})"; } > $R/gate-lint.log 2>&1

# f. the existing tests with the switches forced on
i=0
for fields in 'rankVerify: true' 'rankVerify: true, subGroupJobRank: true' 'deterministicTieBreak: true, rankVerify: true, fitBound: true' 'deterministicTieBreak: true, rankVerify: true, fitBound: true, subGroupJobRank: true'; do
  i=$((i+1))
  { echo "# go-test-with-options.sh <worktree> '$fields' -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^(\\s*--- FAIL|FAIL|ok)'"; $T/go-test-with-options.sh . "$fields" -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^(\s*--- FAIL|FAIL|ok)' | sed -E 's/ \([0-9.]+s\)$//'; } > $R/forced-on-$i.log 2>&1
done
{
for pair in "1 2" "3 4"; do set -- $pair
  echo "=== failing tests and subtests added by subGroupJobRank (forced-on-$1.log -> forced-on-$2.log); '<' is one that no longer fails"
  diff <(grep -- '--- FAIL' $R/forced-on-$1.log | sort) <(grep -- '--- FAIL' $R/forced-on-$2.log | sort) | grep '^[<>]'
done
} > $R/forced-on-added-by-subGroupJobRank.txt 2>&1

# g. the off path against 6cbb5f4c3, and jobs without SubGroups with the argument
cp $W/.scratch/hold/zz_scratch_test.go $W/.scratch/hold/zz_scratch2_test.go $W/.scratch/hold/zz_scratch3_test.go $W/.scratch/hold/zz_scratch8_test.go $W/.scratch/hold/zz_scratch10_test.go $D/
{
echo "# Off path against the starting commit 6cbb5f4c3 (scratch harness zz_scratch3_test.go): random scenarios of one job,"
echo "# each with the 4 sets of arguments that exist at 6cbb5f4c3 (tie-break; +rankVerify; +fitBound; +both). The dump holds, per run,"
echo "# the status and node of every task, the job and task messages (describeSearchResult) and the callback counts."
echo "# head = tip $tip; base = the same harness with the files of pkg/scheduler/actions/allocate that the commits change replaced by those of 6cbb5f4c3 (go test -overlay)."
for mode in "subgroups 401 sixth" "subgroups 402 default" "plain 403 sixth" "plain 404 default"; do set -- $mode
  plain=""; [ "$1" = plain ] && plain=1
  term=""; [ "$3" = sixth ] && term=sixth
  for which in head base; do
    ov=""; [ $which = base ] && ov="-overlay $W/.scratch/overlay-base6.json"
    SCRATCH_PLAIN=$plain SCRATCH_TERM=$term SCRATCH_SEED=$2 SCRATCH_N=1000 SCRATCH_OUT=$W/.scratch/dump-$which-$1-$2.txt go test $ov -count=1 -run 'TestScratchDump' ./$D/ 2>&1 | grep -E '^(ok|FAIL|---)' | sed "s/^/  $which: /"
  done
  echo "## jobs $1 (plain = without SubGroup policy), terminating pods: $3, seed $2, 1000 scenarios x 4 sets of arguments"
  wc -l < $W/.scratch/dump-head-$1-$2.txt | sed 's/^/  lines: /'
  sha256sum $W/.scratch/dump-head-$1-$2.txt $W/.scratch/dump-base-$1-$2.txt | sed "s|$W/.scratch/||; s/^/  /"
  cmp $W/.scratch/dump-head-$1-$2.txt $W/.scratch/dump-base-$1-$2.txt && echo "  cmp: identical"
done
echo
echo "# Jobs without SubGroup policy with the argument (zz_scratch10_test.go): hyperNodeRankVerify (+ hyperNodeFitBound) against the same with subGroupJobRankVerify,"
echo "# statuses, nodes, messages and callback counts compared; a difference fails the test."
for mode in "501 sixth" "502 default"; do set -- $mode
  term=""; [ "$2" = sixth ] && term=sixth
  echo "## terminating pods: $2, seed $1, 1000 scenarios"
  SCRATCH_TERM=$term SCRATCH_SEED=$1 SCRATCH_N=1000 go test -count=1 -run 'TestScratchPlainJobs' -v ./$D/ 2>&1 | grep -v '^[IWE]1' | grep -E "zz_scratch10_test.go:[0-9]+: fitBound|^--- |^ok|^FAIL|differs" | sed -E 's/^ +zz_scratch10_test.go:[0-9]+: /  /'
done
} > $R/off-path-equals-6cbb5f4c3.txt 2>&1

# h. unschedulable job cache, with and without the argument
{
echo "# Unschedulable job cache with and without subGroupJobRankVerifyEnable (scratch harness zz_scratch8_test.go), tip $tip."
echo "# One random job with SubGroup policy per scenario; base keys: deterministicTieBreak + hyperNodeRankVerify (+ hyperNodeFitBound)."
echo "# 'recorded' = the fake cache got a Record call for the job at CloseSession. A record of an unplaced job that differs fails the test."
for mode in "73 default" "74 sixth"; do set -- $mode
  term=""; [ "$2" = sixth ] && term=sixth
  echo "## terminating pods: $2, seed $1, 1500 scenarios"
  SCRATCH_TERM=$term SCRATCH_SEED=$1 SCRATCH_N=1500 go test -count=1 -run 'TestScratchCache' -v ./$D/ 2>&1 | grep -v '^[IWE]1' | grep -E "zz_scratch8_test.go:[0-9]+: fitBound|^--- |^ok|^FAIL|record of an unplaced" | sed -E 's/^ +zz_scratch8_test.go:[0-9]+: /  /'
done
} > $R/cache-differential.txt 2>&1
rm -f $D/zz_scratch*_test.go
git status --short > $R/.status-after-gates.txt
echo done > $R/.gates-done
