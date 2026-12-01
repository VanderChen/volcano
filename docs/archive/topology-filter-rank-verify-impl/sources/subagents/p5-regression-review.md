# P5 (`hyperNodeDecisionRecordEnable`) — customer behaviour and regression analysis

Role: customer behaviour and regression analyst (AGENTS.md, "Required Subagent Participation", item 4). I did not write
or change the code of P5. The only files I wrote are this report and `evidence/p5/regression-review/`. No Kind, no
docker, no benchmark, no linter, no `-race` suite, no mutation run. Nothing was committed, pushed, tagged or stashed.

Paths: T = `issues/features/015-topology-filter-rank-verify-impl-IP/`; E = `T/evidence/p5/regression-review/`.
`file:line` references are to `9b972fccd`. "The argument" is `hyperNodeDecisionRecordEnable`; "the summary" is what it
puts after `Search:`; "off" / "on" = without / with the argument, the other arguments being the same.

## 0. Commits analysed

| | commit | what |
|---|---|---|
| before | `e39182339` | tip of P9b, the commit P5 starts from |
| after | **`9b972fccd`** | the tip of `feat/015-topology-filter-rank-verify-impl-p5-decision-record` that I was given: five commits on `e39182339`. **Everything in this report is about this commit unless section 5.4 is named** |
| upstream | `2006640ed` | read only (static analysis); my harness uses fixtures that do not exist there |

**The branch moved while I worked.** At 18:06 UTC (and still at 18:16 UTC, when I finished) it pointed at `d6aae3c78`, one commit on `9b972fccd`, committed at
17:23 UTC with the message "wip: review round of the decision record, not compiled yet" (production code in
`decision_record.go`, `api/job_info.go`, `cache/cache.go`, `metrics/hypernode_search.go`, +410 lines of tests, the user
guide). It is work in progress and can move again. I ran a short pass on it (section 5.4, **preliminary**): it
compiles, it is off-path identical, it removes R2, it keeps R1 and documents it. Whatever becomes the final tip needs
the reruns of section 10 (about 75 minutes of machine time).

## 1. Verdict

**With the argument off, P5 is not observable**: in 20,160 single sessions and 18,000 sessions of runs of 20 the
scheduler at `9b972fccd` is byte-identical to `e39182339` in placements, reports, state, unschedulable-job-cache
records, callback counts, PodGroup and pod status writes, events and the log at verbosity 3. Two disclosed surface
differences: one key more in one `-v=3` log line, and the warning when the argument is set without
`hyperNodeRankVerifyEnable`. No metric series is exported, and the heap objects allocated in a session are those of
`e39182339` (4,178,726 against 4,178,701 for 200 pending jobs with 64 candidates each).

**With the argument on, the record is a pure observer of the search**: in every one of the 16 combinations of the
other action arguments that contain `hyperNodeRankVerifyEnable` and `deterministicTieBreakEnable` (and in the same 16
with the usable-region plugin argument), a session is the session without the argument once `Search: <summary>` is
taken out of what the job and its PodGroup report — placements, order and number of trials, plugin callbacks, cache
records, pod conditions, pod events (14,880 single sessions and 54,000 + 54,000 sessions of runs of 20). In the 16
combinations with `hyperNodeRankVerifyEnable` and ties at random the two arms cannot be compared session by session
(two runs of one binary differ); their totals agree within what two runs of one arm differ by. In the 32 combinations
without `hyperNodeRankVerifyEnable` the argument does nothing but log its warning once.

**The central risk — status writes for a job that stays pending in an unchanged cluster — is real in one situation
(R1)**, which 4,800 runs of 20 sessions over random scenarios did not produce and a hand-made case does: a job that
is searched after a job that can only wait. Everywhere else the summary is stable: 0 of 6,920 jobs with a summary changed it while
the rest of their message stayed, in the sessions that see the cluster of the session before, with ties at random,
with tie rounds, with the retry, and with the `UnschedulableJobCache` gate (tested, also with records that expire).

**Findings** (section 3):

- **R1 — regression, medium**: in an unchanged cluster, the summary of a job that is searched behind a job that can
  only wait alternates as the waiting job is given another of equally scored racks from session to session: **11
  PodGroup updates in 20 sessions instead of 1**, in every argument set without the job cache. The guide at `9b972fccd`
  says the opposite.
- **R2 — regression of the new text, low**: the summary is not cleared when a later action of the same session places
  the job; the PodGroup then reads `… 2 Pipelined … Search: no placement exists …`. (Evidence: an emulation of such an
  action. Removed in the work-in-progress commit, by the same emulation.)
- **W1 — accepted-if-documented**: when the cluster changes, a count can change where the rest of the message does
  not: +0.4 % to +1.9 % PodGroup updates in the random scenarios, **×7 in a construction** (one update per pending job
  whenever a rack crosses the threshold); never a pod update.
- **T1 — accepted-if-documented, low**: "no placement exists" rests on `minResources` as declared.
- Documentation gaps D0–D9, among them a third place the summary appears in (the event of the Volcano Job) and the
  one-session lifetime of the summary under the `UnschedulableJobCache` gate.

**Not verified, and blocking `DONE` under AGENTS.md**: P5 has no Kind run, and its branch is not final. Section 5.3
lists what a Kind run must check.

## 2. Before / after matrix

Before = `e39182339` with the same other arguments. S = static analysis, T = tests I ran, K = Kind (none for P5).
Classifications: **intended** (brief / design §4.6 / user guide say so), **accepted-if-documented**, **regression**,
**pre-existing**.

| # | Aspect | Before | After, argument off | After, argument on | Classification, evidence |
|---|---|---|---|---|---|
| 1 | Key, default, parsing | no such key; an unknown key is ignored | read at every `Execute` into fresh options; default off | on: boolean `true`, or a string `strconv.ParseBool` accepts | intended. S `allocate.go:230`, `framework/arguments.go:81-108`; T `e39182339` given the key = without it (960 sessions) |
| 2 | Invalid value, key removed, reload | — | a value that is no boolean → `Could not parse argument` warning in every session, treated as off (as for every argument); key removed → off at the next session; no restart | same | intended (existing `GetBool`). S; T arm switched after session 8 on one cache (row 17). K: not run |
| 3 | Illegal combination (without `hyperNodeRankVerifyEnable`) | — | — | counts as off; one warning when the combination appears, none in later sessions; no summary, no metric series, nothing else differs | intended. S `allocate.go:234-242`; T 5,280 tie-break sessions identical, 960 sessions of runs of 20: warning in session 1 only |
| 4 | Every combination with the other switches | — | identical | with rank: pure observer, compared exactly in the 16 sets with the tie-break (+16 with the usable region) and by totals in the 16 with ties at random; without rank: ignored in all 32 | intended. T factorial over the six action arguments, section 5.2 a–c |
| 5 | Placements, trials and their order, callbacks, cache records | — | identical | identical: class and nodes of every job, task and SubJob state, node resources, plugin ledger, callback counts, the ordered `-v=3` trial lines, the record of the unschedulable job cache | intended. T 14,880 single sessions + 108,000 sessions of runs. **Nominations: not generated** (U2) |
| 6 | PodGroup `Unschedulable` condition message of a job no HyperNode is found for | `…. HyperNode: …; Node: …` | identical | `…. HyperNode: …; Search: <summary>; Node: …`; +121 bytes median, +200 max in my scenarios (bound 512 + 10) | intended. T 13,413 summaries, all match the grammar of the guide; examples section 4 |
| 7 | PodGroup `Unschedulable` event | same text as the condition, recorded in every session while the phase is Pending / Inqueue / Unknown | identical | same text with the summary; as many events; the message is as stable as the condition | intended. T |
| 8 | Pod `PodScheduled` condition, `FailedScheduling` event, nominated node | — | identical | identical, byte for byte: no summary in any pod write or pod event | intended. T 0 of 305,513 pod updates of the runs of 20 with the argument; S `cache.go:1813-1815` (`FitErrorForTasks`) |
| 9 | Event of the Volcano Job (`PodGroupPending`) | the job controller copies the message of the PodGroup's latest condition into an event of the `Job` | identical | **the copy carries the summary**: a third place, written by the controller manager | accepted-if-documented (D1). S `pkg/controllers/job/job_controller_actions.go:458,1055-1073`. Not run |
| 10 | `JobInfo.FitError()` for other callers | text without summary | identical (`SearchSummary` empty) | includes the summary once allocate has searched the job; two callers in the tree (gang `gang.go:269`, cache `cache.go:1799`); `FitErrorForTasks()` is new | intended (D8 of the implementer); upgrade note D8. S |
| 11 | Write traffic, cluster unchanged | condition written once, then nothing while the message is the same | identical | identical in the random runs (PodGroup updates, pod updates, events equal session by session; 0 updates for the summary alone). **Not identical for a job searched behind a job that can only wait**: the summary alternates, 11 PodGroup updates in 20 sessions instead of 1 | **regression R1**. T section 4, case c14 |
| 12 | Write traffic, cluster changing | the message changes when the HyperNode summary or the reason of one candidate changes | identical | **more sensitive**: also when any candidate moves between "failed verification" and "skipped by resources" | **W1**, accepted-if-documented. T section 4 |
| 13 | `UnschedulableJobCache` gate | a cached job is not searched and reports the short text; the detailed text returns when it is searched again | identical | the summary comes and goes with `HyperNode:` and `Node:`; as many writes | intended; D2. T 54,000 + 9,000 sessions, 0 differ |
| 14 | "no placement exists" | — | — | said when every candidate was skipped by resources or none is left; also **without** `hyperNodeFitBoundEnable` (the total-resources check of the SubJob); never for a job another argument set places, except through `minResources` | intended + **T1**; **R2** when a later action places the job. T section 3 |
| 15 | Counts against the HyperNodes | — | — | per tier, the counts add up to the HyperNodes the `HyperNode:` part reports as available, in all 13,413 summaries; the widest tier of a job without a hard limit is the cluster as a whole, which is no HyperNode object | intended; D4. T |
| 16 | Elastic job (ready, pods left), job searched twice in a session | event `pod group is ready, 1 Pending, 2 Binding …` in the session that binds; nothing once the pods run | identical | that one event carries the summary of the second search (`Search: no placement exists, tier-1: 1 skipped by resources` next to `pod group is ready`); no condition; nothing once the pods run | intended, documented. T cases c06, c13; 573 ready jobs with a summary in the tie-break sets, each in one PodGroup event and in no PodGroup update |
| 17 | Switching the argument | — | — | off → the next session rewrites the condition of every PodGroup that is still pending, once; on → the same, once. PodGroups that were scheduled keep their last `Unschedulable` condition, with the summary, until they are deleted or pending again | intended; D5. T section 5.2 f; S `session.go:941-963` |
| 18 | Scheduler restart | — | identical | no state of the record survives a session; the same writes as without the argument | intended. S `allocate.go:272`; T section 5.2 f |
| 19 | Rollback to `e39182339` or `2006640ed` | — | — | the key is ignored; the old scheduler rewrites the condition of every pending PodGroup once (the text differs); nothing parses the message | intended; D5. T `e39182339` given the key; S |
| 20 | Session cost | — | task attempts identical; heap objects allocated as at `e39182339` (differences of 0 to 0.02 %, both signs) | task attempts identical; heap objects allocated ×1.001–1.004 at `-v` below 3, ×1.010 at `-v=3` (the reasons of up to 16 candidates of every searched job are made, also for the jobs that stay pending and log nothing), ×1.11 at `-v=4` (bytes ×1.27) | intended. T section 5.2 g (counts, no time) |
| 21 | Memory kept between sessions | — | none | one record per job searched by HyperNode, until the next `Execute`: about 1.1 kB per job at `-v` below 3 and 3.1–4.0 kB at `-v=3` (64 candidates; measured as heap in use after the first session) | intended (D9 of the implementer). T section 5.2 g |
| 22 | Log at `-v=3` (chart default, `values.yaml:257`) | — | one key more in "Search options of the allocate action changed" | + one line `Selected hyperNode for job` per search that places a job (11,363 in 9,600 sessions = the placed job searches counted by the metric); none of the `-v=4` lines; the warning of row 3 | intended. T section 5.2 a, g |
| 23 | Metrics | — | **no series** of the record, also not with value 0 | 5 families `volcano_hypernode_search_*`, labels `unit` (2) and `result` (3) only: at most 6 + 4 × 2 × 15 = 126 series; they stay with their last values after the argument is switched off, until the restart | intended; D6. T `TestP5RegrMetricSeries`; S `metrics/hypernode_search.go` |
| 24 | Plugins and actions built against the framework | — | compile unchanged: only additions to exported API (`JobInfo.SearchSummary`, `JobInfo.FitErrorForTasks`, `api.FormatJobSchedulingDimensions`, `api.SearchSummaryPrefix`, `metrics.RegisterHyperNodeSearchDecision`) | a caller of `JobInfo.FitError()` after the allocate action gets the summary in the text | intended; D8. S `git diff e39182339 9b972fccd` removes no exported line |

