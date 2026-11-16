# 第 7 轮：社区与产品调研（可扩展性、queue + 拓扑、贪心选域解决不了的场景）

- 角色：社区与产品调研员（独立 subagent，只读；只写本文件）。
- 任务：004-topology-scheduling-refactor-reexamination，第 7 轮。
- 基线：`volcano-sh/volcano` master @ `d423e427c`（只读检出 `/tmp/vc-r7-up0`）。
- 状态：**已完成**（2026-11-14）。只读调研，没有改设计文档，没有运行代码。

用户本轮的两个问题（原文）：

1. "后续的评审也是考虑从原始设计角度出发，看看重构后的方案是否有无法解决的问题场景。"
2. "另外提出一个新的评审维度，架构的可拓展性，未来如果增加新的关于hypernodes的调度逻辑，或者queue+hypernode的模式，是否可拓展。"

证据标签：

- 〔源码〕：在固定版本的源码里读到。
- 〔文档〕：只在官方文档、KEP、设计文档里读到。
- 〔issue/PR〕：只读了 issue 或 PR 的文本，没有复现。
- 〔推断〕：我的归纳，不是来源里的原话。
- 〔未核实〕：没查到，或者没读完。

## 1. 检索范围与方法

**先读了什么。** 本任务已有的调研报告：`community-research.md`（第 1 轮）、`community-research-round2.md`、`academic-research-round3.md`、`theory-research-round4.md`、`relations-weights-research-round5.md`、`review-response-research-round6.md`，以及 `research-details/` 下四份。它们已经回答的内容（各系统怎么排序和破平局、提名节点、预算口径、权重组合、组间关系的 5 种表达方式、复合单元的先例）本报告只引用，不重复。

**本轮读的版本。**

| 对象 | 固定版本 | 读取方式 |
|---|---|---|
| volcano-sh/volcano | master `d423e427c847d37271701bf44276156a97ee0346` | `/tmp/vc-r7-up0` 里 `git show HEAD:<path>`、`git grep HEAD`、`git log`；`gh issue view`、`gh pr view`、`gh search issues` |
| kubernetes-sigs/kueue | tag `v0.20.6`（2026-11-12 发布） | `gh api …/contents?ref=v0.20.6`；issue 用 `gh issue view` |
| SchedMD/slurm | tag `slurm-26-05-6-1` | `gh api` 读 `doc/html/topology.shtml`、`src/slurmctld/node_scheduler.c`；另读 slurm.schedmd.com 的 `topology.html`、`topology.yaml.html`（2026-11-14） |
| kai-scheduler/KAI-Scheduler | `2305acfc348c9bd9cd1ab813d3feb8dfc4ab9d11`（v0.19.0） | `gh api` |
| koordinator-sh/koordinator | `989ca85c62abcca92b303aa12fd2ccff2ed30fed`（v1.8.0） | `gh api` |
| apache/yunikorn-core | tag `v1.10.0` | `gh api`，只读了配置结构 |
| kubernetes/enhancements | `72907deaa85eae6e208bc95c5f74dd27c1911345` | `gh api` 读 KEP-5732 |

**怎么搜的。**

- Volcano：`gh search issues --repo volcano-sh/volcano` 用 `hypernode`、`nodegroup`、`queue affinity`、`queue topology` 等词，列出结果后按标题挑；再逐个打开路线图 volcano#6166、volcano#5347、#5430、#5732、#4374、#6028、#6135、#6169、#4954、#4426、#5109、#6244、#6128、#6059，以及 PR #6069、#5461、#5920。用 `git log` 把 nodegroup 插件的提交对应到 PR。
- Kueue：列出标题含 `TAS` 的 issue（200 条以内），按主题词过滤后打开 12 个；读了 KEP-2724、概念文档、0.9–0.15 的 CHANGELOG 里带 TAS 的条目、核心文件里按开关分支的位置。
- 其余系统：按问题直接读对应的设计文档和接口定义。

**限制。**

- GitHub 搜索是关键词匹配。多词查询在本次环境里大多返回空，所以我主要靠单词查询加人工筛标题。**没搜到不等于没有。**
- 所有 issue、PR 只读了文本，没有复现任何一个。
- 没有运行任何代码，没有克隆仓库；临时取回的源文件用完已删除。

## 2. A 的发现：可扩展性与 queue + 拓扑

链接约定：`VOL:` = `https://github.com/volcano-sh/volcano/blob/d423e427c847d37271701bf44276156a97ee0346/`。issue 和 PR 写成 `volcano#N`，对应 `https://github.com/volcano-sh/volcano/issues/N`（PR 为 `/pull/N`）。

### 2.1 Volcano 上游自己（master @ `d423e427c`）

#### 2.1.1 队列和节点范围现在是怎么接上的

Volcano 现在把"队列能用哪些节点"表达为 **nodegroup**（节点标签 `volcano.sh/nodegroup-name`），不是 HyperNode。nodegroup 和 HyperNode 是两套独立的分组：nodegroup 插件的代码里没有引用 HyperNode，两者只在 allocate 的 `{queueID, hyperNode}` 缓存处相遇。

| 能力 | 来源 | 位置 | 说明 |
|---|---|---|---|
| 队列对 nodegroup 的亲和、反亲和（required / preferred） | volcano#3132（2024-01-17 合入） | `VOL:pkg/scheduler/plugins/nodegroup/nodegroup.go` | 〔源码〕required 走 predicate，preferred 走节点打分（`#L484`）。 |
| 层级队列继承父队列的 nodegroup 亲和 | issue volcano#4426，PR volcano#4455（2025-09-23 合入） | `VOL:docs/design/node-group.md#L42-L50` | 〔文档〕子队列没写亲和时，取最近一个写了亲和的祖先。开关 `enableHierarchy`。 |
| preferred nodegroup 的顺序即优先级 | issue volcano#5109，PR volcano#5110（2026-03-30 合入） | 同插件 | 〔issue/PR〕开关 `enablePreferredOrder`，靠节点分数实现。 |
| **队列在某个 nodegroup 上的配额上限** | issue volcano#4954，PR volcano#5461（2026-07-08 合入） | 队列注解 `volcano.sh/nodegroup-resource-limits`；`nodegroup.go#L118-L125`、`#L357-L358`、`#L494-L513` | 〔源码〕按 `queue + nodegroup` 记账，超限时 **在逐 task 的 predicate 里** 拒绝节点。需求原文是"队列 1 在 nodegroup A 上超过 x 后溢出到 nodegroup B"。 |
| **`QueueNodeFilterFn`：队列级节点预过滤钩子** | issue volcano#6059，PR volcano#6069（2026-11-10 合入，merge `138edcae2e6`） | 类型 `VOL:pkg/scheduler/api/types.go#L337-L341`；分发 `VOL:pkg/scheduler/framework/session_plugins.go#L867-L885`；注册 `nodegroup.go#L438-L448`；唯一调用点 `VOL:pkg/scheduler/actions/allocate/allocate.go#L947-L955` | 〔源码〕见下。 |

`QueueNodeFilterFn` 的要点（都读了源码，PR 文本见 volcano#6069）：

