#!/usr/bin/env bash
# Runs the four switch combinations one after another (never in parallel:
# TestProportion listens on :8081, two runs at once fail with "address already in use").
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
for spec in "a-proto-off:off" "b-rank-fit:b" "c-rank-fit-retry:c" "d-rank-fit-retry-scope:d"; do
  label="${spec%%:*}"; set="${spec##*:}"
  "$here/run_suite.sh" "$label" proto "$set"
  echo "$label exit=$?"
done
