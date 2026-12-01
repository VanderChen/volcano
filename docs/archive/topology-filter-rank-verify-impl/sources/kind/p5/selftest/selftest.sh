#!/usr/bin/env bash
# Usage: selftest/selftest.sh
#
# Tries the scripts of the P5 Kind verification without a cluster, without
# docker and without Go:
#   1. bash -n of every script.
#   2. The functions of lib.sh that need no cluster, with a kubectl that
#      answers nothing but the names of eight workers: the manifests of the
#      jobs are parsed (kubectl --local), the scheduler configuration is
#      rendered with its variants, and search_log, search_of and log_kinds
#      read lines that are written by hand in the format of the scheduler.
#   3. compare.sh on the results of a complete run on 9b972fccd (selftest/model,
#      or the directory named by SELFTEST_MODEL): no deviation. The run was made
#      before the scenario "launcher" existed; records of it are added by hand
#      (fabricate-launcher.sh): no deviation either.
#   4. compare.sh on those results rewritten as the final tip is expected to
#      report them (final-tip.sh; expectations of expect-final.env): no deviation;
#      with the expectations of the other commit: deviations. The same for
#      8f3f6bd99, the tip before the second pass of the code review, which is
#      expected to hide the summary of the job with the launcher.
#   5. The results of 3. with single records changed: every change must be
#      reported (SELFTEST_CHANGES=0 leaves it out).
# What it writes is in selftest/work, which it removes when it ends. The exit
# status is 0 if every step is as expected.
#
# This shows that the scripts are consistent with each other and with the
# formats they read. It does not show what a scheduler does: the model is a
# development run, and the rewritten records are expectations, not observations.
set -euo pipefail
self="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
p5="$(cd "${self}/.." && pwd)"
work="${self}/work"
model="${SELFTEST_MODEL:-${self}/model}"
real_kubectl="$(command -v kubectl)"
failures=0
pass() { echo "ok: $*"; }
fail() { echo "FAILED: $*"; failures=$(( failures + 1 )); }
cleanup() { rm -rf "${work}"; }
trap cleanup EXIT
cleanup
mkdir -p "${work}/bin" "${work}/kube" "${work}/tmp" "${work}/out"

echo "## 1. syntax"
for script in verify.sh run.sh lib.sh toggle.sh compare.sh selftest/final-tip.sh selftest/fabricate-launcher.sh selftest/selftest.sh; do
    if bash -n "${p5}/${script}"; then pass "bash -n ${script}"; else fail "bash -n ${script}"; fi
done
for file in expect.env selftest/expect-9b972fccd.env selftest/expect-8f3f6bd99.env selftest/expect-final.env; do
    if ( set -e; source "${p5}/${file}"; [[ "${SEARCH_TIER_ORDER}" =~ ^(narrowest|widest)-first$ && "${SEARCH_WITH_PIPELINED}" =~ ^(yes|no)$ && "${SEARCH_OF_READY_JOB}" =~ ^(yes|no)$ && "${SEARCH_WITH_REQUESTLESS_ALLOCATED}" =~ ^(yes|no)$ ]] ); then pass "${file} sets the four expectations"; else fail "${file}"; fi
done

