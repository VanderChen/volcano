# 004 — 重新审视 Volcano 拓扑调度重构（效率 / 调度过程可解释性 / 插件兼容）

- Target project: `volcano`（scheduler：`allocate` action、`network-topology-aware`、
  `group-topology-affinity`、`framework` 的 HyperNode 扩展点）。
- Target baseline（主）：upstream `volcano-sh/volcano` `master`
  @ `d423e427c847d37271701bf44276156a97ee0346`（2026-11-11，Merge PR #6264）。
- Target baseline（交叉核对）：个人 fork `VanderChen/volcano` `dev-1.14`
  @ `7947e875600ff450318b412bb0c8c39f7020238a`（归档分支
  `archive/topology-scheduling-refactor-20261105` 的源码底座）。
- 两条基线分别取证；一条基线上的结果不代表另一条。
- 基线选择是本任务的假设（重构最终面向上游，生产底座是 dev-1.14），待用户确认。
- **第七轮由用户确认并更正（2026-11-14）：设计的 base 只有社区 main。dev-1.14 的实现不作为 base，只用来理解 SubGroup 亲和与反亲和的 API。最终方案在 `final-design/README.md`。** 上面两行是任务开始时的假设，保留作记录。

## 背景

此前的设计归档在 `volcano/docs/archive/topology-scheduling-refactor/`：

- `FINAL_DESIGN_CN.md`：共享索引 + 增量状态 + 有界联合规划（P1/P2/P3a/P3b/P3c），未实施。
- `EXPLAINABILITY_SUPPLEMENT_CN.md`（2026-11-08）：可解释性数据合同（对账、评分分解、
  确定性 tie-break、覆盖记录），未实施。

## 需求（用户原话）

> 再次重新审视volcano拓扑调度重构的任务，需要兼顾效率，调度过程可解释性，与其他plugin的兼容，
> 可以通过一些简单的调度test验证你的想法

拆解：

1. 重新审视重构任务本身（目标、范围、取舍），不是在旧方案上继续加内容。
2. 三个目标要同时成立：
   - 效率：调度周期内的试放、谓词、事件回调与状态复制的成本。
   - 调度过程可解释性：过程本身能被复述（不仅是事后补记录）。
   - 与其他 plugin 的兼容：predicates / nodeorder / binpack / gang / capacity /
     proportion / nodegroup / DRA / deviceshare 等现有扩展点继续按各自合同工作。
3. 用简单的调度测试验证想法（scheduler 单测框架 `uthelper`）。

## 本阶段范围

提案阶段：刻画现状、给出重审后的方案与验证计划、用探测测试取证。
**不修改 `volcano/` 的实现代码**；探测测试与原型补丁只保存在本任务目录的 `probes/`。
实现需用户明确批准后才开始。

## 影响组件

- `pkg/scheduler/actions/allocate/allocate.go`（`allocateForJob` / `allocateForSubJob` /
  `allocateResourcesForTasks` / `selectBestHyperNode*`）
- `pkg/scheduler/framework/session_plugins.go`（HyperNode gradient 与 order 聚合）
- `pkg/scheduler/util/scheduler_helper.go`（`PrioritizeHyperNodes`、`SelectBest*`）
- `pkg/scheduler/plugins/network-topology-aware`、`pkg/scheduler/plugins/group-topology-affinity`
- 失败信息：`pkg/scheduler/api/unschedule_info.go`、upstream `pkg/scheduler/unschedulable`

## 第二轮（2026-11-11）

### 用户反馈（原话）

> "筛选 → 排序 → 验证" 这个和我之前的构想比较一致，但是这里可能得考虑一个全局最优的trade-off，
> 避免造成本来能调度现在调度不了的问题,同时提供一些历史bug供参考思考

### 用户提供的历史缺陷（原文）

HyperNode 拓扑中有三个 tier-2 `volcano.sh/hyperinstance-group`，记作 A、B、C。每个 tier-2 下有两个
tier-1 `volcano.sh/hypernode`，每个 tier-1 对应一个 Kubernetes Node；每个 Node 有
`huawei.com/ascend-1980: 8`。

