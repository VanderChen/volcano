# 任务 015 提案分析（proposal analyst）

| 项 | 内容 |
| --- | --- |
| 角色 | 提案分析子代理。只分析、写报告；没有实现功能，没有改共享 worktree 里的任何文件 |
| 分析对象 | 上游 `volcano-sh/volcano` `master` @ `2006640ed881e632119eedb9d3fac82819402301`。下文的 `文件:行号` 都指这个 commit |
| 输入 | 004 的设计（`final-design/README.md`，下称"设计"）、原型补丁 `prototype-round8-upstream-master-d423e427c.patch`（下称"原型"）、015 的 `DESCRIPTION.md`、004 的三份分析（`proposal-analysis-round8.md`、`extensibility-analysis-round7.md`、`independent-review-round8.md`） |
| 证据标记 | 【读码】读源码得到；【运行】在自己的临时 worktree 上跑出来；【判断】推断或建议，没有运行。三者不混写 |
| 运行过的东西 | 4 个一次性探测（A–D）和 5 个包的基线测试，见文末"运行记录"。日志和探测源码在 `subagents/proposal-analysis/` |

名词沿用设计 §2.1。开关的简称：S2 并列键、S3 排序→验证、S4 资源必要条件、S5 决策记录、S6 可用域、S7 重试、S8 SubGroup 作业的 Job 级排序、E1 队列的节点过滤并进 L。

## 结论摘要

协调者要先处理的事，按影响排序。

1. **开关的先例有缺陷，不能照搬。** `parseArguments` 只在键存在时写值（`framework/arguments.go:82-108`），动作对象是进程内单例（`actions/factory.go:37`），所以键从 ConfigMap 里删掉之后值不会回到默认。【运行】探测 A：第二个周期配置里没有键，`enablePredicateErrorCache` 仍是 `false`。设计 §11.1"开关"一行要求"删掉开关键后行为回到默认"，新开关必须每个周期先复位再取值。
2. **P3 少了两件必须同阶段交付的东西。** (a) 提前停止之后的"不可缓存"标记（设计 §4.4）；没有它，不可调度作业缓存打开时 P3 自己就会漏掉唤醒。(b) 失败原因的稳定选取（设计 §4.6 第二条约束，计划放在 P5）。【运行】探测 D（原型上）：三个同分的机架全部失败时，现行路径 6 个轮次的条件文本都指向 `rack-c`，排序路径依次是 `rack-c、rack-a、rack-b、rack-c、rack-b、rack-a`。带轮次的并列键一上线，长期调度不了的作业每个周期都会改写 PodGroup 状态。
3. **S6 不适合只做成 allocate 的动作参数。** 可用域改的是 `group-topology-affinity` 给出的东西：打开后它在分配用途下不再按域名排除，改为声明被排除的节点。动作参数传不到 gradient 回调里。建议 S6 做成这个插件的参数（插件每个会话重建，同样下一个周期生效，`framework/framework.go:76`），allocate 一侧的节点视图不设开关。这与"所有开关都是 allocate 动作参数"的工作假设不同，需要确认（§2.3）。
4. **P4 的"需要的任务数"应由 gang 插件声明，不写死。** 主线的总量筛选已经无条件用了 gang 下限（`api/sub_job_info.go:296-297`，经 `allocate.go:607-610`），与是否启用 gang 无关。【运行】探测 C：没有 gang 插件时，总量不够的机架一个 Pod 也不绑；总量够而节点碎片不够时绑 2/4。资源必要条件写死 gang 下限，会把后一种情形从 2/4 变成 0/4。
5. **S3 不应隐含 S2。** 原型的 `deterministic() = deterministicTies || rankThenVerify` 不要照搬。S2 关着时排序里的并列用随机数打乱，结果的分布与现行相同，P3"落位不变"才对未加限定的现行成立。
6. **建议再拆三处**：P3 之前先出一个纯重构分支（抽出"单个候选的试放"）；P7 之前先出"节点视图贯通"的纯重构分支；P9 拆成"核心（每个子组自成一类）→ 同类判定与声明接口 → 预检查"。P9 的第一段正好是设计规定的兜底模式，可以独立上线。
7. **P2–P6 先于 P7–P9 的顺序成立。** P9 依赖 P3 的"保留胜者"；P7、P9 先做会在没有排序和资源必要条件的情况下抬高失败路径成本。
8. **轮次计数建议放在 allocate 动作对象里**：按 `ssn.UID` 推进，每个周期按 `ssn.Jobs` 清理，`PgUID` 变了归零。备选是放进调度器缓存的 `JobInfo`，代价是每个被尝试的作业每个周期多一次缓存写回。
9. **节点视图**：新增回调 `JobNodeFilterFn`（形状仿 `QueueNodeFilterFn`），allocate 里用一个每次搜索一份的 `nodeView`。筛选、排序、资源必要条件读 `rankNodes`，验证和提名读 `verifyNodes`；E1 就是让两者相同。NTA 在传入的节点列表短于全量时按列表重算。
10. **保留胜者不需要新机制**：`Statement.Merge` 已有（`framework/statement.go:435-440`，`preempt.go:423`、`reclaim.go:259` 在用）。落位记录按现行的先后做。`Recorder` 里按容器记的子组决定在同一容器多次试放时会残留，P9 必须清。
11. **决策记录的出口已经存在**：PodGroup 条件消息由 gang 在 `OnSessionClose` 里用 `job.FitError()` 拼出（`plugins/gang/gang.go:254-255`），读的是 `job.JobFitErrors` 和 `job.NodesFitErrors`。P5 改这两个字段的内容即可，不需要新的状态通道。
12. **内部函数的签名保持不变。** `allocateResourcesForTasks`、`allocateForSubJob`、`allocateFromNomination`、`FilterGradientsByMinResource` 在现有测试里被直接调用 17 处。新状态放进 nil 安全的"每次搜索的上下文"，现有测试一行不用改。
13. **验证**：仓库内只放确定性的表驱动用例；随机差分、求解器对照、变异对照留在任务目录。Kind 上 K36 的 10 机架变体超过 8 个节点；依赖"哪个机架分数高"的场景要用占位 Pod 造出 CPU 差异，扩展资源默认不进装箱分。
14. **P1 的仓库内测试只固定要保持的行为。** 缺陷的复现（DRA 重放失败、用户报告的 0/4）留在任务目录，到修复它的阶段再进仓库。
15. **上游接受度的最大风险**是语义变更与现有设计文档冲突（`docs/design/group-topology-affinity.md:406`）、三个新扩展点、八个新配置项。建议 P2–P5（不改落位）与 P7–P9（改语义）分开提，后者先有上游的设计文档。

## 1. 分期评估

### 1.1 每个阶段能否独立成立

"独立成立"指：分支能编译，现有测试通过，开关全关时行为与起点相同。【判断】，依据是 §3 的读码。

| 阶段 | 能否独立成立 | 代码上依赖 | 规模 | 意见 |
| --- | --- | --- | --- | --- |
| P1 表征测试与基准 | 能。只加测试 | 无 | 小 | 仓库内只固定要保持的行为（§5.4） |
| P2 并列键与开关框架 | 能。随机路径原样保留 | 无 | 小到中 | 开关框架只放 S2 用到的部分，不预留没实现的键 |
| P3 排序→验证 | 能，前提是补上摘要第 2 条的两件事 | P2（并列函数、开关结构） | 大，最容易出错 | **拆成 P3a 纯重构 + P3b 功能** |
| P4 资源必要条件 | 能 | P3a；需要数的声明要动 framework 和 gang | 中 | 拒绝记录与需要数必须同阶段 |
| P5 决策记录的输出 | 能 | P3b、P4 | 中 | 稳定选取失败原因挪到 P3b，这里只管格式 |
| P6 SubGroup 作业的 Job 级排序 | 能 | P3b | 小 | 不合并：它改落位，单独审批 |
| P7 节点视图与可用域 | 能 | P3、P4（让它们读 L）；P7 自身与 2–5 独立 | 大 | **拆成 P7a 视图贯通（纯重构）+ P7b 可用域** |
| P8 E1 | 能 | P7a | 小 | 不合并：它改落位。可以排在 P7b 之前（§1.3） |
| P9 重试 | 能 | P3b 的保留胜者；P7a 的视图 | 很大 | **拆成 P9a、P9b、P9c**（§1.4） |
| P10 收尾 | — | 全部 | — | K30 放在这里 |

### 1.2 阶段之间真实的代码依赖

【读码】【判断】

```text
P1 ─► P2 ─► P3a ─► P3b ─► P5
                │      ├─► P6
                │      └─► P9a ─► P9b ─► P9c
                └─► P4 ─────────────────► （P9c 的拒绝记录沿用 P4 的写法）
P3a ─► P7a ─► P7b
          └─► P8
P7a ─► P9a（容量门槛、"可用节点相同只重试较窄的"读视图）
```

- P4 只需要 P3a：资源必要条件放在"单个候选的试放"之前，现行的逐个试放和排序两条路径都经过它，所以 S4 不依赖 S3（§2.5）。
- P9a 依赖 P3b 是因为"重试成功时保留这次试放"用的是同一段收尾代码。
- P5 依赖 P4 只为"被资源必要条件跳过"这个结论类别。

### 1.3 P2–P6 先于 P7–P9 是否合理；反过来会怎样

【判断】顺序合理，理由三条。

- **成本。** 可用域增加候选，重试增加试放。设计 §12.1 的数字：在现行调度不了的场景里，可用域加重试之后的任务试放比"只做排序"多 20% 和 33%，比现行少 37% 和 1%。后一组数字是在有排序和资源必要条件的前提下得到的。P7、P9 先做，失败路径相对现行是净增。
- **依赖。** P9 的"重试成功时不重放"要用 P3b 的保留胜者。P9 先做就只能撤销后重放，带着设计 §2.3 的 DRA 问题上线。
- **评审。** P2–P5 不改落位，容易被接受；P7–P9 改语义，要先有设计讨论。