echo
echo "## 2. functions of lib.sh without a cluster"
cat > "${work}/bin/kubectl" <<'STUB'
#!/usr/bin/env bash
# Answers the question for the workers; everything else gets no answer.
case "$*" in
*"get nodes --no-headers -l"*) printf 'vc-015-p5-worker\nvc-015-p5-worker2\nvc-015-p5-worker3\nvc-015-p5-worker4\nvc-015-p5-worker5\nvc-015-p5-worker6\nvc-015-p5-worker7\nvc-015-p5-worker8\n' ;;
esac
exit 0
STUB
chmod +x "${work}/bin/kubectl"
parse() { KUBECONFIG="${work}/kube/none" "${real_kubectl}" annotate --local -f - selftest=1 -o json; }
log_line() { printf 'I1130 09:00:0%s.000000       1 %s:1] %s\n' "$1" "$2" "$3"; }
if ! (
    export PHASE=selftest VC015_KUBECONFIG_DIR="${work}/kube" TMPDIR="${work}/tmp"
    PATH="${work}/bin:${PATH}"
    here="${p5}"; out="${work}/out"; scheduler_tag=selftest; arguments='{}'; plugin_arguments='{}'
    # shellcheck source=../lib.sh
    source "${p5}/lib.sh"
    manifests="${work}/out/manifests"; mkdir -p "${manifests}"
    status=0
    check() { if [[ "$2" == "$3" ]]; then echo "ok: $1"; else echo "FAILED: $1"; echo "    expected: $3"; echo "    actual:   $2"; status=1; fi; }
    items() { jq -cs '[.[] | (.items // [.])[]]'; }

    manifest="$(job name=c01 mode=hard tier=1 pod=p:-:0:4:p pod=p:-:0:4:p | parse | items)"
    check "job c01: two pods of 4 slots that select pool p, no role" \
        "$(jq -c '[.[] | select(.kind == "Pod") | [.metadata.name, .metadata.labels.role, .spec.containers[0].resources.requests["vc015.volcano.sh/slot"], .spec.nodeSelector, .spec.schedulerName, .metadata.annotations["scheduling.k8s.io/group-name"]]]' <<<"${manifest}")" \
        '[["c01-p-0","none","4",{"vc015.volcano.sh/pool-p":"true"},"volcano","c01"],["c01-p-1","none","4",{"vc015.volcano.sh/pool-p":"true"},"volcano","c01"]]'
    check "job c01: the PodGroup needs two pods in a rack (hard, tier 1), queue default" \
        "$(jq -c '[.[] | select(.kind == "PodGroup") | [.spec.minMember, .spec.queue, .spec.networkTopology, (.spec.subGroupPolicy // "none"), (.spec.minResources // "none")]][0]' <<<"${manifest}")" \
        '[2,"default",{"highestTierAllowed":1,"mode":"hard"},"none","none"]'
    manifest="$(job id=k13 name=a-long-name policy=a-long-policy:1:2:2:k13w pod=a:k13w:0:9 pod=a:k13w:0:9 pod=b:k13w:1:9 pod=b:k13w:1:9 | parse | items)"
    check "job k13: the pods carry the id as label, the role of the policy and the index of their SubGroup; their names begin with the name" \
        "$(jq -c '[.[] | select(.kind == "Pod") | [.metadata.name, .metadata.labels["vc015/job"], .metadata.labels.role, .metadata.labels.index]]' <<<"${manifest}")" \
        '[["a-long-name-a-0","k13","k13w","0"],["a-long-name-a-1","k13","k13w","0"],["a-long-name-b-0","k13","k13w","1"],["a-long-name-b-1","k13","k13w","1"]]'
    check "job k13: one policy with a name of its own that selects by the role, SubGroups of two pods in a rack; no network topology of the job" \
        "$(jq -c '[.[] | select(.kind == "PodGroup") | [.metadata.name, .spec.subGroupPolicy[0].name, .spec.subGroupPolicy[0].labelSelector.matchLabels, .spec.subGroupPolicy[0].subGroupSize, .spec.subGroupPolicy[0].minSubGroups, .spec.subGroupPolicy[0].networkTopology, (.spec.networkTopology // "none")]][0]' <<<"${manifest}")" \
        '["a-long-name","a-long-policy",{"role":"k13w"},2,2,{"highestTierAllowed":1,"mode":"hard"},"none"]'
    manifest="$(job name=k11p prio=vc015-high minslots=8 policy=w:-:1:2 pod=a:w:0:4 pod=b:w:1:4 | parse | items)"
    check "job k11p: priority class, minResources, a policy without network topology" \
        "$(jq -c '[.[] | select(.kind == "PodGroup") | [.spec.priorityClassName, .spec.minResources, (.spec.subGroupPolicy[0].networkTopology // "none"), (.spec.networkTopology // "none")]][0]' <<<"${manifest}")" \
        '["vc015-high",{"vc015.volcano.sh/slot":"8"},"none","none"]'
    manifest="$(job name=vlow prio=vc015-low preemptable=1 stubborn=12 pod=v:-:0:8:v pod=v:-:0:8:v | parse | items)"
    check "job vlow: preemptable pods of low priority that ignore the termination signal for 12 s" \
        "$(jq -c '[.[] | select(.kind == "Pod") | [.metadata.annotations["volcano.sh/preemptable"], .spec.priorityClassName, .spec.terminationGracePeriodSeconds, (.spec.containers[0].command[2] | startswith("trap"))]] | unique' <<<"${manifest}")" \
        '[["true","vc015-low",12,true]]'
    manifest="$(job name=cbf mode=hard tier=1 pod=p:-:0:4:p pod=p:-:0:4:p pod=l:-:0:0:l | parse | items)"
    check "job cbf: two pods of 4 slots and a launcher without resource requests that selects pool l; the PodGroup needs all three" \
        "$(jq -c '[.[] | select(.kind == "Pod") | [.metadata.name, (.spec.containers[0].resources.requests // "none"), (.spec.containers[0].resources.limits // "none"), .spec.nodeSelector]] + [.[] | select(.kind == "PodGroup") | .spec.minMember]' <<<"${manifest}")" \
        '[["cbf-p-0",{"vc015.volcano.sh/slot":"4"},{"vc015.volcano.sh/slot":"4"},{"vc015.volcano.sh/pool-p":"true"}],["cbf-p-1",{"vc015.volcano.sh/slot":"4"},{"vc015.volcano.sh/slot":"4"},{"vc015.volcano.sh/pool-p":"true"}],["cbf-l-0","none","none",{"vc015.volcano.sh/pool-l":"true"}],3]'
    manifest="$(job name=c03 mode=hard tier=3 avoid=inference pod=p:-:0:4 pod=p:-:0:4 | parse | items)"
    check "job c03: hard in the region, required PodGroup anti-affinity at the zone tier" \
        "$(jq -c '[.[] | select(.kind == "PodGroup") | [.spec.networkTopology, .spec.topologyAffinity.podGroupAntiAffinity.required]][0]' <<<"${manifest}")" \
        '[{"highestTierAllowed":3,"mode":"hard"},[{"podGroupSelector":{"matchLabels":{"app":"inference"}},"topologyTier":2}]]'
    manifest="$(job name=c04 queue=team mode=hard tier=1 pod=p:-:0:4 pod=p:-:0:4 | parse | items)"
    check "job c04: queue team" "$(jq -r '.[] | select(.kind == "PodGroup") | .spec.queue' <<<"${manifest}")" team
    manifest="$(vcjob name=cvj replicas=2 slots=4 mode=hard tier=1 pool=p | parse)"
    check "vcjob cvj: one task of two pods of 4 slots that select pool p, the job hard in a rack" \
        "$(jq -c '[.spec.minAvailable, (.spec.tasks | length), .spec.tasks[0].name, .spec.tasks[0].replicas, .spec.networkTopology, .spec.tasks[0].template.spec.nodeSelector, .spec.tasks[0].template.spec.containers[0].resources.requests, .spec.tasks[0].template.metadata.labels]' <<<"${manifest}")" \
        '[2,1,"w",2,{"highestTierAllowed":1,"mode":"hard"},{"vc015.volcano.sh/pool-p":"true"},{"vc015.volcano.sh/slot":"4"},{"vc015/job":"cvj"}]'
    manifest="$(holder occupant-n4 n4 5 vc015/occupant | parse)"
    check "occupant: bound to the fourth worker by nodeName, 5 slots" "$(jq -c '[.spec.nodeName, .spec.containers[0].resources.requests, .metadata.labels, (.spec.schedulerName // "none")]' <<<"${manifest}")" \
        '["vc-015-p5-worker4",{"vc015.volcano.sh/slot":"5"},{"vc015/occupant":"true"},"none"]'

    conf() { parse | jq -r '.data["volcano-scheduler.conf"]'; }
    plugins() { conf | sed -n 's/^ *- name: //p' | paste -sd' ' -; }
    check "scheduler configuration: the plugins of the template" "$(render_conf '{"hyperNodeDecisionRecordEnable": true}' '{}' | plugins)" \
        "allocate priority gang predicates network-topology-aware group-topology-affinity"
    check "scheduler configuration: no placeholder is left" "$(render_conf '{}' '{}' | grep -c '__[A-Z_]*__' || true)" "0"
    check "scheduler configuration: the arguments of the allocate action and of group-topology-affinity" \
        "$(render_conf '{"hyperNodeDecisionRecordEnable": true}' '{"antiaffinity.usable-region.enable": true}' | conf | grep -c -e 'arguments: {"hyperNodeDecisionRecordEnable": true}' -e 'arguments: {"antiaffinity.usable-region.enable": true}')" "2"
    check "scheduler configuration: the actions by default" "$(render_conf '{}' '{}' | conf | sed -n 's/^actions: //p')" '"enqueue, allocate, backfill"'
    actions="enqueue, allocate, gangpreempt"
    check "scheduler configuration: other actions" "$(render_conf '{}' '{}' | conf | sed -n 's/^actions: //p')" '"enqueue, allocate, gangpreempt"'
    actions="enqueue, allocate, backfill"
    extra_plugin=nodegroup
    check "scheduler configuration: with the nodegroup plugin, last in the second tier, strict: false" \
        "$(render_conf '{}' '{}' | plugins) / $(render_conf '{}' '{}' | conf | awk '/^- plugins:/ { tier++ } /- name: nodegroup/ { print tier; getline; getline; print $1 $2 }' | paste -sd' ' -)" \
        "allocate priority gang predicates network-topology-aware group-topology-affinity nodegroup / 2 strict:false"
    extra_plugin=""

    # A scheduler log, written by hand: three sessions of two jobs.
    {
        log_line 0 allocate.go "Leftover line before the first session job=\"default/c14b\""
        for session in 1 2 3; do
            log_line "${session}" session.go "Open Session aaaa-${session} with <2> Job and <1> Queues. HyperNodesReadyToSchedule: true"
            log_line "${session}" allocate.go "\"Try to allocate resource for job with tie round\" job=\"default/c14a\" tieRound=${session}"
            log_line "${session}" allocate.go "\"Try to allocate resource for job in hyperNode\" job=\"default/c14a\" hyperNode=\"rack-$(( session % 2 ))\""
            log_line "${session}" allocate.go "\"Allocate job to hyperNode success\" job=\"default/c14a\" hyperNode=\"rack-$(( session % 2 ))\""
            log_line "${session}" decision_record.go "\"Selected hyperNode for job\" job=\"default/c14a\" hyperNode=\"rack-$(( session % 2 ))\" tier=\"rack\" rank=1 score=\"100\" candidates=2 verdicts=\"1 selected, 1 not evaluated\" trials=1"
            if (( session % 2 )); then summary="no placement found, rack: 2 failed verification"; else summary="no placement found, rack: 1 failed verification, 1 skipped by resources"; fi
            log_line "${session}" decision_record.go "\"No hyperNode found for job\" job=\"default/c14b\" search=\"${summary}\" candidates=2 trials=1"
        done
        log_line 4 session.go "Open Session aaaa-4 with <2> Job and <1> Queues. HyperNodesReadyToSchedule: true"
        log_line 4 allocate.go "Job <default/c14b> Queue <default> skip allocate, reason: suppressed by unschedulable-job cache"
        printf 'W1130 09:00:05.000000       1 allocate.go:238] Argument hyperNodeDecisionRecordEnable of action allocate is ignored: it needs hyperNodeRankVerifyEnable, which is off\n'
        printf 'W1130 09:00:05.000000       1 arguments.go:103] Could not parse argument: maybe for key hyperNodeDecisionRecordEnable to bool\n'
    } > "${work}/tmp/log"
    scheduler_log_file="${work}/tmp/log"
    check "sessions and marks" "$(sessions 0) $(mark) $(whole_sessions 0 "$(mark)")" "4 23 1 19"
    check "search_log: the job that waits" "$(search_log c14a 0 | paste -sd'|' -)" \
        "s1 round 1|s1 trial rack-1|s1 placed rack-1|s1 selected rack-1 tier=rack rank=1 candidates=2 trials=1 verdicts=1_selected,_1_not_evaluated|s2 round 2|s2 trial rack-0|s2 placed rack-0|s2 selected rack-0 tier=rack rank=1 candidates=2 trials=1 verdicts=1_selected,_1_not_evaluated|s3 round 3|s3 trial rack-1|s3 placed rack-1|s3 selected rack-1 tier=rack rank=1 candidates=2 trials=1 verdicts=1_selected,_1_not_evaluated"
    check "search_log: the job behind it; what was logged before the first session is left out" "$(search_log c14b 0 | paste -sd'|' -)" \
        "s1 none no placement found, rack: 2 failed verification|s2 none no placement found, rack: 1 failed verification, 1 skipped by resources|s3 none no placement found, rack: 2 failed verification|s4 skipped"
    check "the lines of the record and the warnings are counted" "$(count_lines "${selected_line}") $(count_lines "${not_found_line}") $(count_lines "${ignored_line}") $(count_lines "${unparsed_line}")" "3 3 1 1"
    check "log_kinds: file and message, without what differs from line to line" "$(log_kinds < "${work}/tmp/log" | paste -sd'|' -)" \
        '3 allocate.go: "Allocate job to hyperNode success"|3 allocate.go: "Try to allocate resource for job in hyperNode"|3 allocate.go: "Try to allocate resource for job with tie round"|1 allocate.go: Argument hyperNodeDecisionRecordEnable of action allocate|1 allocate.go: Job <> Queue <> skip|1 allocate.go: Leftover line before the first|1 arguments.go: Could not parse argument: maybe|3 decision_record.go: "No hyperNode found for job"|3 decision_record.go: "Selected hyperNode for job"|4 session.go: Open Session X with <>'

    message='2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 6/8 hyperNodes available: tier-4 0/1 (1 networkTopology); region 0/1 (1 networkTopology); zone 2/2; rack 4/4'
    check "search_of: a summary before the part Node:" "$(search_of <<<"${message}; Search: no placement found, rack: 2 failed verification, 2 skipped by resources; zone: 1 failed verification, 1 skipped by resources; Node: csg-a-0: In hyperNode rack-3: 0/2 nodes are unavailable: 2 node(s) had untolerated taint(s).")" \
        "no placement found, rack: 2 failed verification, 2 skipped by resources; zone: 1 failed verification, 1 skipped by resources"
    check "search_of: a summary at the end of the message" "$(search_of <<<"${message}; subJob default/c00: 0/8 hyperNodes available (minResource: cpu 0.00): rack 0/4 (4 minResource); Search: no placement exists, rack: 4 skipped by resources")" \
        "no placement exists, rack: 4 skipped by resources"
    check "search_of: no summary" "$(search_of <<<"${message}; Node: c01-p-0: In hyperNode rack-3: 0/2 nodes are unavailable.")" "none"
    check "encoded" "$(echo "no placement exists, no hyperNode is available" | encoded)" "no_placement_exists,_no_hyperNode_is_available"
    exit "${status}"
); then failures=$(( failures + 1 )); fi

