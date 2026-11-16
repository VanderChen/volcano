# 004 提案：拓扑调度改为"筛选 → 排序 → 验证"

状态：**提案阶段，等待批准**。`volcano/` 的实现代码没有改动；原型只存在于临时 worktree 和本目录的补丁里。

日期：2026-11-11（第一、二轮），2026-11-12（第三、四、五轮），2026-11-14（第六轮）。

**阅读顺序**：完整的设计在同目录的 `DESIGN.md`，它是给评审者看的定稿。本文件是过程记录：§1–§14 是第一轮，§15 是第二轮的草稿（原样保留），§16 是第三轮对评审发现的处置。三者有冲突时，以 `DESIGN.md` 和 §16 为准。§17 是第四轮：数学模型与可证明的界、研究价值评估，对应同目录的 `THEORY.md`。§18 是第五轮：单元之间的关系约束、权重联动，对应 `DESIGN.md` §4.7、§4.8；这两节与前面各节有出入时，以 `DESIGN.md` 为准。§19 是第六轮：对远端设计分支 `703f6c836` 的设计评审意见的处置，以及"上游 main 是目标、dev-1.14 是参照"的基线关系。§19 与前面各节有出入时（重试预算的计数、提名节点、定理 4 的适用范围、Kind K1 的预期、两条基线的关系），以 §19 和 `DESIGN.md`、`THEORY.md` 的当前版本为准。

## 1. 结论

重审后的建议是：不再以"联合规划器"为主干，改成一条固定的三段流程，并分成可以单独上线的小步。

**流程（两句话可以复述）**

1. 先用各插件的硬约束和资源必要条件筛掉不可能的域。
2. 剩下的域在试放之前按一张公开的评分表排好序，从高到低用现有的逐任务流水线验证，第一个验证通过的域就是结果。

"试放"指用真实的谓词、打分、`Statement.Allocate` 在候选域里放置整个作业。现行代码对同层**每个**候选域都试放一遍，再比分。

**三个目标各自的证据**（单测级，两条基线分别取证，细节见 §3、§6）

| 目标 | 现状（已复现） | 原型结果 |
| --- | --- | --- |
| 效率 | 一个 T 个任务的硬拓扑作业，同层有 R 个可行域时，触发 2·T·R+T 次 Allocate 事件和 R 倍的谓词调用。T=4、R=32 时每个任务被分配 65 次。 | 排名第一的域验证通过时，T 次 Allocate、0 次 Deallocate，与 R 无关。1024 节点基准：20 个普通硬拓扑作业的 allocate 耗时 2.00 s → 0.046 s。 |
| 过程可解释 | 同样的输入会选出不同的域（40 次会话选出 4 个不同机架）。失败信息里节点级原因只来自一个域；dev-1.14 上取哪个域每次运行还可能不同。 | allocate 的结果确定（前提是域内节点数不触发节点抽样）。每次决策产出一张"排名 + 结论"表：选中、验证失败（带原因）、被资源上界剪掉（带数字）、未评估。 |
| 与其他插件兼容 | 硬拓扑 + 待分配 DRA claim 的作业，当得分最高的域不是最后一个被试放的域时调度失败（`claim allocation not found for node`）。上游 20 次里失败 20 次，dev-1.14 因候选顺序不固定而间歇失败。节点级偏好（preferred NodeAffinity）不影响选域。 | 无 SubGroup 策略的作业在同场景下正常绑定。400 + 300 个随机场景的放置结果与"现行穷举 + 确定性并列"逐 Pod 一致。现有全量单测在新路径下的结果见 §6.6。 |

**三条需要先知道的限制**

- **排序不改善失败路径。** 所有候选都放不下时，排序路径与现行路径试放次数相同。"资源上界剪枝"能省掉它证明得了的那部分碎片类失败（16 个候选域的例子里试放从 16 次降到 0 次）；谓词造成的失败本提案不改善。
- **SubGroup 作业的 Job 级收益需要一项行为变更。** 它们的 Job 级分数要试放后才知道。保持现行语义时 1024 节点基准只快约 9%，Job 级仍然回放，DRA 的问题对它们依然存在。改成"估算排序 + 只验证前 K 个"后是 1.51 s → 0.041 s（K=1），但 400 个随机场景里有 18 个放置结果不同，其中 1 个少放了 Pod。这一项单独审批（§7 的 S6a）。
- **证据只到单测。** 没有 Kind 验证，没有生产负载的耗时分布。确定性并列只覆盖 allocate；backfill、preempt 和驱逐模拟仍用随机数。

**第二、三轮修订（详见 `DESIGN.md`、§15、§16）**

- 在同一个调度周期内，排序与提前停止不会让今天能调度的作业变成调度不了：2800 次随机场景运行（约 2200 个不同的场景）里丢失 0、落位变化 0（上游，单测级）。跨周期有一个例外，由评审发现：固定的并列键会去掉随机并列隐含的重试。并列键因此带上轮次（§16.2、§16.4）。
- 现行搜索本身漏解。用户给出的 required PodGroup 反亲和缺陷在上游 master 上可复现；dev-1.14 的候选森林修了一部分，还有三个变体漏解。与暴力求解器对照，现行搜索在 982 个可行场景里调度不了 39 个。
- 修订后增加两个通用机制：可用域（候选 = 容器 ∩ 可用域）和找不到解时的有限重试。同一批场景里降到 4 个。对单个作业，今天能调度的落位不变；同一个周期里排在后面的作业可能受影响（`DESIGN.md` §10.2）。两者都是需要单独批准的行为变更。
- 排序键及其依据、局部最优与全局最优的取舍和文献依据，写在 `DESIGN.md` §4.3 和 §6。

**对旧方案的处置**：保留可解释性补充稿里的对账与确定性原则；联合回溯规划（P3b）、网络流/树 DP（P3c）推迟；TreeIndex CR 与公共库（P1/P2）与本任务正交，不在本提案范围内。理由见 §4。

**顺带发现的现存问题**（与提案是否批准无关）：DRA 回放失败（§3.6）；试放有副作用（§3.7）；`UnschedulableJobCache` 与"提前停止"类优化的冲突面（§5.4、§10）。

## 2. 基线与取证方法

| 项 | 上游（主基线） | 生产底座（交叉核对） |
| --- | --- | --- |
| 仓库与分支 | `volcano-sh/volcano` `master` | `VanderChen/volcano` `dev-1.14` |
| 提交 | `d423e427c847d37271701bf44276156a97ee0346` | `7947e875600ff450318b412bb0c8c39f7020238a` |
| 原型补丁 | `probes/prototype-upstream-master-d423e427c.patch` | `probes/prototype-dev-1.14-7947e8756.patch` |
| 原型覆盖 | 排序验证、资源上界、确定性并列、决策记录、拒绝缓存回退、节点偏好项、SubGroup 前 K 个 | 排序验证、资源上界、确定性并列、决策记录、soft 域优先；另回移了 `Statement.Merge` |
| 第二轮原型补丁（已包含第一轮） | `probes/prototype-round2-upstream-master-d423e427c.patch` | `probes/prototype-round2-dev-1.14-7947e8756.patch` |
| 第二轮原型覆盖 | 可用域、失败后重试（预算、顺序、换层之前先重试）、可用域与重试记录 | 可用域（替换森林，或森林优先）、失败后重试 |
| 第三轮原型补丁（最终版，已包含前两轮） | `probes/prototype-round3-upstream-master-d423e427c.patch` | `probes/prototype-round3-dev-1.14-7947e8756.patch` |
| 第三轮原型改动 | 评审发现的修正（§16.4）；仅供测试的同层顺序开关 | 评审发现的修正（§16.4） |

- 环境：linux/amd64，32 vCPU（AMD EPYC 9474F），Go 1.27.3。上游 `go.mod` 为 go 1.26.0，dev-1.14 为 go 1.24.0，均用主机工具链编译。
- 方法：探测测试放在 `probes/`，由 `probes/run_probe.sh` 拷进临时 worktree 的 `pkg/scheduler/actions/allocate/` 运行后删除。探测用一个只计数的测试插件统计各扩展点的调用次数。
- 探测的插件配置与生产默认一致：gang 的 `EnabledSubJobPipelined` 打开。这一点有影响，见 §6.6。
- 原型默认关闭。行为回归分析子代理核对了补丁：所有新分支都受开关保护，关闭时无调用方。
- 基线选择（上游为主、dev-1.14 交叉核对）是本任务的假设，见 §11 问题 1。

## 3. 现状刻画

现行流程，两条基线结构相同：

```text
allocateForJob:
  按 tier 从低到高逐层
    对该层每个候选域：试放整个作业（内部对每个 SubJob 再做同样的一层循环）→ 存档 → 撤销
    若有候选成功：用 HyperNodeOrderFn 给成功者打分 → 取最高分 → 回放存档 → 返回
```

"回放"指 `RecoverOperations`：把存档里的操作重新 `Allocate` 一遍。

走这条路径的作业：硬拓扑作业、带 SubGroup 策略的作业、带 PodGroup 反亲和的作业，以及 soft 拓扑作业。上游在会话开启时把 soft 转成上限为顶层 tier 的 hard（`framework/session.go` 的 `convertSoftToHardTopology`）；dev-1.14 的 `RequiresHyperNodeAllocate` 直接包含 soft。

### 3.1 P1：试放次数随候选域数线性增长

场景：R 个相同的空机架，每架 4 个 8 核节点；一个硬拓扑（tier 1）作业，4 个 8 核 Pod。两条基线数字相同。

| 机架数 R | 谓词调用 | Allocate 事件 | Deallocate 事件 | 每任务 Allocate 次数 |
| --- | --- | --- | --- | --- |
| 1 | 10 | 12 | 8 | 3 |
| 4 | 40 | 36 | 32 | 9 |
| 16 | 160 | 132 | 128 | 33 |
| 32 | 320 | 260 | 256 | 65 |

Allocate 事件数是 2·T·R+T。每个可行候选经历 SubJob 级试放、撤销、回放和 Job 级撤销，胜者最后再回放一次。每次事件都会触发所有插件的事件回调。

嵌套情形（P1c：两个 SubGroup 各占一个机架，作业限定在一个 zone 内）：4 个 zone × 8 个机架时每任务 Allocate 67 次。

### 3.2 P2：域的分数在试放之前就能算出来

场景：6 个机架占用率各不相同。在运行 allocate 之前直接调用 `ssn.HyperNodeOrderMapFn`：

- 事后选中的机架等于试放前分数的最大者。
- 打分时该作业已分配的任务数为 0，即分数不依赖试放留下的状态。
- 同一机架单独打分与和其他机架一起打分，分数相同。

这是"先排序"可行的前提。唯一的例外是 NTA 的并列加分，见 §5.3。

### 3.3 P3：同样的输入选出不同的域

场景：4 个完全相同的机架，重复 40 次会话。

| 基线 | 选中机架的分布 |
| --- | --- |
| 上游 | r00: 19，r01: 5，r02: 7，r03: 9 |
| dev-1.14 | r00: 14，r01: 16，r02: 3，r03: 7 |

来源是 Job 级对 Go map 的遍历，以及 SubJob 级、节点级的 `rand.Intn`。

### 3.4 P4：节点级偏好不影响选域

场景：两个机架，Pod 带 preferred NodeAffinity（权重 100），所有被偏好的节点都在 r01；nodeorder 的 `nodeaffinity.weight=100`。

| 情形 | 上游选中 r00 / r01 | dev-1.14 选中 r00 / r01 |
| --- | --- | --- |
| 两机架其余相同 | 34 / 6 | 29 / 11 |
| r00 已用一半（域装箱分更高） | 40 / 0 | 40 / 0 |

节点分只在域内选节点时用，跨域比较只看 `HyperNodeOrderFn`。

### 3.5 P5：失败信息只反映一个域

场景：3 个机架都放不下，原因各不相同（r00 全部节点有污点；r01 聚合资源不足；r02 聚合资源够但每个节点都放不下一个 Pod）。

两条基线的 `FitError()` 前半段相同：

```text
HyperNode: 2/5 hyperNodes available (minResource: cpu 16000.00, memory 2147483648.00):
tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 2/3 (1 minResource)
```

节点级原因只来自一个域。重复 20 次（`evidence/p5-failure-reason-20-runs.txt`）：

| 基线 | 节点级原因 | 次数 |
| --- | --- | --- |
| 上游 | `In hyperNode z0-r02: 0/4 nodes are unavailable: 4 Insufficient cpu.` | 20 |
| dev-1.14 | 同上（r02） | 12 |
| dev-1.14 | `In hyperNode z0-r00: 0/4 nodes are unavailable: 4 node(s) had untolerated taint {dedicated: other}.` | 8 |

上游固定取按名字最后一个候选。dev-1.14 取哪个域每次运行可能不同。

用户看到"tier-1 有 2/3 个域可用"，同时作业不可调度，且只知道其中一个域的原因。

### 3.6 P6：回放与 DRA 不兼容（现存缺陷）

场景：两个机架各一个节点，每个节点通过 DRA 提供一块 GPU；硬拓扑作业的 Pod 带一个待分配的 ResourceClaim；带有运行中 Pod 的机架域装箱分更高，应当胜出。每格 20 次（`evidence/p6-dra-replay-20-runs.txt`）。

| 基线 | 得分高的是 r00 | 得分高的是 r01 |
| --- | --- | --- |
| 上游 | 失败 20，成功 0 | 失败 0，成功 20 |
| dev-1.14 | 失败 17，成功 3 | 失败 2，成功 18 |

失败日志（上游）：

```text
predicates.go:885] Reserve plugin DynamicResources failed for pod c1/job-p00: claim allocation not found for node
allocate.go:559] "Failed to recover operations" ... job="c1/job" hyperNode="z0-r00"
```

原因（方案分析子代理读码）：每个任务只有一份 CycleState。DRA 的 PreFilter 在每次试放时把自己的状态整体换新，Filter 只为本次试放的节点写入分配结果。回放胜者时，Reserve 读到的是最后一个被试放的域留下的状态，里面没有胜者节点的分配。已经分配好的 claim 在 Reserve 里直接返回，不受影响，所以只有带待分配 claim 的 Pod 会出问题。

上游按名字顺序试放，r01 总是最后，所以结果固定。dev-1.14 的层内顺序来自对 `Children` 集合的遍历（`network_topology_aware.go:616`，子代理读码）；上表的分布与"两个元素的 Go 集合遍历顺序不固定"相符，但这不是对顺序来源的直接验证。

VolumeBinding 有同构的代码路径。两个子代理的静态判断一致：找不到节点状态时它会当作"已全部绑定"。这一条没有复现，记为未验证（§10）。

### 3.7 其他事实

实测（上游原型的排序路径 CPU profile）：`hyperNodeSatisfiesMinResource` 占 allocate 耗时约 31%。它每次调用都重新累加域内所有节点的资源。

子代理读码确认、未复测：

- NTA 的事件回调每次事件遍历全部 HyperNode，而不是只走祖先链。
- 每次试放成功都会向端到端调度时延直方图写一次，指标被试放次数放大。
- dev-1.14 上 gpushare 每次模拟分配与撤销各发一次 Pod PATCH；vgpu 在分配时直接 PATCH 注解，Release 返回 nil。
- task-topology 插件只注册了 `AllocateFunc`，没有 `DeallocateFunc`，每次试放都留下计数。
- 上游的驱逐路径（`actions/utils/simulate.go:93-106`、`actions/gangpreempt/gangpreempt.go:151-183`）已经是"有序、首个成功即停"。

## 4. 对旧方案的重审

旧方案指 `volcano/docs/archive/topology-scheduling-refactor/` 下的整合稿（共享索引 + 增量状态 + 有界联合规划）和可解释性补充稿。

| 旧方案的部分 | 处置 | 理由 |
| --- | --- | --- |
| P3b 联合规划：Apply/Undo、回溯、质量预算、完整方案 evaluator | 推迟 | 要求所有事件回调、CycleState、Reserve 可撤销，而 §3.6 说明现在连一次回放都不安全。回溯开启后过程无法两句话复述。调研的 6 个系统里没有一个做联合回溯（§9.2）。 |
| P3c 网络流 / 树 DP | 推迟 | 依赖 P3b 的框架。 |
| P1 公共解析库、P2 controller 发布 TreeIndex CR | 不在本任务范围 | 解决的是用户看到的拓扑与调度器采用版本的一致性，与调度周期内的效率和决策过程正交，可以独立推进。 |
| P3a 增量资源与占用基线 | 保留其中一小块 | 只取"域资源摘要增量维护"和"事件回调走祖先链"，作为 S2。 |
| 统一评分贯穿最终方案比较（节点分进入跨域比较） | 改为可选的排序项 | 用聚合的节点偏好项实现（§5.4），默认关闭。先例只有 Kueue 的 alpha 特性。 |
| 补充稿：对账不变量、确定性并列、覆盖记录 | 保留 | 排序路径天然满足：每个候选恰好有一个结论。 |
| 补充稿：`PlacementExplain` 结构、L0–L4 输出分层 | 简化 | 决策记录就是排名表；输出分层保留，API 级输出仍列为后续。 |
| 补充稿：最小冲突集（QuickXplain） | 后续 | 只解释硬约束交集为空的情形，与本提案不冲突。 |

旧方案想解决而本提案**没有**解决的问题：

- 跨 SubGroup 的联合可行性（前一个 SubGroup 占了后一个唯一能去的位置）。更便宜的替代是"最受限的 SubGroup 先放"，未验证，列在 §11 问题 9。
- 节点偏好默认仍不影响选域，除非打开 §5.4 的开关。

## 5. 提案

### 5.1 流程

```text
对每个 tier 层（从低到高，与现行相同）：
  筛选  插件硬约束求交（现有）→ 聚合资源下界（现有）
  排序  对剩下的候选一次性打分，按（分数降序，并列键升序）排好
  验证  按排名逐个处理：
          （可选）先算资源上界，不够就跳过并记下数字
          试放；成功的就是胜者，保留试放结果不撤销；失败的撤销并记下原因
  若该层有胜者：返回。否则进入更高一层。
```

- **筛选**只做排除，不改变顺序。
- **资源上界**放在验证阶段、轮到某个候选时才算，排在胜者之后的候选不必计算。因此打分的候选集合包含之后会被上界剪掉的候选；排在胜者之后的候选记为"未评估"，不记为"被剪"。原型只在 SubJob 级用了上界。
- 每个没被选中的候选只记到第一个拒绝它的来源，顺序固定为：插件硬约束 → 聚合资源下界 → 资源上界 → 试放。
- **验证**用的是现有的 `allocateResourcesForTasks`，一行不改。PrePredicate、Predicate、队列节点过滤、分片、节点打分、`Statement.Allocate` 与事件回调都照常运行。
- 胜者保留试放结果：SubJob 级直接返回试放得到的 Statement，无 SubGroup 策略作业的 Job 级用 `Statement.Merge` 合并，不再撤销后回放。

### 5.2 适用范围

| 路径 | 排序验证是否适用 | 说明 |
| --- | --- | --- |
| SubJob 级候选选择 | 适用 | 分数试放前可得。 |
| Job 级，作业没有 SubGroup 策略（含 soft 拓扑作业） | 适用 | Job 级分数通常等于默认 SubJob 对该域的分数，试放前可得。两个例外（子代理读码，未测）：Job 级与 SubJob 级剪枝口径不同时，父域的现行分数可能是它某个子域的分数；上游走提名路径的候选现行记 0 分。 |
| Job 级，作业有 SubGroup 策略 | 默认不适用，保持穷举并回放 | Job 级分数是各 SubJob 落位分数之和，取决于试放过程。可选改法见 S6a。 |
| dev-1.14 候选森林（PodGroup required 反亲和） | Job 级不适用；SubJob 级适用 | Job 级每层只有一个包络候选。 |
| 上游提名快速路径 | 不改动逻辑，但候选顺序会影响它 | 见 §5.4 的"提名"一行。 |
| 驱逐搜索（`PurposeEvict`） | 不改动 | 本来就是首个成功即停。 |

### 5.3 评分表的合同

排序发生在试放之前，因此评分必须满足：**一个候选域的分数只取决于作业、该域和试放前的会话状态，不取决于同批还有哪些候选。**

树内插件的符合情况（两个子代理读码，P2 实测覆盖 NTA 装箱项）：

| 评分项 | 是否符合 | 说明 |
| --- | --- | --- |
| NTA 域装箱分 | 符合 | 只读候选自身的 allocatable/used 缓存和 SubJob 的请求。 |
| GTA preferred 反亲和（两条基线）、SubGroup preferred 亲和/反亲和（dev-1.14） | 符合 | 读 peer 的实时占用，与候选集合无关。 |
| NTA 并列加分（taskNum） | **不符合** | 只在装箱分最高且并列的候选之间加，所以依赖候选集合。 |

NTA 并列加分造成的已知差异：

- 现行逻辑在"试放成功的候选"里判并列，排序路径在"筛选后的全部候选"里判并列。
- 触发条件之一（行为回归分析子代理）：SubJob 自己已有任务落位；SubJob 级有多个候选域；可行候选之间装箱分精确相同；并且存在分数更高但放不下的候选。此时现行路径选已有任务多的域，排序路径按并列键选。
- 触发条件之二（方案分析子代理）：装箱分最高的并列集合里有放不下的候选，可行的只剩一个，同时另有加分项参与（GTA preferred，或节点偏好项）。
- 即使 SubJob 级胜者不变，返回的分数也可能不同，它会进入 SubGroup 作业的 Job 级求和。
- 随机测试没有覆盖到这些组合：其中"部分运行"的作业都是普通作业，Job 级每次只给一个候选打分，加分项不会触发。我尝试构造触发场景没有成功，所以这些差异是**读码推断，未复现**。
- 建议把加分改成明确的次键（装箱分相同再比已落位任务数），这样评分表完全符合合同。这是一项小的行为变更，列为 S6c。

并列键：`hash(决策范围的 UID, 候选名)`，范围分别是 Job、SubJob、任务。同样的输入得到同样的结果，但不同作业不会都偏向名字靠前的域和节点。原型已按此实现（Q3、Q11）。

### 5.4 与其他插件的合同

| 交互点 | 排序路径的行为 | 证据或状态 |
| --- | --- | --- |
| Predicate / PrePredicate / 队列节点过滤 / 分片 / 节点打分 / BestNode | 不变，只在被验证的候选里运行 | 全量单测（§6.6） |
| 事件回调（proportion、capacity、drf、NTA、predicates、numaaware 等） | 成功路径上每个任务触发一次 Allocate，不再有撤销与回放 | Q1 |
| Reserve 类状态（DRA；VolumeBinding 推断同理） | 胜者不回放时，CycleState 就是它自己试放时建立的。范围：SubJob 级，以及无 SubGroup 策略作业的 Job 级。SubGroup 作业的 Job 级、拒绝缓存触发回退的层仍然回放，§3.6 的缺陷在这两处依然存在 | Q8（DRA，无 SubGroup 作业）。排序验证不是 §3.6 的完整修复 |
| `HyperNodeOrderFn`（含第三方插件） | 调用时机从"试放之后"变为"试放之前"；候选集合从"成功者"变为"筛选后的全部"；Job 级每个候选单独调用一次 | 依赖试放副作用或候选集合的第三方评分会受影响，无法枚举 |
| 上游 `UnschedulableJobCache`（Alpha，默认关） | 原型规则：胜者留下被拒任务、且还有未评估候选时，该层退回穷举 | 现有用例 `TestAllocateTopologyRejectionsRespectHighestAllowedTier` 在加入此规则前失败、之后通过。**规则不完整**，见下 |
| 上游提名（gangpreempt 钉住的域） | 候选顺序从按名字变成按排名。第一个不包含提名域的候选会使提名失效，现行代码已有此行为 | 原型未处理。"含提名域的候选排最前"是一项行为变更（S6e），见 §7 |
| 节点级偏好进入选域 | 默认不进入。可选排序项见 §5.5 | Q5 |

`UnschedulableJobCache` 的冲突面比原型处理的大。缓存按"每个仍可达候选的拒绝"建立唤醒线索，任何提前停止都会让线索变少。行为回归分析子代理指出原型还漏了三处（均为读码结论）：

- 被资源上界剪掉的候选不跑谓词，不产生拒绝。
- 胜者没有拒绝时不触发回退，排在它后面的可达候选没有记录；当该 SubJob 所在的 Job 级候选最终失败时，记录是现行路径的子集。
- "只验证前 K 个"提前退出时没有对应处理。

实施要求（原型未实现）：缓存开启时，只要发生过提前停止而作业在会话结束时仍有未调度任务，就给它写一条不可缓存的标记；被剪掉的候选写一条粗粒度的 resource-fit 拒绝。这样不会漏唤醒，代价是这类作业不被缓存。是否改为"补评估"由 §11 问题 7 决定。

### 5.5 两个可选的筛选与排序增强

**资源上界（筛选）。** 对候选域里的每个节点，按任务规格算最多还能放几个这样的 Pod，在域内求和，再与达到 gang 下限还需要的任务数比较。上界小于需求时，该域一定放不下，直接跳过并记录"按资源最多放 k 个，需要 n 个"。

- 它只做排除。上界够不代表能放下，仍要验证。
- 它与现有的聚合检查互补，两者叠加不弱于现状。单节点放不下的碎片它更紧：两个各剩 4 核的节点聚合后有 8 核，但放不下一个 8 核 Pod。多种规格的任务它按规格各自计数，合计不足时它不剪，这种情形聚合检查更紧。
- 单节点的个数按"第 i 个 Pod 要求 `InitResreq ≤ 可用量 − (i−1)·Resreq`"计算，所以即使将来 init 容器与业务容器的记账分开，它仍是上界。
- 需求数沿用上游 `SubJobInfo.GetMinResources` 的口径。
- 被剪掉的候选要留下用户可见的原因（原型已写入 `NodesFitErrors`）和拒绝记录（原型未实现）。

**节点偏好项（排序）。** 取一个代表任务，对全部候选域的节点统一打一次分，每个域取最好的 k 个节点的平均（k 为待放任务数），乘权重后加入域分。所有候选共用一次归一化，所以仍满足 §5.3 的合同。默认权重 0。

### 5.6 可解释性输出

每次排序验证产出一条决策记录，是流程的副产品，不事后重算：

```text
job c1/job layer 0:
  #1 z0-r04 (tier 1) score=100.00 failedVerify [job-p00: In hyperNode z0-r04: 0/4 nodes are unavailable: 4 node(s) had untolerated taint(s).]
  #2 z0-r03 (tier 1) score=87.50  selected
  #3 z0-r02 (tier 1) score=75.00  notEvaluated
  ...
```

不变量（原型的随机测试对每条记录都断言）：

- 候选数 = 选中 + 验证失败 + 被上界剪掉 + 未评估；选中至多一个。
- 验证失败和被剪掉的候选都带原因。
- 排在胜者之前的候选都已评估，排在之后的都未评估。

输出位置（建议，实施时冻结）：

| 层 | 内容 | 位置 |
| --- | --- | --- |
| 不可调度 | 各结论的计数，加一个稳定选出的失败原因 | 现有的 PodGroup 条件消息路径 |
| 已调度 | 胜者、名次、分数各项，以及排在它前面的候选的失败原因 | V(3) 日志；是否发 Event 待定 |
| 指标 | 每作业的候选数、验证次数、剪枝数、胜者名次 | `pkg/scheduler/metrics` |

两条约束：

- 完整排名表不写进 Event 或条件消息。Koordinator 曾因逐域明细达到约 120 KB、超过 1024 字节的事件上限而改为只报最大值。
- 不可调度消息里的那个失败原因不能取"排名最后的候选"。排名随占用率变化，会让消息在周期之间变动，增加 PodGroup 的状态写入。应取按名称稳定选出的候选，或只给按原因聚合的计数。原型没有处理这一点。

### 5.7 成本模型

记 T 为任务数，F 为首个有解层的可行候选数，X 为排在胜者之前且验证失败的候选数。

| 路径 | 现行 | 排序验证 |
| --- | --- | --- |
| 成功，无 SubGroup | 事件 (4F+1)·T；谓词约 F 倍 | 事件 T 加失败候选的开销；谓词 1+X 倍 |
| 成功，有 SubGroup（Job 级保持穷举） | Job 级 F 倍 | Job 级仍是 F 倍，只省 SubJob 级 |
| 全部失败 | 每个候选试放到第一个放不下的任务 | 相同；资源上界可以省掉碎片类失败 |
| 额外开销 | — | 每层一次打分（Job 级为每候选一次）；上界为每候选 O(域内节点数) |
| 拒绝缓存开启且胜者带拒绝 | — | 该层先排序尝试、再穷举重跑，比现行更慢。未度量 |

## 6. 原型验证结果

除注明外，上游与 dev-1.14 结论一致。日志在 `evidence/`。

### 6.1 Q1：成功路径的事件数

P1 的场景：

| 机架数 R | 谓词调用（现行 → 排序） | Allocate 事件 | Deallocate 事件 |
| --- | --- | --- | --- |
| 1 | 10 → 10 | 12 → 4 | 8 → 0 |
| 4 | 40 → 10 | 36 → 4 | 32 → 0 |
| 16 | 160 → 10 | 132 → 4 | 128 → 0 |
| 32 | 320 → 10 | 260 → 4 | 256 → 0 |

嵌套情形（Q1c，Job 级保持穷举）：4 zone × 8 机架，Allocate 268 → 84，谓词 276 → 120。

### 6.2 Q2、Q2b：随机差分

随机场景：1–3 个 zone × 2–5 个机架 × 2–4 个异构节点，随机占用与污点，1–4 个作业；启用 gang、predicates、nodeorder、NTA。Q2 混合 tier 1/2/3 的普通硬拓扑作业、SubGroup 作业、部分运行且 minAvailable 小于副本数的作业。Q2b 再加入 soft 拓扑作业。

对照组是"现行穷举 + 确定性并列"。并列必须先固定，否则现行路径自己两次运行都不一致。"放置不同"按 Pod → 节点的映射逐项比较。

上游：

| 测试 | 模式 | 任务试放次数 | Allocate 事件 | 谓词调用 | 放置不同的场景数 |
| --- | --- | --- | --- | --- | --- |
| Q2，400 个 | 现行穷举 + 确定性并列 | 16962 | 32793 | 40402 | — |
| | 排序验证 | 9937 | 9951 | 22406 | 0 |
| | 排序验证 + 资源上界 | 8912 | 9447 | 21694 | 0 |
| Q2b，300 个 | 现行穷举 + 确定性并列 | 12327 | 24208 | 30024 | — |
| | 排序验证 | 6343 | 6240 | 14199 | 0 |
| | 排序验证 + 资源上界 | 5526 | 5792 | 13507 | 0 |

dev-1.14：Q2 的 Allocate 事件为 32895 → 10044 → 9497，Q2b 为 24187 → 6262 → 5799，放置不同的场景数同样全为 0。

随机测试没有覆盖的组合见 §10。

### 6.3 Q3、Q11、Q4：确定性、分散性与决策记录

- Q3：4 个相同机架、40 次会话，排序路径只产生一种放置。
- Q11：20 个无拓扑的单 Pod 作业、8 个相同节点、不启用节点打分。两次运行放置相同；每个节点落 2–3 个 Pod。这说明确定性并列没有把作业挤到名字靠前的节点上。
- Q4：P5 的场景下，决策记录给出各域的结论：r02 被上界剪掉（"按资源最多放 0 个，需要 2 个"），r00 验证失败（污点）。r01 是被 SubJob 级的聚合资源下界排除的，原型的记录里只写了"gang minimum not reached"，没有把筛选阶段的原因带上来。这是原型的缺口，实施时要补。

### 6.4 Q6：排序不省成本的两条路径

| 场景 | 模式 | 任务试放次数 | Allocate 事件 |
| --- | --- | --- | --- |
| 16 个碎片化机架，全部放不下 | 现行 | 16 | 0 |
| | 排序验证 | 16 | 0 |
| | 排序验证 + 资源上界 | 0 | 0 |
| 机架放不下、上一层 zone 放得下（2 zone × 8 机架） | 现行 | 8 | 20 |
| | 排序验证 | 4 | 4 |

### 6.5 Q8、Q10：DRA 与 init 容器

- Q8：P6 的场景，排序路径两种顺序都绑定成功，各 1 次 Allocate、0 次 Deallocate。
- Q10：行为回归分析子代理担心资源上界在"init 容器请求大于业务容器"时会误剪。测试用 init 2 核、业务 0.5 核的 Pod，gang 大小从 1 到 5，带与不带 predicates 插件各跑一遍：排序验证 + 资源上界放下的 Pod 数始终等于现行路径。原因是两条基线的 `NewTaskInfo` 都把 `Resreq` 设成与 `InitResreq` 相同，子代理设想的场景在这两条基线上不出现。上界的公式仍按两者可能不同来写（§5.5），但正因为两者恒等，公式里"两者不同"的分支没有被任何测试输入覆盖。

### 6.6 全量单测回归

用环境变量把 `New()` 创建的 allocate action 强制切到新路径，运行 `go test ./pkg/scheduler/... -count=1`。下表是最终版原型的结果。

| 基线 | 原型关闭 | 排序验证 | 排序验证 + 资源上界 |
| --- | --- | --- | --- |
| 上游，58 个包 | 58 个通过 | 58 个通过 | 58 个通过 |
| dev-1.14，46 个包 | 46 个通过 | 46 个通过 | 45 个通过，allocate 包失败 1 个用例 |

dev-1.14 失败的用例是 `TestAllocateWithPVC/static_pv_matched_and_node_with_enough_resources`。它是该基线上已有的不稳定用例，作业不带拓扑，不进入本提案改动的路径。把 allocate 包单独各重跑 4 次：原型关闭失败 1 次，排序验证 + 资源上界失败 1 次，失败的都是这个用例（`evidence/dev-1.14-pvc-flake-comparison.txt`）。因此我判断这次失败与原型无关，但"46 个包全部通过"这个结果在该模式下没有拿到。

过程中发现并处理的两件事：

- **拒绝缓存。** 第一版原型在上游有 1 个用例失败：`TestAllocateTopologyRejectionsRespectHighestAllowedTier/sibling_HyperNodes_remain_eligible_within_the_allowed_tier`。它要求把所有仍可达候选的拒绝都记下来。加入 §5.4 的回退规则后通过，没有改动该用例。
- **测试配置。** 探测最初没开 `EnabledSubJobPipelined`，结果资源上界模式在 3/400 个场景里比现行路径**多**调度了作业。原因是该投票缺失时，只放下一部分任务的 SubJob 也算试放成功，占住了候选。生产默认是开的，打开后差异消失。这说明显式关掉该选项的配置下，现行路径会漏调度本可以放下的作业。

