# 第 7 轮：架构可扩展性分析（extensibility analyst）

- 任务：004-topology-scheduling-refactor-reexamination
- 基线：社区 main `volcano-sh/volcano` master @ `d423e427c`（只读检出 `/tmp/vc-r7-up0`）；`dev-1.14` 不作为基线，本报告不引用其实现
- 被评审对象：`DESIGN.md`（到第 6 轮的草稿）§4.1–§4.8、§7、§8，以及 main 上的原型 `probes/prototype-round6-upstream-master-d423e427c.patch`
- 证据级别：静态阅读（main 源码）＋ 调度器单测级探针（原型 + 仅测试用插件）；没有 Kind 运行
- 状态：完成

## 0. 结论先行

- 三段流程（筛选 → 排序 → 验证）本身不妨碍扩展：新的**容器类硬规则**和新的**预先可算的分数**现在就能通过已有回调接入，`allocate` 一行不用改（H 探测，§f.3）。
- 但设计目前只给"分数"写了提供方合同（§4.3.5）。**筛选侧的合同没有写全**，有三处会让未来的规则只能停在"仅验证"这一级，或者接入后三个阶段各看各的节点：
  1. **节点视图不统一。** main 上已有的 `QueueNodeFilterFn` 只在试放时生效；总量检查、资源必要条件、域分数看的都是域的全部节点。设计把"可用域"定义成 gradient 插件给出的域集合，没有把队列过滤算进去。Q1 探测里，重构后的流程（含资源必要条件）在队列不能用的机架上仍然每个都试放一次：32 个机架时 31 次白试，决策记录写的原因是 `0/0 nodes are unavailable`，看不出是队列的限制。把三个阶段改成用同一份节点列表（约 100 行原型改动）后白试为 0，记录写明 `0 of 4 nodes usable (queue q1 node filter …)`（§f.2）。
  2. **必要条件不是扩展点。** 总量检查和"每节点能放几个"都写死在 `allocate` 里，只认节点空闲资源。队列余量、(队列, 域) 配额、每域副本上限这些"不用试放就能证明放不下"的规则没有地方挂，只能靠 `Allocatable` / predicate 在试放里逐个失败。
  3. **分数提供方拿到了节点列表却可以不用。** `network-topology-aware` 的装箱分按 HyperNode 名字读自己的缓存，不读传进来的节点列表。域被部分排除（可用域、队列过滤）时，统一视图传下去它也不变（H-b 探测：可用部分应得 100，实际 50）。
- **还有一处写死的入口**：只有 `JobInfo.RequiresHyperNodeAllocate()` 为真的作业才进入选域流程。插件新加的 HyperNode 规则（包括用 gradient 写的队列绑定）对没有网络拓扑的普通作业不生效，也没有提示（H-c 探测：回调 0 次，Pod 落在规则之外）。
- 接不上的有三类，都是结构性的，应写进非目标而不是留作隐含假设：**需要试放结果的分数**（H3b，排序在试放之前）、**候选是"域的集合"**（H4：最多跨 k 个 tier-t 域；候选单位是单个 HyperNode）、**多套拓扑或一个节点属于多个 HyperNode 作为一等概念**（H5b）。三者都能以 predicate 兜底，正确性不受影响，代价是试放次数和原因的清晰度。
- 队列 + HyperNode：Q1（硬绑定）补上统一节点视图后到"筛选级"；Q4（隔离）与 required PodGroup 反亲和同形，随设计步骤 6 可接；Q2 的软偏好现在就能用 `HyperNodeOrderFn` 接，"自有域严格先于借用域"需要层序合成规则；Q3（按 (队列, 域) 的配额）现在只能是 predicate（Q3 探测：32 个机架时 93 次多余的任务试放），做成必要条件提供方后为 0；Q5（域内跨队列回收）落在抢占路径，设计 §7 已承认该路径未改；Q6（队列自己的搜索根）现在就能用 gradient 回调表达，限于进入选域流程的作业。

## a. 现有扩展点清单（main @ d423e427c）

路径相对 `pkg/scheduler/`。"节点视图"指这个点在做判断时看到的是哪些节点。

### a.1 选域（HyperNode）相关

| 扩展点 / 钩子 | 定义与调用处 | 谁注册 | 阶段 | 节点视图 | 备注 |
| --- | --- | --- | --- | --- | --- |
| `HyperNodeGradientForJobFn` / `HyperNodeGradientForSubJobFn`（带 `SearchPurpose`） | `api/types.go:427-455`；`framework/session_plugins.go:1161,1182` | `network-topology-aware`（`network_topology_aware.go:315,334`）、`group-topology-affinity`（`group_topology_affinity.go:92,96`） | 筛选：给出"允许的域"，按层分组 | 只有域的名字，不涉及节点 | 开关 `EnabledHyperNodeGradient`（`conf/scheduler_conf.go:105`）。返回值三态：`Unconstrained` / 域列表 / 零值=拒绝 |
| 多插件合成 `resolveHyperNodeGradients` / `intersectHyperNodeGradients` / `rebuildGradientsByTier` | `framework/session_plugins.go:1205,1263,1292` | 框架固定 | 筛选 | 域名集合求交 | **层序不取自任何插件**：求交后按 `Tier()` 升序重建（`PurposeEvict` 时降序）。插件返回的分层顺序被丢弃 |
| 排除原因 `ComputePluginExcludedHyperNodes` | `api/unschedule_info.go:107-160` | 框架固定 | 筛选 | — | 原因只有"哪个插件没列它"；标签来自写死的表 `hyperNodeExclusionLabels`（107 行），第三方插件显示为插件名，插件不能给出自己的原因文本 |
| 总量检查 `FilterGradientsByMinResource` | `actions/allocate/allocate.go:1306-1358` | **写死在 allocate** | 筛选 | `ssn.RealNodesSet[域]` 的全部节点的 `Idle` / `FutureIdle` 之和 | 不是扩展点；不看队列过滤 |
| `HyperNodeOrderFn` | `api/types.go:381`；`session_plugins.go:1115`（`HyperNodeOrderMapFn`）；`util/scheduler_helper.go:145` | `network-topology-aware`（`:307`）、`group-topology-affinity`（`:104`） | 现行：试放之后在成功的候选里比分 | 调用方传 `ssn.RealNodesList[域]`（`allocate.go:756`）；**NTA 不读这个列表**，按域名读 `hyperNodeResourceCache`（`network_topology_aware.go:436`），并列加分直接读 `ssn.RealNodesList`（`:402`） | 开关 `EnabledHyperNodeOrder`。各插件分数直接相加，没有归一化约定 |
| Job 级胜者 `selectBestHyperNodeForJob` | `allocate.go:729` | **写死在 allocate** | 选择 | — | Job 级分数 = 各子组胜出域的分数之和；并列取 map 遍历顺序 |
| 子组级胜者 `selectBestHyperNodeForSubJob` | `allocate.go:748` | **写死在 allocate** | 选择 | 同 `HyperNodeOrderFn` | 并列由 `SelectBestHyperNodeAndScore` 随机取 |
| 逐层循环、"本层有解就不看下一层" | `allocate.go:478,618` | **写死在 allocate** | 搜索 | — | 层序 = 上面合成出来的升序 |
| 提名快速路径 `HyperNodeCandidateFn` / `HyperNodeContainsNomination` | `api/types.go:457-462`；`framework/hyper_node_candidate.go:21,32`；`allocate.go:781,845,873` | NTA（`:278`）、GTA（`:67`） | 搜索之前 | `ssn.RealNodesList[提名域]`（`allocate.go:799`），**不经过 `QueueNodeFilterFn`** | 只在分配路径 |
| 落位记录 | `allocate.go:570,672,683`（`GetLCAHyperNode`、`recorder`） | 写死 | 提交 | — | — |
| 域状态 | NTA `hyperNodeResourceCache`（`network_topology_aware.go:115-121`），事件回调 `:354-384` | NTA 私有 | 全程 | 域的全部节点 | 每个 Allocate/Deallocate 事件遍历**全部** HyperNode 做 `RealNodesSet[hn].Has(node)`；框架没有公共的域状态 |
| 索引 `HyperNodeIndex` | `api/hyper_node_index.go:23-183`；`framework/session.go:356` | 框架 | 全程 | — | `Ancestors`、`AncestorAtTier`、`LowestCommonAncestor`、`DomainsContaining`、`OccupiedHyperNodes`。假设每个节点只有一条祖先链 |