- 签名是 `func(*QueueInfo, []*NodeInfo) []*NodeInfo`。约定是只缩小、保持顺序、不改输入、结果在一个 session 内稳定。
- 引入原因是**性能**，不是语义：队列被限制在一小组节点时，每个 task 都要对不可能通过的节点重复跑静态亲和判断。PR 的微基准是 250 个节点里允许 30 个，predicate 阶段 136µs 降到 16.5µs。
- nodegroup 只把**静态**亲和放进这个钩子。**配额上限仍然留在逐 task 的 predicate**，注释原文："Only static affinity is checked here; resources and quotas are checked per task"（`nodegroup.go#L439`）。
- **调用位置在选域之后**。它只在 `allocateResourcesForTasks` 里、对已经选定的 HyperNode 的节点列表调用，缓存键是 `{queueID, hyperNode}`。HyperNode 梯度的生成（`allocate.go#L466`、`#L606`）、`FilterGradientsByMinResource`（`allocate.go#L1303-L1341`）都**不看**队列过滤。也就是说，今天上游的"域能否装下"这个必要条件，是按域里的全部节点算的，不是按"域 ∩ 队列可用节点"算的。〔源码〕
- `gangpreempt`、`gangreclaim` 取候选域时（`VOL:pkg/scheduler/actions/utils/util.go#L60-L95`）也**不调用** `QueueNodeFilterFn`。〔源码：`git grep` 只有 `allocate.go#L953` 一个调用点〕

配额插件和拓扑没有交集：`capacity`、`proportion`、`nodegroup` 三个插件目录下（不含测试）没有任何 `hypernode` 字样。〔源码：`git grep -il hypernode` 结果为空〕

#### 2.1.2 已经暴露出来的"队列 × 拓扑"问题

这两条是上游已有的 bug 报告，都是队列限制和选域**没有在同一处求交**造成的：

- **volcano#6169（open，2026-10-27）**：作业有 hard `networkTopology`，队列只允许一个 nodegroup，而这个 nodegroup 只覆盖 tier-1 的第 9 个 HyperNode `block-9`。`gangreclaim` 的候选域按名字排序后截到 `maxDomains`（默认 8），`block-9` 永远排不进去，作业永远 Pending。认领者的修复思路是"不可行的 HyperNode 不占用 `maxDomains` 名额"。〔issue/PR〕
  - 和本设计的关系：**候选域的预算要在队列限制生效之后再计数**，否则队列外的域会吃掉预算。
- **volcano#6244（open，2026-11-06）**：队列用完了 `nodegroup-resource-limits` 后，同队列高优作业无法通过 `gangpreempt` 抢占低优作业。〔issue/PR〕
  - 和本设计的关系：配额检查放在逐 task 的 predicate 里，抢占模拟看不到"驱逐后配额会释放"。

#### 2.1.3 上游接下来大概率要加什么

依据是 v1.17 路线图 volcano#6166（open，预计 2027-01-30 发布）、v1.16 路线图 volcano#5365、设计文档里的 Future 章节和 open issue。排序是我按"是否已有人认领、是否进了路线图"做的判断〔推断〕。

| 方向 | 出处 | 状态 | 它会碰到选域的哪一步（筛选 / 排序 / 验证）〔推断〕 |
|---|---|---|---|
| SubGroup 亲和、反亲和（required / preferred） | volcano#5347 Task 3；路线图 volcano#6166"HyperNode and Group Placement" | 未完成，已排入 v1.17 | 筛选（排除、共置）+ 排序（preferred）。本设计的 `DESIGN.md` 已覆盖。 |
| Job 与 SubJob 都是 soft 时的锚点传递 | volcano#5514；路线图 volcano#6166 | open | 排序。 |
| 拓扑感知的 reclaim | PR volcano#5920（open，2026-08-28）；路线图 volcano#6166 | open | 给 `reclaim` 加和 `preempt` 相同的 dry-run 驱逐流程，另加 `BatchVictimNodeScore`。属于验证的"驱逐"变体。 |
| gang 抢占/回收的细化（只驱逐需要的部分、候选域排序） | volcano#5984、volcano#5994、volcano#5945、volcano#5946、volcano#6065、volcano#6169 | open | 候选域列表、预算、受害者选择。 |
| 拓扑驱动的抢占（为腾出冲突域而驱逐） | `VOL:docs/design/group-topology-affinity.md#L692-L704`（§7 Future） | 只在 Future 表里 | 筛选的结果要能说明"被谁占了"。 |
| backfill 支持组拓扑约束 | 同上 §7 | Future | 另一个 action 复用同一套筛选。 |
| enqueue 预检（全局域耗尽） | 同上 §7 | Future | 只用筛选，不验证。 |
| 跨 PodGroup 亲和 `podGroupAffinity`、跨 PodGroup 的 SubGroup 规则 | 同上 §7；volcano#5430（open，"topology packing across multiple PodGroups"，来自 Grove 集成） | Future / open | 筛选的输入要包含"同组的其他 PodGroup 已选的域"。 |
| 一个集群里多套拓扑层级（不同加速卡不同深度） | volcano#5732（open，评论称已在当前迭代）；volcano#6135（GB300 NVL72）；volcano#6161（层级定义可发现、可校验） | open | 域树不再是一棵；"tier ≤ h"要按拓扑类型解释。 |
| HyperNode 和 DRA、多轨网络 | 路线图 volcano#6166"Outlook"；volcano#5751（通用 xPU 拓扑，LFX） | 展望 | 资源必要条件要能表达设备，不只是 CPU/内存/扩展资源。 |
| 资源碎片整理（按 PodGroup 迁移） | 路线图 volcano#6166"Resource Defragmentation"，关联 volcano#3948 | 计划做新组件 | 需要"给定一个 PodGroup，哪些域可行"的只读查询。 |
| HyperNode 给 kube-scheduler + coscheduling 用（extender） | volcano#6028（open）；前置 volcano#5133 | 已排入 v1.17 | 说明选域逻辑会在调度器之外被复用。 |
| 把队列层级和记账从插件移到调度器公共部分 | volcano#6128（open，umbrella）；路线图 volcano#6166 | open | 这是"queue + 拓扑"最可能的落点：公共的队列树 + 记账。issue 正文没有提 HyperNode。 |
| 层级队列里租户子树之间的回收隔离 | volcano#6027 | 已排入 v1.17 | 受害者范围按队列子树限定。 |

**没有查到**的：上游没有任何 issue、PR 或设计文档提出"把队列绑定到 HyperNode"或"按 HyperNode 分配队列配额"。按 `hypernode`、`nodegroup`、`queue topology`、`queue affinity` 等关键词检索，命中的只有上表和 2.1.1 的内容。**这只说明没搜到，不能证明没人提过**（GitHub 搜索是关键词匹配，多词查询大多返回空）。

### 2.2 Kueue Topology-Aware Scheduling（v0.20.6）

链接约定：`KUE:` = `https://github.com/kubernetes-sigs/kueue/blob/v0.20.6/`（提交 `aec6f78a1569`，提交号取自第 6 轮报告；本轮按 tag 读取）。`tfs` = `pkg/cache/scheduler/tas_flavor_snapshot.go`。issue 写成 `kueue#N`。

#### 2.2.1 拓扑挂在配额的哪一层

