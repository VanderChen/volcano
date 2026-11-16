# 第六轮：客户行为与回归分析（behavior-regression-analysis-round6）

> 角色：customer behavior and regression analyst（第六轮）。只写本报告，不改产品代码，不改 DESIGN.md。
> 状态：**完成**（2026-11-14）。各节按 A → E 的顺序写完即落盘。

## 0. 范围与方法

**范围。** 第六轮的两项行为变更：提名节点的前置条件（评审第 1 条）、重试预算的口径（评审第 2 条）；探针加固作为回归覆盖（第 4 条）；Kind 计划按基线拆分（第 5 条）；两项变更的升级与回滚。定理措辞（第 3 条）是文档修改，不在本报告内。按用户 2026-11-14 的说明，**上游 main `d423e427c` 是交付目标，dev-1.14 `7947e8756` 只是参照**；dev-1.14 的观察都放在单独的小节或单独的列里。

**三类证据分开标注。**

| 类别 | 内容 | 标注 |
| --- | --- | --- |
| 静态分析 | 读代码，行号对应固定提交的只读工作树：`up0:` = `/tmp/vc-r6-up0`（上游未修改），`up:` = `/tmp/vc-r6-up`（上游 + 第六轮原型），`dev0:` / `dev:` = `/tmp/vc-r6-dev0`、`/tmp/vc-r6-dev`（dev-1.14 未修改 / + 原型）。这四个工作树我只读，没有写入，没有在里面跑任何东西 | 【静态分析】或表里的"静" |
| 引用的测试 | `evidence/round6/`、`evidence/round2/` 里已有的日志。我没有重跑 | 【测试，引自日志】 |
| 我自己跑的测试 | 两个探测文件，在我自建的两个工作树里运行，见下 | 【我自己跑的测试】 |
| Kind | **没有。本报告没有任何结论在 Kind 集群上验证过** | — |

**我自己跑的测试。**

| 探测 | 工作树 | 命令 | 结果 | 日志 |
| --- | --- | --- | --- | --- |
| `subagents/review-behavior-round6/zz_probe_behavior_round6_test.go`（BR6-1） | `/tmp/r6-behavior-dev` = dev-1.14 `7947e8756` + `probes/prototype-round6-dev-1.14-7947e8756.patch` | `go test ./pkg/scheduler/actions/allocate/ -count=1 -run 'TestBehaviorR6' -v` | PASS，10 秒 | `subagents/review-behavior-round6/br6-1-dev114-prototype.log` |
| `subagents/review-behavior-round6/zz_probe_behavior_round6_upstream_test.go`（BR6-U1 至 U4） | `/tmp/r6-behavior-up` = 上游 `d423e427c` + `probes/prototype-round6-upstream-master-d423e427c.patch` | `(ulimit -v 30000000; go test ./pkg/scheduler/actions/allocate/ -count=1 -run 'TestBehaviorR6' -v)`，U4 单独再跑一次 | PASS，6 秒 | `subagents/review-behavior-round6/br6-u-upstream-prototype.log` |

说明：

- 这两个探测里，测试通过表示"结果与我读码得出的预测一致"，不表示行为正确。BR6-U3 的头一版有两条预测落空（我以为提名会被采用，实际没有），查明原因后改了场景和预测，经过写在 A.7 第 3 点和 F9。
- 每次只跑一个测试进程，只选我自己的测试，没有跑整套上游探测。dev-1.14 那一次和上游的第一次运行发生在收到"加 30 GB 虚拟内存上限"的要求之前，没有加 `ulimit`；之后的每一次都加了。
- 两个自建工作树在报告写完后已删除（`git worktree remove --force` + `prune`）。除本报告和 `subagents/review-behavior-round6/` 下的四个文件外，我没有在工作区里创建或修改任何东西。
- 没有运行项目的单元测试套件、lint 或代码生成；没有改产品代码，没有改设计文档。

**DESIGN.md 的版本。** 任务开始时说明 DESIGN.md 尚未按第六轮更新。我工作期间它被修改了（文件时间 08:36），§4.4 增加了"提名节点只是提示"一段，§4.5 改成了"发起即计数、一个作业一个计数"，§7、§8、§9.1、§9.2 也相应改了。A、B 两节的正文是对照代码和日志写的；G 节的发现以 08:36 的版本为准，已经写进该版本的内容不再作为发现重复提出。

## A. 提名节点（nominated node）

约定：`up0:` = `/tmp/vc-r6-up0`（上游 `d423e427c`，未修改）；`up:` = `/tmp/vc-r6-up`（上游 + 第六轮原型，行号是打补丁后的工作树）；`dev0:` / `dev:` 同理（dev-1.14 `7947e8756`）。alloc.go = `pkg/scheduler/actions/allocate/allocate.go`。

### A.1 上游：谁写、何时清、allocate 怎么用【静态分析，已逐条核对】

**`status.nominatedNodeName`（Pod 级）**

| 环节 | 位置（up0） | 事实 |
| --- | --- | --- |
| 唯一写 API 的地方 | `pkg/scheduler/cache/cache.go:1204-1256` `taskUnschedulable`，调用点 `:1838`（`RecordJobStatusEvent` 里对 Allocated / Pending / Pipelined 三类任务循环） | 只有新值非空且与现值不同才写（`:1221`）。**从不用空值覆盖**（注释 `:1216-1220`）。写入时同时发一条 `FailedScheduling` 事件（`:1240`），并把 Pod 同步回缓存（`:1248-1250`） |
| 值从哪来 | `pkg/scheduler/api/job_info.go:983-1012` `TaskSchedulingReason` | 只有任务当前事务状态是 `Pipelined`、`NodeName` 非空、`EvictionOccurred` 为真时才给出节点名 |
| 谁置 `EvictionOccurred` | `pkg/scheduler/framework/statement.go:160-174` `Statement.Pipeline(task, node, evictionOccurred)` | 调用者：`preempt.go:414`、`:528`（真）；`reclaim.go:253`；`actions/utils/simulate.go:268`（gang 驱逐，有受害者时为真）；alloc.go `:1267`（**假**，普通 allocate 的 pipeline 不产生提名）；`statement.go:469`（恢复时沿用原值） |
| 清除 | alloc.go `:919-931` `invalidateSubJobNomination` | 只把会话里 `task.Pod.Status.NominatedNodeName` 置空（内存），不写 API。**Volcano 没有任何路径通过 API 清掉这个字段**。Pod 绑定到别的节点后，字段是否被 kube-apiserver 清掉取决于集群版本，本轮没有核实 |
| 其他读取方 | `preempt.go:316`、`:460-496` `nominatedNodeEligibleToPreempt` | 提名节点还在、谓词通过、节点上没有"因抢占而正在终止的低优先级 Pod"时，任务**可以再次进入抢占** |

**`SubJobInfo.NominatedHyperNode`（子组级，仅上游）**

| 环节 | 位置（up0） | 事实 |
| --- | --- | --- |
| 写 | `actions/utils/util.go:97-115` `ApplySubJobNominations`，由 `gangpreempt.go:133`、`gangreclaim.go:135` 调用 | 候选域来自 `GetCandidateDomains`（`util.go:85-95`）和 `simulate.go:93`，都以 `PurposeEvict` 取 gradient |
| 持久化 | `cache.go:1905` | 写回调度器缓存，不是 API 字段 |
| 清除 | `recorder.go:95-98`（提交后）；alloc.go 非 HyperNode 路径提交后；alloc.go `:919-921`（校验失败）；`sub_job_info.go:161-163`（子组缩到 0） | — |
| allocate 的使用 | alloc.go `:230-237`（带提名的作业进"nominated"队列，先于其他作业处理）；`:417`、`:600` 调 `allocateFromNomination`（`:781-843`） | `nominationSatisfiesHyperNodeConstraints`（`:845-864`）→ `framework/hyper_node_candidate.go:29-85` `HyperNodeContainsNomination`；再 `validateNomination`（`:873-917`）：逐任务检查队列配额、`NominatedNodeName` 非空、**在提名域的叶节点集合内**、节点在会话里、PrePredicate、Predicate。任何一步不过 → 整个子组的提名作废，回到常规搜索，V(3) 日志写明哪一步 |

**常规路径的守卫**：alloc.go `:957-962` 用候选域经 `QueueNodeFilterFn` 之后的节点列表建 `nodeNameSet`；`:1024-1033` 只有提名节点在这个集合里、`FutureIdle` 够、谓词通过才用它；否则落到 `:1036-1038`，对候选域的节点列表做常规筛选。**提名被忽略时没有任何日志、事件或条件**。

分叉参考（dev0）：没有守卫、没有 `NominatedHyperNode`、没有 gang 驱逐动作。alloc.go `:926-930` 直接取 `ssn.Nodes[NominatedNodeName]`。`TaskSchedulingReason` 用的是 `LastTransaction` 快照（上游 PR #6066 的修复不在分叉里，见调研报告 Q2）。`preempt.go:138-141` 只跳过带 `networkTopology` 的作业。

**我核对后与调研报告不同或需要补充的两点**

- 上游的经典 `preempt` 也只跳过 `ContainsNetworkTopology()` 的作业（up0 `preempt.go:133`）。**只带 `topologyAffinity.podGroupAntiAffinity`、不带 `networkTopology` 的作业可以被经典抢占提名**，而经典抢占的候选是会话里通过谓词的全部节点（`preempt.go:298-336`），不看任何域。所以"提名指向被反亲和排除的域"在上游不需要"过期"或"外部写入"，调度器自己就能产生。
- 上游提名被忽略后 API 字段一直留着。代码注释（`cache.go:1230-1231`）写明 cluster-autoscaler 会因为这个字段而在扩容时忽略该 Pod。