### 2.1 The texts, for representative jobs

Hand-made cases (`E/zz_p5regr_cases_test.go`; nodes of 8 CPUs), one session each under eight argument sets. In every
case and set the condition and the event of the PodGroup with the argument are those without it with
`; Search: <summary>` put in after the HyperNode summary — checked byte for byte — and the conditions and events of the
pods are the same. The full texts without and with the argument, with the pod messages, are in
`E/runs/cases-session1.txt`. One pair in full (c01, every set):

```text
off  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Node: job0-loose-0: In hyperNode zone-0-rack-3: 0/2 nodes are unavailable: 2 node(s) had untolerated taint(s).
on   2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Search: no placement found, tier-1: 2 failed verification, 2 skipped by resources; Node: job0-loose-0: In hyperNode zone-0-rack-3: 0/2 nodes are unavailable: 2 node(s) had untolerated taint(s).
```

| Case | Job | Result | What the argument adds between `HyperNode: …` and `Node: …`, by argument set |
|---|---|---|---|
| c00 | hard in a rack, no SubGroups: 2 pods of 4 CPUs, 4 racks whose nodes have 3 CPUs free | not placed | `Search: no placement exists, tier-1: 4 skipped by resources` (every set) |
| c01 | hard in a rack: racks without room, with room for one pod, with nodes the pods do not select, with a taint | not placed | `Search: no placement found, tier-1: 2 failed verification, 2 skipped by resources` (every set) |
| c02 | 2 SubGroups hard in a rack each, job hard in a zone: zone 0 holds one SubGroup, zone 1 none | not placed | `Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; tier-2: 1 failed verification, 1 skipped by resources` (every set) |
| c03 | usable region: hard in the region, must stay out of zone 0, zone 1 full | not placed | `Search: no placement found, tier-1: 2 skipped by resources; tier-2: 1 failed verification` (tie+rank)<br>`Search: no placement exists, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources` (tie+rank+fit, tie+rank+fit+queue, tie+rank+fit+retry, all six)<br>`Search: no placement found, tier-1: 2 skipped by resources; tier-2: 1 failed verification; tier-3: 1 failed verification` (tie+rank+region)<br>`Search: no placement exists, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources; tier-3: 1 skipped by resources` (tie+rank+fit+region, all six + region) |
| c04 | queue node filter: the queue cannot use rack 0 nor the node of rack 1 that has room | not placed | `Search: no placement found, tier-1: 2 failed verification, 1 skipped by resources` (tie+rank, tie+rank+fit, tie+rank+fit+retry, tie+rank+region, tie+rank+fit+region)<br>`Search: no placement exists, tier-1: 2 skipped by resources` (tie+rank+fit+queue, all six, all six + region) |
| c05 | the retry with other orders finds nothing either | not placed | `Search: no placement found, tier-1: 1 failed verification, 1 skipped by resources; tier-2: 1 failed verification` (every set) |
| c06 | elastic: 3 pods, 2 enough, the rack holds 2 (searched twice in the session) | ready, bound | `Search: no placement found, tier-1: 1 failed verification` (tie+rank, tie+rank+region)<br>`Search: no placement exists, tier-1: 1 skipped by resources` (tie+rank+fit, tie+rank+fit+queue, tie+rank+fit+retry, all six, tie+rank+fit+region, all six + region) |
| c07a | releasing resources are enough: the job waits | waits | — (no summary) (every set) |
| c07b | releasing resources are not enough | not placed | `Search: no placement exists, tier-1: 2 skipped by resources` (every set) |
| c09a | no rack holds the job, the zone does: placed at the wider tier | ready, bound | — (no summary) (every set) |
| c09b | neither a rack nor the zone holds the job | not placed | `Search: no placement exists, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources` (every set) |
| c10 | minResources above what the pods request and above what a rack has free | not placed | `Search: no placement exists, no hyperNode is available` (every set) |
| c11 | soft network topology, no SubGroups | not placed | `Search: no placement found, tier-1: 2 skipped by resources; tier-2: 1 failed verification; tier-3: 1 failed verification` (tie+rank, tie+rank+region)<br>`Search: no placement found, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources; tier-3: 1 failed verification` (tie+rank+fit, tie+rank+fit+queue, tie+rank+fit+retry, all six, tie+rank+fit+region, all six + region) |
| c12 | a second job after the first took the room (job1) | not placed | `Search: no placement exists, tier-1: 2 skipped by resources` (every set) |
| c13 | an optional SubGroup is left (searched twice in the session) | ready, bound | `Search: no placement exists, tier-1: 1 skipped by resources; tier-2: 1 skipped by resources` (every set) |

For c06 and c13 the text is that of the `Unschedulable` event of the session that binds the job (`pod group is ready,
1 Pending, 2 Binding, 2 minAvailable; … Search: no placement exists, tier-1: 1 skipped by resources; …`); the PodGroup
gets no `Unschedulable` condition, and nothing is written once the pods run. With the `UnschedulableJobCache` gate a job
that the cache leaves out (c01, c03, c04, c11 here) reports the short text `pod group is not ready, 2 Pending, 2
minAvailable; Pending: 2 Unschedulable` from the second session on, with and without the argument, until it is
searched again; the jobs the cache does not hold (the other "not placed" rows) are searched in every session and keep
the text above.

## 3. Findings, by severity

### R1 — regression, medium: in an unchanged cluster the summary of a job behind a job that can only wait alternates; every change is a PodGroup status write

- **What.** A job that can only wait for resources that are being released is pipelined anew in every session. Where
  HyperNodes score the same for it, it is given another one from session to session — by its tie round with
  `deterministicTieBreakEnable` (the round advances in every session in which the job is tried), at random without.
  What it waits for is not free for the jobs searched after it. For such a job a rack is then "skipped by resources"
  in one session and "failed verification" in the next, and its summary changes although no pod and no node of the
  cluster does. Without the argument its message does not change: the HyperNode summary and the reason of the last
  rack by name are the same.
