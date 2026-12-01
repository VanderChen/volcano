#!/usr/bin/env bash
# Usage: selftest/selftest.sh
#
# Tries the scripts of the P9 Kind verification without a cluster, without
# docker and without Go:
#   1. bash -n of every script.
#   2. The functions of lib.sh that need no cluster, with a kubectl that
#      answers nothing but the names of eight workers: the manifests of the
#      jobs of the P9b scenarios and of the reader are parsed (kubectl
#      --local), the scheduler configuration is rendered with and without the
#      extra plugin, and retry_log and limit_stats read a scheduler log that is
#      written by hand in the format of the scheduler.
#   3. compare.sh on the results of a complete run without P9b (results-p9, or
#      else results-p9-accepted-*, the run of 2026-11-30 08:46): no deviation.
#   4. compare.sh on those results with records of P9b added by hand
#      (fabricate.sh): no deviation.
#   5. The same with single records changed: every change must be reported
#      (about ten minutes; SELFTEST_CHANGES=0 leaves it out).
# What it writes is in selftest/work and ../results-selftest*, which it removes
# when it ends. The exit status is 0 if every step is as expected.
#
# This shows that the scripts are consistent with each other and with the
# formats they read. It does not show what a scheduler does: the fabricated
# records are expectations, not observations.
set -euo pipefail
self="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
p9="$(cd "${self}/.." && pwd)"
work="${self}/work"
real_kubectl="$(command -v kubectl)"
failures=0
pass() { echo "ok: $*"; }
fail() { echo "FAILED: $*"; failures=$(( failures + 1 )); }
expect() {
    # expect <description> <actual> <expected>
    if [[ "$2" == "$3" ]]; then pass "$1"; else fail "$1"; echo "    expected: $3"; echo "    actual:   $2"; fi
}
cleanup() { rm -rf "${work}" "${p9}"/results-selftest*; }
trap cleanup EXIT
cleanup
mkdir -p "${work}/bin" "${work}/kube" "${work}/tmp" "${work}/out"

echo "## 1. syntax"
for script in verify.sh run.sh lib.sh toggle.sh compare.sh selftest/fabricate.sh selftest/selftest.sh; do
    if bash -n "${p9}/${script}"; then pass "bash -n ${script}"; else fail "bash -n ${script}"; fi
done