- **拓扑挂在 ResourceFlavor 上，不挂在队列上。** `ResourceFlavor.spec.topologyName` 指向一个 `Topology`（一组节点标签层级）；flavor 自己的 `nodeLabels` 圈定节点。〔文档：`KUE:keps/2724-topology-aware-scheduling/README.md#L807-L829`〕
- **队列的配额是按 (flavor, 资源) 给的。** 所以"这个队列能用哪些域"等价于"这个 ClusterQueue 有哪个 TAS flavor 的配额"。Kueue 没有"队列 → 域"的直接字段。〔文档，同上〕
- **顺序是先配额、后拓扑。**〔源码：`KUE:pkg/scheduler/flavorassigner/flavorassigner.go#L514-L567`〕
  1. 先按配额给每个 PodSet 选 flavor。没有配额分配的 PodSet 不做拓扑计算（`KUE:pkg/scheduler/flavorassigner/tas_flavorassigner.go#L43`）。
  2. 配额结果是 Fit 时，才在这个 flavor 里算拓扑分配。算不出来，就把结果降为 Preempt。
  3. 再按"集群为空"重算一次（`WithSimulateEmpty(true)`）。空集群也放不下，报 NoFit，原因 `TopologyPlacementFailed`；否则保持 Preempt，注释写的是"配额够，但被碎片挡住"。
- **同一周期内重算拓扑时，flavor 不变。** KEP 原文："the PodSet-to-ResourceFlavor assignment remains sticky so that the quota calculations made earlier in the cycle remain valid"。〔文档：`README.md#L1773-L1797`〕
- **cohort（借用）和抢占是后加的。** alpha 阶段（v0.9）规定：ClusterQueue 只要含 TAS flavor 且属于 cohort，或开了抢占，就被标为 inactive（`README.md#L2175-L2190`）。v0.11 才放开：`kueue#4171`（队列内抢占）、`kueue#4418`（cohort 及其内部抢占）。〔文档：`KUE:CHANGELOG/CHANGELOG-0.11.md`〕
- **放开之后至今没收敛的问题**〔issue/PR，未复现〕：
  - `kueue#10815`（open）：公平共享的抢占计划不看拓扑，腾出来的资源散在不同域，拓扑一侧拒绝，抢占一侧就不做了。
  - `kueue#10497`（open）：抢占只挑了占 GPU 的受害者，同一域里不占 GPU 的阻塞者没被挑中，作业仍然放不下。
  - `kueue#17396`（open）：flavor A 配额够但拓扑上要抢占，flavor B 不用抢占就能放；Kueue 直接在 A 上抢占，没有去试 B。
  - `kueue#10659`（closed）：一个节点同时属于两个 TAS flavor 时，配额记账正确，但节点容量被重复使用。核心文件里现在有开关 `TASHandleOverlappingFlavors`（`KUE:tfs#L909`）；它是不是这个 issue 的修复，我没有核对。
  - `kueue#8881`（closed）：要求 flavor 可以分层（类似 cohort）。关闭原因我没有读〔未核实〕。

#### 2.2.2 新规则是怎么加进去的

时间线取自各版本 CHANGELOG（`KUE:CHANGELOG/CHANGELOG-0.x.md`）和文档；标"未逐个核对"的是我只从开关名推断的。

| 版本 | 加了什么 | 出处 |
|---|---|---|
| 0.9 | TAS alpha：required / preferred，`Topology` API | CHANGELOG-0.9 |
| 0.10 | 按 rank 排序（Job、JobSet、Kubeflow、StatefulSet） | `kueue#3539`、`#3591`、`#3604`、`#3751` |
| 0.11 | 队列内抢占、cohort、隐式 TAS | `kueue#4171`、`#4418` |
| 0.12 | ProvisioningRequest、节点替换（`nodeToReplace`） | `kueue#5052`、`#5287` |
| 0.13 | 两级调度（PodSet slice）、LWS 的 leader 与 worker 同域、删除 MostFreeCapacity | `kueue#5353`、`#5845` |
| 0.14 | 多个故障节点的替换、热替换升 Beta | `kueue#6648`、`#6890` |
| 0.15 | BalancedPlacement；unconstrained 从 BestFit 改成 LeastFreeCapacity | `kueue#6851`；`README.md#L1759-L1771` |
| 0.19 | 同一周期内重算拓扑分配 | `README.md#L1773-L1797` |
| 0.20 | topology spreading（alpha）；partial slices、multi-layer（版本未逐个核对） | `KUE:site/content/en/docs/concepts/topology_aware_scheduling.md#L472-L549` |

代码结构〔源码〕：

- **一个核心文件，一个核心函数。** `tfs` 在 v0.20.6 有 3243 行。入口 `FindTopologyAssignmentsForFlavor`（`#L900`），核心 `findTopologyAssignment`（`#L1495`）和 `findLevelWithFitDomains`（`#L2006`）。
- **旁边按功能拆了文件**：`tas_balanced_placement.go`、`tas_spreading.go`、`tas_partial_slices.go`、`tas_elastic_workloads.go`、`tas_dra.go`（都在 `KUE:pkg/cache/scheduler/`）。
- **没有插件接缝，每条新规则都改核心函数并加一个开关。** `KUE:pkg/features/kube_features.go` 里与 TAS 相关的开关有 28 个（按名字含 `TAS` 或 `TopologyAware` 计，另含 `SchedulerLibraryIntegration`）。核心文件里直接按开关分支的位置：
  - spreading：`tfs#L1564`
  - leader 可行性：`tfs#L1601`
  - balanced placement：`tfs#L1630`
  - partial slices：`tfs#L1462`
  - 弹性作业：`tfs#L977`
  - 多故障节点替换：`tfs#L1078`、`#L1176`
  - 比较器里的节点偏好分、祖先容量并列键：`tfs#L2570-L2629`
- **唯一稳定的接缝是"输入选项"**，不是逻辑：`WithSimulateEmpty`、`WithWorkloadInfo`、`WithAggregatedDomainUsages`、`WithTopologySpreadCounts`（`tfs#L869-L892`）。
- **规则之间的组合靠事后补**〔源码 + issue/PR〕：
  - balanced placement 不认识 partial slice，源码里有 TODO，遇到就退回默认路径（`tfs#L1626-L1630`）。
  - spreading 把候选域禁掉之后，抢占不再触发：`kueue#16021`（closed）。
  - spreading 排除了子域，父域却被选中，发布了不完整的分配：`kueue#15787`（closed，第 2 轮报告已引）。
  - partial admission 和 partial slices 的组合待查：`kueue#16116`（open）。
  - 文档里专门有一张"Feature Gate Interaction Matrix"（`topology_aware_scheduling.md#L358`）。
- **Kueue 自己的打算**〔文档〕：算法目前由互斥的 `TASProfile…` 开关选择，KEP 写"最终要引入 TAS 配置让用户选算法，再删掉开关"（`README.md#L1742-L1771`）；Stable 条件里列了"做完整的调度模拟而不只是容量计数（包括 Pod 亲和、反亲和）"（`README.md#L2219-L2236`）。

小结〔推断〕：Kueue 的做法是"一个算法 + 开关"，每次加规则都要动核心，并且要补它和已有规则的交互。它能这样做，是因为算法只做计数，不做试放。

### 2.3 Slurm（tag `slurm-26-05-6-1`）

链接约定：`SLURM:` = `https://github.com/SchedMD/slurm/blob/slurm-26-05-6-1/`。文档页是 `SLURM:doc/html/topology.shtml`（即 slurm.schedmd.com/topology.html）。