另一个已运行 PodGroup `pg-myq-2` 与目标 PodGroup 使用相同标签：

```yaml
topology.volcano.sh/group: llama-70b-prod
```

`pg-myq-2` 已位于 A。目标 PodGroup `pg-myq` 声明：

- `minMember: 4`；
- required PodGroup anti-affinity 位于 `volcano.sh/hyperinstance-group`；
- `prefill` 和 `decode` 各要求两个 SubGroup；
- 每个 SubGroup 大小为 1；
- 每个 SubGroup 使用 hard network topology，最高层级为 `volcano.sh/hypernode`；
- 每个 Pod 请求 `huawei.com/ascend-1980: 6`。

预期放置是四个单 Pod SubJob 分别使用 B、C 下的四个 tier-1 节点。每个 Pod 只需要在自己的 tier-1 内满足
hard network topology；PodGroup anti-affinity 只禁止使用 A，并不要求目标 PodGroup 整体收敛在 B 或 C
中的某一个。

实际 PodGroup 保持 `Inqueue/Pending`。状态显示两个任务可调度、两个任务不可调度，典型错误为：

```text
2/4 tasks in gang unschedulable
Pending: 2 Schedulable, 2 Unschedulable
subJob ... 0/6 hyperNodes available
```

已确认根因（用户给出）：`group-topology-affinity` 对 required PodGroup anti-affinity 做 Job 级过滤后，
A 被排除，B、C 保留，B、C 的共同父级因在 tier-2 没有唯一 ancestor 而被排除；Job gradient 中保留的是
同层候选 `[B, C]`；framework 做的是 HyperNode 名称集合交集，不会产生表示 `B ∪ C` 的对象；
`allocateForJob` 逐个处理该层的 HyperNode，一次 Job dry-run 的搜索根只能是 B 或 C，任一单根最多放置
两个 Pod。`[B, C]` 被解释为"B 或 C 两个完整 Job 容器"，而 required PodGroup anti-affinity 的正确含义是
"B、C 都是允许目标 PodGroup 使用的域"。

### 第二轮要回答的问题

1. "排序 → 验证"里的提前停止会不会让今天能调度的作业变成调度不了。
2. 现行搜索本身漏掉了哪些合法放置（以上述缺陷为起点），重构应当怎样处理，代价是什么。
3. 在"可调度、层更窄、分数更高、成本更低"之间怎样排先后，哪些地方接受贪心。

第二轮仍是提案阶段：不修改 `volcano/` 的实现代码。结果写在 `PROPOSAL_COMMIT.md` 第 15 节。

### 第二轮新增的影响组件

- `pkg/scheduler/framework/session_plugins.go`：gradient 结果的组合方式（按名字求交集）。
- `pkg/scheduler/plugins/group-topology-affinity`：required PodGroup anti-affinity 的 gradient。
- `pkg/scheduler/actions/allocate/allocate.go`：`allocateForJob` 里 SubJob 的放置顺序；dev-1.14 的候选森林。
- 上游 `pkg/scheduler/framework/hyper_node_candidate.go`：提名快速路径。
- 上游设计文档 `docs/design/group-topology-affinity.md` §6.2 对"更粗的候选"的表述。

## 第三轮（2026-11-12）

### 用户要求（原话）

> 审视完成后，请形成完整的重构方案设计，讲清楚背景，设计目标，方案，以及为什么有效，进一步的关于局部最优/全局最优与调度效率的tradeoff可以从学术论文角度寻找支撑，但是不要为此引入不可直观理解的复杂算法，当前三阶段的方案我很喜欢，但是要讲清楚具体怎么排序，依据是什么

> 完成后，将完整方案记录为本地一个issues/feature，并把方案作为一个独立分支推送远端，不需要在社区提issues或者pr

### 第三轮的交付物

