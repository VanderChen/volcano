# review-response-research-round6：提名节点与"重试预算"的先例调研

日期：2026-11-14。读取方式：只读源码或官方文档，未修改任何仓库，未创建 issue/PR/评论。临时克隆（`/tmp/r6-research-clones`）已删除；`/tmp/vc-r6-*` 只读未动。

## 0. 调研范围与方法

目标基线是上游 `volcano-sh/volcano` master。dev-1.14 分叉未并入上游，只作"分叉参考"，放在各节单独的子节里。

| 对象 | 固定版本 | 读取方式 |
|---|---|---|
| volcano-sh/volcano master | `d423e427c`（2026-11-11） | `/tmp/vc-r6-up` 里用 `git show HEAD:<path>`、`git grep HEAD`、`git log -S`；该工作树有未提交原型补丁，未读 |
| 分叉 dev-1.14 | `7947e8756` | `/tmp/vc-r6-dev0` 只读 |
| kubernetes/kubernetes | `v1.37.0`、`v1.38.0-beta.0`（`c84d7e9aecd0…`） | `gh api …/contents?ref=<tag>` |
| kubernetes/enhancements | `72907deaa85eae6e208bc95c5f74dd27c1911345` | KEP-5278、KEP-5732、KEP-4671 |
| kubernetes-sigs/kueue | `v0.20.6`（`aec6f78a1569`） | 浅克隆 |
| NVIDIA/KAI-Scheduler | `v0.19.0`（`2305acfc348c`） | 浅克隆 |
| koordinator-sh/koordinator | `v1.8.0`（`989ca85c62ab`） | 浅克隆 |
| apache/yunikorn-core | `v1.10.0`（`d345f41c50c4`） | 浅克隆 |
| SchedMD/slurm | `slurm-26-05-6-1`（`0002176197616b…`） | `backfill.c`；另读 slurm.schedmd.com 的 `slurm.conf`、`sdiag` 手册 |
| Hadoop | CapacityScheduler 文档（"stable"页面显示为 3.3.5） | 文档 |
| 论文 | LDS（IJCAI 1995）、SWO（JAIR 10, 1999） | 官方 PDF / arXiv:1105.5454 |

检索手段：上游用 `git log -S`/`git grep`，GitHub 用 `gh search issues/prs --repo volcano-sh/volcano`（短关键词：`NominatedNodeName`、`nominated`、`NominatedHyperNode`、`SubGroupAffinity` 等），竞品用关键词 grep 加读代码。

## 1. 结论摘要

1. **上游守卫的来源。** 上游 `nodeNameSet` 叶集合守卫随 PR #5250（gang-aware eviction，2026-05-28 合入）进入 master，提交 `2c8c641be`。没有独立 issue 描述"提名节点跨拓扑域泄漏"。守卫的动机在 PR 里只是一行 "defense in depth"。
2. **仅看域成员关系，覆盖不了"部分可用的域"。** 上游守卫只判断"提名节点是否属于本轮候选域的节点集合"（`allocate.go:1024-1033`）。当前 PodGroup 级 required 反亲和是"候选域整体合法/非法"，所以成员判断够用。设计文档提出的 SubGroup 反亲和会让候选域"部分可用"，此时需要"可用区域 = 候选域节点 − 被 required 反亲和排除的节点"，守卫要对这个集合做判断。上游代码和设计文档都没有这一层（见 §3.5）。
3. **kube-scheduler 的先例与此一致。** 提名节点只是"先试"，仍要过全部 Filter；不在当前 placement 内就被忽略（`evaluateNominatedNode` + `GetNodeInPlacement`）。KEP-5732 的"提名 placement 优先"只在本轮生成的合法 placement 里挑，不创造新的候选。
4. **竞品没有真正对应的"沿用旧节点"捷径，有的都要再验证。** YuniKorn 的预留节点在复用前重新跑 predicates，并检查是否仍在可行节点集内。KAI 把 NominatedNode 当作节点打分项，节点仍要先落在当前节点集并过 `FittingNode`。Kueue 对已存在的 TopologyAssignment 先检查是否过期，再把替换限定在原域内。Koordinator 的 reservation nominator 是另一个概念（见 Q4）。
5. **没有任何"预算"与"重试"采用与原型相同的口径。** 各系统计数单位不同：Slurm 在昂贵试算开始前计一次，每个 job 一次，与成败无关；YuniKorn 在前置条件通过后、执行前计，与成败无关，同一计数器在一次 queue pass 内被多个 app 共用，并把"预算耗尽"写进拒绝原因；kube-scheduler/YARN 是"找到 N 个成功项就停"，失败不计，最坏工作量不受限。
6. **预算在多遍之间的处理。** 先例支持"一个共享计数器跨多处调用"（YuniKorn、Slurm 的循环计数器）。也支持"多层子预算，但每个子预算以总预算为上限"（Slurm 的 `bf_max_job_user` 等，配置校验要求 ≤ `bf_max_job_test`）。"每遍各自清零、不给总上限"没有先例。
7. **LDS 与 SWO 的计数。** 论文里每个探针/每次构造都计入，没有"失败得早就不计"的口径。LDS 的上界是"每条路径偏离启发式的次数"（discrepancy），不是尝试次数。

## 2. Finding 1：提名节点是否绕过 required 约束

### Q1. 上游守卫的引入者、问题陈述、相关 issue

**已核实（commit / PR）**