- **Reproduction** (`E/zz_p5regr_cases_test.go`, case `c14-behind-a-job-that-waits`; `E/runs/case-c14.txt`): one zone,
  two racks of two nodes of 8 CPUs, all full; in rack 0 a pod of 4 CPUs terminates, in rack 1 a pod of 8 CPUs. `job0`,
  one pod of 4 CPUs, hard in a rack, can only wait, in either rack. `job1`, two pods of 2 CPUs that select nodes no
  rack has, hard in a rack, is searched after it and never placed. 20 consecutive sessions on one scheduler cache,
  nothing changes between them:

  | Argument set | PodGroup updates of `job1` off / on | Pod updates of `job1` off / on | Pod updates of `job0` off / on |
  |---|---|---|---|
  | `tie+rank`, `tie+rank+fit`, `tie+rank+fit+sg`, `tie+rank+retry`, all six | 1 / **11** | 2 / 2 | 11 / 11 |
  | `rank` (ties at random) | 1 / **14** | 2 / 2 | 13 / 14 |
  | `rank+fit` (ties at random) | 1 / **10** | 2 / 2 | 10 / 10 |
  | all but the tie-break | 1 / **13** | 2 / 2 | 9 / 13 |
  | every set, with the `UnschedulableJobCache` gate | 2 / 2 | 4 / 4 | 11 / 11 (±) |

  ```text
  off, every session  …; tier-1 2/2; Node: job1-loose-0: In hyperNode zone-0-rack-1: 0/2 nodes are unavailable: 1 Insufficient cpu, 1 node(s) didn't match Pod's node affinity/selector.
  on, session 1       …; tier-1 2/2; Search: no placement found, tier-1: 1 failed verification, 1 skipped by resources; Node: … (the same)
  on, session 2       …; tier-1 2/2; Search: no placement found, tier-1: 2 failed verification; Node: … (the same)
  on, sessions 1–20   A B B B A A B B A A B A B A A B B B B A   (tie+rank; A = job0 waits in rack 0, B = in rack 1)
  ```

  `run-sessions.sh p5 on cases 1 3,7,2,6,63,62,35,15 20 1 REGR_RUN=1 REGR_SKIP=15 TAG=c14all` (and `off`).
- **Why the random runs did not show it.** It needs a job that waits, equally scored HyperNodes for it, and a job
  behind it whose candidates are near the threshold only in some of them, with the rest of its message untouched. In
  6,920 jobs with a summary in sessions that see an unchanged cluster, none did. The implementer's 20-session test has
  one job per scenario; his argument "every candidate is tried from the same state" holds within one search and not
  for the state the search starts from.
- **Who and how much.** Every pending job with network topology that is searched behind a waiting job, for as long
  as that job waits — the grace period of the pods it waits for, or without end for a pod that hangs in termination —
  one PodGroup update per change, up to one per scheduling period per job. The pods of the waiting job are updated at
  the same pace with and without the argument (pre-existing, N4). With the `UnschedulableJobCache` gate the job behind
  is cached and not searched, so it does not alternate.
- **Against what was promised.** Design §4.6, third constraint, and the brief exclude from the message whatever
  changes from session to session; the guide at `9b972fccd` says "a job that stays pending in a cluster that does not
  change reports the same summary in every session, and the status of its PodGroup is written as often as without the
  argument". The work-in-progress commit rewrites that sentence into a description of this behaviour (section 5.4);
  it does not change it.
- **Options.** (a) Accept and document (what the work-in-progress commit does); then say who should not turn the
  argument on. (b) Make the summary independent of what waiting jobs hold: count a candidate as skipped only against
  the resources without the pipelined tasks of other jobs of the session — that changes what "skipped by resources"
  means and needs its own review. (c) Do not write a summary that differs from the last one written only in the
  split between two verdicts more often than every n seconds. (d) Report one count for "not placed" instead of the
  split. My recommendation: decide between (a) and (c) with the numbers above; (b) and (d) change the feature.
- **Guard.** Test T4 of section 8 (missing at `9b972fccd`).

### R2 — regression of the new text, low: the summary outlives the allocate action; "no placement exists" is shown for a job that a later action of the same session has placed

- **What.** `job.SearchSummary` is set by the allocate action (`decision_record.go:814`) and read at session close
  (`gang.go:269`, `cache.go:1799`). No other action clears it. When the allocate action finds no HyperNode and a later
  action of the same session — `preempt`, `gangpreempt`, `reclaim`, `backfill` — places the job, the PodGroup condition
  and event of that session carry the summary of the search that failed, next to the task counts of the placement.
- **Evidence.** Static: the four actions do not touch `SearchSummary`, `JobFitErrors` or `NodesFitErrors`
  (`grep` over `pkg/scheduler/actions/{preempt,gangpreempt,reclaim,backfill,utils}`). Test, **an emulation, not the real
  actions**: after the allocate action the harness evicts the running pods of other PodGroups on a node and pipelines the
  pending tasks of the job there in a statement that it commits — what those actions leave (`REGR_PIPELINE=1`,
  `regrPipelineUnplaced`). Result, `E/runs/cases-later-action-pipelines.txt`, case c00, set tie+rank+fit:

  ```text
  off  2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; subJob ns/job0: 0/6 hyperNodes available (minResource: cpu 8000.00, memory 2147483648.00, pods 2.00): tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 0/4 (3 networkTopology, 1 minResource)
  on   … the same …; Search: no placement exists, tier-1: 4 skipped by resources
  ```

  Of the first fifteen cases, six end with `… Pipelined … Search: no placement exists …` and five with
  `… Pipelined … Search: no placement found …`.
- **Why a regression and not only staleness.** The parts `HyperNode:` and `Node:` are stale in the same way before P5
  (visible in the `off` line). They describe candidates; the new part makes a statement about the job, and the guide
  says it is made "only when no candidate was tried and none is left that the job fits". For one session — until the
  next search, which then places the job by its nomination and reports no summary — the PodGroup says that no placement
  exists and that its pods are pipelined.
- **Who.** Configurations with the argument and an action that preempts or reclaims after `allocate`. Opt-in.
- **Options.** (a) Do not report the summary for a job that holds allocated or pipelined tasks that the allocate action
  did not place (the elastic case of row 16 must keep its summary: there the allocate action itself made the second
  search). (b) Document: "the summary is that of the allocate action; a job that `preempt`, `gangpreempt` or `reclaim`
  makes room for in the same session still reports it in that session". With (b) this becomes accepted-if-documented.
- **In the work-in-progress commit** `JobInfo.FitError()` leaves the summary out for a job that has an allocated or
  pipelined task; under the same emulation no case keeps it (section 5.4). Side effect: an elastic job that is ready
  with a pipelined task no longer reports the summary of its second search (8 jobs in 4,800 sessions).
- **Guard.** Test T6 of section 8 (missing at `9b972fccd`). Kind K11.

### W1 — accepted-if-documented: in a changing cluster the summary changes where the rest of the message does not; every such change is a PodGroup status write

- **What.** The counts follow the free resources of every candidate: a candidate moves between "failed verification"
  and "skipped by resources" when its free resources cross what the job needs. Without the argument the message holds
  the HyperNode summary and the node-level reason of one candidate (the last by name), so a change in another candidate
  is not a change of the message.
- **Seen first** in the runs of 20 sessions, in session 2 — the session after other jobs of the scenario were bound:
  family `tight`, seed 21, scenario 5, job0, every argument set (`E/runs/analysis-traffic-main-c0.txt`):

  ```text
  session 1  … tier-1 8/8; Search: no placement found, tier-1: 6 failed verification, 2 skipped by resources; tier-2: 2 failed verification; tier-3: 1 failed verification; Node: job0-p0-g1-1: In hyperNode zone-0-rack-2: resources fit at most 0 of 1 required pods: Insufficient cpu.
  session 2  … tier-1 8/8; Search: no placement found, tier-1: 5 failed verification, 3 skipped by resources; tier-2: 2 failed verification; tier-3: 1 failed verification; Node: job0-p0-g1-1: In hyperNode zone-0-rack-2: resources fit at most 0 of 1 required pods: Insufficient cpu.
  ```

  Without the argument the PodGroup is not written in session 2.
- **How often (T, sets with `deterministicTieBreakEnable`, where the two arms can be compared write by write).**

  | Run (section 4) | Sessions | PodGroup updates off → on | of them only for the summary | Pod updates off → on |
  |---|---|---|---|---|
  | main, pods run after they are bound | 54,000 | 10,051 → 10,087 | 36, all in session 2 | 56,214 → 56,214 |
  | the same with the `UnschedulableJobCache` gate | 54,000 | 9,576 → 9,593 | 17, all in session 2 | 48,418 → 48,418 |
  | bound pods stay `Binding` | 9,000 | 1,036 → 1,046 | 10 | 8,690 → 8,690 |
  | a pod is deleted after session 8 (with and without the gate) | 18,000 | 3,305 → 3,324 | 19, all in session 9 | 19,837 → 19,837 |
  | a pod is deleted after every session (the cluster empties) | 12,000 | 2,360 → 2,387 | 27 | 10,260 → 10,260 |
  | a pod is deleted and back a session later (the cluster changes before every session and stays full) | 12,000 | 3,847 → 3,919 | 72 (3 to 5 in every session) | 20,023 → 20,023 |
  | constructed: 64 racks each one freed pod short, 20 pending jobs, a pod is deleted after every session | 20 | 20 → 140 | 120 | 80 → 80 |
  | the same with 100 pending jobs | 20 | 100 → 700 | 600 | 400 → 400 |

  In the random scenarios the old message is itself sensitive to a change (158 of 259 pending PodGroups are rewritten
  in the session after one pod deletion without the argument, 172 with it), so the summary adds 0.4 % to 1.9 % PodGroup
  updates and nothing else. In those runs no such write occurs in a session that sees the cluster of the session before: 0 of 6,920 jobs with a
  summary change it while the rest of their message stays, in the sessions after the last change (but see R1).
- **Worst case, constructed** (`E/run-flip.sh`, `E/runs/analysis-flip.txt`): 4 zones × 16 racks × 4 nodes; every rack
  lacks the room for one pod of the job by its resources; the pods select nodes that no rack has; n pending jobs of 4
  pods that must share a rack; after every session one pod of another workload is deleted. Whenever the deleted pod
  is the first of its rack, that rack goes from "skipped by resources" to "failed verification" and the summary of
  **every** pending job changes (`64 skipped` → `1 failed verification, 63 skipped` → `2 failed …`): sessions 2, 4, 8,
  12, 16, 20. Without the argument the message of no job changes in 20 sessions. PodGroup updates 20 → 140 for 20
  jobs, 100 → 700 for 100 jobs; pod updates equal. The first change also turns `no placement exists` into
  `no placement found`.
