# 第七轮：客户行为与回退分析（base = 社区 main）

- 角色：customer behaviour and regression analyst（第七轮）
- 问题：与今天的社区 main 相比，重构后的拓扑调度有没有「main 能调度、重构后调度不了」或用户可见行为变差的场景
- 改前：`volcano-sh/volcano` master @ `d423e427c`，未修改（worktree `/tmp/vc-r7-bh-up0`）
- 改后：同一 commit + `probes/prototype-round6-upstream-master-d423e427c.patch`，开关打开（worktree `/tmp/vc-r7-bh-up`）
- `dev-1.14` 不作为 base，本报告不引用它的行为；SubGroup 亲和/反亲和在 main 上不存在，不在范围内
- 探测文件与日志：`subagents/behavior-round7/`（`zz_probe_r7_behavior_test.go`、`run_r7.sh`、`logs/`）
- 没有改设计文档、原型补丁、`probes/`、`evidence/`；两个 worktree 里拷入的测试文件已删除（`git status` 干净 / 只剩原型自身的改动）

## 1. 范围与方法

1. 读原型代码路径：`rank_verify.go`（`verifyRankedForJob`、`verifyRankedForSubJob`、`fitUpperBound`、`mustCollectAllRejections`、`selectBestNodeDeterministic`）、`scope_repair.go`、`probe_scope.go`，以及它们在 `allocate.go` 里的接入点；对照 main 的 `allocateForJob` / `allocateForSubJob` / `allocateResourcesForTasks` / `FilterGradientsByMinResource`、`pkg/scheduler/unschedulable`、`framework/session_rejections.go`、NTA 的 `HyperNodeOrderFn`。
2. 手工构造 11 个差分场景（一个文件，只用 `New()` 和原型的环境变量开关，所以同一份文件在两个 worktree 上都能编译）。每个场景跑四种配置，各一个进程，`ulimit -v 20000000`，每个进程约 250 个会话：

| 标签 | worktree | 开关 | 日志 |
| --- | --- | --- | --- |
| 改前 | `vc-r7-bh-up0`（未修改 main） | 无 | `logs/before-main.log`、`logs/before-main-2.log` |
| 对照 | `vc-r7-bh-up`（原型，开关全关） | 无 | `logs/control-proto-off.log` |
| 改后（步骤 2+3） | `vc-r7-bh-up` | `VC_PROBE_RANK_THEN_VERIFY=1` | `logs/after-rank-only.log` |
| 改后（步骤 2+3+4） | `vc-r7-bh-up` | `VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1` | `logs/after-rank-fit.log`、`logs/after-rank-fit-2.log` |

   对照配置的结果与改前一致（随机并列除外），说明差异来自开关而不是补丁本身。
3. 没有运行的：步骤 6（`VC_PROBE_SCOPE_UNION`）、步骤 7（`VC_PROBE_REPAIR_BUDGET`）、步骤 8、DRA / 设备插件、Pod 间亲和、`nodegroup` 插件、`capacity` 插件（队列场景用的是 `proportion`）、真实抢占产生的提名、Kind。这些只有读码结论，列在 §7.3。
4. 全部是调度器单元测试层面的会话（uthelper 假缓存），没有 API server、没有绑定、没有跨周期的真实缓存。跨周期的结论（轮次、唤醒）除 A3 外都是读码推断。

## 2. 行为对照表（改前 main / 改后）

"来源"一列：T = 本轮测试结果；S = 读码；U = 未验证。"判定"一列：有意 = 设计已写明的变化；回退 = main 做得到、改后做不到或更差；相同 = 没有差别。

### 2.1 调度结果

