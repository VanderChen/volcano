<!-- 子代理 p6-regression-kind 的报告（行为与回归分析部分），逐字保存。 -->

# P6 behaviour and regression analysis — `6cbb5f4c3` (BEFORE, `review/015-p4`) vs `0edb15aad` (AFTER, `review/015-p6`)

Every statement is labelled **(static)** (read in the code), **(test)** (my probes on the unit-test fixtures, or the in-repo suite) or **(Kind)** (part B, `subagents/p6-kind-report.md`). I changed no production code.

## Summary

- **Switch off, or on without `hyperNodeRankVerifyEnable`:** identical to BEFORE. 45,000 sessions per tree compare equal block by block (test), the unmodified image and the P6 image behave the same in every Kind scenario (Kind).
- **Switch on, the job itself:** no job with SubGroups lost its placement (0 of 13,145), no constraint was violated, the tier of the candidate is the same (0 of 4,708 differ). 4.9 % of the placed jobs get another HyperNode. A job that fits nowhere reports byte for byte the same (3,788 jobs; Kind `nofit`).
- **Regressions: 1.**
  - **R1:** a job with SubGroups that is bound at once without the switch only *waits for a terminating pod* with it. 55 of 13,145 placed jobs, 30 of 1,188 (2.5 %) when a pod is terminating in the cluster, and never the other way round. On Kind (`waits`): both pods run after 1–3 s without the switch; with it none runs until the terminating pod is removed, in 4 of 4 runs. The guide lists it as accepted and symmetric ("and the reverse"); it is neither symmetric nor inherent in ranking.
- **Sign-off items: 6** (S1–S6, §4): surplus SubGroups of `minSubGroups` jobs, the next job in the queue, jobs that already run in part, what a placed job reports, what a HyperNode scoring plugin is asked, which placed jobs the unschedulable job cache records.
- **Docs and commit messages:** five statements are too wide or incomplete (§5). None is plainly wrong except "and the reverse", which I could not observe.
- **The implementer's caveats (§6):** (1) holds and is balanced (13 jobs fewer, 11 more of 861); on Kind it is 8 pods against 4, for good. (2) is confirmed and is not caused by P6: the same record is written at `6cbb5f4c3` and by the unmodified base `2006640ed`, and it does suppress a pod that fits another rack right now.
- **Outside P6, found on the way:** the unmodified scheduler keeps a HyperNode that was deleted while its parent still listed it and tries every job in it (Kind, §8).

## 1. Switch off: BEFORE vs AFTER

**(static)** The production diff is `allocate.go`, `rank_verify.go` and `conf/constants.go`. With the option off, what runs differently is:

- `parseArguments` reads one more key, keeps `Action.subGroupJobRankIgnored`, and can log one warning;
- the V(3) record "Search options of the allocate action changed" gains `subGroupJobRankVerify=<value>`;
- `allocateForJob` computes `rankSubGroupJobCandidates` (false) and goes through a `switch` instead of an `if`; for a job without SubGroups the same calls follow in the same order;
- `verifyRankedForJob` passes `needScore = job.ContainsSubJobPolicy()`, which is `false` for the only jobs that reach it with the option off.

**(test)** One probe file, identical in both trees (`evidence/p6/regression-review/probe/`), runs the real allocate action on random scenarios and writes a block per session:

- per job: tasks bound, held or waiting, pending; zones and racks used; SubGroups spread over racks; `JobReady`; the HyperNode recorded for the job and for each SubJob;
- every task's status and node, reason, message and nominated node; `job.FitError()`;
- callback counts (PrePredicate, Predicate, allocate and deallocate events, HyperNode scoring calls) and the order in which the jobs were searched;
- after `CloseSession`: PodGroup phase, the `job-allocated-hypernode` annotation, the conditions, and what the session recorded for the unschedulable job cache (plugin, source, hint keys, tasks).

| Comparison | Sessions compared | Differ |
|---|---|---|
| BEFORE vs AFTER, six argument sets that exist BEFORE (none, tie-break, +rank-verify, +fit bound, tie-break+fit bound, rank-verify alone), cache gate on, cases 0–5999 | 36,000 per tree | 0 |
| the same, cache gate off, cases 6000–7499 | 9,000 per tree | 0 |
| BEFORE with the unknown key set vs BEFORE without it (older binary ignores the key) | 7,500 | 0 |
| AFTER, the key without `hyperNodeRankVerifyEnable` vs no key; with the tie-break; with tie-break and fit bound | 22,500 | 0 |
| AFTER vs AFTER, same input (stability of the probe) | 3,000 | 0 (same SHA-256) |
| One `Action` over 1,200 sessions whose arguments change every session, vs a new `Action` per session | 1,200 | 0 |
| In-repo suite at AFTER, unchanged (`allocate`, `conf`, `framework`, `gang`, `network-topology-aware`) | — | all pass |
| In-repo suite with `subGroupJobRank: true` forced as the starting value | — | 20 names fail: `TestParseArgs` (5) and the 15 rows that set `hyperNodeRankVerifyEnable` themselves and pin the behaviour without the new switch |