该不稳定用例在未修改的 dev-1.14 上同样出现：单独跑 allocate 包 8 次，失败 3 次，其中 2 次确认是该用例，1 次没有记录用例名。

### 6.7 基准（仅上游）

1024 节点（4 zone × 16 机架 × 16 节点），只计 allocate 的执行时间，不含会话开关。每组 5 次。

| 场景 | 模式 | 每次耗时 | Allocate 事件 | 谓词调用 |
| --- | --- | --- | --- | --- |
| 20 个普通硬拓扑作业 × 8 Pod | 现行 | 2.00 s | 20576 | 162943 |
| | 排序验证 | 0.046 s | 160 | 2090 |
| 8 个 SubGroup 作业 × 16 Pod | 现行 | 1.51 s | 16512 | 130694 |
| | 排序验证（Job 级穷举） | 1.37 s | 8320 | 130576 |
| | 排序验证 + 前 3 个 | 0.086 s | 512 | 5648 |
| | 排序验证 + 前 1 个 | 0.041 s | 256 | 1552 |

这是合成负载、全部作业都能放下的成功路径，不代表生产上的收益。

### 6.8 Q5、Q7：两项可选的行为变更（仅上游）

**Q5 节点偏好项**（P4 的场景）：

| 情形 | 权重 | 选中 | 两个域的分数构成 |
| --- | --- | --- | --- |
| 两机架相同 | 1 | r01 | r01 = 50 + 500，r00 = 50 + 300 |
| r00 已用一半 | 0 | r00 | 100 对 50 |
| r00 已用一半 | 1 | r01 | r01 = 50 + 500，r00 = 100 + 300 |
| r00 已用一半 | 0.1 | r00 | r00 = 100 + 30，r01 = 50 + 50 |

结果由权重决定，决策记录里能看到每一项。

**Q7 SubGroup 作业只验证前 K 个**（Q2 的 400 个场景，对照组为 Job 级穷举）：

| Job 级搜索 | 放置不同的场景数 | 少放 Pod 的场景数 | 任务试放次数 |
| --- | --- | --- | --- |
| 穷举（现行规则） | — | — | 9937 |
| 估算排序，验证前 1 个 | 18 | 1 | 6328 |
| 估算排序，验证前 2 个 | 3 | 0 | 7295 |
| 估算排序，验证前 3 个 | 0 | 0 | 7979 |

估算分是各 SubJob 对候选域自身的分数之和；胜者仍在已验证的候选里按真实分数选。K 大于 1 时胜者仍要回放，§3.6 的 DRA 问题对它依然存在。

## 7. 分期、开关与需要批准的行为变更

排在前面的步骤风险小、可以独立合入。开关名沿用原型，实施时冻结。

| 步骤 | 内容 | 相对现行的行为变化 | 开关 | 现有证据 |
| --- | --- | --- | --- | --- |
| S0 | 把探测测试整理成仓库内的表征测试；现存缺陷按 §11 问题 8 的决定处置 | 无 | — | P1–P6 |
| S1 | 确定性并列（Job 级、SubJob 级、节点级），哈希并列键 | 随机变确定，结果仍在现行允许的集合内。节点级的改动影响所有经过 allocate 的作业，包括无拓扑作业。同一个 Pod 绑定失败后重试，每个周期会选同一个并列者，现行会随机换一个。只覆盖 allocate | `deterministicTies`，默认值待定 | Q3、Q11 |
| S2 | 不改语义的降本：域资源摘要（脏标记 + 惰性重算）；NTA 事件回调改用"节点 → 所有包含它的 HyperNode"的反向索引 | 目标是无 | — | **无原型**，只有 §3.7 的一次 profile 观察 |
| S3 | 排序验证：SubJob 级，以及无 SubGroup 策略作业的 Job 级；这些路径上胜者不回放；拒绝缓存的处理 | 放置结果不变（§6.2；已知例外见 §5.3、§10）。无 SubGroup 的 DRA 作业从失败变成功。`HyperNodeOrderFn` 调用时机提前。失败信息的归属变化。试放写入的指标计数下降 | `hyperNodeRankThenVerify`，默认关 | Q1、Q2、Q2b、Q8、§6.6 |
| S4 | 资源上界剪枝。只在排序路径内生效 | 不可调度时的状态文本与 reason 变化（见下）。拒绝记录变少（§5.4）。显式关掉 SubJobPipelined 投票的配置下放置结果不同（§6.6）。被剪的候选不触发调度门控的移除（Alpha 特性） | `hyperNodeFitBound` | Q2、Q6、Q10，都是"排序 + 上界" |
| S5 | 决策记录的输出 | 改动已有的 PodGroup 条件消息的内容，新增日志与指标。消息格式和失败原因的稳定选取规则需要确认 | — | Q4 |
| S6a | SubGroup 作业 Job 级：估算排序 + 验证前 K 个 | **有**（§6.8） | K，0 表示穷举 | Q7 |
| S6b | 节点偏好项进入排序 | **有** | 权重，默认 0 | Q5 |
| S6c | NTA 并列加分改为明确次键 | **有**，仅影响已部分运行的 SubJob | 语义版本开关 | 无原型 |
| S6d | 候选之间 Ready 优先于 Pipelined | **有** | 待定 | 无原型 |
| S6e | 含提名域的候选排在最前 | **有**。现行给走提名的候选记 0 分，别的可行候选只要分数大于 0 就压过它；排最前后提名域只要验证通过就胜出（子代理读码，未测） | 待定 | 无原型 |

S6 的每一项都需要对具体的新旧行为单独批准，本提案不默认包含它们。

关于 S2：

- 它对成功和失败路径都有效，方案分析子代理建议把它排在排序验证之前，上表采纳了这个顺序。
- 事件回调不能简单改成"只走祖先链"。现行回调更新所有包含该节点的 HyperNode，成员有重叠时这些 HyperNode 不在一条祖先链上。
- 候选项，未做原型：在一次 `allocateForJob` 内记住已失败的（SubJob，域），避免上层候选把它的子域再试一遍。

关于 S4 对用户可见文本的影响（行为回归分析子代理读码）：被剪掉的候选不再试放，原本因"放下了一部分"而显示为 `Schedulable` 的 Pod 会显示为 `Unschedulable`，gang 条件里"N/M tasks in gang unschedulable"的 N 会变大。依赖这些 reason 的自动化可能受影响。

产品化时必须补上的要求（原型都没有做）：

- 开关每个会话按配置重新取值。现在的 `GetBool` 在键缺失时不改值，而 action 是进程级单例，从配置里删掉键不会关闭开关。
- 去掉 `VC_PROBE_*` 环境变量入口。
- 决策记录设上限，并在每次 `Execute` 重置。
- §5.4 里对拒绝缓存的实施要求；§5.6 里失败原因的稳定归属。
- 对 `job.SubJobs[默认 SubJob]`、`ssn.HyperNodes[name]` 的空值防御，以及分数为 NaN 时的排序。

## 8. 实施阶段的验证计划

**差分的判据。** 原型只比较 Pod → 节点的映射。实施时扩到会话终态：节点的 Idle 与 Pipelined、队列已分配量、NTA 的 used、Job 与 SubJob 的 `AllocatedHyperNode`。两条路径事件数不同，后续的 preempt、reclaim、backfill 依赖这些状态。

**单测**（在各目标基线的分支上，沿用 `uthelper`）：

| 编号 | 断言 | 来源；能证明到哪一步 |
| --- | --- | --- |
| T1 | 排序路径与"穷举 + 确定性并列"一致：唯一最高分；最高分因碎片、因污点放不下；只能在上层放下 | Q2、Q4、Q6 |
| T2 | 相同输入重复 50 次结果恒定；不同作业在相同候选上不全落在同一个 | Q3、Q11。只证明不触发节点抽样时确定 |
| T3 | 成功路径 Allocate 事件数等于任务数，Deallocate 为 0 | Q1 |
| T4a | 直接调用 `HyperNodeOrderMapFn`：SubJob 有任务在 rack-x；候选 {x, c} 装箱分相同时 x 多出加分；候选 {b, x, c} 且 b 更高时没有加分 | 方案分析子代理建议，未运行过 |
| T4b | 端到端：SubGroup 作业，SubJob 为 hard tier 2，两个 Running 的 Pod 在 rack-x；rack-c 的占用与 rack-x 相同；rack-b 占用更高并带污点。表征新旧路径各选哪个 | 同上，未运行过 |
| T5 | 带硬拓扑 SubGroup 的作业，新旧路径一致；另加部分运行的 SubGroup 作业 | Q2 只覆盖前一半 |
| T6 | 全部失败时：拒绝记录集合相等；HyperNode 级摘要相等；节点级原因符合 §5.6 的稳定规则 | Q6 |
| T7 | 待分配 DRA claim + 两个可行域，胜者不是最后试放者：无 SubGroup 作业能绑定；SubGroup 作业和拒绝缓存回退路径表征残留的失败 | Q8 只覆盖第一种 |
| T8 | 拒绝缓存打开：胜者留下被拒任务；胜者无拒绝但 Job 级候选最终失败；候选被上界剪掉。三种情形下，兄弟域节点释放后作业都被唤醒 | 行为回归分析 R2、R6 |
| T9 | minAvailable 小于副本数的重入：落位一致；拒绝缓存开启时的试放次数 | Q2；R7 |
| T10 | 高分域只能 Pipelined、低分域可 Ready：表征现行选择 | 新增 |
| T11 | `copiesThatFit` 的纯函数测试，含 `InitResreq` 大于 `Resreq`；随机小实例里逐候选断言"被剪掉的候选在穷举下确实放不下" | Q2、Q10 只比较最终放置，发现不了没有影响结果的误剪 |
| T12 | 决策记录的不变量；输出大小有上限 | Q4 |
| T13 | 提名：先表征现行行为（提名域按名字不在第一位；另有可行域时选谁），再断言新行为 | R10 |
| T14 | 带 task-topology 注解的硬拓扑作业，新旧路径的落位对比 | R9 |
| T15 | 上界剪枝前后的 `FitError()` 与 `TaskSchedulingReason` 对比；显式关掉 SubJobPipelined 投票时的差异 | R4；§6.6 |
| T16 | 连续两个会话，先给开关 `true` 再删除键，行为回到默认 | R12 |
| T17 | S2 的等价性：域资源摘要等于暴力重算，覆盖随机的 Allocate、Pipeline、Evict、Discard 序列；NTA 回调新旧结果相等，含重叠成员和不属于任何 HyperNode 的节点 | 新增 |
| T18 | `PodGroup.Spec.MinResources` 偏大、两级剪枝口径不同时，新旧路径对比 | §10 |
| T19 | 把 `MinNodesToFind` 调小触发节点抽样：确定性，以及新旧路径域内选点的差异 | §10 |
| T20 | 三种以上加权资源时并列是否稳定 | §10 |
| T21 | 不可调度消息在占用率变化前后是否稳定 | R5 |
| T22 | 同一 Pod 绑定失败后重试的选点 | S1 |
| T23 | dev-1.14 的候选森林与 SubGroup 亲和在排序路径下的随机差分 | §10 |

另需项目门禁：`make unit-test`、`make lint`、`make verify`（或各基线的等价命令）。

**Kind**（每条基线各自构建 `dev-004` 镜像、加载、确认 Pod 的 imageID；集群不超过 8 个节点，用标签模拟机架）：

| 编号 | 场景 | 观察 |
| --- | --- | --- |
| K1 | 硬拓扑作业，多个可行机架 | 落在排名第一的机架；日志里有决策记录；PodGroup 注解 `volcano.sh/job-allocated-hypernode` 正确 |
| K2 | 排名第一的机架有污点 | 落在第二；记录里第一名带失败原因 |
| K3 | 全部放不下，原因各异 | PodGroup 条件、Pod 的 `PodScheduled` reason 与 message 在关闭、排序、排序 + 上界三种模式下的对比；连续 20 个周期的 `resourceVersion` 增量 |
| K4 | SubGroup 作业（两个 SubGroup，各限一个机架，作业限一个 zone） | 放置与关闭开关时一致 |
| K5 | 运行中的 gang 扩容，随后重启调度器；会话之间切换开关再做一遍 | `AllocatedHyperNode` 保持并恢复 |
| K6 | WaitForFirstConsumer 的 PVC + 硬拓扑 + 两个可行机架，胜者按名字不在最后 | 修复前后各跑多次（dev-1.14 的试放顺序不固定）：PVC 是否绑定、Pod 是否 Running |
| K7 | DRA 示例驱动可用时重复 K6；dev-1.14 上有 vGPU 时统计 Pod PATCH 次数 | 同上 |
| K8 | 双调度器或分片，同分场景 | bind 冲突数。8 个节点上只是一次观测，不足以下结论 |
| K9 | 从 ConfigMap 删除开关键 | 行为是否回退 |
| K10 | 胜者只能 Pipelined | 下一周期是否转 Ready |
| K11 | 上游，打开 `UnschedulableJobCache` | 兄弟域或被剪掉的域释放资源后作业被唤醒 |
| K12 | 上游，gangpreempt 产生提名 | 下一周期提名是否由排序路径兑现 |
| K13 | dev-1.14，PodGroup required 反亲和（候选森林） | 放置与关闭开关时一致 |

K6 同时用来确认或否定 §3.6 里对 VolumeBinding 的推断。

**基准**：成功路径与失败路径分开测；节点千级、HyperNode 百级；全部放不下的大场景；先记录生产上两条路径各占的比例，再定验收门槛。

## 9. 子代理参与记录

按工作区规定，提案阶段用了三个子代理。代码评审子代理在实施之后运行，尚未进行。第二、三轮的子代理记录在 §16.2。

### 9.1 方案分析（proposal analyst）

- 任务：独立读两条基线的代码，核对协调者的 8 条假设，比较方案 A（联合规划）、B（排序验证）、C（Kueue 式估算）、D（KEP-5732 式 Placement 框架），评估验证计划。只读，未运行测试。
- 结论：建议以 B 为主干，C 只做剪枝，A 只保留解释合同；并指出 B 只省成功路径，降本顺序应把不改语义的优化放前面。
- 采纳的发现：

| 发现 | 处置 |
| --- | --- |
| 排序只省成功路径 | 写入 §1 的限制；补做 Q6；S2 排到排序验证之前 |
| 默认 SubJob 继承 Job 的拓扑，协调者的一条假设前提有误 | 已核对 `getOrCreateDefaultSubJob`；Job 级单例分仍通常等于现行分数，例外写入 §10 |
| 回放时 CycleState 可能来自别的候选（读码推断） | 写了 P6/Q8，DRA 部分已复现；VolumeBinding 部分未验证 |
| NTA 并列加分是唯一依赖候选集合的评分项 | §5.3 |
| 上游拒绝聚合需要全部可达候选 | 全量回归里实际撞上，加了回退规则（§5.4） |
| 试放有副作用：指标、dev-1.14 的设备 PATCH、task-topology | §3.7、§11 问题 8 |
| 上游把 soft 转成 hard 走同一路径 | 已核对；补做 Q2b |

- 待定：在一次 `allocateForJob` 内记住已失败的（SubJob，域），避免上层候选重复试放。未做原型，在 §7 的 S2 下列为候选项。
- 反对意见（子代理自己列出，保留在此）：失败路径零收益；等价是有条件的，旧路径删除前要长期维护两条路径；没有解决促成旧方案的联合可行性问题；把"分数不得依赖试放结果"固化成合同，与"模拟后再打分"的方向相反，可能和上游走向分叉。

### 9.2 社区与产品调研（community researcher）

完整报告：`subagents/community-research.md`，含固定到 tag 或 SHA 的链接与核验标签。它下属的四份分项报告在 `subagents/research-details/`（Kueue、KAI、KEP-5732 与 kube-scheduler、Volcano 上游）。

| 系统（版本） | 是否对每个候选做整组模拟 | 排序与并列 | 与本提案的关系 |
| --- | --- | --- | --- |
| KAI-Scheduler v0.19.0 | 否，首个成功即返回 | 确定性，按比例再按 ID | 最接近：资源数学预过滤 → 确定性排序 → 真实流水线逐个验证 |
| Kueue TAS v0.20.5 | 否，只有资源算术 | 确定性，最终按层级值字典序 | 只排序不验证，与 kube-scheduler 不一致时卡 Pending；alpha 的 `TASRespectNodeAffinityPreferred` 是节点偏好聚合进域分的唯一先例 |
| Koordinator v1.8.0 | 否 | 确定性，最终按名称 | 首个成功候选胜出；逐域诊断消息曾达约 120 KB |
| Kubernetes KEP-5732（v1.37.2 与 master） | v1.37.2 是；master 在没有 PlacementScore 插件时首个成功即停 | 随机 | v1.37.2 与 Volcano 现状同构；master 已加采样与早停 |
| Slurm 26.05 tree/block | 否 | 确定性 | 最低层能满足的 switch，再 best-fit |
| Volcano 上游 | 是 | 随机 | 已有三态 gradient、minResource 预过滤、`QueueNodeFilterFn`；在途的 #5811（draft）是在现有循环里加采样上限与早停，不是先排序 |

调研给出的三条提醒已写入提案：没有任何系统做联合回溯；没有任何系统同时输出选域依据和逐域结论，所以没有现成格式可抄；预过滤必须是健全的上界，KAI 因同质假设误拒过（#2546、#2547）。

缺口：Kueue main 与 v0.20.5 的差异未读；部分 issue 只看了标题；Slurm 以文档为主。详见报告 §4。

### 9.3 客户行为与回归分析（behavior and regression analyst）

完整报告：`subagents/behavior-regression-analysis.md`。全部为读码结论，子代理没有运行测试；它分析的是并列按名称的那一版原型。

| 编号 | 风险 | 处置 |
| --- | --- | --- |
| R1 | 资源上界在 init 容器请求大于业务容器时不是上界 | 测试否定了前提（Q10）；公式仍改成对两种记账都成立 |
| R2 | 被上界剪掉的候选不产生拒绝，拒绝缓存丢唤醒线索 | 未修；§5.4 的实施要求，T8 |
| R3 | 并列按名称会让所有作业挤向名字靠前的节点，多调度器下 bind 冲突上升 | 原型改为哈希并列键（Q11）；多调度器冲突留给 K8 |
| R4 | 上界剪枝改变状态文本与 reason | 原型补写了 `NodesFitErrors`；其余写入 §7，T15、K3 |
| R5 | 失败消息归属随分数变化，可能增加状态写入 | 未修；§5.6 的约束，K3 |
| R6 | 不开上界时也有拒绝更少的路径 | 未修；§5.4，T8 |
| R7 | 拒绝缓存开启时回退让弹性作业更慢 | 未度量；§5.7，T9 |
| R8 | SubJob 级打分的候选集合改变（NTA 并列加分） | §5.3；未能复现 |
| R9 | task-topology 只有 `AllocateFunc`，新旧路径事件数不同会改变落位 | 未测；T14 |
| R10 | 提名对候选顺序敏感 | 未修；§5.4，T13 |
| R11 | 上界剪枝跳过调度门控的移除（Alpha 特性）。现有的聚合过滤已有同类行为 | 记录在案 |
| R12 | 开关从配置删除后不会关闭；环境变量是隐藏入口 | §7 的产品化要求，T16、K9 |
| R13 | 额外开销：单例打分、失败原因字符串、上界的重复计算、决策记录无界 | §7 的产品化要求 |
| R14 | 可能的空指针与 NaN | §7 的产品化要求 |

子代理还核对了几处等价性，结论是与穷举路径一致：放置记账的顺序、worksheet 的继承与重新入队、`Statement.Merge` 的提交与丢弃顺序、dev-1.14 的 soft 域优先与候选森林。

子代理纠正了协调者简报里的两处错误：上游的候选顺序是按名字排序的，随机只发生在选优环节；dev-1.14 的 soft 作业也走这条路径。两处都已在本文改正。

### 9.4 方案分析第二轮

同一个子代理对本提案成稿和验证计划做了评估，完整内容在 `subagents/proposal-analysis.md`（含第一轮原文）。只读，未运行测试。

- 结论：方向可以批准；提案文本需要先更正。以排序验证为主干、资源上界只做剪枝、行为变更各项单独审批，这些判断它仍然同意。
- 它核对了 §3.1、§3.3、§3.4、§6.1、§6.2、§6.4、§6.7、§6.8 的数字与 `evidence/` 日志相符，两份补丁与提案描述相符。
- 它要求的更正及处置：

| 更正 | 处置 |
| --- | --- |
| §3.5：归档日志里 dev-1.14 的节点级原因与文中不同 | 两种都会出现。补了 20 次重复的统计并归档 |
| §3.6："每格 20 次"无法从归档复现；"重建 CycleState"的说法不准确 | 归档了 20 次重复的日志；改写了原因，范围限定为待分配的 claim |
| §1：对照组不是现行路径；"与 R 无关""结果确定"缺前提；限制 1、2 说过头 | 已改 |
| §5.1：流程与原型不一致（上界在排序之后才算，且只在 SubJob 级） | 流程按原型改写 |
| §5.2、§5.4："Job 级分数等于单例分"有例外；"不回放"只对无 SubGroup 作业成立；提名是行为变更 | 已改；提名列为 S6e |
| §5.3：触发条件不全 | 补了第二类和"分数进入 Job 级求和" |
| §6.6：补记未写 | 已写，如实报告 dev-1.14 的一次失败和重复运行的结果 |
| §7：资源上界不是"不改语义"，且只在排序路径内生效；S2 另两项没有原型；S1、S3、S5 的行为变化写少了 | 上界单列为 S4；S2 标明无原型；表里补全 |
| §8：T4、T5、T6、T11 不能证明其声称的内容；缺若干单测与 Kind 场景 | 改写并补充（T4a/T4b、T17–T23、K10–K13） |

- 留到实施阶段的措辞问题：§5.5"更紧"的说法、§6.5 的补充说明、§10 对 minResource 预过滤的表述。这三处也已一并改掉。

## 10. 未验证的风险与缺口

| 项 | 状态 |
| --- | --- |
| Kind 验证 | 未做。本阶段只有单测级证据。 |
| VolumeBinding 在回放时的行为 | 读码推断，未复现。K6 用来确认。 |
| NTA 并列加分造成的差异 | 读码推断，未复现（§5.3）。 |
| 随机测试没有覆盖的组合 | 部分运行的 SubGroup 作业；Releasing / Pipelined 的资源；`PodGroup.Spec.MinResources`；DRA、PVC、设备共享；上游的拒绝缓存与提名；dev-1.14 的候选森林与 SubGroup 亲和（这两项只由现有单测覆盖）。 |
| Job 级剪枝口径与 SubJob 级不同时，父域的现行分数可能是子域的分数 | 方案分析子代理指出，未测。 |
| 节点抽样与轮转游标 | 域内节点超过 100 个时启用。两条路径试放次数不同，游标位置不同，域内选到的节点可能不同。测试避开了大域。 |
| NTA 装箱分按 map 顺序做浮点累加 | 三种以上加权资源时，数学上并列的候选可能差一个最小浮点单位。未复现。 |
| 第三方 `HyperNodeOrderFn` 依赖试放副作用或候选集合 | 无法枚举。 |
| 拒绝缓存的三处缺口、提名顺序、失败消息归属 | 原型未实现，见 §5.4、§5.6。 |
| 上游现有的 minResource 预过滤是否同样让拒绝缓存丢失唤醒线索 | 方案分析子代理读码确认它不记拒绝（`FilterGradientsByMinResource` 只写统计）；是否实际漏唤醒未测。 |
| 排序验证后仍然回放的路径 | SubGroup 作业的 Job 级、拒绝缓存回退的层。DRA 缺陷在这些路径上未修。 |
| 资源上界公式里 `InitResreq` 与 `Resreq` 不同的分支 | 两条基线上两者恒等，没有测试输入覆盖。 |
| dev-1.14 没有节点偏好项和 SubGroup 前 K 个的原型 | 只在上游验证。 |
| 生产上成功路径与失败路径的比例 | 未知，决定实际收益。 |

## 11. 需要人决策的问题

1. **先做哪条基线。** 上游 master，还是 dev-1.14。dev-1.14 多出候选森林和 soft 域优先两条路径。
2. **并列键。** 提案建议哈希；名称更容易复述，但会偏向名字靠前的域和节点。
3. **等价的标准。** 要求与现行路径严格一致，还是接受"落在现行允许的集合内，外加成文的差异"。NTA 并列加分属于后者。
4. **SubGroup 作业的 Job 级。** 保持穷举、验证前 K 个（K 取几），还是另立一个试放前可得的 Job 级分数。
5. **节点偏好是否进入排序**，默认权重多少。
6. **候选之间是否 Ready 优先于 Pipelined；含提名域的候选是否排最前。** 现行只看分数，走提名的候选记 0 分。
7. **拒绝缓存在排序路径下的处理。** 写不可缓存标记，还是补评估剩余候选。
8. **现存缺陷的处置。** DRA 回放失败、试放写指标、dev-1.14 的设备 PATCH、task-topology 不可逆，是在本任务内修，还是分别报告。向上游报告需要你明确授权，我可以先起草。
9. **联合可行性。** 是否需要"最受限的 SubGroup 先放"这类不回溯的改进，还是等有证据再议。（第二轮已有证据，本问题由 §15.12 的问题 11–13 取代。）
10. **开关默认值与旧路径的移除计划；性能验收门槛。**

## 12. 复现方法与清理

```bash
# 在 volcano 仓库里建临时 worktree
git worktree add --detach /tmp/vc-probe-master d423e427c
git worktree add --detach /tmp/vc-probe-dev114 7947e8756

# 基线探测（未修改的代码）
probes/run_probe.sh /tmp/vc-probe-master baseline-dra -run 'TestProbeP' -v
probes/run_probe.sh /tmp/vc-probe-dev114 baseline-dra -run 'TestProbeP' -v

# 应用原型后运行原型探测
git -C /tmp/vc-probe-master apply probes/prototype-upstream-master-d423e427c.patch
probes/run_probe.sh /tmp/vc-probe-master baseline-dra,prototype,prototype-dra,prototype-ext -run 'TestProto' -v
probes/run_probe.sh /tmp/vc-probe-master baseline-dra,prototype,prototype-dra,prototype-ext \
  -run '^$' -bench BenchmarkProtoAllocate -benchtime=5x
git -C /tmp/vc-probe-dev114 apply probes/prototype-dev-1.14-7947e8756.patch
probes/run_probe.sh /tmp/vc-probe-dev114 baseline-dra,prototype,prototype-dra -run 'TestProto' -v

# 现有单测强制走新路径
VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 go test ./pkg/scheduler/... -count=1

# 第二轮：历史缺陷（未修改的代码）
probes/run_probe.sh /tmp/vc-probe-master history -run 'TestProbeHB|TestProbeHC' -v
probes/run_probe.sh /tmp/vc-probe-dev114 history -run 'TestProbeHB|TestProbeHC' -v

# 最终原型（第三轮补丁，已包含前两轮），应用到未修改的基线上
git -C /tmp/vc-probe-master apply probes/prototype-round3-upstream-master-d423e427c.patch
probes/run_probe.sh /tmp/vc-probe-master history,prototype,baseline-dra,prototype-dra,prototype-ext,prototype2,prototype2-ext,prototype3,prototype3-ext \
  -run 'TestProbe|TestProto' -v -timeout 60m
git -C /tmp/vc-probe-dev114 apply probes/prototype-round3-dev-1.14-7947e8756.patch
probes/run_probe.sh /tmp/vc-probe-dev114 history,prototype,baseline-dra,prototype-dra,prototype2,prototype2-dev114,prototype3 \
  -run 'TestProbe|TestProto' -v -timeout 120m

# 现有单测在全部开关下
VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1 VC_PROBE_SCOPE_UNION=1 \
VC_PROBE_REPAIR_BUDGET=4 VC_PROBE_REPAIR_ORDER=reserve go test ./pkg/scheduler/... -count=1
```

`probes/` 的内容：

| 目录 | 内容 | 需要原型 | 适用基线 |
| --- | --- | --- | --- |
| `common/` | 计数插件、拓扑构造、P1–P5 | 否 | 两条 |
| `baseline-dra/` | P6 | 否 | 两条 |
| `prototype/` | Q1–Q4、Q6、Q10、Q11、Q2、Q2b | 是 | 两条 |
| `prototype-dra/` | Q8 | 是 | 两条 |
| `prototype-ext/` | Q5、Q7、基准 | 是 | 仅上游 |
| `history/` | HB（反亲和后需要多个域的变体）、HC（SubGroup 互相挡路） | 否 | 两条 |
| `prototype2/` | R1–R3；独立合法性检查 | 是（第二轮补丁） | 两条 |
| `prototype2-ext/` | R4–R6；暴力求解器 | 是（第二轮补丁） | 仅上游 |
| `prototype2-dev114/` | R1f、R3f（森林优先） | 是（第二轮补丁） | 仅 dev-1.14 |
| `prototype3/` | RT1–RT3：评审发现的回归用例（并列轮次、重试后的失败信息、弹性 gang 的落位记录） | 是（第三轮补丁） | 两条 |
| `prototype3-ext/` | RK1–RK4：排序依据（首个候选通过率、同层顺序的对比、SubGroup 作业 Job 级排序） | 是（第三轮补丁） | 仅上游 |

`evidence/` 的内容：

| 文件 | 内容 |
| --- | --- |
| `baseline-*.log` | 未修改代码上的 P1–P6 |
| `p5-failure-reason-20-runs.txt`、`p6-dra-replay-20-runs.txt` | P5、P6 各重复 20 次的统计 |
| `prototype-*.log` | 原型上的 Q 系列 |
| `benchmark-upstream-master-d423e427c.log` | 基准 |
| `suite-*.txt` | 全量单测各模式的包级结果 |
| `dev-1.14-pvc-flake-comparison.txt` | dev-1.14 不稳定用例在两种模式下的重复运行 |
| `round2/*-baseline-history.log` | 未修改代码上的 HB、HC |
| `round2/dev114-baseline-forest-variation.txt` | 未修改的 dev-1.14 上同一场景重复 6 次的落位 |
| `round2/upstream-prototype-all-probes.log` | 上游第二轮原型上的全部探测（P、Q、HB、HC、R1–R6） |
| `round2/upstream-prototype-r1-r2-trace.log` | R1、R2 与用户场景的决策记录 |
| `round2/dev114-prototype-*.log` | dev-1.14 第二轮原型上的 R1–R3、森林优先 |
| `round2/*-suite-*.log` | 全量单测在各开关组合下的输出 |
| `round2/section15-draft-for-review.md` | 交给第二轮评审子代理的 §15 草稿 |
| `round3/*-prototype-all-probes.log` | 最终原型上的全部探测。`DESIGN.md` 的数字以此为准 |
| `round3/*-suite-*.log` | 全量单测在最终原型各开关组合下的输出 |
| `round3/upstream-prototype-reviewer-probes-rerun.log` | 两个评审子代理自己的探测在最终原型上的重跑 |

清理：见 §14。

## 13. Commit 记录

没有向 `volcano/` 提交任何改动实现代码的 commit。实施获批后，分支按 `feat/004-topology-rank-verify-<baseline>` 命名，分别从上述两个基线提交拉出。

第三轮按用户要求把方案作为独立分支推送到远端。分支只含文档和配套材料：

| 项 | 值 |
| --- | --- |
| 远端 | `origin` = `https://github.com/VanderChen/volcano.git`（fork）。没有推送到 `upstream`（`volcano-sh/volcano`），没有创建 issue、PR 或评论 |
| 分支 | `design/004-topology-filter-rank-verify` |
| 基线 | 上游 `master` @ `d423e427c847d37271701bf44276156a97ee0346` |
| 内容 | `docs/design/topology-filter-rank-verify/README.md`，即本目录的 `DESIGN.md`；`docs/design/topology-filter-rank-verify/testdata/`，即本目录其余内容的快照（`DESCRIPTION.md`、本文件、`probes/`、`evidence/`、`subagents/`） |
| Commit | `97409ceae2eff4c4d6055143d55d57aa487e2ecd`：设计文档与配套材料。分支上随后的 commit 只同步本文件里的这条哈希和清理记录，不改动设计文档 |
| 对实现代码的改动 | 无。分支相对基线只新增 `docs/design/topology-filter-rank-verify/` 下的文件 |
| 推送前的检查 | `go list ./...` 不包含该目录（`testdata/` 被 Go 工具链忽略，探测测试不会被编译）；对快照扫描了令牌、私钥、邮箱、IP 和本机会话路径，评审报告里两处本机会话路径已改成材料目录内的相对路径；`*.log` 被仓库的 `.gitignore` 忽略，日志用 `git add -f` 加入 |

**第二次推送（2026-11-12，第五轮之后）。** 用户要求"请推送至远端"。推送前向用户确认范围：fork 是公开仓库，第四轮的 `THEORY.md` 此前因匿名评审的顾虑没有推送（`THEORY.md` §11.5）。用户选择全部同步。

| 项 | 值 |
| --- | --- |
| 远端与分支 | 同上：`origin` 的 `design/004-topology-filter-rank-verify`。普通推送，没有强制推送。没有推送到 `upstream`，没有创建 issue、PR 或评论 |
| 起点 | 分支原来的顶端 `1356ba2d7` |
| 内容 | `README.md` 更新为当前的 `DESIGN.md`（新增 §4.7、§4.8 及相关修改）；`testdata/` 更新为本目录其余内容的快照，新增第四轮的 `THEORY.md`、`theory/`、`probes/theory/`、`evidence/round4/`、三份第四轮报告，和第五轮的原型补丁、探测、`evidence/round5/`、三份第五轮报告 |
| Commit | `988af02adf7d72c8638fabb79163414bbccc6aea`：设计文档与配套材料。随后的一个 commit 只把这条哈希同步进本文件 |
| 对实现代码的改动 | 无。分支相对基线仍然只新增 `docs/design/topology-filter-rank-verify/` 下的文件 |
| 推送前的检查 | 与第一次相同：`go list ./...` 不包含该目录；对快照扫描了令牌、私钥、邮箱、IP 和本机会话路径；`*.log` 用 `git add -f` 加入。结果见下 |

