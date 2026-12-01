#!/usr/bin/env bash
# build-commits.sh <final commit> <base>: rebuilds the five commits of P5 on the branch of the worktree volcano-015-p5
# from the tree of the final commit (a wip commit, which must be tagged before), on the base. Run in the worktree.
# The messages are msg1.txt … msg5.txt next to this script; split.py makes the files of the third commit.
set -euo pipefail
final=$1 base=$2
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
allocate=pkg/scheduler/actions/allocate
git diff --quiet && git diff --cached --quiet || { echo "the worktree is not clean" >&2; exit 2; }
git tag --points-at "$final" | grep -q . || { echo "tag the final commit first" >&2; exit 2; }
commit() { git commit -q -s --no-verify -F "$here/msg$1.txt"; git log -1 --format='%h %s'; }
split="$(pwd)/.p5-split"
rm -rf "$split" && mkdir "$split"
git show "$final:$allocate/decision_record.go" > "$split/final.go"
git show "$final:$allocate/decision_record_test.go" > "$split/final_test.go"
uv run --no-project python "$here/split.py" "$split/final.go" "$split/final_test.go" "$split"
test -z "$(gofmt -l "$split/decision_record.go" "$split/decision_record_test.go")"

git reset -q --hard "$base"
git checkout -q "$final" -- pkg/scheduler/metrics/hypernode_search.go pkg/scheduler/metrics/hypernode_search_test.go
commit 1
git checkout -q "$final" -- pkg/scheduler/api/job_info.go pkg/scheduler/api/job_info_test.go pkg/scheduler/api/unschedule_info.go pkg/scheduler/cache/cache.go
commit 2
cp "$split/decision_record.go" "$split/decision_record_test.go" "$allocate/"
git add "$allocate/decision_record.go" "$allocate/decision_record_test.go"
commit 3
git checkout -q "$final" -- pkg
git add -A pkg
commit 4
git checkout -q "$final" -- docs
git add -A docs
commit 5
rm -rf "$split"
git diff --stat "$final" HEAD
git diff --quiet "$final" HEAD && echo "the tree is that of $final"
git status --short