1. 完整的设计文档：本目录 `DESIGN.md`。内容包括背景、设计目标、方案、为什么有效、局部最优与全局最优的取舍及文献依据、排序的每一个键和依据。
2. 设计分支：推送到 `origin`（`VanderChen/volcano`），分支名和 commit 记录在 `PROPOSAL_COMMIT.md` §13。分支只包含文档、原型补丁、探测和证据，不包含对调度器实现代码的改动。
3. 不在上游社区创建 issue、PR 或评论。

### 第三轮的约束

- 不为全局最优引入不能直观理解的算法。文献只用来说明取舍，不作为引入新算法的理由。
- 保留"筛选 → 排序 → 验证"三段流程。
- 仍是提案阶段：不修改 `volcano/` 的实现代码，任务状态保持 `IP`。过程记录在 `PROPOSAL_COMMIT.md` §16。

## 第四轮（2026-11-12）

### 用户要求（原话）

> 好的，我不知道这样的从数学角度是否能完成相关的有界证明，可以补充一个相对完整的方案，以及可以看到这是一个有实际场景的，但是我不知道是否能成为一个research级别的成果

### 第四轮要回答的问题

1. 设计里的说法能不能从数学上证明，界是多少；哪些只能在简化的模型里证明，哪些证明不了。
2. 这项工作离研究级成果有多远，差什么证据，可以怎样定位。

### 第四轮的交付物

1. `THEORY.md`：形式化模型、定理与证明、模型与真实调度器的差距、研究价值评估。
2. `theory/`：与 Volcano 代码无关的抽象模型和穷举实验。
3. `probes/theory/`：在真实调度器（上游原型）上检验定理的性质测试。
4. `evidence/round4/`：两类实验的日志。
5. `subagents/`：文献核查、证明复核、模型与代码对照三份报告。

### 第四轮的约束

- 不修改 `DESIGN.md`，不修改 `volcano/` 的实现代码，任务状态保持 `IP`。
- 本轮的材料只在本地，没有推送到远端的设计分支。是否推送由用户决定（见 `THEORY.md` §11.5 关于匿名评审的提醒）。过程记录在 `PROPOSAL_COMMIT.md` §17。

## 第五轮（2026-11-12）

### 用户要求（原话）

> 有一个场景是需要在job或者subjob间建立联系，放入这个重构架构中判断是否满足这个场景，例如podgroup反亲和，subgroup亲和/反亲和

> 另外，在设计文档中补充说明，拓扑亲和插件是如何和其他plugin通过权重联动的

### 第五轮要回答的问题

1. 把单元之间的关系约束（PodGroup 反亲和、SubGroup 亲和、SubGroup 反亲和，required 与 preferred）放进"筛选 → 排序 → 验证"的架构，判断架构能不能容纳，现有实现在哪里不符，需要补什么。
2. 在设计文档里说明拓扑亲和插件的分数怎样通过权重与其他插件的分数组合。

### 第五轮的交付物

1. `DESIGN.md` 新增 §4.7（单元之间的关系约束）和 §4.8（权重联动），以及 §1、§7–§10、参考文献和附录里与之对应的补充。
2. dev-1.14 上的第五轮原型补丁 `probes/prototype-round5-dev-1.14-7947e8756.patch`：子组级的可用域；亲和组按整组的资源总量筛选候选域；排序键"能复用就不新开"；先按没有这些机制的流程搜索、失败才放宽。开关默认关闭。评审时的初版另存为 `probes/prototype-round5-before-review-dev-1.14-7947e8756.patch`。
3. 探测：`probes/relations-dev114/`（仅 dev-1.14，需要原型）、`probes/relations-dev114-baseline/`（未修改的 dev-1.14）、`probes/relations-dev114-before-review/`（只配合初版补丁）、`probes/weights/`（两条基线）。日志在 `evidence/round5/`。
4. 子代理报告：`subagents/relations-weights-research-round5.md`、`subagents/design-check-round5.md`、`subagents/behavior-regression-analysis-round5.md`。

