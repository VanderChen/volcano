<!-- 子代理 p9-implementer-3 的报告，逐字保存。 -->

# P9b — SubGroups of the same kind in the retry: implementer report

> **State of this file (final, after the second pass of the code review and the behaviour/regression review): P9b tip
> `e39182339`, five commits on the P9c tip `c3bef561a` (P9a `188a426f9`, base `1a520955f`); gated, with forced-on
> suites, differentials and mutation rows rerun (§13.6). §0–§12 describe P9b at `2c3ac7a5c` (tag `review/015-p9b`),
> which is what the second pass read; what changed since is in §13 (second pass: F3, F4, the notes), §14 (behaviour
> and regression review: the second mechanism of the known limit, documentation D1, D4, D7, tests T5, T7) and §15 (a
> variant of the rule that was measured and is not adopted). Where a number or a statement of §0–§12 changed, §13 and
> §14 say so; the commit ids of §1 are those of `2c3ac7a5c`, the final list is in §13.7.**
> Running log, for whoever continues after an interruption: `evidence/p9b/progress.md` (it ends with the block
> "FINAL TIPS FOR THE COORDINATOR"). P9a and P9c are reported in `subagents/p9-implementer-report.md`.
> **The file names in §0–§12** (`gates-p9b.log`, `suite-forced-p9b-…`, `mutations-p9b.json`,
> `mutation-check-p9b.log`, `differential/on-off-p9b.txt`) **mean the files of that name in
> `evidence/p9b/before-second-pass/`** and `evidence/p9b/differential/before-second-pass/`; the files of these names
> directly under `evidence/p9b/` are those of the final tip (§13.6).

## 0. Summary

- Branch `feat/015-topology-filter-rank-verify-impl-p9b-subgroup-kinds`, stacked on the P9c tip `079edaa8e`
  (P9a `d942869d7`, base `1a520955f`). Nothing is pushed. **State at `2c3ac7a5c`: five commits, gated, with forced-on suites,
  the mutation list and the three differentials; complete.**
- What it adds to `subJobOrderRetryEnable` (no new switch): the declaration by which a plugin tells which labels and
  annotations of a pod it reads; **kinds** of SubGroups; **doubling**; **orders that differ only within kinds are
  tried once**; the end rule and the step bound D by kinds.
- What it achieves: the job that made P9a too expensive — *k* SubGroups of one policy, one rack short — makes **no
  trial** and costs what it costs with the argument off (128 SubGroups, ranked search: 43 s → 0.35 s). A job of two
  policies of 64 SubGroups costs 14 × instead of 128 × (4.5 s instead of 42.6 s). The design's T11 numbers hold: 3 and
  4 retries for 4 and 8 narrow SubGroups (P9a: 4 and 8).
- What it costs: **kinds lose placements**, as the design says (§12.1), in two ways (§14.1): orders that differ only
  within a kind are tried once, and doubling skips the sizes in between. In my random differential against P9c,
  nothing is lost in 3,200 scenarios whose SubGroups have pods of one size; with SubGroups of two pods of different
  sizes, 4 jobs of 1,440 scenarios are placed by P9c and not by P9b (per option set). The generator of the regression
  review, which gives a job two policies, finds more: 36 of the 188 job-sessions that P9c's retry places are lost (32
  of 116 with pods of different sizes, 4 of 72 with pods of one size, the latter by doubling). A case of each
  mechanism is a committed test (§5.3, §14.1) and is in the user guide.
- Fallback: with an enabled plugin that decides where a pod goes or whether its job counts as placed (§13.1; before
  the second pass: "that filters or scores") and does not declare — 7 of the built-in plugins, listed in §3 — every
  SubGroup is a kind of its own, which is P9c exactly.

## 1. Commits (`git log --oneline 079edaa8e..2c3ac7a5c`)

| Commit | What it does |
|---|---|
| `794ebdbd3` feat(framework): let a plugin declare the labels and annotations of a pod it reads | `api.PodMetadataKeysFn`, `Session.AddPodMetadataKeysFn`, `Session.PodMetadataKeysRead`, `filtersOrScores`; `TestPodMetadataKeysRead`. Nothing calls it yet |
| `11ac6ed6f` feat(plugins): declare what the plugins that filter or score read of a pod | the declarations of eight plugins (§3); `TestPodMetadataKeysOfPlugins`: 29 rows over the 26 built-in plugins. Nothing reads them yet |
| `a9d1a6698` feat(allocate): take SubGroups of one kind to be interchangeable in the retry with other orders | `order_retry_kinds.go` (keys read, kind of a subJob, kind of a task); kinds in `promotedSubJobs` (doubling, orders remembered by kinds, end rule, D); the tests of §4 and §5 |
| `16224606a` test(allocate): benchmark the retry for SubGroups of one kind | the workloads that are one rack short give the SubGroups of a policy one role (`distinctRoles` for the old workload); two benchmark rows; `TestAllocateOrderRetryOfBenchmarkWorkloads` with a row for two kinds, one kind, a kind each |
| `2c3ac7a5c` docs: describe the kinds of SubGroups in the retry with other orders | user guide: four notes added (kinds; doubling and orders tried once; the known limit; the plugins that do not declare), five changed (how the retry ends and after how many orders; the cost table; the log volume; `kinds` and `maxSteps` of the summary line; "class of jobs" where the text said "kind of job") |

The tree of the tip is the tree of the last `wip` commit (`b523eff9f`, tag `wip/015-p9b-20261130b`; `…a` = `8ded626c6` is the
state the mutation list was run on, one test fix earlier, §10). Each commit builds
and passes the packages it touches (§10). Sign-off and the Copilot trailer on every commit; nothing pushed.

## 2. What changes for a user against P9c, and what does not

| | With `subJobOrderRetryEnable`, P9c → P9b |
|---|---|
| Argument off | nothing: byte-identical to `1a520955f` (§5.1) |
| Jobs the search places | nothing (never worse, as before; §5.2) |
| Jobs whose SubGroups are all different kinds, and every job when a plugin that filters or scores does not declare | nothing: the same orders, trials, ends, log lines |
| Jobs with SubGroups of a kind that another order places | placed by the same rule in fewer retries (a kind of *m* is promoted in 1 + ⌈log₂ m⌉ steps instead of *m*); in the random scenarios on the same nodes (§5.3) |
| Jobs with SubGroups of a kind whose pods differ from each other | can be missed where P9c placed them (the known limit, §5.3) |
| Jobs of one kind that fit nowhere | no trial; the candidate ends with `promoted_subgroup_blocked_again` and `retries=0` (P9c: `step_bound` after *k* − 1 retries) |
| Messages on pods and the PodGroup, events | unchanged: a retry that places nothing leaves the job as the search left it, and a job that is placed reports what the trial that placed it reports |
| Metrics | the same two counters; fewer trials (`volcano_subjob_order_retry_trials_total`); for jobs with kinds, candidates move from `step_bound` to `promoted_subgroup_blocked_again` |
| Log | the summary line of a candidate has `kinds` (number of kinds) and `maxSteps` (D), which were both the number of SubGroups |
| Unschedulable job cache | a job that makes no trial is recorded as without the argument, so a job of one kind that fits nowhere is cached again (P9c: tried again, kept out). The rule itself is unchanged: kept out ⇔ a trial of the retry was made |
| Cost on the failure path | §6: ×1 for one kind, ×10 for 2 kinds of 16, ×14 for 2 kinds of 64, ×32 for 32 kinds of one (= P9c) |

## 3. The declaration, and the audit of the plugins

Framework (`pkg/scheduler/api/types.go`, `framework/session.go`, `framework/session_plugins.go`):