- **Classification.** The design (§4.6, third constraint) and the brief rule out what changes "from session to
  session" in an unchanged cluster; the counts were chosen knowing that "a count that changes updates one PodGroup and
  none of its pods" (user guide). What the guide does not say is that the PodGroup of a pending job is now rewritten
  on changes that did not touch its message before. That is one update per pending PodGroup at most per change of the
  cluster, never a pod update. Sign-off S2, documentation D3.
- **Guard.** Test T5 of section 8 (missing).

### T1 — accepted-if-documented, low: "no placement exists" is a statement under `minResources` as declared

- **What (T, the only contradiction among 3,152 "no placement exists").** Family `queue`, seed 12, scenario 104
  (`E/runs/analysis-factorial-key.txt`): one job of six pods of 4 CPUs, `minMember` 3, `minResources` 24 CPUs (what all
  six pods request); the queue can use four of six nodes, which have 21 CPUs free. With
  `hyperNodeQueueNodeFilterEnable` the check of the total resources counts the nodes the queue can use, 21 < 24 removes
  every HyperNode, and the job reports `Search: no placement exists, no hyperNode is available`. Without that argument
  the check counts all nodes (26 CPUs), and the job is placed with four pods bound — on `e39182339` as well.
- **Assessment.** The placement difference is P8's and intended there (the check counts what the queue can use). The
  statement is true under the scheduler's rule "a HyperNode must have `minResources` free", and false for a reader who
  takes it to be about the pods: three pods of 4 CPUs would fit. The guide names the case (`no placement exists, no
  hyperNode is available` "when no rack has the free resources that `minResources` asks for") without the warning that
  `minResources` above what `minMember` pods request makes the statement stronger than the pods warrant. Case c10
  shows the same without the queue filter. Documentation D7; test T7.

### Notes (no action beyond the documentation)

- **N1, off-path surface.** With the argument off P5 adds one key (`hyperNodeDecisionRecord=false`) to the `-v=3` line
  "Search options of the allocate action changed" (logged when an option changes), and nothing else: no metric series
  (unlike P9, whose counter `volcano_subjob_order_retry_trials_total` is exported with 0).
- **N2, "skipped by resources" and "no placement exists" without `hyperNodeFitBoundEnable`.** A job-level candidate
  counts as skipped when nothing was tried in it and the total-resources check left a SubJob — or the job as its only
  SubJob — no HyperNode inside it (decision D5 of the implementer). For a job without SubGroups that is every rack whose
  free CPUs add up to less than the pods request: cases c00, c07b, c09b, c12 report `no placement exists` with
  `hyperNodeRankVerifyEnable` alone. True in each (the sum is a necessary condition), and the guide's table says it;
  the row of the arguments table ("how many … were skipped by resources") reads as if it needed the fit bound.
- **N3, a job with soft network topology and no SubGroups is searched by HyperNode** and reports a summary (case c11):
  `Search: no placement found, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources; tier-3: 1 failed
  verification`. Its widest tier is the cluster as a whole, which the fit bound never skips, so such a job never
  reports "no placement exists" for its resources.
- **N4, pre-existing, not P5.** In sessions that see an unchanged cluster the scheduler still writes: 2,491 PodGroup
  updates and 38,363 pod updates in 49,180 such sessions of the tie-break sets, with and without the argument alike
  (a job that can only wait is pipelined on other nodes as its tie round advances, and its pods report the node). With
  the `UnschedulableJobCache` gate and records that expire, a pending job alternates between the detailed and the short
  text at every expiry (1,829 PodGroup updates in 13,140 such sessions). The argument adds nothing to either.
- **N5.** The tier names in the summary come from `HyperNodeTierNameMap.NameForTier` (`api/hyper_node_info.go:67`),
  which reads two maps in iteration order. In a cluster whose HyperNodes of one tier carry different tier names the
  name printed can differ between sessions — already for the `HyperNode:` part before P5; the summary is a second place.
  Not tested.

## 4. Write traffic to the API server

What is counted: calls of the scheduler cache's status updater for a PodGroup (`UpdatePodGroup`) and for a pod
(`UpdatePodStatus`), and events recorded for a PodGroup and for a pod, of the jobs under test, in runs of **20
consecutive sessions on one scheduler cache with one action**, the status updater standing in for the API server (what
it is given is what the next session finds). An update is a write to the API server; a PodGroup event is recorded in
every session while the PodGroup is unschedulable, with and without the argument (the event recorder of a real
scheduler aggregates events of one message; a new message is a new event object).

**Main runs** (`E/run-traffic.sh main`): 5 families × 2 seeds × 30 scenarios × 16 argument sets (for family `anti`
eight of them with the usable region), the pods a session binds run before the next session; 4,800 runs = 96,000 sessions per
arm and cache mode. Averages **per run of 20 sessions** (a scenario of one to three jobs), without / with the argument:

| argument set | runs | PodGroup updates off / on | pod updates off / on | PodGroup events off / on | pod events off / on | only for the summary (on), total | … in an unchanged cluster | with the job cache: PodGroup updates off / on | pod updates off / on | only for the summary, total |
|---|---|---|---|---|---|---|---|---|---|---|
| `tie+rank` | 240 | 3.83 / 3.85 | 19.94 / 19.94 | 15.81 / 15.81 | 19.94 / 19.94 | 4 | 0 | 3.54 / 3.54 | 15.70 / 15.70 | 1 |
| `tie+rank+fit` | 240 | 3.83 / 3.85 | 19.57 / 19.57 | 15.81 / 15.81 | 19.57 / 19.57 | 4 | 0 | 3.53 / 3.53 | 14.79 / 14.79 | 1 |
| `tie+rank+sg` | 300 | 3.72 / 3.73 | 20.65 / 20.65 | 16.30 / 16.30 | 20.65 / 20.65 | 4 | 0 | 3.46 / 3.46 | 16.18 / 16.18 | 1 |
| `tie+rank+fit+sg` | 240 | 3.79 / 3.80 | 18.69 / 18.69 | 15.65 / 15.65 | 18.69 / 18.69 | 4 | 0 | 3.53 / 3.54 | 14.62 / 14.62 | 1 |
| `tie+rank+fit+sg+queue` | 240 | 3.81 / 3.83 | 19.18 / 19.18 | 15.73 / 15.73 | 19.18 / 19.18 | 4 | 0 | 3.50 / 3.50 | 14.44 / 14.44 | 1 |
| `tie+rank+retry` | 300 | 3.69 / 3.70 | 20.72 / 20.72 | 16.25 / 16.25 | 20.72 / 20.72 | 4 | 0 | 3.60 / 3.61 | 19.27 / 19.27 | 3 |
| `tie+rank+fit+retry` | 300 | 3.69 / 3.70 | 20.33 / 20.33 | 16.25 / 16.25 | 20.33 / 20.33 | 4 | 0 | 3.60 / 3.61 | 18.40 / 18.40 | 3 |
| `tie+rank+sg+retry` | 300 | 3.67 / 3.68 | 19.92 / 19.92 | 16.07 / 16.07 | 19.92 / 19.92 | 4 | 0 | 3.58 / 3.59 | 18.39 / 18.39 | 3 |
| `tie+rank+fit+sg+queue+retry` | 240 | 3.78 / 3.80 | 18.37 / 18.37 | 15.51 / 15.51 | 18.37 / 18.37 | 4 | 0 | 3.65 / 3.67 | 16.38 / 16.38 | 3 |
| `rank` (ties at random) | 240 | 3.77 / 3.88 | 19.88 / 20.57 | 15.82 / 15.81 | 19.88 / 20.57 | 3 | 0 | 3.60 / 3.61 | 16.24 / 16.00 | 0 |
| `rank+fit` (ties at random) | 240 | 3.82 / 3.75 | 19.93 / 19.38 | 15.75 / 15.88 | 19.93 / 19.38 | 3 | 0 | 3.56 / 3.53 | 15.55 / 14.68 | 1 |
| `rank+fit+sg` (ties at random) | 300 | 3.72 / 3.78 | 20.85 / 20.86 | 16.29 / 16.34 | 20.85 / 20.86 | 4 | 0 | 3.42 / 3.47 | 15.47 / 16.31 | 1 |
| `rank+fit+sg+queue` (ties at random) | 300 | 3.73 / 3.82 | 20.77 / 20.74 | 16.42 / 16.37 | 20.77 / 20.74 | 5 | 0 | 3.33 / 3.41 | 15.68 / 15.83 | 0 |
| `rank+retry` (ties at random) | 300 | 3.75 / 3.69 | 21.36 / 21.06 | 16.28 / 16.31 | 21.36 / 21.06 | 4 | 0 | 3.65 / 3.62 | 19.76 / 19.05 | 2 |
| `rank+fit+retry` (ties at random) | 300 | 3.63 / 3.71 | 20.31 / 20.77 | 16.31 / 16.36 | 20.31 / 20.77 | 4 | 0 | 3.57 / 3.50 | 19.01 / 17.98 | 3 |
| `rank+fit+sg+queue+retry` (ties at random) | 240 | 3.73 / 3.81 | 18.36 / 18.55 | 15.51 / 15.52 | 18.36 / 18.55 | 3 | 0 | 3.75 / 3.68 | 16.90 / 16.65 | 2 |
| `tie+rank+region` | 60 | 3.50 / 3.50 | 29.37 / 29.37 | 19.18 / 19.18 | 29.37 / 29.37 | 0 | 0 | 3.45 / 3.45 | 28.38 / 28.38 | 0 |
| `tie+rank+fit+region` | 60 | 3.50 / 3.50 | 29.33 / 29.33 | 19.18 / 19.18 | 29.33 / 29.33 | 0 | 0 | 3.45 / 3.45 | 28.37 / 28.37 | 0 |
| `tie+rank+fit+sg+region` | 60 | 3.57 / 3.57 | 29.30 / 29.30 | 18.90 / 18.90 | 29.30 / 29.30 | 0 | 0 | 3.52 / 3.52 | 28.33 / 28.33 | 0 |
| `tie+rank+fit+sg+queue+region` | 60 | 3.57 / 3.57 | 29.30 / 29.30 | 18.90 / 18.90 | 29.30 / 29.30 | 0 | 0 | 3.52 / 3.52 | 28.33 / 28.33 | 0 |
| `tie+rank+fit+sg+queue+retry+region` | 60 | 3.42 / 3.42 | 28.52 / 28.52 | 18.60 / 18.60 | 28.52 / 28.52 | 0 | 0 | 3.48 / 3.48 | 28.65 / 28.65 | 0 |
| `rank+region` (ties at random) | 60 | 3.43 / 3.70 | 29.13 / 29.92 | 19.15 / 19.17 | 29.13 / 29.92 | 0 | 0 | 3.45 / 3.65 | 28.05 / 29.47 | 0 |
| `rank+fit+region` (ties at random) | 60 | 3.72 / 3.70 | 30.90 / 29.35 | 19.20 / 19.13 | 30.90 / 29.35 | 0 | 0 | 3.38 / 3.63 | 28.65 / 28.05 | 0 |
| `rank+fit+sg+queue+retry+region` (ties at random) | 60 | 3.32 / 3.63 | 28.78 / 29.20 | 18.53 / 18.83 | 28.78 / 29.20 | 0 | 0 | 3.53 / 3.72 | 30.37 / 29.67 | 0 |