The variants without the tie-break use a probe plugin that gives every node and HyperNode a score of its own, so that nothing ties.

**What the generator covers.** 1–3 zones of 1–3 racks of 1–3 nodes (a sixth of the racks differ in size from the others of their zone), 8 or 16 units per node by zone, a region tier in two thirds; five occupancy patterns up to full nodes; tainted racks and nodes; a node label that a tenth of the jobs select; a terminating pod in a sixth; one SubGroup of the job already running, with the PodGroup annotation, in a sixth of the jobs with several SubGroups. Jobs: 72 % with SubGroups (1–4 SubGroups of 1–3 pods of 1, 2 or 4 units, equal or mixed; SubGroups hard at the rack 65 %, at the zone 15 %, without topology 20 %; `minSubGroups` in a quarter; 0–2 pods outside SubGroups) and 28 % without (a fifth elastic); job topology none 15 %, soft 10 %, hard at rack 10 %, zone 50 %, region 15 %; `minResources` absent 35 %, the sum of the requests 55 %, twice the sum 10 %; a second, smaller job in 30 %.

**What it does not cover.** One tier layout (gang; predicates, network-topology-aware), one queue, CPU and memory in equal proportion, at most 27 nodes. No DRA, PVC, PodGroup anti-affinity, scheduling gates, nomination or preemption, no queue quota.

## 2. Switch on vs off on AFTER

**(test)** `hyperNodeRankVerifyEnable` + tie-break, with and without `subGroupJobRankVerifyEnable`. Sample A is cases 0–5999 (the files of §1), sample B cases 10000–21999. A job that is searched after a job that was placed differently does not see the same cluster in both runs; such jobs are counted apart ("later jobs").

| | A | B | Total |
|---|---|---|---|
| Jobs with SubGroups searched in the same cluster | 5,565 | 11,368 | 16,933 |
| … unplaced with both | 1,256 | 2,532 | 3,788 |
| … … summary, a task's reason or message, PodGroup condition or cache record differs | 0 | 0 | **0** |
| … placed or waiting without the switch | 4,309 | 8,836 | 13,145 |
| … … nothing placed with the switch | 0 | 0 | **0** |
| … … a SubGroup that must fit a rack spread over racks, or a job that must fit a zone over zones | 0 | 0 | **0** |
| … … same tasks on the same nodes | 4,085 | 8,413 | 12,498 |
| … … placed elsewhere | 224 | 423 | 647 (4.9 %) |
| … … … in another zone | 162 | 312 | 474 |
| … … … same zone, another HyperNode recorded for the job | 48 | 88 | 136 |
| … … bound without the switch, only waiting with it | 19 | 36 | **55** |
| … … only waiting without the switch, bound with it | 0 | 0 | **0** |
| … … `minSubGroups` job: fewer tasks with the switch / more | 7 / 8 | 13 / 12 | 20 / 20 |
| Jobs without SubGroups searched in the same cluster | 2,164 | 4,107 | 6,271 |
| … any difference | 0 | 0 | **0** |
| Later jobs (with or without SubGroups) | 80 | 150 | 230 |
| … placed elsewhere / report differently | 45 / 13 | 93 / 17 | 138 / 30 |
| … placed without the switch and not with it / the reverse | 1 / 0 | 1 / 1 | 2 / 1 |

Same placement, different report (A + B, of 12,498 jobs): the job summary differs in 3,007, a task's message with the same reason in 1,150, the PodGroup condition in 23; 97 tasks go `Schedulable` → `Unschedulable`, none the other way.

Unschedulable job cache, placed jobs (A + B): recorded only without the switch 2,360, only with it 16, by both 577 (3 with different content).

With the fit bound as well, and without the tie-break (probe scores): the same picture (placed elsewhere 224 and 227 of sample A; bound → waiting 19 and 20; 0 lost; 0 differences for unplaced jobs). Cache gate off, 1,500 cases: 46 of 1,061 placed elsewhere, 3 bound → waiting, 0 lost.

Narrower questions on the same files:

| Question | Result |
|---|---|
| A single job with SubGroups, not elastic, nothing running, bound with both: is the tier of the HyperNode recorded for it the same? | 4,708 jobs, **0 differ** |
| Single `minSubGroups` jobs bound with at least one | 861: same number of tasks 834, more with the switch 11 (+35 tasks), fewer 13 (−36 tasks), bound only without it 3 |
| Jobs of which one SubGroup already runs, bound with both | 540: the new pods leave the zone of the running part only with the switch in 2, only without it in 4; the recorded HyperNode is wider with the switch in 3, narrower in 6 |
| Single jobs bound without the switch while a pod is terminating | 1,188: only waiting with the switch **30** |
| Single jobs only waiting without the switch | 42: bound with the switch **0** |

**Work (test).** Sums over sample A; B is alike.