### 第五轮的约束

- 不修改 `volcano/` 的实现代码，任务状态保持 `IP`。
- 本轮修改了 `DESIGN.md`，因此本地的 `DESIGN.md` 与远端设计分支上的 `README.md` 不再相同。本轮没有推送。过程记录在 `PROPOSAL_COMMIT.md` §18。

## 推送（2026-11-12）

### 用户要求（原话）

> 请推送至远端

推送之前向用户确认了范围：远端 fork 是公开仓库，第四轮的 `THEORY.md` 因匿名评审的顾虑一直没有推送。用户选择"全部同步"，即第四轮和第五轮的材料都推送，远端与本地一致。

上面第四轮、第五轮两节里"没有推送"的说法是当时的状态。推送的分支、commit 和检查记录在 `PROPOSAL_COMMIT.md` §13。

## 第六轮（2026-11-14）：设计评审意见的处置

### 用户的评审意见（原话）

> 审阅了远端 design/004-topology-filter-rank-verify@703f6c836。建议保留"筛选 → 排序 → 验证"的主线，暂缓批准 dev-1.14 的关系约束和重试方案。 两遍搜索有实际收益：归档的 600 个跨域场景中，原来能调度的 317 个作业全部保留了逐 Pod 落位，另有 144 个作业获得放置。当前阻碍审批的是一个已复现的硬约束违规，以及重试预算和验收标准中的几处冲突。
>
> 1. [P1] 提名节点能绕过 required SubGroup 反亲和。 我在未打补丁的 dev-1.14 和第五轮原型上都复现了。两个机架各有一个 8 核节点，子组 A、B 各有一个 4 核 Pod，声明必须分属不同机架。无提名时，两版都正确分开；给两个 Pod 设置相同的 NominatedNodeName 后，两版都把它们放到了 z0-r00-n0。原型的第二遍搜索调用次数为 0，因为第一遍已把违规落位判为成功。这是基线已有、重构继承的问题。建议将"提名节点属于当前候选域内、且通过作业和子组两级过滤"列为步骤 6、9 的共同前置条件，并把这个反例纳入验收。
> 2. [P1] 配置"重试 4 次"无法给出每个作业每周期的实际试放上限。 §4.5 把预算定义为每作业每周期共享；第五轮原型却在两遍之间清空计数，两遍可以各用 4 次。已经试放、发现首个子组放不下的尝试还会退回计数。这个差别已反映在成本上：两遍各取 4 时，跨域族失败路径的任务试放次数是原"排序 + 重试"配置的 2.4 倍。建议明确一个两遍共享的实际重试上限，或分别暴露每遍预算和总上限，并用"两遍都失败"的作业断言真实调用次数。
> 3. [P1] 理论附件把定理 4 用到了两种不同的反亲和语义上。 定理使用固定的可用节点集合 R，适用于 HB1 中"避开另一个已运行 PodGroup 占用的域"。§10.2 写的却是"副本之间在 tier-2 上 required 反亲和"，此时每放一个副本，其他副本的可用域都会变化。一个小反例就能区分：两个 tier-2 域各有两个空节点，三个相同的单 Pod 副本按容量放得下，要求三个副本各占不同域时则无解。建议把 §10.2 的保证明确限定到 HB1 的 PodGroupAntiAffinity，对 SubGroupAntiAffinity 单独陈述保证。
> 4. [P2] 随机探测会把严格 gang 的部分落位计为成功。 RL3/RL4 以 len(placement) > 0 增加成功数。求解器证明的是该场景存在一个完整解，关系检查只遍历实际返回的 Pod。如果一个可行的四 Pod 作业只返回一个 Pod，这两层检查都可能通过。建议先断言实际结果只能是 0/N 或 N/N，再对返回的节点映射检查容量、selector、层上限和关系约束。RL2 同样应在 moved != 0 时失败，才能守住文中承诺的 preferred 落位一致性。
> 5. [P2] Kind K1 的预期必须按基线拆开。 K1 要求未修改的构建先复现 Pending，但 HB1 在上游是 0/4，在 dev-1.14 已由候选森林做到 4/4。建议上游验收 0/4 → 4/4；dev-1.14 验收改前改后均为 4/4 且都避开已占用域，新增收益用基线确实为 0/4 的 HB2 或 HB3 验收。这样同一组验证可以同时发现漏解和已有能力回退。