P7、P9 先做的好处只有一条：用户报告的缺陷更早修复。如果用户更看重这一点，可行的变通是 P1 → P2 → P3a → P7a → P7b，把 P3b–P6 排到后面；P9 仍要等 P3b。

P8 可以排在 P7b 之前。E1 只需要 P7a 的视图和已有的 `QueueNodeFilterFn`（`framework/session_plugins.go:867-887`），不涉及反亲和的语义。NTA 按传入列表打分的改动随 P7b 和 P8 里先做的那个走（设计 §10.2 第一条说明）。

### 1.4 建议的拆分

| 新分支 | 内容 | 为什么单独成支 |
| --- | --- | --- |
| P3a | 把 `allocateForJob` 的循环体（`allocate.go:484-542`）和 `allocateForSubJob` 的循环体（`allocate.go:623-651`）各抽成一个方法；把"采用胜者"的收尾（`allocate.go:564-570`、`672-683`）抽成方法。不加开关，不改行为 | 评审者只需确认"是移动不是改写"；之后每个功能分支的 diff 都落在新函数里 |
| P7a | `nodeView` 包住现有的队列过滤缓存（`allocate.go:949-955`），四个读节点列表的地方改走它；NTA 的装箱分按传入的列表算，列表等于全量时走原来的缓存 | 同上；P8、P7b、P9a 都建在它上面 |
| P9a | 重试的核心：提前集合、提前集合内部的先后、五种结束方式、步数上限。同类判定取最保守的"每个子组自成一类"，于是 D 等于子组个数，没有成倍提前，没有"只试放一次" | 这就是设计 §4.5.1 规定的兜底（"启用的过滤、打分插件里只要有一个没有实现声明接口，就把每个子组都当作自成一类"），本身是合规的配置 |
| P9b | Pod 元数据键的声明接口、现有插件逐个声明、选择器键的收集、`taskShape`、成倍提前、只试放一次 | 同类判定合错会丢解（设计 §12.1"可互换的顺序只试一次，不是无损的"）；单独评审、单独测 |
| P9c | 容量门槛、计数条件、"可用节点相同只重试较窄的"，以及这三项的拒绝记录 | 都是只看资源的剪枝，可以各自对照求解器 |

不建议合并的：P6 与 P3b、P8 与 P7b。它们各自改落位，设计 §10 要求分开审批。

### 1.5 每个阶段内的提交拆分

【判断】每个提交都应能编译并通过所在包的测试。

| 阶段 | 提交 |
| --- | --- |
| P1 | ① 测试夹具：机架×节点的构造函数、计数用的测试插件（谓词、Allocate、Deallocate 事件）。② 表征用例：成功路径的事件数；没有并列的场景里选中的域；全部失败时条件文本取自最后一层按名字排最后的候选（探测 B）；没有 gang 插件时的部分绑定（探测 C）；提名节点在与不在候选域里；nodegroup 队列过滤。③ 基准：成功路径与失败路径分开，硬拓扑、SubGroup、无拓扑各一组 |
| P2 | ① `fix(allocate)`：动作参数每个周期回到默认再取值（现有键也受益，可单独上游）。② `feat(util)`：带并列裁决函数的两个选择器，新函数，不动现有的 `SelectBestNodeAndScore`、`SelectBestHyperNodeAndScore`（`backfill.go:108`、`actions/utils/simulate.go:360` 还在用）。③ `feat(allocate)`：轮次状态、并列键、三处接入、键和文档。④ 测试：`TestParseArgs` 加用例；多周期用例 |
| P3a | 见 §1.4，三个提交，各抽一处 |
| P3b | ① `feat(framework)`：`MarkJobUncacheable` 与 `reconcileUnschedulableCache` 的处理。② 层内排序（打分加并列）。③ 子组级排序→验证，保留胜者。④ 无 SubGroup 策略作业的 Job 级排序→验证。⑤ 失败诊断按现行的规则稳定选取。⑥ 测试（含 `TestAllocateWithDRA` 加用例）与文档 |
| P4 | ① `feat(framework,gang)`：需要数的声明与合成。② `fitUpperBound`：纯函数，节点列表是参数。③ 接入、文本（域名和资源名）、不带键的拒绝记录。④ `fix(allocate)`：总量筛选排除的候选补拒绝记录（见 §4e 的开关归属问题）。⑤ 测试与文档 |
| P5 | ① 记录的数据结构与上限。② 指标。③ 日志。④ 条件消息（格式要用户先确认，检查点 2）。⑤ 测试与文档 |
| P6 | ① Job 级分数：各子组对候选本身的分数之和。② SubGroup 作业的 Job 级走排序循环，带开关。③ 测试（SubGroup 加 DRA）与文档 |
| P7a | 见 §1.4，两个提交 |
| P7b | ① `feat(api,framework)`：`JobNodeFilterFn`。② `feat(gta)`：插件参数；分配用途下 required 反亲和改为节点过滤；"新增候选排在原有候选之后"的断言。③ 视图接入作业过滤；L 为空的候选剔除并带原因。④ 提名两处按 L。⑤ 落位记录取实际落位的最近公共祖先，注解不写虚拟根名。⑥ 摘要区分整体可用、部分可用、被排除。⑦ 测试；设计文档的表述（检查点 2） |
| P8 | ① 键；`rankNodes` 并入队列过滤。② 测试（`TestAllocateNodeGroupCandidates` 加用例）与文档 |
| P9a | ① Job 级试放支持给定的子组先后，并且不在第一个放不下的子组处停。② 提前集合、先后、结束条件、D。③ 失败不留痕迹；`Recorder` 清理；缓存规则第一、三、四条。④ 摘要日志与指标。⑤ 测试与文档 |
| P9b | ① 声明接口。② 现有读取方逐个声明。③ 同类判定、成倍提前、只试放一次。④ 测试 |
| P9c | ① 三项预检查与缓存规则第二条。② 测试 |

## 2. 开关设计

### 2.1 三种机制

| 机制 | 何时生效 | 先例 | 对本任务 |
| --- | --- | --- | --- |
| 动作参数 | 每个周期。`Execute` 开头调 `parseArguments`（`allocate.go:139-142`、`148`） | `predicateErrorCacheEnable`（`conf/constants.go:21`）；`preempt` 的 `enableTopologyAwarePreemption`（`preempt.go:51`）；`gangpreempt` 的 `maxDomains`（`gangpreempt.go:32`） | 适合 S2、S3、S4、S5、S7、S8、E1：它们只改 allocate 怎样搜索 |
| 插件参数 | 每个周期。插件每个会话用配置里的参数重建（`framework/framework.go:76`） | NTA 的 `hypernode.binpack.normal-pod.enable`（`network_topology_aware.go:50`）；GTA 的 `weight`（`group_topology_affinity.go:36`） | 适合 S6：改的是插件声明的东西 |
| 特性门控 | 进程启动时。改了要重启 | `UnschedulableJobCache` 在 `NewScheduler` 里读一次（`scheduler.go:88`） | 不适合：设计 K30 要求只改 ConfigMap、不重启；每一步要能单独开关 |

【读码】以上三行的位置。【判断】适用性。

特性门控对上游的好处是生命周期有约定（Alpha、Beta、GA、移除）。动作参数没有这个约定，八个键一旦发布就要维护。折中是在用户文档里把这些键标成 Alpha、写明默认打开之后会移除。是否另加一个总的特性门控把整套新路径包起来，由上游评审时定；本任务先不加。

### 2.2 先例的缺陷：值会粘住

【读码】`GetBool` 在键不存在时直接返回，不动指针（`framework/arguments.go:87-90`）。动作对象在 `init` 里创建一次（`actions/factory.go:37`），`New()` 里设的默认值（`allocate.go:127-131`）只在进程启动时生效一次。

【运行】探测 A（未修改的起点）：同一个 `Action`，第一个周期配置 `predicateErrorCacheEnable: false`，第二个周期配置里没有这个键，字段仍是 `false`。

`gangpreempt` 对同一个键做对了：先赋默认值再读（`gangpreempt.go:75-76`）。它自己的 `maxDomains`、`allowWholeBundle` 没有这样做。

要求：

- 新开关放进一个结构体，`parseArguments` 开头整体赋成默认值，再逐个读。
- 现有的 `enablePredicateErrorCache` 一并改掉，单独一个提交。它是独立的缺陷修复，可以单独上游；严格说它改变了开关全关时的行为（删键之后回到默认），要在提交说明里写明。
- 键写错不会报错（未知的键没有人读）。每次有效开关组合变化时打一行日志，列出实际生效的值。

### 2.3 S6 放在哪里

【读码】required PodGroup 反亲和现在在 GTA 的 gradient 回调里按域名排除（`group_topology_affinity.go:145-157`、`209-243`、`262-272`）。同一个回调还表达了另一条容器类的约束：已有落位限定的搜索根（`group_topology_affinity.go:159-170`、`220-223`）。两个 gradient 回调都不看用途参数（`group_topology_affinity.go:92`、`96`，形参写成 `_`）。

【判断】打开 S6 之后 GTA 要做三件事：分配用途下 gradient 只返回容器部分；另外注册节点过滤；驱逐用途和提名的域检查保持按名字（设计 §4.4 第 2 条、§9）。这是插件行为的切换，插件必须知道开关的值。三种做法：