| 场景 | 改前 main | 改后 | 开关 | 判定 | 来源 |
| --- | --- | --- | --- | --- | --- |
| 没有任何拓扑约束的作业，6 个相同节点，同一个 Pod 跑 24 个会话（C） | 落在 6 个不同节点（随机并列） | 24 次都落在同一个节点 `z0-r00-n5` | 步骤 2（原型里步骤 3 的开关也会带上它） | 有意（§8 步骤 2 写了"无拓扑的作业也受节点级并列键影响"）。跨周期的后果见 §3 的 R4 | T |
| `mode: soft` 的作业（无 SubGroup），3 机架 × 2 节点，24 个会话（C） | 7–9 种落位 | 1 种落位 | 步骤 2 | 有意，同上。soft 作业不走域搜索，只受节点级并列键影响 | T |
| 硬拓扑 tier 1；一个机架只能 Pipeline（容量被正在终止的 Pod 占着），另一个机架空闲（A1、A2） | 24/24 Ready，落在空闲机架；每次试放 4 个任务 | 24/24 Ready，落在同一个机架；每次试放 2 个任务 | 步骤 3 | 相同（落位）；试放减半 | T |
| 同上，但只能 Pipeline 的机架装箱分更高（A4） | 0/16 Ready：1 个 Allocated + 1 个 Pipelined 在 r00，本周期不提交 | 完全相同 | 步骤 3 | 相同。两边都按分数选了只能 Pipeline 的机架，空闲机架本可以让作业立刻 Ready。这是 main 现有的弱点，重构没有改善也没有恶化 | T |
| 同一个作业连续 8 个周期，终止中的 Pod 一直不走（A3） | 8/8 Ready | 8/8 Ready | 步骤 3 | 相同 | T |
| 排名第一的机架验证失败：污点（D1）、只有一个机架满足 nodeSelector（D2） | 落在 r01 / r02；每次试放 6.0 / 5.0 个任务 | 落在同一个机架；2.5 / 4.5 个任务 | 步骤 3 | 相同（落位）；试放减少 | T |
| 弹性 gang：minAvailable 2 / 4 个 Pod，硬拓扑 tier 1（E1）；minAvailable 3 而每个机架只放得下 2（E1b） | E1：2 个 Pod 绑定在 r00，另 2 个 Pending；E1b：全部 Pending | 相同 | 步骤 3、4 | 相同 | T |
| 已有 2 个 Pod 运行在已满的 r00，新增 2 个 Pending；硬拓扑 tier 2 / tier 1（E2、E3） | tier 2：2 个新 Pod 落在 r01；tier 1：调度不了 | 相同 | 步骤 3、4 | 相同（消息不同，见 2.3） | T |
| 队列 capability 在试放中途用完（`proportion`，F）：严格 gang 4×4 CPU、capability 8 | 调度不了；每个周期试放 6 个任务 | 调度不了；每个周期仍试放 6 个任务 | 步骤 3、4 | 相同。资源必要条件看不到队列配额，失败路径没有省 | T |
| 同上，弹性 gang 2/4（F） | 2 个 Pod 绑定；Allocate/Deallocate 事件 14/12 | 2 个 Pod 绑定（节点因并列键不同）；事件 2/0 | 步骤 2、3 | 相同（可调度性）；节点不同属于并列 | T |
| 同一周期两个作业争一个机架：小作业在前，只有 r00 放得下大作业（G） | 16/16：小作业去 r01，大作业去 r00 | 相同 | 步骤 3 | 相同（装箱分把小作业引向更满的机架，不是并列） | T |
| **调度器配置里没有 gang 插件**（或 `JobReady` 由别的插件决定，例如 `extender`），每个机架只放得下 2 个 Pod 里的 1 个（H） | 绑定 1 个 Pod（`JobReady` 默认为真，部分放置被接受并提交） | 只开步骤 3：仍绑定 1 个；**再开步骤 4：0 个 Pod**，两个候选都被资源必要条件跳过 | 步骤 4 | **回退**（R1），设计没有写 | T |
| required PodGroup 反亲和 + 硬拓扑（步骤 6 的语义变更） | 只在每个剩余的域里分别试 | 较粗的域仍是合法容器，只用未被排除的节点 | 步骤 6 | 有意（任务说明已标为语义变更）。tier 最低的一层候选集与 main 相同；更粗的层候选是 main 的超集，排序后逐个验证，main 能调度的不会因此调度不了。同层分数更高但被部分排除的域会排在完全干净的域前面，落位可能与 main 不同 | S，本轮没有运行 |
| 提名节点（抢占之后） | 提名节点在候选域的节点列表里才先试（`nodeNameSet`） | 相同；步骤 6 打开时先过可用域再建 `nodeNameSet` | 步骤 6 | 相同 / 有意 | S |
| 提名域（gang 抢占） | 每个 Job 级候选分别判断，第一个不包含它的候选把提名作废 | 候选先后改为按分数排，被作废的时机随之改变 | 步骤 3 | 有意（§4.4 第 3 条）。被抢占腾空的域 `used` 仍包含正在释放的 Pod，装箱分通常为 0，会排到最后 | S，U |

### 2.2 API、默认值、校验

| 项 | 改前 | 改后 | 判定 | 来源 |
| --- | --- | --- | --- | --- |
| CRD、PodGroup / Job / Queue / HyperNode 字段、webhook | — | 补丁只改 `pkg/scheduler/{actions/allocate,api,framework,plugins/group-topology-affinity}`，没有碰 `staging/`、`pkg/webhooks`、`installer/` | 相同 | S（`git diff --stat`） |
| 调度器配置 | — | allocate 动作多了三个可选参数 `hyperNodeRankThenVerify`、`hyperNodeFitBound`、`deterministicTies`，默认 false；其余开关目前只有环境变量 | 新增，默认不生效 | S |
| 插件接口 | — | `api.HyperNodeGradientResult` 多一个 `Scope bool`，零值等于现行；第三方 gradient 插件不需要改 | 相同 | S |

### 2.3 状态、条件消息、事件

| 场景 | 改前 main | 改后 | 开关 | 判定 | 来源 |
| --- | --- | --- | --- | --- | --- |
| 候选全部被资源必要条件跳过（B2） | `Pending: 1 Schedulable, 1 Unschedulable. … Node: jb-p01: In hyperNode z0-r01: 0/2 nodes are unavailable: 2 Insufficient cpu.` | `Pending: 2 Unschedulable. … Node: jb-p00: resources fit at most 1 of 2 required pods` | 步骤 4 | 部分有意：`Schedulable`→`Unschedulable` 设计写了（§8 步骤 4）。**没写的**：消息里不再有域名（`In hyperNode …`）、不再有缺的是哪种资源（`Insufficient cpu`）、挂消息的 Pod 从"第一个放不下的"变成"队首的"（R3） | T |
| 扩容时原域已满（E3） | `Node: je2t1-p00: In hyperNode z0-r00: 0/2 nodes are unavailable: 2 Insufficient cpu.` | `Node: je2t1-p00: resources fit at most 0 of 1 required pods` | 步骤 4 | 同上 | T |
| 一个候选被跳过、另一个验证失败（B） | 显示最后一个试放的候选的节点级原因 | 显示验证失败的那个候选的原因；被跳过的候选没有痕迹 | 步骤 4 | 文本相同（这个场景里恰好是同一个候选）。被跳过候选的原因只在内存里的 `DecisionTrace`，用户看不到 | T |
| 只开步骤 3，作业调度不了 | — | 每个候选都试过，文本与 main 相同 | 步骤 3 | 相同 | T（B、E、F） |
| 决策记录写进 PodGroup 条件消息 | 没有 | 设计 §4.6；原型没有实现输出，只有内存里的记录 | 步骤 5 | 有意，格式待批准；本轮无法验证文本 | U |
| K8s Event | — | `allocate` 里没有新增或删除事件调用；`Unschedulable` 事件的正文取自同一份 fit error，所以随上面的文本一起变 | 步骤 4 | 同上 | S |
| 插件收到的 Allocate / Deallocate 回调（E1、F 弹性、H） | 6/4、14/12、5/4 | 2/0、2/0、1/0 | 步骤 3 | 有意（G5） | T |