Reading: in the sets with `deterministicTieBreakEnable` the two arms see the same ties and are compared write by
write: of 54,000 sessions, 36 differ (17 with the job cache), each by one PodGroup update that only the summary causes,
all in session 2. Pod updates, PodGroup events and pod events are equal in every set. In the sets with ties at random
the two arms draw different ties, so their totals differ in both directions (a second run of the arm without the argument differs as
much: 615 and 625 PodGroup updates, 2,958 and 3,059 pod updates in 3,600 sessions, against 624 and 3,085 with the
argument, `E/runs/analysis-noise.txt`); what can be told exactly there is that no PodGroup update of the arm with the argument differs from
the one before it only in the summary, except the 26 (9 with the job cache) of session 2, and that **no job changes
its summary while the rest of its message stays** in the sessions that see an unchanged cluster (0 of 3,364 jobs with a
summary, 0 of 1,884 with the job cache).

**Variants** (totals of the sets with `deterministicTieBreakEnable`; full tables per set in
`E/runs/traffic-table-variants.md`, analyses in `E/runs/analysis-traffic-*.txt`):

| Variant | Runs × 20 sessions | PodGroup updates off → on | Pod updates off → on | PodGroup events off → on | Sessions that differ beyond the summary |
|---|---|---|---|---|---|
| bound pods stay `Binding` (the window before the pod update; elastic jobs report in every session) | 450 | 1,036 → 1,046 | 8,690 → 8,690 | 15,705 → 15,705 | 10 of 9,000 (session 2) |
| a pod is deleted after session 8, without and with the job cache | 900 | 3,305 → 3,324 | 19,837 → 19,837 | 13,363 → 13,363 | 19 of 18,000 (session 9) |
| a pod is deleted after every session | 600 | 2,360 → 2,387 | 10,260 → 10,260 | 6,693 → 6,693 | 27 of 12,000 |
| a pod is deleted and back a session later | 600 | 3,847 → 3,919 | 20,023 → 20,023 | 7,197 → 7,197 | 72 of 12,000 |
| job cache whose records expire every 5 sessions (as after `maxSkipDuration`) | 450 | 2,458 → 2,458 | 16,025 → 16,025 | 7,436 → 7,436 | 0 of 9,000 |
| the argument switched off after session 8 | 450 | + 274 in session 9 (one per pending PodGroup whose condition holds a summary), then as without | equal | — | section 5.2 f |
| the argument switched on after session 8 | 450 | + 274 in session 9, then as with | equal | — | section 5.2 f |
| scheduler restart before session 9 | 450 | equal with and without the argument (19 in session 9) | equal | — | section 5.2 f |
| constructed worst case of W1 (64 racks, 20 / 100 pending jobs, a pod deleted after every session) | 1 | 20 → 140 / 100 → 700 | 80 → 80 / 400 → 400 | — | `E/runs/analysis-flip.txt` |
| **case c14 (R1): unchanged cluster, a job behind a job that only waits** | 1 per set | **1 → 11** (tie-break), 1 → 10 to 14 (ties at random); 2 → 2 with the job cache | 2 → 2 | — | `E/runs/case-c14.txt` |

So the random runs show no update for the summary alone in an unchanged cluster; the hand-made case c14 does (R1): the
random families rarely put a job behind one that waits among equally scored racks with the threshold in between.

The implementer's open point 5 (stability with the `UnschedulableJobCache` gate "rests on reasoning") is now tested:
54,000 sessions of runs of 20 with the gate and 9,000 with records that expire, equal to the arm without the argument
except the 17 updates of session 2.

## 5. Evidence

### 5.1 Static analysis (`9b972fccd`)

- **Switch.** `conf/constants.go:46-50`; parsed into fresh options at every `Execute` (`allocate.go:230`); without
  `hyperNodeRankVerifyEnable` the option is cleared and one warning is logged while the combination lasts
  (`allocate.go:234-242`, flag `decisionRecordIgnored` on the action). The record of a session is built at
  `allocate.go:272` and is nil with the option off (`decision_record.go:570-575`): every hook is a method on a nil
  receiver that returns at once. No state of the record outlives the next `Execute`; it holds no pointer to a job.
- **Hooks do not decide.** The hooks added to `allocate.go`, `rank_verify.go`, `fit_bound.go:111` and
  `order_retry.go:793` only write to the record; `allocateForJob` got a named result and a deferred
  `finishJobDecision` (`allocate.go:586,628`), which sets `job.SearchSummary` (`decision_record.go:814`), counts and
  logs. `decision_record.go` reads no random number and calls no plugin.
- **Where the summary goes.** `JobInfo.FitError()` (`job_info.go:916`) → the gang plugin's `Unschedulable` condition
  (`gang.go:269`) and the cache's `Unschedulable` PodGroup event (`cache.go:1799-1807`). The pods get their own reason
  (`TaskSchedulingReason`, which formats without the summary, `job_info.go:1021,1027,1040`) or, without one,
  `FitErrorForTasks()` (`cache.go:1813-1815`). `git grep '\.FitError()'` finds no other caller.
  **The job controller** copies the message of the PodGroup's latest true condition that is not `Scheduled` into a
  `PodGroupPending` event of the Volcano `Job` on every sync (`job_controller_actions.go:458,1055-1073`; the same at
  `2006640ed`).
- **Conditions are kept by type** (`framework/session.go:941-963`): the `Unschedulable` condition of a PodGroup that
  is scheduled later stays, status `True`, with its last message, next to `Scheduled`.
- **Nothing in the tree parses the message.** `pkg/cli` prints job conditions; no code splits on `HyperNode:`,
  `Search:` or `Node:` (`git grep` for the three prefixes finds only `api/unschedule_info.go`).
- **"Skipped by resources" is a proof.** The fit bound counts idle plus releasing resources node by node
  (`fit_bound.go`, `node.FutureIdle()`), against the least number of pods that makes the SubJob ready or pipelined
  (`Session.SubJobPlacementLowerBound`), and the total-resources check counts idle or future idle against the smallest
  requests of that many pods (`sub_job_info.go:296`) or against `minResources` (`job_info.go:709`). A job-level
  candidate is skipped only when its trial tried no SubJob anywhere (`decision_record.go:709-719`); a trial goes on to
  the next SubJob after one that was left out (`allocate.go:855-885`), so "nothing tried" means every SubJob was left
  out from the state the trial began with. The check is skipped for a job that has a placement
  (`allocate.go:1778`).
- **Other actions.** `preempt`, `gangpreempt`, `reclaim`, `backfill` neither read nor clear `SearchSummary` (R2).
- **Metrics.** Five vectors registered at process start (`metrics/hypernode_search.go:47-99`); a vector exports
  nothing before its first child; unknown label values are dropped (`:122-131`).
- **API.** `git diff e39182339 9b972fccd -- '*.go' ':!*_test.go'` removes only unexported lines (`allocateForJob`,
  `verifyRankedFor*`, `schedulingDimensions`, `maxSchedulingDimensions`).
- **Not shipped in any configuration**: `installer/` has no occurrence of the key. Chart default verbosity is 3
  (`installer/helm/chart/volcano/values.yaml:257`).

### 5.2 Tests and differentials I ran

Harness: `E/zz_p5regr_test.go`, `E/zz_p5regr_run_test.go`, `E/zz_p5regr_cases_test.go`, scratch tests copied into
detached worktrees of `e39182339` and `9b972fccd`, never committed; one test binary per tree, built once per harness
version and rerun. It **starts from the harness of the P9 regression review** (`T/evidence/p9/regression-review/`):
the generator of the families `sub`, `queue`, `anti`, `kinds`, the ledger plugin that pairs allocate and deallocate
events, the builder, the legality checks and the status updater are taken over unchanged. **What I changed or added**:

- argument sets as a bit mask over the six other action arguments and the plugin argument of the usable region, so
  that all 64 (128) combinations run; the arm is the argument of the record, passed by its literal key so that the
  same file runs on `e39182339`;
- one runner (`TestP5RegrSessions`) for single sessions and for runs of n sessions on one scheduler cache; an event
  recorder that keeps the object of an event; the scheduler's `unschedulable.JobCache` wrapped so that what a session
  records is dumped; bound pods run before the next session (`REGR_RUN`), the arm switches (`REGR_SWITCH`), the
  scheduler restarts (`REGR_RESTART`), cache records expire (`REGR_FORGET`), pods are deleted and come back
  (`REGR_DELETE`, `REGR_CHURN`), a later action pipelines the job (`REGR_PIPELINE`, an emulation);