### A.2 上游 main：前后对照

场景取 HB2/HB4 加提名（探测 NM6）：tier-2 域 A（z0）已被匹配的 PodGroup 占用，B、C 空；作业 4 个 Pod、required PodGroup 反亲和 tier 2；每个 Pod 的 `nominatedNodeName` 都指向 A 里空闲的节点 `z0-r01-n0`。

| | 现行上游 | 步骤 6 + 只检查"提名节点在候选域之下"的守卫 | 步骤 6 + 前置条件（第六轮原型） |
| --- | --- | --- | --- |
| 证据 | 测试：`evidence/round6/upstream-baseline-probes.log`（HB2/HB4 0/4；NM1–NM3 0/20 违规） | 测试：`upstream-prototype-nomination-mutation.log`（把 `nodeNameSet` 挪到 `nodesInScope` 之前的一次性变异） | 测试：`upstream-prototype-all-probes.log` 里的 NM5/NM6（我没有重跑）；静态：up alloc.go `:1086-1093`、`:1159-1165` |
| 落位 | 0/4。没有 Pod 进 A | 4/4，其中 **1 个 Pod 落在 A 的 `z0-r01-n0`**（HB2、HB4 两种模式都是）。required 反亲和被违反 | 4/4，全部在 B、C。A 里 0 个 |
| Pod / PodGroup 状态 | PodGroup `Inqueue`/Pending，`4/4 tasks in gang unschedulable`；Pod `Unschedulable` | PodGroup Running；没有任何错误或告警——**违规是静默的** | PodGroup Running |
| 提名怎么样了 | 被忽略，API 字段保留 | 被采用 | 被忽略；绑定后 API 字段仍是 `z0-r01-n0`（Volcano 不清） |
| 抢占者 Pod | 不落在它抢占的节点上，继续 Pending | 落在它抢占的节点上，但该节点不合法 | 不落在它抢占的节点上；落到 B、C 里别的节点。A 里被驱逐出来的资源空着 |
| 成本 | — | 与右列相同 | 每次 `allocateResourcesForTasks` 多建一个节点名集合（现行已有，只是换了输入）；每个带提名的任务一次集合查找 |
| 结论 | — | **回归（硬约束违规）**。这就是前置条件必须写进步骤 6 的原因 | 相对现行：**预期变更**（0/4 → 4/4）；提名的处理**不变**（现行也忽略它） |

其他提名情形（都是静态分析，除注明外没有测试）：

| 提名节点 N 的位置 | 现行上游 | 步骤 6 + 前置条件 | 判定 |
| --- | --- | --- | --- |
| 在当前候选域内、在可用域内 | 先试 N；`FutureIdle` 够且谓词过就用 N | 相同（up alloc.go `:1159-1165` 与 up0 `:1027-1033` 只差集合的输入） | 不变。**抢占者仍落在它抢占的节点上**。主线探测只测了反向（提名指向被排除的域）；正向情形由我的探测 BR6-U1 补测，见 A.7（F2） |
| 在别的候选域里 | 试到包含 N 的候选时采用；别的候选不采用。最后哪个候选胜出由域分数决定 | 相同 | 不变 |
| 在被部分排除的父域之下、被排除的部分里 | 父域不是候选（现行按名字过滤），N 不在任何候选里，忽略 | 父域是候选，N 不在可用节点里，忽略 | 提名处理不变；作业本身由不可调度变为可调度（预期变更） |
| 节点已不存在 | `ssn.Nodes` 查不到，忽略（`:1029`）；抢占侧 `preempt.go:466-471` 允许重新抢占 | 相同 | 不变 |
| `NominatedHyperNode` 快速路径 | 见 A.4、A.7 | 见 A.4、A.7 | 见 A.4、A.7 |

**"Pending + 再抢占"是不是循环**【静态分析，未测】

- 涉及的是经典 `preempt`（以及 `reclaim`，我只 grep 了 `reclaim.go`，没有看到对拓扑作业的跳过，没有深入读）。gang 驱逐按 `PurposeEvict` 的 gradient 选域，不会提名到被排除的域（见 A.4）。
- 经过：抢占者 P 的作业只带 required PodGroup 反亲和。周期 1，经典抢占在域 X 的节点 N 上驱逐受害者，P 被 pipeline 到 N，写入提名。X 可能在抢占时就已被排除（经典抢占不看域），也可能之后才被另一个 PodGroup 占用。周期 2 起，allocate 忽略提名；别处没有容量时 P 保持 Pending。受害者终止期间 `nominatedNodeEligibleToPreempt` 挡住再次抢占（`preempt.go:488-494`）。受害者消失后 P 又可以抢占：节点打分若仍把 N 排第一，N 上资源已够，不驱逐任何人，只是又 pipeline 一次（`evictionOccurred=false`，`preempt.go:393-414`）；若排第一的是另一个带受害者的节点 M，就**再驱逐一批**。M 在被排除的域里时，这一批同样白白驱逐。
- 结论：**现行上游已经如此**（现行守卫同样忽略域外的提名），步骤 6 没有引入它，也没有修它。步骤 6 之后，这类作业多了"落到可用域里别的节点"这条出路，循环出现的条件比现行更窄（只剩可用域里确实没有容量的情形）。但设计 §7"抢占、回收使用的候选"一行只说到 gang 驱逐的候选域，没有说经典 `preempt` / `reclaim`。只要经典抢占不看可用域，"为一个永远用不上的节点驱逐"就一直存在（F3）。

### A.3 静默忽略提名是否可以接受

先例（调研报告 Q3、Q4，我没有重查）：kube-scheduler 的 `evaluateNominatedNode` 在提名节点不在当前 placement 时返回 `nil, nil`，不报错，转去遍历全部节点；Pod 最终不可调度时它会清掉 `nominatedNodeName`。上游 `validateNomination` 每一种不通过都有一条 V(3) 日志，然后作废提名。上游常规路径的守卫什么都不写。

我的判断分三层：

1. **逐候选的忽略必须是静默的（事件、条件层面）。** 它每个周期对每个候选发生一次，写事件会刷屏，并且在某个候选里被忽略不代表最终没被采用。
2. **要有日志。** 与 `validateNomination` 对齐：V(3)/V(4) 一行，写明任务、提名节点、原因类别（不在候选域内 / 在候选域内但不在可用域内 / 被同伴排除）。现行上游这里没有日志，排查"为什么抢占者没落在它抢占的节点上"只能靠读代码。
3. **Pod 在周期结束时仍然 Pending，并且它的提名在所有候选里都因为 required 约束被忽略时，要给用户一个原因。** 理由：Volcano 不清 API 字段（`cache.go:1216-1221`），autoscaler 会因为这个字段不为它扩容（`cache.go:1230-1231` 的注释）。运维看到的是"Pod Pending，`nominatedNodeName` 指着一个有空闲资源的节点，没有任何解释"。建议放进 §4.6 的决策记录和不可调度消息（一句"提名节点 X 被 required podGroupAntiAffinity 排除，未采用"），并加一个计数指标。**是否在这种情况下清掉 API 字段是 API 可见的行为变化，应作为待决定事项单列**，不要夹在步骤 6 里默认做（F4）。

### A.4 `NominatedHyperNode` 快速路径与可用域（上游）

【静态分析；其中三条结论另由我的探测 BR6-U3 验证，见 A.7】

- **`allocateFromNomination` 不经过 `nodesInScope`。** up alloc.go `:910-972`：叶节点集合直接取 `ssn.RealNodesList[pinned]`（`:928-939`），`validateNomination`（`:1002-1047`）只对这个集合做成员检查。
- **那一刻 `alloc.scopeNodes` 已经设好。** `allocateForJob` 在 `:519` 调 `setScope`，之后才进入 `allocateForSubJob` → `:694-695` 的快速路径。非 HyperNode 路径（`:466-470`）上 `scopeNodes` 是 nil，但走这条路径的作业没有 required 拓扑约束（`RequiresHyperNodeAllocate()` 为假，up0 `job_info.go:1556-1559`）。
- **它现在仍然安全，靠的是同一个插件里的两种读法并存。** `HyperNodeContainsNomination` 对 group-topology-affinity 调的是 `AddHyperNodeCandidateFn` 注册的回调（up0 GTA.go `:67-91`），原型没有改它；它用 `satisfiesAntiAffinity`（`:262-272`）：候选在比较层没有祖先（即高于比较层）或祖先被占用就拒绝。所以被接受的提名域必然整体落在一个未被占用的 tier-t 域里，它的叶节点全部在可用域内。原型只把 `hyperNodeGradient` 的返回值标成了 `Scope: true`。
- **会拒绝合法的提名。** 提名域高于比较层（例如 B、C 的公共父域，任务的提名节点都在 B、C 里）时，按新语义合法，快速路径拒绝，整组提名作废，回到常规搜索。常规搜索能放下（作业在 nominated 队列里先处理），但逐 Pod 的提名已在内存里被清掉，不保证落回原节点。
- **这种提名目前产生不出来。** gang 驱逐以 `PurposeEvict` 取 gradient，原型对这个用途不启用可用域（up `session_plugins.go` 的 diff：`Scope: result.Scope && ProbeScopeUnion && purpose == api.PurposeAllocate`）。等 §7"抢占、回收使用的候选"一行实施之后才会出现。

对 DESIGN §7"上游的提名快速路径"一行的读法：