| | Task attempts | Predicates | Allocate events | Deallocate events | HyperNode scoring calls |
|---|---|---|---|---|---|
| All 6,000 cases | 72,212 → 46,081 | 139,953 → 86,813 | 77,658 → 36,470 | 53,509 → 12,325 | 49,666 → 76,035 |
| One job with SubGroups, placed (2,308) | 31,344 → 16,890 | 59,816 → 30,340 | 37,632 → 14,501 | 26,929 → 3,797 | 20,437 → 32,137 |
| One job with SubGroups, unplaced (676) | 5,808 → 5,808 | 9,632 → 9,632 | 3,383 → 3,383 | 3,383 → 3,383 | 3,516 → 7,547 |

In 18,000 cases task attempts were higher with the switch in one case and predicates in three (an elastic job that takes more visits after another placement).

`BenchmarkAllocateWithHyperNodeSearch`, options forced by overlay, `-benchtime=3x -count=1`, on a host that ran a Kind cluster at the time, ms/op:

| Row | no option | rank-verify | + the switch |
|---|---|---|---|
| success, 1024 nodes in 64 racks, 8 jobs × 4 SubGroups × 4 | 2,516 | 2,134 | 59 |
| success, 64 nodes in 64 racks and 2 zones | 502 | 39 | 20 |
| success, 128 nodes in 128 racks and 16 zones | 1,104 | 205 | 21 |
| failure, 1024 nodes, 8 jobs with SubGroups, fragmented | 131 | 149 | 142 |
| failure, the three rows of jobs without SubGroups | 100 / 533 / 705 | 95 / 530 / 746 | 100 / 569 / 723 |

These agree with the numbers in the message of `bfc788f3f` (63, 20, 19, 165).

**In-repo suite with the options forced on (test).** Names of failing tests and subtests in `actions/allocate`: rank-verify 38; rank-verify + the switch 53; tie-break + rank-verify + fit bound 115; all four 128. The implementer reports 39 / 54 / 116 / 129; the sets are the same (`evidence/p6/regression-review/forced-failing-*.txt`), the difference of one is how the lines are counted. The 15 names the switch adds are the ones he lists: `TestAllocateForJobSubGroupScores` (5), `TestAllocateRankVerifySubGroupJobCallbacks` (4), `…Nomination` (2), `…UnschedulableJobCache` (2), `…LeftoverTasks` (1), `TestParseArgs` (1). Each asserts the behaviour without the switch. No other placement test fails.

## 3. Before/after matrix

"Off" is no key, or the key without `hyperNodeRankVerifyEnable`. "On" is both keys; the fit bound and the tie-break change nothing in this matrix unless said.

