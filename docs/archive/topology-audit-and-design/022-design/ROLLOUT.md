# 022　接口、迁移和验收

本文把 [架构](DESIGN.md) 和 [算法](ALGORITHMS.md) 映射到 015 调用点。以下是拟议边界和实施顺序。没有修改现行 API、插件合同、测试期望或开关含义。

## 1　最小接口与依赖关系

由 framework 管理共享事实、准入、事务和结果，由 action 持有工作表和搜索，由插件提供具体规则。接口名称仅用于说明，不增加 CRD 字段。

~~~text
Session
    Resolve(JobUID, Snapshot, Policy) → Rules | PendingDependency | Error
    OpenAttempt(Rules, Action, Versions) → Attempt

Rules
    Containers(Scope, Parent, Purpose) → ordered layers
    Nodes(Scope, Domain) → All | Exact(NodeUIDs) | Unresolved
    Check(Task, Node, Prefix, Purpose) → Allow | Deny(reason, dependencies) | Error

Attempt
    Begin(parent?, purpose) → Branch
    Handoff(owned batch, expected versions) → Receipt | Stale | Busy | Error
Branch
    Mark() → Savepoint
    TryNext(Task, NodeSet, Hint) → Applied | Waiting | Rejected | Error
    RollbackTo(Savepoint) → Restored | AbortSession
    Finish() → Reject | Wait | Ready | Error
    Abort() | Adopt(parent) | HoldForSession() | Seal() → disposition

ScorePolicy
    Exact(view, successes, outcomes) → scores | Error
    Prepare(view, candidates) → optional order and bound provider
    Bounds(known, unknown) → range by candidate and class | Unknown
Search
    Select(layer, policy, attempt) → chosen plan | NoMatch | Incomplete | Error
Reporter
    Observe(attempt, branch, parent, fact) → decision log and summary
~~~

- **解析与依赖**　沿用 Session 打开时的注册过程。调度器原生硬字段必须能独立检测，不能仅由某个可选插件在被调用时才发现。规则注册需声明适用对象、依赖、可静态投影部分与目的。注册组合在加载时检查，旧外置插件可继续提供其现有回调。没有声明更强性质就不启用那项优化。
- **试放**　只有 TryNext 内部可调用实际判定与暂分，Check 结论对外不能当令牌使用。TryNext 记录每一步产生的持有物，失败先撤销本项再交给分支处理。Finish 只读核对非空进展、工作表、gang 结果及可发布子集的正向依赖。不同目的使用各自的提交条件。准入阶段要产生的 gate 请求放到独立的有所有权的列表，撤销一个失败分支不能丢掉本应独立投递的请求。
- **终结**　活动分支可退回自己的保存点。Abort 撤销到起点，Adopt 转移给父事务，HoldForSession 把等待计划交给 Session 的持有表，Seal 冻结最外层的待交接批次。Seal 后仍由本次尝试持有，直到 Handoff 返回接纳回执。拒绝或版本失效时由持有者完整撤销。未终结即退出按 Abort 处理。混合计划在交接前失败时由原分支撤销全部。成功后仅可发项和相应凭据归缓存，等待项在同一所有权转移步骤交给 Session 持有表。等待表和分支释放所需空间在发布前备好，交接后不得再执行可能丢失所有权的动作。等待表在 Session 关闭时清理，并区分外部已接纳的所有权。其他动作要续用先显式接管，检查版本和前缀，失败归还。Hold 后按所有权释放，禁止跨其他已接纳操作恢复旧值。
- **评分**　原 HyperNodeOrder 回调是完整成功集的兼容适配器。额外能力按已声明性质组合，最终比较和并列键由框架掌握。网络插件可提供原始分、两种贡献与最高档并列规则，框架复用同一合分器计算两个完整键。混合未知插件时只能通过 Exact 给出结论。最初实现可只提供 Exact 与确定分值的排序，后续再加有证明的优化。
- **状态能力**　对现有事件、Reserve、Pipeline、UnPipeline、Evict、PreBind 分别审计。区分只读、可撤销、可隔离、可重建、必须延后到交接。前两种能力不能自动推导后两种。逐项记录读取和写入的对象、分支私有状态、失败补偿者及是否需要跟随绑定批次。启用配置前列出首个不兼容回调和缺少的能力。

