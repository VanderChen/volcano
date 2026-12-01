#!/usr/bin/env bash
# Usage: fabricate.sh <results of a run without P9b> <new results directory>
#
# Part of selftest.sh. Copies the results of a run of verify.sh that had no
# P9b worktree and adds by hand what a run with one is expected to record: the
# configurations p9b-off, p9b-on and p9b-on-all (from the records of p9c-*,
# with the numbers that the kinds of P9b change) and the scenarios kind1,
# reader, kind1c, fallback and limit. The lines are written in the format in
# which run.sh writes them, so compare.sh can be tried on them; they are not
# observations.
set -euo pipefail
src="$1"; dst="$2"
rm -rf "${dst}"
cp -a "${src}" "${dst}"
cd "${dst}"
blocked=promoted_subgroup_blocked_again
three() { printf '<cluster-top-hypernode>:%s,region-1:%s,zone-1:%s' "$1" "$1" "$1"; }

# --- the plan of a run with three worktrees -------------------------------------
needs="k4 k34 k37 k38 k36 k35 k23"
base_tag="$(sed -n 's/^base image=\([^ ]*\) .*/\1/p' plan.txt)"
cat > plan.txt <<EOF
base image=${base_tag} scenarios: ${needs} k5 k24 regress pvc kind1 region
base-key image=${base_tag} scenarios: k4 k5 k24 regress
off image=dev-015-p9 scenarios: ${needs} k5 k24 regress pvc kind1 skip k32 k33 k33c kind1c k39 region
on image=dev-015-p9 scenarios: ${needs} k5 k24 regress pvc redo kind1 skip k32 k33 k33c k39 region
on-all image=dev-015-p9 scenarios: ${needs} k5 k24 regress pvc redo k32 region
toggle image=dev-015-p9 scenarios: toggle
p9c-off image=dev-015-p9-p9c scenarios: k4 k5 k23 k24 regress
p9c-on image=dev-015-p9-p9c scenarios: ${needs} k5 k24 regress pvc redo kind1 skip k32 k33 k33c kind1c k39 region
p9c-on-all image=dev-015-p9-p9c scenarios: ${needs} k5 regress pvc skip limit region
p9b-off image=dev-015-p9-p9b scenarios: k4 k5 k23 k24 regress kind1
p9b-on image=dev-015-p9-p9b scenarios: ${needs} k5 k24 regress pvc redo kind1 reader skip k32 fallback k33 k33c kind1c k39
p9b-on-all image=dev-015-p9-p9b scenarios: ${needs} k5 regress pvc kind1 skip limit region kind1x
EOF
sed -i 's/^p9c: \(.*\)$/p9c: \1\np9b: 0000000000000000000000000000000000000b9b fabricated by selftest\/fabricate.sh/' commits.txt

# --- the repetitions of run.sh ------------------------------------------------------
# k4 and pvc run once where the allocate arguments have no retry (base, off, p9c-off) and twice elsewhere, also in
# base-key, whose scheduler ignores the argument; k5 runs once. The source has two runs of each everywhere.
for label in base off p9c-off; do
    for file in k4.txt pvc.txt pvc-claim.txt; do
        if [[ -s "${label}/${file}" ]]; then sed -i '2,$d' "${label}/${file}"; fi
    done
done
for label in base base-key off on on-all p9c-off p9c-on p9c-on-all; do
    if [[ -s "${label}/k5.txt" ]]; then sed -i '2,$d' "${label}/k5.txt"; fi
done

# --- the configurations of P9b, from those of P9c -------------------------------
p9c_binary="$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' p9c-on/environment.txt | sort -u)"
p9b_binary="b9b0000000000000000000000000000000000000000000000000000000000b9b"
for kind in off on on-all; do
    cp -a "p9c-${kind}" "p9b-${kind}"
    sed -i "s/dev-015-p9-p9c/dev-015-p9-p9b/g; s/${p9c_binary}/${p9b_binary}/g" "p9b-${kind}/environment.txt"
    for end in "p9b-${kind}"/instance-*.txt; do
        echo "log lines of the retry about a plugin that does not declare what it reads of a pod: 0" >> "${end}"
    done
