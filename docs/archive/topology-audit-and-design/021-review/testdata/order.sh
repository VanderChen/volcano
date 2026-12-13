#!/usr/bin/env bash
# Run from the repository root under the capped wrapper in VERIFICATION.md.
set -euo pipefail
input=$(realpath "$1")
dest="$input/order"
work="$PWD/_output/review021"
mkdir -p "$work" "$dest"
sources=$(realpath "$(dirname "$0")/baseline")
oracle="$sources"
jq -n --arg root "$PWD/pkg/scheduler/actions/allocate" --arg s "$sources" --arg o "$oracle" --arg t "$input" '
  {Replace:{
    ($root+"/zz_probe_harness_test.go"): ($s+"/zz_probe_harness_test.go"),
    ($root+"/zz_p10_g2_004_sources_test.go"): ($o+"/zz_p10_g2_004_sources_test.go"),
    ($root+"/zz_p10_g2_oracle_test.go"): ($o+"/zz_p10_g2_oracle_test.go"),
    ($root+"/order_test.go"): ($t+"/order_test.go")
  }}' > "$work/order.json"
go test -overlay "$work/order.json" -c -o "$work/order.test" ./pkg/scheduler/actions/allocate
cd pkg/scheduler/actions/allocate
# 100 seeds per process, first 1200 shared with G2, next 4800 held out.
for start in $(seq 1 100 6000); do
  uptime; nproc; free -g; df -h /
  awk -v limit="$(nproc)" '$1+8>=0.85*limit{exit 1}' /proc/loadavg
  awk '/MemTotal:/ {t=$2} /MemAvailable:/ {if ($2<0.15*t+16*1024*1024) exit 1}' /proc/meminfo
  df -P / | awk 'NR==2 && $5+0>=85 {exit 1}'
  START="$start" RESULT="$dest/$start.jsonl" timeout 60s "$work/order.test" -test.run '^TestAllocateMixedTaskOrder$' -test.timeout=50s
done