- 引入守卫的提交：`2c8c641be` "scheduler: gang-aware eviction follow-ups"（Victor Zhou，2026-05-12）。该提交同时引入 `allocateFromNomination`、`validateNomination` 和 "pin gang to nominated hyperNode in allocate"。它属于 PR #5250 "scheduler: gang-aware eviction implementation"（作者 vzhou-p，合入提交 `6163856ab`，2026-05-28）。
  - 命令：`git -C /tmp/vc-r6-up log -S'nodeNameSet' -- pkg/scheduler/actions/allocate/allocate.go`
- 后续两个提交：
  - 9819a450a / PR #5440（2026-06-16 合入）"honor subJob.NominatedHyperNode for job without hard topology constraint"。
  - 691bd2d88 / PR #5476 "persist and prioritize subJob.NominatedHyperNode across cycles"。
- PR #5440 的问题陈述：<https://github.com/volcano-sh/volcano/pull/5440>
  > "In the next scheduling cycle, the `allocate` action is expected to honor that nomination as a fast path so the freed-up resources are not stolen by another job."
  - 它还写明"未命中时回退到常规路径，strictly additive"。这解决的是"提名被浪费"，不是"提名泄漏出域"。
- 更早的"优先考虑提名节点"逻辑来自 SataQiu 的 `638226de4`（PR #4079，issue #3491 "record the norminated node for pod and consider it first in next cycle"）。该版本没有守卫，与 dev-1.14 相同。

**上游当前代码**（`volcano-sh/volcano@d423e427c`，`pkg/scheduler/actions/allocate/allocate.go`）

- `allocateResourcesForTasks` 从 :933 开始。
- 节点列表：:938-955，`nodes = QueueNodeFilterFn(queue, RealNodesList[hyperNode])`。
- `nodeNameSet`：:957-962。
- 守卫：:1024-1033，注释原文 "Only honor it when the nominated node belongs to this iteration's leaf set (defense in depth against cross-domain leaks)"。不在集合内时落到 :1036-1038，对 `nodes` 做常规 `ph.PredicateNodes`。
- `allocateFromNomination` 在 :777-843，`nominationSatisfiesHyperNodeConstraints` 在 :845-864。
- `validateNomination` 在 :866-917，依次检查：`ssn.Allocatable`、非空 `NominatedNodeName`、`leafNodeNames.Has`、`ssn.Nodes`、`PrePredicateFn`、`PredicateNodes`。
- `invalidateSubJobNomination` 在 :919-931。
- `NominatedHyperNode` 在 `pkg/scheduler/actions/allocate/recorder.go:95-98` 提交成功后清除。

**已核实（域级判断）**

- `pkg/scheduler/framework/hyper_node_candidate.go:29-85` 的 `HyperNodeContainsNomination`：对启用的 gradient 插件取 `DomainsContaining(nodes)` 的交集。函数注释是 "checks whether all enabled gradient plugins allow a common domain covering pinned"。
- 设计文档 `docs/design/group-topology-affinity.md:547`（§6.6 第 7 项）原文：
  > "`NominatedHyperNode` is a planning hint, not an authorization to bypass current constraints. Allocation validates only domains that cover the nominated Nodes, requiring a common eligible domain across plugins… A stale nomination is cleared before normal gradient search resumes."

**测试覆盖**

- `allocate_test.go` 约 5950-6060 覆盖 `validateNomination`，包括 "outside leaf set"、"not in ssn.Nodes" 等用例。
- 没有找到对 `allocateResourcesForTasks` 里守卫的专门单测。`BuildPodWithNominatedNodeName` 只用于 `preempt_test.go`；`allocateResourcesForTasks` 的测试在 `allocate_test.go:6945` 与 `dry_run_placement_test.go`。

**是否有"提名节点跨拓扑域泄漏"的 issue**

- 没有找到。搜索：`gh search issues/prs --repo volcano-sh/volcano` 使用 `NominatedNodeName`、`nominated`、`NominatedHyperNode`、"nominated node topology"、"nominatedNodeName hyperNode"，无直接命中。
- 相近但不同主题：
  - #6058（closed）：提名指向已删除节点，Pod 永久 Pending。
  - #5131（closed）：gang 任务被 `TaskEligibleToPreempt` 误挡。
  - #6196（open）：回滚的 Pipeline 候选反复触发 Pod 状态更新，其中 `NominatedNodeName` 为空。
  - #5044（open）：Pipelined 任务处理提案。
- 结论只能说"没找到"，不能说"不存在"。

**SubGroup affinity / anti-affinity API 在上游的状态**

- 只存在于设计文档，未实现。
  - `docs/design/group-topology-affinity.md:364`：SubGroup 类型 "are specified only in this design; they are not included in the current Go API, CRD schema, OpenAPI definitions, or generated clients."
  - CRD `scheduling.volcano.sh_podgroups.yaml:251` 只有 `topologyAffinity`（`podGroupAntiAffinity`）；`TopologyAffinitySpec` 目前只有 `PodGroupAntiAffinity`。
- 跟踪 issue：<https://github.com/volcano-sh/volcano/issues/5347>（open，wangyang0616，2026-05-28）
  - Task 1（框架与 allocate 基础）[x]。
  - Task 2（podGroupAntiAffinity 与插件、`TopologyOccupancyIndex`）[x]，对应 PR #5349，2026-10-09 合入，提交 `c2aa350bd`。
  - Task 3（SubGroup 级 affinity/anti-affinity、SubJob gradients）[ ] 未做。