```go
type PodMetadataKeysFn func() (labels, annotations []string)
func (ssn *Session) AddPodMetadataKeysFn(name string, fn api.PodMetadataKeysFn)
func (ssn *Session) PodMetadataKeysRead() (labels, annotations sets.Set[string], complete bool)
```

`complete` is false when a plugin of the tiers **filters or scores** and has not declared. "Filters or scores" is
derived from the session's own function maps and the tier's enable flags (`filtersOrScores`): a predicate or
pre-predicate with `EnabledPredicate`; a best-node function with `EnabledBestNode`; a node-order, batch-node-order,
node-map or node-reduce function with `EnabledNodeOrder`; a HyperNode-order function with `EnabledHyperNodeOrder`; a
queue node filter with `EnabledQueueNodeFilter`, which follows `EnabledPredicate` when it is not set (as
`QueueNodeFilterFn` does); a job node filter with `EnabledHyperNodeGradient` (as `JobNodeFilterFn` does). No list of
plugin names. `TestPodMetadataKeysRead` (framework): one row per registration function, enabled and disabled, plus
two tiers, "declares nothing", "one of two does not declare", "in no tier".

Audit, pinned by `TestPodMetadataKeysOfPlugins` (`pkg/scheduler/plugins/pod_metadata_keys_test.go`: every built-in
plugin alone in a session with every function enabled → what the session knows to be read):

| Plugin | Filters / scores | Declares | What its filters and scores read of the pod they place |
|---|---|---|---|
| `predicates` | yes | annotation `volcano.sh/template-uid`, only with `predicate.CacheEnable` | the spec (the kube-scheduler filters it runs); labels of pods only through label selectors (collected from the pods and objects that have them, §4); its cache of results is keyed by the template annotation (`cache.go`) |
| `capacity` | yes | annotation `scheduling.volcano.sh/queue-allocation-gate` | requests, queue, the gate annotation |
| `proportion` | yes | nothing | requests, queue |
| `nodeorder` | yes | nothing | the spec (the kube-scheduler scores it runs); labels through selectors, incl. those of the default spread constraints |
| `binpack` | yes | nothing | requests |
| `network-topology-aware` | yes | nothing | requests; where the job and the subJob are placed |
| `group-topology-affinity` | yes | nothing | labels of PodGroups and namespaces |
| `nodegroup` | yes | nothing | the queue of the task; labels of nodes; an annotation of the queue |
| `deviceshare`, `resource-strategy-fit`, `tdm`, `task-topology`, `numa-aware`, `usage`, `extender` with a predicate or prioritize verb | yes | **not declared** (not audited, or their reads cannot be bounded: device annotations, an external service) | → `complete == false` → every SubGroup a kind of its own |
| `gang`, `priority`, `conformance`, `overcommit`, `drf`, `sla`, `cdp`, `rescheduling`, `fairshare`, `pdb`, `resourcequota`, `extender` without verbs | no | — (not asked) | — |

The test plugins of the allocate tests declare as well (`searchCallbacks.labelsRead/annotationsRead/undeclared`).

## 4. Kinds (`pkg/scheduler/actions/allocate/order_retry_kinds.go`)

- **Keys read**, collected once per session at the first retry (`Action.podKeys`, reset when `Execute` returns): the
  declared keys; the label keys in the selectors of the pod affinity and anti-affinity terms (required and preferred,
  with `matchLabelKeys` and `mismatchLabelKeys`) and of the topology spread constraints (with `matchLabelKeys`) of the
  tasks of all jobs and of the pods on all nodes; the label keys of the selectors of Services,
  ReplicationControllers, ReplicaSets and StatefulSets, read from the listers of the session's informer factory — the
  same informers from which the `PodTopologySpread` plugin (run with system defaults by `predicates` and `nodeorder`)
  builds its default selector, so an informer the cache does not run holds nothing for either.
- **Kind of a subJob** = its policy + the sorted kinds of its tasks to place. A subJob is a kind of its own when the
  keys are not complete, when it has an allocated or nominated HyperNode, when its tasks to place are not all its
  tasks, or when one task is not comparable.