| 做法 | 说明 | 问题 |
| --- | --- | --- |
| A. GTA 的插件参数（建议） | 例如 `antiaffinity.usable-region.enable`。allocate 的节点视图无条件工作：没有插件注册作业节点过滤时，视图返回的就是原来的列表 | 开关分在两处（七个在动作里，一个在插件里），文档要写清 |
| B. 动作参数，GTA 在 `OnSessionOpen` 里读 allocate 的配置 | 所有开关在一处。动作读动作的配置有先例（`gangpreempt.go:76`） | 插件读动作的配置没有先例，插件与动作耦合 |
| C. 动作参数，框架给 gradient 回调加参数或加新的用途值 | — | 改现有回调的合同，面最大 |

A 还顺带满足设计 §10 的一条要求："提名的前置条件不设独立的开关"。视图无条件，就不存在"可用域开、检查关"的配置。

### 2.4 键名

【读码】动作参数的键是小驼峰。allocate 自己的键是 `…Enable` 后缀（`predicateErrorCacheEnable`）；`preempt` 是 `enable…` 前缀；常量名是 `Enable…Key` 或 `…Key`。只有被多个动作共用的键放在 `pkg/scheduler/conf`，其余定义在动作自己的包里（`preempt.go:51-57`、`gangpreempt.go:32-34`）。插件参数是点分小写。

【判断】建议：键值用 allocate 现有的后缀风格；常量放 `pkg/scheduler/conf/constants.go`，因为步骤 E4 之后 gang 抢占、回收也要读其中几个。

| 步骤 | 位置 | 常量名 | 键 |
| --- | --- | --- | --- |
| 2 | allocate | `EnableDeterministicTieBreakKey` | `deterministicTieBreakEnable` |
| 3 | allocate | `EnableHyperNodeRankVerifyKey` | `hyperNodeRankVerifyEnable` |
| 4 | allocate | `EnableHyperNodeFitBoundKey` | `hyperNodeFitBoundEnable` |
| 5 | allocate | `EnableHyperNodeDecisionRecordKey` | `hyperNodeDecisionRecordEnable` |
| 8 | allocate | `EnableSubGroupJobRankVerifyKey` | `subGroupJobRankVerifyEnable` |
| E1 | allocate | `EnableHyperNodeQueueNodeFilterKey` | `hyperNodeQueueNodeFilterEnable` |
| 7 | allocate | `EnableSubJobOrderRetryKey` | `subJobOrderRetryEnable` |
| 6 | `group-topology-affinity` 插件 | `UsableRegionEnable` | `antiaffinity.usable-region.enable` |

`deterministicTieBreakEnable` 不带 `hyperNode` 前缀：它也管节点级的并列，没有拓扑约束的作业同样受影响（设计 §10 步骤 2）。

### 2.5 组合矩阵与非法组合的处理

【判断】按 §1.2 的做法实现之后，硬依赖只有两条。

| 开关 | 需要 | 说明 |
| --- | --- | --- |
| S2 | — | — |
| S3 | — | S2 关着时并列用随机数打乱 |
| S4 | — | 检查放在单个候选的试放之前，两条路径都生效 |
| S5 | **S3** | 记录是排序加验证的副产品；逐个试放的路径没有名次，也没有"未评估" |
| S8 | **S3** | 设计 §10："步骤 8 依赖步骤 3" |
| S6 | —（提名的检查无条件） | 插件参数 |
| E1 | — | 只改筛选、排序、资源必要条件读哪份节点列表 |
| S7 | — | 设计 §10："步骤 6、7 与步骤 2–5 相互独立" |

非法组合只有 "S5 开、S3 关" 和 "S8 开、S3 关"。三种处理：

| 处理 | 做法 | 评价 |
| --- | --- | --- |
| 拒绝整份配置 | 在 `UnmarshalSchedulerConf` 里报错。有先例：drf 分层与 proportion 冲突（`pkg/scheduler/util.go:79`）。重新加载失败时沿用上一份配置（`scheduler.go:210-217`） | 运维同一次改动里的其他配置也不生效；`disableDefaultConf` 下启动时直接退出（`scheduler.go:212-214`） |
| 记日志并降级（建议） | 依赖不满足的开关当作关，打一条警告。有先例：`gangpreempt` 对非法的 `maxDomains` 回到默认并告警（`gangpreempt.go:66-70`） | 行为停在更保守的一侧。警告只在组合变化时打，不要每个周期打 |
| 隐含依赖 | S8 打开就自动打开 S3 | 会悄悄启用运维没有要的步骤，与"每一步单独审批"冲突 |

回归用例：16 种 S3×S5×S8×S4 的组合里，降级之后只有 10 种实际不同的行为（S3 关时只有 S4 起作用，2 种；S3 开时 8 种），P10 按实际不同的组合跑现有测试即可。

## 3. 现有代码里的接缝

目标：新旧路径并存，diff 小，开关全关时走的还是原来那几行。

### 3.1 `actions/allocate/allocate.go`

【读码】

| 接缝 | 位置 | 现状 | 改法 |
| --- | --- | --- | --- |
| 开关 | `139-142` | 只读一个键，不复位 | 开关结构体，先复位（§2.2） |
| 每个周期的状态 | `158`、`161` | `queueNodes`、`recorder` 每次 `Execute` 重建 | 决策记录照此重建；轮次状态跨周期保留（§4a） |
| 一次"尝试"的起点 | `386` | 作业从队列里弹出 | 在这里取这个作业的轮次，建"每次搜索的上下文" |
| Job 级：单个候选的试放 | `484-542` | 克隆工作表，逐个子组调 `allocateForSubJob`，`RecoverSubJobStatus`，`SaveOperations`，再逐个 `Discard` | 抽成 `tryJobInHyperNode`，返回 `{stmtList, 工作表, 分数, 拒绝记录, 是否就绪或 Pipelined}`。保存与撤销留给调用方：逐个试放的调用方保存后撤销，排序的调用方对胜者不撤销 |
| Job 级：选胜者 | `549`，实现在 `729-744` | 遍历 map 取严格更大的分数，并列取决于 map 的遍历顺序 | S2 打开时走并列键 |
| Job 级：采用胜者 | `556-570` | `RecoverOperations` 重放；继承工作表；记拒绝；`SaveJobDecision` | 抽成 `adoptJobWinner`。排序路径传入 `Merge` 得到的语句，不重放 |
| 子组级：单个候选的试放 | `623-651` | `captureHyperNodePlacement`；清子组的失败原因；克隆；`allocateResourcesForTasks`；保存；撤销；`restoreHyperNodePlacement` | 抽成 `trySubJobInHyperNode`。资源必要条件放在它的最前面 |
| 子组级：选胜者 | `659`，实现在 `748-770` | 只给试放成功的候选打分（`756`），`SelectBestHyperNodeAndScore` 随机裁决 | 排序路径在试放之前对整层打分；节点列表从视图取（P7a） |
| 子组级：采用胜者 | `666-683` | 重放；`AllocatedHyperNode` 取与**候选名**的最近公共祖先（`672`） | 抽成 `adoptSubJobWinner`。P3 保持取候选名；P7b 才改成实际落位 |
| 节点列表 | `938-962` | 取 `RealNodesList`；抽样目标按过滤前的长度算（`945`）；队列过滤带缓存（`949-955`）；过滤之后建 `nodeNameSet`（`957-962`） | 换成 `view.verifyNodes(hyperNode)`。`nodeNameSet` 必须在全部过滤之后建，这个先后要有单测（设计 §9"上游的提名节点先试"） |
| 提名节点 | `1027-1033` | 提名节点在 `nodeNameSet` 里才先试 | 不用改，随上一行自动按 L 判断 |
| 提名域 | `799-812`、`892` | 叶子集合取 `RealNodesList[pinned]` 的全部节点 | 取 `view.verifyNodes(pinned)`；域检查 `845-864` 不动 |
| 节点级并列 | `1232-1234` | 先问 `BestNodeFn`，没有结果才 `SelectBestNodeAndScore` | S2 打开时走并列键。`BestNodeFn` 有结果时不经过并列键（主线里没有插件注册它） |
| 总量检查 | `1306-1341`、`1343-1359` | 按 `RealNodesSet` 求和；域里没有节点时返回 `true`（`1345`） | 导出函数的签名不动（`placement_test.go:99` 在测），内部加一个按视图求和的版本。L 为空的候选要显式剔除并带原因，不能靠这个检查 |
| 没有候选时的返回 | `473-476`、`611-617` | 直接返回，不留拒绝记录 | 见 §4e |

现有测试直接调用内部函数的次数【运行，`git grep`】：`allocateResourcesForTasks` 9 处，`allocateFromNomination` 5 处，`allocateForSubJob` 2 处，`FilterGradientsByMinResource` 1 处。有的测试直接用 `&Action{…}` 字面量构造（`placement_session_test.go:109`），有的 `New()` 之后只设 `session` 和 `recorder` 就调内部函数。所以：

- 这四个函数的签名不变。
- 新增的每次搜索的状态做成一个结构体挂在 `Action` 上，所有读取点对 `nil` 安全：为 `nil` 时退回现行行为（全量节点列表、随机并列、不记记录）。

### 3.2 `framework/session_plugins.go` 与 `framework/hyper_node_candidate.go`

【读码】【判断】