- 相关：#5365（v1.16.0 roadmap）、#5751（LFX xPU 拓扑）；#6137 与 PR #6213（preferred 项遇到未知 `topologyTierName`）；PR #6182（open）。
- 搜索 `SubGroupAffinity`、`SubGroupAntiAffinity`、`subGroupPolicy affinity`、`topologyAffinity`，未发现已实现的 SubGroup 级 API 或代码。

**分叉参考（dev-1.14，`7947e8756`）**

- 没有守卫、`validateNomination`、`NominatedHyperNode`，也没有 gangpreempt/gangreclaim。
- `pkg/scheduler/actions/allocate/allocate.go:926-929` 在全体 `ssn.Nodes` 里查提名节点。

### Q2. 谁设置 `NominatedNodeName`，何时会指向允许域之外

**上游 master**（`d423e427c`）

- 唯一写入 API 的地方是 `SchedulerCache.taskUnschedulable`（`pkg/scheduler/cache/cache.go:1204-1256`）。
  - 仅当 `nominatedNodeName` 非空且与现值不同才通过 `StatusUpdater.UpdatePodStatus` 写入，再 `syncTaskPodToCache`。
  - 注释（:1216-1221）说明从不用空值覆盖。Volcano 从不通过 API 清空该字段（issue #6058 已指出这一点）。
  - 调用点：`cache.go:1833-1838`（对 Allocated/Pending/Pipelined 任务循环）。
- 值的来源：`pkg/scheduler/api/job_info.go:983-1012` 的 `TaskSchedulingReason`。对 `Pipelined` 状态，仅当 `liveCtx.Status == Pipelined && NodeName != "" && EvictionOccurred` 才取 `liveCtx.NodeName`。
- `EvictionOccurred` 由 `Statement.Pipeline(task, node, evictionOccurred)` 设置（`pkg/scheduler/framework/statement.go:160-174`）。调用者：
  - `preempt.go:414`、`preempt.go:528`（true）；
  - `reclaim.go:253`；
  - `utils/simulate.go:268`（gang 驱逐，`victimsPresent`）；
  - `allocate.go:1267`（false，所以普通 allocate 的 pipeline 不产生提名）。
- gang 驱逐动作 `gangpreempt`/`gangreclaim` 调 `utils.ApplySubJobNominations`（`pkg/scheduler/actions/utils/util.go:97-115`）写 `SubJobInfo.NominatedHyperNode` 并标记 job 为 dirty。持久化在 `cache.go:1905`，`sub_job_info.go:55-59, 161-163, 288`。
- 读取方：`allocate.go`（见 Q1）；`preempt.go:457-496` 的 `nominatedNodeEligibleToPreempt`（节点已不在会话里则允许常规抢占；predicate 返回 `UnschedulableAndUnresolvable` 也允许；有 terminating 受害者时的保护）。

**上游修复历史**

- PR #6066（2026-10-12 合入）"correct NominatedNodeName lifecycle and preempt eligibility"，修复 #5131 与 #6058。
  - 之前：被丢弃的 gang 尝试会泄漏陈旧提名，因为 `TaskSchedulingReason` 用 `LastTransaction` 快照推导提名。现在改用 live transaction。
  - 回移：#6086、#6087、#6088（issue），#6090（release-1.14 PR）。
- issue #5044（open）写明 NominatedNodeName 只是"在会话结束时部分设置"，缓存层没有 pipeline 持久化。

**可能让 Pending Pod 的 NNN 落在 PodGroup 约束允许的域之外**（以下是读代码推出的场景，未在集群上复现）

1. 上一轮持久化过提名，其后另一个 PodGroup 占用了该域。字段从不被 Volcano 清空，提名会过期。
2. 拓扑、约束、PodGroup 或节点标签后来变了。
3. 回滚泄漏：master 上已由 #6066 修，但 dev-1.14 没有该修复。
4. 外部组件写入。KEP-5278（`keps/sig-scheduling/5278-nominated-node-name-for-expectation/README.md:296`）写明：
   > "intended as read-only for components other than kube-scheduler. However there are no measures preventing other actors from overwriting the field."

**分叉参考（dev-1.14）**

- 写入：`preempt.go:400`、`:487`（true）；`reclaim.go:243`；`allocate.go:1190`（false）；`statement.go:471`（false，恢复路径）。
- `pkg/scheduler/api/job_info.go:830-858`（`ctx.EvictionOccurred` → 提名 NodeName，取自 `LastTransaction` 快照，没有 #6066 的修复）。`pkg/scheduler/cache/cache.go:1028-1058`，调用点 `:1623-1628`。读取方 `preempt.go:424`。
- 因为没有成员检查（`allocate.go:926-929`），上述场景在分叉上会直接落到域外，这是由代码推出的，未复现。

### Q3. kube-scheduler 与 KEP-5278

**`kubernetes/kubernetes@v1.37.0`，`pkg/scheduler/schedule_one.go`**

- :665-677 `findNodesThatFitPod`：
  > "'NominatedNodeName' can potentially be set in a previous scheduling cycle as a result of preemption. This node is likely the only candidate that will fit the pod, and hence we try it first before iterating over all nodes."
  - 若提名节点上得到非空的可行节点就直接返回，否则落到遍历全部节点。
