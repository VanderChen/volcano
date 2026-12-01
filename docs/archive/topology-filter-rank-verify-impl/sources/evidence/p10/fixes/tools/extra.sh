#!/usr/bin/env bash
# extra.sh <log>: per-commit checks that gates.sh does not run.
set -uo pipefail
scratch="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
log=$1
wt="${scratch}/gates"
: > "${log}"
for c in 6e6377447 e66a358b3 1d13c8b54 a6a80b8cf 6b61abbcc; do
    git -C "${wt}" checkout -q --detach "${c}" || exit 2
    echo "== commit $(git -C "${wt}" --no-pager log -1 --format='%h %s')" >> "${log}"
    files="$(cd "${wt}" && gofmt -l pkg/ cmd/ | tr '\n' ' ')"
    echo "gofmt -l pkg/ cmd/: [${files}]" >> "${log}"
    "${scratch}/run.sh" "${wt}" 1200 go test -count=1 ./pkg/scheduler/metrics/... ./pkg/scheduler/conf/... ./pkg/scheduler/cache/... >> "${log}" 2>&1
    echo "exit $?" >> "${log}"
done
echo "== head 6b61abbcc: go build ./pkg/... ./cmd/..." >> "${log}"
"${scratch}/run.sh" "${wt}" 1200 go build ./pkg/... ./cmd/... >> "${log}" 2>&1
echo "go build ./pkg/... ./cmd/... exit $?" >> "${log}"
echo "== head 6b61abbcc: go vet of the packages the commits touch" >> "${log}"
"${scratch}/run.sh" "${wt}" 1200 go vet ./pkg/scheduler/actions/allocate/... ./pkg/scheduler/plugins/group-topology-affinity/... >> "${log}" 2>&1
echo "go vet exit $?" >> "${log}"
echo "== git status of the scratch worktree" >> "${log}"
git -C "${wt}" status --short >> "${log}"
echo "== done" >> "${log}"