- "没有一次接受含被排除节点的提名"：按上面的读码，**结论在第六轮原型上仍然成立，而且是结构性的**（不依赖那 480 种组合）。但数字本身来自第二轮原型，第六轮没有重跑，表里应当写明。
- "8 处更严"：仍是对的读法，但应补一句它**目前不可达**、在抢占路径改用可用域之后变为可达。
- 需要改的是"本设计的要求"一栏：前置条件写的是"节点在过滤后的节点列表里"，快速路径却没有做这一步检查，安全性靠 GTA 的候选回调保持旧读法。实施时二者只能留一个：要么候选回调改成新语义，`validateNomination` 同时按 `scopeNodes` 检查成员；要么明确写"快速路径保持旧读法，更严，不接受跨比较层的提名域"。两种都要有单测（F5）。

### A.5 分叉参考：dev-1.14 上守卫改变了什么

【测试，引自日志，我没有重跑】`evidence/round6/dev114-baseline-probes.log`：未修改的 dev-1.14 上 NM1（硬拓扑）、NM2/NM3（required PodGroup 反亲和）、NM4（required SubGroup 反亲和）带提名时 20/20 违规。`dev114-prototype-nomination.log`（NM5、NM6）和 `dev114-prototype-relations-rl0-rl1-rl2-rl5-rl7.log`（RL7）：开 `nominationGuard` 后违规为 0，Pod 数不少。

【静态分析】守卫在 dev alloc.go `:1083`：`!alloc.nominationGuard || nodeInList(nodes, nominated)`，`nodes` 在 `:1031` 已经过 `nodesInScope`（作业可用域 + 子组排除集，`scope_repair.go:76-81`）。

- 普通作业（无拓扑）：`nodes` 是集群顶层域的全部节点（dev `framework/session.go:238-245`），守卫不起作用。**不变**。
- 带硬拓扑的作业：dev-1.14 的抢占跳过它们，调度器自己不会给它们写提名；提名只可能来自外部写入或残留。守卫把 NM1 这类违规变成合法落位。**预期变更（修复）**。
- 只带 `topologyAffinity` 的作业：可以被经典抢占提名。提名节点在被排除的域里 → 修复。提名节点合法、在某个候选里 → 试到那个候选时采用；别的候选胜出时 Pod 不落在提名节点上。现行是"无论试哪个候选都落在提名节点上"。**合法落位可能移动**，与上游现行一致，可以接受，但要写进变更说明。

**找到一例"现行合法、守卫单独打开后丢失"**（F1，探测见 A.6）：现行实现把带 required SubGroup 反亲和的子组隐含地限制在一个比较层的域里（§4.7.3 第一行）。提名节点恰好让子组的 Pod 落到候选域之外，绕开了这个隐含限制，得到一个**按约束定义合法**的跨域落位。守卫关掉这条旁路；如果步骤 9 的放宽读法没有同时打开，作业从可调度变为不可调度。

### A.6 我写的探测（dev-1.14 参照）

【我自己跑的测试】探测 `subagents/review-behavior-round6/zz_probe_behavior_round6_test.go`，日志 `subagents/review-behavior-round6/br6-1-dev114-prototype.log`。工作树是我自建的 `/tmp/r6-behavior-dev`（dev-1.14 `7947e8756` + 第六轮原型补丁），命令 `go test ./pkg/scheduler/actions/allocate/ -count=1 -run 'TestBehaviorR6' -v`，耗时 10 秒，PASS（PASS 表示五行都与我读码得出的预测一致）。

场景 BR6-1：1 个 zone、3 个机架、每机架 2 个 8 核节点，每个机架的 n1 已用 4 核。子组 a 两个 6 核 Pod，上限为 zone；子组 b 一个 2 核 Pod，上限为机架；a、b 在机架层 required 反亲和。每个机架空闲 12 核，过得了 a 的总量检查，但只放得下一个 6 核 Pod，所以 a 必须跨两个机架。提名：a-p0 → `z0-r00-n0`，a-p1 → `z0-r01-n0`，b → `z0-r02-n1`（三个提名本身都合法）。

| 配置 | 结果 | 落位 | 第二遍搜索 | 违规 |
| --- | --- | --- | --- | --- |
| 现行读法，无提名 | 0/3 | — | 0 | — |
| 现行读法，带提名，**无守卫** | **3/3** | a-p0=z0-r00-n0，a-p1=z0-r01-n0，b=z0-r02-n1 | 0 | 无（按约束定义检查） |
| 现行读法，带提名，**只开守卫** | **0/3** | — | 0 | — |
| 排序 + 资源必要条件，带提名，无守卫 | 0/3 | — | 0 | — |
| 先现行读法、再关系放宽 + 重试 4，带提名，开守卫 | 3/3 | 同第二行 | 1 | 无 |

读法：

- 第二行是一个**按约束定义合法**的落位，现行 dev-1.14 只有靠提名捷径才得到它（提名让 a 的第二个 Pod 落到候选机架之外）。第一行说明没有提名时现行调度不了，这正是 §4.7.3 第一行的漏解。
- 第三行：守卫单独打开，这个作业丢失。第五行：守卫与步骤 9 的放宽读法一起打开，作业保留，逐 Pod 落位相同。
- 第四行：**步骤 4 的资源必要条件单独打开也会丢掉它**（必要条件只数候选域内的节点）。DESIGN §8 步骤 4 一行写的"现在能调度的作业落位不变"在 dev-1.14 上对带提名的任务不成立；在上游成立，因为上游现行已有守卫。
- 限制：场景里 a 带 `networkTopology`，dev-1.14 的经典抢占会跳过这种作业，所以这些提名在分叉上只能来自外部写入或残留。子组不带 `networkTopology` 的变体（调度器自己就能产生提名）我没有测。只测了 3 个 Pod 的一个场景。

### A.7 我写的探测（上游 + 第六轮原型）

【我自己跑的测试】探测 `subagents/review-behavior-round6/zz_probe_behavior_round6_upstream_test.go`，日志 `subagents/review-behavior-round6/br6-u-upstream-prototype.log`。工作树是我自建的 `/tmp/r6-behavior-up`（上游 `d423e427c` + 第六轮原型补丁）。命令 `(ulimit -v 30000000; go test ./pkg/scheduler/actions/allocate/ -count=1 -run 'TestBehaviorR6' -v)`，只选这两个测试，耗时 6 秒，PASS。场景是 `probes/history` 的 A/B/C 三域（A 被占用；作业 required PodGroup 反亲和 tier 2；每节点放一个 Pod）。四个 Pod 的默认落位是 worker-0=z2-r01-n0、worker-1=z2-r00-n0、worker-2=z1-r01-n0、worker-3=z1-r00-n0，提名用的是相反的映射，所以"落在提名节点上的 Pod 数"能区分提名是否被采用。

**BR6-U1 / U2：常规路径，可用域打开（HB2、HB4，两种模式共 4 组，结果相同）**

| 提名 | 结果 | 落在提名节点上 | 落进 A |
| --- | --- | --- | --- |
| 无 | 4/4 | — | 0 |
| U1：四个 Pod 分别提名到 B、C 里的可用节点 | 4/4 | **4** | 0 |
| U2：worker-0 提名到 A 的空闲节点，其余同 U1 | 4/4 | 2 | 0 |

- U1 证实了前置条件的正向一面：容器是被部分排除的父域 `dc` 时，提名到可用节点的 Pod 仍然落在提名节点上。
- U2 里 worker-0 的提名被忽略，它按常规选点拿走了 worker-3 被提名的节点，worker-3 只好另选。**一个 Pod 的提名被忽略，可能连带让同一作业里另一个 Pod 的合法提名落空。** 对 gang 整体无害，但"抢占者落在它抢占的节点上"不是逐 Pod 的保证。

**BR6-U3：`NominatedHyperNode` 快速路径（测试在会话里直接设置该字段；集群上由 gangpreempt / gangreclaim 写入）。每行在可用域关、开两种配置下结果相同，除最后三行注明的以外。**

| 作业 | 条件 | 提名域 | 逐 Pod 提名 | 结果 | 落在提名节点上 | 落进 A |
| --- | --- | --- | --- | --- | --- | --- |
| 2 个 Pod | B 已满，PodGroup 没有 `minResources` | C（`z2`） | C 的两个节点，与默认相反 | 2/2，在 C，按默认映射 | **0** | 0 |
| 2 个 Pod | B 已满，`minResources` = 12 卡 | C | 同上 | 2/2 | **2** | 0 |
| 2 个 Pod | 同上 | A（`z0`）或 A 的机架 | A 的两个节点（资源上放得下） | 2/2，在 C | 0 | **0** |
| 4 个 Pod（HB2） | `minResources` = 24 卡；可用域打开时 `dc` 是唯一的 Job 级候选 | `dc` | B、C 的四个节点，与默认相反（按新语义合法） | 关：0/4；开：4/4，按默认映射 | **0** | 0 |
| 4 个 Pod（HB2） | 同上 | A 或 A 的机架 | A 的节点 | 关：0/4；开：4/4，在 B、C | 0 | **0** |

读法：