### 2.4 指标、日志、性能

| 项 | 改前 main | 改后 | 判定 | 来源 |
| --- | --- | --- | --- | --- |
| `e2e_job_scheduling_duration` / `…_last_time`（在每次试放的 `stmt.Allocate` 之后写） | 每个候选一次，加重放一次 | 只有胜者和排在它前面的失败候选 | 有意（§8 步骤 3"试放写入的指标计数下降"）。最终值相同，写入次数少 | S |
| 日志 `Try to allocate resource for job in hyperNode` 等 | 每个候选一行 | 只有试过的候选 | 有意 | S |
| 成功路径的任务试放次数 | A：4.0；D：6.0 / 5.0；E2：4 | A：2.0；D：2.5 / 4.5；E2：3（步骤 3）、2（加步骤 4） | 改善 | T |
| 失败路径的任务试放次数 | B：4；F 严格：6 | 只开步骤 3：相同；加步骤 4：B：2，F：6 | 相同或改善 | T |
| **失败路径上的 `HyperNodeOrderFn` 调用** | 0（没有候选成功就不打分） | 每个候选一次：B：4；F 严格：6；E1b、E3：2（这两个场景里后续一次试放都没有发生） | **变差**（R5）：main 在调度不了的作业上不打分，改后每个周期、每一层都先给全部候选打分。设计 §10.2"失败路径的成本"只说了试放次数 | T |

### 2.5 跨周期、上线与回滚、升级

| 项 | 改前 main | 改后 | 判定 | 来源 |
| --- | --- | --- | --- | --- |
| 并列的选法 | 每个周期重新随机 | 固定；设计要求按"作业连续调度失败的周期数"换一种顺序 | 有意。"调度失败"是否包含"分配成功但绑定失败""只 Pipelined 没有 Ready"，设计没有定义（R4） | S；原型的轮次是全局变量，按作业的轮次没有原型 |
| 不可调度作业缓存（`UnschedulableJobCache`，Alpha，默认关） | 每个试放失败的候选都留下带节点键的拒绝记录 | 被资源必要条件跳过的候选不留记录 | **回退**（R2），仅在该 feature gate 打开时 | T（记录内容）+ S（唤醒） |
| 开关的生效时机 | — | 三个动作参数每个周期在 `parseArguments` 里重读；其余是进程启动时读环境变量 | 原型限制；§8.1 已要求产品化时逐周期取值 | S |
| 关掉步骤 2–5 | — | 下一个周期回到现行流程；已落位的 Pod 是现行流程也允许的落位，没有遗留状态 | 相同 | S |
| 关掉步骤 6 之后，已经按可用域跨域落位的作业再补 Pod（弹性扩容、Pod 重建） | — | 现行流程按域名求交集，被部分排除的父域不是候选；作业的 `AllocatedHyperNode` 已经是那个父域 | **未验证的风险**（R6）：这类作业的新 Pod 可能调度不了 | U |
| 升级前按现行流程落位的运行中作业 | — | 候选集合不变（步骤 2–5）或变大（步骤 6） | 相同 | S；E2、E3 覆盖了"部分运行"的两种情形 |

## 3. 发现的回退与风险

复现方式（每条都一样，只换测试名和开关）：

```bash
cd subagents/behavior-round7
./run_r7.sh up0 <label> '<TestName>'                                   # 改前：未修改的 main
./run_r7.sh up  <label> '<TestName>' VC_PROBE_RANK_THEN_VERIFY=1       # 改后：步骤 2+3
./run_r7.sh up  <label> '<TestName>' VC_PROBE_RANK_THEN_VERIFY=1 VC_PROBE_FIT_BOUND=1   # 改后：步骤 2+3+4
```

脚本把 `probes/common/*_test.go` 和本轮的探测拷进 worktree，跑完删掉拷入的文件。

### R1 回退：没有 gang 插件（或 `JobReady` 不由 gang 决定）时，资源必要条件会跳过 main 能放的候选

- **复现**：`TestR7HNoGangPlugin`。tiers 只有 `predicates`、`network-topology-aware` 和计数插件。1 个 zone、2 个机架、每机架 2 个 8 核节点，每个机架各有一个节点被占掉 4 核。作业：硬拓扑 tier 1，2 个 6 核 Pod，minAvailable 2。每个机架只放得下 1 个 Pod。
- **观察**：