### a.2 域内选节点

| 扩展点 | 位置 | 阶段 | 节点视图 |
| --- | --- | --- | --- |
| `QueueNodeFilterFn` | `api/types.go:337-341`；`session_plugins.go:867-887`；唯一调用处 `allocate.go:953`（`allocateResourcesForTasks`），按 (队列, 域) 缓存（`:949`） | 试放 | 输入 `RealNodesList[域]`，输出其子集。合同："会话内稳定、保持顺序、不增加节点"。唯一注册者 `nodegroup`（`plugins/nodegroup/nodegroup.go:438`）。开关 `EnabledQueueNodeFilter`，缺省跟随 `EnabledPredicate`（`scheduler_conf.go:77`） |
| `PrePredicateFn` / `PredicateFn` | `session_plugins.go:989,890`；`allocate.go:1037` | 试放 | 过滤后的节点列表 |
| `Allocatable`（队列余量） | `session_plugins.go:415`；`allocate.go:973`；`capacity.go:724`、`proportion.go:364` | 试放，逐任务 | 不看节点 |
| `NodeOrderFn` / `BatchNodeOrderFn` / `BestNodeFn` | `session_plugins.go:1037,1059,1017`；`allocate.go:1076,1175` | 试放 | 通过 predicate 的节点 |
| 提名节点先试 | `allocate.go:1024-1034` | 试放 | 判断"提名节点在本次的节点集合里"用的是队列过滤之后的集合 |
| `JobReady` / `JobPipelined` / `SubJobReady` / `SubJobPipelined` | `session_plugins.go:496,518,437,461`；gang 注册（`gang.go:191-213`） | 试放的成功判据 | — |
| 拒绝记录与不可调度作业缓存 | `framework/session_rejections.go:62-213`；`allocate.go:489,567,627,680`；`unschedulable/` | 试放 | 依赖"每个可达候选都试过" |

### a.3 队列侧

| 扩展点 | 位置 | 说明 |
| --- | --- | --- |
| `QueueOrderFn` / `JobOrderFn` / `SubJobOrderFn` / `TaskOrderFn` | `allocate.go:173-304` | 决定谁先选域，不参与选哪个域 |
| `Overused` | `session_plugins.go:375`；`allocate.go:375`；`proportion.go:326` | 进入作业之前；整个队列 |
| `Allocatable` | 见 a.2 | **逐任务、在试放里**；`capacity` 在层级队列下沿祖先链检查（`capacity.go:724-747,1743`） |
| `JobEnqueueable` / `JobEnqueued` | `session_plugins.go:595,631`；`actions/enqueue/enqueue.go:102` | 入队准入；看队列总量，不看域 |
| 层级队列 | `capacity.go:450-457,1210`；`framework/session.go:1025` | 队列树与 HyperNode 树之间没有任何映射 |
| `nodegroup` 的 (队列, 节点组) 资源上限 | `nodegroup.go:118,324`，在 predicate 里检查（约 `:505`） | main 上最接近"(队列, 域) 配额"的东西；节点组是节点标签，不是 HyperNode；只在 predicate 里生效 |

### a.4 驱逐侧

| 钩子 | 位置 | 节点视图 | 备注 |
| --- | --- | --- | --- |
| `utils.GetCandidateDomains`（`PurposeEvict`） | `actions/utils/util.go:61,87`；`gangpreempt.go:150`、`gangreclaim.go:155` | `ssn.RealNodesList[域]`（`gangpreempt.go:152,190`；`gangreclaim.go:157,195`） | 层序降序（宽的先）；最多 `maxDomains` 个 |
| 子组的驱逐搜索 | `actions/utils/simulate.go:93-104` | `RealNodesList[域]`（`:227`） | **第一个模拟成功的域即采用，不打分**；不调 `HyperNodeOrderFn` |
| `runSimulateTrialAtHyperNode` | `simulate.go:217-262` | `RealNodesList[域]` ∩ `FilterOutUnschedulableAndUnresolvableNodesForTask` | **不调 `QueueNodeFilterFn`**。`nodegroup` 因为另外注册了 predicate（`nodegroup.go:513`）仍然正确；只注册过滤函数的插件在这条路径上会越界 |
| NTA 在 `PurposeEvict` 下的资源过滤 | `network_topology_aware.go:320,336,693` | 域的可分配总量 | 分配与驱逐用两套资源口径 |
| `Preemptable` / `Reclaimable` / `Preemptive` / `VictimQueueOrderFn` / `Simulate*Fn` | `session_plugins.go:235-415,910-969`；`capacity.go:466-903`；`proportion.go:293-479` | 逐任务 | 不带域的概念 |
| 逐 Pod `preempt` | `actions/preempt/preempt.go:132-134` | — | 带网络拓扑的作业直接跳过 |

### a.5 核实"三个阶段三种节点视图"

读码结论成立：`allocate.go:1306`（总量检查）与 `:756`（打分）用域的全部节点，`:953`（试放）用队列过滤后的节点。提名快速路径（`:799`）和驱逐模拟（`simulate.go:227`）也不经过队列过滤。探测（§f.1）给出了数字。

## b. 设计与扩展点的对应

"合同"指设计文档里对提供方写明了必须满足什么。"接入级别"：**仅验证**（作为 predicate / `Allocatable`，永远正确，但每个不行的候选都要试放一次，分数也不知道它）、**进筛选**（作为可用节点提供方或必要条件，不试放就排除）、**进排序**（作为试放之前可算的分数）。