1. **快速路径没有接受过指向被排除域的提名**，包括 Job 级候选是被部分排除的父域 `dc` 的情形（最后一行）。与 A.4 的读码一致。
2. **按新语义合法的提名域 `dc` 被快速路径拒绝**（第四行），Pod 改按默认映射落位。这是 §7 所说"更严"的一个实例。
3. **第一、二行是我原先的预测落空之后才弄清的**（我预测第一行落在提名节点上，结果是 0）。原因：`allocateFromNomination` 在每个 Job 级候选域里都会被调用，校验不过就在 `defer` 里把提名整体作废（up0 alloc.go `:787-791`、`:919-931`）；而 `RecoverSubJobStatus` 只恢复 `AllocatedHyperNode`（up0 `recorder.go:117-131`），不恢复提名。于是**排在前面、不覆盖提名域的 Job 级候选会把提名清掉**，轮到覆盖它的候选时已经没有提名可用。PodGroup 没有 `spec.minResources` 时总量检查不筛掉任何候选（第一行）；设了之后别的候选被筛掉，C 成为第一个候选，提名才被采用（第二行）。这是上游现行的行为（可用域关着时结果相同），不是本设计引入的。它与本设计有两处交集：步骤 3 的排序会改变同层候选的先后；步骤 6 增加更宽的候选（排在后面，不会抢先）。我只在"原型开关全关、并列固定"的配置上测了，没有在未打补丁的上游上跑（F9）。

## B. 重试预算（retry budget）

### B.1 新旧口径，运维看到的是什么

【静态分析】上游原型 `up: pkg/scheduler/actions/allocate/scope_repair.go:224-345`（`repairJob`）、`:350-361`（`repairCharged`）；计数器 `alloc.repairUsed` 按作业记，在每次 `Execute` 开头清空（up alloc.go `:213`）。循环是 `for attempts < limit { attempts++ … }`，`limit ≤ repairBudget`。新口径（`repairCharge == ""`）下 `attempts` 只增不减，所以**一个作业一个周期启动的重试数 ≤ N 是代码结构保证的**，包括弹性 gang 在同一周期被多次放回队列（alloc.go `:453-456`）和"换层之前先重试"（`repairPerLayer`，同一个计数器）。旧口径在 `:315-317` 把"第一个子组就放不下"的尝试退回，这个上界不成立。

【测试，引自日志，我没有重跑】`evidence/round6/upstream-prototype-all-probes.log` 的 B1（`TestProto6B1RetriesPerJobAndCycle`，PASS）：

| 族 | 口径 | N | 调度成功 | 漏解 | 启动的重试 | 单个作业最多启动 | 超预算的作业数 | 重试后仍 Pending 的作业的任务试放数 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 混合（1200 个，982 可行） | 旧（退回） | 2 | 977 | 5 | 266 | 7 | 25 | 3843 |
| | 旧 | 4 | 978 | 4 | 363 | 7 | 14 | 4303 |
| | 旧 | 8 | 978 | 4 | 448 | 10 | 1 | 4855 |
| | 新（启动即计） | 2 | 976 | 6 | 211 | 2 | 0 | 3801 |
| | 新 | 4 | 977 | 5 | 339 | 4 | 0 | 4292 |
| | 新 | 8 | 978 | 4 | 446 | 8 | 0 | 4841 |
| 争用（1000 个，410 可行） | 旧 | 2 / 4 / 8 | 408 / 409 / 409 | 2 / 1 / 1 | 586 / 805 / 1004 | 6 / 6 / 9 | 50 / 14 / 3 | 12798 / 14354 / 16071 |
| | 新 | 2 / 4 / 8 | 408 / 409 / 409 | 2 / 1 / 1 | 531 / 790 / 1001 | 2 / 4 / 8 | 0 / 0 / 0 | 12649 / 14254 / 16035 |

（任务说明里给的初步数字与最终日志一致。）

| 运维关心的事 | 旧口径 | 新口径 | 判定 |
| --- | --- | --- | --- |
| N 的含义 | "计入预算的重试数"。实际启动数没有由 N 给出的上界（N=4 时实测到 7，N=8 时到 10） | **一个作业一个周期最多启动 N 次 Job 级重试** | 预期变更 |
| 每作业每周期的最坏工作量 | 常规搜索 + 不定次数的重试 | 常规搜索 + N 次重试。注意单位：一次重试是在一个候选域里把整个作业重放一遍，里面每个子组还要走自己的候选搜索。**N 不是任务试放次数的上界**，也不包含常规搜索 | 预期变更；文档要写清单位（F6） |
| 谁受损 | — | 靠"被退回的尝试"才调度成功的作业：前面有若干候选域，被提前的子组在里面连空域都放不下（旧口径下这些尝试免费），解在后面的候选域里并且需要不止一次调序。实测混合族 N=2、N=4 各少 1 个（977→976、978→977），N=8 相同；争用族三档都相同 | **已知代价**，小；N 调大一档可以补回 |
| 平均成本 | — | 失败路径任务试放数略降（混合 N=4：4303→4292；争用 N=4：14354→14254） | 不变（略好） |
| 预算用完时的状态文本 | 原型只在 trace 里记作业名（`rank_verify.go:122-124`）；PodGroup 条件里没有。重试全部失败后，`JobFitErrors`、`NodesFitErrors`、`LastTransaction` 恢复成常规搜索结束时的样子（`scope_repair.go:255-259`、`:337-340`），所以用户看到的文本与不开重试时相同 | 相同。§4.6 设计中的 `retry budget 4 used` 在新口径下才是字面上准确的（旧口径下"用了 4 次"时可能启动了 7 次） | 不变；新口径让文本可信 |
| 长期不可调度的作业的稳态成本 | 每个周期重复"常规搜索 + 重试"，没有跨周期记忆 | 相同，每周期的上界现在是确定的 | 不变 |

### B.2 与上游"不可调度作业缓存"的关系（§4.4）

【静态分析】重试里的拒绝记录并入了作业的拒绝记录（up `scope_repair.go:285-289`、`:310`，再由 alloc.go 末尾的 `recordJobRejections` 写入）。缺的一条规则：

- §4.4 只规定了"发生过提前停止 → 写不可缓存标记"。**预算用完（搜索未完成）没有对应的规则。** 预算用完的作业，它没被重试的候选域在常规搜索里都留下了拒绝记录，按现有规则它是可缓存的。
- 但并列键带轮次（§4.3.8），候选的先后每个周期可能不同，预算内轮到哪些候选域重试也就不同。这种作业可以在集群没有任何事件的情况下在后面的周期调度成功。缓存一旦把它挂起，就等不到这个机会。
- 新口径下预算更早用完，落入"搜索未完成"的作业只会更多（多多少没有测）。
- 建议：§4.4 补一句"预算用完的作业同样写不可缓存标记"，§9.1"插件兼容"一行补对应用例（F7）。缓存是 Alpha、默认关闭，所以这是低优先级，但不写就是一个潜在的"永远不再尝试"。

### B.3 两遍搜索（dev-1.14 参照）：共用还是分开

【静态分析】`dev: alloc.go:384-416`（`allocateForJob` 包装）、`:418-432`（`allocateForJobScoped`）、`scope_repair.go:224-337`。

- 第一遍：`ProbeSubJobRelations=false`，预算不变（`relationFallbackRetry` 为真时），计数从 `repairUsed[job]` 当前值开始。第一遍成功就返回。
- 第二遍：默认不动计数器，接着第一遍用剩的继续；`relationSecondBudget > 0` 时 `delete(alloc.repairUsed, job.UID)` 并把预算换成 S。
- 每一遍内部还可能有"先森林、再可用域"两次常规搜索（`:420-431`）。森林路径不记录可重试的候选（`:563`），所以每遍至多一次 `repairJob`。

**"没有步骤 9 时能调度的作业落位不变"在共用预算下是否仍成立**：成立，而且是结构性的。第一遍先用预算，它看到的计数器、预算、开关与没有步骤 9 的构建完全相同；第二遍只在第一遍返回 nil 之后才运行，只能用剩下的。弹性 gang 的多次调用也不破坏它：没有步骤 9 时第一次调用失败就不会有第二次调用。前提是第一遍带重试（`relationFallbackRetry` 为真），产品化时不应保留"第一遍不带重试"这个选项。测试侧：`evidence/round6/dev114-prototype-relations-rl6-spanning.log`（第六轮原型，默认共用）跨域族仍是 317 → 461、丢失 0、落位变化 0。混合族的 RL6 和两族的 RL8 日志在我写报告时只有文件头（测试还在跑），**我没有 RL8 的数字**。

**能否超出上界**

| 情形 | 结论 |
| --- | --- |
| 默认（共用），严格 gang | 不能。两遍合计 ≤ N |
| 默认（共用），弹性 gang 同一周期多次调用 | 不能。计数器按作业、按周期 |
| `relationSecondBudget = S > 0`，严格 gang | ≤ N + S，与注释一致 |
| `relationSecondBudget = S > 0`，**弹性 gang 同一周期多次调用** | **可以超过 N + S**。每次调用里第一遍失败后都会 `delete` 计数器（`:409-411`），第二遍每次都拿到新的 S；后一次调用的第一遍又从前一次第二遍的计数接着算。没有测试覆盖（RL8 的作业都是严格 gang，据探测源码 `zz_probe_relations_round6_test.go` 的生成器判断）（F8） |
| 常规搜索本身 | 不在 N 之内。步骤 9 让失败路径多出 1 次常规搜索（同时走"先森林、再可用域"的作业多出 2 次） |

**评审说的"2.4 倍"在共用预算后几乎没变。** 同一份日志：现行不能调度的 283 个场景里，任务试放数"排序 + 重试 4"是 2354，"两遍（第一遍带重试 4）"是 5721，仍是 2.43 倍。多出来的主要是第二遍的常规搜索，不是重试。这 283 个里有 144 个被第二遍调度成功，所以这个比值混着"买到了 144 个作业"的成本和"两遍都失败"的纯开销；后者要看 RL8。设计里应当把两者分开报，并明说 N 只管重试（F6）。

