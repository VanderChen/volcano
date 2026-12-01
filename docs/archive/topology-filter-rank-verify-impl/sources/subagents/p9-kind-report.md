<!-- 子代理 p9-kind-verifier 的报告，逐字保存。 -->
# Kind verification of P9 (retry with other orders of the SubGroups) — task 015

This report has two parts, one per complete run of `kind/p9/verify.sh`.

- **Part 1** — P9a `d942869d7` and P9c `079edaa8e`, the run of 2026-11-30 08:46–09:55 UTC, accepted by the coordinator
  as the Kind evidence of P9a and P9c at those commits. Its results were in `kind/p9/results-p9/` when Part 1 was
  written and are kept in `kind/p9/results-p9-accepted-d942869d7-079edaa8e/` (472 files, compared by sha256); the
  paths in Part 1 name that directory. The scripts that made it are in `kind/p9/selftest/before-p9b/`.
- **Part 2** — the final commits P9a `188a426f9`, P9c `c3bef561a` and **P9b `e39182339`**, the run of 2026-11-30
  16:29–18:01 UTC with the scripts extended for P9b. Results in `kind/p9/results-p9/`.
  **Verdict: `RESULT: everything is as expected`** (786 checks) after one correction of `compare.sh` made after the
  run; the comparison the run itself made has one deviation, a defect of `compare.sh` (Part 2 says how to check).
  The finding to read first: with kinds (P9b) a job stays pending that P9a and P9c place (`skip`, Part 2, B1).

# Part 1 — P9a `d942869d7`, P9c `079edaa8e`

Verified commits: **P9a `d942869d7`** (`feat/015-topology-filter-rank-verify-impl-p9a-order-retry`, 5 commits on P8
`1a520955f`) and **P9c `079edaa8e`** (`feat/015-topology-filter-rank-verify-impl-p9c-retry-prechecks`, 3 commits on
P9a), against the unmodified scheduler `2006640ed881e632119eedb9d3fac82819402301`. P9b is not covered in this part.