| 设计元素（DESIGN.md） | 现在是扩展点还是写死在动作里 | 合同是否写明 | 插件作者要加一条同类规则得做什么 |
| --- | --- | --- | --- |
| 容器约束（§4.2.2） | 扩展点：gradient 回调 | 部分。main 的三态返回值是合同；"多个插件按名字求交"是框架行为 | 注册 `AddHyperNodeGradientForJobFn` / `…ForSubJobFn`，返回允许的域。H 探测证实不用改动作 |
| 可用域（§4.2.2） | main 上没有；原型在 `HyperNodeGradientResult` 上加 `Scope`，框架合成（`framework/probe_scope.go`），动作里 `setScope` / `nodesInScope` | 写了一条（新增候选在层序上必须排在原有候选之后），并说明"框架不保证，靠插件自己"。**没有写**：可用域只能由 gradient 插件给；队列过滤、将来的预留都不在内 | 返回 `Scope: true` 的域列表。H-b 探测证实可行。但可用域是"每个作业一份、搜索开始前固定"的节点集合，按队列、按子组变化的集合放不进去 |
| 总量检查（§4.2.1） | 写死在动作：`FilterGradientsByMinResource`，原型另加 `filterGradientsByUsableResource` | 无 | 无法扩展 |
| 资源必要条件（§4.2.3） | 写死在动作：`fitUpperBound`（`rank_verify.go`） | 写了性质（只排除、轮到才算、留原因），没有提供方 | 无法扩展。队列余量、配额、每域副本数这类"可预先证明放不下"的规则只能退到仅验证 |
| 层序（§4.3.2） | 写死在框架：`rebuildGradientsByTier` 按 tier 升序 | 设计写"层的先后取自 gradient，本设计不重排"。在 main 上 gradient 的分层顺序在求交后被丢弃，实际就是 tier 升序 | 插件不能改层序。两个插件想要不同层序时没有合成规则 |
| 分数（§4.3.3、§4.3.5） | 扩展点：`HyperNodeOrderFn` | **写明三条**：试放前可算、只看本候选、确定。**没有写**：必须按传入的节点列表计算；多个插件的分数量纲 | 注册 `AddHyperNodeOrderFn`。H 探测证实新分数直接进入名次和记录 |
| 已有任务占比（§4.3.4） | 现在藏在 NTA 分数里；设计建议改成独立排序键 | 作为键写死 | 不可扩展（可接受：它是并列规则） |
| 并列键（§4.3.8） | 写死在动作：`tieKey` | 写明 | 不可扩展（可接受） |
| 验证（§4.4） | 扩展点齐全：`PrePredicate` / `Predicate` / `Allocatable` / `NodeOrder` / `JobReady` 等，全部沿用 | 沿用现有 | 任何规则都能以"仅验证"接入，这是兜底 |
| 有限重试（§4.5） | 写死在动作：`repairJob`（`scope_repair.go`） | 预算与顺序写明；"谁被卡住"由动作判断 | 不可扩展。新规则造成的卡住（例如配额）也会触发重试，但重试只换子组顺序，对配额类失败没有帮助 |
| 单元之间的关系（§4.7） | main 上没有 SubGroup 亲和/反亲和 API。同伴排除集、复合单元目前是设计层面的概念（§7 标注"由插件声明的接口未做"） | 未成形 | 设计应先定接口：同伴排除集 = "随试放变化的可用节点提供方"，与可用域、队列过滤同形（见 §d.1） |
| 提名规则（§4.4、§7） | 写死在动作；域检查经 `HyperNodeCandidateFn` | 写明"提名节点必须在 L 里" | L 的定义必须包含队列过滤（现在 `allocateFromNomination` 用的是 `RealNodesList[域]`） |
| 决策记录（§4.6） | 写死在动作：`DecisionTrace` | 格式写明 | 验证失败的原因来自 predicate 的 `FitError`，插件可以带文本（Q3 探测）。筛选阶段的原因插件给不了：只有"被哪个插件排除"的计数；被 gradient 排除的域不在记录里，在另一条 `JobFitErrors` 摘要里（H 探测） |
| 域状态 | 没有公共设施；NTA 私有缓存 | §8 末尾提到"域的空闲资源改为增量维护"，未设计 | 每个新分数、新必要条件都要自己遍历节点或自己维护缓存 |

小结：**排序侧**有合同（差一条"按传入节点计算"）；**验证侧**沿用现有扩展点；**筛选侧**只有"容器"是完整的扩展点，"可用节点"和"必要条件"两类没有提供方接口，这是可扩展性的主要缺口。

## c. 扩展场景评估

读法：每个扩展按"仅验证 / 进筛选 / 进排序"三级看现在能到哪一级、要到更高一级需要改什么。"现在"指设计草稿 + 第 6 轮原型；标"探测"的有 §f 的测试，其余是读码推断。

### c.1 HyperNode 调度逻辑

| 扩展 | 现在能到哪一级 | 要改什么（函数） | 保证 / 退化 | 结论 |
| --- | --- | --- | --- | --- |
| **H1** 新的硬规则：作业上的 HyperNode 标签选择器、专属/独占域 | 容器语义（域必须满足条件）：**进筛选**，经 gradient 回调，动作不改（探测 H-a）。可用域语义（只许用这些域的节点、可以跨域）：main 上只能写成 predicate（仅验证）；有设计步骤 6 的 `Scope` 后**进筛选**（探测 H-b）。独占域要读"谁占了域"，插件自己跟踪 Allocate 事件即可（GTA 已这样做） | 无（容器）；步骤 6（可用域）。**另有一处写死**：只有 `JobInfo.RequiresHyperNodeAllocate()`（`api/job_info.go:1556`）为真的作业才进入选域流程。没有网络拓扑的普通作业不会调用任何 gradient 回调，规则对它不生效（探测 H-c：回调次数 0，Pod 落在非 gold 机架） | 保证：进了选域流程的作业落位守规则。退化：被部分排除的父域分数按全部节点算（H-b：应得 100，实际 50）；排除原因只有"哪个插件 + 几个域" | **直接可接**（容器）；可用域随步骤 6；普通作业**需要框架改动**（"哪些作业进入选域"要能由插件声明） |
| **H2** 计数型分散：每域最多 k 个副本、maxSkew | 每域最多 k：子组级候选不宽于计数层时，gradient 回调在每个子组落位时读会话状态，可以**进筛选**；候选比计数层宽时需要"已满的域的节点不可用"，即设计的同伴排除集把 `≥1` 换成 `≥k`。maxSkew：同上，另需分数（偏向副本少的域，可预先算）。Job 级容器"装不下 n/k 个域"目前只能靠整个作业试放失败发现 | 同伴排除集做成通用的"随试放变化的可用节点提供方"（设计 §7 标注接口未做）；Job 级必要条件扩展点（"容器内可用的计数层域数 × k ≥ 副本数"） | 保证：不越界（规则同时作为 predicate 兜底）。退化：搜索是逐子组贪心，maxSkew 与资源叠加时可能找不到存在的解；有限重试只换子组顺序，帮不上 | **需要框架改动**；maxSkew 的漏解是已知类型（§6.3），应列入限制 |
| **H3a** 预先可算的新分数（到数据域的距离、能耗） | **进排序**，经 `HyperNodeOrderFn`，动作不改（探测 H-a：记录里出现 `probe-domain-rule=40.0`，三种流程都选中它最高的 gold 机架） | 无。合同要补两条：按传入的节点列表计算；分数量纲（0–100 × 权重） | 保证：名次、记录都包含它 | **直接可接** |
| **H3b** 需要试放结果的分数（放完后的碎片、实际用了几个节点） | 接不上。排序在试放之前；"第一个通过验证的即胜者"之后没有打分的位置 | 两条路：(1) 提供方给试放前的估计值（多数碎片指标可以由域状态估）；(2) 把 §4.3.6 的"先估计、验证前 K 个、再用精确分取胜者"做成通用机制（原型的 `subGroupJobTopK` 只用于 SubGroup 作业的 Job 级）。K>1 时要保留多个试放再回放，失去"胜者不重放" | — | **接不上**（按现设计）；应在合同里写明"分数分两类：排序前分数（必须）与复核分数（可选，K>1 时启用）"，否则以后只能改搜索 |
| **H4** 单元最多跨 k 个 tier-t 域（候选是域的集合） | 候选单位是单个 HyperNode，集合不是候选。只能退化：容器取上一层的域，再用 predicate 限制"本单元已打开的 tier-t 域 ≤ k"（仅验证，贪心，可能漏解）。若拆分方式事先已知，可以改写成 k 个各自限定在 tier t 的子组，这在现有 API 内 | 候选枚举要从 HyperNode 改成"HyperNode 的集合"，组合数 C(n,k)，排序键和必要条件都要重新定义。必要条件可以先做："容器内按子域分组，最大的 k 个子域的可放数之和 ≥ 需要数" | 保证：predicate 兜底不越界。退化：漏解；总量检查与资源必要条件高估（按全部子域算） | **接不上**（结构性）。应写进非目标 |
| **H5a** 不规则层级（深度不一、跳层） | 流程按 `Tier()` 分层，不假设规则树，可用 | 无。注意"窄的在前"按 tier 号而不是按节点数 | 设计 §4.2.2 "新增候选都更宽"的论证依赖层序 = 包含关系，不规则树上要重新核对 | **直接可接**（未实测） |
| **H5b** 一个节点属于两个 HyperNode；两套拓扑并存（网络 + 电力） | `HyperNodeIndex.NodeToHyperNode` 是单值（`api/hyper_node_index.go:70-81`），LCA、祖先链、`OccupiedHyperNodes`、落位记录都假设树。第二套拓扑只能用节点标签 + predicate 表达（"本单元的任务在同一电力域"），仅验证 | 一等支持要改：HyperNode 带拓扑标识、每套拓扑一棵树、候选 = 两棵树上各取一个域的交集。必要条件可以先做（"候选域内按电力域分组的最大可放数 ≥ 需要数"） | 保证：predicate 兜底。退化：每个不满足第二套拓扑的候选都要试放 | **接不上**为一等概念；可降级。应写进非目标 |
| **H6** 域预留、提名域 | 提名域 main 已有。预留 = "对别的作业，这些节点不可用" + "对持有者加分或限定容器"。前者在 main 上只能是 predicate（仅验证） | 统一节点视图里加一个可用节点提供方（预留）。提名快速路径也要读同一视图（`allocateFromNomination`，`allocate.go:799`） | 保证：不占用别人的预留。统一视图下总量、必要条件、分数都不把预留算进去 | **需要框架改动**（可用节点提供方接口；做了之后直接可接） |
| **H7** 拓扑感知的抢占/回收（`PurposeEvict`） | 驱逐路径有自己的搜索：`GetCandidateDomains` + `simulate.go`，宽的层先、第一个模拟成功即采用、不打分、不过队列过滤。分配侧新加的规则在这里不会自动生效 | 把"容器 → 可用节点 → 必要条件 → 排序"做成 framework 层的函数，按 `SearchPurpose` 参数化；必要条件的容量口径由 purpose 决定（分配：`FutureIdle`；驱逐：可分配量减去不可驱逐的占用）；验证由动作传入（分配：试放；驱逐：模拟）。原型的 `rank_verify.go` 在 `actions/allocate` 包里，绑着 allocate 的 worksheet，驱逐侧用不了 | 不改时：每条新规则要在两处各实现一遍，否则两条路径结论不一致（设计 §7 已列"抢占路径给不出提名"） | **需要框架改动** |
| **H8** 按域的重调度 / 碎片整理 | 不在 allocate。可复用的只有 gradient 与 `HyperNodeOrderFn`（后者签名要求 `*SubJobInfo`，没有"域本身好不好"的打分） | 公共域状态（每域空闲、整节点/整机架空闲数）；可在动作之外调用的筛选 + 排序（同 H7） | — | **不在本设计范围**；H7 的框架改动是前提 |
| **H9** 规模：1 万节点、深树、候选很多 | 没有实测。读码能确定的成本：总量检查每个候选遍历域内全部节点（`allocate.go:1343`），每个单元约 O(节点数 × 层数)；NTA 每个 Allocate/Deallocate 事件遍历全部 HyperNode（`network_topology_aware.go:354-384`）；gradient 对每个作业、每个子组、每个 Job 级候选各做一次子树遍历；统一视图后按 (队列, 域) 缓存的节点切片约为 队列数 × 节点数 × 层数 个指针 | 域状态增量维护（事件 → 沿 `HyperNodeIndex.Ancestors` 更新，O(层数)）；统一视图下按"视图类"分桶（相同过滤结果的队列共用一份）；失败路径上每个单元的试放次数没有上限，只有必要条件在剪 | 成功路径：试放次数 = 胜者名次。失败路径：仍与候选数成正比 | **需要框架改动**（域状态）；没有它，统一视图会把成本从"白试"转成"每个候选遍历节点" |

