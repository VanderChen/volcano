# 015 客户行为与回归分析（提案阶段）

- 角色：customer behavior and regression analyst。只做分析和探测，不实现功能，没有改 `volcano-015` 和 `/tmp/vc015-proto`。
- 改前：上游 `master` @ `2006640ed881e632119eedb9d3fac82819402301`，未修改（下称"未修改的代码"）。
- 改后的参照：同一 commit 加 `004/probes/prototype-round8-upstream-master-d423e427c.patch`（下称"原型"），开关用 `VC_PROBE_*` 环境变量强制打开。原型只是参照，不是 015 的实现；凡是"改后"的测试结果，说的都是原型的行为。
- 复用：`004/subagents/behavior-regression-analysis-round7.md`、`-round8.md`、`-round2.md`。本报告不重做它们的工作，只在新起点上复核了其中会影响 015 决定的几条。
- 辅助文件：`subagents/behavior-regression-analysis/`（`logs/`、`probes*/`、`scripts/`）。每份日志的头部有 worktree、commit、环境变量和完整命令。

读法。每条陈述带一个标记，三类证据不混用：

| 标记 | 含义 |
| --- | --- |
| 【静态分析】 | 读代码得出，没有运行。带 `文件:行号`，行号以 `2006640ed` 为准 |
| 【测试结果】 | 本次运行得到。括号里是 `logs/` 下的日志名；命令见附录 A |
| 【004 测试】 | 任务 004 在旧 base `d423e427c` 上的测试结果，本次没有重跑 |
| 【建议】 | 本报告的提议，没有代码产生过它 |
| 【未验证】 | 没有运行过的风险 |

Kind 观察：本阶段没有，全文不含任何 Kind 上的结论。

015 的阶段与原型开关的对应（原型没有的，后文只能给静态分析）：

| 阶段 | 原型里的开关 | 原型与设计的差别 |
| --- | --- | --- |
| P2 并列键 | `VC_PROBE_DETERMINISTIC=1`；轮次是包变量 `tieRound`，只有探测能设 | 没有按作业的轮次 |
| P3 排序 → 验证 | `VC_PROBE_RANK_THEN_VERIFY=1`（同时带上并列键） | 缓存打开且胜者留下被拒任务时，整层退回逐个试放 |
| P4 资源必要条件 | `VC_PROBE_FIT_BOUND=1` | 需要数写死为 gang 下限；文本没有域名和资源名；不留拒绝记录 |
| P5 决策记录 | 没有输出，只有内存里的 `DecisionTrace` | 全部 |
| P6 SubGroup 作业 Job 级排序 | 只有字段 `subGroupJobTopK`。本次在自己的 worktree 里加了 `VC_PROBE_SUBGROUP_JOB_TOPK`（`scripts/proto-p6-env.patch`，未设置时行为不变） | 仍然撤销并重放胜者 |
| P7 节点视图 L 与可用域 | `VC_PROBE_SCOPE_UNION=1` | 提名域快速路径、落位记录、摘要都没改 |
| P8 队列节点过滤并进 L | 没有 | 全部 |
| P9 重试 | `VC_PROBE_REPAIR_RULE=double VC_PROBE_REPAIR_KEY=limit-recent VC_PROBE_REPAIR_DEDUP=1 VC_PROBE_REPAIR_STOP=1 VC_PROBE_REPAIR_PRECHECK=nodes` | 见设计 §12.1 |

## 结论摘要

1. **开关全关。** 原型在新起点上开关全关时，`./pkg/scheduler/...` 58 个包全部通过，与未修改的代码相同；4 个文本场景和第 7 轮的 11 个场景里，回调次数、拒绝记录、写出的文本逐项相同【测试结果】。这只证明原型的关闭路径；正式实现要守的接缝列在 §2，其中 7 处在 `2006640ed` 没有任何测试钉住，应当由 P1 的表征测试补上。
2. **开关键被删掉后不会回到默认值**【测试结果】。计划沿用的先例 `predicateErrorCacheEnable` 就是这样：allocate 的 Action 是进程级单例，`Arguments.GetBool` 在键不存在时不动字段。P2 的开关框架必须在每个周期解析之前先把各开关复位，否则"从 ConfigMap 删掉开关"不是回滚。
3. **现有单测在新路径下**【测试结果】：(a) 全关、(b) 排序 + 必要条件、(c) 再加重试，58 个包全过；(d) 再加可用域，57 个包通过，只有 `TestNominationFastPathMatchesPluginGradients` 失败（16 个子用例里 14 个）。与设计 §5.6 一致。另跑的四个单开关组合（只开并列、只开排序、只开重试：全过；只开可用域：同一个用例失败）结果相同。覆盖率数据证明这些组合确实走了新路径。
4. **P6 在现有单测里没有任何敏感度**【测试结果】。"排序 + SubGroup 作业 Job 级排序"下 58 个包全过，而 `preRankForSubGroupJob` 的覆盖率是 91.7%。P6 会改变现在能调度的作业的落位，它的回归网只能靠新增测试。
5. **P3 有三处设计没有写的可见变化**【测试结果】。(a) 全部候选失败时，用户看到的失败原因从"按名字最后一个候选"变成"名次最后一个候选"。(b) 并列键带轮次之后，这句原因每个周期可能换一个域：分数并列的场景里 8 个周期出现 4 种 PodGroup 条件消息，未修改的代码是 1 种；消息一变，PodGroup 状态、Pod 状态和 Event 都要重写一遍。(c) 成功调度的作业，其 `Unschedulable` 事件末尾那句陈旧的失败原因消失。建议把设计 §4.6 的"失败原因按域名稳定选取"从 P5 提前到 P3。
6. **P4 的文本**【测试结果】。`Schedulable` → `Unschedulable` 设计已写。原型的 `resources fit at most 1 of 2 required pods` 丢了域名和 `Insufficient cpu`；丢域名的原因找到了：`FitErrors.Error()` 在没有节点条目时直接返回，不加 `In hyperNode` 前缀（`api/unschedule_info.go:396-398`）。挂原因的 Pod 从"第一个放不下的"变成"队首的"。
7. **P4 的两处非默认配置回退在新起点上复现**【测试结果】：调度器配置里没有 gang 插件时，绑定的 Pod 从 1 个变成 0 个；`UnschedulableJobCache` 打开时，被跳过的域不留节点键，全部被跳过时没有任何拒绝记录。
8. **P5 没有原型输出。** §4 给出按设计 §4.6 的四条约束拟的文本，供协调者提交用户审批【建议】。
9. **指标**【测试结果】。`volcano_e2e_job_scheduling_latency_milliseconds` 在未修改的代码里每次试放记一个样本，调度不了的作业也记。同一个 2 Pod 的作业，P3 下样本数从 6 降到 2；P4 下被跳过的作业不再产生样本，也不再写 `e2e_job_scheduling_duration`。仓库自带的 Grafana 面板引用这组指标【静态分析】。
10. **P7 降级与设计 §9、K12 的预期不一致**【测试结果】。跨域落位之后只重建 1 个 Pod，未修改的代码放得下（4 个变体都是 1/1）；同时有 2 个 Pod 待调度、且只能分别落在两个域时才卡住（0/2）。K12 要改成"在两个域各删一个 Pod"，升级说明要按这个条件写。
11. **P7 直接暴露的 e2e** 是 `test/e2e/hypernode/podgroup_anti_affinity_test.go`：它用 `waitForPodGroupPlacement` 断言 `volcano.sh/job-allocated-hypernode` 注解的取值（`rackA`、`rackB`、`root`、空）【静态分析】。
12. **两处共享代码不能动**【静态分析】。`util.SelectBestNodeAndScore` 还被 backfill 和 gang 抢占的模拟使用，P2 在原地改它会让这两条路径也变成固定并列。P8 不能改抽样目标的口径和队列过滤的调用次数，各有一个现有测试钉着。
13. **e2e 不断言消息文本**【静态分析】。Pod 只查 `reason == Unschedulable`，PodGroup 只查条件类型或事件 reason。落位断言由可行性或分数唯一决定，没有发现依赖并列结果的；与 P6 相关的是 Case 9.2（s4 对 s5，由分数决定）。
14. **失败路径**【测试结果】。P3 起，调度不了的作业每个周期多一轮域打分（4 个机架的场景里 0 次变 8 次）。P9 的成本数据沿用 004，没有重测。
15. 全部结论止于单元级会话。没有 Kind 观察，没有 e2e 运行，没有 `-race`。

## 1. 各阶段的前后对照

### 1.1 对所有阶段都成立的部分

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| API 与 CRD | — | 不改 CRD、webhook、`staging/`。P7 沿用现有注解 `volcano.sh/job-allocated-hypernode`（`api/well_known_labels.go:49`） | 无 | 无 | 【静态分析】原型补丁只动 `pkg/scheduler/{actions/allocate,api,framework,plugins/group-topology-affinity}` |
| 插件接口（树外插件可见） | `HyperNodeOrderFn` 在试放之后调用，传入的是试放成功的候选 | P3：试放之前调用，传入全部候选。P7、P8：传入的节点列表变成 L | P3、P7、P8 各自的设计内容 | 依赖试放副作用或候选集合的第三方打分插件结果会变，无法枚举 | 【静态分析】`allocate.go:748-770`；设计 §4.3.5 |
| 默认值 | allocate 只有 `predicateErrorCacheEnable`，默认 true | 每一步一个布尔参数，默认 false | 新增 | 无 | 【静态分析】计划 |
| 校验 | 调度器 ConfigMap 没有准入校验。未知的键被忽略；类型不对时打一行 `Could not parse argument` 的警告，值不变（`framework/arguments.go:82-106`） | 相同 | 无 | 键名写错等于没开，没有任何提示。建议开关取值变化时打一行日志 | 【静态分析】 |
| 生效时机 | `runOnce` 在周期开始时取一份配置（`scheduler.go:143-147`），`parseArguments` 在每次 `Execute` 读取 | 相同：改 ConfigMap 后下一个周期生效，一个周期内部不会变 | 无 | 见下一行 | 【静态分析】 |
| 删除开关键 | 值保持上一次的取值，直到进程重启 | 若照搬先例，相同 | — | **回退**：运维以为删掉键就回滚了，实际没有。见 §2 的 I1 | 【测试结果】`cycles-base-unmodified.log`：默认 true → 设为 false → 删掉键仍是 false |
| 持久状态 | 调度器只把落位记录写进 PodGroup 注解 | P2–P6、P8、P9 没有新的持久状态；轮次、决策记录都在内存里。P7 的记录见 1.7 | — | 调度器重启后轮次从 0 开始，同一串并列顺序重放一遍（设计 §4.3.8 已写） | 【静态分析】 |

### 1.2 P2：带轮次的并列键

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| 状态与错误 | — | 只开 P2 时，写出的 Pod 条件、PodGroup 条件、Event 与改前逐字相同，8 个周期里不变 | 无 | 无（单独打开时）。与 P3 叠加后见 1.3 | 【测试结果】`texts-proto-p2-ties.log`、`cycles-proto-p2-ties.log` |
| 指标与日志 | — | 无变化 | 无 | 无 | 【静态分析】 |
| 落位与确定性 | Job 级并列由 Go map 的遍历顺序决定（`allocate.go:729-746`），子组级和节点级用 `rand.Intn`（`util/scheduler_helper.go:195-228`）。4 个相同机架 40 次会话：4 种结果，分布不均匀（20、5、12、3） | 相同输入相同结果；没有拓扑约束的作业也受节点级并列键影响：同一个 soft 作业 24 次会话，6 种落位变成 1 种 | 是 | 域内节点超过 100 个时抽样先于并列键，结果仍不固定（设计 §12.1） | 【测试结果】`p004-base-p3-ties.log`、`r7-base-unmodified.log`、`r7-proto-p3-rank.log`（原型里排序开关带上并列键） |
| 上线与恢复 | — | 开、关都在下一个周期生效，没有残留。重启后轮次归零 | — | 轮次按作业存在内存里：作业删除后要清理，否则同名作业重建时带着旧轮次，"第一次尝试可复现"不成立，内存也只增不减 | 【静态分析】Action 是单例（`actions/factory.go:37`）。【未验证】按作业的轮次没有原型 |
| 可用性 | 靠并列运气才能调度的作业，随机并列让它几个周期内成功 | 带轮次：16 个作业 12 个周期内全部成功，最长 9 个周期 | 是 | 轮次的定义如果漏掉"分配成功但绑定失败""只被 Pipeline"，这类 Pod 会一直选同一个节点（第 7 轮 R4） | 【004 测试】`TestProto3RT1TieRound`。【未验证】R4 |
| 性能 | 并列时 O(1) 取随机数 | 每次决策对并列的候选各算一次哈希 | — | 并列很多的大集群（空集群、同构节点）上成功路径多一点开销。相对打分应当很小，没有量过 | 【静态分析】【未验证】 |
| 升级与降级 | — | 无持久状态 | 无 | 无 | 【静态分析】 |