echo
echo "## 2. functions of lib.sh without a cluster"
cat > "${work}/bin/kubectl" <<'STUB'
#!/usr/bin/env bash
# Answers the question for the workers; everything else gets no answer.
case "$*" in
*"get nodes --no-headers -l"*) printf 'vc-015-p9-worker\nvc-015-p9-worker2\nvc-015-p9-worker3\nvc-015-p9-worker4\nvc-015-p9-worker5\nvc-015-p9-worker6\nvc-015-p9-worker7\nvc-015-p9-worker8\n' ;;
esac
exit 0
STUB
chmod +x "${work}/bin/kubectl"
parse() { KUBECONFIG="${work}/kube/none" "${real_kubectl}" annotate --local -f - selftest=1 -o json; }
log_line() { printf 'I1130 09:00:0%s.000000       1 allocate.go:1] %s\n' "$1" "$2"; }
if ! (
    export PHASE=selftest VC015_KUBECONFIG_DIR="${work}/kube" TMPDIR="${work}/tmp"
    PATH="${work}/bin:${PATH}"
    here="${p9}"; out="${work}/out"; scheduler_tag=selftest; arguments='{}'; plugin_arguments='{}'
    # shellcheck source=../lib.sh
    source "${p9}/lib.sh"
    status=0
    check() { if [[ "$2" == "$3" ]]; then echo "ok: $1"; else echo "FAILED: $1"; echo "    expected: $3"; echo "    actual:   $2"; status=1; fi; }

    # The Volcano Job of kind1: six partitions of one pod of 10 slots that select pool r5.
    manifest="$(vcjob name=kind1 slots=10 task=w:6:1:1:r5 | parse)"
    check "vcjob kind1: one task of 6 partitions of 1 pod, hard at tier 1, pool r5, 10 slots" \
        "$(jq -c '[.spec.minAvailable, (.spec.tasks | length), .spec.tasks[0].replicas, .spec.tasks[0].partitionPolicy.totalPartitions, .spec.tasks[0].partitionPolicy.partitionSize, .spec.tasks[0].partitionPolicy.networkTopology.highestTierAllowed, .spec.tasks[0].template.spec.nodeSelector, .spec.tasks[0].template.spec.containers[0].resources.requests]' <<<"${manifest}")" \
        '[6,1,6,6,1,1,{"vc015.volcano.sh/pool-r5":"true"},{"vc015.volcano.sh/slot":"10"}]'

    # The job of the scenario limit: two SubGroups of a pod of 3 slots and a pod of 2.
    manifest="$(job name=lim policy=worker:1:2:2 pod=a:worker:0:3 pod=a:worker:0:2 pod=b:worker:1:3 pod=b:worker:1:2 | parse)"
    check "job lim: the pods, their SubGroup (index) and their slots" \
        "$(jq -rs '[.[] | (.items // [.])[] | select(.kind == "Pod") | .metadata.name + ":" + .metadata.labels.index + ":" + .spec.containers[0].resources.requests["vc015.volcano.sh/slot"]] | join(" ")' <<<"${manifest}")" \
        "lim-a-0:0:3 lim-a-1:0:2 lim-b-0:1:3 lim-b-1:1:2"
    check "job lim: the PodGroup needs four pods; one policy of two SubGroups that are placed with two pods, hard at tier 1" \
        "$(jq -cs '[.[] | (.items // [.])[] | select(.kind == "PodGroup") | [.spec.minMember, (.spec.subGroupPolicy | length), .spec.subGroupPolicy[0].subGroupSize, .spec.subGroupPolicy[0].minSubGroups, .spec.subGroupPolicy[0].networkTopology.highestTierAllowed, .spec.subGroupPolicy[0].matchLabelKeys]][0]' <<<"${manifest}")" \
        '[4,1,2,2,1,["index"]]'

    # The pod whose selector reads a label.
    manifest="$(reader n8 volcano.sh/task-index | parse)"
    check "reader: bound to n8, no slots, a preferred pod anti-affinity term that selects by the label and no required one" \
        "$(jq -c '[.spec.nodeName, (.spec.containers[0].resources.requests // "none"), .spec.affinity.podAntiAffinity.preferredDuringSchedulingIgnoredDuringExecution[0].podAffinityTerm.labelSelector.matchExpressions, (.spec.affinity.podAntiAffinity.requiredDuringSchedulingIgnoredDuringExecution // "none")]' <<<"${manifest}")" \
        '["vc-015-p9-worker8","none",[{"key":"volcano.sh/task-index","operator":"Exists"}],"none"]'

    # The scheduler configuration, without and with the extra plugin.
    plugins() { parse | jq -r '.data["volcano-scheduler.conf"]' | sed -n 's/^ *- name: //p' | paste -sd' ' -; }
    check "scheduler configuration: the plugins of the template" "$(render_conf '{"subJobOrderRetryEnable": true}' '{}' | plugins)" \
        "allocate priority gang predicates network-topology-aware group-topology-affinity"
    check "scheduler configuration: no placeholder is left" "$(render_conf '{}' '{}' | grep -c '__' || true)" "0"
    extra_plugin=usage
    check "scheduler configuration: the extra plugin comes last, in the tier of the plugins that filter" "$(render_conf '{}' '{}' | plugins)" \
        "allocate priority gang predicates network-topology-aware group-topology-affinity usage"
    check "scheduler configuration: the extra plugin is in the second tier" \
        "$(render_conf '{}' '{}' | parse | jq -r '.data["volcano-scheduler.conf"]' | awk '/^- plugins:/ { tier++ } /- name: usage/ { print tier }')" "2"
    extra_plugin=""

    # A scheduler log, written by hand. Three jobs named lim, one after the other.
    job_line() { log_line "$1" "\"$2\" job=\"default/lim\" $3"; }
    summary="Retry of job in hyperNode with other orders of its subJobs ended"
    trial="Try to allocate resource for job in hyperNode"
    {
        # 1: the search places the job in its first session.
        log_line 1 "Open Session aaaa with <1> Job and <1> Queues"
        job_line 1 "Try to allocate resource for job with tie round" "tieRound=0"
        job_line 1 "${trial}" 'hyperNode="rack-1"'
        job_line 1 "Allocate job to hyperNode success" 'hyperNode="rack-1"'
    } > "${work}/tmp/log-1"
    {
        # 2: every SubGroup a kind of its own: the search fails, the other order places the job.
        log_line 1 "Open Session bbbb with <1> Job and <1> Queues"
        job_line 1 "Try to allocate resource for job with tie round" "tieRound=0"
        for hypernode in rack-1 zone-1 "<cluster-top-hypernode>"; do job_line 1 "${trial}" "hyperNode=\"${hypernode}\""; done
        job_line 1 "Try job in hyperNode again with another order of its subJobs" 'hyperNode="rack-1" retry=1 first=["default/lim/worker-1"]'
        job_line 1 "${trial}" 'hyperNode="rack-1"'
        job_line 1 "${summary}" 'hyperNode="rack-1" retries=1 endReason="succeeded" promoted=["default/lim/worker-1"] kinds=2 maxSteps=2'
        job_line 1 "Allocate job to hyperNode success" 'hyperNode="rack-1"'
    } > "${work}/tmp/log-2"
    {
        # 3: one kind: the search fails, no trial is made, and the cache leaves the job out afterwards.
        log_line 1 "Open Session cccc with <1> Job and <1> Queues"
        job_line 1 "Try to allocate resource for job with tie round" "tieRound=0"
        for hypernode in rack-1 zone-1 "<cluster-top-hypernode>"; do job_line 1 "${trial}" "hyperNode=\"${hypernode}\""; done
        job_line 1 "${summary}" 'hyperNode="rack-1" retries=0 endReason="promoted_subgroup_blocked_again" promoted=["default/lim/worker-0","default/lim/worker-1"] kinds=1 maxSteps=2'
        job_line 1 "${summary}" 'hyperNode="zone-1" retries=0 endReason="same_usable_nodes" promoted=null kinds=1 maxSteps=2'
        job_line 1 "${summary}" 'hyperNode="<cluster-top-hypernode>" retries=0 endReason="promoted_subgroup_blocked_again" promoted=["default/lim/worker-0","default/lim/worker-1"] kinds=1 maxSteps=2'
        for second in 2 3 4; do
            log_line "${second}" "Open Session dddd with <1> Job and <1> Queues"
            log_line "${second}" "Job <default/lim> Queue <default> skip allocate, reason: suppressed by unschedulable-job cache"
        done
    } > "${work}/tmp/log-3"
    scheduler_log_file="${work}/tmp/log-1"
    retry_log lim 0 > "${work}/tmp/retry-1"
    check "retry_log: a job that the search places" "$(paste -sd'|' - < "${work}/tmp/retry-1")" "s1 round 0|s1 trial rack-1|s1 placed rack-1"
    check "limit_stats: a job that the search places in its first session" "$(limit_stats "${work}/tmp/retry-1" 2)" \
        "placed-by=search searched-sessions=1 skipped-sessions=0 placed-in-searched-session=1 tie-rounds=0 retry-trials=0 summaries=0 kinds=- max-steps=- first-search-ends=none placing-session-ends=none orders=none"
    scheduler_log_file="${work}/tmp/log-2"
    retry_log lim 0 > "${work}/tmp/retry-2"
    check "retry_log: a job that another order places" "$(paste -sd'|' - < "${work}/tmp/retry-2")" \
        "s1 round 0|s1 trial rack-1|s1 trial zone-1|s1 trial <cluster-top-hypernode>|s1 retry rack-1 1 first=worker-1|s1 trial rack-1|s1 end rack-1 retries=1 endReason=succeeded promoted=worker-1 kinds=2 maxSteps=2|s1 placed rack-1"
    check "limit_stats: a job that another order places in its first session" "$(limit_stats "${work}/tmp/retry-2" 2)" \
        "placed-by=retry searched-sessions=1 skipped-sessions=0 placed-in-searched-session=1 tie-rounds=0 retry-trials=1 summaries=1 kinds=2 max-steps=2 first-search-ends=rack-1:1:succeeded placing-session-ends=rack-1:1:succeeded orders=1:first=worker-1:placed"
    scheduler_log_file="${work}/tmp/log-3"
    retry_log lim 0 > "${work}/tmp/retry-3"
    check "retry_log: a job of one kind that is not placed and is cached" "$(tail -n 6 "${work}/tmp/retry-3" | paste -sd'|' -)" \
        "s1 end rack-1 retries=0 endReason=promoted_subgroup_blocked_again promoted=worker-0,worker-1 kinds=1 maxSteps=2|s1 end zone-1 retries=0 endReason=same_usable_nodes promoted=- kinds=1 maxSteps=2|s1 end <cluster-top-hypernode> retries=0 endReason=promoted_subgroup_blocked_again promoted=worker-0,worker-1 kinds=1 maxSteps=2|s2 skipped|s3 skipped|s4 skipped"
    check "limit_stats: a job of one kind that is not placed" "$(limit_stats "${work}/tmp/retry-3" timeout)" \
        "placed-by=- searched-sessions=1 skipped-sessions=3 placed-in-searched-session=- tie-rounds=0 retry-trials=0 summaries=3 kinds=1 max-steps=2 first-search-ends=<cluster-top-hypernode>:0:promoted_subgroup_blocked_again,rack-1:0:promoted_subgroup_blocked_again,zone-1:0:same_usable_nodes placing-session-ends=- orders=none"
    check "summary_values: the kinds and the step bound of the summaries of a session" "$(summary_values "${work}/tmp/retry-2" kinds s1) $(summary_values "${work}/tmp/retry-2" maxSteps s1) $(summary_values "${work}/tmp/retry-1" kinds)" "2 2 -"
    scheduler_log_file="${work}/tmp/none"
    exit "${status}"
); then fail "functions of lib.sh (see above)"; fi

