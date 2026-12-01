# 015 — Volcano 拓扑调度重构（筛选 → 排序 → 验证）：分阶段实现与性能测试

## 基本信息

| 项 | 值 |
| --- | --- |
| 类型 | 功能（重构）。改 scheduler 的 `allocate` 动作、framework 的 HyperNode 扩展点、两个拓扑插件、不可调度信息 |
| 目标项目 | `volcano`（scheduler） |
| 基线分支 | 上游 `volcano-sh/volcano` `master` |
| 变更前 commit | `2006640ed881e632119eedb9d3fac82819402301`（2026-11-23，Merge PR #6364；fetch 于 2026-11-28） |
| 任务分支 | 堆叠分支 `feat/015-topology-filter-rank-verify-impl-p<N>-<slug>`，每个阶段一个；映射见 `PROPOSAL_COMMIT.md` |
| worktree | `<workspace>/volcano-015`。`volcano/` 主检出目录停在 `archive/topology-scheduling-refactor-20261105`，不动 |
| 设计来源 | 任务 004：`issues/features/004-topology-scheduling-refactor-reexamination-IP/final-design/README.md`（下称"设计"）；远端 `origin` 的 `design/004-topology-filter-rank-verify` @ `0cf15bde2` |
| 设计的 base | 上游 `master` @ `d423e427c`。到本任务的起点之间上游有 13 个 commit，调度器一侧只动了 `api/job_info.go`、`api/sub_job_info.go`、`plugins/pdb`、`gangpreempt_test.go`，与原型补丁改到的 9 个文件不重叠 |
| 状态 | 见目录名 |

## 需求（用户原话，2026-11-28）

> 对于volcano的拓扑调度，我们曾经设计了一个重构方案，现在开始实现，并对重构后prototype进行一些性能测试，因为这可能会是一个大的提交，如果可以拆分和分阶段，请拆分和分阶段实现

## 计划阶段确认的选项（2026-11-28）

| 项 | 用户的选择 |
| --- | --- |
| 实现范围 | 设计 §10 的步骤 1–8，加 §10.2 的 E1（队列的节点过滤并进 L）。不含步骤 9（依赖 main 还没有的 SubGroup 亲和与反亲和 API）、E2–E4、三个可选项 |
| 设计 §12.2 的待决定事项 | 按设计文档的建议值实现；所有开关默认关闭；三个可选项不做 |
| 交付质量 | 面向上游的正式实现：正式的配置开关、仓库内的测试，每个阶段可以独立评审；每个里程碑做性能测试 |
| 性能测试的形式 | 每个阶段用 Go 基准作回归门槛；里程碑处用 `benchmark/` 的 Kind + KWOK 做端到端的拓扑调度压测 |
| 实现基线 | 最新的上游 `master`，开工时 fetch 并记录确切的 commit |
| 任务记录 | 新建实现任务（本任务），引用 004 的设计。不改动、不覆盖 004 的证据 |
| 分支与提交 | 每个阶段一个堆叠分支，各自可以独立成 PR。只在本地提交（带 sign-off），推送到 fork 之前先问；不在社区提 issue、PR、评论 |

用户随后接受了计划。计划写明了分期、每个阶段的门槛和需要用户确认的检查点；接受计划即工作区"先提案后实现"规则要求的实现批准。计划的全文在 `PROPOSAL_COMMIT.md` §3。

## 对需求的理解

- **实现**：把 004 的设计落成上游 `master` 上的正式代码。004 只有原型补丁和探测测试，没有改实现代码，没有 Kind 验证。原型补丁用环境变量作开关，并且有设计 §12.1 列出的若干未实现项，所以只作参考，不直接合入。
- **拆分与分期**：按设计 §10 的步骤拆。每一步有独立开关，默认关闭；不改变落位的步骤与改变行为的步骤分开。
- **性能测试**："重构后的 prototype"指分阶段实现过程中的构建。成功路径与失败路径分开测；对比对象是同一个起点 commit 的未修改代码。验收不预设数字门槛（设计 §11.3），只要求开关关闭时没有回退，并如实报告开关打开时的数据。

## 阶段