**共用预算下第二遍可能拿不到重试。** 第一遍失败时往往已经把 N 用掉大半。第二遍主要靠它自己的常规搜索；跨域族 461 个在共用后一个没少，说明这一族不依赖第二遍的重试。运维没有办法单独给第二遍加预算：调大 N 先喂第一遍。可选的两种做法及代价：

| 做法 | 上界 | "没有步骤 9 时落位不变" | 运维理解成本 |
| --- | --- | --- | --- |
| 共用，第一遍优先（第六轮默认） | N | 保持 | 一个数；但"搜索未完成"的文本要说明预算花在哪一遍 |
| 第二遍有自己的 S，总上限 N+S 写明 | N+S（修掉 F8 之后） | 保持 | 两个数；与 Slurm"子预算 ≤ 总预算"的先例一致（调研 Q6） |
| 从 N 里给第二遍预留一部分 | N | **不保持**：第一遍的预算变小，靠重试调度的作业可能改由第二遍处理、落位改变 | 一个数，但违反 §4.7.5 的保证 |

我的建议是保留第六轮默认，等 RL8 出数后看第二遍因预算不足而漏掉的作业有多少，再决定要不要第二种。第三种不要用。

## C. 探针加固作为回归覆盖

### C.1 harness 的检查与调度器的实际行为是否一致

【静态分析】`probes/common/zz_probe_harness_test.go:321-339`：对会话里每个作业，只看 `Pod.Status.Phase == Pending` 的任务；状态不是 `Pending` 且 `NodeName` 非空的算"已放下"；`MinAvailable >= len(Tasks)`（严格 gang）且"已放下数大于 0、小于待放数"时报错。

调度器一侧（up0）：

- `allocateResourcesForTasks` 结尾（alloc.go `:1097-1112`）：`SubJobReady` 或 `SubJobPipelined` 才返回 statement，否则 `Discard`。`Discard` 把任务状态改回 `Pending` 并清空 `NodeName`（`framework/statement.go:352-370`）。
- Job 级：`JobReady` 才 `Commit`（任务变 `Binding`）；`JobPipelined` 而未就绪时 statement **既不提交也不丢弃**（alloc.go `:395`、`:425` 的注释 "do not commit stmt when job is pipelined"），任务以 `Allocated` / `Pipelined` 状态带着节点名留在会话里。
- 所以严格 gang 在会话结束时只应有两种形态：全部 `Pending`，或全部非 `Pending`。harness 的判定与此一致，"任务状态非 Pending 且有节点名"覆盖了 `Allocated`、`Pipelined`、`Binding` 三种。

**判断：对当前这批探测，检查是对的，没有发现误报。** 下面是它看不到的和将来可能误判的。

| 情形 | 会不会漏报 / 误报 | 说明 |
| --- | --- | --- |
| 严格 gang、全新作业 | 不会 | 当前全部探测属于这一类 |
| **弹性 gang**（`MinAvailable < len(Tasks)`） | **漏报** | 整个检查被跳过。"放下了 1 个但没到 `MinAvailable`"查不出来。应改为按 `MinAvailable` 判定：`已放下 > 0` 且 `已运行 + 已放下 < MinAvailable` 即为部分落位 |
| 带 SubGroup 策略的弹性作业 | 漏报 | 不检查子组一级的下限（`subGroupSize`、`minSubGroups`）。一个大小为 2 的子组只放下 1 个，Job 级下限却已满足时查不出来 |
| 已有运行中 Pod 的作业扩容（`MinMember` 等于总数） | 不会误报 | 只数 Pending 的 Pod；就绪判定把运行中的算进去，部分落位同样是异常 |
| 已有运行中 Pod、`MinMember` 小于总数 | 跳过 | 属于弹性，同第二行 |
| 多作业会话 | 不会 | 逐作业判定 |
| **Pipelined 但没有绑定的作业** | **把"没有调度"算成"调度成功"** | 这种作业所有任务都非 `Pending`，harness 认为完整，探测再用 `len(placement) == total` 记为成功。当前场景里没有正在终止的 Pod，`FutureIdle` 等于 `Idle`，不会出现 Pipelined；一旦探测引入真实抢占（D.3）就会出现。实施阶段的仓库内测试必须用绑定结果断言（`uthelper.TestCommonStruct` 的 `ExpectBindMap` / `ExpectBindsNum` / `ExpectPipeLined`），不能用会话里的任务状态 |
| 带调度门控的 Pod、`MinMember` 大于已创建的 Pod 数 | 不会误报 | 这些作业本来就放不下任何 Pod |

`relCheck`（`probes/relations-dev114/zz_probe_relations_test.go:201-214`）在返回的映射上先断言 0/N 或 N/N，再查合法性。合法性检查器 `illegalPlacement`（`probes/prototype2/zz_probe_round2_test.go:271-370`）的范围：**只算 CPU**（不算内存、Pod 数、扩展资源），节点选择器，PodGroup 反亲和（写死在 tier 2），子组和作业的硬层上限；不查污点。对现有场景够用（场景只用 CPU 或"卡"区分容量；用"卡"的 HB 场景靠的是另外的域前缀检查）。实施阶段的检查器要按资源向量算。

### C.2 实施阶段上游 main 需要的仓库内回归测试

都在 `volcano-sh/volcano` 仓库内，断言用绑定结果。前六条对应第六轮的两项行为变更，是必须的。

| # | 包 / 文件 | 场景 | 断言 |
| --- | --- | --- | --- |
| T1 | `pkg/scheduler/actions/allocate/allocate_test.go`，与 `TestAllocateFromNomination_HardPodGroupAntiAffinityRejectsStaleDomain`（`:6085`）并列 | HB2、HB4 加提名：容器是被部分排除的父域，每个 Pod 提名到被排除域里的空闲节点（评审反例的上游形态） | `ExpectBindMap`：4 个绑定，没有一个在被排除的域里。把守卫集合挪到可用域过滤之前时此用例必须失败（`evidence/round6/upstream-prototype-nomination-mutation.log` 的变异） |
| T2 | 同上 | 同一场景，Pod 提名到父域里**可用**的节点，映射与默认落位相反（BR6-U1） | 每个 Pod 绑定在它的提名节点上。防止"把提名一律忽略"也能通过 T1 |
| T3 | 同上 | 一个 Pod 提名进被排除的域，其余提名到可用节点（BR6-U2） | 4 个绑定，被排除的域里 0 个；不对其余 Pod 的节点做断言（它们可能被挤走） |
| T4 | 同上，与 `TestAllocateFromNomination_HappyPath`（`:6052`）、`TestValidateNomination_MissBranches`（`:5954`）并列 | `NominatedHyperNode` 快速路径 + 可用域：提名域在未被占用的域里（接受）；在被占用的域里且资源放得下（拒绝）；提名域是被部分排除的父域（按最终选定的语义：接受或拒绝，二选一写死） | 接受时绑定在提名节点上并清掉提名；拒绝时回退到常规搜索、没有 Pod 进被排除的域、`NominatedHyperNode` 为空 |
| T5 | `pkg/scheduler/framework/hyper_node_candidate_test.go` | `HyperNodeContainsNomination` 与"完整判断"的等价性用例，按 §7 那一行改写参照 | 提名域含被排除节点 → false；提名域全部可用 → 与选定语义一致 |
| T6 | `pkg/scheduler/actions/allocate/` 新文件（重试步骤的测试） | 预算：(a) 多个候选域里被提前的子组连空域都放不下，解在最后一个候选域；(b) 弹性 gang 同一周期被放回队列两次；(c) 预算用完 | (a) 启动的重试数 ≤ N（用可注入的计数器或指标读数），N 足够时调度成功；(b) 两次调用合计 ≤ N；(c) 条件消息里有"搜索未完成"，其余文本与不开重试时逐字相同；任务状态、`NodesFitErrors` 恢复 |
| T7 | 同 T6 | 重试 + 不可调度作业缓存（feature gate 打开） | 预算用完的作业带不可缓存标记（F7）；重试中的拒绝记录并入 |
| T8 | `pkg/scheduler/actions/allocate/allocate_test.go` | 提名被忽略时的可观测性（F4） | Pod 周期末仍 Pending 且提名在所有候选里被 required 约束排除时，条件消息含原因；计数指标加一 |
| T9 | `pkg/scheduler/actions/preempt/preempt_test.go` | 只带 required PodGroup 反亲和的作业 + 经典抢占，受害者在被排除的域里（F3） | 按设计的决定：要么不在被排除的域里选受害者（`ExpectEvicted` 为空或只含可用域里的 Pod），要么明确记录为已知限制并断言不重复驱逐 |
| T10 | 通用 | 所有"调度成功"的断言 | 用 `ExpectBindsNum` / `ExpectBindMap`，并对严格 gang 断言 0 或 N；弹性 gang 断言绑定数 ≥ `MinAvailable` 或为 0 |

分叉参考（dev-1.14，不作为社区验收）：评审反例 NM4 和 BR6-1 各一个用例。BR6-1 要在"守卫开、步骤 9 关"和"两者都开"两种配置下跑，前者的预期结果由 F1 的决定给出。

## D. Kind 计划

**没有在 Kind 上验证过任何东西。** 本节是计划。预期值来自单元级探测的日志（`evidence/round2/*-baseline-history.log`、`evidence/round6/*-baseline-probes.log`、`evidence/round6/*-prototype-*.log`）和读码。DESIGN §9.2 在我工作期间（08:36）已经按基线拆开了 K1、K2，下面与它一致，补的是逐变体的数字、要抓的文本和两类新场景。

### D.1 集群与共用的抓取项