done
rm -f p9b-on/region*.txt p9b-on/region*.log
# The jobs whose SubGroups are all different kinds: the records of P9c, with kinds and step bound.
for kind in on on-all; do
    for pair in k4:2 k34:2 k37:3 k38:3 k35:3 k23:2; do
        sed -i "s/\$/ kinds=${pair#*:} max-steps=${pair#*:} tried-first=zone-1 its-orders=none/" "p9b-${kind}/${pair%:*}.txt"
    done
    # K36: three retries, one, two and four narrow SubGroups first.
    sed -i -E "s/ends=zone-1:4:succeeded/ends=zone-1:3:succeeded/; s/ orders=[^ ]*/ orders=1:first=b-narrow-3:blocked=b-narrow-2;2:first=b-narrow-2,b-narrow-3:blocked=b-narrow-1;3:first=b-narrow-1,b-narrow-0,b-narrow-2,b-narrow-3:placed/; s/\$/ kinds=2 max-steps=4 tried-first=zone-1 its-orders=none/" "p9b-${kind}/k36.txt"
    # K5: p and q are one kind.
    sed -i -E "s/ max-retries=2 / max-retries=1 /; s/ kinds=3 / kinds=2 /; s/:2:step_bound/:1:${blocked}/g; s/ trials-per-session=[0-9.]*/ trials-per-session=16.0/" "p9b-${kind}/k5.txt"
done
# K32: three kinds of eight.
sed -i -E "s/ max-retries=8 / max-retries=1 /; s/ max-steps=24 / max-steps=12 /; s/ kinds=24 / kinds=3 /; s/:8:step_bound/:1:${blocked}/g; s/ trials-per-session=[0-9.]*/ trials-per-session=6.0/; s/ task-attempts-per-session=[0-9.]*/ task-attempts-per-session=330.0/; s/ allocate-action-ms-per-session=[0-9.]*/ allocate-action-ms-per-session=88.500/" p9b-on/k32.txt

# --- kind1 ------------------------------------------------------------------------
kind1() {
    # kind1 <id> <sessions> <retries per candidate> <end reason> <kinds> <step bound> <trials per session> <task attempts per session> <ms> <trials counted>
    local with=0 summaries=0 ends=none
    if [[ "$4" != - ]]; then with="$2"; summaries=$(( 3 * $2 )); ends="$2x$(three "$3:$4")"; fi
    echo "$1 running=0/6 annotation=- phase=Inqueue sessions=$2 searched-sessions=$2 skipped-sessions=0 sessions-with-retries=${with} summaries=${summaries} max-retries=$3 max-steps=$6 kinds=$5 over-bound=0 trials-per-session=$7 task-attempts-per-session=$8 allocate-action-ms-per-session=$9 trials-counted=${10} ends=${ends}"
}
reported() {
    echo "# $1"
    echo '{"podgroup":"condition","type":"Unschedulable","status":"True","reason":"NotEnoughResources","message":"1/6 tasks in gang unschedulable: fabricated"}'
    echo '{"pod":"kind1-w-5","phase":"Pending","reason":"Unschedulable","message":"fabricated"}'
}
for label in base off p9b-off; do
    kind1 "kind1 alone:" 15 0 - "" 0 3.0 33.0 12.500 0 > "${label}/kind1.txt"
    reported "kind1: what the PodGroup and the pods report" > "${label}/kind1-reported.txt"
done
kind1 "kind1 alone:" 15 5 step_bound 6 6 18.0 198.0 75.100 255 > p9c-on/kind1.txt
kind1 "kind1 alone:" 15 5 step_bound 6 6 18.0 198.0 77.400 255 > on/kind1.txt
reported "kind1: what the PodGroup and the pods report" > on/kind1-reported.txt
kind1 "kind1 alone:" 15 0 "${blocked}" 1 4 3.0 33.0 13.100 0 > p9b-on/kind1.txt
kind1 "kind1 alone:" 16 0 "${blocked}" 1 4 3.0 21.0 9.900 0 > p9b-on-all/kind1.txt
for label in p9c-on p9b-on p9b-on-all; do reported "kind1: what the PodGroup and the pods report" > "${label}/kind1-reported.txt"; done