| 位置 | 现状 | 是否要动 |
| --- | --- | --- |
| `HyperNodeGradientForJobFn`、`…ForSubJobFn`（`1161-1200`）、`resolveHyperNodeGradients`（`1205-1249`）、`intersectHyperNodeGradients`（`1263-1290`） | 按域名求交集 | **不动**。可用域走独立的回调，不走这里（§4b）。原型加的 `Scope` 标记和 `resolveHyperNodeGradientsWithScope` 都不需要 |
| `rebuildGradientsByTier`（`1292-1313`） | 层内按名字排序（`1302`），分配时窄层在前 | 不动。现行"按名字逐个试"的先后就来自这里 |
| `HyperNodeOrderMapFn`（`1115-1135`） | 把调用方给的节点列表原样传给插件 | 不动。调用方改传 L |
| `QueueNodeFilterFn`（`867-887`） | 启用标志缺省时跟随 `EnabledPredicate`（`873-877`） | 不动。`JobNodeFilterFn` 仿它写；启用标志建议复用 `EnabledHyperNodeGradient`，因为 GTA 的 required 规则现在就由它控制（`constraints.go:68`、`81`） |
| `SubJobReady`、`SubJobPipelined`、`JobReady`、`JobPipelined`（`437-546`） | 没有插件注册时返回 `true` | 旁边加"需要数的下界"（§4f） |
| `reconcileUnschedulableCache`（`1410-1443`） | 有拒绝记录就写缓存 | 加"不可缓存"的判断（§4e） |
| `HyperNodeContainsNomination`（`hyper_node_candidate.go:32-85`） | 按域名求交集的快速判断 | **不动**。设计 §4.4 第 2 条要求它保持保守。成员检查加在 allocate 里 |

### 3.3 `util/scheduler_helper.go`

【读码】

- `SelectBestNodeAndScore`（`195-210`）、`SelectBestHyperNodeAndScore`（`213-228`）用 `rand.Intn`。前者还被 `backfill.go:108` 和 `actions/utils/simulate.go:360` 调用。设计把确定性限定在 allocate（设计 §5.4），所以不改这两个函数，新增带裁决函数的版本。
- `PrioritizeHyperNodes`（`145-177`）返回"分数 → 域名列表"的 map，丢掉了各插件的分项。决策记录要分项，排序要一个有序的切片。建议新增一个返回 `[]{名字, 总分, 分项}` 的函数，旧函数留给逐个试放的路径。
- `lastProcessedNodeIndex`（`52`）是包级的全局游标，`PredicateNodes` 每次推进它（`predicate_helper.go:82`、`151`）。域内节点超过抽样阈值时，试放次数变了，游标的位置就变了。这是设计 §12.1"节点抽样"一行的来源，本任务不改，测试避开大域。
- `GetRealNodesByHyperNode`（`300-314`）遍历集合建列表（`306`），每个会话的节点先后不同。并列键取最小值，不依赖输入的先后；但任何"取第一个"的新代码都会引入不确定性，评审时要留意。

### 3.4 两个拓扑插件

【读码】【判断】

`network-topology-aware`：

- 装箱分只用传入 map 的键，不读节点列表（`network_topology_aware.go:425`、`436`），按域名查自己的缓存（`109-124`）。P7a 改成：传入的列表长度等于该域的全部节点时走缓存，否则按列表逐节点求 `Allocatable` 与 `Used`。提供方只做减法，长度相等就是集合相等。视图传全量时行为不变，所以这个改动不需要开关。
- 事件回调对每个事件遍历全部 HyperNode（`358`、`372`）。设计 §10 末尾提到可以改用反向索引，`HyperNodeIndex.Ancestors` 已有（`api/hyper_node_index.go:120`）。不在本任务范围，M1 的剖析里如果它占比高，单独提。
- 并列加分只发给"装箱分最高且并列"的候选（`398-405`）。现行在试放成功的候选之间算，排序路径在整层候选之间算，两者在子组已有任务在运行时可能不同。这是设计 §4.3.4 的已知例外，P3b 的差分用例要把这种场景单列。
- Job 级的分数：没有 SubGroup 策略的作业，默认子组继承作业的网络拓扑（`api/job_info.go:1487`），Job 级候选 C 的分数是默认子组在 C 里选出的子候选的分数。对 tier-1 的候选，子候选就是 C 自己，单独打分，不触发并列加分。原型用 `singleton` 参数复现这一点，正式实现里要写成明确的规则："Job 级的分数 = 各子组对候选本身的分数之和，每个候选单独打分"。

`group-topology-affinity`：

- 改动集中在 `hyperNodeGradient`（`138-171`）：参数打开且用途是分配时，hard 条目不再过滤候选，只返回搜索根之下的域（现在没有 hard 条目时走的分支，`159-170`）。
- 新注册的节点过滤：节点 n 被排除，当且仅当存在一个条目，n 的叶子域在该条目的层上的祖先被占用，或者没有这一层的祖先。后一半沿用现在的"解析不了就拒绝"（`265`）。两个查找都是 O(1)（`api/hyper_node_index.go:125`、`NodeToHyperNode`）。
- 占用是在求值时读的（`constraints.go:119-150`），对端不含自己（`constraints.go:171`），所以一次搜索内不变，符合设计 §4.9.1 的第二种提供方。
- 提名用的候选回调（`67-91`）不动。
- `TestNominationFastPathMatchesPluginGradients`（`constraints_test.go:296`）断言"快速判断 ⇔ 完整 gradient 里有候选包含提名域"。参数关着时它原样通过。参数打开时完整 gradient 变宽，等价不再成立，要改成"快速判断 ⇒ 完整判断"，并加被部分排除的父域的用例。这是检查点 2 里要用户确认的改动。

### 3.5 原型里不要照搬的结构

【读码，原型补丁】

| 原型的做法 | 位置 | 为什么不照搬 |
| --- | --- | --- |
| 环境变量开关；`tieRound` 是包级变量；`ProbeScopeUnion` 是包级变量 | 补丁 `allocate.go` 的 `New()`、`rank_verify.go`、`probe_scope.go` | 设计 §10："去掉原型的环境变量入口" |
| `deterministic() = deterministicTies \|\| rankThenVerify` | `rank_verify.go` | S3 隐含 S2（摘要第 5 条） |
| `alloc.scopeNodes` 由 `allocateForJob` 设置、`defer` 清掉 | `scope_repair.go` 的 `setScope`、`nodesInScope` | 隐式状态；提名域的快速路径和普通作业的路径读不到；可用域按域名集合表示 |
| `HyperNodeGradientResult.Scope` 与 `resolveHyperNodeGradientsWithScope` | `api/types.go`、`probe_scope.go` | 设计 §4.9.1 要求独立的回调，不是 gradient 结果上的标记 |
| `verifyRankedForJob` 把 Job 级循环体抄了一遍 | `rank_verify.go` | 两份循环体会分叉。先抽函数（P3a） |
| `rankedNeedsAllCandidates`：胜者留下被拒任务时整层退回逐个试放 | `rank_verify.go` | 设计 §4.4、§12.1 的规则是写"不可缓存"的标记 |
| `fitUpperBound` 把需要数写死为 gang 下限；按域名取节点；每个候选重新拼分组键的字符串 | `rank_verify.go` | §4f；节点列表应是参数；分组每次搜索算一次 |
| 被跳过的候选把原因写在第一个任务上，文本只有数字 | `rank_verify.go` | 设计 §4.2.3 要求带域名和资源名 |
| `alloc.trace` 没有上限，只在测试设置时才记 | `rank_verify.go` | §4d |
| `rankPolicy`、`forcedChoice`、`taskTrials` 等只供测试用的字段 | 补丁 `allocate.go` | 单元测试规范禁止为测试加注入点 |
| 重试的十多个对比用的变体 | `scope_repair.go` | 只实现设计选定的一种：`double`、`limit-recent`、去重、`stop`、计数条件（设计附录 C） |
| `selectorLabelKeys` 挂在 `Action` 上，靠 `Execute` 置空 | `scope_repair.go` | 放进每个周期重建的状态里 |

一处设计正文与原型取值的出入，P9c 开工前要定：设计 §4.5.1 描述的计数条件是按域的总量；设计的全部重试数据是用 `VC_PROBE_REPAIR_PRECHECK=nodes` 跑的（附录 C），它在按域总量之外还有逐节点的计数。

## 4. 原型没有的部分怎样实现

### 4a. 并列键的轮次：按作业、跨周期

【读码】会话每个周期重建，插件也是（`framework/framework.go:59-90`）。跨周期存活的只有三处：动作对象（单例）、调度器缓存、`unschedulable.JobCache`。

| 放在哪里 | 清理 | 代价 | 评价 |
| --- | --- | --- | --- |
| A. `allocate.Action` 的字段（建议） | 每个 `Execute` 开头删掉不在 `ssn.Jobs` 里的条目 | 每个周期 O(条目数)；条目数不超过曾经被尝试过的作业数 | 改动最小；测试里每个 `New()` 都从 0 开始，天然可复现 |
| B. 调度器缓存里的 `JobInfo` 字段 | 随作业删除自动清 | 每个被尝试的作业每个周期都要 `MarkJobDirty`，写回时逐个取缓存的互斥锁（`cache/cache.go:1887-1908`）；`JobInfo.Clone` 要带上 | 与 `NominatedHyperNode`（`api/sub_job_info.go:55-59`）是同一类状态，架构上更一致；每个周期多一批加锁 |
| C. 用全局的周期计数代替 | 不需要 | 无 | 不符合设计 §4.3.8：第一次尝试不可复现 |

A 的数据结构：

```go
// 每个作业一项，只在 allocate 里读写。
type tieRound struct {
    pgUID   types.UID // PodGroup 重建之后从 0 开始
    session types.UID // 最近一次尝试所在的会话
    round   uint32    // 此前被尝试过的周期数
}
type tieRounds map[api.JobID]*tieRound

func (r tieRounds) of(ssn *framework.Session, job *api.JobInfo) uint32
// 没有条目或 PgUID 不同：新建，返回 0。
// 条目的 session 与 ssn.UID 不同：round++，记下 ssn.UID。
// 相同：直接返回。一个周期里被访问多次只算一次。
```