- 7 个节点（1 个控制面 + 6 个 worker）。6 个 worker 组成 3 个 tier-2 域 A、B、C，每域 2 个 tier-1 机架，每机架 1 个节点；tier-3 的公共父域 `dc`（K2 的第三个变体去掉它）。扩展资源用节点 status 补丁加上（每节点 8 张卡），每个 Pod 请求 6 张，一个节点放一个 Pod。
- 带标签的锚点 PodGroup `pg-myq-2` 在 A 的第一个节点上 Running。目标 PodGroup `pg-myq` 带同一个标签，声明对该标签的 required PodGroup 反亲和（tier 2）。构造方式见 `probes/history/zz_probe_history_test.go:71-141`。
- 每个场景、每条基线、改前改后都抓：
  - `kubectl get podgroup pg-myq -o jsonpath='{.status.phase}{"\n"}{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'`
  - `kubectl get pods -o custom-columns=NAME:.metadata.name,NODE:.spec.nodeName,NOMINATED:.status.nominatedNodeName,PHASE:.status.phase`
  - PodGroup 和 Pod 的事件；PodGroup 的落位注解（不应出现虚拟根名）；调度器日志里的可用域记录；调度器 Pod 的镜像摘要。

### D.2 K1 及其变体：逐基线的预期

"改前文本"是 gang 插件的条件消息 `N/M tasks in gang unschedulable: …`。N = `MinAvailable − 可调度的任务数`（up0 `pkg/scheduler/plugins/gang/gang.go:242-254`），所以它与后面的 `Pending: x Schedulable, y Unschedulable` 是对应的。

| 变体 | 上游改前 | 上游改后（验收） | dev-1.14 改前（参照） | dev-1.14 改后（参照） | 用途 |
| --- | --- | --- | --- | --- | --- |
| HB1 = K1（用户报告的场景：反亲和 + prefill/decode 子组各限 tier 1，4 个 Pod） | 0/4。`Inqueue`；`2/4 tasks in gang unschedulable`；`Pending: 2 Schedulable, 2 Unschedulable` | 4/4。B 的两个节点、C 的两个节点各一个 Pod；A 里 0 个 | 4/4（候选森林）。节点集合同左 | 4/4，节点集合相同 | 上游：修复。dev-1.14：已有能力不回退 |
| HB2（无 SubGroup 策略） | 0/4。`4/4 tasks in gang unschedulable`；`Pending: 4 Unschedulable` | 4/4，同上 | 0/4，文本同上游 | 4/4 | 两条线都是修复。dev-1.14 上走"先森林、失败后可用域"这条回退分支 |
| HB3（HB1 + 作业限定 tier 3） | 0/4。`2/4 …`；`2 Schedulable, 2 Unschedulable` | 4/4 | 0/4，文本同上游 | 4/4 | 两条线都是修复。dev-1.14 上作业带硬拓扑，不走森林 |
| HB4（HB2 + 作业限定 tier 3） | 0/4。`4/4 …`；`4 Unschedulable` | 4/4 | 0/4 | 4/4 | 同 HB3 |
| HB5（子组大小 2、限 tier 2）、HB6（作业 soft tier 2） | 0/4。`2/4 …` | 4/4 | 4/4 | 4/4，节点集合相同 | 上游：修复。dev-1.14：不回退 |
| 对照：2 个 Pod，B 一个域放得下 | 2/2，两个 Pod 在同一个 tier-2 域（单元级是 B 的两个节点） | 2/2，**仍在同一个 tier-2 域**（不因为多了父域候选而跨域） | 2/2。森林允许两个子组落在不同的 tier-2 域（单元级一次结果是 B、C 各一个） | 2/2，A 里 0 个 | 现在能调度的落位不变 |
| 对照 = K3：作业限定 tier 2 + 反亲和，4 个 Pod | 0/4。`2/4 …` | 0/4。文本在只开步骤 6 时应与改前相同；开了步骤 4 之后 `Schedulable` 的计数会变（§8 步骤 4） | 0/4 | 0/4 | 不放宽硬上限 |
| 对照：5 个 Pod，A 之外只有 4 个节点 | 0/5。`5/5 …`；`5 Unschedulable` | 0/5 | 0/5 | 0/5 | 无解的仍无解 |

**dev-1.14 的新增收益用 HB2 还是 HB3 验**：两个都要，主验 HB3，辅验 HB2。

- HB3 的 YAML 就是 K1 加一个作业级 `networkTopology: {mode: hard, highestTierAllowed: 3}`，改前文本的形状也与 K1 相同（`2/4`、`2 Schedulable, 2 Unschedulable`）。它单独隔离出"作业带硬拓扑时森林不启用"这一个原因，与 K1 的对比最干净。
- HB2 在 dev-1.14 上走的是原型新加的回退分支（先关可用域跑森林，失败再开可用域，`dev: alloc.go:418-432`）。这条分支最可能让森林已有的行为回退，所以必须有一个场景经过它。HB2 还是 D.3 提名场景的底座（不带 `networkTopology`，经典抢占不跳过它）。
- 严格 gang 改前改后的断言一律是 0/N 或 N/N；Kind 上并列是随机的，比较节点集合，不比较逐 Pod 的映射。

### D.3 提名前置条件的 Kind 场景

两种造法：

| | 补丁 Pod 的 status 子资源 | 真实抢占 |
| --- | --- | --- |
| 做法 | Pod 先用 scheduling gate 挡住；`kubectl patch pod <p> --subresource=status --type=merge -p '{"status":{"nominatedNodeName":"<node>"}}'`；再去掉 gate | 两个 PriorityClass；调度器配置里加 `preempt`；B、C 用不可抢占的 Pod 占满；A 的空闲节点上放低优先级的受害者；高优先级的 `pg-myq`（HB2 形态，不带 `networkTopology`） |
| 是否实际可行 | 可行，几分钟，结果确定 | 可行，但要调优先级、时序、节点打分；结果取决于抢占选了哪个节点 |
| 证明什么 | allocate 对"已经存在的提名"的处理，端到端经过 informer、缓存、会话。就是前置条件本身 | 上游调度器**自己**会把提名写进被排除的域（A.1）；抢占 → 提名 → allocate 忽略 → 再抢占这条链在真实集群上的样子（F3） |
| 不证明什么 | 不证明这种提名在生产里会出现 | 不证明正向情形；提名节点不受我们控制 |
| 注意 | Volcano 不会用空值覆盖这个字段（`cache.go:1216-1221`），但 `preempt` 开着时可能用别的非空值覆盖，所以这个场景的调度器配置里不放 `preempt` | 受害者用 Deployment 创建，被驱逐后会重建，才能观察"是否再次驱逐" |

建议的场景（上游为验收，dev-1.14 为参照）：

| 编号 | 场景 | 上游改前 | 上游改后 | dev-1.14（参照） |
| --- | --- | --- | --- | --- |
| K18 | HB2，4 个 Pod 全部补丁提名到 A 的空闲节点 | 0/4，Pending，A 里 0 个 | 4/4，全在 B、C，A 里 0 个；Pod 的 `status.nominatedNodeName` 仍指着 A 的节点（记录下来，这是 F4 的现象） | 用 2 个 Pod 的变体（NM3）：改前有 Pod 落进 A（复现越界）；开守卫后 2/2 且 A 里 0 个 |
| K19 | HB2，4 个 Pod 分别补丁提名到 B、C 的四个节点 | 0/4 | 4/4，每个 Pod 的 `spec.nodeName` 等于它的提名节点。Kind 上并列随机，碰巧相等的概率是 1/24，重复 3 次 | — |
| K20 | 真实抢占（上表右列） | 抢占者 Pending；记录提名节点、受害者被驱逐的次数（连续 20 个周期） | 相同（B、C 已满，没有别的出路）。把 B 或 C 腾出一个节点后，抢占者落到该节点，A 里的资源空着 | — |
| K21（可选，上游） | gangpreempt 给带 required 反亲和的作业写 `NominatedHyperNode`，PodGroup 分别带和不带 `spec.minResources` | 记录抢占者是否落在提名节点上（F9） | 相同 | 分叉没有这个动作 |
| K22（参照） | 评审反例 NM4：两个机架各一个 8 核节点，子组 a、b 各一个 4 核 Pod、机架层 required 反亲和，两个 Pod 补丁提名到同一个节点 | — | — | 改前两个 Pod 在同一个节点（越界）；开守卫后分属两个机架 |

`SubJobInfo.NominatedHyperNode` 只在调度器缓存里，不是 API 字段，不能用补丁伪造，只能靠真实的 gang 驱逐产生（K21）。

### D.4 重试预算的 Kind 场景

**原型里"发起的重试"只存在于内存 trace（`DecisionTrace.Repairs`），集群上观察不到。** 实施阶段必须先有下面三样，Kind 才有东西可验：

1. 每次重试一行日志（V(3)）：作业、候选域、第 k 次 / 共 N 次、把谁提前、结果。
2. 指标：每作业每周期发起的重试数（直方图，不带作业标签）、预算用完的作业数（计数器）、重试里的任务试放数（计数器）。
3. 预算用完时 PodGroup 条件消息里的"搜索未完成"。