| Dimension | Off | On |
|---|---|---|
| API, config (static) | One more allocate argument, `subGroupJobRankVerifyEnable`, and `conf.EnableSubGroupJobRankVerifyKey`. No CRD, chart, flag or metric. | — |
| Defaulting, validation (test) | Default off. `true`/`"true"` on; `false`/`"false"`/`"yes"`/`1`/`nil` off. | Effective only with `hyperNodeRankVerifyEnable`; a non-boolean value of that key counts as off; the fit bound and the tie-break do not stand in for it. |
| The dependency warning (test, Kind) | `Argument subGroupJobRankVerifyEnable of action allocate is ignored: it needs hyperNodeRankVerifyEnable, which is off`, at warning level: once when the configuration enters that state (also after every scheduler start), again when it left and returned. Kind: 1 line in the 554 sessions of the `alone` configuration; 2 in the 482 sessions of the toggle run, one per entry into the state. | No warning. |
| Reload between sessions (test, Kind) | The key is read every session; 1,200 sessions on one `Action` with changing arguments equal new `Action`s. Kind: the running pod follows a ConfigMap change in 30–75 s (six changes), same pod UID, 0 restarts. | — |
| Which HyperNode (test, Kind) | Every candidate of the tier is tried; the one where the HyperNodes chosen by the SubGroups score highest in sum wins. | Candidates are ranked by the sum, over the SubJobs with pods to place, of the score of the candidate itself; the first in which the job is ready or can wait wins. 4.9 % of placed jobs elsewhere. |
| Tier (test) | — | The same candidate tier (0 of 4,708). The HyperNode recorded for a job that already runs in part, or is elastic, can be wider or narrower (S3). |
| Placed stays placed (test) | — | 0 of 13,145 lose their placement. 55 are bound → waiting (R1). |
| `minSubGroups` jobs (test, Kind) | — | The needed SubGroups are placed either way; the surplus differs in 24 of 861 jobs, both directions (S1). Kind `elastic`: 8 pods → 4. |
| Pods outside SubGroups (static, test) | — | They count as one more SubJob in the rank. Covered by the generator; no difference of its own. |
| Jobs waiting for releasing resources (test) | A candidate in which the job can only wait counts as fitting; it scores low in practice. | It counts as fitting and ranks as high as any other (R1). 42 of 42 jobs that waited without the switch still wait. |
| Second visit of a job in a session (static, test) | Try-all again inside the search root. | Ranked again over the SubJobs still in the worksheet. Covered by the elastic cases. |
| Jobs without SubGroups (test, Kind) | — | No difference (6,271 jobs; Kind `plain`), except as later jobs (S2). |
| Pod reason and message (test, Kind) | — | Unplaced job: identical. Placed or waiting job: those of the kept trial (S4). |
| PodGroup condition, events (test, Kind) | — | Unplaced job: identical text. Kind `nofit`: the PodGroup is not written in 22 s in any configuration; the six pods are patched 36–58 times in 22 s in every configuration (base 50, `on` 40) (the node named in "can possibly be assigned to" changes from session to session — existing behaviour). |
| Metrics (static) | — | None added. The `e2e_job_scheduling_*` gauges are set on every allocation, also of released trials, so they are set fewer times. Not measured. |
| Logs (static, Kind) | The warning; the V(3) options record has one more field. | V(4) `Ranked hyperNodes for job` now also for jobs with SubGroups, once per ranked tier, per visit, per session; fewer `Try to allocate resource for job in hyperNode` lines. |
| Unschedulable job cache, records (test) | — | Unplaced job: same record. Placed job: mostly not recorded any more (S6). |
| Unschedulable job cache, wake-ups (test) | Caveat 2 (§6), as at the base. | The same where a record is written. |
| Nomination, preemption (static, in-repo test) | A nomination is tried in the first candidate by name; others drop it. | In the best-ranked candidate. A job placed on its nominated nodes stays there. Not probed by me; `TestAllocateRankVerifyNomination` passes. reclaim and the gang actions read `NodesFitErrors`, which are identical for an unplaced job. |
| DRA (in-repo test) | A pod with an unallocated claim in a job with SubGroups is bound only when the chosen candidate was tried last. | Bound. `TestAllocateRankVerifyWithResourceClaim` passes. |
| PVC, `WaitForFirstConsumer` (Kind) | No argument: the claim never binds (the pod is bound to its node and stays `ContainerCreating`). Rank-verify alone: it binds only when the chosen zone is the last one by name. | Binds in every run. |
| Rollout, recovery (Kind) | — | Switching on → off → on by ConfigMap leaves what a pending and a partly running job report unchanged (one SHA-256 over seven states); a new job is tried in 1 candidate or in 4 according to the state. |
| Performance, success (test) | — | Attempts −46 %, allocate events −61 %, deallocate events −86 %, scoring calls +57 % for a placed job; benchmark 2,134 → 59 ms. |
| Performance, failure (test) | — | Same attempts, predicates and events; scoring calls ×2.1; benchmark within noise. |
| Upgrade, downgrade (test, Kind) | An older binary ignores the key (7,500 sessions; Kind `base-key`). | Removing the key, or downgrading, returns to try-all in the next session; a job that is already placed is not moved. |
| Third-party `HyperNodeOrderFn` (test) | Called while SubGroups are searched inside a trial, with the candidates of the SubGroup. | Also called before any trial: once per job-level candidate and SubJob, each time with a map of one HyperNode (S5). |

## 4. Classification of differences

**Intended and documented:**

- another HyperNode of the same tier (4.9 %);
- only the best-ranked candidate is tried when the job fits it; candidates that rank higher and fail are tried and released;
- the kept trial is not replayed, also for a single candidate (DRA, PVC);
- a tier that cannot be ranked (scoring error, negative infinity, NaN) is searched by trying all — (test, `TestP6UnrankableTier`) the job goes where rank-verify alone puts it, with the same task attempts and events, after the scoring calls that found the tier unrankable;
- equally scored candidates in random or tie-break order;
- the warning, and that the switch does not turn the other one on;
- an unplaced job reports the same.

**Regression:** R1 below.

**Intended, needing sign-off** (old → new):

- **S1 — surplus SubGroups of a `minSubGroups` job.** Old: the surplus is placed in the HyperNode that try-all chose. New: in the best-ranked one, which can have room for more or for fewer. In 861 single jobs: 13 get fewer tasks (36 in sum), 11 more (35). A job with hard topology stays confined, so the loss lasts as long as that HyperNode is full. Kind `elastic`: 8 of 8 pods run in zone-2 → 4 of 8 in zone-1, 4 `Pending`. Reproduction: `TestP6ReproSurplusSubGroups` (8 → 4). The lever is decision 1 of the implementer (rank by the needed SubJobs only); I did not measure it.
- **S2 — the next job in the queue.** Old: job B, searched after job A, is bound. New: A takes another HyperNode and B is unschedulable in that session (or the reverse). Of 230 later jobs: 138 placed elsewhere, 2 lost, 1 gained. "A job that is placed without the argument is placed with it" holds for a job in a given cluster, not for a workload; the guide does not say so. Reproduction: `TestP6ReproLaterJob`.
- **S3 — a job that already runs in part and has no hard topology of its own** (or is hard at a tier above its running part). Old → new: the remaining pods can go to another zone than the running part, and the `volcano.sh/job-allocated-hypernode` annotation widens (rack → region), or the reverse. 540 jobs: wider 3, narrower 6. Symmetric, so I see no loss, but it is a visible change for scale-up.
- **S4 — what a placed or waiting job with SubGroups reports.** Old: fit errors and last transactions of whichever trial ran last. New: of the kept trial. A leftover pod is `Unschedulable` where it was `Schedulable … can possibly be assigned to <node of a released trial>` (97 tasks, never the reverse); the summary has no entry of a candidate that was not chosen (a quarter of the jobs placed alike). This extends to jobs with SubGroups what the user accepted for P3b (PROPOSAL_COMMIT §6.4, decision 2).
- **S5 — what a plugin with `HyperNodeOrderFn` is asked.** Old: only inside trials, about the candidates of one SubGroup together, after the earlier SubGroups of the trial were allocated. New, in addition: before the trials of a tier, once per job-level candidate and SubJob, about that candidate alone (`TestP6ScoreCalls`: 12 calls for 4 racks × 3 SubGroups before anything is allocated, 6 more for 2 zones × 3 once the racks have failed; 27 calls in the session against 12). Consequences: a plugin that scores candidates relative to the others in the map gives every candidate the same score, and the job-level choice becomes the tie order; network-topology-aware's own preference for the HyperNode that already holds tasks of the SubGroup, which applies among tied candidates of one call, never applies at the job level; a plugin with side effects per call sees up to twice the calls on the failure path. The guide gives the count, not the shape.
- **S6 — which placed jobs the unschedulable job cache records** (alpha gate). Old: 2,937 of 13,145 placed jobs recorded. New: 593. The others are marked uncacheable because the search stopped before candidates the job can still use. Their leftover pods are tried every session instead of being skipped: more work than before with the gate, and no suppression. Documented in one sentence; the size of the shift is not.