- **拓扑按分区选。** 25.05 起可以在 `topology.yaml` 里定义多套拓扑，每个分区用 `Topology=` 指定一套；没指定的用 `cluster_default`。〔文档：`topology.shtml#L462-L470`〕
- **拓扑的形状是插件。** `topology/tree`、`topology/block`、`topology/flat`，26.05 新增 `topology/ring` 和 `topology/torus3d`。每种形状自己实现选节点的算法。〔文档，同页：ring 在 `#L237`，torus3d 在 `#L272`〕新形状是加一个插件，不改已有插件〔推断〕。
- **用户选项是各插件自己认的**：tree 认 `--switches=count[@time]`，管理员用 `max_switch_wait` 限制等待时间（`#L373-L377`）；block、ring、torus3d 认 `--segment`；只有 block 认 `--spread-segments` 和 `--consolidate-segments`（`#L397-L401`）。
- **分区范围在拓扑选择之前生效。** 候选节点集先和分区的节点位图求交，再交给选择插件和拓扑插件。〔源码：`SLURM:src/slurmctld/node_scheduler.c#L3878-L3880`，由 `select_nodes` 在 `#L2622` 调用〕
- **配额（association / QOS 限额）前后各查一次。** 选节点之前 `acct_policy_job_runnable_pre_select`（`#L2536`）；选完之后 `acct_policy_job_runnable_post_select`（`#L2756`），不通过就释放刚选的资源。〔源码〕
- **拓扑和别的排序键冲突时谁赢，文档写死了。** 节点 `Weight` 会覆盖拓扑选择（`topology.shtml#L155`）。block 拓扑下，`--nodelist` 和块放置冲突时"拓扑优先"，作业拿不到分配（block 的 Limitations 一节，`#L209-L233`）。
- **文档承认的限制**〔文档〕：tree 用的是当前可用资源上的 best-fit，"可能用到比最优更多的交换机"（`#L44-L48`）；block 下节点数给范围时要逐个值评估；不能请求不相邻的块。

### 2.4 KAI、Koordinator、YuniKorn、kube-scheduler

#### KAI Scheduler（v0.19.0，`2305acfc`）

链接约定：`KAI:` = `https://github.com/kai-scheduler/KAI-Scheduler/blob/2305acfc348c9bd9cd1ab813d3feb8dfc4ab9d11/`。

- **选域的接缝是 `SubsetNodesFn` 链。** 每个插件把一个节点集合映射成一组有序的子集合；多个插件串起来，后一个在前一个的每个子集合上继续细分。拓扑插件只是其中一个。〔源码：`KAI:pkg/scheduler/framework/session_plugins.go#L415-L438`〕
- **配额在选域之前按作业查一次。** `AllocateJob` 先调 `IsJobOverQueueCapacityFn`（`KAI:pkg/scheduler/actions/common/allocate.go#L35`），通过后才调 `SubsetNodesFn`（`#L55`），再逐个子集合"检查点 → 放置 → 失败回滚"（`#L63-L67`）。〔源码〕
- **队列的节点范围靠"调度分片"。** 一个 shard 是一套独立的调度器实例，按标签圈定节点、队列、PodGroup。〔文档：`KAI:docs/operator/scheduling-shards.md#L1-L15`〕也就是说，KAI 不在一个调度器里做"队列 × 节点范围"的过滤，而是把调度器整个切开。
- **抢占和回收的搜索是"生成器组合"。**〔文档：`KAI:docs/developer/designs/reclaim-generator-portfolio-design.md`〕
  - 生成器接口只有 `Name()` 和 `Next()`，"不做模拟，只决定哪些受害者集合值得试"（`#L129-L139`）。
  - 模拟器和事后校验"仍然是权威"（`#L38`）。
  - 生成器由插件注册，顺序跟插件顺序（`#L149-L164`；代码 `session_plugins.go#L150-L175`）。
  - 有时间预算。预算用完时结果"有意是近似的"：可能有解却报无解，但"绝不会错报成功"（`#L278-L286`）。
  - 要求把"预算耗尽""生成器耗尽""没有生成器""没有尝试"区分开，并且不复用 `Unschedulable` 这个信号（`#L115-L127`、`#L288-L305`）。
  - 未来的生成器列了 `TopologyFirst`："枚举可行的拓扑域，再对每个域推出最小的受害者集合"（`#L269-L276`）。
  - 与必要条件检查的关系：必要条件检查便宜地否定一部分；有耦合、不能预先判定的情形交给有界的构造式搜索（`#L315-L317`）。

#### Koordinator（v1.8.0，`989ca85c`）

链接约定：`KOORD:` = `https://github.com/koordinator-sh/koordinator/blob/989ca85c62abcca92b303aa12fd2ccff2ed30fed/`。

- **配额树可以绑定节点范围。** `ElasticQuotaProfile` 有 `quotaName` 和 `nodeSelector`。〔源码：`KOORD:apis/quota/v1alpha1/elastic_quota_profile_types.go#L26-L37`〕多棵配额树的设计文档是 `docs/proposals/scheduling/20240206-multi-tree-quota.md`，我只看了文件名和类型定义〔未核实正文〕。
- **选域挂在 kube-scheduler 框架的扩展上。** Coscheduling 插件实现了 `FindOneNodePlugin`（`KOORD:pkg/scheduler/plugins/coscheduling/coscheduling.go#L58-L59`、`#L141-L142`），整组规划在第一个 Pod 的周期里完成，后面的 Pod 跟着走。〔源码 + 文档：`KOORD:docs/proposals/scheduling/20250611-networktopology-aware-scheduling.md#L467-L480`〕
- **抢占复用同一个规划函数。** 受害者移除之后，用 `PlanNodesForGangGroup` 判断"拓扑和资源是否同时满足"，而不是只看资源。〔文档：同上 `#L486-L490`〕
- **明确不做的**〔文档：同上 `#L92-L102`〕：成员不同质的组（例如推理的 prefill / decode）；弹性伸缩（只支持全有或全无）。

#### YuniKorn（v1.10.0）

- 队列属于 partition，partition 自带节点排序策略和抢占配置：`PartitionConfig{Queues, PlacementRules, Preemption, NodeSortPolicy}`。〔源码：`https://github.com/apache/yunikorn-core/blob/v1.10.0/pkg/common/configs/config.go#L61-L67`〕
- 我没有在 YuniKorn 里找到"整组按机架或交换机选一个域"的功能。只 grep 了配置结构，没有读调度代码〔未核实〕。

#### kube-scheduler（KEP-5732、KEP-4671）

链接约定：`KEP5732:` = `https://github.com/kubernetes/enhancements/blob/72907deaa85eae6e208bc95c5f74dd27c1911345/keps/sig-scheduling/5732-topology-aware-workload-scheduling/README.md`。算法细节第 1、2、5 轮报告已写，这里只列和本轮问题有关的。

- **接缝是两个新插件接口**：`PlacementGeneratePlugin`（给出候选节点集合）和 `PlacementScorePlugin`（给已证明可行的候选打分）。中间的可行性检查复用逐 Pod 的 Filter。〔文档：`KEP5732:#L292-L350`〕
- **多个生成器的结果按"非空交集"合并**，KEP 举的例子是"拓扑 + 一个由资源驱动的生成器"。〔文档：`#L426-L432`；源码位置见第 2 轮报告〕
- **DRA 计划作为一个生成器接进来**："DRAPlugin 将按 PodGroup 的 ResourceClaim 生成 placement"。〔文档：`#L476-L487`〕
- **队列和配额明确不在调度器里做**：非目标写着"不替代 Kueue 这类排队和准入系统""不在 kube-scheduler 里实现 workload 级的排队、公平或配额"。〔文档：`#L159-L163`〕
- **抢占是另一个 KEP（5710），以回调方式复用选域算法**：移除潜在受害者后重新生成 placement、选最好的一个，再尽量保留受害者。〔文档：`#L465-L472`〕
- **不做回溯**：非目标和风险两处都写了"只支持组内 Pod 顺序处理，避免复杂的回溯"。〔文档：`#L167-L168`、`#L209-L213`〕
- **列为以后做的**〔文档：`#L488-L508`〕：带回退的优先 placement、纯偏好约束、多层嵌套约束、相同 PodGroup 副本的优化、显式的拓扑定义资源。