### 1.1　实际接入点

| 入口 | 现有代码 | 目标行为与边界 |
| --- | --- | --- |
| 会话与新旧分流 | [转换](../../../../pkg/scheduler/framework/session.go#L1074) · [初筛](../../../../pkg/scheduler/actions/allocate/allocate.go#L341) | 保留字段来源，先检查未解析项，再决定走哪条路径。未声明拓扑且无相关规则时不构造整棵搜索树 |
| 普通、拓扑与提名 | [建工作表](../../../../pkg/scheduler/actions/allocate/allocate.go#L448) · [提名优先](../../../../pkg/scheduler/actions/allocate/allocate.go#L467) · [消费](../../../../pkg/scheduler/actions/allocate/allocate.go#L1253) | 保留原优先级和队列重新入队条件。整组提名先验任务 UID 与完整性，然后逐项 TryNext。单 Pod 提名仍受当前域和额度限制。普通队列检查与节点组额度逐项读取本分支占用 |
| 回填 | [backfill](../../../../pkg/scheduler/actions/backfill/backfill.go#L66) · [筛选及取消等待](../../../../pkg/scheduler/actions/backfill/backfill.go#L164) · [Session.Allocate](../../../../pkg/scheduler/framework/session.go#L781) | DRA-only 继续交给 allocate。零请求回填也检查实际节点与门控。取消既有等待先接管再操作，失败恢复。现有直接分配回调没有消费事件错误，且就绪后扫描整个 Allocated 索引。新路径必须处理回调失败，只交接本次拥有或已明确接管的计划 |
| preempt 与 reclaim | [原跳过条件](../../../../pkg/scheduler/actions/preempt/preempt.go#L132) · [reclaim](../../../../pkg/scheduler/actions/reclaim/reclaim.go#L155) · [谓词](../../../../pkg/scheduler/framework/session.go#L680) | 不扩大原抢占适用范围。保留队列、优先级和 PreemptNever。可通过释放资源解决的拒绝只允许进入受害者模拟。实际提名、驱逐前按模拟后的占用和对应目的重新检查，绑定时再走完整准入 |
| gangpreempt 与 gangreclaim | [模拟](../../../../pkg/scheduler/actions/utils/simulate.go#L243) · [提交一](../../../../pkg/scheduler/actions/gangpreempt/gangpreempt.go#L127) · [提交二](../../../../pkg/scheduler/actions/gangreclaim/gangreclaim.go#L129) | 先合并去重本次所有受害者，按完整受害集合核对各受害作业、角色与子组，再在释放后的视图验证请求方。保留 JobPipelined 提交条件。失败撤销全部暂记驱逐与等待。对外仅发布已接纳的驱逐和带代际的提名 |
| 写回和绑定 | [Statement](../../../../pkg/scheduler/framework/statement.go#L404) · [缓存入口](../../../../pkg/scheduler/cache/cache.go#L1491) · [注册表](../../../../pkg/scheduler/cache/factory.go#L52) | 整批接纳与逐项执行分离，批次保留所需配置、插件状态和撤销职责。注册表快照只固定指针，实例不得在关闭会话时提前释放依赖 |

**成员计数的兼容边界。** [PendingBestEffortTaskNum](../../../../pkg/scheduler/api/job_info.go#L1091) 可把没有普通资源和 DRA 请求的 Pending 成员计入就绪，计数函数本身未排除 gate。[IsReady 与 IsStarving](../../../../pkg/scheduler/api/job_info.go#L1401) 口径不同。一个 Running 加一个零请求 Pending，最小成员数 2，可能同时 Ready 和 Starving。[BundleSafe](../../../../pkg/scheduler/actions/utils/bundle.go#L65) 使用的 ReadyTaskNum 又不含后者。第一阶段保留 gang 计数，明确“调度器就绪”与“每个成员已经可绑定”的差异。不能用单个 Bundle 的判断推导整个受害集合安全，也不能把保护约束擅自扩大为永不允许破坏 gang。由已批准的受害策略判断损失是否允许，缺少必要信息则暂停驱逐。改变 Pending 计数或受害者政策单独评审。

### 1.2　异步与并发的具体保护

1. **版本与并发。** 尝试记录拓扑、规则、任务放置、队列和依赖对象的版本。试放内用分支版本识别自己的修改。缓存锁内核对外部版本及读取集，按批次一次性接纳自己的增量。版本变化能证明无关才继续，不能证明则撤销重排。不可在缓存锁内执行网络 I/O、插件回调或阻塞入队。所需缓存及拓扑版本采用同一发布顺序，禁止多把锁逆序获取。
2. **提名。** [写回](../../../../pkg/scheduler/cache/cache.go#L1906) 对已分配位置有代际保护，子组提名不在相同判断内。[Pod 状态](../../../../pkg/scheduler/cache/cache.go#L1216) 则特意保留旧非空提名。计划带 PodGroup UID、SubJob 标识、Pod UID、单调计划代际与放置版本。提交、消费和过期处理均核对，同名重建和迟到结果一律重算。不覆盖外部所有者的提名，清除 Pod status 须保留自动扩缩容语义并另行批准。
3. **补偿。** [executePreBind](../../../../pkg/scheduler/cache/cache.go#L1560) 只逆序补偿此前已成功的处理器。一个处理器内部先做好 PVC、再做 DRA 失败，自己要能处理本次的半完成状态。按稳定顺序执行插件。明确区分尚未发布、已受理、执行中、结果待确认、实际已绑定、已补偿。重启后通过 API 对象与插件的可恢复记录重新核对。只有内存令牌且进程退出后无从核对的外部预留，不可宣称支持重启恢复。未决项隔离，给出超时告警和人工核对入口。
4. **短期落地。** 在缓存批次能力可用前，先完成纯试放隔离和可验证的评分。旧逐项交接接口一旦接纳第一项，就只能逐项追踪其结果，严禁对整批做盲目 Discard。需要交接前整批撤销保证的新流程在该能力就绪前仅可做只读对照。


## 2　缓存的启用条件

[JobCache 跨会话存在](../../../../pkg/scheduler/scheduler.go#L86)。[BeginSession 和 Record](../../../../pkg/scheduler/unschedulable/cache.go#L118) 已经防止部分旧事件写回，读取 [CachedRejections](../../../../pkg/scheduler/unschedulable/cache.go#L225) 主要依据 Job ID。迁移要同时保护读端、写端和已经应用到工作表的跳过标记。

| 时点 | 所需保证 |
| --- | --- |
| 配置或策略切换 | 新配置完整校验后原子发布一个调度策略版本。旧回调的索引键语义不同就重建相关索引，旧版本记录失效 |
| 读取 | 在 [applyCachedSkips](../../../../pkg/scheduler/framework/session_plugins.go#L1700) 之前完成规则解析和代际检查，核对 PodGroup UID、成员版本、拓扑、对端、队列与策略依赖。任一变化都不得沿用旧 Skip |
| 查询期间 | 对有待处理更新的依赖标脏。拓扑事件含 HyperNode 及节点选择器导致的成员变化，先建立完整可见的新视图，再发布版本、唤醒与失效通知。未同步的硬依赖暂缓，不能回到无限制节点集 |
| 写回 | 在同一同步边界内复查快照起点之后的事件和单调代际。旧会话迟到既不能覆盖新失败，也不能删除新记录。每条拒绝都要有覆盖全部相关变更的唤醒来源 |

[HyperNodeEvent](../../../../pkg/scheduler/unschedulable/hint.go#L32) 已定义。在 [SyncHyperNode](../../../../pkg/scheduler/cache/event_handlers.go#L937) 与 [事件入口](../../../../pkg/scheduler/cache/event_handlers.go#L1709) 的复核中，尚未找到重建完成之后直接向 JobCache 发出有效拓扑变化的完整链路。补齐前用 [MarkJobUncacheable](../../../../pkg/scheduler/framework/session_rejections.go#L218) 阻止相关失败入缓存，同时使旧记录失效。现有 [OnEvent](../../../../pkg/scheduler/unschedulable/cache.go#L273) 可承接通知。

首版只缓存可证明覆盖了全部相关候选且依赖完备、不会由会话内变化自行消失的拒绝。未解析、等待、错误、未穷尽、抽样遗漏、补救受限、软偏好或并列轮次变化可能翻转、临时占用及无唤醒来源的结果一律不入负缓存。拒绝追踪随分支提交，失败分支的诊断保留但不自动成为下一轮的拒绝原因。定时过期只作兜底。

## 3　可解释性的实施标准

在 [决策记录](../../../../pkg/scheduler/actions/allocate/decision_record.go#L68) 上分开采集与展示。覆盖完整评选和排序验证两种过程，记录只读，开启前后应得到同一计划和回调序列。现有 [配置依赖](../../../../pkg/scheduler/actions/allocate/allocate.go#L204) 保留到明确批准迁移。内部影子记录不要求打开预排序，不向用户状态写入影子结果。

| 读者 | 内容 | 控制成本 |
| --- | --- | --- |
| 用户 | 失败阶段、稳定首因、字段路径、责任对象及重试条件。只有确认绑定才报告绑定。共享租户下不展示其他作业身份 | 首因、阶段和恢复条件不变时合并，限频事件，详细数字不进入反复写回的 condition |
| 维护者 | Session、Job UID、尝试、父子分支、目的、策略与输入版本、层、原顺序和换序、样本与并列键、插件原分/加分/总分、界及跳过依据、失败任务、前缀占用、撤销与回执 | 内存有界，沿用 015 的行数限制和按需日志，标明截断。未调用的插件不补跑。节点名和 UID 只进受控日志 |
| 运维 | 分开统计候选试放、任务与节点检查、重建、撤销错误、接纳、等待、已绑定、待核对、补救结果、缓存绕过、状态更新和尾延迟 | 指标标签仅用动作、阶段、结果和有限原因，不放作业、节点或域名 |

[021 一轮日志](../021-review/testdata/kind5/all-recovery.log#L517) 有 9 次子组搜索，3 次局部选中，实际新增绑定 0。验收时要能沿着同一个父分支找到 [C 被拒、B 被选、A 未试](../021-review/testdata/kind5/all-recovery.log#L446)、[重试先放 Y](../021-review/testdata/kind5/all-recovery.log#L492) 和 [依赖失败](../021-review/testdata/kind5/all-recovery.log#L505)。把 3 次选中记成 3 个已绑定 Pod 属于错误。

## 4　配置、发布与回退

保留 [七个 action 参数和一个插件参数](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/docs-draft/hypernode-filter-rank-verify.md#L326) 及默认值。在内部将原配置编译成版本化策略，按整个调度器配置和插件能力校验，不给每种异常增加新布尔开关。硬约束、撤销与交接是同一条执行路径的基本条件，不能单独关掉其中一个。以下迁移分批审批，未批准的行为仍按原配置处理。

| 行为 | 015 可观察结果 | 建议的目标及审批边界 |
| --- | --- | --- |
| 层名、空集与拓扑漂移 | 某些缺失引用只告警，某些路径空切片代表不限制 | 未解析时暂停该 Job 的新增落位与受益驱逐，已有成员保留。未限制、空集、无数据分开。需批准其可用性影响 |
| 动态额度、旧提名与回填 | 可能读同一余额、部分命中后耗尽工作表，直接回填可发出其他分支的任务 | 逐项记账，完整提名无进展或不完整时撤销。只交接自己拥有的任务。保留单 Pod 偏好、提名排队和普通 gang 计数 |
| minResources | [Job 过滤](../../../../pkg/scheduler/actions/allocate/allocate.go#L611) 在没有已有落点时按 [声明总量](../../../../pkg/scheduler/actions/allocate/allocate.go#L1772) 排除域 | 队列和 enqueue 的承诺保持生效。作为搜索优化只用可证明的剩余必需量。若声明值本身就是要求，单列为硬约束。取消现有过滤可能新增落点，必须单独审批 |
| P7 可用域与队列过滤 | 允许跨域需显式打开插件参数，队列节点视图也会改变评分 | 保留原来选择的空间与计分视图。无论是否提前做队列过滤，实际落位均须满足规则。打开跨域、调整非规则树行为分开验证 |
| 排序、P6 与等待优先级 | 提前对全体打分，P6 用父域预分并在多候选时 [优先 Ready](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L430) | 新策略以真正成功集、实际子级分为准。原 P6 配置继续按旧版本解释，迁移要列出目标和 Ready 策略差异，禁止无提示重解释。采样和并列规则变化同样需批准 |
| P9、新增换域和诊断 | 换序可独立启用，诊断依赖预排序 | 保留 P9 优先。新增保序换域只在明确启用的增强策略生效。诊断独立开关语义、对外原因文案和状态变更另审 |
| gang、受害者与外部提名 | Ready、Starving、Safe 统计口径不同。旧提名可在 Pod status 保留 | 此设计不更改成员计数，不新增抢占权限。任何受害策略、状态清除或计数的旧新差异先确认，确认前不能替换已有契约 |

### 4.1　按可验证的增量交付

1. **建立参照。** 固化 021 反例、上游和 015 开关组合，落地隔离的逐层评选与无副作用轨迹，先在离线快照对照。实际插件不得双重预留。未知能力先列出兼容性缺口。
2. **统一合法性和所有权。** 先将 Resolve、逐项检查、保存点、缓存代际和批次交接接通。审核有状态插件，逐个接入各 action。在任何相关入口仍可绕过时，不允许该配置切换至新执行协议。完成错误注入和跨会话恢复后，才在独立测试集群启用。
3. **保持目标，逐项加速。** 先做确定分数的首个成功，再引入网络分桶和父层上界。每项与参照差分。可另外把 [网络事件全域遍历](../../../../pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L358) 替换为节点到全部所属域的反查索引，按拓扑代际更新，验证重叠节点、增删与撤销对称。分别报告索引构建和单次更新成本。
4. **单独验证新增成功。** 默认关闭补救，另做增量对照。按真实队列顺序评估后续作业延迟和公平性。每一步以新的配置快照在 Session 边界切换，回滚优化时先退到同协议下的完整评选，保留安全校验。缺少全量比较能力的组合应事先列好可接受的兼容配置，否则不放量。

**版本回滚演练。** 停止接收新的试放，排空或核对在途绑定与驱逐，清除不兼容的负缓存，列出需要跨域补齐的现存作业。在 [历史回滚演练](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/PROPOSAL_COMMIT.md#L1144) 中，关掉可用域后两域各损失一个成员，作业停在 2/4。回退版本必须能继续为这些作业提供合法恢复，或先完成作业再退。旧版本缺少安全修复时禁止把切换旧二进制当成无损回退。

## 5　实施验收清单

下表均是未来实现的测试计划。022 只进行了独立整数模型检查和静态复核。对改变期望行为的项目，先逐项批准旧值和新值。

| 类型 | 场景与判断 |
| --- | --- |
| 规则与原始需求 | 原三域六节点，A 被占、B 与 C 各 2，允许跨域应 4/4，单域硬上限应 0/4。分别覆盖 Job 与 SubJob 缺层、空集、数字上限、软偏好、拓扑初始未同步、运行中改名与恢复、标签漂移、已有成员和可选组 |
| 配额矩阵 | 同一受限节点组，限额 12→8，无其他额度来源，两个 6 核成员均必需。覆盖普通、完整提名、单 Pod 提示、跨父域及有权限的抢占与回收。限额 8 时 0/2，撤销后余额 8。无其他障碍、限额恢复 12 后 2/2 |
| 回填与最小资源 | 零请求回填单独覆盖合法叶、gate、回调失败和不能捎带其他分支的任务。混合作业中的 6 核任务与 DRA-only 均由 allocate 处理。分别验证声明高于实际请求但物理可放、仅域内额度不足、已有成员只补增量。对比准入与选域各自的判定 |
| 正确性差分 | 逐层依次对比候选与合法节点、非空进展、目标域、精确子分与父分、Ready/等待、工作表、Pod 落点、队列及插件状态。单一候选、只有零加分、永不夺冠的 C、同胜者不同分、未知插件、权重与浮点边界、单组内层未试、重复入队和提前 Ready 均覆盖 |
| 故障注入 | 在写前、写后、公布前、第二个事件处理器、第二次重建、内部错误、撤销本身、入队满、单批超过旧通道 5,000、永久超限、PreBind 内部 PVC 成功而 DRA 失败、部分 Bind 超时及驱逐部分失败处注入故障。另在外部预留后、缓存接纳未发出、请求已发响应丢失和部分绑定成功四个时点退出进程并重启，核对 UID、代际与后续任务容量，隔离未决项，确认无重复驱逐、绑定或资源扣还 |
| 等待与接管 | X 仅等待、Y 依赖 X 且其他成员已就绪，不能仅发 Y。覆盖单纯等待、等待先于 Ready、跨 action 接管、取消等待失败、零请求 gate、DRA-only、同名不同 UID、旧会话延迟和配置重载时仍有旧绑定器在运行。A 持有 2，B 接纳 3，验证接管失败保持 5，取消 A 和会话结束均保留 B 的 3 |
| 有限搜索 | 比对固定组序、P9、P9 后换域。覆盖早停未试的备选、资源上界提前排除后的冲突、单次移动成功、多次才可成功、优先级与门控、额外工作量不足、重复出队。分别统计救回、丢失、违规、改点和额外任务/节点调用 |
| 缓存及诊断 | HyperNode、Node 标签、对端、队列、策略、提名与成员改变后旧记录立即失效。制造事件早于写回、旧记录晚于新记录、重建失败。查阶段首因、截断、重试条件、逐项回执和重复状态写量。同快照下对比记录关闭、开启和强制截断，要求落点、搜索和回调序列完全相同 |
| 防止未来退化 | 生成小树、重叠域、不同请求及插件组合，对照完整参考评选和独立枚举。变异包括允许未解析、读旧额度、删除撤销、跳过回调错误、候选未成功先给分、漏传父级分数、丢失并列键、提前写入拒绝缓存。每一项应有能使其失败的专门用例 |

**实机与成本。** 实施后使用项目单测、lint 与代码生成检查，在独立的远程验证主机 复现原始问题并用改动后的镜像重跑 [021 Kind 输入](../021-review/testdata/kind5/recovery.yaml)，按 A/B/C 角色映射新集群的节点名，同步生成对应的 [树](../021-review/testdata/kind5/tree.yaml)、标签、初始占用和固定 nodeName，保留原始证据。补齐动态配额、改名、故障恢复、配置回滚和状态写入场景。核对镜像摘要、实际绑定、卷和声明状态、控制器日志、清理记录。扩展资源只检验容量，不能代替真实设备插件。

按全关、新协议完整评选、逐项加速、最后启用增强搜索分组。在同一输入、相同资源与会话条件下报告成功、持续失败、部分恢复三类负载的试放数、吞吐、P50/P95/P99、内存峰值、队列等待、写入与日志成本。分别报告发出绑定到确认绑定的时间。对照 [015 性能记录](../021-review/testdata/baseline/measurements.txt#L109) 和 [历史状态写量](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/PROPOSAL_COMMIT.md#L1280)，不能把旧版本的速度移植到新设计。等价路径要求未授权的丢失、违规、改点和状态泄漏均为零。增强路径单独核对新增成功的队列代价。时延与资源预算从同基线多轮测量后确定，未达到已批准的容量目标时不扩大部署。
