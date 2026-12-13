# Volcano 拓扑调度白盒评审

**结论　保留按可用节点过滤、资源上界和减少重放的方向。暂缓默认开启整套重构。** 原始跨域漏解在对端位置固定且拓扑为规则树的场景中已解决。最大的风险在两个交界处。提前评分把不可行域带进比较，会让一个原本能恢复的作业失去落位。提前过滤让旧提名更容易被沿用，在限额变化后会突破队列的节点组上限。还有一处需要在开放跨域前处理的配置风险，硬拓扑层名失效时边界可能消失。

评审对象为 [004 最终设计](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/final-design/README.md#L138) 和 [015 最终实现](../../../../pkg/scheduler/actions/allocate/allocate.go#L520) `17de98e05`，相对上游 master `2006640ed`。本次按 [原始需求与历史样例](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/testdata/DESCRIPTION.md#L22) 衡量效果。dev-1.14 的子组关系 API 仅供理解需求。主结论限于 allocate 及其调用的插件，未把其他 action、尚未实现的子组间拓扑关系或真实 GPU 设备性能算进来。

| 评审问题 | 结论 | 上线前应能回答的检验 |
| --- | --- | --- |
| 是否解决用户报告的跨域问题 | 已解决，有条件 | 排除 A，能在 B∪C 放满 4 个单 Pod 子组。有合法 Job 硬上限时仍禁止跨界 |
| 现有可调度作业会不会丢 | 已有确定反例 | 部分运行、跨子组 Pod 亲和、软偏好的组合中，旧版新增 3/3，新版全开 0/3 |
| 硬约束会不会被弱化 | 两处阻塞风险 | 旧提名不能突破更新后的 8 核上限。层名解析失败不得扩大搜索空间 |
| 搜索是否高效 | 成功路径获益大，难例成本分化 | 同时报告候选数、任务试放、失败重试、后续作业等待和 API 写量 |
| 能否解释和复现 | 可查覆盖范围，仍缺因果链 | 要能说明 A 为何输给 B、等待与回滚发生在哪次尝试、错误属于配置还是容量 |
| 是否有更好的方案 | 优先按评分条件选择快路径，失败时保留原顺序换域 | 对新样本单独验证救回和新丢失，禁止只报告净收益 |

证据分为本次原树单测与外部探针、本次独立 Kind、历史实测和代码推论。可按 [执行记录](VERIFICATION.md) 重跑。P1 在本文指阻止相关开关默认放量，P2 指影响诊断、稳定性或特定失败路径。它们是评审建议。

## 1　原始问题拆开看

### 1.1　为什么四个 Pod 原本放不下

[原例](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/testdata/DESCRIPTION.md#L60) 中，A、B、C 三个二级域各含两个一级域，每个一级域一台 8 卡节点。另一个同标签 PodGroup 已占 A。目标作业的 prefill、decode 各有两个单 Pod 子组，每个 Pod 要 6 卡，每个子组必须在一级域内。Job 自身没有“所有 Pod 必须同处一个二级域”的约束。

上游把反亲和处理为候选域的名单。包含 A 的共同祖先被删后只剩 B、C 两个搜索根。每次试放只能选一个根，单根最多放两个 Pod。报错中“两个可调度、两个不可调度”反映了一次局部试放的结果。**缺的是同时搜索 B、C 的表示能力。** 即使把 B、C 的打分、遍历顺序或重试次数改遍，单根容量仍然是 2。

[可用域过滤器](../../../../pkg/scheduler/plugins/group-topology-affinity/group_topology_affinity.go#L316) 在规则树上从可用节点中扣掉 A，保留共同祖先。在 [节点视图](../../../../pkg/scheduler/actions/allocate/node_view.go#L113) 中，候选域 H 的有效节点是 H 的叶节点与 Job 允许集合的交集，实放还要取队列允许集合并逐项检验动态约束。这样共同祖先可用 B∪C，每个子组仍在一级域完成。对已经落位的外部对端，集合在本次搜索内固定，这个变换准确表达了原规则。

| 本次白盒对照 | 可用域关 | 可用域开 | 含义 |
| --- | ---: | ---: | --- |
| 原始三域六节点结构，按等价容量建模，无 Job 硬上限 | 0/4 | 4/4，B、C 各 2 | 两组都开排序，可单独归因于可用域 |
| 同上，Job 另有合法二级硬上限 | 0/4 | 0/4 | 上限属于整个 Job，不能拼接 |
| 同上，Job 硬上限引用不存在的层名 | 0/4 | 4/4 | 配置异常，见第 2.3 节 |
| 同上，required 反亲和引用不存在的层名 | 0/4 | 0/4 | 未越界，但给用户的原因错误 |

见 [探针](testdata/diagnosis_test.go#L15) 和 [逐项结果](testdata/diagnosis.log#L9)。[015 的 Kind 记录](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/PROPOSAL_COMMIT.md#L1093) 还覆盖了多种跨域形状和双向反亲和。这里的成功依赖于所用插件和规则树。非规则拓扑会回退。若对端是本次正在选址的兄弟子组，放置一个成员就会改变下一个成员的合法集合，固定掩码无法单独表达。三个副本两两要求不同机架而只有两个机架，就是容量似乎够、关系却无解的反例。

### 1.2　效果来自哪些环节

以下沿用 [015 逐种子结果](testdata/baseline/summary.json)，分母是小模型穷举证实可行的作业，分子是一次调度漏掉的作业。两族共生成 1,200 和 1,000 个场景。原始数据按组提供，表中列名是配置简称。

| 可行样本 | 上游 | 最终全关 | 仅固定并列 | 排序及资源界等 | 再开可用域 | 再开重试 | 全开 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 混合 982 | 35 | 40 | 42 | 42 | 27 | 3 | 3 |
| 子组竞争 410 | 21 | 22 | 21 | 21 | 21 | 0 | 0 |

- 在固定并列的相邻配置之间，混合族的漏解减少主要来自扩大合法搜索范围和失败后换序。预排序的主要收益是减少试放。上游和全关随机破并列，35 与 40 的单轮差不能直接归因于重构。
- 模型内各组均未发现非法放置。全开仍有 11 个混合、3 个竞争样本比穷举可行的最窄域更宽，统计限有 Job 层级约束的场景。三个残余漏解种子为 709、836、1060。836 走普通路径，不能把三例都归给拓扑选域。
- 这组实验没有覆盖下文的动态提名、真实插件回调和所有亲和依赖。平均漏解减少与“上游每个成功的输入都仍能成功”是两个不同的验收指标，应分开报。

## 2　按上线风险排序的发现

### 2.1　P1　不可行的 C 改变了 A、B 的分数，部分运行的作业恢复失败

**性质为新增回归，单开 `hyperNodeRankVerifyEnable` 即可触发。** 这超出 [设计 §4.3.4](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/final-design/README.md#L314) 已披露的少量并列换域，也超出改变同层落点的代价。它直接反驳了 [G1 的同会话承诺](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/final-design/README.md#L144)。

[复现输入](testdata/compare_test.go#L60) 为同一 zone 下三个机架，各一台 8 核、16 GiB 节点。A、B、C 已用分别为 4、4、5 核和 4、4、5 GiB。Job 与两个子组上限都是 zone，要求 4 个成员全齐。

- X 在 A 已运行一个 1 核 1 GiB 的成员，待补一个相同规格的 leader，可放 A 或 B。A 上另有一个匹配软反亲和的 PodGroup，机架惩罚 20 分。
- Y 需要两个 2 核 2 GiB 的成员，选择器限制在 B。加上 required Pod 亲和后，Y 要与 X 的 leader 同 zone，原来运行的 X 成员没有 leader 标签。
- 可行落位很直接。X 补在 A，Y 的两个成员恰好用完 B 的 4 核。zone 约束和亲和全部满足。

[旧流程](../../../../pkg/scheduler/actions/allocate/allocate.go#L962) 先试放、只给可行机架评分。[重构路径](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L108) 提前调用同一个评分函数，得分高的先试，子组一成功就保留。[network-topology-aware](../../../../pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L390) 仅在其装箱分的**最高分并列时**给这些机架加已有成员占比。这个加分发生在与 [group-topology-affinity](../../../../pkg/scheduler/plugins/group-topology-affinity/group_topology_affinity.go#L446) 合分之前。

| X 的评分输入 | A 的网络分 + 软偏好分 | B 的网络分 + 软偏好分 | C | 第一处成功 |
| --- | ---: | ---: | --- | --- |
| 试放后只剩 A、B | 106.25 + 80 = **186.25** | 56.25 + 100 = 156.25 | 选择器拒绝 | A |
| 试放前 A、B、C | 56.25 + 80 = 136.25 | 56.25 + 100 = **156.25** | 65.625 + 100 = 165.625，随后被拒 | B |

[原始分项及落点](testdata/compare.log#L10) 中机架编号 1、0、2 对应 A、B、C。按[当前打分公式](../../../../pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L440)，请求取 X 的全部成员，含已运行者。A 的基础分为 100 × ((4+2)/8 + (4+2)/16) / 2 = 56.25。这会把本域已运行成员同时算进已用量和请求量，故分数不能解读为真实落位后的利用率。只看 A、B 时，A 得到 1/2 × 100 的额外分。加入 C 后，C 独占最高网络分，A 的 50 分消失。**即使 C 被拒绝，也没有重新给 A、B 打分。** B 随后只剩 3 核，Y 需要 4 核，整组回滚。

| [白盒结果](testdata/compare.log#L201) | 无 Y→X 依赖，新增 | 有依赖，新增 |
| --- | ---: | ---: |
| [上游](testdata/base.log#L9)、最终全关、仅确定并列 | 3/3 | 3/3 |
| 仅预排序，或预排序加确定并列 | 0/3 | 0/3 |
| 预排序加换序和记录 | 3/3 | 0/3 |
| 全开 | 3/3 | 0/3 |

无依赖时先放 Y 可以救回。有依赖时先放 Y 见不到 leader，必须保持 X 在前、改选 X 的落点。分差严格，换并列种子无效。把已有成员占比移到总分之后当第三键也不能修复此例，A 仍比 B 低 20 分。

**建议先保证等价，再谈加速。** 对部分运行且有集合依赖打分的子组，先恢复在可行集合上决定胜者的语义。未知的评分插件也保守处理。若需要重放，应先满足第 2.4 节的原子性要求。中期可用分数上下界安全早停，或在兄弟子组失败时保序改试先前子组的另一个域，见第 5 节。

### 2.2　P1　旧提名逐项检查时看到了同一份余量，扩展了队列超限触发面

**性质为上游已有缺陷，开启 `hyperNodeQueueNodeFilterEnable` 会使原本安全的输入触发。** 两个机架各有两个 8 核节点，队列只允许节点组 team，组上限 8 核。一个 gang 有两个各需 6 核的 Pod，旧提名指向 team 机架的不同节点。物理节点分别都能容纳，两个任务合计超出组上限。

[提名校验](../../../../pkg/scheduler/actions/allocate/allocate.go#L1332) 先对整批任务跑 Allocatable、PrePredicate 与 Predicate。[nodegroup](../../../../pkg/scheduler/plugins/nodegroup/nodegroup.go#L356) 用已分配量加当前请求检查限额。两次检查读到的都是 0 + 6 ≤ 8。[随后逐个应用](../../../../pkg/scheduler/actions/allocate/allocate.go#L1253) 才触发分配回调，[此处](../../../../pkg/scheduler/actions/allocate/allocate.go#L1711) 只比较节点 Idle 与 FutureIdle，第二项没有按 6 + 6 重新检查。两个节点各自成功，gang 因而被误判为就绪。

| 会话输入 | 上游 | 最终全关 | 仅队列提前过滤 | 七个动作开关 |
| --- | ---: | ---: | ---: | ---: |
| 无提名，team 排第二 | 0 | 0 | 0 | 未单测此组合 |
| 有旧提名，team 排第二 | 0 | 0 | **12 核** | **12 核** |
| 有旧提名，team 排第一 | **12 核** | **12 核** | 未测 | 未测 |

[上游日志](testdata/base.log#L21) 和 [最终日志](testdata/compare.log#L218) 的 12 核均对应 2 个 Binding。team 在第二个候选时，旧路径先碰到一个不匹配的域，顺带丢弃旧提名，普通路径逐项校验拦住第二个任务。提前过滤移除了这个域，直接使用旧提名。不能把先碰到错误域当作保护机制。

为排除“构造了不可能生成的提名”，[补充探针](testdata/plan_test.go#L17) 给真实 [BuildNominationPlanInDomain](../../../../pkg/scheduler/actions/utils/simulate.go#L40) 指定两名待让出资源的任务。上限 8 时规划失败，上限 12 时得到合法的两个不同节点提名。把后者带到新会话，移除已退出任务、把限额降到 8，结果仍为 [上游 0](testdata/plan-base.log#L10)、[全关 0、提前过滤 12、七开关 12](testdata/plan-compare.log#L10)。这里手动传递规划结果，未覆盖抢占受害者选择、缓存与 API 往返或真实绑定。

**修复方向**　提名只提供候选顺序，不能替代实时校验。在一个可撤销的 Statement 中交替做逐项校验与暂分，下一项看到前缀产生的全部状态，包括节点组、队列、设备和亲和性。任何一项失败或实际未暂分，撤销整个前缀、清掉失效提名、走普通搜索。回归需覆盖两种候选顺序、限额缩小及恢复、已有用量改变、同节点冲突、同批 Pod 互斥及回退后的事件计数。

### 2.3　P1　Job 的硬拓扑层名解析失败，扩大可用域后可能静默跨界

[准入检查](../../../../pkg/webhooks/admission/podgroups/validate/validate_podgroup.go#L140) 校验数字与名称互斥等格式。层名能否解析取决于运行时拓扑。[Session](../../../../pkg/scheduler/framework/session.go#L1079) 在解析失败时告警，保留空的数字上限。[IsHardTopologyMode](../../../../pkg/scheduler/api/job_info.go#L1452) 此时不认定为有效 hard，[网络插件](../../../../pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L319) 对尚无落点的 Job 可以返回无约束。全关在本例被旧反亲和的单根搜索挡住，扩大搜索范围后这一偶然限制消失。

**这是配置缺失、改名或暂未同步的风险。** 已验证的数字上限和有效名称均挡住了跨界。名称不存在时，用户没有给出可解析的具体边界，因此这里的风险是“硬约束无法求值仍然放行”，不能推断有效的硬约束普遍失效。反向对照是 required 反亲和的层名失效，[插件编译报错](../../../../pkg/scheduler/plugins/group-topology-affinity/group_topology_affinity.go#L193)，候选为空，PodGroup 却把它解释为无解。

**建议**　保留“未指定、有效、引用未解析”三种状态。对声明为硬约束且未解析的 Job 或 SubJob 暂停新增绑定，给出字段路径、层名与可重试原因。监视拓扑更新，名称恢复后重试，避免长时间负缓存。对已运行成员不主动驱逐。此处需要维护者明确异常配置的行为约定，覆盖启动乱序、改名、回滚和恢复，不能依靠准入时的一次检查。

### 2.4　P2　旧路径重放到一半失败，当前会话留下了未提交的占用

[RecoverOperations](../../../../pkg/scheduler/framework/statement.go#L459) 逐项执行，错误只回滚出错的那一项。[子组旧路径](../../../../pkg/scheduler/actions/allocate/allocate.go#L997) 和 [Job 旧路径](../../../../pkg/scheduler/actions/allocate/allocate.go#L723) 在错误时直接返回。用 [故障注入](testdata/plan_test.go#L97) 让两名 2 核成员里第二名在第 4 次 Allocate 回调报错，即最后一项重放失败。

- [上游](testdata/plan-base.log#L20) 和 [最终全关](testdata/plan-compare.log#L34) 均出现 4 次 Allocate、3 次 Deallocate、0 Binding、1 Allocated，节点还记着 2 核。复现了子组入口，Job 入口仅静态同类风险。证据限于该会话，未观察到持久的节点泄漏。
- 单开预排序后 2 次 Allocate、0 次 Deallocate、2 Binding，故障点被避开。说明保留胜者有价值。部分路径仍会重放，可以参照 [等待试放的错误处理](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L606)，让重放只对自己新增的操作负责，失败时按相反顺序完整撤销，包括插件状态和提名。

### 2.5　P2　固定轮次仍可得到不同排名

[固定同一会话、同一单元、轮次 0 和相同两机架](testdata/diagnosis_test.go#L56)，各有 10 核、10 GiB 和 10 单位扩展资源，请求为 1、2、3。调用生产排序函数 256 次。只计 CPU 与内存时首选次数 256∶0。启用第三维后同一轮出现 **229∶27**，原始分数为 `20` 与 `20.000000000000004`。[日志](testdata/diagnosis.log#L57) 是本次调用计数，不能按这个比例预测实际绑定。

[网络插件](../../../../pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L459) 遍历资源 map 累加浮点数。[排名比较](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L65) 先精确判断分数，舍入差使等价候选根本没有进入[并列键](../../../../pkg/scheduler/actions/allocate/tie_break.go#L105)。这是已有数值问题，限制了新开关对可复现性的承诺。建议统一资源和[插件合分](../../../../pkg/scheduler/util/scheduler_helper.go#L145)顺序，稳定处理非有限值。需要量化时预先给出精度与舍入规则，避免在排序比较器中用不具传递性的“差值小于 ε”。并列轮次跨会话推进、重启丢失轮次、大域节点抽样是另外三项复现条件。

## 3　真实集群验证与可解释性

### 3.1　独立 Kind 对照

在独立的远程主机上使用 Kubernetes v1.37.0、1 个控制面和 3 个真实 worker，每台 worker 向 API 报告 8 个扩展资源单位。固定插件与其他组件，逐次重建调度器与测试负载，记录[镜像和落位](testdata/kind5/run.log#L121)。扩展资源只模拟容量，不涉及设备分配。恢复场景预置一名运行成员，观察调度器可用后 11 秒，未演练实际故障重启，其他场景各 8 秒。以下为窗口内状态，未宣称永久 Pending。

| 场景及输入 | 上游 | 最终全关 | 仅预排序 | 全开 |
| --- | --- | --- | --- | --- |
| [部分运行恢复，含 Y→X 依赖](testdata/kind5/recovery.yaml) | [新增 3，全部 Running](testdata/kind5/base-recovery-pods.txt) | [新增 3，全部 Running](testdata/kind5/off-recovery-pods.txt) | [新增 0，3 Pending](testdata/kind5/rank-recovery-pods.txt) | [新增 0，3 Pending](testdata/kind5/all-recovery-pods.txt) |
| [跨机架，无 Job 上限](testdata/kind5/span.yaml) | 未跑 | [0/4](testdata/kind5/off-span-pods.txt) | 未跑 | [4/4，B、C 各 2](testdata/kind5/all-span-pods.txt) |
| [硬上限 rack](testdata/kind5/hard.yaml) | 未跑 | [0/4](testdata/kind5/off-hard-pods.txt) | 未跑 | [0/4](testdata/kind5/all-hard-pods.txt) |
| [硬上限 retired-rack](testdata/kind5/missing.yaml) | 未跑 | [0/4](testdata/kind5/off-missing-pods.txt) | 未跑 | [4/4，B、C 各 2](testdata/kind5/all-missing-pods.txt)，[翻译告警](testdata/kind5/all-missing.log#L52) |
| [required 规则 retired-rack](testdata/kind5/rule.yaml) | 未跑 | [0/4](testdata/kind5/off-rule-pods.txt) | 未跑 | [0/4](testdata/kind5/all-rule-pods.txt)，[规则编译错误](testdata/kind5/all-rule.log#L83) |

失效层名在提交时即不存在，未模拟运行中改名。后四行把原例缩为三个一级机架，每架一个节点，每个 Pod 申请 4/8 单位，保留“排除一域、每个余域只能放两个”的容量关系。两个版本之间的全开比对含多开关，单独归因由第 1 节的白盒对照提供。

### 3.2　沿着日志能否还原一次失败

拿恢复场景做一次实际排障。上游在 [A、B 之间打分](testdata/kind5/base-recovery.log#L484)，网络分为 125 和 75，合分后 A 以 205 胜出。全开时，在尝试了只能容纳部分成员的机架后，搜索进入共同的 zone。

1. [X 的三个候选](testdata/kind5/all-recovery.log#L429) 排序为 C 187.5、B 175、A 155。这里仅有扩展资源一维，具体分数与第 2.1 节不同，反转机制一致。
2. [C 被选择器拒绝，B 被选中，A 在这次 zone 内的搜索中未再试](testdata/kind5/all-recovery.log#L446)。随后 Y 在 B 缺资源，其他两域不匹配选择器。
3. [换序先试 Y](testdata/kind5/all-recovery.log#L492)，[B 又因 Pod 亲和失败](testdata/kind5/all-recovery.log#L505)。作业结束本轮搜索，[9 次子组搜索中 3 次 placed](testdata/kind5/all-recovery.log#L517)，实际新增绑定数为 0。
4. [PodGroup 状态](testdata/kind5/all-recovery-groups.json) 为 Unknown，1 Running、3 Pending，摘要报告一个 zone 和三个 rack 验证失败。用户可以看到资源不足和选择器限制，很难知道“让 X 先去 A 就行”。[层名失效的另一案例](testdata/kind5/all-rule-groups.json) 甚至显示 `no placement exists, no hyperNode is available`，真正原因仅在调度器日志中。

### 3.3　现有解释做到哪里

[现有开关](../../../../pkg/scheduler/actions/allocate/allocate.go#L204) 是七个 allocate 参数和一个反亲和插件参数 `antiaffinity.usable-region.enable`，均默认关闭。决策记录与带子组 Job 的预排序分别依赖预排序总开关。依赖不满足会告警并忽略。因此用户为了观察旧算法而直接开记录会拿不到记录，同时启用依赖又可能改变要观察的行为。

- **做得好的地方**　[决策表](../../../../pkg/scheduler/actions/allocate/decision_record.go#L68) 分层累计资源跳过、验证失败、选中和未评估。区分未尝试与试放失败，避免把完整候选写入状态。[五类指标](../../../../pkg/scheduler/metrics/hypernode_search.go#L50) 采用低基数标签。V(3) 成功决策最多展示 16 行，V(4) 分层表最多 256 行，适合按需诊断。
- **分数可见，原因分散**　[设计 §4.6](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/final-design/README.md#L692) 要求说明各评分项。[排序日志](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L81) 和决策表以总分为主，[插件分项](../../../../pkg/scheduler/util/scheduler_helper.go#L153) 散在 V(5)，还缺打分所用候选集合、是否触发已有任务加分、未试候选的原因与重试父子关系。V(4) 的完整排名拼接也没有沿用决策表的行数上限。
- **计数易误解**　[现有单测](../../../../pkg/scheduler/actions/allocate/decision_record_test.go#L952) 中子组没有合法机架时，候选可被记为验证失败，实际试放为 0。另一个[单测](../../../../pkg/scheduler/actions/allocate/decision_record_test.go#L1004) 中有 6 次子组 placed，Job 未成功。[搜索结束](../../../../pkg/scheduler/actions/allocate/decision_record.go#L847) 早于 [JobReady 检查与 Commit](../../../../pkg/scheduler/actions/allocate/allocate.go#L525)。可以等待释放的 Pipelined、被外层丢弃的局部选择，都不能据此计入用户的成功率。
- **“无解”的证据不足**　[摘要生成](../../../../pkg/scheduler/actions/allocate/decision_record.go#L948) 把空候选或全被上界排除写成不存在可行放置。空集合可能来自规则编译错误。[声明的 minResources 偏高](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/docs-draft/hypernode-filter-rank-verify.md#L371) 也可能在按队列可用节点重算后挡住实际能放下的任务。资源证明必须附上快照、声明值和覆盖范围，不能外推到其他会话或抢占后。

**建议给两类读者不同的信息。** 条件与事件保留稳定的首要原因、失败阶段和下一步。例如缺层时写“Job 引用的硬拓扑层 retired-rack 尚未解析，暂缓新增绑定，请核对 HyperNode 层名”。恢复反例可写“本轮未找到整组方案。X 暂选 B 后，Y 在唯一合格的 B 还缺 1 个资源单位。先排 Y 又缺少 leader。已撤销试放”。只有记录证明 B 唯一可用时才写“唯一”。

诊断日志单独关联同一搜索、父候选和轮次，按初试、换序、回放分开记录。每次写出过滤前后节点数、抽样数、插件原分与权重、加分条件、并列键、选中或未试原因、回滚与等待，最后关联提交和绑定结果。对 Job、SubJob 和 Pod 分别计量。指标保留低基数，明细截断并给出省略数。先让观测能独立于算法开关生效，验证仅加观测时的落位、回调和写入量。

## 4　算法合理性与成本

### 4.1　逐层贪心的正确范围

[设计 §5.1](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/final-design/README.md#L1103) 的交换论证在单层、单次选择内成立。设候选为 C，按同一状态逐个试放能成功的集合为 F。如果任意两名可行候选在 C 和 F 中的**相对顺序**相同，试放失败能完整恢复状态，成功定义、节点采样与并列规则一致，剪枝不漏可行候选，则按 C 的顺序找到的第一个成功者必为 F 的第一名。否则 F 中还有更靠前的成功者，应已被访问。分数完全不依赖同批候选是充分条件，实际只需相对次序不变。

这段论证没有证明以下三件事。

1. **内层可行会导出整个 gang 可行。** 先给 X 的局部最优可能占掉 Y 的唯一节点。第 2.1 节同时违反了排序不变条件，也展示了跨子组的后果。
2. **两套 Job 评分优化同一个目标。** [带子组的 Job 预排序](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L273) 按 UID 稳定遍历待处理子组，在同一初始状态把整个候选父域逐个交给各子组打分后相加。各组独立看到同一批稀缺资源，实际试放中后面的组看到的是剩余资源。旧版按试放选中的子域累计分数。二者可能偏好不同层内落点。高权重无法修复输入粒度。尤其是 [preferred 反亲和](../../../../pkg/scheduler/plugins/group-topology-affinity/group_topology_affinity.go#L446) 只看候选自身或指定层祖先，粗域没有唯一的细层祖先时，无法区分最终是否使用了应避开的子域。
3. **越窄越好与尽早运行能同时保证。** [同层验证](../../../../pkg/scheduler/actions/allocate/rank_verify.go#L393) 对带子组且开启 Job 预排序的任务优先 Ready，遇到等待会先看同层其他候选，必要时重试或重放等待方案。普通路径可以在 Pipelined 时停止。正常搜索所有层均失败才进入[换序](../../../../pkg/scheduler/actions/allocate/order_retry.go#L663)，所以宽层先成功会错过窄层换序解，窄层先等待也可能挡住宽层立即运行的机会。应由产品明确层级、就绪、偏好、吞吐的优先级。

软拓扑也要纳入回归。[Session](../../../../pkg/scheduler/framework/session.go#L1101) 把 Job 的软限制折算为以根层为上限的搜索，子组软限制受 Job 的有效上限约束。只检查入口处的 hard 字段会低估影响范围。

### 4.2　资源上界值得保留，不能当作成功判据

[容量计算](../../../../pkg/scheduler/actions/allocate/fit_bound.go#L327) 以每种规格 i 单独占用全部节点为假设。对一个节点和一个资源，首次接纳要满足 InitResreq，之后按 Resreq 递减，使用 FutureIdle。所有资源维度取最小，得到该节点对规格 i 能容纳的份数上界 c(n,i)。设待放数为 d(i)，全域上界为

> U = Σᵢ min(d(i), Σₙ c(n,i))

任一实际放置的每种规格数量都不超过其单独占用的上界，故合计也不超过 U。不同规格重复使用了同一份容量，只会放宽估计。例如单节点剩 6 核，需求为 4 核和 3 核各一个，U 可为 2，实际只能放 1。[就绪和等待的门槛](../../../../pkg/scheduler/framework/session_plugins.go#L518) 取能覆盖两条成功路径的保守下界 L，仅当 U < L 才能跳过。

成立前提是需求和释放记账一致、实际验证节点范围不大于计数范围、插件给出的必要下界可信。[根域例外](../../../../pkg/scheduler/actions/allocate/fit_bound.go#L89)、[门控任务与超过 16 种规格](../../../../pkg/scheduler/actions/allocate/fit_bound.go#L280)、过大整数维度的保守降级有必要。异构、DRA、PVC、选择器和 Pod 间约束仍须实放。由于跳过时没有逐节点谓词失败记录，须验证资源释放、队列变化和拓扑修复能唤醒不可调度缓存。

### 4.3　重试有结构上限，失败尾延迟仍是风险

[同类前移规则](../../../../pkg/scheduler/actions/allocate/order_retry.go#L337) 对每一类 m 个子组按 1、2、4…前移，重复顺序、容量不足和相同节点集等由[预检](../../../../pkg/scheduler/actions/allocate/order_retry_prechecks.go#L36)与终止条件过滤。单候选额外顺序数不超过 Σᵢ(1 + ⌈log₂ mᵢ⌉)，至多为子组总数 G。每个顺序仍可能重做多个子组的节点选择和插件回调，多个候选域、多个 Job 还会累加。把这个式子当成整个调度周期的耗时界会低估最慢场景。

[015 的独立对照](testdata/baseline/measurements.txt#L183) 记录了分类后从 188 个可救回样本降到 152 个，另有只能在提前 3 个时成功的场景被 2→4 跳过。同类数量的成功性未证明单调，直接二分无法保证找回。设备插件若没有声明读取哪些标签或注解，就难以安全合并同类，GPU 场景尤其需要验证。另有 24,000 个随机会话中 26 个后续作业因先前作业保留等待方案而转 Pending，单作业收益不能代表队列整体收益。

### 4.4　性能收益主要在哪

以下均为 [015 历史基准](testdata/baseline/measurements.txt#L89)，本次没有重跑。M1 为单次计时，基线 `9723e8291` 只加测试辅助代码。右列为七个 allocate 开关，不能据此归因到反亲和可用域插件。试放数是任务尝试次数。

| 场景 | 对照 | 最终七开关 | 判断 |
| --- | ---: | ---: | --- |
| 64 机架、1,024 节点、20 个普通作业各 8 Pod | 3,184 ms / 10,208 次 | 70.5 ms / 160 次 | 高分域容易成功时省掉绝大多数谓词和回放 |
| 64 机架，资源碎片导致失败 | 98.0 ms / 1,280 次 | 29.2 ms / 0 次 | 资源界能识别逐节点装不下 |
| 64 机架，选择器始终不匹配 | 98.9 ms / 1,280 次 | 104.3 ms / 1,280 次 | 资源界看不到标签限制，仍遍历 |
| 64 机架，角色各异，缺一个合格机架 | 同提交全关 337 ms / 8,000 次 | 1,066 ms / 16,105 次 | 重试在稀缺条件下会扩大工作量 |

末行在[预排序、资源界和子组 Job 排序组合](testdata/baseline/rank-fit-sg.txt#L31)下约 32.1 ms / 504 次，[只开换序](testdata/baseline/retry.txt#L31)约 11.4 秒 / 256,000 次。要同时看[全关](testdata/baseline/off.txt#L31)和[完整组合](testdata/baseline/all-record.txt#L31)，不能把多个开关的差当成某个开关的独立收益。

[Kind + 1,024 个 KWOK 节点](testdata/baseline/measurements.txt#L109) 的普通成功负载每轮 800 Pod，三轮中位 P99 从 32.42 秒降到 2.04 秒，口径截至发出绑定请求。全关与上游交叉顺序复核的吞吐中位差为 −1.53%，样本不足以承诺生产零开销。[历史 PVC 与 ResourceClaim 证据](testdata/baseline/measurements.txt#L40) 也支持减少重放，前者有 Kind，后者主要为单测。

每层 H 个候选仍要为评分准备数据、排序约 O(H log H)。带子组的 Job 最多对 H × G 个组合调用评分，节点视图收窄时还有汇总开销。[网络插件事件回调](../../../../pkg/scheduler/plugins/network-topology-aware/network_topology_aware.go#L358) 当前每次分配和撤销都遍历所有 HyperNode。建议对规则树建立按节点反查祖先域的索引，把单次更新缩到祖先数量，优先测大树、共享节点、拓扑变更与回滚。在不改变算法选择的情况下，这可能是较低风险的另一条性能优化路径，尚未实测。

## 5　可替代方案与取舍

### 5.1　推荐保留主体流程，把早停变成有前提的优化

| 场景 | 推荐做法 | 代价与可验证性 |
| --- | --- | --- |
| 同一快照、评分与候选集合无关、状态可恢复 | 按当前方案预排序，保留通过验证的胜者 | 最接近已有成功路径成本。增加删除无关候选后相对次序不变的测试 |
| 评分依赖同批候选，但能给出严格上界 | 先尝试潜力大的候选，只有证明剩余候选无法翻盘才停止 | 最坏仍试完整层。与在可行集上评分逐样本对照 |
| 插件未知、有不可撤销副作用或语义不明 | 禁止推断等价。使用兼容评选，先补原子回滚，状态无法恢复时终止本次尝试并显式报错 | 兼容路径较贵，避免把插件错误当成候选不可行 |
| 当前顺序失败，依赖禁止换序 | 固定依赖顺序，回到占用瓶颈的先前子组，试其下一个可用域 | 能覆盖第 2.1 节，增加一次完整验证和状态恢复成本 |
| 可证明作业需要的稀缺域数量不足 | 提前做必要条件检查，解释缺哪些资源或域 | 可省掉一整轮换序，需要严格限定适用的任务形态 |

具体到第 2.1 节，设基础合分为 b，已有成员可能贡献的最大额外分为 a。若其余插件均稳定，给每个候选保留区间 [b, b+a]。已验证最优者的下界必须胜过所有未淘汰对手的上界，含先前已验证的对手，平分时按相同并列规则。否则继续验证，最终按真实可行集重算。C 被拒后，B 的 156.25 小于 A 的上界 186.25，**此时不可提前选 B**。分别检验 A、B 后恢复旧选择。该办法需满足第 4.1 节的快照、恢复、成功类别约束，不能自动用于新的父域代理分。上界无法证明时宁可退回全评选。

更短期的实现顺序是先把集合依赖的评分排除在早停路径外，再优化其成本。改善基础评分时可分别评价待放需求、已有局部性、实际使用了哪些偏好域。已有分值、权重或优先级如要改变，需先确定用户接受的新旧行为。

### 5.2　换序之外，优先补一次真正不同的选择

对 X→Y 这类作业，记下失败任务的可用节点以及它们被哪些暂分占用。Y 的唯一选择 B 被 X 占用时，保留 X 先于 Y 的依赖，改试 X→A，再按原顺序完整验证。对于只有等待资源的路径，要区分可立即提交与暂留。只在普通路径失败后启用修复，保留原始成功落位。用每个冲突子组和备选域最多尝试一次的规则去重，先限制为单步回退，避免多层分支相乘。若调度周期被中断，结果应记为“尚未搜完”，不可写成已证明无解。

有更强约束模型时可考虑匹配或流算法。例如每个子组刚好占用一个等价槽位、候选域固定、容量间互不重叠、依赖与谓词不随暂分改变时，二分图容量匹配可完整解决竞争。放松到多个资源维度、同节点设备组合、多个 Pod 同域、跨组亲和和 PVC 后，直接把总资源当作可分割流会给出不可执行的方案。此时只用匹配做保守剪枝或生成候选，最终仍交插件验证。小型精确求解适合做测试参照，暂不建议在线替换整套调度器。

### 5.3　实测一个看似更简单的替代方案

是否可以统一让大 Pod 先排？[此次实验](testdata/order_test.go#L25) 复用 015 的生成器、穷举判定和真实 allocate，全开配置。筛选单 Job、无显式子组、2–5 个同角色且 CPU 需求有差异的 Pod，按硬拓扑或反亲和筛出走域搜索的作业。通过测试对象的合成时间戳触发 [CompareTask](../../../../pkg/controllers/job/helpers/helpers.go#L56) 的顺序分支，不修改线上对象。每一对使用两个全新会话，确认穷举输入相同，检查成功放置的完整性与模型合法性。

| 种子 | 拓扑样本 | 穷举可行 | 默认漏解 | 大 Pod 优先漏解 | 救回 | 新丢失 | 两者都漏 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| 1–1,200，原数据 | 83 | 78 | 2 | 0 | 2 | 0 | 0 |
| 1,201–6,000，同一生成器的新种子 | 371 | 348 | 8 | 13 | 3 | 8 | 5 |

[原样本核对](testdata/alignment.json) 中进入顺序实验的 149 条记录在原顺序下与历史全开的落位和最小层级完全一致，再筛出异构且走拓扑路径者。[新种子结果](testdata/distinct-order-summary.json) 中，默认顺序能成功而降序失败的有 8 个，两种都成功但落点变化的有 127 个，其中 9 个更宽、5 个更窄。只看历史种子很容易误判降序更好。

**建议用失败后的第二种顺序做小范围验证。** 两次独立运行的结果取并集，新样本漏解从 8/348 降为 5/348。按失败才尝试，需要对 371 个输入中的 31 个追加尝试，包含实际上不可行的 23 个。这个数是离线机会估计，尚未验证同一会话能否完整回滚、额外耗时、优先级插件或真实集群效果。只应在不破坏优先级、依赖和用户指定顺序的同级任务中探索。此办法针对组内异构任务，不能替代第 2.1 节的子组换域。

### 5.4　社区参照

- [Volcano v1.11 网络拓扑说明](https://volcano.sh/docs/v1.11.0/keyfeatures/networktopologyaware/) 区分 hard 边界与 soft 偏好。本文据此把“硬规则解析异常”与“软偏好没选到”分级。早期版本的说明不能替代本分支的子组实现。
- [Kubernetes v1.36 PodGroup 的 alpha 放置算法](https://v1-36.docs.kubernetes.io/docs/concepts/scheduling-eviction/podgroup-scheduling/#placement-scheduling-algorithm) 先生成候选、逐一验证，再给可行候选评分，也承认异构任务受顺序限制。它还区分约束下无法调度和调度器内部错误。可借用这一比较基准与失败分类，完整试放的代价仍须由 Volcano 自己评估。
- [Kueue v0.21 TAS](https://kueue.sigs.k8s.io/v0.21/docs/tasks/run/topology_aware_scheduling/#4-optional-monitor-the-topology-assignment) 在 Workload 的 `status.admission.podSetAssignments[].topologyAssignment` 暴露分域数量。Volcano 可以借鉴按域展示计划和数量的做法，同时分列实际的 Pod 绑定。准入决策与最终绑定处在不同阶段。

这些资料提供接口与行为参照，不能替代本次真实插件和可调度性对照。未找到能直接证明本方案在集合相关评分、可变插件状态和跨子组依赖同时存在时仍可安全早停的依据。

## 6　建议的上线顺序与验收

1. **先修硬约束和事务。** 优先逐项兑现提名、阻断未解析的硬层名、补齐重放失败撤销。用正常路径、旧提名、限额变化、亲和、PVC、DRA 逐项比较。失败转入下一候选前，节点、Job 和插件的可变状态应恢复，暂分与撤销数量应相符。
2. **把可解释性从搜索策略中拆开。** 同一快照上记录开关单独开启，绑定、等待和回调不变。回放第 3 节必须能只靠一次关联记录解释失败。用户可从条件直接分辨配置错误、容量不足、尝试未找到与等待。
3. **单独开放低风险优化。** 在硬层名修好后对规则树试用可用域。资源上界做开关差分，覆盖 gate、不同 Init 容量、大数、异构需求、等待与释放唤醒。队列提前过滤必须先通过旧提名、声明高于实际需求和缓存三类对照。
4. **最后逐类开放排序、父域评分、重试。** 将第 2.1 节列为硬性回归样例，给原场景加上无依赖、交换机架名称、同层同分、不同插件权重和节点抽样对照。逐样本报告旧成功新失败、即时绑定转为等待、使用更宽域和后续作业受阻。把合法性与性能分别验收。
5. **灰度和回滚一起演练。** 重点看每个调度周期 P95/P99、被阻作业、重复试放、缓存唤醒、Pod 与 PodGroup 状态写入。历史中五 Pod 持续 Pending 的场景 [20 轮 Pod 写入从 0 到 56–64](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/PROPOSAL_COMMIT.md#L1140)，另一个决策摘要场景 [21 轮 PodGroup 写入从 0 到 13](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/PROPOSAL_COMMIT.md#L1280)。应合并重复原因并限频。历史 [关闭可用域后的恢复演练](https://github.com/VanderChen/volcano/blob/917a7015b97c786eb94ef81d108c4e837665f8b1/docs/archive/topology-filter-rank-verify-impl/sources/PROPOSAL_COMMIT.md#L1144) 中，跨域作业两域各丢一个 Pod 后停在 2/4，重开才补齐。关闭前须识别依赖跨域能力的存量作业，不能用“现有 Pod 未被驱逐”代替恢复能力检查。

**最终判断**　最有价值的改动是让调度器能表达正确的候选集合，以及省掉不必要的试放和重放。下一步最值得做的是建立可验证的评分与回滚条件，并让调度器能够解释一次选择对后续成员的影响。若只改评分权重或一律换序，就会漏掉这次在真实集群中出现的恢复失败。