### c.2 队列 + HyperNode

| 扩展 | 现在能到哪一级 | 要改什么 | 保证 / 退化 | 结论 |
| --- | --- | --- | --- | --- |
| **Q1** 队列硬绑定到若干 HyperNode | 经 `QueueNodeFilterFn`（`nodegroup` 的做法）：**仅验证**。探测：落位都正确；重构后的流程在队列不能用的机架上每个试放一次（R=32：31 次；机架里有 1 个可用节点时另有 31 次 Allocate + 31 次 Deallocate），资源必要条件剪不掉，记录的原因是 `0/0 nodes are unavailable`。另一条路是写 gradient 插件：容器语义现在就**进筛选**，但队列只拥有父域的一部分时父域被整个拒绝；且对普通作业不生效（同 H1） | 统一节点视图：`fitUpperBound`、`FilterGradientsByMinResource`、`rankHyperNodes`、`allocateFromNomination`、`simulate.go:227` 都改用 `候选 ∩ 队列过滤 ∩ 可用域`。原型改动约 100 行，探测：白试 0，记录写明 `0 of 4 nodes usable (queue q1 node filter …)` | 保证：正确性不依赖这项改动。不改的退化：白试与候选数成正比；分数把队列用不了的机架排在前面；不可调度摘要写"tier-1 4/4 可用"而队列实际只能用 1 个 | **需要框架改动**（小）；改后直接可接到筛选级 |
| **Q2** 队列偏好自己的域，空闲时可借用别的域 | 同层内的偏好：**进排序**，`HyperNodeOrderFn` 里由 `subJob.Job` 查到队列，给自己的域加分，动作不改（机制同 H3a）。"自己的域严格先于借用的域"（跨层也成立）做不到：层严格先于分数，层序由框架按 tier 重建 | 层序合成规则（§d.4）；借用的上限属于必要条件或 predicate；归还要靠 Q5 | 保证：硬约束不受影响。退化：只做分数时，更窄的借用域会排在更宽的自有域之前 | 软偏好**直接可接**；严格优先**需要框架改动** |
| **Q3** 按 (队列, HyperNode) 的配额；层级队列映射到 HyperNode 树 | `AllocatableFn(queue, task)` 没有节点或域参数（`api/types.go:411`；调用在选节点之前，`allocate.go:973`），按域的配额只能写成 predicate + 事件记账（`nodegroup` 的节点组上限就是这样）：**仅验证**。探测：R=32 时 31 个机架各放 2 个再撤销，93 次多余的任务尝试、62 次多余的 Allocate、predicate 295 次（必要时只需 16 次）。必要条件做成提供方后：多余为 0，记录写 `queue q1 quota in hyperNode z0-r03: 8000m left, unit needs 16000m` | 必要条件扩展点（§d.3）。层级队列与 HyperNode 树的映射（每个域的 deserved、域内借用）是 `capacity` 插件自己的改造，不在本设计内；本设计要提供的是按 (队列, 域) 记账用的域状态和必要条件接口 | 保证：predicate 兜底，配额不被突破。入队准入（`JobEnqueueable`）不看域，作业可能入队后在任何单个域里都没有配额；必要条件能给出原因但不能阻止入队 | 仅验证**直接可接**；进筛选**需要框架改动** |
| **Q4** 队列之间按域隔离 | 静态隔离 = Q1。动态隔离（别的队列占用的 tier-t 域不能用）与 required PodGroup 反亲和同形：一次搜索开始前确定的可用域 | 步骤 6；提供方要把同周期内已 Pipelined 的任务算作占用（§7 已列） | 保证：分配路径不越界。抢占路径不读可用域（§7），需要 predicate 兜底 | **直接可接**（随步骤 6） |
| **Q5** 域内跨队列回收 | gangreclaim 按域选牺牲者（`gangreclaim.go:157-195`），但 `Reclaimable` 的判据是队列的全局 deserved，没有域的概念；候选域顺序固定为宽的先、第一个成功即采用，队列插件只能限制候选，不能影响顺序 | 同 H7；另需队列插件按 (队列, 域) 记账后在 `ReclaimableFn` 里判断（任务带节点名，插件内可算出域） | — | **需要框架改动**（H7）+ 队列插件改造；本设计不阻碍也没有提供 |
| **Q6** 队列自己的搜索根、层名 | 搜索根：allocate 固定从 `ClusterTopHyperNode` 开始（`allocate.go:394`），队列的根可以由 gradient 插件只返回该子树来表达，**进筛选**，动作不改；多个子树也可以。层名：`tierName` 到 tier 的解析在搜索之前，按队列起别名不影响搜索 | 无；普通作业同 H1 的限制 | 同 H1 | **直接可接**（限于进入选域流程的作业） |