| 配置 | 结果 |
| --- | --- |
| 改前 main | `jh-p00=Binding@z0-r00-n0`，`jh-p01=Pending`。1 个 Pod 被绑定 |
| 改后，只开步骤 3 | `jh-p00=Binding@z0-r01-n0`，`jh-p01=Pending`。仍然 1 个 Pod（机架不同是并列） |
| 改后，步骤 3+4 | 两个 Pod 都 Pending，试放 0 次，消息 `resources fit at most 1 of 2 required pods` |

- **原因**：`fitUpperBound` 把"需要的任务数"写死为 `MinAvailable − Ready − Waiting − 尽力而为`，也就是 gang 的口径。但候选是否被接受，main 问的是 `ssn.JobReady(job) || ssn.JobPipelined(job)`；没有插件注册 `JobReadyFn` 时它恒为真，部分放置会被接受并提交。main 上注册 `JobReadyFn` 的有 `gang` 和 `extender`，注册 `JobPipelinedFn` 的有 `gang`、`sla`、`tdm`，所以"gang 下限"不是唯一的口径。
- **涉及的开关**：步骤 4（资源必要条件）。步骤 3 单独打开不受影响。
- **设计是否已写明**：没有。§4.2.3 直接写"与单元达到 gang 下限还需要的任务数比较"，§5.1 的前提 4 写"只跳过试放一定失败的候选"，在这种配置下不成立。§4.6 还把"每个候选都被资源必要条件排除"当作"不存在可行放置"的证明，同样依赖这个前提。
- **严重程度**：配置少见（默认配置带 gang），但它正是任务要求找的那一类：main 调度得了，改后调度不了。
- **建议**：必要条件的"需要数"要么只在 gang 的 `JobReady`/`JobPipelined` 生效时启用，要么在这些函数不由 gang 决定时退化为 1（至少放得下一个任务）。补一个单元测试（§5）。

### R2 回退（仅 `UnschedulableJobCache` 打开时）：被资源必要条件跳过的候选不留拒绝记录，作业可能不被唤醒

- **复现**：`TestR7BRejectionRecords`、`TestR7BAllPruned`，feature gate `UnschedulableJobCache=true`，用 `allocate_test.go` 里现成的 `fakeUnschedulableCacheForAllocate` 读会话结束时交给缓存的记录。场景 B：r00 的 n0 空 8 核、n1 空 4 核（放得下 1 个 6 核 Pod，放不下 2 个）；r01 两个节点各空 8 核，其中一个带污点（必要条件通过，试放失败）。
- **观察（B）**：

| 配置 | `predicates-resource-fit` 的 hintKeys |
| --- | --- |
| 改前 main；改后只开步骤 3 | `node-growth` 和 `pod-release` 各三个：`z0-r00-n0`、`z0-r00-n1`、`z0-r01-n0`，加 `rejected-task/c1-jb-p01` |
| 改后，步骤 3+4 | 只有 `z0-r01-n0` 的两个，加 `rejected-task/c1-jb-p01`。r00 的两个节点没有了 |

- **观察（B2，两个机架都被跳过）**：main 记了四个节点的键，作业进入缓存；改后**没有任何拒绝记录**，作业不进缓存，每个周期重新评估。
- **后果（读码）**：缓存按 hintKey 建索引（`cache.go` 的 `Record`，`index.go` 的 `candidateRecordsForIndexSnapshots`）：有 hintKeys 的作业只会被键匹配的事件唤醒。场景 B 里，r00-n1 上的占位 Pod 结束后 r00 就放得下这个作业，事件的键是 `pod-release/z0-r00-n1/cpu`。main 的记录里有这个键，作业被唤醒；改后的记录里没有，作业继续被跳过，直到别的事件或 `--unschedulable-job-cache-max-skip-duration`（默认 5 分钟）到期。这是"main 会马上调度、改后最多晚 5 分钟"。
- **涉及的开关**：步骤 4，并且 `UnschedulableJobCache` 打开（Alpha，默认关）。
- **设计是否已写明**：写了规则，原型没有实现，规则本身也不够具体。§4.4 末段："被资源必要条件跳过的候选写一条资源类的拒绝记录"。没有说这条记录带不带 hintKeys。按 `session_rejections.go` 的合并规则，同一个（插件，来源）下只要有一条不带键的记录，整组键就被清空，作业退化为"任何同类事件都唤醒"，这是安全的；如果实现成"带上被跳过候选的若干节点键"而漏掉节点，就会重现上面的问题。另外原型在"胜者留下被拒任务"时的做法是整层退回逐个试放（`rankedNeedsAllCandidates`），设计写的是"写一条不可缓存的标记"，两者不一致，需要定一个。
- **建议**：设计里写明被跳过的候选记 `predicates-resource-fit` 且不带 hintKeys（或带该候选全部节点的键），并把"B 的记录包含 r00 两个节点或没有键"列为验收测试；再用真实的 `unschedulable.JobCache` 加一个事件唤醒测试。

### R3 行为变差：被资源必要条件跳过时，不可调度消息丢了域名和资源名

- **复现**：`TestR7BAllPruned`、`TestR7EElasticAndScaleUp`（E3）。
- **观察**：见 §2.3 前两行。main 的消息指出域（`In hyperNode z0-r01`）、缺的资源（`Insufficient cpu`）和节点数；改后只有 `resources fit at most 1 of 2 required pods`，挂在队首的 Pod 上。原型代码里对这条原因调用了 `fitErrors.SetHyperNode(...)`，但实际输出里没有域名（原因没有追查）。从代码看，多个候选被跳过时只留最后一个的数字（每次都先 `ResetSubJobFitErr`）。
- **涉及的开关**：步骤 4。
- **设计是否已写明**：部分。§8 步骤 4 写了 `Schedulable`→`Unschedulable`；§4.2.3 写了文本"按资源最多放 k 个，需要 n 个"。没有写域名和资源名会消失。按 `Insufficient <resource>` 匹配消息的告警、看板会失效；用户也无法从消息里知道该去哪个域、腾哪种资源。
- **建议**：文本至少带域名和限制它的资源，例如 `In hyperNode z0-r01: cpu fits at most 1 of 2 required pods`；这一项归到步骤 4 的"文本"审批里。