### 2.5 归纳出的模式

**（一）队列的节点范围放在哪里**

| 系统 | 做法 | 相对选域的位置 |
|---|---|---|
| Slurm | 分区的节点位图；25.05 起分区还决定用哪套拓扑 | 选域之前 |
| Kueue | flavor 的 `nodeLabels` + `topologyName`；队列通过"有哪个 flavor 的配额"间接绑定 | 选域之前（先选 flavor，再在 flavor 内选域） |
| KAI | 调度分片：整个调度器按节点池切开 | 选域之前（不在同一个调度器里） |
| Koordinator | 配额 profile 的 `nodeSelector` | 生效位置未核实 |
| YuniKorn | partition | 选域之前（没有找到组级选域） |
| kube-scheduler | 不做队列 | — |
| **Volcano 上游** | nodegroup 亲和；`QueueNodeFilterFn` | **选域之后**（只在已选定的 HyperNode 内过滤），抢占和回收不过滤 |

除 Volcano 外，查到的系统都在选域之前就把节点集合缩到队列范围内。Volcano 目前的顺序已经产生了 volcano#6169。

**（二）配额检查相对选域的位置**

| 系统 | 选域之前 | 选域之后 |
|---|---|---|
| Slurm | `acct_policy_job_runnable_pre_select` | `acct_policy_job_runnable_post_select`，不过就释放 |
| Kueue | 先按配额选 flavor | 同周期内重算拓扑时 flavor 不变；配额够而拓扑放不下时转为"需要抢占" |
| KAI | `IsJobOverQueueCapacityFn`（作业级） | 逐 task 另有 `IsTaskAllocationOnNodeOverCapacityFn`（`session_plugins.go#L400`，调用点我没读〔未核实〕） |
| Volcano 上游 | `capacity` / `proportion` 的作业级检查（本轮没有重读） | "队列在某 nodegroup 上的上限"在逐 task 的 predicate 里 |

"队列在某一组节点上的配额"只有两个系统有：Kueue（flavor 配额，天然如此）和 Volcano（nodegroup 注解）。Kueue 把它放在选域之前，代价是 flavor 一旦选定就不换（`kueue#17396`）。Volcano 把它放在最后，代价是筛选和抢占模拟都看不到它（volcano#6244）。

**（三）加新规则时要改什么**

| 系统 | 接缝 | 加一条新规则要动什么 |
|---|---|---|
| Kueue | 没有；一个算法 + 开关 + 输入选项 | 改核心函数，补与已有规则的交互 |
| Slurm | 拓扑形状是插件 | 新形状加插件；新的用户选项改对应插件 |
| KAI | `SubsetNodesFn` 链；抢占侧的生成器组合 | 加一个产生节点子集的插件，或加一个生成器；试放和校验不动 |
| kube-scheduler | `PlacementGenerate` / `PlacementScore`，多个生成器求交 | 加一个生成器或打分插件；可行性检查不动 |
| Volcano 上游 | 梯度函数按 HyperNode 名字求交（volcano#5349）、`HyperNodeOrderFn`、`QueueNodeFilterFn` | 加插件；allocate 的放置函数里另有针对提名节点、已有放置、队列缓存的专门处理（`VOL:pkg/scheduler/actions/allocate/allocate.go#L933-L965`） |

共同点〔推断〕：有试放的系统（KAI、kube-scheduler、Volcano）都把"提出候选"做成插件，把"试放和校验"留作唯一的权威。只做计数的系统（Kueue）没有这层分工，所以每条规则都进核心。

**（四）哪些设计在新规则到来时被重写过**

- Kueue：cohort 和抢占从"禁止"到"支持"跨了两个版本，遗留问题至今未清（2.2.1）；算法选择从"开关"走向"配置"还没做。
- kube-scheduler：KEP-5732 从 alpha 到 beta 把"评估全部 placement"改成"采样 + 首个成功即停"，并补了多生成器合并（第 1、2 轮报告）。
- Volcano：volcano#5349 为了加 PodGroup 反亲和，先做了"梯度按名字求交""minResource 预过滤上移"两项框架改动（volcano#5347 的 Task 1）。
- KAI：回收的场景枚举从"无界穷举"换成"有界生成器组合"（设计文档 `#L38`）。

## 3. B 的发现：贪心选域解决不了的场景类

读法：

- "解决"指算法本身能处理这一类，不靠运气。"部分"指只处理了一个特例。"接受"指文档或 issue 里承认不处理，或者功能直接被禁用。"回避"指靠一个前提（例如单元在该层只占一个域）让这类情形不出现。"未查到"指我没找到相关功能，不能证明没有。"未核实"指有相关功能但我没有读到足以下结论的材料。
- 链接缩写沿用第 2 节。`KEP5732:` 行号是 `72907dea` 版本的。`kai#N` 指 `https://github.com/kai-scheduler/KAI-Scheduler/issues/N`。
- 前几轮报告已经写过的事实，只给报告名，不重复出处：第 1 轮 = `community-research.md`，第 2 轮 = `community-research-round2.md`，第 3 轮 = `academic-research-round3.md`，第 5 轮 = `relations-weights-research-round5.md`。

### 3.1 总表

| 场景类 | Kueue TAS | KAI | Koordinator | kube-scheduler | Slurm | Volcano 上游 |
|---|---|---|---|---|---|---|
| (1) 域内任务大小不一 | 部分（只处理 1 个 leader + workers） | 接受 | 接受（假设同质） | 接受（不回溯） | 未核实 | 接受 |
| (2) 相同副本要共用一个域 | 解决（按 slice 计数），限同质 | 部分（聚合预筛，段各自选域） | 不适用 | 接受（列为以后做） | 解决（`--segment`，文档级） | 接受 |
| (3) 可跨多域的子单元之间打散 | 回避（打散要求每组只占一个域） | 未查到 | 未查到 | 接受（只有逐 Pod 语义） | 回避（段在块内） | 未定义 |
| (4) 只含部分成员的共置组 | 部分（恰好 2 个 PodSet，其一为 1 副本） | 部分（只有包含树） | 部分（全组同一规格） | 接受（嵌套约束列为以后做） | 未核实 | 提议中（volcano#5347 Task 3） |
| (5) 同周期内作业之间的反亲和 | 接受（按顺序，先到先得） | 未查到 | 未查到 | 接受（逐 Pod、对称） | 未查到 | 接受（逐个作业） |
| (6) 遵守拓扑的抢占 | 部分（每个受害者重算；有未修的 bug） | 部分（生成器 + 模拟；`TopologyFirst` 未做） | 解决（设计上复用规划函数） | 解决（KEP-5710 回调选域算法） | 未核实 | 部分（gangpreempt / gangreclaim；旧 preempt / reclaim 不做） |
| (7) 弹性或部分运行的作业长进满的域 | 接受（弹性作业禁用 required / preferred） | 部分（弹性段不阻塞分配） | 接受（非目标） | 未核实 | 未核实 | 接受（留在原域，等资源） |
| (8) 跨作业的全局优化 | 不做（只在单个作业内用过动态规划） | 未查到（有 consolidation 动作，未读） | 未查到 | 不做（非目标） | 未查到 | 不做（路线图里有碎片整理组件） |

