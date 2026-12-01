#!/usr/bin/env bash
# build-p9b-commits.sh <wip commit>: rebuilds the P9b branch as five commits on the P9c tip, from the tree of the wip
# commit. Run in the worktree volcano-015-p9 with the P9b branch checked out and clean. The wip tip must be tagged.
set -euo pipefail
wip=$1
base=${P9B_BASE:-4dd951947}
root=${WORKSPACE}/.015-p9-scratch
cd ${WORKSPACE}/volcano-015-p9
[[ -z "$(git status --short)" ]] || { echo "worktree not clean"; exit 1; }
[[ "$(git rev-parse --abbrev-ref HEAD)" == feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds ]] || { echo "wrong branch"; exit 1; }
git tag --points-at "$wip" | grep -q '^wip/015-p9b-' || { echo "tag the wip tip first"; exit 1; }
A=pkg/scheduler/actions/allocate
commit() { git commit -q -s --no-verify -F "$root/msg/p9b/$1.txt"; git log --oneline -1; }
git reset -q --hard "$base"
# 1. the declaration in the framework
git checkout -q "$wip" -- pkg/scheduler/api/types.go pkg/scheduler/framework/
commit 1
# 2. the declarations of the plugins
git checkout -q "$wip" -- pkg/scheduler/plugins/
commit 2
# 3. kinds and the rule, with the tests; the benchmark workloads and their test stay those of P9c
git checkout -q "$wip" -- $A/
git checkout -q "$base" -- $A/hypernode_search_benchmark_test.go
python3 - "$base" <<'PY'
import subprocess, sys, pathlib
path = 'pkg/scheduler/actions/allocate/order_retry_test.go'
def block(text):
    end_marker = '\nfunc TestAllocateOrderRetryOfBenchmarkWorkloads('
    at = text.index(end_marker)
    start = text.rindex('\n\n', 0, at) + 2          # the comment block of the function
    end = text.index('\n}\n', at) + 3
    return start, end
old = subprocess.run(['git', 'show', sys.argv[1] + ':' + path], capture_output=True, text=True, check=True).stdout
new = pathlib.Path(path).read_text()
os_, oe = block(old)
ns, ne = block(new)
pathlib.Path(path).write_text(new[:ns] + old[os_:oe] + new[ne:])
PY
gofmt -l $A/ | grep . && { echo "gofmt"; exit 1; }
git add -A
commit 3
# 4. the benchmark workloads with one role per policy, and their test
git checkout -q "$wip" -- $A/hypernode_search_benchmark_test.go $A/order_retry_test.go
commit 4
# 5. docs
git checkout -q "$wip" -- docs/
commit 5
git diff --stat "$wip" HEAD | tail -1
[[ -z "$(git diff "$wip" HEAD)" ]] && echo "tree identical to $wip"
git log --oneline "$base"..HEAD