### 1.3 P3：排序 → 验证，胜者不重放

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| 状态与错误：全部候选失败 | 显示按名字最后一个候选的原因（候选在层内按名字排序，`framework/session_plugins.go:1292-1311`；每个候选开始时清空节点级原因，`allocate.go:489-492`） | 显示名次最后一个候选的原因 | 设计没有写 | **回退**：文本换了一个域的原因；`Schedulable` 那句里的节点名也跟着换。实例见 §4.2 | 【测试结果】`texts-base-unmodified.log` 对 `texts-proto-p3-rank.log`，场景 ii-b |
| 状态与错误：跨周期 | 集群不变时文本不变（8 个周期 1 种） | 候选分数并列时，8 个周期 4 种 PodGroup 条件消息、4 种 Pod 消息 | 设计 §4.6 的稳定选取排在步骤 5 | **回退**：每个周期一次 PodGroup 状态写入、每个 Pod 一次状态写入、各一条 Event（消息变了就写：`framework/job_updater.go:64-90`、`cache/cache.go:1214-1241`） | 【测试结果】`cycles-base-unmodified.log` 对 `cycles-proto-p3-rank.log`。写入次数是【静态分析】 |
| 状态与错误：调度成功 | 成功那个周期 PodGroup 仍收到一条 `Warning Unschedulable` 事件，末尾带着最后一个被试放的落选候选的失败原因 | 事件还在，末尾那句没有了 | 设计没有写 | 无（更干净） | 【测试结果】场景 ii-a，§4.2 |
| 抢占、回收看到的状态 | `preempt`、`reclaim`、gang 抢占的模拟用 `NodesFitErrors` 跳过"不可解决"的节点（`framework/session.go:645-662`）。内容来自按名字最后一个候选 | 来自名次最后一个候选；被必要条件跳过时没有节点条目 | 设计没有写 | 只影响抢占一侧要看多少节点，不影响正确性（谓词会重新运行）。场景 ii-b：可考虑的节点 15/16 变成 16/16 | 【测试结果】`texts-summary.txt` 的 `nodes that preempt` 行。"不影响正确性"是【静态分析】 |
| 指标 | `volcano_e2e_job_scheduling_latency_milliseconds` 每次试放一个样本；`scheduling_stage_duration_milliseconds` 的 Predicate、Scoring 同理 | 2 Pod 的作业、3 个可行机架：6 个样本变 2 个；Predicate 7 → 3，Scoring 6 → 2 | 是（设计 §10"指标计数下降"） | 按 `_count` 算速率或分位数的看板会出现台阶。仓库自带的面板引用了这组指标（`installer/volcano-monitoring.yaml`、`installer/helm/chart/volcano/templates/grafana.yaml`） | 【测试结果】`texts-summary.txt` 的 `metric changed` 行 |
| 日志 | 每个候选一行 `Try to allocate resource for job in hyperNode` | 只有试过的候选 | 是 | 无 | 【静态分析】 |
| 落位与确定性 | — | 选出的域与"改前 + 固定并列"相同 | 否（不改落位） | 已知例外：NTA 的并列加分取决于候选集合；域内超过 100 个节点时的抽样 | 【004 测试】700 个随机会话 0 处不同；协调者已在新起点重跑 `TestProtoQ2DifferentialRandom`。本次 11 个场景：落位相同（并列除外）【测试结果】`r7-*.log` |
| 上线与恢复 | — | 无持久状态。部分运行后扩容、弹性 gang、只能 Pipeline 的域：落位相同 | — | 提名域：候选先后变了，"第一个不包含它的候选把提名作废"的时机随之改变。被腾空的域装箱分通常是 0，排在最后 | 【测试结果】`r7-*.log` 的 A1、A2、A4、E1。提名是【静态分析】`allocate.go:781-794`，【未验证】没有带真实抢占的场景 |
| 可用性 | 带待分配 DRA claim、且有两个可行域的作业会失败 | 成功 | 是 | `UnschedulableJobCache` 打开时提前停止让拒绝记录变少；上游没有"不可缓存标记"的接口，原型的做法是整层退回逐个试放 | 协调者已在新起点重跑 `TestProtoQ8ReplayWithDRA`。缓存是【静态分析】`rank_verify.go` 的 `mustCollectAllRejections` |
| 性能：成功路径 | 场景 ii-a：任务试放 7，Allocate / Deallocate 事件 14 / 12 | 3，2 / 0 | 是 | 无 | 【测试结果】`texts-base-unmodified.log`、`texts-proto-p3-rank.log` |
| 性能：失败路径 | 没有候选成功就不调用 `HyperNodeOrderFn`：0 次 | 每层每个候选都先打分：4 个机架的场景 8 次；试放次数不变 | 设计 §12.1 已列 | **变差**，每个周期重复。大集群上没有量过 | 【测试结果】场景 i、iii、ii-b |
| 升级与降级 | — | 无持久状态 | 无 | 无 | 【静态分析】 |

### 1.4 P4：资源必要条件

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| 状态与错误 | 试放过的 Pod 显示 `Schedulable`；失败原因带域名和 `Insufficient <资源>` | 被跳过的候选不试放：全部 `Unschedulable`；PodGroup 的计数从 `1/2 … 1 Schedulable, 1 Unschedulable` 变成 `2/2 … 2 Unschedulable` | `Schedulable` → `Unschedulable`（设计 §10 步骤 4） | **回退**（原型）：文本没有域名、没有资源名；挂原因的 Pod 变了；排在前面的候选的真实原因（例如污点）被后面跳过的候选覆盖。实例见 §4 | 【测试结果】`texts-proto-p3p4-rank-fit.log` |
| 指标 | 调度不了的作业只要试放成功过一个任务，就写 `e2e_job_scheduling_duration`、`_last_time`，并给延迟直方图加样本 | 被跳过的作业不写 | 设计没有写 | 按作业名看这两个 gauge 的面板，对"一直 Pending 的作业"不再有数据点 | 【测试结果】场景 iii：样本 +4 变 0 |
| 落位 | — | 不变 | 否 | 调度器配置没有 gang 插件时：绑定的 Pod 1 个变 0 个。`sla`、`tdm`（注册 `JobPipelinedFn`）、`extender`（注册 `JobReadyFn`）同类 | 【测试结果】`r7-base-unmodified.log` 对 `r7-proto-p3p4-rank-fit.log` 的 H。同类插件是【静态分析】`plugins/{sla,tdm,extender}` |
| 上线与恢复 | — | 无持久状态。部分运行的 gang 扩容时需要数是 1，只跳过一个也放不下的域：原域已满、硬 tier 2 时两个新 Pod 落在同一组节点上；硬 tier 1 时改前改后都调度不了 | — | 无 | 【测试结果】`r7-base-unmodified.log`、`r7-proto-p3p4-rank-fit.log` 的两行 `E scale-up` |
| 可用性 | `UnschedulableJobCache` 打开时，试放失败的候选留下带节点键的拒绝记录 | 被跳过的候选不留记录：键只剩试放过的节点；全部被跳过时一条记录都没有 | 设计 §4.4 要求写不带键的记录，原型没做 | **回退**（仅缓存打开时）：被跳过的域释放资源后作业不被唤醒，最长等到缓存的跳过上限 | 【测试结果】`r7-*.log` 的 `rejection` 行。唤醒是【静态分析】，没有用真实的 `JobCache` 投递事件 |
| 性能：失败路径 | 场景 iii：任务试放 8，事件 4 / 4 | 0，0 / 0 | 是 | 域打分仍是 8 次（先打分再算必要条件） | 【测试结果】 |
| 性能：成功路径 | — | 轮到的候选多一次 O(域内节点数) 的计算 | — | 没有量过 | 【静态分析】 |
| 升级与降级 | — | 无持久状态 | 无 | 无 | 【静态分析】 |

### 1.5 P5：决策记录的输出

原型没有任何输出，本表除注明外都是【静态分析】。

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 |
| --- | --- | --- | --- | --- |
| 状态与错误 | PodGroup 条件消息 = `n/N tasks in gang unschedulable: ` + `FitError()`（`plugins/gang/gang.go:254`）；同一句进 Event（`cache/cache.go:1802`） | 多出各结论的计数和搜索覆盖的范围 | 是，格式要批准 | 消息长度随层数增长，Event 有长度上限【未验证】；名次、轮次、重试次数一旦写进去，每个周期都会重写状态；按文本匹配的告警 |
| 指标与日志 | — | 新增每作业候选数、试放数、跳过数、胜者名次等指标；已调度作业的决策进日志 | 是 | 按作业名打标签的指标基数；日志量。决策记录必须有上限并在每个周期重置（Action 是单例，原型的 `DecisionTrace` 只增不减） |
| 落位 | — | 不变 | 否 | 无 |
| 上线与恢复 | — | 开关切换只影响下一个周期写出的文本；切换的那个周期每个 Pending 的 PodGroup 重写一次状态 | — | 大量 Pending 作业时切换开关会带来一波状态写入【未验证】 |
| 性能 | — | 记录是流程的副产品 | — | 字符串拼接放在失败路径上，要有基准【未验证】 |
| 升级与降级 | — | 无持久状态；旧调度器接管后下一个周期把消息写回旧格式 | — | 无 |

### 1.6 P6：SubGroup 作业的 Job 级排序

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| 落位 | Job 级每个候选都试放，取"各子组最终所在子域的分数之和"最大的 | 按"各子组对这个域本身的分数之和"排序，取第一个通过的 | **是**：同层有多个可行域时选中的域可能不同（6.6%–9.3% 的作业） | 现有单测对这个变化不敏感，测试全绿不说明没有改落位 | 【004 测试】设计 §4.3.6。【测试结果】`suite-i-rank-subgroup-job-rank.log`：58 个包全过；`cover-i-rank-subgroup-job-rank.func.txt`：`preRankForSubGroupJob` 91.7% |
| 状态与错误 | 失败时显示按名字最后一个 Job 级候选的原因，子组的摘要以 `subJob <id>:` 合并 | 与 P3 相同的两个问题在 Job 级出现 | — | 同 1.3 | 【静态分析】 |
| 指标与日志 | — | 试放次数再降（随机作业流里约四成） | 是 | 同 1.3 的指标台阶 | 【004 测试】 |
| 上线与恢复 | — | 无持久状态。已运行的作业不受影响；切换开关后新调度的作业按新规则选域 | — | 混合期里同一批作业的落位规则不一致，只影响紧凑度 | 【静态分析】 |
| 可用性 | — | 现行能调度的不丢（1200 个场景 0 个） | — | 设计要求不重放胜者，原型仍重放；带 DRA claim 的 SubGroup 作业没有验证 | 【004 测试】【未验证】 |
| 性能 | 1024 节点、8 个 SubGroup 作业：1.37 s | 0.041 s | 是 | 无 | 【004 测试】早期原型 |
| 升级与降级 | — | 无持久状态 | 无 | 无 | 【静态分析】 |