echo
echo "## 3. compare.sh on the results of a run without P9b"
result() { tail -n 1 "$1"; }
oks() { grep -c '^ok: ' "$1" || true; }
# The newest results of a complete run without a P9b worktree that had no deviation.
source_results=""
for candidate in "${p9}/results-p9" "${p9}"/results-p9-accepted-* $(ls -dt "${p9}"/results-p9-superseded-* 2>/dev/null || true); do
    if [[ -s "${candidate}/compare.txt" && "$(result "${candidate}/compare.txt")" == "RESULT: everything is as expected" ]] && ! grep -q '^p9b: [0-9a-f]\{40\}' "${candidate}/commits.txt"; then
        source_results="${candidate}"; break
    fi
done
if [[ -n "${source_results}" ]]; then
    name="$(basename "${source_results}")"
    PHASE="${name#results-}" "${p9}/compare.sh" > "${work}/compare-accepted.txt" 2>&1 || true
    expect "compare.sh as it is now, on ${name} (compare.txt of that run: $(oks "${source_results}/compare.txt") ok; now: $(oks "${work}/compare-accepted.txt") ok)" \
        "$(result "${work}/compare-accepted.txt")" "RESULT: everything is as expected"
    grep '^NOT AS EXPECTED' "${work}/compare-accepted.txt" | cut -c1-300 | sed 's/^/    /' || true