**These are not the commits my brief named.** The brief gave P9a `21618f104` and said to take P9c only if it was
committed and gated. While I wrote the scripts, the code review of `21618f104` led to fixes; the implementer rebuilt
P9a as `d942869d7` and P9c on it as `079edaa8e`, and wrote in `evidence/p9/progress.md` ("TIPS FOR THE COORDINATOR
(06:53 UTC) — code final, both gated") that these are the final tips. I ran on those; I checked before the run that the
branches still pointed at them. `21618f104` was exercised only while the scripts were developed (see "Not done").

## Result

`kind/p9/results-p9-accepted-d942869d7-079edaa8e/compare.txt` ends with

```
RESULT: everything is as expected
```

456 checks ok, 0 deviations, `verify.sh` exit status 0, from one complete run (08:46:55–09:55:12 UTC, 68 minutes) made
after the last script change. With `subJobOrderRetryEnable` the jobs that need another order of their SubGroups run;
without it — the unmodified scheduler, the unmodified scheduler given the argument, and P9a and P9c without the
argument — every scenario ends as with the unmodified scheduler and nothing of the retry is logged or counted.

| Scenario (design case) | Result |
| --- | --- |
| K4 — the example of design §2.3 | pass: Pending without the argument, Running with it (y on n1, x on n2); one retry in the zone, `endReason="succeeded"` |
| K34 — design §4.5.4 | pass: Pending / Running after one retry |
| K37, K38 — a promoted SubGroup is blocked again and moves forward | pass: 3 retries in the zone, in exactly the orders the design describes |
| K36 — the promoted set grows (Volcano Job, 6 racks) | pass: Running after **4** retries; the design has 3, with SubGroups of the same kind (P9b). The 10-rack variant was not done |
| K35 — placement in the middle tier although the region has one too | pass: placed in `zone-1` after 3 retries, not in `region-1`, where one retry would do |
| K23 — narrow candidates, the solution is in the widest | pass: at most 1 retry in a narrower candidate; P9c leaves two of them out (`capacity_short`) |
| K5 — a job that fits nowhere, 20 sessions, twice | pass: conditions, pod messages and events identical to the argument off; 0 writes of the PodGroup, 0 of the pods; retries ≤ step bound in every session |
| K24 — elastic jobs that the search makes ready | pass: 2 pods run, not one log line of the retry |
| K32 — 24 SubGroups, pending (trend only) | valid: 3 candidates tried again in every session, 8 retries each, bound 24. Allocate action ×9.7 with the argument alone, ×5.3 with every argument, ×10.3 with P9c |
| K33 — cache, a filler is deleted | pass: Running in the 2nd session after the deletion with the argument; still Pending without it |
| K39 — cache, a job that was tried again | pass: tried again in all 11 sessions, never left out by the cache (without the argument: left out in all 11) |
| k33c — cache, a job the prechecks leave out (added by me) | pass: P9c caches the job, and the release wakes it (Running in the 2nd session). Without the argument it waits 103 s |
| Jobs the search places (5 kinds) | pass: same nodes in all 8 configurations, no log line of the retry |
| Claim that binds on first use, in a job the retry places | pass: bound on n2, the node of the trial that is kept |
| Usable region together with the retry | pass: Running only with both |
| Pods created again (Volcano Job); argument switched by the ConfigMap only | pass: same scheduler pod, 0 restarts; the argument is read 28–62 s after the change |

Observations that are not deviations from what the implementer documents (details under "Observations"):

- **O1** Cost on the failure path. A pending job of 24 SubGroups (K32) makes the allocate action take 404 ms instead of
  42 ms in every session with the argument alone (task attempts ×9.0). P9c does not change that for this job.
- **O2** Without the argument the job of k33c stays in the unschedulable job cache for 103 s after the pod that blocks
  it is deleted (the cache's time limit). With P9a it is never cached; with P9c it is cached and woken at once.
- **O3** Number of retries against the design: K36 needs 4 where the design has 3; in K4 `rack-1` is tried again once
  under P9a and ends with `step_bound`, where the design expects it not to be tried again — P9c makes it so.
- **O4** Documentation: the user guide says the search does not try candidates "whose total resources are below the
  `minResources` of the PodGroup". What I saw compared is the free resources.
- **O5** `subJobOrderRetryEnable` given to the unmodified scheduler is ignored silently, as expected.

## Environment

| Item | Value |
| --- | --- |
| Cluster | `vc-015-p9` (Kind v0.33.0, node image `kindest/node:v1.37.0`), created and deleted by the run |
| Kubernetes | v1.37.0 |
| Architecture | amd64 (host x86_64; the scheduler images are built for it) |
| Nodes | 9: one control-plane node and 8 workers |
| Volcano | chart of the P9a worktree; controller and webhook `2006640ed…`; scheduler log level 4, schedule period 1 s |
| Scheduler configuration | `kind/p9/scheduler-conf.tmpl.yaml`: actions `enqueue, allocate, backfill`; plugins `priority`, `gang` / `predicates`, `network-topology-aware` (binpack on the slot resource), `group-topology-affinity` |
| Capacity | extended resource `vc015.volcano.sh/slot`, 16 per worker (patched into the node status). Pods bound by `nodeName` ("occupants") leave free what a scenario needs: "free 1=4 2=5" is 4 free slots on n1, 5 on n2, none elsewhere |
| Workload image | `busybox:1.36` |
| Kubeconfig, temporary files | `<workspace>/.015-p9-kind-scratch/` (`VC015_SCRATCH`), not `/tmp` and not `~/.kube/config`: my harness forbids writing under `/tmp`. The detached worktrees the images were built from were there too, not under `/tmp` as the brief's example had it |

The workers are n1 … n8 in the results. Three topologies (`kind/p9/manifests/topology-*.yaml`):

- **main**: `region-1` (tier 3) > `zone-1`, `zone-2` (tier 2) > `rack-1` … `rack-8` (tier 1), one node per rack;
  `zone-1` has racks 1–6, `zone-2` racks 7–8.
- **pair** (K39): `zone-1` > `rack-1` > n1 and n2.
- **hb** (usable region): `region-1` > `zone-a` … `zone-d` > two racks of one node each.

Pods select nodes by labels that stay for the whole run ("pools"): pool a = n1, pool b = n2, pool ab = n1 and n2,
pool zb = n3 and n4. A SubGroup that may choose takes the rack with the fewest free slots that holds it (binpack).
Where two racks are equal (K23: x on n7 or n8; K36: which rack each narrow SubGroup takes) the checks accept either,
because only `on-all` has `deterministicTieBreakEnable`; whether a job is placed does not depend on such a choice in
any scenario. Jobs are a `PodGroup` plus bare pods that name it; K36, `redo` and the pending job of
`toggle` are Volcano Jobs (`partitionPolicy`), whose controller creates the pods.

## Configurations

Every configuration runs in scheduler pods of its own (one per topology and cache setting; the scheduler is restarted
between them and its log is followed from its start). For every pod `results-p9-accepted-d942869d7-079edaa8e/<label>/environment.txt` has the pod
name and UID, the image, the arguments, the configuration as mounted, and the sha256 of `/vc-scheduler` in the pod and
in the local image; `instance-<n>.txt` has the restart count at its end and the counters. All restart counts are 0.

| Label | Scheduler image | Commit | sha256 of `/vc-scheduler` in the pod (= local image) | allocate arguments | Search options the scheduler logged |
| --- | --- | --- | --- | --- | --- |
| base | `volcanosh/vc-scheduler:2006640ed881e632119eedb9d3fac82819402301` | `2006640ed` | `4db23e3c…6863a19f` | `{}` | none |
| base-key | same | same | same | `{"subJobOrderRetryEnable": true}` | none |
| off | `volcanosh/vc-scheduler:dev-015-p9` | `d942869d7` | `dc4d7f2e…9257685d` | `{}` | none |
| on | same | same | same | `{"subJobOrderRetryEnable": true}` | `… subJobOrderRetry=true`, the five others `false` |
| on-all | same | same | same | the retry, `deterministicTieBreakEnable`, `hyperNodeRankVerifyEnable`, `hyperNodeFitBoundEnable`, `subGroupJobRankVerifyEnable`, `hyperNodeQueueNodeFilterEnable`; plugin argument `antiaffinity.usable-region.enable` | all six `true` |
| toggle | same | same | same | changed through the ConfigMap | see "Switch by the ConfigMap" |
| p9c-off | `volcanosh/vc-scheduler:dev-015-p9-p9c` | `079edaa8e` | `35c93dd9…1430fde3` | `{}` | none |
| p9c-on | same | same | same | `{"subJobOrderRetryEnable": true}` | as on |
| p9c-on-all | same | same | same | as on-all | as on-all |

The search options are logged when one is on (and when they change), so "none" is what a scheduler without an option
logs. Full sha256 of `/vc-scheduler`, the same in the pod and in the local image for every scheduler pod: base
`4db23e3cdc01c0bcb715439ffe071759e09f78a90c5f931558a948996863a19f`, P9a
`dc4d7f2e538182d51272dcfe34a7ac52bc5c477a08615c8d60fb4f9d9257685d`, P9c
`35c93dd9c2dd156787e9efd7b13d63fdd3fd45c65df45dab8040ee691430fde3`. Local image
IDs: `dev-015-p9` `sha256:b7632d89…`, `dev-015-p9-p9c` `sha256:036e5411…`, base `sha256:c3b33f14…`
(`results-p9-accepted-d942869d7-079edaa8e/cluster-up.log`). Scheduler pods per configuration: base 2, base-key 1, off 4, on 4, on-all 3, toggle 1,
p9c-off 1, p9c-on 4, p9c-on-all 3.

Which scenarios ran where (`results-p9-accepted-d942869d7-079edaa8e/plan.txt`): base — all but k32, redo and the cache scenarios; base-key — k4, k5,
k24, regress; off — all but redo; on, p9c-on — all; on-all — all but the cache scenarios; p9c-off — k4, k5, k23, k24,
regress; p9c-on-all — as on-all without k24, redo, k32. K4 and K5 ran twice per configuration, pvc twice, the rest once.

## Scenarios and results

Pods running / pods of the job; "by H after n retries" where the retry placed the job, with the candidate HyperNode that
placed it. "—": not run in that configuration.

| Scenario | base | base-key | off | on | on-all | p9c-off | p9c-on | p9c-on-all |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| k4 (2 runs) | 0/2 | 0/2 | 0/2 | 2/2 by zone-1 after 1 | 2/2 by zone-1 after 1 | 0/2 | 2/2 by zone-1 after 1 | 2/2 by zone-1 after 1 |
| k34 | 0/3 | — | 0/3 | 3/3 by zone-1 after 1 | 3/3 by zone-1 after 1 | — | 3/3 by zone-1 after 1 | 3/3 by zone-1 after 1 |
| k37 | 0/3 | — | 0/3 | 3/3 by zone-1 after 3 | 3/3 by zone-1 after 3 | — | 3/3 by zone-1 after 3 | 3/3 by zone-1 after 3 |
| k38 | 0/3 | — | 0/3 | 3/3 by zone-1 after 3 | 3/3 by zone-1 after 3 | — | 3/3 by zone-1 after 3 | 3/3 by zone-1 after 3 |
| k36 | 0/10 | — | 0/10 | 10/10 by zone-1 after 4 | 10/10 by zone-1 after 4 | — | 10/10 by zone-1 after 4 | 10/10 by zone-1 after 4 |
| k35 | 0/3 | — | 0/3 | 3/3 by zone-1 after 3 | 3/3 by zone-1 after 3 | — | 3/3 by zone-1 after 3 | 3/3 by zone-1 after 3 |
| k23 | 0/2 | — | 0/2 | 2/2 by region-1 after 1 | 2/2 by region-1 after 1 | 0/2 | 2/2 by region-1 after 1 | 2/2 by region-1 after 1 |
| k5 (2 runs) | 0/3 | 0/3 | 0/3 | 0/3 | 0/3 | 0/3 | 0/3 | 0/3 |
| k24a / k24b | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | — |
| rhard, rsoft, rnone | 4/4 | 4/4 | 4/4 | 4/4 | 4/4 | 4/4 | 4/4 | 4/4 |
| rplain, rgang | 2/2 | 2/2 | 2/2 | 2/2 | 2/2 | 2/2 | 2/2 | 2/2 |
| pvc (2 runs) | 0/2, claim Pending | — | 0/2, claim Pending | 2/2, claim Bound on n2 | 2/2, Bound on n2 | — | 2/2, Bound on n2 | 2/2, Bound on n2 |
| redo | — | — | — | 2/2 after each of 3 deletions | same | — | same | — |
| k32 | — | — | 0/24 | 0/24 | 0/24 | — | 0/24 | — |
| k33 (before → after) | — | — | 0/2 → 0/2 | 0/2 → 2/2 | — | — | 0/2 → 2/2 | — |
| k33c (before → after) | — | — | 0/3 → 3/3 after 103 s | 0/3 → 3/3 after 2 s | — | — | 0/3 → 3/3 after 1 s | — |
| k39 (before → after) | — | — | 0/3 → 3/3 | 0/3 → 3/3 | — | — | 0/3 → 3/3 | — |
| ur | 0/4 | — | 0/4 | 0/4 | 4/4 by region-1 after 1 | — | 0/4 | 4/4 by region-1 after 1 |
| ur without the retry | — | — | — | — | 0/4 | — | — | 0/4 |

Files: `results-p9-accepted-d942869d7-079edaa8e/<label>/<scenario>.txt` (one line per run: pods, nodes, the HyperNode recorded for the job, and
`ends=<HyperNode>:<retries>:<end reason>,…`), `<scenario>-retry.log` (the trials and retries of the session that placed
the job, from the scheduler log), `<scenario>-setup.txt` (free slots), `<scenario>-reported.txt` (conditions and pod
messages of a job that is not placed); manifests in `kind/p9/manifests/`. `compare.txt` prints the records side by side.

### What the retry logs and counts

Observed lines (P9a, `results-p9-accepted-d942869d7-079edaa8e/on/retry-summaries-1.log` and `k4-retry.log`):

```
"Retry of job in hyperNode with other orders of its subJobs ended" job="default/k4" hyperNode="rack-1" retries=1 endReason="step_bound" promoted=["default/k4/worker-0","default/k4/worker-1"] kinds=2 maxSteps=2
"Retry of job in hyperNode with other orders of its subJobs ended" job="default/k4" hyperNode="rack-2" retries=1 endReason="front_subgroup_unplaced" promoted=["default/k4/worker-1"] kinds=2 maxSteps=2
"Retry of job in hyperNode with other orders of its subJobs ended" job="default/k4" hyperNode="zone-1" retries=1 endReason="succeeded" promoted=["default/k4/worker-1"] kinds=2 maxSteps=2
```

and with P9c a candidate that is left out: `… hyperNode="rack-1" retries=0 endReason="capacity_short" promoted=null
kinds=2 maxSteps=2`. Each retry is logged as "Try job in hyperNode again with another order of its subJobs" with
`retry=<n> first=[…]`, and a retry that fails as "Job does not fit hyperNode with another order of its subJobs" with
`blocked=[…] frontUnplaced=<bool>`. `kinds` equals `maxSteps` everywhere (every SubGroup is a kind of its own).

Counters, scraped from the scheduler's metrics endpoint through the API-server proxy at the end of every scheduler pod
(`metrics-<n>.txt`, `instance-<n>.txt`): in every pod `volcano_subjob_order_retry_candidates_total{end_reason}` equals
the number of summary lines in that pod's log by end reason, and `volcano_subjob_order_retry_trials_total` equals the
number of "Try job … again" lines. Sums per configuration:

| Label | Candidates by end reason | Trials |
| --- | --- | --- |
| base, base-key | no series of these names (the binary does not have them), no log line of the retry | — |
| off, p9c-off | no `…_candidates_total` series, no log line of the retry | 0 (`volcano_subjob_order_retry_trials_total 0`) |
| on | succeeded 13, front_subgroup_unplaced 199, step_bound 528 | 1,816 |
| on-all | succeeded 13, front_subgroup_unplaced 87, step_bound 364 | 1,358 |
| p9c-on | succeeded 13, front_subgroup_unplaced 78, step_bound 328, capacity_short 255, same_usable_nodes 17 | 1,313 |
| p9c-on-all | succeeded 11, front_subgroup_unplaced 76, step_bound 207, capacity_short 94 | 510 |
| toggle | succeeded 3, front_subgroup_unplaced 3 | 6 |

`nothing_blocked`, `promoted_subgroup_blocked_again` and `count_short` did not occur in these scenarios.

### Jobs that need another order (K4, K34, K37, K38, K36, K35, K23)

Layouts are in the header of `kind/p9/run.sh`. Without a network topology of its own a job's candidates are the 8
racks, the 2 zones, the region and the cluster (12 trials of the search in K4, then the retries: 15 trials in the
session). The candidates in which a SubGroup had no room after another was placed are tried again from the racks up.

| Job | `on` (P9a): candidate:retries:end | `p9c-on`: what differs | Orders in the candidate that placed the job |
| --- | --- | --- | --- |
| k4 | rack-1:1:step_bound, rack-2:1:front_subgroup_unplaced, **zone-1:1:succeeded** | rack-1:0:capacity_short | 1: y first → placed |
| k34 | rack-1:1:step_bound, rack-2:1:front_subgroup_unplaced, **zone-1:1:succeeded** | both racks 0:capacity_short | 1: p before f (`first=worker-1,worker-0`) → placed |
| k37 | rack-1:2:step_bound, rack-2:2:front_subgroup_unplaced, rack-3:1:front_subgroup_unplaced, **zone-1:3:succeeded** | the three racks 0:capacity_short | 1: y first, x blocked; 2: x, y first, y blocked again; 3: y, x first → placed |
| k38 | as k37 | as k37 | as k37 (x goes before y for its narrower limit; y then moves before x) |
| k36 | **zone-1:4:succeeded** (racks and zone-2 are no candidates: `minResources` 40 slots) | same | first = narrow-3; narrow-2,3; narrow-1,2,3; narrow-0,1,2,3 → placed, a-wide on n5 and n6 |
| k35 | rack-1:2:step_bound, rack-2:2:front_subgroup_unplaced, rack-3:1:front_subgroup_unplaced, rack-7:1:front_subgroup_unplaced, **zone-1:3:succeeded** | the four racks 0:capacity_short | as k37; w on n3, not on n7 |
| k23 | rack-1:1:step_bound, rack-7:1:front_subgroup_unplaced, rack-8:1:front_subgroup_unplaced, zone-1:1:step_bound, zone-2:1:front_subgroup_unplaced, **region-1:1:succeeded** | rack-1 and zone-1 0:capacity_short | 1: y first → placed (y n1, x n7 or n8) |

These are the rows of `TestAllocateOrderRetry` for the same jobs (among them "a SubGroup that is handled first takes the
only rack of the other" for K4, "a SubGroup that is blocked again moves before the others" for K37, "also before one
with a narrower tier limit" for K38, "four SubGroups are promoted one after the other" for K36), plus
the candidates the cluster's second zone and region add. `on-all` has the same placements, the same winning candidate
and the same retries in it; so have `p9c-on` and `p9c-on-all` (checked by `compare.sh`). In k35 `on` does not try
`zone-2` again (it comes after `zone-1` by name, and `zone-1` places the job), while `on-all` tries `zone-2` first
(`zone-2:1:front_subgroup_unplaced`): with `subGroupJobRankVerifyEnable` the candidates of a tier are tried again in the
order of their rank, as the user guide says.

Design against observed, for the candidate that places the job: K4 1 / 1; K37 3 / 3; K38 3 / 3; K36 3 (promoted set 1,
2, 4) / 4 (promoted set 1, 2, 3, 4); K23 "at most 1 in a narrower candidate" / 1 (P9a), 0 or 1 (P9c).

### K5 — a job that fits nowhere

free 1=2 2=16; f (2 slots, any node), p and q (2 slots, pool a = n1). 21 whole sessions per run (22 in one run of
p9c-off and one of p9c-on-all), two runs per configuration (`k5.txt`, `k5-reported.txt`, `k5-events.txt`,
`k5-event-counts.txt`, `k5-retry.log`). The numbers of sessions in the table are those of a run of 21.

| | base, base-key, off, p9c-off | on, on-all | p9c-on, p9c-on-all |
| --- | --- | --- | --- |
| Sessions that searched for the job / with a retry | 21 / 0 | 21 / 21 | 21 / 21 |
| Candidates tried again per session | — | cluster:2:step_bound, rack-1:2:step_bound, rack-2:1:front_subgroup_unplaced, region-1:2:step_bound, zone-1:2:step_bound | rack-1:0:capacity_short, the others as on |
| Trials of the job per session | 12 | 21 | 19 |
| Most retries in a candidate / step bound | — | 2 / 3 | 2 / 3 |
| Updates of the PodGroup (watch) / `resourceVersion` changed | 0 / no | 0 / no | 0 / no |
| Updates of the 3 pods (watch) | 0 | 0 | 0 |
| Distinct samples of conditions and pod messages (10 samples per run) | 1 | 1 | 1 |

The distinct lines of the samples and the distinct events (reason and message) are byte-identical between base and
base-key, base and off, off and on, off and on-all, off and p9c-off, off and p9c-on, off and p9c-on-all. The event
count of the PodGroup grows the same way everywhere (11 → 28 over the window; 12 → 28 in one run of p9c-on-all).
The job reports, in every configuration:
`2/3 tasks in gang unschedulable: pod group is not ready, 3 Pending, 3 minAvailable; Pending: 1 Schedulable, 2
Unschedulable. HyperNode: 12/12 hyperNodes available: … Node: k5-p-0: In hyperNode rack-2: 0/1 nodes are unavailable: 1
node(s) didn't match Pod's node affinity/selector.`

### K24 — elastic jobs

free 1=2 2=2. k24a: three SubGroups of one pod, the job needs two. k24b: two SubGroups of two pods that are placed
with one each (`minMember` 2 of 4). In all configurations two pods run, the job is recorded in `zone-1`, the scheduler
goes on searching for the pods that are left in every session (11–12 of 11–13), and `retry-lines=0`, `summaries=0`.

### K32 — 24 SubGroups, pending (trend only)

free 1=7 2=16 3=16; 3 policies of 8 SubGroups of one pod of 1 slot; the 8 of the third policy select n1, which holds 7;
`minResources` 24 slots. 21 whole sessions (`k32.txt`, `k32-retry.log`).

| | off | on | on-all | p9c-on |
| --- | --- | --- | --- | --- |
| Candidates tried again per session | 0 | 3 (zone-1, region-1, cluster), 8 retries each, `step_bound`, `kinds=24 maxSteps=24` | same | same |
| Trials of the job per session | 3 | 27 | 27 | 27 |
| Task attempts per session (log) | 165 | 1,485 (×9.0) | 696 (×4.2) | 1,485 (×9.0) |
| Allocate action per session (metric `volcano_action_scheduling_latency_milliseconds`) | 41.6 ms | 404.2 ms (×9.7) | 218.6 ms (×5.3) | 427.0 ms (×10.3) |
| Session, mean / max (log) | 51 / 85 ms | 410 / 442 ms | 230 / 267 ms | 438 / 512 ms |

The retries rotate the eight SubGroups that select n1 (`first=p3-16,…,p3-23`, then `p3-23,p3-16,…`), each blocking one
of them, until the orders repeat; the steps run out at the bound.

### The unschedulable job cache (K33, k33c, K39)

Scheduler with `--feature-gates=UnschedulableJobCache=true --unschedulable-job-cache-max-skip-duration=1m`. "Left out"
counts the sessions with the log line `Job <…> … skip allocate, reason: suppressed by unschedulable-job cache`.

| | off | on (P9a) | p9c-on |
| --- | --- | --- | --- |
| **K33** before (11 sessions): searched / left out by the cache | 11 / 0 | 11 / 0 | 11 / 0 |
| candidates tried again | — | cluster, rack-1, region-1, zone-1: 1 retry each, `step_bound` | the same four: 0 retries, `capacity_short` |
| after the occupant of n2 is deleted | Pending (it needs another order); now left out by the cache (14 sessions) | Running after 1 s, placed in session 2 by zone-1 after 1 retry | Running after 2 s, session 2, by zone-1 after 1 retry |
| **k33c** before: searched / left out | 0 / 11 | 11 / 0 | 0 / 11 |
| candidates tried again | — | cluster, rack-3, region-1, zone-1: 1 retry each, `front_subgroup_unplaced` | in the one session that searched: the same four, 0 retries, `capacity_short` |
| after the occupant of n1 is deleted | Running after **103 s** (session 104; left out 103 times since) | Running after 2 s, session 2 | Running after 1 s, session 2 |
| **K39** before: searched / left out | 0 / 11 | 11 / 0 | 11 / 0 |
| candidates tried again | — | rack-1, zone-1, cluster: 2–3 retries each, `step_bound` (bound 3) | rack-1, cluster: 2–3 retries; zone-1: 0, `same_usable_nodes` |
| after the occupant of n1 is deleted | Running after 2 s, session 2 | Running after 2 s, session 2 | Running after 1 s, session 2 |

- K39 is the design's case: a job that was tried again and stays unplaced is not cached (0 of 11 sessions left out),
  where the same job without the argument is left out in all 11.
- K33: the job is not cached in any configuration before the deletion, also without the argument. Its pod y reports
  `subJob default/k33/worker-1: 0/12 hyperNodes available (minResource: … vc015.volcano.sh/slot 1000.00)`: after x took
  the only free slot, every rack is left out for y by the SubGroup's `minResource` check. So K33 shows "Running within 2
  sessions of the deletion" but not the difference between the two paths the design names.
- k33c shows that difference. I added it; it is not in the brief. free 3=2 (n1, the only node of pool a, is full): x (1
  slot, any node) is placed on n3, y and z (1 slot each, pool a) have no node, and the job asks for 3 slots where 2 are
  free. P9a tries every candidate again (y goes first and has no room: `front_subgroup_unplaced`), so the job is not
  cached. P9c leaves every candidate out without a trial, the job is cached, and when the occupant of n1 is deleted
  the job is placed in the 2nd session. Without the argument the job is cached too, and nothing wakes it: it runs when
  the cache lets it go, 103 s after the deletion (83 s and 103 s in two trials while the scripts were developed).

### Jobs that the search places

free 1=4 2=5 7=6 8=6. rhard / rsoft / rnone: two SubGroups of 2 pods × 2 slots, the job hard at the zone / soft /
without topology; rplain: 2 pods without SubGroups, hard at the rack; rgang: the same without topology. In all 8
configurations: the jobs with SubGroups run on n1 and n2 (one SubGroup on each, recorded in `zone-1`), rplain on n1
(`rack-1`), rgang runs; `retry-lines=0` for all five (`regress.txt`).

### A claim that binds on first use

The job of k4 whose pod x mounts a claim of the storage class `standard` (local-path, `WaitForFirstConsumer`). Without
the argument: Pending, claim Pending. With it, in on, on-all, p9c-on, p9c-on-all, twice each: the claim is Bound, the
volume's node affinity is n2, the pod runs on n2 (`pvc.txt`, `pvc-claim.txt`, `pvc-events.txt`). The scheduler logged
(`pvc-scheduler.log`):

```
"AssumePodVolumes" pod="default/pvc-x-0" node="<n1>"
"AssumePodVolumes" pod="default/pvc-x-0" node="<n2>"
"BindPodVolumes" pod="default/pvc-x-0" node="<n2>"
```

n1 is where the trials that were given up put x; n2 is where the trial that is kept put it.

### The usable region together with the retry

Topology hb, a PodGroup with the label `app=inference` runs on n1 (zone-a), zone-d is full, zone-b has 14 free slots per
node and zone-c 16. Job `ur`: pods of 10 slots; two SubGroups of the policy prefill, then two of decode that select
zone-b; required PodGroup anti-affinity at the zone tier to `app=inference`.

| Configuration | Usable region | Retry | Result |
| --- | --- | --- | --- |
| base, off | no | no | 0/4 |
| on, p9c-on | no | yes | 0/4 (the region is no candidate; zone-b and zone-c are tried again without success, or left out by P9c) |
| on-all, p9c-on-all, the retry removed (a third scheduler pod, `subJobOrderRetry=false` logged) | yes | no | 0/4, no log line of the retry |
| on-all, p9c-on-all | yes | yes | 4/4: decode on n3 and n4 (zone-b), prefill on n5 and n6 (zone-c), `region-1:1:succeeded`, `first=decode-2,decode-3` |

### Pods created again

`redo` (the job of k4 as a Volcano Job, argument on; on, on-all, p9c-on): after the retry placed it, pod x was deleted,
then pod y, then both; the controller created them again every time. One pod alone is placed by the search
(`retry-lines=0`); both together are placed by the retry again (`zone-1:1:succeeded`). 2/2 run 1–3 s after every
deletion (`redo.txt`). The PodGroup of a Volcano Job has `minResources`, so `rack-1`, which has 1 free slot, is no
candidate here (see O4).

### Switch by the ConfigMap only (`toggle`)

free 1=1 2=16 7=4; `trun` (2 pods, no SubGroups, hard at the rack) runs on n7; `tpend` is the job of k4 as a Volcano
Job. One scheduler pod, `volcano-scheduler-7cf679655d-mp4g9`, UID `6ce2557c-…`, `restarts=0` before and after; the pods
of `trun` keep their UIDs and restart counts in all 10 steps (`results-p9-accepted-d942869d7-079edaa8e/toggle/toggle.txt`).

| Step | Argument | What happened | Counter (succeeded / front_subgroup_unplaced) |
| --- | --- | --- | --- |
| 1 | off (after a restart) | tpend Pending 0/2, no log line of the retry | no candidate counted |
| 2 | on, ConfigMap | options logged after 31 s (`subJobOrderRetry=true`); tpend Running 2/2 in the same second, `zone-1:1:succeeded` | 1 / 1 |
| 3x, 3y | on | pod x, then pod y deleted and created again: 2/2 after 2 s, 1 s, placed by the search | 1 / 1 |
| 3b | on | both pods deleted and created again: 2/2 after 2 s, placed by the retry | 2 / 2 |
| 4 | off, ConfigMap | options logged after 62 s (`subJobOrderRetry=false`); the running pods stay | 2 / 2 |
| 5x, 5y | off | pod x, then pod y deleted and created again: 2/2 after 2 s, 1 s | 2 / 2 |
| 5b | off | both pods deleted and created again: Pending 0/2, no log line of the retry | 2 / 2 |
| 6 | on, ConfigMap | options logged after 28 s; tpend Running 2/2 one second later, placed by the retry | 3 / 3 |

The 28–62 s (41 s in the first complete run) are measured from `kubectl apply` of the ConfigMap to the scheduler's log
line "Search options of the allocate action changed". I did not record when the file in the pod changed; that the
delay is the kubelet's update of the mounted ConfigMap, and that the scheduler acts in the session after it, is my
inference from the size of the delay and from the job running 0–1 s after the log line.

## Observations

Each item: what I saw, then what I conclude from it.

**O1 — cost on the failure path (K32).** Seen: the table of K32 above. A pending job of 24 SubGroups that is one slot
short makes every session take about 0.41 s instead of 0.05 s with the argument alone, and 0.23 s with every argument.
The schedule period is 1 s. P9c's numbers equal P9a's. Conclusion: this is what the implementer's report and the user
guide say (up to *n* more trials per candidate, in every session; "do not turn the argument on in a cluster that has
jobs of many SubGroups which can stay pending"). P9c cannot help here: the candidates have enough free slots in total
(39 for 24) and enough racks, the shortage is on one node. I did not measure what a second job in the same queue waits
because of this, nor the size of the log.

**O2 — the cache without the argument (k33c).** Seen: without the argument (P9a build, no option) the job of k33c is
left out by the cache in every session and starts 103 s after the occupant of n1 is deleted; with P9a it starts after
2 s (never cached), with P9c after 1 s (cached, then searched in the next session). With P9a the pods report `Node:
k33c-y-0: In hyperNode rack-3: 0/1 nodes are unavailable: 1 node(s) didn't match Pod's node affinity/selector`
(`on/k33c-reported.txt`). Conclusion (inference, I did not read the cache's record): y and z are tried only in the
rack that still has a free slot, where the node selector rejects them, and never on n1, which has none; so the cache
holds no rejection that the deletion on n1 matches, and the job waits for the cache's time limit. The path without the
argument does not differ from the unmodified scheduler's, but I did not run k33c in `base`. As I read the task's
record, this gap is what `hyperNodeFitBoundEnable` addresses; I did not run k33c with that option alone. That P9c's
rule (user guide: such a job "is recorded with a rejection by the resources that names all its pending pods and no
node, so that it is looked at again when resources are released on any node") is what wakes the job in `p9c-on` is
again concluded from the outcome.

**O3 — retries against the design.** Seen: K36 4 retries (design 3); K4 `rack-1:1:step_bound` under P9a (design: the
narrower candidates are not tried again or end with the first SubGroup unplaced), `rack-1:0:capacity_short` under P9c.
Conclusion: both follow from decisions that are recorded — every SubGroup is a kind of its own until P9b (`kinds=5
maxSteps=5` in K36), and the capacity check is P9c. `compare.sh` checks the design's K4 for the P9c configurations and
prints the difference for P9a as a note.

**O4 — documentation, `minResources`.** Seen: the Volcano Job of `redo` (PodGroup `minResources` 2 slots) is not tried
in `rack-1`, which has 16 slots of which 1 is free: `redo-retry.log` has `trial rack-2`, `trial zone-1`, `trial
region-1`, `trial <cluster-top-hypernode>` and no `trial rack-1`, where the same job as a bare PodGroup (k4) is tried in
all 12 candidates. While I developed K32 a job with `minResources` 24 slots was not tried at all in a zone with 96
slots of which 23 were free. The code comment of `FilterGradientsByMinResource` says "aggregate idle or future-idle
resources". The user guide's note on the retry says (`docs/user-guide/how_to_configure_scheduler.md`, line 470 at
`d942869d7`, line 476 at `079edaa8e`): "The search does not try the candidates whose total resources are
below the `minResources` of the PodGroup, so these are not tried again either." Conclusion: "total resources" should
read "free resources (idle or being released)". This sentence is not new behaviour of P9; only the wording.

**O5 — the unmodified scheduler with the argument.** Seen: `base-key` records exactly what `base` records (k4, k5, k24,
regress), logs no search option and no line of the retry. Conclusion: an unknown argument of the allocate action is
ignored, so a configuration with `subJobOrderRetryEnable` can be rolled back to the unmodified image without a change.

**O6 — a job that waits behind the cache reports another text.** Seen: while a job is left out by the cache (k33c and
K39 without the argument, k33c with P9c) its pods and PodGroup report `pod group is not ready, 3 Pending, 3
minAvailable; Pending: 3 Unschedulable` without the HyperNode and node reasons (`k33c-reported.txt`, `k39-reported.txt`
of off). Conclusion: this is the cache's behaviour, not the retry's; with P9c a job of this kind changes from the
detailed text (P9a, never cached) to this one. I did not compare it with `base`.

## Deviations

From the expectations of `compare.sh` in the run that counts: none.

From the design's table §11.2, by decision and recorded above: K36's number of retries (O3); K4's narrower candidate
under P9a (O3); K36's second variant not run; K33's "not cached" not attributable to the retry in my layout, for which
k33c was added.

I found no behaviour that looks like a defect of P9a or P9c.

## Not done, and why

- **`21618f104`**, the commit my brief named: no complete run. During the development of the scripts (06:10–07:15 UTC,
  on a cluster that `verify.sh` kept up) every scenario of that time (k33c did not exist yet) ran at least once against
  it in off, on, on-all and toggle, and a subset in base and base-key, with the same placements and numbers of retries
  as reported here (its summary line and counter have other names). Those records were overwritten or are in
  `kind/p9/results-p9-dev-20261130-not-evidence/` (mixed images, scripts still changing): not evidence.
- **K36 with 8 narrow SubGroups and 10 racks** ("exactly 4 retries" in the design): needs 10 nodes that hold pods; the
  cluster is limited to 8 workers.
- **P9b** (SubGroups of the same kind): not part of the brief of this part; see Part 2.
- **k33c and the other cache scenarios in base, base-key, on-all**: the brief asked for off and on. So "the unmodified
  scheduler waits 103 s" is inferred from `off` (same binary path without the option), not observed in `base`.
- **A claim on a SubGroup that fits several racks in the trial that is kept.** In `pvc` the pod with the claim fits one
  rack only in that trial. The implementer's test notes that where the racks of a SubGroup are not ranked a SubGroup is
  tried in every rack and its trial in the best one is replayed; that case, with only the argument, was not exercised.
- **DRA, preemption, nominated nodes** (K18–K22): not about P9, not run. No e2e suite.
- **Other single arguments together with the retry**: only the retry alone (`on`) and all arguments (`on-all`).
- **Scale**: 8 workers, at most 24 SubGroups. K32 is a trend, as the design says; the benchmark is the measure.
- **The cache's record itself** (which rejections, which keys): only its effect was observed (left out or not, how long
  until the job runs).
- No Go test, benchmark or linter was run by me.
- **P9b**: nothing of it was run for this part. Part 2 has it, with its own list of what was not done.

## Assumptions

- I verified the final tips instead of `21618f104` (see the top). If the coordinator wants `21618f104` as well:
  `./verify.sh <worktree at 21618f104>` — the scripts read both wordings of the summary line and both counter names.
- Expectations of `on` are the rows of `TestAllocateOrderRetry` for the same jobs; for the candidates my topology adds
  (zone-2, the region, the cluster) I derived them from the rule in `order_retry.go` before the first run, and the first
  run on a cluster matched all of them.
- "Within about 2 sessions" is checked as "placed in the 1st, 2nd or 3rd session opened after the deletion": the
  session that is running when the pod is deleted does not see it.
- `pod-updates` of K5 may exceed those of `off` by 2 before `compare.sh` objects; they were 0 everywhere.
- k33c is my addition; its expectation for P9c ("cached, and woken by the release") is the user guide's sentence on the
  cache and the implementer's brief (`subagents/p9-brief.md`, "a candidate that a precheck skips records a key-less
  resource rejection like the fit bound does").

## How to repeat

(The scripts were extended for P9b after this run; Part 2 describes them and how to repeat the run on the final
commits. The scripts that made this run are in `kind/p9/selftest/before-p9b/`; the commands below are those of
this run.)

```
cd issues/features/015-topology-filter-rank-verify-impl-IP/kind/p9
git -C <workspace>/volcano worktree add --detach <scratch>/wt-p9a d942869d7
git -C <workspace>/volcano worktree add --detach <scratch>/wt-p9c 079edaa8e
./verify.sh <scratch>/wt-p9a <scratch>/wt-p9c        # or only the first argument: P9a alone
```

`verify.sh` waits until the host has room (other Kind nodes + 9 ≤ 12, load, memory, inotify), creates `vc-015-p9`,
builds `dev-015-p9` and `dev-015-p9-p9c` with `kind/common/build-scheduler-image.sh`, runs the configurations, writes
`results-p9/compare.txt` (last line `RESULT: …`) and `results-p9/cleanup.txt`, and always deletes the cluster, the two
images, the kubeconfig and its temporary directory. Results of an earlier run are moved to
`results-p9-superseded-<commit>-<time>/`. `ONLY_CONFIGS`, `ONLY_SCENARIOS` and `VC015_HOLD` are for developing the
scripts (header of `verify.sh`). A complete run took 68–69 minutes.

The worktrees I built from are removed, so a rerun needs new ones as above. (When this part was written the checks
of `on` held the numbers of P9a for every build; the extended `compare.sh` has the expectations of P9b, Part 2.)

Scripts: `verify.sh`, `run.sh` (scenarios; its header describes every layout), `toggle.sh`, `compare.sh`, `lib.sh`,
`scheduler-conf.tmpl.yaml`, `kind-config.yaml`, `manifests/`. Nothing in `kind/common/`, `kind/p6/`, `kind/p7/` was
changed.

Runs, in order:

| Directory | What it is |
| --- | --- |
| `results-p9-dev-20261130-not-evidence/` | development on a kept cluster, images of `21618f104`, `d942869d7`, `079edaa8e` mixed; not evidence |
| `results-p9-superseded-d942869d7-20261130T082750Z/` (+ `.console.log`) | first complete run, 07:17–08:27: 443 ok, 1 deviation that was a bug of `toggle.sh` (it waited for a log line with `… \| grep -q` under `pipefail`; the scheduler had logged the line after 41 s). README.txt inside |
| `results-p9-dev2-20261130-not-evidence/` | 20 minutes on a kept cluster to try k33c and the corrected `toggle.sh`; not evidence |
| **`results-p9-accepted-d942869d7-079edaa8e/`** (+ `.console.log`, `.sha256`; it was `results-p9/` until phase B) | **second complete run, 08:46–09:55, after the last script change: 456 ok, 0 deviations** |

Between the two complete runs the scripts changed in three ways: the wait of `toggle.sh` (and two constructs of the
same kind in `verify.sh` and `compare.sh`), the new scenario k33c with its checks, and nothing else. `compare.sh` as
it is now, run on the records of the first complete run, gives the same 443 ok and the same one deviation.

## Cleanup

After the run that counts (`results-p9-accepted-d942869d7-079edaa8e/cleanup.txt`, and checked by hand afterwards):

- `kind get clusters`: no cluster; `docker ps --filter label=io.x-k8s.kind.cluster`: 0 containers.
- `docker images | grep dev-015-p9`: nothing. The images of `2006640ed…` and `busybox:1.36` are untouched.
- Kubeconfig and temporary directory removed; the scratch directory `<workspace>/.015-p9-kind-scratch/` and my three
  detached worktrees (`21618f104`, `d942869d7`, `079edaa8e`) are removed (`git worktree remove`; I also ran `git
  worktree prune`, which drops only records of worktrees whose directories are gone). Nothing of mine is under `/tmp`.
- No background process of mine left. Two defunct `zsh` processes exist (children of a `tmux` server started 02:24
  UTC, before this task); they are not mine and I left them.
- The worktree `volcano-015-p9` was never touched; I ran only `git log`, `git show`, `git branch --list`,
  `git rev-parse`, `git rev-list` and `git worktree add/remove/prune/list` on the repository. Nothing was committed or
  pushed. The worktrees `.015-p9-scratch/*` and `/tmp/vc015-gates` belong to others and are untouched.
- The cluster of this verification was created only after the coordinator's `vc-015-p7` was gone (0 Kind nodes at
  06:09 UTC); one cluster of 9 nodes at a time, four times in all (two kept for development, two complete runs).

# Part 2 — the final commits, with P9b: P9a `188a426f9`, P9c `c3bef561a`, P9b `e39182339`

One complete run of `verify.sh` on 2026-11-30, 16:29:40–18:01:50 UTC (92 minutes), on P9a
`188a426f92380b95cdf2f04168a7105892aac4f3` (5 commits on P8 `1a520955f`), P9c
`c3bef561a68ef4e0d563219619a27a04ec4b7732` (3 commits on P9a) and P9b
`e39182339b674381a24a50ea06e3a5d5f5ae7038` (5 commits on P9c,
`feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds`), against the unmodified scheduler `2006640ed…`.
Results: `kind/p9/results-p9/`. This part replaces the addendum of phase A and the interim note that stood here.

## Result

`kind/p9/results-p9/compare.txt` ends with

```
RESULT: everything is as expected
```

786 checks ok, 0 deviations. **This is the output of `compare.sh` after one correction that I made after the run, on
the coordinator's decision, and run again on the untouched records.** The comparison that the run itself made is
kept as `results-p9/compare-as-run.txt`: 785 checks ok and 1 deviation, `base-key differs from base: k4`, which was a
defect of `compare.sh` and not a difference between the two schedulers (section "The deviation of the run's own
comparison"). Every configuration ran, none failed; `run.sh`, `lib.sh` and `verify.sh` were not changed after the run
started.

| What | Result |
| --- | --- |
| P9a and P9c at the final commits | every scenario of Part 1 records what it recorded in Part 1: the same candidate, the same retries, orders and end reasons, the same nodes up to nodes that are equal for the job |
| P9b without the argument (`p9b-off`) | the records of the unmodified scheduler; no log line of the retry, no candidate counted |
| P9b, jobs whose SubGroups are all different kinds (K4, K34, K37, K38, K35, K23, pvc, redo, K33, k33c, K39, the usable region) | the records of P9c |
| K36 | P9b: 3 retries, `kinds=2 maxSteps=4`, one, two, then four narrow SubGroups first: the design's number. P9a, P9c: 4 |
| K5 (fits nowhere) | P9b: one retry per candidate, `promoted_subgroup_blocked_again`, `kinds=2`; messages, events and writes as with the argument off |
| K32 (24 SubGroups, pending) | P9b: one retry per candidate instead of 8; the allocate action takes ×2.1 of `off` instead of ×9.2 (P9a) and ×9.4 (P9c) |
| `kind1`: six SubGroups of one task of a Volcano Job, one rack short | P9b: one kind, no trial, the cost of `off` (63 task attempts per session, 15.5 ms against 14.4 ms); P9a, P9c: 5 retries in each of 3 candidates in every session (378, 85–89 ms). The same messages as the unmodified scheduler |
| `reader`: a pod whose selector reads `volcano.sh/task-index` | P9b: six kinds and the numbers of P9c while the pod exists, one kind again after it is deleted |
| `fallback`: the plugin `usage` enabled | P9b: every SubGroup a kind of its own (the numbers of P9c for `kind1`, K36 and `skip`); only this scheduler pod logs that a plugin does not declare |
| `kind1c`: `kind1` with the cache | P9c: tried again in every session, never cached. P9b: no trial, cached, as `off` |
| **`skip`**: the known limit, second mechanism, without any random choice | P9a and P9c: **Running** after three retries. **P9b: not placed**, seven retries in each of three candidates in every session |
| `limit`: the known limit, first mechanism, six jobs each | P9c: 6 of 6 placed within 8 s, 4 of them by the order with the other SubGroup first. P9b: no trial; 1 of 6 placed, 5 pending and cached after 20 s |
| Switch by the ConfigMap (P9a `188a426f9`) | as in Part 1: same scheduler pod, 0 restarts; read after 32, 48 and 40 s |

What I think needs a decision or a sentence in the record (details under "Observations"):

- **B1** With the argument on, P9b leaves a job pending that P9a and P9c run, for as long as the cluster stays as it
  is (`skip`). It is the user guide's "doubling skips the numbers in between", built on purpose: three racks with 6, 7
  and 8 slots free and a job of three small and five larger SubGroups in two policies; nothing in it is random. By my
  reading of its patch, the bisection variant that the implementer measured would not place this job either (not run).
- **B2** The same job, while it is pending with P9b, costs 33 trials of the job in every session instead of 12.
- **B3** The first mechanism of the known limit (`limit`, run with the unschedulable job cache): with P9b five of six
  jobs were cached after one search without a trial and were still pending after 20 s; P9c placed all six within 8 s.
  Without the cache I expect the loss to be sessions only, because the choice among equal nodes changes from session
  to session; that was not run.
- **B4** With every argument on, the message of the PodGroup of `kind1` names another pod than with the unmodified
  scheduler, with the retry and without it: a difference of the other arguments, not of P9.

## Environment

| Item | Value |
| --- | --- |
| Cluster | `vc-015-p9` (Kind v0.33.0, `kindest/node:v1.37.0`), Kubernetes v1.37.0, amd64, 9 nodes (one control-plane node, 8 workers); created and deleted by the run |
| Volcano | chart of the P9a worktree; controller and webhook `2006640ed…`; scheduler log level 4; configuration `kind/p9/scheduler-conf.tmpl.yaml` as in Part 1 |
| Host before the run | `host: load average 1.49 (limit 27), 122 GB available, 0 other Kind nodes, 26 of 1024 inotify instances, 308 GB free on / (36% used)` (`results-p9/cluster-up.log`) |
| Root file system at the end | `504G, 174G used, 304G available, 37%` (`results-p9/cleanup.txt`) |
| Command | `cd kind/p9 && ./verify.sh <scratch>/wt-p9a-188a426f9 <scratch>/wt-p9c-c3bef561a <scratch>/wt-p9b-e39182339`, three detached worktrees of mine under `<workspace>/.015-p9-kind-scratch/`, clean (`results-p9/commits.txt`) |
| Images | `dev-015-p9` `sha256:fad8cb61…`, `dev-015-p9-p9c` `sha256:0546d977…`, `dev-015-p9-p9b` `sha256:74bb9e29…`, built by `kind/common/build-scheduler-image.sh`. **The three binaries were not compiled in this run**: Docker took every step from its cache (`CACHED` in `results-p9/cluster-up.log`), which held my builds of the same three commits of 15:03–15:06 UTC (the compile is in `results-p9-dev3-20261130-not-evidence/cluster-up.log`, worktrees at the same commits, clean). The sha256 of `/vc-scheduler` is the one recorded in that session, and in every scheduler pod it is the one in the local image (below) |
| Console | `kind/p9/results-p9-run-20261130T162940Z.console.log` |

Topologies, slots, pools and the way jobs are made are those of Part 1; one pool is new: pool r5 = n1 … n5.

## Configurations

| Label | Image | Commit | sha256 of `/vc-scheduler`, in the pod = in the local image | allocate arguments | Scheduler pods (all 0 restarts) |
| --- | --- | --- | --- | --- | --- |
| base | `volcanosh/vc-scheduler:2006640ed…` | `2006640ed` | `4db23e3cdc01c0bcb715439ffe071759e09f78a90c5f931558a948996863a19f` | `{}` | 2 |
| base-key | same | same | same | `{"subJobOrderRetryEnable": true}` | 1 |
| off | `…:dev-015-p9` | `188a426f9` | `d7879b408b84f90e1390ac0790489d0738664aaeced3ebb8e3a4e1de0e549b8c` | `{}` | 4 |
| on | same | same | same | `{"subJobOrderRetryEnable": true}` | 4 |
| on-all | same | same | same | the retry and the five other arguments; `antiaffinity.usable-region.enable` | 3 |
| toggle | same | same | same | changed through the ConfigMap | 1 |
| p9c-off | `…:dev-015-p9-p9c` | `c3bef561a` | `80a0559cd52e175688720b9331ef1e30db3e8f1a243b747d427cc859ef1b4f6e` | `{}` | 1 |
| p9c-on | same | same | same | as on | 4 |
| p9c-on-all | same | same | same | as on-all | 4 |
| p9b-off | `…:dev-015-p9-p9b` | `e39182339` | `9319e1fff50daf8a26428bcfdb80ac7f1ff9d9a824960a1a58f6b584dcce65d8` | `{}` | 1 |
| p9b-on | same | same | same | as on | 4, one of them with the plugin `usage` added (`fallback`) |
| p9b-on-all | same | same | same | as on-all | 5 |

The search options the schedulers logged are those of Part 1 for the same arguments (none; the retry alone; all six;
all but the retry in the controls of `region` and `kind1x`). `results-p9/plan.txt` has the scenarios of every
configuration. Against the run of Part 1: K5 runs once; K4 and pvc run twice where the allocate arguments have the
retry and once where they have not; `kind1`, `skip`, `kind1c` and `limit` also run in configurations of P9a and P9c.

## Scenarios and results

Pods running / pods of the job; "by H after n" = placed by the retry in the candidate H after n retries; "—" = not
run there. The file of a scenario is `results-p9/<label>/<scenario>.txt`.

| Scenario | base | base-key | off | on | on-all | p9c-off | p9c-on | p9c-on-all | p9b-off | p9b-on | p9b-on-all |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| k4 | 0/2 | 0/2 ×2 | 0/2 | 2/2 by zone-1 after 1, ×2 | same | 0/2 | same | same | 0/2 | same | same |
| k34 | 0/3 | — | 0/3 | 3/3 by zone-1 after 1 | same | — | same | same | — | same | same |
| k37, k38, k35 | 0/3 | — | 0/3 | 3/3 by zone-1 after 3 | same | — | same | same | — | same | same |
| k36 | 0/10 | — | 0/10 | 10/10 by zone-1 after 4 | after 4 | — | after 4 | after 4 | — | **after 3** | **after 3** |
| k23 | 0/2 | — | 0/2 | 2/2 by region-1 after 1 | same | 0/2 | same | same | 0/2 | same | same |
| k5: pods; most retries in a candidate; kinds | 0/3 | 0/3 | 0/3 | 0/3; 2; 3 | 0/3; 2; 3 | 0/3 | 0/3; 2; 3 | 0/3; 2; 3 | 0/3 | 0/3; **1; 2** | 0/3; **1; 2** |
| k24a, k24b | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | 2/3, 2/4 | — | 2/3, 2/4 | 2/3, 2/4 | — |
| rhard, rsoft, rnone; rplain, rgang | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 | 4/4; 2/2 |
| pvc | 0/2, claim Pending | — | 0/2, Pending | 2/2, Bound on n2, ×2 | same | — | same | same | — | same | same |
| redo (placed; x; y; both deleted) | — | — | — | 2/2 each time | same | — | same | — | — | same | — |
| k32: pods; retries per candidate; kinds | — | — | 0/24 | 0/24; 8; 24 | 0/24; 8; 24 | — | 0/24; 8; 24 | — | — | 0/24; **1; 3** | — |
| k33 (before → after the deletion) | — | — | 0/2 → 0/2 | 0/2 → 2/2, 1 s | — | — | 0/2 → 2/2, 1 s | — | — | 0/2 → 2/2, 1 s | — |
| k33c (left out by the cache → after) | — | — | 11/11 → 3/3 after 105 s | 0/11 → 3/3, 2 s | — | — | 11/11 → 3/3, 1 s | — | — | 11/11 → 3/3, 1 s | — |
| k39 (left out by the cache → after) | — | — | 11/11 → 3/3, 1 s | 0/11 → 3/3, 2 s | — | — | 0/11 → 3/3, 1 s | — | — | 0/11 → 3/3, 1 s | — |
| ur / ur without the retry | 0/4 | — | 0/4 | 0/4 | 4/4 by region-1 after 1 / 0/4 | — | 0/4 | 4/4 by region-1 after 1 / 0/4 | — | — | 4/4 by region-1 after 1 / 0/4 |
| kind1: pods; retries per candidate; kinds | 0/6 | — | 0/6 | 0/6; 5; 6 | — | — | 0/6; 5; 6 | — | 0/6 | 0/6; **0; 1** | 0/6; **0; 1** |
| reader (kinds with the pod → after) | — | — | — | — | — | — | — | — | — | 6 → 1 | — |
| kind1x (control: no retry) | — | — | — | — | — | — | — | — | — | — | 0/6, no retry |
| kind1c (left out by the cache) | — | — | 11/11 | — | — | — | 0/11 | — | — | 11/11 | — |
| fallback (`usage`): kind1f; k36f; skipf | — | — | — | — | — | — | — | — | — | 0/6, 6 kinds; 10/10 after 4; 8/8 after 3 | — |
| **skip** | — | — | 0/8 | 8/8 by zone-1 after 3 | — | — | 8/8 by zone-1 after 3 | 8/8 by zone-1 after 3 | — | **0/8** | **0/8** |
| limit (6 jobs): by the search / by another order / pending after 20 s | — | — | — | — | — | — | — | 2 / 4 / 0 | — | — | 1 / 0 / 5 |

### P9a and P9c at the final commits

Compared field by field with the records of Part 1 (`results-p9-accepted-d942869d7-079edaa8e/`), for `on`, `on-all`,
`p9c-on` and `p9c-on-all`: K4, K34, K37, K38, K36, K35 and K23 have the same number of pods running, the same
candidate that places the job, the same retries and orders in it, and the same ends of the other candidates (for
example K23 with P9a `rack-1:1:step_bound,rack-7:1:front_subgroup_unplaced,rack-8:1:front_subgroup_unplaced,region-1:1:succeeded,zone-1:1:step_bound,zone-2:1:front_subgroup_unplaced`,
with P9c `rack-1:0:capacity_short` and `zone-1:0:capacity_short` in their places). The nodes are the same except
where nodes are equal for the job: in K36 the pairs of narrow pods take n1 … n4 and the wide pods n5 and n6 in
another assignment (all four configurations), and in K23 with `p9c-on` pod x is on n7 where Part 1 had n8. K5: the
same candidates, retries and ends in every one of 21 sessions, no write of the PodGroup or the pods, texts and events
identical to `off`. K24, the jobs the search places, pvc (bound on n2), redo, K32 (three candidates, 8 retries,
`kinds=24`), K33, k33c and the usable region: the same records, up to the two equal nodes of K24 and the number of
sessions observed. K39: as in Part 1 the job is tried again in every session with 2 or 3 retries in a candidate, in a
mix that differs from session to session and from run to run, is never cached, and runs 1–2 s after the deletion
(with `on`, pod a on n2 this time and on n1 in Part 1). The second pass of the review (F1, F2) changed none of these
outcomes.

In every scheduler pod the counter of the candidates equals the summaries in its log by end reason, and the counter
of the trials equals the retries in its log:

| Label | Candidates by end reason | Trials |
| --- | --- | --- |
| base, base-key | no series, no log line of the retry | — |
| off, p9c-off, p9b-off | none, no log line of the retry | 0 (the counter exists with the value 0) |
| on | succeeded 14, front_subgroup_unplaced 166, step_bound 477 | 1,939 |
| on-all | succeeded 13, front_subgroup_unplaced 54, step_bound 241 | 1,133 |
| toggle | succeeded 3, front_subgroup_unplaced 3 | 6 |
| p9c-on | succeeded 14, front_subgroup_unplaced 44, step_bound 364, capacity_short 224, same_usable_nodes 17 | 1,772 |
| p9c-on-all | succeeded 16, front_subgroup_unplaced 41, step_bound 124, capacity_short 62, same_usable_nodes 11 | 294 |
| p9b-on | succeeded 15, front_subgroup_unplaced 45, step_bound 184, promoted_subgroup_blocked_again 321, capacity_short 174, same_usable_nodes 17 | 1,195 |
| p9b-on-all | succeeded 11, front_subgroup_unplaced 42, step_bound 48, promoted_subgroup_blocked_again 190, capacity_short 108, same_usable_nodes 5 | 502 |

Switch by the ConfigMap (`results-p9/toggle/toggle.txt`, image of `188a426f9`): one scheduler pod
(`volcano-scheduler-7864d75b99-2ftpb`, UID `b61f9a5f-…`, 0 restarts) through all ten steps; the new options were
logged 32 s (on), 48 s (off) and 40 s (on) after the ConfigMap was changed; the steps ended as in Part 1 (pending
without the argument, placed by the retry with it, single pods created again run with and without it, both pods
created again stay pending without it; the counter moves only while the argument is on: 1/1, 2/2, 3/3).

### P9b: the numbers that differ from P9c

Every expectation below was derived before the first run from `order_retry.go` (`promotedSubJobs.next`, `promote`)
and the table tests, and `compare.sh` checks it; what is in the table was observed.

| Scenario | P9c (`p9c-on`) | P9b (`p9b-on`) | Rule |
| --- | --- | --- | --- |
| K36 | `zone-1:4:succeeded`, `kinds=5 maxSteps=5`; first: narrow-3 / 2,3 / 1,2,3 / 0,1,2,3 | `zone-1:3:succeeded`, `kinds=2 maxSteps=4`; first: narrow-3 / 2,3 / 1,0,2,3 | the four narrow SubGroups are one kind although the controller numbers their pods; its SubGroups at the front double |
| K5 | cluster, region-1, zone-1 `2:step_bound`; `kinds=3 maxSteps=3`; 19 trials of the job per session | the same three `1:promoted_subgroup_blocked_again`; `kinds=2 maxSteps=3`; 16 trials per session; rack-1 `0:capacity_short` and rack-2 `1:front_subgroup_unplaced` as P9c | p and q are one kind: q, blocked again, has only its own kind before it |
| K32 | cluster, region-1, zone-1 `8:step_bound`; `kinds=24 maxSteps=24` | the same three `1:promoted_subgroup_blocked_again`; `kinds=3 maxSteps=12` | three kinds of eight |
| kind1 | cluster, region-1, zone-1 `5:step_bound`; `kinds=6 maxSteps=6`; 240 trials counted in the window | the same three `0:promoted_subgroup_blocked_again`; `kinds=1 maxSteps=4`; no trial counted | one kind: every order is the order of the search |
| kind1c | searched in 11 of 11 sessions | left out by the cache in 11 of 11, as `off` | a job that makes no trial is recorded as without the argument |
| skip | 8/8 Running, `zone-1:3:succeeded`, `kinds=8` | 0/8, cluster, region-1, zone-1 `7:step_bound`, `kinds=2 maxSteps=7` | doubling: after two SubGroups of the kind, four go first |
| limit | 2 kinds; the other order is tried | 1 kind; no trial | orders that differ only within a kind are tried once |

Log lines of P9b (`results-p9/p9b-on/retry-summaries-*.log`; the lists of the first two shortened):

```
"Retry of job in hyperNode with other orders of its subJobs ended" job="default/kind1-<uid>" hyperNode="zone-1" retries=0 endReason="promoted_subgroup_blocked_again" promoted=[…w-1,…w-0,…w-3,…w-2,…w-4,…w-5] kinds=1 maxSteps=4
"Retry of job in hyperNode with other orders of its subJobs ended" job="default/k32" hyperNode="zone-1" retries=1 endReason="promoted_subgroup_blocked_again" promoted=["default/k32/p3-16",…,"default/k32/p3-23"] kinds=3 maxSteps=12
"Retry of job in hyperNode with other orders of its subJobs ended" job="default/skip" hyperNode="zone-1" retries=7 endReason="step_bound" promoted=["default/skip/w-7","default/skip/p-1","default/skip/p-2","default/skip/w-3","default/skip/w-5","default/skip/w-4","default/skip/w-6"] kinds=2 maxSteps=7
```

### Cost on the failure path: K32 and kind1, P9a, P9c and P9b side by side

Per session of a job that stays pending, over the 21–22 sessions (K32), 15 sessions (kind1) and 10 sessions (the
reader, the fallback, kind1x) that were observed. Allocate action: sum / count of the metric
`volcano_action_scheduling_latency_milliseconds{action="allocate"}` between two scrapes. Trials of the job and task
attempts: the log lines "Try to allocate resource for job in hyperNode" and "Try to allocate resource for tasks in
subJob". One run each, on a shared host: a trend, not a benchmark.

**K32**: 24 SubGroups of one pod in three policies of eight, one slot short on the node that eight of them select
(free 1=7 2=16 3=16).

| | off | on (P9a) | p9c-on | p9b-on | on-all (P9a, every argument) |
| --- | --- | --- | --- | --- | --- |
| Kinds, step bound | — | 24, 24 | 24, 24 | 3, 12 | 24, 24 |
| Retries in each of the 3 candidates | — | 8 | 8 | 1 | 8 |
| Trials of the job | 3 | 27 | 27 | 6 | 27 |
| Task attempts | 165 | 1,485 (×9.0) | 1,485 (×9.0) | 330 (×2.0) | 696 (×4.2) |
| Allocate action | 44.2 ms | 405.2 ms (×9.2) | 413.9 ms (×9.4) | 90.9 ms (×2.1) | 221.2 ms (×5.0) |
| Session, mean / max (log) | 51 / 60 ms | 414 / 451 ms | 420 / 454 ms | 99 / 109 ms | 228 / 250 ms |

**kind1**: six SubGroups of one pod of one task of a Volcano Job (free 1=10 2=11 3=12 4=13 5=14 6=16, pods of 10
slots that select n1 … n5), one rack short.

| | base | off | on (P9a) | p9c-on | p9b-off | p9b-on | p9b-on-all | its control without the retry (kind1x) |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Kinds, step bound | — | — | 6, 6 | 6, 6 | — | 1, 4 | 1, 4 | — |
| Retries in each of the 3 candidates | — | — | 5 | 5 | — | 0 | 0 | — |
| Trials of the job | 3 | 3 | 18 | 18 | 3 | 3 | 3 | 3 |
| Task attempts | 63 | 63 | 378 (×6.0) | 378 (×6.0) | 63 | 63 (×1.0) | 18 | 18 |
| Allocate action | 14.0 ms | 14.4 ms | 85.1 ms (×5.9) | 89.4 ms (×6.2) | 15.4 ms | 15.5 ms (×1.1) | 6.0 ms | 5.5 ms |
| Trials the retry counted in the window | 0 | 0 | 240 | 240 | 0 | 0 | 0 | 0 |

P9c's prechecks leave no candidate of either job out (every candidate ends `step_bound`, none `capacity_short` or
`same_usable_nodes`), so P9c costs what P9a costs. P9b brings K32 from ×9 to ×2 and `kind1` to the cost of `off`.

### kind1, reader, kind1x, kind1c, fallback

- **kind1.** The PodGroup of the Volcano Job has one policy of six SubGroups (`matchLabelKeys:
  ["volcano.sh/partition-id"]`) and `minResources` of 60 slots, so the candidates are zone-1, the region and the
  cluster. The pods differ in the labels `volcano.sh/task-index` and `volcano.sh/partition-id` (0 … 5) and in their
  names (`kind1-job.txt`). What the PodGroup and the pods report is identical in `base`, `off`, `on`, `p9c-on`,
  `p9b-off` and `p9b-on` (`kind1-reported.txt`): five pods "can possibly be assigned" to n1 … n5, the sixth names
  rack-6 and the node selector.
- **reader** (`p9b-on`, `reader.txt`, `reader-pod.txt`). A pod bound to n8 with a preferred pod anti-affinity term
  whose selector is `volcano.sh/task-index Exists`. While it exists: `kinds=6 maxSteps=6`, `5:step_bound` in the
  three candidates, 378 task attempts and 83.7 ms per session, 165 trials counted — the numbers of P9c. After it is
  deleted: `kinds=1`, no trial, 63 and 15.2 ms. The job reports the same text with the pod and without it.
- **kind1x** (`p9b-on-all`). With every argument on, the message of the PodGroup of `kind1` names the pod
  `kind1-w-5` where the unmodified scheduler names `kind1-w-0` (1 of 7 lines). The control with the same arguments
  without the retry reports the same text as with the retry and makes as many task attempts (18 per session).
- **kind1c** (cache on, 11 sessions). `off`: left out by the cache in 11 of 11. `p9c-on`: searched in 11 of 11, five
  retries in each candidate every time. `p9b-on`: one search with `0:promoted_subgroup_blocked_again` in the three
  candidates, then left out in 11 of 11.
- **fallback** (`p9b-on`, a scheduler pod of its own with `- name: usage` after `group-topology-affinity`;
  `environment.txt`, `instance-2.txt`). `kind1f`: `kinds=6 maxSteps=6`, `5:step_bound` ×3, 18 trials and 378 task
  attempts per session, equal to `p9c-on`'s `kind1` (allocate action 98.9 ms with the extra plugin). `k36f`:
  `zone-1:4:succeeded`, `kinds=5`, the orders of P9c. `skipf`: 8/8 Running, `zone-1:3:succeeded`, `kinds=8`. That pod
  logged "A plugin that filters or scores does not declare the pod labels
  and annotations it reads; …" 22 times; the three other pods of `p9b-on`, the pod of `p9b-off` and the five of
  `p9b-on-all` logged it 0 times, so `priority`, `gang`, `predicates`, `network-topology-aware` and
  `group-topology-affinity` are complete for the retry (F4).

### The known limit of P9b on a cluster: `skip` and `limit`

The user guide of `e39182339` names two ways in which kinds make the retry miss a placement. Both were seen.

**Second mechanism, `skip`: "doubling skips the numbers in between" — no random choice involved.** Three racks of
one node with 6, 7 and 8 slots free (n1, n2, n3; every other worker full), 21 slots. One job of 21 slots: policy `p`
with three SubGroups of one pod of 2 slots, handled first, and policy `w` with five SubGroups of one pod of 3 slots
(SubGroups `w-3` … `w-7`, pods `skip-w-0` … `skip-w-4`); every SubGroup must fit a rack; no node selector. A SubGroup
takes the rack with the fewest free slots that holds it, so nothing is a tie that matters. I found the layout with
a model of the rule (`kind/p9/selftest/model/sim.py`, `show.py`) before running it.

| | Result | Retries in zone-1 (first = the SubGroups handled first; blocked = the one without room) |
| --- | --- | --- |
| off | 0/8 | — |
| on (P9a) | 8/8, 2 s | `1:first=w-7:blocked=w-6; 2:first=w-6,w-7:blocked=w-5; 3:first=w-5,w-6,w-7:placed`; before it 8 retries in each of rack-1, rack-2, rack-3 (`step_bound`) |
| p9c-on, p9c-on-all | 8/8, 2–3 s | the same three; the racks `0:capacity_short` |
| p9b-on, p9b-on-all | **0/8** after 12 s and 15–16 sessions | `1:first=w-7:blocked=w-6; 2:first=w-6,w-7:blocked=w-5; 3:first=w-5,w-4,w-6,w-7:blocked=w-3; 4:first=w-3,w-5,w-4,w-6,w-7:blocked=p-2; 5:first=p-2,w-3,w-5,w-4,w-6,w-7:blocked=p-1; 6:first=p-1,p-2,w-3,w-5,w-4,w-6,w-7:blocked=w-7; 7:first=w-7,p-1,p-2,w-3,w-5,w-4,w-6:blocked=w-6` → `step_bound`; the same seven in region-1 and in the cluster |
| p9b-on with `usage` (skipf) | 8/8, 2 s | as P9c |

Placed, the pods are `w-2 w-3` on n1, `w-4 p-0 p-1` on n2, `p-2 w-0 w-1` on n3 in every configuration that places
them. With P9b the order with three of the `w` first is never made: after two, four go first, and the retry does
not end there: it goes on with the fifth `w`, then with the SubGroups of `p`, to the step bound. The orders P9b
made are, retry for retry, the ones the model gave (`compare.sh` checks the string). The scheduler logged the same
six summaries for the job in each of the 15 (`p9b-on`) and 16 (`p9b-on-all`) sessions that searched for it
(`retry-summaries-*.log`): the job is tried 33 times per session (12 by the search, 21 by the retry) for as long as
it is pending; it was tried again, so it is not cached.

**First mechanism, `limit`: "taking one order for another is not always right".** The job of the user guide:
`rack-1` with two nodes that have 6 and 4 slots free; two SubGroups of a pod of 3 slots and a pod of 2 slots, the
pod of 3 handled first; it fits only with both pods of 3 on n1. No plugin scores the two nodes, so a pod that fits
both takes the one its tie key prefers, and that key changes with the tie round of the job, which grows with every
session that tries it (`tie_break.go`). Every argument on, cache on; six jobs, one after the other, each given 20 s
(`limit.txt`, `limit-retry.log`).

| | Placed by the search | Placed by the other order | Not placed within 20 s | Trials of the retry | Kinds |
| --- | --- | --- | --- | --- | --- |
| p9c-on-all | 2 (in their 2nd and 6th session) | 4 (in their 4th, 1st, 3rd and 1st session) | 0; all six ran after 1–8 s | 1 to 10 per job | 2 |
| p9b-on-all | 1 (in its 1st session) | 0 | 5: one session searched for the job (tie round 0), `rack-1:0:promoted_subgroup_blocked_again`, `zone-1:0:same_usable_nodes`, cluster `0:promoted_subgroup_blocked_again`; then left out by the cache in 22–23 sessions | 0 | 1 |

Every job that was placed has the pods of 3 slots on n1 and the pods of 2 on n2. Four of P9c's six jobs were placed
by the order with the other SubGroup first in a session in which the order of the search had failed: on this cluster
the order of two SubGroups with the same pods decides. P9b, by its rule, does not try that order.

## The deviation of the run's own comparison (`compare-as-run.txt`)

```
NOT AS EXPECTED: base-key differs from base: k4
    1a2
    > k4 run=2 0/2 on=- annotation=- phase=Inqueue retry-lines=0 ends=none
```

Since phase B `run.sh` runs K4 twice where the allocate arguments have the retry and once where they have not, to
save time. `base-key` has the argument, which the unmodified scheduler ignores, so it has two records of K4 and
`base` has one; `compare.sh` compared the files line for line. The records themselves are equal, which a reader can
check with `cut -d' ' -f1-9 results-p9/base/k4.txt results-p9/base-key/k4.txt`:

```
k4 run=1 seconds=timeout running=0/2 on=- annotation=- phase=Inqueue retry-lines=0 ends=none      (base)
k4 run=1 seconds=timeout running=0/2 on=- annotation=- phase=Inqueue retry-lines=0 ends=none      (base-key)
k4 run=2 seconds=timeout running=0/2 on=- annotation=- phase=Inqueue retry-lines=0 ends=none      (base-key)
```

Assessment: a defect of `compare.sh` (mine), not behaviour; my selftest did not see it because the results it
fabricates from had two runs everywhere. Because of it `verify.sh` ended with exit status 1 (`cleanup.txt`: "exit
status of the run 1"), as it does on any deviation. On the coordinator's decision no second cluster run was made. After the run:
`results-p9/compare.txt` was kept unchanged as `compare-as-run.txt`; only `compare.sh` was changed (the first K4
record of each configuration is compared, and the line says how many each has: `ok: base-key = base: k4 (the first
record of each; base has 1, base-key has 2)`); the selftest now fabricates the repetitions as `run.sh` makes them and
has a case for this; the full selftest passed; `compare.sh` was run again on the records, of which the other 718
files were checked by sha256 before and after. `diff compare-as-run.txt compare.txt` shows the four K4 lines of the
section "Without the argument" and the last line, nothing else.

Both versions of `compare.sh` can be checked: `kind/p9/selftest/compare.sh.as-during-the-run-20261130T162940Z` is the
script as it was during the run (rebuilt by undoing the one edit; its sha256 is the one hashed during the run), and
`selftest/fix-compare-after-the-run.pl` is the edit (`compare.sh`, `selftest/fabricate.sh`, `selftest/selftest.sh`).
Copied to `kind/p9/` and run on the records as they are now, the old script writes `compare-as-run.txt` again, byte
for byte (I did that at 18:30 UTC; the records were unchanged by it). The sha256 of the 718 records, taken at 18:14
UTC before `compare.sh` was run again, are in `kind/p9/results-p9.records-before-the-compare-rerun.sha256`
(`cd kind/p9/results-p9 && sha256sum -c --quiet ../results-p9.records-before-the-compare-rerun.sha256`).

The scripts are not in git. sha256:

| File | During the run (hashed at 17:44 UTC; `results-p9/scripts-during-the-run.sha256`) | Now |
| --- | --- | --- |
| `verify.sh` | `64097ccc81855ad74dfbf49776e37b75bf39804665830c66ab1c479b01f80bed` | the same |
| `run.sh` | `502cf0e065b11359084070d87104eb57131b01aa69c4f37826a0e9142ce73aca` | the same |
| `lib.sh` | `214c080cd1b64dfaf2800fc617fa64fd471abbf001168cb3c3780262eef17ecc` | the same |
| `toggle.sh` | `efb5fc88819fe5815b12f20f4eb8b1417e308836e0f9f9c96582f495274684c9` | the same |
| `compare.sh` | `b1984bcf875df50ce9806969bd071c8199b9b5fc75e15996f84573e7694a2beb` | `8bf04e9f9dac1d66ef577af591b6018ea22152687e05d1239d61138a386bdeca` |
| `results-p9/compare-as-run.txt` | `540db6fe3c50693802ec012b4b7df6bd9abb36ab39494dae6f11903bc827d044` | the same |
| `results-p9/compare.txt` | — | `682510099b5e6329823bab2ae9d92bbfaa4496b74871df41564bd1b4d6f834ae` |

## Observations

Each item: what was seen, then what I conclude.

**B1 — P9b leaves a job pending that P9a and P9c run (`skip`).** Seen: the table of `skip` above — placed in `on`
(P9a), `p9c-on` and `p9c-on-all`, not placed in `p9b-on` and `p9b-on-all`, and placed by the same P9b binary when
`usage` makes every SubGroup a kind of its own. Nothing changed between the sessions and the scheduler made the same
seven retries in each. Conclusion: this is the user guide's second mechanism ("doubling skips the numbers in
between"), which `TestAllocateOrderRetrySkipsSizesOfAKind` pins, so it is documented behaviour and not a defect
against the documentation. What the cluster adds to the guide: (1) the guide's numbers ("4 of the 72 whose SubGroups
have pods of one size") read as a rare case, but the layout is easy to make on purpose and has nothing unusual in it
— three partly filled racks and a job of 3 + 5 single-pod SubGroups in two policies; (2) the job is not missed for
a session, it stays pending until the cluster changes, because no choice in it varies from session to session; (3)
it differs from the guide's example (four SubGroups of the kind, where the doubled order is the order of the search
and the retry ends): here the kind has five SubGroups, the order with four first is a new order that fails, and the
retry carries on. That matters for the variant the implementer measured and left for a decision (bisection, its
report §15): as its patch reads (`evidence/p9b/differential/variant-bisection.patch`), it goes back to the sizes in
between only when the step after the doubling ends the retry, which is not the case here — so, by reading and not by
a run, I expect the variant to leave `skip` pending as well.

**B2 — the cost of that pending job.** Seen: 33 trials of the job per session with P9b (7 retries in each of
zone-1, the region and the cluster), 12 without the argument; the job is searched in every session. Conclusion: for
this job P9b pays more than P9c, which pays 15 trials once and places it.

**B3 — the first mechanism costs a session, or the cache's time (`limit`).** Seen: with P9b five of six jobs were
searched once, made no trial and were then left out by the cache for the rest of their 20 s; with P9c none was left
out and all ran within 8 s. Over both configurations the order of the search placed the job in 3 of the 23 sessions
that searched for one of the twelve jobs; the other order, which only P9c tries, in 4 of 15. Not seen: how long the
five would have waited. Conclusion (inference): without the cache P9b would search such a job again in the next
session with another tie round and place it in a session in which the order of the search works; with the cache it
waits for an event that wakes it or for the cache's time limit, which was 1 minute here and is 5 minutes by default
(for comparison, the job of k33c without the argument, also cached, ran 105 s after its blocker was deleted). The
user guide says that a job of one kind "is cached, also when another order of its SubGroups would place it"; this
is what it looks like.

**B4 — the PodGroup message with every argument on.** Seen: `kind1-w-5` instead of `kind1-w-0` in the "Node: …"
part of the condition, in `p9b-on-all` with the retry and in its control without it. Conclusion: it comes from the
arguments of the earlier phases, not from P9a, P9c or P9b; I did not look for the argument that causes it.

**B5 — what Part 1 noted that the final commits changed.** O4 of Part 1 (the user guide said "total resources" for
the `minResources` check): the guide of the final commits says "free resources (idle or being released)". O1 (cost of
K32) is the K32 table above. O3 (K36 takes 4 retries where the design has 3) is closed by P9b.

**B6 — the host.** Two starts of the run (15:56 and 16:00 UTC) ended in the cluster setup because the root file
system was full (`results-p9-failed-start-20261130T160000Z/`: the chart's hook pod logged `mktemp: : No space left on
device`); the coordinator freed it. `verify.sh` now waits for 40 GB free before it creates the cluster and records
what is free at the end. The run that counts started with 308 GB free and ended with 304 GB.

## Deviations

- In `compare.txt`: none.
- In `compare-as-run.txt`: one, the K4 comparison of `base-key`, a defect of `compare.sh` (section above).
- From what a user would expect of P9b against P9c, and documented as the known limit: `skip` (B1) and `limit` (B3).
- I found no behaviour of P9a, P9c or P9b that contradicts their user guide or their table tests.

## Not done, and why

- **A second complete run after the correction of `compare.sh`**: not made, on the coordinator's decision; the
  records come from one run with unchanged `run.sh`, `lib.sh`, `verify.sh`.
- **The same pods placed by P9c and not by P9b in the same session, for the first mechanism** (`limit`): a pod is
  bound once and the tie round changes with every session, so `limit` compares jobs of the same shape. For the second
  mechanism the comparison is exact in the sense that nothing in `skip` is random.
- **How long a job of `limit` waits with P9b and the cache**: each job was given 20 s.
- **Which pod fields separate kinds** (`TestAllocateOrderRetryKinds`, 51 rows): on Kind only the node selector (K4,
  K5), the policy (K37), labels that nothing reads (`kind1`, K36), a label that a pod anti-affinity selector reads
  (`reader`) and a claim (pvc). Not: topology spread constraints, the selectors of Services, ReplicationControllers,
  ReplicaSets and StatefulSets, keys a plugin declares, priority, tolerations, ports, images, volumes, ResourceClaims,
  nominated pods and HyperNodes, SubGroups with pods that run, the order of the pods of a SubGroup (F3).
- **Doubling beyond 1, 2, 4** (needs 10 racks) and **the cost at scale** (32 to 128 SubGroups): 8 workers; K32 and
  `kind1` are trends, one run each.
- **The other six built-in plugins that do not declare**, and a plugin of one's own that declares: only `usage`.
- **The cases of the second review pass**: F1 (when the trial of the search counts as an order that was tried) and
  F2 (SubGroups with a nominated or allocated HyperNode and the prechecks; a nomination needs preemption) have no
  scenario of their own here; what was seen is that the scenarios of Part 1 record what they recorded before.
- **`skip` in `base` and `on-all`, `kind1` in `on-all` and `p9c-on-all`, `limit` in other configurations than the
  two with every argument**; `skip` with the cache; `limit` without `deterministicTieBreakEnable`.
- **The bisection variant** of the implementer's report (§15): not built into a scheduler; what I say about it and
  `skip` in B1 comes from reading its patch.
- **The switch by the ConfigMap with P9c and P9b**: `toggle` runs on the P9a image only. The paths without the
  argument of P9c and P9b are compared with the unmodified scheduler in `p9c-off` (k4, k5, k23, k24, regress) and
  `p9b-off` (the same and `kind1`), not in every scenario.
- **A recompilation in the run that counts**: its images came from Docker's cache of my builds of 15:03–15:06 UTC
  (see "Environment").
- As in Part 1: DRA, preemption, e2e suites, scale. No Go test, benchmark or linter was run by me.

## Assumptions

- P9b's expectations were derived in phase A from the code and tests of `2c3ac7a5c` and read again against the
  final commits and reports (§13–§15) before the runs. Of the second review pass, F3 and F4 could have changed them
  and did not: the two SubGroups of `limit` are still one kind (`kinds=1` observed; their pods are handled in the
  same order), and the plugins of these configurations are complete for the retry (no scheduler pod but the one with
  `usage` logged that a plugin does not declare).
- The model in `selftest/model/` is mine; it models racks of one node and SubGroups of one pod only. That it gave
  the orders of both P9c and P9b for `skip` exactly is the evidence that it reads the rule right for this case.
- "Tried again in every session" for a pending job is checked over the 15–22 sessions that were observed.
- The binaries of the run were compiled 85 minutes before it, in my development session, from worktrees at the
  same three commits, and reused by Docker's build cache. I take as sufficient: the commit hashes of the clean
  worktrees in both sessions (`commits.txt`), the same sha256 of `/vc-scheduler` in both, and its equality in every
  pod with the local image.

## How to repeat

```
cd issues/features/015-topology-filter-rank-verify-impl-IP/kind/p9
for c in p9a:188a426f9 p9c:c3bef561a p9b:e39182339; do
    git -C <workspace>/volcano worktree add --detach <scratch>/wt-${c%:*} ${c#*:}
done
./verify.sh <scratch>/wt-p9a <scratch>/wt-p9c <scratch>/wt-p9b     # 92 minutes; fewer worktrees run fewer configurations
selftest/selftest.sh                                               # no cluster, about 12 minutes
```

`verify.sh` waits until the host has room (other Kind nodes, load, memory, inotify, 40 GB on `/`), and always removes
the cluster, the three images and the kubeconfig. `selftest/report-table.sh results-p9` prints the raw table of
scenarios and configurations, `selftest/report-facts.sh results-p9` the numbers used in this part. Headers of `verify.sh` and `run.sh` describe configurations and scenarios.

| Directory under `kind/p9/` | What it is |
| --- | --- |
| `results-p9-accepted-d942869d7-079edaa8e/` | Part 1: the complete run of 08:46–09:55 UTC |
| **`results-p9/`** (+ `results-p9-run-20261130T162940Z.console.log`) | **Part 2: the complete run of 16:29–18:01 UTC**; `compare.txt` (after the correction), `compare-as-run.txt` (as the run made it), `scripts-during-the-run.sha256` (`sha256sum -c` from `kind/p9`; `compare.sh` differs now) |
| `results-p9-dev3-20261130-not-evidence/` | development session 15:03–15:39 UTC on the final commits; not evidence |
| `results-p9-failed-start-20261130T155649Z/`, `…T160000Z/` | two starts that ended in the cluster setup on a full disk |
| `results-p9-superseded-d942869d7-…`, `results-p9-dev-…`, `results-p9-dev2-…` | as listed in Part 1 |
| `selftest/` | the dry test, its last output, the model of `skip`, the scripts of the run of Part 1 (`before-p9b/`), `compare.sh` as it was during the run of Part 2 and the edit made after it, `report-table.sh` and `report-facts.sh` (the numbers of this part, read from a results directory) |

## Cleanup

- By the run's trap (`results-p9/cleanup.txt`): `kind get clusters` → none; no `dev-015-p9*` image; kubeconfig and
  temporary directory removed. Checked again by hand: 0 Kind containers, the images of `2006640ed…` and
  `busybox:1.36` untouched.
- The three detached worktrees and `<workspace>/.015-p9-kind-scratch/` are removed (`git worktree remove`, `prune`).
  No process of mine is left. My scripts wrote nothing under `/tmp`; the command-line tool that runs me saves long
  outputs of my commands there (`/tmp/*-copilot-tool-output-*.txt`, shared with the other agents of the session): I
  removed the ones I could attribute to my own calls and left the others.
- Docker build cache: I removed, by ID, the entries of my own image builds — six layers of 2.43 GB (16:08–16:14 UTC,
  when the disk was full) and thirty smaller entries of the builds of 06:10–07:01 and 15:03–15:06 (18:20 UTC). No
  entry created by a build of mine is left; 36 GB of earlier runs remain (`docker system df`), which are not mine.
- During phase B one cluster of 9 nodes existed at a time, five times: the development session (15:03–15:39), two
  starts that failed in the setup (15:56, 16:00), a setup by hand to read the hook's log (16:02–16:06), and the
  complete run. Each was deleted by the command that created it or right after it.
- On the repository I ran `git worktree add/remove/prune` for my own scratch worktrees and read-only commands;
  nothing was committed or pushed; `volcano-015*` and the scratch directories of other agents were not touched.