### R4 风险：节点级并列固定之后，"分配成功但后续失败"的作业没有换节点的机制

- **复现（确定性部分）**：`TestR7CNoTopologyNodeTie`。同一个无拓扑的单 Pod 作业，24 个会话：main 落在 6 个节点上，改后 24 次都是 `z0-r00-n5`；soft 作业同样从 7–9 种落位变成 1 种。
- **风险（读码，没有测）**：main 的随机并列有一个隐含作用：Pod 被分到节点 X、但绑定失败或被 kubelet 拒绝（准入失败、设备插件报错、绑定 webhook 拒绝）后回到 Pending，下一个周期大概率换一个节点。改后同一个 Pod UID 每次都选 X，除非轮次变化。设计把轮次定义为"这个作业连续调度失败的周期数"（§4.3.8）。分配成功而绑定失败的周期，从 allocate 的角度看是成功的，按字面不算失败，轮次不变，Pod 会一直选同一个节点。A4 那样"只 Pipelined、没有 Ready"的周期算不算失败，设计也没有说。
- **涉及的开关**：步骤 2。影响所有作业，包括没有拓扑约束的。
- **设计是否已写明**：确定性本身写了（§8 步骤 2，§10.1 关于"靠并列运气"的作业）。绑定失败、kubelet 拒绝、只 Pipelined 这三种情形没有写。原型的轮次是一个全局变量，按作业的轮次没有原型（§10.2 已承认），所以这一条无法在原型上测。
- **建议**：把轮次的定义改成"这个作业（或任务）上一次被 allocate 处理后仍然没有 Bound 的连续周期数"，把绑定失败和只 Pipelined 都算进去；加多周期单元测试和一个 Kind 场景（§5）。

### R5 性能变差（失败路径）：调度不了的作业每个周期多出一轮域打分

- **复现**：B、E1b、E3、F（严格 gang）的计数器 `hyperNodeOrderCalls`。
- **观察**：main 都是 0（没有候选成功就不调用 `HyperNodeOrderFn`）；改后分别是 4、2、2、6，即每层每个候选一次。E1b 和 E3 里后面一次试放都没有发生，这些打分纯属多余。
- **原因**：排序在资源必要条件之前，并且对没有 SubGroup 的作业是逐个候选单独调用（`singleton`）。NTA 的装箱分每次调用遍历子组的全部任务，所以成本是 候选数 × 任务数，每个周期、每个调度不了的作业一次。
- **涉及的开关**：步骤 3。
- **设计是否已写明**：没有。§10.2"失败路径的成本"只统计任务试放次数。相对一次试放，这个成本小；但 main 在这条路径上为 0，大集群（上千个机架、上千个任务的作业）上值得量一下。
- **建议**：先做资源必要条件再打分，或者把打分推迟到第一次需要比较时；基准里加一个"长期调度不了的作业"的用例。

### R6 未验证的风险：步骤 6 回滚后的混合状态

- **推断**：步骤 6 打开时，带 required PodGroup 反亲和的硬拓扑作业可以落在"被部分排除的父域"里的若干个机架上，作业的 `AllocatedHyperNode` 是那个父域。关掉步骤 6 之后，现行流程按域名求交集，这个父域不在反亲和插件给出的列表里。这个作业再补 Pod（弹性扩容、Pod 重建）时，候选可能为空。
- **状态**：没有运行；本轮没有打开 `VC_PROBE_SCOPE_UNION`。
- **设计是否已写明**：没有。§8 说每一步有独立开关，没有讨论关掉之后已有落位的处理。
- **建议**：加单元测试 `TestUsableRegionRollbackScaleUp`；如果确认，在 §8 写明步骤 6 的回滚限制。

### 不是回退、但需要知道的两点

- **A4**：只能 Pipeline 的机架分数更高时，main 和改后都选它，作业本周期不提交，尽管另一个机架能让它立刻 Ready。提前停止没有让它变差（main 同样只按分数选），也没有变好。
- **NTA 的并列加分**依赖候选集合（`HyperNodeOrderFn` 只给"装箱分并列最高"的候选加已有任务数的分）。main 的候选集合是"试放成功的"，改后是"全部候选"，所以部分运行的子组在并列时选择可能不同。设计 §4.3.4、§5.1 已写明，这里不重复计为回退。

## 4. 解决不了的场景里用户看到什么

对象是设计 §6.3、§10.2 承认不解决的场景。结论分三问：消息是否如实；会不会一直重试；每个周期浪费多少。