- :722-753 `evaluateNominatedNode`：对提名节点跑 `findNodesThatPassFilters`（全部 Filter 插件）加 extender。
  - 用 `sched.nodeInfoSnapshot.GetNodeInPlacement(nnn)` 取节点（:735-739）。注释：
    > "It's not an error if NNN is in the cluster but not in the placement. This can happen during the pod group placement scheduling cycle, where we simulate multiple potential placements."
  - 此时返回 `nil, nil`，提名节点在当前 placement 之外被忽略。
- :864-892 `numFeasibleNodesToFind`：找到足够多可行节点就停。
- :166 `clearNominatedNode`；:1296-1304 NNN 更新逻辑。

**`v1.38.0-beta.0`，`pkg/scheduler/algorithm_podgroup.go`**（PodGroup 级 placement 算法）

- :478-512：独立 PodGroup 先评估包含提名节点的那个 placement，`nominatedPlacement`（:806-830）只在恰好一个 placement 含提名节点时走快速路径，重叠则回到常规搜索。
- 提名 placement 本身是本轮 `RunPlacementGeneratePlugins`（:457）生成的候选之一。提名只是排序，不能创造候选。
- :514-539：提名 placement 不可行才继续评估其他 placement。
- `evaluatePlacement`（:762-787）在 placement 里跑完整的逐 pod 算法，Filter 照常执行。

**KEP-5278**（`kubernetes/enhancements@72907deaa85e`，`keps/sig-scheduling/5278-nominated-node-name-for-expectation/README.md`）

- :298：
  > "Scheduler interprets `NominatedNodeName` as a suggestion for optimal placement for a pod. If at the beginning of a scheduling cycle NNN is set (e.g. to `N1`), the scheduler will start the scheduling attempt with trying to place the pod on `N1`."
- :302：
  > "Pods does not fit on `N1` (or `N1` is invalid). Scheduler restarts the scheduling cycle, ignoring NNN value. Filtering, Scoring and other phases get executed… If the pod is deemed unschedulable, scheduler clears NNN field…"
- :708-709（Non-goal）：
  > "`NominatedNodeName` is just a hint for scheduler and doesn't represent a hard requirement"
- :770-775：
  > "It's a hint that we want scheduler to take into account… If it was an external component, it's just a hint that may even be ignored."
- :394 的 NOTE：v1.35 更新撤回了"失败后不清空"，调度器又回到失败后清空 NNN。:826-842 与 :861-870 描述的是更早的外部组件设计，引用要谨慎。

**KEP-5732**（同一提交，topology-aware workload scheduling）

- :456-463 "Respecting NominatedNodeName in Placement Selection"；:560-563：
  > "Placements containing the pods' `NominatedNodeName` are evaluated first and a PodGroup nominated to a placement is not moved elsewhere while it still fits."
- 这是"先试、仍要 fit"的语义，不是授权。

### Q4. Kueue、KAI、Koordinator、YuniKorn：是否有类似捷径，是否重新验证

检索范围：各仓库按 `nominat|reserv|previous|replacement` 等关键词 grep 加阅读调用链。"没有找到"不等于不存在。

- **Kueue v0.20.6：没有 `NominatedNodeName` 的使用。** 有一个"已存在的 `TopologyAssignment` 复用/替换"路径，会重新验证：
  - `pkg/cache/scheduler/tas_flavor_snapshot.go:1107-1124` `findReplacementAssignment`：先 `isTopologyAssignmentStaleIgnoringNodes`（:1374-1386，原有分配里某个叶域已不在快照里就判过期并报错），再算 `requiredReplacementDomain`；required 拓扑下该域无法确定则直接失败（:1122-1124）。
  - 替换被限定在原域内：:2907 与 :2998 用 `BelongsTo(requirements.requiredReplacementDomain)` 过滤叶节点。
  - 对一个 PodSet 组整体落在故障节点上的情形重新整体放置（:936-951）。
- **KAI v0.19.0：** `pkg/scheduler/plugins/nominatednode/nominatednode.go:29-43`。
  - 只是节点打分项：`task.Pod.Status.NominatedNodeName == node.Name` 时加 `scores.NominatedNode`（`pkg/scheduler/plugins/scores/scores.go:14`，值 10000000）。
  - 打分只作用于当前节点集内的节点。`actions/common/allocate.go:181-187` 先 `OrderedNodesByTask(nodes, task)`，再逐个 `ssn.FittingNode(task, node, …)`，所以提名节点不在当前域节点集内就不会被考虑，在内也要过适配检查。
  - 拓扑插件 `subSetNodesFn`（`plugins/topology/job_filtering.go:34-116`）把每个候选域的节点与上层节点集对应的 `validNodes` 取交集（:49、:103-113）。这是"可用区域 = 候选域 ∩ 上层已限定集合"的现成做法。`lowestCommonDomainID` 的细节我没有读，这是据 :49 与 :103-113 的推断。
- **Koordinator v1.8.0：**
  - `pkg/scheduler/plugins/reservation/nominator.go` 的 nominator 是"在已选定节点上挑 Reservation"，不是给 Pod 选节点。
  - `NominateReservation`（:348-419）只在 `state.nodeReservationStates[nodeName]`（本轮 Filter 阶段算出）里挑。:368-371 有一个内存中的"先前提名的 reservation"短路，会跳过 `RunNominateReservationFilterPlugins`。
  - `AddNominatedReservation`（:63-105）在记录时检查 Pod 未被调度、reservation 仍 active。
  - 网络拓扑求解器 `pkg/scheduler/plugins/coscheduling/core/network_topology_solver.go:63-85` 逐个候选拓扑节点试 `distributeOfferSlot`，满足即返回，无次数上限。`calculateNodeOfferSlot`（:113-158）对每个节点跑 Filter 插件（:131 `RunFilterPluginsWithNominatedPods`），该函数的实现我没有读。
