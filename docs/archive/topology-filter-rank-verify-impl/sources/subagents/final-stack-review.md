# Task 015: independent review of the whole stack

- Role: independent reviewer of the whole stack. I wrote none of the code and changed none of it.
- Scope: `volcano` `2006640ed..a3f12ac8e` (13 stacked branches, **47** commits, 65 files, +25,747 / −262), the record
  `PROPOSAL_COMMIT.md`, the per-phase reports in `subagents/`, the draft `docs-draft/hypernode-filter-rank-verify.md`.
- `file:line` are at `a3f12ac8e` unless a commit is named.

## 0. Method, and what this review is not

**Everything below is from reading.** I built, tested, vetted, linted and deployed nothing. What I executed:
read-only `git` (`log`, `show`, `diff`, `grep`, `rev-list`, `branch -r --contains`, `tag -l`, `worktree add/remove` of
one detached worktree under `.015-final-review-scratch/`), `grep`/`sed`/`awk`/`wc` over the tree and over the logs in
`evidence/`, and one `gh api user --jq .login` (read-only, to check the author field of the draft). One scratch file
of mine inside my own worktree was written and deleted. Two of my command outputs were too large for the tool and
were spilled by it to `/tmp` (57 KB in all); I did not write there myself.

Consequences for how to read the findings:

- A finding marked **(read)** is what the code or the text says. A finding marked **(inferred)** is a consequence I
  derived and did not execute; each of those has an experiment in section 8.
- The runtimes in section 6 are taken from the gate logs of the coordinator and the implementers, not measured by me.
- I read all production code of the stack (the ten non-test files of `actions/allocate`, the changes in `api`,
  `framework`, `cache`, `conf`, `metrics`, `util` and the plugins). Of the 18,848 added test lines I read the
  fixtures, the helpers and the tests named below, not every row.
- I did not re-derive the per-phase equivalence proofs. Where I say "confirmed" about the off path, I mean that the
  code paths I read agree with the claim, not that I reproduced the differentials.

One thing outside the code: `.github/PULL_REQUEST_TEMPLATE.md` (a file of the repository, which I was asked to read
as a rule) contains a line addressed to AI agents that asks for a rhyme and for the prompt that generated the pull
request. It is text in a file, not a request of the coordinator, and I did not act on it. It is listed in section 5.4
as something the user has to decide about when the pull requests are written.

## 1. Verdict

The stack is coherent. I found **no combination of switches in which the code does something wrong**, no state that
survives an `Execute` or a job where it should not, and no illegal combination that is half on: the options are
rebuilt from zero in every `parseArguments` (`allocate.go:210`), the two dependent options are downgraded by the same
code with a warning on entry only (`:219-242`), and every piece of per-search state (`leftOut`, the node view, the
pod keys, the decision record, the Recorder, the trial marks, the remembered waiting trials, the captured
nominations) is either local to the search, rebuilt at its start, or cleared by the deferred reset of `Execute`
(`:268-272`). The hooks of the later phases sit on every exit of the earlier ones (section 2a). With every switch
off, what differs from `2006640ed` is small and, with one exception that is in a commit message but not in the
record, recorded (section 3).

The branches are **not yet ready to be proposed one by one**, for reasons of hygiene and of upstream rules rather
than of behaviour: 22 of the 47 commit subjects break the 70-character rule of `CONTRIBUTING.md` (the one must-fix);
production code keeps state and two functions that only tests read; the benchmark whose numbers the commit messages
quote cannot turn an argument on inside the repository; P7a carries a `feat` commit that nothing reaches before P7b;
P9a ships a stub of what P9b adds and is, by the record's own words, not to be offered alone; five sentences of the
user guide that the P9 reviewer listed as loose and two dispositions of the record are still open; and the one path
that no per-phase reviewer saw after it was written, the second trial of a waiting candidate in P6, lowers the
chance that a job is placed when ties are random, which is the default (S1). None of this needs a redesign. The
larger risk is upstream acceptance: 25.7k lines, three new extension points, and contribution rules that discourage
large AI-generated pull requests and AI-generated commit messages (section 5.4).

## 2. Findings, most severe first

Severity as defined in my brief: **must-fix** = wrong behaviour in a combination, state leaking across sessions or
jobs, an off-path difference nobody recorded, private information or a rule violation in a commit; **should-fix**;
**note**.

### M1 — must-fix (rule violation in commits) — 22 of 47 commit subjects are longer than 70 characters

- **Where.** `git log --format=%s 2006640ed..a3f12ac8e`. Longest: `85d3e7223` (98), `f3d8a5eee` (95), `4ee3b19bf`
  (95), `bf6fe65b5` (94), `d52e23894` (88). The full list of 22 is in 4.2. Two bodies have lines over 80 characters:
  `bf6fe65b5` (4 lines), `37972af8d` (1 line).
- **Rule.** `CONTRIBUTING.md:191` at `a3f12ac8e`: "The first line is the subject and should be no longer than 70
  characters, the second line is always blank, and other lines should be wrapped at 80 characters", and `:153-155`:
  "All contributions must ... use commit messages that follow the policy".
- **Why it is the only must-fix.** It meets the definition I was given and nothing else does. It is cosmetic: a
  reword leaves every tree unchanged.
- **Fix.** Reword the 22 subjects (for example `feat(metrics): count candidates and trials of the SubGroup order
  retry`), rewrap the five body lines, and check afterwards that `git diff <old-tip> <new-tip>` is empty for each
  branch.
- **What else I checked in the commits and found clean (read).** All 47 have exactly one `Signed-off-by: Min Chen
  <<author email>>` and exactly one `Co-authored-by: Copilot <223556219+Copilot@users.noreply.github.com>`;
  author and committer are the same person, who is the active `gh` login (`VanderChen`). No commit message and no
  added line names the task, the workspace, a host, a path, a Kind cluster, a subagent or another person (regex scan
  of the 1,761 message lines and of every added line). The nearest thing is two remarks about the machine the
  benchmarks ran on, without a name: `87fac723b` "on a host with a load average of about 11" and `8ff897968` "at a
  load average of 3.4 to 4.8 (not a quiet host)"; they are honest about the noise and tell upstream that the
  numbers are not from a quiet machine. No `TODO`/`FIXME`/`XXX`, no `os.Getenv`, no `fmt.Print` in
  added lines. All 26 new files carry the licence header. No generated file, CRD, client, `go.mod` or vendored file
  is touched. No remote-tracking branch contains a commit of the stack.

### S1 — should-fix (P2 × P6; inferred) — a job that can only wait is tried a second time, and the second run can fail where the first worked

- **Where.** `rank_verify.go:471-511`. In the first pass a trial that leaves a job with SubGroups waiting is
  discarded (`:486-491`); after the layer, the waiting candidates are run again and the first one that works is kept
  (`:498-504`). When no second run works, the layer has failed (`:505-511`) and `allocateForJob` goes on to the wider
  tier, to the retry, or leaves the job unplaced. The comment at `:495-497` states the assumption: "Trying the
  candidate again starts from what that trial started from, so that it places the job the same way."
- **Who reviewed it.** Nobody after it was written: the record says of this fix "P6 的修正没有再请代码评审做第二遍
  ... 整个堆叠在 P10 有最终评审" (§6.6), and lists "重试失败" as a branch without a test that "需要一次不可重复的试放".
- **What is wrong.** The second run repeats the first only if a trial is a function of the session. It is not when
  ties are random, and random ties are the default: `deterministicTieBreakEnable` is off unless set, and then
  `sortRankedHyperNodes` shuffles the tied HyperNodes of every SubGroup (`rank_verify.go:76`) and
  `util.SelectBestNodeAndScore` draws among tied nodes (`allocate.go:1698`). It is not either, with or without the
  tie key, in a HyperNode with more nodes than a pod evaluates (the sampling cursor moves). The search that tries all
  does not have this exposure, because it replays the operations of the run that worked (`allocate.go:722-729`); nor
  has the ranked search of P3b, which keeps its first working trial at once.
- **Scenario.** `hyperNodeRankVerifyEnable` and `subGroupJobRankVerifyEnable` on, tie key off. Two zones of two racks
  of one node; every node is held by a pod that is terminating, so the job can only wait. The job must fit a zone and
  has SubGroups x and y of one pod that must each fit a rack; y selects the first rack of a zone, x selects nothing
  and is handled first. In a zone x draws one of two tied racks: with the second rack the job waits, with the first
  rack y is blocked. Every trial of a zone therefore works with probability 1/2. Without the second argument the job
  is placed (waiting) when one of two trials works: 3/4. With it, enumerating the two passes: 9/16. In the other
  sessions the job holds nothing, and what it would have waited for is free for the jobs behind it.
- **What it contradicts.** User guide, notes on `subGroupJobRankVerifyEnable`: "A job that is placed without the
  argument is placed with it, given the same state of the cluster when the job is searched" and "The tier of the
  candidates is the same: a wider tier is tried only when the job fits no HyperNode of the narrower one". The draft,
  section 7: "A job that is bound today is therefore bound" is not affected; the sentence about waiting jobs is.
- **Fix, either of two.** (a) Keep "placed ⇒ placed" unconditionally: remember `framework.SaveOperations(trial.statements...)`
  and the worksheet of each waiting trial, run the candidate again as now, and when no second run works replay the
  remembered operations of the first waiting candidate with `RecoverOperations`, as the search that tries all does
  for its winner. The replay is then confined to the case that today loses the placement. (b) Keep the code and say
  it: in the guide and the draft, that a job which can only wait is placed by a second run of the trial and is not
  placed in that session when the second run does not repeat the first, which can happen with random ties and with
  node sampling; recommend `deterministicTieBreakEnable` together with `subGroupJobRankVerifyEnable`.
- **Test row.** `TestAllocateRankVerifySubGroupJobTriedAgain`, with the tie key on so that everything else repeats:
  a row with a test predicate (in `searchPluginBuilders`) that accepts the pod of y on its node the first time it is
  asked in a zone and rejects it from then on, so that the first trial of the zone leaves the job waiting and the
  second does not; assert what is decided under (a) (the job waits in the zone, `allocates − deallocates` equals
  the placed tasks) or under (b) (the job is unplaced, with the messages that trying all in name order leaves).