### 3.2 逐类说明

#### (1) 域内任务大小不一（小任务占了大任务唯一能用的节点）

- **Kueue：部分。** 一个 PodSet 内的 Pod 相同，算法只数"能放几个 Pod"。两个 PodSet 的组只允许"1 个 leader + 若干 worker"，并为 leader 单独算可行叶子、优先保住 leader 的域（`KUE:tfs#L797`、`#L2270`，开关 `TASLeaderPodSetFeasibility`）。〔源码〕
  - 加这个特例之前的失败：只用 worker 的可行性检查 leader，放行后 leader 无处可去（`kueue#15373`，第 2 轮报告已引）。
  - 一般情形（多个大小不同的 PodSet 共用一个域）不支持：`kueue#11953`（open）。
  - 仍有顺序依赖：`kueue#17556`（open），两个 PodSet 谁在前决定了能否放下。
- **KAI：接受。** 预筛用各维度的最大请求当代表，会误拒大小不一的作业（`kai#2546`，第 1、2 轮报告已引）。域内按任务顺序放，失败只在父级候选之间重试。〔源码，第 2 轮报告〕
- **Koordinator：接受。** 设计文档把"成员不同质"列为非目标。〔文档：`KOORD:docs/proposals/scheduling/20250611-networktopology-aware-scheduling.md#L94-L98`〕
- **kube-scheduler：接受。** "只支持组内 Pod 顺序处理，避免复杂的回溯"。〔文档：`KEP5732:#L209-L213`〕
- **Slurm**：异构作业（het job）各部分的放置顺序我没有核实〔未核实〕。
- **Volcano 上游：接受。** 域内按 `TaskOrderFn` 逐个放，没有重排。

结论：没有系统用搜索解决这一类。Kueue 只为"1 个 leader"写了专门代码。

#### (2) 相同副本要共用一个域，但第一个贪心选走了只装得下一个的最优域

- **Kueue：解决，限同质。** PodSet slice 把"一个 slice 必须在某层的一个域里"变成计数：每个域自底向上算"能装几个完整的 slice"，上层域必须装得下全部 slice（`KUE:tfs#L130` 的 `fitsSlices`、`#L3026` 的 `fillInCountsHelper`）。选域时看的是整组的数量，不是第一个 slice。〔源码〕
  - 代价：只适用于同一个 PodSet 切出来的等大 slice。
  - 已知问题：`kueue#15277`（open），slice 划分准入了放不下的作业，余下的 Pod 一直被 gate 住且没有反馈。
- **Slurm：解决（文档级）。** block 拓扑的 `--segment` 把作业切成等大的段，`--consolidate-segments` 要求所有段落在同一个上层块里；算法先选能装下整个请求的最小块层，再选下层块。〔文档：`SLURM:doc/html/topology.shtml#L397-L401`；算法描述在同页 Block Topology 一节〕我没有读对应源码〔未核实〕。
- **KAI：部分。** 父 SubGroup 的约束先用整棵子树的聚合需求预筛候选域，然后子组逐个放；一个失败就回滚，换下一个父级候选（第 5 轮报告）。按段切分时，"每个段独立调度进满足约束的域，不同的段可以落在不同的域"。〔文档：`KAI:docs/topology/segments.md#L57-L67`〕
- **kube-scheduler：接受，列为以后做。** Future Extensions 第 4 条："对相同的 PodGroup（副本），在一次 placement 里调度尽可能多的副本"。〔文档：`KEP5732:#L502-L504`〕
- **Volcano 上游：接受。** SubJob 逐个选域，第一个成功即定。

结论：能解决这一类的两个系统（Kueue、Slurm）用的都是**按数量计数**，前提是副本相同。用试放的系统都接受这个限制。

#### (3) 可以跨多个域的子单元之间打散

- **Kueue：回避。** topology spreading 只在 required 模式下生效（`KUE:tfs#L1564` 的条件含 `state.required`），也就是每个组在打散层恰好占一个域。多 Pod 的副本必须共用一个 `podset-group-name` 才算一个单位。〔源码 + 文档：`KUE:site/content/en/docs/concepts/topology_aware_scheduling.md#L541-L549`〕
- **Slurm：回避。** `--spread-segments` 的含义是"同一个基本块里的节点不分给不同的段"，段本身不跨块。〔文档：`topology.shtml#L397-L399`〕
- **kube-scheduler：只有逐 Pod 语义。** Pod 反亲和和 topologySpread 都按 Pod 计，没有"单元"的概念（第 2、5 轮报告）。
- **KAI、Koordinator**：没有找到组级的打散（第 2、5 轮报告）〔未查到〕。

结论：第 5 轮报告的判断仍然成立——"一个子单元自己跨多个域时，反亲和怎么算"在这些系统里没有现成语义，都靠"单元在该层只占一个域"的前提绕开。

#### (4) 共置组只包含作业的一部分成员，且成员约束不同

- **Kueue：部分。** `podset-group-name` 的组必须恰好 2 个 PodSet，且至少一个只有 1 个副本。〔源码：`KUE:pkg/controller/jobframework/tas_validation.go#L259-L293`〕
  - 放宽的请求：`kueue#11953`（open，来自 Grove 集成）。issue 自己把 preferred 的情形称为"更难的优化问题"，留作以后。
  - 同一个 PodSet 同时写 required 和 preferred（不同层）会被校验拒绝：`kueue#9361`（open）。
- **KAI：部分。** 只有包含树：父 SubGroup 带约束，子组各带自己的约束。〔源码：`KAI:pkg/scheduler/actions/common/allocate.go#L47-L76`；第 5 轮报告〕
- **Koordinator：部分。** gang group 整组一起规划，规格取第一个 gang 的，组内不能有不同的拓扑要求（第 5 轮报告）。
- **kube-scheduler：接受。** 多层嵌套约束列为以后做（`KEP5732:#L498-L500`）；KEP-6012 明确不做兄弟回溯（第 5 轮报告）。
- **Volcano 上游：提议中。** volcano#5347 的 Task 3。

结论：通用的"N 个子单元 + 任意共置项"没有系统支持。

#### (5) 同一周期内作业之间的反亲和（先放的拿走了后放的需要的域）

- **Kueue：接受顺序依赖。** 评估阶段逐个作业处理；后面的作业若因前面的占用而放不下，0.19 起改成重算，之前直接以 `FailedAfterNomination` 失败。〔文档：`KUE:keps/2724-topology-aware-scheduling/README.md#L1773-L1797`〕另有 `kueue#14570`（closed）：两个队列的作业在同一周期被分到同一个节点，而且都提交了。打散是"在准入时按命名空间评估，已准入的作业不再重新平衡"。〔文档：`topology_aware_scheduling.md#L541-L549`〕
- **kube-scheduler**：Pod 反亲和逐 Pod 评估，"不前瞻"。〔文档：`KEP5732:#L940-L945`〕
- **Volcano 上游**：逐个作业处理；"为腾出冲突域而驱逐"在设计文档里列为 Future（2.1.3）。
- **KAI、Koordinator、Slurm**：没有找到作业级的拓扑反亲和（第 2 轮报告）〔未查到〕。