- **YuniKorn v1.10.0：** 预留节点是最接近的先例，复用前重新验证。`pkg/scheduler/objects/application.go:1569-1665` `tryReservedAllocate`：
  - `preAllocateConditions(true)` 得到可行节点集，预留节点不在其中就 `skipReservedNode`（:1619-1635）。
  - 对预留节点调用 `tryNode(reserve.node, ask, true)`（:1636），第三个参数 `doPredicateChecks=true`。
  - 否则在其他节点试（`tryNodesNoReserve`，:1694-1737）。

## 3. Finding 2：预算计数

### Q5. 各系统如何定义并执行预算

**Volcano 自身（上游 `d423e427c`）**

- 在 `pkg/scheduler`、`docs/design` 里 grep `retryBudget|maxRetries|maxAttempts|attemptBudget|trialBudget|maxTrials`：上游和 dev-1.14 都没有命中。上游 allocate 里没有找到 per-job 的试算/重试上限。
- 节点采样：`pkg/scheduler/util/scheduler_helper.go:54-75` `CalculateNumOfFeasibleNodesToFind`（`PercentageOfNodesToFind`、`MinNodesToFind`、`MinPercentageOfNodesToFind`）。`pkg/scheduler/util/predicate_helper.go:41-61` 的 `PredicateNodes`：找到目标个数的可行节点就停，单位是"可行节点数"。
- 抢占候选：`pkg/scheduler/actions/preempt/preempt.go:55-56, 68-79, 601-621` `calculateNumCandidates`（`minCandidateNodesPercentage` 默认 10，`minCandidateNodesAbsolute` 默认 1，另有 `maxCandidateNodesAbsolute`），单位是 dry-run 要找到的候选节点数。
- gang 驱逐：`pkg/scheduler/actions/gangpreempt/gangpreempt.go:31-36, 42-43, 65-69, 143-187`（`gangreclaim` 同）的 `maxDomains` 默认 8，注释是 "caps the number of candidate hyper-node domains scanned per starving preemptor"。
  - `actions/utils/util.go:59-95` 的 `PickDomainsFromGradients`/`GetCandidateDomains` 对有序候选列表截断。
  - **单位是候选列表里的域数，不是试算次数。** 域内 `BuildNominationPlanInDomain` 在每个 bundle 前缀步骤调用一次，没有次数上限（`gangpreempt.go:162-184`）。
  - PR #6182（open）指出"不可行的 HyperNode 也计入该上限"，`block-1..8` 都不可行时 `block-9` 永远不被提供，PR 改为先过滤不可行再截断，关联 issue #6169。这是"计数单位 = 列出的候选"造成饥饿的先例，注意它是未合入 PR。
- 设计文档 `group-topology-affinity.md:485`、`:544`："No plugin may independently truncate its candidate set before intersection"，先求交集再施加单个全局 `maxDomains`。

**kube-scheduler**

- `findNodesThatFitPod`（`v1.37.0 schedule_one.go:864-892`）：找到 N 个可行节点就停，不可行节点不计数。
- 抢占 `MinCandidateNodesPercentage/Absolute`：`pkg/scheduler/apis/config/types_pluginargs.go` 的 `DefaultPreemptionArgs` 注释写明默认 10% 与 100 个节点，公式 `numCandidates = max(numNodes * minCandidateNodesPercentage, minCandidateNodesAbsolute)`。执行在 `pkg/scheduler/framework/preemption/preemption.go:483-485`：`nvcSize > 0 && nvcSize+vcSize >= candidatesNum` 时 `cancel()`。**只有成功的候选计数**，没有候选时会把所有节点都试一遍。
- PodGroup placement：`v1.38.0-beta.0 algorithm_podgroup.go:684-697`、`:699-730`。
  - `numPlacementsToFind` 默认 1；有 PlacementScore 插件时由 `numFeasiblePlacementsToFind` 算出。`percentage == 0` 时自适应：`max(5, 100 - numAllNodes*9/500)`，`numAllNodes` 是各 placement 的节点数之和（:716-725）。
  - 循环里 `if len(successfulResults) >= numPlacementsToFind { break }`（:535-537），**只统计成功的 placement**。失败的 placement 都要评估。顺序随机打乱（`randShufflePlacements`，:676-680）。
  - KEP-5732 :443-452 "Limit on the Number of Checked Placements"：`PercentageOfPlacementsToScore`，默认自适应，"interpolates from 100% for very small clusters to 10% for clusters with 5000 nodes, with a hard lower bound of 5%"。
  - KEP-5732 :167-168 Non-goal："To support complex multi pod dependency resolution with backtracking or parallel processing in the initial version."；:212-213："We support only sequential processing of pods within a PodGroup, avoiding complex backtracking or parallel processing."
  - KEP-4671（gang-scheduling）里 grep `backtrack` 没有命中。