| 场景（设计出处） | 改后用户看到什么 | 消息是否如实 | 是否一直重试、每周期成本 | 与 main 比 | 来源 |
| --- | --- | --- | --- | --- | --- |
| 域内任务大小不一、子组先后造成的漏解，重试预算用完（§6.3"任务选节点""子组的先后"） | 原型：与 main 相同的 fit error 文本，取自正常搜索最后一次试放（`repairJob` 结束时恢复了正常搜索的 `JobFitErrors` / `NodesFitErrors`）。"搜索未完成、预算已用完"只记在内存里的 `DecisionTrace.RepairBudgetExhausted`，用户看不到 | 设计要求写"没有找到"并附搜索范围（§4.6），原型没有输出，**无法验证**。现在的文本是 `0/2 nodes are unavailable: …`，读起来像"这个域放不下"，而事实是"这个顺序放不下" | 一直重试（allocate 对调度不了的作业没有退避）。每个周期：正常搜索的全部试放 + 最多 N 次 Job 级重试 + 一轮域打分。设计的实测是失败路径比只排序多 24%–47% 的任务试放 | 每周期成本高于 main（main 没有重试）；消息与 main 一样不区分"没找到"和"不存在" | S |
| 同上，并且 `UnschedulableJobCache` 打开 | 设计：预算用完的作业写"不可缓存"标记（§4.4 末段），所以每个周期都重试，不等事件 | — | 这类作业永远享受不到缓存的跳过；N 次重试每个周期都发生。原型没有实现这个标记 | 比 main 差：main 上这种作业会被缓存并跳过 | S，U |
| 队列配额在试放中途用完（F） | `Pending: 2 Schedulable, 2 Unschedulable`，没有任何一句提到队列 | 不如实，但与 main 完全相同 | 一直重试；每个周期每个候选都试放一遍（F：6 次任务试放，改前改后相同），资源必要条件帮不上忙 | 相同 | T |
| 只能 Pipeline 的域分数更高（A4） | 作业停在 1 Allocated + 1 Pipelined，本周期不提交（探测只抓了任务状态，没有抓这个场景的消息文本） | 未验证文本；从流程看，消息不会提到"另一个机架现在就放得下" | 每个周期重复同一选择，直到占位的 Pod 真正消失；如果它卡在 Terminating，作业一直等 | 相同 | T |
| 多个作业之间的先后（§6.3 最后一行、§10.2 第二行） | 后面的作业看到的是普通的资源不足或域被排除的消息，不会说明"是同周期前面的作业占走的" | 如实但不可归因 | 与 main 相同 | 步骤 6、7 打开后才出现"前面的作业新变成可调度、后面的落空"，设计已写明 | S |
| 抢占一侧不按可用域工作（§10.2） | 受害者被驱逐，抢占者不落在那里，可能再驱逐一批 | Pod 上留着不会被使用的 `nominatedNodeName` | 现行行为 | 相同 | S（设计也只有读码） |
| 被资源必要条件全部跳过 | `resources fit at most k of n required pods` | gang 配置下如实（这是证明）；**没有 gang 插件时不如实**（R1）；缺域名和资源名（R3） | 每周期：一轮域打分 + 每个候选一次必要条件计算，不试放 | 成本低于 main；信息少于 main | T |

要点：

1. "没有找到"与"不存在"的区分是设计 §4.6 的要求，但原型的用户可见文本一个字都没有改（除了资源必要条件那一句）。这条要求目前没有任何证据，必须在步骤 5 的验收里逐场景检查。
2. 并列键带轮次之后，调度不了的作业每个周期候选顺序都可能不同。如果决策记录里的名次、被重试的域写进 PodGroup 条件消息，消息每个周期都会变，带来一次状态写入。设计 §4.6 第二条约束只约束了"失败原因"那一句。**未验证。**

## 5. 建议补充的回归覆盖

### 5.1 单元测试（`pkg/scheduler/actions/allocate`，除注明外）

