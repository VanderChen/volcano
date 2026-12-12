# Volcano 拓扑调度重构讲解

[下载 PowerPoint，含逐页讲稿](volcano-topology.pptx) · [在线阅读 PDF](volcano-topology.pdf) · [实验数据与测量方法](measurements.md)

四个 Pod 能放进四台空闲节点，为什么调度器交出的结果是 **0/4**？要回答这个问题，先要分清两件事。一个作业必须整体放在哪个域内？在这个域内，它究竟能用哪些节点？

这次重构让 `allocate` 分别回答这两个问题。它保留合适的候选域，用插件给出的偏好决定试放顺序，再用真实的逐任务调度流程确认结果。这样既能找回一部分原来漏掉的放置，也能省掉许多重复试放。

本讲面向熟悉 Kubernetes 的工程师。讲解对象是 [004 最终设计](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/final-design/README.md) 和个人 fork 上的 [015 实现 `17de98e05`](https://github.com/VanderChen/volcano/tree/17de98e0524ff42cb240a252e07cead54f94a116)。文中“原流程”指该实现的[上游基线 `2006640ed`](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go)。新行为需要在含这些改动的构建中按需开启。

## 讲解路线

| 时间 | 幻灯片 | 现场怎么讲 |
| --- | --- | --- |
| 0–4 分钟 | 1–3 | 先请听众在拓扑图上放四个 Pod，再解释为什么调度器只看到了两个空位。 |
| 4–12 分钟 | 4–8 | 跟着三个候选域走一次搜索。用资源碎片、等待和子组争用说明何时可以停、何时还得试。 |
| 12–18 分钟 | 9–12 | 读一条 Pending 消息，对照调度耗时、端到端延迟和漏解数。 |
| 18–20 分钟 | 13–14 | 讨论先开哪些选项、怎样观察、何时回退。第 15 页留作配置速查。 |

PowerPoint 使用 Noto Sans CJK SC 和 DejaVu Sans Mono。现场设备缺少字体时，可直接投影嵌入了字体的 PDF。

只有五分钟时，讲第 2、3、5、10、14 页即可。第 10 页的成功和失败样本要一起讲。

## 1. 四台空闲节点，为什么一个 Pod 都没启动？

一个 **HyperNode** 表示一组节点，也可以包含更小的 HyperNode。例子里从窄到宽是机架、可用区和区域。作业对应一个 PodGroup，调度器把按 SubGroup 策略划出的每个子组当作一个 SubJob。一个作业内部还可以有一层子组搜索。

```text
                         Region R                       tier 3
              ┌─────────────┼─────────────┐
            Zone A        Zone B        Zone C          tier 2
            ┌──┴──┐       ┌──┴──┐       ┌──┴──┐
            a1    a2      b1    b2      c1    c2        tier 1
            ×     ×       P1    P2      P3    P4
```

- 每个机架只有一台 8 卡节点。目标作业有四个单 Pod 子组，每个 Pod 要 6 卡，每台机器最多放一个。每个子组都受机架级硬拓扑约束。
- A 中已有匹配的 PodGroup。目标作业的 required PodGroup 反亲和要求避开整个 A。目标作业本身允许跨区。
- `minMember: 4`。只有四个 Pod 都达到 gang 的最低要求，调度器才会提交这一组分配。

**原流程为何漏解？** 反亲和按域名过滤，包含 A 的共同父域 R 也失去了候选资格。同层候选列表里的 B、C 是两次独立尝试。只试 B 最多放两个，只试 C 也最多放两个。每次失败都撤销，最终提交零个。状态中即使出现两个 `Schedulable`，也只说明试放曾找到位置。

**可用域如何修复？** 硬拓扑规定某个单元需要落在同一个域内。required 反亲和规定必须避开哪些节点。开启可用域后，调度器仍然先试较窄的候选；轮到 R 时，插件从 R 的节点中排除 A，留下 `{b1, b2, c1, c2}`。四个子组各自满足机架上限，整个作业在 R 内一次放下。这里没有拼出一个新的 HyperNode，也没有放宽子组约束。

**把条件改一条再问听众。** 如果整个作业也必须在同一个 Zone 内呢？R 超过了作业的最高允许层，B 和 C 各自只能放两个，正确答案仍为 0/4。只开启排序也找不回原例中被删掉的 R。

这张图采用[仓库里的三域用例](../../../pkg/scheduler/actions/allocate/usable_region_test.go#L126-L165)。历史 Kind 验证还覆盖了更多拓扑。在可用域开关关闭和开启时，目标负载分别为 0/4 和 4/4，开启后 A 中目标 Pod 数仍为零。这里的约束针对经 `allocate` 放置的 Pod，依赖 `backfill` 的 BestEffort Pod 不在这项隔离保证内。可用域要求拓扑是一棵规则树。若节点同时属于两条不相容的分支，插件会报错，本会话沿用按域名过滤的方式。[反亲和设计与回退条件](../group-topology-affinity.md#usable-region-of-required-podgroup-anti-affinity)

## 2. 把昂贵的试放留给有希望的候选

一次**试放**会逐个处理任务，调用谓词、节点评分、分配或等待逻辑以及插件回调。它暂时改变调度会话中的状态，可以撤销，此时还没有向 Kubernetes 提交绑定。作业有多个子组时，试放一个作业候选又会触发内部的子组搜索。

原流程对同层候选逐个试放，记下结果后撤销，最后在可行候选中择优并重放。代价包括被丢弃的节点评估、Allocate / Deallocate 回调，以及恢复胜者时对插件状态的依赖。例如，后一次试放可能改写插件为同一任务保存的卷或设备选择。保留成功试放的分配可以避免这次重放。

| 阶段 | 调度器做什么 | 交给下一步什么 |
| --- | --- | --- |
| 筛选 Filter | 插件给出按层分组的候选，框架按名称取交集。通过节点视图剔除无可用节点的域，并检查声明的 `minResources`。 | 每层值得继续考虑的候选域及其节点。 |
| 排序 Rank | 从窄到宽逐层处理。用现有 `HyperNodeOrderFn` 给同层候选打分，高分优先，并列时按配置打破平局。 | 一张试放顺序表。较宽层的高分不能压过较窄层的解。 |
| 验证 Verify | 在适用的子组试放前检查容量上界。其余候选走真实的 `allocateResourcesForTasks`，根据作业或子组就绪、等待条件作决定。 | 失败则撤销，通常直接保留胜者。当前层没有可行结果才继续放宽。 |

### 从三个机架推一遍

这次换一个没有 SubGroup 策略的作业。假设同层三个候选都通过总量筛选，插件分数固定，B 和 C 都能立即绑定。

| 同层候选 | 示例分数 | 原流程 | 排序后验证 |
| --- | ---: | --- | --- |
| 机架 A | 95 | 节点选择器不符，试放失败 | 第一个试，失败后清理 |
| 机架 B | 88 | 可行，撤销，最终选中并重放 | 第二个试，保留分配 |
| 机架 C | 72 | 可行，撤销 | 停止搜索，未试放 |

表里的分数是为了演算而设。实际的 `network-topology-aware` 插件会考虑放入任务后域的资源使用率。节点评分仍由原有插件在试放中完成。原流程只给可行候选打分。表里 A 的 95 是预评分，展示为什么高分还要验证。C 没有被试过，不能给它编一个失败原因。若提前停止使调度器缺少其余可用域的拒绝依据，本轮会避免用不完整信息缓存该作业。

**为什么可以提前停？** 假设同层得分与试放和可行集合无关，失败试放不会影响下一次选择，两边使用相同的并列顺序。按分数降序遇到的第一个可行候选，前面的都已失败，后面的排名都更低。因此它就是全试后会选中的候选。即使同层有 N 个域、胜者排第 k，仍要评估 N 个分数，但普通路径只需验证到第 k 个。全部失败时仍可能试遍 N 个域。

这个论证有边界。插件评分失败、返回 NaN 或负无穷等情形会触发该层回退。若评分依赖同批候选，例如 `network-topology-aware` 对已有 Pod 所在域的偏好，预评分时比较的集合变了，结果也可能改变。确定性并列键包含候选名、调度对象和尝试轮次。它让同一轮、同一候选集的选择可复述，跨轮次或节点抽样变化后仍可能得到不同结果。[排序与验证代码](../../../pkg/scheduler/actions/allocate/rank_verify.go)

### 节点视图为何要分两种？

[节点视图](../../../pkg/scheduler/actions/allocate/node_view.go#L31-L47) 把两个问题交给同一个对象处理。两边都尊重 `JobNodeFilterFn` 声明的作业限制。插件在一次作业搜索中按会话节点集合计算可用范围，子域沿用这份结果。

- `rankNodes` 供总量检查、容量上界和域打分使用。打开 `hyperNodeQueueNodeFilterEnable` 才会提前扣掉队列不可用的节点。
- `verifyNodes` 供逐任务试放使用，始终执行队列节点过滤。提名节点也要满足可用范围。把队列限制提前可避免一个域靠队列用不了的资源拿高分，也可能改变受限队列的落位。若 PodGroup 声明的 `minResources` 高于 Pod 实际请求，按队列可用节点重新计算总量后，原本能放下的作业可能变为 Pending。

## 3. 两种失败，需要两种处理

### 资源总量够，单机却放不下

两个必需的 Pod 各要同机 4 核，四台节点分别还可用 4、2、2、0 核。总计 8 核，通过总量检查。按节点计算可容纳的 Pod 数却只有 `⌊4/4⌋ + ⌊2/4⌋ + ⌊2/4⌋ + ⌊0/4⌋ = 1`。上界 1 小于需求 2，可以跳过这个域。

[容量上界](../../../pkg/scheduler/actions/allocate/fit_bound.go#L34-L100) 使用与资源检查一致的可用量，包括释放中的资源，扣掉已许给等待任务的部分。还必须放下几个 Pod 由就绪和等待规则决定，`gang` 可声明下界。混合规格会按各规格独享资源来估计，可能高估容量。因此上界足够仍要验证选择器、污点、卷、资源竞争等真实条件。

### 节点够，先后顺序却挡住了解

两个子组 X 和 Y 各需一个位置。X 能去 a、b，Y 只允许去 a。假设两个机架各剩一个位置，正常搜索先把 X 放在 a。

| 尝试顺序 | 机架 a | 机架 b | 结果 |
| --- | --- | --- | --- |
| X → Y | X | 空 | Y 没位置，撤销 |
| Y → X | Y | X | 两个子组都能放下 |

所有层的正常搜索都没找到可行结果时，`subJobOrderRetryEnable` 才考虑回到“已有子组放下、随后有子组被挡住”的候选。把受阻子组提前，优先考虑层上限更窄的子组。重试仍然逐任务验证。预检查会排除部分无望或重复的候选。实现还会把调度属性相同的子组视作同类，省略等价顺序，成倍增加提前的同类数量。

这是一种有界搜索。每个候选的重试顺序数上限按各类的 `1 + ⌈log₂ m⌉` 求和，m 是该类的子组数。把提前数量从 2 增至 4 就可能错过恰好要提前 3 个的方案。若相关插件未声明它读取的 Pod 元数据键，例如此版本的 `deviceshare`，每个子组会单独成类，持续 Pending 的高成本作业可能拖慢后续作业。[换序逻辑](../../../pkg/scheduler/actions/allocate/order_retry.go) · [同类判定](../../../pkg/scheduler/actions/allocate/order_retry_kinds.go)

## 4. 带子组的作业，何时能停？

`Ready` 表示已满足绑定条件。`Pipelined` 表示任务在等释放中的资源，本轮尚不能绑定。两者都可能是可保留的结果。区分下面三条路径，才能解释“为什么没有选择排名第一的域”。

| 搜索路径 | 停止条件 | 需要说明的差异 |
| --- | --- | --- |
| 普通作业、子组自身的排序验证 | 首个满足就绪或等待条件的候选 | 通常直接保留。如果只开主排序，带子组作业的外层仍会全试。 |
| 带子组作业的 Job 级排序 | 同层优先找 Ready。若只有等待方案，可按排名复试，必要时回放最早保存的等待方案。 | 原来累加各子组实际选中小域的得分。预评分改为把每个待放子组对整个候选大域的得分相加，可能换到同层另一域。 |
| 所有层失败后的换序重试 | 首个可行方案，等待也算 | 可能先占住本会话的资源，让后续作业继续 Pending。 |

因而“保留胜者”描述的是主要成功路径。等待恢复及无法可靠排序而回退的层仍可能重放。[等待恢复实现](../../../pkg/scheduler/actions/allocate/rank_verify.go#L395-L546) · [回放时修正 SubGroup 状态索引的提交](https://github.com/VanderChen/volcano/commit/17de98e0524ff42cb240a252e07cead54f94a116)

## 5. 怎样读一次调度决定？

打开主排序和决策记录后，先查看 PodGroup 的 `Unschedulable` 条件与事件。假设两个 Pod 必须同机架，三个机架各只有一个位置，第四个机架资源够但节点选择器不匹配。开启容量上界后，[配置文档](../../user-guide/how_to_configure_scheduler.md#action-arguments) 中的摘要为

```text
Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources
```

读出 **1 + 3 = 4**。一个候选进入真实试放，结合 `Node:` 后的原因检查选择器。另三个候选因资源不足跳过，检查每台节点剩多少资源以及每个 Pod 要多少。汇总中的 `skipped by resources` 也可能来自总量检查。

| 在哪里看 | 能回答什么 |
| --- | --- |
| PodGroup 的 `no placement found` | 有候选进入过试放，这一轮没有找到方案。别的顺序或节点组合仍可能成功。 |
| PodGroup 的 `no placement exists` | 没有候选进入试放，均已被过滤或资源条件排除。结论限于当次 `allocate` 看到的资源、声明的 `minResources` 和不驱逐的前提。 |
| 调度器 V(3) 的 `Selected hyperNode for job` | 显示选中域和排在前面的候选原因，最多列出 16 个。仅在有排名时显示名次。已打分且由常规搜索选中时才显示分数。V(4) 可进一步查各层候选的结论。 |
| [指标](../metrics.md) | 按 `unit` 区分作业和子组，比较 `volcano_hypernode_search_trials` 与 `volcano_hypernode_search_winner_rank` 的分布。未排序或由换序重试选中的结果没有胜者排名样本。另看 `volcano_subjob_order_retry_trials_total` 的增量。 |

作业摘要只数作业层的候选，不汇总内部子组搜索，也没有换序次数。前面等待的作业若在两轮占用了不同的节点，即便集群对象没变，后续作业的摘要也可能变动，增加 PodGroup 状态写入。

## 6. 实验回答了什么？

| 关心的问题 | 历史结果 | 解读 |
| --- | --- | --- |
| 为什么成功路径变快？ | 64 机架、1,024 节点、20 个普通作业各 8 Pod。任务试放 10,208 → 160，单次 `allocate` 3,184 → 70.5 ms。 | Go 单轮基准。先看少做的工作，再看计时。 |
| 每种失败都更快吗？ | 同规模资源碎片失败 98.0 → 29.2 ms。另一个 64 节点、角色各异且缺合格机架的作业在最终构建从全关到开启七个动作参数，337 → 1,066 ms。 | 能证明放不下时可跳过试放。选择器和子组争用常常得试了才知道。 |
| 集群里能看到吗？ | 1 个 Kind 节点加 1,024 个 KWOK 模拟节点。每轮 800 个普通 Pod，创建到绑定请求的 P99 从 32.42 降到 2.04 秒。 | 各取三轮中位数，限于这个负载。没有测模型加载时间。 |
| 还会漏解吗？ | 小规模穷举对照中，混合场景漏解 35/982 → 3/982，子组争用 21/410 → 0/410。 | 分母只取已知有解的单作业场景。混合样本仍有漏解，也有作业使用了比必要范围更宽的域。 |

[测量附录](measurements.md) 区分单次动作耗时、任务试放、候选域试放、端到端延迟和有限模型的可行性，列出各组版本、配置及反例。当前实现逐个处理作业，没有跨作业的全局优化。

## 7. 上线前先做哪几个对照？

七个动作参数和一个插件参数在该分支都默认关闭。下面是一条建议的试验顺序，按工作负载选取步骤。先保存原配置、调度器镜像和相同负载的对照结果。

1. **测普通作业。** 单独核对并列键，再开主排序。检查成功率、候选试放次数、PVC 绑定和等待中的作业。加入容量上界后再看资源碎片、Pod 的 `Unschedulable` 计数和自动扩缩容信号。
2. **按需接入子组与队列。** 先比较同层选域和能否立即绑定，再测试队列受限节点和 `minResources` 高于实际需求的作业。可用域单独验证 A 区零落位、B/C 跨区成功、作业同区硬约束仍生效。
3. **验证高成本场景。** 有足够观测预算时打开决策记录，观察状态写入。最后单独评估换序重试的收益，压入长期 Pending、角色不同、配置实际设备插件的负载，观察后续作业 P99、调度周期和重试次数。
4. **演练回退。** 按相反顺序移除参数，核对配置重载后的新会话。关掉可用域不会迁走现有 Pod。历史 Kind 案例中，两个区同时各丢一个 Pod 后，关闭后的配置只能维持 2/4，恢复开关才补齐。回退前先识别依赖跨区补位的作业。

| 配置键 | 位置 | 作用或依赖 |
| --- | --- | --- |
| `deterministicTieBreakEnable` | allocate | 域与节点并列时使用含轮次的键 |
| `hyperNodeRankVerifyEnable` | allocate | 子组和无子组策略作业的主排序 |
| `hyperNodeFitBoundEnable` | allocate | 逐节点容量上界，可独立启用 |
| `subGroupJobRankVerifyEnable` | allocate | 带子组作业的外层预排序，依赖主排序 |
| `hyperNodeQueueNodeFilterEnable` | allocate | 让筛选和打分提前看到队列限制 |
| `subJobOrderRetryEnable` | allocate | 所有层都失败后尝试调整子组顺序 |
| `hyperNodeDecisionRecordEnable` | allocate | 记录搜索决定，依赖主排序 |
| `antiaffinity.usable-region.enable` | group-topology-affinity | 按节点排除 required 反亲和命中的域 |

两个依赖主排序的选项如果缺少依赖，会被忽略并告警。以下是调度器配置的**局部片段**。在已有条目里合并相应的 `arguments`，保留其余动作、插件、顺序和权重。第一段用于观察排序，第二段单独解决开场的反亲和问题。

```yaml
configurations:
  - name: allocate
    arguments:
      hyperNodeRankVerifyEnable: true
      hyperNodeDecisionRecordEnable: true
```

```yaml
# 合并到原有 tiers 中对应的 plugins 列表
- name: group-topology-affinity
  arguments:
    antiaffinity.usable-region.enable: true
```

参数由调度器加载新配置后的会话读取。更多细节见[动作参数](../../user-guide/how_to_configure_scheduler.md#action-arguments)和[反亲和插件参数](../group-topology-affinity.md#69-scheduler-configuration)。

## 现场问答

**为什么不照搬 Kubernetes 的 Filter 和 Score？** [kube-scheduler v1.34.0 的单 Pod 流程](https://github.com/kubernetes/kubernetes/blob/v1.34.0/pkg/scheduler/schedule_one.go#L403-L431)先找能容纳这个 Pod 的节点，再给多个可行节点排序。Volcano 在这里给一整个作业或子组选域。单个 Pod 各有候选节点，仍可能争用同一台机器。因此还需要在域内逐个试放，最后判断 gang 条件。

**已有插件需要重新验证吗？** 真实试放仍调用节点谓词、节点评分和分配逻辑。调用次数和顺序会变。依赖候选集合的评分、保存试放状态的插件、基于事件次数的仪表盘都需要单独核对。全关对照中抽查的 324 个会话记录一致。这个范围之外还有回放索引修复、新增指标和导出函数 `FilterGradientsByMinResource` 的签名变化，树外调用者需要检查。

**哪些仍是后续设计？** 这版覆盖原设计步骤 1–8 和 E1（队列节点过滤）。SubGroup 之间的亲和与反亲和、让 gang 抢占和回收共用这套筛选均未纳入。子组换序无法穷举每个 Pod 在域内的节点组合，先放下的作业也可能占用后续作业唯一可用的资源。

**读代码从哪里开始？** 从 [allocate.go](../../../pkg/scheduler/actions/allocate/allocate.go) 的 `allocateForJob` 和 `allocateForSubJob` 看嵌套关系，再读[排序验证测试](../../../pkg/scheduler/actions/allocate/rank_verify_test.go)、[可用域测试](../../../pkg/scheduler/actions/allocate/usable_region_test.go)、[换序测试](../../../pkg/scheduler/actions/allocate/order_retry_test.go)和[决策记录](../../../pkg/scheduler/actions/allocate/decision_record.go)。用“候选从哪里来、按什么顺序试、留下了哪些状态”这三个问题串起来。