- DRA structured allocator：`pkg/scheduler/apis/config/types_pluginargs.go` 的 `FilterTimeout`，每节点的时间上限，默认 `DynamicResourcesFilterTimeoutDefault = 10 * time.Second`；设 0 则关闭。超时返回 Error 而不是 Unschedulable（`dynamicresources.go:1063-1070`），注释：
  > "Timeouts are potentially transient. Return Error so the pod retries via backoff instead of sitting in the unschedulable queue waiting for a cluster event."
  - `allocator_stable.go` 里有回溯搜索，在 `v1.37.0` 的该文件里我没有找到步数上限（grep `limit|steps|timeout` 没有命中）。

**Kueue TAS（v0.20.6）**

- 没有回溯，也没有尝试次数上限。`findTopologyAssignment`（`tas_flavor_snapshot.go:1495+`）单遍贪心：`findLevelWithFitDomains` 失败就 `return nil, nil, reason`（:1644-1653）。
- 在 `pkg/cache/scheduler/tas*.go` 与 `pkg/scheduler/flavorassigner/tas_flavorassigner.go` 里 grep `backtrack|maxAttempts|retry budget|trial` 没有命中。
- 文档 `site/content/en/docs/concepts/topology_aware_scheduling.md:412-418` 把 BestFit/LeastFreeCapacity 称为 "greedy packing strategies"。

**KAI Scheduler（v0.19.0）**

- 有回滚加换下一个域：`pkg/scheduler/actions/common/allocate.go:62-70`（`allocateSubGroupSet`）和 `:132-140`（`allocatePodSet`）对 `nodeSets` 逐个 `stmt.Checkpoint()` → 试 → 失败则 `stmt.Rollback(cp)`。
- 没有上限：`for _, nodeSet := range nodeSets` 遍历 `SubsetNodesFn` 返回的全部有序候选域。在 `pkg/scheduler` 里 grep `maxDomains|MaxDomains|max.*Attempt|MaxCandidate` 没有命中。
- 子组嵌套：`allocateMembersOnNodes`（:78-97）里任一成员失败即整个 nodeSet 失败，由上一层回滚。没有跨成员的回溯。

**Koordinator（v1.8.0）：** 网络拓扑求解器是"算每个节点的 offer slot，排序候选域，第一个满足的即返回"，没有重试预算。

**YuniKorn（v1.10.0）**

- `pkg/scheduler/objects/queue.go:48` `maxPreemptionsPerQueue = 10`，注释 "maximum number of asks to attempt to preempt for in a single queue"。
- `queue.go:1705-1724`：`TryAllocate` 在叶子队列入口设 `preemptAttemptsRemaining := maxPreemptionsPerQueue`，指针传给该队列所有 app 的 `app.tryAllocate`。**同一队列同一轮内被多个 app 共用。**
- `application.go:1667-1690` `tryPreemption`：
  - `*preemptionAttemptsRemaining == 0` 时记录并返回，`ask.LogAllocationFailure(common.PreemptionMaxAttemptsExhausted, true)`（常量在 `pkg/common/errors.go:44`，"Preemption max attempts exhausted"）。
  - `CheckPreconditions` 失败时**不扣减**。
  - 前置条件通过后、`NewPreemptor(...).TryPreemption()` 之前 `*preemptionAttemptsRemaining--`，**与抢占是否成功无关**。
- 同一 `tryAllocate` 内有两处调用共用同一指针：`application.go:1205`（`nodesTried=false`）与 `:1242`（`nodesTried=true`）。周围逻辑我没有读。

**Slurm**（官方手册 slurm.schedmd.com/slurm.conf.html；源码 `slurm-26-05-6-1`，`src/plugins/sched/backfill/backfill.c`）

- `bf_max_job_test`：
  > "The maximum number of jobs to attempt backfill scheduling for (i.e. the queue depth)… Until an attempt is made to backfill schedule a job, its expected initiation time value will not be set." 默认 500。
- 源码里真正与上限比较的是 `job_test_cnt`（:226 声明，:2285 每轮重置，:2447-2453 比较并 `_set_bf_exit(BF_EXIT_MAX_JOB_TEST)`）。**只在 `:3177-3181` 增加**，正好在 "this is the time consuming operation"（`_try_sched`）之前，且靠 `already_counted` 保证**每个 job 只计一次**。
- 之前被 `_job_exceeds_max_bf_param` 跳过的 job（:2775）不扣。
- 另有一个诊断计数 `bf_last_depth++`（:2725-2727）对每个被检查的 job 计数，与预算计数是两个计数器。`sdiag` 手册对应 "Last depth cycle"（"counts every job even if that job can not be started due to dependencies or limits"）与 "Last depth cycle (try sched)"（"counts only jobs with a chance to start using available resources"）。
- `bf_max_time`：
  > "The maximum time in seconds the backfill scheduler can spend (including time spent sleeping when locks are released) before discontinuing, even if maximum job counts have not been reached."
  - 源码 :2478-2481 与 :2846-2848 用 `BF_EXIT_TIMEOUT`。
- `bf_max_job_user`、`bf_max_job_part`、`bf_max_job_user_part`、`bf_max_job_assoc`：手册均写 `Max: bf_max_job_test`，并建议 "Set bf_max_job_test to a value much higher than bf_max_job_user"。源码有校验（:833 error，:861、:888、:905 warning）。
- `bf_yield_interval`：释放锁的间隔（默认 2 秒），不是预算。
- `max_sched_time`：主调度循环的墙钟上限（默认 2 秒），手册 NOTE：
  > "If this timeout is reached, some low priority pending jobs will not be evaluated, which can leave their reason for pending as 'None' until they can be evaluated in a future scheduling cycle."