- **Kind of a task** = a canonical JSON of: requests (the task's `InitResreq`), role, priority, preemptable,
  revocable zone, NUMA policy, the queue-allocation-gate annotation (the action reads it itself), scheduler name,
  scheduling gates, node selector, node affinity, tolerations, host network, host ports, images (init containers
  included), volume sources without their names, and the labels and annotations under the keys read. Not comparable:
  pod affinity or anti-affinity, a topology spread constraint, a PVC or an ephemeral volume, a ResourceClaim, a
  nominated node. `pod.Spec.NodeName` is not compared (a trial writes it and a discard leaves it).
- `TestAllocateOrderRetryKinds`: 51 rows on a real session — one per field that separates two SubGroups, one per
  source of keys, and the rows for what must **not** separate them: a label nobody reads, `volcano.sh/task-index`,
  the pod name, the owner, an annotation nobody reads, volumes from one source under other names, the same pods in
  another order.

## 5. Tests and differentials

### 5.1 Argument off

`evidence/p9b/differential/off-path-base-vs-p9b.txt`: the dump of every scenario (placements, task states,
messages on tasks and jobs, callback counts, cache records) on `1a520955f` and on the P9b tip `2c3ac7a5c`, for 6 sets
of the other arguments, compared byte by byte: **2,240 scenarios, 13,440 sessions, 14 chunks, all identical** (the
four families of P9a/P9c and two of the new ones). The argument is read in one place and the kinds are computed only
inside `retryWithOtherOrders`; the declarations of the plugins are closures that nothing calls without the argument.

### 5.2 On against off (the checks of P9a: never worse, strict outcome classes, no trace, events balance, D)

`evidence/p9b/differential/on-off-p9b-before-second-pass.txt` (tip `2c3ac7a5c`): the scratch differential of P9a/P9c
(`zz_p9_diff_test.go`: every job is classified strictly as bound / waiting / nothing with and without the argument;
a job the search places is placed identically and makes no trial; a retry that places nothing leaves fit errors,
`LastTransaction`, the placement, the Recorder and the node resources as the search left them; allocate and
deallocate events balance; retries ≤ D), 22 runs × 800 scenarios × 6 option sets = 211,200 sessions, 960 per process:
**0 problems**.

| Family (runs) | Jobs placed by the retry (set `tie` / `all`) | Retries, set `all` | Task attempts in the sessions with trials, set `all` |
|---|---|---|---|
| single (5) | 65 / 65 — as P9c | 2,033 (P9c 2,253) | ×1.98 |
| multi (3) | 66 / 68 — as P9c; 13 other jobs lose their place | 2,826 | ×1.72 |
| strict (3) | 78 / 78 — as P9c | 691 | ×1.57 |
| no terminating pods (1) | 15 / 15 — as P9c | 537 | ×2.13 |
| priority (2), priority multi (1) | 25 / 25, 28 / 27 — as P9c | 1,159, 1,279 | ×2.10, ×1.79 |
| kinds (2), kinds strict (1), kinds multi (1) | 31 / 31, 16 / 16, 28 / 28 | 992, 168, 1,074 | ×2.42, ×1.93, ×1.82 |
| mixed (1), mixed strict (1), mixed multi (1) | 16 / 16, 24 / 24, 25 / 25 | 529, 118, 1,044 | ×2.45, ×1.57, ×2.02 |

**D counted independently.** The harness computes the steps at most from the scenario (`p9StepsOf`: the SubGroups of a
policy that select the same nodes, have as many pods and the same priority are one kind; a SubGroup that runs is a
kind of its own; 1 + ⌈log₂ m⌉ per kind) and compares it with the `maxSteps` the action logs, for every candidate:
equal in 24,075 candidates, smaller in 1,930 (SubGroups that have no pod left to place are not in the worksheet),
**never larger**; and never larger than the number of SubGroups of the job. The retries never exceed `maxSteps`.

### 5.3 P9b against P9c, the retry on in both (`evidence/p9b/differential/p9b-against-p9c.txt`)

Scratch harness of P9a/P9c with three families added in which kinds matter. 6 option sets per scenario, chunks of 160
scenarios = 960 sessions per process, one process at a time, cap 16G. Trees: P9c `079edaa8e`, P9b wip `e8c9be2af`
— first run, kept under `differential/first-run/`; **rerun on the tip `2c3ac7a5c`: the same numbers**, which are those
of the table.

| Families | Scenarios | Sessions | Placements, task states, messages, node resources | Jobs lost by P9b / gained (per option set) | Task attempts P9c → P9b |
|---|---|---|---|---|---|
| those of P9a/P9c (single, multi, strict, priority) | 1,760 | 10,560 | identical in all 11 chunks | 0 / 0 | 267,374 → 261,844 (−2.1 %) |
| `kinds`: SubGroups of one kind and ties among the nodes are common (nodes with 0/2/4/6 CPUs in use, first policy 2–5 SubGroups with the same pods, no pool) | 1,440 | 8,640 | identical in all 9 chunks | 0 / 0 | 280,439 → 260,790 (−7.0 %) |
| `mixed`: as `kinds`, and the SubGroups of the first policy have two pods, the second with 1 CPU more and a role of its own | 1,440 | 8,640 | identical in 5 of 9 chunks | **4 / 1**, and 2 jobs placed by both on other nodes | 322,379 → 300,810 (−6.7 %) |

The lost jobs are the design's known limit ("可互换的顺序只试一次，不是无损的", §12.1): the retry takes the result of an
order for every order with the same kinds in the same places, but pods that are the same to the scheduler choose
differently among nodes (and SubGroups among HyperNodes) that score the same — the tie key has the UID of the pod or
of the SubGroup. With pods of one size per SubGroup the choices lead to the same room; with pods of different sizes
they do not. The gained job is in a session with a lost one (the nodes it left).

**Smallest lost case, committed:** `TestAllocateOrderRetryTriesInterchangeableOrdersOnce` (`twoNodesFixture`). One
rack, two nodes with 6 and 4 CPUs free; two SubGroups of a master of 3 CPUs and a worker of 2 CPUs; the job fits only
with the masters on the first node. Rows × 3 searches: kinds → no trial, `promoted_subgroup_blocked_again`, nothing
placed; a plugin that does not declare (every SubGroup a kind of its own) → 1 retry, `succeeded`, the four pods on
their nodes; the other SubGroup first → the search itself places the job. Without the deterministic tie-break the
choice among such nodes is random, and the same holds by chance.

Also: sessions with another unschedulable-cache record: 68 / 236 / 270 of the three families (jobs that make no
trial are recorded again, §2).

### 5.4 Hand-made scenarios (`TestAllocateOrderRetry`, 31 rows × 3 searches): the rows that changed, each by a rule

| Row | P9c: zone | P9b: zone | Rule |
|---|---|---|---|
| 9 "four SubGroups of a kind are promoted in three steps" (T11, K36) | `{4, succeeded}`, D 5 | `{3, succeeded}`, D 4, 2 kinds | doubling: 1, 2, 4 narrow SubGroups promoted; D = 1 + (1 + 2) |
| 10 "eight SubGroups of a kind are promoted in four steps" (T11) | `{8, succeeded}`, D 9 | `{4, succeeded}`, D 5, 2 kinds | doubling: 1, 2, 4, 8; D = 1 + (1 + 3) |
| 14 "a job that fits nowhere" | `{2, step_bound}` | `{1, promoted_subgroup_blocked_again}`, 2 kinds | end rule: the SubGroup that is blocked again has only one of its kind before it |
| 15 "a job that fits nowhere and runs in part" | `{1, step_bound}` | `{0, promoted_subgroup_blocked_again}`, 1 kind | tried once: the two SubGroups left are of one kind, every order is the order of the search |
| 21 "three SubGroups of a kind in a zone with room for two" (T16) | `{2, step_bound}`, D 3 | `{0, promoted_subgroup_blocked_again}`, D 3, 1 kind | tried once: no trial; the callback counts equal those without the argument (asserted for every row without a trial) |
| 22 "twelve SubGroups of a kind in a zone with room for eleven" (T16) | `{11, step_bound}`, D 12 | `{0, promoted_subgroup_blocked_again}`, D 5, 1 kind | tried once; D = 1 + ⌈log₂ 12⌉ |
| 13, 17, 18, 25, 27 | — | the same ends; `kinds` < SubGroups (2, 2, 3, 1, 3) | only the reported number of kinds |

The other 20 rows have SubGroups that are all different kinds and did not change (the §2.3 example among them: 0/2 →
2/2 with 1 retry). Rules alone: `TestAllocateOrderRetryNextOrder` + 6 rows with kinds (doubling 1/2/4/8 with the
members that join; a kind of which no other member is blocked does not double; an order that differs from the
search's only within a kind is not tried; one kind → no order; blocked again behind its own kind → end; behind
another kind → moves). Action level: `TestAllocateOrderRetryOfSubGroupsOfAKind` (growth 4: 3 retries with kinds; 4
with a plugin that does not declare, with a declared label that tells the SubGroups apart, with a selector that reads
the group label). The guaranteed class (`TestAllocateOrderRetryOfEqualSubGroups`) places every planted job, with D
computed by kinds.

## 6. Cost on the failure path (`evidence/p9b/benchmark-p9b.txt`)

`BenchmarkAllocateWithHyperNodeSearch/failure/short-of-rack`, `-benchtime=1x`, one run each, quiet host (load average
0.9–2.1), `GOFLAGS=-p=4 GOMAXPROCS=8`, cap 16G. The job is short of a rack of the pool its pods select, in each of two
zones. Task attempts and time of the session.

| Search | SubGroups | Kinds, D | Argument off | P9c | P9b |
|---|---|---|---|---|---|
| ranked | 1 policy of 32 | 1, 6 | 499, 42 ms | (16,105, 1.2 s) | **499, 42 ms** — no trial |
| ranked | 2 policies of 16 | 2, 10 | 504, 49 ms | 16,105, 1.22 s | **5,037, 0.40 s** (9 retries per zone) |
| ranked | 2 × 16, a role per SubGroup | 32, 32 | 504, 46 ms | 16,105, 1.22 s | 16,105, 1.22 s (31 retries) |
| ranked | 2 policies of 64 | 2, 14 | 2,049, 0.35 s | 261,893, 42.6 s | **28,649, 4.5 s** (13 retries) |
| tries all | 1 policy of 32 | 1, 6 | 8,000, 0.45 s | (256,000, 14 s) | **8,000, 0.45 s** |
| tries all | 2 policies of 16 | 2, 10 | 8,000, 0.41 s | 256,000, 14.1 s | **80,000, 4.5 s** |
| tries all | 2 policies of 64 | 2, 14 | 130,304, 8.6 s | not run (≈ 18 min) | **1,824,256, 122 s** |

"ranked" = `deterministicTieBreakEnable`, `hyperNodeRankVerifyEnable`, `hyperNodeFitBoundEnable`,
`subGroupJobRankVerifyEnable`. P9c numbers: `evidence/p9/benchmark-p9c.txt` and the row with a role per SubGroup,
which is what P9c does for every job; the P9c values in brackets are those of the same number of SubGroups. Short by
room: left out by the count of P9c, as before. The benchmark workloads gave every SubGroup a role of its own, which
made every SubGroup a kind of its own; they now give the SubGroups of a policy one role (§9).

Remaining cost: a job of two kinds that fits nowhere is still tried D − 1 more times in every candidate that passes
the prechecks, in every session: ×10 at 2 × 16, ×14 at 2 × 64.

## 7. Mutation list (`evidence/p9b/mutations-p9b.json`, `gen_p9b.py`, `mutation-check-p9b.log`)

211 mutations, run with `tools/mutation-check.py` in a scratch worktree at the tree of the tip: the 109 of P9a/P9c
(five rewritten for the rule with kinds: O9, O12, O16, O17, O47) and 102 new —

| Series | Mutations | What is mutated |
|---|---|---|
| K | 18 | the rule: D per kind, the number of kinds, kind numbers, the key and the places of a remembered order, moving by kind, doubling (whether, which kind, how many, from which end, the stamps of the members that join) |
| S | 8 | the kind of a subJob: the fallback, allocated / nominated HyperNode, tasks that run, a task that is not comparable, the order of the tasks, the policy, the name of a kind of its own |
| T | 27 | the kind of a task: each of the seven conditions that make it not comparable, each of the 20 things two tasks are compared by |
| Q | 19 | the keys read: each source (tasks of jobs, pods on nodes, the four kinds of objects of the default spread), each part of a selector, of an affinity term and of a spread constraint |
| F | 21 | the framework: `complete`, which plugins are asked, each registration function, each enable flag |
| D | 9 | the declarations of the plugins |

**Result: 197 noticed, 10 marked equivalent, 4 marked not covered, 0 survived.** Equivalent, new: K10 (a kind without
promoted members doubled: twice none is none), K17 (the members that join share one place: a stable sort keeps the
queue order), Q19 (the keys collected for every retry: the same keys). Not covered: R2, P11, P19, P20, as in P9c.

The first run of the new mutations (`.015-p9-scratch` only, superseded) left 19 unnoticed. What followed: three
fields were removed from the task kind (§9.2), 21 rows were added to `TestAllocateOrderRetryKinds` (the fields and key
sources without a row: init container image, preemptable, revocable zone, NUMA policy, queue-allocation-gate
annotation, the Volcano scheduling gate, scheduler name, host network, selector of a pending pod and of a running pod
without job, `mismatchLabelKeys`, `matchLabelKeys` of a spread constraint, ReplicationController, ReplicaSet,
StatefulSet, pod anti-affinity, ephemeral volume, allocated HyperNode, running pod without known HyperNode, the same
pods in another order, another policy), one rule row ("a kind of which no other subJob is blocked does not double"),
and one audit row (`extender` with a prioritize verb).

## 8. Decisions where the design left a choice

| Decision | Alternative rejected | Why |
|---|---|---|
| The kind of a task is a canonical JSON of named fields, computed once per SubGroup and retry; subJobs are compared by string | pairwise comparison of pods | the brief; one signature per SubGroup, and the fields are visible in one place |
| Fields beyond the design's list: preemptable, revocable zone, NUMA policy, queue-allocation-gate annotation, scheduler name, scheduling gates, host network | only the design's list | the design asks to add what Volcano's own code reads ("要在实施时逐个核对后加进来"); these are `TaskInfo` fields derived from annotations, or read by the action |
| A SubGroup with an allocated or nominated HyperNode, or with fewer tasks to place than it has, is a kind of its own | compare the tasks it has left | where it may go depends on where its pods run or were nominated |
| A pod with an ephemeral volume is not comparable | compare the source | it gets a PVC of its own, like a PVC reference |
| The keys are collected once per session, at the first retry | once per job or per retry | the pods of the session do not change within the action; a session without retries pays nothing |
| The default-spread selectors are read from the session's informer listers | a list handed down from the plugin | the same source the plugin reads, without coupling the action to the plugin |
| "Filters or scores" from the session's function maps and the tier flags | a static list of plugin names | the brief |
| The result of an order is remembered by the **kinds** of the whole order → the **places** of the blocked SubGroups; a remembered order still counts as a step | by the promoted set only | two orders are "the same" only when every place has the same kind; a step per order bounds the walk by D |
| Members that join by doubling come from the back of the queue and follow the blocked ones, in queue order | from the front | the design (补进来的从队列末尾取); the back of the queue is what the search handled last, where SubGroups are blocked |
| `TestPodMetadataKeysOfPlugins` lists every built-in plugin | test only the plugins that declare | a plugin that starts to filter without declaring, or a declaration that is dropped, changes a row |

## 9. Deviations from the brief or the design

1. **`gang`, `priority`, `conformance`, `overcommit`, `drf` have no declaration.** The brief lists them among the
   plugins to declare in. They register no function that filters or scores, so the session does not ask them
   (`TestPodMetadataKeysOfPlugins` pins that); a declaration would be dead code. If one of them later registers such a
   function without declaring, its row fails.
2. **The task kind has no `BestEffort`, `Gated`, second request.** `Resreq` and `InitResreq` of a task are one object
   (`NewTaskInfo`), best-effort follows from the requests, gated from the scheduling gates. The mutation run showed
   each of them masked; they were removed rather than left untested.
3. **The benchmark workloads changed** (`hypernode_search_benchmark_test.go`): SubGroups of a policy have one role
   unless `distinctRoles`. The P9a/P9c rows are therefore not comparable by name with the earlier files; the row
   `roles=distinct` is the old workload.
4. **The known limit is larger than "equally scored HyperNodes"** in the design's wording: it also arises from the tie
   order of *pods among nodes*, within one HyperNode (the committed case). The design's sentence "同质的作业上它不会跳过
   任何顺序" holds for jobs whose pods are all the same; a job of SubGroups of one kind whose pods differ from each
   other is not such a job.
5. No document under `docs/` lists the session's registration functions, so `AddPodMetadataKeysFn` is documented in
   the user guide only (as what a custom plugin calls) and in the code.

## 10. Gates

On `079edaa8e..2c3ac7a5c`, in a detached scratch worktree, `GOFLAGS=-p=4 GOMAXPROCS=8`, every run under a 16G cap.

| Gate | Result (log) |
|---|---|
| per commit (5): `go build ./pkg/scheduler/... ./cmd/scheduler/...`, `go vet` and `go test -count=1` of allocate, framework, gang, network-topology-aware, group-topology-affinity, util, api, unschedulable | 8 × `ok` at each commit (`evidence/p9b/gates-p9b.log`) |
| per commit: `go vet` and `go test -count=1` of `plugins/`, `plugins/{predicates,capacity,proportion,nodeorder,binpack,nodegroup}`, `metrics`, `conf` | `ok`; `metrics` see below (`gates-p9b-extra.log`) |
| `go test -race -count=1 ./pkg/scheduler/...` | 58 × `ok`, 0 `FAIL` |
| `go test -race -shuffle=on -count=1` allocate, framework, gang | `ok` 86.9 s, 1.2 s, 1.1 s |
| `go test -race -shuffle=on -count=1` of the nine plugin packages (the seven above, network-topology-aware, group-topology-affinity) | 9 × `ok` (`gates-p9b-extra.log`) |
| `gofmt -l pkg/ cmd/` | prints nothing |
| `go build ./pkg/... ./cmd/...` | exit 0 (`go build ./...` fails at `example/custom-plugin` on the base as well) |
| `GOTOOLCHAIN=go1.26.11 make lint` | `SUCCESS: golangci-lint verified.` |
| `GOTOOLCHAIN=go1.26.11 make verify` | `hack/../pkg up to date.`; the worktree is clean after the script's cleanup |

Two things the gates showed:

- **A flaky row of my own, fixed.** The first gates run (`evidence/p9b/gates-p9b-first-run.log`, on the commits as
  they were first built, tip `47303b33e`) failed `TestAllocateOrderRetryKinds` at one of five commits with the same
  code. Reproduced: the row "pods with an ephemeral volume" failed 1 time in 60. The scheduler cache adds a pod whose
  PersistentVolumeClaim it does not know again later (`pendingPVCError`), and a session opened in between has the
  SubGroup without the pod. The rows with a PVC and with an ephemeral volume now have their claims in the session
  (`uthelper` `PVCs`); the test passed 300 times in a row. The commits were rebuilt (the tips above) and the gates rerun
  in full. The mutation list was run one step earlier (`8ded626c6`); the two rows changed only in that the claims
  exist, and their mutations (T6, T7: both pods have the same source) are noticed for the same reason as before — not
  rerun.
- **A port clash that is not mine.** `TestQueueResourceMetric` (`pkg/scheduler/metrics`) failed at three commits in
  the extra gates, where the package runs beside `plugins/proportion`: both tests listen on port 8081
  (`queue_test.go:87`, `proportion_test.go:272`, unchanged since `1a520955f`). The metrics package on its own passes
  at every commit (addendum in `gates-p9b-extra.log`).

**Forced-on suites** (`tools/go-test-with-options.sh`, `go test -count=1 ./pkg/scheduler/...`,
`evidence/p9b/suite-forced-p9b-{1..4}.log`): only the allocate package fails, in the same 11 top-level tests as on P9c
in every set (`evidence/p9/suite-forced-p9c-*.log`; the reasons are in §10 of the P9a/P9c report: tests that assert
the behaviour without the argument or compare the two).

| Set | Failing tests and subtests, P9c → P9b |
|---|---|
| `orderRetry` | 159 → 150 |
| tie-break, `rankVerify`, `orderRetry` | 209 → 200 |
| all six | 310 → 301 |
| all but `orderRetry` | 181 → 181 |

The nine that no longer fail are three rows of `TestAllocateOrderRetry` × 3 searches (rows 15, 21, 22 of §5.4): their
job is of one kind and makes no trial, so the run "without the argument", which the forcing turns on as well, is the
same as the run with it.

## 11. Not done, not tested, uncertain

- **The known limit is not bounded.** The numbers of §5.3 are from one generator; a workload with SubGroups of
  several pod sizes on fragmented nodes will lose more than 4 in 1,440 — the generator of the regression review loses
  36 of 188 (§14.1). The alternative that loses nothing is the fallback (every SubGroup a kind of its own), at P9c's
  cost. Two refinements were looked at and are **for the user to decide**: (a) bisection of a doubling that ends the
  retry — measured, §15: closes the second mechanism at almost no cost, not adopted; (b) take SubGroups for
  interchangeable only when all their pods are the same — not built or measured; it aims at the 32 of 36 losses that
  (a) leaves (SubGroups whose pods differ in size, by the analyst's numbers) and would keep the ordinary replicated
  role cheap.
- Since the second pass (F4) every function that decides where a pod goes or whether its job counts as placed makes
  a plugin one that must declare (§13.1). Not asked are plugins that only order jobs, SubGroups or pods, and the
  functions that are asked about a queue or a whole job before any SubGroup is placed (overused, job valid,
  enqueueable).
- G4: with `deviceshare`, `resource-strategy-fit`, `tdm`, `task-topology`, `numa-aware`, `usage` or an `extender`
  enabled there are no kinds (the cost of P9c). Auditing and declaring `deviceshare` is the first follow-up; not done.
- A custom plugin that filters by a pod label and wrongly declares nothing loses placements silently; a missing
  declaration only costs time.
- The selectors of the default spread constraints are read from the informers the cache runs; with the feature gate
  `WorkLoadSupport` off the cache runs only the Service informer, and so does the plugin.
- Not run: Kind, the e2e suites, a benchmark of the success path (unchanged code path with the argument off).
- Open from P9a/P9c and unchanged here: the Recorder keeps decisions of given-up trials
  (`evidence/p9/recorder-stale-decision/README.md`; decided by the coordinator: not fixed in this stack, G5); mutations
  R2 and P11 uncovered, P31 and P32 equivalent (`p9-implementer-report.md` §15.5).
- T7 pins that a job of one kind is cached and woken **as without the argument**; that such a job sleeps without the
  fit bound although it would fit after a deletion is the gap of the cache record before P9 (R3) and is not asserted.
- D7 (the cost multiplies with the pending jobs and the candidates) rests on the analyst's cost test; I did not rerun
  it. The numbers of D1 are the analyst's as well; my reproduction of its `kinds` family for §15 gives the same 188 /
  152 / 36.

## 12. Cleanup

Done at the end of the round (after the reports): the scratch worktrees `.015-p9-scratch/base`, `gates` and `tip`
are removed with `git worktree remove` (no `git worktree prune`), the scratch directory is deleted, `git status` of
`volcano-015-p9` is clean on the three branches. The harness, the scripts and the variant's patch are in
`evidence/p9b/harness/` and `evidence/p9b/differential/`. The `review/015-*` tags, the other worktrees and branches,
`.015-p9-regr-scratch/` and `.015-p9-kind-scratch/` are not touched. My `wip/015-p9{a,c,b}-*` tags are kept: they
hold the intermediate trees the evidence files name.

## 13. Second pass of the code review: findings and what was done (P9b)

Review: `subagents/p9-code-review.md`, "# Second pass", part 3 (read at `2c3ac7a5c`, tag `review/015-p9b`);
dispositions: `subagents/p9-review-dispositions.md`, "# Second pass" (F3, F4). Parts 1 and 2 (F1, F2) are answered in
`subagents/p9-implementer-report.md` §15. **The tip after the second pass and the regression review (§14): `e39182339`** (commits in §13.7), stacked on
P9c `c3bef561a`, P9a `188a426f9`. §0–§12 above describe `2c3ac7a5c`; where a number or a statement changes, this section
says so.

### 13.1 The two findings

| # | Experiment first | Fix | Tests |
|---|---|---|---|
| **F3 = S2-3**: the kind of a SubGroup sorted the kinds of its pods | **E7 confirmed.** (a) Without the sort only the row "the same pods in another order" of the retry suite changes (2 kinds) — this is mutation S6 of the list, run at `8ded626c6`. (b) The reviewer's scenario (`evidence/p9b/review/zz_e7_test.go`, at `2c3ac7a5c`): where the small pod of the second SubGroup takes the node with 2 CPUs, the job is unplaced, zone `{0, promoted_subgroup_blocked_again}`, 1 kind | the kind of a subJob is its policy and the kinds of its tasks **in the order in which the worksheet hands them out** (`subJobKind` pops a clone of the task queue and no longer sorts). SubGroups whose pods are all the same are not affected | kinds rows: "the same pods in another order" → 2 kinds (was 1); new "pods that differ from each other, in the same order" → 1; new "the same pods in another order by their UIDs" → 2 (names with the same number, the UIDs set against the names: 3.6 #5). `TestAllocateOrderRetryOfPodsInAnotherOrder` (`podOrderFixture`): the scenario → zone `{1, succeeded}`, 2 kinds, b in the first rack and a in the second; control with the same order → the search places the job |
| **F4 = S2-4**: "filters or scores" left out functions that decide candidates or readiness | by reading; no experiment | `decidesPlacement` (was `filtersOrScores`) also counts, each under its enable flag: the HyperNode gradient for jobs and for SubJobs and the function that tells whether a HyperNode holds a nomination (`EnabledHyperNodeGradient`), the allocatable function, the job-ready and job-pipelined functions, the SubJob-ready and SubJob-pipelined functions and the SubJob minimum-tasks function (asked with either). Not counted: functions that only order jobs, SubJobs or tasks — after F3 the order of the tasks is part of the kind, and the order of the SubJobs is what the retry changes; and functions that are asked about a queue or a whole job before any SubGroup is placed (overused, job valid, enqueueable) | `TestPodMetadataKeysRead`: a row per added function, enabled and disabled (18 rows), and "a plugin that only orders jobs, SubJobs and tasks does not declare" |

**The built-in plugins against the wider set** (`TestPodMetadataKeysOfPlugins`, now 30 rows):

| Plugin | Registers of the wider set | Before | Now |
|---|---|---|---|
| `gang` | job ready / pipelined, SubJob ready / pipelined / minimum tasks | not asked | **asked → audited → declares nothing**: it reads the number, the status and the role of the tasks (`JobInfo` / `SubJobInfo` methods), no label and no annotation of a pod beyond the role, which the kind has |
| `sla` | job pipelined | not asked | **asked → audited → declares nothing**: it reads how long the job has waited |
| `extender` with a job-ready verb | job ready | not asked (`complete`) | asked, does not declare → every SubGroup a kind of its own (row added) |
| `tdm` | job pipelined | fell back already (predicate) | the same |
| `capacity`, `proportion` (allocatable), `network-topology-aware`, `group-topology-affinity` (gradients) | | declared already | the same |

Without the declaration in `gang` the fallback would have been the behaviour of every configuration that has `gang`,
which is every one.

### 13.2 Does the known limit change? (E8)

P9b against P9c with the retry on in both (`evidence/p9b/differential/p9b-against-p9c.txt`; before F3 = the tree of
`2c3ac7a5c`; 6 sets of the other arguments; chunks of 160 scenarios = 960 sessions):

| Family (scenarios) | Before F3 | After F3 (task attempts P9c → P9b) |
|---|---|---|
| the families of P9a and P9c (1,760) | identical | identical (267,374 → 261,844) |
| `nominated` (1,440; new with F2): a SubGroup nominated to a node | — | identical (222,039 → 214,879) |
| `kinds` (1,440): the SubGroups of a policy have the same pods, of one size | identical | identical (280,439 → 260,790) |
| `mixed` (1,440): two pods of different sizes per SubGroup, handled in the same order | 4 jobs lost, 1 gained, 2 on other nodes, per set | the same 4 / 1 / 2: F3 does not touch them, their pods are in the same order (322,379 → 300,810) |
| `shuffled` (1,440; new for E8): as `mixed`, with the pods of a SubGroup handled in another order than those of the next | **8 lost, 1 gained, 3 on other nodes**, per set | **identical** (318,726 → 315,940) |

F3 removes the loss it was about. What remains of the known limit in my families is the 4 jobs of `mixed`: the
mechanism of §5.3 (pods that choose differently among nodes that score the same). The regression review then found
the second mechanism, doubling, with a generator that gives a job two policies: §14.1. The numbers of the user guide
are now those of the review (§14.2, D1).

### 13.3 Notes of part 3

| Note | Answer |
|---|---|
| N16 "This needs SubGroups whose pods differ from each other" | the sentence is gone. After the second pass the guide said "In the random scenarios of the tests this was seen only with SubGroups whose pods differ from each other"; the regression review showed that this is true of my scenarios and not of the rule (doubling, also with one pod per SubGroup), and the note now names both mechanisms with the measured numbers (§14.1, §14.2 D1). The guide also says that SubGroups choose among HyperNodes that score the same by their own tie order |
| N17 a job of one kind that the known limit keeps unplaced is cached again | user guide: "…and so is a job whose SubGroups are all of one kind, which is not tried again: it is cached, also when another order of its SubGroups would place it". Row "a job whose SubGroups are of one kind and that fits nowhere" in `TestAllocateOrderRetryUnschedulableJobCache` (3.6 #3) |
| N18 cost of the kinds | **half done.** The kinds are numbered once per job (`subJobKinds` returns the number of the kind; the long strings are hashed once per SubGroup and job, not once per candidate). **Not done:** skipping the kinds of a job whose candidates are all left out — the summary line of a candidate that is left out reports `kinds` and `maxSteps`, and the tests read them. Measured on the benchmark rows that are short by room, where every zone is left out by the count (128 SubGroups × 8 pods): 332 ms with the argument, 327 ms without (`evidence/p9b/benchmark-p9b.txt`, one run each): within the noise of one run |
| N19 fields the kind does not have (how the requests are divided among the containers; `NodeDeclaredFeatures`) | comment at `taskKind`; no code change |
| N20 the default-spread selectors are read once, from live listers | no change |
| N21 the numbers of the user guide; the harness directory | the numbers were rerun (§13.2); the harness is in `evidence/p9b/harness/` |

### 13.4 Missing tests of part 3 (section 3.6)

| # | What | Done |
|---|---|---|
| 1 | S2-3: the kinds row reversed, and the scenario | yes (§13.1) |
| 2 | S2-4: rows for the gradient functions and the allocatable function | yes, and for the ready / pipelined / minimum-tasks functions |
| 3 | the cache: a job of one kind that fits nowhere is recorded as without the argument | yes (N17) |
| 4 | the guaranteed class with a kind of eight or more SubGroups | **no new test**: row 10 of `TestAllocateOrderRetry` ("eight SubGroups of a kind are promoted in four steps") is a job of the class (all pods request the same, every SubGroup has two pods and is placed with both, the job needs all, the SubGroups differ in their tier) and doubles 1, 2, 4, 8; the random test of the class still has at most six SubGroups |
| 5 | a row with pod UIDs set against the order of the names | yes: "the same pods in another order by their UIDs"; and the `shuffled` families of the differential (§13.2) |
| 6 | kinds together with a candidate the prechecks leave out | not named; covered by the rows of the table in which racks are left out and the zone has kinds (rows 9, 10, 14, 15, 21, 22) |

### 13.5 Documentation corrections of part 3 (section 3.7)

| Sentence | Now |
|---|---|
| "their pods are the same to the scheduler, one for one" | "…, one for one in the order in which they are handled", and how the order is told (the number at the end of the pod names, for pods of one priority) |
| "Pods that are the same to the scheduler still choose differently among nodes that score the same for them" | "…, and SubGroups among HyperNodes that score the same" |
| "This needs SubGroups whose pods differ from each other." | removed; the note names two mechanisms and the numbers of the regression review (§14.2, D1) |
| "A job whose SubGroups are all of one kind is therefore not tried again at all." | "…, unless the search placed pods that a SubGroup has beyond its `subGroupSize` out of turn; then it is tried once" |
| "When a plugin is enabled that filters or scores and does not tell" | the functions that count are named; `extender` "with a verb for predicates, for prioritizing or for the readiness of a job" |
| cache note | the sentence of N17 |
| the numbers (3,200 / 1,440 / 4) | replaced by the numbers of the regression review (§14.2, D1) |

### 13.6 What was rerun

On the final tip `e39182339`, or on the tree `35370f0ce`, which has the same production code (the differentials ran
before the tests and documentation of §14 were added; the difference is in `*_test.go` and `docs/` only). One heavy
job at a time, `GOFLAGS=-p=4 GOMAXPROCS=8`, every test process under `systemd-run --scope -p MemoryMax=16G -p
MemorySwapMax=0`, at most 960 sessions per process. The logs of `2c3ac7a5c` are in `evidence/p9b/before-second-pass/`.

| What | Result |
|---|---|
| **Gates** `tools/gates.sh … c3bef561a e39182339 evidence/p9b/gates-p9b.log` (13:33–13:44 UTC) | per commit (5): build, vet, tests of the 8 packages `ok`; `go test -race -count=1 ./pkg/scheduler/...` 58 `ok`, 0 `FAIL`; `-race -shuffle=on` allocate, framework, gang `ok`; `make lint` SUCCESS; `make verify` up to date, `git status` clean after the cleanup |
| **Extra gates** `evidence/p9b/gates-p9b-extra.log` | per commit: vet and tests of the plugin packages P9b touches (now with `gang` and `sla`) and of conf `ok`; metrics alone `ok` (its `TestQueueResourceMetric` and the tests of `plugins/proportion` both listen on port 8081, before P9: run in parallel one of them can fail); at the tip `gofmt -l` empty, `go build ./pkg/... ./cmd/...` exit 0, the plugin packages with `-race -shuffle=on` `ok` |
| **Forced-on** `evidence/p9b/suite-forced-p9b-{1..4}.log` | 57 packages `ok` in every set, only `actions/allocate` fails. Failing top-level tests / failing tests and subtests: `orderRetry` 12 / 178 (was 11 / 150); `deterministicTieBreak, rankVerify, orderRetry` 27 / 228 (26 / 200); all six 43 / 332 (41 / 301); the five without `orderRetry` 36 / 184 (35 / 181). In addition fail the two new tests of P9a that assert the behaviour without a switch (`TestAllocateOrderRetryWritesTheSame` with `orderRetry` forced, `TestAllocateOrderRetryWakesPodLeft` with `fitBound` forced); T5 and T7 pass in every set. No test stopped failing |
| **Mutation rows of the changed lines** (`evidence/p9b/mutations-p9b.json`: the list regenerated and validated against the tip; `mutation-check-p9b-changed.log`) | at `e39182339`: 32 rows — the rows of P9a and P9c that the second pass changed and that P9b's code touches (N3, N5c, N13, P30, P32), K4, K18, S5, S6, S9, S10, T6, T7, F1, F2, F14, F22–F35 (F4: a row per function, enabled and disabled), D10 (`gang`), D11 (`sla`): **31 noticed, P32 equivalent** (it did not compile as first written; rewritten it survives, and reading shows why — `p9-implementer-report.md` §15.5 and `evidence/p9/review/p32-equivalent.txt`). S6 is now the inverse mutation (the tasks of a subJob are compared whatever their order). The other 204 rows of the list were run at `8ded626c6` (`before-second-pass/mutation-check-p9b.log`: 197 noticed of 211, 10 equivalent, 4 uncovered at that time); the list has 236 rows now, 12 marked equivalent and 2 uncovered (R2, P11) |
| **Argument off**, the final tree against `1a520955f` (`evidence/p9b/differential/off-path-base-vs-p9b.txt`) | 14 chunks, 2,240 scenarios × 6 sets = 13,440 sessions: **byte-identical** dumps (14:08–14:10 UTC) |
| **On against off** (`evidence/p9b/differential/on-off-p9b.txt`) | 24 runs × 800 scenarios × 6 sets, with the `kinds`, `mixed` and `nominated` families: **0 problems** (never worse, strict outcome classes, no trace of a failed retry, events balance, no retry beyond the step bound of its kinds) |
| **P9b against P9c**, the retry on in both (`evidence/p9b/differential/p9b-against-p9c.txt`) | 47 chunks, 7,520 scenarios × 6 sets = 45,120 sessions (`p9b-against-p9c-final.txt`): **43 identical**; 4 chunks of the `mixed` families differ: 4 jobs lost, 1 gained, 2 on other nodes per set (§13.2). Task attempts P9c → P9b: 267,374 → 261,844; `nominated` 222,039 → 214,879; `kinds` 280,439 → 260,790; `mixed` 322,379 → 300,810; `shuffled` 318,726 → 315,940. The same numbers as on the trees of the second pass (`p9b-against-p9c.txt`, which also has E8) |

### 13.7 Commits after the second pass

`git log --oneline c3bef561a..e39182339`; every commit has the sign-off and the Copilot trailer; nothing is pushed.
The tip the second pass read is tagged `review/015-p9b` (`2c3ac7a5c`); the regression review read `8a9fab394`.

| Commit | Against `2c3ac7a5c` |
|---|---|
| `8234bd8ba` feat(framework): let a plugin declare the labels and annotations of a pod it reads | F4: `decidesPlacement` with the functions of §13.1; the rows of `TestPodMetadataKeysRead` (a row per function, enabled and disabled; a plugin that only orders, with and without a declaration) |
| `26f8aea49` feat(plugins): declare what the plugins read of a pod when they decide where it goes | F4: `gang` and `sla` declare (nothing); `TestPodMetadataKeysOfPlugins` has 30 rows; the subject says "decide where it goes" instead of "filter or score" |
| `4ee3b19bf` feat(allocate): take SubGroups of one kind to be interchangeable in the retry with other orders | F3 (`subJobKind` keeps the order of the tasks, kinds numbered once per job), the kinds rows and `TestAllocateOrderRetryOfPodsInAnotherOrder`, the cache row for a job of one kind, **T5** `TestAllocateOrderRetrySkipsSizesOfAKind`, **T7** `TestAllocateOrderRetryOfOneKindWakesAsWithout` |
| `d7d736063` test(allocate): benchmark the retry for SubGroups of one kind | unchanged |
| `e39182339` docs: describe the kinds of SubGroups in the retry with other orders | the sentences of §13.5 and of §14.2 (D1, D4, D7) |

## 14. Behaviour and regression review: what was done (P9b)

Review: `subagents/p9-regression-review.md`; decisions: `subagents/p9-review-dispositions.md`, "Behaviour and
regression review" (G1–G7). The parts for P9a and P9c (D2, D3, D5, D6, D9; T3, T4, T8, T9, T12) are in
`subagents/p9-implementer-report.md` §16. No production code of P9b changed for this review.

### 14.1 R2 / G2: the known limit has two mechanisms

The analyst's generator gives a job two policies whose SubGroups have the same pods; mine gave a job one policy with
kinds, so my families showed the first mechanism only and the guide said "seen only with SubGroups whose pods differ
from each other". That sentence was true of my scenarios and not of the rule. The two mechanisms:

1. **Orders that differ only within a kind are tried once** (§5.3; `TestAllocateOrderRetryTriesInterchangeableOrdersOnce`):
   pods that are the same to the scheduler choose differently among nodes that score the same.
2. **Doubling skips the sizes in between** (new, R2): when the promoted SubGroups of a kind go from 2 to 4, the order
   with 3 of them first is never made — also with one pod per SubGroup.

**T5, committed as the known limit:** `TestAllocateOrderRetrySkipsSizesOfAKind` with `skippedSizeFixture`. It is the
analyst's scenario (family `kinds`, seed 8, scenario 79) after its first job is placed: one zone, four racks of two
nodes with 8 CPUs, only the first rack with room (8 and 6 CPUs free); the job has four SubGroups of one pod of 2 CPUs
and two SubGroups of one pod of 3 CPUs, zone tier, 14 CPUs for 14 free. I replayed the scenario with the analyst's
harness on the P9b tree to get the state before the job (`evidence/p9b/review/t5-replay.txt`), modelled the tie
orders of the pods on the two nodes (`evidence/p9b/review/tie.py`: six of the 64 combinations of first choices give the
analyst's sequence) and chose pod names (`worker-0…3`, `ps-0…1`) whose tie orders are one of the six.

| Row | Rack 0 | Zone | Cluster | Kinds | maxSteps | Job |
|---|---|---|---|---|---|---|
| with kinds | `{4, step_bound}` | `{4, step_bound}` | `{0, same_usable_nodes}` | 2 | 5 | unplaced |
| a plugin that does not declare (every SubGroup a kind of its own) | `{5, succeeded}` | — | — | 6 | 6 | 6 pods placed |

The same in all three searches. The orders: the search `w0 w1 w2 w3 p0 p1` (p1 blocked); retry 1 `p1 | w0 w1 w2 w3 p0`
(p0 blocked); 2 `p0 p1 | w…` (w3 blocked); 3 `w3 p0 p1 | w0 w1 w2` (w2 blocked); 4 `w2 w3 p0 p1 | w0 w1` (w1 blocked).
With kinds the workers at the front then double from 2 to 4: all four first is, by kinds, the order of the search, so
it is not tried, and the retry is at its step bound. Without kinds retry 5 is `w1 w2 w3 p0 p1 | w0`, which places the
job.

### 14.2 Documentation (section 7 of the review)

| # | What the guide says now |
|---|---|
| D1 | the note on the known limit names both mechanisms, with an example of each (the rack with 6 and 4 CPUs free; the rack with 8 and 6 CPUs free and SubGroups of 2 and of 3 CPUs), and the measured numbers of the review instead of "seen only with SubGroups whose pods differ from each other": "In random scenarios in which the SubGroups of a policy have the same pods, the retry with kinds placed 152 of the 188 jobs that the retry places when every SubGroup is a kind of its own: it missed 32 of the 116 whose SubGroups have two pods of different sizes, and 4 of the 72 whose SubGroups have pods of one size. In scenarios in which few SubGroups are of a kind it placed the same jobs." The numbers are the analyst's (R2, `evidence/p9/regression-review/runs/analysis-kinds-lost-second.txt`); mine for my families are in §13.2 |
| D4 | "A plugin that does none of these is not asked, and what it tells is not read: a plugin that only orders jobs, SubGroups or pods, also by a label of the pods, changes no kind." Row "a plugin that only orders jobs, SubJobs and tasks declares" added to `TestPodMetadataKeysRead` |
| D7 | after the cost table: "These numbers are for one pending job and two zones. The cost is paid for every job that stays pending and for every candidate of it that is tried again, and the two multiply: counted in the pods that are tried, ten such jobs cost ten times what one costs, and five jobs in six zones fifteen times what one costs in two." The source is the analyst's cost test (R4: 102 → 606 task attempts for one job of 8 kinds, 1,020 → 6,060 for ten; 334 → 4,414 for one job of 16 kinds in 2 zones, 5,010 → 66,210 for five in 6 zones); I did not rerun it |
| D2, D3, D5, D6 | in the P9a / P9c commits, present on this branch |

### 14.3 Tests (section 8 of the review)

| # | Test | What it shows |
|---|---|---|
| **T5** | `TestAllocateOrderRetrySkipsSizesOfAKind` | §14.1 |
| T7 (R3) | `TestAllocateOrderRetryOfOneKindWakesAsWithout`, with the job cache of the scheduler (`unschedulable.NewJobCache`, `OnEvent`): the analyst's C2z — two SubGroups of one kind of 6 CPUs, the job hard in the zone with `minResources`, the second rack 2 CPUs short; session, session, the occupant of the second rack ends, session | no trial of the retry; the record at the second session, whether the job is left out after the deletion, and the placements are **equal with the argument and without it**, in all three searches; with `hyperNodeFitBoundEnable` the job is searched again and placed (2 pods). Without the fit bound the job stays left out although it would fit — the gap of the cache record that exists before P9 (R3) — and the test asserts only that this is the same with and without the argument, so that a fix of the gap does not break it |
| T6, T10, T11 | exist | — |
| T8, T9, T12, T3, T4 | P9a / P9c | `p9-implementer-report.md` §16 |

### 14.4 Findings that needed no change

- **R3 / G3** (a job of one kind is cached as without the argument): accepted; documented since the second pass (N17),
  pinned by T7 and by the row of `TestAllocateOrderRetryUnschedulableJobCache`.
- **R4 / G4** (no kinds with `deviceshare`, `resource-strategy-fit`, `tdm`, `task-topology`, `numa-aware`, `usage`,
  `extender`): accepted and documented with the list; auditing `deviceshare` is the first follow-up (not done here).

## 15. Variant measured, not adopted: bisection of a doubling that ends the retry (G2)

The coordinator asked for one experiment, scratch only: a variant of the rule that, when a doubled promoted set ends
the retry in a candidate, tries the sizes between the last size and the doubled one by bisection before the candidate
is given up. **Nothing of it is committed; the committed rule is the design's.** Evidence:
`evidence/p9b/differential/variant-bisection.txt` (numbers), `variant-bisection.patch` (the change against
`e39182339`, `order_retry.go` only), `evidence/p9b/harness/variant.sh` and `variant-analyse.py`. The runs took 12
minutes (14:42–14:54 UTC), one process after the other, cap 16G, at most 960 sessions per process.

**The variant.** `promotedSubJobs.next` keeps the state before a step that doubled a kind from *h* to
min(2*h*, *m*) promoted SubGroups. When that step ends the retry — the order with the doubled set is taken for tried
and what follows ends the retry, or the trial with the doubled set fails and the next step ends it — it goes back to
that state and makes the step again with (*h* + doubled) / 2 SubGroups of the kind. A trial that has another SubGroup
of the kind blocked gives up the lower half, any other result the upper half; an order that was tried is not tried
again; when no size is left the candidate ends with the reason it had. A bisection adds at most ⌈log₂ *h*⌉ trials to
a candidate, beyond the step bound D.

**What was measured.**

| Scenarios | P9c | P9b | Variant |
|---|---|---|---|
| The analyst's family `kinds` (its harness; a job has two policies whose SubGroups have the same pods; 10 seeds × 240 scenarios × 4 sets = 9,600 sessions per tree): job-sessions placed by the retry | 188 | 152 | **156** |
| … that P9c's retry places and the tree does not | — | 36 | **32** |
| … that P9b's retry places and the tree does not | — | — | **0** |
| … trials of the retry | 5,000 | 2,088 | 2,088 |
| … task attempts | 340,468 | 304,274 | 304,313 (+0.013 %) |
| … most retries in a candidate | 8 | 7 | 7 |
| My families (7,520 scenarios × 6 sets = 45,120 sessions), against P9b | — | — | placements, task states, messages and node resources **identical** in all 47 chunks; +60 task attempts in `kinds` (6 sessions), none elsewhere |
| The retry tests of P9b | — | pass | pass, except the three rows of T5 "three of four SubGroups of a kind are not tried first", in which the variant places the job |

My runs of P9c and P9b on the analyst's family give its baseline exactly (188, 152, 36 lost, 4 gained).

- **Recovered:** the 4 job-sessions that the doubling loses (seed 8, scenario 79, in the four sets: the rack ends
  `{5, succeeded}` instead of rack and zone `{4, step_bound}`) — all of that mechanism in these scenarios.
- **Not recovered:** the other 32 of the 36 (8 scenarios): jobs whose SubGroups are of one kind and whose pods differ
  in size; the retry ends with `promoted_subgroup_blocked_again` without a trial. A bisection does not touch them;
  they are the first mechanism of §14.1.
- **Lost against P9b:** nothing.
- **Cost:** the bisection is entered in 4 of 2,400 scenarios. In three it costs one trial more, which fails (+12
  trials, +103 task attempts in 12 sessions); in the fourth it places the job in the rack and saves the four trials of
  the zone (−12 trials, −64 task attempts). In my families it is entered in 6 of 45,120 sessions and changes no outcome.

**What this says, and what it does not.** In what was measured the bisection is cheap, loses nothing, and closes the
second mechanism of the known limit; it leaves the first, which is 8 of the 9 scenarios with a lost job. Not
examined: kinds of eight or more SubGroups, where a bisection takes two or three trials per doubling (no family has
such a job that ends on a doubling); whether "another SubGroup of the kind blocked → more of the kind first, anything
else → fewer" is the best reading of a failed trial; and how the step bound D, which the bisection exceeds, would be
logged and counted. It is listed in §11 as a refinement for the user to decide.