| 阶段 | 设计里的步骤 | 内容 | 现在能调度的作业，落位是否变化（开关打开时） |
| --- | --- | --- | --- |
| P0 | — | 建任务；核对原型在新起点上可用；三个提案期子代理 | 不改代码 |
| P1 | 1 | 表征测试；Go 基准；记录基线 | 只加测试 |
| P2 | 2 | 带轮次的并列键；开关框架 | 并列从随机变为固定 |
| P3a | — | 纯重构：抽出"单个候选的试放"和"采用胜者" | 不改行为，没有开关 |
| P3b | 3 | 排序 → 验证（子组级，以及没有 SubGroup 策略的作业的 Job 级）；胜者不重放；提前停止后的不可缓存标记；失败原因的稳定选取 | 否 |
| P4 | 4 | 资源必要条件；需要数由 gang 插件声明 | 否 |
| P5 | 5 | 决策记录的输出 | 否 |
| P6 | 8 | SubGroup 作业的 Job 级排序 | 是 |
| M1 | — | 性能里程碑一：效率核心 | — |
| P7a | — | 纯重构：节点视图贯通筛选、排序、验证 | 不改行为，没有开关 |
| P7b | 6 | 可用域（`group-topology-affinity` 的插件参数）；提名的前置条件；落位记录 | 单个作业：否。现在调度不了的作业变为可调度 |
| P8 | E1 | 队列的节点过滤并进 L | 队列配置了节点过滤的作业：可能变 |
| P9a | 7 | 重试的核心，每个子组自成一类（设计规定的兜底模式） | 单个作业：否。现在调度不了的作业变为可调度 |
| P9b | 7 | 同类判定与 Pod 元数据键的声明接口；成倍提前；可互换的顺序只试一次 | 同上 |
| P9c | 7 | 容量门槛、计数条件、可用节点相同只重试较窄的 | 同上 |
| M2 | — | 性能里程碑二：失败路径 | — |
| P10 | — | 开关组合回归、文档、最终评审与验收 | — |

上表是 P0 结束时按子代理的结论调整之后的分期（用户于 2026-11-28 确认，决定记在 `PROPOSAL_COMMIT.md` §5.4）。原计划是 P1–P10 共十个阶段；P3、P7、P9 各拆出了纯重构或保守的第一段，范围不变。

## 需要用户确认的检查点

1. P0 结束时，子代理的结论如果改变分期、开关机制或某一步的实现方案，先报告。（已完成，见 `PROPOSAL_COMMIT.md` §5.4。）
2. 改预期行为的文档或测试之前，给出具体的旧行为和新行为：P4、P5 的不可调度状态文本和 PodGroup 条件消息；P7 里 `docs/design/group-topology-affinity.md` 的表述和 `TestNominationFastPathMatchesPluginGradients` 的参照；任何需要改断言的现有测试。
3. 每次推送到公开的 fork 之前。

## 影响组件

- `pkg/scheduler/actions/allocate/`（`allocateForJob`、`allocateForSubJob`、`allocateResourcesForTasks`、`selectBestHyperNode*`、`allocateFromNomination`、`FilterGradientsByMinResource`）
- `pkg/scheduler/framework/session_plugins.go`、`pkg/scheduler/framework/hyper_node_candidate.go`
- `pkg/scheduler/util/scheduler_helper.go`
- `pkg/scheduler/plugins/network-topology-aware`、`pkg/scheduler/plugins/group-topology-affinity`
- `pkg/scheduler/api/unschedule_info.go`、`pkg/scheduler/unschedulable`
- `pkg/scheduler/conf`（allocate 动作的参数键）、`pkg/scheduler/metrics`
- 文档：`docs/design/`、用户文档里的开关说明

## 不在本任务的范围

步骤 9（SubGroup 亲和与反亲和）；E2–E4（含 gang 抢占、回收改用同一套筛选）；三个可选项（已有任务占比改为独立的排序键、节点偏好项、换层之前先重试）；逐 Pod 的抢占、回收、回填按可用域工作；域内任务大小不一的漏解；主动清除被忽略的提名；周期级的重试保险。

## 产出物

| 位置 | 内容 |
| --- | --- |
| `volcano` 的堆叠分支 | 代码、仓库内的测试和基准、文档 |
| 本目录 `PROPOSAL_COMMIT.md` | 基线与提交、方案、子代理记录、评审发现及处置、验证结果、遗留风险、清理 |
| 本目录 `kind/` | Kind 场景的 YAML 和脚本 |
| 本目录 `perf/` | 基准的原始结果和报告 |
| 本目录 `subagents/`、`evidence/` | 子代理报告；测试与探测的日志 |