echo
echo "## 3. compare.sh on the results of a complete run on 9b972fccd"
if [[ ! -s "${model}/plan.txt" ]]; then
    fail "no model: ${model} holds no results of a complete run"
else
    compare() {
        # compare <results> <expectations>: the last line of compare.sh and its exit status.
        local output status=0
        output="$(RESULTS="$1" EXPECT_ENV="$2" "${p5}/compare.sh" 2>&1)" || status=$?
        echo "${output}" > "${work}/compare.txt"
        echo "${status} $(tail -n 1 <<<"${output}")"
    }
    expect_result() {
        # expect_result <description> <actual> <pattern>
        if [[ "$2" =~ $3 ]]; then pass "$1: $2 ($(grep -c '^ok: ' "${work}/compare.txt") checks ok)"; else fail "$1: $2"; grep '^NOT AS EXPECTED' "${work}/compare.txt" | cut -c1-300 | sed -n '1,12s/^/    /p'; fi
    }
    expect_result "the model with the expectations of 9b972fccd" "$(compare "${model}" "${p5}/selftest/expect-9b972fccd.env")" '^0 RESULT: everything is as expected$'
    cp -r "${model}" "${work}/complete"
    "${self}/fabricate-launcher.sh" "${work}/complete"
    expect_result "the model with records of the scenario launcher added by hand" "$(compare "${work}/complete" "${p5}/selftest/expect-9b972fccd.env")" '^0 RESULT: everything is as expected$'
    cp "${work}/compare.txt" "${self}/compare-model.example.txt"
    model="${work}/complete"

    echo
    echo "## 4. compare.sh on the results rewritten as the final tip is expected to report them"
    cp -r "${model}" "${work}/final"
    "${self}/final-tip.sh" "${work}/final"
    expect_result "rewritten, with the expectations of the final tip" "$(compare "${work}/final" "${self}/expect-final.env")" '^0 RESULT: everything is as expected$'
    expect_result "rewritten, with the expectations of 9b972fccd: deviations" "$(compare "${work}/final" "${p5}/selftest/expect-9b972fccd.env")" '^1 RESULT: [0-9]+ deviations$'
    expect_result "the model, with the expectations of the final tip: deviations" "$(compare "${model}" "${self}/expect-final.env")" '^1 RESULT: [0-9]+ deviations$'
    expect_result "rewritten, with the expectations of 8f3f6bd99: deviations (the job with the launcher reports a summary)" "$(compare "${work}/final" "${self}/expect-8f3f6bd99.env")" '^1 RESULT: [0-9]+ deviations$'
    grep '^NOT AS EXPECTED' "${work}/compare.txt" | grep -vq 'cbf' && fail "the deviations with the expectations of 8f3f6bd99 are not only those of cbf" || pass "these deviations are those of cbf only ($(grep -c '^NOT AS EXPECTED' "${work}/compare.txt"))"
    cp -r "${self}/model" "${work}/hidden"
    "${self}/fabricate-launcher.sh" "${work}/hidden" hidden
    "${self}/final-tip.sh" "${work}/hidden"
    expect_result "rewritten with the summary of the job with the launcher hidden, with the expectations of 8f3f6bd99" "$(compare "${work}/hidden" "${self}/expect-8f3f6bd99.env")" '^0 RESULT: everything is as expected$'
    expect_result "the same, with the expectations of the final tip: deviations" "$(compare "${work}/hidden" "${self}/expect-final.env")" '^1 RESULT: [0-9]+ deviations$'

    if [[ "${SELFTEST_CHANGES:-1}" != 0 ]]; then
        echo
        echo "## 5. single records changed: every change must be reported"
        # The changes are tried SELFTEST_JOBS at a time (6), each in a copy of its own.
        jobs_limit="${SELFTEST_JOBS:-6}"; number=0
        change() {
            # change <number> <description> <file> <sed expression> <pattern of a line "NOT AS EXPECTED">
            local n="$1" description="$2" file="$3" expression="$4" pattern="$5" copy="${work}/changed-$1" output="${work}/compare-$1.txt" result status=0
            cp -r "${model}" "${copy}"
            if [[ ! -e "${copy}/${file}" ]]; then echo "FAILED: ${description}: the model has no ${file}"; rm -rf "${copy}"; return 0; fi
            sed -E -i "${expression}" "${copy}/${file}"
            if cmp -s "${model}/${file}" "${copy}/${file}"; then echo "FAILED: ${description}: the change changed nothing in ${file}"; rm -rf "${copy}"; return 0; fi
            RESULTS="${copy}" EXPECT_ENV="${p5}/selftest/expect-9b972fccd.env" "${p5}/compare.sh" > "${output}" 2>&1 || status=$?
            result="${status} $(tail -n 1 "${output}")"
            if [[ "${result}" =~ ^1\ RESULT:\ [0-9]+\ deviations$ ]] && grep '^NOT AS EXPECTED' "${output}" | grep -qE -e "${pattern}"; then
                echo "ok: ${description}: reported ($(grep -c '^NOT AS EXPECTED' "${output}") deviations)"
            else
                echo "FAILED: ${description}: not reported (${result})"; grep '^NOT AS EXPECTED' "${output}" | cut -c1-200 | sed -n '1,4s/^/    /p'
            fi
            rm -rf "${copy}" "${output}"
        }
        changed() {
            number=$(( number + 1 ))
            while (( $(jobs -rp | wc -l) >= jobs_limit )); do wait -n || true; done
            change "${number}" "$@" > "${work}/result-$(printf '%03d' "${number}").txt" 2>&1 &
        }
        changed "a scenario left no record" on/region.txt '1,$d' 'on: no record of region'
        changed "the binary in the pod is not that of the image" on-fit/environment.txt '0,/^sha256 of \/vc-scheduler in the pod: /s/(in the pod: +)[0-9a-f]{4}/\1ffff/' 'on-fit: .*wrong:.* sha256'
        changed "a scheduler pod was restarted" off/instance-1.txt 's/^(scheduler at the end: .*) restarts=0 /\1 restarts=1 /' 'off: .*pod-at-the-end-of-instance-1'
        changed "the options the scheduler logged" on-all/environment.txt 's/subJobOrderRetry=true/subJobOrderRetry=false/' 'on-all: .*wrong:.* options'
        changed "the argument alone: no warning" alone/instance-1.txt "s/^(log lines 'Argument .* is ignored'): 1/\1: 0/" 'alone: the warning that the argument is ignored'
        changed "a warning that the argument is ignored where it is in effect" on-fit/instance-1.txt "s/^(log lines 'Argument .* is ignored'): 0/\1: 1/" 'on-fit: no warning that the argument is ignored'
        changed "the summary of c01" on-fit/pending.txt '/^c01 /s/search=no_placement_found,_rack:_2_failed/search=no_placement_found,_rack:_1_failed/' 'on-fit: c01 reports'
        changed "the summary of cfit without the fit bound" on/pending.txt '/^cfit /s/search=no_placement_found/search=no_placement_exists/' 'on: cfit reports'
        changed "a summary without the argument" off/pending.txt '/^c00 /s/search=none/search=no_placement_exists,_rack:_4_skipped_by_resources/' 'off: c00 reports'
        changed "a summary the scheduler logged in one session" on-fit/pending.txt '/^c10 /s/log-summaries=([0-9]+)x/log-summaries=1xno_placement_found,_rack:_1_failed_verification|\1x/' 'on-fit: the scheduler logged'
        changed "the summary of c03 with the usable region" on-all/region.txt 's/;_region:_1_skipped_by_resources//' 'on-all: c03 reports'
        changed "the summary of c04 with the queue node filter" on-all/queue.txt 's/search=no_placement_exists,_rack:_3_/search=no_placement_exists,_rack:_2_/' 'on-all: c04 reports'
        changed "the summary of c07b" on/wait.txt '/^c07b /s/search=no_placement_exists/search=no_placement_found/' 'on: c07b reports'
        changed "a job that waits reports a summary" on-fit/wait.txt '/^c07a /s/search=none/search=no_placement_found,_rack:_1_failed_verification/' 'on-fit: c07a reports'
        changed "the part in a pod condition" on-fit/pending-reported.txt '0,/^\{"pod":"c01-p-0".*"message":"/s/("pod":"c01-p-0".*"message":"[^"]*)"/\1; Search: no placement found, rack: 4 failed verification"/' 'on-fit: no pod condition and no pod event holds the part'
        changed "the part in a condition without the argument" before/pending-reported.txt '0,/"type":"Unschedulable".*rack 4\/4; Node/s/rack 4\/4; Node/rack 4\/4; Search: no placement found, rack: 4 failed verification; Node/' 'before: no condition and no event holds the part'
        changed "counts that do not add up" on/pending-reported.txt '0,/Search: no placement found, rack: 2 failed verification, 2 skipped/s/Search: no placement found, rack: 2 failed verification, 2 skipped/Search: no placement found, rack: 2 failed verification, 1 skipped/' 'on: counts that do not add up'
        changed "the rest of a message differs from the scheduler before P5" on-fit/pending-reported.txt '0,/untolerated taint\(s\)/s/untolerated taint\(s\)/untolerated taints/' 'on-fit without "Search:" differs from before: pending: conditions'
        changed "an event differs from the scheduler before P5" on/pending-events.txt '0,/"kind":"Pod","name":"c00-p-0"/s/hyperNodes available/HyperNodes available/' 'on without "Search:" differs from before-rank: pending: events'
        changed "off: a condition differs from before" off/pending-reported.txt '0,/"pod":"cfit-p-1"/s/"reason":"Unschedulable"/"reason":"Schedulable"/' 'off without "Search:" differs from before: pending: conditions'
        changed "base-key: a condition differs from base" base-key/pending-reported.txt '0,/"pod":"c10-p-1"/s/"reason":"Unschedulable"/"reason":"Schedulable"/' 'base-key without "Search:" differs from base: pending: conditions'
        changed "the event of the PodGroup does not hold the message" on-fit/pending.txt '/^k13 /s/event-of-the-message=yes/event-of-the-message=no/' 'on-fit: no Unschedulable event with the message of the condition for: k13'
        changed "the message of k13 is short" on-fit/pending.txt '/^k13 /s/message-bytes=[0-9]+/message-bytes=700/' 'on-fit: bytes of the message of k13'
        changed "the event of the Volcano Job has no summary" on/pending-vcjob.txt 's/with-the-summary=[0-9]+/with-the-summary=0/' 'on: PodGroupPending events of the Volcano Job with the part'
        changed "the event of the Volcano Job has a summary without the argument" off/pending-vcjob.txt 's/with-the-summary=0/with-the-summary=1/' 'off: PodGroupPending events of the Volcano Job with the part'
        changed "a PodGroup is written in an unchanged cluster" on-fit/pending-writes.txt '/^csg /s/podgroup-writes-in-the-window=0/podgroup-writes-in-the-window=3/' 'on-fit: written in an unchanged cluster: csg'
        changed "a pod is written in an unchanged cluster" on-random/pending-writes.txt '/^c00 /s/pod-writes-in-the-window=0/pod-writes-in-the-window=1/' 'on-random: written in an unchanged cluster: c00'
        changed "a resourceVersion changed in an unchanged cluster" on-all/pending-writes.txt '/^k13 /s/(resource-versions-after=)[0-9]/\19/' 'on-all: metadata.resourceVersion changed in an unchanged cluster: k13'
        changed "too few sessions observed" on/pending-writes.txt 's/ sessions=[0-9]+ / sessions=12 /' 'on: sessions observed'
        changed "more PodGroup writes since the creation than before P5" on-fit/pending-writes.txt '/^c01 /s/podgroup-writes=1 /podgroup-writes=4 /' 'on-fit differs from before: PodGroup/pod writes since the creation: c01'
        changed "two event objects for one PodGroup" on/pending.txt '/^c00 /s|unschedulable-events=1/|unschedulable-events=2/|' 'on: Unschedulable events of the PodGroups, objects/count: c00'
        changed "K4: the PodGroup of c01 is not written with the argument" on-fit/pending-k4.txt '/^c01 /s/podgroup-writes=1/podgroup-writes=0/' 'on-fit: c01: the PodGroup is written once'
        changed "K4: a pod of c01 is written" on/pending-k4.txt '/^c01 /s/pod-writes=0/pod-writes=2/' 'on: c01: no pod is written'
        changed "K4: the PodGroup of c01 is written without the argument" before/pending-k4.txt '/^c01 /s/podgroup-writes=0/podgroup-writes=1/' 'before: c01: neither the PodGroup nor a pod is written'
        changed "K4: a PodGroup whose summary did not change is written more often" on-fit/pending-k4.txt '/^c00 /s/podgroup-writes=0/podgroup-writes=1/' 'on-fit: c00: 1 PodGroup writes more than in before'
        changed "K12: a PodGroup is written after the restart" on-fit/restart.txt '/^c10 /s/podgroup-writes=0/podgroup-writes=2/' 'on-fit differs from before: PodGroup/pod writes after the restart: c10'
        changed "K15: the PodGroup of the job behind is written without the argument" before/wait-c14.txt '/^c14b /s/podgroup-writes-in-the-window=0/podgroup-writes-in-the-window=6/' 'before: the PodGroup of c14b is not written'
        changed "K15: the PodGroup of the job behind is not written with the argument" on-fit/wait-c14.txt '/^c14b /s/podgroup-writes-in-the-window=[0-9]+/podgroup-writes-in-the-window=0/' 'on-fit: the PodGroup of c14b is written 0 times'
        changed "K15: the job that waits does not change its rack" on/wait-c14.txt 's/changes-of-rack=[0-9]+/changes-of-rack=0/' 'on: c14a did not change the rack'
        changed "K15: the job behind is searched first" on-fit/wait-c14.txt '/^c14b /s/sessions-with-c14a-first=[0-9]+/sessions-with-c14a-first=3/' 'on-fit: c14a is searched before c14b'
        changed "K15: a pod of the job behind is written" on-random/wait-c14.txt '/^c14b /s/pod-writes-in-the-window=0/pod-writes-in-the-window=4/' 'on-random: no pod of c14b is written'
        changed "K15: the PodGroup of the job behind is written with the cache" on-cache/wait-c14.txt '/^c14b /s/podgroup-writes-in-the-window=0/podgroup-writes-in-the-window=7/' 'on-cache: the PodGroup of c14b is not written'
        changed "K6: the event of the ready job is recorded three times" on-fit/elastic-c06.txt 's/their-count=1/their-count=3/' 'on-fit: one Unschedulable event of the PodGroup that says'
        changed "K6: the event of the ready job has no summary" on/elastic-c06.txt 's/search-of-the-ready-job=[^ ]*/search-of-the-ready-job=none/' 'on: that event carries the summary'
        changed "K6: the ready job has an Unschedulable condition" on-fit/elastic.txt 's/unschedulable-condition=no/unschedulable-condition=yes/' 'on-fit: the PodGroup has no Unschedulable condition'
        changed "a placed job on another node" on/placed.txt '/^rhard /s/on=s-0=n1/on=s-0=n5/' 'on differs from before: nodes of the placed jobs'
        changed "a placed job without its line" on-fit/placed.txt '/^rplain /s/selected-lines=1/selected-lines=0/' 'on-fit: one line "Selected hyperNode for job"'
        changed "a line of the record without the argument" off/placed.txt '/^rsoft /s/selected-lines=0/selected-lines=1/' 'off: no line of the record'
        changed "series of the record without the argument" off/instance-1.txt 's/^series of the record at the end: 0/series of the record at the end: 94/' 'off: no series of the record at the end'
        changed "series of the record before the first search" on-fit/instance-1.txt 's/^series of the record at the start: 0 /series of the record at the start: 12 /' 'on-fit: no series of the record before the first search'
        changed "a label that names a job" on/instance-1.txt 's/^labels of the series of the record: le,result,unit/labels of the series of the record: job,le,result,unit/' 'on: the labels of their series'
        changed "the counter of the decisions and the log disagree" on-v3/instance-1.txt 's/^(log lines of the record: selected=)[0-9]+/\199/' 'on-v3: the counter of the decisions and the log disagree'
        changed "a table of the record at verbosity 3" on-v3/instance-1.txt 's/^(log lines of the record: .* job-tables=)0/\17/' 'on-v3 \(-v=3\): the lines of the record'
        changed "a metric family more without the argument" off/families-1.txt '$a volcano_hypernode_search_trials histogram' 'off differs from before: metric families'
        changed "a kind of log line more without the argument" off/log-kinds-1.txt '$a 3 allocate.go: "Something new"' 'off differs from before: kinds of log lines'
        changed "more log lines per session without the argument" off/pending-window.txt 's/log-lines-per-session=[0-9.]+/log-lines-per-session=9999.0/' 'off = before \(-v=4\): log lines per session'
        changed "K11: no message with Pipelined tasks was seen" preempt/preempt.txt '/^k11g /s/messages-with-pipelined=[0-9]+/messages-with-pipelined=0/' 'preempt: k11g: messages of its PodGroup that count Pipelined tasks'
        changed "K11: no summary next to Pipelined tasks (expected at 9b972fccd)" preempt/preempt.txt '/^k11g /s/messages-with-pipelined-and-search=[0-9]+/messages-with-pipelined-and-search=0/' 'preempt: k11g: messages that count Pipelined tasks and hold the part'
        changed "K11: a summary without the argument" preempt-before/preempt.txt '/^k11p /s/messages-with-search=0/messages-with-search=1/' 'preempt-before: k11p: messages with the part'
        changed "K11: the preemptor does not run" preempt/preempt.txt '/^k11p /s|running=2/2|running=0/2|' 'preempt: k11p runs with both pods'
        changed "launcher: no summary although the argument is in effect" on-fit/launcher.txt 's/ search=no_placement[^ ]*/ search=none/' 'on-fit: the PodGroup of cbf reports the summary although the launcher is Allocated'
        changed "launcher: a summary without the argument" before/launcher.txt 's/ search=none/ search=no_placement_found,_rack:_3_failed_verification,_1_skipped_by_resources/' 'before: cbf reports no summary'
        changed "launcher: the scheduler logged another summary" on/launcher.txt 's/log-summaries=11x/log-summaries=3xno_placement_exists,_rack:_4_skipped_by_resources|8x/' 'on: the allocate action found no HyperNode for cbf and logged its summary'
        changed "launcher: the message counts no Allocated task" on/launcher-state.txt 's/allocated-in-the-message=1/allocated-in-the-message=0/' 'on: the message of the PodGroup counts an Allocated task'
        changed "launcher: backfill gave the launcher a node in two sessions only" on-all/launcher-state.txt 's/backfill-gave-the-launcher-a-node=11/backfill-gave-the-launcher-a-node=2/' 'on-all: the backfill action gave the launcher a node'
        changed "launcher: the launcher runs" on-random/launcher-state.txt 's/launcher-phase=Pending launcher-node=-/launcher-phase=Running launcher-node=n5/' 'on-random: no pod of cbf runs'
        changed "launcher: the PodGroup is written more often than before P5" on-fit/launcher-state.txt 's/podgroup-writes-in-the-window=0/podgroup-writes-in-the-window=3/' 'on-fit = before: writes of the PodGroup and of the pods of cbf'
        changed "launcher: a pod reports another text than before P5" on-fit/launcher-reported.txt 's/can possibly be assigned to <n5>/can possibly be assigned to <n6>/' 'on-fit without "Search:" differs from before: launcher: conditions'
        changed "toggle: another scheduler pod in step 3" toggle/toggle.txt '/^step=3 /s/uid=[0-9a-f]{4}/uid=ffff/' 'toggle: step 3: the scheduler pod of step 1'
        changed "toggle: the summary stays after the argument is removed" toggle/toggle.txt '/^step=2 /s/(tp1: [^|]* search=)none/\1no_placement_found,_rack:_2_failed_verification,_2_skipped_by_resources/' 'toggle: step 2: the summary of tp1'
        changed "toggle: a PodGroup is written twice when the argument is removed" toggle/toggle.txt '/^step=2 /s/(tp2: [^|]* podgroup-writes=)1/\12/' 'toggle: step 2: the PodGroup of tp2 is written once'
        changed "toggle: the PodGroup that runs loses its condition" toggle/toggle.txt '/^step=4 /s/(tsch: [^|]* search=)[^ ]*/\1none/' 'toggle: step 4: the PodGroup of tsch, which runs, keeps'
        changed "toggle: no warning for a value that is no boolean" toggle/toggle.txt '/^step=4 /s/unparsed-warnings=[0-9]+/unparsed-warnings=0/' 'toggle: step 4: "Could not parse argument"'
        changed "toggle: a warning of the scheduler before P5 names the key" toggle/toggle.txt '/^step=6 /s/warnings-and-errors-with-the-key=0/warnings-and-errors-with-the-key=2/' 'toggle: step 6: no warning and no error line names the key'
        changed "toggle: an error line of the unmodified scheduler" toggle/toggle.txt '/^step=7 /s/error-lines=0/error-lines=1/' 'toggle: step 7: no warning and no error line names the key'
        changed "toggle: the counters move while the argument is off" toggle/toggle.txt '/^step=2 /s/decisions-6s-later=job\/no_placement=[0-9]+/decisions-6s-later=job\/no_placement=999999/' 'toggle: step 2: the series of the record stay'
        wait
        cat "${work}"/result-*.txt
        failures=$(( failures + $(cat "${work}"/result-*.txt | grep -c '^FAILED' || true) ))
        echo "changes tried: ${number}"
    fi
fi

echo
if [[ "${failures}" == 0 ]]; then echo "SELFTEST: everything is as expected"; else echo "SELFTEST: ${failures} failures"; fi
[[ "${failures}" == 0 ]]