### 1.7 P7：节点视图 L、可用域、提名的前置条件、落位记录

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| 语义 | required PodGroup 反亲和按域名求交集；比比较层更粗的域不是合法候选（`docs/design/group-topology-affinity.md:406`） | 更粗的域可以当容器，只用未被排除的节点 | **是**，语义变更，文档要改 | — | 设计 §4.2.2 |
| 状态与错误 | 摘要每层"可用 k/n" | 原型：被部分排除的父域同时算可用和被排除，例如 `tier-3 1/1 (1 podGroupAntiAffinity)` | 设计 §9 要求分成整体可用、部分可用、被排除 | 摘要文本要改，属于要批准的文本 | 【测试结果】`takeover-proto-scope-only.log` |
| 落位 | 这类作业调度不了 | 调度成功，没有 Pod 进被排除的域 | 是 | 同一周期排在后面的作业可能落空（设计 §12.1） | 协调者已在新起点重跑 `TestProto2R1ScopeUnion`；本次重跑 `TestProtoNM6…`：8 个变体 × 2 种模式都是 4/4、0 个 Pod 进被排除的域【测试结果】`p004-proto-q6-q10-nm6.log` |
| 落位记录 | 会话打开时按运行中任务的位置恢复 `AllocatedHyperNode` | 跨域落位的作业记录是公共父域 | 是 | 记录变粗之后，别的 PodGroup 在任务位置还没同步时按记录展开占用域，可能把无关的域算作被占（第 2 轮提出，没有复现） | 【测试结果】`takeover-*.log`：未修改的代码和原型在会话打开时都得到 `dc`。风险【未验证】 |
| 提名 | 快速路径与完整判断等价，有单测断言 | 快速路径保持按名字求交集，比正常搜索严 | 是，单测的参照要改写 | 设计要求的"每个任务的提名节点都在 L 里"没有原型 | 【测试结果】§3。【未验证】 |
| 上线与恢复：关掉开关 | — | 运行中的 Pod 不受影响。只缺 1 个 Pod 时放得下；同时缺 2 个、且只能分属两个域时放不下 | 设计 §9 写的是"无法补 Pod" | 设计的表述和 K12 的预期比实际更悲观，见 §1.10 | 【测试结果】`takeover-proto-off.log` |
| 可用性 | — | gang 抢占、回收仍按名字求交集（E4 不在 015 范围）；逐 Pod 的抢占、回收、回填不读 L | — | 跨域的放置只在资源空闲时成立，抢占路径不会为它腾资源 | 【静态分析】设计 §4.4 |
| 性能 | — | 候选增加：无解的反亲和作业试放更多 | — | 失败路径变贵（设计 §12.1：比只做排序多 20%–33%） | 【004 测试】 |
| 升级与降级 | — | 见 §1.10 | — | 见 §1.10 | 【测试结果】 |

### 1.8 P8：队列的节点过滤并进 L（E1）

round-8 原型里没有这一步，本表全部是【静态分析】。

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 |
| --- | --- | --- | --- | --- |
| 落位 | 域分数按域的全部节点算；队列用不了的节点也计入 | 只按队列能用的节点算 | 是：队列配置了节点过滤的作业，选中的域可能变 | NTA 的装箱分不读传入的节点列表，读的是会话开始时建的缓存（`network_topology_aware.go:109-141、412-466`）；要改它，`Test_initHyperNodeResourceCache`、`TestHyperNodeOrderFn` 钉着现状 |
| 状态与错误 | 队列用不了的域试放失败，原因是谓词的文本 | 不再试放，原因是"队列的节点过滤" | 是，文本要批准 | 同 P4：被跳过的域的原因怎么写、挂在哪个 Pod 上 |
| 调用次数 | `QueueNodeFilterFn` 每个（队列，域）一次，结果缓存在 Action 上，空结果也缓存 | 筛选、排序阶段也要用 | — | `TestAllocateResourcesForTasksQueueCandidateCache` 断言"每个队列和范围只过滤一次，包括空结果"；`TestAllocateResourcesForTasksSamplingTarget` 断言抽样目标按过滤之前的范围计算。开关关闭时这两条必须原样成立 |
| 上线与恢复 | — | 无持久状态 | — | 无 |
| 性能 | 用不了的域每个周期白白试放 | 不再试放 | 是 | 筛选阶段对每个候选调用一次过滤，候选很多时的开销【未验证】 |

### 1.9 P9：找不到解时的重试

本表沿用第 8 轮的分析，本次只补了两条测试结果。

| 维度 | 改前 | 改后 | 有意的变化 | 回退风险 | 依据 |
| --- | --- | --- | --- | --- | --- |
| 状态与错误 | — | 重试全部失败后，失败原因和任务状态恢复成正常搜索结束时的样子 | 无（文本不变） | "失败不留痕迹"只有两个手工场景覆盖 | 【004 测试】`TestProto8T12RetryLeavesNoTrace`，协调者已在新起点重跑 |
| 指标与日志 | — | 每个候选域一行摘要、结束原因、重试次数分布 | 是 | 子组多时日志量（第 8 轮 C4） | 【静态分析】 |
| 落位 | — | 正常搜索能调度的作业不进入重试，落位不变 | 否 | 同一周期排在后面的作业可能落空 | 【004 测试】 |
| 可用性 | 子组互相挡路的作业调度不了 | 调度成功 | 是 | 重试不完备，消息只能写"没有找到" | 【004 测试】 |
| 性能：失败路径 | — | 任务试放是不重试的 1.25–5.1 倍，随子组个数增长，每个周期重复；没有可调的量 | 是 | **变差**，运维只能整体关掉 | 【004 测试】设计 §4.5.5 |
| 现有单测 | — | "只开重试"和"排序 + 必要条件 + 重试"下 58 个包全过；`repairJob` 覆盖率 66.7% | — | — | 【测试结果】`suite-h-retry-only.log`、`suite-c-rank-fit-retry.log`、`cover-c-rank-fit-retry.func.txt` |
| 升级与降级 | — | 无持久状态 | 无 | 无 | 【静态分析】 |

### 1.10 降级：旧调度器接管 P7 放下的跨域作业

探测 `probes-history/zz_beh015_takeover_test.go`。拓扑是用户报告的缺陷那一个：tier-2 域 A、B、C 各两个单节点机架，A 被匹配的 PodGroup 占着。作业的一部分 Pod 已经按 P7 的语义运行在 B、C，其余待调度。"旧调度器"用未修改的代码，"关掉开关"用原型全关，两者结果逐项相同。

| 状态 | 未修改的代码 / 原型全关 | 只开可用域 | 依据 |
| --- | --- | --- | --- |
| HB2（反亲和 tier 2，无 SubGroup 策略）：4 个里 3 个运行在 B1、B2、C1，第 4 个被删后重建 | **1/1**，落在 C2 | 1/1 | 【测试结果】`takeover-base-unmodified.log`、`takeover-proto-off.log`、`takeover-proto-scope-only.log` |
| HB1（用户报告的场景，子组限 tier 1）：同上 | **1/1** | 1/1 | 同上 |
| HB3、HB4（作业限 tier 3）：同上 | **1/1** | 1/1 | 同上 |
| HB2：2 个运行在 B1、C1，2 个待调度 | **0/2**。`Pending: 1 Schedulable, 1 Unschedulable … In hyperNode z2: 0/2 nodes are unavailable: 2 Insufficient huawei.com/ascend-1980.` | 2/2 | 同上 |
| HB1：prefill-0 在 B1、decode-2 在 C1，2 个待调度 | **0/2** | 2/2 | 同上 |
| 对照：2 个运行在 B1、B2，2 个待调度（能装进 C） | 2/2 | 2/2 | 同上 |

- 会话打开时 `job.AllocatedHyperNode` 在各配置下都是 `dc`【测试结果】。它由运行中任务的位置重新算出，与记录不一致时以算出的为准（`framework/session.go:382-455`）【静态分析】；探测里的 PodGroup 没有带注解，带着新调度器写下的注解时的情形没有另测。
- 没有 Pod 进 A（探测对此有断言）【测试结果】。探测只运行 allocate，这个动作不驱逐运行中的 Pod【静态分析】。
- 所以设计 §9"开关回退"一行和 K12（"删掉一个 Pod → 新 Pod Pending"）要修正：**只缺一个 Pod 时旧调度器补得上；同时缺的 Pod 必须分属两个域时才补不上**，表现与修复前的缺陷相同。K12 应改成在 B、C 各删一个 Pod，并另加"只删一个 Pod → Running"作对照。【建议】
- 打开必要条件而不开可用域时，卡住的那一例文本变成 `Node: myq-worker-2: resources fit at most 1 of 2 required pods`（`takeover-proto-c-no-scope.log`）。【测试结果】

## 2. 开关全关时的等价性

### 2.1 已经测到的

- 原型全关与未修改的代码：`./pkg/scheduler/...` 都是 58 个包通过、11 个包没有测试。【测试结果】`suite-base-unmodified.log`、`suite-a-proto-off.log`
- 4 个文本场景：写出的 Pod 条件、PodGroup 条件、Event 内容、插件回调次数、指标样本数逐项相同；只有 Event 的先后不同（它们由并行的 worker 发出）和一处节点并列。【测试结果】`texts-base-unmodified.log` 对 `texts-proto-off.log`
- 第 7 轮的 11 个场景：17 行回调计数和拒绝记录逐行相同。【测试结果】`r7-base-unmodified.log` 对 `r7-proto-off.log`
- 降级探测的 7 个状态：逐项相同。【测试结果】

这些只说明原型的关闭路径没有漏。正式实现是另一份代码，下面的接缝要逐条守住。

### 2.2 接缝、钉住它的现有测试、缺口

"钉住"指 `2006640ed` 上已有、行为一变就会失败的测试。测试文件除注明外在 `pkg/scheduler/actions/allocate/`。