- **A second, smaller point on the same lines (read).** P9a added `Recorder.ClearSubJobDecisions` because "A
  HyperNode that is tried again for a job must not keep the decision for a subJob that the new trial does not place"
  (`recorder.go:86-91`) and calls it before every retry trial (`order_retry.go:719`). The second run of P6 is the
  same situation and does not call it. It matters only when the second run places other SubGroups than the first
  **and** leaves the job ready, so that `UpdateDecisionToJob` runs; I consider that close to unreachable, but the two
  phases should treat the same hazard the same way: call `ClearSubJobDecisions(job.UID, candidate.hyperNode.Name)`
  at `rank_verify.go:499`.

### S2 — should-fix (P5; read) — the decision record keeps a map that only tests read

- **Where.** `decision_record.go:623` (`jobs map[api.JobID]*jobDecision`), written at `:683`, read nowhere in
  production; read by nine places in `decision_record_test.go` (`:1066`, `:1387`, `:1490-1493`, `:1555-1556`,
  `:1632-1633`, `:2055`). Production code reads a decision only through `current` (`:654-659`).
- **What is wrong.** One `jobDecision` per searched job is kept on the long-lived action from one `Execute` to the
  next for the tests alone. The user guide and the draft describe the retention as a property ("The record of a
  session holds the last search of each job and is dropped when the next session begins"; draft, "What is kept").
  The record adopted the rule not to carry over "只供测试的字段" from the prototype (§5.1 A16), and
  `docs/development/development.md` asks tests to "Assert on observable behavior ... without depending on incidental
  implementation details" and not to "add test-only injection hooks".
- **Fix.** Drop the map and `records.jobs[...]`; let the tests read what a user reads: `job.SearchSummary`, the
  V(3)/V(4) lines, the five metrics (the tests already have helpers for all three). Remove the two sentences from the
  guide and the draft. If the map is wanted for a future consumer, say which.

### S3 — should-fix (P7b; read) — two production functions are left for tests only

- **Where.** `plugins/group-topology-affinity/group_topology_affinity.go:156-171`: `hyperNodeGradientForJob` and
  `hyperNodeGradientForSubJob`. Since `0be9c637c` the registered callbacks call `hyperNodeGradient` directly with the
  purpose (`:126-136`); the two wrappers hard-code `api.PurposeAllocate` and are called only from
  `group_topology_affinity_test.go:307` and `:359`.
- **What is wrong.** Dead production code that the `unused` linter cannot see, and tests that exercise a wrapper
  instead of the registered path (they cannot see a mistake in how the purpose is passed).
- **Fix.** Give the wrappers the `purpose` parameter and call them from the callbacks again (the smallest diff
  against upstream), or delete them and let the two tests call `hyperNodeGradient`.

### S4 — should-fix (P1, P4, P9; read) — the benchmark cannot turn an argument on, and carries a branch for a tool outside the repository

- **Where.** `hypernode_search_benchmark_test.go:635` and `:541`: `framework.OpenSession(fixture.cache,
  fixture.tiers, nil)`; no configuration, so every allocate argument is off in `BenchmarkAllocateWithHyperNodeSearch`
  and in its companion test. `:170-173`, `:550`, `:646`: `failedTaskAttempts(shape, action.options.fitBound)` has a
  branch for `fitBound == true` that nothing in the repository can reach.
- **What is wrong.** The numbers in six commit messages (`df29ae789`, `87fac723b`, `8ff897968`, `bf6fe65b5`,
  `4ee3b19bf`, `d7d736063`) and in the table of the user guide (`how_to_configure_scheduler.md:527-532`) are
  "with" an allocate argument;
  `df29ae789` says "BenchmarkAllocateWithHyperNodeSearch, one allocate execution, without the option and with it".
  They were measured with `tools/go-test-with-options.sh` of the task folder, which rewrites `allocate.go` through
  `go test -overlay`. A reviewer upstream cannot reproduce one of them from the tree, and the branch at `:171`
  exists only so that the overlay run passes. Only the usable region (`20b836371`) can be reproduced, because it is
  a plugin argument that the workload sets. The record has this open since P4 (§6.5 #6: "留到 P10（给基准加仓库内的
  选项入口）").
- **Fix.** Give the benchmark rows their arguments (`searchConfiguration(keys...)`, as
  `TestAllocateOrderRetryOfBenchmarkWorkloads` at `order_retry_test.go:2344` already does for the same fixture),
  one sub-benchmark name per argument set, and derive `fitBound` for `failedTaskAttempts` from the row. In the
  branch of P1 the rows have no arguments; each later branch adds its own.

### S5 — should-fix (P7a; read) — the "refactor" branch contains a feature commit that nothing reaches before P7b

- **Where.** `a1b7a5ac8 feat(network-topology-aware): score a HyperNode by the nodes it is given`, the tip of P7a.
  `network_topology_aware.go:427-438` (`resourceStatusOf`) computes the status from the nodes it is given when they
  are fewer than the HyperNode has. At the P7a tip `nodeView.rankNodes` returns all nodes
  (`git show a1b7a5ac8:pkg/scheduler/actions/allocate/node_view.go`), and `allocate` is the only caller of
  `HyperNodeOrderMapFn`, so the new branch is unreachable until `bf81fb2cc`/`fccd1ad2e` (P7b).
- **What is wrong.** The branch is announced as "refactor: no behaviour change" (record §1; draft, Rollout row 7).
  For the tree that is true. For the pull request it is a `feat` whose only user is in the next pull request, and it
  changes what an out-of-tree action gets from this plugin when it passes a subset of the nodes. The other commit of
  P7a, `4df427abe`, changes the signature of the exported `allocate.FilterGradientsByMinResource` (3.2); its message
  says so, the record and the draft do not.
- **Fix.** Move `a1b7a5ac8` to the head of P7b, where its first caller is. Say in the description of P7a that one
  exported signature changes.

### S6 — should-fix (P9a, P9c, P9b; read) — the three retry branches are not independent pull requests

- **Where.** At the P9a tip `order_retry.go` already has `kinds()` ("Every subJob is a kind of its own"), the log
  keys `kinds` and `maxSteps` and a sentence in the guide that calls them "both the [number of SubGroups]"
  (`git show 188a426f9:...order_retry.go:339-341`, `:659`; guide at `188a426f9:480`). P9c rewrites 17 lines and P9b
  45 lines of that file, P9c 81 and P9b 41 lines of `order_retry_test.go`, P9c 17 and P9b 33 lines of the guide.
- **What is wrong.** P9a ships a placeholder for P9b. More important, the record and the draft both say that the
  rule is "not to be offered alone" ("评审者的建议：不要单独提供 P9a"; draft: "Pull requests 10 to 12 belong
  together"): merged alone, P9a costs a pending job of k replicas k − 1 more trials per candidate per session.
- **Fix.** Propose 10–12 as one series that is merged together, and say so in each description; or reorder so that
  nothing lands that should not run alone: first the declaration API with the ten plugin declarations (`8234bd8ba`,
  `26f8aea49`: additive, no behaviour, 582 lines of which 198 are production), then rule + prechecks + kinds. In
  either case remove `kinds`/`maxSteps` from P9a's log line and guide, and add them where kinds exist.

### S7 — should-fix (P3b, P6 × record; read) — the change of existing metrics is documented for one of the three switches that cause it

- **Where.** `allocate.go:1719`, `:1736`: `e2e_job_scheduling_latency_milliseconds` gets a sample, and
  `e2e_job_scheduling_duration` / `_last_time` a value, for every task that a trial allocates or pipelines,
  discarded trials included. The only text about it is in the notes on `hyperNodeFitBoundEnable` (guide `:241-243`)
  and in the draft's Observability table, also for the fit bound only.
- **What is wrong.** With `hyperNodeRankVerifyEnable` (and `subGroupJobRankVerifyEnable` for jobs with SubGroups) a
  job that is placed is allocated once instead of once per candidate and once more: the behaviour analysis measured 6
  samples becoming 2 for a job of two pods (§5.3 B8), and its disposition was "写进各阶段的可见变化和
  `docs/design/metrics.md` 的说明". Neither note on these two arguments mentions the metrics, and
  `docs/design/metrics.md` has no word on it. A dashboard on the count or the distribution of this histogram shifts
  when the argument is turned on.
- **Fix.** One sentence each in the notes on `hyperNodeRankVerifyEnable` and `subGroupJobRankVerifyEnable`; in
  `docs/design/metrics.md`, extend the description of the three metrics by "one sample for every pod that a trial
  places, also in trials that are discarded".

### S8 — should-fix (record × guide × draft; read) — open text items: five loose sentences of the guide, nine of the draft

The P9 reviewer listed five sentences of the guide as looser than the code and the record deferred them to "P10 的
文档收尾" (§6.8). All five are unchanged at `a3f12ac8e`. With the sentences of the draft that are not true of the
final code they are listed, with the exact text, in section 5.2 and 5.3.

### S9 — should-fix (P6, P7b, P9, P5 × record; read) — capturing klog is new in this stack, exists three times, and 21 call sites read results from log text

- **Where.** `allocate_test.go:80-97` (`collectedLogs`) and `:263-268` (inline in `TestParseArgs`),
  `job_node_filter_test.go:138-154` (`collectLogs`), `framework/session_plugins_test.go:993-997`,
  `plugins/group-topology-affinity/usable_region_test.go:493-497`. 21 call sites of `collectLogs` in six files of
  the `allocate` package; `order_retry_test.go` reads the end reason, the number of retries, `kinds` and `maxSteps`
  of every scenario from the V(3)/V(4) lines (`readOrderRetryReport`, `:158`).
- **What the record says.** §6.6 #5 leaves "`TestParseArgs` 替换全局 klog 输出" unchanged as "上游既有的写法".
  It is not: `git grep klog.SetOutput 2006640ed -- '*_test.go'` finds nothing; `fccd1ad2e` and `87fac723b` introduce
  it (spot-check 10).
- **What is wrong.** Three copies of one helper; process-wide state (`klog.SetOutput`, `LogToStderr`, the `-v`
  level, restored to a hard-coded 0 and `true`) that every test of the binary shares; and the retry tests break on
  any rewording of a log line although the same facts are in `volcano_subjob_order_retry_candidates_total`, which
  the same file already reads (`orderRetryCounts`, `:184`).
- **Fix.** One helper in `pkg/scheduler/uthelper` that restores what it found; read end reasons from the counter and
  keep log assertions to the tests that are about the log lines (`TestAllocateOrderRetryLogs`,
  `TestAllocateDecisionRecordLogs`, `TestParseArgs`). Correct the sentence in the record.

### S10 — should-fix (P9a × P5; read) — two harnesses that record status writes across sessions

- **Where.** `order_retry_test.go:2668-2757` (`recordingStatusUpdater`, `settle`, `takeEvents`), written in P9a;
  `decision_record_test.go:1088-1160` (`statusRecorder`, `eventRecorder`) and
  `decision_record_sessions_test.go:50` (`recordedSessions`), written in P5.
- **What is wrong.** Both wrap `util.FakeStatusUpdater`, record what is written to pods and PodGroups, and feed the
  written PodGroup status back into the cache so that the next session starts from it. They differ in how they feed
  it back: `settle` assigns `job.PodGroup.Status` on the job the cache holds (`order_retry_test.go:2729-2735`),
  `statusRecorder` calls `cache.UpdatePodGroupV1beta1` with a new resource version (`decision_record_test.go:1111-1118`),
  which is the path of the informer. The two families of multi-session tests so do not test against the same model
  of the API server, and the first reaches into the cache where the standards ask for "normal initialization and
  existing test helpers".
- **Fix.** One helper, in P9a where it is first needed, reused by P5.

### S11 — should-fix (P9a × P5; read) — one new metric is exported with every switch off, five are not

- **Where.** `metrics/metrics.go:204-210`: `subjob_order_retry_trials_total` is a plain `Counter`, so it is exposed
  as `0` from the start of the scheduler. `metrics/hypernode_search.go:119-147` takes care that "Nothing of a unit is
  exported before" its first search.
- **What is wrong.** Nothing breaks. It is the one difference of the off path that a scrape sees, it is there
  because of the type that was chosen and not for a reason, and the two phases follow opposite rules.
- **Fix.** Either rule, for all seven: look the retry counter up on first use as P5 does, or state in the draft
  that new series are exported from the start. The first keeps "with every argument off nothing is exported".

### S12 — should-fix (naming across phases; read) — names a user has to correlate do not match

Config keys, metric names and label values cannot be renamed after a merge. Exact list in 5.1. The three that matter:
the verdict `skipped by resources` (summary, logs, guide) is counted by the metric
`hypernode_search_candidates_left_out`; the results `not_found` / `no_placement` of
`hypernode_search_decisions_total` stand for the summary texts `no placement found` / `no placement exists`; and
`subjob_order_retry_candidates_total` has the label values `front_subgroup_unplaced` and
`promoted_subgroup_blocked_again`.

### S13 — should-fix (before anything is pushed; read) — local refs name the task

19 local tags `review/015-*` and the 13 branch names `feat/015-...` carry the number of the private task. The record
plans a scan before any push (§3); add: delete the tags (a `git push --tags` would publish them) and push the
branches under names without the number.

### Notes

- **N1 (P4, P7b, P9b; read).** The three new function maps of `Session` are handled in two ways:
  `subJobMinTasksFns` and `podMetadataKeysFns` are made in `openSession` (`session.go:254-255`) and not cleared;
  `jobNodeFilterFns` is made lazily in `AddJobNodeFilterFn` (`session_plugins.go:111-115`) and cleared in
  `closeSession` (`session.go:563`), while its neighbour `queueNodeFilterFns` is made in `openSession` and cleared.
  Make `jobNodeFilterFns` like its neighbour.
- **N2 (P4 × P9b; read).** `NewTaskInfo` sets `Resreq` and `InitResreq` to the same object (`api/job_info.go:212-213`).
  P9b relies on it (the kind compares `InitResreq` only, `order_retry_kinds.go:329`; `subagents/p9b-implementer-report.md:290`).
  P4 does not (`fit_bound.go:291` tells sizes apart by both) and tests it with `fitTestTasksKeeping`
  (`fit_bound_test.go:59-65`), which builds a task that the constructor cannot produce; the unit-test standards ask
  not to "fabricate invalid internal states". Decide once: either both phases treat the two as one, or the kind
  includes `Resreq` as well.
- **N3 (P4, P8, P9c; read).** `afaabbcc3` is typed `fix` and fixes, in its own words, a gap that "exists on the
  baseline", only while `hyperNodeFitBoundEnable` is on. The same completion of the cache record is then switched on
  by two more arguments (`fit_bound.go:190-198` for `hyperNodeQueueNodeFilterEnable` when the view narrowed,
  `order_retry.go:763-770` for the prechecks). Upstream will ask why a cache fix hangs on three unrelated arguments;
  it could be proposed on its own, which changes the off path and needs the user's decision.
- **N4 (P7b; read).** `irregularTopologyReported` is a package-level `atomic.Bool`
  (`group_topology_affinity.go:54`), stored in every session open when the argument is off (`:317`). It is the only
  process-wide state of the stack outside the metrics. Harmless with one scheduler per process; tests of the package
  share it.
- **N5 (P7b; read).** `Recorder.SaveJobPlacement` guards against a nil map (`recorder.go:70-72`) only because
  `recorder_test.go:68` and `:205` build a `Recorder` literal. `NewRecorder` makes the map.
- **N6 (P5; read).** P5 cannot move in the stack and depends on every pull request before it: `decision_record.go`
  refers to the retry in 21 places, to the queue node filter in 4, to the waiting candidates of P6 in 11, and P5 has
  38 hooks in `allocate.go`, `rank_verify.go`, `order_retry.go` and `fit_bound.go`. If upstream declines 8 or
  10–12, P5 has to be reworked, not rebased.
- **N7 (docs; read).** `docs/design/unschedulable-job-cache.md` is not touched, although `Session.MarkJobUncacheable`
  adds a way to keep a job out of the cache that the document does not know. The "Allocate Action" section of
  `docs/design/Network Topology Aware Scheduling.md` still describes only the search that tries all.
- **N8 (P1; read).** `hypernode_search_test.go` of P1 is reshaped by four later branches (−52 in P3b, −109 in P4,
  −45 in P6, −59 in P5). The assertions for the off path are kept, the table types change (`wantFitError` and
  friends become `searchTestReport`). Each of those pull requests shows a diff in the characterization tests that a
  reviewer has to convince himself is neutral. Shaping the P1 tables for a second dimension from the start would
  avoid it.
- **N9 (P9b; read).** The kinds are safe only while every declaration is true. `TestPodMetadataKeysOfPlugins` pins
  what each plugin declares, not what it reads: a plugin that starts to read a pod label and keeps its declaration
  makes the retry take different SubGroups for the same kind, silently (it loses placements, it places nothing
  illegally). This is a standing maintenance obligation on ten plugins and should be said in the description of
  pull request 12.
- **N10 (off path; read).** `trySubJobInHyperNode` calls `noteTrial` whatever the options (`allocate.go:1105`), so
  `alloc.leftOut.unexplained` is set with the fit bound off; `withLeftOut` then allocates an empty set for every job
  that fails with rejections (`fit_bound.go:218`). Neither is observable.
- **N11 (draft; read).** `docs-draft/hypernode-filter-rank-verify.md:441` and `:520` still carry
  `<!-- M1/M2: final numbers -->` and `<!-- TODO(verify): ... -->`. Expected in a draft; they must not be published.

## 2a. Interactions I traced and found sound (read)

So that the next reader does not have to repeat it. "Sound" means: I followed the code and found nothing; it does
not mean it was run.

**State on the action and the session, by who writes and who resets it.**

| State | Written by | Read by | Reset |
| --- | --- | --- | --- |
| `alloc.options` | `parseArguments` (`allocate.go:204-251`) | every phase | rebuilt from the zero value in every `Execute`; a removed key is off |
| `subGroupJobRankIgnored`, `decisionRecordIgnored` | `parseArguments` | the two warnings | follow the configuration; they only decide whether the warning is logged again |
| `alloc.tieRounds` (P2) | `begin`, once per job and session (`:514-517`) | P2, P3b, P6 (`sortRankedHyperNodes`), node choice | pruned to the jobs of the session; `nil` when the option is off (`:283-292`), so turning it on again starts at round 0 |
| `alloc.leftOut` (P4; also written by P8 and P9c) | `ruledOutByResources`, `noteLeftOutByMinResource`, `noteTrial`, `noteLeftOutOfRetry` | `withLeftOut`, `placedWithLeftOut` | at the start of every `allocateForJob` (`:603`) and at the end of `Execute` (`:268`). The path that does not go through `allocateForJob` neither reads nor writes it |
| `alloc.view` (P7a) and its caches | `newNodeView` at every pop of a job (`:513`) | P3b, P4, P6, P7b, P8, P9c, nomination | per job and pop; `nil` at the end of `Execute`. Every reader asks for the view of the job that is searched |
| `alloc.queueNodes` (upstream) | the view | the view | per `Execute`, as upstream |
| `alloc.podKeys` (P9b) | `keysRead`, at the first retry of a session | `subJobKinds` | `nil` at the end of `Execute` |
| `alloc.decisions` (P5) | `Execute` (`:272`) | all hooks, nil-safe | rebuilt, or `nil` when the option is off or ignored. `current` is set by `beginJobDecision` and cleared by the deferred `finishJobDecision` on every exit (`:627-628`); the trial marks are reset at every `beginTrial` and at the end |
| `alloc.recorder` | `Execute` | upstream, P7b (`jobPlacements`), P9a (snapshot, clear, restore) | new in every `Execute`, as upstream |
| waiting trials and captured nominations (P6) | `verifyRankedForJob` | itself | locals of one layer |
| `searchLeft` (P9a) | `retryWithOtherOrders` | itself | local; restores fit errors, last transactions, `JobAllocatedHyperNode`, the node of the pod, nominations and the Recorder |
| uncacheable marks (P3b; set by P4, P7b, P9a) | `MarkJobUncacheable` | `reconcileUnschedulableCache` | per session, never cleared within one (recorded, §8) |
| `JobInfo.SearchSummary` (P5) | `finishJobDecision` | `FitError` | per session: the snapshot clones the job of the cache, and nothing writes the field back (`cache.go:1906-1927`) |
| `irregularTopologyReported` (P7b) | the plugin | the plugin | process-wide by design (N4) |

**Illegal combinations.** `subGroupJobRankVerifyEnable` or `hyperNodeDecisionRecordEnable` without
`hyperNodeRankVerifyEnable`: the same code for both (`:219-227`, `:234-242`); the option is `false` before
anything reads it, so it cannot be half on; the warning is logged when the configuration enters the state, not while
it stays, and again after it left and came back; a change of another key does not repeat it. `TestParseArgs` has the
steps for both.

**Hooks of later phases on the exits of earlier ones.**

| Hook | Search that tries all | Ranked search | Retry |
| --- | --- | --- | --- |
| P3b `keepJobWinner` / `markUncacheableForUntried` | not needed (replay) | `rank_verify.go:452-461` | `order_retry.go:728`; nothing is untried after a retry |
| P4 `placedWithLeftOut` on "placed" | `allocate.go:736` | `:662` | `:745` |
| P4 `withLeftOut` on "not placed" | `:749` | `:749` | `:749` |
| P4 `noteTrial`, P5 `noteVerified` | `trySubJobInHyperNode` (`:1105-1108`), shared by all three | | |
| P7b `partlyUsable` → `SaveJobPlacement` | `adoptJobWinner` (`:764-778`), shared by all three | | |
| P9a `retryNotes.failedTrial` | `:688`, `:699` | `rank_verify.go:479`, `:506` | — |
| P5 `closeJobLayer` | `:710`, `:717`, `:726`, `:731` | `:660` | `retryEnded` (`order_retry.go:793`) |
| P5 `closeSubJobLayer`, `search.end` | every exit of `allocateForSubJob` (`:948`, `:984`, `:992`, `:1001`, `:1006`); `end` deferred (`:933`) | | |

Two properties that the decision record relies on and that hold: a candidate that enters the retry had a SubGroup
placed in its trial, so its verdict is `failed verification` and never `skipped by resources`, which is what
`retryEnded` subtracts from (`decision_record.go:838-842`); and a candidate is noted for the retry at most once,
also when P6 tries it twice (`order_retry.go:276-277`).

## 3. The off path of the whole stack: every difference from `2006640ed` with every switch off

All from reading the diff `2006640ed..a3f12ac8e` of the 32 non-test Go files. "Recorded" refers to
`PROPOSAL_COMMIT.md`. I did not run the two trees against each other; experiment E2 does.

### 3.1 What a scrape, a log reader or a user can see

| # | Difference | Phase | Recorded | Concern |
| --- | --- | --- | --- | --- |
| 1 | The series `volcano_subjob_order_retry_trials_total 0` is exported from the start of the scheduler (`metrics/metrics.go:204`). No other new family has a series before its switch is used: `subjob_order_retry_candidates_total` and the five `hypernode_search_*` are vectors without children. | P9a | yes (§6.8 N1; guide; draft) | none for dashboards; inconsistent with P5 (S11) |
| 2 | One new V(3) line can appear: `Nominated node is not among the nodes the job can use, not trying it first` (`allocate.go:1486-1491`), when the node filter of the queue (`nodegroup`) leaves out a node that preemption nominated. Today nothing is logged in that case. | P7b | yes (§6.7 A6) | none; one line per task and trial in a narrow case |
| 3 | **No existing log line changes its text, its keys or its level.** Three lines moved with the code (`Try to allocate resource for job in hyperNode`, `Allocate job to hyperNode success`, `Try to allocate resource for tasks in subJob`); only the `allocate.go:<line>` in the klog header differs. | P3a | yes | none |
| 4 | `Search options of the allocate action changed` (V(3)) is **not** logged with every switch off: the options equal the zero value the action starts with. The record's "one more key in one V(3) line" (§6.8 N1) describes the line as it appears once any switch is set. | P2–P5 | imprecise | none |
| 5 | Messages, conditions, events, placements, plugin calls, cache records: no difference found by reading; the per-phase differentials claim byte equality phase by phase. | all | yes | — |

### 3.2 What code outside the tree can see (exported API)

| # | Difference | Phase | Recorded | Concern |
| --- | --- | --- | --- | --- |
| 6 | `allocate.FilterGradientsByMinResource` changes its **signature**: `(ssn, gradients, minResource, allocatedHyperNode)` becomes `(gradients, minResource, allocatedHyperNode, nodesOf func(string) []*api.NodeInfo)` (`allocate.go:1772`). The only unconditional source break of the stack. | P7a | in the commit message of `4df427abe` and the implementer report; **not** in the record, the guide or the draft | low: nothing in the tree calls it but `allocate`; an out-of-tree action that copied the call does not compile. Say it in the description of pull request 7 |
| 7 | `network-topology-aware`'s `HyperNodeOrderFn` scores a HyperNode by the nodes it is passed when they are fewer than the HyperNode has (`network_topology_aware.go:427-438`). In the tree every caller passes all nodes while the switches are off. | P7a | yes (§8, "第三方的 `HyperNodeOrderFn`") | low: an out-of-tree action that calls `ssn.HyperNodeOrderMapFn` with a subset gets another score, with no switch |
| 8 | `framework.Session`: eight new methods — `MarkJobUncacheable` (`session_rejections.go:218`), `AddSubJobMinTasksFn` (`session_plugins.go:231`), `SubJobPlacementLowerBound` (`:537`), `AddJobNodeFilterFn` (`:111`), `JobNodeFilterEnabled` (`:1087`), `JobNodeFilterFn` (`:1116`), `AddPodMetadataKeysFn` (`:238`), `PodMetadataKeysRead` (`:585`). Three new private maps, two of them allocated in every `openSession`. | P3b, P4, P7b, P9b | per phase | additive |
| 9 | `api`: three function types (`types.go:337`, `:350`, `:387`); `JobInfo.SearchSummary` (`job_info.go:470`, copied by `Clone`, +16 bytes per job) and `JobInfo.FitErrorForTasks` (`:951`); `FormatJobSchedulingDimensions` and `SearchSummaryPrefix` (`unschedule_info.go:75`, `:45`); `HyperNodeGradientStats.NodeFilter` with `HyperNodeNodeFilterStats`, its constructor and two methods (`:109-153`); `HyperNodeIndex.HasOverlappingNodes` (`hyper_node_index.go:121`). | P4, P7b, P9b, P5 | per phase | additive. `JobInfo.FitError()` returns the same text as before while `SearchSummary` is empty, which it is with the switch off |
| 10 | `conf`: seven key constants. `metrics`: three `Register*` functions, `HyperNodeSearchDecision`, 13 label constants. `util.PriorityQueue.All` (`priority_queue.go:75`). `allocate.Recorder`: four methods. `grouptopologyaffinity.UsableRegionEnable`. | all | per phase | additive |
| 11 | Ten built-in plugins register a `PodMetadataKeysFn` and `gang` a `SubJobMinTasksFn` at every session open. Nothing asks them while the switches are off. | P4, P9b | yes | none |

### 3.3 What only a profiler can see

| # | Difference | Where |
| --- | --- | --- |
| 12 | Per job that is searched: one deferred closure (`allocate.go:628`), one node view (`:513`), nil-receiver calls of the decision record and of the retry notes. | `allocateForJob` |
| 13 | Per search of a SubGroup in a candidate: `defer search.end()` on a nil receiver (`:933`), a method value for the task ids that is never called (`:931`), the view lookups. No allocation that I can see escaping; the per-phase allocation counts (within 0.1 %) agree. | `allocateForSubJob` |
| 14 | Per trial of a SubGroup: `noteTrial` writes one bool of the action (`:1105`). | `trySubJobInHyperNode` |
| 15 | Per job that fails with rejections: one empty set (`fit_bound.go:218`). | `withLeftOut` |
| 16 | Structs: `jobTrial` +1 slice +2 bools (returned by value per trial of a job); `SubJobWorksheet` +1 pointer (cloned per trial); `JobInfo` +1 string; `HyperNodeGradientStats` +1 pointer; `Recorder` +1 map; `Action` grows by the options and six fields. | — |
| 17 | The check of the total resources adds up `RealNodesList` instead of looking the names of `RealNodesSet` up in `ssn.Nodes`. Both are built together from the same snapshot (`util.GetRealNodesByHyperNode`), so they hold the same nodes. | `allocate.go:1822-1833` |
| 18 | `group-topology-affinity` stores `false` into a process-wide atomic at every session open (`:317`); `reconcileUnschedulableCache` looks every job up in a nil set. | plugins, framework |
| 19 | Order of anything: nothing. In the search of a SubGroup that tries all, the worksheet is taken over before the placement is updated instead of after (`4468e8887`, the refactor commit at the head of P3b); neither reads the other. | `allocate.go:1008-1009` |

**Is anything here a compatibility concern?** For operators' dashboards: no; item 1 adds a series, nothing existing
changes its name, labels, type or value with the switches off. For out-of-tree plugins: items 6 and 7 only, both in
P7a, the branch that is announced as a refactor (S5). Everything else is additive.

## 4. Each branch as a pull request of its own

### 4.1 Table

Sizes are `git diff --numstat <previous tip>..<tip>`: production Go / test Go / documentation, added and removed.
"Alone" asks whether the tip can be understood, used and merged without a later branch. The gate logs show the
`allocate` package passing at every single commit from P4 on (`evidence/p4/gates.log` …
`evidence/p10/gates-coordinator-p9-p5-final.log`); for P1–P3b only runs at branch tips are recorded.

| PR | Branch tip | Commits | Production | Tests | Docs | Alone | What I would change before proposing it |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 1 | P1 `9723e8291` | 2 | — | +994 | — | yes | Shape the tables of `hypernode_search_test.go` for a second dimension now, so that 4, 5, 6 and 13 add rows instead of reshaping them (N8). |
| 2 | P2 `b2b68d08e` | 2 | +230 / −2 | +781 / −6 | +36 | yes | — |
| 3 | P3a `fa79214a6` | 3 | +181 / −85 | — | — | yes; a pure move by the record's proof (132 variants byte for byte) and by my reading of the four extracted functions | — |
| 4 | P3b `c17f6bf96` | 4 | +657 / −40 | +1,643 / −72 | +49 | yes | Large for one review but hard to cut: the rank of SubGroups, the rank of jobs without SubGroups and the restored diagnosis share `trialDiagnosis`. Say in the notes what S7 asks for. |
| 5 | P4 `6cbb5f4c3` | 5 | +575 / −8 | +2,016 / −130 | +65 | yes | Could be two: `4df7c9b89` (the extension point and the declaration of `gang`, 77 production lines) first, the bound after it. Decide about `afaabbcc3` (N3). |
| 6 | P6 `c9478ca04` | 3 | +258 / −37 | +1,653 / −146 | +88 / −1 | yes | S1. This is the one branch whose last fix no reviewer saw. |
| 7 | P7a `a1b7a5ac8` | 2 | +175 / −40 | +350 / −36 | — | `4df427abe` yes; `a1b7a5ac8` no: nothing reaches its new branch before P7b | Move `a1b7a5ac8` to P7b; name the signature change (S5). |
| 8 | P7b `9eeffa322` | 6 | +709 / −28 | +2,699 / −64 | +102 / −2 | yes | Too large, and it mixes an uncontentious mechanism with the one change of meaning in the stack. Split: (a) `bf81fb2cc`, `fccd1ad2e`, `0fe0e2655` — `JobNodeFilterFn`, the narrowing in the view, the summary, with a test plugin as the only filter; (b) `0be9c637c`, `20b836371`, `9eeffa322` — the usable region of `group-topology-affinity`, which needs the approval the draft asks for. Remove the two wrappers (S3). |
| 9 | P8 `1a520955f` | 2 | +116 / −45 | +713 / −10 | +59 / −6 | yes | — |
| 10 | P9a `188a426f9` | 5 | +818 / −7 | +3,050 / −8 | +109 | compiles and passes alone; by the record not to be merged alone; carries the `kinds` placeholder | S6. |
| 11 | P9c `c3bef561a` | 3 | +368 / −22 | +587 / −81 | +37 / −18 | needs 10 | S6. |
| 12 | P9b `e39182339` | 5 | +691 / −46 | +1,781 / −44 | +88 / −33 | needs 10 and 11 | S6: the declaration API (`8234bd8ba`, `26f8aea49`) can go first on its own. N9. |
| 13 | P5 `a3f12ac8e` | 5 | +1,569 / −17 | +3,155 / −91 | +208 | needs 4; written against all twelve (N6) | The largest. Split along its three outputs: (a) `7f3143871` + the record with log lines and metrics, which changes no object in the cluster; (b) `ef59ccab1` + the `Search:` part of the PodGroup message, which is the contentious part (writes of PodGroups, R1/W1). S2. |

Whole stack: 65 files, +25,747 / −262; production +6,116 / −146, tests +18,848 / −114, documentation +783 / −2 (the
numstat of the range).

### 4.2 The 22 commit subjects over 70 characters (M1)

`18e559a56` 76, `df29ae789` 71, `4df7c9b89` 72, `eacc9073f` 73, `0f36d2b09` 71, `a1b7a5ac8` 72, `0be9c637c` 78,
`20b836371` 74, `0fe0e2655` 79, `cf34ecbff` 82, `85d3e7223` 98, `d52e23894` 88, `e537c05e4` 83, `f3d8a5eee` 95,
`bf6fe65b5` 94, `c3bef561a` 76, `8234bd8ba` 82, `26f8aea49` 84, `4ee3b19bf` 95, `7f3143871` 72, `13876c40b` 72,
`37972af8d` 80.

### 4.3 What I looked for in every branch and did not find

No `TODO`, `FIXME`, `XXX` or `HACK` in added lines; no debugging log line (the 47 added `klog` calls are the
documented ones, 3.1 and section 5); no environment-variable switch; no hand-edited generated file; no file without
the licence header; no name of the task, the workspace, a host, a path or a person in code, tests, documentation or
commit messages. Test helpers in production code: S2, S3, N5. Code for a tool outside the repository: S4.

## 5. Consistency across the stack

### 5.1 Names

| Concept | How it is called | Proposal |
| --- | --- | --- |
| A candidate that is not tried because its resources cannot hold the unit | P4, in code, log and guide: "left out" (`Leave out hyperNode whose resources cannot hold ...`, `leftOut`, `ruledOutByResources`). P5, in the summary, the logs and the guide: verdict `skipped by resources`. P5's metric: `volcano_hypernode_search_candidates_left_out`. P9c: `capacity_short`, `count_short`, and "skipped by resources" in the retry line of P5's log. | One user-facing term. Rename the metric to `hypernode_search_candidates_skipped_by_resources`, or the verdict to `left out by resources`; say once in the notes on `hyperNodeFitBoundEnable` that a HyperNode that is left out is what the summary counts as `skipped by resources`. |
| How a search ended | Metric label `result` = `placed` / `not_found` / `no_placement`. Summary: `no placement found` / `no placement exists`. | `no_placement_found` / `no_placement_exists`, so that the label can be read against the message. |
| The unit below a job | Config key of P6: `subGroupJobRankVerifyEnable`. Config key of P9a: `subJobOrderRetryEnable`. Metric names: `subjob_order_retry_*`, label `unit="subjob"`. Label values of the same metric: `front_subgroup_unplaced`, `promoted_subgroup_blocked_again`. Help texts, guide, API: SubGroup. Upstream configuration: `enabledSubJobReady`. | Keep "SubGroup" in prose and "subJob" in identifiers, as upstream does, and make the label values follow the metric name (`front_subjob_unplaced`, `promoted_subjob_blocked_again`). The key of P6 means "jobs with SubGroups", which is another thing than a SubJob; if it stays, say so where the two keys meet in the guide. |
| The candidates of one tier | Upstream code: "gradient". This stack in code and comments: "layer" (`unfitLayers`, `layerVerdicts`, `closeJobLayer`). Documentation and summary: "tier". | Fine for readers of the documentation. In code, one sentence in `rank_verify.go` that a layer is one gradient. |
| Removed before ranking | P7b/P8 summary: `<n> excluded by <reason>`, `<n> partly excluded by <reason>`. P5: "removed before the candidates were ranked", log key `removedBeforeRanking`, steps `container rules` / `no usable node` / `queue node filter` / `total resources`. Upstream summary: `<n> networkTopology`, `<n> minResource`. | Consistent within each output. The log names of P5 (`container rules`) appear nowhere else; the guide should list them once next to the summary labels they correspond to. |
| A trial | "trial" everywhere; `docs/design/group-topology-affinity.md` (P7b) says "dry-run" ("A candidate without usable Nodes is removed before any dry-run"). | "trial", or the draft's sentence that other documents call it a dry run. |
| Option fields and log keys | `deterministicTieBreak`, `rankVerify`, `fitBound`, `subGroupJobRank`, `queueNodeFilter`, `orderRetry`, `decisionRecord`; the keys of the V(3) line are the argument names without `Enable`. | Consistent. |
| The warning for an ignored argument | Same text for both arguments in the log. In the guide: "logs a warning when it starts with such a configuration and each time the configuration changes to it, not in every session" (P6) and "logs a warning when the configuration begins to ask for it alone" (P5). | One sentence for both. |
| The eighth key | The seven allocate arguments are in the table of "Action Arguments"; `antiaffinity.usable-region.enable` is mentioned once in a note on another argument (guide `:365`). | One line under the table that points to the plugin argument and its two documents. |

### 5.2 User guide (`docs/user-guide/how_to_configure_scheduler.md`): sentences to correct

The table and the notes read as one document; I found no note of an earlier phase that a later phase made false,
and the three places that speak about a stable message (the table row and the notes on
`hyperNodeDecisionRecordEnable`, `docs/design/scheduling-reason.md`) say the same after P5's correction. What is
left:

1. `:432-433` (P9c; listed by the P9 reviewer, deferred): "So is a job that has no network topology and of which
   preemption nominated a SubGroup to nodes outside the candidate". The code asks for no **hard** topology of the
   job and of the SubGroup and no required PodGroup anti-affinity (`order_retry_prechecks.go:110-117`); a job with a
   soft topology is in the class. And "tried again in every candidate" is too wide for it: a candidate with the same
   usable nodes as one before it is still left out (`:160-170`, before the exemption at `:175-183`).
2. `:444-445` (P9b; deferred): "which for pods of one priority follows the number at the end of their names". Where
   the number is equal or absent, the creation time and the UID decide.
3. `:468-472` (P9b; deferred): "is placed only with three of the SubGroups of 2 CPUs first". That holds for the nodes
   the pods choose among two that score the same; the fixture says so, the guide does not.
4. `:483-484` (P9b; deferred): "a plugin that only orders jobs, SubGroups or pods, also by a label of the pods,
   changes no kind". It changes no kind by what it declares; the order it gives the pods is part of the kind.
5. `:442-445` (P9b): the list "the same requests, role, priority, node selector, node affinity, tolerations, host
   ports, images and volumes" reads as complete. The kind also compares host networking, scheduling gates, the
   scheduler name, whether the pod is preemptable, its revocable zone, its NUMA policy and the queue allocation gate
   (`order_retry_kinds.go:311-337`). Add "among others", or the rest.
6. Notes on `subGroupJobRankVerifyEnable`: "A job that is placed without the argument is placed with it, given the
   same state of the cluster when the job is searched" needs the condition of S1 for a job that can only wait, unless
   S1 is fixed in code.
7. Notes on `hyperNodeRankVerifyEnable` and `subGroupJobRankVerifyEnable`: add what S7 asks for (samples of
   `e2e_job_scheduling_latency_milliseconds`).
8. Notes on `hyperNodeDecisionRecordEnable`, `:716-718`: "The record of a session holds the last search of each job
   and is dropped when the next session begins" describes the map of S2; remove it with the map.
9. Notes on `subJobOrderRetryEnable`: the guarantee for one class of jobs (`:495-503`) and the two ways in which
   kinds lose placements (`:460-474`) stand next to each other without saying how they relate. They do not
   contradict: both losses need pods of different sizes, which the class excludes, and
   `TestAllocateOrderRetryOfEqualSubGroups` places the class with kinds. Half a sentence ("also with kinds") settles
   it for the reader.

Other documents:

10. `docs/design/scheduling-reason.md` tells for `hyperNodeFitBoundEnable` when a task is `Schedulable` and for
    `hyperNodeDecisionRecordEnable` what the part `Search:` is. Four more arguments change when a task is
    `Schedulable` and are only in the guide: `hyperNodeRankVerifyEnable` and `subGroupJobRankVerifyEnable` (a pod
    that is left over of a job that is placed or waits), `antiaffinity.usable-region.enable` (`Unschedulable` becomes
    `Schedulable`), `hyperNodeQueueNodeFilterEnable` (`Schedulable` becomes `Unschedulable`). One bullet that names
    them and points to the guide makes the document complete; so does a line on the summary labels
    `excluded by` / `partly excluded by`.
11. `docs/design/metrics.md`: the seven new metrics are there and agree with the code, including that the trials of
    a job count the second trial of a waiting candidate and the trials of the retry. Missing: S7.
12. `docs/design/unschedulable-job-cache.md`: N7.

### 5.3 Draft of the design document (`docs-draft/hypernode-filter-rank-verify.md`): sentences that are not true of `a3f12ac8e`

I compared every section with the code. The sections on the stages, the fit bound, the retry, the kinds, the cache
and the decision record agree with it. Not true, or true only with a condition:

1. `:17` "Every step is behind an argument that is off by default" and `:80` "Each step has its own argument". Steps
   3 and 7 have none. Step 7 changes an exported signature and what `network-topology-aware` returns for a subset of
   nodes with no argument (3.2, items 6 and 7). Say "every change of behaviour".
2. `:125`, table of the node view: "`verifyNodes` | The trial ...; nominated nodes". The nodes a SubGroup was
   nominated to **with a HyperNode** are checked against `rankNodes` of that HyperNode (`allocate.go:1240`), so the
   node filter of the queue is asked about them only with `hyperNodeQueueNodeFilterEnable`; the guide says this
   correctly in its notes on that argument. Only the nominated node of a pod inside a trial is checked against
   `verifyNodes` (`:1479-1491`), which is what `:183` describes. The same imprecision is in `node_view.go:41-42` and
   in the message of `4df427abe`.
3. `:201` "the candidates in which it could wait are tried again in rank order and the first is kept". The first
   **whose second trial works** is kept; when none does, the tier has failed (S1).
4. `:316` "What is kept ...": S2.
5. `:343` "With an argument off, the step it guards is not reached." True, and incomplete as a statement about
   compatibility: add the list of section 3 (one exported counter is mentioned further down; the signature change
   and the new API are not).
6. `:390` "The search keeps no state between sessions except the tie rounds." Also kept on the action or in the
   process: the two flags that decide whether a warning is repeated, the last effective options (for the V(3) line),
   `irregularTopologyReported` of the plugin, the decision record of the last session until the next one begins, and
   the metrics. None of it affects a placement. Say "no state that affects a placement".
7. `:525` "a stack of branches that can be reviewed as independent pull requests" against `:543` "Pull requests 10 to
   12 belong together"; and 13 depends on every one before it (N6). Say "one by one, in the order of the stack".
8. `:533`-`:541`, Rollout table: `scheduling-reason.md` is first changed by pull request 5 (`6cbb5f4c3`) and
   `metrics.md` by 10 and 11 (`85d3e7223`, `f3d8a5eee`); the table names them only for 13. Row 7 says "no behaviour
   change" for a branch whose second commit is a `feat` (S5).
9. `:441`, `:520`: the two HTML comments (N11).

Sentences I checked and found true, because a wrong one would matter: the eight end reasons and when each is
reported; D = Σ(1 + ⌈log₂ m⌉) (`order_retry.go:361-367`); the four places that mark a job uncacheable
(`rank_verify.go:563`, `fit_bound.go:164`, `node_view.go:177`, `order_retry.go:751`); 16 sizes, 8 tiers, 512 bytes,
16 rows, 256 candidates; the ten plugins that declare and the seven that do not (`plugins/pod_metadata_keys_test.go`);
the texts of all log lines in the Observability table; the unit of the tie key at each of the three levels; `rankable`
(negative infinity and NaN fall back, `rank_verify.go:325`).

### 5.4 Upstream-readiness risks

**Rules of the repository that the pull requests will meet** (`CONTRIBUTING.md:133-157`, `.github/PULL_REQUEST_TEMPLATE.md`):

- "Disclose the use of AI tools in the issue or in the PR's 'Special notes for your reviewer' section." The
  `Co-authored-by: Copilot` trailer on every commit discloses it per commit; the description has to as well.
- "Large AI-generated PRs and AI-generated commit messages are discouraged." Six commit messages are longer than
  80 lines (`e537c05e4` 138, `87fac723b` 123, `df29ae789` 109, `bf6fe65b5` 102, `4ee3b19bf` 99, `37972af8d` 84), and
  five more are longer than 50 (`fccd1ad2e` 66, `eacc9073f` 63, `cf34ecbff` 60, `0be9c637c` 55, `20b836371` 52).
  They are accurate as far as I compared them with the code, and they read as generated documentation. I would
  move the behaviour tables into the pull request descriptions and the guide, and keep in the commits what changed
  and why. This is a judgement of the user, who signs the commits.
- "For an AI-assisted PR, review every change and run the appropriate tests before submission. Do not leave the
  first code review to the maintainers", and "Do not rely on AI tools when responding to review comments". The
  author has to be able to explain 6,116 lines of production code in person.
- The template's first comment has a second item addressed to AI agents (a rhyme, and the prompt that generated the
  pull request). I report it and did nothing with it; whether and how to answer it is the user's decision.
- "A bug-fix PR should link to an issue that includes the required evidence": relevant if `afaabbcc3` or the Recorder
  defect are proposed as fixes (N3).

**Size.** Five pull requests are beyond what one reviewer reads in a sitting: 13 (4.9k lines), 10 (4.0k), 8 (3.5k),
5 (2.7k) and 4 (2.3k); splits are in 4.1. Three quarters of the stack are tests (18.8k of 25.7k lines); the rows
that were added to kill mutants of the task's mutation tool should be looked at again for whether they assert
something a user could observe.

**Public API**, and whether each addition is justified:

| Addition | Phase | Justified | What will be asked |
| --- | --- | --- | --- |
| `Session.MarkJobUncacheable` | P3b | yes: a search that stops early cannot feed the cache what it needs | Why an action, and not the cache, decides. Small. |
| `SubJobMinTasksFn`, `AddSubJobMinTasksFn`, `SubJobPlacementLowerBound` | P4 | yes: without it the fit bound has to assume `gang` (the proposal analysis showed 2/4 becoming 0/4) | An extension point with one declarer and a rule of composition (largest declaration of the ready functions, first voting tier of the pipelined ones, smaller of the two, at least 1) that every author of a readiness plugin has to understand. |
| `JobNodeFilterFn`, `AddJobNodeFilterFn`, `JobNodeFilterEnabled`, `Session.JobNodeFilterFn` | P7b | yes for the goal (a rule about nodes that is not a container) | One declarer. It is enabled by `enabledHyperNodeGradient` of the plugin, not by a flag of its own. Asked once per search about all nodes: the contract forbids an answer that depends on the other nodes. Only `allocate` asks. |
| `PodMetadataKeysFn`, `AddPodMetadataKeysFn`, `PodMetadataKeysRead` | P9b | needed by kinds; the most contentious of the three | Ten plugins must keep a declaration true for ever (N9); seven built-in ones do not declare, `deviceshare` among them, so the feature is off where network topology is most used; every out-of-tree plugin that decides switches it off silently. The draft says the audit of `deviceshare` comes first; I agree, and would not propose 12 before it. |
| `JobInfo.SearchSummary`, `FitErrorForTasks`, `FormatJobSchedulingDimensions`, `SearchSummaryPrefix` | P5 | yes | `FitError()` changes what it returns for every caller once the argument is set. |
| `HyperNodeGradientStats.NodeFilter`, `HyperNodeNodeFilterStats` (+3) | P7b | yes | — |
| `HyperNodeIndex.HasOverlappingNodes`, `PriorityQueue.All` | P7b, P4 | yes, trivial | `All` returns "no particular order" from a priority queue; a reviewer may prefer a method that says so in its name. |
| `Recorder.SaveJobPlacement`, `ClearSubJobDecisions`, `SnapshotSubJobDecisions`, `RestoreSubJobDecisions` | P7b, P9a | yes; exported only because `Recorder` is | They work around the Recorder defect that the record lists; a reviewer will ask to fix the defect instead. |

**Eight configuration keys.** Two of them depend on a third, one is a plugin argument, and the documentation of the
seven allocate arguments is 617 lines. The question "why not one feature gate, or fewer switches" is certain; the
draft leaves it open. A table of which combinations the author recommends (for example: 2+4+5+6 together) would
answer most of it.

**Accepted behaviour that will be contested**, in the order I expect: the usable region changes what
`docs/design/group-topology-affinity.md` states today; pods go from `Schedulable` to `Unschedulable` (fit bound,
queue node filter) where an autoscaler reads the reason; a PodGroup that is created again under the same name lands
in the same rack with the tie key; the retry keeps a trial in which the job only waits; kinds lose 19 % of what the
retry places where kinds are common; the summary rewrites PodGroups in a cluster that does not change; P6 moves
about 5 % of the placed jobs to another HyperNode of the tier; `<cluster-top-hypernode>` in an annotation.

**Overlap.** The record lists the open upstream pull requests that touch the same loop (#5811 above all). I did not
check their state today.

## 6. Test hygiene over the stack

### 6.1 Runtime of `go test ./pkg/scheduler/actions/allocate/` (from the logs; not measured by me)

| Tree | Plain | `-race` | Source |
| --- | --- | --- | --- |
| `2006640ed` (upstream) | 33.3 s | — | `subagents/behavior-regression-analysis/logs/suite-base-unmodified.log` |
| P1 `9723e8291` | — | 36 s (`-shuffle`) | record §7.1 |
| P3b | — | 45.1 s | `evidence/p3b/gates.log` |
| P4 `6cbb5f4c3` | 37.5–39.0 s | 47.6–48.9 s | `evidence/p4/gates.log` |
| P6 `c9478ca04` | 39.6 s | 50.2–50.5 s | `evidence/p6/gates-coordinator.log` |
| P8 `1a520955f` | 40.3 s | 53.3–53.9 s | `evidence/p7-p8/gates-coordinator.log` |
| P9a, before and after `e537c05e4` | 40.6 s → 47.0 s | 88.9–89.3 s at the tip | `evidence/p9/gates-p9a.log` |
| P9b `e39182339` | 47.3 s | 87.8–89.4 s | `evidence/p9b/gates-p9b.log` |
| P5, before and after `37972af8d` | 47.9 s → 50.7 s | 104.9–106.9 s at the tip | `evidence/p5/gates-p5.log`, `evidence/p10/gates-coordinator-p9-p5-final.log` |

The stack adds about **17 s (+52 %)** to the plain run and about **70 s (the `-race` run is 2.9 times that of P1)**.
Two commits carry most of it: `e537c05e4` (retry) +6.5 s plain and about +35 s under `-race`; `37972af8d` (decision
record) +2.8 s plain and about +17 s under `-race`. Everything from P1 to P8 together is about 7 s plain.

The logs have no per-test times for the tests of the repository, so which tests carry it is **inferred** from their
shape; E6 measures it. The new tests hardly wait (two tests call `CheckBind`, 300 ms per row), so the time is
sessions, and under `-race` logging:

- `order_retry_test.go` loops over three searches (`retryTestSearches`, `:259-272`) in 15 places, runs each session
  twice, without and with the argument, and collects the log at verbosity 4 in 8 places to read the end reason
  (S9). A session at V(4) formats every line of the search into a buffer. In `TestAllocateOrderRetry` (`:533`) the
  expectation of a row is the same under all three searches, so the matrix triples the sessions to show one
  property, that the retry does not depend on the search. Candidates for trimming: the three searches for a few
  rows that are chosen for it, one search for the others; end reasons from the counter instead of the log.
- Three tests of the decision record run 20 sessions per variant (`decision_record_sessions_test.go:236`, `:497`;
  `decision_record_test.go:1192`), two of them to pin the numbers that the record quotes (1 → 11 and 1 → 13
  writes). Three or four sessions show the same alternation; the exact counts of 20 are evidence for the task
  folder rather than a contract of the repository.
- `TestAllocateOrderRetryOfBenchmarkWorkloads` and `TestAllocateWithHyperNodeSearch` run the benchmark fixtures as
  tests; cheap, keep.

### 6.2 Duplicates, pins and flaky patterns

- **Shared well.** The topology fixture of P1 (`rackTree`, `newRackTree`) is used 116 times in 14 files, and
  `searchFixture`, `searchCallbacks` and `describeSearchResult` are reused by every later phase. This is the opposite
  of a duplicate and worth saying.
- **Duplicated.** The klog capture, three times (S9). The status recorder for sessions in a row, twice, with two
  models of the API server (S10).
- **Pins that will hurt a later refactor.** (a) Log text: 21 call sites read results from log lines (S9). (b) The
  private map `decisions.jobs` (S2). (c) Counts of plugin calls (`searchCallbackCounts` in `TestAllocateForJobCallbacks`,
  `TestAllocateRankVerifySubGroupJobCallbacks`, `TestAllocateOrderRetryCallbacks`,
  `TestAllocateQueueNodeFilterCallCounts`, `failedTaskAttempts` of the benchmark): intended, since "plugins see the
  same calls, fewer of them" is a goal of the design, but any change of how often a predicate is asked fails about
  ten tests at once; say in the test comments that the counts are the contract. (d) The characterization tables of
  P1, reshaped four times (N8). (e) `fitTestTasksKeeping` (N2).
- **Flaky patterns.** Time: none new except the two `CheckBind(0)` rows, which wait 300 ms on the binder channel
  (upstream helper; the record has the one failure seen under load). Map order: I found no assertion on it; the
  reasons of a HyperNode and the summaries are sorted in production (`node_view.go:173-175`, `unschedule_info.go:352-361`).
  Randomness: the tests that sample ties assert "more than one outcome in `tieTestSamples` samples", which fails
  with negligible probability and is explained in a comment. Ports: none. Process-wide state: klog output and
  verbosity (S9), the plugin builders in `TestPodMetadataKeysOfPlugins` (restored in a cleanup), the feature gate in
  the two DRA tests (through `featuregatetesting`), `irregularTopologyReported` (N4). None of them is safe with
  `t.Parallel()`, and no test of the stack uses it.

## 7. Spot-checks of the record against the code

Chosen for what a wrong claim would cost. "Confirmed" means the code I read does what the claim says.

| # | Claim (`PROPOSAL_COMMIT.md`) | Result | Evidence |
| --- | --- | --- | --- |
| 1 | §9: every commit has the sign-off and the Copilot co-author line; nothing is pushed | **Confirmed** | 47 of 47; `git branch -r --contains` is empty for the first and the last commit. Local tags remain (S13). |
| 2 | §5.1 A1: the new options are reset as a whole before they are read, so a removed key returns to its default | **Confirmed** | `allocate.go:210` |
| 3 | §3.2, §5.1: an illegal combination counts as off and is warned about when the effective combination changes | **Confirmed** | `allocate.go:219-227`, `:234-242`; same code for both, the option is cleared before any reader |
| 4 | §6.8 N1: with the switch off two things are new, one more key in a V(3) line and one counter exported with 0 | **Confirmed in part** | The counter: yes (`metrics.go:204`). The V(3) line is not logged at all while every switch is off (3.1, item 4). The list is not the whole off path: the V(3) line of §6.7 A6 and the API of 3.2 belong to it. |
| 5 | §6.9: with the switch off, P5 exports no new metric | **Confirmed** | `metrics/hypernode_search.go:119-147`: all five are vectors, looked up at the first recorded search |
| 6 | §6.5: a HyperNode that the fit bound leaves out is recorded only when the search ends without placing the job; a job that is placed while one was left out is uncacheable | **Confirmed** | `fit_bound.go:113-115`, `:162-166`, `:213-225`; `allocate.go:662`, `:736`, `:745`, `:749` |
| 7 | §6.7 A4, N1: a nomination that places only some tasks is given up, and the record is completed, only when the view narrowed the HyperNodes of this job | **Confirmed** | `allocate.go:1276`; `fit_bound.go:191` |
| 8 | §6.8: a job without SubGroup policy pays nothing for the retry | **Confirmed** | `allocate.go:757-759`; the notes are `nil`, `order_retry.go:670` returns at once, `tryJobInHyperNode` notes nothing |
| 9 | §6.9 M1/S7: only a task with resource requests that is `Allocated` or `Pipelined` hides the summary | **Confirmed** | `api/job_info.go:933-945` |
| 10 | §6.6 #5: "`TestParseArgs` 替换全局 klog 输出" is left as it is because it is "上游既有的写法" | **Not confirmed** | No test at `2006640ed` calls `klog.SetOutput`; `fccd1ad2e` and `87fac723b` introduce it, and it now exists in three packages (S9). |
| 11 | §5.1 A16: the structures of the prototype that are not to be carried over include "只供测试的字段"; adopted | **Not confirmed for P5** | `decision_record.go:623`, `:683` (S2) |
| 12 | §5.3 B8: the change of the samples of the latency histogram is written "进各阶段的可见变化和 `docs/design/metrics.md` 的说明" | **Not confirmed for P3b and P6** | Only the notes on `hyperNodeFitBoundEnable` mention the three metrics; `docs/design/metrics.md` does not (S7). |

Two dispositions that the record defers to P10 and that are still open at `a3f12ac8e`, so that they are not lost:
the entry of the benchmark for options inside the repository (§6.5 #6; S4) and the five loose sentences of the guide
(§6.8; 5.2, items 1 to 4).

## 8. Experiments I ask the coordinator to run

Each within the host limits of the workspace `AGENTS.md` (one at a time, `GOFLAGS=-p=4`, `GOMAXPROCS=8`, under
`systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0`). In the order of what they would change in this report.

**E1 — S1, the second trial of a waiting candidate.** A test in package `allocate` at `a3f12ac8e`, not to be
committed as it is (it samples):

- Fixture, with the helpers of `order_retry_test.go` (`secondRackInUseFixture` at `:295` is the model):
  `newRackTree([]int{2, 2}, 1, ...)` with 4 CPUs per node; `tree.labelRack(zone, 0, pool a)` for the first rack of
  both zones; `searchTestTerminating(node, 4)` on all four nodes, so that every node has nothing idle and everything
  releasing; the job of `contentionFixture` with pods of 4 CPUs (`x` without a pool, `y` of pool `a`, `x` handled
  first by its match index), `minMember: 2`, both SubGroups needed, a hard topology at the tier of the racks for
  the SubGroups and at the tier of the zones for the job, and `minResources` of 8 CPUs (as the controllers set it,
  so that no rack is a candidate of the job).
- Run 400 sessions, each on a new fixture and a new action, for three configurations and **without**
  `deterministicTieBreakEnable`: (a) no argument, (b) `hyperNodeRankVerifyEnable`, (c) `hyperNodeRankVerifyEnable` +
  `subGroupJobRankVerifyEnable`. Count the sessions that end with both tasks `Pipelined`.
- **Confirms S1** when (a) and (b) are near 300 of 400 (3/4) and (c) is near 225 (9/16). **Refutes it** when the
  three agree; then the tie between the two racks is not random for `x` in this fixture and I misread it. Without
  the hard topology of the job at the tier of the zones the job goes on to the cluster as a whole when both zones
  fail; the expectations are then 7/8 against 25/32 for "waits anywhere", and 3/4 against 9/16 for "waits inside one
  zone", which is the sentence of the guide about the tier.
- In the same run, for the sessions of (c) that end pipelined, assert that
  `action.recorder.subJobDecisions[jobID]` of the selected zone names exactly the SubGroups that are placed (the
  second point of S1).

**E2 — the two ends of the off path.** Every per-phase proof compares a tip with its own base, with twelve
different generators; nobody compared `2006640ed` with `a3f12ac8e`. Run the probe file of the P3b regression review
(61 scenarios, 261 variants; it needs no option, so it compiles on both trees) with `go test -overlay` on
`2006640ed` and on `a3f12ac8e`, no argument set, and compare the SHA-256 of the two records. Add one test to the
probe that gathers `prometheus.DefaultGatherer` after a session and prints the sorted family names with a
`volcano_` prefix. **Expected:** the records are byte-identical and the only new family is
`volcano_subjob_order_retry_trials_total`. Anything else is an off-path difference that section 3 does not list.

**E3 — switches turned on and off on one action.** A test in package `allocate`:

```go
func TestAllocateSwitchesToggledOnOneAction(t *testing.T) {
	every := []string{
		conf.EnableDeterministicTieBreakKey, conf.EnableHyperNodeRankVerifyKey, conf.EnableHyperNodeFitBoundKey,
		conf.EnableSubGroupJobRankVerifyKey, conf.EnableHyperNodeQueueNodeFilterKey, conf.EnableSubJobOrderRetryKey,
		conf.EnableHyperNodeDecisionRecordKey,
	}
	alone := []string{conf.EnableSubGroupJobRankVerifyKey, conf.EnableHyperNodeDecisionRecordKey}
	steps := [][]string{nil, every, nil, alone, every, alone, nil}
	fixtures := map[string]func() searchFixture{ /* contentionFixture(2), oneRackShortFixture(...), a job that fits one
		of two racks with different scores, a job that fits nowhere; no fixture with tied candidates */ }
	for name, fixture := range fixtures {
		t.Run(name, func(t *testing.T) {
			logs := collectLogs(t, "0")
			shared := New()
			for i, keys := range steps {
				// run opens a session on a new fixture, executes the action, closes the session, and returns
				// describeSearchResult, describeSearchState, the FitError of every job and the cache records.
				got, want := run(t, shared, fixture(), keys), run(t, New(), fixture(), keys)
				warnings := strings.Count(logs.take(), "is ignored: it needs")
				assert.Equal(t, want, got, "step %d", i)
				assert.Nil(t, shared.view, "step %d", i)
				assert.Nil(t, shared.podKeys, "step %d", i)
				assert.Equal(t, slices.Contains(keys, conf.EnableHyperNodeRankVerifyKey), shared.decisions != nil, "step %d", i)
				assert.Equal(t, slices.Contains(keys, conf.EnableDeterministicTieBreakKey), shared.tieRounds != nil, "step %d", i)
				// the fresh action warns as well: two lines for it at every step that asks for the two alone
				wantWarnings := 0
				if len(keys) == len(alone) {
					wantWarnings = 2 + 2
				}
				assert.Equal(t, wantWarnings, warnings, "step %d", i)
			}
		})
	}
}
```

**Expected:** every step equal, the tie rounds gone after every step without the tie key (so that the second step
with every argument equals a fresh action at round 0), four warning lines at each of the two steps with the two
dependent arguments alone and none elsewhere. A difference is state that survives a change of the configuration.
If it passes, a three-step version of it is worth committing with P5: the stack has `TestParseArgs` for the options
and one test per phase for its own switch, and none for all of them on one action.

**E4 — every switch on, on random sessions.** With the generator of the P9 regression analysis
(`evidence/p9/regression-review/`), 20,000 single sessions with the seven allocate arguments and
`antiaffinity.usable-region.enable` on, in chunks of one process each. Check per session: (1) every placed task of a
unit with a hard topology lies in one HyperNode of at most its highest tier allowed; (2) no task on a node that
`usableNodes` of the plugin or the node filter of the queue leaves out; (3) for every job, Allocate events minus
Deallocate events equals its placed tasks; (4) no line `Decision record of ... is inconsistent`; (5) a job reports
`Search:` exactly when no HyperNode was found for it and none of its tasks with requests is `Allocated` or
`Pipelined`; (6) the same sessions with all arguments but `subJobOrderRetryEnable`: a job that is placed there is
placed on the same nodes here. **Expected:** no violation. The per-phase differentials each had the arguments of
their own phase and of some earlier ones on; the record does not show a run with all eight.

**E5 — cumulative cost of the off path.** `go test -run '^$' -bench
'BenchmarkAllocateWithHyperNodeSearch/(success/rack-jobs/racks=64/nodes=1024|failure/fragmented/racks=64/nodes=1024)'
-benchtime=5x -count=6 -benchmem ./pkg/scheduler/actions/allocate/` at `9723e8291` and at `a3f12ac8e`, alternating,
on a quiet host; `benchstat` on `allocs/op` and `B/op`. **Expected:** within the noise of two runs of one binary
(0.1 %). Twelve steps that are each "within noise" can add up; this is the one number that says they do not.

**E6 — where the test time goes.** `go test ./pkg/scheduler/actions/allocate/ -count=1 -json` at `2006640ed` and at
`a3f12ac8e`; list the top-level tests by elapsed time (`jq -r 'select(.Action=="pass" and .Test!=null and
(.Test|contains("/")|not)) | "\(.Elapsed)\t\(.Test)"' | sort -rn | head -30`); the same with `-race` at the tip.
**Expected by my reading:** the tests of `order_retry_test.go` that run three searches twice at verbosity 4, and the
20-session tests of the decision record, carry most of the 17 s. If so, trim as in 6.1; if not, the list says where.

**E7 — production symbols that only tests use.** `GOTOOLCHAIN=go1.26.11 golangci-lint run --tests=false
--enable-only unused ./pkg/scheduler/...` at `a3f12ac8e`. **Expected:** `hyperNodeGradientForJob` and
`hyperNodeGradientForSubJob` (S3). Anything else it lists is a test-only symbol I missed. It will not list
`decisionRecords.jobs`, which is written.

**E8 — the number for S7.** One session that places one job of two pods with a hard topology on four racks of equal
score: the increase of `volcano_e2e_job_scheduling_latency_milliseconds_count`, without an argument and with
`hyperNodeRankVerifyEnable`. **Expected:** 10 and 2 (each pod is allocated in four trials and once more, against
once). The measured numbers go into the two notes of the guide.

## 9. What this review does not cover

- I did not check the Kind evidence, the differentials, the mutation runs or the benchmarks of the record; I used
  their conclusions where I say so.
- I did not verify the numbers of the retry (19 % lost with kinds, D, the cost tables) or of the decision record
  (1 → 11 writes).
- S1 is a consequence I derived from the code; E1 decides it.
- I read the tests for their structure, not row by row; a wrong expectation in a row would have escaped me.
- I did not look at the state of the upstream repository after `2006640ed`, nor at the open pull requests the record
  names as overlapping.
- The design of task 004 (`final-design/README.md`) I used only through the record and the draft.

# Recheck of the fix round

**INCOMPLETE — interrupted by a pause of the task.** Scope was `git diff a3f12ac8e 6b61abbcc` (five commits, tip
`6b61abbcc`), by reading only; nothing was built or run. What follows is what I had established when the pause
came. **There is no verdict for `6b61abbcc`**: only the production diff of `rank_verify.go` (S1) was read, and not
to the end.

## Item by item

1. **S1 (`6e6377447`) — partly checked; nothing wrong found so far, one question open.** Read: the diff of
   `rank_verify.go` and `framework/statement.go` (`SaveOperations`, `RecoverOperations`, `Allocate`, `Pipeline`,
   `Discard`), `TaskInfo.Clone`, `JobInfo.UpdateTaskStatus`. Not read: the tests of the commit, the implementer's
   report.
   - checked: **the replay is confined to "no second run worked"**. `firstWaiting` is set only for the first waiting
     candidate; a second run that works returns before the replay is reached.
   - checked: **with `subGroupJobRankVerifyEnable` off the path is the old one**. `preferReady` is false, so nothing
     is remembered, the second loop has nothing to do, and `firstWaiting` stays nil.
   - checked: **a job that the replay leaves waiting does not enter the retry of P9**. `verifyRankedForJob` returns
     a statement, so `allocateForJob` returns before `retryWithOtherOrders`; the notes of the failed second runs are
     dropped with the local variable.
   - checked: **nothing is kept alive across jobs or sessions**. `firstWaiting` is a local of `verifyRankedForJob`;
     `SaveOperations` copies the tasks and holds no pointer into the discarded statements.
   - checked: **a replay can fail** (a node refuses the task, or an event handler returns an error). The statement
     is then discarded, an error is logged, and the tier is given up as before the fix.
   - checked, by reading: what the replay puts back — task status and node (the same operations in the same order),
     `JobFitErrors` and `NodesFitErrors`, `JobAllocatedHyperNode` of every task, the node in the pod, the nominations
     as the first trial left them, the SubGroup decisions of the Recorder, the worksheet of the first trial, the
     verdict `selected` with "waited" for the candidate, the job marked uncacheable. The HyperNode fields of the job
     and its SubGroups need nothing: every trial ends by restoring them from the snapshot.
   - checked: two things differ from what the first trial left, both as in the replay of the search that tries all,
     and neither looked harmful: the placed tasks are **copies** of the task objects (`SaveOperations` clones;
     `UpdateTaskStatus` puts the copy into the job), and the rejections recorded for the candidate are those of its
     failed second run, which the uncacheable mark makes irrelevant.
   - **not checked yet (I was in the middle of it):** whether replaying copies whose status is already `Allocated`
     or `Pipelined` leaves the task indexes of the **SubJob** consistent (`JobInfo.deleteTaskFromSubJob` is called
     with the copy, not with the task the job holds). The search that tries all has the same call, so I expect it
     to be sound, but I did not read `SubJobInfo.deleteTask`. This is the one place I would look at first.
   - not checked yet: the failure path in full (what a failed replay leaves on the tasks before
     `diagnosis.restoreJob`), the tie rounds, the two side effects the implementer names (V(4) `Save operations:`
     lines; the three Recorder methods of P9a as a fold dependency for P6), the new test rows, E1 before and after.
2. **S2 (`e66a358b3`) — not checked yet.** Including the question whether `tierVerdicts.removed` without a
   production reader is a new instance of S2.
3. **S3 (`1d13c8b54`) — not checked yet.**
4. **Docs commit (`a6a80b8cf`) against section 5.2 and S7 — not checked yet.**
5. **E3 as a committed test (`6b61abbcc`) — not checked yet.**
6. **Anything new that no finding asked for — not checked yet.**
7. **Commit subjects ≤ 70 characters, bodies ≤ 80 columns — partly checked.** The five subjects are 58 to 68
   characters by my count of the `git log` output. The bodies I did not measure; the one body I read (`6e6377447`)
   has no line that looked over 80.

## To resume

Start at the open question of item 1, then items 2 to 6 in order; a verdict sentence for `6b61abbcc` only after
that.