### c.3 汇总

- 直接可接：H1（容器语义）、H3a、H5a、Q2（软偏好）、Q4（随步骤 6）、Q6。
- 需要框架改动，改动点集中在四处：统一节点视图（Q1、H6、H1 的可用域分数）、必要条件扩展点（Q3、H2、H4/H5b 的降级）、筛选与排序提到 framework 层并按 purpose 参数化（H7、Q5、H8）、公共域状态（H9、H8）。
- 接不上：H3b（需要试放结果的分数）、H4（候选是域的集合）、H5b（两套拓扑作为一等概念）。三者都能以"仅验证"兜底，区别只在效率和可解释性，没有正确性问题。

## d. 建议写进最终方案的"扩展合同"

目标：以后加规则时只加提供方，不改搜索。搜索只认下面五类提供方和一份记录格式。

### d.1 统一的节点视图 L

**定义。** 对一个单元 U、一个候选域 C、一次搜索目的 P（分配 / 驱逐）：

```text
L(U, C, P) = nodes(C)
             ∩ 每个"可用节点提供方"的结果          # 队列节点过滤、可用域、预留、同伴排除集 ……
```

**规则。** 筛选（总量检查、必要条件）、排序（传给 `HyperNodeOrderFn` 的节点列表）、验证（试放用的节点列表）、提名判断、驱逐模拟，一律使用同一个 L。设计 §4.4 已经为提名写了"提名节点必须在 L 里"，这里把它推广为所有阶段的规则，并把队列过滤明确算进 L。

**可用节点提供方必须满足：**

| 要求 | 说明 |
| --- | --- |
| 只收窄 | 输出是输入的子集，保持顺序，不改输入（`QueueNodeFilterFn` 已有的合同） |
| 声明稳定性 | **会话稳定**（只取决于队列或作业，如队列节点过滤、预留）→ 框架按 (提供方的键, 域) 缓存；**搜索稳定**（一次搜索开始前确定，如 required PodGroup 反亲和的可用域）→ 每个作业算一次；**随试放变化**（同伴排除集、每域最多 k 个）→ 每次选子组前重算，不缓存 |
| 声明键 | 说明结果取决于什么（队列 / 作业 / 子组）。相同键共用一份结果，这是 1 万节点下缓存不爆的前提 |
| 给出原因 | 对被它去掉的节点给一个稳定的原因码和可读文本（见 d.5） |
| 兜底 | 规则必须同时以 predicate 形式存在，或者由框架保证所有路径（含驱逐模拟）都过 L。现在 `simulate.go:227` 不过队列过滤，只注册过滤函数的插件在抢占路径上会越界 |

现有三种东西归到这一类：`QueueNodeFilterFn`（会话稳定，键 = 队列）、设计的可用域（搜索稳定，键 = 作业）、设计的同伴排除集（随试放变化，键 = 子组）。它们现在是三套机制（一个 Session 回调、一个 gradient 返回值上的标志、一段写在动作里的逻辑），合同上应当是一类。

### d.2 容器提供方（gradient 回调，已有）

| 要求 | 说明 |
| --- | --- |
| 三态返回 | `Unconstrained` / 允许的域 / 拒绝（main 已有） |
| 只回答"哪些域可以作为容器" | 不在里面做资源判断（main 上 NTA 在 `PurposeEvict` 下还在做，`network_topology_aware.go:693`）；资源归必要条件 |
| 可在试放中途被调用 | 子组级回调在同一作业的其他子组已试放的状态下被调用，结果只能依赖会话当前状态 |
| 声明适用的作业 | 现在由 `RequiresHyperNodeAllocate()` 写死。合同应改为：任一启用的容器提供方或可用节点提供方对该作业"有约束"，作业就进入选域流程 |
| 原因 | 对被排除的域给原因码与文本，替代写死的 `hyperNodeExclusionLabels` |

### d.3 必要条件提供方（新增）

```go
// 返回 "" 表示"仍可能放得下"；否则返回放不下的原因。
type NecessaryCondition func(unit, pending tasks, candidate HyperNode, L []*NodeInfo, purpose) (reason string)
```

| 要求 | 说明 |
| --- | --- |
| 只排除 | 返回"可能放得下"不代表放得下；返回原因时必须是真的放不下。判错方向只允许偏向"放得下" |
| 只看 L | 不读 `ssn.RealNodesList[域]` |
| 不依赖试放、不依赖其他候选 | 与 §4.3.5 对分数的要求相同 |
| 轮到才算 | 框架按名次调用，胜者之后的候选不算（§4.2.3 已有） |
| 按 purpose 给容量口径 | 分配用 `FutureIdle`；驱逐用可回收量 |
| 原因带数字 | 进入决策记录的"被必要条件跳过"一栏 |

内置的两个（总量检查、每节点可放数）改写成这个接口的两个默认提供方。队列余量、(队列, 域) 配额、每域副本上限、"最多 k 个子域"的上界都以同样方式加入。原型验证见 §f.4。

### d.4 层序

现状：插件给出的分层在求交后被丢弃，框架按 tier 升序重建（`session_plugins.go:1292`）；设计写"层序取自 gradient"，在 main 上两者碰巧一致。合同应写成：

- **默认层序由框架给出**：tier 升序（分配）、降序（驱逐）。容器提供方只给集合，不给顺序。
- **插件可以给"层的分组键"**，框架按字典序合成：`(插件 1 的组, 插件 2 的组, …, tier)`，插件顺序取调度器配置里的顺序。例如队列插件给"自有域 = 0、借用域 = 1"，合成后是"自有域由窄到宽，再借用域由窄到宽"。不给分组键的插件不参与。
- **不变量**：层序只能把候选分到更靠后的层，不能让一个候选出现在两层；§4.2.2 "可用域新增的候选排在原有候选之后"作为断言由框架检查，而不是只靠提供方自觉。
- 设计 §4.3.1 提到的"偏好的层、更宽的层、更窄的层"这种改写，用分组键可以表达，不需要插件直接重排。

### d.5 分数提供方（`HyperNodeOrderFn`，已有）

在 §4.3.5 的三条之外补三条：

| 要求 | 说明 |
| --- | --- |
| 按传入的节点列表（L）计算 | 或者按框架提供的、与 L 对应的域状态计算。NTA 现在按域名读自己的缓存，L 变了分数不变（§f.3 H-b） |
| 量纲 | 每个插件的分数落在 `[0, 100] × 插件权重`，框架相加。新分数与装箱分的相对大小由权重决定（§4.8 已讨论两个内置插件，合同要对第三方成立） |
| 分两类 | **排序前分数**（必须满足 §4.3.5）；**复核分数**（需要试放结果，可选）。复核分数只在"验证前 K 个再取最优"的模式下生效，K 默认 1。现在就把这个位置留在接口里，以后加碎片类分数不必改搜索 |

### d.6 原因的结构化上报

现状有三个互不相通的出口：gradient 排除 → `HyperNodeGradientStats` → `JobFitErrors` 摘要（只有插件名和计数）；总量检查 → `HyperNodeMinResourceFilterStats` → 同一条摘要；验证失败 → `FitErrors` → 决策记录。H 探测里，被 gradient 排除的 3 个机架不出现在决策记录中；Q1 探测里摘要写"tier-1 4/4 可用"，而队列只能用其中 1 个。

合同：每个提供方返回的排除都带 `{阶段, 提供方, 原因码, 文本, 数字}`，框架写进同一条决策记录。候选的结论在 §4.6 的四种之外加两种：**被容器规则排除**、**被可用节点规则排空或收窄**（带"可用 k / 共 n 个节点"）。不可调度摘要里的"可用 k/n"按 L 计数。原因码稳定，可以进指标和不可调度作业缓存的唤醒键。

### d.7 域状态的增量维护