**YARN CapacityScheduler**（Hadoop 文档，页面显示 3.3.5）

- `yarn.scheduler.capacity.per-node-heartbeat.maximum-container-assignments`：
  > "the maximum amount of containers that can be assigned in one NodeManager heartbeat. Default value is 100… Set this value to -1 will disable this limit."
- 计数单位是"已分配的容器"（成功），不是尝试。另有 `maximum-offswitch-assignments` 默认 1。
- 多节点放置（multi-node placement）我没有读。

### Q6. 多个搜索阶段共用预算 vs 分别预算；"预算耗尽"如何向用户报告

**共用与分层**

- 共用一个计数器跨多个调用点或多个 app：YuniKorn（queue 级 pass，见 Q5）；Slurm 的 `job_test_cnt` 在一轮中被主循环与 :3580 的复查共用。
- 分层子预算，每层以总预算为上限：Slurm 的 `bf_max_job_user` 等与 `bf_max_job_test`；配置校验强制"子预算 ≤ 总预算"。
- 单一全局上限、先求交集再截断：Volcano 设计文档 :485/:544。
- 每遍清零、没有总上限并放大暴露：这一做法我没有找到先例。

**"搜索不完整/预算耗尽"的报告**

- YuniKorn：把 `PreemptionMaxAttemptsExhausted` 写入该 ask 的失败日志。
- DRA：超时作为 Error 状态，与"不可行"区分，并说明可重试。
- Slurm：源码内部记录退出原因（`BF_EXIT_MAX_JOB_TEST/TIMEOUT/…`，经 `_set_bf_exit`）；在我读到的 `sdiag` 手册里没有找到对应字段；`max_sched_time` 到期则未评估的 job 的 pending 原因可能为 'None'（反面例子：没有明确报告）。
- kube-scheduler：失败消息 `"0/%d placements are available, first placement status: %s"`（`v1.38.0-beta.0 pkg/scheduler/types.go:222`；`numPlacements` 在 :166 注释为 "the number of generated placements"），报告的是"生成的 placement 总数"，不是"尝试次数"。因为只对成功计数，失败时所有 placement 都被评估，所以该消息不会隐藏被截断的搜索。

### Q7. LDS 与 SWO 的计数

- **LDS**（Harvey & Ginsberg, IJCAI 1995, "Limited Discrepancy Search"，<https://www.ijcai.org/Proceedings/95-1/Papers/080.pdf>）
  - 受限的是每条路径上的 discrepancy（偏离启发式的决策点）个数 z，不是尝试次数。第 3 节：第一轮 z=0 等同 1-samp，下一轮至多一次偏离。
  - 第 3 节：
    > "Since each iteration of LDS-PROBE limits the number of discrepancies to z instead of restricting the search to those nodes with exactly z discrepancies, iteration n reexamines the nodes considered by previous iterations"
    - 重复探索也计入成本。
  - 第 3 节：
    > "the number of nodes expanded by LDS with a discrepancy limit of z is bounded by d^{z+1}"
    - 总成本按"扩展的节点数"计。
  - 第 4.2 节：
    > "we define a probe to be a search until a dead end is reached for isamp or LDS"
    - **到死胡同才结束的探针也算一次探针。** 论文用 "number of probes" 度量成本。
- **SWO**（Joslin & Clements, JAIR 10 (1999) 353-373，arXiv:1105.5454）
  - 每次迭代都"from scratch"构造一个完整解，结束于 "termination condition"。
  - 实验里 "swo terminated after 1000 iterations"。
  - 结论部分（印刷页 368）：
    > "the greatest threat to the scalability of swo is that it constructs a new solution from scratch on each iteration."
  - 构造一次就计一次迭代，没有"构造到一半发现不行就不计"的口径。
  - 我用 `pdftotext` 取的文本里没有可靠的章节编号，只能确定 :368 页。

### Q8（可选）：全有或全无的测试

- **kube-scheduler** `test/integration/scheduler/podgroup/podgroup_test.go`（`v1.38.0-beta.0`）：`TestPodGroupScheduling`（:46）里有 "gang schedules when pod group and resources are available"（:126）、"gang waits for quorum to start, then schedules"（:174）、"gang waits for pod group, then for resources, then schedules"（:199）。是场景用例，不是"全部或没有"的性质断言。
- **KAI** `pkg/scheduler/actions/allocate/allocateTopology_test.go`：`:166` "could not schedule on first domain due to affinity, goes to next"、`:644` "job remains pending as no available rack can be found"。这两个是"回滚后换域"与"整体失败"的场景测试。`allocate_subgroups_test.go:101` "partial allocation" 是测 MinAvailable 部分分配。
- **Kueue**：`pkg/scheduler/scheduler_test.go` 里的 `PartialAdmission` 用例测的是特性开启时允许部分准入，方向相反。
- 在 Kueue/KAI 的上述测试目录、k8s `test/integration/scheduler/podgroup` 里按 `all-or-nothing|partial|rollback` 扫描，没有找到显式的"要么全放、要么都不放"不变量断言，也没有性质测试或差分测试。这只是有限范围的扫描。

## 4. 对设计的含义

### 4.1 Finding 1：提名节点必须先落在当前候选域的"可用区域"内

**先例支持什么**