检查结果：`go list ./...` 列出 279 个包，没有一个在该目录下。对暂存的约 8700 行新增内容扫描了令牌与私钥、口令类关键字、邮箱、IPv4 地址、`/root/`、`/home/`、会话目录和工具输出路径，都没有命中；出现的 `/tmp/` 路径都是临时 worktree 的名字。暂存的 32 个文件都在 `docs/design/topology-filter-rank-verify/` 之下：新增 29 个，修改 3 个（`README.md`、`testdata/DESCRIPTION.md`、`testdata/PROPOSAL_COMMIT.md`），没有删除。推送用的 worktree `/tmp/vc-design-push` 在推送完成后删除，主工作区没有动。

**第六轮（2026-11-14）没有推送。** 第六轮的修改只在本地的任务目录里。远端分支 `origin/design/004-topology-filter-rank-verify` 和本地的同名分支都还停在用户评审的 `703f6c836`。是否推送由用户决定（§19）。

**第七轮（2026-11-14）同样没有推送。** 最终方案 `final-design/README.md` 和第七轮的材料只在本地的任务目录里（§20）。推送与否、在设计分支里放到哪个目录，由用户决定。

**第八轮（2026-11-15）期间同样没有推送。** 第八轮改了 `final-design/README.md`、`THEORY.md`、`DESCRIPTION.md`、本文件，新增了第八轮的探测、原型补丁、日志和子代理报告（§21）。

**第三次推送（2026-11-15，第八轮结束后）。** 第八轮结束时向用户确认是否推送，用户选择提交并推送到原来的分支。第六、七、八轮的内容一并推送；上面"没有推送"的三段是各轮当时的状态。

| 项 | 值 |
| --- | --- |
| 远端与分支 | 同上：`origin` 的 `design/004-topology-filter-rank-verify`。普通推送，没有强制推送。没有推送到 `upstream`，没有创建 issue、PR 或评论 |
| 起点 | 分支原来的顶端 `703f6c836`，推送前 `git fetch` 确认远端没有新的 commit |
| 目录 | 新增 `docs/design/topology-filter-rank-verify/final-design/README.md`，即本目录的 `final-design/README.md`（最终方案）。`docs/design/topology-filter-rank-verify/README.md` 更新为当前的 `DESIGN.md`（工作稿，开头指向最终方案，相对链接在分支里有效）。`testdata/` 更新为本目录其余内容的快照，目录结构与本目录相同 |
| 内容 | 242 个文件，都在 `docs/design/topology-filter-rank-verify/` 之下：新增 232 个，修改 10 个，没有删除。修改的是 `README.md`、`testdata/` 下的 `DESCRIPTION.md`、`THEORY.md`、本文件、五个探测文件（`probes/common`、`history`、`prototype2`、`prototype3`、`relations-dev114`）和 `theory/experiments.py`。新增的是最终方案；第六、八轮的四份原型补丁；探测 `budget`、`nomination`、`nomination-proto`、`termination*` 和 `relations-dev114` 的第六到八轮文件；`evidence/round6`、`round7`、`round8` 的 38 份日志；`theory/termination.py`；第六、七、八轮的子代理报告和它们的草稿目录 |
| Commit | `3ce1508d38ab3188f9740dd4a943e8ef83a06b9a`：最终方案、工作稿和配套材料。随后的一个 commit 只把这条哈希同步进本文件 |
| 对实现代码的改动 | 无。分支相对基线仍然只新增 `docs/design/topology-filter-rank-verify/` 下的文件 |
| 推送前的检查 | 与前两次相同，结果见下 |

检查结果：`go list ./...` 列出 279 个包，没有一个在该目录下；`testdata/` 之外没有 Go 文件。对暂存的内容（新增约 45000 行）扫描了令牌与私钥、口令类关键字、邮箱、IPv4 地址、`/root/`、`/home/`、会话目录和工具输出路径：令牌、私钥、口令、邮箱、IPv4、`/home/`、会话目录和工具输出文件的路径都没有命中。`/root/` 命中 9 个新文件，都是本机的任务目录路径，推送前在本目录里改掉了：独立复核草稿里三份 diff 的文件头改成相对路径；四个子代理草稿目录里六份 `go test -overlay` 的映射文件（`overlay*.json`）把任务目录的绝对路径换成占位符 `<task-dir>`，使用时要换回实际路径。改完之后，新增和修改的文件里只有本文件含 `/root/`，是这里列出的扫描关键字。出现的 `/tmp/` 路径都是临时 worktree 和运行目录的名字。`*.log` 被仓库的 `.gitignore` 忽略，新增的 125 份日志用 `git add -f` 加入。推送用的临时 worktree `/tmp/vc-design-push` 在推送之后删除。

## 14. 清理记录

下面第一组是第一轮结束时的记录，原样保留。第二、三轮重新建过 worktree，最终状态见第二组。

第一轮：

- 四个临时 worktree（`/tmp/vc-probe-master`、`/tmp/vc-probe-master2`、`/tmp/vc-probe-dev114`、`/tmp/vc-probe-dev114-pristine`）已用 `git worktree remove --force` 删除并 `git worktree prune`。原型只保留在 `probes/` 的两份补丁里，补丁在未修改的两条基线上 `git apply --check` 通过。
- `/tmp` 下本次会话产生的文件已删除：profile、测试二进制、套件结果、编辑脚本、工具输出的临时文件。
- `volcano/` 仓库：工作区干净，当前分支仍是 `archive/topology-scheduling-refactor-20261105`@`b231f3ea0`，没有新增分支、commit 或 stash。唯一的变化是 `git fetch upstream master` 把远端跟踪引用 `upstream/master` 从 `689e01a2d` 更新到 `d423e427c`。
- 没有创建 Kind 集群，没有构建或加载镜像。
- Go 的模块缓存和构建缓存因编译上游 master 而增大，没有清理。
- 一处流程偏差：文档与补丁的批量文本替换用的是系统 `python3` 的内联脚本（只用标准库，没有安装任何包，没有改动全局环境），而工作区规定 Python 一律走 `uv`。最后一次编辑已改用 `uv run`。

第三轮结束时（2026-11-12）：

- 五个探测用的临时 worktree（`/tmp/vc-probe-master`、`-master2`、`-master3`、`-dev114`、`-dev114-pristine`）已删除并 `git worktree prune`。删除前核对过：两份最终补丁与对应原型 worktree 的 `git diff` 逐字节相同。
- 推送用的 worktree `/tmp/vc-design` 在推送完成后删除；本地分支 `design/004-topology-filter-rank-verify` 保留。
- `/tmp` 下本任务的编辑脚本、设计文档的分段草稿、套件重跑目录已删除。`/tmp` 里不属于本任务的文件没有动。会话目录里两个评审子代理的探测副本已删除，内容与 `subagents/review-*-round2/` 相同。
- `volcano/` 仓库：主工作区干净，仍在 `archive/topology-scheduling-refactor-20261105`@`b231f3ea0`。新增的只有上面那个本地分支和它在 `origin` 上的同名分支。
- 没有创建 Kind 集群，没有构建或加载镜像。Go 的缓存没有清理。
- 第二、三轮的 Python 脚本全部通过 `uv run --no-project python` 运行。

## 15. 第二轮修订：不让"能调度"变成"调度不了"，以及全局最优的取舍

日期：2026-11-11（第二轮）。本节是对 §1–§14 的修订。仍处于提案阶段，`volcano/` 没有改动。

> **本节是第二轮的草稿，原样保留。** 两个评审子代理评审的就是这一版（`evidence/round2/section15-draft-for-review.md`）。评审发现了若干问题，更正和处置在 §16，其中 §16.3 逐条列出本节被更正的表述。数字与结论以 §16 和 `DESIGN.md` 为准；本节的数字来自第二轮原型，日志在 `evidence/round2/`。

### 15.1 反馈与本轮结论

用户反馈（原话见 `DESCRIPTION.md`）：方向认可；要考虑全局最优的取舍，避免"本来能调度、现在调度不了"；并给出一个历史缺陷作参考（required PodGroup 反亲和排除 A 之后剩下 B、C，作业需要同时用 B 和 C，却只被分别放进 B 或 C 试）。

本轮结论分三条：

1. **第一轮的"排序 → 验证"不会新增"调度不了"。** 它只在已经验证通过的候选里提前停止，候选集合和验证方式都不变。本轮新增 2800 个带独立合法性检查的随机场景里，现行能调度的作业全部仍能调度，落位逐 Pod 相同（§15.5）。
2. **但现行搜索自己就漏解，照搬它等于把漏解固化。** 用户给的缺陷在上游 master 上仍然存在；dev-1.14 的"候选森林"只修了其中一部分，另有三个变体仍然漏解（§15.2）。用独立的暴力求解器对照：1200 个单作业场景里 982 个存在合法放置，现行搜索漏掉 39 个（§15.5）。
3. **修订后的方案把"可调度"排在"分数"前面，并补上两个通用机制。** "可用域"修掉用户报告的这一类；"失败后有限重试"修掉 SubGroup 之间互相挡路的那一类。两者都只在现行搜索找不到解时才改变结果，所以不影响今天能调度的作业。在上面的 1200 个场景里，漏解从 39 个降到 4 个；剩下 4 个属于第三类（同一个单元里任务大小不一的装箱），本提案不处理（§15.3）。

### 15.2 历史缺陷复现

拓扑与用户描述一致：三个 tier-2 域 A、B、C（探测里叫 `z0`、`z1`、`z2`），每个域下两个 tier-1 域，各一个 8 卡节点；`pg-myq-2` 运行在 A；目标 PodGroup 每个 Pod 请求 6 卡。探测用真实的 `group-topology-affinity` 插件，代码在 `probes/history/`，日志在 `evidence/round2/*-baseline-history.log`。

| 变体 | 是否存在合法放置 | 上游 master | dev-1.14 | 原型（两条基线） |
| --- | --- | --- | --- | --- |
| HB1 用户报告的场景：反亲和 tier 2 + prefill/decode 各两个单 Pod SubGroup（hard tier 1），4 个 Pod | 是 | **0/4** | 4/4 | 4/4 |
| HB2 反亲和 tier 2，没有 SubGroup 策略，4 个 Pod | 是 | **0/4** | **0/4** | 4/4 |
| HB3 作业 hard tier 3 + 反亲和 tier 2 + 同 HB1 的 SubGroup | 是 | **0/4** | **0/4** | 4/4 |
| HB4 作业 hard tier 3 + 反亲和 tier 2，没有 SubGroup 策略 | 是 | **0/4** | **0/4** | 4/4 |
| HB5 反亲和 tier 2 + 两个 2-Pod SubGroup（hard tier 2） | 是 | **0/4** | 4/4 | 4/4 |
| HB6 作业 soft tier 2 + 反亲和 tier 2 + 同 HB1 的 SubGroup | 是 | **0/4** | 4/4 | 4/4 |
| 对照：2 个 Pod，B 一个域就够 | 是 | 2/2 | 2/2 | 2/2 |
| 对照：没有反亲和 | 是 | 4/4 | 4/4 | 4/4 |
| 对照：作业 hard tier 2 + 反亲和，4 个 Pod 必须跨两个 tier-2 域 | 否 | 0/4 | 0/4 | 0/4 |
| 对照：反亲和，5 个 Pod，A 之外只有 4 个节点 | 否 | 0/5 | 0/5 | 0/5 |

- 上游 HB1 的状态文本与用户报告一致：`Pending: 2 Schedulable, 2 Unschedulable`。
- dev-1.14 的候选森林只在"有 required 反亲和且作业没有 hard 拓扑"时启用（归档 issue 018 写明是有意收窄）。HB3、HB4 不满足条件。HB2 满足条件，但森林只保留允许域之内的候选，没有 SubGroup 策略的作业需要的"B 与 C 合起来"不在其中。
- 森林还有两个副作用（未修改的 dev-1.14，`evidence/round2/dev114-baseline-forest-variation.txt`）：对照"B 一个域就够"重复 6 次，5 次把两个 Pod 分到了 B 和 C，共出现 4 种不同的落位。森林把 B∪C 当成一个整体，其中的并列又是随机的。

第二个历史缺陷（归档 issue 017，SubGroup 互相挡路）：机架 a 只剩 1 个 CPU，机架 b 空闲；SubJob "flexible" 两个机架都能放，SubJob "pinned" 只能放 a。两条基线上，flexible 先放时占掉 a 的最后一个 CPU，作业 0/2；pinned 先放时 2/2。

### 15.3 漏解从哪里来

把一次作业放置里的决定逐层列出来，标明哪些是精确的、哪些是贪心的：

| 决定 | 现行 | 是否漏解 | 修订后 |
| --- | --- | --- | --- |
| 哪些域是候选 | 各插件返回的 HyperNode 名字求交集 | **A 类**：被部分排除的父域整个丢掉，所以"B 和 C 一起用"从来不在候选里 | 候选 = 容器 ∩ 可用域（§15.4.2） |
| 同一层的候选里选哪个 | 全部试放，取分数最高 | 否 | 排序后依次验证，第一个通过的就是分数最高的可行候选，结果相同 |
| 一个容器里 SubJob 的先后 | 固定顺序，前面的放下后不再改 | **B 类**：前面的 SubJob 占掉后面的 SubJob 唯一能用的位置 | 正常路径不变；找不到解时把被挡住的 SubJob 提前重试，次数有上限（§15.4.4） |
| 每个 SubJob 自己选哪个域 | 最低层、分数最高 | 理论上会（它不回头换第二选择） | 不变。2200 个对照场景里没有出现只靠换域才能解的例子（§15.5） |
| 一个域里任务放哪个节点 | 按任务顺序逐个取分数最高的节点 | **C 类**：任务大小不一时，小任务先占了大任务唯一能用的节点 | 不变，不在本提案范围（§15.11） |
| 多个作业之间 | 按队列与作业顺序依次放 | 不追求跨作业最优 | 不变 |

A 类的根因和用户的分析一致：`[B, C]` 被解释成"两个各自要装下整个作业的容器"，而 required 反亲和的含义是"B、C 都是允许使用的域"。从这个根因可以直接推出 HB2–HB4 也会失败，探测证实了这一点，说明按场景打补丁覆盖不全。

### 15.4 设计修订

#### 15.4.1 目标的先后

对正在放置的这一个作业，按下面的顺序比较两个结果，前一项相同才看后一项：

1. 硬约束合法。
2. 能调度。
3. 所在的层更窄（对声明了拓扑意图的层）。
4. 分数更高。
5. 搜索成本更低。

第一轮的提前停止只发生在第 4 项内部（同层、已验证通过的候选之间），不会为了第 5 项牺牲第 2 项。本轮增加的两个机制都服务于第 2 项，并且只在现行搜索的第 2 项结果为"否"时介入。

#### 15.4.2 约束分两类：容器与可用域

| 类别 | 含义 | 例子 | 对搜索的作用 |
| --- | --- | --- | --- |
| 容器 | 这个单元必须整体落在某一个域里 | hard 网络拓扑的 `highestTierAllowed`；required SubGroup 亲和；已有 Pod 所在的域 | 逐个枚举，是"或"的关系 |
| 可用域 | 这个单元只能用这些节点，不要求落在其中某一个域里 | required PodGroup 反亲和；dev-1.14 的 required SubGroup 反亲和（未做原型） | 只收窄可用节点，是"都可以用"的关系 |

组合规则：

- 候选 = 容器 ∩ 可用域。一个容器只要和可用域有交集就保留，验证时只能用交集里的节点。
- 容器列表仍由现有插件决定，层与层之间仍然由窄到宽。可用域只做收窄，不改变顺序。
- 可用域为空，或者容器与可用域没有交集，按不可调度处理并写明原因。

对用户的场景（上游原型的决策记录，`evidence/round2/upstream-prototype-r1-r2-trace.log`）：Job 级由窄到宽依次尝试 B、C 下的四个 tier-1 域（各只放得下 1 个 SubJob）、B 和 C（各放得下 2 个）、公共父域 ∩ {B, C}（四个都放下，分别在 B1、B2、C1、C2）。A 和 A 下面的域不在候选里。

插件合同：gradient 的返回值区分"容器列表"和"可用域"两种。原型为了改动小，在现有结果上加了一个 `Scope` 标记；正式实现建议用独立字段，让一个插件可以同时返回两者，并带上排除原因。没有声明可用域的插件，行为与现在完全相同。

调研结论（`subagents/community-research-round2.md`）：Kueue、KAI、Koordinator、Kubernetes 的 workload 调度、Slurm 都在节点或叶子层屏蔽被排除的部分，父域保留、容量变小；没有找到把"部分被排除的父域"整个丢掉的系统。Kueue #15787 是一个反例教训：父域的容量如果不扣掉被排除的部分，会选中一个下钻后为空的域。所以筛选和排序阶段的资源估计必须按"容器 ∩ 可用域"计算。

**这是一项需要单独批准的语义变更。** 上游设计文档 `docs/design/group-topology-affinity.md`（d423e427c）第 406 行写明："A coarser candidate spans multiple domains and is not a legal final candidate for a required term."（我核对过原文。）修订后的说法是：比比较层更粗的域本身不在可用域里，但它作为容器仍然合法，只是只能使用其下未被排除的部分。见 §15.12 问题 11。

#### 15.4.3 失败后有限重试

- 正常搜索不变。只有它在所有层都找不到解时才进入重试。
- 重试对象：正常搜索里出现过"已经放下一部分 SubJob，之后有 SubJob 放不下"的容器。这种容器记为"被挡住"。
- 重试方式：在同一个容器里把被挡住的 SubJob 提到最前面，其余顺序不变，重新试放整个作业。还有被挡住的就继续提前，直到出现重复的顺序。每次重试都是一次普通的 Job 级试放，用到的插件回调与现行试放相同，不需要插件提供新的撤销能力。重试成功时直接保留这次试放的 statement（`Statement.Merge`），不回放，因此不触发 §3.6 的 DRA 回放缺陷。
- 预算：每个作业每个会话最多 N 次重试。建议默认 4。
- 顺序：从最窄的层开始，但留 1 次给最宽的那个容器。最宽的容器包含其余容器，成功机会最大；先试窄的是为了层更窄。数据见 §15.5 的 R4、R5。
- 门槛（只对要求全部任务都放下的作业）：容器 ∩ 可用域的空闲资源总量小于待放任务的请求总量时跳过，不消耗预算。重试中如果被提前的 SubJob 在空容器里也放不下，立即放弃这个容器。
- 如实上报：预算用完时，记录"搜索未完成"和还没重试的容器数。不可调度消息不能写成"无解"。

这个做法对应 Squeaky Wheel Optimization（Joslin & Clements，1999）。调研没有找到别的调度器在失败后重排子单元重试；Kueue、KAI、Kubernetes 的 workload 调度都是首个失败即放弃当前候选。该方法不保证找到所有解，所以预算和"搜索未完成"的上报是设计的一部分，不是可选项。

#### 15.4.4 可选项：换层之前先重试（降低层级）

现行搜索在某一层全部失败后直接去更宽的层。如果这一层有"被挡住"的容器，可以先在这一层重试，成功就不必去更宽的层。

- 效果：R4 里"所在层比必要的宽"的作业从 12 个降到 2 个，R5 里从 2 个降到 0 个。
- 代价：它会改变今天能调度的作业的落位（R4 里 17 个，R5 里 16 个），成功路径的任务试放次数增加 3.8%（R4）和 14%（R5）。
- 结论：这是行为变更，默认不包含，单独审批（§15.8 的 S9）。

#### 15.4.5 保证与边界

| 编号 | 保证 | 证据 | 边界 |
| --- | --- | --- | --- |
| G1 | 对单个作业、同样的会话状态：现行能调度的，修订后仍能调度，且落位相同 | R3、R4、R5 共 2800 个场景，丢失 0、落位变化 0（上游）；第一轮 Q2、Q2b 共 700 个 | 落位相同以"现行穷举 + 确定性并列"为参照。dev-1.14 上用可用域替换候选森林时落位会变，见 §15.6 |
| G2 | 重试成本有上限，且只发生在失败路径 | R4、R5 的任务试放次数 | 失败路径上大多数作业确实无解，重试对它们是纯开销 |
| G3 | 不把"没找到"说成"不存在" | 原型记录 `RepairBudgetExhausted` | 消息格式未定 |

G1 不延伸到会话级：一个作业新变成可调度后会占用资源，同一会话里排在后面的作业可能因此放不下。R6 量化了这一点：600 个会话、1496 个待调度作业，修订后多调度 28 个作业，没有任何一个会话的已调度作业数减少，有 6 个会话发生了"一个作业新调度成功、另一个作业落空"。按处理顺序推断，落空的作业一定排在某个新调度成功的作业之后，因为在第一个差异出现之前，每个作业看到的状态与现行相同；这一点没有逐例核对。

### 15.5 原型结果

原型补丁：`probes/prototype-round2-upstream-master-d423e427c.patch`、`probes/prototype-round2-dev-1.14-7947e8756.patch`（包含第一轮的内容）。全部开关默认关闭。日志在 `evidence/round2/`。以下都是单测级结果。

合法性与对照方法：

- 独立合法性检查：不调用调度器代码，直接按声明的约束检查落位（节点容量、nodeSelector、反亲和排除的域、SubGroup 同域、作业 hard 层）。
- 暴力求解器：不调用调度器代码，对小场景穷举，回答"是否存在合法放置"和"最窄能放在哪一层"。调度器放下了而求解器判无解的情况出现 0 次。

**R1、R2**：见 §15.2 表的最后一列，以及 017 的例子在预算 4 时 2/2。决策记录示例：

```text
usable region of c1/pg-myq: [z1 z2]
job c1/job in z0-r01: retry 1 with [c1/job/worker-1] first failed
job c1/job in z0: retry 2 with [c1/job/worker-1] first succeeded
```

**R3 单作业单调性**（600 个场景；约束组合随机：反亲和、作业 hard 层、两种 SubGroup 策略、nodeSelector）：

| 配置 | 上游：调度成功 | 新增 | 丢失 | 落位变化 | 非法 | dev-1.14：调度成功 | 新增 | 丢失 | 落位变化 |
| --- | --- | --- | --- | --- | --- | --- | --- | --- | --- |
| 现行 | 459 | — | — | — | 0 | 464 | — | — | — |
| 排序（第一轮） | 459 | 0 | 0 | 0 | 0 | 464 | 0 | 0 | 0 |
| 排序 + 可用域 | 467 | 8 | 0 | 0 | 0 | 467 | 3 | 0 | 26（替换森林）/ 0（森林优先） |
| 排序 + 可用域 + 重试(8) | 475 | 16 | 0 | 0 | 0 | 475 | 11 | 0 | 26 / 0 |

**R4 与求解器的差距**（上游；1200 个单作业场景，其中一半的无 SubGroup 作业任务大小不一；求解器判定 982 个可行，479 个带作业 hard 层）：

| 配置 | 调度成功 | 漏解（其中任务大小不一） | 层比必要的宽 | 对现行丢失 | 对现行落位变化 | 任务试放次数：现行能调度的场景 | 现行调度不了的场景 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 现行 | 943 | 39 (4) | 12 | — | — | 17900 | 6287 |
| 排序（第一轮） | 943 | 39 (4) | 12 | 0 | 0 | 13966 | 4675 |
| 排序 + 可用域 | 957 | 25 (4) | 12 | 0 | 0 | 13966 | 5301 |
| + 重试 1 次 | 970 | 12 (4) | 12 | 0 | 0 | 13966 | 5778 |
| + 重试 1 次，最宽优先 | 975 | 7 (4) | 12 | 0 | 0 | 13966 | 5938 |
| + 重试 2 次，留 1 次给最宽 | 976 | 6 (4) | 12 | 0 | 0 | 13966 | 6329 |
| + 重试 4 次 | 975 | 7 (4) | 12 | 0 | 0 | 13966 | 6973 |
| + 重试 8 次 | 978 | 4 (4) | 12 | 0 | 0 | 13966 | 8078 |
| + 重试 32 次 | 978 | 4 (4) | 12 | 0 | 0 | 13966 | 8500 |
| + 重试 8 次，换层之前先重试 | 978 | 4 (4) | 2 | 0 | 17 | 14492 | 8185 |

**R5 互相挡路的紧场景**（上游；1000 个场景，三种 SubGroup 策略争用同一批机架；求解器判定 410 个可行）：

| 配置 | 调度成功 | 漏解 | 层比必要的宽 | 对现行丢失 | 对现行落位变化 | 任务试放次数：现行能调度的场景 | 现行调度不了的场景 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 现行 | 390 | 20 | 2 | — | — | 23211 | 31959 |
| 排序（第一轮） | 390 | 20 | 2 | 0 | 0 | 13613 | 16790 |
| + 重试 1 次 | 401 | 9 | 2 | 0 | 0 | 13613 | 17978 |
| + 重试 2 次，留 1 次给最宽 | 407 | 3 | 2 | 0 | 0 | 13613 | 19171 |
| + 重试 4 次，留 1 次给最宽 | 409 | 1 | 2 | 0 | 0 | 13613 | 21063 |
| + 重试 8 次，留 1 次给最宽 | 409 | 1 | 2 | 0 | 0 | 13613 | 23665 |
| + 重试 64 次 | 410 | 0 | 2 | 0 | 0 | 13613 | 26628 |
| + 重试 8 次，换层之前先重试 | 409 | 1 | 0 | 0 | 16 | 15541 | 23527 |

读数：

- 现行搜索的漏解率是 4.0%（R4，39/982）和 4.9%（R5，20/410）。
- "可用域"单独解决 14 个（R4）。重试预算 4、留 1 次给最宽时，R5 只剩 1 个；预算 64 时为 0，说明这批场景里"只重排、不换域"够用。
- R4 最后剩下的 4 个全部是 C 类（任务大小不一），其中一个作业没有任何拓扑约束。这是 Volcano 逐任务贪心的通用限制。
- 成本：成功路径不变。失败路径上，预算 4 时任务试放次数比"排序"多 25%（R5），仍比现行穷举少 34%。
- 预算小的时候顺序很重要：预算 1 时最宽优先漏 7 个，最窄优先漏 12 个（R4）。

**R6 多作业会话**（上游；600 个会话，每个 2–3 个待调度作业，共 1496 个）：

| 配置 | 调度成功的作业 | Pod | 新增作业 | 落空作业 | 作业数变多的会话 | 变少的会话 | 一增一减的会话 |
| --- | --- | --- | --- | --- | --- | --- | --- |
| 现行 | 1049 | 4066 | — | — | — | — | — |
| 排序（第一轮） | 1049 | 4066 | 0 | 0 | 0 | 0 | 0 |
| 排序 + 可用域 | 1068 | 4156 | 19 | 0 | 19 | 0 | 0 |
| + 重试 4 次，留 1 次给最宽 | 1077 | 4200 | 34 | 6 | 28 | 0 | 6 |

**全量单测**（`go test ./pkg/scheduler/... -count=1`）：

| 基线 | 开关 | 结果 |
| --- | --- | --- |
| 上游 | 全关 | 58 个包通过 |
| 上游 | 可用域 + 重试 8 | 57 通过，1 失败：`TestNominationFastPathMatchesPluginGradients` |
| 上游 | 排序 + 上界 + 可用域 + 重试 8 | 同上，57 通过，1 失败 |
| dev-1.14 | 全关 | 46 个包通过 |
| dev-1.14 | 可用域 + 重试 8 | 46 个包通过 |
| dev-1.14 | 排序 + 上界 + 可用域 + 重试 8 | 46 个包通过 |
| dev-1.14 | 排序 + 上界 + 森林优先 + 重试 8 | 46 个包通过 |

上游那一个失败只由"可用域"开关引起（单开重试时该包通过），原因见 §15.6 第 1 项。dev-1.14 的森林单测用的是不声明可用域的假插件，所以不受影响。第一轮的全部探测（P1–P6、Q1–Q11）在第二轮原型上重跑通过（`evidence/round2/upstream-prototype-all-probes.log`）。

### 15.6 与其他插件和现有路径的关系

| 编号 | 接触点 | 现状 | 修订后的要求 | 原型状态 |
| --- | --- | --- | --- | --- |
| 1 | 上游的提名快速路径（`HyperNodeContainsNomination`、`HyperNodeCandidateFn`） | 另一份按名字求交集的候选合法性实现；单测断言它与完整 gradient 等价 | 提名合法 = 提名域落在某个容器里，并且它的节点都在可用域里。那条单测的参照需要改写，属于预期行为变更，需批准 | 未改。快速路径保持旧语义：不会接受被排除的域，但会拒绝"被部分排除的父域" |
| 2 | preempt、reclaim 用的 gradient（`PurposeEvict`） | 与 allocate 共用按名字求交集 | 也按"容器 ∩ 可用域"组合，否则跨 B、C 的放置只能在资源空闲时成立，抢占路径提名不出来 | 未改，只对 allocate 生效 |
| 3 | `FilterGradientsByMinResource` | 按 HyperNode 的全部节点求和 | 按"容器 ∩ 可用域"的节点求和；交集为空时明确失败（Kueue #15787 的教训） | 未改。现在是高估，不会误拒，但会多试放 |
| 4 | 资源上界剪枝（第一轮 S4） | — | 用可用域内的节点计算 | 已实现 |
| 5 | 作业的 `AllocatedHyperNode` 记录 | 记录选中的候选名 | 候选是被部分排除的父域时，记录实际落位的最近公共祖先（dev-1.14 的森林就是这么做的） | 未验证，原型记录的是容器名 |
| 6 | 事件回调与有状态插件 | 试放触发 Allocate，丢弃触发 Deallocate | 重试是普通试放，合同不变；成功时保留 statement，不回放 | 已实现 |
| 7 | 上游的不可调度作业缓存（Alpha） | 依赖拒绝记录决定何时重新调度 | 重试中的拒绝记录要并入；"预算用完"不能当作无解的证明。重试是确定的，同样的集群状态重跑结果相同，缓存仍然成立 | 拒绝记录已并入；与缓存的联动未测 |
| 8 | dev-1.14 的候选森林 | 只覆盖"有 required 反亲和且作业没有 hard 拓扑" | 两种做法，见下 | 两种都有原型 |
| 9 | dev-1.14 的 required SubGroup 反亲和 | 与反亲和一起按名字过滤 | 同属"可用域"一类，但它相对的是同一作业里已放下的同伴，随放置过程变化 | 未做原型 |
| 10 | predicates、nodeorder、binpack、DRA、deviceshare 等节点级插件 | 在候选域的节点列表上逐任务运行 | 不变。它们只是看到更少的节点 | 现有单测通过 |

第 8 项的两种做法（dev-1.14）：

| 做法 | 今天能调度的作业 | 机制数量 | 说明 |
| --- | --- | --- | --- |
| a. 森林优先，失败后才用可用域 | 落位不变（600 个场景里变化 0；34 个场景在森林失败后进入可用域搜索） | 两套 | HB2–HB4 修复；森林"把 Pod 分散到多个域、每次不同"的副作用保留 |
| b. 可用域替换森林 | 600 个场景里 26 个作业落位变化，都更集中；丢失 0 | 一套 | 逐层由窄到宽，B 够用就不会用到 C |

### 15.7 可解释性输出的补充

在 §5.6 的决策表之外，每个作业增加三类记录：

- 可用域：允许使用的最上层域，以及每个被排除的域和原因（哪个 PodGroup、哪一条 term、哪一层）。用户场景的预期文本大意是"可用域 B、C；A 被排除：`pg-myq-2` 占用，required PodGroup 反亲和，层 `volcano.sh/hyperinstance-group`"。
- 重试：在哪个容器、把哪些 SubJob 提前、结果如何。
- 搜索是否完成：预算用完时写明用了几次、还有几个被挡住的容器没有重试。

现行在这个缺陷上的输出是 `subJob ... 0/6 hyperNodes available`，看不出"B、C 各自装不下、合起来装得下"。

### 15.8 分期更新

接在 §7 的表后面。S7、S8 与第一轮的 S1–S5 相互独立，可以先做。

| 步骤 | 内容 | 相对现行的行为变化 | 开关 | 证据 |
| --- | --- | --- | --- | --- |
| S7 | 可用域：gradient 结果区分容器与可用域；框架按"容器 ∩ 可用域"组合；任务只看到可用域内的节点；minResource 预过滤与资源上界按交集计算；可用域记录 | **有**：现行漏解的作业变成可调度（上游 HB1–HB6；dev-1.14 HB2–HB4）。今天能调度的作业落位不变（上游）。需要改写上游设计文档第 406 行的表述 | 待定，默认值待定 | R1、R3、R4、R6 |
| S8 | 失败后有限重试；预算与顺序；重试记录；"搜索未完成"上报 | **有**：现行漏解的作业变成可调度。今天能调度的作业落位不变。失败路径成本上升，有上限 | 预算，0 表示关闭 | R2–R6 |
| S9 | 换层之前先重试 | **有**：今天能调度的作业可能落到更窄的层；成功路径成本上升 | 默认关 | R4、R5 |
| S10 | 提名快速路径与 `PurposeEvict` 对齐可用域语义 | **有**：抢占可以为跨域放置提名；一条现有单测的参照改写 | 随 S7 | 无原型 |
| S11 | dev-1.14：候选森林的去留（§15.6 第 8 项 a 或 b） | a 无；b **有** | — | R3（dev-1.14） |

S7–S11 每一项都需要对具体的新旧行为单独批准。

### 15.9 验证计划的补充

单测（接 §8 的编号）：

| 编号 | 断言 | 来源 |
| --- | --- | --- |
| T24 | HB1–HB6 与四个对照，在两条基线上：存在合法放置时全部放下，不存在时一个不放，没有 Pod 落进被排除的域 | R1 |
| T25 | 017 的例子：预算 0 时失败，预算大于 0 时成功，重试记录正确 | R2 |
| T26 | 单调性随机测试进仓库：现行能调度的，落位相同；每个落位通过独立合法性检查 | R3 |
| T27 | 与暴力求解器对照的随机测试：调度成功而求解器判无解为 0；漏解数作为回归指标记录 | R4、R5 |
| T28 | 多作业会话：没有会话的已调度作业数减少（作为观测指标，不作为硬断言） | R6 |
| T29 | 可用域为空、容器与可用域无交集：明确失败并带原因 | 新增 |
| T30 | 被部分排除的父域当选后，下一会话为同一作业追加 Pod：`AllocatedHyperNode` 正确，追加的 Pod 仍不进被排除的域 | §15.6 第 5 项 |
| T31 | 预算用完：记录"搜索未完成"；不可调度作业缓存打开时，资源释放后作业被唤醒 | §15.6 第 7 项 |
| T32 | 提名：提名域在可用域内被接受；含被排除节点的提名域被拒绝 | §15.6 第 1 项 |
| T33 | 抢占：需要跨 B、C 才能放下的作业，抢占路径能给出提名 | §15.6 第 2 项 |
| T34 | minResource 预过滤按交集求和：父域的空闲资源全在被排除的子域里时被过滤掉 | §15.6 第 3 项 |
| T35 | dev-1.14：required SubGroup 反亲和与 required 反亲和同时存在 | §15.6 第 9 项 |