- 框架维护每个域的 `{allocatable, used, idle, futureIdle, 节点数}`，事件到来时沿 `HyperNodeIndex.Ancestors(NodeToHyperNode[node])` 更新，每个事件 O(层数)。NTA 的私有缓存和总量检查都改读它。
- L 不是域的全部节点时，状态按"视图类"分桶：`(域, 视图键)`，视图键由会话稳定的可用节点提供方的键组成（例如队列的过滤结果指纹）。过滤结果相同的队列共用一桶。搜索稳定和随试放变化的提供方不建桶，在桶的基础上按被去掉的节点做差。
- 提供方可以注册自己的每域计数器（配额已用量、同伴副本数），由框架在同一批事件里维护，必要条件和分数直接读。
- 不变量：任何时刻 `状态(域, 视图) = 对 L 逐节点求和`。单测用随机事件序列对比两者。

## e. 现在就该做的设计调整（按必要性排序）

| # | 调整 | 为什么现在做 | 涉及的设计章节 | 依据 |
| --- | --- | --- | --- | --- |
| 1 | **把 L 定义为"候选 ∩ 全部可用节点提供方"，并规定筛选、排序、验证、提名、驱逐模拟都用 L；明确 `QueueNodeFilterFn` 是其中一个提供方** | 这是 main 上已经存在的不一致，不是未来的假设。不改的话，"资源必要条件能剪掉放不下的候选"这句话对任何配置了 `nodegroup` 的集群不成立；§7 的"总量检查按可用节点求和"也只覆盖了可用域，没有覆盖队列过滤 | §4.2.2、§4.2.3、§4.4、§7（加一行"队列节点过滤"） | §f.2：白试 31 → 0 |
| 2 | **把资源必要条件写成扩展点**（d.3），内置的两个检查作为默认提供方 | 队列 + HyperNode 的配额、计数型分散、H4/H5b 的降级方案都落在这一类；没有它，这些规则永远是"每个候选试一次" | §4.2.3、§8（步骤 4） | §f.4：93 次多余尝试 → 0 |
| 3 | **写明"哪些作业进入选域流程"由提供方决定**，不由 `RequiresHyperNodeAllocate()` 的固定列表决定 | 否则任何新的 HyperNode 规则（含队列绑定）对普通作业静默失效，且没有任何报错 | §4.1、§7 | §f.3 H-c：回调 0 次，落位越界 |
| 4 | **分数合同补"按 L 计算"**，并把 §7 的"域分数按可用部分计算（未实现）"与它合并；NTA 的装箱分改为按 L 或按 (域, 视图) 的域状态计算 | 第 1 项只把 L 传下去，NTA 不读它，分数仍按全部节点 | §4.3.5、§7 | §f.3 H-b：50 对 100 |
| 5 | **原因的结构化上报**（d.6）：容器排除、可用节点排除、必要条件、验证失败四类原因进同一条记录；`hyperNodeExclusionLabels` 的写死表改为提供方自带 | "可解释性"是用户第一轮的三项要求之一。现在第三方规则在筛选阶段的原因只有插件名；队列过滤完全没有原因 | §4.6、§7"不可调度的摘要" | §f.2、§f.3 的记录文本 |
| 6 | **层序合同**（d.4）：默认由框架按 tier 给出；插件只能给分组键，框架按字典序合成 | 设计写"层序取自 gradient"，在 main 上插件的顺序其实被丢弃。队列"自有域先于借用域"、§4.3.1 提到的偏好层改写都需要这条规则；现在定下来，步骤 8 之后不必返工 | §4.3.1、§4.3.2 | 读码 `session_plugins.go:1292` |
| 7 | **把"筛选 + 排序"放在 framework 层并按 `SearchPurpose` 参数化**，验证由动作传入 | 否则 gang 抢占/回收继续用自己的搜索，分配侧每加一条规则都要在驱逐侧再实现一次。§7 已把抢占候选域列为"要一起改"，这里给出改法 | §7、§8（步骤 6 的范围） | 读码 `simulate.go:93-104,227` |
| 8 | **域状态增量维护提前**，并按视图类分桶（d.7） | 第 1、4 项会让每个候选多一次"对 L 求和"；没有域状态，统一视图在大集群上把成本从白试换成遍历 | §8 末尾（现为"随时可做、没有原型"） | 读码；未实测 |
| 9 | **把三类接不上的扩展写进非目标**：候选是域的集合（H4）、多套拓扑/节点属于多个域（H5b）、需要试放结果的分数（H3b）。同时在分数接口里留"复核分数"的位置 | 这三条是候选单位和"先排序后验证"带来的结构性限制，写明比留作隐含假设好 | §3.3、§10.2 | §c.1 |
| 10 | 同伴排除集、复合单元的接口按 d.1 的"随试放变化的可用节点提供方"来定，不另起一类 | main 还没有 SubGroup 亲和/反亲和 API；它进入 main 时如果接口与可用域、队列过滤同形，"每域最多 k 个"就是参数变化而不是新机制 | §4.7、§8.1 | 读码与设计文本 |

第 1–3 项是"不改就有现成的问题"；第 4–6 项是"合同不写，以后的插件会各做各的"；第 7–8 项是工程前提；第 9–10 项是文档范围。

## f. 测试记录

### f.0 方法与环境

- 代码：main @ `d423e427c` + 第 6 轮原型（`/tmp/vc-r7-ex-up`，`git status` 9 项，测试前后不变）。**没有往 worktree 里写任何文件**：探测文件和原型改动都用 `go test -overlay` 提供，文件全部在本目录的草稿文件夹里。
- 草稿文件夹 `subagents/extensibility-round7/`：
  - `zz_probe_ext_r7_test.go`：探测（仅测试用插件 `probe-queue-domain`、`probe-domain-rule`、`probe-queue-domain-quota`）；
  - `zz_probe_ext_r7_tweak_test.go`：只在带改动时编译的探测；
  - `overlay/pkg/scheduler/actions/allocate/{allocate.go,rank_verify.go}`：带改动的两个文件；
  - `round7-node-view-and-necessary-condition-tweak-on-round6-prototype.patch`：上面两个文件相对第 6 轮原型的差异（+130/−10，`git apply --check` 通过）；
  - `run_probe.sh`：生成 overlay 并运行；`logs/`：输出。
- 命令（`GOTMPDIR`、`TMPDIR` 指向草稿文件夹；每次一个测试进程；`ulimit -v 20000000`）：

```bash
cd issues/features/004-topology-scheduling-refactor-reexamination-IP/subagents/extensibility-round7
./run_probe.sh 'TestExtR7' logs/all-round6-prototype.log            # 第 6 轮原型，不带改动
./run_probe.sh 'TestExtR7' logs/all-with-final-tweak.log TWEAK=1    # 带第 7 轮改动
# 等价于：cd /tmp/vc-r7-ex-up && go test -overlay <overlay.json> ./pkg/scheduler/actions/allocate/ -run 'TestExtR7' -count=1 -v
```

- 三种配置：`current`（现行流程，原型开关全关）、`ranked`（排序 → 验证）、`ranked+fit`（再加资源必要条件）。带改动时另有 `…+unifiedView`（`VC_PROBE_UNIFIED_NODE_VIEW=1`）。
- 计数器来自 `probes/common/zz_probe_harness_test.go`：`taskAttempts` = PrePredicate 调用次数（每次任务级试放一次），`predicate`、`allocate`、`deallocate` = 对应回调/事件次数。
- 结果：6 个测试全部 PASS。不带改动的运行与带改动但开关关闭的运行，`ranked`、`ranked+fit` 各行逐字相同。

### f.1 Q1：队列只能用一个机架（`TestExtR7QueueBoundDomain`）