- per session: the metrics deltas of `volcano_hypernode_search_*`, a summary of the log (lines, the kinds P5 adds, a
  checksum of the rest, a checksum of the trial lines in their order), heap objects and bytes allocated while the
  action runs and the heap a session leaves (`REGR_ALLOCS`);
- a family `tight` (fuller clusters, half of the jobs without SubGroups and hard in a rack or zone, pods of 2–5
  CPUs), 16 hand-made cases (family `cases`) and the constructions for the cost (family `cost`);
- dropped: what was specific to the retry (its end reasons from the log).

Seeding `math/rand` does not make the sets without `deterministicTieBreakEnable` reproducible (232 of 480 sessions
differ between two runs with equal seeds: the tied candidates are listed in the order of a map), so those sets are
compared by totals and by the structure of what the arm with the argument writes, not session by session.

a. **Off path, single sessions** (`E/run-factorial.sh`, `E/runs/analysis-factorial*.txt`). 1,530 scenarios (300 of
   five families under all 64 sets, 30 of `anti` under the 64 sets with the usable region, 1,200 under the 8 sets that
   matter most), 30,720 sessions per arm, three arms. In the 20,160 sessions of sets with the tie-break,
   `e39182339` and `9b972fccd` without the argument dump the same: per job class, placements, `FitError`, per task
   status, node, `Pod.Spec.NodeName`, nominated node, `LastTransaction`, reason and message, HyperNodes of the job and
   its SubJobs, the cache record; idle / used / pipelined / releasing of every node; the plugin ledger; callback counts;
   every PodGroup and pod status write and every event; and the log at `-v=3` (number of lines, checksum of the sorted
   lines without headers, checksum of the trial lines in order) — after the key `hyperNodeDecisionRecord=…` is taken
   out of the one line. `e39182339` given the key: 960 sessions equal to itself without it.
   Over 20 sessions (`run-traffic.sh base`): 18,000 sessions of 900 runs equal, without and with the job cache.
b. **The argument without `hyperNodeRankVerifyEnable`**: 5,280 single sessions of the 16 (+16) sets without rank and
   with the tie-break equal to the arm without the argument; the warning once per action; no summary, no metric of
   the record. Over 20 sessions (48 runs): the warning in session 1 and in none of the 912 later sessions.
c. **The argument in effect, single sessions**: 14,880 sessions of the sets with rank and tie-break equal to the arm
   without the argument once the summary is taken out of the job's report, the PodGroup write and the PodGroup event
   (everything of a.). 13,413 summaries: all match the grammar of the guide, none longer than 190 bytes; per tier the
   counts add up to the available HyperNodes of the `HyperNode:` part in all; a summary is in the PodGroup write and the
   PodGroup event of every unplaced job that reports one (9,328 jobs) and in no pod write or pod event; a ready job
   with pods left has it in its event only (573 jobs). The metrics are consistent (every histogram has as many observations as there are
   decisions; `Selected hyperNode for job` lines = placed job decisions); no `-v=4` line at `-v=3`; the error line
   "Decision record … is inconsistent" never appears. In the 10,560 sessions per arm of the sets with ties at random
   the totals agree within what two draws differ by (bound jobs 8,584 / 8,580 / 8,570 for `e39182339`, off, on;
   task attempts 329,346 / 329,394 / 329,188 in the tag `fact`).
d. **Truth** — section 3 (R2, T1) and the cases. By kind: 10,261 "no placement found", 1,588 "no placement exists,
   <tiers>", 1,564 "no placement exists, no hyperNode is available". For every job that reports "no placement exists"
   I looked for a placement of the same job in the same scenario under any other argument set and tree in which the
   other jobs are placed the same: one scenario (T1). The sets include `subJobOrderRetryEnable`, which tries other
   orders of the SubGroups, and the sets without the fit bound and without the queue filter. Hand-made: releasing
   resources that are enough (c07a: the job waits, no summary) and not enough (c07b: exists); nodes the queue cannot
   use (c04: "found" without the queue filter, "exists" with it — true in both, the node with room is not usable);
   an elastic job (c06) and an optional SubGroup (c13: the summary is that of the pods left); a wider tier that fits
   (c09a: placed at tier 2, no summary) and does not (c09b); a second job after the first took the room (c12);
   `minResources` above the requests (c10). `E/runs/cases-session1.txt` has every message without and with the
   argument, per argument set.
e. **Runs of 20 sessions** — section 4.
f. **Rollout** (`E/runs/analysis-switch.txt`, tie-break sets, 450 runs each, without and with the job cache). Switched
   off after session 8: session 9 rewrites the 274 PodGroups (152 with the cache) whose `Unschedulable` condition holds
   a summary, once; from session 10 on the writes are those of the arm that never had the argument; no pod update at
   the switch. Switched on after session 8: the same 274 (152) once. Restart before session 9 (new action, new job
   cache, same scheduler cache): PodGroup and pod updates equal with and without the argument in every session (the
   updates of session 9 and 10 are those of the tie rounds and of the job cache that start over: pre-existing).
   PodGroups that were pending with a summary and scheduled later keep it: in the runs with deletions, 103 of 167
   PodGroups that are `Running` after having been unschedulable hold `Unschedulable=True … Search: …` in their status
   (`E/runs/analysis-stale-conditions.txt`).
g. **Cost** (`E/run-cost.sh`, `E/runs/analysis-cost.txt`, `E/runs/analysis-cost-record-size.txt`; counts, no time).
   4 zones × 16 racks × 4 nodes; 1, 20 or 200 pending jobs of 4 pods that must share a rack; `verify`: every rack is
   tried and fails; `skip`: no rack is tried; `place`: the last rack by name has room for two jobs. The least of
   sessions 2–5, 200 jobs, set tie+rank+fit, `e39182339` / off / on:

   | Construction, verbosity | Task attempts | Heap objects allocated while the action runs | on / off | Bytes allocated, on / off | Log lines off → on |
   |---|---|---|---|---|---|
   | `verify`, `-v=0` | 12,800 = = | 4,269,786 / 4,269,737 / 4,284,708 | ×1.004 | ×1.001 | 0 |
   | `verify`, `-v=3` | 12,800 = = | 4,835,476 / 4,835,473 / 4,883,753 | ×1.010 | ×1.008 | 77,002 → 77,002 |
   | `verify`, `-v=4` | 12,800 = = | 6,394,157 / 6,394,101 / 7,088,634 | ×1.109 | ×1.270 | 144,496 → 157,717 (24.0 → 30.8 MB) |
   | `skip`, `-v=0` | 0 = = | 2,321,276 / 2,321,211 / 2,323,751 | ×1.001 | ×1.002 | 0 |
   | `skip`, `-v=3` | 0 = = | 2,815,325 / 2,815,772 / 2,844,782 | ×1.010 | ×1.009 | 38,602 → 38,602 |
   | `skip`, `-v=4` | 0 = = | 3,068,290 / 3,068,190 / 3,109,728 | ×1.014 | ×1.095 | 67,700 → 68,096 |

   Per search of a job with 64 candidates the record costs about 75 heap objects (1.9 kB) below `-v=3`, about 240
   objects (12 kB) at `-v=3` and about 3,500 objects (510 kB, most of it the lines) at `-v=4`. With the argument off
   the counts are those of `e39182339` (differences of at most 0.02 %, in both directions). At `-v=3` a job that stays
   pending adds no line; a job that is placed adds one `Selected hyperNode for job`, 2.3 kB when 63 racks failed
   before the winner (16 reasons and `and 47 more`). What a session leaves on the heap, measured after the first
   session: about 1.1 kB per searched job below `-v=3`, 3.1–4.0 kB at `-v=3` (the 16 rows with their reasons are made
   and kept for every job, also for the 200 that stay pending and log nothing at this verbosity); at `-v=4` the
   harness keeps the log lines itself and the number says nothing.

h. **Case c14** (R1) — `E/runs/case-c14.txt`: 8 argument sets × 20 sessions, without and with the job cache, both
   arms; the cluster is the same in every session (the harness never ends the terminating pods).