结论：查到的系统都是先到先得，没有一个在同一周期内对多个作业联合求解。

#### (6) 遵守拓扑约束的抢占（按域挑受害者）

- **Kueue：部分。** 每试一个受害者就重跑一次完整的拓扑分配（第 1 轮报告）。性能问题 `kueue#13148`（closed）。未修的：`kueue#10497`（少挑了同域里不占 GPU 的阻塞者）、`kueue#10815`（公平共享的抢占计划不看拓扑）、`kueue#17396`（不试不用抢占的另一个 flavor）。已修的：`kueue#16021`（打散把域禁掉后抢占不触发）。〔issue/PR〕
- **KAI：部分。** 生成器提出受害者集合，再用同一套分配流程（含拓扑）模拟。专门"按拓扑域枚举，再求每个域的最小受害者集合"的 `TopologyFirst` 生成器还在"可能的未来生成器"表里。〔文档：`KAI:docs/developer/designs/reclaim-generator-portfolio-design.md#L269-L276`〕早先有预筛在抢占求解前就把满的域否掉的问题（`kai#1591`，第 2 轮报告）。
- **Koordinator：解决（设计上）。** 移除受害者后用同一个规划函数判断拓扑和资源。〔文档：`KOORD:docs/proposals/scheduling/20250611-networktopology-aware-scheduling.md#L486-L490`〕我没有读实现〔未核实〕。
- **kube-scheduler：解决（beta 扩展）。** 抢占（KEP-5710）以回调方式调用选域算法。〔文档：`KEP5732:#L465-L472`〕
- **Volcano 上游：部分。**
  - `gangpreempt`、`gangreclaim` 按 HyperNode 逐域评估，候选域截到 `maxDomains`（默认 8）。〔源码：`VOL:pkg/scheduler/actions/gangpreempt/gangpreempt.go#L150`、`VOL:pkg/scheduler/actions/utils/util.go#L60-L95`〕
  - 已知问题：volcano#6169（截断漏掉唯一可用的域）、volcano#6065（驱逐了最终方案不需要的受害者）、volcano#6244（nodegroup 配额用完后同队列不抢占）。
  - 旧的 `preempt` / `reclaim` 不看 HyperNode：volcano#4374（open）；拓扑感知的 reclaim 是 PR volcano#5920（open）。
  - 设计文档 `VOL:docs/design/preempt-action-support-topology.md` 把 gang 抢占列在范围之外。

结论：做得最干净的是"抢占把选域算法当回调"（kube-scheduler、Koordinator）。其余系统都有"抢占计划和拓扑各算各的"留下的 bug。

#### (7) 弹性或部分运行的作业长进已满或被排除的域

- **Kueue：接受。** 弹性作业带 required 或 preferred 拓扑会被 webhook 拒绝，只支持 unconstrained。〔源码：`KUE:pkg/controller/jobs/job/job_webhook.go#L256-L265`〕放开的请求是 `kueue#13640`（open）。已支持的部分仍在出问题：`kueue#17556`、`kueue#18663`、`kueue#18371`（都 open）。
- **Koordinator：接受。** 非目标："只支持全有或全无"。以后的想法是加一个打分插件，让新 Pod 尽量靠近已有 Pod。〔文档：同上 `#L100-L102`〕
- **KAI：部分。** 超出 `MinMember` 的段 `MinMember = 0`，"不阻塞分配"。〔文档：`KAI:docs/topology/segments.md#L63`〕长进满域时怎么处理我没有读〔未核实〕。
- **Volcano 上游：接受。** 已有放置的作业跳过 minResource 预过滤，注释写"让运行中的 gang 留在已建立的拓扑域里"。〔源码：`VOL:pkg/scheduler/actions/allocate/allocate.go#L1303-L1316`〕域满了就等。相关的 open issue：volcano#5856（Pod 被杀后没有回到原 HyperNode）。

结论：这一类普遍不支持。有支持的也只是"留在原域里等"，没有系统会为扩容迁移已运行的部分。

#### (8) 跨作业的全局优化

- **在线调度路径上没有系统做。** kube-scheduler 的非目标写明"一次只为一个 Workload 做放置决定"（`KEP5732:#L159-L161`）。
- **单个作业内部的最优选域**：Kueue 的 BalancedPlacement 用了动态规划选域集合（`KUE:pkg/cache/scheduler/tas_balanced_placement.go`）；是否把它开放给 BestFit 是 `kueue#10574`（open），issue 自己说"一般情况下大概不值得"。
- **离线或旁路组件**：Volcano 的 v1.17 路线图计划做"按 PodGroup 迁移的碎片整理组件"（volcano#6166）；KAI 有 consolidation 动作，和回收、抢占共用同一个求解器（`reclaim-generator-portfolio-design.md#L46`），我没有读它的算法〔未核实〕。
- **学术系统**（第 3 轮报告已核对原文）：Quincy 和 Firmament 用最小费用流，Medea 用 ILP（每轮 2 个长运行应用、10 秒间隔、5000 台机器平均 850 ms），TetriSched 用 MILP。它们相对贪心的收益和求解延迟的数字见第 3 轮报告 D15、G21。

## 4. 对本设计的含义

这一节是我的归纳〔推断〕，依据是第 2、3 节的事实。我没有改设计文档，也没有读完 `DESIGN.md`；对设计现状的引用只来自 `DESIGN.md` §6.3 和 §10.2 两张表。

### 4.1 可扩展性

**（一）"提出候选"和"试放校验"分开，是同类系统里站得住的接缝。**

本设计的筛选、排序是"提出候选"，验证是"试放校验"。有试放的三个系统都是这个分工：

- kube-scheduler：`PlacementGenerate` 给候选，逐 Pod 的 Filter 判可行，`PlacementScore` 打分。
- KAI：`SubsetNodesFn` 给候选；抢占侧的生成器"不做模拟"，模拟器"仍然是权威"。
- Volcano 上游：梯度函数给候选，dry-run 判可行。

反例是 Kueue：没有这层分工，每条规则都进核心函数，规则之间的交互靠事后修（2.2.2）。

**（二）上游接下来要加的东西，各自落在哪一步，有没有先例。**

| 要加的东西（出处见 2.1.3） | 落在哪一步 | 同类系统的做法 |
|---|---|---|
| 新的硬约束（排除节点、限定域） | 筛选：节点集合求交 | kube-scheduler 多个生成器求非空交集；KAI `SubsetNodesFn` 链；Volcano 梯度按名字求交 |
| 新的偏好 | 排序：加一个键 | Kueue 在比较器里加键（节点偏好分、祖先容量），每次都改比较器 |
| 设备类资源（DRA、xPU） | 资源必要条件 + 验证 | KEP-5732 计划让 DRA 插件当生成器 |
| 抢占、回收按拓扑 | 把选域当回调，在"受害者已移除"的视图上重跑 | kube-scheduler（KEP-5710）、Koordinator |
| backfill、enqueue 预检、碎片整理、给别的调度器用 | 只调用筛选和排序，不验证或另行验证 | 没有直接先例；Kueue 的"按空集群再算一次"是只用计数回答问题的例子 |
| 一个集群多套拓扑 | "层 ≤ h"要相对某一棵树解释 | Slurm 25.05 每个分区一套拓扑；Kueue 每个 flavor 一套拓扑 |

需要设计方自己确认的一点：如果设计里的层号是全局唯一的一套，volcano#5732 落地时"层 ≤ h"的含义要跟着改。我没有核对设计在这一点上的写法。