Nomination (the best-ranked candidate instead of the first by name) is documented and pinned by an in-repo test; I did not probe it and list it under §9.

### R1 — a job that is bound at once only waits for a terminating pod

**(test)** The rank asks every SubJob about the candidate on its own, before anything is placed. A candidate that holds each SubGroup alone but not all of them without the resources of a terminating pod scores as high as one that holds them all now. Try-all scores the SubGroups one after another inside the trial: network-topology-aware gives the SubGroup that brings the HyperNode above its capacity (terminating pods still count as used) a score of 0, so such a candidate loses. Both searches accept a trial that leaves the job pipelined; only the rank puts such candidates first.

The result is one-directional: 55 jobs bound → waiting, 0 waiting → bound; none of the 42 jobs that waited without the switch is bound with it. The job stays `Pending` until the terminating pod is gone — with a pod stuck in termination, indefinitely — while another HyperNode has room. With the cache gate the job is not recorded (pipelined jobs are forgotten), so it is ranked again every session and makes the same choice.

**(Kind)** Scenario `waits`: two SubGroups of one pod; rack-1b holds both now, rack-1a holds one now and the other only once a pod that ignores SIGTERM is gone. base, `off`, `alone` and `rank`: tried in rack-1a and rack-1b, bound in rack-1b after 1–3 s (8 of 8 runs). `on` and `on-all`: `rank job: rack-1a=200, rack-1b=100`, only rack-1a tried, PodGroup `1 Allocated, 1 Pipelined`, no pod running after 20 s (4 of 4 runs); both run 1–2 s after the terminating pod is force-deleted.

Reproduction, passes on `0edb15aad`, in-repo helpers only (imports left out):

```go
// One zone of two racks of two nodes with 8 CPUs. Two SubGroups of one pod of 4 CPUs.
//   - rack 0: 4 CPUs in use on node 0, a terminating pod holds all of node 1.
//     One SubGroup fits now, the other one once that pod has gone.
//   - rack 1: 4 CPUs in use on node 0. Both SubGroups fit now.
// Trying all: rack 0 scores 100 + 0, rack 1 scores 50 + 75. Ranking: each SubGroup
// alone fills rack 0 to 16/16 and rack 1 to 8/16, so rack 0 ranks first.
func TestP6ReproWaitsWhereItWasBound(t *testing.T) {
	terminating := util.BuildPod(searchTestNamespace, "terminating", rackTreeNode(0, 0, 1), v1.PodRunning,
		api.BuildResourceList("8", "8Gi"), searchTestOccupantJob, nil, nil)
	terminating.DeletionTimestamp = ptr.To(metav1.Now())
	tests := []struct {
		name      string
		keys      []string
		wantBound int
		wantRack  string
	}{
		{name: "no argument", wantBound: 2, wantRack: rackTreeRack(0, 1)},
		{name: "ranking for the SubGroups", keys: []string{conf.EnableHyperNodeRankVerifyKey}, wantBound: 2, wantRack: rackTreeRack(0, 1)},
		{
			name:      "ranking for the job",
			keys:      []string{conf.EnableHyperNodeRankVerifyKey, conf.EnableSubGroupJobRankVerifyKey},
			wantBound: 0, // one task is held and one waits, both in rack 0
			wantRack:  rackTreeRack(0, 0),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tree := newRackTree([]int{2}, 2, api.BuildResourceList("8", "8Gi", api.ScalarResource{Name: "pods", Value: "10"}))
			podGroup, pods := searchTestSubGroupJob(2, 1, api.BuildResourceList("4", "4Gi"))
			pods = append(pods, searchTestOccupants(0, 0, []int{4})...)
			pods = append(pods, terminating.DeepCopy())
			pods = append(pods, searchTestOccupants(0, 1, []int{4})...)
			fixture := searchFixture{tree: tree, podGroups: []*schedulingv1beta1.PodGroup{podGroup}, pods: pods}

			ssn := fixture.execute(t, &searchCallbacks{}, tt.keys...)

			job := ssn.Jobs[searchTestJobID()]
			assert.Len(t, job.TaskStatusIndex[api.Binding], tt.wantBound)
			for _, task := range job.Tasks {
				assert.Equal(t, tt.wantRack, tree.rackOfNode[task.NodeName], "rack of %s", task.Name)
			}
		})
	}
}
```

