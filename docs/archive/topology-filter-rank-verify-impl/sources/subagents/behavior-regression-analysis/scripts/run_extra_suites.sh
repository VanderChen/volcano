#!/usr/bin/env bash
# Single-switch combinations and the Job-level ranking of SubGroup Jobs (design step 8), one after another.
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
for spec in "e-ties-only:ties" "f-rank-only:rank" "g-scope-only:scope" "h-retry-only:retry" "i-rank-subgroup-job-rank:p6" "j-all-with-subgroup-job-rank:p6all"; do
  label="${spec%%:*}"; set="${spec##*:}"
  "$here/run_suite.sh" "$label" proto "$set"
  echo "$label exit=$?"
done