**（三）queue + HyperNode 的三种形态，和它们的落点。**

1. **队列限定可用的节点或域（硬限制）。**
   - 落点：筛选。把"队列不可用的节点"当成又一个排除来源，和 required 反亲和排除的节点并在一起。
   - 依据：Slurm、Kueue、KAI、YuniKorn 都在选域之前把节点集合缩到队列范围内（2.5 表一）。
   - 上游已有的钩子 `QueueNodeFilterFn` 的约定（只缩小、session 内稳定、保持顺序）正好满足筛选的需要。但上游现在只在选域之后调用它。
   - 不这样做的后果已经有实例：volcano#6169。同一个 issue 还说明，**候选域的预算要在队列过滤之后计数**。
2. **队列在某组节点或域上的配额上限。**
   - 落点分两部分。静态部分进资源必要条件：域在队列范围内的剩余额度，是这个队列在该域可放量的上界。精确检查留在验证，因为额度随会话内的分配变化。
   - 依据：Kueue 先按配额选池、再在池内选域；Slurm 选前选后各查一次；KAI 选域前按作业查一次。
   - 两个要避开的坑：Kueue 先选定池就不回头（`kueue#17396`）；Volcano 把上限只放在逐 task 的 predicate 里，抢占模拟看不到（volcano#6244）。
3. **队列偏好某些域（软）。**
   - 落点：排序键。
   - 依据：上游的 nodegroup preferred 现在是节点分数（volcano#5110）。第 1 轮报告的结论是节点分数不影响选域，所以按现状它对选域不起作用。

**（四）预算和报告。**

KAI 的生成器设计给了一份可以对照的约定（`KAI:docs/developer/designs/reclaim-generator-portfolio-design.md#L278-L305`）：

- 有界搜索的否定结果是近似的，可能漏解；肯定结果必须经过完整模拟。
- 报告要区分"预算用完""候选用完""没有尝试"，并且不复用 `Unschedulable`。

这和第 2 轮报告给本设计的建议（预算截断时不得报"全局不可行"）一致，现在多了一个生产系统的设计文档作先例。

### 4.2 解决不了的场景：哪些是共有的限制，哪些别人做得更好

| 场景类 | 本设计的现状（取自 `DESIGN.md` §6.3、§10.2） | 同类系统 | 含义 |
|---|---|---|---|
| (1) 域内任务大小不一 | 不处理 | 都接受；Kueue 只为 1 个 leader 写了特例 | 共有限制 |
| (2) 相同副本共用一个域 | 靠有限重试调整子组先后 | Kueue、Slurm 用计数解决（限同质）；KAI、kube-scheduler 接受 | 有可借鉴的做法，见下 |
| (3) 可跨多域的子单元之间打散 | 设计自己定义了语义 | 都靠"单元只占一个域"回避 | 没有先例可以对照，语义要靠自己的测试守住 |
| (4) 只含部分成员的共置组 | 作为复合单元处理 | 都只支持特例（2 个 PodSet、包含树、同一规格） | 设计走在前面，同样没有先例对照 |
| (5) 同周期内作业之间的反亲和 | 已列为限制 | 都是先到先得 | 共有限制 |
| (6) 遵守拓扑的抢占 | "抢占一侧不按可用域工作" | kube-scheduler、Koordinator 把选域算法当回调；Kueue、KAI、Volcano 各有未修的 bug | 差距最明确的一类，见下 |
| (7) 弹性作业长进满的域 | 没有测弹性 gang | 普遍不支持或禁用 | 共有限制 |
| (8) 跨作业的全局优化 | 不处理 | 在线路径上都不做 | 共有限制；上游打算放到旁路组件里 |

两点可借鉴的：

1. **对 (2)：给相同的子单元加一个计数型的必要条件。** Kueue 和 Slurm 能解决这一类，是因为先算"这个域能装几个完整的子单元"，再选能装下全部的域。本设计的筛选阶段已经有资源必要条件，可以对"多个相同的 SubGroup 必须共用一个上层域"的情形加同样的计数。它只是必要条件，前提是子单元相同。我没有验证它在本设计里能减少多少漏解。
2. **对 (6)：让选域入口可以在"受害者已移除"的视图上被调用。** 这是 kube-scheduler 和 Koordinator 的做法。它也是上游 v1.17 最确定要动的方向（volcano#5920、volcano#5984、volcano#5994、volcano#6169 都在路线图或已被认领）。本设计现在把抢占列在范围之外；如果入口的签名里写死了"当前空闲资源"，以后接抢占要改入口。

一点提醒：(3) 和 (4) 上本设计比查到的所有系统都走得远。这不是缺点，但意味着这两类的正确性没有外部实现可以对照，只能靠设计自己的对照求解器和测试。


## 5. 没有查到或无法确认的

**Volcano 上游**

- 没有找到"队列绑定 HyperNode"或"按 HyperNode 给队列配额"的 issue、PR 或设计文档。检索是关键词匹配，多词查询大多返回空，不能证明不存在。
- 2026 路线图讨论 volcano#5035：按 topology、hypernode、queue 等关键词 grep 正文没有命中，没有进一步读；它链接的 Google 文档没有打开。
- PR volcano#5920 只读了描述，没有读 diff。
- volcano#5984、#5994、#5945、#5946、#6065、#6027、#3948 只见于路线图的条目，没有逐个打开。
- `capacity`、`proportion` 的作业级配额检查在 allocate 里的调用位置，本轮没有重读。

**Kueue**

- 读的是 v0.20.6；main 上的差异没有看。
- `kueue#8881`（分层 flavor）为什么关闭，没有读评论。
- partial slices、multi-layer 是哪个版本引入的，只从开关名和文档推断。
- 抢占里"每个受害者重算一次拓扑"的行号沿用第 1 轮报告（v0.20.5），没有在 v0.20.6 重新定位。
- 所有 issue 都只读了正文前一千多个字符和最后一两条评论，没有复现。

**Slurm**

- 只读了文档页和 `node_scheduler.c` 的三处。`topology/block` 处理 `--segment` 的源码、het job 各部分的放置顺序、抢占时拓扑怎么参与，都没有读。
- 文档页行号对应 tag `slurm-26-05-6-1`；slurm.schedmd.com 上的页面没有版本号。

**KAI**

- 读的是 v0.19.0（`2305acfc`）。生成器组合是设计文档，文档里的两个生成器名在 `session_plugins.go#L157-L175` 出现，但我没有读求解器实现来确认它与文档完全一致。
- consolidation 动作、弹性作业长进满域时的行为、`IsTaskAllocationOnNodeOverCapacityFn` 的调用点，都没有读。
- `kai#1537` 只见于设计文档的引用。

**Koordinator**

- 多配额树的设计文档只看了文件名；`ElasticQuotaProfile.nodeSelector` 在调度时怎么生效没有读。
- "抢占复用规划函数"只读了设计文档，没有读实现。

**YuniKorn**

- 只 grep 了配置结构。"没有组级的拓扑选域"是没找到，不是确认没有。

**kube-scheduler**

- 本轮只重读了 KEP-5732 的目标、非目标、接口、beta 扩展、Future、Alternatives。KEP-4671、KEP-5710、KEP-5729 没有打开；k/k 源码沿用第 1、2 轮报告。

**其他**

- 没有查 YARN、Mesos、Nomad、Flux、PBS。
- 学术系统沿用第 3 轮报告，没有新增检索。