| 编号 | 接缝 | 开关关闭时可能怎样变 | 钉住它的现有测试 | 缺口与建议的测试 |
| --- | --- | --- | --- | --- |
| A1 | Job 级并列：`selectBestHyperNodeForJob` 遍历 map，取第一个最大值（`allocate.go:729-746`） | 抽出公共的排序函数后，关闭路径也变成固定顺序 | 没有。现有用例都不依赖并列：只开并列键时 58 个包全过【测试结果】`suite-e-ties-only.log` | **缺。** `TestAllocateTieBreakVariesWhenSwitchesOff`：4 个相同机架、40 次会话，关闭时至少 2 种结果，打开时恰好 1 种。实测关闭时是 4 种、分布不均匀，所以不能断言频率 |
| A2 | 子组级、节点级并列：`util.SelectBestHyperNodeAndScore`、`util.SelectBestNodeAndScore` 用 `rand.Intn`（`util/scheduler_helper.go:195-228`） | 在原地改这两个函数。后者还被 `backfill.go:108` 和 `actions/utils/simulate.go:360`（gang 抢占、回收的模拟）调用，改了它们也跟着变，而设计写明确定性只覆盖 allocate | `util/scheduler_helper_test.go` 的 `TestSelectBestNode`、`TestSelectBestHyperNodeAndScore`（只断言结果在并列集合内） | 不改共享函数，在 allocate 的调用点分支。加一条 `TestBackfillTieBreakUnaffectedBySwitch` |
| A3 | 层内候选的先后：按名字排序（`framework/session_plugins.go:1292-1311`）。它决定失败时显示哪个候选的原因、`Schedulable` 那句里的节点名 | 重构后试放顺序或"清空节点级原因"的位置变了 | 没有。allocate 的测试不断言 `JobFitErrors`、`FitError()`、`NodesFitErrors` 的内容（全仓 grep） | **缺。** `TestAllocateUnschedulableReasonSwitchesOff`：§4 的场景 i、iii、ii-b，断言 PodGroup 条件消息等于 §4 里"改前"的原文，并且 8 次会话相同 |
| B1 | `HyperNodeOrderFn` 的调用：只在至少一个候选试放成功之后调用，传入成功的候选；没有候选成功时 0 次 | 打分被提前或多调一次。NTA 的并列加分取决于传入的候选集合（`network_topology_aware.go:386-410`） | NTA 和 GTA 的 `TestHyperNodeOrderFn` 只测函数本身 | **缺。** `TestAllocateHyperNodeOrderCallsSwitchesOff`：计数插件，失败路径 0 次；成功路径每层 1 次且候选集合等于试放成功的集合 |
| B2 | Allocate / Deallocate 事件次数。4 个任务、R 个相同的空机架：Allocate 8R+4，Deallocate 8R，谓词 10R【测试结果】`p004-base-p3-ties.log` | 重构改变嵌套试放或重放的次数。proportion、capacity、drf、NTA 靠这些事件记账 | 间接：`TestAllocateWithDRA`、`TestFareShareAllocate`、`plugins/proportion`、`plugins/capacity` 的测试断言净结果，不断言次数 | **缺。** `TestAllocateEventCountsSwitchesOff`：R = 1、4、16，断言 12/8、36/32、132/128。属于 P1 |
| B3 | `QueueNodeFilterFn` 每个（队列，域）一次，空结果也缓存 | P8 把过滤挪到筛选阶段 | `TestAllocateResourcesForTasksQueueCandidateCache`、`TestAllocateResourcesForTasksQueueCandidateScopes`（`dry_run_placement_test.go:710、647`）、`TestAllocateNodeGroupCandidates` | 有 |
| B4 | 抽样目标按过滤之前的范围算（`allocate.go:944-945`） | P7、P8 在它之前插入过滤 | `TestAllocateResourcesForTasksSamplingTarget`（`allocate_test.go:6891`）、`util` 的 `TestPredicateNodesFixedTargetAcrossCalls` | 有 |
| C1 | 指标：延迟直方图每次试放一个样本，调度不了的作业也记；两个 gauge 同理（`allocate.go:1246-1276`） | 记指标的位置随"胜者不重放"挪动 | 没有（`pkg/scheduler/metrics` 的测试不涉及） | **缺。** `TestAllocateSchedulingLatencyObservationsSwitchesOff`：场景 ii-a 关闭时 +6 |
| C2 | 日志 | 级别或文本变了 | 没有 | 不建议测。评审时对比 |
| D1 | Statement 的生命周期：试放 → `SaveOperations` → `Discard` → `RecoverOperations` | 关闭路径复用了"保留试放结果"的代码 | `dry_run_placement_test.go` 的 `TestAllocateForSubJob_DryRunSelectsSiblingNotLCA`、`…_DryRunRestoresBetweenHyperNodeTries`、`TestAllocateForJobLoop_RecoverSubJobStatusBetweenHyperNodes`、`TestRecoverSubJobStatus_MultiSubJobIndependentRestore`、`TestAllocateResourcesForTasks_*`（4 个）；`TestAllocateWithDRA`、`TestAllocateWithPVC`；`framework/statement_test.go` | 有 |
| D2 | `LastTransaction`：`Discard` 时写入，决定 Pod 显示 `Schedulable` 还是 `Unschedulable`（`framework/statement.go:377-381`、`api/job_info.go:983-1021`） | 少一次或多一次 `Discard` | `api/job_info_test.go` 的 `TestTaskSchedulingReason`、`TestTaskSchedulingReasonNomination`；`framework` 的 `TestTaskSchedulingReasonNominationLifecycle` 只测函数本身 | 由 A3 的新测试覆盖（场景 iii 里 `job-p00` 是 `Schedulable`） |
| E1 | 随机数的消耗：`rand.Intn` | 调用次数变了 | 不可观察：没有测试设种子（grep `rand.Seed`、`rand.New(` 无结果） | 不需要 |
| E2 | 节点抽样的游标 `lastProcessedNodeIndex`（声明在 `util/scheduler_helper.go:52`，读取和推进在 `util/predicate_helper.go:82、150-151`）：每次 `PredicateNodes` 推进，是进程级的全局量 | 多一次或少一次 `PredicateNodes`（例如提名检查挪了位置）就改变之后抽到的节点 | 只钉目标数，不钉游标：B4 的两个测试 | **缺。** `TestAllocateLargeDomainPredicateCallsSwitchesOff`：一个 300 节点的机架，断言谓词调用次数与基线相同 |
| F1 | 落位记录：`Recorder`、`AllocatedHyperNode`、脏标记、注解 | P7 改记录方式时动到关闭路径 | `recorder_test.go`（9 个）、`placement_test.go`、`placement_session_test.go`（`TestPlacementReconciledAcrossSessions`、`TestAllocateWithSelectivePlacementTracking`、`TestSubGroupPlacementAfterPodGroupTrackingEnds`、`TestAllocateWithoutTopologyTracking`、`TestOrdinaryPlacementTrackingAfterPolicyAdded`）、`framework` 的 `TestSyncAllocatedHyperNodeAnnotation`、`TestRefreshAllocatedHyperNode*` | 有 |
| G1 | 拒绝记录 | 提前停止的代码漏进关闭路径 | `TestAllocateTopologyRejections`、`TestAllocateTopologyRejectionsRespectHighestAllowedTier`、`TestAllocateResourceFitRejectionCarriesHintKeys`；`framework` 的 `TestCollectJobRejections`、`TestReconcileUnschedulableCache` | 有 |
| G2 | 抢占一侧读到的 `NodesFitErrors` | 同 A3 | 没有跨动作的测试 | 低优先级。A3 的测试里加一行 `FilterOutUnschedulableAndUnresolvableNodesForTask` 的个数 |
| H1 | 提名：快速路径、作废的时机 | P7 的前置条件动到关闭路径 | `TestInvalidateSubJobNomination`、`TestAllocateFromNomination_*`（4 个）、`TestValidateNomination_MissBranches`、`TestAllocate_FlatPathHonorsAndClearsNomination`、`TestHasNominatedHyperNode`、`TestAllocate_NominatedJobWinsOverRegularJob`；`framework` 的 `TestNominationCandidateValidationMatchesFullGradients`；GTA 的 `TestNominationFastPathMatchesPluginGradients` | 有 |
| H2 | gradient 的结果，包括驱逐用途 | P7 改 GTA 的回调后，`PurposeEvict` 的结果也变了（gang 抢占、回收在 `actions/utils/util.go:89`、`simulate.go:93` 调用） | GTA 的 `TestHyperNodeGradientForPodGroupAntiAffinity`、`TestPreferredOnlyUsesFrameworkCandidates`；NTA 的 `TestHyperNodeGradientPreFiltering`、`TestHyperNodeGradientForJobFn_UnconstrainedAndEvictionCapacity`；`framework` 的 `TestHyperNodeGradientForJobFn_ForwardsPurposeAndIntersectsPlugins`、`TestHyperNodeGradientThreeStates` | 有 |
| I1 | 参数解析 | 见下 | `TestParseArgs` 只测"设为 false" | **缺。** `TestParseArgumentsResetsSwitchesWhenKeyRemoved` |
| I2 | Action 的状态 | 新的每周期状态只在 `Execute` 里初始化 | 有 8 处测试不经过 `Execute`，手工拼 Action 后直接调内部函数（`dry_run_placement_test.go:405、641`，`allocate_test.go:5941、6038、6069、6147、6868`，`placement_session_test.go:109`）。新状态对 nil 不安全时它们会 panic | 有（以 panic 的形式） |
| I3 | 别的动作读 allocate 的配置 | — | `gangpreempt.go:76`、`gangreclaim.go:76` 只读 `predicateErrorCacheEnable`，新键不影响它们 | 不需要 |
| J1 | 关闭时的额外开销 | 热路径上无条件的记账（原型在关闭时也累积 `blocked`、`repairable`） | `BenchmarkAllocate`、`BenchmarkHyperNodeGradientFnPerformance`、`BenchmarkNodeGroupCandidatePredicates`、`BenchmarkAllocateWithSelectivePlacementTracking`、`BenchmarkAllocateWithoutTopologyTracking` | P1 的基准要包含硬拓扑多候选的成功路径和失败路径 |

**I1 的细节**【测试结果】`cycles-base-unmodified.log`，探测 `TestBeh015SwitchKeyRemovedFromConfig`：

```text
default: enablePredicateErrorCache=true
cycle 1: key set to false -> enablePredicateErrorCache=false
cycle 2: key deleted from the configuration -> enablePredicateErrorCache=false
cycle 3: allocate has other arguments, key still absent -> enablePredicateErrorCache=false
```

原因【静态分析】：`framework.RegisterAction(allocate.New())` 在进程启动时注册一个对象（`actions/factory.go:37`），每个周期复用；`Arguments.GetBool` 在键不存在时直接返回（`framework/arguments.go:87-90`）。设计 §11.1"开关"一行要求"从配置里删掉开关键后行为回到默认"，照搬先例做不到。新开关在 `parseArguments` 开头先复位；现有的 `predicateErrorCacheEnable` 是否一并修正是对现有行为的改动，要单独问用户。

## 3. 现有单元测试在新路径下的结果

### 3.1 运行结果

命令都是 `go test ./pkg/scheduler/... -count=1`，在原型 worktree 里，环境变量见日志头。未修改的代码作为对照也跑了一遍。

| 组合 | 环境变量 | 结果 | 日志 |
| --- | --- | --- | --- |
| 对照：未修改的代码 | 无 | 58 个包通过 | `suite-base-unmodified.log` |
| (a) 全关 | 无 | 58 个包通过 | `suite-a-proto-off.log` |
| (b) 排序 + 必要条件 | `VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1` | 58 个包通过 | `suite-b-rank-fit.log` |
| (c) b + 重试 | b + `VC_PROBE_REPAIR_RULE=double VC_PROBE_REPAIR_KEY=limit-recent VC_PROBE_REPAIR_DEDUP=1 VC_PROBE_REPAIR_STOP=1 VC_PROBE_REPAIR_PRECHECK=nodes` | 58 个包通过 | `suite-c-rank-fit-retry.log` |
| (d) c + 可用域 | c + `VC_PROBE_SCOPE_UNION=1` | 57 个包通过，1 个用例失败 | `suite-d-rank-fit-retry-scope.log` |
| 只开并列键（P2） | `VC_PROBE_DETERMINISTIC=1` | 58 个包通过 | `suite-e-ties-only.log` |
| 只开排序（P3） | `VC_PROBE_RANK_THEN_VERIFY=1` | 58 个包通过 | `suite-f-rank-only.log` |
| 只开可用域（P7） | `VC_PROBE_SCOPE_UNION=1` | 57 个包通过，同一个用例失败 | `suite-g-scope-only.log` |
| 只开重试（P9） | 重试的 5 个变量 | 58 个包通过 | `suite-h-retry-only.log` |
| 排序 + SubGroup 作业 Job 级排序（P6） | `VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_SUBGROUP_JOB_TOPK=1` | 58 个包通过 | `suite-i-rank-subgroup-job-rank.log` |
| 全部 | d + `VC_PROBE_SUBGROUP_JOB_TOPK=1` | 57 个包通过，同一个用例失败 | `suite-j-all-with-subgroup-job-rank.log` |

两点说明：

- `./pkg/scheduler/...` 有 58 个带测试的包和 11 个没有测试的包，要求覆盖的七组包都在其中。
- 第一次我把对照和 (a) 同时运行，(a) 里 `TestProportion` 失败：`ListenAndServe() err = listen tcp :8081: bind: address already in use`。这是两个进程抢同一个端口，与补丁无关；单独重跑通过。那份日志留作 `suite-a-proto-off.invalid-port-clash.log`。**同一台机器上不要并行跑两份 `./pkg/scheduler/...`。**

### 3.2 这些组合是否真的走了新路径

环境变量只对经过 `New()` 的测试生效。按函数的覆盖率（`go test … -coverpkg=<allocate>,<framework>`）【测试结果】`cover-*.func.txt`：

| 函数 | (a) | (b) | (c) | (d) |
| --- | --- | --- | --- | --- |
| `verifyRankedForJob` | 0% | 91.2% | 91.2% | 91.2% |
| `verifyRankedForSubJob` | 0% | 90.5% | 90.5% | 90.5% |
| `fitUpperBound` | 0% | 100% | 100% | 100% |
| `selectBestNodeDeterministic` | 0% | 91.7% | 91.7% | 91.7% |
| `selectBestHyperNodeForSubJob`（现行路径） | 52.4% | 0% | 0% | 0% |
| `repairJob` | 1.7% | 1.7% | 66.7% | 66.7% |
| `nodesInScope` | 28.6% | 28.6% | 28.6% | 100% |
| `resolveHyperNodeGradientsWithScope` | 0% | 0% | 0% | 97.2% |

P6 的组合里 `preRankForSubGroupJob` 是 91.7%（`cover-i-rank-subgroup-job-rank.func.txt`）。

没有被环境变量带到新路径的：`placement_session_test.go:109` 用字面量 `&Action{…}` 构造的那一处；所有直接调用 `allocateResourcesForTasks` 的测试（它在两条路径下是同一个函数）。【静态分析】

### 3.3 失败的用例

`pkg/scheduler/plugins/group-topology-affinity/constraints_test.go:296` 的 `TestNominationFastPathMatchesPluginGradients`，在 (d)、只开可用域、全部三种组合下失败，失败的子用例和断言相同【测试结果】：

```text
--- FAIL: TestNominationFastPathMatchesPluginGradients
    --- FAIL: …/network=false/job=false/subJob=false/placed=false
        constraints_test.go:357: root root pinned root sub=false: fast=false full=true
    （network=false 的 8 个、network=true/job=false 的 4 个子用例：同一行）
    --- FAIL: …/network=true/job=true/subJob=false/placed=false
        constraints_test.go:357: root root pinned root sub=true: fast=false full=true
    --- FAIL: …/network=true/job=true/subJob=false/placed=true
        constraints_test.go:357: root root pinned sn-b sub=true: fast=false full=true
```

16 个子用例里 14 个失败；`network=true/job=true/subJob=true` 的两个通过。每个子用例在第一处不一致就 `t.Fatalf`，所以每个只报一行。

为了看全，我把这一行换成 `t.Errorf` 再跑了一遍（测试文件用 overlay 替换，worktree 没有改）【测试结果】`gta-nomination-all-mismatches.log`：

