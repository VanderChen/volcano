# P9a (`subJobOrderRetryEnable`) — independent code review

- Diff reviewed: `1a520955f..21618f104` of `<workspace>/volcano`
  (branch `feat/015-topology-filter-rank-verify-impl-p9a-order-retry`, 5 commits).
- Method: **reading only**. No slot for heavy jobs was given, so nothing was built and no test was run. Every statement
  in this report is an observation from reading the code at `21618f104`, except the few lines in
  [What I ran](#what-i-ran), which are read-only `git` commands.
- I did not write or change any code. The only file I wrote is this report.
- Read worktree: `<workspace>/.015-p9-review-scratch/wt` (detached at `21618f104`), removed at
  the end. It was not put under `/tmp` as the prompt asked, because my session is not allowed to write under `/tmp`.
- `file:line` references are to `21618f104`. `allocate/` stands for `pkg/scheduler/actions/allocate/`.

## 1. Verdict

**No must-fix finding.** By reading, the retry cannot leave an illegal or inconsistent state: a trial of the retry is
the search's own `tryJobInHyperNode` with another order of the subJobs, on the same candidates, the same node view and
the same subJob-level search, so tiers and usable nodes are enforced by the code that enforces them for the search;
every failed trial is discarded before the next one starts; the kept trial is merged as it is and never replayed; a job
is committed only when it is ready. A failed retry puts back everything a user or a later session can see. With the
argument off the changed lines do nothing (nil receiver, a queue wrapper without an order, one early `continue`). The
number of trials per candidate is bounded by a counter that is checked before every step, independent of the promotion
logic.

**Five should-fix findings**, none about legality: (1) the retry takes the order of the worksheet for "tried by the
search" although the search can handle the leftover pods of a SubGroup before the next SubGroup, so a job that the
design's rule places stays unplaced without a single trial; (2) the user guide states the cost only for the most
favourable configuration and says nothing about the log volume at the chart's default verbosity or about the other
jobs waiting; with the argument alone the factor is the same on a larger base (32 SubGroups: 0.59 s → 15.2 s
measured; 128 SubGroups: about 18 minutes for one session, extrapolated); (3) the sentence
of the user guide about the guaranteed class is too wide; (4) decision D1 is not what `subGroupJobRankVerifyEnable`
promises within a tier, and the user guide does not say so; (5) four behaviours that matter have no committed test.
The rest are notes. **I recommend that P9a is not offered to users on its own**: with every SubGroup a kind of its own,
one pending job of *k* SubGroups multiplies its search by *k* in every session, and a session does not end before its
retries do.

## 2. Findings, most severe first

Severity: **must-fix** = wrong placement, inconsistent state, off-path change, unbounded cost, wrong cache record;
**should-fix**; **note**.

### Finding 1 — should-fix — the order of the worksheet is taken for tried, but the search did not handle the subJobs that way

`allocate/order_retry.go:509` (`promoted.remember(nil, candidate.blocked)`), used at `order_retry.go:350`.

**What is wrong.** Before the first step in a candidate, the retry records the subJobs that the search's trial blocked
under the key of the worksheet order. When a later step produces that order, no trial is made: "the step is made with
what that trial found" (decision D7). That is sound only if the search's trial handled the subJobs as a trial of the
retry in that order would. It does not always:

- A trial of the retry hands a subJob that was placed and has pods left out again **after every other subJob**
  (`trialSubJobs.push`, `order_retry.go:167`; decision D4).
- The search pushes such a subJob back into the worksheet's priority queue (`allocate.go:806`), which hands it out
  again **before** a subJob that was not handled yet whenever the queue prefers it. The queue compares
  "required before not required" and then `ssn.SubJobOrderFn` (`allocate.go:384`–`394`), and the `priority` plugin
  (`plugins/priority/priority.go:91`), which is the first plugin of the default configuration
  (`installer/helm/chart/volcano/config/volcano-scheduler.conf`), prefers the subJob whose pods have the higher
  priority, ready or not. The `gang` plugin (`plugins/gang/gang.go:165`), which puts a ready subJob last, is asked only
  when the priorities are equal. The fixture of the retry tests (`searchTestTiers`) has `gang` and not `priority`, and
  the pods have no priority, so no committed test and no
  scenario of the differential harness reaches this.

So with SubGroups of different pod priority, the search handles `A(min), A(rest), B`, and the retry believes that the
order `[A, B]`, which a trial of the retry handles as `A(min), B, A(rest)`, was tried.

**Scenario** (the implementer's row "a SubGroup that is blocked for its second pod and is handled first" is the benign
variant; this one loses a placement):

- One rack, one node, 2 CPUs free. Default order of plugins: `priority` before `gang`.
- PodGroup with `minMember: 2` and two policies with `minSubGroups: 1` each. Policy `high`: one SubGroup of three pods
  of 1 CPU, `subGroupSize: 1`, pod priority 100. Policy `low`: one SubGroup of one pod of 1 CPU, without a priority.
- The search, in the rack (and the same in the zone and in the cluster): `high-0` is placed and `high` is ready; the
  queue hands `high` out again before `low` (higher priority): `high-1` takes the second CPU; `high` again: `high-2`
  has no room, blocked; `low`: no room, blocked. Two pods are placed, but policy `low` has no ready SubGroup: the job is
  neither ready nor pipelined. `blocked = [high, low]`.
- The retry: both are promoted, same tier limit, blocked in the same trial, so the order is `[high, low]`, which is the
  worksheet order: "tried". The step is made with `[high, low]` again; both move; the order is the same; the step bound
  (2) is reached. **`retries=0`, `endReason="step_bound"`**, in all three candidates. The job stays unplaced, and
  because no trial was made it is recorded in the unschedulable job cache "as without the argument".
- A trial of the retry in the order `[high, low]` places `high-0`, then `low`, and the job is ready (2 pods, a ready
  SubGroup of each policy). That is the order the design's rule asks for (§4.5.1: the blocked SubGroups go first,
  leftover pods "稍后再放").

**Why it matters.** The retry exists for exactly this: an earlier SubGroup takes the place of a later one. Here it
makes no trial, reports a misleading end, and the user guide's sentence "An order that was tried in the candidate
before is not tried again" is not true of what happened. It is never an illegal placement and never worse than the
argument off.

**Suggested fix.** Remember the search's trial under the worksheet order only when the search handled the subJobs as an
ordered trial does: let `tryJobInHyperNode` note, with the option on and without an order, that it handed out a subJob
for the second time while a subJob of the worksheet had not been handed out once, and skip
`remember(nil, …)` for such a candidate. (Testing "a blocked subJob was placed before" is not enough: the leftover pods
can be placed in full and block only the later SubGroup; the first step then makes a new order anyway, but a later step
can still land on the worksheet order.)

**Test row that catches it** (for `TestAllocateOrderRetry`; expectations after the fix, by reading):

```go
{
	// One rack, one node, 2 CPUs free. The job needs two pods and a SubGroup of each policy. high has three
	// pods and is placed with one; its pods have the higher priority, so the worksheet hands it out again
	// for its second pod before low: the search places high-0 and high-1, and neither high-2 nor low has
	// room. With high first and its other pods last, as a trial of the retry handles them, the job is ready.
	name: "a SubGroup whose other pods the search places before the next SubGroup",
	fixture: func() searchFixture {
		tree, occupants := retryTestTree("4", []int{2}, nil)
		var pods []*v1.Pod
		for i := 0; i < 3; i++ {
			pod := retryTestPod(fmt.Sprintf("high-%d", i), "high", 0, "1", "")
			pod.Spec.Priority = ptr.To(int32(100))
			pods = append(pods, pod)
		}
		pods = append(pods, retryTestPod("low", "low", 1, "1", ""))
		fixture := retryTestFixture(tree, retryTestJob(2,
			retryTestPolicy("high", searchTestRackTier, 1, 1), retryTestPolicy("low", searchTestRackTier, 1, 1)), pods, occupants)
		fixture.tiers = searchTestTiers()
		fixture.tiers[0].Plugins = append([]conf.PluginOption{{Name: priority.PluginName, EnabledSubJobOrder: ptr.To(true)}},
			fixture.tiers[0].Plugins...)
		fixture.plugins = map[string]framework.PluginBuilder{priority.PluginName: priority.New}
		return fixture
	},
	wantNodes: map[string]string{"high-0": node(0), "low": node(0)},
	wantEnds:  map[string]orderRetryEnd{rack(0): {1, succeeded}},
	wantSteps: 2,
},
```

At `21618f104` I expect this row to fail with the job unplaced and
`{rack(0): {0, step_bound}, zone: {0, step_bound}, cluster: {0, step_bound}}` (experiment E1).

### Finding 2 — should-fix — the cost is stated for the cheapest configuration only; log volume and the effect on other jobs are not stated

`docs/user-guide/how_to_configure_scheduler.md:435` (note "The cost is paid only for jobs that fit no HyperNode"), and
the decision whether P9a can stand alone.

**What is wrong.**

1. The note gives one measurement, "43 s instead of 0.4 s", taken with `hyperNodeRankVerifyEnable`,
   `hyperNodeFitBoundEnable` and `subGroupJobRankVerifyEnable`. The argument is documented as independent of the
   others, and a user who sets only this argument gets the search that tries all. The implementer's own numbers
   (`evidence/p9/benchmark-p9a.txt`, commit message of `d9bd85fc7`) for that configuration are: 32 SubGroups 0.59 s →
   **15.2 s** (measured); 128 SubGroups 8.5 s → **about 18 minutes** for one session (not run, extrapolated by the
   factor *k*). Neither number is in the user guide. The benchmark also shows the allocation churn: 15.6 GB and 195
   million allocations for the one 43-second session.
2. A scheduling session handles the jobs one after the other. While one pending job is retried, **no other job is
   scheduled**. The note says the job "takes many times the work" but not that every other job waits for it, in every
   session, for as long as the job is pending (it is never cached: `order_retry.go:556`).
3. The trials of the retry log what every trial logs. At verbosity 3, which is the default of the Helm chart
   (`installer/helm/chart/volcano/values.yaml:257`, `scheduler_log_level: 3`), a trial writes a line for the job, a
   line or two for every subJob, and several lines for every task that is tried, allocated and discarded
   (`allocate.go:792`, `:850`, `:1025`, `:1381` and the other `V(3)` lines of `allocateResourcesForTasks`, of `Statement.Allocate` and of
   `Statement.Discard`). The log volume of a pending job is multiplied by the same factor *k*: for the measured job,
   about 260,000 task attempts in a session instead of 2,000, each with several lines. The user guide does not
   mention it.
4. The implementer's report says "I recommend not enabling the argument on clusters with jobs of many SubGroups before
   P9b". The user guide does not carry that recommendation.

**Scenario.** Cluster of two zones of 128 racks; default search; one job of 2 policies × 64 SubGroups that is one rack
short in each zone, pending for an hour. Without the argument each session spends 8.5 s on it. With the argument alone
each session spends about 18 minutes on it; every other job of the cluster is scheduled once per 18 minutes; the
scheduler log grows by the same factor.

**What I ask for.** (a) State in the user guide the cost with the argument alone, the fact that the session does not
end before the retries do, the log volume at verbosity 3, and the recommendation. (b) A decision by the coordinator,
recorded in `PROPOSAL_COMMIT.md`: P9a is not released or proposed upstream without P9b (kinds, doubling, "an
interchangeable order is tried once"), which is what the design has against this cost (§4.5.2: *D* = 16 instead of 256
for 2 × 128 SubGroups, and no trial at all for a job of one kind). The cost is bounded by construction (section 3.4),
which is why this is not a must-fix; it is still a factor that stalls a scheduler.

**Test row.** None; the benchmark rows exist. A benchmark row for the search that tries all with the argument, at 32
SubGroups, is in the commit message but its 128-SubGroup counterpart was never run.

### Finding 3 — should-fix — the guaranteed class in the user guide is wider than what holds