（评审意见里每条后面附的链接文字，如"远端设计 · 跨域对照结果""基线选点代码 · 方案对提名路径的要求"，是指向远端分支文件的引用，这里从略。）

### 用户对基线的说明（原话）

> 注意一个问题，dev-1.14并没有合入上游社区，作为需要在社区推进的修改，按照社区main来分析，dev-1.14存在的意义是main分支中还没实现subgroup的亲和和反亲和的api和行为，帮助你理解重构

据此，本任务的基线关系改为：

- **目标**：上游社区 `volcano-sh/volcano` `master`（@ `d423e427c`）。设计、分期、验收都按它来写。
- **参照**：`dev-1.14`（@ `7947e8756`）。它没有合入上游。保留它，是因为上游 main 还没有实现 SubGroup 亲和与反亲和的 API 和行为（上游 `docs/design/group-topology-affinity.md` 把它们列为提案，跟踪 issue volcano-sh/volcano#5347 的 Task 3 未完成）；dev-1.14 有一份实现，用来理解这类约束放进重构之后的行为。在 dev-1.14 上得到的结果不作为社区验收的依据。

本文件开头"基线选择是本任务的假设…待用户确认"一句，至此由用户确认为上述关系。

### 用户对重构理由的说明（原话）

> dev-1.14不是说功能实现有问题，是现在没有和其他plugin联动，也不够高效，所以需要重构

据此：

- dev-1.14 的 SubGroup 亲和与反亲和，功能实现本身不是问题。设计把它的 API 和现有的调度结果当作既定的参照。
- 需要重构的理由有两条：选域的过程没有与其他插件联动；效率不够。设计要说明每一条在代码和实测上的表现，以及方案对应的部分（`DESIGN.md` §2.5）。
- "其他插件"具体指哪些、联动要做到哪一步，用户没有展开，列为待确认的事项（`DESIGN.md` §10.3 第 17 项）。

上面三条是当时的理解。用户随后更正（原话）：

> 可能我表达有误，我的意思是，从第一性原理出发，解决原始问题，不用特别review当前的实现

所以上一条说明的意思不是让设计去评审现行实现。重构要解决的是本文件开头的原始问题：效率、调度过程可解释、与其他插件的兼容。方案从问题本身推出；dev-1.14 只用来理解 SubGroup 亲和与反亲和的 API 和行为。据此怎样调整设计文档，见 `PROPOSAL_COMMIT.md` §19。

### 第六轮要做的事

1. 逐条处置五条评审意见：复现或核实，给出设计上的修改，补探测和断言。
2. 按"上游 main 是目标、dev-1.14 是参照"重写设计里涉及基线的表述（步骤 9、Kind 计划、待决定事项）。
3. 按"重构的理由是联动和效率，不是功能"补写重构的动机，并核对设计里把参照实现说成有错的措辞。

### 第六轮的交付物