The full version, with the fit bound and the tie-break as a fourth row, is `TestP6ReproWaitsWhereItWasBound` in `evidence/p6/regression-review/probe/zz_p6_targeted_test.go`.

Why I call it a regression although the guide mentions it: the phase requires that a job placed with the switch off is placed with it on, and waiting for a pod that may never go is not that; the guide presents it as symmetric, which it is not; and it follows from how the rank is computed, not from ranking as such.

Suggested fix, for jobs with SubGroup policy only (the ranked search of a job without SubGroups is exact and must not change): in `verifyRankedForJob`, when a trial leaves the job pipelined but not ready and candidates of the layer remain, release it, remember the candidate and go on; keep the first candidate in which the job is ready; if there is none, try the remembered candidate again and keep that trial (a new trial, not a replay, so per-allocation plugin state is that of the kept trial). The extra trials are paid only when the best-ranked candidate can only wait.

**(test)** I tried this in a scratch worktree (`evidence/p6/regression-review/r1-fix-prototype.diff`, 30 lines in `verifyRankedForJob`; not reviewed, not a proposal for the final shape). On sample A, with against without the switch:

| | `0edb15aad` | with the prototype |
|---|---|---|
| bound without the switch, only waiting with it | 19 | 0 |
| only waiting without the switch, bound with it | 0 | 6 |
| lost placements, constraint violations, differences for unplaced jobs | 0 | 0 |
| placed elsewhere | 224 | 211 |
| task attempts with the switch, all cases | 46,081 | 46,323 |
| the runs without the switch | — | identical to `0edb15aad` (12,000 sessions) |
| in-repo tests of `actions/allocate` | pass | pass |

If the behaviour is kept instead, the guide must drop "and the reverse" and say that the job can stay pending for as long as the pod terminates.

## 5. Guide notes and commit messages against observations

Checked and found as written: the dependency and that the other switch is not turned on; what is ranked by what, including the pods outside SubGroups (Kind `zones`: `zone-1=150, zone-2=112.5` is 3 × 8/16 and 3 × 6/16, ×100); the example of the two zones (Kind `differs`, and the in-repo test it comes from); no replay, also for a single candidate; the fallback for a tier that cannot be ranked; ties; an unplaced job reports the same; a leftover pod is `Unschedulable`; the cost sentence; the cache sentence; the benchmark table of `bfc788f3f`.

Too wide or incomplete:

1. **"…so a job can wait in the HyperNode that ranks first where it would be bound in another one without the argument, and the reverse."** The reverse did not occur in 18,000 scenarios (R1).
2. **"A job that is placed without the argument is placed with it."** True for a job in a given cluster (0 of 13,145). Missing: "placed" includes waiting (R1), and the jobs searched after it can be placed or not placed differently (S2). The same sentence is in the message of `bfc788f3f`.
3. **"The tier is the same."** True for the candidate tier. The HyperNode recorded on the PodGroup can be at another tier for a job that already runs in part or is elastic (S3).
4. **"…logs a warning in the first session that runs with such a configuration."** Also again each time the configuration returns to that state, and after every scheduler start. The commit message has it right.
5. **"The plugins that score HyperNodes are asked once for every candidate and every SubGroup with pods to place."** Once per ranked tier and per visit of the job, so again in every session for a pending job (Kind `nofit`: the rank is logged every session), and each call is about one HyperNode alone (S5).

Not wrong, worth adding: the sentence about a ResourceClaim holds for a `WaitForFirstConsumer` volume as well, and without any argument such a claim does not bind at all for a job with SubGroups, whichever zone is chosen, because the SubGroup's own search replays too (Kind `pvc`).

## 6. The implementer's two caveats

**(1) Surplus SubGroups can be fewer.** Confirmed (test, Kind); see S1. It goes both ways with the same weight in random scenarios, so the switch does not waste capacity on average; for a single job with hard topology the loss is lasting. The implementer's own run restricted to such jobs (93 of 2,386 differ, 61 more, 32 fewer) and mine (24 of 861, 11 more, 13 fewer) disagree on which direction dominates; both samples are small, and the generators differ.

**(2) The cache record of a placed job without hard topology names only the chosen HyperNode's nodes.** Confirmed, and confirmed as existing before P6:

- (static) `candidateStaysReachable` returns false for every other candidate when the unit has no hard topology, in `allocate.go` at `2006640ed`, `6cbb5f4c3` and `0edb15aad` alike.
- (test) `TestP6CacheLeftover`, one file that runs on all three trees. A job without topology of its own, three SubGroups of one pod limited to a rack each, `minSubGroups` 1. Rack 0 has 6 CPUs left, 3 per node; rack 1 is empty. The pod of 5 CPUs fails in rack 0 on node level, the small ones are placed there, rack 0 wins the second visit.

| Tree | Arguments | Record after session 1 | The 5-CPU pod in sessions 2–4, no event |
|---|---|---|---|
| `2006640ed` (base) | none | `predicates-resource-fit`, the pod, hint keys of the two nodes of rack 0 | skipped by the cache, stays pending |
| `6cbb5f4c3` | none; tie-break; + rank-verify | the same | the same |
| `6cbb5f4c3` | + fit bound | not recorded (a HyperNode was left out) | bound in rack 1 in session 2 |
| `0edb15aad` | none; tie-break; + rank-verify; + the switch | the same as the base | the same as the base |
| `0edb15aad` | + fit bound | not recorded | bound in rack 1 in session 2 |

So the pod fits rack 1 at once and is suppressed until something happens on the nodes of rack 0 or to the pod itself, or until the cache gives up the record (5 minutes by default). Without the gate it is bound in the next session. This is what the implementer suspected from reading `ComputeSkip`; the real `JobCache` does it. P6 does not make it worse: with the switch fewer placed jobs are recorded at all (S6). It needs a fix of its own; the proposed test is in §7.

Records for jobs with nothing left pending (a rejection collected in one rack before the SubGroup went to another) exist with and without the switch and suppress nothing.

## 7. Regression coverage

**Pinned in-repo** (each fails when the switch is forced on or off, §2):

| Behaviour | Test |
|---|---|
| The key, the dependency, the warning once and again | `TestParseArgs` |
| The score | `TestRankHyperNodesForSubGroupJob` |
| Which zone, and the tier that cannot be ranked | `TestAllocateForJobSubGroupScores` |
| The same jobs are placed (benchmark cases, best zone tainted, room in total and in no rack, a rack that scores negative infinity) | `TestAllocateRankVerifySubGroupJobPlacesTheSameJobs` |
| Trial and event counts; a single zone is not replayed | `TestAllocateRankVerifySubGroupJobCallbacks` |
| ResourceClaim | `TestAllocateRankVerifyWithResourceClaim` |
| Reports of a job that fits no zone, × fit bound | `TestAllocateRankVerifySubGroupJobFitErrors` |
| A job that waits; nomination; leftover task; cache | rows in `TestAllocateRankVerifyPipelinedJob`, `…Nomination`, `…LeftoverTasks`, `…UnschedulableJobCache`, `TestAllocateFitBoundPlacedJobCache` |

**Not pinned; proposed tests:**

1. `TestAllocateRankVerifySubGroupJobWaitsOrBinds` — the R1 scenario; pin whichever behaviour is decided.
2. `TestAllocateRankVerifySubGroupJobSurplusSubGroups` — S1: the job that needs 2 of 4 SubGroups, 8 tasks against 4.
3. `TestAllocateRankVerifySubGroupJobNextJob` — S2: two jobs, the second one's placement with and without the switch.
4. `TestAllocateRankVerifySubGroupJobRunningPart` — S3: a job without hard topology of which one SubGroup runs; where the rest goes and what is recorded for the job.
5. `TestAllocateRankVerifySubGroupJobRandomPlacement` — a seeded property test: no job loses its placement, SubGroups and jobs stay inside their tiers, an unplaced job reports the same.
6. `TestAllocateRankVerifySubGroupJobScoreCalls` — S5: one call per candidate and SubJob, one HyperNode per call, none for a tier of one candidate.
7. `TestAllocateRankVerifySubGroupJobSecondVisit` — an elastic job: the second visit ranks over the SubJobs still in the worksheet.
8. `TestAllocateRankVerifySubGroupJobReload` — one `Action`, real allocations, the switch toggled between sessions.
9. `TestAllocateRankVerifySubGroupJobWithPVC` — a `WaitForFirstConsumer` claim in a job with SubGroups; Kind shows the fix, no unit test does.
10. `TestAllocateLeftoverTaskOfJobWithoutTopologyIsNotSuppressed` — caveat 2, for the separate fix: with the real `JobCache`, the 5-CPU pod is bound in the second session.
11. A metrics assertion for the `e2e_job_scheduling_*` gauges.

## 8. Kind

Part B ran every configuration on a cluster of eight workers; `kind/p6/results-p6/compare.txt` has the checks. What it adds to this analysis:

- the unmodified image with the new keys set behaves as without them, and the P6 image without arguments as the unmodified one;
- `alone` equals `off` and logs the warning once in a whole run;
- `on` tries one zone where the others try two, picks zone-1 where they pick zone-2 in `differs`, falls back to zone-2 after zone-1 fails in `bestfails`;
- `nofit`: what the PodGroup and the six pods report is byte for byte the same in `off`, `rank` and `on`;
- `pvc`: see the matrix;
- `elastic`: 8 pods against 4;
- `waits`: R1, see §4;
- the toggle: see the matrix.