Kind（接 §8 的编号；用户场景需要 6 个工作节点，卡用扩展资源模拟）：

| 编号 | 场景 | 观察 |
| --- | --- | --- |
| K14 | 用户报告的场景原样（HB1）：先在未修改的构建上复现 `Inqueue/Pending` 与 `2/4 tasks in gang unschedulable`，再在修改后的构建上验证 | 四个 Pod 落在 B、C 的四个节点；PodGroup 条件与事件里有可用域记录 |
| K15 | HB2、HB3、HB4 | 同上 |
| K16 | 对照：作业 hard tier 2 + 反亲和，需要跨两个 tier-2 域 | 保持 Pending，消息说明原因 |
| K17 | 017 的例子 | 预算 0 时 Pending，预算 4 时 Running；日志里有重试记录 |
| K18 | 可用域内的作业运行后扩容、调度器重启 | 新 Pod 不进被排除的域 |

### 15.10 子代理参与记录（第二轮）

第二轮的三个子代理（社区与产品调研、方案分析、客户行为与回归分析）的结论、发现和处置统一记录在 §16.2。

### 15.11 未验证的风险与缺口（第二轮新增）

| 项 | 状态 |
| --- | --- |
| Kind 验证 | 未做。 |
| C 类漏解（同一单元里任务大小不一） | 已量化（R4：982 个可行场景里 4 个），未处理。对没有拓扑约束的作业同样存在。 |
| "只重排、不换域"的重试在理论上不完备 | 本轮 2200 个对照场景里预算足够时没有剩余的 B 类漏解；不能据此断言生产负载上也没有。 |
| 随机场景的规模 | 不超过 20 个节点、12 个 Pod，受暴力求解器限制。大拓扑上预算是否够用未知。 |
| 提名快速路径、`PurposeEvict`、minResource 预过滤、`AllocatedHyperNode` 记录 | 原型未改（§15.6 第 1、2、3、5 项）。 |
| 不可调度作业缓存与重试、可用域的联动 | 未测。 |
| dev-1.14 的 required SubGroup 反亲和 | 未做原型。 |
| 多个作业互相带反亲和、同一会话内先后放置 | R6 特意避开了。 |
| 可用域过滤的开销 | 原型每次取节点列表都过滤一遍；正式实现需要按作业缓存。未测耗时。 |
| 换层之前先重试、最宽优先等顺序策略 | 只在上游原型上测过。 |
| 上游是否已有人报告过这个缺陷 | 调研用关键词检索没有找到；不能证明没有。 |

### 15.12 需要人决策的问题（第二轮新增，接 §11 的编号）

§11 的问题 9（联合可行性）由本节取代。

11. **required PodGroup 反亲和的语义。** 是否批准改成"只排除域；更粗的域作为容器仍然合法，只能使用未被排除的部分"。上游设计文档现在写的是相反的表述；dev-1.14 的候选森林已经对一部分情形这样做了。不批准的话，用户报告的缺陷只能继续按场景修补。
12. **失败后重试是否启用，默认预算多少。** 建议 4 次、留 1 次给最宽的容器。
13. **"换层之前先重试"是否要做。** 它能把更多作业放进更窄的层，但会改变今天能调度的作业的落位。
14. **dev-1.14 上候选森林的去留。** 森林优先（落位零变化，两套机制），还是用可用域替换（一套机制，更集中，约 5.6% 的森林类作业落位变化）。
15. **C 类漏解是否纳入本任务。** 它不是拓扑特有的问题。
16. **提名与抢占路径的对齐（S10）放在本次重构里，还是另开任务。**
17. **是否向上游报告这个缺陷。** 上游 master 上 HB1–HB6 全部可复现。需要你明确授权；我可以先起草 issue 内容供审阅。

## 16. 第三轮：评审发现的处置、排序依据、完整设计

日期：2026-11-12。仍处于提案阶段，`volcano/` 的实现代码没有改动。

### 16.1 用户要求（原话）

> 审视完成后，请形成完整的重构方案设计，讲清楚背景，设计目标，方案，以及为什么有效，进一步的关于局部最优/全局最优与调度效率的tradeoff可以从学术论文角度寻找支撑，但是不要为此引入不可直观理解的复杂算法，当前三阶段的方案我很喜欢，但是要讲清楚具体怎么排序，依据是什么

> 完成后，将完整方案记录为本地一个issues/feature，并把方案作为一个独立分支推送远端，不需要在社区提issues或者pr

本轮的交付物：

| 交付物 | 位置 |
| --- | --- |
| 完整设计文档 | 本目录 `DESIGN.md` |
| 设计分支 | `origin`（`VanderChen/volcano`）上的 `design/004-topology-filter-rank-verify`，见 §13 |
| 评审发现的处置 | §16.2、§16.3 |
| 最终原型与证据 | `probes/prototype-round3-*.patch`、`evidence/round3/` |

没有在上游创建 issue、PR 或评论。

### 16.2 子代理参与记录（第二、三轮）

按工作区规定，四个角色里有三个在提案阶段运行。独立代码评审在实施之后运行；本任务还没有实现代码，所以没有进行。

| 角色 | 轮次 | 范围 | 结论 | 报告 |
| --- | --- | --- | --- | --- |
| 社区与产品调研 | 2 | 排除类约束的组合方式；跨 workload 反亲和；子单元的顺序与重试；上游是否已知这个缺陷；失败后重试的先例 | 没有找到把"被部分排除的父域"整个丢掉的系统；没有系统在失败后重排子单元；上游没有找到讨论这个缺陷的 issue 或 PR（关键词检索，不能证明不存在） | `subagents/community-research-round2.md` |
| 方案分析 | 2 | 对 §15 草稿和第二轮原型的独立复核；自己写了探测并运行（上游） | G1 相对"现行 + 固定并列"成立，但这个参照不是现行的真实行为；重试有四个问题；若干数字偏乐观；约束分型的合同不完整 | `subagents/proposal-analysis-round2.md`，探测与日志在 `subagents/review-analyst-round2/` |
| 客户行为与回归分析 | 2 | S7–S11 在两条基线上的前后行为对比；自己写了探测并运行（dev-1.14 与上游的副本） | 没有发现硬约束被破坏；会话级"不影响今天能调度的作业"不成立；重试失败后的状态误报；dev-1.14 森林去留的两种做法的差异；成本问题 | `subagents/behavior-regression-analysis-round2.md`，探测与日志在 `subagents/review-behavior-round2/` |
| 社区与产品调研 | 3 | 协调者给出 21 条拟写入设计文档的论断，逐条对照一手来源核对，并寻找反面证据 | 多数论断有一手来源支持；10 条需要更正措辞；没有找到度量"逐候选贪心加窄层优先"距最优多远的论文；并列键用哈希没有文献依据 | `subagents/academic-research-round3.md` |
| 方案分析 | 3 | 对 `DESIGN.md` 定稿的事实核对：数字对日志、公式对源码、引用对调研报告、内部一致性 | 不建议原样发布：主要数字、评分公式、§4.1 的例子、参考文献的出处都核对无误，但有 11 处必须改，17 处表述偏强或超出引句。全部已处置，见下表 | `subagents/design-check-round3.md` |

方案分析（第二轮）的发现与处置：

| 编号 | 严重度 | 发现 | 处置 | 剩余风险 |
| --- | --- | --- | --- | --- |
| F1 | 阻断（针对 §15.1 第 1 条和 S1/S3 的上线顺序） | 固定的并列键把"几个周期内能调度"变成"永远调度不了"；现行的随机并列相当于跨周期的隐式重试 | 采纳。并列键带轮次（`DESIGN.md` §4.3.8、§8 的顺序约束）。原型加 `tieRound`，探测 RT1：带轮次后 16 个作业全部在 9 个周期内调度 | 轮次按作业维护没有做原型；生产上"分数精确并列加争用"的频率未知 |
| F2 | 重要 | "搜索未完成"只在预算用完时标记；域内任务大小不一的漏解不标记 | 采纳。`DESIGN.md` §4.6 第三条约束：不可调度消息写"没有找到"加覆盖范围，不写"不存在" | 消息格式未定 |
| F3 | 重要 | 重试失败后失败信息变差 | 采纳并修正原型：重试失败后恢复正常搜索的 `JobFitErrors`、`NodesFitErrors` 和任务的 `LastTransaction`。探测 RT2；评审自己的 A3、U1 重跑后三种预算下文本相同 | — |
| F4 | 重要 | 预算规则三处不自洽：早退也扣预算；节点集相同的容器各试一遍；预算不是每作业每周期 | 采纳并修正原型。评审的 A8 重跑：重复尝试 0 次 | — |
| F5 | 重要 | 标题数字和成本读数偏乐观 | 采纳。`DESIGN.md` 的数字取建议的默认预算；成本同时给两类场景；写明 39 个里有 14 个取决于新语义 | — |
| F6 | 重要 | 弹性 gang 重试成功后残留失败试放留下的 SubJob 记录 | 采纳并修正原型（`Recorder.ClearSubJobDecisions`）。探测 RT3；评审的 A2 重跑 3/3 | 下一周期由会话恢复逻辑纠正这一点只读了代码 |
| F7 | 一般 | "新增候选都在更宽的层"是 GTA 的性质，不是框架保证 | 采纳。写成对可用域提供方的要求（`DESIGN.md` §4.2.2），实施时加断言与单测 | 原型没有断言 |
| F8 | 重要（合同） | 可用域按 HyperNode 名字求交、只在 Job 级设一次，不够通用 | 采纳为设计要求：可用域是节点集合，按单元分层生效（`DESIGN.md` §4.2.2、§7） | **原型未改**，仍按名字、Job 级一次；打分回调仍收到未过滤的节点 |
| F9 | 一般 | 门槛和早退的可靠性边界 | 门槛已修正：需求按 `Resreq` 求和，节点的负空闲量按 0 计。早退的前提没有改 | SubJob 之间有正向依赖（required Pod 亲和）时早退会损失重试机会，不影响合法性；未测 |
| F10 | 一般 | 目标先后的表述 | 采纳。`DESIGN.md` §3.2 的表逐项写明精确、有界还是贪心 | — |
| F11 | 一般（正面） | 逐例核对了多作业会话里"落空的作业排在新调度成功的作业之后" | 记录 | — |
| F12 | 建议 | 合法性检查和求解器无误；生成器覆盖不全 | 采纳。评审更宽的随机测试（2000 + 593 个场景）在最终原型上重跑：丢失 0、落位变化 0、非法 0。实施时的随机测试采用更宽的生成器 | — |
| F13 | 建议 | 验证计划的缺项 | 采纳入 `DESIGN.md` §9 | — |

客户行为与回归分析（第二轮）的发现与处置：

| 编号 | 严重度 | 发现 | 处置 | 剩余风险 |
| --- | --- | --- | --- | --- |
| F1 | 阻断（重试默认开启前） | 重试失败后状态误报：无解的作业显示 `0/3 tasks in gang unschedulable … 3 Schedulable` | 采纳并修正原型（同上 F3）。评审的 U1 重跑：三种预算下条件文本相同 | "搜索未完成"还没有写进用户可见的字段 |
| F2 | 重要 | 可用域单独就会让今天能调度的作业落空：两个互相反亲和的作业 | 不改设计。写进 `DESIGN.md` §10.2 和 §10.3 的待决定事项 2，Kind 场景 K6 | 需要用户决定 |
| F3 | 重要（仅"替换森林"） | 弹性 gang 加反亲和加 SubGroup 的作业少放 Pod；根因是通用路径上现存的记录缺陷 | 记录。建议 dev-1.14 采用"森林优先"（`DESIGN.md` §7、§10.3 第 6 项） | 通用路径的缺陷没有修；上游是否也有没有查 |
| F4 | 重要 | 可用域使总量检查失效，无解的反亲和作业每个周期都试放 | 采纳并修正原型：总量检查按可用节点求和。探测 R1 断言无解作业的试放次数不增加 | — |
| F5 | 重要（上游） | 组合代码随 HyperNode 数平方增长 | 采纳并修正原型：上游用 `HyperNodeIndex`，dev-1.14 用父指针。评审的 U5 重跑：2022 个 HyperNode 时 Job 级 gradient 1.1 ms → 1.9 ms（修正前 24.9 ms） | 没有 1 万个 HyperNode 的基准 |
| F6 | 一般 | 按层重试与最后的重试共用预算时，小预算下少调度作业 | 记录于 `DESIGN.md` §4.5、§10.3 第 7 项。原型未改 | — |
| F7 | 一般 | 摘要把被部分排除的父域同时记为可用和被排除 | 采纳为设计要求（`DESIGN.md` §7）。原型未改 | — |
| F8 | 一般 | 重试的浪费、dev-1.14 缺"留 1 次"、预算口径 | 采纳并修正两条基线的原型 | — |
| F9 | 一般 | 回退与混跑 | 采纳。`DESIGN.md` §7、Kind 场景 K12 | — |
| F10 | 一般（仅"替换森林"） | 成功路径成本翻倍 | 记录于 `DESIGN.md` §10.3 第 6 项 | — |
| F11 | 一般 | dev-1.14 的全量单测对森林是空证据 | 采纳。`DESIGN.md` §5.6 注明 | 选"替换森林"时相关用例要改写 |
| F12 | 一般 | 提名单测失败的确切原因 | 采纳。`DESIGN.md` §7 | — |
| F13 | 一般 | 重试成功路径不记录拒绝 | 采纳入验证计划。原型未改 | 联动未测 |
| F14 | 建议 | 落位记录应是实际落位的最近公共祖先 | 采纳为设计要求（`DESIGN.md` §7）。原型未改 | — |
| F15 | 建议 | 协调者的日志过滤命令滤不掉 11 月的 klog 行 | 采纳，改用 `grep -v "^[IWE][0-9]"` | — |

方案分析（第三轮，对 `DESIGN.md` 的事实核对）的发现与处置。编号沿用报告：E 是必须改，S 是存疑。

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| E1 | 随机并列首周期成功数写成 4–14，保留的日志里是 4、7、12、13 | 改为 4–13 |
| E2 | PVC 用例"8 次失败 3 次"其实是整包 8 次失败 3 次，2 次确认是该用例 | 按证据改写 |
| E3 | §4.3.6 的"现行规则"一列实际是"Job 级穷举、子组级已排序"，不是未修改的代码；"成本差一个量级"只对基准成立 | 表改成三列，加上未修改代码的 83.8%、206190；随机作业流写成少 43%（对中间一列）和 60%（对未修改的代码）；§8 同步 |
| E4 | "五个同类系统都是首个子单元失败就放弃"超出调研结论 | 只对 Kueue、KAI、Kubernetes 这样说；Koordinator 写"只支持单个 gang"，Slurm 写"没有核实" |
| E5 | §2.3、§4.3.9 的两个随机分布取自第一轮基线日志，附录却说以 round3 为准 | 数字保留（它们来自未修改的代码），正文注明"每次运行不同"，附录 A、B 注明出处 |
| E6 | §1 说"只有三项改变可观察行为"，§8 列了更多 | 改为"三项改变约束语义或选域规则"，其余可见变化逐项列出 |
| E7 | "两个内置评分项都满足""唯一新要求"与 §4.3.4、§4.2.2 矛盾 | 写明并列加分是例外；"唯一"限定为对打分插件 |
| E8 | "2800 个场景"有重复：两组用同一个生成器 | 改为"2800 次场景运行，约 2200 个不同的场景" |
| E9 | §5.1 的前提 2 被写成事实，例外只列了两处 | 前提 2 写成假设；例外列四处（并列加分、SubGroup Job 级分数、节点抽样、每任务一份的插件状态）；另加前提 4 |
| E10 | "替换森林"的成功路径成本写成"约翻倍"，排序模式下实测是 2–4 倍 | 列出实测的 4→12、4→8、4→12、2→8，另注穷举模式约 2 倍 |
| E11 | 附录 A 说 `PROPOSAL_COMMIT.md` 含三轮记录，当时还没有 §16 | 本节即是 |
| S1、S3 | "选出的域相同"的前提不全；提前停止"不丢"依赖试放结果与顺序无关 | §5.1 补前提并注明比较范围；§5.3 表和 §10.2 的节点抽样一行注明 |
| S2 | 对可用域提供方的要求，措辞没有覆盖"高于比较层、节点全部可用"的域 | 改为"改用可用域之后新增的候选，必须都比按名字过滤时保留的候选更宽" |
| S4 | "恰好 14 个取决于新语义"应为"至少" | 已改，并注明靠重试找回的 21 个没有单独统计 |
| S5 | 6.6% 的分母含没有 SubGroup 策略的作业 | 拆成两组：混合场景 24/459；全部是 SubGroup 作业的争用场景 21/225（9.3%） |
| S6 | 提名快速路径的 80 处不一致里，只有 8 处是它更严 | 按行为分析 F12 改写 |
| S7 | 套件日志不记录开关，"retry-only"的文件名与表里的列对不上 | 上游的五种开关组合全部重跑，每份日志开头写明环境变量；`upstream-suite-retry-only.log` 由 `upstream-suite-ranked-retry.log` 取代。结果与之前相同。dev-1.14 没有重跑，文中注明开关组合见文件名 |
| S8 | PVC 用例"不经过本设计改动的路径"不准确 | 改为"不经过 HyperNode 路径；节点级并列键对它生效" |
| S9 | "成功路径上每个任务只触发一次 Allocate"无条件成立的说法偏强 | G5、§4.4、§5.5 统一为"胜者的每个任务" |
| S10 | §6.2 有七处超出调研报告的引句 | 逐条收窄：Medea 去掉"基数约束"；Philly 去掉排序的目的；"都放在时延不敏感的路径上"改为分别说 Firmament 和 Medea；KEP 改为"PodGroup 内的 Pod 按顺序处理"；FFD 写出完整的界并注明一维；先失败原则注明原文讲的是搜索开销；"就是最佳适应"改为"对应"，并注明是本文的类比 |
| S11 | 参考文献的完整题名和作者不在调研报告里 | 在参考文献开头说明：题名和作者是协调者按公开的书目信息补全的，调研子代理核对的是出处、年份、链接和结论。[SWO] 注明全文读自镜像。**没有让调研子代理重新核对题名**，这是剩余的缺口 |
| S12 | "四个位次都有先例"；"五个系统父域容量都变小" | 改为前三个位次有先例；KAI 的容量预估是高估，单独说明 |
| S13 | "最后一个候选域是最宽的" | 改为"通常是" |
| S14 | "第 1、2 键就是现行规则"只对上游成立；dev-1.14 对带 preferred SubGroup 条目的作业改了层序 | §4.3.1 注明，并写明本设计沿用 gradient 的层序、这条路径没有被探测覆盖 |
| S15 | 对森林和上游现行候选的描述不准确 | §7、§4.2.2 的表按实际改写 |
| S16 | §9.1 缺提供方的断言；评审探测的重跑范围没有写明；§10.2 没有列"可用域仍按域名" | 三处都已补上 |
| S17 | 八处零散的小问题 | 逐条改：K1 的观察项改为日志；"约 2 个百分点"改为 1.7；争用列注明配置；基准注明第一轮原型；装箱分的措辞；§4.6 的示例注明是原型输出并恢复原名；§3.2 加"对单个作业而言"；G1 注明没有理论上界 |

同一个子代理对修正后的稿子做了复核：28 项全部确认修正，结论是可以发布，另提出 7 项（R1–R7）。

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| R1 | 修正引入的矛盾："新增的候选更宽"推出"排在原有候选之后"，只在层序由窄到宽时成立；dev-1.14 对带 preferred SubGroup 条目的作业改了层序 | 要求改为"新增的候选在层序上排在全部原有候选之后"；把 dev-1.14 上"preferred SubGroup 条目 + required 反亲和 + Job 级硬拓扑"的组合列为已知的例外，写明"落位不变"对它不成立、未验证；§9.1 加对应用例 |
| R2 | 附录 A 说"取自别处的数字在附录 B 逐行注明"，但有三处没列 | 附录 B 加两行；§7 和 §10.1 注明数字来自第二轮评审、测的是第二轮原型 |
| R3 | 本文件 §13、§14 与现状不符；复核结果还没有归档 | §13、§14 在推送后更新；复核结果已追加到 `subagents/design-check-round3.md` |
| R4 | "约 2 倍"应为 1.4–2 倍 | 已改，并列出原数 |
| R5 | §9.1 的"有限个周期"需要具体上限 | 改为 12 个周期 |
| R6 | "碎片是排队的主要原因"超出引句 | 只保留 5–8 块 GPU 作业的 74.2% |
| R7 | 本文件 §16.5 对评审探测重跑范围的说法与 §16.7 不一致 | 已统一为"上游 allocate 包里的 16 个探测" |

报告"未能核对"一节里，协调者能补的有两项：两份最终补丁在干净的基线 worktree 上 `git apply --check` 通过（第三轮生成补丁时已验证）；套件日志的环境变量（见 S7）。其余各项仍然没有核对，其中 §8 的"约 31%"已在文中注明剖析文件没有保留。

### 16.3 §15 里被更正的表述

| §15 的表述 | 更正 |
| --- | --- |
| §15.1 第 1 条：第一轮的排序与验证不会新增"调度不了" | 只在同一个调度周期内成立。跨周期见 F1 |
| §15.1 第 3 条：漏解从 39 个降到 4 个 | 第二轮原型需要预算 8，建议的默认预算下是 5 个。修正预算规则之后，预算 4 即为 4 个 |
| §15.1 第 3 条、§15.4.5 的 G1："不影响今天能调度的作业" | 只对单个作业成立。同一个周期里，可用域单独就能让排在后面的作业落空 |
| §15.4.1：两个机制"只在现行搜索的结果为否时介入" | 可用域对所有带反亲和的作业都改变候选表；落位不变靠的是新增候选都在更宽的层 |
| §15.4.3："最宽的容器包含其余容器" | 它只是候选列表里最后一个，可用节点最多 |
| §15.4.3：预算"每个作业每个会话" | 第二轮原型按每次 `allocateForJob` 调用计；第三轮改为每作业每周期 |
| §15.4.4：换层之前先重试 | 与最后的重试共用预算时，预算 2、4 下反而少调度作业 |
| §15.4.5 的 G3 | "搜索未完成"只在预算用完时标记 |
| §15.5 读数：失败路径"仍比现行穷举少 34%" | 只对争用场景成立；混合场景比现行多 10% |
| §15.5：dev-1.14 "可用域 + 重试，46 个包通过" | 对森林不构成证据（F11） |
| §15.6 第 3 项：总量检查"是高估，不会误拒，但会多试放" | 后果比写的重（行为分析 F4）。第三轮原型已修正 |
| §15.6 第 8 项 b："都更集中；丢失 0" | 只在严格 gang 上测过（行为分析 F3） |
| §15.8："S7、S8 与 S1–S5 相互独立，可以先做" | 另有一条顺序约束：并列键必须从一开始就带轮次 |

### 16.4 第三轮的原型改动

两条基线都有，另有说明的除外。

1. 并列键带轮次（`tieRound`）。原型用一个全局值，由探测设置；正式实现按作业维护。第一次实现把轮次直接追加到 FNV 的输入里，结果两个候选的相对顺序在各轮之间几乎不变，16 个作业里仍有 4 个始终调度不了；改为用 64 位混合函数之后才成立。实施时要保留 RT1 这样的多周期用例。
2. 重试：可用节点相同的容器去重；被提前的 SubJob 在空容器里就放不下的尝试不计入预算；预算按每作业每次 `Execute` 计；失败后恢复 `JobFitErrors`、`NodesFitErrors`、`LastTransaction`；每次 Job 级试放前清掉该容器里上一次的 SubJob 记录；门槛按 `Resreq` 求和并把负的空闲量按 0 计。dev-1.14 补上"留 1 次给最宽的容器"。
3. 可用域：总量检查按可用节点再做一遍；祖先查找改为线性。
4. 仅供测试的同层顺序开关 `rankPolicy`（上游），用于探测 RK2。
5. 环境变量 `VC_PROBE_REPAIR_ORDER`。

没有改的地方：可用域仍按 HyperNode 名字表示、只在 Job 级设置一次；域分数仍按全部节点计算；落位记录仍是容器名；提名快速路径和 `PurposeEvict`；SubGroup 作业 Job 级排序后仍然重放。

### 16.5 第三轮的结果

完整的表在 `DESIGN.md` §4.3、§5、§6.3。这里只列出处和要点。日志：`evidence/round3/`。

| 内容 | 探测 | 要点 |
| --- | --- | --- |
| 排第一的候选直接通过的比例 | RK1 | 混合会话 95.2%，偏紧的作业流 87.7%；每次决策试放 1.06、1.20 次 |
| 同层候选先后的对比 | RK2 | 按分数 85.4% 的空闲容量；最空优先 71.2%；按名字 82.6%；伪随机 77.5%；事后从 25 种顺序里挑最好的 87.1% |
| SubGroup 作业 Job 级排序 | RK3、RK4 | 现行能调度的不丢；684 个里 45 个落位不同。200 个作业流：未修改的代码 83.8%、206190 次任务试放；Job 级穷举加子组级排序 83.6%、145876；Job 级排序 83.9%、83424 |
| 并列键的轮次 | RT1 | 不带轮次 8/16 始终调度不了；带轮次 16/16 在 9 个周期内 |
| 重试后的失败信息、弹性 gang 的记录 | RT2、RT3 | 与不开重试时相同；3/3 |
| 与暴力求解器的差距（最终原型） | R4、R5 | 982 个可行：现行漏 39，加可用域 25，再加预算 4 的重试 4。410 个可行：现行漏 20，预算 4 的重试 1，预算 64 为 0。丢失 0、落位变化 0 |
| 多作业会话 | R6 | 多调度 29 个作业；没有会话变少；7 个会话一增一减 |
| dev-1.14 | R1、R1f、R3、R3f | HB1–HB6 全部 4/4。森林优先：落位变化 0。替换森林：26 个作业落位变化，丢失 0 |

全量单测（`go test ./pkg/scheduler/... -count=1`，最终原型）：

| 基线 | 开关 | 结果 |
| --- | --- | --- |
| 上游 | 全关 | 58 个包通过 |
| 上游 | 排序 + 上界 | 58 个包通过 |
| 上游 | 排序 + 上界 + 重试 4 | 58 个包通过 |
| 上游 | 可用域 + 重试 4（Job 级每个候选都试放） | 57 通过，1 失败：`TestNominationFastPathMatchesPluginGradients` |
| 上游 | 排序 + 上界 + 可用域 + 重试 4 | 同上 |
| dev-1.14 | 全关 | 46 个包通过 |
| dev-1.14 | 排序 + 上界 | 45 通过，1 失败：`TestAllocateWithPVC/static_pv_matched_and_node_with_enough_resources`，该基线上已有的不稳定用例 |
| dev-1.14 | 排序 + 上界 + 森林优先 + 重试 4 | 46 个包通过 |
| dev-1.14 | 排序 + 上界 + 可用域（替换森林）+ 重试 4 | 46 个包通过 |

上游的五次运行在事实核对之后重跑过一遍，每份日志的开头记录了环境变量；dev-1.14 的四份日志没有记录，开关组合见文件名。

dev-1.14 的探测里 `TestProto2R3SingleJobMonotonic` 按设计失败：它断言落位不变，而"替换森林"会改变 26 个作业的落位。其余探测在两条基线上全部通过。

两个评审子代理放在上游 allocate 包里的 16 个探测在最终原型上重跑全部通过：`evidence/round3/upstream-prototype-reviewer-probes-rerun.log`。上游 group-topology-affinity 包里的提名探测和 dev-1.14 上的探测没有重跑。

### 16.6 验证状态

- 证据止于调度器单元测试。没有创建 Kind 集群，没有构建或加载镜像。
- 按工作区规定，改动代码的任务必须经过 Kind 验证才能标记为 DONE。本任务没有改动 `volcano/` 的实现代码，仍处于提案阶段，目录状态保持 `IP`。
- 实施需要你对 `DESIGN.md` §8 的步骤和 §10.3 的待决定事项逐项批准。

### 16.7 过程中的偏差

- 第三轮中有一次工具调用被中断，三个后台运行（上游全量单测、dev-1.14 全部探测、评审探测重跑）没有完成。恢复后核对了 worktree 状态并全部重跑，`evidence/round3/` 里的日志都来自重跑。
- 两个第二轮评审子代理报告它们的环境不允许写 `/tmp`。方案分析子代理改用 `go test -overlay` 注入探测；行为分析子代理把两个原型 worktree 复制成临时副本运行，副本曾短暂放在工作区根目录，已由它自己删除（我核对过工作区根目录）。它们的探测源码和日志已归档到 `subagents/review-*-round2/`。
- 行为分析子代理在 dev-1.14 上的探测、以及它放在 group-topology-affinity 包里的提名探测，没有在最终原型上重跑。
- `DESIGN.md` 的事实核对是在定稿之后做的。核对发现的 28 项问题修正之后，由同一个子代理复核了一遍，结果见 `subagents/design-check-round3.md` 的末尾。复核提出的 R1–R7 修正之后没有再复核。

## 17. 第四轮：数学模型、可证明的界、研究价值评估

日期：2026-11-12。仍处于提案阶段，`volcano/` 的实现代码没有改动，`DESIGN.md` 没有改动。

### 17.1 用户要求（原话）

> 好的，我不知道这样的从数学角度是否能完成相关的有界证明，可以补充一个相对完整的方案，以及可以看到这是一个有实际场景的，但是我不知道是否能成为一个research级别的成果

本轮的交付物：

| 交付物 | 位置 |
| --- | --- |
| 数学补充：模型、定理与证明、与真实调度器的差距、研究价值评估 | `THEORY.md` |
| 与 Volcano 代码无关的抽象模型和穷举实验 | `theory/model.py`、`theory/experiments.py` |
| 真实调度器上的性质测试（上游原型） | `probes/theory/zz_probe_theory_test.go` |
| 日志 | `evidence/round4/` |
| 子代理报告 | `subagents/theory-research-round4.md`、`subagents/proof-check-round4.md`、`subagents/model-fidelity-analysis-round4.md` |

（后续：2026-11-12 用户要求推送并确认包含本轮的材料，见 §13 的第二次推送。下面是当时的状态。）本轮的材料只在本地，没有推送。远端设计分支 `design/004-topology-filter-rank-verify` 仍停在 §13 记录的状态；它的 `README.md` 与本地 `DESIGN.md` 相同，`testdata/` 不含本轮新增和修改的文件（`THEORY.md`、`theory/`、`probes/theory/`、`evidence/round4/`、三份第四轮报告，以及 `DESCRIPTION.md` 和本文件的第四轮部分）。没有推送的原因见 `THEORY.md` §11.5：材料里有对研究价值的评估，公开之前应由用户决定。

### 17.2 子代理参与记录（第四轮）

三个角色在提案阶段运行。独立代码评审仍然不适用：没有实现代码。

| 角色 | 范围 | 结论 | 报告 |
| --- | --- | --- | --- |
| 社区与产品调研 | 核对拟引用的外部定理（在线装箱的上下界、固定箱数的接收模型、向量装箱、复杂性、嵌套处理集、虚拟集群嵌入、buddy 分配、实例最优、重排类启发式）；检索草稿定理是否已知；评估新颖性与定位 | 多数外部结论可用，四处需要更正；草稿定理里只有"重试收敛"没有找到现成结果；理论部分对理论会议太初等，可行的定位是"不变量 + 度量 + 修复"的系统工作 | `subagents/theory-research-round4.md` |
| 方案分析（证明复核） | 逐条核对定理 1–8 与命题 9；用自己写的穷举程序找反例；核对引用和数字 | 定理本身没有找到反例；5 处必须改，18 处表述偏强或假设没有写明 | `subagents/proof-check-round4.md` |
| 客户行为与回归分析（模型与代码对照） | 对照上游代码核对模型的每条假设；评估性质测试的说服力；对用户报告的场景能承诺什么 | 搜索骨架与模型一致；原型的重试是"整批"的，与初稿证明的"逐个"过程不同；差距表有一行写错、缺七类；性质测试里真正起检验作用的样本很少 | `subagents/model-fidelity-analysis-round4.md` |

调研的更正及处置：

| 更正 | 处置 |
| --- | --- |
| Worst Fit 在"最优能全收"的序列上不是"恰为 1/2"，论文给的是上界 1/(2 − 1/K) | 按原文写入定理 8(d) |
| "任何能放就放的确定性算法不优于 6/7"已被改进为低于 0.809；6/7 针对任意在线算法 | 采用 0.809 |
| "固定箱数强 NP 完全"只在箱数是输入时成立；常数个箱子是弱 NP 难 | 定理 7 分开写 |
| Bar-Noy 等的层级模型是线性的，不是树 | 不引用它 |
| 一般序列上所有能放就放的确定性算法都是 Θ(1/K)，这时 Worst Fit 好于 First Fit | 作为不利于设计的结论写入 §8.2 |