| 名称 | 场景 | 断言 | 对应 |
| --- | --- | --- | --- |
| `TestFitBoundWithoutGangPlugin` | H：tiers 不含 gang；每个机架放得下 1/2 个 Pod | 开关开与关，绑定的 Pod 数相同（1） | R1 |
| `TestFitBoundWithExtenderJobReady` | `JobReady` 由一个测试插件决定（接受部分放置） | 同上 | R1 |
| `TestFitBoundPrunedCandidateRejection` | B、B2，`UnschedulableJobCache=true` | 被跳过的候选在 `predicates-resource-fit` 记录里要么没有 hintKeys，要么包含该候选全部节点的 `pod-release` / `node-growth` 键；B2 里记录非空或带明确的"不可缓存"标记 | R2 |
| `TestUnschedulableCacheWakesOnReleaseInPrunedHyperNode`（`pkg/scheduler/unschedulable` 或 framework 层） | 真实的 `JobCache`；B 的记录；投递 r00-n1 上的 Pod 删除事件 | 作业被唤醒（记录被移除），不等 `maxSkipDuration` | R2 |
| `TestEarlyStopWithRejectedLeftoverTasks` | 弹性 gang，胜者留下放不下的任务，缓存打开 | 记录与逐个试放时相同（原型的 `rankedNeedsAllCandidates`），或者按设计写了不可缓存标记；二选一写进断言 | R2 |
| `TestFitBoundMessageKeepsHyperNodeAndResource` | B2、E3 | 不可调度消息包含域名和限制它的资源名；多个候选被跳过时按稳定规则选一个 | R3 |
| `TestTieRoundAdvancesWhenBindFails` | 无拓扑的单 Pod 作业；第一个周期分配到节点 X 后把任务退回 Pending | 若干个周期内选到 X 以外的节点 | R4 |
| `TestTieRoundAdvancesWhenOnlyPipelined` | A4 把分数调成并列 | 若干个周期内作业在空闲机架上 Ready | R4 |
| `TestNoTopologyJobsSpreadOverTiedNodes` | C 的变体：20 个不同的单 Pod 作业、8 个相同节点 | 没有节点拿到全部 Pod（设计 §4.3.8 已有数字，固化为断言） | 步骤 2 |
| `TestRankThenVerifyPipelinedCandidates` | A1、A2、A4 | 选中的域、每个任务的状态（Allocated / Pipelined）与逐个试放相同 | 步骤 3 |
| `TestRankThenVerifyElasticAndScaleUp` | E1、E1b、E2、E3 | 落位相同；E1 第二轮（剩余任务）不越出已选的域 | 步骤 3、4 |
| `TestRankThenVerifyQueueCapability` | F，`proportion` 和 `capacity` 各一份 | 落位相同；队列记账在会话结束时相同（胜者不重放后 `Allocate` 回调只有一次） | 步骤 3 |
| `TestRankThenVerifyNodeGroupQueueFilter` | `nodegroup` 的队列节点过滤 + 硬拓扑；排名第一的域里没有队列允许的节点 | 落位与逐个试放相同；资源必要条件不把队列不允许的节点算作可用（否则只是少剪枝，不影响正确性） | 候选 e |
| `TestRankThenVerifyInterPodAntiAffinityAndDRA` | 任务之间 required 反亲和（每节点 1 个）；带 DRA claim；设备插件资源 | 资源必要条件不误剪；选中的域相同 | 候选 f |
| `TestFailurePathHyperNodeOrderCalls` | B、E1b | 作业调度不了且没有候选通过必要条件时，`HyperNodeOrderFn` 调用数为 0，或不超过一个给定上界 | R5 |
| `TestUsableRegionRollbackScaleUp` | 步骤 6 打开时把作业放进被部分排除的父域；关掉步骤 6；再加 Pod | 明确预期（能调度，或文档写明不能） | R6 |
| `TestNominationAfterRankReordering` | gang 抢占留下的 `NominatedHyperNode`，被提名的域装箱分为 0（资源还在释放） | 提名是否被沿用与 main 相同，或差异写进设计 | 候选 i |

### 5.2 Kind 场景

| 编号 | 场景 | 通过标准 |
| --- | --- | --- |
| K-R7-1 | 调度器 ConfigMap 去掉 gang 插件，硬拓扑作业，每个机架放得下部分 Pod | 步骤 4 开关前后，Running 的 Pod 数相同 |
| K-R7-2 | `--feature-gates=UnschedulableJobCache=true`；作业因机架碎片 Pending；删除"被跳过的机架"里的一个占位 Pod | 作业在两个调度周期内 Running，而不是等 5 分钟；改前改后对比时间 |
| K-R7-3 | 无拓扑的 Deployment 逐个扩容；用准入 webhook 拒绝对某一个节点的 `pods/binding` | 被拒的 Pod 在有限个周期内落到别的节点；改前改后对比重试次数 |
| K-R7-4 | 一个机架里的 Pod 带 finalizer 卡在 Terminating，另一个机架空闲；提交硬拓扑作业；再做一份让卡住的机架装箱分更高（A4） | 记录作业多久 Running；改前改后相同 |
| K-R7-5 | 长期调度不了的作业（队列 capability 不够；域内碎片） | PodGroup 条件消息在连续 10 个周期内不变（没有状态写入抖动）；消息带域名、资源名；调度器 CPU 与改前对比 |
| K-R7-6 | 上线与回滚：作业 Pending 和 Running 时依次打开、关闭每个开关（改 ConfigMap，不重启） | 运行中的 Pod 不受影响；关掉后下一个周期恢复现行行为；步骤 6 关掉后对已跨域落位的弹性作业扩容 |
| K-R7-7 | 真实 gang 抢占产生 `nominatedNodeName` / 提名域之后的下一个周期 | 抢占者落在被腾出的域里的比例，改前改后对比 |

## 6. 结论的三类依据

### 6.1 静态分析（读码，没有运行）

1. 提前停止不会把"Ready 的候选"换成"只 Pipelined 的候选"：main 的 `allocateForJob` 对 Ready 和 Pipelined 的候选一视同仁，只按分数取最大；改后按同一个分数排好取第一个通过的。A1、A2、A4 的测试结果与此一致。
2. 资源必要条件用的是 `node.FutureIdle()`，与 `alloc.predicate` 的资源检查同一口径（空闲 + 正在释放 − 已 Pipelined），所以不会跳过 main 会 Pipeline 的域。分组是按（角色、`InitResreq`、`Resreq`）各自求上界再相加，是上界；只请求 DRA claim 的任务没有资源维度，记为全部放得下；被忽略的设备资源（`IgnoredDevicesList`）在 `resource_info.go` 构造 `Resource` 时处理，这一点只看了调用位置，没有单独测试。唯一找到的反例是"需要数"的口径（R1）。
3. 资源必要条件用的是域的全部节点，没有经过队列节点过滤（`nodegroup`）。这只会少剪枝，不会误剪。
4. main 的 `FilterGradientsByMinResource` 同样不留拒绝记录就排除候选，所以 R2 这一类缺口在 main 上对"总量不够"的候选已经存在；步骤 4 把它扩大到"总量够但有碎片"的候选，以及没有设置 `minResources` 的 PodGroup。
5. 缓存的唤醒按 hintKey 索引；默认最长跳过 5 分钟（`cmd/scheduler/app/options/options.go`）。R2 的后果由此推出。
6. 上游已有"提名节点必须在候选域的节点列表里"的检查；原型只是把可用域过滤放在它之前。步骤 6 关着时两者等价。
7. 可用域（步骤 6）：最低一层的候选与 main 相同，更宽的层是 main 的超集，逐个验证到第一个成功，所以 main 能调度的作业不会因为步骤 6 调度不了（单个作业）。同层里被部分排除的域如果分数更高，会先于干净的域被选中，落位与 main 不同；打分用的是域的全部节点，包括被排除的。
8. API、CRD、webhook、默认值没有变化；新增的只有 allocate 动作的三个可选参数。
9. `e2e_job_scheduling_duration` 等指标在每次试放时写入，改后写入次数下降，终值不变。