- 取值点在作业从队列弹出处（`allocate.go:386`），两条分支共用。
- 作业键用 `JobID`（命名空间加名字），同名重建靠 `PgUID`（`api/job_info.go:449`）识别。
- 不在"作业没有待调度任务"时删条目。绑定失败、被 kubelet 拒绝的 Pod 回到待调度时要接着原来的轮次走，否则会再选同一个节点（设计 §4.3.8）。
- 哈希用标准库的 `hash/fnv`（`api/sub_job_info.go:21` 已在用），输入是单元 UID、候选名，再用一个 64 位的终混函数混入轮次。原型的注释说明了为什么不能把轮次直接接在 FNV 的输入后面：两个名字的相对先后在几乎所有轮次里都不变。不能用 `hash/maphash`，它的种子每个进程不同，重启之后同一串并列顺序重放不了。
- 三个层次的单元 UID：Job 级用 `job.UID`，子组级用 `subJob.UID`，节点级用 `task.UID`；轮次都取所属作业的。

### 4b. 节点视图 L：按节点集合表示，三个阶段共用

【判断】，接口形状依据设计 §4.9.1。

新的扩展点，仿 `QueueNodeFilterFn`（`api/types.go:341`）：

```go
// JobNodeFilterFn 收窄一个作业能用的节点。只做减法，保持输入的先后。
// reason 是被去掉的节点的原因，进决策记录和不可调度摘要。
type JobNodeFilterFn func(job *JobInfo, nodes []*NodeInfo) (usable []*NodeInfo, reason string)

func (ssn *Session) AddJobNodeFilterFn(name string, fn api.JobNodeFilterFn)
func (ssn *Session) JobNodeFilterFn(job *api.JobInfo, nodes []*api.NodeInfo) ([]*api.NodeInfo, []string)
```

框架在调用之后检查返回值是输入的子集，不是就报错并沿用输入（设计 §11.1"提供方返回输入之外的节点时报错"）。

allocate 里每次搜索一份的视图：

```go
type nodeView struct {
    alloc     *Action
    queue     *api.QueueInfo
    job       *api.JobInfo
    unified   bool                          // E1：筛选和排序也过队列过滤
    jobNodes  map[string][]*api.NodeInfo    // 候选域 → 经过作业过滤的节点，本次搜索内缓存
    reasons   map[string][]string           // 候选域 → 节点被去掉的原因
}
func (v *nodeView) rankNodes(hyperNode string) []*api.NodeInfo   // 总量检查、资源必要条件、域打分
func (v *nodeView) verifyNodes(hyperNode string) []*api.NodeInfo // 试放、提名节点、提名域的成员检查
```

| 阶段 | 现在读什么 | 改为 |
| --- | --- | --- |
| 总量检查 | `RealNodesSet[域]` 的全部节点（`allocate.go:1343-1359`） | `rankNodes` |
| 资源必要条件 | —（新增） | `rankNodes` |
| 域打分 | `RealNodesList[域]`（`allocate.go:756`） | `rankNodes` |
| 试放 | `RealNodesList[域]` 过队列过滤（`allocate.go:938-955`） | `verifyNodes` |
| 提名节点 | 上一行的结果（`allocate.go:1027-1028`） | `verifyNodes`，随上一行 |
| 提名域的成员检查 | `RealNodesList[提名域]`（`allocate.go:799-810`、`892`） | `verifyNodes` |

- `verifyNodes` = 候选域的节点 → 队列过滤（沿用现有的会话级缓存，键是队列加域，`allocate.go:113-116`）→ 作业过滤。
- `rankNodes` = 候选域的节点 → 作业过滤；E1 打开时再过队列过滤，这时它与 `verifyNodes` 相同。
- 没有提供方去掉任何节点时，两个函数都返回原来的切片，不复制。开关全关的成本是一次 map 查找。
- 设计 §10 步骤 4 规定资源必要条件"先按候选域的全部节点计算"，所以它读 `rankNodes`，不读 `verifyNodes`。读后者在逻辑上也成立，但 E1 的可见效果会提前出现在 S4 里，各开关的效果就分不清了。
- 抽样目标按过滤前的长度算，这一点保留（`allocate.go:944-945` 的注释）。

可用域打开之后还要补一步现在没有的筛选：`verifyNodes` 为空的候选直接剔除，原因写"被 <提供方> 排除"。总量检查做不了这件事：它在域里没有节点时返回 `true`（`allocate.go:1345`），在没有 `minResources` 或单元已有落位时整个跳过（`allocate.go:1312`）。

设计 §4.2.2 对提供方的要求（"新增的候选排在它按名字过滤时保留的全部候选之后"）在这个实现下的论证【判断】：比较层及以下的域，要么全部节点被排除（L 为空，被剔除），要么全部可用（L 等于全量，与现在相同）；新增的候选都在比较层以上。这依赖规则的树。GTA 的单测要直接断言这一点。

### 4c. 保留胜者的 `Statement`，不撤销后重放

【读码】现行的做法和它留下的状态：

- 子组级：试放得到 `stmt`；`SaveOperations` 把每个任务**克隆**一份存起来（`statement.go:442-457`，克隆在 `447`）；`Discard`；每个候选之后 `restoreHyperNodePlacement`（`allocate.go:650`）；选出胜者后 `RecoverOperations` 用克隆出来的任务再 `Allocate` 一遍（`statement.go:459-484`）；然后把 `subJob.AllocatedHyperNode` 设为它与候选名的最近公共祖先（`allocate.go:672-674`）。
- Job 级：每个候选试完调 `RecoverSubJobStatus`，把作业和各子组的 `AllocatedHyperNode` 恢复到进入 `allocateForJob` 时的快照（`allocate.go:463`、`516`；`recorder.go:103-131`）。子组的落位另记在 `recorder.subJobDecisions[作业][Job 级候选名]` 里（`recorder.go:55-63`），提交时由 `UpdateDecisionToJob` 写回（`allocate.go:399`；`recorder.go:65-101`）。
- 作业没有就绪时语句既不提交也不撤销（`allocate.go:395`、`425`）。

保留胜者的做法：

| 层 | 做法 |
| --- | --- |
| 子组级 | 胜者的 `stmt` 不撤销，直接返回。落位记录照现行的先后：先 `restoreHyperNodePlacement`，再按 `allocate.go:672-674` 写。原型就是这样做的 |
| Job 级，没有 SubGroup 策略的作业（P3b） | `stmtList` 里只有默认子组的语句。`finalStmt := NewStatement(ssn); finalStmt.Merge(stmtList...)`。`RecoverSubJobStatus` 照常调用，`SaveJobDecision` 照常记 |
| Job 级，SubGroup 作业（P6） | 同一段代码，`stmtList` 有多个。失败的候选按现行的方式逐个 `Discard`（`allocate.go:539-541`） |
| 重试成功（P9a） | 同上。每次重试之前清掉这个容器名下的子组决定（见下） |

与现行在会话状态上的三处差别，差分测试要知道【读码】：

1. 现行重放之后，作业的任务表里是克隆出来的 `TaskInfo`（`UpdateTaskStatus` 先删后加，`api/job_info.go:787-796`）；保留胜者之后是原来的对象。
2. 克隆只带节点名和状态（`api/job_info.go:366`），所以现行重放之后任务的 `JobAllocatedHyperNode` 是空的；保留胜者之后它留着打分时的值。没有读到在分配之后读这个字段的代码。
3. `Discard` 给每个任务记"上一次事务"（`statement.go:381`），提交时清掉（`statement.go:407`）。胜者不再经过 `Discard`。作业只被 Pipeline、语句没有提交时，Pod 条件消息里"可能被分配到 X"的节点名取自这个字段（`api/job_info.go:989-1012`），新旧路径可能不同。没有运行验证，列在"未验证的风险"里。

所以差分测试比较会话终态时要选字段比较（节点的空闲与预留、队列已分配量、NTA 的已用量、落位记录），不能对 `TaskInfo` 整体做深比较。

`Recorder` 的残留【读码】【判断】：`subJobDecisions` 按 Job 级候选名分桶，同一个候选试放多次时，前一次记下的子组决定不会被清掉。弹性作业的重试里，某个子组在失败的那次放下了、在成功的那次没有放，提交时旧的决定会被写回。原型加了 `ClearSubJobDecisions`。正式实现里更干净的做法是让子组决定随 `tryJobInHyperNode` 的返回值走，采用胜者时才写进 `Recorder`。这样 P3a 抽函数时就能定下来，P9 不必再补。

### 4d. 决策记录：结论类别、上限、输出位置

【判断】，输出位置依据【读码】。

结论类别：

| 类别 | 何时 | 带什么 |
| --- | --- | --- |
| 选中 | 试放通过 | 名次、总分、各插件的分项 |
| 验证失败 | 试放了，没有通过 | 第一个放不下的任务与它的节点级原因 |
| 被资源必要条件跳过 | 没有试放 | 域名、限制它的资源、最多放几个、需要几个 |
| 未评估 | 排在胜者之后 | — |
| 被筛选排除（不进名次） | 容器规则、总量检查、L 为空 | 提供方或约束、差多少资源 |

类别不准的来源和修法：原型在没有 SubGroup 策略的作业上，资源必要条件只在子组级算，Job 级看到的是"子组没放下"，于是记成"验证失败"（设计 §12.1）。修法是对这类作业在 Job 级直接算：默认子组必须整个落在候选 C 里，C 的任何子候选的节点都是 C 的节点的子集，所以"C 的 L 上最多放的个数小于需要数"能推出每个子候选都放不下。Job 级跳过，结论就是"被资源必要条件跳过"，还省掉了子组级的那一轮。

上限：

- 每次 `Execute` 重建（先例 `allocate.go:161`）。
- 每个作业只留：各类别的计数（始终准确）；胜者和排在它前面的候选，至多 N 行（建议 16）；稳定选出的一条失败原因。子组级的逐行明细不保留，产生时直接写日志。
- 超出上限的部分只计数，记录里写"另有 n 个"。
- 日志级别不够、S5 又关着时，不构造逐行明细。

输出位置【读码】：

