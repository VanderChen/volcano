# P5 code review — the decision record (`hyperNodeDecisionRecordEnable`)

Reviewer: independent code reviewer of phase P5 (did not write the code, changed nothing in the repository).
Diff: `e39182339..9b972fccd`, branch `feat/015-topology-filter-rank-verify-impl-p5-decision-record`, 5 commits
(`34a48ce79` metrics, `5c99ff8b7` api, `28a59f5a5` record, `90ab40895` option and hooks, `9b972fccd` docs).
Read in a detached worktree of my own (`.015-p5-review-scratch/wt` at `9b972fccd`, removed at the end).
All `file:line` references are at `9b972fccd`.

## 0. Method, and what this report is not

**Everything below is an observation from reading the code.** I had no "go" from the coordinator, so I ran no
`go build`, `go test`, `go vet`, linter, benchmark, docker or kind. The only commands I ran were `git` (log, diff,
show, worktree), `grep`/`sed` and one `uv run --no-project python` that listed rows of the implementer's
`mutations-p5.json`. No test was executed by me, so:

- every scenario in §2 is **derived, not observed**; each names the code path and the experiment (§8) that would
  confirm or refute it;
- where I repeat a number of the implementer (sessions, mutations, gate results) it is the implementer's claim, not
  mine.

Read: `p5-brief.md` with its addendum, `implementer-common-brief.md`, `p5-implementer-report.md`, design §4.6 and
§5.4, proposal analysis §4d, behaviour analysis §1.5 / §4.5 "P5", `PROPOSAL_COMMIT.md` §6.4–§6.5 (defect kinds of the
earlier phases), the whole production diff line by line, `decision_record.go` and `metrics/hypernode_search.go` in
full, `rank_verify.go`, `fit_bound.go`, `node_view.go`, `tie_break.go`, the search part of `allocate.go`, the retry
loop of `order_retry.go`, the reporting path (`plugins/gang/gang.go` `OnSessionClose`, `cache.RecordJobStatusEvent`,
`framework/job_updater.go`, `api.JobInfo.fitError` / `TaskSchedulingReason`), the commit paths of `preempt`,
`gangpreempt`, `backfill`, the unschedulable-job cache seams, the test diff and `decision_record_test.go`, and the
three documents.

## 1. Verdict

**Changes requested: 1 must-fix, 6 should-fix, notes.** Nothing I read makes the off path differ from `e39182339`,
and nothing makes a placement, a trial, a nomination or a cache record depend on the record. The record itself
(one verdict per candidate, counts that add up, exit paths) is right by reading, including the four "not covered"
mutations that concern a verdict. What is not right is at the edge between the record and the rest of the session:

- **M1** — `Search: no placement exists, …` stays in the PodGroup condition of a job that `preempt` / `gangpreempt` /
  `reclaim` / `gangreclaim` pipelines later in the same session: the message then says "N Pipelined" and "no placement
  exists" at once.
- **S1** — the claim "a job that stays pending in a cluster that does not change reports the same summary in every
  session" does not hold when a job that is searched before it *waits* (is pipelined) in a different one of several
  tied nodes from session to session, which the base does (at random, or by the tie round). The counts of the job
  behind it then move between "failed verification" and "skipped by resources", and every move is a PodGroup status
  write, in a cluster whose API objects do not change.

Both are derived from reading; §8 gives the experiments.

## 2. Findings

### M1 (must-fix) — "no placement exists" is reported for a job that a later action of the same session pipelines

Where: `pkg/scheduler/actions/allocate/decision_record.go:807-814` (the summary is left with the job),
`pkg/scheduler/api/job_info.go:916-918, 961` (`FitError` always appends it), `pkg/scheduler/plugins/gang/gang.go:251-269`
(condition of every job that is not ready), `pkg/scheduler/actions/preempt/preempt.go:222-226`,
`pkg/scheduler/actions/gangpreempt/gangpreempt.go:127-133` (the preemptor is committed exactly when it is pipelined).

What is wrong: `job.SearchSummary` is written once, by `finishJobDecision`, and nothing clears it
(`grep SearchSummary`: the only writer is `decision_record.go:814`). The actions that run after `allocate` work on the
same `ssn.Jobs[...]` object. When one of them pipelines the job, the gang plugin still builds the `Unschedulable`
condition from `job.FitError()` (a pipelined job is not ready), so the text is, in one message:

```text
2/2 tasks in gang unschedulable: pod group is not ready, 2 Pipelined, 2 minAvailable. HyperNode: …; Search: no placement exists, tier-1: 4 skipped by resources; Node: job-task-0: In hyperNode …: resources fit at most 0 of 2 required pods: Insufficient cpu.
```

and the pods of the same job say `Pod … can possibly be assigned to <node>, once resource is released and
minAvailable is satisfied`. The parts `HyperNode:` and `Node:` are stale in the same way without the argument (that is
the base, and P4), but they describe HyperNodes; "no placement exists" is a statement about the job, it is the one
sentence the design allows only when "the reason is a proof" (§4.6, fourth constraint), and here the scheduler has
just made a placement. "no placement found" in the same situation is stale but not false.

Scenario: a cluster whose racks are full of preemptable low-priority pods; a high-priority job of two pods with hard
topology at the rack tier; actions `allocate, preempt` (or `gangpreempt`); `hyperNodeRankVerifyEnable`,
`hyperNodeFitBoundEnable`, `hyperNodeDecisionRecordEnable`. `allocate`: every rack is skipped by resources →
summary `no placement exists, tier-1: N skipped by resources`. The preempt action evicts and pipelines the job. At
`CloseSession` the condition above is written. In the next session `allocate` places the job where it was nominated
(it waits there), and the summary goes.
The number of status writes does not change (the message changes in both sessions anyway); the content is wrong for
one session per preempting job.

Why must-fix: it is the "false 'no placement exists'" of the review brief, and the documents state the opposite
("`no placement exists` only when no candidate was tried and none is left that the job fits").

Smallest fixes I see (the choice is the coordinator's and the user's; I did not change code):
(a) do not report the summary for a job that has Pipelined or Allocated tasks when the message is built
(`fitError`: leave the part out when `len(ji.TaskStatusIndex[Pipelined])+len(ji.TaskStatusIndex[Allocated]) > 0` — a
job that `allocate` left without a HyperNode has neither); or
(b) keep the part and report "no placement found" in that case; or
(c) keep the code and bind the sentence in all three documents to "by the resources that are free or being released,
as the allocate action saw them; a later action of the session can still place the job by evicting pods" — the
weakest, because the message itself still contradicts itself.

Test row that would catch it: one session with the actions `allocate` and `preempt` (see §8 E1); assert that the
`Unschedulable` condition of the job, which ends the session with Pipelined tasks, does not contain
`no placement exists`.

### S1 (should-fix; the documentation claim is false as written) — the counts follow where a job searched earlier in the session waits

Where: `decision_record.go:709-727` (`failedTrial`: skipped by resources when `verified == 0 && leftOut > 0`),
`fit_bound.go:89-116` with `fit` (`free := node.FutureIdle()`, `fit_bound.go:345`), `api/node_info.go:115-117`
(`FutureIdle = Idle + Releasing − Pipelined`), `allocate.go:526` and `:556` (the statement of a job that is pipelined
is neither committed nor discarded, so its tasks stay pipelined while the jobs after it are searched),
`allocate.go:515` with `tie_break.go:46-56` (the tie round of every job that is tried advances in every session, also
of a job that waits) and `allocate.go:1690-1698` (among equally scored nodes: by the tie order of that round, or at
random without `deterministicTieBreakEnable`).

What is wrong: the argument of the implementer's §7 ("a job-level trial is discarded before the next one, so every
candidate is tried from the same state; whether a candidate is skipped by resources is decided before anything is
placed in it") is right **for the job itself**: I traced it and found no way for the tie round, the random order,
the retry or the order of the SubGroups to change the counts of a job that is searched alone (§3.3). But "the same
state" is the state of the session after the jobs before it, and that state is not the same from session to
session when a job before it waits: a waiting job is placed anew in every session, on one of the tied nodes, by a
round that advances every session or at random. The fit bound of the job behind it reads `FutureIdle`, which the
pipelined tasks of the first job lower on the node they wait on. A rack then is "skipped by resources" in the
sessions in which the first job waits in it and "failed verification" (or selected, see below) in the others.

Scenario (derived; one zone, three racks of four 8-CPU nodes, `hyperNodeRankVerifyEnable`,
`hyperNodeFitBoundEnable`, `hyperNodeDecisionRecordEnable`, tie-break on or off):

- rack-0: node 0 holds a terminating pod of 8 CPUs (label `pool=x`), node 1 is free, nodes 2 and 3 have 4 CPUs free;
- rack-1: node 0 holds a terminating pod of 8 CPUs (label `pool=x`), nodes 1–3 are full;
- rack-2: every node has 4 CPUs free;
- X: a job without network topology, one pod of 8 CPUs that selects `pool=x`, ordered before Y. It can only wait,
  on rack-0/node-0 or rack-1/node-0, which score the same.