else
    echo "skipped: there are no results of a complete run without P9b"
fi

echo
echo "## 4. compare.sh on these results with records of P9b added by hand"
if [[ -n "${source_results}" ]]; then
    "${self}/fabricate.sh" "${source_results}" "${p9}/results-selftest" > /dev/null
    PHASE=selftest "${p9}/compare.sh" > "${work}/compare-fabricated.txt" 2>&1 || true
    expect "compare.sh on the fabricated results ($(oks "${work}/compare-fabricated.txt") ok)" "$(result "${work}/compare-fabricated.txt")" "RESULT: everything is as expected"
    grep '^NOT AS EXPECTED' "${work}/compare-fabricated.txt" | cut -c1-300 | sed 's/^/    /' || true
    cp "${work}/compare-fabricated.txt" "${self}/compare-fabricated.example.txt"

    echo
    echo "## 5. single records changed: each change must be reported"
    changed() {
        # SELFTEST_CHANGES=0 leaves this step out (compare.sh runs once for every change).
        if [[ "${SELFTEST_CHANGES:-1}" != 1 ]]; then return; fi
        # changed <description> <file under the results> <sed expression> <text that a NOT AS EXPECTED line must contain>
        "${self}/fabricate.sh" "${source_results}" "${p9}/results-selftest-changed" > /dev/null
        if [[ ! -e "${p9}/results-selftest-changed/$2" ]]; then fail "$1: there is no $2"; return; fi
        before="$(sha256sum < "${p9}/results-selftest-changed/$2")"
        sed -i -E "$3" "${p9}/results-selftest-changed/$2"
        if [[ "$(sha256sum < "${p9}/results-selftest-changed/$2")" == "${before}" ]]; then fail "$1: the change does not apply to $2"; return; fi
        PHASE=selftest-changed "${p9}/compare.sh" > "${work}/compare-changed.txt" 2>&1 || true
        if grep '^NOT AS EXPECTED' "${work}/compare-changed.txt" | grep -qF -e "$4"; then
            pass "$1: reported ($(grep -c '^NOT AS EXPECTED' "${work}/compare-changed.txt") deviations: $(grep '^NOT AS EXPECTED' "${work}/compare-changed.txt" | grep -F -e "$4" | sed -n 1p | cut -c1-150))"
        else
            fail "$1: not reported"; result "${work}/compare-changed.txt" | sed 's/^/    /'
        fi
    }
    changed "the unmodified scheduler with the argument places k4" base-key/k4.txt '1s/ running=0\/2 on=- / running=2\/2 on=x-0=n2,y-0=n1 /' "base-key differs from base: k4"
    changed "K36 with kinds takes four retries" p9b-on/k36.txt 's/ends=zone-1:3:succeeded/ends=zone-1:4:succeeded/' "k36: three retries in zone-1"
    changed "K36 without kinds takes three retries" p9c-on/k36.txt 's/ends=zone-1:4:succeeded/ends=zone-1:3:succeeded/' "k36: four retries in zone-1"
    changed "K4 with P9b has one kind" p9b-on/k4.txt 's/ kinds=2 / kinds=1 /' "k4: every SubGroup is a kind of its own"
    changed "K5 with kinds is retried twice" p9b-on/k5.txt 's/ max-retries=1 / max-retries=2 /' "k5: at most 1 retry"
    changed "K5 with kinds reports something else" p9b-on/k5-reported.txt 's/minAvailable/minimum/' "k5: the conditions of the PodGroup"
    changed "K32 with kinds has 24 kinds" p9b-on/k32.txt 's/ kinds=3 / kinds=24 /' "k32: three kinds"
    changed "K32 with kinds costs what P9c costs" p9b-on/k32.txt 's/ task-attempts-per-session=330.0/ task-attempts-per-session=1485.0/' "k32: the tasks of a SubGroup are placed less often"
    changed "kind1 with kinds makes a trial" p9b-on/kind1.txt 's/ trials-counted=0 / trials-counted=3 /' "kind1: the retry counts no trial"
    changed "kind1 with kinds has six kinds" p9b-on/kind1.txt 's/ kinds=1 / kinds=6 /' "kind1: the six SubGroups are one kind"
    changed "kind1 with kinds costs more than without the argument" p9b-on/kind1.txt 's/ task-attempts-per-session=33.0/ task-attempts-per-session=40.0/' "kind1: the tasks of a SubGroup are placed as often"
    changed "kind1 with kinds takes the time of P9c" p9b-on/kind1.txt 's/ allocate-action-ms-per-session=13.100/ allocate-action-ms-per-session=70.000/' "kind1: the time of the allocate action"
    changed "kind1 reports something else with P9b" p9b-on/kind1-reported.txt 's/fabricated"\}$/changed"}/' "kind1: the conditions of the PodGroup"
    changed "kind1 without the argument is retried on P9b" p9b-off/kind1.txt 's/ summaries=0 / summaries=3 /' "kind1: no retry"
    changed "the reader does not separate the SubGroups" p9b-on/reader.txt 's/^(kind1 with-the-reader: .*) kinds=6 /\1 kinds=1 /' "reader: the six SubGroups are six kinds"
    changed "one kind is not restored after the reader" p9b-on/reader.txt 's/^(kind1 after-the-reader: .*) kinds=1 /\1 kinds=6 /' "reader: one kind again"
    changed "kind1c with kinds is not cached" p9b-on/kind1c.txt 's/ searched-sessions=0 skipped-sessions=11 / searched-sessions=11 skipped-sessions=0 /' "kind1c is not cached"
    changed "kind1c without kinds is cached" p9c-on/kind1c.txt 's/ skipped-sessions=0 / skipped-sessions=4 /' "kind1c, which was tried again"
    changed "the fallback keeps the kinds" p9b-on/fallback.txt 's/^(kind1f pending: .*) kinds=6 /\1 kinds=1 /' "kind1f: every SubGroup is a kind of its own"
    changed "the fallback places k36f in three retries" p9b-on/fallback.txt 's/ends=zone-1:4:succeeded/ends=zone-1:3:succeeded/' "k36f: four retries"
    changed "a scheduler pod of P9b without the extra plugin reports a plugin that does not declare" p9b-on/instance-1.txt 's/^(log lines of the retry about a plugin that does not declare what it reads of a pod:) 0/\1 7/' "log lines of the retry about a plugin"
    changed "the scheduler pod with the extra plugin does not report it" p9b-on/instance-5.txt 's/^(log lines of the retry about a plugin that does not declare what it reads of a pod:) 21/\1 0/' "log lines of the retry about a plugin"
    changed "skip: P9b places the job" p9b-on/skip.txt 's/ running=0\/8 on=- / running=8\/8 on=p-0=n2 /' "skip is not placed with kinds"
    changed "skip: P9b tries three of the SubGroups first" p9b-on/skip.txt 's/3:first=w-5,w-4,w-6,w-7:blocked=w-3/3:first=w-5,w-6,w-7:blocked=w-3/' "skip: after two of the SubGroups of w, four go first"
    changed "skip: P9c does not place the job" p9c-on/skip.txt 's/ running=8\/8 / running=0\/8 /' "skip runs"
    changed "skipf: the fallback does not place the job of skip" p9b-on/fallback.txt 's/^(skipf .*) running=8\/8 /\1 running=0\/8 /' "skipf runs"
    changed "kind1 with every argument reports something else than its control" p9b-on-all/kind1x-reported.txt 's/fabricated"\}$/changed"}/' "kind1: the job reports something else than with the same arguments"
    changed "kind1 with every argument costs more than its control" p9b-on-all/kind1x.txt 's/ task-attempts-per-session=21.0/ task-attempts-per-session=18.0/' "kind1: task attempts per session"
    changed "limit: P9b places a job by another order" p9b-on-all/limit.txt 's/^(lim attempt=2 .*) placed-by=search (.*) retry-trials=0 /\1 placed-by=retry \2 retry-trials=1 /' "limit: no trial of the retry is made"
    changed "limit: P9b has two kinds" p9b-on-all/limit.txt 's/ kinds=1 / kinds=2 /' "limit: the two SubGroups are one kind"
    changed "limit: P9c leaves a job pending" p9c-on-all/limit.txt 's/^(lim attempt=3 seconds=)3 running=4\/4 on=[^ ]* /\1timeout running=0\/4 on=- /' "limit: every job is placed within 20 s"
    changed "limit: a job is placed on other nodes" p9c-on-all/limit.txt 's/^(lim attempt=1 .*) on=a-0=n1,a-1=n2,/\1 on=a-0=n2,a-1=n1,/' "limit: a job is placed otherwise"
    changed "P9b runs the binary of P9c" p9b-on/environment.txt 's/b9b0000000000000000000000000000000000000000000000000000000000b9b/35c93dd9c2dd156787e9efd7b13d63fdd3fd45c65df45dab8040ee691430fde3/' "were expected to run"
    changed "a scenario of P9b recorded nothing" p9b-on/fallback.txt 's/^.*$//' "no record of"
else
    echo "skipped"
fi

echo
if (( failures == 0 )); then echo "SELFTEST: everything is as expected"; else echo "SELFTEST: ${failures} failures"; fi
exit "$(( failures > 0 ))"