| 情形 | 现有通道 | P5 做什么 |
| --- | --- | --- |
| 不可调度 | `job.JobFitErrors`（域一级的摘要，`api/job_info.go:1430-1462`）和 `job.NodesFitErrors`（节点一级）。gang 在 `OnSessionClose` 里拼成 PodGroup 条件消息（`plugins/gang/gang.go:254-255`、`api/job_info.go:909-947`）；同一份摘要也进每个待调度 Pod 的条件消息（`api/job_info.go:1013-1018`） | 在摘要里加各类别的计数、可用域与被排除的域。不加名次、轮次、重试次数（设计 §4.6 第三条约束） |
| 已调度 | `klog` | 每次决策一行，V(3) 或 V(4) |
| 统计 | `pkg/scheduler/metrics/metrics.go` | 每次决策的候选数、试放次数、跳过数、胜者名次。不加作业名的标签 |

摘要会进每个 Pod 的条件消息，所以长度要有上限；一个 1000 个 Pod 的作业，摘要每变一次就是 1000 次 Pod 状态更新。

**稳定选取要提前到 P3b。**【运行】探测 B（未修改的起点）：两个机架都失败时，条件文本里的节点级原因取自 `rack-b`，把两个机架的节点数对调之后仍是 `rack-b`。原因是每个候选试放之前都清空失败原因（`allocate.go:492`、`629`），留下来的是最后试的那个；现行按名字的先后试，所以稳定。探测 D（原型上）：排序之后最后试的是名次最末的，并列时名次随轮次变，文本跟着变。S2 关着、并列用随机数打乱时也一样，所以稳定选取跟着 S3 走，不跟着 S2 走。

P3b 的做法：失败的候选试完之后，把它的节点级失败原因和各任务的"上一次事务"暂存下来；一层全部失败时，写回按现行规则应当留下的那一份，即最后一层里名字最大的候选。这样 P3b 的文本与现行逐字相同，P5 再按用户批准的格式改。

### 4e. 不可调度作业缓存的规则，以及总量筛选缺的拒绝记录

【读码】缓存的两个性质决定了实现方式：

- 作业只有在本会话留下了拒绝记录时才进缓存（`framework/session_plugins.go:1410-1443`）。任何一条记录的插件没有注册唤醒提示，整个作业就不缓存（`unschedulable/cache.go:130-145`）。
- 同一个（插件，来源）下，只要有一条记录不带键，合并之后就不带键（`framework/session_rejections.go:85-116`）。不带键的资源类记录，在任何节点上释放了被拒任务请求的资源维度时都会唤醒（`plugins/predicates/hintprovider/resource_fit_provider.go:156-170`）。

| 规则（设计 §4.4） | 阶段 | 实现 |
| --- | --- | --- |
| 发生过提前停止、会话结束时仍有任务没调度 → 不可缓存 | P3b | 新增 `ssn.MarkJobUncacheable(jobID)`：记在 `jobRejectionTracker` 的一个集合里，不受 `CollectJobRejections` 的作用域影响。`reconcileUnschedulableCache` 里先判断它，命中就 `Forget`。在排序循环选出胜者而后面还有候选没试时调用 |
| 被资源必要条件跳过的候选 → 不带节点键的资源类记录 | P4 | 往这个候选的拒绝记录里加 `Rejection{Plugin: resourcefit.ProviderName, Source: RejectionPredicate, Tasks: 单元待放任务的 ID}`，不带 `HintKeys`。走现有的通道：全部失败时 `recordJobRejections`（`allocate.go:576`、`690`），有胜者时 `recordAllowedCandidateRejections`（`allocate.go:704-725`） |
| 重试第一条：失败的重试里的拒绝记录并入 | P9a | 并进 `failedCandidateRejections`。原型已做 |
| 重试第二条：被容量门槛、计数条件跳过的候选域 → 不带键的记录 | P9c | 同 P4 的写法 |
| 重试第三条：重试成功时胜出那次的记录按正常规则并入 | P9a | `recordAllowedCandidateRejections` |
| 重试第四条：做过重试的试放而仍调度不了 → 不可缓存 | P9a | `MarkJobUncacheable`。只被容量门槛或计数条件挡住的不标 |

不建议用"加一条没有唤醒提示的插件名的记录"来实现不可缓存。它靠的是 `Record` 的一个副作用，读代码的人看不出意图。

`Tasks` 填什么：填这个单元工作表里全部待放的任务。`ComputeSkip` 按这些任务判断 gang 的下限还够不够得着（`unschedulable/hint.go:164-185`）。只填第一个任务，弹性作业会只跳过这一个任务而继续调度其余的。

总量筛选缺的记录【读码】：`FilterGradientsByMinResource` 去掉的候选不留任何记录。候选全被去掉时函数直接返回（`allocate.go:473-476`、`611-617`）；部分被去掉时，被去掉的那些对 `failedCandidateRejections` 没有贡献。漏唤醒出现在混合的情形：一部分候选被总量筛选去掉，另一部分试放失败并留下带节点键的记录。作业进了缓存，被去掉的域上释放资源时键对不上。候选全被去掉时作业没有记录，不进缓存，不漏。

补法：统计里有被排除的候选（`resourceStats.ExcludedByTier` 非空）时，往 `failedCandidateRejections` 加一条不带键的资源类记录。

**开关归属要定。** 这是主线上现存的缺陷，不是重构引入的。两种做法：

| 做法 | 评价 |
| --- | --- |
| 随 S4 生效 | 守住"开关全关时行为不变"。缺陷在开关关着时仍在 |
| 不设开关，单独一个修复提交 | 可以单独上游，最容易被接受。但缓存打开时开关全关的行为变了（唤醒变多），与"所有开关默认关闭、关闭时没有回退"的约定有出入，要用户同意 |

我倾向后一种，前提是用户确认。

### 4f. 没有 gang 插件时资源必要条件的"需要数"

【读码】

- 验证接受一次试放的条件是 `SubJobReady` 或 `SubJobPipelined`（`allocate.go:1097-1107`），并且至少放下一个任务。
- 没有 SubGroup 策略的作业，这两个函数转给 `JobReady`、`JobPipelined`（`session_plugins.go:438-440`、`462-464`）。
- 没有插件注册就绪函数时 `JobReady` 返回 `true`（`session_plugins.go:496-514`）。于是每放下一个任务就返回（`allocate.go:1092`），提交，再把作业放回队列（`allocate.go:395-404`）。
- 注册就绪函数的只有 gang（`plugins/gang/gang.go:191`、`199`）和 extender（`plugins/extender/extender.go:329`）。注册 Pipelined 投票的有 gang（`211`、`213`）、sla（`plugins/sla/sla.go:153`）、tdm（`plugins/tdm/tdm.go:305`）。
- `JobPipelined` 逐层投票：一层里有反对就返回否；一层里有赞成而没有反对就返回是，不看后面的层（`session_plugins.go:518-546`）。

【运行】探测 C（未修改的起点），4 个 Pod 的硬拓扑作业，`minAvailable` 是 4：

| 机架 | gang 启用 | gang 不启用 |
| --- | --- | --- |
| 每个机架总量只够 2 个 Pod | 0/4 | **0/4** |
| 每个机架总量够 4 个，节点碎片只放得下 2 个 | 0/4 | **2/4** |

第一行说明主线的总量筛选已经无条件用了 gang 下限：`SubJobInfo.GetMinResources` 按 `MinAvailable − 已就绪 − 等待 − 尽力而为` 取最小的几个请求相加（`api/sub_job_info.go:296-297`），调用它的地方不看插件配置（`allocate.go:607-610`）。第二行是设计 §12.1 说的回退发生的区间。

方案比较：

| 方案 | 做法 | 评价 |
| --- | --- | --- |
| A. 由就绪插件声明，框架合成（建议） | 新回调 `SubJobMinTasksFn(job, subJob) int`，gang 注册。框架的 `ssn.SubJobPlacementLowerBound(job, subJob)` 按下面的规则合成 | 公式挨着判定，gang 改了判定时一起改。多一个扩展点 |
| B. 框架里按结构判断，公式写在框架里 | 规则同 A，gang 的公式由框架自己算 | 少一个扩展点；公式与 gang 分在两处，gang 变了不会报错 |
| C. 需要数恒取 1 | 只在一个任务都放不下时跳过 | 永远安全；设计 §5.2 的碎片例子里它仍然有效（放得下 0 个），但"放得下 3 个、需要 8 个"这类剪不掉 |

合成规则（A 和 B 相同）：

- 就绪一侧：全部启用的就绪函数都要通过，所以各插件声明的下界取最大值是安全的；没有声明的插件只会加约束，不影响下界的正确性。没有插件注册时下界是 0。
- Pipelined 一侧：只看**第一个**含有已启用投票函数的层。这一层里有声明的插件，下界取它们的最大值；这一层之前不可能有赞成票，这一层里的反对票会直接否决。没有这样的层时下界是 0。
- 需要数 = max(1, min(就绪一侧, Pipelined 一侧))。

逐个情形核对【判断】：默认配置（gang 在第一层）得到 gang 的下界；没有 gang 得到 1；sla 与 gang 同层，gang 的反对有效，得到 gang 的下界；sla 在 gang 之前的层，可能先投赞成，得到 1；extender 判定就绪而 gang 也在，就绪一侧取 gang 的下界，仍然安全。

gang 声明的值：SubGroup 作业取子组的 `MinAvailable − ReadyTaskNum − WaitingTaskNum − PendingBestEffortTaskNum`（与 `SubJobInfo.IsPipelined` 对应，`api/sub_job_info.go:243-245`）；其余作业取作业一级的同一个式子（`api/job_info.go:1356-1358`）。

设计 §11.1"相对 main 的回退"第一条和 K25 是这一项的验收。

### 4g. 重试的同类判定要用的标签键声明