| 不一致 | 次数 | 提名域 |
| --- | --- | --- |
| `fast=false full=true` | 72 | `root`、`sn-a`、`cab-a`：都含被排除的节点（匹配的 PodGroup 所在的 `node-a`） |
| `fast=false full=true` | 8 | `sn-b`、`cab-b`：完全可用；出现在子组一级、network-topology-aware 启用而子组没有硬拓扑的 4 个子用例里 |
| `fast=true full=false` | 0 | — |

含义【静态分析】：测试对每个（根，提名域）断言"快速路径 `HyperNodeContainsNomination` 的结论"等于"完整 gradient 里有没有候选的节点集合包含提名域的节点"。可用域打开后，被部分排除的父域 `root` 留在完整 gradient 里。测试的参照按候选的全部节点算包含关系，所以 `root` 连被排除的 `sn-a` 也"覆盖"了（`full=true`）；快速路径仍按名字求交集，拒绝（`fast=false`）。

分类：**测试编码了设计有意改变的现行行为，改断言之前要用户批准具体的旧行为和新行为。**

| | 内容 |
| --- | --- |
| 旧行为（测试现在断言的） | 快速路径与完整判断等价：`fast == full`，`full` 按候选的全部节点算 |
| 新行为（设计 §4.4 第 2 条、§9） | 参照改成按可用节点算：`full′` = 有候选的可用节点包含提名域的节点。断言 `fast ⇒ full′`。上表 72 处在 `full′` 下两边都是 false，不再是不一致（被排除的 `node-a` 不在任何候选的可用节点里，【静态分析】）；8 处是设计有意保留的保守拒绝（提名域完全可用，但只有被部分排除的父域能当它的容器），要在测试里逐条列出 |
| 同时是原型的缺口 | 设计还要求快速路径检查"每个任务的提名节点都在 L 里"，原型没有做，这一条目前没有东西可测 |
| 是不是回退 | 不是。80 处不一致全部是快速路径更严，没有一处是快速路径接受了完整判断拒绝的提名 |

设计 §5.6 说"只有这一个用例失败"，在新起点上成立。

### 3.4 现在通过、实现时要留意的测试

【静态分析】，原型不触发，正式实现可能触发：

- P4 如果为了带上域名而改 `FitErrors.Error()`：`api/unschedule_info_test.go` 的 `TestFitErrors` 没有"设了域名而没有节点条目"的用例，现有 5 个用例不受影响；加一个用例即可。
- P7 如果把可用域做成独立的回调、不再放在 GTA 的 gradient 结果里（设计 §4.2.2 的要求）：`TestHyperNodeGradientForPodGroupAntiAffinity` 钉着 GTA 现在的 gradient 输出。开关关闭时必须原样通过。
- P8：`TestAllocateResourcesForTasksSamplingTarget`、`TestAllocateResourcesForTasksQueueCandidateCache`、`Test_initHyperNodeResourceCache`（§1.8）。
- P2：`TestSelectBestNode`、`TestSelectBestHyperNodeAndScore` 不会因为在原地改共享函数而失败（它们只断言结果在并列集合内），所以**测试通过不代表没有动到 backfill 和 gang 抢占**（§2 的 A2）。

## 4. 用户可见文本的旧值和新值

### 4.1 场景、取值方式、文本在哪里产生

探测 `probes/zz_beh015_texts_test.go`。一个 zone，4 个机架，每个机架 4 个 8 核节点。作业 `c1/job`：2 个 Pod，各 4 核，硬拓扑 `highestTierAllowed: 1`，`minResources` 是 8 核（Job 控制器会这样设置）。插件：gang、predicates、network-topology-aware。

文本不是探测拼出来的，是在调度器交给 API 的地方截下来的：一个记录 `UpdatePodStatus` / `UpdatePodGroup` 的 `StatusUpdater`，加一个事件记录器。同一份探测在未修改的代码和原型上各跑一遍。逐行的原始输出在 `logs/texts-*.log`，摘要在 `logs/texts-summary.txt`。【测试结果】

下文用 `<HN>` 代替各配置下都相同的这一段：

```text
HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4
```

文本的出处【静态分析】：

| 文本 | 出处 |
| --- | --- |
| PodGroup 条件 `Unschedulable`（reason `NotEnoughResources`）的消息：`n/N tasks in gang unschedulable: …` | `pkg/scheduler/plugins/gang/gang.go:254-272`。n 是"下限减去已就绪和试放成功过的"，N 是任务总数 |
| PodGroup 的 `Warning Unschedulable` 事件：同一句式 | `pkg/scheduler/cache/cache.go:1802-1807`。这里的 n 是全部 Pending 的任务数，所以事件和条件里的 n 可以不同（现行如此） |
| `pod group is not ready, 2 Pending, 2 minAvailable; Pending: 1 Schedulable, 1 Unschedulable. …` | `pkg/scheduler/api/job_info.go:909-946`（`FitError()`） |
| `HyperNode: …` 与 `Node: …` 两段的拼接 | `pkg/scheduler/api/unschedule_info.go:61-83`；最多两段（`maxSchedulingDimensions = 2`，`:42`） |
| `4/6 hyperNodes available …` | `pkg/scheduler/api/unschedule_info.go:164-231` |
| `Node:` 后面挂哪个任务：有节点级原因的任务里名字最小的 | `pkg/scheduler/api/job_info.go:949-979` |
| `In hyperNode z0-r03: 0/4 nodes are unavailable: 4 Insufficient cpu.` | `pkg/scheduler/api/unschedule_info.go:392-420`；域名在 `pkg/scheduler/actions/allocate/allocate.go:1048` 设置。没有节点条目时在 `:396-398` 直接返回，不加域名 |
| Pod 的 `PodScheduled` 条件：reason 与消息 | `pkg/scheduler/api/job_info.go:983-1021`（`Schedulable` 那句在 `:998`）；写入在 `pkg/scheduler/cache/cache.go:1204-1241`，同时发一条 `Warning FailedScheduling`，正文相同 |
| 原型的 `resources fit at most %d of %d required pods` | 原型补丁 `rank_verify.go:496` |

### 4.2 场景 ii：名次第一的机架带污点

**ii-b：其余机架都有碎片，作业调度不了。** r03 空闲 8+0+0+0 核、分数最高、全部节点带 `NoSchedule` 污点；r00、r01、r02 空闲 4+3+3+3、4+3+3+2、4+3+2+2 核，各放得下 1 个 Pod。

| | 未修改的代码 | 只开排序（P3） | 排序 + 必要条件（P3 + P4，原型） |
| --- | --- | --- | --- |
| `job-p00` 的 `PodScheduled` | reason=`Schedulable`，`Pod c1/job-p00 can possibly be assigned to z0-r02-n0, once minAvailable is satisfied; <HN>` | reason=`Schedulable`，`Pod c1/job-p00 can possibly be assigned to z0-r00-n0, once minAvailable is satisfied; <HN>` | reason=`Unschedulable`，`<HN>; Node: resources fit at most 1 of 2 required pods` |
| `job-p01` 的 `PodScheduled` | reason=`Unschedulable`，`<HN>` | reason=`Unschedulable`，`<HN>; Node: In hyperNode z0-r00: 0/4 nodes are unavailable: 4 Insufficient cpu.` | reason=`Unschedulable`，`<HN>` |
| PodGroup 条件消息 | `1/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 1 Schedulable, 1 Unschedulable. <HN>; Node: job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 1 node(s) had untolerated taint(s), 3 Insufficient cpu.` | `1/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 1 Schedulable, 1 Unschedulable. <HN>; Node: job-p01: In hyperNode z0-r00: 0/4 nodes are unavailable: 4 Insufficient cpu.` | `2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. <HN>; Node: job-p00: resources fit at most 1 of 2 required pods` |
| PodGroup 事件 | `Warning Unschedulable 2/2 tasks in gang unschedulable: …`，冒号之后与条件消息相同 | 同左列的规则 | 同左列的规则 |
| 任务试放 / 域打分调用 | 7 / 0 | 7 / 8 | 1 / 8 |

要点：

- 未修改的代码显示的是 r03（按名字最后一个）的污点原因。只开排序后显示的是 r00（名次最后一个）的资源原因，污点不见了。这是 P3 自己带来的文本变化，设计 §10 步骤 3 没有列。
- 再开必要条件后，三个被跳过的机架把 r03 的污点原因覆盖掉；消息里没有任何域名，也没有 `Insufficient cpu`。
- 原型内存里的决策记录是完整的（没有任何输出渠道）：

```text
job c1/job within  layer 0: #1 z0-r03(tier 1) score=53.91 failedVerify[job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 1 node(s) had untolerated taint(s), 3 Insufficient cpu.]; #2 z0-r02(tier 1) score=50.00 failedVerify[job-p00: resources fit at most 1 of 2 required pods]; #3 z0-r01(tier 1) score=48.44 failedVerify[job-p00: resources fit at most 1 of 2 required pods]; #4 z0-r00(tier 1) score=46.88 failedVerify[job-p00: resources fit at most 1 of 2 required pods];
```

  Job 级把被必要条件跳过的候选记成了 `failedVerify`，子组级记的是 `prunedByFitBound`。设计 §12.1 已承认这个类别不准。

**ii-a：别的机架放得下，作业调度成功。** r03 已用 8+8+8+0（分数最高、带污点），r02、r01、r00 更空。

| | 未修改的代码 | 只开排序（P3） |
| --- | --- | --- |
| 落位 | 两个 Pod 都在 z0-r02 | 相同 |
| Pod 条件 | 不写 | 不写 |
| PodGroup 条件 | `type=Scheduled status=True reason=tasks in gang are ready to be scheduled` | 相同 |
| PodGroup 事件 | `Warning Unschedulable 0/2 tasks in gang unschedulable: pod group is ready, 2 Binding, 2 minAvailable. <HN>; Node: job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 1 node(s) had untolerated taint(s), 3 Insufficient cpu.` | `Warning Unschedulable 0/2 tasks in gang unschedulable: pod group is ready, 2 Binding, 2 minAvailable. <HN>` |
| 任务试放；Allocate / Deallocate 事件；域打分调用 | 7；14 / 12；3 | 3；2 / 0；6 |
| 延迟直方图的样本 | +6 | +2 |

- 调度成功的那个周期仍有一条 `Warning Unschedulable` 事件，这是现行行为：PodGroup 的阶段在任务还是 `Binding` 时仍是 `Inqueue`（`api/helpers.go:100-107` 的 `ScheduledStatus` 不含 `Binding`；`cache/cache.go:1793-1808`）。【静态分析】真实集群里是否每次都能看到，没有在 Kind 上观察。
- 现行的事件末尾带着 r03 的失败原因，因为 r03 按名字排在最后、最后一个被试放。P3 下胜者是最后一个被试放的，这句话没有了。
- P3 下原型内存里的决策记录：

```text
job c1/job within  layer 0: #1 z0-r03(tier 1) score=53.91 failedVerify[job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 1 node(s) had untolerated taint(s), 3 Insufficient cpu.]; #2 z0-r02(tier 1) score=40.62 selected; #3 z0-r01(tier 1) score=27.34 notEvaluated; #4 z0-r00(tier 1) score=14.06 notEvaluated;
```

### 4.3 场景 i：每个机架都有碎片

每个节点空闲 2 核：每个机架总量 8 核，通过 `minResources` 的总量检查，但没有一个节点放得下 4 核的 Pod。四个机架分数相同（54.69）。

| | 未修改的代码 | 只开排序（P3），轮次 0 | 排序 + 必要条件（原型） |
| --- | --- | --- | --- |
| `job-p00` 的 `PodScheduled` | reason=`Unschedulable`，`<HN>; Node: In hyperNode z0-r03: 0/4 nodes are unavailable: 4 Insufficient cpu.` | reason=`Unschedulable`，`<HN>; Node: In hyperNode z0-r01: 0/4 nodes are unavailable: 4 Insufficient cpu.` | reason=`Unschedulable`，`<HN>; Node: resources fit at most 0 of 2 required pods` |
| `job-p01` 的 `PodScheduled` | reason=`Unschedulable`，`<HN>` | 相同 | 相同 |
| PodGroup 条件消息 | `2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. <HN>; Node: job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 4 Insufficient cpu.` | 同一句，域名是 `z0-r01` | `2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. <HN>; Node: job-p00: resources fit at most 0 of 2 required pods` |
| 任务试放 / 域打分调用 | 4 / 0 | 4 / 8 | 0 / 8 |

**跨周期的稳定性**（探测 `TestBeh015MessageAcrossCycles`：同一输入开 8 个新会话；原型上轮次取 0 到 7，相当于一个一直调度不了的作业的头 8 次尝试）【测试结果】`cycles-*.log`：