| 编号 | 场景 | 观察 |
| --- | --- | --- |
| K4（已有） | 子组互相挡路 | N=0 时 Pending；N=4 时 Running；日志里的重试行数 ≤ 4 |
| K5（已有，加断言） | 确实无解、但会触发重试；N=2 | 连续 20 个周期：两条 `Open Session` 日志之间，该作业的重试行数每个周期都 ≤ 2；指标增量 /周期数 ≤ 2；PodGroup 条件文本与 N=0 时逐字相同（除"搜索未完成"一句）；PodGroup 的 `resourceVersion` 增量与 N=0 时相同 |
| K23 | 多个窄候选域里被提前的子组连空域都放不下，解在最宽的候选域（旧口径下免费、新口径下计数的情形） | N=2 与 N=8 各跑一次：记录是否调度成功、发起了几次。预期 N 小时可能 Pending 并带"搜索未完成"，N 大时 Running |
| K24 | 弹性 gang（`minMember` 小于副本数），同一周期被放回队列 | 一个周期内该作业的重试行数合计 ≤ N |
| K13（已有） | 长期无解的作业 | allocate 动作耗时指标在 N=0、4 下的对比 |
| K15 的补充（参照，dev-1.14） | 两遍都失败的作业 | 两遍的重试行数合计 ≤ N；日志能分清哪一遍用了几次 |

## E. 升级 / 回滚 / 兼容

【静态分析与推断，没有测试】

### E.1 提名前置条件

| 方面 | 上游 main | 分叉参照（dev-1.14） |
| --- | --- | --- |
| 开关 | **不应有独立开关。** 上游守卫已经存在，变的只是集合取自过滤之后的节点列表（up alloc.go `:1086-1093`）。可用域开关关着时 `nodesInScope` 原样返回（`scope_repair.go:76-79`），行为与现行逐字相同。给它单独一个可以关掉的开关，就等于留了一条"可用域开、守卫关"的越界配置 | 原型有 `nominationGuard`，默认关，即默认保留现行的越界行为。它单独打开会丢掉 BR6-1 这类作业（F1） |
| 默认值 | 随步骤 6 的开关（默认关） | 默认关 |
| 把步骤 6 再关掉 | 提名的处理回到现行，没有新增的持久状态（不写注解、不写 API）。跨域落位的作业补不了 Pod，是 §7"开关回退"一行已有的内容 | 相同 |
| 调度器重启 | `status.nominatedNodeName` 在 API 里，重启后照样读到，前置条件照样生效。`invalidateSubJobNomination` 只清内存，重启或 Pod 更新后，被作废过的提名会从 API 再读回来；有前置条件时仍然安全。`NominatedHyperNode` 只在缓存里，重启即丢（现行如此） | 没有 `NominatedHyperNode` |
| 新旧版本混跑（主备切换、滚动升级） | 只有 leader 调度。旧 leader 经抢占写下的提名，新 leader 按可用节点列表判断；反过来，旧版本的守卫在没有可用域时与新版本等价。没有发现不兼容 | 旧版本没有守卫：切回旧 leader 后，指向被排除域的残留提名会被采用，造成越界。这是分叉现存的问题 |
| 外部组件 | 被忽略的提名一直留在 Pod status 上。cluster-autoscaler 一类组件会据此认为该 Pod 已有去处（`cache.go:1230-1231` 的注释）。现行如此，步骤 6 不改 | 相同 |
| 发布说明 | (1) 提名节点只是提示：只有它在候选域的可用节点里才先试；抢占者不保证落在它抢占的节点上。(2) Pod 落到别处或一直 Pending 时，`status.nominatedNodeName` 可能仍指着一个它不会使用的节点。(3) 只带 PodGroup 反亲和的作业可以被经典抢占提名到被排除的域（F3 的决定出来后改写）。(4) `NominatedHyperNode` 快速路径对"被部分排除的父域"的处理（F5 的决定） | 另加：打开守卫前先打开关系约束的放宽读法，否则个别靠提名才调度成功的作业会 Pending |

### E.2 重试预算

| 方面 | 结论 |
| --- | --- |
| 开关与默认 | 步骤 7 的预算 N，默认 0（关）。设计建议启用时取 4。原型用环境变量（`VC_PROBE_REPAIR_BUDGET`、`VC_PROBE_REPAIR_CHARGE`），产品化时改成 allocate 动作的参数，每个周期重新取值（`parseArguments` 每次 `Execute` 都跑，up alloc.go `:187-193`） |
| 计数口径是否可配 | 不应可配。"退回"口径从未发布，只存在于第三、五轮原型；产品里只有"发起即计数"一种。所以对现有用户**没有升级兼容问题**，受影响的只有文档里引用旧口径的数字 |
| 校验与缺省 | 配置键缺失 → 0。负数按 0 处理。上限建议给一个硬顶或告警：N 很大时失败路径的成本没有别的约束 |
| 把 N 调回 0 | 下一个周期起不再重试。靠重试才调度成功的作业继续运行；它之后要补 Pod（重建、扩容）时，如果补位仍需要调序，新 Pod 会 Pending，表现与启用前相同。运行中的 Pod 不受影响 |
| 运行中改 N | 下一个周期生效。计数器按周期清空，没有跨周期状态 |
| 重启、混跑 | 计数器只在内存里，按周期重建。没有持久状态，没有混跑问题 |
| 两遍搜索（参照） | 关掉步骤 9 而保留步骤 7：只剩第一遍，即"现行读法 + 重试"，预算全归它。打开步骤 9：两遍共用 N |
| 发布说明 | (1) N 是每个作业每个周期最多发起的 Job 级重试次数；不含常规搜索，不是任务试放次数的上限。(2) 预算用完时条件消息带"搜索未完成"，此时"没有找到"不等于"不存在"。(3) 新增的指标与日志。(4) 分叉参照：两遍搜索共用同一个 N，第一遍优先 |

## F. 前后对照表（按行为变更）

"现行"指上游 main `d423e427c`。判定：预期变更 / 回归 / 不变。证据类型标在最后一列（静 = 静态分析；测 = 测试；都不是 Kind）。

### F.1 提名前置条件（随步骤 6）

| 维度 | 现行上游 | 步骤 6 + 前置条件 | 判定 | 证据 |
| --- | --- | --- | --- | --- |
| API | `status.nominatedNodeName` 由调度器写，从不清空 | 不变 | 不变 | 静 |
| 默认值 | — | 可用域开关默认关，关时逐字不变 | 不变 | 静 |
| 校验 | 无 | 无 | 不变 | 静 |
| 落位：提名在被排除的域里 | 忽略；作业 0/4 | 忽略；作业 4/4，A 里 0 个 | 预期变更（只是作业变得可调度；提名的处理没变） | 测：NM6、BR6-U2 |
| 落位：提名在可用节点上 | 在候选域内就先试 | 相同；容器是被部分排除的父域时也先试 | 不变 | 测：BR6-U1 |
| 落位：守卫建在过滤之前（错误实现） | — | 1 个 Pod 进被排除的域 | **回归**，由前置条件挡住 | 测：变异日志 |
| 快速路径 | 提名域须被一个允许的域覆盖 | 相同（原型没改）；不接受被排除域里的提名；不接受被部分排除的父域作提名域；子组没有硬拓扑时，也不接受以它为容器的提名（子组带硬拓扑的情形没有测） | 不变（比 §4.4 写的规则严） | 静 + 测：BR6-U3、U4 |
| 状态 / 事件 | 提名被忽略时没有任何输出 | 相同 | 不变；建议补（F4） | 静 |
| 抢占者 | 提名在候选外就不落在它抢占的节点上 | 相同；多一条出路（可用域里别的节点） | 不变 / 改善 | 静 |
| 重新抢占 | 受害者消失后可以再次抢占，可能再驱逐 | 相同 | 不变（现存问题，F3） | 静 |
| 可用性 | — | 不增加 Pending | 不变 | 测：NM5、NM6 的 Pod 数 |
| 性能 | 每次试放建一个节点名集合 | 相同，输入换成过滤后的列表 | 不变 | 静 |
| 升级 / 回滚 | — | 无持久状态 | 不变 | 静 |

分叉参照（dev-1.14，守卫是新加的）：硬拓扑、PodGroup 反亲和、SubGroup 反亲和下的越界消失（预期变更，测：NM5、NM6、RL7）；合法提名在别的候选胜出时不再被采用（预期变更，静）；BR6-1 这类作业在"只开守卫"时丢失（**回归**，测：BR6-1；与步骤 9 一起开时不丢）。

### F.2 重试预算口径（步骤 7）

| 维度 | 第五轮原型（退回；两遍各自清零） | 第六轮（发起即计数；一个作业一个计数） | 判定 | 证据 |
| --- | --- | --- | --- | --- |
| API / 配置 | 一个数 N | 一个数 N，含义改变 | 预期变更 | 静 |
| 默认值 | 0（关） | 0（关） | 不变 | 静 |
| 校验 | 无 | 无；建议负数按 0、给上限 | 不变 | 静 |
| N 是否为上界 | 否（N=4 时实测到 7） | 是 | 预期变更 | 测：B1；静 |
| 调度成功数 | 混合 977 / 978 / 978，争用 408 / 409 / 409（N=2/4/8） | 混合 976 / 977 / 978，争用相同 | 已知代价：混合族 N=2、4 各少 1 个 | 测：B1 |
| 失败路径成本 | 4303 / 14354（N=4） | 4292 / 14254 | 不变（略降） | 测：B1 |
| 状态文本 | 重试失败后与不开重试相同；"搜索未完成"只在 trace | 相同 | 不变；"用了 N 次"现在准确 | 静 |
| 两遍搜索的上界（参照） | 2N | N | 预期变更 | 静；RL8 未出数 |
| 两遍搜索的失败路径成本（参照，跨域族） | "排序 + 重试"的 2.4 倍 | 2.43 倍（5721 对 2354） | **不变**：共用预算没有降低这项成本 | 测：RL6 跨域族 |
| "没有步骤 9 时落位不变"（参照） | 成立 | 成立 | 不变 | 静；测：RL6 跨域族丢失 0、变化 0 |
| 不可调度作业缓存 | 未规定预算用完时是否可缓存 | 相同 | 不变；建议补（F7） | 静 |
| 升级 / 回滚 | — | 无持久状态 | 不变 | 静 |