# --- skip, and the control kind1x -------------------------------------------------------
skip() {
    # skip <id> <8/8|0/8> <capacity|none|kinds>: the record of the job of skip: placed by three retries, with the
    # racks left out by the capacity precheck or tried again; not placed without the argument; not placed with kinds.
    local placed="running=8/8 on=p-0=n2,p-1=n2,p-2=n3,w-0=n3,w-1=n3,w-2=n1,w-3=n1,w-4=n2 annotation=zone-1 phase=Running"
    local three="1:first=w-7:blocked=w-6;2:first=w-6,w-7:blocked=w-5;3:first=w-5,w-6,w-7:placed"
    case "$3" in
    capacity) echo "$1 run=1 seconds=2 ${placed} retry-lines=9 ends=rack-1:0:capacity_short,rack-2:0:capacity_short,rack-3:0:capacity_short,zone-1:3:succeeded winner=zone-1 orders=${three} trials-in-that-session=15 sessions=6 kinds=8 max-steps=8 tried-first=zone-1 its-orders=${three}" ;;
    none) echo "$1 run=1 seconds=2 ${placed} retry-lines=57 ends=rack-1:8:step_bound,rack-2:8:step_bound,rack-3:8:step_bound,zone-1:3:succeeded winner=zone-1 orders=${three} trials-in-that-session=39 sessions=6 kinds=8 max-steps=8 tried-first=rack-1 its-orders=1:first=w-3,w-4,w-5,w-6,w-7:blocked=w-5,w-6,w-7,p-0,p-1,p-2" ;;
    off) echo "$1 run=1 seconds=timeout running=0/8 on=- annotation=- phase=Inqueue retry-lines=0 ends=none winner=- orders=none trials-in-that-session=- sessions=16 kinds=- max-steps=- tried-first=- its-orders=none" ;;
    kinds) echo "$1 run=1 seconds=timeout running=0/8 on=- annotation=- phase=Inqueue retry-lines=672 ends=<cluster-top-hypernode>:7:step_bound,rack-1:0:capacity_short,rack-2:0:capacity_short,rack-3:0:capacity_short,region-1:7:step_bound,zone-1:7:step_bound winner=- orders=none trials-in-that-session=33 sessions=14 kinds=2 max-steps=7 tried-first=zone-1 its-orders=1:first=w-7:blocked=w-6;2:first=w-6,w-7:blocked=w-5;3:first=w-5,w-4,w-6,w-7:blocked=w-3;4:first=w-3,w-5,w-4,w-6,w-7:blocked=p-2;5:first=p-2,w-3,w-5,w-4,w-6,w-7:blocked=p-1;6:first=p-1,p-2,w-3,w-5,w-4,w-6,w-7:blocked=w-7;7:first=w-7,p-1,p-2,w-3,w-5,w-4,w-6:blocked=w-6" ;;
    esac
}
skip skip 0/8 off > off/skip.txt
skip skip 8/8 none > on/skip.txt
for label in p9c-on p9c-on-all; do skip skip 8/8 capacity > "${label}/skip.txt"; done
for label in p9b-on p9b-on-all; do skip skip 0/8 kinds > "${label}/skip.txt"; done
kind1 "kind1 without-the-retry:" 10 0 - "" 0 3.0 21.0 9.700 0 > p9b-on-all/kind1x.txt
reported "kind1 with the arguments of the configuration without the retry: what the PodGroup and the pods report" > p9b-on-all/kind1x-reported.txt

# --- reader -----------------------------------------------------------------------
{
    kind1 "kind1 with-the-reader:" 10 5 step_bound 6 6 18.0 198.0 74.000 165
    kind1 "kind1 after-the-reader:" 10 0 "${blocked}" 1 4 3.0 33.0 12.900 0
} > p9b-on/reader.txt
reported "kind1 while the reader exists: what the PodGroup and the pods report" > p9b-on/reader-reported.txt

# --- kind1c -----------------------------------------------------------------------
kind1c() {
    # kind1c <searched> <skipped> <retries per candidate> <end reason> <kinds> <step bound> <first search: retries>
    local with=0 summaries=0 ends=none trials=0.0
    if (( $1 > 0 )) && [[ "$4" != - ]]; then with="$1"; summaries=$(( 3 * $1 )); ends="$1x$(three "$3:$4")"; trials=18.0; fi
    echo "kind1c before: running=0/6 on=- annotation=- phase=Inqueue sessions=11 searched-sessions=$1 skipped-sessions=$2 sessions-with-retries=${with} summaries=${summaries} max-retries=$(if (( $1 > 0 )); then echo "$3"; else echo 0; fi) max-steps=$(if (( $1 > 0 )); then echo "$6"; else echo 0; fi) kinds=$(if (( $1 > 0 )); then echo "$5"; fi) over-bound=0 trials-per-session=${trials} ends=${ends}" \
        "first-search-ends=$(if [[ "$4" == - ]]; then echo none; else three "$7:$4"; fi) searched-since-created=$(( $1 + 1 )) skipped-since-created=$(( $2 + 6 ))"
}
kind1c 0 11 0 - "" 0 0 > off/kind1c.txt
kind1c 11 0 5 step_bound 6 6 5 > p9c-on/kind1c.txt
kind1c 0 11 0 "${blocked}" 1 4 0 > p9b-on/kind1c.txt