| 配置 | 场景 i：不同的 PodGroup 消息数 | 场景 iii | 场景 ii-b |
| --- | --- | --- | --- |
| 未修改的代码 | 1 | 1 | 1 |
| 只开并列键 | 1 | 1 | 1 |
| 只开排序 | **4**（轮次 0、7：`z0-r01`；1：`z0-r03`；2、4：`z0-r02`；3、5、6：`z0-r00`） | **4** | 1（分数不并列） |
| 排序 + 必要条件 | 1 | 1 | 1 |

- 只开排序时消息随轮次变，原因是并列的候选按轮次换先后，而显示的是最后一个被试放的候选。
- 加上必要条件后恢复为 1 种，是因为原型的文本里没有域名。按设计把域名加进去之后，如果不同时做"按域名稳定选取"，它会重新变成每个周期一变。
- 所以"失败原因按域名稳定选取"（设计 §4.6 第二条约束）要在 P3 就做，不能等到 P5。【建议】一种取法是沿用现行的结果——显示最后搜索的那一层里名字最大的候选的原因：这样 P3 在全部失败的场景里文本与现行逐字相同，ii-b 仍显示 r03 的污点。要做到逐字相同，节点级原因取名字最大的候选的，每个任务的 `LastTransaction` 取试放过它的候选里名字最大的那个的（ii-b 里原因来自 r03，`job-p00` 的 `Schedulable` 来自 r02）；这要求按候选保存这两样，搜索结束后恢复。原型的重试已经有同类的恢复。

### 4.4 场景 iii：被资源必要条件跳过的作业

每个机架空闲 4+2+2+0 核：放得下 1 个 Pod，放不下 2 个。现行会在每个机架试放第一个 Pod。

| | 未修改的代码 | 排序 + 必要条件（原型） |
| --- | --- | --- |
| `job-p00` 的 `PodScheduled` | reason=`Schedulable`，`Pod c1/job-p00 can possibly be assigned to z0-r03-n0, once minAvailable is satisfied; <HN>` | reason=`Unschedulable`，`<HN>; Node: resources fit at most 1 of 2 required pods` |
| `job-p01` 的 `PodScheduled` | reason=`Unschedulable`，`<HN>; Node: In hyperNode z0-r03: 0/4 nodes are unavailable: 4 Insufficient cpu.` | reason=`Unschedulable`，`<HN>` |
| PodGroup 条件消息 | `1/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 1 Schedulable, 1 Unschedulable. <HN>; Node: job-p01: In hyperNode z0-r03: 0/4 nodes are unavailable: 4 Insufficient cpu.` | `2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. <HN>; Node: job-p00: resources fit at most 1 of 2 required pods` |
| Pod 事件 | `Warning FailedScheduling`，正文同各自的条件消息 | 同左列的规则 |
| 任务试放；Allocate / Deallocate 事件 | 8；4 / 4 | 0；0 / 0 |
| 延迟直方图的样本 | +4 | 0 |

只开排序（不开必要条件）时，这个场景的文本与现行相同，只是域名和节点名取自名次最后的机架（轮次 0 时是 `z0-r01`、`z0-r01-n0`）。

### 4.5 需要用户批准的旧值和新值

"原型"一列是代码真实产生的；"建议"一列没有任何代码产生过，是按设计的要求拟的，供协调者提交审批。

**P3**（设计原先认为这一步没有文本变化）

| 项 | 旧 | 新 |
| --- | --- | --- |
| 全部候选失败时显示哪个候选的原因 | 按名字最后一个（ii-b：r03 的污点） | 原型：名次最后一个（ii-b：r00 的 `Insufficient cpu`），并且随轮次变化。【建议】按 §4.3 的取法保持旧文本，这一项就不需要批准 |
| 调度成功的作业的 `Warning Unschedulable` 事件 | 末尾带最后一个落选候选的失败原因 | 末尾没有这一句（ii-a） |

**P4**

| 项 | 旧 | 新（原型） | 新（建议） |
| --- | --- | --- | --- |
| 被跳过的候选里本来会试放成功的 Pod | reason=`Schedulable`，`Pod c1/job-p00 can possibly be assigned to z0-r03-n0, once minAvailable is satisfied; …` | reason=`Unschedulable` | 同原型。设计 §10 已写 |
| PodGroup 的计数 | `1/2 … Pending: 1 Schedulable, 1 Unschedulable` | `2/2 … Pending: 2 Unschedulable` | 同原型 |
| 失败原因的正文 | `In hyperNode z0-r03: 0/4 nodes are unavailable: 4 Insufficient cpu.` | `resources fit at most 1 of 2 required pods` | `In hyperNode z0-r03: Insufficient cpu: resources fit at most 1 of 2 required pods.` 保留 `In hyperNode <域名>:` 前缀和 `Insufficient <资源>` 这个词，按它们匹配的告警不会失效。设计 §4.2.3 的写法是 `In hyperNode z0-r03: cpu fits at most 1 of 2 required pods`，两者选一 |
| 原因挂在哪个 Pod 上 | 第一个放不下的（iii：`job-p01`） | 队首的（`job-p00`） | 要定一个规则并写进测试 |
| 几个候选原因不同（ii-b） | 一个候选的谓词原因 | 最后一个被跳过的候选覆盖前面验证失败的候选 | 按 §4.3 的稳定规则选一个候选；选中的是验证失败的就显示它的谓词原因，是被跳过的就显示上面这一句 |

"限制它的资源"在多种资源都不够时取哪一种，也要有稳定的规则。【未验证】

**P5**（格式由协调者和用户定，下面是一个满足设计 §4.6 四条约束的例子）

在 `HyperNode:` 和 `Node:` 之间加一段 `Search:`，只含各结论的计数，不含名次、轮次、分数、重试次数。以 ii-b 为例：

```text
旧（现行，真实输出）:
1/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 1 Schedulable, 1 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Node: job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 1 node(s) had untolerated taint(s), 3 Insufficient cpu.

新（建议，P3 + P4 + P5 都打开）:
2/2 tasks in gang unschedulable: pod group is not ready, 2 Pending, 2 minAvailable; Pending: 2 Unschedulable. HyperNode: 4/6 hyperNodes available: tier-3 0/1 (1 networkTopology); tier-2 0/1 (1 networkTopology); tier-1 4/4; Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources; Node: job-p00: In hyperNode z0-r03: 0/4 nodes are unavailable: 1 node(s) had untolerated taint(s), 3 Insufficient cpu.
```

每个候选都被筛选或必要条件排除时（场景 i、iii），按设计可以写成证明：`Search: no placement exists, tier-1: 4 skipped by resources`。前提是需要数取自验证用的同一个判定（§1.4 的无 gang 插件一行），否则这句话不成立。

这段文本同时进 PodGroup 条件、PodGroup 事件；Pod 条件是否也带，需要决定。实现上 `maxSchedulingDimensions` 要从 2 改成 3。

**P7**

| 项 | 旧 | 新 |
| --- | --- | --- |
| 摘要里被部分排除的父域 | `tier-3 0/1 (1 podGroupAntiAffinity)` | 原型：`tier-3 1/1 (1 podGroupAntiAffinity)`，既算可用又算被排除。设计 §9 要求分成整体可用、部分可用、被排除，文本待拟 |
| `docs/design/group-topology-affinity.md:406` | "A coarser candidate spans multiple domains and is not a legal final candidate for a required term." | 更粗的域作为容器合法，只能使用其中未被排除的部分 |
| `TestNominationFastPathMatchesPluginGradients` 的参照 | `fast == full`，按候选的全部节点算 | `fast ⇒ full′`，按可用节点算，并逐条列出允许更严的情形（§3.3） |
| 降级说明与 K12 | "无法补 Pod"；"删掉一个 Pod → Pending" | §1.10 |

### 4.6 谁可能依赖旧文本

| 类别 | 位置 | 依赖什么 | 受哪一步影响 |
| --- | --- | --- | --- |
| 单元测试 | `pkg/scheduler/api/unschedule_info_test.go`：`TestFitErrors`（`:118`，期望串在 `:130`、`:157`、`:166`）、`TestFitError`（`:69`） | `FitErrors.Error()` 的格式 | P4 改这个函数时。现有用例里没有"设了域名而没有节点条目"的组合 |
| 单元测试 | `pkg/scheduler/api/job_info_test.go`：`TestJobInfoFitError`（`:397`）、`TestTaskSchedulingReason`（`:534`，期望串在 `:542`、`:573`–`:600`）、`TestTaskSchedulingReasonNomination`（`:653`） | `FitError()`、`TaskSchedulingReason()` 的格式，含 `can possibly be assigned to` | P5 改拼接时 |
| 单元测试 | `pkg/scheduler/util/predicate_helper_test.go`：`TestPredicateNodes`（`:66`–`:272`） | `0/N nodes are unavailable: …` | 不受影响 |
| 单元测试 | `pkg/scheduler/actions/allocate/` | 没有任何测试断言这些文本（grep `hyperNodes available`、`In hyperNode`、`tasks in gang unschedulable`、`JobFitErrors`、`FitError()`） | 所以 P3、P4 的文本变化不会让现有测试失败，§3 的全绿不代表文本没变 |
| e2e | `test/e2e/util/job.go:401-430`（`WaitJobUnschedulable`） | PodGroup 上 reason 是 `Unschedulable` 或 `FailedScheduling` 的事件，不看正文 | 不受影响 |
| e2e | `test/e2e/hypernode/podgroup_anti_affinity_test.go:578-596` | 条件类型 `Unschedulable` 且为 `True` | 不受影响 |
| e2e | `test/e2e/schedulingaction/terminating_podgroup.go:145`、`test/e2e/dra/test.go:345` | 条件的 reason、类型 | 不受影响 |
| e2e | `test/e2e/util/namespacequeue.go:566-572` | Pod 条件 reason 等于 `Unschedulable` | P4 把 `Schedulable` 变成 `Unschedulable`，只会更早满足 |
| 文档 | `docs/design/scheduling-reason.md:15`、`:32-44` | `Schedulable` / `Unschedulable` 的语义表和例句 | P4：被跳过的候选上"试放成功的 Pod 显示 Schedulable"不再成立 |
| 文档 | `docs/design/group-topology-affinity.md:570-586` | 摘要的说明和例句 `Node: worker-0: In hyperNode sn-b: 0/3 nodes are unavailable: 2 Insufficient cpu, 1 node(s) pod number exceeded` | P4、P5、P7 |
| 文档 | `docs/design/metrics.md:18-26` | 指标的含义 | P3、P4（样本数的口径） |
| 仓库外 | 按 `Insufficient <资源>`、`In hyperNode`、`Schedulable` 匹配的告警、看板、运维脚本 | 正文 | P3、P4、P5。无法枚举 |

## 5. e2e 的暴露面

全部是【静态分析】，没有运行 e2e。逐条读过断言的是 Case 1.1–1.3、2.1、3.1、5.2、7.1、9.1、9.2、GR-N1 和反亲和套件；其余只看了标题和断言行。

### 5.1 涉及的套件

| 套件 | 文件 | 用例 | 与本任务的关系 |
| --- | --- | --- | --- |
| Network Topology Tests | `test/e2e/hypernode/network_topology_test.go` | Case 1.1–1.3（硬拓扑）、2.1–2.3（层）、3.1（soft） | P2、P3、P4 |
| Network Topology Task Tests | `test/e2e/hypernode/network_topology_task_test.go` | Case 4.1–4.3、5.1–5.6、6.1–6.3、7.1–7.2、8.1、9.1–9.6（带 SubGroup 策略，即 partitionPolicy） | P3、P4、**P6** |
| PodGroup Topology Anti-Affinity | `test/e2e/hypernode/podgroup_anti_affinity_test.go` | 13 个用例。调度器配置是 `actions: "enqueue, allocate"`，插件里有 `sla` | **P7**；P4（`sla` 注册 `JobPipelinedFn`） |
| GangPreempt / GangReclaim | `test/e2e/gangevict/gangevict.go` | GP-T1–T4、GR-T1–T4（硬拓扑下的 gang 抢占、回收）、GP-S1、GR-S1（SubGroup）、GR-N1（提名域） | P3（提名被沿用的时机）、P7（提名的前置条件） |
| Scheduling action | `test/e2e/schedulingaction/allocate.go:397` | 有 SubGroup、没有网络拓扑的作业 | P3、P6 |
| Unschedulable Job Cache | `test/e2e/unschedulablejobcache/` | 都不带拓扑 | 不走选域流程，不暴露 |
| DRA | `test/e2e/dra/` | 都不带拓扑 | 不暴露；P3 的"胜者不重放"没有 e2e 覆盖 |