1. `DESIGN.md`：新增 §2.5（两条代码线的关系；为什么要重构）；§4.4（提名的前置条件）、§4.5（预算的定义）、§4.7（同伴排除集、两遍共用预算）、§7、§8（步骤 9 移到 §8.1）、§9、§10 的修改。
2. `THEORY.md`：定理 4 的适用范围；新增 §5.1 和命题 4S；§10.2 的承诺限定到 required PodGroup 反亲和。`theory/experiments.py` 新增实验 x7。
3. 第六轮原型补丁（开关默认关闭）：`probes/prototype-round6-upstream-master-d423e427c.patch`、`probes/prototype-round6-dev-1.14-7947e8756.patch`。
4. 探测：`probes/nomination/`、`probes/nomination-proto/`、`probes/budget/`、`probes/relations-dev114/zz_probe_relations_round6_test.go`、`probes/relations-dev114-baseline/zz_probe_nomination_relations_baseline_test.go`；`probes/common/` 的 harness 与 `probes/relations-dev114/` 的断言加严。日志在 `evidence/round6/`。
5. 子代理报告：`subagents/review-response-research-round6.md`、`subagents/proposal-analysis-round6.md`、`subagents/behavior-regression-analysis-round6.md`、`subagents/independent-review-round6.md`。两个分析子代理自己写的探测和日志在 `subagents/review-analyst-round6/`、`subagents/review-behavior-round6/`。

### 第六轮的约束

- 仍是提案阶段：不修改 `volcano/` 的实现代码，任务状态保持 `IP`。没有做 Kind 验证。
- 本轮只改本地的任务目录，没有推送到远端的设计分支；是否推送由用户决定。过程记录在 `PROPOSAL_COMMIT.md` §19。

## 第七轮（2026-11-14）：以社区 main 为 base 的最终方案；两个评审角度

### 用户要求（原话）

对上一条说明的更正：

> 可能我表达有误，我的意思是，从第一性原理出发，解决原始问题，不用特别review当前的实现

详细描述：

> 我的意思是  最开始描述的问题是  如何高效的，能够解决一些场景的（具体要求不在此重复），完成拓扑调度，基于此完成重构设计，如果需要设计base，这个base也是社区main，dev-1.14里面的实现不必作为base，知识社区main还没有合入subjob亲和反亲和，所以提供dev-1.14帮助理解这一场景api。后续的评审也是考虑从原始设计角度出发，看看重构后的方案是否有无法解决的问题场景。

随后补充：

> 另外提出一个新的评审维度，架构的可拓展性，未来如果增加新的关于hypernodes的调度逻辑，或者queue+hypernode的模式，是否可拓展。
>
> 所有问题都考虑清楚后，使用是一个新的文件夹，来描述final的重构方案。描述文档里面的结构和之前叙述的一致，仍然需要回答为什么需要重构，为什么设计是有效的等等问题

### 第七轮的理解

1. **base 只有社区 main。** 方案从原始问题推出：高效、过程可解释、与其他插件兼容地完成拓扑调度，并解决要求的场景。dev-1.14 的实现不是 base：不保持它的落位，不拿它做验收，也不评审它。它只用来读 SubGroup 亲和与反亲和的 API，并当作这组机制的试验台（main 上跑不了）。
2. **评审的两个角度。** 从原始问题出发，重构之后有没有解决不了的场景；架构是否可拓展，将来增加新的 HyperNode 调度逻辑或 queue + hypernode 的模式时能不能接入。
3. **最终方案放在新的文件夹。** 结构与此前一致（背景与为什么要重构、设计目标、方案、为什么有效、局部最优与全局最优、需要一起改的地方、分期、验证计划、风险与待决定），加上"场景覆盖"和"可拓展性"两节。

第六轮按"dev-1.14 是参照"写的内容因此不再采用：先按 dev-1.14 的读法搜一遍、失败再放宽的两遍搜索；dev-1.14 一栏的参照验收；按第三条说明加进 `DESIGN.md` 的"现行实现对照表"（已撤回）。

### 第七轮的交付物

1. `final-design/README.md`：最终方案。`DESIGN.md` 保留为第六轮为止的工作稿，开头加了指向最终方案的说明。
2. 探测：`probes/relations-dev114/zz_probe_relations_round7_test.go`（RL9：关系约束一遍搜索，只用求解器判定；RL10：没有关系条目的作业不受影响）。日志在 `evidence/round7/`。
3. 子代理报告：`subagents/scenario-coverage-analysis-round7.md`（场景覆盖）、`subagents/extensibility-analysis-round7.md`（可拓展性）、`subagents/behavior-regression-analysis-round7.md`（相对 main 的行为与回退）、`subagents/extensibility-and-scenarios-research-round7.md`（调研）、`subagents/independent-review-round7.md`（独立复核）。各自的探测和日志在 `subagents/scenario-coverage-round7/`、`subagents/extensibility-round7/`、`subagents/behavior-round7/`。