`docs/user-guide/how_to_configure_scheduler.md:424` ("For one kind of job the retry places the job whenever one of its
candidates has room for it …").

**What is wrong.** The sentence names the class as: same requests, same usable nodes, nothing but free resources
limits the pods, every SubGroup has the same number of pods, the job needs all of them, tiers may differ. It does not
say that every SubGroup must be placed with all its pods at once, that is, that `subGroupSize` equals the number of
pods of the SubGroup. When `subGroupSize` is smaller, a SubGroup chooses its HyperNode for `subGroupSize` pods
(`allocateResourcesForTasks` stops when the subJob is ready, `allocate.go:1473`), is recorded in that HyperNode, and
its other pods must fit the same HyperNode later. No order of the SubGroups changes which HyperNode the first pods
choose. The committed test of the class (`TestAllocateOrderRetryOfEqualSubGroups`) always sets `subGroupSize` to the
number of pods, so it does not cover this.

**Scenario** (inside the class as worded). Three racks of one node with 8 CPUs and 2 GPUs. Rack 0: 6 CPUs used, 1 GPU
free. Racks 1 and 2: 2 CPUs used, 2 GPUs free. Job with `minMember: 4`; one policy, rack tier, `subGroupSize: 1`,
`minSubGroups: 2`; two SubGroups of two pods, each pod 1 CPU and 1 GPU. A placement exists: one SubGroup in rack 1, the
other in rack 2. The HyperNode score of `network-topology-aware` counts the resources that have a binpack weight (CPU
and memory by default), so rack 0 scores highest for both SubGroups. The search: the first pod of SubGroup 0 takes rack
0; SubGroup 1 takes rack 1 with both pods; the second pod of SubGroup 0 must go to rack 0 and has no GPU: blocked. The
job has 3 of 4 pods. The retry: `blocked = [SubGroup 0]`, which is first already: `promoted_subgroup_blocked_again`
after 0 retries. With SubGroup 1 first the same happens to SubGroup 1. The job is not placed, with or without the
argument (experiment E2 confirms or refutes the scores I assumed; the mechanism does not depend on them).

**What I ask for.** Add the condition to the sentence, for example: "every SubGroup has the same number of pods and is
placed with all of them at once (its `subGroupSize` is the number of its pods)". Add the scenario as a row that shows
the job outside the class is not placed, or leave it to the documentation.

### Finding 4 — should-fix (a decision, and a sentence in the user guide) — within a tier a waiting trial is kept although the next candidate would bind the job

`allocate/order_retry.go:531` (`jobTrialSucceeded` → keep), decision D1.

**What is wrong.** The first trial of the retry that works is kept, also when it leaves the job only waiting. Across
tiers that is what the search does (a narrower tier in which the job can wait is preferred to a wider one in which it
is bound), and the user guide says so. **Within a tier** it is not what a user of `subGroupJobRankVerifyEnable` was
told: the table row of that argument says "keep the first one in which it can be bound, or else the first one in which
it can wait". The retry keeps the first candidate, in the order the search tried them, in which any order leaves the
job waiting, and never looks at the other candidates of the tier. The user guide's sentence on this
(`how_to_configure_scheduler.md:405`–`410`) mentions only "also when another order would bind it in the cluster".

**Scenario in which D1 is worse than following P6 within the tier.** One zone, racks 0 and 1; the job has no topology
of its own, so the racks are its first candidates. In rack 0 the order "y first" leaves y allocated and x waiting for a
pod that is terminating and hangs on a finalizer. In rack 1 the same order binds both pods at once. Rack 0 is tried
again first (it is first by name; with a rank, take the case that it also ranks first). The retry keeps the waiting trial in rack 0. In the next session the trial of the
search fails again, the retry finds the same waiting trial again, and so on: the job never reaches rack 1 while the pod
in rack 0 is terminating, and it holds y's node in every session without running.

**Scenario in which the alternative is worse.** (a) "Keep only a trial that makes the job ready" (the variant the
implementer measured): in a cluster where every candidate needs room that is being released, the job is never placed,
holds nothing, and jobs handled after it take the idle nodes it would have held; when the terminating pods are gone the
room is taken. That is what pipelining exists to prevent. (b) "Prefer a binding trial within the tier, as P6 does":
the waiting trial must be discarded and run again when no candidate binds the job; with random ties (tie-break off)
the second run can differ, and the remaining candidates of the tier cost up to *k* more trials each, every session,
for a job that can only wait.

**My opinion.** D1 is acceptable for P9a: it is the design's "成功就采用", it is what the search that tries all does
(it chooses among the candidates in which the job is ready or waiting by score, not by readiness), and it is never
worse than the argument off for the job itself. Two things are needed: the user guide must say that the retry does not
prefer a candidate in which the job would be bound, **also within a tier and also with
`subGroupJobRankVerifyEnable`**, and that a job the retry leaves waiting holds its nodes in the session without
running; and the coordinator should record whether P9b/P9c should follow P6's preference within a tier (I lean to yes,
for consistency, at low priority).

**Test row.** `TestAllocateOrderRetryKeepsWaitingTrial` pins the cross-tier case only. Add: "the first rack is being
released and the second rack is free" with the three searches: the job waits in the first rack (current behaviour), so
that a later change of the rule is a visible change.

### Finding 5 — should-fix — behaviours without a committed test