### 5.2 依赖落位的断言

| 断言 | 含义 | 在哪里 | 取决于什么 |
| --- | --- | --- | --- |
| `VerifyPodScheduling(job, nodes)` | 作业的每个 Pod 都在给定的节点集合里（`test/e2e/util/hypernode.go:51-76`） | Case 1.1、1.2、2.1、2.3、3.1、4.1、5.1、5.3、5.4、6.1、6.2、9.1、9.5、9.6 | 多数靠预先放置的 Pod 抬高某个域的装箱分（注释写明 "to make sure … binpack score is higher"），由分数决定 |
| `VerifyHyperNodeScheduling(hn, n)` | 命名空间里落在某个域的 Pod 个数（`:79-104`） | Case 5.2、7.1、8.1、9.1、9.2 | 5.2、7.1、8.1 由可行性唯一决定；9.2 见下 |
| `WaitTaskPhase(…, Pending, n)` | 保持 Pending | Case 1.3、2.2、4.2、4.3、5.5、5.6、6.3、7.2、9.3、9.4 | 无解。P4 只改它们的文本 |
| `waitForPodGroupPlacement(pg, 域)` | PodGroup 注解 `volcano.sh/job-allocated-hypernode` 的值（`podgroup_anti_affinity_test.go:561-576`） | 反亲和套件的全部 13 个用例。取值有 `rackA`、`rackB`、`root`（一个 PodGroup 跨两个机架，`:405`）、空（`:132`、`:151`、`:178`），还有一处 `Consistently … BeEmpty()`（`:237-240`） | **P7 的落位记录**。"记实际落位的最近公共祖先""虚拟根名不写入注解"必须让这些值不变 |
| `podNodeName(…)` 等于某个节点 | 反亲和套件 `:333`、`:352`、`:374`、`:384` | Pod 带主机名的 nodeSelector（`:520-522`） | 被 nodeSelector 钉死，不靠并列 |
| "preemptor pods are within one tier-1 HyperNode" | 约束，不是具体节点 | GP-T1、GP-T4、GR-T1、GR-T4 | 约束本身 |
| `reclaimerNodes.Equal(freedNodes)` | 回收者恰好绑定在被腾出的两个节点上 | GR-N1（`gangevict.go:1683` 起） | 提名域的快速路径被沿用。这个作业没有硬拓扑，走的是不选域的那条路径（`allocate.go:413-420`），P3 的排序不涉及它；P7 加"每个任务的提名节点都在 L 里"时要保证它仍然通过 |

### 5.3 对并列、对落位选择的依赖

- **依赖并列结果的断言：没有发现。** 读过的用例里，期望的落位要么只有一种可行，要么由预置 Pod 造成的分数差决定。P2 把并列从随机变成固定不会让它们失败。
- **依赖 Job 级在同层多个可行域之间的选择（P6）：Case 9.2。** 作业限 tier 2，4 个各 2 Pod 的子组限 tier 1，s1 上预置了 2 个 1 核的 Pod。tier 2 的 s4 和 s5 都放得下，断言全部落在 s4（`s0` 4 个、`s1` 6 个、`s4` 10 个）。现行按"各子组所在子域的分数之和"选 s4。P6 按"域本身的分数"排：s4 已用 2 核，s5 是空的，s4 仍在前。所以预期不变，但这是推断，没有运行。Case 5.1、5.4、9.1 同理（tier 1 的候选之间按分数选）。
- **依赖落位记录的断言**：Case 2.3、5.3、9.5、9.6（Pod 或子组被杀后回到同一个域），以及反亲和套件的 `waitForPodGroupPlacement`。
- **依赖消息文本的断言：没有。** 见 §4.6。
- `WaitJobUnschedulable` 靠一条 reason 为 `Unschedulable` 的事件。§4.2 说明调度成功的作业在成功的那个周期也会收到这样一条事件，所以这个辅助函数本身分不清"调度不了"和"刚调度上"；与本任务无关，只是读 e2e 结果时要知道。

## 6. 建议的回归覆盖

新增的仓库内测试按 `docs/development/development.md` 的单测规范写：表驱动、`t.Run`、`uthelper.TestCommonStruct`、`require` / `assert`；用绑定结果断言，不用会话里的任务状态（设计 §11.1）。下面每个阶段先列"要保持通过的现有测试"，再列"要新增的测试"。设计 §11.1 已经列出的不重复，只列本报告新增或要调整的。

相邻行为的覆盖要求（每个改动了 allocate 的阶段都要过一遍）：

| 相邻行为 | 现有测试 | 要新增的 |
| --- | --- | --- |
| 待分配的 DRA claim | `TestAllocateWithDRA`；`plugins/predicates` 的 DRA 用例 | `TestRankThenVerifyKeepsDRAStateOfWinner`：两个可行机架，胜者不是最后试放的；开关开与关都调度成功（关的时候现行会失败，写成已知行为） |
| 提名节点 | `TestAllocate_FlatPathHonorsAndClearsNomination`；`TestTaskSchedulingReasonNomination*` | 设计 §11.1"提名"一行 |
| 提名域的快速路径 | `TestAllocateFromNomination_*`（4 个）、`TestValidateNomination_MissBranches`、`TestInvalidateSubJobNomination`、`TestAllocate_NominatedJobWinsOverRegularJob`、`TestNominationCandidateValidationMatchesFullGradients` | `TestRankThenVerifyNominationOrder`：提名域不是名次第一的候选时，作业仍调度，并记录提名是否被沿用（刻画） |
| 部分运行的 gang | `TestPlacementReconciledAcrossSessions`、`TestSubGroupPlacementAfterPodGroupTrackingEnds` | `TestRankThenVerifyScaleUp`：原域已满 / 原域有空，硬 tier 1 / tier 2，落位与关闭时相同 |
| soft 拓扑 | `TestNetworkTopologyAwareNodeScore_Soft`、`TestAllocateWithNetWorkTopologies` 里的 soft 用例 | `TestSwitchesDoNotTouchSoftJobs`：除并列键外，回调次数和落位在各开关下相同 |
| 没有拓扑的作业 | `TestAllocate`、`TestFareShareAllocate`、`TestAllocateWithPVC`、`TestAllocateWithShard` | `TestSwitchesDoNotTouchFlatPath`：P3–P9 的开关打开，回调次数、事件次数、文本与关闭时逐项相同 |
| 不可调度作业缓存开与关 | `TestAllocateTopologyRejections`、`…RespectHighestAllowedTier`、`TestAllocateResourceFitRejectionCarriesHintKeys`、`TestReconcileUnschedulableCache` | 每个新测试的表里加 `UnschedulableJobCache` 开、关两行；`TestUnschedulableCacheWakesOnReleaseInSkippedHyperNode` 用真实的 `JobCache` |
| 谓词错误缓存开与关 | `TestParseArgs` | 差分测试的表里加 `predicateErrorCacheEnable: false` 一行。本次所有运行用的都是默认值（开） |
| 域内超过 100 个节点时的抽样 | `TestAllocateResourcesForTasksSamplingTarget`、`TestPredicateNodesFixedTargetAcrossCalls` | `TestRankThenVerifyLargeDomain`：一个 300 节点的机架加一个小机架，开关开与关都调度成功、落在同一个机架；不比较节点 |

### P1（表征测试，钉住关闭时的行为）

- 新增（§2 的缺口）：`TestAllocateTieBreakVariesWhenSwitchesOff`、`TestAllocateUnschedulableReasonSwitchesOff`（场景 i、iii、ii-b 的原文，8 次会话相同）、`TestAllocateHyperNodeOrderCallsSwitchesOff`、`TestAllocateEventCountsSwitchesOff`（R = 1、4、16：谓词 10R、Allocate 8R+4、Deallocate 8R）、`TestAllocateSchedulingLatencyObservationsSwitchesOff`、`TestAllocateLargeDomainPredicateCallsSwitchesOff`、`TestAllocateSuccessEventCarriesLastLoserReason`（ii-a 的现行事件文本）。
- 新增：`TestSubGroupJobLevelChoiceSwitchesOff`。SubGroup 作业，同层两个可行域，"各子组所在子域的分数之和"与"域本身的分数"给出不同的胜者；断言现行选前者。没有它，P6 的关闭路径没有任何保护（§3 的第 4 条结论）。

### P2

- 保持通过：allocate 包全部；`util` 的 `TestSelectBestNode`、`TestSelectBestHyperNodeAndScore`、`TestSelectBestNodes`；`actions/backfill`、`actions/gangpreempt`、`actions/gangreclaim` 的测试。
- 新增：`TestTieKeySameInputSameResult`（三级各一个）；`TestTieKeySpreadsJobs`（20 个单 Pod 作业、8 个相同节点，没有节点拿到全部）；`TestTieRoundReschedulesWithinCycles`（子组级、节点级各一个，12 个周期内成功）；`TestTieRoundAdvancesWhenBindFails`、`TestTieRoundAdvancesWhenOnlyPipelined`；`TestTieRoundCountsOncePerCycle`（弹性作业同一周期被访问两次）；`TestTieRoundForgottenWhenJobGone`（作业删除后重建同名作业，轮次从 0 开始；状态表不增长）；`TestBackfillTieBreakUnaffectedBySwitch`；`TestParseArgumentsResetsSwitchesWhenKeyRemoved`；`TestSwitchOffAfterOn`（同一个 Action 先开后关，第二个会话的并列又是随机的）。

### P3

- 保持通过：§2 表里 D1、F1、G1、H1 各行的测试。
- 新增：`TestRankThenVerifyUnschedulableTextStableAcrossRounds`（场景 i、iii：8 个轮次 1 种消息；采纳 §4.3 的取法时再断言它等于关闭时的文本）；`TestRankThenVerifyWinnerNotReplayed`（胜者每个任务 1 次 Allocate、0 次 Deallocate）；`TestRankThenVerifySuccessEventText`（ii-a）；`TestRankThenVerifyPipelinedCandidates`（第 7 轮 A1、A2、A4）；`TestRankThenVerifyElastic`（E1、E1b）；`TestFailurePathHyperNodeOrderCallsBounded`；`TestRankThenVerifyRejectionRecords`（缓存打开，胜者留下被拒任务时记录与逐个试放相同，或者按最终选定的规则）；`TestRankThenVerifyPreemptSeesAllNodes`（失败之后 `FilterOutUnschedulableAndUnresolvableNodesForTask` 不少于关闭时）。

### P4

- 保持通过：`api` 的 `TestFitErrors`、`TestTaskSchedulingReason`；P3 的全部。
- 新增：`TestFitBoundNeverSkipsFeasibleCandidate`（随机小场景逐候选核对，含 init 容器、只带 DRA claim 的任务、扩展资源、正在释放的资源、尽力而为的任务）；`TestFitBoundWithoutGangPlugin`、`TestFitBoundWithSLAPlugin`、`TestFitBoundWithExtenderJobReady`（绑定的 Pod 数与关闭时相同）；`TestFitBoundMessage`（i、iii、ii-b 三个场景的原文：带域名、带资源名、挂在哪个 Pod 上、选哪个候选）；`TestFitBoundMessageStableAcrossRounds`；`TestFitBoundRejectionRecordHasNoNodeKeys`；`TestFitBoundScaleUpNeedsOne`（部分运行的 gang）；`TestFitBoundSubGroupMinimum`（子组的下限小于 Pod 数）；`TestFitBoundPendingJobMetrics`（被跳过的作业不写延迟指标，写进说明）。

### P5

- 新增：`TestUnschedulableMessageGolden`（批准后的原文）；`TestUnschedulableMessageStableAcrossCycles`（20 个周期，含并列）；`TestUnschedulableMessageHasNoRankOrRound`；`TestUnschedulableMessageLengthBounded`（64 个候选、4 层）；`TestDecisionRecordInvariants`（每个候选恰好一个结论；Job 级不把被跳过的记成验证失败）；`TestDecisionRecordResetEveryCycle`（同一个 Action 跑 3 个会话，记录不累积）；指标各一个用例。

### P6

- 保持通过：`TestAllocateWithPartitionPolicyNetworkTopology`（它在 P6 打开时通过，不构成保护）。
- 新增：`TestSubGroupJobLevelRankKeepsSchedulability`（随机场景：关闭时能调度的，打开后都能调度）；`TestSubGroupJobLevelRankChoice`（P1 那个场景，打开后选"域本身分数高"的那个，把落位变化固化）；`TestSubGroupJobLevelRankPrefersUsedTier2Domain`（Case 9.2 的形状，单元级）；`TestSubGroupJobLevelRankWinnerNotReplayed`（含 DRA claim）；`TestSubGroupJobLevelRankUnschedulableText`（文本规则与 P3 一致）。