## G. 发现（编号）

严重度：P1 = 批准前应处理；P2 = 实施前应处理或写明；P3 = 记录即可。"现在的 DESIGN"指 08:36 修改后的版本。

| # | 严重度 | 发现 | 证据 | 建议的动作 |
| --- | --- | --- | --- | --- |
| F1 | P2（参照线） | 在 dev-1.14 上，守卫单独打开会丢掉一类按约束定义合法、现行靠提名捷径才调度成功的作业；步骤 4 的资源必要条件单独打开也会。与步骤 9 的放宽读法一起打开时不丢。上游不受影响（守卫本来就在，也没有 SubGroup 反亲和） | 测：BR6-1（A.6） | DESIGN §4.4 表里 dev-1.14 一格的"可调度的仍然调度"加限定；§8 步骤 4"落位不变"注明在参照线上对带提名的任务不成立；§10.2 加一条已知限制；附录 B 收入 BR6-1。给分叉维护者的顺序建议：守卫与步骤 9 同时开 |
| F2 | P3 | 主线探测只验证了提名的反向情形。"提名节点在列表里时仍然先试"在 §9.1 里有，但第六轮没有对应的证据 | 测：BR6-U1 补上了（A.7） | 把 BR6-U1、U2 收进 `probes/nomination-proto/` 和附录 B；实施阶段对应 T2、T3 |
| F3 | P2 | 上游经典 `preempt` 不看域，只跳过带 `networkTopology` 的作业。只带 required PodGroup 反亲和的作业可以被它提名到被排除的域：受害者白白被驱逐，抢占者永远不落在那里，受害者消失后还可能再驱逐一批。现行如此，步骤 6 不改变它。现在的 §7"抢占、回收使用的候选"只说了 gang 驱逐的候选域 | 静：up0 `preempt.go:133`、`:298-336`、`:460-496`；没有测试 | §7 加一行"经典 preempt / reclaim"，二选一：候选节点按作业的可用域过滤，或写成 §10.2 的已知限制；§9.2 加 K20；实施阶段 T9 |
| F4 | P2 | 提名被忽略时没有日志、事件、条件；API 字段不清，autoscaler 会据此不为该 Pod 扩容。运维看到的是"Pending，提名指着一个有空闲资源的节点，没有解释"。现在的 §4.4 只写了"当作不存在" | 静：up0 alloc.go `:1024-1038`、`cache.go:1216-1231` | §4.4 补：逐候选的忽略写 V(3)/V(4) 日志并带原因类别；周期末仍 Pending 且提名在所有候选里都被 required 约束排除时，在 §4.6 的决策记录和条件消息里给一句原因，加计数指标。"是否清掉 API 字段"列入 §10.3 待决定事项，不默认做 |
| F5 | P2 | §4.4 第 4 条写的规则是"提名域落在某个容器里，并且节点都在可用域内，才走快速路径"。原型没有实现这条检查：`validateNomination` 不看 `scopeNodes`，安全性靠 GTA 的候选回调保持旧读法。结果比规则严：容器是被部分排除的父域时，即使提名域（如 C）全部可用也被拒绝（测的是子组没有硬拓扑的作业；子组带硬拓扑的情形没有测）。所以恰恰是步骤 6 新救回来的那类作业（只能装进父域、子组没有硬拓扑）用不上快速路径。这种提名目前产生不出来（gang 驱逐按现行读法选域），要等 §7"抢占、回收使用的候选"一行实施之后才会遇到 | 静（A.4）；测：BR6-U3、U4 | §7"上游的提名快速路径"一行写明：第六轮在原型上重测，0 次不安全接受仍成立；"更严"的情形给出 U4 的实例。二选一并写进 §9.1：实现 §4.4 的规则（候选回调改新语义，`validateNomination` 同时按可用节点检查），或把 §4.4 第 4 条改成"快速路径保持现行读法" |
| F6 | P2 | §4.5 已把 N 定义为发起的 Job 级重试次数。还缺两句：N 不含常规搜索、不是任务试放次数的上限；共用预算**没有**降低评审指出的 2.4 倍（跨域族仍是 2.43 倍），多出来的是第二遍的常规搜索 | 测：RL6 跨域族日志；静 | §4.5 或 §10.2 加这两句；§4.7.4 的成本表把"两遍都失败"与"第二遍救回"的作业分开报（等 RL8）；§8 步骤 7、9 的"失败路径成本有上限"说明上限指重试次数 |
| F7 | P3 | 预算用完的作业在不可调度作业缓存打开时是否可缓存没有规定。并列键带轮次，这种作业可能在没有集群事件的情况下于后续周期调度成功；被缓存就等不到 | 静（B.2） | §4.4 最后一段补"预算用完同样写不可缓存标记"；§9.1"插件兼容"补用例（T7） |
| F8 | P3（原型） | 原型的 `relationSecondBudget > 0` 模式下，弹性 gang 在同一周期多次调用时计数器被反复清空，总数可以超过 N+S。现在的设计只采用共用预算，这个开关不属于设计 | 静：dev alloc.go `:404-413`；没有测试 | 原型里注明该开关仅供对照；RL8 或新探测加一个弹性 gang 的上界断言（默认模式）；实施阶段 T6(b) |
| F9 | P2 | 上游现行：`allocateFromNomination` 在每个 Job 级候选域里都校验，不过就把提名整体作废，之后不恢复。排在前面、不覆盖提名域的候选会清掉提名。PodGroup 没有 `spec.minResources` 时总量检查不筛候选，提名在我的场景里从未被采用；设了之后被采用。步骤 3 的排序会改变同层候选的先后，§4.4 又写了"提名不改变候选的先后" | 测：BR6-U3 前两行（原型开关全关）；静：up0 alloc.go `:787-791`、`recorder.go:117-131`。没有在未打补丁的上游上跑 | 先在未修改的上游上复核一次。成立的话在 §10.2 记为现存限制，并在 §4.4 定一条：不覆盖提名域的候选跳过快速路径而不作废提名，或者覆盖提名域的候选先验证（kube-scheduler KEP-5732 的做法，调研 Q3）。是否向上游单独报告由用户决定 |
| F10 | P3 | harness 的整 gang 检查对弹性 gang 和子组下限不生效；Pipelined 而未绑定的作业会被记为"调度成功" | 静（C.1） | harness 改成按 `MinAvailable` 判定；实施阶段的测试用绑定结果断言（T10） |
| F11 | P3 | 一个 Pod 的提名被忽略后，它按常规选点可能占掉同作业另一个 Pod 被提名的节点 | 测：BR6-U2 | §4.4 加一句"逐 Pod 不保证"；不需要改实现 |

没有发现需要 P1 处理的问题。评审第 1、2 条所要求的两项修改，在第六轮原型上按读码和已有日志都成立；上面的发现是它们的边界和周边。

## H. 定向回归覆盖

仓库内测试见 C.2 的 T1–T10，Kind 场景见 D.2–D.4。按发现归并：

| 要守住的行为 | 单元 / 集成测试 | Kind |
| --- | --- | --- |
| 提名不能把 Pod 带进被排除的节点（含变异必败） | T1、T3、T4、T5 | K18、K22（参照） |
| 可用的提名仍被采用 | T2、T4 | K19 |
| 提名被忽略时可观测 | T8 | K18 里抓 Pod status 与日志 |
| 经典抢占与可用域 | T9 | K20 |
| 快速路径与候选先后 | T4 的第三种情形；F9 复核后的用例 | K21 |
| N 是发起次数的上界（含弹性 gang、换层重试） | T6 | K5、K23、K24 |
| 预算用完的上报与缓存 | T6(c)、T7 | K5 |
| 整 gang 断言 | T10 | D.2 的 0/N 或 N/N |
| 现在能调度的落位不变 | 已有的差分测试；D.2 的两个对照 | D.2 |
| 参照线：守卫与步骤 9 的先后 | BR6-1 两种配置 | K15 的补充 |

## I. 未验证的风险

1. **Kind 上什么都没有验证。** D 节全部是计划；A–C 的结论止于单元级探测和读码。
2. RL8（两遍搜索的预算上界）和混合族 RL6 的日志在我写报告时只有文件头。B.3 关于共用预算的测试证据只有跨域族的 RL6。
3. F3 的"重复驱逐"、F4 的 autoscaler 影响、E 节的重启与混跑，都只是读码，没有测试。
4. F9 只在"原型开关全关、并列固定"的配置上测得，没有在未打补丁的上游 `d423e427c` 上跑；场景只有 2 个 Pod、一个拓扑。
5. BR6-1 只有一个 3 个 Pod 的场景；子组不带 `networkTopology`（调度器自己能产生提名）的变体没有测。
6. 我的上游探测里 `NominatedHyperNode` 是在会话里直接设置的，不是 gang 驱逐写入的；真实链路（驱逐 → 持久化 → 下一周期）没有覆盖。
7. Pod 绑定后 kube-apiserver 是否清掉 `nominatedNodeName` 取决于集群版本，没有核实。
8. `reclaim` 对拓扑作业的处理我只 grep 了 `reclaim.go`，没有通读。
9. 新口径下落入"搜索未完成"的作业比旧口径多多少，没有测。
10. DESIGN.md 在我工作期间被修改（08:36）。我对 §4.4、§4.5、§7、§8、§9.1、§9.2 的引用以该版本为准；之后的修改我没有看到。