- Y: two pods of 8 CPUs that must share a rack and select a pool no node has; `minResources` 16 CPUs.

Y, by reading: rack-1 is removed by the check of the total resources in every session; rack-2 is a candidate that
the fit bound skips in every session (0 of 2) and is the last by name, so the part `Node:` and the part `HyperNode:`
are the same in every session. rack-0 passes the total check either way (16 CPUs idle in both cases); with X on its node 0 the fit
bound holds 1 of 2 pods → skipped; without X it holds 2 → tried → the selector fails → failed verification. So Y
reports `no placement exists, tier-1: 2 skipped by resources` in the sessions in which X waits in rack-0 and
`no placement found, tier-1: 1 failed verification, 1 skipped by resources` in the others, and its PodGroup status is
written whenever X changes rack, while without the argument it is written once. Nothing in the API changes during
that time; it lasts as long as the pod X waits for is terminating, which for a pod stuck in `Terminating` is
unbounded. (Variant: if Y fits rack-0 without X, Y is pipelined in those sessions and reports "no placement exists"
in the others — the base text changes as well in that variant, so it is not P5's alone, but it is a second case of
"exists" being relative to another job's tentative place.)

How I rate it: the trigger — a waiting job that moves — is base behaviour (and rewrites the pod condition of the
waiting job itself every session, which names the node). The base text of the job behind it has the same dependency
in two places (the count of HyperNodes that pass the total check, and the P4 sentence "fit at most k of m" of the one
rack that is reported). P5 widens it from "the rack that is reported" to "every candidate", and I see no change inside
P5 that removes it short of not telling the two verdicts apart. So: should-fix, not must-fix — but what the documents
and the test comment say is false as written and must be corrected, the scenario needs a test that pins what happens,
and the write rate needs one measurement (§8 E2). If the measurement shows a write per session, the place to remove
the cause is P2, not P5 (do not advance the tie round of a job that ended the last session pipelined), and that is a
decision for the user.

Sentences that are false as written: user guide, notes on `hyperNodeDecisionRecordEnable` ("The counts do not depend
on the order in which the candidates were tried, so a job that stays pending in a cluster that does not change
reports the same summary in every session, and the status of its PodGroup is written as often as without the
argument"); `docs/design/scheduling-reason.md` ("A job that stays pending in a cluster that does not change reports
the same part in every session"); the comment of `TestAllocateDecisionRecordAcrossSessions`
(`decision_record_test.go:968-980`).

Test row that would catch it: §8 E2 (two jobs, 20 sessions, a recording status updater: writes of the PodGroup of Y
with and without the argument).

### S2 (should-fix) — at verbosity 3 reasons are built and kept for jobs that no line of that verbosity shows, until the next session

Where: `decision_record.go:720-724` (`failedTrial` builds `firstFitError` for the first 16 candidates when `r.rows`),
`:736-746` (`closeJobLayer` keeps the rows), `:816-838` (a job that is not placed logs only at V(4), and that line has
no rows), `allocate.go:272` (the record lives until the next `Execute`; D9).

What is wrong: the brief asks that "no per-row detail is built when … the log level is too low". At V(3) — the
verbosity many clusters run with — every job that ends **not placed** has up to 16 `FitErrors.Error()` strings built
(a histogram over the nodes of the HyperNode, a sort, two `Sprintf`) and kept, although only a placed job logs them.
The implementer's own test pins it: `TestAllocateDecisionRecordLogs`, row "nothing of a job that is not placed at
verbosity 3", `wantRows: 2` (`decision_record_test.go:1730-1736`). Kept until the next `Execute`: up to
16 × (256 bytes + a name) per job, about 45 MB for 10,000 pending jobs, for the reason D9 gives (the tests read the
record after the session).

Suggested: drop `decision.rows` (and `trial.detail`) in `finishJobDecision` once the line is written or not written;
keep the counts for the tests. Building the reasons lazily for a job that ends placed would need the fit errors of
the failed trials to be kept by pointer, which is more than this phase needs — releasing them at the end of the search
is the cheap part.

Test row: at V(3), after a session in which the job is not placed, `decision.rows` is empty; and a benchmark row
(§8 E4c).

### S3 (should-fix) — no benchmark, although the phase adds hooks to the search loop and per-search work with the argument on

Where: implementer report §3.5 and §11.2 ("Not benchmarked"); common brief, "Tests", item 4;
`metrics/hypernode_search.go:120-138`; `decision_record.go:952-961, 303-309`; `allocate.go:628, 933`.

What is wrong: "no allocation is added with the argument off" is read from the code (I read the same: every hook is
a nil check, `allocateForJob` and `allocateForSubJob` have one `defer` more each, `waitingCandidate` one `int` more),
not measured. With the argument on, every search of a SubJob — one for every trial of a job in a candidate, also
when the fit bound skips the candidate — allocates a `subJobSearch`, a `layerVerdicts` and a verdict slice and makes
five `WithLabelValues` look-ups (`RegisterHyperNodeSearchDecision`, `metrics/hypernode_search.go:131-137`). For a pending job with 2,000 candidates that is
2,000 searches and 10,000 look-ups per session; with 10,000 such jobs 10⁸ per session. Against the work of a trial
that is probably a few percent, but it is on the path the fit bound was built to make cheap, and nobody measured it.

Suggested: the benchmark rows of §8 E4; and resolve the five observers once per unit (package variables) instead of
looking them up for every search.

### S4 (should-fix) — the tiers of `Search:` run the other way than those of `HyperNode:` in the same message

Where: `decision_record.go:606` (sorted narrowest first), `api/unschedule_info.go:377` (the HyperNode summary sorts
widest first).

The message reads `HyperNode: … tier-3 0/1 …; tier-2 0/1 …; tier-1 4/4; Search: no placement found, tier-1: …; tier-2:
…`. Neither order is wrong, the search does go narrowest first, and the approved example had one tier, so nothing was
decided. But the two parts stand next to each other and are read, and matched by scripts, together; the order of a
status text is expensive to change after a release. Decide it now; if it stays, say so in
`docs/design/scheduling-reason.md` (the user guide says "the narrowest tier first" for the summary and nothing about
the difference).

### S5 (should-fix) — documentation: three statements are stronger than the code

1. Stability (S1), three places.
2. "`no placement exists` … which no placement of the pods changes. That is a statement about the cluster as the
   session saw it" (user guide) and the corresponding item of `scheduling-reason.md`: needs what it is relative to —
   (i) the resources that are free or being released on the nodes the job can use, **including what jobs searched
   earlier in the session wait for**; (ii) no eviction: `preempt`/`reclaim` can still place the job (M1);
   (iii) for `no hyperNode is available`: the HyperNodes that pass the filters, of which the check of the total
   resources uses the `minResources` the PodGroup declares, not what its pending pods request (a PodGroup whose
   `minResources` is larger than the requests — the case `untriedHyperNodeInside` exists for — reports "no placement
   exists" for pods that would fit).
3. The table of verdicts in the user guide gives "not selected" as "the job fits the HyperNode, and another one was
   chosen". In the summary of a job that is **not placed** no other one was chosen: the count appears only when
   choosing among the candidates the job fits failed (`allocate.go:715-719`, an error path).
   `scheduling-reason.md` says it right ("the job fits, and no candidate was chosen"); the user guide should say the
   same for the summary and point to the scheduler log.

Smaller: the note "It applies to the jobs that are placed by HyperNode" could add that a job with SubGroups in a
cluster without HyperNodes is one of them and reports the cluster as its only candidate (`tier-1: 1 failed
verification`); `docs/design/metrics.md` could say that `result="placed"` counts a job that waits once in every
session it waits in.

### S6 (should-fix) — tests: the two properties the phase is about are each pinned for one job alone

See §6 for the list. The two that matter: no test has a second job in the session (S1), and no test runs another
action after `allocate` (M1). The 20-session test asserts "written once" for six scenarios that each hold one pending
job, with the unschedulable-job cache gate at its default (off).

### Notes

N1. **The record writes to a shared object, harmlessly today.** `firstFitError` (`decision_record.go:1047-1066`)
calls `FitErrors.Error()`, which sets `f.err` on its first call (`api/unschedule_info.go:479-482`: "0/N nodes are
unavailable", N counted then). Without the record the first call is at the end of the session. I checked every place
that adds a node error (`util/predicate_helper.go:144`, `allocate.go:1466`, `backfill.go:78, 123`): each works on an
object it has just created, none adds to an object that is already in `job.NodesFitErrors`, so N cannot be stale and
the texts are the same. It is nevertheless a write by the "pure observer", and it happens only at V≥3: if a later
change appends node errors to a stored object, a message would depend on the log verbosity. A comment at
`firstFitError` would do.

N2. `RecordJobStatusEvent` (`cache/cache.go:1812-1816`) builds the text of the job a second time
(`FitErrorForTasks`, a pass over all pending tasks) for every job with a summary, to have a fallback for a task
without a message that most jobs never use. Compute it when a task needs it.

N3. The V(4) line `Verdicts of the candidate hyperNodes of job` has no cap (`decision_record.go:409-434`): a row is
up to about 330 bytes (name, score, verdict, a reason of ≤ 256 bytes), so a layer of 2,000 candidates is one klog
line of about 0.6 MB, for every job and session. `Ranked hyperNodes for job` at the same verbosity is also one row
for each candidate (about a tenth of that), and the brief asks for "the full table", so this is as specified; log
collectors cut or split lines of that size. Consider "and n more" beyond some hundreds of rows.

N4. `maxSchedulingDimensions` 2 → 3 (`api/unschedule_info.go:48, 76`) gives the slice of
`FormatSchedulingDimensions` room for one string header more for every caller, also with the argument off (48
instead of 32 bytes for each pending task whose reason is built at the end of a session; I did not check whether
the slice is on the stack). It is not in the search loop and changes no output. It is the one thing the argument-off
path does differently outside the hooks.

N5. `NameForTier` (`api/hyper_node_info.go:67-79`) returns one of several names at random when HyperNodes of one
tier carry different `tierName`s. That is the base, and the HyperNode summary has it already; the summary of the
search draws a second time, independently, so with such a topology the message changes more often than before.

N6. A candidate in which the pods fit and no SubGroup is placed because the HyperNode has no usable score counts as
"failed verification" (implementer §11.13). The message then has no `Node:` reason for it (no task failed), so a
user sees `Search: no placement found, tier-1: 2 failed verification` and nothing else; the cause is only in the
scheduler log (`Cannot find best hyper node for subJob`). No plugin of the repository returns such a score. I would
not add a verdict for it; the user guide has the sentence.

N7. `Decision record of job is inconsistent` is logged at error level for every search it applies to
(`decision_record.go:802-805`, `:1026-1029`): if a later change makes one path inconsistent, that is a line per job
or SubJob search per session. None occurs by reading (§3.4). Fine as a tripwire; say in the commit that it is one.

N8. D8 changes what an exported method returns when a field is set. Both callers in the repository want it (§3.1). A
plugin outside the repository that calls `JobInfo.FitError()` gets the summary as well; release note.

N9. With the unschedulable-job cache gate on, a session that skips the job writes the short message without
`HyperNode:`, `Search:` and `Node:` (§3.3.4). That is the base; the summary comes and goes with the two other
parts, so by reading the number of writes is the same. Not run by anyone (§8 E3).

N10. In a cluster that changes, every change of a count is a status write of every pending PodGroup that has the
candidate. The base text has counts of that kind in `HyperNode:` (how many HyperNodes pass the total check); the
summary adds the split between failed and skipped over every candidate, which moves with the fragmentation of the
free resources, not only with their totals. A job that the plugins leave unconstrained has every HyperNode of the
cluster as a candidate (`framework/session_plugins.go:1532-1554`), so one count then covers every rack. This is
the design's choice of counts, not a defect of the diff, and the implementer names it (§11.6); nobody measured it
(§8 E7).

## 3. Checked and found sound (what I traced)

### 3.1 Off path, and every caller of `JobInfo.FitError`

Read every changed line outside the new files.

- `allocate.go`: `parseArguments` reads the key into a fresh `searchOptions`, forces it off without `rankVerify`,
  warns once per change through `decisionRecordIgnored` (`:230-242`); the V(3) line of the options has one key more
  and is still printed only when the options change (`:243-249`). `Execute` sets `alloc.decisions` to nil when the
  option is off (`:272`, `decision_record.go:570-575`), also after a session that had it on. Every hook is a method on
  a nil `*decisionRecords`, `*subJobSearch` or `*layerVerdicts` that returns at once (`of` returns nil for a nil
  receiver, `decision_record.go:578-583`); `beginJobDecision`/`finishJobDecision` return on nil (`decision_record.go:593-596, 784-788`).
  `allocateForJob` has a named result and one deferred closure, registered after the early return for an empty
  worksheet (`:586-628`); `allocateForSubJob` one `defer search.end()` on a nil receiver (`:932-933`). The two loops got an
  index (`:676`, `:962`). Nothing else changed in the function bodies.
- `rank_verify.go`: two parameters more on `verifyRankedForSubJob`, one on `verifyRankedForJob`, `place` in
  `waitingCandidate`; all only passed to the hooks (`:345-346, 414, 468, 481-508`).
- `fit_bound.go:108-111`: the message is built once and used twice; same text.
- `order_retry.go:793`: one hook.
- `api/job_info.go`: `FitError()` = `fitError(ji.SearchSummary)`; with an empty summary
  `FormatJobSchedulingDimensions(h, "", n)` is `FormatSchedulingDimensions(h, n)` byte for byte
  (`api/unschedule_info.go:68-87`). `Clone` copies the field (`:843`); the jobs of a session are clones of the cache's
  jobs, which nothing writes the field of, so every session starts without a summary (no stale summary after the
  option is switched off, and none to reset).
- `cache/cache.go:1812-1816`: the branch is taken only with a summary.

With the argument on and `hyperNodeRankVerifyEnable` off: `options.decisionRecord` is false before anything reads it,
so the session is the off path plus one warning when the combination appears; the options line shows
`hyperNodeDecisionRecord=false`. `TestAllocateForJobFitErrors` has the rows (`rankVerify=false/…/decisionRecord`
expects the text without `Search:`).

Callers of `(*JobInfo).FitError` in the repository (`grep -rn 'FitError()' --include=*.go .`, vendor left out; the
type `*api.FitError` that `preempt.go:476`, `session.go:686/716` and `agentscheduler` use is another thing):

| caller | what it makes | argument off | argument on (with `hyperNodeRankVerifyEnable`) |
| --- | --- | --- | --- |
| `plugins/gang/gang.go:269` | message of the `Unschedulable` condition of the PodGroup | unchanged | `Search: …` added for a job that `allocate` searched by HyperNode and did not place (intended; M1 for a job pipelined later) |
| `cache/cache.go:1799` | message of the `Unschedulable` event of the PodGroup; fallback text of a task without a message | unchanged | event: `Search: …` added (intended). Fallback: `FitErrorForTasks()`, the text without the summary (`:1813-1815`) |
| `api/job_info_test.go:527, 534, 551, 555, 695` | expectations | unchanged | rows with a summary added |
| `actions/allocate/hypernode_search_test.go:925`, `rank_verify_test.go:1387`, `:304` (`describeSearchResult`) | expectations, differential descriptions | unchanged | the golden rows; `describeSearchResultWithoutSummary` for the on/off comparison |
| `actions/allocate/job_node_filter_test.go:343, 345, 381, 433, 468`, `queue_node_filter_test.go` (7 places) | `Contains` and failure messages | unchanged | these tests do not set the argument |
| `backfill`, `preempt`, `reclaim`, `gangpreempt`, `gangreclaim`, `enqueue`, `shuffle`, every plugin but gang, `pkg/scheduler/unschedulable`, `pkg/agentscheduler` | — | no call | no call |

`TaskSchedulingReason` (`job_info.go:1005-1043`) builds the pods' messages from `JobFitErrors` and the task's own fit
errors through `FormatSchedulingDimensions`: no summary, with or without the argument.

Not checkable by reading: that the compiler keeps the deferred closure and the nil-receiver calls free of heap
allocations (§8 E4a).

### 3.2 The record changes no decision

Every read of the record: `failedTrial`, `closeJobLayer`, `closeLayer`, `finish`, `register`, `finishJobDecision`,
`searchSummary`, `describeRows`, `table`, `end` — all inside `decision_record.go`, all ending in a metric, a log line,
a field of the record or `job.SearchSummary`. No function of the search takes a value back from a hook (`layer` and
`beginSubJobSearch` return handles that are only passed to hooks). `job.SearchSummary` is read by `fitError` only;
`FitError()` feeds two messages and nothing that decides. The unschedulable-job cache, `alloc.leftOut`, the
`Recorder`, the rejections, `MarkJobUncacheable`, the nominations and the tie rounds are not touched by the diff.
`job.NodesFitErrors`, which `preempt` reads (`session.go:651-674`), is read, not written (N1 for the one field
`Error()` writes).

### 3.3 Stability of the summary for a job that is searched alone

For a job that ends not placed without an error, every layer is searched to its end (`allocate.go:641-739`), so no
candidate is "not evaluated" or "selected", and none stays "waiting" (`rank_verify.go:497-509` gives each a verdict
when it is tried again). Each candidate is therefore failed or skipped, by `failedTrial`: skipped exactly when the
trial tried no SubJob in any HyperNode, placed none by nomination, and left one out for the resources.

1. **Ties at random / by round.** The order of the candidates does not enter: each trial is discarded before the next
   (`allocate.go:704-706`, `rank_verify.go:445-450`), and "nothing tried" means nothing was placed inside the trial
   either, so every fit bound and every total check that decides "skipped" was evaluated on the state before the
   trial. For a job with SubGroups the same holds: the candidate is skipped only when every SubGroup with tasks was
   left out, each on that state; as soon as one is tried the verdict is "failed", whatever the others find after it.
   The order of the SubGroups does not enter.
2. **The retry.** `retryEnded` changes counts only when it succeeds (`decision_record.go:763-770`), and then the job is placed and
   reports nothing. It subtracts from "failed verification": right, because a candidate is noted for the retry only
   with `len(trial.blocked) > 0` (`order_retry.go:291`), which needs a statement, which needs a SubJob that was tried
   or placed by nomination. Its trials run after the layers are closed and give no verdict. Whether it runs changes
   nothing in the summary (D1).
3. **Node sampling.** Which nodes a task samples can change whether a trial works, not whether a candidate is
   skipped (decided before any node is looked at). A job that stays not placed has the same counts; a job that is
   placed in some sessions changes its whole message, with or without the argument.
4. **The unschedulable-job cache.** A job the cache skips never reaches `allocateForJob`
   (`allocate.go:325-330`): no `JobFitErrors`, no `NodesFitErrors`, no summary; the gang plugin writes the short
   text. For a job that is not placed, the summary is set in exactly the sessions in which `allocateForJob` gets past
   the worksheet check, which are the sessions in which `SetHyperNodeFitErrors` runs (`:624`). A job is recorded in the cache only with
   rejections, which come with fit errors, so in a searched session the base text has at least `Node:`. Same number
   of changes by reading; not run (E3).
5. **A job searched twice in a session** (ready, pods left; `allocate.go:532-535`). The second search replaces the
   record and the summary (`decision_record.go:607, 814`). The gang plugin writes `Scheduled` for a ready job,
   so the condition never carries it; the cache event carries it while the phase of the PodGroup is still
   Pending/Inqueue (`cache/cache.go:1794-1808`) — in the session that makes the job ready, by the implementer's test
   `TestAllocateDecisionRecordOfJobSearchedAgain`; I read the event code, not the phase computation to its end — in
   an event that exists without the argument too. From the next
   session on nothing carries it (the pods' messages never do). Stable; and sensible in so far as the event is the
   base's — its text ("pod group is ready … Unschedulable") is odd with or without the summary. A consequence worth
   knowing: for the surplus pods of an elastic job the summary is visible in that one event only.
6. **Jobs with SubGroups (D2).** Only job-level candidates are counted; the SubJob searches go to the metrics and
   logs. Right for stability: how often a SubJob is searched depends on which rack the SubJob before it took.
7. **Layers that fall back to "try all".** For a job that is not placed the verdict rule is the same in both paths
   (`allocate.go:689, 700`; `rank_verify.go:481, 508`), so whether a layer was ranked does not change the counts.
8. **Tier order and names.** Tiers are sorted (`decision_record.go:606`), verdicts printed in a fixed order (`:160-178`); names are the
   HyperNode summary's (N5).

What is left is S1: the state before the search of the job is not the same in every session when another job
waits.

### 3.4 One verdict per candidate, counts that add up — exit paths

- Job, ranked layer (`allocate.go:658-668`, `rank_verify.go:471-510`): failed → `failedTrial`; waits → `waiting`;
  works → `selected`. One `closeJobLayer` on the one exit. `close()` turns what is left after the winner into "not
  evaluated" and what waited into "not selected" (`decision_record.go:376-405`).
- Job, layer tried as a whole (`allocate.go:674-739`): every candidate gets failed or "not selected" in the loop; the
  four exits (`:709-712`, `:715-719`, `:724-728`, `:730-731`) each close once.
- SubJob (`allocate.go:932-1017`, `rank_verify.go:350-383`): the same, with `defer search.end()` for the count.
- No candidates (`allocate.go:629-632`): `finishJobDecision` through the defer; `candidates == 0` → "no hyperNode is
  available".
- Layers the search did not come to: `finish()` and `decision_record.go:794-800`.
- The retry: above.

The four "not covered" mutations that concern a verdict, by reading:

- **R9** (`place: i`, `rank_verify.go:487`): right. `candidate.place` is used at `:502` and `:508`; with `0` a
  waiting candidate other than the first would overwrite the verdict of candidate 0 and keep "waiting" itself, which
  `close()` would turn into "not selected" and mark inconsistent.
- **R10** (`failedTrial` after the second trial, `:508`): right, and it matters for the message: without it the
  candidate would stay "waiting" and a job that ends not placed would report `n not selected`.
- **D60** (`noteWithoutCandidates` only when the total check removed a HyperNode, `decision_record.go:685-688`):
  right. A SubJob left without a HyperNode by container rules or by the node filters alone is not "left out for the
  resources".
- **D64** (`verified == 0 && leftOut > 0`, `decision_record.go:714`): right. "Nothing tried, nothing left out for the resources" is
  "failed verification", which never claims a proof.

A legitimate path that the self-check (D12) would flag: I found none.

### 3.5 When "no placement exists" is written

`searchSummary` (`decision_record.go:887-921`): `candidates == 0`, or every candidate skipped by resources. Skipped means (3.3): no
SubJob with tasks could be tried in any HyperNode inside the candidate, each because the fit bound ruled the
HyperNode out or the total check left the SubJob none.

- Fit bound: over `rankNodes` — the nodes the job can use, a superset of the nodes of a trial unless
  `hyperNodeQueueNodeFilterEnable`, when they are the same (`node_view.go`) — by `FutureIdle`, which is what the
  predicate of the trial checks first (`allocate.go:1743-1756`). Releasing resources count, so a placement that would
  exist once pods are gone is not ruled out. The needed number is `SubJobPlacementLowerBound`, at least 1, the bound
  behaviour analysis §4.5 asks for. It never rules out the cluster as a whole (`fit_bound.go:91`). I did not
  re-review P4.
- Total check at the SubJob (D5, also without `hyperNodeFitBoundEnable`): `SubJobInfo.GetMinResources` is the sum of
  the `needed` smallest requests of the pending tasks (`api/sub_job_info.go:296-…`), against `Idle` or `FutureIdle`
  summed over the nodes: a sound necessary condition. A cluster-top candidate can be "skipped" this way; true.
- `candidates == 0`: every HyperNode was removed by a plugin's rule, by the node filters or by the job-level total
  check. The last uses `spec.minResources` as declared (S5.2 iii).
- Elastic jobs: `needed` is 1 for the pods that are left; the claim is about those pods.
- The retry: considers only candidates with a blocked SubJob, which are "failed"; a job whose candidates are all
  skipped has none, and no order of SubGroups helps where no SubGroup fits the pristine HyperNode.
- Another tier, candidates never ranked: every HyperNode of every layer of the gradient is counted
  (`decision_record.go:597-603`), and an unplaced job reaches every layer.

So the sentence is a proof relative to: the free and releasing resources of the session **as left by the jobs
before** (S1), no eviction (M1), the filters as configured (S5).

### 3.6 Bounds

- Summary: one entry for a tier, four counts at most, 8 tiers, cut at 512 bytes at a character
  (`decision_record.go:887-921, 1075-1090`). 64 candidates × 4 tiers: 144 bytes by the implementer's test; thousands of racks add
  digits only. The rest of the message is not bounded by P5 (it was not before).
- Record of a job: fixed fields, 88 bytes for a tier, the summary, and at V≥3 up to 16 rows (S2). It does not grow
  with the candidates.
- Record of a session: replaced at every `Execute` (`allocate.go:272`), nil when the option is off. It holds one
  entry for every job searched by HyperNode, placed or not, and no pointer to a job, node or HyperNode — so it does
  not keep the session alive — but it is kept between sessions. 10,000 pending jobs × 2,000 candidates: about
  10,000 × (0.5–1 KB) at V<3; at V≥3 up to about 45 MB more (S2). While a layer is searched: one byte for a
  candidate, at V≥3 a string header as well.
- Cost with the argument on: S3. Jobs that are not searched by HyperNode pass no hook (`allocate.go:537-576`).
- Logs: one V(3) line per placed job per search, up to 16 reasons of 256 bytes; a job that waits logs it in every
  session. V(4): N3.

### 3.7 Concurrency and lifetime

Every hook is called from the goroutine that runs the action; the predicate workers
(`allocate.go:1743`, `util/predicate_helper.go`) touch nothing of the record. `firstFitError` reads
`job.NodesFitErrors` after the trial returned. `job.SearchSummary` is written during the action and read at the end of
the session (gang plugin on the session goroutine; `RecordJobStatusEvent` on the job-updater workers, one job each).
Metrics: `promauto` vectors, labels `unit` (2 values) and `result` (3), values checked before use
(`metrics/hypernode_search.go:121-130`); no job name; no series before the first search. Option switched off by a
ConfigMap change: next `Execute` drops the record; jobs are fresh clones; the next message of each pending PodGroup
is the old text (one write each, as behaviour analysis §1.5 expects).

### 3.8 Interactions

- Fit bound off: D5 is the only source of "skipped" (3.5). On: both.
- `subGroupJobRankVerifyEnable`: the waiting verdicts (3.4).
- Node view / queue node filter: HyperNodes without a usable node are counted apart (`decision_record.go:613-647`); a HyperNode
  removed for both a job filter and the queue filter counts as "no usable node" (the reason is the joined string) —
  log only.
- Retry and its prechecks: a candidate the prechecks leave out keeps "failed verification" in the verdicts and is
  "skipped by resources" in the `retry` totals of the log (implementer §5.7). Consistent with D1; the two words mean
  different things in one log line, which a reader has to know.
- Nominations: a SubJob placed by nomination counts as tried (`allocate.go:918`), so its candidate is never
  "skipped"; row "a HyperNode in which a SubGroup is placed by its nomination is not skipped".
- A job placed by a trial that only waits: selected, no summary, the V(3) line in every session it waits.
- `backfill`/`preempt`/`reclaim`: do not read `FitError`; M1 is the one interaction.

## 4. The implementer's decisions

| # | opinion |
| --- | --- |
| D1 retry not in the message | Agree. Whether a candidate is considered again depends on what a trial placed first, which changes with the tie round. |
| D2 only the job's own candidates | Agree, for the same reason. |
| D3 fifth verdict "not selected" | Agree with the verdict. Its name reads wrongly in the one place a user meets it in a message (S5.3). |
| D4 "try all" layers recorded like ranked ones | Agree; otherwise a tier would not add up. |
| D5 "skipped" also without the fit bound | Agree: it is what happened, and the total check at the SubJob is a sound condition. It should be said plainly in the user guide's table row for `hyperNodeFitBoundEnable` that "skipped by resources" and "no placement exists" can appear without it. |
| D6 found / exists | As the brief decided; M1 and S1 are its limits. |
| D7 removed HyperNodes by step, not in the summary | Agree. |
| D8 `FitError` carries the summary | Acceptable; two callers, both want it. N8. |
| D9 record kept until the next `Execute` | Disagree with the reason as far as the rows go (S2). Keeping the counts is harmless. |
| D10 five metrics, `unit` label, histograms | Agree. S3 for the look-ups; `placed` counts waiting jobs per session (S5). |
| D11 first task by name | Agree: same rule as the message. |
| D12 self-check | Agree; N7. |
| D13 bounds 16 / 256 / 8 / 512 | Fine. |
| D14 named result and one defer | Fine; to be confirmed free of allocation (E4a). |
| D15 two warning flags | Fine. |

Deviation 5 (score items of the winner not logged, only the sum) is a real gap against design §4.6 ("各评分项"); it
needs `PrioritizeHyperNodes` to return the parts and is fair to leave, but it should be in the list of what is not
done, not only among the deviations.

## 5. Read against run

| | |
| --- | --- |
| Run by me | `git log`, `git diff`, `git show --stat`, `git worktree add/remove` for my own read worktree; `grep`, `sed`; one `uv run --no-project python` that listed rows of `evidence/p5/mutations-p5.json`. |
| Not run by me | Any build, test, vet, lint, benchmark, mutation run, docker, kind. Every statement in §2 and §3 about what the scheduler writes is derived from the code. |
| The implementer's runs I rely on, unverified | `TestAllocateDecisionRecordOfJobSearchedAgain` (the event of a job searched twice); the two differentials (off path, on/off); the mutation list; the gates. |
| Would settle the findings | E1 → M1; E2 → the rating of S1; E3 → N9 and the implementer's §11.5; E4 → S2, S3 and "no allocation with the argument off" (§8). |

## 6. Tests

What the report claims and the tests pin, by reading the test code (not by running it): golden messages next to
`TestAllocateForJobFitErrors` and `TestAllocateRankVerifySubGroupJobFitErrors` (every row × rank × fit bound × record,
the rows without the record unchanged — no existing assertion was weakened); 20 sessions with a recording status
updater and event recorder that feeds the written PodGroup back to the cache (6 scenarios × 6 argument sets × 2);
the grammar (a regular expression with no place for a name or a number other than a count); the length (85
candidates, 4 tiers; the cut in a unit test); invariants over the 11 benchmark cases and 40 drawn scenarios; one row
for each metric; logs at V(3) and V(4); three sessions on one action and a fourth without the argument;
`TestParseArgs` rows for the default, the dependency and both warnings.

Behaviours without a test, most important first:

1. **Another action after `allocate`** (M1): a job that `allocate` leaves with "no placement exists" and that
   `preempt` pipelines in the same session — what its PodGroup condition says.
2. **A second job in the session** (S1): a job that waits before the job under test, 20 sessions, writes of the
   PodGroup with and without the argument; with ties at random and by round.
3. **The unschedulable-job cache gate on** over several sessions: writes with and without the argument, and the
   record the cache keeps (the differential compares one session).
4. **The option switched off between sessions with a status recorder**: one write, the old text; and on again.
5. **R10 / R9**: a job with SubGroups and `subGroupJobRankVerifyEnable` whose candidates all only let it wait and
   whose second trials fail (a nomination that is gone), the waiting candidate not being the first: counts
   `n failed verification`, no `not selected`, record consistent. This is the one uncovered path on which the
   *message* of a pending job would be wrong.
6. **D60 / D64**: a SubGroup left without a HyperNode inside a candidate by the node filter alone (a job node rule
   that excludes every node of the racks of one zone, with nothing removed by the total check): the zone is "failed
   verification", and the summary does not say "exists".
7. **An elastic job over two sessions**: after the session that made it ready, no condition, event or pod message
   carries the summary.
8. **A summary without a `Node:` part and with a SubJob part in `HyperNode:`** in a scenario
   (`… HyperNode: …; subJob ns/job/x: …; Search: …`): the API test has "search failure only", no scenario produces it.
9. **Node sampling** (`--percentage-nodes-to-find` below 100) with the record.
10. **Error paths** A20, A21, A34 (`not selected` / `not evaluated` in a summary from a real search).
11. **`Clone`** (J4).
12. **Benchmark rows** (S3).

Tests that would pass with the feature broken:

- `assertDecisionInvariants` checks `"no placement exists" ⇔ every candidate skipped` (`decision_record_test.go:1253`):
  that is the implementation restated. Nothing in the repository tests that the sentence is *true* — e.g. that a job
  reporting it is not placed by the search without the fit bound on the same cluster. P4's differential covers the
  fit bound; D5's path (no fit bound) and M1 have nothing.
- `TestAllocateDecisionRecordAcrossSessions` would pass with any dependency of the summary on other jobs, other
  actions or the cache: each scenario has one pending job, one action, the gate off. Its assertion
  `1 == without.podGroupWrites` is right for those scenarios and says nothing beyond them.
- `TestAllocateDecisionRecordOfManyCandidates` asserts `len(summary) <= 512` on a summary of 144 bytes; the bound is
  exercised only by the unit test with made-up tier names. Fine, but the test name promises more than it checks:
  what it pins is "one entry for a tier".
- The memory bounds are asserted as numbers of entries after the session, at V(0) for the 85-candidate case; the V(3)
  row asserts that an unplaced job **keeps** two rows (S2), i.e. it pins the behaviour I ask to change.

## 7. Documentation corrections

1. User guide, notes: the stability sentence → add "unless a job that is searched before it in the session waits for
   resources in a different place from session to session" (or what the decision on S1 makes of it); drop "the status
   of its PodGroup is written as often as without the argument" or bind it to that condition.
2. `scheduling-reason.md`: the same sentence.
3. Both: what "no placement exists" is relative to (S5.2), and — unless M1 is fixed in code — that a job pipelined by
   `preempt`/`reclaim` in the same session still carries the summary of `allocate` for that session.
4. User guide, table of verdicts: "not selected" in the summary of a job that is not placed (S5.3).
5. User guide, row of `hyperNodeFitBoundEnable` or the note on "skipped by resources": the verdict and "no placement
   exists" can appear without that argument (D5). The note has it; the table row of the new argument says "how many
   were skipped by resources" without it.
6. `scheduling-reason.md`: the order of the tiers in `Search:` against `HyperNode:` (S4).
7. `metrics.md`: `result="placed"` counts a waiting job in every session; the look-up cost is not a doc matter.
8. User guide: "The reasons are built only at these verbosities" is true; add, or fix (S2), that at verbosity 3 they
   are built for every job, placed or not.

Checked and true of the code: the dependency on `hyperNodeRankVerifyEnable` and the warning; the list of jobs it
applies to (`RequiresHyperNodeAllocate`; soft topology is converted to hard at session open); the table of verdicts
except item 4; the steps that remove HyperNodes; old and new message side by side (they are the golden row "the last
rack is tried after racks whose resources are short" with the fit bound, with the gang prefix); the two other example
summaries; "counts only, narrowest tier first, tier names of the HyperNode summary, at most 8 tiers, 512 bytes";
"in no pod condition and no pod event"; the retry paragraph; the log lines and their keys (against
`decision_record.go:816-838, 729-749, 1007-1017`); the metric names, labels and what is not observed; the paragraph
on a job searched twice.

## 8. Experiments to run (none was run)

Limits for each: one command at a time, `GOFLAGS=-p=4 GOMAXPROCS=8`, under
`systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout 30m …`, after `uptime`, `free -g`, `df -h /`.

**E1 (decides M1).** In `pkg/scheduler/actions/allocate` (or a test package that may import `actions/preempt`):

- Cluster: `newRackTree([]int{2}, 4, 8 CPUs)`; every node holds a running, preemptable pod of 6 CPUs of a
  low-priority job in the same queue (2 CPUs free on each node).
- Job under test: `searchTestRackJob(2, 4 CPUs)`, hard topology at the rack tier, a higher PriorityClass, `minResources`
  8 CPUs; tiers with `priority`, `gang`, `conformance`/`drf` as the preempt tests of the repository use them.
- Arguments: `hyperNodeRankVerifyEnable`, `hyperNodeFitBoundEnable`, `hyperNodeDecisionRecordEnable`.
- Run `[]framework.Action{allocate.New(), preempt.New()}` (or `gangpreempt`) in one session on a cache with the
  `statusRecorder` of `decision_record_test.go`, then `CloseSession`.
- Minimal variant if the preempt fixture is costly: after `allocate`, pipeline the two tasks by hand as the action
  does (`stmt := framework.NewStatement(ssn); stmt.Pipeline(task, nodeName, true); stmt.Commit()`), then close.
- Confirms M1 if: `job.SearchSummary == "no placement exists, tier-1: 2 skipped by resources"` after `allocate`, the
  job has 2 Pipelined tasks at close, and `unschedulableMessage(job)` contains both `2 Pipelined` and
  `Search: no placement exists`.

**E2 (decides how S1 is rated).** The scenario of S1 as a `searchFixture`: `newRackTree([]int{3}, 4, 8 CPUs)`;

- rack-0: `searchTestTerminating(rackTreeNode(0, 0, 0), 8)` and `searchTestOccupants(0, 0, []int{0, 0, 4, 4})`;
- rack-1: `searchTestTerminating(rackTreeNode(0, 1, 0), 8)` and `searchTestOccupants(0, 1, []int{0, 8, 8, 8})`;
- rack-2: `searchTestOccupants(0, 2, []int{4, 4, 4, 4})`;
- the nodes (0,0,0) and (0,1,0) carry the label `pool=x`;
- X: a PodGroup without network topology, one pod of 8 CPUs that selects `pool=x`, ordered before Y (priority);
- Y: `searchTestRackJob(2, 8 CPUs)` whose pods select `pool=y`, which no node has; `minResources` 16 CPUs.

20 sessions on one cache and one action as in `TestAllocateDecisionRecordAcrossSessions`, once with
`hyperNodeRankVerifyEnable, hyperNodeFitBoundEnable` and once with the record as well; each with and without
`deterministicTieBreakEnable`.

- Record per session: the node X is pipelined on; the `Unschedulable` condition of Y; `status.podGroupWrites` of Y.
- Confirms S1 if: without the record Y is written once and its condition is the same in all sessions, and with the
  record the summary of Y alternates between `no placement exists, tier-1: 2 skipped by resources` and
  `no placement found, tier-1: 1 failed verification, 1 skipped by resources` with one write for every change.
- Refutes it if X waits on the same node in every session (then check why: the two nodes do not score the same in
  that tier configuration — adjust the fixture before concluding), or if the base text of Y changes as well (then S1
  is not P5's alone; report the counts of both).

**E3 (unschedulable-job cache).** `TestAllocateDecisionRecordAcrossSessions` with the `UnschedulableJobCache` gate on
and a real `unschedulable.JobCache` given to the cache and the sessions (or `fakeUnschedulableCacheForAllocate`), 20
sessions, the first two scenarios. Expected if the reasoning holds: the same number of PodGroup writes with and
without the argument (not necessarily 1), the same sessions searched and skipped, the same cache records
(`CachedRejections`) after every session, and in every skipped session a condition without `HyperNode:`, `Search:`
and `Node:` on both sides.

**E4 (cost).** `BenchmarkAllocateWithHyperNodeSearch` with `-benchmem -count=6`, alone on a quiet host:
- (a) off path: `e39182339` against `9b972fccd`, options forced to `rankVerify, fitBound` (no record), every case:
  `allocs/op` equal, `ns/op` within noise. Confirms "no allocation is added".
- (b) on, V(0): `rankVerify, fitBound` against `rankVerify, fitBound, decisionRecord` on the cases in which no job is
  placed and on the 2 × 1000-pod case: report the difference in `ns/op`, `B/op`, `allocs/op`.
- (c) on, V(3) (`klog` verbosity set in the benchmark as `collectLogs` does, output discarded): the same pair.
  S2 predicts allocations growing with the number of failing candidates up to 16 per job.
- Optional: one case with a job with SubGroups and several hundred racks as job-level candidates, for the per-search
  metric look-ups (S3).

**E5 (switch-off).** Three sessions with the record, then two without, then one with it, one cache, one action, the
status recorder: expected writes of the PodGroup 3 (first text, old text, first text again), no summary in the
sessions without, `action.decisions == nil` there.

**E6 (R10, D60/D64 rows).** The test rows 5 and 6 of the list in §6, then the four mutations against them
(`tools/mutation-check.py` with a cache of its own): all four noticed.

**E7 (Kind/KWOK, for the coordinator's verification, optional).** A churn workload (pods created and deleted on
several hundred KWOK racks while 50 jobs stay pending): PodGroup status updates per minute with and without the
argument, same seed. This measures what the implementer's §11.6 leaves as a guess; it is the changing-cluster case,
which no finding above is about.

## 9. Housekeeping

No file of the repository, of the worktrees `volcano-015*` or of another agent was touched. No checkout, commit,
tag or stash. My scratch worktree was removed with `git worktree remove --force`; no `git worktree prune`.

---

# Second pass

Recheck of the changes made after the review: `git diff review/015-p5 8f3f6bd99` (`review/015-p5` = `9b972fccd`; final
tip `8f3f6bd99`, five commits on `e39182339`), read in a detached worktree of my own
(`.015-p5-review-scratch/wt2`, removed at the end). References below are at `8f3f6bd99`.

**Method, again: reading only.** I ran `git` (log, diff, range-diff, worktree), `grep` and `sed`; no build, test,
vet, lint, benchmark, docker or kind. Whether the new tests pass, and every number of E1–E6, are the implementer's
(`p5-implementer-report.md` §0, §3.5, §7, §12), which I did not reproduce. What I checked is that the code does what
the answers say and that the tests assert what they are named for.

The diff touches four production files — `actions/allocate/decision_record.go`, `api/job_info.go`,
`cache/cache.go`, `metrics/hypernode_search.go` — and nothing in `allocate.go`, `rank_verify.go`, `fit_bound.go`,
`order_retry.go`, `api/unschedule_info.go` or the gang plugin.

## Verdict of the second pass

**No must-fix at `8f3f6bd99`. One open should-fix, S7, which the fix of M1 introduced and which follows from the
option I proposed for it: a job with a pod without resource requests never reports the summary while `backfill` runs.**
M1, S2, S3, S4, S5, S6 and the notes are resolved; S1 is resolved as decided (statements corrected, behaviour pinned,
no code change). Three new notes.

## The findings of the first pass

| # | state | reason |
| --- | --- | --- |
| **M1** | **resolved**, with S7 below | `reportedSearchSummary` (`api/job_info.go:928-933`) leaves the part out when the job has a `Pipelined` or `Allocated` task; both readers of `FitError()` (gang condition, cache event) get the same answer, at the same moment of the session. Directions checked: (1) a job that `allocate` itself leaves waiting has no summary anyway (`decision_record.go:880-885`). (2) A status left by a discarded statement cannot hide a summary: `Discard` puts every task back to `Pending` through `UpdateTaskStatus` (`framework/statement.go:225-228, 348-352`), and the rule reads `TaskStatusIndex`, not `LastTransaction`. (3) No stale summary survives: the only writer is still `finishJobDecision`; a later action that gives up (`preempt.go:230`, `gangpreempt.go:135`) discards, so the job is pending and the summary is true; one that commits leaves the tasks `Pipelined` (`Statement.pipeline` is empty), so it is hidden. (4) The side effect the implementer names — a ready job whose second search finds nothing while a surplus pod waits — is real, confined to the one event of that session, and in the guide. (5) Not named, and not harmless: S7. Test: `TestAllocateDecisionRecordOfJobThatPreempts` runs the real `preempt` action after `allocate` in one session and asserts the three things that matter (summary `no placement exists, …` after allocate; two `Pipelined` tasks after preempt; the condition without `Search:` and equal to the one without the argument). It had to use a job with a SubGroup policy and no topology, because `preempt` leaves jobs with network topology alone; `gangpreempt` is left to the Kind run (K11). |
| **S1** | **resolved as decided** (no code change) | The three statements are true now: the guide (bullets "A job that waits ahead", "The cache of unschedulable jobs"), `scheduling-reason.md`, and the comment of `…AcrossSessions`, which says the job is the only pending one and names the three tests that cover the rest. `TestAllocateDecisionRecordFollowsJobThatWaitsAhead` pins it: my fixture with equally full racks and a node rule for the second rack (as written, my E2 did not alternate — the two nodes did not score the same; the implementer's correction is right), and the analyst's c14. It asserts, session by session, the summary by the rack the job ahead waits in, the base text unchanged, `1` write without and `1 + moves` with the argument, and `moves` exactly for the tie round (10 and 12). The implementer's finding about the cache is right and is in the documents: the gate removes the alternation **only for a job the cache holds**; the first scenario's job behind is kept out of the cache by the node rule (`node_view.go`, `MarkJobUncacheable`) and alternates with the gate on (row `jobCache: true` without `wantCached`), the second is held (2 writes with and without). The coordinator's disposition H1 ("not with the gate") is narrower than that; the guide has the right version. |
| **S2** | **resolved** | A reason is kept as `candidateReason` (`decision_record.go:286-311`): a text the search already has, or the task name and the `*api.FitErrors`, or the SubJob; `String()` is called only by `table()` (V(4)) and `describeRows()` (a placed job at V ≥ 3). For an unplaced job below V(4) nothing calls it: `finishJobDecision` takes `default: return` and the deferred statement drops the rows (`:889`). **Use-after-change of the pointer: none.** Every `FitErrors` that reaches `job.NodesFitErrors` is created for one task in one trial (`util/predicate_helper.go:46`, `allocate.go:1454, 1464`, `fit_bound.go:107`) and `SetHyperNode` is called before it is stored (`allocate.go:1508-1510`); `ResetFitErr` makes a new map and `ResetSubJobFitErr` deletes entries (`api/job_info.go:1462-1464, 1501-1505`); the diagnosis of P3b and `searchLeft` of P9 copy pointers; `backfill` makes its own. Nothing writes to an object after it is stored, so the text made at the end of the layer or of the search is the text the trial would have given. The pointers live in a layer (garbage when it is closed) and in `decision.rows` (dropped when the search of the job ends), so the record of a session holds none. The only write remains the one of N1 (`Error()` keeps "0/N nodes are unavailable"), now later than before and with the comment asked for. Reasons are kept by place (17 a job layer at V(3), 256 at V(4), none for SubJob layers below V(4)); I checked that every row of a decision comes from a place that keeps its reason (the rows are the first 16 tried-and-left candidates, the winner is at most one more) and that every index into `details` is guarded by `keepsReason`. |
| **S3** | **resolved** | The seven series of a unit are looked up once (`metrics/hypernode_search.go:128-183`). Concurrency: the package variables are written inside `sync.Once.Do` and read only after `Do` returned, in the same function; safe for any number of callers (and the callers are the scheduling goroutine). The result is checked before the unit, so an unknown result creates nothing. Side effect, documented in `metrics.md`: all series of a unit appear with its first search, the results that did not occur with 0, and stay until restart. Nothing in the repository resets these vectors, which would detach the kept children. E4: the implementer's numbers; I did not run it. |
| **S4** | **resolved** | `searchSummary` walks the tiers from the widest (`:975`); the record keeps its own order. Every golden message with more than one tier, and both documents, are widest first; `grep` finds no narrowest-first text left under `pkg/` and `docs/`. The cut: N11. |
| **S5** | **resolved** | All eight items, checked sentence by sentence against the code: what "exists" is relative to (three items, correct, including "without what the jobs searched before it … were given or wait for" and `minResources` on the nodes the queue can use with `hyperNodeQueueNodeFilterEnable`); "not selected" in the summary of a job that is not placed; "skipped by resources" without the fit bound, in the table row too; the tier order; `placed` counts a waiting job; when reasons are made texts; a job with SubGroups in a cluster without HyperNodes. One wording point under S7. |
| **S6** | **resolved** | E1 (above); E2 and c14 (above); E3 `TestAllocateDecisionRecordWithUnschedulableJobCache` — requires that the cache leaves the job out of a session, then the same sessions left out, the same cache records, the same writes, and none of the three parts in a left-out session; E5 `…SwitchedOffAndOn` — on, on, on, off, off, on and a new action: three writes, no summary without the argument; E6 — rows "the zones in which the job could only wait fail when they are tried again" (R10, with R9: the waiting zones are places 1 and 2) and "a zone in which no SubGroup has a rack the job can use fails verification" (D60/D64). T4 = c14, T5 `…FollowsFreedResources` (one pod ends: 1 write without, 2 with, the pods' messages equal), T7 (`minResources` above the requests → `no placement exists, no hyperNode is available`), T8 (second session after the pods run: nothing carries the summary), T10 (soft topology: `tier-3: 1 failed verification; tier-2: 1 skipped …; tier-1: 2 skipped …`), T11 (the argument alone counts nothing). Not added and listed by the implementer: "no series before the first search", the queue-filter variant of T7. |
| N1 | resolved | Comment in `candidateReason.String` (`decision_record.go:301-305`). |
| N2 | resolved | `cache/cache.go:1812-1842`: the text without the summary is built by the first task that needs it. Race-free by reading: every reader calls `Do` first when a summary exists, and nobody writes when none does; `FitErrorForTasks` inside a worker only reads (`job.FitError()` at `:1799` has already made every `FitErrors` of a pending task keep its text). N12 for what it costs with the argument off. |
| N3 | resolved | 256 rows, then `and n more` (`:471-476`); reasons are kept for exactly those places; `TestLayerVerdictsTable`. |
| N4, N5, N6, N9 | recorded / accepted | As decided. |
| N7 | resolved | Commit message of `6c1936eb9`: "a tripwire for later changes of the search: no search is known to trip it". |
| N8 | resolved | Guide and `scheduling-reason.md` (authors of plugins), commit message of `99b81afd9`. |
| N10 | resolved | Guide, bullet "A cluster that changes", with the analyst's numbers; T5 pins the small case. |
| D0–D8 | resolved | All present and true of the code as far as reading goes: the `PodGroupPending` event (`pkg/controllers/job/job_controller_actions.go:1070`); the condition that stays after switch-off (`UpdatePodGroupCondition` replaces by type, `framework/session.go:941-963`); the widest tier as the cluster, never skipped by the fit bound (`fit_bound.go:91`); the cache examples (a job whose candidates were all removed by the total check returns before any rejection is recorded, `allocate.go:629-632`; a job a plugin keeps off nodes is marked uncacheable). |

## What the coordinator asked to check

1. **M1** — above, and S7.
2. **S2** — above: no use-after-change; nothing is made a text for an unplaced job below V(4).
3. **S3** — above.
4. **S4** — consistent everywhere; the cut now drops the narrowest tiers (N11).
5. **S1/R1, W1** — the statements are true, including the limit of the cache gate; the pinning tests assert the
   numbers and the texts, not only "it changes".
6. **N1–N3, N7, N8, N10, D0–D8, E3, E5, E6, T4–T11** — above.
7. **New behaviour not asked for** — none that changes what the scheduler does. Beyond the findings the round has:
   the order of the two checks in `RegisterHyperNodeSearchDecision` (an unknown result of a known unit no longer
   looks anything up); reasons kept by place instead of by a budget of failed candidates (a V(3) line can now show
   the reason of a failed candidate that follows many skipped ones; before it could be empty); the two `layer`
   functions kept under the inlining budget, which is a performance property no test pins (the commit message says
   so). **Off path for the changed lines**: `FitError()` with an empty summary returns what it returned (two map
   look-ups more); the gang plugin is unchanged; `RecordJobStatusEvent` writes the same texts (N12 for its
   allocations).

## New findings

### S7 (should-fix; by reading) — with `backfill`, a job that has a pod without resource requests never reports the summary

Where: `pkg/scheduler/api/job_info.go:928-933` (the rule of M1), `pkg/scheduler/actions/backfill/backfill.go:121`
with `pkg/scheduler/framework/session.go:779-830` (`Allocate` gives the task the status `Allocated` and dispatches it
only when the job is ready), `pkg/scheduler/actions/allocate/allocate.go:448` (the allocate action leaves such tasks
to backfill).

What is wrong: the rule hides the summary when *any* task of the job is `Allocated`. The first pass proposed it with
the sentence "a job that `allocate` left without a HyperNode has neither" — **that sentence was mine and it is
incomplete**: it is true at the end of `allocate`, not at the end of the session. `backfill`, which is in the default
action list (`enqueue, allocate, backfill`), places every pending pod without resource requests of every job that is
not skipped, whether or not the job is ready, and such a pod stays `Allocated` until the session closes when the job
is not ready. The search of the job never looked at that pod (the worksheet leaves it out), nothing about the job's
placement changed, and the summary is as true as before — but it is not reported, in this session and in every
later one, because backfill does the same every time.

Scenario: a job with hard network topology at the rack tier, `minAvailable` 3: one launcher pod without requests
(the MPI examples of the repository have such a master) and two workers of 4 CPUs; no rack has room for the workers;
actions `allocate, backfill`; the three arguments on. `allocate`: `SearchSummary = "no placement exists, tier-1: N
skipped by resources"`. `backfill`: the launcher is `Allocated`. Condition at the end of every session:
`… pod group is not ready, 1 Allocated, 2 Pending, 3 minAvailable; Pending: 2 Unschedulable. HyperNode: …; Node: …`
— the text without the argument, for as long as the job is pending. No false statement and no extra write; the
argument silently does nothing for jobs of this shape. Clusters whose namespaces give every pod a default request do
not see it.

The guide's sentence covers the case in words ("A job that has a pod that is allocated or waits on a node when its
message is built reports no summary") but gives preemption as the reason, and "allocated" reads as "placed" to a
user, who would not expect a launcher without requests to switch the summary off.

Smallest fix: count only the tasks the search handles — in `reportedSearchSummary`, a `Pipelined` or `Allocated`
task hides the summary only if `task.HasSchedulingResourceRequests()`. `preempt`, `gangpreempt` and `reclaim` let
tasks with requests wait, so M1 stays fixed; a pod that backfill allocates does not count. Or, if the rule stays:
say in the guide and in `scheduling-reason.md` that a job with a pod without resource requests reports no summary
while `backfill` gives that pod a node, and make "allocated" precise ("given a node in the session and not yet
bound").

Test row that would catch it: the fixture of `TestAllocateDecisionRecordOfJobThatPreempts` with a third pod without
requests, one free node for it, `minMember` 3 and `backfill.New()` instead of `preempt.New()`; after `backfill` the
job has one `Allocated` task and two `Pending`, and the condition contains `Search: no placement exists`. At the API
level the row "a job with an allocated task reports no summary of its search" of `TestJobInfoFitError` pins today's
rule and would get a second row for an allocated task without requests.

### Notes

N11. **The cut of the summary now drops the narrowest tiers.** With more than 8 tiers of candidates the summary names
the 8 widest and counts the rest (`and 3 more tiers` stands for tier-3, tier-2, tier-1 in `TestSearchSummary`); the
cut at 512 bytes also ends at the narrow end. Before S4 it was the widest that were dropped. The narrowest tiers are
where the candidates are and where the search begins, so if a cut ever happens it removes the counts a reader wants
most. More than 8 tiers is not a topology I expect, so this is a note: either say "the 8 widest" in the two
documents, or keep the order and leave out the widest (`and n more tiers` in front).

N12. **`RecordJobStatusEvent` with the argument off.** `baseErrorMessage` is now assigned inside the closure that the
workers run, and the `sync.Once` is captured by it, so both are captured by reference: by reading, two small heap
objects for every job at the end of every session, also without the argument, where the function before captured the
string by value. It is outside the search, changes no output and is small against the per-task work of the function;
it is the one place where the argument-off path does more than at the reviewed tip. Not measured (E4 benchmarks the
action, not the end of the session).

N13. The guide's sentence for authors of plugins ("`JobInfo.FitError()` returns the message with the summary once the
allocate action has searched the job") leaves out the exception of M1; `scheduling-reason.md` has the same
shortening. One clause ("unless a task of the job was given a node since") would do.

## Final verdict

**At `8f3f6bd99`: no must-fix; one open should-fix (S7), found by reading and not run; notes N11–N13.** Everything
else of the first pass is resolved, S1 in the way that was decided. I did not run the tests of the round; that they
pass is the implementer's statement and the coordinator's gates.

---

# Third pass

Recheck of the round after the second pass: `git diff review/015-p5-2 a3f12ac8e` (`review/015-p5-2` = `8f3f6bd99`;
final tip `a3f12ac8e`, five commits on `e39182339`), read in a detached worktree of my own, removed at the end.
**Reading only, as before**: `git`, `grep`, `sed`; nothing built or run. That the tests pass, the escape-analysis
output and the allocation counts 9 / 10 / 9 are the implementer's (`p5-implementer-report.md` §12.4); I checked the
code against them and worked the expected texts of the new test rows through by hand.

Production changes in the diff: `api/job_info.go` (`reportedSearchSummary`), `cache/cache.go`
(`lazyFitErrorForTasks`), `actions/allocate/decision_record.go` (`searchSummary`, `widerTiers`). Nothing else.

## Items

| # | state | reason |
| --- | --- | --- |
| **S7** | **resolved** | `reportedSearchSummary` (`api/job_info.go:933-945`) holds the summary back only for a `Pipelined` or `Allocated` task with `HasSchedulingResourceRequests()` — the test by which `allocate` leaves a task out of its worksheet and `backfill` takes it. The rule is now exactly "a task of the kind the search places was given a node", which is right in each direction: a launcher that `backfill` allocates no longer hides the summary; a task with requests that a later action lets wait still does; both at once hide it. A task without requests that is `Pipelined` does not hide it either, and that is right for the same reason: none of the tasks the summary speaks of was placed. **M1 stays closed.** `gangpreempt` and `gangreclaim` let only tasks with requests wait (`actions/utils/simulate.go:200`). `preempt` and `reclaim` take request-less tasks as preemptors too, but commit only when the job is pipelined, and `IsPipelined` counts a pending request-less task already (`api/job_info.go:1405-1407`): letting such a task wait moves it from one term of the sum to another, so a job that these actions *make* wait has at least one task with requests `Pipelined`. A statement in which only request-less tasks wait is committed only for a job that did not need its other tasks, whose summary is about surplus pods and stays true. The function returns at once without a summary, so the argument-off path does less than at `8f3f6bd99`. Tests: `TestAllocateDecisionRecordAfterLaterAction` runs the real `preempt` (text without `Search:`, `2 Pipelined`, equal to the text without the argument) and the real `backfill` (`1 Allocated, 2 Pending`, summary `no placement exists, …` present, the rest equal); the three rows of `TestJobInfoFitError` are the three cases (allocated without requests: reported; waiting without requests: reported; waiting with requests beside an allocated one without: not reported). |
| **N11** | **resolved** | `searchSummary` and `widerTiers` (`decision_record.go:969-1037`) name the 8 narrowest tiers with candidates, widest first, and counts the wider ones in front (`widerTiers`: `1 wider tier not listed; `, `3 wider tiers not listed; `). Over 512 bytes it leaves out further tiers from the widest on, with the count as part of the length, and cuts with `...` only what is left when one tier alone is too long. **Bounded**: every return is either the text that was measured to fit or goes through `cutText(…, 512)`. Indices: `starts` has 8 places and is written at most `named ≤ 8` times; `first` stays in `1 … named−1` when `named ≥ 2`, and `named == 1` returns before `starts[first]` is read. **Unambiguous**: after the head comes either a tier (`name: counts`) or the count clause, which has no colon; the tiers that follow are in the order of `HyperNode:`, and the omitted ones are announced where they would stand. I worked the six new rows of `TestSearchSummary` through the code by hand (11 tiers; 9 tiers; a tier without candidates among 9; names of 201 bytes → `9 wider tiers not listed` and two tiers, 496 bytes; names of 216 bytes → `10 wider tiers not listed` and one tier, because two would be 526 with the count; names of 601 bytes → one tier cut to 511 bytes at a character): each expected text is what the code gives. The grammar of the tests and both documents say the same; no `and n more tiers` is left under `pkg/` or `docs/`. The common case (at most 8 tiers, at most 512 bytes) is one pass and the text it had. |
| **N12** | **resolved; my note was wrong by one** | I wrote that `8f3f6bd99` added two heap objects with the argument off. The base already moves `baseErrorMessage` to the heap — it is assigned a second time before the closure, so it was never captured by value — and only the `sync.Once` was new. Now (`cache/cache.go:1812-1862`) `baseErrorMessage` is handled as at the base, and the lazy text is a function value that is `nil` for a job without a summary, assigned once and so captured by value: by reading, the argument-off path allocates what `e39182339` allocates (the closure holds one word more), which is what the implementer measured (9 / 10 / 9). For a job with a summary, `sync.OnceValue(job.FitErrorForTasks)` is safe for the workers that call it, and what it calls only reads. The texts are the same as before for every task. |
| **N13** | **resolved** | Guide and `scheduling-reason.md`: "… unless a task of the job that requests resources was given a node since (it is `Allocated` or `Pipelined`)"; `FitErrorForTasks()` "returns the message without the summary". The guide's bullet on eviction says what the two statuses mean and that a pod without requests does not count, with the launcher as the example; the sentence on a ready job with pods left has "that requests resources". All true of the code. |

**Nothing new that no finding asked for**: the early return in `reportedSearchSummary`, the test helper
`withoutSearchSummary` (it now also removes a summary that is the last part of a message), the renamed table test,
two commit messages. **Off path for the changed lines**: `FitError()` without a summary is one comparison and the
old text; `RecordJobStatusEvent` without a summary is the base plus a `nil` function value; `searchSummary` runs
only with the record.

No new finding.

## Final verdict

**At `a3f12ac8e`: no must-fix and no open should-fix.** Every finding of the three passes is resolved, S1 in the way
that was decided (documented and pinned, not changed in code). What I did not do stays what it was: I ran nothing, so
"the tests pass" and every measured number are the implementer's and the coordinator's; the Kind checks (K11 for the
real `gangpreempt`) and the benchmark campaign are outside this review.