What these runs cannot show: a placement that no argument set finds (no oracle beyond the scheduler itself and the
hand-made cases); nominations, the real `preempt` / `gangpreempt` / `reclaim` / `backfill` actions, ResourceClaims,
PVCs, scheduling gates (none generated); several queues and the `proportion` / `capacity` plugins; node sampling
(`--percentage-nodes-to-find` below 100); clusters above 27 nodes in the random runs and 256 in the constructions;
time; the API server (admission, the event recorder's aggregation, conflicts).

### 5.3 Kind observations

**None exist for P5.** What a Kind run must check, on images built from `9b972fccd` and `e39182339` (and `2006640ed`
for K8), with the pod's image confirmed:

| # | Check | Expectation (from 5.1 / 5.2) |
|---|---|---|
| K1 | ConfigMap with the argument and `hyperNodeRankVerifyEnable`; with the argument alone; with a value that is no boolean | summary appears; alone: one warning line `Argument hyperNodeDecisionRecordEnable of action allocate is ignored`, no summary; no boolean: `Could not parse argument` every period, off |
| K2 | a pending job hard in a rack (as case c01) | `kubectl get podgroup -o yaml`: condition message with `Search: no placement found, tier-1: 2 failed verification, 2 skipped by resources`; the `Unschedulable` event of the PodGroup with the same text; `PodScheduled` conditions and `FailedScheduling` events of the pods byte-identical to the scheduler without the argument; **`kubectl describe vcjob`: the `PodGroupPending` event carries the summary** |
| K3 | the job stays pending for ≥ 20 scheduling periods in an unchanged cluster — with ties at random, with `deterministicTieBreakEnable`, with `subJobOrderRetryEnable`, with the `UnschedulableJobCache` gate | `metadata.resourceVersion` of the PodGroup and of its pods changes as often as without the argument (0 times without the gate once the first status is written); one event object whose count grows |
| K4 | delete a pod of another workload so that one rack moves from "skipped by resources" to "failed verification" and the last rack by name is untouched | with the argument: one PodGroup update, no pod update; without: none (W1) |
| K5 | cases c00 / c07a / c07b: no room; releasing resources enough / not enough | `no placement exists, tier-1: 4 skipped by resources`; the job waits, no summary; `no placement exists` |
| K6 | an elastic job that is ready with a pod left (c06) | one `Unschedulable` event `pod group is ready … Search: …` while the pods bind; no `Unschedulable` condition; no further event once the pods run |
| K7 | remove the argument from the ConfigMap while jobs are pending | within a period after the reload the condition of every pending PodGroup is rewritten without `Search:`, once; PodGroups scheduled earlier keep the old `Unschedulable` condition |
| K8 | roll the image back to `e39182339` and to `2006640ed` with the key left in the ConfigMap | no error, no warning about the key; conditions of pending PodGroups rewritten once |
| K9 | `/metrics` before the first search with the argument, after it, and after the argument is removed | no `volcano_hypernode_search_*` line; five families with labels `unit` and `result` only; the series stay with constant values |
| K10 | log at `-v=3` and `-v=4` | one `Selected hyperNode for job` per placed job at 3 and nothing else of the record; the tables and `No hyperNode found for job` at 4 |
| K11 | `actions: "enqueue, allocate, gangpreempt"` (and `preempt`), a starving job of higher priority for which the allocate action reports `no placement exists` | the PodGroup condition of the period in which the victims are evicted (R2): does it read `… Pipelined … Search: no placement exists …`? |
| K15 | case c14 (R1): two racks that are full, a terminating pod in each (4 and 8 CPUs, kept terminating with a finalizer), a job that can only wait in either, a second job that selects nodes no rack has | over 20 scheduling periods: `resourceVersion` of the second job's PodGroup with and without the argument (harness: 11 updates against 1), with `deterministicTieBreakEnable` and without |
| K12 | restart the scheduler pod with a job pending | the same number of PodGroup and pod updates as without the argument |
| K13 | a message near 1 kB (a job with SubGroups and four tiers) | the event is stored with the whole message |
| K14 | the usable region (`antiaffinity.usable-region.enable`) and `hyperNodeQueueNodeFilterEnable` (cases c03, c04) | the texts of `E/runs/cases-session1.txt` |

### 5.4 The work-in-progress commit `d6aae3c78` — preliminary, one pass (`E/runs/analysis-wip-d6aae3c78.txt`)

The commit says of itself that it was not compiled; it compiles with my harness (a third worktree, the same test
files). It is not a final tip. One pass, 18:09–18:12 UTC:

| Check | Result at `d6aae3c78` |
|---|---|
| off path: without the argument against `9b972fccd` without it, 4,800 single sessions (5 families, seed 11, 8 sets with rank and tie-break) | identical |
| with the argument against without, the same sessions | identical once the summary is taken out |
| summaries | 3,091 (3,099 at `9b972fccd`); 2,400 differ from `9b972fccd` only in the order of the tiers (the widest first now: `tier-2: …; tier-1: …`); 8 jobs report none any more — ready jobs with a pipelined task (the new rule of `FitError`) |
| R2, the emulation of a later action that pipelines the job | no case keeps `Search:` next to `Pipelined` |
| R1, case c14 | unchanged: 1 → 11 PodGroup updates with the tie-break, 1 → 9 to 10 with ties at random |
| tests added by the commit (read, not run by me) | `TestAllocateDecisionRecordOfJobThatPreempts`, `TestAllocateDecisionRecordFollowsJobThatWaitsAhead`, `TestAllocateDecisionRecordWithUnschedulableJobCache`, `TestAllocateDecisionRecordSwitchedOffAndOn` |

Not rerun on it: the factorial over all 64 sets, the runs of 20 sessions, the variants, the cost, the metric series
(the commit looks the series of a unit up once, so all three `result` series of a unit will appear with the first
search of the unit, some with 0).

## 6. Sign-off items for the coordinator

| # | Behaviour that is a change for customers | What I recommend |
|---|---|---|
| S1 | **R1**: with the argument, the PodGroup of a job that is searched behind a job that only waits is rewritten whenever the waiting job is given another rack — in an unchanged cluster, up to once per scheduling period, for as long as the job waits (11 updates instead of 1 in 20 sessions) | this is the one result that goes against the constraint the format was chosen under. Decide: accept and document it with a warning (option a, the state of the work-in-progress commit), or damp it (option c). In either case commit case c14 as a test (T4) and run K15 |
| S2 | **R2**: a job that a later action of the session places still reports the summary of the allocate action, also "no placement exists" | the work-in-progress commit removes it; confirm on the final commit with T6 and with the real actions on Kind (K11): my evidence is an emulation. Accept the side effect (an elastic job with a pipelined task reports no summary of its second search) or narrow the rule |
| S3 | **W1**: the PodGroup of a pending job is rewritten on cluster changes that did not touch its message before (+0.4 % to +1.9 % PodGroup updates in the random scenarios; ×7 in the constructed case: one update per pending job whenever a rack crosses the threshold) | accept with D3 and T5; say in the guide who should not turn it on (many pending jobs with many candidate HyperNodes in a cluster whose free resources change every period) |
| S4 | **T1**, and N2: "no placement exists" is said under `minResources` as declared, and without `hyperNodeFitBoundEnable` | accept with D7 |
| S5 | the summary reaches the event of the Volcano Job through the job controller (matrix row 9) | accept; D1. The brief's "PodGroup condition and event only" holds for what the scheduler writes |
| S6 | with the `UnschedulableJobCache` gate the summary of a job the cache leaves out is on the PodGroup for one session after each search | accept; D2 |
| S7 | PodGroups that were scheduled keep `Unschedulable=True … Search: …` after the argument is switched off or the scheduler rolled back (103 of 167 in my runs) | accept (as for the old text); D5 |
| S8 | the implementer's decisions D1 (the retry is not in the message), D5 (skipped without the fit bound), D8 (`FitError` carries the summary) | confirm D1; D5 with N2; D8 with D8 below |
| S9 | **the branch is not final** (`d6aae3c78` is work in progress) and **Kind was not run** | the task stays `IP`; rerun section 10 and run section 5.3 on the final commit |

## 7. Documentation gaps (`docs/user-guide/how_to_configure_scheduler.md` at `9b972fccd` unless said)

The work-in-progress commit `d6aae3c78` rewrites the notes (read, not final): it covers D3 in words ("expect more
status updates … how many was not measured" — section 4 has the numbers), D7 and N2, describes R1 instead of denying
it, and mentions the job cache (D2, without the lifetime of the summary). D1, D4, D5, D6, D8 are open there too.

| # | Gap | What it must say |
|---|---|---|
| D0 | "a job that stays pending in a cluster that does not change reports the same summary in every session, and the status of its PodGroup is written as often as without the argument" | **false at `9b972fccd`** for a job searched behind a job that can only wait (R1). If R1 is accepted: say so, with the cost (one PodGroup update per change, up to one per scheduling period per pending job behind the waiting job, while it waits) and with the advice not to turn the argument on where pods hang in termination |
| D1 | "The part is in the condition and the event of the PodGroup only" (also `docs/design/scheduling-reason.md`) | for a Volcano Job the job controller copies the condition message into the `PodGroupPending` event of the Job: `kubectl describe vcjob` shows the summary too |
| D2 | the `UnschedulableJobCache` gate is not mentioned | with the gate, a job that is cached is not searched and reports neither `HyperNode:` nor `Search:` nor `Node:`; its summary is on the PodGroup from the session that searched the job to the next one. A job the cache does not hold (for example one whose candidates were all removed by the check of the total resources) is searched in every session and keeps its summary |
| D3 | "the status of its PodGroup is written as often as without the argument" (for a cluster that does not change) | add the other half: when free resources change, a candidate can move between "failed verification" and "skipped by resources"; the summary then changes although the parts `HyperNode:` and `Node:` do not, and the PodGroup is updated once (never its pods). In a cluster that changes every period this can be one update per pending job with network topology per period |
| D4 | the tiers of the summary | the widest tier of a job without a hard limit is the cluster as a whole (one candidate, as in the `HyperNode:` part); it is no HyperNode object, and the fit bound never skips it, so such a job does not report "no placement exists" for its resources |
| D5 | switching off, rollback | the next session rewrites the condition of every pending PodGroup once; a PodGroup that was scheduled keeps its last `Unschedulable` condition with the summary until it is deleted or pending again; events expire with the event TTL; an older scheduler ignores the key |
| D6 | metrics (`docs/design/metrics.md`) | the series appear with the first search after the argument takes effect and stay, with constant values, after it is switched off, until the scheduler restarts |
| D7 | "no placement exists" | it is a statement under the rules of the search, among them `minResources`: a job whose `minResources` is above what `minMember` pods request reports it although the pods would fit (with `hyperNodeQueueNodeFilterEnable`, counted on the nodes the queue can use). It is the result of the allocate action: a job that `preempt`, `gangpreempt` or `reclaim` makes room for in the same session still reports it in that session (if R2 is accepted rather than removed). And the table row of the argument should say that "skipped by resources" also appears without `hyperNodeFitBoundEnable` (the notes say it) |
| D8 | upgrade note for plugin authors | `JobInfo.FitError()` includes the summary once the allocate action has searched the job; `FitErrorForTasks()` is the text without it |
| D9 | `p5-implementer-report.md` §3.2 "What does not change … the annotations of the PodGroup"; §11.5 | both hold; §11.5 is now tested (section 4). §3.4 "with the argument off the scheduler exports nothing new": confirmed |


## 8. Targeted regression tests

"Exists" = committed at `9b972fccd`. "WIP" = a test of that name was added in `d6aae3c78` (read, not evaluated).
Expectations are what I observed at `9b972fccd`.

| # | Risk | Fixture | Expectation | Exists |
|---|---|---|---|---|
| T1 | the argument off changes something | the rows without the argument of `TestAllocateForJobFitErrors`, `TestAllocateRankVerifySubGroupJobFitErrors` | old texts, byte for byte | yes |
| T2 | the record changes the search | 11 benchmark workloads, 40 scenarios of equal SubGroups, one session | same placements, reports without the summary, callback counts | yes: `TestAllocateDecisionRecordMatchesSearch` |
| T3 | the message changes from session to session for a job alone in an unchanged cluster | 6 scenarios × 6 argument sets × 20 sessions on one cache | one PodGroup update with and without the argument; pod updates equal | yes: `TestAllocateDecisionRecordAcrossSessions`. **Missing rows**: the `UnschedulableJobCache` gate (WIP: `…WithUnschedulableJobCache`), records that expire, a restart between sessions |
| T4 | **R1** | case c14: 2 racks of 2 nodes of 8 CPUs, used {4, 8} and {0, 8}, terminating pods of 4 CPUs (rack 0, node 0) and 8 CPUs (rack 1, node 0); `job0` one pod of 4 CPUs hard in a rack; `job1` two pods of 2 CPUs with a node selector no node matches, hard in a rack; 20 sessions, `deterministicTieBreakEnable` | today: `job1`'s PodGroup is updated 11 times with the argument, once without; the summary alternates between `1 failed verification, 1 skipped by resources` and `2 failed verification`. Pin whatever is decided (S1) | **missing** (WIP: `…FollowsJobThatWaitsAhead`) |
| T5 | **W1** | 4 racks, each one freed pod short for a job of 4 pods whose pods select nodes no rack has; between session 1 and 2 delete an occupant pod of the first rack by name | with the argument: one PodGroup update in session 2 (`4 skipped` → `1 failed verification, 3 skipped`), no pod update; without: none. Pinned as accepted | **missing** |
| T6 | **R2** | case c00 (2 pods of 4 CPUs, 4 racks without room); after the allocate action evict the pods of two nodes and pipeline the tasks in a committed statement, or run `gangpreempt` | the condition must not hold `Search:` next to `Pipelined` (or, if R2 is accepted, pin the text) | **missing** (WIP: `…OfJobThatPreempts`) |
| T7 | **T1** | family `queue` seed 12 scenario 104 (`E/runs/analysis-factorial-key.txt`): 6 pods of 4 CPUs, `minMember` 3, `minResources` 24 CPUs, a queue limited to 4 of 6 nodes with 21 CPUs free, `hyperNodeQueueNodeFilterEnable` | `no placement exists, no hyperNode is available`; without the queue filter the job is bound with 4 pods. Pinned as accepted | **missing**; case c10 is the same without the queue filter and is missing too |
| T8 | elastic job | `TestAllocateDecisionRecordOfJobSearchedAgain` | the event of the session carries the summary of the second search | yes. **Missing row**: a second session after the pods run — no condition, no event, nothing written |
| T9 | the summary reaches a pod | every scenario of T2 and T3 | pod conditions and pod events equal with and without | yes |
| T10 | soft topology without SubGroups (N3) | case c11 | `no placement found, tier-1: 2 skipped by resources; tier-2: 1 skipped by resources; tier-3: 1 failed verification` | **missing** (the implementer's point 8) |
| T11 | metrics | `TestAllocateDecisionRecordMetrics`, `TestRegisterHyperNodeSearchDecision` | one case per metric | yes. **Missing**: no series of the record is gathered before the first search with the argument, nor with the argument ignored (`TestP5RegrMetricSeries` in `E/zz_p5regr_cases_test.go`) |
| T12 | configuration | `TestParseArgs` | read at every `Execute`; alone → off with one warning; back to the default | yes |
| T13 | switching off | a pending job, sessions on one cache: on, on, off, off | the third session rewrites the condition without `Search:` once; the fourth writes nothing | **missing** (WIP: `…SwitchedOffAndOn`) |
| T14 | log volume | `TestAllocateDecisionRecordLogs` | lines and bounds at 3 and 4 | yes |

## 9. Unverified risks

| # | Risk | Why open |
|---|---|---|
| U1 | everything on a real cluster: the texts through the API server, the event recorder's aggregation of events whose message changes, events of about 1 kB, the ConfigMap reload, the metrics endpoint | no Kind run for P5 |
| U2 | nominations and the real `preempt`, `gangpreempt`, `reclaim`, `backfill` actions with the record (R2 rests on an emulation and on reading); a nominated SubJob counts as "tried" (`allocate.go:918`) | none generated; the actions were not run |
| U3 | the sets without `deterministicTieBreakEnable` are compared by totals and by what the arm with the argument writes, not session by session | two runs of one binary differ there, also with a seeded `math/rand` |
| U4 | how often R1 and W1 occur in a production cluster | my scenarios have at most 27 nodes and 3 jobs (256 nodes and 200 jobs in the constructions); R1 did not occur in them by chance, W1 added 0.4–1.9 % |
| U5 | time: the cost is counted in task attempts, heap objects and bytes, not measured | no benchmark allowed |
| U6 | ResourceClaims, PVCs, scheduling gates, several queues with `proportion` / `capacity`, a queue that is overused, node sampling (`--percentage-nodes-to-find` below 100), more than three tiers of HyperNodes (only the bounds of the implementer's unit tests) | not generated |
| U7 | HyperNodes of one tier with different tier names: the name in the summary is picked in map order (N5) | not tested |
| U8 | consumers outside the tree that match on the PodGroup condition message or on the event text (alerts, dashboards) | cannot be listed; nothing in the tree parses it |
| U9 | the job controller's `PodGroupPending` event with the summary (matrix row 9) | read, not run |
| U10 | the error line "Decision record … is inconsistent" | never produced in any run (0 in the 20,160 single sessions with the argument in effect whose log I read at `-v=3`, nor in the cases and the cost runs) |
| U11 | `pkg/agentscheduler`, which shares `pkg/scheduler/api` and `pkg/scheduler/metrics` | only checked that no exported signature changed |
| U12 | **the final commit of P5**: `d6aae3c78` is work in progress; section 5.4 is one pass | the branch moved at 17:23 UTC |

## 10. What I ran

All on the host Go toolchain, `GOFLAGS=-p=4 GOMAXPROCS=8`, every test process under
`systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 30m`, at most 960 sessions per process, one
process after the other (`E/lib.sh` waits while the load, the memory or the root disk is above the watermark). No
process hit the cap or the timeout. Worktrees `base` (`e39182339`), `p5` (`9b972fccd`), `wip` (`d6aae3c78`) under
`<workspace>/.015-p5-regr-scratch/`, removed at the end with the 2.8 GB of dumps; one test
binary per tree and harness version (`go test -c`), rerun for every process.

| Script (in E) | What | Processes | Sessions | Seeds |
|---|---|---|---|---|
| `run-factorial.sh` | single sessions, three arms (`e39182339` off, `9b972fccd` off and on), log at `-v=3` summarised: 5 families × 4 seeds × 15 scenarios × 64 sets; `anti` × 2 seeds × 15 × the 64 sets with the usable region; 5 families × 2 seeds × 120 scenarios × 8 sets | 96 | 92,160 | 1–4; 5, 6; 11, 12 |
| `run-traffic.sh main` | runs of 20 sessions, off and on, without and with the job cache: 5 families × 2 seeds × 30 scenarios × 16 sets | 400 | 384,000 | 21, 22 |
| `run-traffic.sh churn` / `forget` / `delete` / `binding` / `base` / `switch` | the variants of section 4 | 80 / 30 / 60 / 30 / 30 / 120 | 76,800 / 28,800 / 57,600 / 28,800 / 28,800 / 115,200 | 26 / 25 / 24 / 23 / 21 / 21 |
| `run-rest.sh` (first part) | cases with a later action that pipelines; metric series; `e39182339` with the key; the argument alone over 20 sessions | 8 | 3,900 | 1; 31; 32 |
| `run-sessions.sh … cases …` | the 16 hand-made cases: single sessions under 8 sets at `-v=4` (three arms), 20 sessions under 3 sets without and with the job cache, c14 under 8 sets without and with the job cache | 13 | about 7,200 | — |
| `run-cost.sh` | 3 constructions × 1 / 20 / 200 jobs × verbosity 0 / 3 / 4 × three arms, 5 sessions × 2 sets | 81 | 810 | — |
| `run-flip.sh` | the worst case of W1 (1 / 20 / 100 jobs, two kinds of churn, off and on) and the noise of the sets with ties at random | 22 | 10,080 | 1; 21 |
| section 5.4 | `d6aae3c78`: 5 families × 120 scenarios × 8 sets, off and on; c14; the cases | 16 | about 10,200 | 11 |

Analyses (`uv run --no-project python …`): `analyse_factorial.py`, `analyse_traffic.py`, `analyse_switch.py`,
`analyse_cost.py`, `per_session.py`, `traffic_table.py`, `traffic_compact.py`, `show_cases.py`, with `p5lib.py`; their
outputs are in `E/runs/` (no dumps). To repeat on another commit: create the worktrees, `source E/lib.sh; build p5;
build base`, then `run-factorial.sh` (10 min), `run-traffic.sh main` (25 min), `run-rest.sh` (30 min), `run-flip.sh`
(3 min), the c14 line of section 3, and the analyses as `E/PROGRESS.md` lists them.

Not run: Kind, docker, benchmarks, linters, `-race`, mutation runs, the repository's own test suite (the implementer's
gates cover it; my harness adds scratch tests to the allocate package of scratch worktrees only).