场景：1 个 zone，R 个机架，每机架 4 个 8 核节点。作业 4 个 Pod、每个 4 核，硬拓扑 tier 1，队列 q1。仅测试用插件注册 `QueueNodeFilterFn`：q1 只能用机架 `z0-r{R/2}` 的节点。其他机架每个节点已用 2 核（装箱分 56.25，高于队列机架的 37.50，资源上都放得下整个作业），所以队列的机架名次最后。变体 B：q1 在其他每个机架还能用 1 个节点。

变体 A（其他机架完全不可用），第 6 轮原型：

| R | 配置 | 落位正确 | 任务试放 | 其中多余 | predicate | Allocate | Deallocate | Job 级候选：选中/验证失败/跳过 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 4 | current | 是 | 7 | 3 | 15 | 12 | 8 | —（无记录） |
| 4 | ranked | 是 | 7 | 3 | 16 | 4 | 0 | 1/3/0 |
| 4 | ranked+fit | 是 | 7 | 3 | 16 | 4 | 0 | 1/3/0 |
| 16 | current | 是 | 19 | 15 | 16 | 12 | 8 | — |
| 16 | ranked / ranked+fit | 是 | 19 | 15 | 16 | 4 | 0 | 1/15/0 |
| 32 | current | 是 | 35 | 31 | 14 | 12 | 8 | — |
| 32 | ranked / ranked+fit | 是 | 35 | 31 | 16 | 4 | 0 | 1/31/0 |

变体 B（其他机架各有 1 个可用节点），第 6 轮原型：

| R | 配置 | 落位正确 | 任务试放 | 其中多余 | predicate | Allocate | Deallocate | Job 级候选 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 4 | current | 是 | 10 | 6 | 18 | 15 | 11 | — |
| 4 | ranked / ranked+fit | 是 | 10 | 6 | 19 | 7 | 3 | 1/3/0 |
| 16 | current | 是 | 34 | 30 | 29 | 27 | 23 | — |
| 16 | ranked / ranked+fit | 是 | 34 | 30 | 31 | 19 | 15 | 1/15/0 |
| 32 | current | 是 | 66 | 62 | 47 | 43 | 39 | — |
| 32 | ranked / ranked+fit | 是 | 66 | 62 | 47 | 35 | 31 | 1/31/0 |

（`current` 的 predicate 次数在几次运行之间有 ±2 的波动，来自现行流程的随机并列；其余各列稳定。）

读数：

- 三种配置落位都正确。正确性来自试放时的节点列表，不依赖搜索方式。
- 重构后的流程在队列用不了的机架上，每个机架试放一次：R−1 次。胜者不重放省掉了现行流程的 8 次 Allocate + 8 次 Deallocate，但白试的次数与现行相同。
- **资源必要条件一个都没剪掉**（`ranked` 与 `ranked+fit` 完全相同）：它按机架的全部节点算，4 个节点都放得下。
- 决策记录（R=4，`ranked+fit`）：

```text
job c1/job layer 0:
  #1 z0-r03 (tier 1) score=56.25 failedVerify [job-p00: 0/0 nodes are unavailable]
  #2 z0-r00 (tier 1) score=56.25 failedVerify [job-p00: 0/0 nodes are unavailable]
  #3 z0-r01 (tier 1) score=56.25 failedVerify [job-p00: 0/0 nodes are unavailable]
  #4 z0-r02 (tier 1) score=37.50 selected
jobFitErrors: "4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4"
```

  原因 `0/0 nodes are unavailable` 没有说出是队列的限制；摘要写 tier-1 有 4/4 个可用，实际队列只能用 1 个；名次前三的都是队列用不了的机架。变体 B 的原因是 `0/1 nodes are unavailable: 1 Insufficient cpu`，同样看不出另外 3 个节点为什么没参与。

### f.2 统一节点视图的原型改动

改动（`VC_PROBE_UNIFIED_NODE_VIEW=1`，默认关）：新增 `candidateNodes(queue, hyperNode)` = 域的节点 → 队列节点过滤（沿用原有缓存）→ 可用域；试放一律用它（行为不变）；开关打开时 `fitUpperBound`、新增的 `viewShortfall`（按 L 的总量检查，结果写进决策记录）、`rankHyperNodes` 传给 `HyperNodeOrderFn` 的节点列表也用它。

| 变体 | R | 配置 | 落位正确 | 任务试放 | 其中多余 | predicate | Allocate | Deallocate | 候选结论 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| A | 4 / 16 / 32 | ranked+unifiedView | 是 | 4 | 0 | 16 | 4 | 0 | Job 级 1 选中，3 / 15 / 31 跳过 |
| A | 4 / 16 / 32 | ranked+fit+unifiedView | 是 | 4 | 0 | 16 | 4 | 0 | 同上 |
| B | 4 / 16 / 32 | ranked+unifiedView | 是 | 4 | 0 | 16 | 4 | 0 | 子组级 3 / 15 / 31 跳过 |
| B | 4 / 16 / 32 | ranked+fit+unifiedView | 是 | 4 | 0 | 16 | 4 | 0 | 同上 |

记录（R=4，变体 A）：

```text
job c1/job layer 0:
  #1 z0-r03 (tier 1) score=56.25 prunedByFitBound [0 of 4 nodes usable (queue q1 node filter / usable region)]
  #2 z0-r00 (tier 1) score=56.25 prunedByFitBound [0 of 4 nodes usable (queue q1 node filter / usable region)]
  #3 z0-r01 (tier 1) score=56.25 prunedByFitBound [0 of 4 nodes usable (queue q1 node filter / usable region)]
  #4 z0-r02 (tier 1) score=37.50 selected
```

变体 B 的原因：`minResource (cpu 16000.00, …) exceeds idle (cpu 6000.00, …) of the 1 of 4 nodes usable (queue q1 node filter / usable region)`。

这个改动没有解决的几件事：

- 被跳过的机架分数仍是 56.25、名次仍在前：NTA 的装箱分不读传入的节点列表（§e 第 4 项）。原型也没有把被跳过的候选从名次里拿掉。
- `jobFitErrors` 摘要仍写 "tier-1 4/4"：摘要与决策记录是两个出口（§e 第 5 项）。
- 变体 B 的 Job 级记录仍显示 `failedVerify`（原因取自子组级的跳过）：测试用的 PodGroup 没有 `minResources`，Job 级的总量检查不生效，靠子组级跳过。试放次数为 0，但 Job 级的结论分类不准。
- 提名快速路径和驱逐模拟没有改。

回归：`pkg/scheduler/actions/allocate` 包自带的单测，三种运行都通过（`logs/suite-allocate-*.log`，各约 33 秒）：第 6 轮原型 `VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1`；带改动再加 `VC_PROBE_UNIFIED_NODE_VIEW=1`；带改动、开关全关。`allocate_test.go` 里有 11 行涉及 `nodegroup` / `QueueNodeFilter`。命令：

```bash
cd /tmp/vc-r7-ex-up
VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 VC_PROBE_UNIFIED_NODE_VIEW=1 \
  go test -overlay <草稿文件夹>/overlay-product-only.json ./pkg/scheduler/actions/allocate/ -count=1
```

### f.3 H：新的硬规则 + 新的分数（`TestExtR7NewDomainRuleAndScore`、`…AsRegion`、`…OnPlainJob`）

仅测试用插件 `probe-domain-rule`，没有改任何产品代码，也不需要第 7 轮的改动：

- gradient 回调：作业带注解 `probe.volcano.sh/hypernode-pool: gold` 时，只允许标签 `probe.volcano.sh/pool=gold` 的 HyperNode；不带注解返回 `Unconstrained`。
- `HyperNodeOrderFn`：分数 = HyperNode 标签 `probe.volcano.sh/energy` 的值。

**H-a 容器语义。** 6 个机架，gold = r01（能耗分 10）、r03（40）、r04（20）；非 gold 的三个能耗分 100。作业 2 个 Pod、占满一个机架，硬拓扑 tier 1。