证明复核的发现及处置（编号沿用报告）：

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| E1 | 定理 2 的证明假设"现行流程返回第一个成功的候选"，而现行流程是全试取最高分、并列随机 | 定理 2 重述为两部分：(i) 可调度性与层，只需三条假设；(ii) 落位相同，另需"现行取的正是排序键第一名"，并列出三处已知例外 |
| E2 | 1.54278 的下界在固定的小容量下不成立（容量 2 时最满优先就是最优） | 从定理 8 里移出，单独一段说明它是渐近的、针对容量不限的经典模型 |
| E3 | 推论 7.1 没有限制试放之外的计算 | 改为"整个搜索过程是多项式时间"；"任何预算都有漏解"改为直接引用两个反例 |
| E4 | 推论 1.3 在分数有已知上界时不成立 | 加上"试放前得不到分数的任何上界"的前提 |
| E5 | §1.1 和 §5 对定理 4 的概括丢了"子组由窄到宽"的条件 | 两处补上；§5 说明只有一种层上限时不需要这个条件 |
| Q1 | M_h(C) 没说按什么取极大，按节点集取会重复计数 | 改为按树的祖先关系定义 |
| Q2 | 定理 5 的"不重复"用了确定性 | 换成复核给出的论证，不再需要确定性 |
| Q3 | 类别应按有效上限 min(h_i, τ(C)) 划分 | 已改 |
| Q4 | 预算的界只对有合法放置的单个容器成立 | §6.1 写明完整流程没有"多少次预算一定够"的保证 |
| Q5、Q6 | 定理 1 的隐含设定；推论 1.1 只在有胜者时是 k+1 | 写明 |
| Q7 | "指数增长"没有证明 | §1.1 单列一行，标为实验 |
| Q8 | "不存在又快又完备的搜索"缺"除非 P = NP" | 补上 |
| Q9 | 引用的"常数种大小多项式可解"针对容量相同的箱子 | 去掉该引用，改为动态规划的说法 |
| Q10 | 定理 8 的条件不全；机架容量不同时装箱分不等于 Best Fit | §8.1 和 §1.1 写全；§8.3 加一行 |
| Q11 | "至少接收 5/8"应为竞争比 | 已改 |
| Q12、Q13 | Kueue 引句的语境；Lozi 等的数字是"典型负载" | 补上 |
| Q14 | 向量装箱的下界针对确定性算法；一条文献标签与作者不符 | 已改；该条目注明作者名单没有核实 |
| Q15、Q16 | "层"只对带作业级硬拓扑的作业比较；"成立"应为"没有观察到违反"；"漏解来自容器读法"缺隔离配置 | §9.2 写明断言范围和分母；性质测试加了"只加排序、不开可用域"的配置 |
| Q17 | 差距表缺三项 | §10.1 补上 |
| Q18 | 随机规模写错；两处关于"哪些没有找到"的说法不一致 | 已改 |

模型与代码对照的发现及处置：

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| M1 | 原型的重试是整批的，与初稿证明的过程不同 | 定理 5、6 改为对两种做法都成立，证明重写；模型增加整批的实现，x2、x4 两种都跑 |
| M2 | 真实调度器上只断言了"预算 64 时无漏解"；关键样本只有 18 和 9 或 6 个 | §9.2 写明断言范围和样本数；增加偏紧的场景族，关键样本增至 81 和 53、24 个。定理 5 的次数上界仍然没有在真实调度器上断言 |
| M3 | 差距表里节点抽样一行与代码不符：抽样不会把放得下判成放不下 | 按读码结论改写，标明未测 |
| M4 | 差距表缺七类：正在释放的资源与预留、提名、部分运行的作业、不规则拓扑、不进容器搜索的作业、入队与配额等入口条件、gang 的配置 | §10.1 各加一行 |
| M5 | "现行的读法"只描述了上游；dev-1.14 是候选森林 | §2.2、§4 写明 |
| M6 | "在两条基线上找到真实的漏解"夸大：求解器差分只在上游跑过，且至少 14 个取决于新语义 | §11.2 改写 |
| S1–S9 | 模型描述的遗漏、差距表的措辞、报告场景所属的类、默认预算的说法、规模的说法 | 逐条采纳；另据第 8 题的回答新增 §10.2 "对用户报告的场景能承诺什么" |

证明复核子代理对重写后的稿子又核了一遍。结论：定理 5、6 的新陈述和新证明成立，对逐个和整批两种重试做法都对；定理 2 在所列假设下成立；数字与两份新日志一致。另提出 8 项（R1–R8），其中只有 R1 是实质问题。

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| R1 | 随机并列也出现在试放内部（子组选域、选节点），破坏的是定理 2 的假设 2；所以"现行能调度则新流程也能调度"的比较对象同样只能是"现行 + 固定并列" | §4 增加对假设 2 的说明，§1.1 和 §10.1 同步改；差额靠并列键的轮次在后续周期补回 |
| R2 | 定理 2 漏了"只跳过一定失败的候选"这条假设 | 加为假设 4 |
| R3 | §1.1 "依赖对插件的两条要求"没说清 | 改为"依赖 §4 的假设 1–4" |
| R4 | 定理 6 主证明里取时刻的一句按字面推不出"P 的成员排在最前" | 改为先取"此后只有 P 的成员被移动"的时刻，再取"此后 P 的每个成员又被移动过一次"的时刻 |
| R5 | "没有界"字面上不对：顺序重复即停，每个容器至多 m!−1 次 | 改为"没有实用的界" |
| R6 | 整批做法没写"没有可移动的子组时停止" | 补上 |
| R7 | "定理 4–6 假设任务规格相同"对定理 6 不对 | 改写 |
| R8 | 四处措辞：整批不比逐个多只在同质类的实验里成立；三个数字是逐个做法算的；推论 1.3 的"必须"；定理 2 证明里一句在最后一层不成立 | 逐条改 |

R1–R8 修正之后没有再复核。

### 17.3 本轮的过程

1. 先把设计形式化成一个抽象模型，列出可能成立的命题，再写与 Volcano 代码无关的模型和按定义穷举的求解器去找反例。
2. 单位类上的结论（定理 6）不是事先想到的：反例搜索的本意是找"重试失败"的例子，结果在全部可行实例上重试都成功，于是转而证明它。第一版证明用归纳，只覆盖逐个的做法；对照代码之后改成了不用归纳、同时覆盖两种做法的证明。
3. 模型里的重试起初没有实现设计的"资源门槛"，预算 4 时 4 个漏解只找回 1 个；加上门槛之后全部找回。这从侧面说明门槛对预算的有效使用是必要的。
4. 在真实调度器上写了性质测试，用第二轮的暴力求解器作裁判。原型补丁没有改动，仍是第三轮的版本。

### 17.4 结果摘要

详见 `THEORY.md` §9。

| 内容 | 结果 |
| --- | --- |
| 模型：定理 4 | 6000 个同质类实例，计数条件、由窄到宽的搜索与穷举求解器 0 不符；容器读法漏 36 个 |
| 模型：定理 5 | 283008 次运行，两种重试做法失败 0 次，超过上界 0 次 |
| 模型：定理 6 | 4 个子组以内穷举、8 个以内随机，两种做法失败 0 次；最大重试次数 1、3、7 |
| 模型：定理 7 的反例 | 子组大小不同时重试会循环；域内任务大小不同时逐任务贪心失败 |
| 真实调度器：普通组 | 1749 个可行场景。现行漏 18 个；可用域加由窄到宽的顺序漏 0 个，层最窄；顺序不对时不重试漏 9 或 6 个，预算 4 漏 2 个，预算 64 漏 0 个 |
| 真实调度器：偏紧组 | 1451 个可行场景。现行漏 81 个；可用域加由窄到宽的顺序漏 0 个；顺序不对时不重试漏 53 或 24 个，预算 4 漏 2 或 0 个，预算 64 漏 0 个 |
| 独立复核自己的检查 | 不规则的树、对手式选择、逐子组偏好下都没有找到反例 |

### 17.5 验证状态

- 证据是抽象模型上的穷举和调度器单元测试级的性质测试。没有创建 Kind 集群。
- 性质测试只在上游原型上运行，dev-1.14 没有。
- 任务状态保持 `IP`。

### 17.6 清理

- 本轮为性质测试重建的 worktree `/tmp/vc-theory-wt`（上游 d423e427c 加第三轮补丁）已删除并 `git worktree prune`。
- `/tmp` 下本轮的草稿、工作副本和工具输出文件已删除。`/tmp` 里不属于本任务的文件没有动。
- `volcano/` 仓库：主工作区干净，仍在 `archive/topology-scheduling-refactor-20261105`@`b231f3ea0`；没有新增分支或 commit。
- Python 全部通过 `uv run --no-project python` 运行，没有安装任何包。

## 18. 第五轮：单元之间的关系约束、权重联动

日期：2026-11-12。仍处于提案阶段，`volcano/` 的实现代码没有改动。

### 18.1 用户要求（原话）

> 有一个场景是需要在job或者subjob间建立联系，放入这个重构架构中判断是否满足这个场景，例如podgroup反亲和，subgroup亲和/反亲和

> 另外，在设计文档中补充说明，拓扑亲和插件是如何和其他plugin通过权重联动的

本轮的交付物：

| 交付物 | 位置 |
| --- | --- |
| 设计文档新增两节：关系约束、权重联动；其余各节的对应修改 | `DESIGN.md` §4.7、§4.8；§1、§4.3.1、§7、§8、§9、§10、附录 A–C |
| 关系约束的原型（dev-1.14，在第三轮补丁之上） | `probes/prototype-round5-dev-1.14-7947e8756.patch`；评审时的初版 `probes/prototype-round5-before-review-dev-1.14-7947e8756.patch` |
| 探测 | `probes/relations-dev114/`（RL0–RL6）、`probes/relations-dev114-baseline/`（RB1，未修改的构建）、`probes/relations-dev114-before-review/`（只用于初版补丁的声明文件）、`probes/weights/`（WT1、WT2） |
| 日志 | `evidence/round5/` |
| 子代理报告 | `subagents/relations-weights-research-round5.md`、`subagents/design-check-round5.md`、`subagents/behavior-regression-analysis-round5.md` |

（后续：2026-11-12 用户要求推送，见 §13 的第二次推送。下面是当时的状态。）本轮的材料只在本地，没有推送。远端设计分支 `design/004-topology-filter-rank-verify` 仍停在 §13 记录的状态，它的 `README.md` 是第三轮的 `DESIGN.md`，不含 §4.7、§4.8。

### 18.2 结论

1. **架构能容纳这类约束，不需要新的阶段。** required 排除（PodGroup 反亲和、SubGroup 反亲和）是"可用域"，作用域从作业下沉到子组；required 共放（SubGroup 亲和）在对端已落位时是"容器"，对端未落位时是多嵌套一层的"复合单元"；preferred 是排序第 2 键里的评分项。
2. **现有实现（dev-1.14）有三处与这个分型不符**，都用手工场景在未修改的构建上复现：required SubGroup 反亲和被当成容器；先放的子组占掉同伴唯一能用的域；亲和组由第一个成员定域。
3. **需要补四件事**：子组级的可用域；亲和组按整组需求选域；排序键"能复用就不新开"；带这类约束的作业先按没有这些机制的流程搜索、失败才放宽。四件都有原型，其中亲和组只做了按资源总量筛选；第四件保证原来能调度的作业落位不变。复合单元的七条定义里有四条没有做原型。
4. **权重联动发生在两处**：域一级只有两个拓扑插件相加，`总分 = 100 × w_nta × b + 100 × w_gta × g`；节点一级是 nodeorder、binpack 与 network-topology-aware 的节点分相加。层的先后、筛选、并列键都不受权重影响。重构的步骤 2–5、7 不改变权重的含义，另有四处会改变，单列在 §4.8.4。

### 18.3 子代理参与记录（第五轮）

三个角色在提案阶段运行。独立代码评审仍然不适用：没有实现代码。原型和探测由协调者编写，两个评审子代理读过原型补丁。

| 角色 | 范围 | 结论 | 报告 |
| --- | --- | --- | --- |
| 社区与产品调研 | Kueue、LeaderWorkerSet、KAI、Grove、Koordinator、kube-scheduler、Slurm、YARN 怎样表达组间关系；复合单元的先例；各系统怎样组合拓扑与其他评分。带固定版本的路径和行号 | 没有找到把子组间亲和、反亲和作为调度算法原生特性的系统；复合单元有三类现成实现，KAI 最接近；"第一个成员定域"的失败在多份 KEP 里有明文；多数系统不让拓扑决定与其他分数加权 | `subagents/relations-weights-research-round5.md` |
| 方案分析（事实核对） | §4.7、§4.8 初稿的数字对日志、说法对源码、引用对调研报告；读原型补丁；用自己写的生成器和求解器重算随机场景 | 架构映射站得住，数字与日志一致；13 处必须改（E1–E13），10 处缺口或存疑（G1–G10）。其中 E1 是原型的错误 | `subagents/design-check-round5.md` |
| 客户行为与回归分析 | 各关系约束的现行行为；原型改动前后的行为对比；权重各项的现行行为；回归覆盖 | 分型与代码一致；15 项发现（F1–F15），其中 F1–F4 建议在实施前处理。F1 与 E1 相同，F2 是原型的第二个错误 | `subagents/behavior-regression-analysis-round5.md` |

### 18.4 评审发现及处置

方案分析的发现（编号沿用报告）：

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| E1 | 亲和组的筛选用当前子组自己的排除集统计整组容量，会丢掉现行能调度的作业（读码反例） | 原型已改：按作业的可用节点统计。反例加入手工场景 RA6。在初版原型上运行确认：开启关系原型后 0/4，现行 4/4；修正后 4/4（`evidence/round5/dev114-prototype-before-review-ra6-ra7.log`） |
| E2 | 子组级可用域也会改变现行可调度作业的落位 | 新增跨域族实测：317 个里 4 个。设计上改为先按现行的读法搜索，失败才放宽（§4.7.2），原型已做，实测 665 个里落位不同 0。§4.7.5 列出两种机制 |
| E3 | 剩余 3 个漏解的归因不对 | 重写。其中 2 个由新增的"能复用就不新开"找回。现在剩余的 3 个（混合族 seed 19，跨域族 seed 151、479）取了调度器的决策记录后归因，见 §4.7.4 |
| E4 | §4.8 的例子隐含内存权重为 0；"现行"其实是穷举加固定并列 | 写明配置；新增 WT2，用默认资源权重再测六行 |
| E5 | network-topology-aware 的节点分描述有误 | 按代码重写（§4.8.3） |
| E6 | "重构不改变任何权重的含义"过强 | 限定为步骤 2–5、7；四处例外单列（§4.8.4） |
| E7 | 漏了 dev-1.14 的层序例外；§4.3.1 "没有探测覆盖"已过时 | §4.8.1、§4.7.2、§4.3.1 已改 |
| E8 | §1、§8、附录 C、§10.3、§10.2 的不一致 | 逐处更正：§1 改为四项待批；§8 改为四条约束；附录 C 补第五轮的命令和开关；§10.3 去掉重复；Pod 数写对 |
| E9 | 亲和的"第一个成员不受限制"缺限定 | §4.7.1 已改 |
| E10 | "与 KAI 的做法相同"应为"最接近"；一句是调研的推断 | §4.7.7、§4.8.5 已改 |
| E11 | §4.7.5 对定理的引用其实是类比 | 各行补条件，标"类比，未证明" |
| E12 | 选权重的规则不严 | §4.8.2 重写：给出并列加分在与不在时的两个不等式，`weight: 0` 的含义，"小于 0.3"；§4.8.1、§4.8.4 的措辞限定 |
| E13 | "已做"应为"行为已做，接口未做"；§10.2 一行过时 | §4.7.6、§10.2 已改 |
| G1 | 400 个可行场景里只有 1 个需要新读法；54 个场景过不了准入校验 | 求解器增加按现行读法的判定（399/400）；新增跨域族（463 个可行里 146 个需要新读法）；生成器按准入规则修正，RL0 断言全部可通过 |
| G2 | "现行"列是"原型、开关全关、固定并列" | §4.7.4 写明；手工场景另在未修改的 dev-1.14 上各跑 20 次会话，结果一致 |
| G3 | 复合单元有五件事没有定义 | §4.7.2 新增定义表（七条），标明哪些有原型；没有原型的列入 §10.3 第 10 项 |
| G4 | 多策略反亲和下缺一个把同策略副本引向已占域的机制 | 新增排序键并做了原型，两种位置都测了。"重试时换并列轮次"没有做 |
| G5 | 重试只对子组一级有效 | §4.7.2、§10.2 写明 |
| G6 | dev-1.14 的提名节点捷径不经节点集过滤 | 写入 §4.7.5、§4.7.6、§7、§9.1。现存的问题，没有测 |
| G7 | preferred 项对高于比较层的候选不扣分 | §4.8.2、§4.8.5 写明 |
| G8 | 探测全是严格 gang、首次调度、每个子组有硬上限 | §10.2 写明没有测的情形；§9.1 列为实施时的用例 |
| G9 | 并列按浮点数精确相等判定；弹性作业的 Job 级分数不可直接比较 | §4.8.4、§4.8.2 写明 |
| G10 | 关系原型只在排序模式下探测过；回退没有讨论 | 三个探测都加了"现行 + 关系原型"的配置，结果与排序模式相同；回退列为 K17，标"未测" |

客户行为与回归分析的发现：

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| F1 | 同 E1 | 同 E1 |
| F2 | 比较层在候选之下不存在时，required 反亲和从"全部拒绝"变成"不生效" | 原型已改两处：只在候选之下确有该层的域时放宽；不属于任何该层域的节点对子组不可用。新增手工场景 RA7。在初版原型上运行确认放出了违反约束的 3/3；修正后 0/3 |
| F3 | 同 G6 | 同 G6 |
| F4 | 亲和组筛选和节点排除没有用户可见的原因 | §4.7.6 写明，未做 |
| F5 | 同 E2；另：没有硬层上限的子组可以跨到整个 Job 级容器 | 同 E2；§4.7.5 增加"子组是否会跨域"一行，§10.2 列为没有测的情形 |
| F6 | 并列加分触发时"W = 100 必胜"不成立；改成第三键会改变部分运行单元上的有效权重 | §4.8.2、§4.8.4 已改 |
| F7 | 例子的配置、参数表不全 | §4.8.2 已改 |
| F8 | 同 E7、G7 | 同 E7、G7 |
| F9 | "节点级权重影响不到选域"只对分数成立 | §4.8.1 改写；新增 RL5：剩余的 3 个漏解里有 1 个在节点一级启用 binpack 后可以调度 |
| F10 | 节点偏好项没有定义归一化 | §4.8.4 写明启用前要先定 |
| F11 | "开关开和关单测都通过"对放宽的分支是空证据 | §4.7.6 写明；§9.1 增加带节点集合的用例 |
| F12 | 探测的覆盖缺口 | 同 G8 |
| F13 | dev-1.14 的占用统计不含 Pipelined | §4.7.1、§4.7.6、§7 写明，未改 |
| F14 | 放宽在插件、排除在 allocate，结构上默认放开 | §4.7.6 写明产品实现应由插件声明 |
| F15 | 现存的用户可见问题 | §10.2 增加一行；其中 `installer/volcano-development.yaml` 的 CRD 没有 `topologyAffinity` 字段一条用 grep 核实，写入 K15 |

方案分析子代理对修订稿和修订后的原型又核了一遍（报告附在 `subagents/design-check-round5.md` 的后半部分）。结论：三张表和各条读法里的数字与日志一致；四处原型改动没有发现新的违规或漏解路径；另提出 14 项（R1–R14），8 项必须改，6 项存疑。

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| R1 | "节点分汇总时向下取整"对内置插件不成立：没有插件注册 map 回调 | 核实后删去（§4.8.3） |
| R2 | preferred 的 600 个场景并非都走改过层序的路径，约 521 个 | §4.7.4、§4.3.1 改写，注明 521 是评审按生成器还原的，日志里没有统计 |
| R3 | 扩展资源写进名单即计入，权重缺省为 1 | 核实后改（§4.8.2） |
| R4 | network-topology-aware 的节点分对 soft 拓扑的子组同样适用 | 已改（§4.8.3） |
| R5 | "已占用的域都验证不过才新开"只对"排在分数之前"成立 | §4.7.2 分开写两种位置 |
| R6 | 初版在评审反例上的 0/4 缺"不重试时"的条件 | 已改 |
| R7 | "4 个落位变化的形态""两种位置找回的作业相同"没有日志支持 | 新增 RL6：按种子列出直接放宽时落位改变的作业及形态（跨域族 4 个、混合族 1 个，与文中一致）；比较两种位置调度成功的集合（相同；混合族 399 个里 2 个落位不同，文中原来的"结果相同"据此更正） |
| R8 | 不丢的论证不含复用键 | §4.7.5 注明 |
| R9 | 第一遍留下的子组落位记录没有清除，弹性 gang 的第二遍可能套用（读码） | 原型已改：两遍之间清掉该作业的子组落位记录。弹性 gang 仍然没有测，列入 §9.1 |
| R10 | "落位不变"的参照是不带重试的现行；重试先上线后，靠重试调度的作业可能改变 | 设计改为"第一遍是没有本节机制的完整流程，包括已启用的重试"（§4.7.2）。原型增加这一种做法，RL6 实测：以"排序 + 重试 4"为参照，第一遍不带重试时混合族 391 个里 6 个落位不同、丢失 0；第一遍带重试时两族 708 个丢失 0、落位不同 0。成本也测了 |
| R11 | 两遍都失败时，用户看到的失败原因来自第二遍，决策记录里有两次搜索 | 写入 §8 步骤 9 和 §4.7.6；是否恢复成第一遍的原因留待决定，原型没有做 |
| R12 | "不能改变域的排名"与前半句相抵 | §4.8.1 改写 |
| R13 | 初版日志的说明与当前探测不符；附录 C 没有这一步 | 新增 `probes/relations-dev114-before-review/` 的声明文件，用当前的探测重新生成初版日志；附录 A、C 补上 |
| R14 | 多条亲和条目合并后，窄条目应在宽域内再作为复合单元处理 | §4.7.2 改写，仍标"待定" |

复核报告列为"未能核对"的两条说法也做了处理："group-topology-affinity 未启用时没有任何提示"改为"读码没有找到提示"；"现有单测进不了放宽的分支"注明出自行为分析子代理的读码。

R1–R14 处置之后没有再复核。

### 18.5 原型改动（dev-1.14，第五轮）

在第三轮补丁之上，全部由 `framework.ProbeSubJobRelations`（环境变量 `VC_PROBE_SUBJOB_RELATIONS`）控制，默认关闭。

| 改动 | 位置 | 说明 |
| --- | --- | --- |
| 子组级的可用域 | 新文件 `pkg/scheduler/actions/allocate/relation_scope.go` 的 `subJobExcludedNodes`；`nodesInScope` 同时去掉子组的排除集；group-topology-affinity 的 `isEligibleForSubGroupHardTerms` 对高于比较层的候选放宽 | 评审后改了两处（F2）：只在候选之下确有未被对端占用的该层域时放宽；不属于任何该层域的节点不可用 |
| 亲和组按整组资源总量筛选 | `relation_scope.go` 的 `filterGradientsByAffinityGroup` | 评审后改为按作业的可用节点统计（E1/F1）。弹性作业不筛选 |
| 能复用就不新开 | `relation_scope.go` 的 `orderByOwnPolicyDomains`，由 `verifyRankedForSubJob` 调用；包级变量 `relationReuse`（0 关，1 分数相同时，2 排在分数之前），由探测设置 | 评审后新增（G4）。只在排序模式下生效 |
| 先按现行的读法搜索 | `allocate.go` 的 `allocateForJob` 包装；包级变量 `relationFallback`、`relationFallbackRetry`，由探测设置；`recorder.go` 的 `ClearJobSubJobDecisions` | 评审后新增（E2）。第一遍关掉关系原型；带不带重试由 `relationFallbackRetry` 决定。复核后又改了两处（R9、R10）：两遍之间清掉子组落位记录，第二遍的重试用自己的预算 |

最终补丁在未修改的 `7947e8756` 上 `git apply --check` 通过，应用后与工作树逐文件相同，`go build ./pkg/scheduler/...` 通过。

### 18.6 结果

详见 `DESIGN.md` §4.7.4、§4.8.2。日志在 `evidence/round5/`。

| 内容 | 结果 |
| --- | --- |
| 手工场景，未修改的 dev-1.14，各 20 次会话 | 三处不符的场景 20 次都没有调度成功；对照和其余场景 20 次都成功或都失败，与预期一致 |
| 手工场景，原型，11 个场景 × 7 种配置 | 反亲和跨机架 0/3 → 3/3；灵活的子组先放 0/2 → 加重试 2/2；亲和组加第三个子组 0/3 → 3/3；对照不变；两个评审反例 4/4 与 0/3 |
| 混合族，1200 个场景，400 个可行（399 个按现行读法也可行） | 现行 348；排序 348；加重试 4 为 391；关系原型 350；加重试 4 为 394、重试 16 为 397；加复用键和重试 16 为 399。先现行、后放宽：350、396（重试 4）、399（重试 16），与现行落位不同 0 |
| 跨域族，600 个场景，463 个可行（317 个按现行读法也可行） | 现行 317；关系原型 449；加重试 4 为 461。先现行、后放宽：449、461，与现行落位不同 0。不先按现行读法搜索时落位不同 4 |
| 两族合计 23400 次运行，补充比较另有 12600 次 | 现行能调度而丢失 0；违反约束的放置 0；求解器判定无解却调度成功 0 |
| 以"排序 + 重试 4"为参照（RL6） | 第一遍不带重试：混合族 391 个里丢失 0、落位不同 6；跨域族 317 个里 0、0。第一遍带重试：两族都是 0、0 |
| 复用键的两种位置（RL6） | 调度成功的作业相同（399 与 461 个）；混合族 2 个落位不同 |
| 剩余的 3 个漏解 | 1 个是域内选节点；2 个是同一策略的副本需要共用一个放得下它们的机架。其中 1 个在节点一级启用 binpack 后可以调度 |
| preferred SubGroup 条目，600 个场景 | 现行与排序都调度 550 个，丢失 0，落位不同 0；任务试放 15201 → 8187 |
| 先现行、后放宽的成本 | 现行调度不了的场景上，任务试放次数不重试时比现行多 8%（混合族）和 5%（跨域族），第二遍重试 4 时多 24% 和 16%，两遍都重试 4 时多 40% 和 17%；现行能调度的场景上比现行少 38% 和 36% |
| 现有单元测试（allocate、group-topology-affinity、framework），关系原型关、开 | 都通过。对放宽的分支不构成证据（F11） |
| 权重，两条基线 | WT1 八行、WT2 六行：两种流程选中的机架相同，除并列的一行外与公式一致；记录的分数与公式相差不超过 10⁻⁶ |

### 18.7 验证状态

- 证据是调度器单元测试级的探测，加两个子代理的读码。没有创建 Kind 集群。任务状态保持 `IP`。
- 关系约束的实测只在 dev-1.14 上；上游没有 SubGroup 关系约束。权重的探测两条基线都跑了。
- 没有测的情形见 `DESIGN.md` §10.2：弹性 gang、没有硬层上限或 soft 模式的子组、已部分运行的作业、候选森林加关系约束、required 与 preferred 并存、提名与抢占、开关回退。
- 复合单元的定义里，"成员可用节点不同时的筛选""整组放不下时换域""多条亲和条目的合并""弹性 gang"没有原型。

### 18.8 过程中的偏差

1. 关系原型的初版有两个错误（E1/F1、F2），都是评审读码发现的；协调者自己的随机测试没有撞上。修正前后都有运行记录。
2. 第一版随机测试几乎没有考验子组级可用域（G1），按评审意见增加了跨域族之后才量出它的作用和它造成的落位变化。
3. "能复用就不新开"和"先按现行的读法搜索"是评审之后才加的设计和原型，只经过一次复核（§18.4 的 R1–R14）。复核之后原型又改了两处（清掉子组落位记录、第一遍可带重试），并新增了 RL6；这些没有再复核。改动之后全部探测和单元测试重跑了一遍，文中的数字取自这次重跑。
4. 关系探测的五份日志由同一个测试二进制并行跑出（`go test -c` 之后分五组运行），不是逐条执行附录 C 的命令；日志头里写明了等价的命令。
5. 有一次用系统的 `python3` 做了一段纯文本替换（生成一个临时脚本），没有安装任何包，也没有改动环境；其余 Python 都通过 `uv run --no-project python` 运行。

### 18.9 清理

- 本轮重建的 worktree `/tmp/vc-r5-up`（上游 d423e427c 加第三轮补丁）、`/tmp/vc-r5-dev`（dev-1.14 7947e8756 加第五轮原型）、`/tmp/vc-r5-dev0`（未修改的 dev-1.14，用于基线探测和验证补丁）已删除并 `git worktree prune`。
- `/tmp` 下本轮的草稿、脚本、测试二进制和工具输出文件已删除。`/tmp` 里不属于本任务的文件没有动。
- `volcano/` 仓库：主工作区干净，仍在 `archive/topology-scheduling-refactor-20261105`@`b231f3ea0`；没有新增分支或 commit。
- 没有安装任何 Python 包。

## 19. 第六轮：设计评审意见的处置；基线关系

日期：2026-11-14。仍处于提案阶段，`volcano/` 的实现代码没有改动。本轮只改了本地的任务目录，没有推送。

### 19.1 输入

1. 用户对远端设计分支 `design/004-topology-filter-rank-verify@703f6c836` 的评审：保留"筛选 → 排序 → 验证"的主线，暂缓批准 dev-1.14 的关系约束和重试方案；五条意见（三条 P1、两条 P2）。原文在 `DESCRIPTION.md` 的"第六轮"一节。
2. 用户对基线的说明（原话）：

> 注意一个问题，dev-1.14并没有合入上游社区，作为需要在社区推进的修改，按照社区main来分析，dev-1.14存在的意义是main分支中还没实现subgroup的亲和和反亲和的api和行为，帮助你理解重构

3. 用户对重构理由的说明（原话，在独立复核期间收到）：

> dev-1.14不是说功能实现有问题，是现在没有和其他plugin联动，也不够高效，所以需要重构

4. 用户对上一条的更正（原话，在独立复核的复查之后收到）：

> 可能我表达有误，我的意思是，从第一性原理出发，解决原始问题，不用特别review当前的实现

### 19.2 结论

| 评审意见 | 核实 | 处置 |
| --- | --- | --- |
| 1（P1）提名节点绕过 required SubGroup 反亲和 | 复现，并且范围更宽：未修改的 dev-1.14 上硬拓扑、required PodGroup 反亲和、required SubGroup 反亲和四个场景各 20 次会话全部越界。上游 main 未修改时不越界（已有"提名节点属于候选域"的检查）。可用域生效后这项检查必须用过滤后的节点列表：变异检查里没有 SubGroup 策略的三个变体各有 1 个 Pod 进了被排除的域 | `DESIGN.md` §4.4 新增前置条件（提名节点、提名域、不改变候选三条，加可观测性的要求），§7、§8、§9.1、§9.2（K18–K22）同步。上游原型本来就是先过滤再判断，补了探测；dev-1.14 原型加了检查的开关 |
| 2（P1）"重试 4 次"不是实际上限 | 属实。上游原型（单遍）预算 4 时有作业发起 7 次；dev-1.14 原型两遍各 4 时有作业发起 16 次 | 预算定义为发起次数的上限：发起即计数，一个作业一个计数，各遍共用（§4.5、§4.7.2）。两个原型都改了；探测对每个作业断言发起次数。成本没有因此下降，如实写入（§4.7.4） |
| 3（P1）定理 4 用到了两种反亲和上 | 属实 | `THEORY.md`：定理 4 限定到固定的可用域；新增 §5.1 和命题 4S（相同副本的摊开，有证明和模型实验 x7）；§10.2 的承诺限定到 required PodGroup 反亲和。`DESIGN.md` 把"可用域"与"同伴排除集"分开，§4.7.5 的表重写 |
| 4（P2）随机探测把部分落位计为成功 | 口径属实。加严后全部重跑，没有出现部分落位，调度成功的个数不变 | 公共框架、关系探测、preferred 的差分测试、预算探测的断言加严；用户报告的缺陷一族加了每种资源的容量检查 |
| 5（P2）Kind K1 按基线拆开 | 属实 | §9.2 的 K1、K2 重写；补了"没有公共父域"两个变体在两条代码线上的改前结果 |
| 基线关系 | — | `DESIGN.md` 新增 §2.5；步骤 9 移到 §8.1（不在上游的交付步骤表里）；§9.2 的验收以上游为准，dev-1.14 的场景标为参照；§10.3 第 6 项改写 |
| 重构的理由（用户的第三条说明） | 两条理由各自落到代码和已有的实测上。联动：给出候选域、给域打分的回调只有两个拓扑插件注册；胜者重放与 DRA 不兼容（dev-1.14 两种试放顺序各 20 次，失败 17 次和 2 次）；提名节点不经过拓扑插件的过滤；dev-1.14 上只有 allocate 调用候选域的回调；候选森林和 soft 拓扑的锚点写在 allocate 里。效率：4 个任务、32 个机架时谓词 320 次、Allocate 事件 260 次，原型上 10 次、4 次；带关系约束的随机场景任务试放少 36%–53%，落位相同。读码加已有的日志，没有新做实验 | `DESIGN.md` §2.5 新增"为什么要重构"一段和表，并写明联动上没有做的三项；§4.7.3 改称"参照实现的三处差别"，说明它们不是重构的理由；§1、§8.1、§10.3 第 6 项同步；新增 §10.3 第 17 项（联动做到哪一步，待用户确认）。**这一行是对用户意思的误读，第七轮撤回，见 §20.1** |

下列数字因为预算的新定义而改变，已在 `DESIGN.md` 里更正：982 个可行的混合场景里调度不了的作业，预算 4 时是 5 个（此前写 4 个），预算 8 时 4 个（§1、§5.3、§6.3；§6.3 的一处是独立复核发现后补改的）；靠重试找回的作业 20 个（此前 21 个）；600 个多作业会话里多调度的作业 28 个（此前 29 个），"一个作业新调度、另一个落空"的会话 6 个（此前 7 个）；§10.2 里失败路径成本的四个百分比；§4.7.4 里带重试的三个配置的任务试放次数。§4.7.4 里另有三处随"两遍共用预算"而变：主表新增末行（两遍共用预算 4：混合族 395 个、漏 5 个）；与参照对照的表里"带重试"一行的新增调度从 5 个变为 4 个；成本一条从"预算各 4 时比现行多 40% 和 17%，是排序 + 重试的 1.7 倍和 2.4 倍"改为"共用预算 4 时多 28% 和 16%，1.5 倍和 2.4 倍"。

### 19.3 子代理参与记录（第六轮）

四个角色都参与了。调研、方案分析、行为分析在处置阶段运行；独立复核在文档和探测改完之后运行，见 §19.9。原型、探测和文档由协调者编写。