`compare.sh` has one check that is not met, the one of `waits`, so `kind/p6/verify.sh` ends with status 1 on this commit.

Found there and not part of P6: a scheduler that sees a HyperNode deleted while its parent still lists it keeps an entry without nodes for it, tries every job in it (`There is no node in hyperNode`) and counts it as a candidate until it restarts. The unmodified image does the same. Details and reproduction in the Kind report.

Not on Kind: S2, S3, nomination with real preemption, DRA, the cache gate, a metrics scrape.

## 9. Unverified risks

- **Nomination and preemption.** Only the in-repo test, one scenario per shape. That a nomination prepared by gangpreempt for a HyperNode that is not the best-ranked one is dropped more or less often than before was not measured.
- **Other scoring plugins.** All my runs use network-topology-aware (and a probe plugin with constant per-HyperNode scores). S5 is argued from the call shape. The other in-tree plugin with `HyperNodeOrderFn`, group-topology-affinity (preferred PodGroup anti-affinity), was not in my tiers; the design (§4.8.4, row for step 8) names two consequences for preferred terms at the job level, and neither was observed here.
- **Plugin layouts.** One tier layout; no `sla`, `proportion` quota, `tdm`, extender.
- **Scale.** At most 27 nodes in my scenarios and 8 on Kind; the benchmark covers 1,024 nodes for cost only. Node sampling inside large HyperNodes was not exercised.
- **Metrics and events.** Read in the code; the pod patch rate was observed on Kind for one pending job only.
- **R1's frequency in production** depends on how many pods are terminating and for how long; my 2.5 % is for one terminating pod in a cluster of at most 27 nodes.
- **S1's direction.** Balanced in two small samples that disagree on the sign.
- **`minResources` larger than the requests, PodGroup anti-affinity, gates** together with the switch: the first is in the generator, the other two are not.
- **Caveat 2** is unfixed and independent of the switch.

## Run record

- **Worktrees.** Detached worktrees of `review/015-p6`, `review/015-p4` and `2006640ed` under `<workspace>/.015-p6-regress-scratch/` (my rules forbid `/tmp`), plus a clean one of `review/015-p6` for the image and the forced-on suite. `TMPDIR` and `GOTMPDIR` pointed there. All are removed at the end (see the Kind report for the cleanup).
- **Probe files** (`evidence/p6/regression-review/probe/`), copied into `pkg/scheduler/actions/allocate` of my worktrees only: `zz_p6_fixture_test.go` and `zz_p6_probe_test.go` (the differential, identical on both trees: SHA-256 `28bde1e9…` and `3f00e215…`), `zz_p6_cache_test.go` (caveat 2, on three trees), `zz_p6_targeted_test.go` (options, reproductions, call shapes, unrankable tier; P6 only), `zz_p6_kindproto_test.go` (the Kind scenarios on the fixtures), `zz_p6_one_test.go` (one case with the scheduler log).
- **Commands.**
  - `go test -c -o <tree>.test ./pkg/scheduler/actions/allocate/`, then `analysis/run_traces.sh` → `P6_OUT=… P6_FIRST=… P6_COUNT=… P6_VARIANTS=… P6_CACHE=0|1 <tree>.test -test.run 'TestP6Trace$'`
  - `uv run --no-project python analysis/trace.py equal|equalv|pair|show …`, and `tier.py`, `elastic.py`, `running.py`, `waits.py`
  - `P6_CACHE_PROBE=1 go test -run 'TestP6CacheLeftover$' -v` on the three trees
  - `P6_TARGETED=1 go test -run 'TestP6Options$|TestP6Repro|TestP6ScoreCalls|TestP6UnrankableTier' -v`; `P6_RELOAD=1200 go test -run 'TestP6Reload$'`
  - `tools/go-test-with-options.sh <worktree> '<options>' -p 2 -count=1 -v ./pkg/scheduler/actions/allocate/` for five option sets; the same with `-run '^$' -bench 'BenchmarkAllocateWithHyperNodeSearch/(success|failure)/(subgroup|fragmented)' -benchtime=3x`
  - `go test -p 2 -count=1` of `allocate`, `conf`, `framework`, `gang`, `network-topology-aware` at AFTER
- **Counts.** Off-equivalence: 42,000 sessions on BEFORE and 72,000 on AFTER with the cache gate, 10,500 and 18,000 without. On/off: the on and off variants of those files plus 24,000 sessions. The trace files (0.5 GB) are not kept; their SHA-256 are in `evidence/p6/regression-review/traces-sha256.txt`, the statistics in `pair-*.txt`, `waits.txt`, `targeted.txt`, `cache-leftover.txt`, `benchmark.txt`. The whole set was written twice, the second time after the last change to the probe files, with the same SHA-256.
- **Limits kept.** At most 3,000 sessions per test process (250 cases × 12 variants, 400 × 7, 1,500 × 2); `go test -p 2`; two test processes at a time.
- **Not done.** No push, issue or PR. No change to production code, to existing worktrees or branches.