【判断】，依据设计 §4.5.1、§4.9.2。

接口放在会话的注册函数里，与其他扩展点一致。插件接口本身只有 `Name`、`OnSessionOpen`、`OnSessionClose`，不往上加方法：

```go
// PodMetadataKeysFn 返回插件在过滤或打分时直接读的 Pod 标签键和注解键。
type PodMetadataKeysFn func() (labels, annotations []string)

func (ssn *Session) AddPodMetadataKeysFn(name string, fn api.PodMetadataKeysFn)
// complete 为 false：有启用的过滤或打分插件没有声明。
func (ssn *Session) PodMetadataKeysRead() (labels, annotations sets.Set[string], complete bool)
```

- "启用的过滤或打分插件"的判定：插件注册了谓词、前置谓词、节点打分（三种）、最佳节点、域打分、队列节点过滤、作业节点过滤里的任何一个，并且对应的启用标志打开。
- 兜底：`complete` 为 `false` 时每个子组自成一类。P9a 不实现这个接口，等于始终走兜底。
- 用注册函数而不是静态列表：GPU 独占规则读的标签来自插件参数（`plugins/deviceshare/gpuexclusive.go:36`），会话打开时才知道。
- 每个周期在第一次重试时算一次，与选择器键的集合一起缓存在每个周期重建的状态里。

主线里要逐个核对并补声明的读取方【运行，`git grep`，只到文件一级】：`plugins/deviceshare/gpuexclusive.go`、`api/devices/nvidia/vgpu/`、`api/devices/nvidia/gpushare/share.go`、`api/devices/ascend/`、`plugins/resource-strategy-fit/resource_strategy_fit.go`、`plugins/cdp/cdp.go`、`plugins/pdb/pdb.go`、`plugins/task-topology/util.go`、`plugins/util/nodelock/nodelock.go`、`plugins/predicates/cache.go`。NUMA 策略和可回收区经 `TaskInfo` 的字段读，要另外核对。这份清单是 P9b 的工作量估计，不是完整的审计。

选择器键的收集沿用原型的 `selectorLabelKeys`，再补设计点名的一处：默认拓扑分布约束用到的 Service、ReplicaSet 等的选择器。这一处没有原型，也没有读对应的代码。

## 5. 验证计划评估

### 5.1 设计 §11.1 各行放在哪里

判断依据是 `docs/development/development.md` 的单元测试规范：表驱动；不为测试加注入点；不无故重复；扩展现有的测试。

| §11.1 的行 | 仓库内 | 留在任务目录 |
| --- | --- | --- |
| 选出的域与现行相同 | 十几到二十个有名字的场景，开关关与开各跑一次，断言绑定结果和选定的终态字段相同 | 700 个随机会话、2800 次单作业运行；独立的合法性检查程序 |
| 跨周期不丢可调度性 | 子组级和节点级各一个多周期用例。周期数是场景的一部分，不算无故重复。同一个缓存上连开会话的写法有先例（`placement_session_test.go:45-165`） | — |
| 用户报告的缺陷及其变体 | 设计 §5.3 表里的九个场景加两个没有公共父域的变体，一张表 | — |
| 少漏解 | 几个固定的小场景 | 求解器和与它对照的随机族 |
| 可用域 | 全部。"新增候选排在原有候选之后"放在 GTA 的包里 | — |
| 重试 | 每条规则一个用例；每个用例断言重试次数不超过 D，D 由测试按作业结构另算；结束原因；失败不留痕迹；缓存的四条；相同输入跑两次结果相同 | 所有"对照"（换成别的规则时断言必须失败）：它们要一个能切到错误规则的开关，属于为测试加的注入点，只能在任务目录里用变异补丁跑。与求解器、匹配算法对照的随机族 |
| 已知的漏解 | 两三个最小的反例，写明是已知限制 | 其余 |
| 评分表与排序 | 单独打分与一起打分相同（NTA、GTA 的包里）；资源必要条件的碎片用例表；记录的不变量与上限 | 资源必要条件的随机小场景 |
| 插件兼容 | 扩展 `TestAllocateWithDRA`（`allocate_test.go:2669`）、`TestAllocateTopologyRejections`（`6402`）、`TestAllocateResourceFitRejectionCarriesHintKeys`（`6647`） | — |
| 提名 | 全部。扩展现有的提名用例（`allocate_test.go:5894-6400`）。"判断在过滤之后"用三个没有 SubGroup 策略的变体固定下来 | — |
| 测试自身的成功口径 | 仓库内用 `ExpectBindMap` 断言 | 只对随机测试有意义 |
| 权重 | 设计 §4.8.2 的例子，一张表 | — |
| 开关 | 复位、非法组合降级、键被删掉；`TestParseArgs`（`allocate_test.go:74`）加用例 | — |
| 相对 main 的回退 | 全部。探测 C 的两个场景是现成的用例 | — |
| 扩展合同 | E1 的部分，扩展 `TestAllocateNodeGroupCandidates`（`allocate_test.go:6737`）；提供方返回多余节点的用例仿 `TestQueueNodeFilterFn`（`session_plugins_test.go:752`） | E2–E4 不在范围 |
| 关系约束 | 不在范围 | — |

"开关全关时新分支不可达"在仓库内的写法：P1 的事件计数用例（成功路径 2·T·R+T 次 Allocate 事件）在每个阶段、开关全关时都原样通过。这个次数对新路径不成立，所以通过就说明走的是旧路径。

基线【运行】：起点上 `actions/allocate`、`framework`、两个拓扑插件、`util` 五个包全部通过，allocate 包 33.3 秒，总共约 40 秒，峰值内存 1.8 GB。每个阶段的门槛跑这五个包即可。

### 5.2 Kind 场景归到哪个阶段

| 阶段 | 场景 |
| --- | --- |
| P2 | K14、K27 |
| P3b | K8、K11、K28；K7 的落位部分 |
| P4 | K25、K26、K29 |
| P5 | K7、K8 的日志部分；K9；K16 |
| P6 | K7、K11 的 SubGroup 版本（设计没有单独编号，建议加） |
| P7b | K1、K2(a)–(d)、K3、K6、K10、K12、K13、K18、K19；K20、K21 是观察项 |
| P8 | K31 |
| P9a | K4、K5、K23、K24、K32、K34、K35、K37、K38、K39 |
| P9b | K36（成倍提前） |
| P9c | K23 里"被计数条件、容量门槛跳过"的那一半；K33 |
| P10 | K30 |
| 不在范围 | K15、K17、K22 |

K37、K38 归 P9a：它们的三个子组来自三个策略，各成一类，不依赖同类判定。K36 断言提前集合的大小是 1、2、4，依赖成倍提前，归 P9b。

### 5.3 缺口，以及 8 个节点以内做不了的

1. **K36 的第二个变体**要 10 个机架，每个机架至少一个节点，超过 8 个。用 KWOK 的假节点（`benchmark/` 里有现成的脚本），或者只做单元测试。
2. **依赖"哪个机架分数高"的场景**（K7、K8、K16、K37、K38）。设计说"卡用扩展资源模拟"。NTA 的装箱分默认只算 CPU 和内存（`network_topology_aware.go:169-175`），扩展资源要在 `hypernode.binpack.resources` 里配了才算。Kind 的节点 CPU 和内存都一样，只用扩展资源造差异的话，各机架的装箱分相同，名次由并列键决定，场景不成立。两个办法：调度器配置里把模拟的资源加进装箱权重；或者用带 CPU 请求的占位 Pod 造出各节点不同的空闲量。后者不依赖配置，建议用它。
3. **K27** 设计写的是准入 webhook。用 `ValidatingAdmissionPolicy` 对 `pods/binding` 写一条 CEL 规则就够，不用部署 webhook 服务。
4. **K26、K33、K39** 要打开 `UnschedulableJobCache` 特性门控，这要重启调度器，与"只改 ConfigMap"的场景分开安排。唤醒有现成的指标可以断言（`metrics/metrics.go:268`）。
5. **K11 的 DRA 版本**依赖示例驱动能不能在当时的 Kind 版本上装起来，设计已写"可用时"。
6. **设计没有覆盖的场景**，建议补：
   - 探测 D 的场景（几个同分的机架全部失败，连续若干个周期）。它与 K9、K29 的差别是候选必须同分。
   - SubGroup 作业版本的 K7、K11（P6）。
   - S6 打开时注解里的落位：作业落在 B、C 上，注解是它们的公共父域；没有公共父域时注解为空，不是虚拟根名。K2 的观察项里有后一半。
7. **规模**。Kind 上 K13、K29、K32 只能看趋势。M1、M2 用 `benchmark/` 的 Kind 加 KWOK；它的 `TOPOLOGY_RACKS` 默认是 4，要调到 32 以上，否则"候选域多"这个前提不成立。

### 5.4 P1 的范围

【判断】仓库内的表征测试只固定后续要保持的行为。两类不要放进仓库：

- **缺陷的复现。** "DRA 重放失败 20 次里 20 次"、"用户报告的场景 0/4"断言的是错误的行为。上游不会接受断言缺陷的测试，修复之后还要反过来改断言。它们留在任务目录作为基线证据，到修复它的阶段（P3b、P7b）以"开关开：成功"的用例进仓库；同一张表里要不要加"开关关：失败"由评审决定。
- **并列时的随机结果。** 现行在并列时随机，断言具体的域会不稳定。表征用例要么选没有并列的场景，要么断言集合和不变量。

协调者在 `volcano-015` 里有一份未提交的 `hypernode_domain_benchmark_test.go`（分析期间出现，不属于起点 commit）。只看了函数清单：它用计数插件报告事件数和谓词数，建会话的时间用 `StopTimer` 排除在外，方向是对的。现有的 `BenchmarkAllocate` 把建会话也计了时（`allocate_test.go:289-368`），不适合当回归门槛。