| 角色 | 范围 | 结论 | 报告 |
| --- | --- | --- | --- |
| 社区与产品调研 | 上游提名检查的来历（PR、提交、设计文档）；谁写 `nominatedNodeName`；kube-scheduler、Kueue、KAI、Koordinator、YuniKorn 怎样对待已有的提名；各系统的搜索或重试预算按什么计数；LDS、SWO 两篇文献的计法；上游 SubGroup 亲和与反亲和的现状。带固定版本的路径和行号 | 上游的检查随 gang 抢占的实现进入 main，动机只有一句"defense in depth"；没有找到"提名跨域泄漏"的 issue。同类系统都把提名当作提示，仍要通过过滤。预算：Slurm、YuniKorn 在昂贵步骤开始前计数，与成败无关；没有找到"每遍清零、不给总上限"的做法。上游的 SubGroup 亲和与反亲和只在设计文档里，跟踪 issue 的对应任务未完成 | `subagents/review-response-research-round6.md` |
| 方案分析 | 五条处置逐条核对：读两条代码线和两个原型；自己写了三个上游探测（提名域的快速路径）；重跑并扩展了模型实验；核对命题 4S 的证明 | 处置大体成立；21 项发现，3 项 P1：提名域的快速路径不读过滤后的列表；第六轮没有探测执行过快速路径；共用预算没有回应评审指出的成本 | `subagents/proposal-analysis-round6.md`；探测与日志在 `subagents/review-analyst-round6/` |
| 客户行为与回归分析 | 提名和预算两项变更的前后行为（上游为主，dev-1.14 为参照）；探测加严能否当回归覆盖；Kind 计划；升级与回退。自己写了两个探测 | 没有 P1；11 项发现。两项变更在原型上成立。参照线上只打开提名的检查会丢一类作业；上游的逐 Pod 抢占看不到 PodGroup 反亲和（现行）；提名被忽略时没有任何输出 | `subagents/behavior-regression-analysis-round6.md`；探测与日志在 `subagents/review-behavior-round6/` |
| 独立复核 | 第六轮相对远端 `703f6c836` 的全部改动：数字逐项对日志并重算百分比，读两份原型的增量和改动的探测，核对命题 4S 并重跑 x7。没有参与编写 | 2 项 P1、5 项 P2、14 项 P3，都已处置；其余数字与日志一致。详见 §19.9 | `subagents/independent-review-round6.md` |

方案分析的发现及处置（编号沿用报告的发现清单）：

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| 1（P1） | 提名域的快速路径不读过滤后的节点列表；步骤 6 下靠更严的域检查而安全，步骤 9 下检查不到同伴排除集 | §4.4 的规则拆成三条，提名域另加"每个任务的提名节点都在 L 里"；§7、§8.1 同步。原型没有改快速路径，在 §7 标明 |
| 2（P1） | 第六轮没有探测执行过快速路径 | 评审子代理的三个探测（ND、NH、NB）和行为分析的上游探测保留在各自的目录，列入附录 B；§4.4 的表补了提名域一行。没有并入 `probes/nomination*` |
| 3（P1） | 共用预算没有回应评审指出的成本：跨域族仍是 2.4 倍 | §4.5 写明 N 只限制重试并给出 Job 级试放总数的上限；§4.7.4 新增"两遍搜索的预算"一段和表（RL8）；§10.1、§10.2 写明 |
| 4 | 上游现行：第一个不含提名域的候选就作废提名；排序改变谁排第一 | §4.4 第 3 条；§9.1 加刻画测试 |
| 5 | 可用域只对 allocate 生效；逐 Pod 的抢占、回收看不到 required PodGroup 反亲和 | §4.4、§7（新增一行）、§10.2、§10.3 第 15 项；§9.2 的 K20 作观察项。步骤 6 的内容改写为"gang 抢占与回收的候选域" |
| 6 | 原型没有按可用域打分 | §7 的"域分数"一行本来就标为未实现；没有新的改动 |
| 7 | 原型默认第一遍不带重试，RL8 断言的是带 | §4.7.2、§4.7.6、§8.1 写明产品实现里第一遍必须带重试、两遍共用预算。原型的默认值没有改（探测显式选择） |
| 8 | 预算的验收断言不够 | §9.1"重试"一行补了独立计数、多作业、同一作业多次访问、换层之前先重试、退回规则作对照等 |
| 9 | x7 只覆盖规则的树，求解器缺"在比较层没有祖先的节点不可用" | 并入 `theory/experiments.py` 的 x7：新增缺层的树一组 4000 个实例，命题 4S 与求解器不一致 0 次 |
| 10 | "可用域"一词两用 | 子组一级的统一改称"同伴排除集"，§4.2.2、§4.7.2 给出区别 |
| 11 | §4.7.5 的保证表 | "副本摊开"引用命题 4S 并补全条件；新增"层上限高于比较层"一行；两行"类比"按报告的建议改写；表后加一段说明 |
| 12 | 容量检查只有 CPU；用户报告的缺陷一族没有容量检查 | 这一族（HB、R1、NM、NM5、NM6）加了对每种资源的检查。随机族的检查器仍只算 CPU，写入 §10.2 |
| 13 | K2 的"没有公共父域"变体没有按基线写预期 | 新增两个变体（HB1n、HB2n），在两条代码线的未修改代码和原型上都跑了；K2 按结果重写 |
| 14 | §9.2 没有提名的 Kind 场景 | 新增 K18–K22 |
| 15 | 步骤 9 不应留在交付步骤表里；K15、K17 取决于 dev-1.14 是不是交付基线 | 步骤 9 移到 §8.1；§10.3 第 6 项列为待确认 |
| 16 | 快速路径比正常搜索保守，应写明是有意的 | §4.4 第 2 条；§10.3 第 16 项 |
| 17 | "每个调度周期"应为 allocate 的每次执行；补预算的边际；默认值待决定 | §4.5；§10.3 第 3 项 |
| 18 | 措辞 | `DESIGN.md` §1、§5.3 写全"PodGroup 反亲和"；`THEORY.md` 五处按建议改 |
| 19 | 六个探测的成功计数仍是"大于 0"；B1 没有合法性检查；框架不覆盖弹性 gang、把预留算作放下 | B1 加了合法性检查并按"全部放下"计数。其余没有改：计数靠框架的检查兜住，框架的两个缺口现有场景碰不到；都写入 §10.2，并作为 §9.1 对仓库内测试的要求 |
| 20 | "忽略提名"在两条路径上含义不同；变异检查只在两个变体上有效 | §4.4 第 1、3 条分开写；§4.4 的表和 §9.1 写明这些变体必须留在回归集里（独立复核后用八个变体重跑，是三个，见 §19.9） |
| 21 | 附录按基线分组 | 部分处理：附录 B 说明哪份日志是验收依据、哪份是参照，新增的行都标了代码线；没有把整张表拆成两张 |

行为分析的发现及处置：

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| F1 | 参照线上只打开提名的检查，会丢掉一类靠提名旁路才调度成功的合法作业（3/3 变 0/3）；与步骤 9 一起打开时不丢 | §4.4 写明；§8.1 给出顺序；§10.1 记录 |
| F2 | 主线探测只测了提名的反向情形 | 行为分析的探测补了正向情形（提名到可用节点时四个 Pod 都落在提名节点上），列入 §4.4 的表和附录 B；§9.1 列为必测 |
| F3 | 上游逐 Pod 的抢占不看域，可把只带 PodGroup 反亲和的作业提名进被排除的域并重复驱逐（现行，读码） | 同方案分析第 5 项 |
| F4 | 提名被忽略时没有日志、原因；API 字段不清 | §4.4 的可观测性要求；是否清除字段列入 §10.3 第 14 项 |
| F5 | §4.4 原先写的提名域规则原型没有实现，安全性靠插件保留旧读法 | §4.4 第 2 条明确选择保守的做法，并加成员检查；§7、§10.3 第 16 项 |
| F6 | N 不含正常搜索；2.4 倍没有变 | 同方案分析第 3 项 |
| F7 | 预算用完的作业在不可调度作业缓存下应标为不可缓存 | §4.4 的缓存规则补了一句；§9.1 |
| F8 | 原型的"第二遍单独预算"模式下，弹性 gang 在同一周期被多次访问时可以超过两者之和 | 这个模式只用于对比，设计采用的是共用预算；原型没有改，在此记录 |
| F9 | 上游现行：排在前面、不覆盖提名域的候选会把提名整体作废 | 同方案分析第 4 项；§9.2 的 K21 |
| F10 | 框架的整 gang 检查对弹性 gang 和子组下限不生效；预留未绑定会被算成成功 | 同方案分析第 19 项 |
| F11 | 一个 Pod 的提名被忽略后，可能占掉同作业另一个 Pod 的提名节点 | §9.1 对这种场景不断言其余 Pod 的节点 |

### 19.4 原型改动（第六轮）

开关默认关闭。两份补丁在未修改的基线提交上 `git apply --check` 通过，`go build ./pkg/scheduler/...` 通过。

| 改动 | 位置 | 说明 |
| --- | --- | --- |
| 重试的计数规则 | 两条代码线：`allocate.go` 的 `Action.repairCharge`、`taskTrials`；`scope_repair.go` 的 `repairJob`、`repairCharged`、`RepairRecord.TaskTrials` | 缺省是发起即计数。`refund` 保留此前的退回规则，`trials` 只计试放过任务的重试，两者只用于对比 |
| 两遍搜索共用一个计数 | dev-1.14：`allocate.go` 的 `allocateForJob` 包装；`relation_scope.go` 的 `relationSecondBudget` | 缺省不再在两遍之间清空计数。`relationSecondBudget > 0` 时第二遍有单独的预算，只用于对比 |
| 提名节点的检查 | dev-1.14：`allocate.go` 的 `nominationGuard`、`nodeInList` | 提名节点在过滤后的节点列表里才先试。上游原型不需要改：过滤本来就在判断之前 |

补丁：`probes/prototype-round6-upstream-master-d423e427c.patch`（1695 行）、`probes/prototype-round6-dev-1.14-7947e8756.patch`（1853 行）。它们包含第三轮、第五轮补丁的全部内容。

### 19.5 探测与结果

日志都在 `evidence/round6/`。上游的日志是验收依据，dev-1.14 的日志是参照。

| 内容 | 结果 |
| --- | --- |
| 提名节点，未修改的上游（NM1–NM3，各 20 次会话） | 带提名时越界 0 次 |
| 提名节点，未修改的 dev-1.14（NM1–NM4，各 20 次会话） | 带提名时 20 次全部越界；不带提名时 0 次。日志里这两个测试按预期失败 |
| 提名节点，上游原型（NM5；NM6：用户报告的缺陷的八个变体，全部 Pod 提名到被排除的域） | 全部调度成功，没有 Pod 进被排除的域，没有容量越界 |
| 变异检查（上游原型，判断挪到过滤之前；独立复核后用当前的八个变体重跑） | 没有 SubGroup 策略的三个变体（HB2、HB4、HB2n）各有 1 个 Pod 进了被排除的域，测试失败；带子组的五个变体不受影响 |
| 提名节点，dev-1.14 原型（NM5、NM6；RL7：评审的反例和跨域变体，带与不带检查） | 不带检查时凡是调度成功的配置都违反约束；带检查时合法，跨域变体仍经第二遍调度成功。带检查时，带提名的运行放下的 Pod 数与同一配置不带提名时相同（独立复核后加的断言） |
| 预算（上游原型，B1：982 + 410 个可行场景，三种规则 × 预算 2、4、8） | 退回规则：预算 4 时一个作业最多发起 7 次，14 + 14 个作业超过预算。发起即计数：最多 2、4、8 次，超过预算的 0 个；混合场景在预算 2、4 时各多漏 1 个 |
| 两遍搜索的预算（dev-1.14 原型，RL8，两族） | 共用预算时没有作业超过 N，包括两遍都失败的作业；以同一个 N 下没有步骤 9 的流程为参照，丢失 0、落位不同 0。共用 4：混合族 395（两遍各 4 是 396），跨域族 461。跨域族失败路径的任务试放仍是"排序 + 重试"的 2.4 倍 |
| 关系探测加严后重跑（RL0–RL6） | 全部通过，没有部分落位；调度成功的个数与第五轮相同；三个带重试的配置的任务试放次数略降 |
| 上游全部探测在第六轮补丁上重跑（38 个测试，分 7 组） | 全部通过。与第三轮的日志相比，只有带重试的配置和现行的随机并列有差别 |
| dev-1.14 全部探测在第六轮补丁上重跑（参照） | 除按设计失败的 `TestProto2R3SingleJobMonotonic` 外全部通过 |
| 没有公共父域的两个变体 | 子组同用户报告的场景：上游未修改 0/4，dev-1.14 未修改 4/4；没有 SubGroup 策略：两条线未修改都是 0/4。原型上都是 4/4 |
| 模型实验 x7（命题 4S） | 评审的反例：定理 4 的条件成立而带约束时无解。层上限不高于比较层的两组各 4000 个实例（规则的树、缺层的树）：命题的条件与求解器不一致 0 次，不重试的搜索漏解 0 个。层上限高于比较层的 4000 个：漏 1–2 个。x1–x6 的输出与第四轮相同 |
| 真实调度器上的定理探测（上游原型） | 两张表与第四轮的日志逐行相同 |
| 现有单元测试（原型改到的包，开关关、开） | 开关关：两条线都通过。开关开：上游 `TestNominationFastPathMatchesPluginGradients` 失败，dev-1.14 `TestAllocateWithPVC` 的一个用例失败；两个都是 `DESIGN.md` §5.6 已经记录的失败 |

### 19.6 验证状态

- 证据是调度器单元测试级的探测、抽象模型上的实验，加三个子代理的读码和它们自己的探测。**没有创建 Kind 集群，没有构建镜像。** 任务状态保持 `IP`。
- 上游 main 是验收的对象；dev-1.14 上的结果只是参照。步骤 9 的全部实测在 dev-1.14 上，不构成上游的验收证据。
- 没有做的：提名被忽略时的日志、原因和指标（没有原型）；提名域的快速路径按 L 检查成员（没有原型）；真实抢占产生的提名（没有运行）；逐 Pod 抢占在被排除的域里重复驱逐（读码的推断）。
- 探测检查器的缺口见 `DESIGN.md` §10.2"探测检查器的范围"。

### 19.7 过程中的偏差

1. **会话两次意外退出，原因是探测进程耗尽内存。** 内核日志里有三次全局 OOM，被杀的都是上游的探测进程，每次约 115 GB。上游的探测框架每开一个会话留下约 1 MB 不被回收的内存；第三轮的探测集合在一个进程里已经接近机器的内存，本轮加了预算探测（约 2 万个会话）之后超出。前两次 OOM 连带终止了会话和当时在后台的探测、两个子代理（它们没有留下任何产出，之后重新启动）。查明之后，上游的探测改成每次一组、一个进程接一个进程地跑，并用 `ulimit -v` 设上限；各组的峰值在日志里（最大约 28 GB）。附录 C 写明了这一点。这个内存问题在上游的测试辅助代码里，没有去查它的根因。
2. 第一批完成的日志是在断言加严之前跑的，加严（以及后来加容量检查、加没有公共父域的变体）之后全部重跑；`evidence/round6/` 里保留的是最后一次的结果。变异检查的日志最初是加严之前、六个变体时跑的；独立复核指出后用当前的探测重跑（八个变体），保留的是重跑的结果。
3. 两个分析子代理在协调者改 `DESIGN.md` 的同时读它，报告里的行号有偏移，个别发现在报告写成时已经处理。它们各自建的 worktree 有一部分建在任务目录或工作区目录下，而不是 `/tmp`；都已删除。它们在收到内存上限的要求之前跑过几次很短的测试，没有加上限。
4. 评审时的初版补丁（第五轮）和第三轮、第五轮的补丁不能再与当前的探测一起编译：当前的探测用到了第六轮补丁里的符号。要复现旧的步骤，用设计分支 `703f6c836` 里的探测文件。附录 C 已注明。
5. Python 都通过 `uv run --no-project python` 运行，没有安装任何包。

### 19.8 清理

- 第六轮收尾之前机器重启过一次（2026-11-14 11:05 UTC），`/tmp` 被清空：五个临时 worktree（`/tmp/vc-r6-up`、`-up0`、`-dev`、`-dev0`、`-dev5`）、辅助脚本、测试二进制和给独立复核准备的 diff 都随之消失。任务目录不受影响。重启之前核对过：两份第六轮补丁与对应原型 worktree 的 `git diff` 逐字相同；变异检查改过的文件已还原（md5 相同）。
- `volcano/` 仓库里留下的五条失效的 worktree 登记，在第七轮开始时用 `git worktree prune` 清掉。主工作区没有动过。
- `evidence/round6/` 里的运行标记文件（`*.status`、`.all-done`、`.units-done`、`.rerun2-done`、`.rerun3-done`）在第七轮收尾时删除（§20.9）。
- 没有创建 Kind 集群，没有构建或加载镜像。Go 的缓存没有清理。


### 19.9 独立复核（第六轮）

角色：独立复核。没有参与原型、探测和文档的编写。报告：`subagents/independent-review-round6.md`。

范围和方法：第六轮相对远端 `703f6c836` 的全部改动（`DESIGN.md`、`THEORY.md`、本文件 §19、`DESCRIPTION.md`、探测、两份原型补丁的增量、模型实验 x7）。数字逐项对日志，派生的百分比重算；读两份原型的增量和改动过的探测；核对命题 4S 的陈述和证明，重跑 x7。没有运行 Go 探测。

结论：21 项发现，2 项 P1、5 项 P2、14 项 P3。除两项 P1 外，第六轮新增或改动的数字与日志一致。命题 4S 的陈述、证明和 x7 的实现没有问题。读码确认：两份原型里"发起即计数"是每个作业每次 allocate 执行的上限；dev-1.14 的提名检查在作业级和子组级两层过滤之后；开关全关时没有行为变化。

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| 1（P1） | `DESIGN.md` §6.3 仍写"预算 4 漏 4 个，全部属于任务选节点"；日志是 5 个，其中 4 个属于该类 | 已改 |
| 2（P1） | "预算每翻一倍增加约 13%"被写成重试部分的增幅；它的分母含正常搜索 | §4.5、§10.3 第 3 项分三个口径给出：进入重试后仍调度不了的作业的任务试放总数约 13%；重试自身四到七成；整个失败路径约 9% |
| 3（P2） | §10.3 第 7 项仍写"换层之前先重试需要独立的预算"，与 §4.5 相反 | 改为与 §4.5 一致：共用同一个 N |
| 4（P2） | 附录 C 第 6 步用的 `/tmp/vc-dev0` 在第 5 步打过初版补丁，不是未修改的代码 | 第 6 步开头加了还原命令 |
| 5（P2） | "上限成立"只断言了单遍和两遍两种情形；计数取自重试步骤自己的记录 | §10.2"预算管的范围"写明断言覆盖的情形、只读码的情形和计数的来源；§10.1 去掉"真实的" |
| 6（P2） | 整个动作的探测里，提名域的快速路径几乎没有被接受过，"没有接受过含被排除节点的提名"基本是空真；成员检查没有原型也没有探测 | §10.2"提名的证据范围"、§7 写明；§9.1 要求至少一个被接受并落在提名节点上的用例 |
| 7（P2） | §9.1 和 §7 里有没标"参照"的 dev-1.14 条目；三处"基线"的旧措辞 | §9.1 表前加了与 §9.2 相同的约定，"关系约束""可用域"两行和 §7 的三行标了"参照"；三处改为"代码线" |
| 8 | "约四分之一的重试没有试放任何任务"只在预算 4 时成立 | 写明三个预算下的比例 |
| 9 | 变异检查只跑了六个变体，HB2n 没有测 | 用当前的八个变体重跑：没有 SubGroup 策略的三个变体（HB2、HB4、HB2n）失败，带子组的五个不受影响。`DESIGN.md` §4.4、§7、§9.1 和本文件 §19.2、§19.5、§19.7 同步 |
| 10 | `THEORY.md` §10.1 的第三列过时 | 已改 |
| 11 | 附录 A 仍写 `relations-dev114` 需要第五轮的补丁 | 已改为第六轮 |
| 12 | §10.2 残留"按单元分层生效" | 已改；§10.1 的历史记录补了一句后来的变化 |
| 13 | "提名被忽略时没有任何输出"对提名域的快速路径不成立 | §4.4 分开写：提名节点被忽略时没有输出；快速路径被拒时有一条级别 3 的日志，并清掉内存里任务的提名字段 |
| 14 | §19.2"两个数字改变"没有列全 | 列全 |
| 15 | §19.9 和清理记录不存在 | 本节和 §19.8 |
| 16 | "上游 main 现在没有这个问题"说得过宽 | 限定到 allocate 一侧的三个手工场景，并注明 SubGroup 反亲和测不了、逐 Pod 的抢占不在内 |
| 17 | "第一遍用掉大半预算"是推断，日志没有分遍计数 | 标为推断，给出依据的两个数 |
| 18 | 公共框架里 `probeRequireWholeGang` 没有任何地方置为 false，`res.partial` 没有任何地方读取 | 没有改。两者不影响结果；改公共框架要把两条代码线的探测全部重跑。记为已知的冗余 |
| 19 | §4.6 的样例里，同一个作业先重试成功，下一行又是"搜索未完成" | 第三类记录换成另一个作业名并注明 |
| 20 | K18"上游改前 0/4"在单元级没有对应的运行 | 标为预期 |
| 21 | RL7 不断言"仍然调度成功" | 加了断言：带检查时，带提名的运行放下的 Pod 数与同一配置不带提名时相同。所在的一组探测重跑通过 |

复核没有覆盖的：没有重新生成日志（x7 除外），只核对了日志与文档；调研报告对其他系统的陈述没有重新取证；抢占一侧的读码结论没有重读代码；Kind 场景 K18–K24 在真实集群上是否可行没有验证；第六轮没有改动的章节不在范围内。

**复查（处置之后）。** 独立复核对上表的处置做了一次复查（报告第六节）。21 项里 19 项已解决；第 14 项当时是部分解决，复查之后把 §19.2 的数字清单补全；第 18 项不改，复查认为可以接受。复查另提了 6 项：`preempt` 跳过的是带网络拓扑的作业（hard 和 soft 都算），两处写成了"硬拓扑"，已改；§4.7.4 一处引用的数应为 2249，已改；其余 4 项针对按用户第三条说明加进 `DESIGN.md` §2.5 的"现行实现对照表"，这张表在第七轮撤回（§20.1），这 4 项随之不再适用。

## 20. 第七轮：以社区 main 为 base 的最终方案；场景覆盖与可拓展性

日期：2026-11-14。仍处于提案阶段，`volcano/` 的实现代码没有改动。只改了本地的任务目录，没有推送。

### 20.1 输入

用户在第六轮的处置之后先后给了四条说明（原话都在 `DESCRIPTION.md`）：

1. "dev-1.14不是说功能实现有问题，是现在没有和其他plugin联动，也不够高效，所以需要重构"
2. "可能我表达有误，我的意思是，从第一性原理出发，解决原始问题，不用特别review当前的实现"
3. "我的意思是  最开始描述的问题是  如何高效的，能够解决一些场景的（具体要求不在此重复），完成拓扑调度，基于此完成重构设计，如果需要设计base，这个base也是社区main，dev-1.14里面的实现不必作为base，知识社区main还没有合入subjob亲和反亲和，所以提供dev-1.14帮助理解这一场景api。后续的评审也是考虑从原始设计角度出发，看看重构后的方案是否有无法解决的问题场景。"
4. "另外提出一个新的评审维度，架构的可拓展性，未来如果增加新的关于hypernodes的调度逻辑，或者queue+hypernode的模式，是否可拓展。所有问题都考虑清楚后，使用是一个新的文件夹，来描述final的重构方案。描述文档里面的结构和之前叙述的一致，仍然需要回答为什么需要重构，为什么设计是有效的等等问题"

**对第 1 条的误读及撤回。** 协调者把第 1 条理解成"逐项说明 dev-1.14 在联动和效率上差在哪里"，在 `DESIGN.md` §2.5 加了一张现行实现对照表，并在 §10.3 加了第 17 项。用户用第 2 条更正之后，这两处都已从 `DESIGN.md` 里撤掉。其间向用户确认过两次范围，用户两次都要求先暂停，随后给出第 3、4 条。暂停期间没有改任何文件。

### 20.2 结论与设计上的变化

最终方案是 `final-design/README.md`。`DESIGN.md` 保留为第六轮为止的工作稿，开头加了指向最终方案的说明，之后不再修改。

| 变化 | 原因 | 在最终方案里的位置 |
| --- | --- | --- |
| base 只有社区 main。dev-1.14 只用来读 SubGroup 亲和与反亲和的 API，并当这组机制的试验台 | 用户的第 3 条说明 | §2.5；全文去掉了 dev-1.14 的"参照"栏、参照验收和候选森林的内容 |
| SubGroup 关系约束改为按定义一遍搜索：同伴排除集、亲和组作为复合单元、复用键、重试。"先按 dev-1.14 的读法搜一遍、失败再放宽"不再采用 | main 上没有这组功能，没有需要保持的落位；第二遍搜索是失败路径成本的主要来源 | §4.7；§6.4 的"没有采用的做法"里留一行并给出数据；§10.1 |
| 带 preferred SubGroup 反亲和的作业在 Job 级的层序，按约束的含义写成设计的规则 | 场景覆盖分析：按"窄层在前"手推，上游设计文档的例子得不到满足；此前只有一句"沿用 dev-1.14" | §4.7.2、§4.9.3；§12.2 第 15 项 |
| 新增"场景覆盖"：逐类给出能解决什么、解决不了什么，以及原因和可以加的机制 | 用户的第 3 条说明里的评审角度 | §7；§12.2 第 17–19 项 |
| 新增"扩展点与合同"和"可拓展性"：一个节点视图 L、三种提供方、必要条件和层序的扩展点、三种接入深度；逐项评估 queue + hypernode 和新的 HyperNode 逻辑 | 用户的第 4 条说明 | §4.9、§8；步骤 E1–E4（§10.2）；G7（§3.1）；§3.3 新增三项非目标 |
| 资源必要条件的四条规则：按"空闲加正在释放"计数；需要数取自验证用的同一个判定；消息带域名和资源名；在 L 上计算 | 行为分析：原型在没有 gang 插件的配置下少绑定 Pod；消息丢了域名和资源名 | §4.2.3；§12.1 |
| 并列键的轮次改为"此前被尝试放置的次数" | 行为分析：分配后绑定失败、只被 Pipeline 的作业按原定义不会换位置 | §4.3.8；§12.2 第 5 项 |
| 不可调度作业缓存：被跳过的候选的拒绝记录不带节点键；条件消息里不写名次、轮次和被重试的域 | 行为分析 | §4.4、§4.6 |
| G3 加了前提；失败路径多一轮域打分、可用域关掉之后的回退等列为限制 | 场景覆盖分析、行为分析 | §3.1、§12.1 |
| 验证计划新增两行单元测试和 K25–K31；依赖 SubGroup API 的场景改为"随 API 进入 main 时执行" | 行为分析、可拓展性分析；base 的变化 | §11 |

没有变的：三段流程、可用域、重试及其预算的定义、决策记录、权重联动、§5 和 §6 的论证与数字。这些在 main 的原型上取得，与 base 的变化无关。

### 20.3 子代理参与记录（第七轮）

五个子代理，协调者不计入。四个分析在形成最终方案之前并行运行，独立复核在最终方案写完之后运行。原型、探测 RL9/RL10 和文档由协调者编写。

| 角色 | 范围 | 结论 | 报告 |
| --- | --- | --- | --- |
| 方案分析（场景覆盖） | 从原始问题和 API 的定义推出场景空间，逐类判断能否解决；手工场景在 main 的原型和试验台分支的原型上运行 | 四类场景解决不了：两个等待调度的作业互相反亲和；可以跨域的子组之间的反亲和；preferred SubGroup 反亲和与"窄层在前"的先后没有写明；分数高的域因节点级约束用不了时效率退回现行。资源必要条件不会错跳正在释放的资源；soft 模式、亲和组、与多个运行中的组反亲和没有发现问题 | `subagents/scenario-coverage-analysis-round7.md`；探测和日志在 `subagents/scenario-coverage-round7/` |
| 方案分析（可拓展性） | main 上与选域有关的扩展点清单；设计的每个部分是扩展点还是写在动作里；逐项评估新的 HyperNode 逻辑和 queue + hypernode；六个探测，一份约 130 行的原型改动 | 搜索本身可拓展，筛选一侧还没有提供方的合同。十项设计调整，前三项是"不改就有现成的问题"：L 作为唯一的节点视图、必要条件做成扩展点、哪些作业进入选域由提供方决定。三类规则接不上，都能在验证里兜底 | `subagents/extensibility-analysis-round7.md`；探测、补丁和日志在 `subagents/extensibility-round7/` |
| 社区与产品调研 | 上游 Volcano 在队列与拓扑上的现状、已有问题和路线图；Kueue、Slurm、KAI、Koordinator、YuniKorn、kube-scheduler 怎样让拓扑放置可拓展、怎样结合队列与拓扑；八类贪心选域解决不了的场景在这些系统里是解决还是接受。带固定版本的链接 | 除 Volcano 外，查到的系统都在选域之前把节点缩到队列范围之内；上游有两个未解决的问题来自队列限制与选域没有在同一处求交。没有查到把队列绑定到 HyperNode 的上游提案。八类场景里四类是共有的限制；遵守拓扑的抢占是差距最明确的一类 | `subagents/extensibility-and-scenarios-research-round7.md` |
| 客户行为与回归分析 | 以未修改的 main 为"改前"、main 的原型为"改后"，11 个手工差分场景；用户在解决不了的场景里看到什么；建议补充的回归覆盖 | 默认配置下没有找到"main 能调度、改后调度不了"的场景。找到的回退都在非默认配置下，由资源必要条件引起（没有 gang 插件；不可调度作业缓存打开）。另有消息变差、轮次的定义、失败路径多一轮打分、可用域回退四项 | `subagents/behavior-regression-analysis-round7.md`；探测和日志在 `subagents/behavior-round7/` |
| 独立复核 | 最终方案和第七轮的证据 | 见 §20.8 | `subagents/independent-review-round7.md` |

场景覆盖分析的发现及处置：

| 发现 | 处置 |
| --- | --- |
| 两个等待调度的作业互相反亲和，小作业先到时被排进大作业唯一放得下的域 | 列为解决不了的场景（§7.2.1），给出原因和可以加的评分项。不纳入本设计，是否纳入列为 §12.2 第 17 项 |
| 可以跨域的子组之间的反亲和，容量刚好、域大小不一时多数次序找不到；随机族的比例不能代表这种结构 | §7.2.2 写明反例、规模和"先选子域"的机制；§4.7.5 保持"没有保证"；§12.2 第 18 项 |
| preferred SubGroup 反亲和与"窄层在前"的先后没有写明 | 写成设计的规则并给出理由（§4.7.2），层序由插件声明（§4.9.3），需要批准（§12.2 第 15 项） |
| 分数高的域因节点级约束用不了时，试放次数与现行相同 | §7.2.6；G3 加了前提；队列的节点过滤并进 L（E1）；节点级的静态谓词是否也并进去列为 §12.2 第 19 项 |
| 资源必要条件应写明按"空闲加正在释放"计数 | 已写入 §4.2.3 |
| 原型一级的观察：没有 SubGroup 策略的作业，Job 级记录把空闲为 0 的机架记成"验证失败"而不是"被资源条件跳过" | 没有处理。原因没有追查；步骤 5 的验收要逐个场景检查记录的分类（§12.1"用户可见的文本没有原型"） |

可拓展性分析的十项调整及处置：

| 调整 | 处置 |
| --- | --- |
| 1 L 是唯一的节点视图，筛选、排序、验证、提名、驱逐模拟都用它 | 采纳：§4.9.1、§4.1；步骤 E1 |
| 2 资源必要条件做成扩展点 | 采纳：§4.9.2；步骤 E2 |
| 3 哪些作业进入选域流程由提供方决定 | 采纳：§4.9.2、§9；步骤 E2 |
| 4 分数按 L 计算；network-topology-aware 的装箱分不读传入的节点列表 | 采纳：§4.9.2、§9"域分数"一行；随 E1 |
| 5 排除的原因进同一条决策记录 | 采纳为要求：§9 新增一行、§8.6。没有原型 |
| 6 层序的合成规则 | 采纳报告的做法：插件给分组键，按配置的先后逐个比较（§4.9.3）；步骤 E3 |
| 7 筛选和排序放到框架层，按用途参数化 | 采纳：§4.9.2、§9；步骤 E4。没有原型 |
| 8 域状态的增量维护提前，并按视图分桶 | 部分：§8.3 的"规模"一行和 §10 末尾的降本项提到，没有改变它的排期 |
| 9 三类接不上的扩展写进非目标 | 采纳：§3.3、§8.5 |
| 10 同伴排除集、复合单元的接口按"随试放变化的可用节点提供方"来定 | 采纳：§4.7.6、§4.9.1 |

行为分析的发现及处置：

| 发现 | 处置 |
| --- | --- |
| R1 没有 gang 插件时，资源必要条件跳过 main 能放的候选（main 绑定 1 个 Pod，原型 0 个） | 设计规则：需要数取自验证用的同一个判定，没有插件给出下限时取 1（§4.2.3）。原型没有改，列入 §12.1；§11.1 加测试，§11.2 的 K25 |
| R2 不可调度作业缓存打开时，被跳过的候选不留拒绝记录，作业可能晚被唤醒 | 设计规则：记录不带节点键（§4.4）。原型没有改，列入 §12.1；§11.1 加测试，K26 |
| R3 被跳过时消息丢了域名和资源名 | 设计规则：消息带域名、资源和数字（§4.2.3）；§11.1 加测试，K29 |
| R4 节点级并列固定之后，分配成功但后续失败的作业没有换节点的机制 | 轮次的定义改为"此前被尝试放置的次数"（§4.3.8、§12.2 第 5 项）。按作业维护的轮次没有原型，列入 §12.1；K27 |
| R5 调度不了的作业每个周期多一轮域打分 | 列入 §12.1，给出可选的做法；§11.3 的基准加一项 |
| R6 可用域关掉之后，已跨域落位的作业补 Pod 可能没有候选（没有运行） | 列入 §12.1；§11.1 加测试，K30 |
| 用户可见的文本只有资源必要条件一句有原型；条件消息可能每个周期变化 | §12.1；§4.6 新增一条约束：名次、轮次和被重试的域不写进条件消息 |
| 建议的 17 个单元测试和 7 个 Kind 场景 | 归并进 §11.1 的两行和 §11.2 的 K25–K31 |