### P7

- 保持通过：`TestHyperNodeGradientForPodGroupAntiAffinity`、`TestAllocateFromNomination_HardPodGroupAntiAffinityRejectsStaleDomain`、`TestAllocateResourcesForTasksSamplingTarget`；gang 抢占、回收的测试（驱逐用途的 gradient 不变）。
- 调整（要批准）：`TestNominationFastPathMatchesPluginGradients` 的参照改为按可用节点算的 `fast ⇒ full′`，并逐条列出允许 `fast=false, full′=true` 的情形（§3.3 的 8 处）。
- 新增：`TestUsableRegionTakeoverWithSwitchOff`（§1.10 的 7 个状态：缺 1 个 → 1/1；缺 2 个且分属两个域 → 0/2；对照 2/2）；`TestUsableRegionSummaryText`（整体可用、部分可用、被排除）；`TestUsableRegionEvictPurposeUnchanged`；`TestPlacementRecordIsLCAWithoutVirtualRoot`（注解的取值，与反亲和 e2e 的期望一致）；`TestUsableRegionPeerOccupancyBeforeTasksSync`（另一个带反亲和的 PodGroup 在任务位置未同步时不把无关的域算作被占）；设计 §11.1"可用域""提名"两行。

### P8

- 保持通过：`TestAllocateResourcesForTasksQueueCandidateCache`、`…QueueCandidateScopes`、`…SamplingTarget`、`TestAllocateNodeGroupCandidates`、`Test_initHyperNodeResourceCache`、NTA 的 `TestHyperNodeOrderFn`。
- 新增：`TestQueueFilterInLSkipsUnusableDomain`（真实的 nodegroup 插件加硬拓扑，分数最高的机架不在队列的节点组里：落位与关闭时相同，没有试放，原因写明）；`TestQueueFilterInLScoreUsesUsableNodes`（落位变化的最小例子，固化）；`TestQueueFilterCalledOncePerScope`（开关打开时的调用次数）。

### P9

- 设计 §11.1"重试"一行和第 8 轮 §6.1 的 U1–U16。
- 新增：`TestRetryLeavesPreemptVisibleStateUnchanged`（失败之后 `NodesFitErrors`、各任务的 `LastTransaction` 与不开重试时相同）；`TestRetryDoesNotRunForFlatPath`；`TestRetryOnlySwitch`（只开重试、不开排序时的行为；本次现有单测在这个组合下全过）。

### Kind（协调者的计划之外要补的）

| 场景 | 观察 |
| --- | --- |
| 场景 i，P3 打开，连续 20 个周期 | PodGroup 的 `resourceVersion` 增量、Event 条数，与关闭时对比（设计的 K9 只在全部开关组合下看文本） |
| K12 改为两条 | 跨域落位后只删 1 个 Pod → 旧构建下 Running；在两个域各删 1 个 → 旧构建下 Pending |
| 改 ConfigMap：加开关 → 删掉开关键 | 删掉之后的下一个周期回到现行行为（日志里有开关取值的变化） |
| 无 gang 插件、`sla` 排在 gang 之前的配置，P4 开与关 | Running 的 Pod 数相同 |
| GR-N1 的形状，P7 打开 | 回收者仍绑定在被腾出的节点上 |

## 7. 未验证的风险

| 编号 | 风险 | 为什么没有验证 |
| --- | --- | --- |
| U1 | 没有任何 Kind 观察。绑定、kubelet、API 写入、Event 聚合、真实缓存的跨周期行为都不在单元级会话里 | 提案阶段 |
| U2 | "改后"的测试结果全部是原型的行为。P5、P8、按作业的轮次、提名的 L 检查、落位记录、失败原因的稳定选取、不重放 SubGroup 作业的胜者都没有原型 | 原型的范围 |
| U3 | 消息随轮次变化（§4.3）是用原型的全局轮次 0–7、每次新开会话测的。真实的按作业轮次下每个周期是否真的写一次 PodGroup 状态、Event 是否被聚合，没有测 | 没有按作业的轮次；会话之间没有回写 |
| U4 | e2e 没有运行。§5 的分类来自读代码，约一半的用例只看了标题和断言行；"P6 不改变 Case 9.2 的结果"是推断 | 任务约束 |
| U5 | 域内超过 100 个节点时的抽样：游标是进程级的，试放次数一变抽到的节点就变。开关打开和关闭时的落位、可调度性都没有测 | 没有构造大域场景 |
| U6 | 性能只有调用次数，没有耗时，场景不超过 16 个节点。并列键的哈希、失败路径多出的域打分、P8 筛选阶段的过滤，在千级节点上的开销未知 | 属于 P1 的基准和里程碑压测 |
| U7 | `UnschedulableJobCache` 的唤醒只核对了交给缓存的记录，没有用真实的 `JobCache` 投递事件 | 没有写这个探测 |
| U8 | 资源必要条件对扩展资源、设备插件资源、只带 DRA claim 的任务、多种资源同时不足时的行为和文本；`IgnoredDevicesList` 只读了 `api/resource_info.go:105-117` | 没有场景 |
| U9 | 需要数的口径只测了"没有 gang 插件"。`sla`、`tdm`、`extender` 参与就绪判定的配置没有测。反亲和 e2e 的配置里就有 `sla` | 没有场景 |
| U10 | P6：落位变化的比例（6.6%–9.3%）取自 004 的旧 base，没有重测；带 DRA claim 的 SubGroup 作业不重放胜者，没有原型 | 复用 |
| U11 | P7：记录变粗之后别的 PodGroup 的占用判断（任务位置未同步的窗口）；gang 抢占不为跨域放置腾资源；真实抢占产生的提名；降级探测只有 7 个状态，没有包含"子组各 2 个 Pod、限 tier 2"的变体 | 没有场景 |
| U12 | P9 的成本数字来自 004 的旧 base；日志和指标的格式没有定 | 复用 |
| U13 | 轮次状态的生命周期：作业删除后的清理、同名重建、调度器主备切换。Action 是进程级单例，状态不清理就只增不减 | 没有原型 |
| U14 | Event 正文的长度上限和 P5 加长之后是否被截断；PodGroup 条件消息的长度 | 没有查 client-go 的限制，也没有测 |
| U15 | 第三方 `HyperNodeOrderFn`、gradient 插件、读 allocate 配置的树外动作 | 无法枚举 |
| U16 | 全部运行用主机的 Go 1.27.3（`go.mod` 写的是 1.26.11）；没有跑 `-race`；`predicateErrorCacheEnable: false` 的组合没有跑 | 时间 |
| U17 | `pkg/agentscheduler/actions/allocate` 是另一份 allocate，与本任务共用 `pkg/scheduler/util`。只 grep 了它用到的函数（`NewPredicateHelper`、`SelectBestNodes`），没有分析 | 范围 |
| U18 | 仓库外按文本匹配的告警和看板 | 无法枚举 |
| U19 | 作业 Pending 或 Running 时切换开关、调度器重启后的行为：只有"没有持久状态"的静态分析、开关键的探测和 §1.10 的降级探测，没有跨会话切换开关的测试 | 探测框架每个会话是全新的缓存 |

## 附录 A：日志与命令

worktree 都建在工作区里（会话规则不允许写 `/tmp`）：`.015-beh-scratch/base`（`2006640ed`，未修改）、`.015-beh-scratch/proto`（同一 commit 加原型补丁，再加 `scripts/proto-p6-env.patch`）。探测用 `go test -overlay` 加入，没有往 worktree 里写测试文件。每份日志的前几行是标签、worktree、commit、环境变量和命令。

| 日志（`logs/` 下） | 脚本与参数 | 内容 |
| --- | --- | --- |
| `suite-base-unmodified.log` | `scripts/run_suite.sh base-unmodified base off` | 未修改的代码，`go test ./pkg/scheduler/... -count=1` |
| `suite-{a…d}-*.log` | `scripts/run_all_suites.sh` | §3.1 的 (a)–(d) |
| `suite-{e…j}-*.log` | `scripts/run_extra_suites.sh` | §3.1 的单开关组合和 P6 |
| `suite-a-proto-off.invalid-port-clash.log` | — | 两份套件并行时 `TestProportion` 抢端口的那一次，作废 |
| `cover-*.func.txt` | `scripts/run_cover.sh`；`cover-i-…` 是手工运行，命令在文件头 | §3.2 的覆盖率 |
| `texts-*.log`、`texts-summary.txt` | `scripts/run_probe015.sh <base\|proto> <标签> 'TestBeh015UserVisibleTexts$' [环境变量]`；`scripts/summarize_texts.sh` | §4 的文本、回调次数、指标 |
| `cycles-*.log` | 同上，`-run 'TestBeh015MessageAcrossCycles\|TestBeh015SwitchKeyRemovedFromConfig'` | §4.3 的稳定性、§2 的 I1 |
| `takeover-*.log` | `EXTRA_004_DIRS=history EXTRA_FILES=…/probes-history/zz_beh015_takeover_test.go scripts/run_probe015.sh … 'TestBeh015TakeoverAfterCrossDomainPlacement'` | §1.10 |
| `r7-*.log` | `EXTRA_FILES=004/subagents/behavior-round7/zz_probe_r7_behavior_test.go scripts/run_probe015.sh … 'TestR7'` | 第 7 轮的 11 个场景在新起点上 |
| `gta-nomination-all-mismatches.log` | 命令在日志头；测试文件用 `probes-gta/constraints_all_mismatches_test.go` 覆盖 | §3.3 的全部不一致 |
| `p004-base-p5-nm.log`、`p004-base-p3-ties.log`、`p004-proto-q6-q10-nm6.log` | `EXTRA_004_DIRS=… scripts/run_probe015.sh …` | 004 的 `TestProbeP5…`、`TestProbeNM…`、`TestProbeP3…`、`TestProbeP1FanOut`、`TestProtoQ4…`、`Q6`、`Q10`、`NM6`，全部通过 |

探测运行都带 `ulimit -v 40000000`，每个进程不超过约 250 个会话。套件的 (a)–(d) 和四份 `cover-{a…d}` 在加 `proto-p6-env.patch` 之前运行，其余在之后；这个补丁在变量未设置时不改变行为，(e)–(h) 的结果与此相符。

复现时先重建两个 worktree（脚本里的路径是 `.015-beh-scratch`），在工作区根目录执行：

```bash
S=$PWD/.015-beh-scratch; T=issues/features
git -C volcano worktree add --detach $S/base  2006640ed881e632119eedb9d3fac82819402301
git -C volcano worktree add --detach $S/proto 2006640ed881e632119eedb9d3fac82819402301
git -C $S/proto apply $PWD/$T/004-topology-scheduling-refactor-reexamination-IP/probes/prototype-round8-upstream-master-d423e427c.patch
git -C $S/proto apply $PWD/$T/015-topology-filter-rank-verify-impl-IP/subagents/behavior-regression-analysis/scripts/proto-p6-env.patch
```

## 附录 B：创建的文件与清理

报告：`subagents/behavior-regression-analysis.md`（本文件）。

辅助目录 `subagents/behavior-regression-analysis/`：

- `probes/zz_beh015_texts_test.go`、`probes/zz_beh015_metrics_test.go`：文本、稳定性、开关键、指标的探测，两个 worktree 通用。
- `probes-proto/zz_beh015_trace_test.go`：只用于原型，挂上内存里的决策记录和轮次。
- `probes-history/zz_beh015_takeover_test.go`：降级探测，依赖 004 的 `probes/history`。
- `probes-gta/constraints_all_mismatches_test.go`：上游 `constraints_test.go` 的副本，只把第 357 行的 `t.Fatalf` 换成 `t.Errorf`。
- `scripts/`：`run_suite.sh`、`run_all_suites.sh`、`run_extra_suites.sh`、`run_cover.sh`、`run_probe015.sh`、`summarize_texts.sh`、`proto-p6-env.patch`。
- `logs/`：见附录 A。

清理：两个 worktree 已用 `git worktree remove --force` 删除并 `git worktree prune`；`.015-beh-scratch/` 整个删除；工具把超长输出自动存到 `/tmp` 的两个文件已删除。没有碰 `volcano-015`、`/tmp/vc015-proto` 和其他 worktree；没有改 004 的任何文件；没有创建 Kind 集群、镜像、issue、PR、评论。没有安装或修改任何 Python 环境；有两次在拼命令时误带了系统的 `python3`（一次空输入、一次 `print(1)`），都是空操作，分析本身没有用到 Python。