- 提名只是排序或先试，必须仍通过全部过滤：kube-scheduler `evaluateNominatedNode` 与 KEP-5278 :298/:302/:708；KAI 把它做成打分项并要求在当前节点集内；YuniKorn 复用预留节点前重新跑 predicates 并检查可行节点集；Kueue 复用旧 `TopologyAssignment` 前先判过期，替换限定在原域内。
- 提名不能创造候选：kube-scheduler 的提名 placement 来自本轮 `RunPlacementGeneratePlugins`；KEP-5732 :560-563 "evaluated first"。
- 上游已有守卫（`allocate.go:1024-1033`）和 `validateNomination`（:866-917）；设计文档 §6.6 第 7 项（:547）已把规则写成"hint, not authorization"。
- 在"候选域 ∩ 上层节点集"里取子集：KAI `job_filtering.go:103-113`。

**上游守卫够不够**

- 对当前上游已有的 PodGroup 级 required 反亲和，够用。候选在 `satisfiesAntiAffinity`（`pkg/scheduler/plugins/group-topology-affinity/group_topology_affinity.go:260-272`）里整体合法或非法，更粗的候选取不到该 tier 的祖先（`hyper_node_index.go:125`）而被拒（:206-243）。守卫比较 `nodeNameSet`（候选域叶节点集合）足以保证提名节点所在域合法。
- 对设计文档提出的 SubGroup 级反亲和，不够。
  - 根据 `group-topology-affinity.md:452`，同一 Job 里先前 SubJob 的试放置对后面可见。
  - 候选域可能比 term 所在 tier 更粗，其中部分子域被排除，这时"属于候选域叶集合"不等于"可用"。
  - 上游守卫用的 `nodes` 只经过 `QueueNodeFilterFn`（队列级过滤），不包含反亲和排除。`PredicateNodes` 在这里没有补这个漏洞，因为上游的反亲和是在候选层面执行的，不是 per-node predicate（依据 :206-272，未单独验证每个 predicate 插件）。
- 因此设计要补的是：提名验证应针对"可用区域 = 候选域节点 − 被 required 反亲和排除的节点"。排除集合要包含同一次试放置里前面 SubGroup 的暂定放置。这个集合同时用于节点列表和提名检查，而不是只对候选域叶集合做成员判断。KAI 的 `validNodes` 交集是可参考的写法。
- 上游在 hard-topology 路径用 `HyperNodeContainsNomination` 做插件级别的域覆盖判断，可以承担部分工作。no-hard-topology 路径（PR #5440 加入）只有成员判断。这是据代码阅读的推断，未做测试。

**没有先例的地方**

- 没有任何竞品或上游代码处理"提名节点位于候选域内但被同 Job 其他子组的反亲和排除"。
- 上游对 `allocateResourcesForTasks` 守卫没有专门单测。

### 4.2 Finding 2："预算 4"到底限制什么

**先例支持什么**

- 计数应在昂贵试算开始时发生，并与成败无关：Slurm 在 `_try_sched` 前、每 job 一次（`already_counted`）；YuniKorn 在前置条件通过后、`TryPreemption` 前。这与原型 (b)"跑过试放置但首个子组放不下就不计"相反。
- LDS/SWO 里每个探针或每次构造都计，包括到死胡同才失败的。
- 两遍共用一个预算：YuniKorn 同一指针在多处调用；Slurm 的轮计数器。要分遍暴露，则按 Slurm 的做法给总上限，子预算 ≤ 总预算。
- 向用户报告耗尽：YuniKorn 的 `PreemptionMaxAttemptsExhausted`；DRA 的超时返回 Error 而非 Unschedulable。

**没有先例的地方**

- 每遍重置的计数器（原型 (a)）没有先例。
- "只对成功计数"的口径（kube-scheduler 的 `numFeasibleNodesToFind`/placement 数、抢占候选、YARN 的容器数）限制的是"找到几个成功项后停"，不限制失败尝试的数量，所以不能作为"尝试次数上限"的依据。
- 竞品（Kueue、KAI、Koordinator）没有任何尝试次数上限，KAI/Koordinator 遍历所有候选域。Volcano 的 `maxDomains` 计的是候选域数，不是试放置次数（#6182 说明这一口径会造成饥饿）。

## 5. 未能核实或没有找到

- 上游 `volcano-sh/volcano` 里没有找到"提名节点跨拓扑域泄漏"的 issue。检索范围见 Q1。
- 没有找到上游 allocate 里的 per-job 试算上限（grep `retryBudget|maxRetries|maxAttempts|attemptBudget|trialBudget|maxTrials` 无命中）。
- 没有读 `/tmp/vc-r6-up` 里未提交的原型补丁（`rank_verify.go`、`scope_repair.go`、`framework/probe_scope.go`）。
- 没有在集群上复现 dev-1.14 的越域放置，只是由代码推出。
- Koordinator 的 `RunFilterPluginsWithNominatedPods` 实现、KAI 的 `lowestCommonDomainID`、YuniKorn `application.go:1195-1250` 周围的逻辑没有读。
- Slurm 的 `sdiag` 手册里没有找到 `BF_EXIT_*` 对应的展示字段；该退出原因是否有其他展示位置没有核实。
- YARN multi-node placement 没有读。
- DRA structured allocator 在 `v1.37.0` 的 `allocator_stable.go` 里没有找到步数上限，只看到超时机制。
- Q8 只是有限范围的关键词扫描，不能据此断言这些项目没有性质测试。
- SWO 论文文本里没有可靠的章节编号，只能给出印刷页 368 的引文。
- KEP-5278 :826-842、:861-870 描述的是被撤回的早期设计，引用需谨慎。