调研的结论用在 §8.1–§8.3 和 §8.6：队列过滤应当进筛选阶段（E1）；候选的名额在过滤之后计数（E4）；有试放的系统都把"提出候选"做成插件、把试放留作唯一的权威。

### 20.4 探测与结果

| 内容 | 结果 |
| --- | --- |
| RL9：关系约束一遍搜索，只用求解器判定（试验台分支的原型，混合族 1200 个、跨域族 600 个，九种配置，16200 次运行） | 混合族 400 个可行：逐个选域 348，本设计（预算 4）396，预算 16 时 399。跨域族 463 个可行：逐个选域 317，本设计 461。没有违反约束的放置，没有"无解却调度成功"，没有作业超过预算。任务试放：有合法放置的场景多 6%–7%；没有合法放置的场景，混合族多 1%，跨域族是 2.0 倍 |
| RL10：没有关系条目的作业不受这些机制影响（600 个场景） | 379 个调度成功；机制打开前后逐 Pod 落位相同，任务试放次数相同 |
| 场景覆盖分析的手工场景（main 的原型 5 组，试验台分支的原型 7 组） | 见报告；反例写入 §7.2 |
| 可拓展性分析的探测（main 的原型，6 个测试） | 队列只能用一个机架、32 个机架：三种流程落位都正确，多余的任务试放 31 次；三个阶段共用 L 之后 0 次。按域的配额：多余 93 次；做成必要条件的提供方之后 0 次。新的硬规则和评分项以测试插件接入，allocate 不改 |
| 行为分析的差分场景（未修改的 main 对 main 的原型，11 组） | 默认配置下落位相同；发现见 §20.3 |

日志：`evidence/round7/`，以及三个分析子代理各自目录里的 `logs/`。

### 20.5 最终方案是怎样生成的

`final-design/README.md` 由脚本从 `DESIGN.md` 和一组新写的章节拼成：沿用的章节（§2.1–§2.4、§3、§4.1–§4.6、§4.8、§5、§6、原 §7–§9、参考文献）逐处打补丁，去掉 dev-1.14 的内容并加入本轮的规则；新写或重写的章节是标题与 §1、§2 的引言、§2.5、§4.7、§4.9、§7、§8、§10.1、§10.2、§12 和三个附录。章节重新编号（原 §7–§10 变为 §9–§12）。生成之后用脚本检查：章节引用都能对上，表格列数一致，§12.2 的 19 项和 K1–K31 连续。脚本没有放进任务目录。

### 20.6 验证状态

- 证据是调度器单元测试级的探测、抽象模型上的实验，加子代理的读码和它们自己的探测。**没有创建 Kind 集群，没有构建镜像。** 任务状态保持 `IP`。
- SubGroup 亲和与反亲和的全部实测不在 main 上，在带这组 API 的分支的原型上；这组 API 进入 main 之后要重做。
- 设计里有规则、原型没有做到的：资源必要条件的需要数、消息和拒绝记录；按作业维护的轮次；用户可见的文本；§4.9 的扩展合同（只有分析子代理的原型改动，覆盖 L 和必要条件）。都列在最终方案 §12.1。
- 可拓展性的结论里，只有三项做过探测，其余是读码的判断；驱逐一侧只读了代码；规模没有测。

### 20.7 过程中的偏差

1. 对用户第 1 条说明的误读（§20.1），以及由此在 `DESIGN.md` 里加入、随后撤回的内容。
2. 机器在 11:05 UTC 重启，`/tmp` 被清空（§19.8）。第七轮重新建了九个临时 worktree。
3. 场景覆盖和可拓展性两个分析子代理用 `go test -overlay` 提供探测文件，没有按说明把文件拷进 worktree 再删除；worktree 因此没有被写入。场景覆盖分析超出了说明给的时间。
4. 任务开始时 `DESCRIPTION.md` 把 dev-1.14 写成"交叉核对的基线"，是当时的假设；第七轮按用户的说明在文件开头加了更正，原文保留。
5. Python 都通过 `uv run --no-project python` 运行，没有安装任何包。


### 20.8 独立复核（第七轮）

角色：独立复核。没有参与最终方案、探测和各份分析的编写。报告：`subagents/independent-review-round7.md`。

范围和方法：`final-design/README.md` 全文和第七轮的证据。新增或改动的数字逐项对日志和分析报告，派生的比例重算；抽查章节引用；按用户的两个评审角度（解决不了的场景、可拓展性）核对 §7、§8 与四份分析报告是否一致；读 main 的代码核对对扩展点的描述；读探测 RL9、RL10 的断言。没有运行测试。

结论：35 项发现，3 项 P1、16 项 P2、16 项 P3。§4.7.4、§7、§8.4 的数字，RL9、RL10 的断言，对 main 代码的描述都与出处一致；dev-1.14 不再被当作 base。

| 编号 | 发现 | 处置 |
| --- | --- | --- |
| F1（P1） | §6.4"两遍搜索调度成功的作业没有更多（395 对 394）"：两个数的配置不对等，按原句还读反了 | 改为同样带复用键的比较：两遍 395、461，一遍 396、461；注明任务试放的比较用的是不带复用键的一遍搜索 |
| F2（P1） | §5.6"结果来自最终的原型"：58 个包的结果来自前一版原型 | 改为如实的说法：最终原型上重跑了改到的 9 个包，开关全关和全开 |
| F3（P1） | 可用域关掉之后的行为，§9 写"实测"，§12.1 写"没有运行" | 两处统一：早先一版的原型上测过，最终的原型上没有重跑；附录 B 加一行 |
| F4 | gang 抢占、回收的候选域归哪一步，几处说法不同 | 统一归步骤 E4；步骤 6 一行、§4.4、§7.2.8、§12.1 同步 |
| F5 | §4.3.1、§4.2.2 写"层的先后由插件通过 gradient 给出"，main 上是框架按层号重排 | 改为框架合成：默认按层号，插件可以声明分组键 |
| F6 | 带 preferred SubGroup 条目的作业的 Job 级层序，适用对象和起步层几处不一；试验台跑的是范围更宽的规则 | 统一成一条规则并补全理由：只对 preferred 反亲和，从比较层的上一层起步，然后更宽，最后更窄；多条时取最宽的比较层；亲和不改层序。§4.7.4 注明那组测试不是对这条规则的验证 |
| F7–F11 | §7.1 四行的"解决"说过头；证据标注不区分 main 与试验台 | 四行拆开或加限定；证据增加"运行（试验台）"一种 |
| F12 | §7.2.1 去掉了"这就是用户场景的结构" | 补回；§1 的限制和 §12.2 第 17 项点名 |
| F13 | 没有列的一类：空闲的域与只能 Pipeline 的域并存 | 新增 §7.1 一行和 §7.2.9 |
| F14 | 不规则的拓扑从"未核实"变成了"直接可接"，保留意见被去掉 | §7.1、§8.3、§4.2.2 补回 |
| F15 | §7.2.4 两句话不准确；§7.2.5 归类不对 | 重写；§7.3 的类别改名 |
| F16 | §1"四项需要批准，其余相同"漏了 E1、E4 和层序 | 补全，"其余步骤"限定为步骤 2–5 |
| F17 | "三个阶段共用 L"里属于 E1 的部分正文没有标 | §4.1、§4.2.3、步骤 4 和步骤 6 两行写明哪一部分随哪一步 |
| F18 | 队列隔离、队列的搜索根标成"直接可接"；第二种提供方的接口形态前后不一 | 两行改正；§4.9.1 定下三种提供方都是独立的回调、对所有作业生效，并写明各由哪一步交付；§4.2.2 相应改写 |
| F35 | "硬约束落在 L 里就被遵守"只在 allocate 里成立；backfill 和逐 Pod 的抢占、回收不读 L | §4.9.1、§4.9.4、§1、G7、§8.1 改为限定在 allocate；§4.4、§7.2.8、§12.1 加入 backfill |
| F19–F34（P3） | 引用错位、"不改产品代码"、g 的说法不一、手工表的配置、"只有 4 个"、附录 B 的过时行、默认配置下的两处变差没有提、轮次的旧措辞、一条不会触发的断言、命题 4S 少一个限定等 | 逐条修改。两条没有改文档：RL9 里那条检查只防配置写错，文档没有引用它；重试次数取自原型自己的记录，§12.1 已写明。RL10 加了合法性检查并重跑：379 个调度成功，落位不同 0 个。新增 §12.2 第 20 项 |

**复查（处置之后）。** 独立复核对修改后的最终方案做了复查（报告第六节）：没有剩余的 P1；35 项里 34 项已解决，F35 部分解决（漏了两处措辞）。复查另提了 9 项，1 项 P2、8 项 P3，都已修改：§4.7.5"合法"一行限定到 allocate 给出的放置；§4.9.4 开头和 §1 的说法补上"在 allocate 里"和 E4；§4.4 的"也不改变它们"加上 E4 这个例外；§10.2 装箱分随步骤 6 和 E1 里先做的一步改；步骤 9 一行列出 Job 级的层序；§8.3 第一行与 §8.2 对齐；提供方的回调要返回原因，§11.1 加一条对普通作业生效的测试；§7.3 和 §7.2.9 补出处；附录 B 的 §6.4 一行补上 RL9。这 9 项修改之后又请复核确认了一次（报告第七节）：9 项都已按说明修改，没有剩余的 P1 或 P2；确认时指出附录 B 一处"上面一行"指错了行，已改成写明测试名。

### 20.9 清理

- 第七轮的九个临时 worktree（`/tmp/vc-r7-up0`、`-dev0`、`-up`、`-dev`、`-sc-up`、`-sc-dev`、`-ex-up`、`-bh-up0`、`-bh-up`）用 `git worktree remove --force` 删除并 `git worktree prune`。删除前核对过：四个带原型的 worktree 里没有残留的探测文件；分析子代理的原型改动保存在 `subagents/extensibility-round7/` 的补丁文件里。
- `/tmp/r7-run/`（运行脚本、测试二进制、状态文件、给复核准备的 diff）已删除。
- `evidence/round6/` 里的运行标记文件已删除；`evidence/round7/` 里只有三份日志。子代理目录里空的临时目录已删除。
- 独立复核自己留的草稿（复核当时的 `README.md` 副本和一份 diff）已删除。复核报告里的行号是复核当时版本的行号，与最终的 `final-design/README.md` 略有出入。
- `volcano/` 仓库：主工作区干净，仍在 `archive/topology-scheduling-refactor-20261105`@`b231f3ea0`，没有新增分支、commit 或 stash。本地分支 `design/004-topology-filter-rank-verify` 和它在 `origin` 上的同名分支都停在 `703f6c836`。
- 没有创建 Kind 集群，没有构建或加载镜像。Go 的缓存没有清理。
- 生成最终方案用的脚本和章节草稿在会话目录里，没有放进任务目录。

## 21. 第八轮：重试不再有配置的次数

日期：2026-11-15。仍处于提案阶段，`volcano/` 的实现代码没有改动。第八轮期间只改了本地的任务目录；结束后按用户的选择，把第六、七、八轮的内容推送到设计分支（§13 的第三次推送）。

### 21.1 输入

用户读了最终方案 §4.5 之后的两条消息（原话在 `DESCRIPTION.md`）：

1. "为什么会有一个hard code的重试次数"
2. "感觉这个次数不容易随规模决定，所以需要有一个更合理的设计，例如遍历完后发现无解（最差情况）"

对第 1 条，协调者当时的回答是：N 是配置项（建议 4），存在的原因是重试分不清"无解"和"顺序不对"，4 是经验值，不随子组个数和候选域个数变化。第 2 条要求换掉它：结束条件由规则本身给出，范围随规模变化，最差情况是试完仍然无解。

### 21.2 结论与设计上的变化

**新的规则**（`final-design/README.md` §4.5，证明在 `THEORY.md` §6.3）：

1. 触发条件、可用节点相同的候选域只重试一个、容量门槛不变。候选域从窄到宽逐个试到结束，不再为最宽的候选域预留次数。
2. 每个候选域维护一个只增不减的提前集合。被挡住的子组加入；集合排在最前，内部层上限窄的在前，上限相同的最近被挡住的在前；其余子组保持队列里的先后。已经在集合里的子组又被挡住时前移：这一次被挡住的提前成员此后都按集合里最窄的层上限参加排序，排到集合的最前。
3. 同类的子组成倍提前：一类里已经有成员提前过、又有新的成员被挡住时，这一类在提前集合里的个数翻倍。同类指同一个策略、并且待调度的 Pod 在调度器看来相同；比较的字段参照 kube-scheduler 的 Pod 签名；标签只比较本周期里有选择器读的键。
4. 结束：试放成功；提前过的子组又被挡住而无法前移（它前面的提前成员都与它同类）；一次重试失败而没有子组被挡住（弹性作业）；排在最前的子组在空的候选域里也放不下；步数达到 D。
5. 不做没有用的试放：只差在同类子组先后的顺序只试一次；计数条件不通过的候选域不重试。
6. 没有配置的次数。一个候选域里的重试次数不超过 D = 各类 1 + ⌈log₂ m⌉ 之和，D 不超过子组个数 k。D 是提前集合长满最多需要的步数，前移不提高它。

**能保证什么。** 任务规格相同、子组大小相同、要求全部任务都放下的作业，候选域里有合法放置时重试一定成功（定理 5′）。离开这一类没有保证，不可调度的消息仍然写"没有找到"。

**这条规则是怎样定下来的。** 每一步都先在抽象模型上试，再在原型上量，被替换的做法留在原型里作为对比的开关。第 1–8 步在提案阶段，第 9–11 步是独立复核之后做的，第 12、13 步是复查之后做的，第 14 步是第三遍复查之后做的（§21.9）。表里的数字是各步当时测到的；最终规则的数字见 §21.5 和 `final-design/README.md` §4.5.4。

| 步骤 | 做法 | 结果 | 去留 |
| --- | --- | --- | --- |
| 1 | 去掉预算，"提到最前"直到顺序重复 | 模型：链状例子 16 个子组 20702 次；无解的同质容器 32 个子组最多 624 次。原型：24 个子组的一个作业 241 次，36 个子组时几分钟不结束 | 不可行 |
| 2 | 提前集合只增不减，按约束从紧到松排；每次只加被挡住的子组 | 同质类上完备（证明）；一个候选域至多 k 次。两族与求解器对照的场景比预算 4 漏得少、重试也少 | 保留为骨架 |
| 3 | 提前集合怎样增长：逐个、整类、同类第二次被挡就整类、成倍 | 逐个最全但次数随 k 线性增长；整类最省但 36 个子组时不比预算 4 多调度；成倍居中 | 取成倍；其余列入 §12.2 第 3 项 |
| 4 | 只按约束排一次 | 漏解明显多（15 和 10 个，预算 4 是 5 和 1 个） | 不采用 |
| 5 | 只差在同类子组先后的顺序只试一次 | 调度成功的作业数不变，重试更少 | 采用。提案分析指出它不是无损的，写进 §12.1；同质类上不受影响（`THEORY.md` 引理 L，第 9 步之后补的） |
| 6 | 提案分析建议的三项：计数条件、不重复试过的顺序、提前过的子组又被挡住就结束 | 分析子代理用 overlay 测过；并入原型后重测：调度成功的作业数不变，争用场景的重试减半 | 采用（第二项已被第 5 步覆盖；第三项在第 10 步改了） |
| 7 | 提前集合内部上限相同时怎么排：请求量大的在前，改为最近被挡住的在前 | 十组场景里两种排法相差很小。行为分析的手工场景按请求量排是 0/3，按最近被挡住的排是 3/3 | 取"最近被挡住的在前"；同时免去定义多资源下的"请求量" |
| 8 | 键里加"通过资源筛选的候选个数" | 模型里各子组能用的节点不同时有用；原型的场景里加不加结果相同 | 不采用 |
| 9 | 同类的判定：从"同一个策略、待调度任务数相同"改为"同一个策略、规格相同" | 独立复核发现：`final-design/README.md` §2.3 的例子在原判定下 0/2（两个子组同策略、一个带 nodeSelector，被当成同类，唯一该试的顺序被当成试过）。改后 2/2；T1–T3 里各规则调度成功的作业与改前相同 | 采用。同时发现试放会写 Pod 的 `spec.nodeName` 而撤销时不清，比较规格不能看这个字段（写进 §12.1） |
| 10 | 提前过的子组又被挡住：直接结束，改为在同上限之内前移（前面有规格不同的成员时） | 独立复核指出各子组能用的节点不同时旧规则比预算 4 差。新增的节点池场景族（602 个可行）证实了：直接结束漏 49 个，预算 4 漏 23 个；前移之后漏 8 个，预算 4 能调度的它都能调度。同质类上不起作用（没有规格不同的同上限成员） | 采用。直接结束作为更省的取法列入 §12.2 第 3 项 |
| 11 | 步数的上限：前移之后提前集合可以不增长，需要一个上限。试了子组个数 k 和 D | 取 k：36 个子组时比取 D 多调度几个作业，任务试放明显更多，一个候选域里重试到 36 次。取 D：上限就是没有前移时的上限 | 取 D；k 列入 §12.2 第 3 项 |
| 12 | 同类的比较加上标签（去掉 `matchLabelKeys` 的键）和镜像 | 复查发现：不比较标签时，两个子组只差一个标签、而集群里一个运行中的 Pod 对它反亲和的场景是 0/2；"照搬 kube-scheduler 的 Pod 签名"的说法也与来源不符。改后 2/2；随机场景的结果不变（探测里同一个策略的子组标签只差 `matchLabelKeys` 的键） | 采用。与签名的三处不同写进 §4.5.1。标签的比法在第 14 步又改了 |
| 13 | 前移是否跨层上限：只在同上限之内，改为排到提前集合的最前 | 复查指出"跨层上限会破坏保证"的理由不成立，并用 overlay 量了跨层上限的变体。并入原型后在全部探测上重测，与复查的数字逐格相同：T2、T3 多调度 6 个作业，没有少调度的；十组场景里"预算 4 能调度而本设计不能"的作业从 3 个变成 0 个；36 个子组时任务试放多 3% 和 7% | 采用。不跨层上限的取法列入 §12.2 第 3 项 |
| 14 | 标签怎么比：从"全部标签去掉 `matchLabelKeys` 的键"改为"只比较本周期里有选择器读的键" | 第三遍复查发现：Job 控制器给 vcjob 的每个 Pod 写序号标签 `volcano.sh/task-index`（main `pkg/controllers/job/job_controller_util.go:149`），第 12 步的做法使任何 vcjob 的子组各自成类，成倍提前和"只试放一次"都不起作用，D 等于子组个数。探测没有发现，是因为探测里的 Pod 是手工建的，没有这个标签。kube-scheduler 里只有 InterPodAffinity 把标签放进签名，理由正是"已有 Pod 的亲和条目可能选中它"（v1.37.1 `interpodaffinity/plugin.go` 的 `SignPod`），所以只比较选择器读的键与它的出发点一致。改后：第八轮探测的 Pod 都按控制器的做法打标签；手工场景 T16 里成倍提前仍是 1、2、4 和 1、2、4、8，只有一类子组而无解的作业不发起试放（整体比较标签时提前集合逐个增长，3、12、36 个子组各 2、11、35 次试放，任务试放 1.7、4.2、10.4 倍）；各族随机场景和试验台的结果与改前逐格相同 | 采用。插件直接读的标签和注解怎样声明、默认拓扑分布约束用到的选择器怎样并入、按键还是按选择器比较，列入 §12.2 第 3 项；有插件没有声明时每个子组自成一类（第四遍复查之后加的兜底）；原型只收集了 Pod 的选择器 |

**与第七轮的设计相比变了什么。**

- 没有预算 N，没有"留一次给最宽的候选域"，没有"发起即计数"的讨论，没有"搜索未完成"的状态和文本，也不再有"预算用完的作业不可缓存"这一条。走满 D 步是规则规定的结束方式之一，记在结束原因里。§4.4 另有一条新的不可缓存规则，理由不同：重试里做过试放而仍调度不了的作业不缓存，因为重试的结论不是无解的证明。
- 多了计数条件（`THEORY.md` 命题 5C）、同类的定义、前移。
- 重试之后仍调度不了的作业：两族与求解器对照的场景从 5、1 个降到 4、0 个；36 个子组、埋入了合法放置的 120 个场景从 19 个降到 8 个；节点池各不相同的 602 个可行场景从 23 个降到 8 个。
- 逐个场景比较，十一族场景里预算 4 能调度的作业新规则都能调度；新规则另外多调度 44 个（T1–T3 的十组）和 15 个（节点池一族）。
- 成本。全部场景的任务试放相对预算 4：6 个子组以内的两族是 0.97 和 0.98 倍；去掉埋入的放置的四组是 0.87、1.05、1.14、1.39 倍；埋入了合法放置的四组是 1.02、1.06、1.09、1.26 倍，多调度 2、5、9、11 个作业。一直调度不了的作业上更高：36 个子组时每个周期的任务试放是不重试的 3.7 到 5.1 倍、预算 4 的 1.9 到 2.5 倍（`final-design/README.md` §4.5.5）。
- 运维能调的量从"开关 + N"变成只有开关。是否另设周期级的保险列入 §12.2 第 3 项，建议先不设。

**文档上的改动。** `final-design/README.md`：§4.5 重写（六小节）；摘要、§3.1、§3.2、§4.1、§4.4、§4.6、§4.7、§4.9、§5.3、§5.6、§6、§7、§8–§12、参考文献和三个附录里与重试有关的地方一并改了；§12.2 第 3 项改写（七点），新增第 21、22 项；§11.2 新增 K32–K39；§4.4 给重试加了一条不可缓存的规则；§4.9.2 加了一行（插件声明自己读的 Pod 标签和注解）。`THEORY.md`：新增 §6.3、§9.3，其余几处加了指向。

### 21.3 子代理参与记录（第八轮）

四个角色各由一个独立的子代理承担，协调者不兼任。提案分析、调研、行为分析在提案阶段并行运行；独立复核在文档改完之后运行，记录在 §21.9。三份提案阶段的报告针对的是当时的草案；之后规则又改过（§21.2 第 5–14 步），下面"处置"一列写的是最终的状态。

**提案分析**（`subagents/proposal-analysis-round8.md`；脚本和输出在 `subagents/proposal-analysis-round8/`）。任务：核对终止和完备性的证明，在模型上找反例，分析成本，比较备选方案，评估验证计划。

| 编号 | 结论 | 处置 |
| --- | --- | --- |
| A1–A3 | 终止界"每个候选域至多 k 次"成立并且能达到，写成 k−1 是错的；同质类上的界 k − m_q 也能达到 | 采纳。`THEORY.md` 定理 5′；最终的上限是 D ≤ k。A3 的族做成了手工场景（T11）和 Kind 场景 K36 |
| A4、A5 | 证明只依赖"提前集合内部层上限窄的在前"和"其余子组排在后面"；把别的量排在层上限之前会破坏完备性（有反例） | 采纳。写进 §4.5.3、§4.5.4；前移只在同一个层上限之内进行。A5 的反例列为 §11.1 的对照用例 |
| A6 | "排在最前的子组也放不下"在子组内任务大小不同、或谓词依赖本作业其他 Pod 时不是证明。一个提前过、单独也放不下的子组排不到最前时，逐个的梯子会白跑 k−2 次 | 采纳。后一点由"提前过的子组又被挡住而无法前移就结束"、步数上限和计数条件限制；前一点写进 `THEORY.md` §6.3 的表 |
| A7 | 弹性作业不在保证之内；4 个子组的反例；只对必需的子组做梯子在模型里不漏 | 采纳为限制和待决定项：§4.5.3、§7.2.4、§12.1、§12.2 第 21 项。没有做原型。反例列为 §11.1 的刻画测试 |
| A8 | 保证不覆盖的八种情形；"遍历完"只在同质类上等于无解，消息仍应写"没有找到" | 采纳。§4.5.3、§7.2.4；§4.6 的消息规则不变 |
| A9 | 原型与草案的四处不一致：请求量只算 CPU；没有去重；首位失败只看最前面；类是按候选域算的 | 第一处因第 7 步不再需要请求量；第二、三处已并入原型；第四处与设计一致。原型与设计仍有的差别写进 §12.1 |
| B1–B8 | 模型实验：同质类的穷举；最小反例（梯子漏、"提到最前"找到，以及反过来）；键和其余子组的排法；最坏次数；无解容器上的增长；`termination.py` 的三处口径问题；预检查是必要条件 | 采纳。`termination.py` 的"整类"改为按可互换的类；数字以重跑的日志为准。B7（t4 里需要重试的容器很少）注在 `THEORY.md` §6.3 的表下。B2、B3 的最小反例列为 §11.1 的刻画测试 |
| C1–C3 | 成本：最坏 d_r·k 次 Job 级试放；36 个子组时逐个的梯子明显贵于预算 4 | 采纳。这是改用成倍提前的原因（第 3 步） |
| C4、C5 | 三项改进：资源计数必要条件；不重复试过的顺序；提前过的子组又被挡住就结束。十组场景里不少调度一个作业 | 采纳并并入原型（第 6 步）。计数条件用的是分析子代理的实现。第三项在节点池各不相同的场景上代价很大，第 10 步改成了"无法前移时才结束" |
| D1、D2 | 推荐逐个的梯子加三项改进；成本优先时的次选是两步梯子 | 部分采纳。骨架和三项改进采纳；增长方式取了成倍，它在分析之后才加入，介于两者之间。逐个和两步列入 §12.2 第 3 项 |
| D3 | "可互换的顺序只试一次"假设试放结果只取决于类的先后，而子组级的并列键以子组 UID 为范围，假设不严格成立。补救：重试里并列键按类取 | 采纳为限制：§12.1、`THEORY.md` §6.3；补救办法列入 §12.2 第 3 项第六点 |
| D4 | 什么会改变推荐：真实规模的基准、弹性作业是主要负载、补上"各有节点池"的场景之后的结果 | 第三点在独立复核之后做了（T8），结果确实改变了规则（第 10 步）。前两点记入 §12.2 第 3、21 项和 §11.3 |
| E1–E12、KE1–KE6 | 建议的单元测试和 Kind 场景 | 并入 §11.1 的"重试"一行和 K4、K5、K23、K24、K32–K37。KE2 即 K36；E10、E11 是 §11.1 的刻画测试。没有逐条对应编号 |

剩余风险（报告第 7 节）：逐节点的计数检查没有在原型上用求解器逐个核对被跳过的候选域；真实规模的成本没有测；弹性作业只有模型和读码；键的其余分量证据不足。

**调研**（`subagents/retry-termination-research-round8.md`，R1–R22，带固定版本的链接）。任务：文献和同类系统里，重排与修复式的搜索靠什么结束。

| 结论 | 处置 |
| --- | --- |
| 两类做法都有先例。靠结构结束的：有限枚举、进度单调的循环、有限差异搜索。靠配置次数的：SWO（实验用 1000 次迭代）、Slurm 回填、YuniKorn 抢占、kube-scheduler 的节点抽样 | 写进 §4.5.4 的"同类系统与文献" |
| 最接近的先例是 Slurm 的 `common_topo_eval_nodes`：先正常选，失败后逐个去掉资源最少的节点再试，次数不超过候选节点数，没有配置项 | 同上 |
| SWO 的原文承认会陷入循环，靠随机化、重启和固定迭代次数结束 | 同上 |
| 没有找到与"提前集合只增不减、内部有序"相同的算法或名称 | 终止和保证由 `THEORY.md` §6.3 自己证明，文中写明 |
| 同类系统大多在整个周期上另设时间或数量的上限 | 列为待决定：§12.2 第 3 项 |
| KEP-4671 写明默认算法可能漏掉换个顺序就能找到的放置；YuniKorn 区分"次数用完"和"无济于事"两种原因 | 支持 §4.6 的"没有找到"的写法 |
| 没有系统默认按约束松紧给 SubGroup 排序 | 支持"只在失败之后才调整先后" |

检索的空白（报告第 5 节）：dom/wdeg 的原文没有打开；Edmonds 等三篇只核实了元数据；Mesos、Omega、Firmament 没有查；KAI 和 Kueue 的两处沿用了前几轮的结论，没有复核。同类的判定所参照的 kube-scheduler Pod 签名（KEP-5598）是协调者在独立复核之后直接读 main 所用版本的源码得到的（`k8s.io/kube-scheduler` v0.37.1 `framework/interface.go`，`k8s.io/kubernetes` v1.37.1 各插件的 `SignPod`），不在调研报告里。

**行为分析**（`subagents/behavior-regression-analysis-round8.md`，C1–C27；探测和日志在 `subagents/behavior-round8/`）。任务：前后行为对照、不可调度作业缓存、边界情况、相对上一版的回退、回归覆盖。分析针对的是当时的草案（逐个的梯子，按请求量排）。

| 编号 | 结论 | 处置 |
| --- | --- | --- |
| C1、C2 | N 去掉之后运维只剩开关；遗留的预算键会被静默忽略，但 N 从未发布 | §12.1 新增"重试没有可调的量"；保险列入 §12.2 第 3 项 |
| C3 | 消息只能写"没有找到"；次数和域名不要写进条件消息 | 采纳。§4.5.1、§4.6 |
| C4 | 日志、指标、决策记录的格式；每个候选域恰好一个结束原因 | 采纳。§4.5.1、§4.6、§11.2。独立复核之后原型也记录了结束原因，探测断言每个候选域恰好一个 |
| C5 | 逐个的梯子的失败路径成本随子组数增长：相对预算 4 是 1.0、1.3–1.6、1.8、2.6–2.7 倍（≤ 6、12、24、36 个子组），口径是两种规则都调度不了的作业 | 这是改用成倍提前、并入计数条件的原因。最终规则按同一口径重测：相对预算 4 是 0.8–1.3、1.1–1.6、1.3–2.0、1.9–2.5 倍（§4.5.5）。提交独立复核的那一版用的是全部场景的口径而没有说明，复核指出后改正（IR8-3） |
| C6 | 2.3% 的重试用了本候选域里试过的完整顺序 | 已由"可互换的顺序只试一次"覆盖 |
| C7–C10 | 梯子失败的作业 92%–99% 仍不可缓存；重试的拒绝记录必须并入（原型已做）；被资源结论跳过的候选域要写不带键的记录（原型缺） | 采纳。撤掉了"失败的作业可以进缓存"的说法；规则写进 §4.4、§9、§12.1。协调者另加了一条：重试里做过试放而仍调度不了的作业写不可缓存的标记，因为重试的结论不是无解的证明，并列轮次变了之后可能成功（原型没有做） |
| C11 | 未修改的 main 上，总量筛选去掉的候选域不留拒绝记录，会漏唤醒 | 写进 §9 和 §4.4。没有向上游报告，是否报告由用户决定 |
| C12–C18 | 边界情况：无解的严格 gang、弹性、并列轮次、`MinSubGroups`、带剩余任务回到队列的子组、已有 Pod 在运行、只能 Pipeline。没有错误结果、死循环或残留状态 | 记录。C15（"必须放下的子组"的定义）写进 §4.5.1、§11.1 和 §12.1；C16（回到队列的子组剩余任务放不下算被挡住）写进 §4.5.1 的定义 |
| C19 | §4.7 有两处文字依赖预算或"被挡的成员成为第一个成员" | 采纳。§4.7.2 两行重写；§10.1 改写。"换域"的动作怎样与新规则配合在独立复核之后补上（IR8-15） |
| C20 | 排序键的多资源规则没有定义 | 第 7 步之后不再需要请求量 |
| C21–C24 | 提名、Pipeline、放不下的子组排不到最前、作业同时出现在两个阶段 | C23 由结束条件和计数条件限制；其余记录 |
| C25、C27 | 逐个的梯子相对预算 4 有 3 个回退（892 个进入重试的作业）；手工场景 B5；把顺序换成"最近被挡的在前"后回退为 0 | 采纳。这是第 7 步的来由。最终规则重测：B5 调度成功；十组场景里没有预算 4 能调度而它不能的作业，反过来 44 个，写进 §4.5.4、§7.2.4 |
| C26 | 两者都调度的作业 204 个里 197 个逐 Pod 相同；1 个落在更窄的层 | 记录；K35 覆盖"不为最宽的候选域预留" |
| U1–U16、K4/K5/K23/K24 的替换、K32–K35 | 建议的回归覆盖 | 并入 §11。U3（把已知的漏解固定成刻画测试）在独立复核之后补进 §11.1 |

剩余风险（报告第 7 节）：真实规模的周期耗时；上百个子组的作业；记录的键超过 256 个之后多出来的唤醒；关系约束下的重试只做了静态分析；没有在 Kind 上运行。

### 21.4 原型改动（第八轮）

`probes/prototype-round8-upstream-master-d423e427c.patch`（main；已核对能在干净的 `d423e427c` 上应用）和 `probes/prototype-round8-dev-1.14-7947e8756.patch`（试验台）。它们在第六轮的补丁上只改了重试，全部由开关选择，缺省仍是第六轮的行为：

| 开关（探测设置的字段 / 环境变量） | 取值 |
| --- | --- |
| `repairRule` / `VC_PROBE_REPAIR_RULE` | 空：把被挡住的子组提到最前，配置预算。`double`：成倍提前（设计）。`ladder`：每次只加被挡住的子组。`twostep`：同类第二次被挡就整类提前。`class`：整类一起提前。`sorted`：只按键排一次 |
| `repairKey` / `VC_PROBE_REPAIR_KEY` | `limit-recent`：层上限窄的在前，其次最近被挡住的在前（设计）。空：层上限、请求量大的在前、队列顺序。`recent`：只按最近被挡住的排。`hosts`（只在 main）：层上限之后加候选个数 |
| `repairDedup` / `VC_PROBE_REPAIR_DEDUP` | 可互换的顺序只试一次 |
| `repairStop` / `VC_PROBE_REPAIR_STOP` | 提前过的子组又被挡住而无法前移就结束 |
| `repairPrecheck` / `VC_PROBE_REPAIR_PRECHECK` | `nodes`：计数条件，按域汇总加逐节点（设计）。`domain`：只按域汇总 |
| `repairClass` / `VC_PROBE_REPAIR_CLASS` | 空：同一个策略、Pod 在调度器看来相同（设计）。`count`：同一个策略、待调度任务数相同（第一版，留作对照）。`uid`：每个子组自成一类 |
| `repairReblock` / `VC_PROBE_REPAIR_REBLOCK` | 空：提前过的子组又被挡住时前移到提前集合的最前（设计）。`limit`：只在同上限之内前移。`end`：直接结束 |
| `repairSteps` / `VC_PROBE_REPAIR_STEPS` | 空：步数上限 D（设计）。`subjobs`：子组个数 |
| `repairLabels` / `VC_PROBE_REPAIR_LABELS` | 空：只比较本周期里选择器读的标签键（设计）。`all`：全部标签去掉 `matchLabelKeys` 的键（第 12 步的做法，留作对照） |