| 作业 | 配置 | 落位 | 符合规则 | 任务试放 | Allocate | Deallocate |
| --- | --- | --- | --- | --- | --- | --- |
| 选择 gold | current | z0-r03 | 是 | 6 | 14 | 12 |
| 选择 gold | ranked / ranked+fit | z0-r03 | 是 | 2 | 2 | 0 |
| 不带选择器 | current | 能耗分 100 的机架之一 | — | 12 | 26 | 24 |
| 不带选择器 | ranked / ranked+fit | z0-r02 | — | 2 | 2 | 0 |

记录（`ranked`，选择 gold）：

```text
job c1/job layer 0:
  #1 z0-r03 score=140.0 {network-topology-aware=100.0, probe-domain-rule=40.0} selected
  #2 z0-r04 score=120.0 {network-topology-aware=100.0, probe-domain-rule=20.0} notEvaluated
  #3 z0-r01 score=110.0 {network-topology-aware=100.0, probe-domain-rule=10.0} notEvaluated
jobFitErrors: "3/8 hyperNodes available: tier-3 0/1 (1 networkTopology, 1 probe-domain-rule); tier-2 0/1 (1 networkTopology, 1 probe-domain-rule); tier-1 3/6 (3 probe-domain-rule)"
```

读数：三种流程都把作业放进能耗分最高的 gold 机架；新分数作为单独一项出现在记录里；动作没有改动。被规则排除的三个机架不在决策记录里，只在摘要里以"3 probe-domain-rule"出现，没有域名和原因文本。

**H-b 可用域语义。** 4 个机架、每个 2 节点，gold = r01、r03。作业 4 个 Pod、需要两个机架，硬拓扑 tier 2。

| 插件返回 | 框架 | 配置 | 放下的 Pod | 落位 |
| --- | --- | --- | --- | --- |
| 容器（gold 的域） | main 语义 | 三种 | 0 | —（没有单个 gold 域装得下） |
| 可用域（`Scope: true`） | 原型 `VC_PROBE_SCOPE_UNION` | current | 4 | r01 + r03（Allocate 12，Deallocate 8） |
| 可用域（`Scope: true`） | 原型 `VC_PROBE_SCOPE_UNION` | ranked / ranked+fit | 4 | r01 + r03（Allocate 4，Deallocate 0） |
| 可用域（`Scope: true`） | main 语义（`Scope` 被忽略） | 三种 | 0 | — |

记录（`ranked`，可用域）：

```text
usable region of c1/job: [z0-r01 z0-r03]
job c1/job layer 0: #1 z0-r03 score=0.0 failedVerify [gang minimum not reached]; #2 z0-r01 score=0.0 failedVerify [gang minimum not reached]
job c1/job layer 1: #1 z0 score=50.0 {network-topology-aware=50.0} selected
```

读数：设计的可用域机制让"只能用这些域、可以跨域"的规则以插件形式接入，动作不改；在 main 的语义下同一条规则只能写成 predicate。两处不足：z0 的装箱分是 50.0，按 4 个机架算的；按可用的 2 个机架应为 100（带统一视图的改动后仍是 50.0，NTA 不读节点列表）。layer 0 两个候选的原因 `gang minimum not reached` 是通用文本，真实原因（子组级总量检查不够）在摘要里。

**H-c 普通作业。** 同一个插件、同样的注解，作业没有网络拓扑、没有 SubGroup 策略。

| 作业 | 配置 | gradient 回调被调用次数 | 放下的 Pod | 用到的机架 | 全部在 gold 机架 |
| --- | --- | --- | --- | --- | --- |
| 普通作业 | current | 0 | 4 | r00、r01（随机并列，各次运行不同） | 否 |
| 普通作业 | ranked / ranked+fit | 0 | 4 | r02、r05 | 否 |
| 硬拓扑 tier 2 | 三种 | 5 | 4 | gold 机架 | 是 |

读数：普通作业不进入选域流程（`RequiresHyperNodeAllocate()` 为假），插件注册的 HyperNode 规则对它不生效，也没有任何提示。

### f.4 Q3：按 (队列, HyperNode) 的配额（`TestExtR7QueueDomainQuotaVerifyOnly`、`…AsNecessaryCondition`）

仅测试用插件 `probe-queue-domain-quota`：predicate + Allocate/Deallocate 事件记账（与 `nodegroup` 的节点组上限同样的写法）。q1 在其他每个机架的配额还剩 8 核，在机架 `z0-r{R/2}` 还剩 32 核；作业需要 16 核。

| R | 配置 | 落位正确 | 任务试放 | 其中多余 | predicate | Allocate | Deallocate | 子组级：选中/验证失败/跳过 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 4 | current | 是 | 13 | 9 | 43 | 18 | 14 | — |
| 4 | ranked / ranked+fit / +unifiedView | 是 | 13 | 9 | 43 | 10 | 6 | 1/3/0 |
| 16 | ranked / ranked+fit / +unifiedView | 是 | 49 | 45 | 151 | 34 | 30 | 1/15/0 |
| 32 | current | 是 | 97 | 93 | 294 | 74 | 70 | — |
| 32 | ranked / ranked+fit / +unifiedView | 是 | 97 | 93 | 295 | 66 | 62 | 1/31/0 |
| 4 | +必要条件提供方 | 是 | 4 | 0 | 16 | 4 | 0 | 1/0/3 |
| 16 | +必要条件提供方 | 是 | 4 | 0 | 16 | 4 | 0 | 1/0/15 |
| 32 | +必要条件提供方 | 是 | 4 | 0 | 16 | 4 | 0 | 1/0/31 |

- 仅验证：正确，原因也清楚（predicate 的文本进了记录：`2 queue q1 quota in hyperNode z0-r03 exceeded (used 16000m + 4000m > 16000m)`），但每个配额不够的机架都要放 2 个再撤销。统一节点视图对它没有帮助：配额不是节点集合。
- 必要条件提供方（改动里的 `Action.necessaryConditions`，是 Session 扩展点的替身；提供方得到单元、待放任务、候选域和 L，返回原因或空）：多余为 0，记录为 `queue q1 quota in hyperNode z0-r03: 8000m left, unit needs 16000m`。

## g. 没有核实的

- **没有 Kind 运行。** 全部结论来自读码和调度器单测级探测。
- **规模（H9）没有测。** 1 万节点、深树下的成本是按代码路径推的；统一节点视图和必要条件提供方在大集群上的开销、按 (队列, 域) 缓存的内存占用都没有量过。
- **驱逐侧（H7、Q5）只读了代码**（`actions/utils/simulate.go`、`gangpreempt.go`、`gangreclaim.go`），没有运行抢占或回收的探测。"只注册 `QueueNodeFilterFn` 的插件在抢占路径上会越界"是读码结论。
- **提名快速路径不读队列过滤**（`allocate.go:799`）是读码结论，没有构造探测。
- **真实的 `nodegroup` 插件没有跑。** Q1 用的是仅测试用插件，只注册了 `QueueNodeFilterFn`；`nodegroup` 另有 predicate 和节点组资源上限，数字可能不同，结论的方向不变。
- **SubGroup 作业没有覆盖。** 所有探测都是没有 SubGroup 策略的作业；统一视图的改动没有碰 `preRankForSubGroupJob`、有限重试（`repairJob`）。
- **H2（计数型分散）、H4、H5、H6、H8、Q2、Q4、Q6 没有探测**，评估是读码推断。H5a（不规则层级）在设计的随机测试里是否出现过没有查。
- **层序合成（d.4）、域状态分桶（d.7）、复核分数（d.5）是建议，没有原型。**
- **原型改动的范围**：只验证了本报告的探测和 `allocate` 包自带单测；没有跑任务文件夹里前几轮的探测集，也没有跑其他包的单测。Job 级被跳过的候选没有并入不可调度作业缓存的拒绝记录。
- `capacity` 的层级队列（`capacity.go:1210,1743`）只看了注册点和入口，没有分析它与 HyperNode 树映射时的记账细节。