### 6.2 测试结果（本轮运行，日志在 `subagents/behavior-round7/logs/`）

| 测试 | 改前 main | 改后（步骤 2+3） | 改后（步骤 2+3+4） | 结论 |
| --- | --- | --- | --- | --- |
| `TestR7APipelinedVsReady` A1、A2 | Ready 24/24，试放 4.0 | Ready 24/24，试放 2.0 | 同左 | 相同 |
| `TestR7APipelinedSameJobAcrossCycles` | 6 个作业 × 8 个周期全部 Ready | 相同 | 相同 | 相同 |
| `TestR7A4PipelinedRackScoresHigher` | Ready 0/16（Allocated+Pipelined 在 r00），试放 4.0 | Ready 0/16，同一落位，试放 2.0 | 同左 | 相同 |
| `TestR7BRejectionRecords` | resource-fit 键覆盖 r00-n0、r00-n1、r01-n0 | 相同 | **只剩 r01-n0** | R2 |
| `TestR7BAllPruned` | 记录覆盖 4 个节点；试放 4 | 相同 | **没有记录**；试放 0；消息改变 | R2、R3 |
| `TestR7CNoTopologyNodeTie` | 6 个不同节点；soft 7–9 种落位 | 1 个节点；1 种落位 | 同左 | 有意，R4 |
| `TestR7DFirstRankedFailsVerification` | r01 / r02；试放 6.0 / 5.0 | 相同落位；2.5 / 4.5 | 同左 | 相同 |
| `TestR7EElasticAndScaleUp` | 见 §2.1 | 相同 | 相同落位；E3 消息改变 | 相同，R3 |
| `TestR7FQueueCapability` | 严格：调度不了，试放 6；弹性：2 个绑定 | 相同（弹性的节点不同） | 相同 | 相同 |
| `TestR7GTwoJobsOneCycle` | 16/16 小作业 r01、大作业 r00 | 相同 | 相同 | 相同 |
| `TestR7HNoGangPlugin` | 绑定 1 个 Pod | 绑定 1 个 Pod | **绑定 0 个** | R1 |

原型开关全关的对照（`logs/control-proto-off.log`）与改前一致。全部测试进程 `exit=0`；探测只记录不断言（差异由日志对比得出）。

没有发现的：在默认配置（带 gang 插件、`UnschedulableJobCache` 关闭）下，11 个场景里没有一个出现"main 能调度、改后调度不了"或落位不同（并列除外）。

### 6.3 未验证的风险

1. **步骤 6、7、8 本轮都没有运行**。可用域的回滚（R6）、重试对缓存和消息的影响、SubGroup 作业 Job 级排序的行为都只有读码或设计自己的数字。
2. **按作业的轮次没有原型**（设计 §10.2 已承认）。R4 的绑定失败、kubelet 拒绝、只 Pipelined 三种情形无法在原型上测，结论完全取决于产品实现怎么定义"失败"。
3. **用户可见文本**（步骤 5）没有实现。"没有找到"与"不存在"的区分、消息是否每个周期抖动，都没有证据。
4. **唤醒**只验证了交给缓存的记录内容，没有用真实的 `JobCache` 投递事件。
5. **没有测的约束类型**：DRA claim、设备插件（GPU 共享）、Pod 间亲和 / 反亲和、`nodegroup`、`capacity` 插件的层级队列、`tdm`、`sla`（它们注册 `JobPipelinedFn`，与 R1 同类）。
6. **节点抽样**：域内节点超过 100 个时的行为没有测（设计 §10.2 已列）。本轮场景最多 8 个节点。
7. **真实抢占之后的提名**：只有读码。被腾空的域装箱分为 0、排到最后，对"抢占者是否落回被腾出的域"的影响没有测。
8. **规模**：R5 的额外打分成本只有调用次数，没有耗时；大集群上的占比未知。
9. **没有 Kind 验证**。绑定、kubelet、API 写入、多调度周期的真实缓存都不在单元测试的会话里。
10. SubGroup 作业本轮没有构造场景（设计的 700 个随机会话覆盖了它们；SubGroup 亲和 / 反亲和不在 main 上，按任务说明排除）。

## 7. 一句话结论

默认配置下没有找到"main 能调度、改后调度不了"的场景。找到两处由资源必要条件（步骤 4）引起的回退，都在非默认配置下：没有 gang 插件时少调度（R1，设计未写）；`UnschedulableJobCache` 打开时拒绝记录不全、唤醒最多晚 5 分钟（R2，设计有规则但不具体、原型未实现）。另有一处消息信息量下降（R3）、一处跨周期风险（R4，节点级并列固定后绑定失败不换节点）、一处失败路径的额外打分（R5）、一处回滚风险（R6，未验证）。