原型为每个候选域记录一条结束原因（`DecisionTrace.RepairEnds`：次数、原因、提前集合、步数上限），探测用它断言。计数条件的实现取自提案分析子代理的变体（`subagents/proposal-analysis-round8/go-variants/`）。原型与设计的差别见 `final-design/README.md` §12.1"重试的原型与设计的差别"。

### 21.5 探测与结果

日志都在 `evidence/round8/`，全部来自最终的原型（复查之后第三次重跑）。main 上的每个测试单独一个进程；T1 的两族各一个进程。

| 探测 | 内容 | 结果 |
| --- | --- | --- |
| `theory/termination.py`（t1–t6） | 抽象模型：同质类、子组大小不同、各子组能用的节点不同、8–32 个子组的有解与无解容器、链状例子 | `THEORY.md` §6.3 的表 |
| `TestProto8T1Mixed`、`TestProto8T1Contention` | 两族与求解器对照的场景，16 种规则；逐个场景与设计比较 | 设计：混合 982 个可行漏 4 个，争用 410 个漏 0 个；重试 224 和 398 次（预算 4：339 和 790 次） |
| `TestProto8T2ScalePlanted`、`TestProto8T3ScalePerturbed` | 3 个策略、6–36 个子组，各 120 个场景；埋入合法放置，以及去掉它 | 设计调度成功 116 / 113 / 115 / 112 和 47 / 55 / 74 / 90（预算 4：114 / 108 / 106 / 101 和 47 / 53 / 70 / 81）；一个候选域里最多 6 / 9 / 12 / 15 次，即 D |
| `TestProto8T8NodePools` | 各子组的节点池不同，1000 个场景，602 个可行（匹配算法判定） | 设计漏 8 个；预算 4 漏 23 个；不前移漏 49 个；预算 256 漏 0 个 |
| `TestProto8T4PerLayer` | 换层之前先重试 | 层比必要的宽的作业 12 → 2；18 个作业落位改变；成功路径任务试放多 1.9% |
| `TestProto8T5HomogeneousClass`、`…Hard` | 同质类 4000 个场景，两种初始顺序 | 设计不漏解（断言）；预算 4 漏 2、2、2、0 个；8000 次运行里 92 次靠重试才成功 |
| `TestProto8T6KeyBlindScenario` | 行为分析的手工场景 B5 | 设计 3/3（断言）；按请求量排 0/3 |
| `TestProto8T9ContentionExample` | `final-design/README.md` §2.3 的例子，两个 Pod 的任务角色相同、只差 nodeSelector | 设计 2/2、2 次重试（断言）；同类只按策略和任务数判定时 0/2 |
| `TestProto8T10ElasticEndsWhenNothingIsBlocked` | 弹性作业，一次重试失败而没有子组被挡住 | 以这个原因结束（断言） |
| `TestProto8T11GrowthBeforeSuccess` | 一个可跨机架的子组加 4 个、8 个限机架的同类子组 | 设计恰好 3、4 次重试后成功，提前集合 1、2、4 和 1、2、4、8（断言）；预算 4 在 8 个时失败 |
| `TestProto8T12RetryLeavesNoTrace` | 重试失败后的失败信息；弹性作业重试成功后的落位记录 | 与不重试时相同；没有残留（断言） |
| `TestProto8T13NodePoolsMoveAfterBlockedAgain` | K37 的场景：提前过的子组又被挡住之后前移 | 设计恰好 3 次重试后 3/3（断言）；直接结束时 0/3（断言） |
| `TestProto8T14LabelDecides` | 两个子组只差一个标签，一个运行中的 Pod 对它反亲和 | 设计 2/2（断言）；同类只按策略和任务数判定时 0/2。只去掉标签这一项比较时同样 0/2（复核者的日志 `subagents/review-independent-round8/ir8h-class-fields-discriminate.log`） |
| `TestProto8T15MoveAcrossTierLimits` | K38 的场景：又被挡住的提前成员要排到层上限更窄的成员之前 | 设计恰好 3 次重试后 3/3（断言）；前移不跨层上限、直接结束都是 0/3（断言） |
| `TestProto8T16ControllerLabels` | Pod 带 Job 控制器的序号标签：成倍提前的场景；一个策略、Pod 相同而无解的作业（3、12、36 个子组）；键的集合 | 设计：提前集合 1、2、4 和 1、2、4、8，无解的作业 0 次重试（断言）。整体比较标签：4 次和 8 次重试，无解的作业 2、11、35 次（断言）。运行中的 Pod 的亲和、反亲和、拓扑分布条目用到的 6 个键都收集到（断言） |
| `TestProto8T7MultiJobSession` | 600 个多作业会话 | 比现行多调度 29 个作业，没有会话减少，7 个会话一增一减 |
| `TestRelRL11TerminationMixed`、`…Spanning`、`TestRelRL12HandScenariosWithLadder`（试验台） | 带 SubGroup 关系约束的作业 | 混合族 400 个可行：设计漏 2 个（预算 4 漏 4 个，预算 16 漏 1 个）；跨域族 463 个可行：设计漏 2 个（预算 4 和 16 相同）。重试 637 和 73 次（预算 4：972 和 196 次；前移不跨层上限时 597 和 67 次，调度成功的作业相同）。手工场景的结果与提交复核时相同。`final-design/README.md` §4.7.4 |
| 现有单元测试，改到的 9 个包 | 开关全关；排序 + 资源必要条件 + 重试；再加可用域 | 9 个通过；9 个通过；8 个通过，失败的是已知的 `TestNominationFastPathMatchesPluginGradients` |

第八轮各探测的 Pod 都按 Job 控制器的做法打了标签（作业名、命名空间、逐 Pod 的序号 `volcano.sh/task-index`；`probes/common/` 的 `probeLabelLikeJobController`，由 `probes/termination-common/` 和试验台的第八轮探测打开）。

T1、T2、T3、T8 和试验台的 RL11 断言：放置合法；严格 gang 没有部分落位；求解器判定无解时没有调度成功；正常搜索能调度的作业落位不变；每个候选域的重试次数不超过上限；每个候选域恰好结束一次；不设预算的规则不报告"搜索未完成"。T5 断言前两条、上限和不漏解。T4、T7 只断言放置合法和"求解器判定无解时没有调度成功"。最终一轮运行里这些断言没有失败。

上限的断言有两层。`checkRepairEnds` 拿重试次数与原型自己记录的 D 比，各探测都有。由测试按场景的结构另算的 D 只在 T2、T3、T5、T8、RL11 里有（这些场景里同一个策略的子组 Pod 相同）；T1 另算的只是子组个数；T4、T7 和手工场景没有另算，手工场景断言的是确切的重试次数。

### 21.6 最终方案是怎样生成的

与第七轮相同，由脚本从工作稿 `DESIGN.md` 和各节的源文件生成（会话目录里的 `r8_build_final.py` 和 `r8_final/`，在 `r7_*` 的基础上加了第八轮的替换），生成后用 `r8_check_final.py` 检查：章节引用都能解析；表格列数一致；待决定事项编号连续（22 项）；Kind 场景编号连续（K1–K39）。§4.5 里的表格和由日志推算的数字由 `r8_gen_sec45.py` 直接从 `evidence/round8/` 的日志生成，不手抄。`THEORY.md` 的改动由 `r8_theory_apply.py` 一次性应用。

### 21.7 验证状态

- 没有改实现代码，没有做 Kind 验证。全部证据是调度器单元测试级的原型探测和抽象模型。
- 规模：与求解器对照的场景不超过 8 个子组、20 个节点；更大的场景不超过 36 个子组、64 个节点，靠预先埋入合法放置来保证可行。上百个子组的作业没有测，周期耗时没有测，只数了任务试放次数。
- 带关系约束的作业只在试验台分支上测过。
- 同类的判定里，插件声明自己读的标签和注解、默认拓扑分布约束用到的 Service 等的选择器没有原型，原型只收集了 Pod 的亲和、反亲和条目和拓扑分布约束的选择器。探测的 Pod 带的是控制器的三个标签，不是由真实的 Job 控制器创建的。
- 弹性作业只有三个手工场景。各子组的节点池不同的场景只有一族（4 到 8 个子组、每个子组一个 Pod）。每个子组自成一类而子组又多的作业（Pod 带 PVC 或 ResourceClaim）没有场景。

### 21.8 过程中的偏差

- **规则改了几次。** 草案先是"逐个的梯子、按请求量排"，三个分析子代理拿到的是这一版。之后按它们的结论和补测的数据，依次加了可互换的顺序只试一次、成倍提前、提前过的子组又被挡住就结束、计数条件，并把上限相同时的排法换成最近被挡住的在前。独立复核之后又改了三处：同类的判定、提前过的子组又被挡住时前移、步数的上限（§21.2 第 9–11 步）。复查之后再改两处：同类的比较加上标签，前移可以跨层上限（第 12、13 步）。第三遍复查之后再改一处：标签只比较有选择器读的键（第 14 步）。每次改动之后全部探测都重跑。所以四份子代理报告里的数字对应的都是当时的版本；最终规则的数字以 `evidence/round8/` 为准。
- **提交独立复核的那一版有一个阻塞性的错误**（IR8-1）：设计文档自己的例子在当时的原型上调度不了。原因是协调者只在随机场景上核对了"只试一次"不改变结果，而这些场景里同一个策略的子组 Pod 都相同；手工例子没有用最终的开关重跑。改正之后，手工例子都进了带断言的探测（T9–T12）。
- **第三遍复查又发现一个阻塞性的问题**（IR8-26）：整体比较标签使 vcjob 的每个子组自成一类。原因是探测里的 Pod 都是手工建的，没有控制器写的逐 Pod 标签，随机场景和手工场景因此都看不出来。改正之后，第八轮探测的 Pod 一律按控制器的做法打标签。
- **探测中途卡住。** 36 个子组的场景里，Pod 数超过 100 的作业调度不了时，测试框架的事件记录器（容量 100，没有消费者）会阻塞会话。goroutine 转储确认之后，生成器把每个作业的 Pod 数限制在 100 以内。这是测试框架的限制，不是产品问题。
- **一次启动失败。** 后台运行脚本与它的创建放在同一批调用里，脚本还没写好就启动了。重新启动即可，没有留下文件。
- **运行中的探测被主动中止了几次**，原因分别是：不设预算的"提到最前"在 36 个子组时不结束；测试框架阻塞（上一条）；规则改动之后旧的运行已经没有用（提案阶段一次，独立复核之后三次，都在试验台上）；T1 在加了一行对照之后内存不足（测试框架每个会话留下约 1 MB，两族共 35200 个会话），进程不断输出调用栈，日志写到 1.9 GB 时被中止并删除，之后 T1 的两族各用一个进程。中止试验台上的运行时，探测文件的副本留在了 worktree 里（清理的钩子没有执行），每次都手工删除后再启动。另有一次运行因为探测文件先于原型更新而编译失败。日志都以最后一轮完整的运行为准。
- **分析子代理的 worktree 在它们运行期间被同步过一次**（原型加了新的开关）。两份报告都写明了自己基于哪个版本。
- **协调者有一次用了 `python3` 做算术**，没有经过 `uv`。只是一行表达式，没有安装或修改任何东西。

### 21.9 独立复核（第八轮）

`subagents/independent-review-round8.md`；复核者自己的探测、模型和日志在 `subagents/review-independent-round8/`。复核者没有参与方案、原型、探测和文档的编写。复核的对象是当时的版本：提前过的子组又被挡住就结束，同类按"同一个策略、待调度任务数相同"判定。

结论：设计回答了用户的问题，§4.5 里没有配置的次数；定理 5′ 和命题 5C 逐步核对没有找到反例。但当时的版本不能交给用户：1 个阻塞项，9 个应当修的问题，8 个次要问题。全部采纳。其中 IR8-1 和 IR8-7 改了规则本身（§21.2 第 9–11 步），原型、探测、模型、日志和两份文档随之重做。

| 编号 | 级别 | 问题 | 处置 |
| --- | --- | --- | --- |
| IR8-1 | P1 | `final-design/README.md` §2.3 的例子在最终原型加全部开关时是 0/2：同一个策略的两个子组、一个带 nodeSelector，被当成同类，重试的顺序被当成试过。§4.5.2 的表、§4.6 的样例输出、K4 都与它矛盾 | 采纳。同类改为"同一个策略、Pod 在调度器看来相同"，字段参照 kube-scheduler 的 Pod 签名，拿不准的按不同类（复查之后又加上标签，见下）。原型改了，旧的判定留作对照开关。新探测 T9 断言这个例子 2/2，并记下旧判定下的 0/2。§4.5.1（定义）、§4.5.2（表的最后一行加条件，并说明一个策略的子组 Pod 不同时怎样算）、§4.6（样例换成最终原型的输出）、K4、§11.1、§12.1、附录 B 都改了。全部探测重跑：T1–T3 里各规则调度成功的作业与改前相同 |
| IR8-2 | P2 | 弹性作业少一条结束规则：一次重试失败而没有子组被挡住。原型有，文档和 `THEORY.md` (a) 的证明没有 | 采纳。§4.5.1 的结束方式和结束原因的清单、`THEORY.md` §6.3 的伪代码和 (a) 的证明都补上；新探测 T10 |
| IR8-3 | P2 | 失败路径成本的数字取的是全部场景，偏低；按"一直调度不了的作业"算明显更高 | 采纳。探测增加"两种规则都调度不了的作业"的统计；§4.5.5 按这个口径重写，全部场景的口径另列；§12.1 相应改了。最终规则的数字比复核者测的（当时的规则）更高，因为加了前移 |
| IR8-4 | P2 | §6.3、§12.1 还写"6 个会话"，日志是 7 | 采纳 |
| IR8-5 | P2 | G3 的验收口径仍是"固定上限" | 采纳。改为"由作业的结构决定，不是常数" |
| IR8-6 | P2 | §4.5.4 的手工场景和 K34 漏写了条件（子组 0 的最小 Pod 数是 1）；"被挡住"对回到队列的子组没有定义；上限相同时怎么排的证据只有这一个场景 | 采纳。场景和 K34 写明条件，并写明两个 Pod 都必须放下时场景不成立；§4.5.1 补上定义；"上限相同时怎么排"列入 §12.2 第 3 项第五点。节点池一族补了一条证据（按请求量排漏 46 个） |
| IR8-7 | P2 | 文档没有写对新规则最不利的对比（模型里各子组能用的节点不同时，新规则漏 605 个，预算 4 漏 136 个）；提案分析建议补的"节点池"场景族没有做 | 采纳，并因此改了规则。新增场景族 T8（602 个可行）：当时的规则漏 49 个，预算 4 漏 23 个。改为"提前过的子组又被挡住时在同上限之内前移"之后漏 8 个，模型里 605 → 37。步数上限取 D。（复查之后前移又改为可以跨层上限，见下。）§4.5.1–§4.5.5、§7.2.4、§4.7.5、`THEORY.md` §6.3、§9.3 重写；两个被替换的取法留在 §12.2 第 3 项 |
| IR8-8 | P2 | 定理 5′(b) 证的是不带"只试一次"的规则 | 采纳。复核者给出的引理写进 `THEORY.md` §6.3（引理 L），协调者逐步核对过；(b) 的陈述补上"带只试一次、计数条件、容量门槛时同样成立" |
| IR8-9 | P2 | K5、K32 要求重试次数"各周期相同"，与 §4.6 矛盾；K32 在 0 次重试时空过；K33 没有周期数 | 采纳。三行都改了 |
| IR8-10 | P2 | 几项建议的覆盖没有并入，§21.3 却写"并入" | 采纳。新增 K36（提前集合增长几次之后成功，预期次数写死；单元级对应 T11）和 K37（节点池）；§11.1 加上刻画测试和 A5 的对照；§21.3 的处置改写 |
| IR8-11 | P3 | "再调整先后帮不了它"只在同质类上成立 | 采纳。规则改了。当时改成的结束条件是"前面只有层上限更窄的子组和规格相同的同上限子组"；复查之后又改为"排在它前面的提前成员都与它同类"（IR8-21、IR8-25） |
| IR8-12 | P3 | "无解的作业每次把 4 次用完"只对子组多的作业成立 | 采纳。§4.5.4、§6.4 改了 |
| IR8-13 | P3 | 命题 5C 按任务数计的版本表述不准 | 采纳。改为只在任务请求相同的子组之间计数 |
| IR8-14 | P3 | 对"断言了什么、样本多大"的说法偏满 | 采纳。§4.5.3、§5.3、`THEORY.md` §9.3 写明规模和"92 次"；T5 加了成倍的上限和结束原因的断言；T4、T7 没有上限断言写进 §12.1 和 §21.5 |
| IR8-15 | P3 | §4.7.2 的"换域"动作怎样与新规则配合没有写 | 采纳。§4.7.2、§10.1 写明：去掉的域只增不减；提前集合保留；去掉了域的那一次不因"提前过的子组又被挡住"而结束；"只试一次"的记录作废；总数是两种动作相加。没有原型 |
| IR8-16 | P3 | 九处零散的残留和笔误 | 采纳，逐条改了：§6.4 的"重试的预算"；§7.2.2 的反例注明是用旧规则测的、没有重跑；文首的修订日期；20702 的出处；§12.2 第 3 项的章节号；"三条约束"；有限差异搜索的轮数；`THEORY.md` 里"类"的两个意思；提前集合内部的先后写全 |
| IR8-17 | P3 | 附录 B 两行指向按旧规则运行的探测；"失败不留痕迹"在最终原型上没有重跑 | 采纳。新探测 T12 在最终原型上跑了这两个场景；附录 B 改指向 |
| IR8-18 | P3 | §21.2 用了草案版本的数而没有注明；§12.2 漏列两个实际做了的选择 | 采纳。§21 整节重写；§12.2 第 3 项列出七点 |

复核者没有整体重跑 T1–T3、T5、T7、RL11、RL12，只逐格对照了日志；改规则之后这些探测都由协调者重跑了。复核者"未能核实"的几项里，"完全不设预算时不结束"仍然没有日志（文档已写明），"混合场景剩下的 4 个都是域内任务大小不一造成的"仍沿用第六轮的分析。

**复查（同一个复核者，规则修改之后）。** 报告追加在 `subagents/independent-review-round8.md` 第 5 节；探测、模型和日志在 `subagents/review-independent-round8/`（`probe2/`、`probe3/`、`overlay/`、`check/`、`ir8e-*.log`、`ir8f-*.log`）。复查的对象是"前移不跨层上限、同类不比较标签"的那一版。

结论：可以交给用户批准，建议先改 IR8-19、IR8-20、IR8-21；没有 P1。IR8-1 到 IR8-18 里 15 条已解决，3 条部分解决（IR8-1 归到 IR8-19，IR8-10 归到 IR8-24，IR8-14 归到 IR8-24）。数字与日志逐格核对、比例重算，没有发现不一致。定理 5′、引理 L、命题 5C 在新规则下成立。新发现 7 条，全部采纳；其中 IR8-19 和 IR8-21 又改了规则（§21.2 第 12、13 步），探测和日志第三次全部重跑。

| 编号 | 级别 | 问题 | 处置 |
| --- | --- | --- | --- |
| IR8-19 | P2 | "规格的比较照搬 kube-scheduler 的 Pod 签名"与来源不符：签名包含标签、镜像、卷，带卷的 Pod 照常签名；设计不比较标签，又多比较了优先级和任务角色。不比较标签有实测漏解（两个子组只差一个标签，一个运行中的 Pod 对它反亲和：0/2）。原样复用签名则每个子组自成一类 | 采纳。同类的定义加上标签（去掉策略的 `matchLabelKeys` 的键）和镜像；§4.5.1 写明与签名的三处不同，以及 Volcano 自己的插件读的字段要在实施时核对；§12.2 第 3 项第六点写明不能原样复用签名。原型加上了标签和镜像的比较；复核者的场景做成探测 T14（断言 2/2，不比较标签时 0/2）；§11.1 加了用例 |
| IR8-20 | P2 | Pod 带 PVC、ResourceClaim、Pod 间亲和、拓扑分布约束的作业，和已有任务在运行的子组，各自成类，D = k；§4.5.2 的表和 §4.5.5 的成本没有写明不覆盖它们 | 采纳。§4.5.2 的表加一行并在表下写明；§4.5.5 写明成本数字不覆盖；§12.1 新增一行；§12.2 第 3 项第六点列出"卷相同的 Pod、未分配而出自同一个模板的 claim 能否比较"；§11.1 加用例。没有补这样一族场景，列为实施时要做的事 |
| IR8-21 | P2 | "跨层上限前移会破坏 §4.5.3 的保证"不成立：同质类上有合法放置时前移根本不会发生。复核者用 `go test -overlay` 量了允许跨层上限的变体：T2、T3 多调度 6 个作业，没有少调度的，"预算 4 能调度而本设计不能"的 3 个全部调度成功；成本略增 | 采纳，并采用了这个变体：提前过的子组又被挡住之后按提前集合里最窄的层上限参加排序。协调者把它做成原型的正式开关，在全部探测上重测（含复核者没有量的试验台和多作业会话）；"不跨层上限"和"直接结束"留作对照。错误的理由删掉，`THEORY.md` (b) 的证明改为对重试次数归纳 |
| IR8-22 | P3 | "没有子组前移的运行不会走满 D 步"在一个边角不成立 | 采纳。`THEORY.md` (a) 和 §4.5.2 改为：没有前移的步至多 D 个，只靠增长的重试不会被 D 截断；前移占用的步数从 D 里出 |
| IR8-23 | P3 | "无法前移就结束"有两点没写清：同时有新子组被挡住也结束；几个成员被挡住时一个能前移就继续 | 采纳。§4.5.1 和 `THEORY.md` 都写明 |
| IR8-24 | P3 | K37 没有具体实例；T9 没有单独检验 nodeSelector；T5 的一条注释没有对应的断言；`checkRepairEnds` 用的是原型自己记录的上限；T8 的注释是旧规则；§21.5 说 RL11 断言"恰好一个结束原因"而探测没有；§4.6"都是原型的输出"不准 | 采纳。K37 给出具体实例并做成探测 T13（断言恰好 3 次重试，直接结束时 0/3）；T9 改成两个 Pod 任务角色相同；T5 的注释改了；RL11 的探测加上"每个候选域恰好结束一次"的断言；§4.6、§21.5 的文字改了。`checkRepairEnds` 的局限写在 §21.5 |
| IR8-25 | P3 | 有关系约束时规格不含关系条目；§12.2 第 3 项两组成本数的作业集合不同；引理 L 一句措辞 | 采纳。"规格相同"这个概念去掉了，能否前移只看是否同类，同类要求同一个策略，关系条目写在策略上（§4.7.2 写明）；成本的比较注明作业集合不同；引理 L 改了 |

**第三遍复查（同一个复核者，前移可以跨层上限、同类比较标签和镜像的那一版）。** 报告追加在 `subagents/independent-review-round8.md` 第 6 节；探测、脚本和日志在 `subagents/review-independent-round8/`（`probe4/`、`overlay2/`、`ir8g-*.log`、`ir8h-*.log`、`rerun3-cases.log`、`check/check_tables3.log`）。

结论：还不能交给用户，有 1 个 P1（IR8-26），另有 5 个 P3。其余各项通过：原型的默认规则与复核者上一遍量过的变体在 T1、T2、T3、T8 上逐格相同；点名的数字和比例与日志一致；定理 5′(b) 的归纳证明、引理 L、命题 5C、§4.4 第四条的理由成立；`final-design/README.md` 里没有把旧规则当作设计的说法。IR8-19 到 IR8-25 里 6 条已解决，IR8-19 部分解决（归到 IR8-26）。六条新发现全部采纳；IR8-26 又改了规则（§21.2 第 14 步），探测和日志第四次全部重跑。

| 编号 | 级别 | 问题 | 处置 |
| --- | --- | --- | --- |
| IR8-26 | P1 | 同类的比较是"全部标签去掉 `matchLabelKeys` 的键"，而 Job 控制器给 vcjob 的每个 Pod 写序号标签 `volcano.sh/task-index`。任何 vcjob 的子组因此各自成类：成倍提前和"只试放一次"不起作用，D 等于子组个数；§4.5.2 的表、§4.5.5 的成本、K36 的期望对 vcjob 都不成立。复核者的实测：K36 的场景加上这个标签，重试从 3、4 次变成 4、8 次；一个策略、Pod 相同、无解的作业（3、12、36 个子组）从 0 次变成 2、11、35 次 | 采纳，取复核者倾向的做法并定了细节：标签只比较本周期里有选择器读的键（所有 Pod 的 Pod 间亲和、反亲和条目和拓扑分布约束，含 `matchLabelKeys`、`mismatchLabelKeys`）。原型做了这一条（开关 `repairLabels`，旧做法留作对照）。第八轮探测的 Pod 一律按控制器的做法打标签；新增探测 T16（复核者的两个场景加键集合的检查，都是断言）。§4.5.1 重写标签一段并写明还要并入的两种读取方（默认拓扑分布约束用到的选择器、直接读标签或注解的插件），§4.9.2 加一行声明，§12.1、§12.2 第 3 项、§11.1、K36 相应修改 |
| IR8-27 | P3 | 文字说"能前移的成员前移"；原型是被挡住的提前成员里只要有一个能前移，这一次被挡住的提前成员就全部按最窄的层上限排 | 采纳，改文字：日志对应的是原型的做法。§4.5.1"前移"和 `THEORY.md` §6.3 的伪代码、说明 |
| IR8-28 | P3 | 沿用的顺序没有子组被挡住、又恰好到第 D 步时，原型先查步数，记成"步数达到上限"；(a) 的一句话在这个边角不对 | 采纳。原型把"没有子组被挡住"的检查放到步数之前；§4.5.1 写明几种情况同时成立时记哪一种；`THEORY.md` 的伪代码按这个先后重排，(a) 的证明补上这个分支 |
| IR8-29 | P3 | 没有手工场景或 Kind 场景是靠跨层上限才成功的 | 采纳。新增探测 T15（把 T13 里中间那个子组的层上限改窄得到，没有用复核者建议的随机种子）：设计恰好 3 次重试后 3/3，不跨层上限和直接结束都是 0/3，三项都是断言；§11.2 新增 K38，§11.1 加用例 |
| IR8-30 | P3 | 有了 §4.4 第四条，K33 可以不经过缓存就通过 | 采纳。K33 改为被容量门槛挡在重试之外的作业，先断言它被缓存跳过；新增 K39：做过重试的试放的作业不进缓存 |
| IR8-31 | P3 | 四处文字：README 两句与"前移可以跨层上限"读起来矛盾；§21.2"没有不可缓存的标记"与同节末尾矛盾；§21.9 IR8-11 的处置写的是已被替换的规则；§21.5 T14 的对照行实际是"按策略和任务数判定" | 采纳，四处都改了 |

**第四遍复查（同一个复核者，只查第三遍之后的改动）。** 报告第 7 节；日志在 `subagents/review-independent-round8/`（`rerun4-cases.log`、`rerun4-t8-node-pools.log`、`check/check_tables4.log`）。当时试验台的重跑还没有结束，复核者没有核对 RL11、RL12 和 §4.7.4；这部分由协调者在重跑结束后逐格对照（§21.5）。

结论：可以交给用户批准；没有 P1、P2，3 个 P3。IR8-26 的改法成立：选择器对 Pod 的判断只取决于它提到的键；除了文档写明的两种读取方，复核者在 main 上没有找到反例。原型与 §4.5.1 一致，引用的 kube-scheduler 和 main 的代码位置无误；T14、T16 的断言能区分；打标签的钩子覆盖了第八轮在 main 上所有探测的入口；T1、T2、T3、T8 的日志与第三遍完全相同，复核者另把 T8 整族带标签重跑了一遍，各行相同；`THEORY.md` §6.3 的伪代码与原型一致，(a) 在弹性作业的边角上成立。IR8-27、28、29、31 已解决，IR8-30 部分解决（归到 IR8-32）。三条新发现全部采纳，都是文字上的，没有改原型，没有重跑。

| 编号 | 级别 | 问题 | 处置 |
| --- | --- | --- | --- |
| IR8-32 | P3 | K33、K39 绕不开 §4.4 的另一条规则（发生过提前停止而仍调度不了的作业不缓存）：K33 的"删除之前作业进了缓存"多半达不到；K39 在第四条没有实现时也会通过 | 采纳。K33 的期望改为两条路径相同（删除之后 2 个周期内 Running），并记录作业有没有进缓存。K39 换成一个没有提前停止的具体场景（一个机架、每个子组只有一个候选域），不进缓存只能来自第四条。§11.1 的两个用例注明场景里不能有提前停止 |
| IR8-33 | P3 | 没有声明的读取方按"不比较"处理，方向与"拿不准的按不同类"相反；"有三处不同"少算了默认拓扑分布约束和没有实现签名的插件 | 采纳。加了兜底：启用的过滤、打分插件（含 extender）里有一个没有实现声明接口时，每个子组自成一类（§4.5.1、§4.9.2、§11.1、§12.1、§12.2 第 3 项）。"三处不同"改为四处，加上默认拓扑分布约束，并写明为什么可以比签名宽；没有实现签名的插件一项在加了兜底之后与签名的做法相同，不再是差别 |
| IR8-34 | P3 | 按键的并集比较偏粗：集群里任何一个选择器读了逐 Pod 的键，带这个键的作业的子组又各自成类，而且看不出来 | 采纳。§4.5.1 写明这是偏保守的取法；§12.1 列入"每个子组自成一类的作业"；§12.2 第 3 项第六点加一个待决定的点（按键还是按选择器比较）；重试的摘要和指标加上类的个数和步数上限（§4.5.1、§4.6）。原型的摘要里没有类的个数，写在 §12.1 |

复核者在这一遍更正了自己的 IR8-28：原型原来就不会把"没有子组被挡住"记成"步数达到上限"，因为 `repairJob` 在调用 `next` 之前已经判断了这种情况；第三遍之后在 `next` 里加的判断用不到，但无害，保留在补丁里。README 和 `THEORY.md` 写的先后与原型一致，不需要再改。

协调者在这一遍之后自己补了一处：同类的比较里，PVC 之外的卷按来源比较（ConfigMap、Secret 除外），与 Pod 签名相同。此前的文字只说了引用 PVC 的 Pod 不可比较。原型没有做这一项，探测里的 Pod 没有卷，写在 §12.1。

**收尾确认（同一个复核者）。** 报告第 8 节。试验台的重跑结束、第四遍的三条处置写完之后做的，只读文档和日志，没有运行探测。结论：可以交给用户批准。IR8-32、33、34 都已解决，K39 的场景成立（无解；容量门槛和计数条件都通过，重试会做试放；没有提前停止；没有 §4.4 第四条时作业会进缓存）。`final-design/README.md` §4.7.4 的数字与试验台的新日志一致，新日志与改规则之前的日志除运行时间和行号外逐行相同。另有两条 P3，都是一句话的文字，已经改掉：IR8-35，§11.1 的刻画测试清单里还列着"预算 4 能调度而本设计不能的 3 个场景"，改为"前移不跨层上限时调度不了的 3 个场景，现在断言调度成功"，另列试验台上的 1 个；IR8-36，§4.5.1"同类"的字段清单补上"PVC 之外的卷的来源"。这两处改动之后没有再请复核者看。
### 21.10 清理

- 第八轮用过的临时 worktree 都已用 `git worktree remove --force` 删除并 `git worktree prune`：带 main 原型的 `/tmp/vc-r8-up`、`/tmp/vc-r8-up2`，带试验台原型的 `/tmp/vc-r8-dev`，分析子代理用的 `/tmp/vc-r8-an`、`/tmp/vc-r8-bh`、`/tmp/vc-r8-up0`，以及核对补丁时临时建的 `/tmp/vc-r8-verify`。删除前核对过：三个带原型的 worktree 的 `pkg/scheduler/actions/allocate/` 里没有残留的探测文件；两份补丁都在干净的基线（`d423e427c`、`7947e8756`）上 `git apply` 成功，应用之后的文件与 worktree 里的逐个相同。
- `/tmp/r8-run/`（运行脚本、状态文件、各次重跑的日志副本、文档的备份和给复核准备的中间文件）和 `/tmp/r8_*.py`（改探测、原型、文档源文件的一次性脚本）已删除。
- `/tmp` 里以本会话的后台任务命名的 `copilot-detached-r7*`、`copilot-detached-r8*` 文件已删除。工具自动保存的输出文件（`*copilot-tool-output*`）只删了内容指向本任务的那些；其余的无法确认归属，没有动。
- `theory/__pycache__/` 已删除。
- 独立复核的草稿目录 `subagents/review-independent-round8/` 保留了探测、脚本、日志和各遍之间的 diff；三份整篇的文档副本（`README.before-round8.md`、`README.reviewed.md`、`THEORY.reviewed.md`）已删除。复核报告里的行号是各遍当时版本的行号，与最终的文件略有出入。
- `evidence/round8/` 里只有最终一轮的日志：main 的 9 份探测日志、3 份单元测试日志、模型的 1 份日志，试验台的 3 份日志。
- `volcano/` 仓库：主工作区干净，仍在 `archive/topology-scheduling-refactor-20261105`@`b231f3ea0`，没有新增分支、commit 或 stash。清理时本地分支 `design/004-topology-filter-rank-verify` 和它在 `origin` 上的同名分支都停在 `703f6c836`。之后按用户的选择推送，见 §13 的第三次推送；推送用的临时 worktree `/tmp/vc-design-push` 在推送之后删除，主工作区没有切换分支。
- 没有创建 Kind 集群，没有构建或加载镜像。Go 的缓存没有清理。
- 生成最终方案用的脚本和章节草稿在会话目录里，没有放进任务目录。