### 第七轮的约束

- 仍是提案阶段：不修改 `volcano/` 的实现代码，任务状态保持 `IP`。没有做 Kind 验证。
- 只改本地的任务目录，没有推送；是否推送、推到哪个目录由用户决定。过程记录在 `PROPOSAL_COMMIT.md` §20。

## 第八轮（2026-11-15）：重试不再有配置的次数

### 用户要求（原话）

对最终方案 §4.5 的提问：

> 为什么会有一个hard code的重试次数

随后：

> 感觉这个次数不容易随规模决定，所以需要有一个更合理的设计，例如遍历完后发现无解（最差情况）

### 第八轮的理解

1. **问题。** 第七轮的方案里，找不到解时的重试靠一个配置的预算 N 结束（建议默认 4）。N 是经验值，不随子组个数和候选域个数变化：子组多的作业预算不够用，无解的作业又把预算花完。
2. **要求。** 重试的结束条件要由规则本身给出：它在一个确定的范围里试完为止，范围的大小随作业的规模变化；最差情况是试完仍然无解。
3. **不变的部分。** base 仍是社区 main；正常搜索不变，重试只在它找不到解之后运行，现在能调度的作业落位不变；每次重试仍是一次普通的 Job 级试放，不需要插件提供新的能力。

### 第八轮的交付物

1. `final-design/README.md` §4.5 重写为不设次数的重试，相关各节一并修改（摘要、§4.4、§4.6、§4.7、§5.3、§5.6、§6、§7、§9–§12、附录）。
2. `THEORY.md` 新增 §6.3（阶梯式重试：定理 5′、命题 5C）和 §9.3。
3. 模型实验 `theory/termination.py`；原型补丁 `probes/prototype-round8-upstream-master-d423e427c.patch`、`probes/prototype-round8-dev-1.14-7947e8756.patch`（后者只是 SubGroup 关系约束的试验台）；探测 `probes/termination/`、`probes/termination-theory/`、`probes/termination-cases/`（共用 `probes/termination-common/`）、`probes/relations-dev114/zz_probe_relations_round8_test.go`；日志 `evidence/round8/`。
4. 子代理报告：`subagents/proposal-analysis-round8.md`（证明、反例、成本、备选方案）、`subagents/retry-termination-research-round8.md`（文献与同类系统怎样结束重试）、`subagents/behavior-regression-analysis-round8.md`（行为变化与回退）、`subagents/independent-review-round8.md`（独立复核）。

独立复核（前后几遍）之后规则又改了几处：同类的判定（Pod 逐项相同，含镜像；标签只比较本周期里有选择器读的键）、提前过的子组又被挡住时前移（可以越过层上限更窄的子组）、步数的上限 D。原型、探测、日志和两份文档随之重做；经过见 `PROPOSAL_COMMIT.md` §21.2、§21.9。

### 第八轮的约束

- 仍是提案阶段：不修改 `volcano/` 的实现代码，任务状态保持 `IP`。没有做 Kind 验证。
- 只改本地的任务目录，没有推送。过程记录在 `PROPOSAL_COMMIT.md` §21。

## 推送（2026-11-15，第八轮结束后）

第八轮结束时向用户确认是否推送，给出三个选项：暂不推送；提交并推送到 `origin` 的 `design/004-topology-filter-rank-verify`；推送到一个新分支。用户选择第二项。

第六、七、八轮的内容一并推送。上面第六、七、八轮各节里"没有推送"的说法是当时的状态。分支里的目录、commit 和推送前的检查记录在 `PROPOSAL_COMMIT.md` §13。