See [section 5](#5-missing-tests); the first four rows are the ones I would not ship without.

### Notes

**N1 — within a tier the candidates are tried again in the order the search tried them.** That is by name where the
tier was not ranked (the default for a job with SubGroups: `rebuildGradientsByTier` sorts a tier by name,
`framework/session_plugins.go:1469`) and by rank with `subGroupJobRankVerifyEnable`. The first one in which an order
works is kept; scores are not looked at. Jobs that the retry places therefore gather in the candidates with the
smallest names. Not a defect, and cheap; the user guide should say it (it says only "from the narrowest tier to the
widest").

**N2 — a failed trial of the retry drops nominations for the trials after it.** `allocateFromNomination` drops the
nomination of a subJob that cannot use it "for good" (`allocate.go:1146`–`1148`). The retry restores the nominations only when
every trial failed (`order_retry.go:477`). When order 1 fails and drops the nomination of a SubGroup and order 2 is
kept, that SubGroup is placed by order 2 without its nomination, and SubGroups that the kept trial does not place lose
theirs for later sessions. The search behaves the same across candidates, a nomination is a hint, and nothing illegal
follows. P6 chose to restore the nominations before it tries a waiting candidate again; restoring them before every
trial of the retry (the value is already captured) would make each order start from what the search left. Worth a line
in the report of decisions.

**N3 — metric and summary line.** (a) `volcano_subjob_order_retries_total` counts candidates, not retries; the help
text and the documents say so, but the name will be read as a number of retries. A metric name is hard to change after
a release; `…_retry_candidates_total` would say what it counts. (b) There is no metric for the number of trials the
retry made, which is the cost; an operator can see how often the retry ran but not what it cost. (c) A candidate in
which no trial was made (`retries=0`: the first order is the worksheet order) is logged as "Tried job in hyperNode
again" and counted; the help text "was tried again" is not true of it. (d) The label has five fixed values and
unknown values are dropped (`metrics/metrics.go:364`): cardinality is bounded. Registration through `promauto` is as
for the other counters. (e) At `V(3)` there is one summary line per candidate with a blocked subJob per session; for a
job without a topology of its own and without `minResources` that is one line per rack of the cluster, each with the
list of promoted subJobs (up to *k* IDs).

**N4 — what a failed retry does leave** (all harmless, listed for completeness; none is visible in pod or PodGroup
status): the job can be marked dirty where the search did not mark it (`updateJobAllocatedHyperNodeFromSubJob`,
`allocate.go:1544`, when a trial of the retry places a subJob with a network topology that no trial of the search
placed); the gauges `e2e_job_scheduling_duration` / `…_last_time` are updated by every allocation of a trial
(`allocate.go:1640`), as they are by the trials of the search; a task with the queue-allocation gate can be queued for
gate removal by a trial of the retry (`allocate.go:1358`), as by a trial of the search; `alloc.leftOut` keeps what the
trials of the retry added (it is read only for the cache record of a job that is then kept out of the cache);
uncacheable marks made inside trials stay (the job is uncacheable anyway).

**N5 — rule 4 of the cache rules, as written in the design, is wider than what is implemented.** Design §4.4:
"重试里做过试放而作业在会话结束时仍有任务没调度的，写不可缓存的标记" — a job for which the retry made trials and
that still has unscheduled tasks at the end of the session. Implemented: only the job that the retry does not place
(`order_retry.go:554`). A job that the retry places and that has pods left is recorded under the normal rule. I find
this sound, for a reason that should be written down: a job that is ready never enters the retry (a trial that places
anything succeeds, a trial that places nothing has no blocked subJob), so what is recorded for its leftover pods is
used exactly as for a job the search placed; and a job that the retry leaves waiting has, in the ordinary case, pipelined tasks
and is forgotten by `reconcileUnschedulableCache`.

**N6 — `needsEverySubJob` and "front unplaced" rest on two assumptions.** (a) The `gang` plugin's meaning of
`minMember` and `minSubGroups`; with `sla` or `tdm` in an earlier tier than `gang`, `JobPipelined` can be true without
`gang` being asked, and the retry can give a candidate up although the job could wait there. The implementer's report
says so (§11). (b) "A subJob that cannot be placed while nothing else of the job is placed cannot be placed in any
order" is false for a SubGroup whose pods have a required pod affinity to pods of another SubGroup of the same job. It
is the design's rule; the consequence is a lost placement, not a wrong one. The header comment
(`order_retry.go:98`–`99`, "no order places it in the HyperNode") states it without the exception.

**N7 — D7 with random ties.** With `deterministicTieBreakEnable` off a trial is a draw; "tried" then means "tried with
one draw". Skipping the order loses a second draw, nothing else. No test runs the retry without the tie-break
(section 5).

**N8 — off path.** By reading, nothing runs with the argument off except: the `V(3)` line "Search options of the
allocate action changed" has one more key (`allocate.go:220`), printed only when an option changes, as every earlier
phase did; `jobTrial` has two more fields. The implementer discloses the log key.

**N9 — the search with the argument on, for jobs that cannot be retried.** A job without SubGroup policy can never have
a blocked subJob in a failed trial (its only subJob is ready or pipelined exactly when the job is), yet the notes are
made for it and keep the rejections of every failed candidate until the search ends (`order_retry.go:234`–`242`). The
cost is a map entry per failed candidate; `job.ContainsSubJobPolicy()` in `allocate.go:578` would make it nothing.

**N10 — the harness in `evidence/p9/harness/`.** See [section 8](#8-the-differential-harness).

## 3. Checked and found sound

### 3.1 Exit paths

`retryWithOtherOrders` (`order_retry.go:491`–`559`):

| Path | What happens | Verdict |
|---|---|---|
| no notes (argument off) or no candidate with a blocked subJob | returns nil before touching anything | sound; the caller records the job as before |
| a candidate ends before any trial (`next` returns an end at once) | one summary line and one count; next candidate; if no trial is made in any candidate, nothing was changed, nothing is restored, no uncacheable mark | sound |
| a trial works (`:531`) | `keepJobWinner`; all statements of the trial are merged into one; the worksheet of the trial is taken over; `adoptJobWinner` with the rejections of the layer and of the kept trial; returned to `allocateForJob`, which calls `placedWithLeftOut` and returns the statement; the caller commits it when the job is ready and leaves it applied when the job waits, as for a job the search places (`allocate.go:497`) | sound; same sequence as `keep` in `verifyRankedForJob` (`rank_verify.go:443`–`451`); no replay |
| a trial fails (`:540`) | every statement of the trial is discarded, in the order the search discards them; rejections appended; "front unplaced" ends the candidate; otherwise the blocked subJobs are remembered and the loop goes on | sound; a trial that ends at the front has no statement (`allocate.go:817`–`821`) |
| all candidates end without a kept trial (`:554`) | `left.restore`, uncacheable mark, nil; `allocateForJob` records the rejections (dropped at session close because of the mark) | sound |

`tryJobInHyperNode` with an order (`allocate.go:776`–`829`): the loop ends when the sequence is empty, when the job is
ready, or at the front subJob that cannot be placed; all three run `leaveIn` (the subJobs that were not handed out go
back into the queue of the trial's worksheet, as the search leaves them) and `RecoverSubJobStatus`. A subJob is pushed
back only after a statement with at least one operation, so the loop is bounded by the number of tasks.

The trial before the retry: in the search that tries all every trial is discarded right after it
(`allocate.go:664`–`666`); in the ranked search by `discard` (`rank_verify.go:436`–`441`), also the second trial of a
waiting candidate (`:493`); `diagnosis.restoreJob()` (`:495`) runs before the retry. The retry starts from a session in which
no task of the job is allocated by a trial, and captures what the search left after that.

### 3.2 State after a failed retry

| State | Changed by a trial of the retry | Put back by |
|---|---|---|
| `job.JobFitErrors`, `job.NodesFitErrors` | yes | `searchLeft.restore` (`:469`–`470`); every trial starts with a new map, so the captured one is not written to |
| `task.LastTransaction` (every task) | yes, by a discard | `restore` (`:472`) |
| `task.Pod.Spec.NodeName` (written by `Statement.Allocate`, not cleared by a discard) | yes | `restore` (`:473`–`475`) |
| task status, `NodeName`, `JobAllocatedHyperNode`, `EvictionOccurred`; node `Idle` / `Used` / `Pipelined`; plugin state through event handlers | yes | `Statement.Discard` (allocate and deallocate, pipeline and unpipeline in pairs) |
| `job.AllocatedHyperNode`, `AllocatedHyperNodeDirty`, `subJob.AllocatedHyperNode` | yes | `RecoverSubJobStatus` at the end of every trial (`allocate.go:826`) |
| `subJob.NominatedHyperNode`, `Pod.Status.NominatedNodeName` | yes (dropped by a trial that cannot use them) | `nominations.restore` (`:477`); only subJobs with a nominated HyperNode can lose a nomination, and those are captured |
| Recorder: decisions for the subJobs | cleared for the candidate before every trial, written by the trial | `RestoreSubJobDecisions` (`:478`); not observable for an unplaced job, as the implementer says |
| Recorder: job decision, placement, snapshots | no | — |
| worksheet of the job and of its subJobs | no: trials work on clones (`allocate.go:791`, `:1023`) | — |
| node view of the job (`alloc.view`) | no: the filters are asked once per search, the answers are kept | — |
| tie rounds | no: read only | — |
| `alloc.leftOut` (fit bound, `unexplained`) | yes | not put back; read only for the cache record of a job that is marked uncacheable |
| unschedulable job cache | marked uncacheable | intended |
| later jobs of the session | see the nodes and plugin state as after the search | — |

### 3.3 Off path

Every changed line outside `order_retry.go` (`allocate.go`, `rank_verify.go`, `recorder.go`): with the argument off
`retryNotes` is nil (`allocate.go:577`), `beginLayer` and `failedTrial` return at once on the nil receiver,
`retryWithOtherOrders` returns nil at once; `tryJobInHyperNode` gets a nil order, `subJobsOf` returns a wrapper around
the queue of the trial's worksheet without an allocation, `pop` / `push` / `empty` are the queue's, `leaveIn` loops
over nil; the added `continue` after a placed subJob and `if !alloc.options.orderRetry { continue }` after an unplaced
one leave the loop as it was. The new Recorder methods are not called. The argument is read into a fresh
`searchOptions{}` at every `Execute` (`allocate.go:196`, `:215`), so a removed key is off; `TestParseArgs` runs its
rows on one action and the row after "nor does a fourth one" expects the zero options.

### 3.4 Termination and cost

- Trials per candidate ≤ `maxSteps` = number of subJobs of the worksheet, by construction: `next` checks
  `p.steps >= p.maxSteps` before every `p.steps++` (`order_retry.go:345`–`348`), every pass of its loop returns or
  makes a step, and a trial is made only after `next` returned an order. This does not depend on the promoted set, on
  `canMoveForward`, or on a plugin.
- No loop has a bound that depends on plugin behaviour.
- The retry runs once per visit of a job, after all layers; not per layer, not at the subJob level. On a later visit
  of the same job in the session (after a commit) the job is ready, so a trial either works or places nothing, and no
  candidate has a blocked subJob: the retry makes no trial. A job that is ready with running pods is the same.
- A job without SubGroup policy, a job with one SubGroup, a job the search places: no trial of the retry. The first
  cannot have a blocked subJob in a failed trial (N9); the second can only have its one SubGroup blocked for leftover
  pods, which is the worksheet order (a summary line with `retries=0`, no trial); the third does not reach the retry.
- Memory per job: the notes (candidates, rejection slices), one snapshot of fit errors / last transactions / pod
  nodes / nominations / decisions, and per candidate the map of tried orders (at most *k* keys of *k* IDs). All are
  released when the search for the job returns.
- What multiplies besides *k* trials per candidate: the number of candidates. Every candidate of the job in which the
  search placed a subJob and blocked another is retried, including the ones that are too small for the job (every rack
  of the cluster for a job without a topology of its own and without `minResources`). The user guide says so.

### 3.5 The rule against design §4.5.1

Read against the design and against the prototype's `repairJob` / `placeSubJobsInOrder` / `repairLadder`:

- "Blocked": a subJob that cannot be placed after a statement of the trial exists (`allocate.go:817`); a subJob placed
  with its minimum whose leftover pods find no room is blocked. Matches.
- Effective tier limit: the subJob's own hard tier or the candidate's tier, whichever is narrower
  (`order_retry.go:288`–`291`); the cluster's virtual HyperNode has the widest tier. Matches.
- Order inside the promoted set: tier limit ascending, then step descending, then place in the trial ascending
  (`:397`–`406`). Matches "窄的在前；最近一次被挡住的在前；同一次按被挡住的先后".
- Move forward: when a promoted subJob is blocked again and is not the first of the promoted order, every promoted
  subJob blocked in that trial is ordered with the narrowest limit from then on (`:361`–`368`, `:372`–`390`). Matches,
  with every subJob a kind of its own.
- A trial does not stop at a subJob it cannot place. Matches.
- The five ends and their precedence: success (`:531`), front unplaced (`:546`), nothing blocked (`:334`), promoted
  blocked again and cannot move (`:342`), step bound (`:345`). Matches the design's order.
- Candidates and their order: those of the search with a blocked subJob, layer by layer from narrow to wide, within a
  layer in the order tried (N1).
- Deviation: Finding 1.

### 3.6 Interactions

- `hyperNodeRankVerifyEnable` off / on: the winner of the retry is merged, never replayed, in both. Inside a trial the
  subJob-level search is the configured one (with `hyperNodeRankVerifyEnable` off it tries all racks of a subJob and
  replays the best, as in the search; that is why the ResourceClaim test uses the ranked searches only).
- `hyperNodeFitBoundEnable`: candidates of the job removed by the check of the total resources are not tried by the
  search, so not retried; inside a trial the bound is evaluated against the session as the trial finds it. A job that
  the retry places after any HyperNode was left out is kept out of the cache (`placedWithLeftOut`), also when only a
  failed trial left one out: conservative.
- `subGroupJobRankVerifyEnable`: the search retries its waiting candidates itself and keeps the first that works, so
  the retry runs only when no candidate works even waiting; the two never compete. The retry does not rank; it follows
  the order of the search's trials (N1, Finding 4).
- Usable region and queue node filter: the same `nodeView` and the same candidates; rows 22–23 and
  `TestAllocateOrderRetryInUsableRegion`.
- Nominated pods: N2. Preemption, backfill: they see an unplaced job as the search left it.
- ResourceClaims, volumes: the kept trial is not replayed; `TestAllocateOrderRetryWithResourceClaim`.

### 3.7 Unschedulable job cache

Tried again and unplaced → uncacheable (`:556`); no trial → the record of the search, unchanged; placed → the normal
rule (`rejectionsWithWinner`, `adoptJobWinner`). I found no case in which a job sleeps although the retry could place
it after an event the record does not cover, beyond what holds for the search's record without the argument: a job
with a record made no trial of the retry, and a job that is ready does not enter the retry (N5).

## 4. Opinion on D1–D7

- **D1** (a waiting trial is kept at once): agree for P9a, with the two additions of Finding 4.
- **D2** (which jobs cannot be ready without every SubGroup): agree. Both clauses are conservative: a `false` only
  costs trials. The fix for a SubGroup that is ready already is right. See N6 for the two assumptions.
- **D3** (*D* counts the subJobs of the worksheet): agree; a SubGroup without pods to place has no place in an order.
- **D4** (leftover pods after every other SubGroup): agree, it is the design and the prototype. It is also what makes
  the worksheet order of the search a different order (Finding 1), and the user guide does not mention it.
- **D5** (score the HyperNodes of a SubGroup also where it has one candidate): agree; the ranked search does the same
  for jobs with SubGroups, and a HyperNode with an unusable score must not be used.
- **D6** (metric name, counts candidates): the count is right; the name is not (N3 a, b).
- **D7** (an order that was tried is not tried again): agree for the trials of the retry. Not for the trial of the
  search when it handed leftover pods out early (Finding 1). With random ties see N7.

## 5. Missing tests

Most important first; each is a row I would add.

1. **Finding 1's row** (`TestAllocateOrderRetry`, with the `priority` plugin).
2. **A job handled after a job whose retry failed** (`TestAllocateOrderRetryBeforeLaterJob`, new row): the job of "a job
   that fits nowhere" first, a second job with one pod for rack 1 after it; with and without the argument the second
   job is placed on the same node, the first reports the same, and allocates − deallocates = pods held. Today "a failed
   retry leaves nothing for later jobs" is shown only by the scratch harness.
3. **Two sessions on one cache** after a failed retry: the second session starts from what the second session without
   the argument starts from (the pods are shared with the cache; `Pod.Spec.NodeName` and the nominations are written
   through). The implementer lists multi-session behaviour as "reasoned, not run".
4. **A job with a hard tier of its own**: job tier = zone, a placement exists only across two zones; the retry ends in
   the racks and the zones and the job stays unplaced; no summary line for the cluster. Legality by construction, but no
   committed row pins that the retry never leaves the job's tier (the rows use jobs without a topology of their own,
   except the cache rows).
5. **The argument alone, without `deterministicTieBreakEnable`** (`retryTestSearches` always sets it): the contention
   row, which has no ties.
6. **Finding 3's scenario**: a SubGroup with more pods than `subGroupSize` in the class of equal SubGroups is not
   guaranteed.
7. **Finding 4's row**: waiting in the first rack although the second rack would bind the job.
8. **N2**: a nomination dropped by a failed order when a later order is kept; pin where the SubGroup goes.
9. **An optional SubGroup that takes the place of a needed one** (`minSubGroups` below the number of SubGroups): the
   design names it as outside the guarantee; one row that shows what happens.
10. **Pods outside every policy** in a job with SubGroups (the default subJob in the order, and in `needsEverySubJob`).
11. **The uncovered mutation R2**: the ranked search noting a candidate whose second trial fails.
12. **A committed example of a miss**, for the sentence "no placement was found, not that there is none" (the
    implementer's §11 says none is committed; Finding 3's scenario is one).

Tests as they are:

- `TestAllocateOrderRetryWithUnusableScore` asserts only that the job stays unplaced. It also passes when the retry
  does nothing. The control (the same fixture without the score is placed) is in another test function; a second row
  in this test would make it self-contained.
- `TestAllocateOrderRetryOfEqualSubGroups` asserts `wantRetried = 15`, a number that follows from the seed and from
  every score in the fixture. It is explained and guards against a vacuous test, but it will change with unrelated
  changes; `Positive` would guard the same.
- The table tests read the summary line and count the upstream `V(3)` line "Try to allocate resource for job in
  hyperNode" to get the number of trials. The summary line is documented output; the upstream line is incidental, and
  a change of its text breaks 66 subtests. Acceptable, worth a comment at `jobTrialLine`.
- `TestAllocateOrderRetryNextOrder` tests `promotedSubJobs.next` on its own with literal `SubJobInfo` values. The
  standards allow it as a supplement; the rule is also exercised through the action by the table test.
- No arbitrary repetition, no test-only hooks in production code, existing tests extended where the behaviour belongs
  (`TestParseArgs`, the benchmark). The 100 drawn scenarios are fixture data with a stated reason.

## 6. Documentation corrections

`docs/user-guide/how_to_configure_scheduler.md`:

| Line | Sentence | Correction |
|---|---|---|
| 132, 435; `docs/design/metrics.md:36`; help text `metrics/metrics.go:195` | "a job with SubGroups fits no HyperNode", "jobs that fit no HyperNode" | The retry exists because such a job may fit. Say "a job for which the search finds no HyperNode". This is the "not found, not does not exist" rule applied to the first sentence a user reads. |
| 405–410 | "The candidates after it are not tried again: a job that can wait in a zone waits there, also when another order would bind it in the cluster." | Add: also when another candidate of the same tier would bind it, and also with `subGroupJobRankVerifyEnable`; a job that waits holds its nodes in the session without running (Finding 4). Add the order within a tier (N1). |
| 411–415 | "An order that was tried in the candidate before is not tried again." | True after Finding 1 is fixed. Add D4: in a trial of the retry the pods a SubGroup has beyond those it is placed with are handled after every other SubGroup. |
| 416–423 | "…when a trial fails and no SubGroup was left without room after another one was placed, which happens to jobs that need fewer SubGroups than they have" | Also to a job that runs in part and has a pod left that it does not need (the implementer's row 15 ends this way in a job that needs every SubGroup). |
| 424–431 | the guaranteed class | Finding 3. |
| 435–444 | cost | Finding 2: the numbers with the argument alone, the other jobs, the log volume, the recommendation. "The cost is paid only for jobs that fit no HyperNode": and in which a SubGroup had no room after another. |
| 445–449 | "Every candidate that was tried again is logged at verbosity 3" | A candidate in which no trial was made is logged and counted as well (`retries=0`). |
| 450–451 | "The argument does not depend on the other arguments" | True of whether it works. The order of the candidates within a tier, and so where the job goes, follows the configured search (N1). |
| 452–456 | cache | Complete it: "with the rejections of the trial that placed it and of the other candidates of its tier that it can still use" (as the code and the implementer's report say). |

True as written, checked against the code: the example of the first note; "A job that the search places … is placed
exactly as without the argument … This holds for the job itself"; the five ends; the definition of "cannot be ready
without every SubGroup"; "A job that is still not placed reports what it reports without the argument"; "Candidates
that are too small for the whole job … are tried again as well"; the summary fields and the label values; "That the job
is not placed says that no placement was found, not that there is none".

`allocate/order_retry.go:98`–`99`: "nothing was placed before it, so no order places it in the HyperNode" — add
"unless its pods need pods of another subJob to be placed first" or weaken to what is checked (N6).

## 7. Experiments I want run

None was run. In the order of value:

- **E1 (confirms Finding 1).** Add the row of Finding 1 to `TestAllocateOrderRetry` in a scratch worktree at
  `21618f104` and run `go test -count=1 -run 'TestAllocateOrderRetry$/a_SubGroup_whose_other_pods' ./pkg/scheduler/actions/allocate/`.
  The defect is confirmed when the job is unplaced and the ends are `{0, step_bound}` in the rack, the zone and the
  cluster for all three searches. It is refuted when the row passes as written.
- **E2 (confirms the scenario of Finding 3).** A table row with three racks of one node (`cpu 8`,
  `nvidia.com/gpu 2`; rack 0 with 6 CPUs and 1 GPU in use, racks 1 and 2 with 2 CPUs in use), one policy of rack tier
  with `subGroupSize 1` and `minSubGroups 2`, two SubGroups of two pods of 1 CPU and 1 GPU, `minMember 4`. Confirmed
  when the job is unplaced with and without the argument although racks 1 and 2 hold it. If the first pod does not
  choose rack 0, the scores differ from what I read and the scenario needs another resource without a binpack weight;
  the documentation correction stands either way.
- **E3 (missing test 3).** Two sessions on one scheduler cache with the job of "a job that fits nowhere", with and
  without the argument: `describeSearchResult` and `describeSearchState` of the second session are equal.
- **E4 (Finding 2, optional).** One session of `failure/short-of-rack` with 2 × 16 SubGroups, ranked, with klog at
  verbosity 3 into a counter: lines with the argument off and on. I expect a factor near 32.

Each is one `go test` process of a few seconds to a minute; none needs Kind.

## 8. The differential harness

`evidence/p9/harness/zz_p9_gen_test.go`, `zz_p9_diff_test.go`, read at their state of 04:33 UTC.

- **Sound in what it compares.** The outcome of a job is strict: bound = ready and at least one task binding; waiting
  = tasks held and not bound; nothing. Terminating pods are in the scenarios (about one node in six), and the dump has
  `releasing` and `pipelined` of every node. For a job the search places: class, placements, report, state and cache
  record are equal. For a job that stays unplaced: report and state are equal, the record is equal or goes from
  recorded to not recorded only when a trial was made. Node resources are equal when the retry places no job.
  Allocates − deallocates = tasks held, both ways. One end per job and candidate, retries ≤ steps. SubGroup tiers and
  the job's zone tier are checked; a node with negative idle CPU is a violation.
- **What it cannot show.** (a) A lost placement: there is no oracle, so Finding 1 and Finding 3 count as "unplaced both
  ways". (b) Pod priorities, the `priority` plugin, nominations, PodGroup anti-affinity, a queue with a node filter,
  ResourceClaims: not generated. (c) One session per scenario; the tie-break is always on. (d) Over-commitment by
  waiting tasks: only `Idle < 0` is checked, not `Pipelined` against `Releasing`. (e) A job with a hard rack tier of
  its own that spans racks of one zone is not flagged (only zones are compared for the job); such jobs have no
  SubGroups in the generator, so the retry never touches them.
- **Provenance.** `zz_p9_diff_test.go` was modified at 04:33, after the P9a runs (03:33–03:45) and after the P9a gate
  (04:22); it now knows end reasons of P9c. The file in the folder is therefore not byte for byte what produced
  `differential/on-off-p9a.txt`. Keep a copy per phase, or record a checksum with each result.
- The on/off differential ran on `4237f471f`, not on the tip. I checked that the two differ only in the user guide
  (below).

## What I ran

Read-only `git` commands in `<workspace>/volcano` and file reads; no build, test, vet, lint,
benchmark, docker or kind.

- `git worktree add --detach …/.015-p9-review-scratch/wt 21618f104` (my read worktree; removed).
- `git diff --stat 4237f471f 21618f104` → only `docs/user-guide/how_to_configure_scheduler.md` (9 lines): the
  differentials and the benchmark of the implementer ran on the production code of the tip.
- `git diff --stat 22cf78256 21618f104` → empty: the tip has the tree of the last `wip:` commit, as the report says.
- `git log`, `git diff`, `git show`, `git tag -l`, `git worktree list` for the range under review.

Claims of the implementer's report that I checked by reading and found true: the rule is the prototype's with classes
of one; the switch-off path; the defect it fixed in `needsEverySubJob` and the fix; decisions D2–D5 as described; the
cache rules as described; "no job was tried again on its second visit" (it cannot be). Claims I could not check
without running: the gate results, the mutation list, the differential counts, the benchmark numbers.

---

# Second pass

> **State: complete.** Parts: 1 the review fixes in P9a (`review/015-p9a..d942869d7`), 2 P9c
> (`d942869d7..079edaa8e`), 3 P9b (`079edaa8e..2c3ac7a5c`). Reading only; nothing was built or run, so every finding
> below is from reading and its scenario is not confirmed by a run (experiments E5–E8 are what would confirm them).
> The read worktrees under `<workspace>/.015-p9-review-scratch/` are removed. A table of the
> findings of the three parts is at the end ("Summary of the second pass").

## Part 1 — the review fixes in P9a (`git diff review/015-p9a d942869d7`)

`file:line` in this part are at `d942869d7`.

### 1.1 Verdict of part 1

Every finding, note and row of the first pass is answered. Fourteen of them are resolved as I asked; one is resolved
**in part**: the fix of Finding 1 closes the scenario I gave and leaves a second way open in which the trial of the
search is still taken for the trial in the order of the worksheet although an ordered trial handles the subJobs
differently (finding S2-1 below, should-fix, same class and same consequence as Finding 1: a lost placement, never an
illegal one). Nothing in the fixes is a must-fix. The off path is still untouched by reading.

### 1.2 Finding S2-1 — should-fix — Finding 1's fix sees a leftover that jumps a waiting subJob, not a leftover that jumps another leftover

`allocate/order_retry.go:171`–`185` (`pop`), `:194`–`206` (`push`), `:564` (`if candidate.asOrdered`).

**What the fix does.** A trial of the search (no order) now counts the subJobs that were never handed out
(`waiting`) and remembers those that were taken back with tasks left (`takenBack`). `early` becomes true when a subJob
that was taken back is handed out again while `waiting > 0`. Only a candidate whose trial was not `early` is remembered
under the worksheet order. This is right for the scenario of Finding 1, the row is committed with the `priority`
plugin, and the implementer ran E1 before the fix and confirmed the defect.

**When the search's trial is remembered under the worksheet order now:** whenever no subJob was handed out a second
time before every subJob had been handed out once.

**Why that is still not "handled as an ordered trial does".** After every subJob was handed out once, an ordered trial
hands the subJobs with tasks left out **in turn** (`push` appends to the sequence: `A, B, A, B, A, …`). The queue of
the worksheet hands out its first subJob again and again while it stays first: with the `gang` plugin two ready
subJobs compare equal and the order falls back to `MatchIndex` / UID, so the search handles `A, B, A, A, A, B`. A
subJob is placed one task at a time once it is ready (`allocateResourcesForTasks` stops when the subJob is ready,
`allocate.go:1489` at this commit), so this happens whenever the first SubGroup has two or more pods beyond
`subGroupSize`. `early` stays false (nothing was waiting), and the worksheet order counts as tried.

**Scenario** (no `priority` plugin, default `gang` order, nothing depends on a score):

- One rack with one node that has 4 CPUs free. Every pod requests 1 CPU.
- PodGroup with `minMember: 4` and `minTaskMember: {a: 2, b: 2}`. Policy `a`: one SubGroup of four pods (task `a`),
  `subGroupSize 1`. Policy `b`: one SubGroup of two pods (task `b`), `subGroupSize 1`. `minSubGroups 1` each.
  SubGroup a is first in the worksheet.
- The search: a-0; b-0 (a is ready now and `gang` puts it behind b); then both are ready and a is first again by its
  index: a-1, and a again: a-2. The node is full. a again: a-3 has no room: blocked. b: b-1 has no room: blocked.
  Four pods are placed, three of task `a` and one of task `b`: task `b` has 1 of 2, the job is not ready.
  `blocked = [a, b]`, and `early` is false: nothing was waiting when a was handed out again.
- The retry: both are promoted, same limit, same trial: the order is `[a, b]`, the worksheet order, which counts as
  tried. The step is made with `[a, b]` again, both move, same order, step bound. **`retries=0`, `step_bound`**; the
  job is unplaced.
- A trial of the retry in the order `[a, b]` goes a-0, b-0, a-1, **b-1**: two pods of each task, four pods: ready.

**Test row** (for `TestAllocateOrderRetry`; expectations after the completion, by reading):

```go
{
	// One node with 4 CPUs free. The job needs two pods of each of its two tasks. SubGroup a has four pods,
	// SubGroup b two, and each is placed with one. Once both are placed, the worksheet hands a out again and
	// again, as it is the first of the two: the search places three pods of a and one of b. A trial in the
	// order with a first hands them out in turn, and places two of each.
	name: "a SubGroup whose other pods the search places before the other pods of the next SubGroup",
	fixture: func() searchFixture {
		tree, occupants := retryTestTree("4", []int{0}, nil)
		var pods []*v1.Pod
		for i := 0; i < 4; i++ {
			pods = append(pods, retryTestPod(fmt.Sprintf("a-%d", i), "a", 0, "1", ""))
		}
		pods = append(pods, retryTestPod("b-0", "b", 1, "1", ""), retryTestPod("b-1", "b", 1, "1", ""))
		podGroup := retryTestJob(4, retryTestPolicy("a", searchTestRackTier, 1, 1), retryTestPolicy("b", searchTestRackTier, 1, 1))
		podGroup.Spec.MinTaskMember = map[string]int32{"a": 2, "b": 2}
		return retryTestFixture(tree, podGroup, pods, occupants)
	},
	wantNodes: map[string]string{"a-0": node(0), "a-1": node(0), "b-0": node(0), "b-1": node(0)},
	wantEnds:  map[string]orderRetryEnd{rack(0): {1, succeeded}},
	wantSteps: 2,
},
```

At `d942869d7` I expect the job unplaced and `{0, step_bound}` in the rack, the zone and the cluster (experiment E5);
at `079edaa8e` the same in the rack and `same_usable_nodes` in the zone and the cluster.

**Can the new condition be wrong in the other direction?** No harm by reading. When `early` is set although the
search's trial happened to equal the ordered one, the first step makes one trial that repeats it: one trial too many
in that candidate, counted as a step, so the bound holds, and its result is then remembered under the worksheet order
as any trial's is. No step is missed: `next` is the same function, it only finds no entry for that key.

**Suggested completion.** Compare the handout sequence of the search with the sequence an order makes instead of
testing one property of it: keep the subJobs that were taken back in the order they were taken back; when a subJob is
handed out again, it must be the first of them and nothing may be waiting; otherwise the trial is not as ordered.
That is the FIFO of `trialSubJobs.sequence`, and it covers Finding 1's case as well.

### 1.3 Status of every item of the first pass

| Item | Status | Sound? |
|---|---|---|
| **Finding 1** (worksheet order taken for tried) | **partly resolved** | The fix is right for what it tests; S2-1 is what it does not test. E1 was run before the fix and confirmed the finding. |
| **Finding 2** (cost stated for the cheapest configuration; other jobs; log volume; recommendation) | resolved | The cost note has both configurations, the 18-minute extrapolation marked as not measured, "no other job is scheduled", the measured log volume (E4: ×32, 230 MB for one session with the argument alone), and "Do not turn the argument on in a cluster that has jobs of many SubGroups which can stay pending". P9b was added to the task (B4). |
| **Finding 3** (guaranteed class too wide) | resolved | The sentence has the condition; E2 was run and confirmed; `fewerPodsFixture` is the committed example of a miss. |
| **Finding 4 / D1** (waiting trial kept within a tier) | resolved as decided | Accepted; the user guide says it for the wider tier, the same tier and `subGroupJobRankVerifyEnable`, and that the job holds its nodes without running; three rows pin it, one of them the rank order. |
| **Finding 5** (missing tests) | resolved, one row open | Rows 1–10 and 12 are committed; row 11 (R2) is not constructible with a repeatable trial and stays `uncovered`, which I accept. |
| **N1** (order within a tier) | resolved | Documented and pinned by "… the second rack is free and scored higher". |
| **N2** (nominations dropped by a failed order) — **A2** | resolved | `left.nominations.restore()` before every trial (`order_retry.go:580`). Sound: `left` is captured before the first trial, a failed trial is discarded before the next starts, so nothing a trial consumed is restored; what the search dropped stays dropped. The row fails without the line (the implementer checked by removing it). |
| **N3 a–c** (metric name, cost metric, `retries=0` wording) — **A3** | resolved | `volcano_subjob_order_retry_candidates_total{end_reason}` and `volcano_subjob_order_retry_trials_total` (no label; incremented once per trial, `order_retry.go:576`). The line is "Retry of job in hyperNode with other orders of its subJobs ended", true without a trial. Help texts and `docs/design/metrics.md` follow. |
| **N3 e** (one V(3) line per candidate) — **A4** | resolved | `V(4)` when `retries == 0`, `V(3)` otherwise (`order_retry.go:641`–`645`); both counted. As the implementer notes, this does not change the volume where every candidate has trials; P9c and P9b are what make "no trial" common. |
| **N4** (harmless leftovers of a failed retry) | recorded, no change | Agreed. |
| **N5** (cache rule 4 narrower than the design's sentence) — **A7** | resolved as decided | The reason is now the comment at `retryWithOtherOrders`. |
| **N6** (comment and the two assumptions) — **A6** | resolved | Both comments and the user-guide note "The retry rests on two assumptions". |
| **N7** (random ties) | recorded; `TestAllocateOrderRetryAlone` added | Agreed. |
| **N8** (off path: one more key in a log line) | recorded | Agreed. By reading the fixes add nothing to the off path: `notesForOrderRetry` is false, `subJobsOf` only stores `noted=false` and the length of the queue. |
| **N9** (notes for jobs without SubGroup policy) — **A5** | resolved | `notesForOrderRetry(job) = options.orderRetry && job.ContainsSubJobPolicy()` (`allocate.go:713`), used for the notes (`:579`) and for the trial (`:808`). Such a job makes no notes and its trials note nothing. Not observable from outside, as the implementer says; the row "a job without SubGroups that fits no rack" pins what is. |
| **N10** (harness) | resolved | One harness version produced every differential of the report, with checksums; the generator has `P9_PRIORITY`. Nominations, anti-affinity, queue filters, ResourceClaims, several sessions and random ties are still hand-made rows only, as stated. |
| Section 5, "tests as they are" | resolved | `…WithUnusableScore` has its control row; `wantRetried` stays exact and stable; the comment at `jobTrialLine` is there (`order_retry_test.go:145`). |
| Section 6, every row of the table | resolved | Checked against the notes at `d942869d7`: "the search finds no HyperNode" (table row, notes, `metrics.md`, help text, header comment); waiting and order within a tier; D4 and "the trial of the search counts as the trial of its order when it handled these pods last as well"; `nothing_blocked`; the guaranteed class; cost; `retries=0` at verbosity 4; "works without the other arguments … follows the search that is configured"; the cache sentence. |

One sentence of the user guide becomes inexact through S2-1: "the trial of the search counts as the trial of its order
when it handled these pods last as well" describes the condition of the code, not the condition under which the two
trials are the same. It is true again after the completion.

### 1.4 Checked and found sound in the fixes

- A2, A3, A4, A5 as in the table.
- The extra trial per candidate that `!asOrdered` can cause is counted as a step and as a trial in the new counter.
- `leftoversEarly` is set from a trial with an order as well (always false): harmless.
- Tests spot-checked by reading: the row of Finding 1 is my row unchanged; `TestAllocateOrderRetryBeforeNextSession`
  runs two sessions on one cache with one action and compares start and end of the second; the later-job table;
  `fewerPodsFixture`; `TestAllocateOrderRetryAlone`. I did not re-read every changed expectation of the table.

## Part 2 — P9c, the prechecks (`d942869d7..079edaa8e`)

`file:line` in this part are at `079edaa8e`.

### 2.1 Verdict of part 2

**No must-fix. One should-fix:** the capacity and the count take every pod that must be placed to be placed on the
usable nodes of the candidate, which is not so for a SubGroup with a nominated HyperNode in a job without hard
topology (finding S2-2). Apart from that the two resource checks are sound necessary conditions by reading: they
count what a trial takes from a node (`Resreq`), against what the predicate admits to (`FutureIdle`), on the nodes a
trial uses (`verifyNodes`), for the pods the job cannot do without, and only for jobs that need every SubGroup. The
"same usable nodes" rule is the design's and is not a proof, as the implementer says; the user guide words it as one
(documentation). The cache record of a candidate that is left out is as sound as the record of the fit bound.

### 2.2 Finding S2-2 — should-fix — a nominated SubGroup is placed outside the candidate, and its pods are counted against the candidate

`allocate/order_retry_prechecks.go:96`–`141` (`newRetryPrechecks`), `:165`–`173`; `allocate/allocate.go:1244`
(`nominationSatisfiesHyperNodeConstraints` returns true for a job without required topology).

**What is wrong.** A subJob with a `NominatedHyperNode` is placed by `allocateFromNomination` on the nodes its pods
were nominated to, before any HyperNode inside the candidate is looked at. For a job that has no hard topology (of
its own or of a SubGroup) and no required PodGroup anti-affinity, the nominated HyperNode need not be inside the
candidate (`allocate.go:1244`: "return true"; `GetCandidateDomains` in `actions/utils/util.go:86` gives such jobs the
cluster as a fallback domain). A trial "in rack 0" then places that SubGroup in another rack and the others in rack 0.
The checks count the pods of the nominated SubGroup against rack 0 all the same.

**Scenario.** Zone z with racks r0 (nodes a0 of pool a and b0, 1 CPU free each) and r1 (node n1 with 1 CPU free, the
room a gang preemption made). A job of three SubGroups of one pod of 1 CPU, no network topology anywhere, `minMember
3`: N is nominated to r1 (pod nominated to n1), X may use any node, Y selects pool a. The search in r0: N → n1 by its
nomination, X → a0 (the better score), Y has no room: blocked; the same in the zone and the cluster.

- P9a at `d942869d7`: r0 is tried again with Y first: Y → a0, N → n1, X → b0. **Placed, in r0, after one retry.**
- P9c: r0 has 2 CPUs free on its usable nodes and the pods request 3: **`capacity_short`, r0 is left out.** Here the
  zone passes and the retry places the job there, so nothing is lost in this instance; but the check left out a
  candidate in which a trial places the job, which is exactly what it must never do, and whether a wider candidate
  makes up for it is left to the rule, which gives no such promise.

**Fix.** In `newRetryPrechecks`, when a subJob of the queue has a nominated HyperNode, make no resource check
(`noBound`, as for a task behind a scheduling gate), or leave the tasks of that subJob out of the need. The first is
simpler and costs only trials.

**Test row.** `TestAllocateOrderRetryPrechecks` (or the main table): the scenario above with
`fixture.prepare` setting `NominatedHyperNode` as `nominatedPoolMoveFixture` does; expect r0 `{1, succeeded}`.

### 2.3 Notes of part 2

**N11 — "same usable nodes" is the design's rule, not a proof, and the user guide says more.** The implementer's
report says it (§12.3): in the wider candidate the effective tier limits differ, so the promoted SubGroups can be
ordered differently and the retry there could place a job that the retry in the narrower one did not. I agree, and I
found no stronger case: with the built-in plugins a subJob has the same nodes to choose from in both candidates. The
user guide (`how_to_configure_scheduler.md:418`) says "or when a trial in it would repeat one that was made", which is
not what happens (the orders can differ, and the narrower candidate may have made no trial at all). See 2.6.

**N12 — the bound per SubGroup is the bound of a trial of the SubGroup (`max(1, …)`).** For a job that needs every
SubGroup but not every pod, a SubGroup needs `SubJobPlacementLowerBound` pods, which is at least 1
(`framework/session_plugins.go:558`). That is right for a SubGroup that is not ready and not waiting. A SubGroup that
waits already when allocate reaches the job (possible only when an action that pipelines tasks runs before allocate in
the session) needs nothing more for the job to wait, and is counted with one pod. `needsEverySubJob` has the same
blind spot (it asks `SubJobReady`, not "ready or pipelined"). Not reachable with the default order of actions.

**N13 — a resource of which a node has too much to count is tested for the names with future idle only**
(`order_retry_prechecks.go:194`–`199`). A node whose idle plus releasing amount is ≥ 2^53 and whose future idle amount
is below 0.1 contributes zero instead of "not counted", where the fit bound of P4 treats the node as holding every
task. The amounts that could be lost to rounding there are below the rounding step of a float at that size and far
below any request; no scenario.

**N14 — the cache and resources that are being released.** The capacity counts resources that are being released, so
a candidate passes as soon as a pod in it starts terminating, and the retry could leave the job waiting there. A job
that was left out and recorded is woken by the deletion of a pod, not by the start of its termination
(`plugins/predicates/hintprovider/resource_fit_provider.go`: `Pod` / `Delete`). The search's own resource rejections
behave the same without the argument, so this is not new; with P9a alone such a job was not cached.

**N15 — the implementer's variant** ("a candidate in which the search's own trial could not place its first subJob
needs no retry") **is not adopted**; nothing to review.

### 2.4 Checked and found sound (P9c)

| Question | What the code does | Verdict |
|---|---|---|
| Only for jobs that cannot be ready without every SubGroup | `checks` is nil unless `needsEvery` (`order_retry.go:566`–`570`); `skip` on nil returns "" | sound; all three checks, the design applies "same nodes" to every job (more trials only) |
| What a pod takes | `task.Resreq` per resource name (`:120`), which is what `NodeInfo` subtracts when a task is allocated or pipelined; for a pending pod it includes init containers, overhead and the `pods` count | sound: a lower bound of what admission asks (`InitResreq` ≥ `Resreq`) and exactly what is taken |
| Releasing resources, waiting tasks | `FutureIdle` = idle + releasing − pipelined, per node; only positive amounts are added (`:193`–`200`) | sound: it is what the predicate of allocate compares with; a node that is over-promised counts as zero and does not reduce other nodes |
| Pods per node | the `pods` scalar is part of `Resreq` and of the node's idle | counted like any resource; sound |
| A resource no node has | the need is positive, nothing is free: `capacity_short` | sound: the predicate rejects such a pod on every node (missing scalar = 0) |
| 2^53 | per node and for the sum (`:195`, `:203`): not counted, never short | sound, see N13 |
| Nodes the node view excludes | `verifyNodes` (job node filters and the queue's node filter), for the candidate and for every HyperNode of the count | sound: the nodes a trial places tasks on; pinned by the rows with the node rule and the queue node group |
| Tasks behind a scheduling gate | no bound (`:115`–`118`) | sound, as P4 |
| Tasks of the job that run, are allocated or wait | not in the worksheet; what they hold is in the nodes | sound |
| Job that needs every pod | every task of the worksheet (`needsEveryTask`, `:97`) | sound |
| Job that needs every SubGroup, not every pod | per SubGroup the `needed` smallest requests of each resource, tasks that do not request it first (`:124`–`137`) | sound lower bound per resource; N12 |
| Elastic jobs | no check | sound |
| Count | for every tier limit, resource and amount: the number of SubGroups with that limit or a narrower one that need at least the amount, against Σ over the maximal HyperNodes within the limit of ⌊free / amount⌋ (`:225`–`261`) | sound: each such SubGroup lies in one of these HyperNodes as a whole; the design's 12-CPU example is a row |
| Nodes of the candidate outside every HyperNode of the tier | not counted for a narrower limit | sound: a SubGroup with that limit cannot use them |
| Precedence | same nodes, capacity, count, then the ends of the retry | as the prototype; the three reasons are label values, logged at `V(4)` with `retries=0` |
| Cost of the checks | one pass over the tasks of the worksheet per job with a blocked candidate; per candidate its usable nodes once per tier limit; the key of the node names is kept until the job's retry ends | bounded, released; nothing for a job without a blocked candidate |

**The cache record.** A candidate left out by capacity or count adds every task of the worksheet to
`leftOut.byMinResource` (`order_retry.go:649`); `withLeftOut` then completes the record of an unplaced job with a
rejection by the resources that names the tasks and no node, unless the search recorded nothing (then the job is not
recorded at all, as before). The job is marked uncacheable only when a trial of the retry was made. What can let such
a candidate pass later is more free resources on its usable nodes: a pod deleted (the hint wakes the job when the pod
held a resource one of the named tasks requests; every task is named), a node added or grown (woken when it can hold
one of the tasks; a node that can hold none does not help the job either). A change of the usable nodes themselves is
not a resource event; a job that is kept off nodes by a job node filter is uncacheable already (P7b), and for the
queue's node filter the situation is P8's, unchanged. I found no event that lets the retry place such a job and that
the record does not cover, beyond what holds for the record of the search without the argument (N14).

### 2.5 Missing tests (P9c)

1. S2-2's row (a nominated SubGroup outside the candidate).
2. A candidate that passes only through resources that are being released: the rows of
   `TestAllocateOrderRetryKeepsWaitingTrial` cover it by their outcome (the job waits in a zone that has the CPUs only
   with the terminating pod); a row in `TestAllocateOrderRetryPrechecks` that names it would pin the reason
   (mutation "idle instead of future idle").
3. A node on which another job's task waits (pipelined): the candidate is short although idle plus releasing would do.
4. Pods per node: a zone with the CPUs and too few pod slots → `capacity_short`.
5. The uncovered mutations P11 (scheduling gate), P19, P20 (2^53): each needs one fixture; P19/P20 can be a direct
   test of `freeResources` with literal nodes.
6. Count with two tier limits in one job (rack and zone SubGroups in a region): the rows have one limit.

### 2.6 Documentation corrections (P9c)

| Line (`079edaa8e`) | Sentence | Correction |
|---|---|---|
| 418–419 | "… or when a trial in it would repeat one that was made" | "… or when a candidate before it has the same usable nodes". The trials need not be the same (the SubGroups can be ordered differently), and the earlier candidate may have made none. |
| 421–422 | "have less of a resource free, idle or being released" | add "and not promised to a pod that waits". |
| 418 | "the free resources of its nodes tell that no order places the job in it" | true after S2-2 is fixed. |
| 473 | "it is left out and costs nothing" | "costs no trial". |
| 497–503 | "is recorded with a rejection by the resources that names all its pending pods and no node" | add "when the search recorded anything for it"; "looked at again when resources are released on any node": when a pod is deleted, not when it starts terminating (N14). |

### 2.7 Experiments (P9c)

- **E6 (S2-2).** The row of 2.2 at `d942869d7` and at `079edaa8e`: confirmed when P9a ends r0 `{1, succeeded}` and
  P9c ends r0 `{0, capacity_short}`.

## Part 3 — P9b, kinds (`079edaa8e..2c3ac7a5c`)

Commit reviewed: **`2c3ac7a5c`** (the tip of `feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds` when I
started this part and when I finished it). `file:line` in this part are at `2c3ac7a5c`. The implementer's report is
still a draft (placeholders `@@…@@`). Its differential P9b against P9c first ran on a wip tree `e8c9be2af`; the rerun
on `2c3ac7a5c` is in `T/evidence/p9b/differential/p9b-against-p9c.txt` and gives the same numbers. I did not run
either; the numbers I quote are the implementer's.

### 3.1 Verdict of part 3

**No must-fix. Two should-fix, both from reading.** (1) The kind of a SubGroup is the *sorted* list of the kinds of
its pods, so two SubGroups with the same pods that are handled in another order are one kind, although the scheduler
places them differently, without any tie being involved. That only concerns SubGroups whose pods differ (a leader and
workers), and there the order is not fixed unless the pod names fix it (finding S2-3). (2) "A plugin that filters or
scores" leaves out three ways in which a plugin decides whether or where a pod of a SubGroup is placed (finding
S2-4); no built-in plugin is affected today, so this is about plugins of users. The rule itself
(doubling, orders remembered by kinds and places, the end "only its own kind before it", D by a counter, no trial for
one kind) matches the design and the prototype, and with every SubGroup a kind of its own, which includes the fallback,
no path differs from P9c by reading. The declarations of the eight plugins that declare are right by reading. The
known limit is documented with an honest and small example; one sentence about it claims more than is known.

### 3.2 Finding S2-3 — should-fix — the kind of a SubGroup ignores the order in which its pods are handled

`allocate/order_retry_kinds.go:217`–`227` (`sort.Strings(kindsOfTasks)`); the row "the same pods in another order"
with `wantKinds: 1` (`order_retry_kinds_test.go:580`).

**What is wrong.** The pods of a SubGroup are placed one after the other in the order of the task queue: priority,
then the index in the pod name, the creation time and the UID (`Session.TaskOrderFn` →
`controllers/job/helpers.CompareTask`). `subJobKind` pops the tasks in exactly that order and then sorts their
kinds, so the order is lost. Two SubGroups of a 2-CPU pod and a 1-CPU pod, one handling the large pod first and the
other the small one, are one kind. They are not placed alike: where the large pod needs the one node that has room
for it, the SubGroup that handles the small pod first can give that node away. That is a difference of the same
state, with no tie among scores, so it is not the documented limit ("pods that are the same to the scheduler still
choose differently among nodes that score the same"). The design (§4.5.1, "两两对应的 Pod 在调度器看来相同") does
not say how the pods of two SubGroups correspond; the code takes any matching, and what makes two SubGroups
interchangeable is the correspondence by the order of handling.

**When the order differs.** `CompareTask` takes the last dash-separated part of the pod name for an index
(`helpers.go:46`); with equal indexes, or names of fewer than three parts, the creation time (whole seconds) and then
the UID decide. Two SubGroups of the same pods are therefore handled in another order

- when two pods of a SubGroup have the same index, such as `…-leader-3` and `…-worker-3`, and were created in the
  same second: the UID decides, a pod UID is random, and each SubGroup goes one way or the other;
- when the last part of the name is not the place of the pod in its SubGroup, such as a leader `x-lws-2` (index 2,
  the number of its group) with workers `x-lws-2-1`, `x-lws-2-2`: the leader is handled first in group 0 and third in
  group 2.

SubGroups of one task of a vcjob have equal pods and are not concerned. I did not check which controllers name the
pods of a SubGroup in one of these two ways, so I cannot say how common the case is; nothing in the scheduler
excludes it. The tests cannot show it: their fixtures derive the UID from the pod name (`util.BuildPod`), and the
names put the pods of every SubGroup in the same order (`twoNodesFixture` has the master first in both SubGroups; the
`mixed` family of the differential names the pods `…-g<n>-0`, `…-g<n>-1`).

**Scenario.** One zone, racks q (one node with 3 CPUs free) and r (nodes with 2, 1 and 1 CPUs free). A job of two
SubGroups of one policy, rack tier, `subGroupSize 2`, `minMember 4`; each has a pod of 2 CPUs and a pod of 1 CPU.
SubGroup A handles the 2-CPU pod first, SubGroup B the 1-CPU pod first; A is first in the worksheet. A fits r in any
case (the 2-CPU pod has one node to go to). B fits r only when its 1-CPU pod does not take the node with 2 CPUs free,
which it does when that node scores best for it (the least-requested score of `nodeorder` prefers the emptier node)
or wins its tie.

- The search: A takes q; B is tried in r, its 1-CPU pod takes the node with 2 CPUs, its 2-CPU pod has no node:
  blocked.
- The retry at `2c3ac7a5c`: one kind; the order with B first has the kinds of the worksheet order: not tried;
  `promoted_subgroup_blocked_again`, `retries=0`. Unplaced, and recorded in the cache as without the argument.
- The order `[B, A]`: B fits only q and takes it, A takes r. Placed. P9c tries it (one retry).

The scenario rests on two choices that the scores make, and I did not run it: A chooses q over r (q is filled
exactly, which the HyperNode score of `network-topology-aware` prefers; with A in r the search places the job and
there is nothing to retry), and B's 1-CPU pod chooses the node with 2 CPUs (above). Neither is a tie. Experiment E7
fixes both with the test plugin's scores.

**Fix.** Do not sort: the kind of a SubGroup is its policy and the kinds of its pods in the order they are handled.
SubGroups whose pods are all the same are not affected; SubGroups with a leader and workers fall into as many kinds
as they have internal orders (two for a pair), which costs a few steps, not a factor of *k*. The row "the same pods
in another order" then expects two kinds. (The implementer's report, §11, names a wider alternative, SubGroups with
pods that differ are never interchangeable, which also removes the tie-order losses he measured, at P9c's cost for
such jobs; that is a decision about cost, this fix is not.)

**Test rows.** The kinds row reversed; the scenario above in `TestAllocateOrderRetryTriesInterchangeableOrdersOnce`
or the main table, with pod names (or a node score of the test plugin) that make B's small pod take the node with 2
CPUs: expect `{1, succeeded}` in the zone after the fix (experiment E7).

### 3.3 Finding S2-4 — should-fix — "filters or scores" leaves out functions that keep a pod off nodes

`framework/session_plugins.go:601`–`649` (`filtersOrScores`).

**What is wrong.** `complete` is false when a plugin that registered a predicate, pre-predicate, best-node, node
order (four forms), HyperNode order, queue node filter or job node filter has not declared. Not in the list:

| Function | Enable flag | What it decides in allocate |
|---|---|---|
| `AddHyperNodeGradientForJobFn`, `AddHyperNodeGradientForSubJobFn` | `EnabledHyperNodeGradient` | which HyperNodes a job or a SubGroup is tried in, and in which order (`allocate.go:586`, `:881`, `rank_verify.go:238`) |
| `AddAllocatableFn` | `EnabledAllocatable` | whether a task of the queue is placed at all (`ssn.Allocatable`, `allocate.go:1275`, `:1368`) |
| `AddTaskOrderFn` | `EnabledTaskOrder` | the order of the pods of a SubGroup (matters while S2-3 stands; not after its fix) |
| `AddJobReadyFn`, `AddJobPipelinedFn`, `AddSubJobReadyFn`, `AddSubJobPipelinedFn` | their flags | whether a trial of a SubGroup or a job is accepted |

A plugin that registers only one of these and decides by a label or an annotation of the pods makes `complete`
wrongly true: two SubGroups that it treats differently are taken for one kind, and an order that was due is not
tried. The user guide promises the opposite ("When a plugin is enabled that filters or scores and does not tell,
every SubGroup is a kind of its own").

**Built-in plugins: none is affected**, by reading. The plugins with gradient functions
(`network-topology-aware`, `group-topology-affinity`) and with an allocatable function (`capacity`, `proportion`)
also register a listed function and declare. `gang`, `priority`, `sla` register only unlisted functions and read of
a pod only what the kind has (status, role, priority). `tdm` and `task-topology` have a listed function and do not
declare, so they fall back. The one opaque case is `extender` with only a job-ready verb: an external service
decides readiness, and the session takes the keys for complete.

**Scenario** (custom plugin). A plugin registers `AddHyperNodeGradientForSubJobFn` and admits a SubGroup to a rack by
the label `tenant` of its pods. Two SubGroups of one policy with the same pods and other tenants are one kind; the
order that puts the second one first is not tried.

**Fix.** Add the gradient and allocatable functions to `filtersOrScores` (the built-in plugins that have
them declare already, so nothing changes for them); say in the comment of `PodMetadataKeysFn` and in the user guide
which functions count. For the ready and pipelined functions either add them (then `gang` declares "nothing", one
line) or state that a plugin must not decide them by pod metadata the kind does not have.

**Test rows.** `TestPodMetadataKeysRead`: one row per added function, enabled and disabled.

### 3.4 Notes of part 3

**N16 — "This needs SubGroups whose pods differ from each other"** (`how_to_configure_scheduler.md:457`) is what
the random scenarios showed (0 of 3,200 against 4 of 1,440), not a condition. A SubGroup of equal pods chooses its
rack among racks that score the same by its own tie order as well, and two racks that score the same need not be the
same for the other SubGroups (one of them has the only nodes another SubGroup selects). I could not construct a loss
from that in the time I had, and I cannot exclude one. Say "it was seen only with".

**N17 — a job of one kind that the known limit keeps unplaced is cached again.** The rule "kept out of the cache ⇔
the retry made a trial" is unchanged and matches the design (§4.4, rule 4 speaks of trials that were made). Its
consequence with kinds: the job of `twoNodesFixture` makes no trial, is recorded as without the argument, and
sleeps until an event of its record, although another order would place it now; while it sleeps it does not get
another tie round either, which is what would let the search place it without an event. This is exactly the
behaviour with the argument off, so it is not a wrong record; P9c placed this job, and kept a job of equal
SubGroups that fits nowhere out of the cache because it tried it again. I found no case in which a
job of one kind sleeps although the retry would place it after a change the record does not cover: without a trial
the retry adds nothing to what the search does, in any state, as long as the kinds stay the same.

**N18 — cost of the kinds.** The keys are collected once per session, at the first job that reaches the retry with a
blocked candidate: every task of every job and every pod on every node is looked at once, and four listers. The kinds
of a job are computed once per visit of such a job (`order_retry.go:671`), before the prechecks, also when every
candidate is then left out: one JSON document per pod to place. The kind strings (policy plus the documents of all
pods of the SubGroup) are then hashed for every SubGroup **in every candidate** (`newPromotedSubJobs`,
`order_retry.go:346`–`354`, called at `:676` before `checks.skip`). My estimate, not a measurement: with about 700
bytes per pod, a job of 128 SubGroups of 8 pods has 0.7 MB of kind strings, which are hashed again in every blocked
candidate of the job (their number is bounded by the HyperNodes up to the tier of the job), in every session in which
the job is visited. Nothing of it is kept after the job. Numbering the kinds once per job (in `subJobKinds`) and
skipping the kinds of a job whose candidates are all left out removes both. A job that never reaches the retry and a
session without such a job pay nothing; with the argument off the only cost is the eight closures the plugins
register at session open. The benchmark of the phase (`T/evidence/p9b/benchmark-p9b.txt`) is the place to see
whether this shows; I did not check which of its workloads has many blocked candidates.

**N19 — fields the kind does not have.** (a) Requests are compared as the pod's total (`InitResreq`). The resource
scores of `nodeorder` count a default for every container without a request, so two pods with the same total and the
same images that split it differently over their containers score differently. (b) `NodeDeclaredFeatures` (alpha,
off by default; run by `predicates` when on) derives what a node must support from fields of the pod spec that the
kind does not list. Both are far from ordinary SubGroups of one policy; a sentence in the comment of `taskKind` is
enough.

**N20 — the selectors of the default spread constraints are read from live listers, once.** A Service that appears
during the session is seen by the plugin for the pods placed after it and not by the kinds. Negligible. The code does
not ask whether default constraints are on; it always adds the keys of the four kinds of objects, which is the safe
side.

**N21 — the numbers in the user guide** (3,200 / 1,440 / 4) agree with the rerun on `2c3ac7a5c`
(`T/evidence/p9b/differential/p9b-against-p9c.txt`: 20 chunks of 160 scenarios identical; in the `mixed` family, per
set of the other arguments, 4 jobs placed by P9c only, 1 by P9b only, 2 by both on other nodes). The guide leaves out
the job that P9b places and P9c does not; that is its choice. Open: the report still has its placeholders, and the
header of that file names a harness directory `evidence/p9b/harness/` that is not in the task folder yet.

### 3.5 Checked and found sound (P9b)

**Kinds.**

| Question | Code | Verdict |
|---|---|---|
| Requests incl. init containers, sidecars, overhead | `task.InitResreq.String()` (`:309`), names sorted, the `pods` count included | compared; N19 a |
| nodeSelector, node affinity required and preferred, tolerations | whole fields in the document | compared |
| Host ports, host network, images incl. init containers | `:261`–`273` | compared |
| Volumes | sources without names; a PVC or an ephemeral volume makes the pod not comparable (`:255`–`260`) | sound; ConfigMap and Secret sources are compared, which is stricter than the design |
| Priority, task role, preemptable, revocable zone, NUMA policy, queue-allocation gate, scheduler name, scheduling gates | `:292`–`313` | compared; `priorityClassName` and the task-priority annotation are in the priority; `preemptionPolicy` is not read by allocate |
| Pod affinity, anti-affinity, topology spread, ResourceClaims and claim templates, nominated node | not comparable (`:246`–`251`) | a kind of its own |
| `nodeName` | not compared, with the reason | right: a trial writes it |
| SubGroup with pods that run, are allocated, are gated from outside, are skipped by the cache or have no requests; with an allocated or nominated HyperNode | `:214` | a kind of its own |
| Labels and annotations | only the keys read (`:278`–`286`, `:316`) | sound: an absent key and an empty value differ |
| Policy | `subJob.GID` in the kind (`:227`) | SubGroups of a kind have the same tier limit and `subGroupSize` |
| The order of the pods | sorted away | **S2-3** |

**Keys read by selectors** (`keysRead`, `:79`–`104`): the terms of pod affinity and anti-affinity, required and
preferred, with `matchLabelKeys` and `mismatchLabelKeys`, and the spread constraints with `matchLabelKeys`, of every
task of every job of the session and of every pod on every node of the session, so also the terms of pods that run
and match pending pods; the selectors of Services, ReplicationControllers, ReplicaSets and StatefulSets from the
informer factory the plugins use. `namespaces` and `namespaceSelector` of a term read the namespace, which is the
same for the SubGroups of a job. Computed once per session (`alloc.podKeys`, reset when `Execute` returns), from the
session's snapshot; when the declarations are not complete nothing else is collected. Pending pods of jobs that are
not in the session cannot be placed in it and constrain nothing.

**Declarations** (second commit), each plugin read for `Labels`, `Annotations`, `task.Pod` and the task fields derived
from annotations:

| Plugin | Declares | Reads found | Verdict |
|---|---|---|---|
| `predicates` | the template annotation, with the predicate cache | `cache.go:42` (the cache key); the kube filters read the spec and labels through selectors | right |
| `capacity` | the queue-allocation-gate annotation | `capacity.go:743`, `:1026`, `:1662` (that annotation), `SchGated` | right; the kind has both as well |
| `proportion`, `binpack`, `nodeorder`, `network-topology-aware` | nothing | requests, queue, placement of the job; the kube scores read the spec and labels through selectors | right; N19 a for `nodeorder` |
| `nodegroup` | nothing | labels of nodes, an annotation of the queue | right |
| `group-topology-affinity` | nothing | labels of PodGroups and namespaces | right |
| `deviceshare`, `numa-aware`, `resource-strategy-fit`, `task-topology`, `tdm`, `usage`, `extender` with a predicate or prioritize verb | not declared | — | fall back, as the user guide lists |

**The rule** (`order_retry.go:331`–`557`), against the design and the prototype's `double` rule:

- Doubling (`:486`–`525`): a kind that had promoted members and has a member blocked that was not promoted is
  filled up to twice the number it had, with members from the back of the worksheet; they are stamped with the step
  and placed after the blocked ones in worksheet order. A kind without promoted members, or with only promoted
  members blocked again, does not double. Matches "补到原来的两倍，补进来的从队列里靠后的成员取起".
- An order is remembered under the kinds of all its places, with the places of the blocked subJobs in the order they
  were blocked (`:400`–`423`); an order with the same kinds takes the subJobs in those places as blocked, and the
  step is counted (`:444`–`458`). That keeps "同一次被挡住的按先后", which the prototype lost by sorting the places.
- The end "cannot move": no promoted subJob of another kind before any promoted subJob that was blocked again
  (`:464`–`480`); it also ends when other subJobs were blocked in that trial, as the design says.
- D = Σ over the kinds of 1 + ⌈log₂ m⌉ (`:359`–`364`), enforced by the same counter as before (`:444`).
- One kind: every order has the key of the worksheet order; no trial, unless the search handled leftover pods early
  (then one).
- **Every SubGroup a kind of its own, and the fallback, are P9c exactly**: the kind numbers are the positions in the
  worksheet, so the key is a bijection of the order and the places give back the same subJobs in the same sequence;
  `maxSteps` and `kinds()` are the number of subJobs; `canMoveForward` is "not the first of the promoted order";
  `had[kind] > 0` cannot hold for a subJob that is not promoted, so nothing doubles. The only added work is
  `subJobKinds`.
- The guaranteed class: within it the tier limit follows from the kind, the order that works (narrow limits first)
  is a property of the sequence of kinds, a sequence that failed is therefore not that order, and every failed step
  adds a member to a kind, so a new sequence is made at every step and D is not used up by remembered orders. I agree
  with the design's sentence that "tried once" skips nothing there. The committed test of the class passes with kinds
  (the implementer's claim); it has at most six SubGroups, so doubling beyond 2 → 4 is not exercised inside the class.

**The known limit.** `TestAllocateOrderRetryTriesInterchangeableOrdersOnce` is small (one rack, two nodes, two
SubGroups of two pods), shows the miss, the control with every SubGroup a kind of its own, and the control with the
other SubGroup first; the user guide tells the same case. Honest. What it does not show is S2-3.

**Off path.** The argument off: kinds are computed only inside `retryWithOtherOrders`; the declarations are closures
nobody calls. The implementer reports 13,440 sessions byte-identical to `1a520955f` on the final tree
(`T/evidence/p9b/differential/off-path-base-vs-p9b.txt`); I did not run it.

### 3.6 Missing tests (P9b)

1. S2-3: the kinds row reversed, and the scenario.
2. S2-4: the rows of `TestPodMetadataKeysRead` for the two gradient functions and the allocatable function.
3. The cache: "a job of one kind that fits nowhere is recorded as without the argument" has no row in
   `TestAllocateOrderRetryUnschedulableJobCache` (the report states it; the rows there have two kinds and a trial).
4. The guaranteed class with a kind of eight or more SubGroups, so that doubling 1, 2, 4, 8 happens inside the class.
5. A job with real (random) pod UIDs is beyond a unit test; one row in which the UIDs of the pods are set against
   the order of their names would show that the tests do not depend on that order.
6. Kinds together with a candidate that the prechecks leave out (the kinds are computed, nothing else happens):
   covered by the table's outcomes, not named.

### 3.7 Documentation corrections (P9b)

| Line (`2c3ac7a5c`) | Sentence | Correction |
|---|---|---|
| 435–437 | "their pods are the same to the scheduler, one for one" | after S2-3: "in the order in which they are handled" |
| 452–453 | "Pods that are the same to the scheduler still choose differently among nodes that score the same for them" | add HyperNodes (a SubGroup chooses among racks that score the same by its own tie order) |
| 457 | "This needs SubGroups whose pods differ from each other." | "In the random scenarios it was seen only with …" (N16) |
| 457–460 | the numbers | agree with the rerun on `2c3ac7a5c` (N21); no change |
| 450 | "A job whose SubGroups are all of one kind is therefore not tried again at all." | "… unless the search placed pods of a SubGroup beyond `subGroupSize` before another SubGroup; then once" (minor) |
| 461–465 | "When a plugin is enabled that filters or scores and does not tell" | name the functions that count (S2-4) |
| cache note | — | add N17 in one sentence: a job of one kind makes no trial and is cached like without the argument |

### 3.8 Experiments (P9b)

- **E7 (S2-3).** (a) Remove `sort.Strings(kindsOfTasks)` in a scratch worktree at `2c3ac7a5c` and run
  `TestAllocateOrderRetryKinds`: only the row "the same pods in another order" changes (2 kinds). (b) The scenario of
  3.2 as a row, at `2c3ac7a5c` and with the change: confirmed when the job is unplaced with `retries=0` before and
  placed after one retry with it. If B's small pod does not take the node with 2 CPUs in the fixture, give the pods
  names whose tie order makes it, or let the test plugin score that node higher.
- **E8 (optional).** The `mixed` family of the differential with pod UIDs that are not in the order of the pod names
  (shuffled by the seed), P9b against P9c: how many jobs are lost before and after the change of E7. This is the
  measurement that tells how much of the known limit is the order of the pods and how much the ties.

## Summary of the second pass

| Part | Must-fix | Should-fix |
|---|---|---|
| 1. Review fixes in P9a (`d942869d7`) | none | **S2-1**: the fix of Finding 1 does not see leftover pods of one SubGroup handed out before the leftover pods of another (the queue repeats a SubGroup, an order takes turns); the worksheet order is still taken for tried. Scenario and row in 1.2. |
| 2. P9c (`079edaa8e`) | none | **S2-2**: capacity and count charge the pods of a SubGroup with a nominated HyperNode to the candidate, although a job without hard topology places them outside it. |
| 3. P9b (`2c3ac7a5c`) | none | **S2-3**: the kind of a SubGroup ignores the order in which its pods are handled. **S2-4**: `filtersOrScores` leaves out the HyperNode gradient functions and the allocatable function (and the ready functions); no built-in plugin is affected. |

Experiments, none run: E5 (S2-1), E6 (S2-2), E7 (S2-3), E8 (optional). Each is one short `go test` process except
E8, which is one differential family in chunks.

### What I ran in the second pass

Read-only `git` (`diff`, `log`, `rev-parse`, `worktree add` / `remove` of three detached read worktrees under
`.015-p9-review-scratch/`), `grep` and file reads, and edits of this report. No build, test, vet,
lint, docker or kind.

One command went beyond my own worktrees: after removing them I ran `git worktree prune` in the repository. It drops
the bookkeeping of worktrees whose directory no longer exists, for the whole repository, and I ran it without `-v`,
so I cannot say whether it dropped an entry that was not mine. `git worktree list` afterwards still shows the main
repository, `volcano-015`, `volcano-015-p7`, `volcano-015-p9`, the three under `.015-p9-scratch/`, the four under
`.015-p9-regr-scratch/` and `/tmp/vc015-gates`. No branch, tag, commit or stash was made or changed.

---

# Third pass

> **State: complete.** Recheck of the changes made after the second pass, at the final tips P9a `188a426f9`, P9c
> `c3bef561a`, P9b `e39182339`, against the tagged states of the second pass (`review/015-p9a-2` = `d942869d7`,
> `review/015-p9c` = `079edaa8e`, `review/015-p9b` = `2c3ac7a5c`). Reading only; nothing was built or run by me. The
> read worktrees under `<workspace>/.015-p9-review-scratch/` are removed. Result: all four
> findings of the second pass are resolved, no new must-fix or should-fix; the table is at the end ("Summary of the
> third pass").

## T1 — P9a at `188a426f9` (`git diff review/015-p9a-2 188a426f9`)

Production code changed in two places only (`allocate/order_retry.go`, two lines of `allocate.go`); the rest is tests
and documentation. `file:line` are at `188a426f9`.

| Item | State | Reason |
|---|---|---|
| **S2-1 / F1** — the search's trial taken for the trial in the worksheet order | **resolved** | `trialSubJobs.expected` (`order_retry.go:122`–`129`, `:139`–`146`, `:180`–`188`, `:205`–`207`) is the queue an ordered trial in the worksheet order has: the order of the worksheet at the start (`queueOrder`, the same pop of the queue that `subJobsOf` makes for an order), the head is taken at every hand-out, a subJob that is taken back is appended. The queue of the worksheet is compared with its head at every hand-out; the first difference sets `diverged`, and the candidate is then not remembered (`asOrdered`, `:284`, `:577`). This is the comparison of the whole sequence, not of a symptom of it. |
| S2-1 row | present | "a SubGroup whose other pods the search places before the other pods of the next SubGroup" (`order_retry_test.go`, main table), my row unchanged, `{1, succeeded}`. The implementer ran it before the fix (E5: unplaced, `{0, step_bound}`), so the finding is confirmed by a run of his, not of mine. |

**Can the condition still be wrong?** By reading, in neither direction.

- *Remembered although an ordered trial differs*: no. Both trials start from the same state and hand out the same
  subJob at every step as long as `diverged` is false; what is taken back follows from what was handed out, so the two
  queues stay equal by induction. An empty `expected` with a subJob handed out also counts as a difference. What
  remains is what the first pass noted and what does not depend on the sequence: an ordered trial of a job that needs
  every SubGroup ends at an unplaced first SubGroup and the search's trial goes on (more steps, never a lost
  placement), and with ties drawn at random a repeated trial need not repeat.
- *Not remembered although the trials are the same*: only when the sequences differ and the difference changes
  nothing. That costs one trial in the candidate, which is counted as a step. Accepted by the disposition.

**The restore of `task.JobAllocatedHyperNode`** (`order_retry.go:486`–`492`, `:510`, `:526`–`528`; not asked for by a
finding of mine, found by the implementer's differential). Sound and complete by reading:

- Written by a trial at `allocate.go:1199` (nomination: into every task of the plan before it is allocated) and
  `:1471` (the ordinary path: before the node is chosen, so a task for which no node is best keeps it as well);
  cleared to `""` by `Statement.unallocate` / `unpipeline` for tasks that were placed. A task that a trial names and
  does not place is the leftover.
- Captured for **every** task of `job.Tasks`, whatever its status, after the search and before the first trial of the
  retry, so a value the search itself left is captured as it is and put back as it is ("as the search left it", not
  "empty"). `job.Tasks` gets no task and loses none between capture and restore.
- It is restored where the other fields of `searchLeft` are, on the one path "the retry placed the job nowhere". A
  retry that keeps a trial keeps it as it is, like the search (the same as for `Pod.Spec.NodeName`, N2 of the
  regression review).
- Reader: `network-topology-aware` (`network_topology_aware.go:613`), which scores nodes by it. Both writers set it
  again before a task is scored whenever placement is tracked, and neither writes when it is not, so a stale value
  was never read by a trial; the fix is about the trace, not about a placement.
- Other fields of a task that a trial writes (`grep` of the assignments in `framework/statement.go`,
  `framework/session.go`, `actions/allocate/*.go`): `NodeName` and `EvictionOccurred` (reset by the discard),
  `Status` (reset), `LastTransaction`, `Pod.Spec.NodeName`, `Pod.Status.NominatedNodeName` (captured and restored
  since the first pass and A2), `JobAllocatedHyperNode` (now). I found no further one. State that plugins keep per
  task in their event handlers is undone by the paired deallocate calls (first pass).
- Test: `TestAllocateOrderRetryKeepsNominations`, row "another SubGroup takes the room of the nominated node first";
  `describeSearchState` prints the field (`order_retry_test.go:219`), so the row compares it.

**Tests and documentation.**

| Item | Verdict |
|---|---|
| T3 extra row, `TestAllocateOrderRetryWritesTheSame` | Compares what is written to pods, to PodGroups and as events in three sessions on one scheduler cache, with and without the job cache. It uses the existing seams (`StatusUpdater`, `Recorder` of the cache, `WithUnschedulableJobCache`), no hook in production code. It asserts that the retry made trials in every session, so it cannot pass with the retry off. Three sessions are the first (searched) and two in which the cache leaves the job out; two would do, three is what was asked. |
| T4, row "a job that the retry leaves waiting" | Pins G1 as it was decided: off, the later job is bound; on, the job waits (1 allocated, 1 pipelined) and the later job has nothing; the plugins saw as many pods allocated and not deallocated as are held. |
| T12, `TestAllocateOrderRetrySwitchedOff` | The second session is compared with and without the argument (result, state, writes) and makes no trial in either. Sound. |
| T9, `TestAllocateOrderRetryWakesPodLeft` | Uses `JobCache.OnEvent` with a Pod Delete; for the searches with the fit bound it asserts only the safe direction, and says so. |
| D2 "free resources (idle or being released)" | True: `allocate.go:1765`–`1770` compares `minResources` with the idle and with the future idle resources. |
| D3 (cache gate), D5 (the job behind a waiting retry job), D6 (counter exported with 0) | Each sentence matches the test that is named for it (T3 row, T4) and the registration of the counter. |
| "the SubGroups that have such pods take turns … when it handled the SubGroups in the same sequence" | True of `push` and of `expected`. |

**New behaviour not asked for by a finding**: the restore above (it removes a trace; no placement changes), and one
cost: with the argument on, every trial of the search for a job with a SubGroup policy now clones and empties the
queue of its subJobs once (`queueOrder`, `order_retry.go:141`), *k* log *k* comparisons of the subJob order beside
the *k* placements of the trial. Jobs without a SubGroup policy and the argument off pay nothing (`noted` is false).
Note, no change asked.

**Verdict P9a: no must-fix and no open should-fix at `188a426f9`.**

## T2 — P9c at `c3bef561a` (`git diff review/015-p9c c3bef561a`, without what P9a brings)

The only production change of its own is in `allocate/order_retry_prechecks.go` (21 lines). `file:line` are at
`c3bef561a`.

| Item | State | Reason |
|---|---|---|
| **S2-2 / F2** — pods of a nominated SubGroup charged to a candidate they are placed outside of | **resolved** | `newRetryPrechecks` keeps the nominated HyperNode of every subJob for which `nominationSatisfiesHyperNodeConstraints` answers true without looking at the candidate (`order_retry_prechecks.go:110`, `:116`–`118`: no hard topology of the job or of any of its SubGroups, no hard PodGroup anti-affinity, the subJob not hard; the same three conditions as `allocate.go:1243`–`1247`). `skip` makes neither the capacity nor the count check for a candidate that does not hold every node of such a HyperNode that the nomination can use (`:174`–`184`, `view.rankNodes`, the set `allocateFromNomination` takes the nominated nodes from). |
| S2-2 row | present | "a SubGroup that is nominated to another rack, in a job without network topology" (`nominatedOutsideFixture`), `{1, succeeded}` in the rack. The implementer ran E6 before the fix with a SubGroup of two pods (rack `{0, capacity_short}` at `079edaa8e`); with one pod, as I wrote it, the finding did not show, for the reason he gives (a SubGroup of one pod loses its nomination in the first trial; in `1a520955f`). So the finding is confirmed by his run with his change to my scenario. |

**Is each check a proof again?** Yes, by reading. What the capacity and the count checks charge to a candidate must be
placed on the usable nodes of the candidate in every trial of the retry:

- A subJob without a nomination, and one whose nomination is not valid in a trial, is searched inside the candidate
  (`HyperNodeGradientForSubJobFn(subJob, hyperNodeForJob, …)`, `allocate.go:878`). That also holds for a subJob with
  an allocated HyperNode: its running pods are not in the worksheet and its pending pods are searched inside the
  candidate, so "allocated" needs no case of its own.
- A subJob with a nomination in a job or SubGroup that must fit a HyperNode uses the nomination only when
  `HyperNodeContainsNomination` holds for the candidate: without a constraining plugin that is "the nodes of the
  candidate include those of the nominated HyperNode" (`framework/hyper_node_candidate.go:72`–`74`), with
  `network-topology-aware` a domain inside the search root, which is inside the candidate (`:299`–`304` of the
  plugin). Placed inside, charged rightly.
- A subJob with a nomination that is used wherever the candidate is: charged only when every usable node of the
  nominated HyperNode is a usable node of the candidate, so its pods land inside in any case.

`view.rankNodes` in `skip` can set `view.narrowed` and mark the job uncacheable (`node_view.go:176`–`177`, `:255`).
It adds nothing: `allocateFromNomination` made the same call for the same HyperNode in the trial of the search in
which the subJob was handed out, on the same view of the job.

**Skipped less than necessary?** Yes, harmlessly. The exemption asks about every node of the nominated HyperNode,
not about the nodes the pods are nominated to, so a candidate that holds the nominated nodes and not the whole
HyperNode is not checked although it could be. That costs the trials of P9a in those candidates, for jobs without a
hard topology that have a SubGroup nominated by preemption. No change asked.

**"Same usable nodes" is unchanged** and comes before the exemption (`:163`–`170`): still the design's rule and not
a proof (N11).

**T8**, `TestAllocateOrderRetryPrechecksWakeJob`: sound. It asserts that no trial is made, that the job is left out
of the next session, and that the end of a pod on a node for which the search recorded nothing has it searched and
placed; without the rejection that names no node the last step fails, as the comment of the test says for the
searches without the fit bound. The new row for the pods per node (`capacity_short` in a zone with the CPUs and room
for two pods) and `TestFreeResources` cover rows 3 to 5 of my section 2.5; P11 (a task behind the Volcano scheduling
gate) and the count with two tier limits stay without a row, as the implementer says.

**Documentation** (`how_to_configure_scheduler.md`, the note on the candidates that are not tried again): the
corrections of 2.6 are in. Two small things in the new last sentences, neither worth a rebuild:

- "a job that has no network topology": the code asks for no *hard* topology of the job and its SubGroups and no
  hard PodGroup anti-affinity; a job with a soft topology is in the class as well.
- "So is a job … tried again in every candidate": the capacity and count checks are dropped for it; a candidate with
  the same usable nodes as one before it is still left out.

**New behaviour not asked for**: none of its own.

**Verdict P9c: no must-fix and no open should-fix at `c3bef561a`.**

## T3 — P9b at `e39182339` (`git diff review/015-p9b e39182339`, without what P9a and P9c bring)

Production changes of its own: `allocate/order_retry_kinds.go`, `framework/session_plugins.go`, the comment of
`PodMetadataKeysFn` in `api/types.go`, one declaration each in `plugins/gang/gang.go` and `plugins/sla/sla.go`. What
P9b changes in `allocate/order_retry.go` is line for line what it was at `2c3ac7a5c` (the two diffs
`079edaa8e..2c3ac7a5c` and `c3bef561a..e39182339` of that file are equal), so the rule is as reviewed. `file:line` are
at `e39182339`.

| Item | State | Reason |
|---|---|---|
| **S2-3 / F3** — the kind ignored the order of the pods | **resolved** | `sort.Strings(kindsOfTasks)` is gone (`order_retry_kinds.go:230`–`239`). The kind is the policy and the kinds of the tasks in the order in which a clone of the task queue of the SubJob's worksheet hands them out. |
| **S2-4 / F4** — "filters or scores" was too narrow | **resolved** | `decidesPlacement` (`session_plugins.go:608`–`689`) adds, each under the flag the session asks it with: the HyperNode gradient for jobs and for SubJobs and the candidate function (`EnabledHyperNodeGradient`), allocatable, job ready, job pipelined, SubJob ready and SubJob pipelined, and the SubJob minimum tasks with either of the last two. `gang` and `sla` declare. |

**Which order is in the kind, and is it the order of a trial?** Yes. The task queue of a SubJob's worksheet is built
with `Session.TaskOrderFn` (`allocate.go:404`): the task order functions of the plugins, then the number at the end
of the pod name, the creation time, the UID. A trial works on a clone of the job's worksheet and takes the tasks
from that queue (`allocateResourcesForTasks`, and `validateNomination` for a nomination), so it handles them in the
order `subJobKind` reads. The worksheet that is read is the job's own, which the trials do not consume. One limit,
note only: the order is read once, when the retry starts. A plugin that only orders tasks and whose order changes
while tasks are placed is not asked to declare, and the kind then has the order of the start. Of the built-in
plugins only `task-topology` orders tasks that way, and it does not declare, so every SubGroup is a kind of its own
with it.

The implementer ran E7 before the fix (the scenario unplaced, `{0, promoted_subgroup_blocked_again}`, one kind) and
E8 (a `shuffled` family: 8 jobs lost per option set before the fix, identical to P9c after it). Both are his runs.
The rows: "the same pods in another order" expects two kinds, "pods that differ from each other, in the same order"
one, "the same pods in another order by their UIDs" two; `TestAllocateOrderRetryOfPodsInAnotherOrder` is my scenario
with the rack score fixed by the test plugin.

**The wider set.** Complete by reading against every `Add…Fn` of the session: what is left out orders (jobs, queues,
SubJobs, tasks), is asked about a queue or a whole job before a SubGroup is placed (overused, job valid,
enqueueable), or belongs to eviction and reservation. `AddHyperNodeCandidateFn` is in the set. A correction to my
second pass: I struck that function from S2-4 because I did not find it in `session_plugins.go`; it is in
`framework/hyper_node_candidate.go`, and the implementer was right to include it. The minimum-tasks function counts
also when the plugin has no ready function, where the session does not ask it; that is the safe side.

**The declarations of `gang` and `sla`**, audited like the others:

| Plugin | Functions of the set | What they read of a pod | Declaration |
|---|---|---|---|
| `gang` (`gang.go:61`) | job ready and pipelined, SubJob ready and pipelined, SubJob minimum tasks | counts of tasks by status, the minimum per role (`CheckTaskReady`, `CheckTaskPipelined`), best-effort from the requests. No `Labels`, no `Annotations`, no `task.Pod` in the file. Status is equal for the tasks compared (all pending); role and requests are in the kind | nothing: right |
| `sla` (`sla.go:89`) | job pipelined | the waiting time of the job, from the PodGroup or the plugin arguments (`api/job_info.go:563`–`570`) | nothing: right |

**The default configuration still has `complete == true`.** The chart's `volcano-scheduler.conf` enables `priority`,
`gang`, `conformance`, `overcommit`, `drf`, `predicates`, `proportion`, `nodeorder`, `binpack`. Of these `gang`,
`predicates`, `proportion`, `nodeorder` and `binpack` register a function of the set, and each declares; the other
four register none (`grep` of the registrations of every plugin directory against the set). The same holds with
`capacity`, `network-topology-aware`, `group-topology-affinity`, `nodegroup` and `sla` added. Not declaring, and so
falling back: `deviceshare`, `numa-aware`, `resource-strategy-fit`, `task-topology`, `tdm`, `usage`, and `extender`
with a predicate, prioritize or job-ready verb, which is the list of the user guide. `extender` with only a job-ready
verb, the one opaque case of S2-4, now falls back. `TestPodMetadataKeysOfPlugins` has a row for each; no test asserts
the chart's configuration as a whole, and none is needed beside the rows. The Kind run of P9b shows it in the `kinds`
value of the log.

**T5 and the notes.**

| Item | Verdict |
|---|---|
| T5, `TestAllocateOrderRetrySkipsSizesOfAKind` | Commits the second mechanism as the known limit with its control: with kinds `{4, step_bound}` in the rack and the zone and nothing placed, with a plugin that does not declare `{5, succeeded}` and six pods placed; `maxSteps` 5 = (1 + 2) + (1 + 1). Honest. |
| T7, `TestAllocateOrderRetryOfOneKindWakesAsWithout`, and the cache row "a job whose SubGroups are of one kind and that fits nowhere" | Close item 3 of my 3.6: no trial, cached, and woken exactly as without the argument. |
| The known limit with two mechanisms | Both are named with an example each. The numbers (152 of 188; 32 of 116; 4 of 72) are those of the regression analyst's file `evidence/p9/regression-review/runs/analysis-kinds-lost-second.txt`; I did not rerun them. The guide leaves out the 4 that kinds gained, as before. |
| The job behind a waiting retry job; the cache gate | Inherited from P9a, checked in T1. The cache note adds the sentence for a job of one kind (N17). |
| N16, N17, N19, N21 | Applied. N18 half: the kinds are numbered once per job (`subJobKinds`, `order_retry_kinds.go:196`–`210`; the numbering is by first appearance in the queue, the same that `newPromotedSubJobs` made, so nothing else changes); the kinds of a job whose candidates are all left out are still computed, measured by the implementer within the noise. Closed. |

Three sentences of the guide that are looser than the code, none worth a rebuild:

- "which for pods of one priority follows the number at the end of their names": and, where that number is equal or
  absent, the creation time and the UID. That case is the one the row "by their UIDs" is about.
- The second example ("is placed only with three of the SubGroups of 2 CPUs first") holds for the nodes the pods
  choose among two that score the same; the fixture says so, the guide does not.
- "a plugin that only orders jobs, SubGroups or pods, also by a label of the pods, changes no kind": it changes no
  kind by what it declares; the order it gives the pods is in the kind.

**New behaviour not asked for**: none. The numbering of the kinds answers N18, the wider set and the two
declarations answer F4.

**Verdict P9b: no must-fix and no open should-fix at `e39182339`.**

## Summary of the third pass

| Branch | Tip | Findings of the second pass | Open |
|---|---|---|---|
| P9a | `188a426f9` | S2-1 resolved | none |
| P9c | `c3bef561a` | S2-2 resolved | none |
| P9b | `e39182339` | S2-3 and S2-4 resolved | none |

No new finding of should-fix or must-fix severity. The notes of this pass are the cost of `queueOrder` per trial of
the search with the argument on (T1), the exemption of the prechecks that is wider than it must be (T2), the order
of the tasks read once (T3), and five loose sentences of the user guide (two in T2, three in T3).

All of this is from reading. The experiments E5 to E8 were run by the implementer, not by me; I checked that the
rows he committed for them are the scenarios I described and that they assert the outcome, not that they pass. I
did not check the gates, the differentials or the mutation runs he reports.

### What I ran in the third pass

Read-only `git` (`diff`, `log`, `show`, `rev-parse`, `cat-file`, `worktree add` and `remove` of three detached read
worktrees under `.015-p9-review-scratch/`), `grep`, `sed` and file reads. One scratch file of mine,
`.015-p9-review-scratch/p9c-doc.diff`, written and deleted. No build, test, vet, lint, docker or kind; no
`git worktree prune`.