## 6. 风险与选项；与协调者计划不一致的地方

### 6.1 不一致的地方

| # | 计划 | 我的意见 | 依据 |
| --- | --- | --- | --- |
| D1 | 开关照 `predicateErrorCacheEnable` 的写法 | 那个写法删键之后不回到默认。每个周期先复位 | 【运行】探测 A |
| D2 | 所有开关都是 allocate 的动作参数 | S6 做成 GTA 的插件参数 | 【读码】§2.3 |
| D3 | P3 只含排序→验证和保留胜者 | 加上不可缓存的标记和失败原因的稳定选取 | 【运行】探测 B、D；【读码】§4e |
| D4 | P5 才处理条件消息 | 稳定选取在 P3b；P5 只管格式 | 同上 |
| D5 | P3、P7、P9 各一个分支 | 各拆出纯重构或保守的第一段 | 【判断】§1.4 |
| D6 | （隐含）S3 带着固定并列 | S3 不隐含 S2 | 【读码】原型 `deterministic()` |
| D7 | P1 把探测整理成仓库内的表征测试 | 缺陷的复现不进仓库 | 【判断】§5.4 |
| D8 | 我的任务说明要求在 `/tmp` 下建 worktree | 我的运行约束不允许写 `/tmp`。改在工作区里建，已删除 | 见文末 |

### 6.2 风险

| # | 风险 | 选项 | 建议 |
| --- | --- | --- | --- |
| R1 | **上游不接受可用域的语义。** 现有设计文档写明"更粗的候选跨了多个域，不是 required 条目的合法候选"（`docs/design/group-topology-affinity.md:406`） | ① 先提设计文档的修订，等结论再提 P7b。② P7b 默认关，文档写两种语义。③ 改用逐节点的谓词表达排除（设计 §12.2 第 13 项，范围更大） | ①。P7a、P8 不受影响，可以先走 |
| R2 | **新扩展点和配置项太多。** 三个新回调（作业节点过滤、需要数、Pod 元数据键），八个键 | ① 按阶段各带各的。② 需要数用 §4f 的方案 B，少一个回调。③ P9b 推迟，P9a 始终走兜底，少一个回调 | ①，评审有阻力时退到 ②、③ |
| R3 | **哈希并列键没有先例**（设计 §4.3.8 自己写明） | ① 照设计。② 上游要求时退到按名字，丢掉"不同作业分散"和"每次换一种选法" | ①，把 §4.3.8 的两张表带进 PR 说明 |
| R4 | **长期调度不了的作业的状态写入变多** | 稳定选取（§4d） | P3b 做，探测 D 的场景进仓库 |
| R5 | **缓存打开时漏唤醒** | §4e | P3b、P4 各带各的 |
| R6 | **节点抽样。** 域内节点多于抽样阈值时，游标随试放次数变（`predicate_helper.go:82`、`151`），新旧路径落位不同；游标是进程级的，S2 的"相同输入相同结果"在这种域里不成立 | ① 记为限制（设计的做法）。② S2 打开时抽样的起点改为由任务和轮次决定 | ①。M1 的 1024 节点基准里 zone 有 256 个节点，会触发抽样；比较落位时只比机架一级 |
| R7 | **节点级并列键的成本。** 现行是一次 `rand.Intn`；并列键要对每个并列的节点算一次哈希 | P2 的基准里加一组没有拓扑的作业、节点同分的场景 | 先量。数量受抽样目标限制，预计不大【判断】 |
| R8 | **重试在失败路径上没有可调的量**（设计 §12.1） | 设计 §12.2 第 3 项第七点：周期级的保险 | 按用户的决定先不设；M2 的数字不可接受时再议 |
| R9 | **同类判定合错会丢解** | P9a 与 P9b 分开；拿不准按不同类 | 见 §1.4 |
| R10 | **E1 改变队列配置了节点过滤的作业的落位** | 独立的开关，已批准 | NTA 按列表重算的成本在 M2 里量 |
| R11 | **S6 关掉之后已经跨域的作业补不了 Pod**（设计 §9"开关回退"） | 文档写明；K12、K30 验证 | 照设计 |
| R12 | **十个堆叠分支的 rebase。** 设计的 base 到本任务的起点之间上游有 13 个提交；这次没有碰到相关文件 | 纯重构的分支尽早定型；每个里程碑 rebase 一次并重跑门槛 | — |
| R13 | **落位记录变粗之后反亲和的保守回退范围变大。** 作业没有任何已放下的任务时，占用按记录的 `AllocatedHyperNode` 展开到比较层（`api/hyper_node_index.go:200-210`）。S6 之后记录可能是 B、C 的公共父域，展开会把 A 也算进去 | P7b 的落位记录用例里加这个情形 | 没有运行，见"未验证的风险" |

## 未验证的风险

下面各条都没有运行，只有读码或推断。

1. **保留胜者之后 Pod 条件消息里的节点名。** 作业只被 Pipeline、语句没有提交时，消息取自"上一次事务"（§4c 第 3 点）。新旧路径在这种情形下的文本是否相同没有测。
2. **§4f 的合成规则**只按主线里现有的五个注册方逐个推了一遍。extender 的就绪函数是远程调用，它的行为不在分析范围内。
3. **§4b 的"新增候选都在比较层以上"**以规则的树为前提。节点选择器重叠的拓扑（`api/hyper_node_index.go:76-84` 的 `overlappingNodes`）没有分析。
4. **虚拟根名进注解。** 读码看，现行在胜者是虚拟根时就会把它的名字写进作业的落位记录（`recorder.go:71`），再原样同步到注解（`framework/job_updater.go:107-133`）。带 preferred 反亲和、只有集群整体放得下的作业可能已经如此。没有运行，不确定中间有没有别的环节拦住。P7b 实现"注解不写虚拟根名"之前先在起点上复现一次。
5. **现有 `Recorder` 的残留**（§4c）在主线上是否已经可达没有验证。一个周期里同一个作业被访问两次时，前一次失败的候选留下的子组决定还在。
6. **资源必要条件对设备类资源**。读码的结论是它与内置的资源谓词用同一个量（`allocate.go:1278-1291`），所以不会比验证更严。deviceshare 的各种设备是否都把资源记在 `InitResreq` 里没有逐个核对。设计 §11.1 要求有这个用例。
7. **默认拓扑分布约束用到的选择器**（§4g）没有读对应的代码。
8. **上游改动对设计结论的影响。** 设计的 base 到起点之间，SubGroup 策略不带 `matchLabelKeys` 时全部 Pod 归到这个策略的一个子组（`api/job_info.go:1500-1501`）。重试的同类判定和 D 的计算都以"一个策略有多个子组"为常态；这种只有一个子组的策略下 D 是 1，行为应当正确，但没有探测覆盖。
9. **探测 D 是在原型上跑的**，不是正式实现。它说明的是"按名次试放加带轮次的并列"这个组合的后果，与具体实现无关；正式实现的文本格式不同时，现象相同、内容不同。
10. **规模。** 本报告没有做任何性能测量。§4b 说"开关全关的成本是一次 map 查找"、R7 说"预计不大"都是判断。

## 运行记录与清理

环境：go1.27.3 linux/amd64，32 核，125 GB 内存。所有 `go test` 都带 `ulimit -v 40000000`。

| 运行 | 对象 | 结果 | 日志 |
| --- | --- | --- | --- |
| 探测 A：参数粘住 | 起点，未修改 | 第二个周期没有键，值仍是 `false` | `proposal-analysis/probe-run.log` |
| 探测 B：失败文本取自哪个候选 | 起点，未修改 | 两种机架大小下都是 `rack-b` | 同上 |
| 探测 C：没有 gang 时的部分绑定 | 起点，未修改 | 有 gang：0/4；没有 gang：2/4（总量够、碎片不够） | 同上 |
| 探测 C 的另一组：总量不够 | 起点，未修改 | 有无 gang 都是 0/4。这一组是探测的第一版，日志没有保留，数字记在 §4f 的表里 | — |
| 探测 D：并列轮换时的失败文本 | 起点加原型补丁（`git apply` 干净） | 现行路径 6 轮都是 `rack-c`；排序路径是 c、a、b、c、b、a | `proposal-analysis/probe-run-prototype.log` |
| 基线 | 起点，未修改，五个包 | 全部通过，40 秒，峰值 1.8 GB | `proposal-analysis/baseline-packages.log` |
| 直接调用内部函数的测试个数 | `git grep` @ 起点 | 9、5、2、1 | §3.1 |

探测的源码：`proposal-analysis/zz_analyst_probe_test.go.txt`，是最终版，含探测 D。D 用到原型的字段，在未修改的起点上编译要先去掉 D；A–C 的日志就是在没有 D 的版本上跑的。它是一次性的，不符合单元测试规范，不要放进任何分支。

没有运行的：004 的探测；任何 Kind、Docker、基准。

清理：

- 任务说明要求把临时 worktree 建在 `/tmp/vc015-analyst`。我的运行约束不允许往 `/tmp` 写文件，所以建在了工作区的 `.015-analyst-scratch/wt`，Go 的临时目录也指到那里。分析结束后已 `git worktree remove --force` 并删除整个目录，`git worktree prune` 之后列表里没有它。
- 没有碰 `/tmp/vc015-proto`、`volcano-015`、`.015-beh-scratch` 和其他 worktree。`volcano-015` 里只读过文件。
- 工具把一次过长的输出自动存到了 `/tmp` 下的一个文件里，已删除。
- 没有创建 Kind 集群、Docker 镜像、GitHub 的 issue、PR 或评论。没有安装任何 Python 包。改探测文件时有一次误调了系统的 `python3`（输入为空，没有执行任何代码），之后改用 `sed`；这不符合"Python 只经 `uv`"的约定，记在这里。