# --- fallback: one more scheduler pod of p9b-on, with the extra plugin ----------------
{
    kind1 "kind1f pending:" 10 5 step_bound 6 6 18.0 198.0 76.300 170
    sed -E 's/^k36 /k36f /; s/$/ kinds=5 max-steps=5 tried-first=zone-1 its-orders=none/' p9c-on/k36.txt
    skip skipf 8/8 capacity
} > p9b-on/fallback.txt
last="$(ls p9b-on/instance-*.txt | sed -E 's/.*instance-([0-9]+)\.txt/\1/' | sort -n | tail -n 1)"
new=$(( last + 1 ))
description="topology main, unschedulable job cache off, allocate arguments {\"subJobOrderRetryEnable\": true}, group-topology-affinity arguments {}, extra plugin usage, the fallback: usage filters and scores and does not declare what it reads of a pod"
sed -E "1s/.*/instance ${new}: ${description}/; s/^(log lines of the retry about a plugin that does not declare what it reads of a pod:) .*/\1 21/" p9b-on/instance-1.txt > "p9b-on/instance-${new}.txt"
awk -v n="${new}" -v d="${description}" '/^--- instance / { block++ } block == 1 { if (/^--- instance /) print "--- instance " n ": " d; else print }' p9b-on/environment.txt > p9b-on/environment.new
cat p9b-on/environment.new >> p9b-on/environment.txt
rm -f p9b-on/environment.new

# --- limit --------------------------------------------------------------------------
lim() {
    # lim <attempt> <seconds> <rest of the record after sessions=>
    local placed="running=4/4 on=a-0=n1,a-1=n2,b-0=n1,b-1=n2 annotation=rack-1 phase=Running"
    if [[ "$2" == timeout ]]; then placed="running=0/4 on=- annotation=- phase=Inqueue"; fi
    echo "lim attempt=$1 seconds=$2 ${placed} sessions=$3 $4"
}
by_search_at_once="placed-by=search searched-sessions=1 skipped-sessions=0 placed-in-searched-session=1 tie-rounds=0 retry-trials=0 summaries=0 kinds=- max-steps=- first-search-ends=none placing-session-ends=none orders=none"
{
    lim 1 2 5 "${by_search_at_once}"
    lim 2 2 4 "placed-by=retry searched-sessions=1 skipped-sessions=0 placed-in-searched-session=1 tie-rounds=0 retry-trials=1 summaries=1 kinds=2 max-steps=2 first-search-ends=rack-1:1:succeeded placing-session-ends=rack-1:1:succeeded orders=1:first=worker-1:placed"
    lim 3 3 6 "placed-by=search searched-sessions=2 skipped-sessions=0 placed-in-searched-session=2 tie-rounds=0,1 retry-trials=2 summaries=3 kinds=2 max-steps=2 first-search-ends=<cluster-top-hypernode>:1:step_bound,rack-1:1:step_bound,zone-1:0:same_usable_nodes placing-session-ends=none orders=none"
    lim 4 4 7 "placed-by=retry searched-sessions=3 skipped-sessions=0 placed-in-searched-session=3 tie-rounds=0,1,2 retry-trials=5 summaries=7 kinds=2 max-steps=2 first-search-ends=<cluster-top-hypernode>:1:step_bound,rack-1:1:step_bound,zone-1:0:same_usable_nodes placing-session-ends=rack-1:1:succeeded orders=1:first=worker-1:placed"
    lim 5 2 4 "${by_search_at_once}"
    lim 6 2 4 "${by_search_at_once}"
} > p9c-on-all/limit.txt
pending="placed-by=- searched-sessions=1 skipped-sessions=21 placed-in-searched-session=- tie-rounds=0 retry-trials=0 summaries=3 kinds=1 max-steps=2 first-search-ends=<cluster-top-hypernode>:0:${blocked},rack-1:0:${blocked},zone-1:0:same_usable_nodes placing-session-ends=- orders=none"
{
    lim 1 timeout 24 "${pending}"
    lim 2 2 5 "${by_search_at_once}"
    lim 3 timeout 23 "${pending}"
    lim 4 timeout 24 "${pending}"
    lim 5 2 4 "${by_search_at_once}"
    lim 6 timeout 24 "${pending}"
} > p9b-on-all/limit.txt
echo "fabricated: ${dst}"
