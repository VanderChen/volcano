# 拓扑调度"筛选 → 排序 → 验证"重构：交接记录

记录时间：2026-12-01 03:30 UTC。用途：在另一个环境里接着做。这个目录只在个人 fork 的交接分支上，不属于任何要提给上游的分支。

**一句话状态**：13 个阶段分支都已实现，各自过了独立评审、回归分析、门槛和 Kind 验证；最后一轮修正（5 个提交）代码已提交，验证没做完；
最终堆叠上的性能统一重测（M1、M2）一轮都没跑。任务没有完成。

被实现的设计（下面称"设计"，各份记录里引用的 §号都是它的）：`sources/design/FINAL_DESIGN_CN.md`，是重新审视之后定稿的那一版的拷贝
（比分支 `archive/topology-scheduling-refactor-20261105` 里归档的方案晚）。它引用的理论推导、探测程序和原型补丁没有带过来。面向上游
的英文整合稿草稿在 `sources/docs-draft/hypernode-filter-rank-verify.md`，按最终代码写的，可以单独读。

## 1. 分支

都在 `origin`（个人 fork）上，基线是上游 `volcano-sh/volcano` master 的 `2006640ed`。分支逐个堆叠，名字的前缀都是
`feat/015-topology-filter-rank-verify-impl-`。

| 阶段 | 分支（去掉前缀）| 分支头 | 开关（默认都关）| 做什么 |
| --- | --- | --- | --- | --- |
| P1 | `p1-characterization` | `9723e8291` | — | 只加表征测试和基准 |
| P2 | `p2-tie-key` | `b2b68d08e` | `deterministicTieBreakEnable` | 分数并列时用可复现的顺序（带轮次）|
| P3a | `p3a-extract-trial` | `fa79214a6` | — | 重构：抽出"在一个域里试放" |
| P3b | `p3b-rank-verify` | `c17f6bf96` | `hyperNodeRankVerifyEnable` | 候选域先排序，按名次试放，第一个放得下的留用、不重放 |
| P4 | `p4-fit-bound` | `6cbb5f4c3` | `hyperNodeFitBoundEnable` | 资源一定放不下的域不试放 |
| P6 | `p6-subgroup-job-rank` | `c9478ca04` | `subGroupJobRankVerifyEnable`（依赖 P3b 的开关）| 带 SubGroup 的作业的 Job 级候选也先排序再验证 |
| P7a | `p7a-node-view` | `a1b7a5ac8` | — | 重构：所有"读一个域的节点"都经过节点视图 |
| P7b | `p7b-usable-region` | `9eeffa322` | 插件参数 `antiaffinity.usable-region.enable`（`group-topology-affinity`）| 必需的 PodGroup 反亲和排除节点而不是整个域 |
| P8 | `p8-queue-node-filter` | `1a520955f` | `hyperNodeQueueNodeFilterEnable` | 队列的节点过滤进入筛选和排序 |
| P9a | `p9a-order-retry` | `188a426f9` | `subJobOrderRetryEnable` | 找不到解时换子组的顺序重试 |
| P9c | `p9c-retry-prechecks` | `c3bef561a` | 同上 | 重试之前的三项资源预检查 |
| P9b | `p9b-subgroup-kinds` | `e39182339` | 同上 | 同类子组可互换；插件声明自己读 Pod 的哪些标签 |
| P5 | `p5-decision-record` | `a3f12ac8e` | `hyperNodeDecisionRecordEnable`（依赖 P3b 的开关）| 决策记录：PodGroup 消息里的 `Search:` 一段、日志、指标 |
| P10 修正轮 | `p10-fixes` | `6b61abbcc` | — | 最终整栈评审之后的 5 个修正，每个提交说明里写了要并回哪个分支 |
| 交接 | `handover` | 本提交 | — | 只加本目录 |

开关的权威说明是 `docs/user-guide/how_to_configure_scheduler.md`（在 `p10-fixes` 上是最新的）。

## 2. 计划

### 2.1 已完成

| 项 | 说明 | 详细记录 |
| --- | --- | --- |
| P1–P4、P6、P7a、P7b、P8、P9a、P9c、P9b、P5 | 每个阶段：实现 → 独立代码评审（1–4 遍，直到没有必须修和未关闭的 should-fix）→ 行为与回归分析 → 门槛（逐提交构建 / vet / 单测、`-race`、lint、`make verify`）→ 最终提交上的 Kind 验证 | `sources/PROPOSAL_COMMIT.md` §6、§7 |
| P9b 加入范围 | 原计划没有；P9a 实测出成本问题后加的（§4 第 1 条）| 同上 §1、§6.8 |
| P10：开关组合回归 | 最终堆叠上强制打开 10 组选项跑调度器全部单测 | 同上 §7.20 |
| P10：协调者对 P9a–P5 共 18 个最终提交的逐提交门槛 | 全过 | 同上 §7.18 末 |
| P10：最终整栈代码评审 | 没有行为上的必须修；一项规范上的必须修（提交标题超长），其余进了清单 | `sources/subagents/final-stack-review.md`、`final-review-dispositions.md` |
| P10：修正轮的实现 | 5 个提交，实现方自己的门槛、强制打开、关闭路径对照、变异检查通过 | `sources/subagents/p10-fixer-report.md` |
| 上游既有的 Recorder 缺陷 | 在上游代码上复现（50/50），issue 草稿、用例、修法补丁（只是草稿）| `sources/drafts/` |
| 设计文档草稿（英文）| 550 行，已到 P5 | `sources/docs-draft/` |

### 2.2 未完成（按建议的顺序）

| # | 项 | 怎么做 | 现状 |
| --- | --- | --- | --- |
| 1 | 复核修正轮 | 只读评审 `git diff a3f12ac8e 6b61abbcc`。上一次复核被暂停打断：只读完了第一个提交的生产代码，没发现问题；没看完的从"回放复制的任务之后 SubJob 的任务索引"开始，见 `final-stack-review.md` 末尾 "To resume" | 中断 |
| 2 | 协调者门槛（修正轮）| `sources/tools/gates.sh <干净的 worktree> a3f12ac8e 6b61abbcc <日志>` | 没做 |
| 3 | **M1：Go 基准统一重测** | `sources/tools/bench-matrix.sh <输出目录> <9723e8291 的 worktree> <6b61abbcc 的 worktree> sources/perf/go-bench/m1/configs.txt <轮数> -bench 'BenchmarkAllocateWithHyperNodeSearch' -benchtime=1x -benchmem -timeout 90m`。先跑 1 轮计时再定轮数。要独占主机 | 没做 |
| 4 | **M2：Kind + KWOK 端到端对比** | `sources/perf/kwok/run-matrix.sh <2006640ed 的 worktree> <6b61abbcc 的 worktree> sources/perf/kwok/configs-m1.txt 3 sources/perf/kwok/cases/rack-jobs.yaml sources/perf/kwok/cases/subgroup-jobs.yaml`；失败路径再带 `VC015_PENDING=sources/perf/kwok/cases/pending-fragmented.yaml` 跑一次。**脚本没有试跑过**；它假定上游构建的各组件镜像（tag 是 `2006640ed` 的完整提交号）和审计导出器镜像本地已有，新环境要先构建（在 `2006640ed` 的 worktree 里 `make images TAG=<完整提交号>`；导出器见 `setup.sh` 的 `exporter` 步骤） | 没做；只有上游构建的基线（`PROPOSAL_COMMIT.md` §7.3）|
| 5 | 修正轮的 Kind 验证 | `sources/kind/p6/verify.sh <6b61abbcc 的 worktree>`（9 个节点，约 75 分钟）：修正轮改了 P6 的"只能等待的作业"路径，`waits`、`waits-all` 两个场景覆盖它。同样需要上游构建的镜像 | 没做 |
| 6 | 最终行为与回归复核 | 整栈关闭路径对上游的总对照、全部开关打开的随机会话不变量、基线对分支头的分配次数（评审者列的实验 E2、E4、E5，在 `final-stack-review.md` §8）| 没做 |
| 7 | 文档定稿 | 设计草稿：最终评审 §5.3 的 9 句、`p10-fixer-report.md` §5.2 的 4 句、M1/M2 的数字；`sources/perf/EXPERIMENT_SUMMARY.md` 换成统一重测的数字 | 没做 |
| 8 | 与暴力求解器对照漏解数（设计目标 G2 的量化）| 计划里列为"做不成就如实写" | 没做 |
| 9 | 向上游提议之前的整理 | `sources/PRE_UPSTREAM_CHECKLIST.md`（提交标题、把修正并回各分支、P9 三个分支合成一个 PR 等）| 没做 |

## 3. 现在的测试效果

### 3.1 验证做到什么程度

| 阶段 | 评审 | 关闭路径对照（开关全关 = 该阶段起点）| Kind（最终提交）|
| --- | --- | --- | --- |
| P2 | 代码 3 遍、回归 2 轮 | 基准的事件计数相同 | K14、K27、切换（5 节点）|
| P3a / P3b | 2 遍 / 4 遍；回归 3 轮 | 3,000 × 2 个随机会话逐字节相同 | 通过 |
| P4 | 3 遍；回归 1 轮 | 18,000 个会话相同 | 通过（三轮）|
| P6 | 1 遍 + 修正；回归 1 轮 | 18,300 + 45,000 个会话相同 | 通过 |
| P7a / P7b / P8 | 2 遍；回归 1 轮 | 7,500 + 5,000 个会话相同 | 250 项检查全过 |
| P9a / P9c / P9b | 3 遍；回归 1 轮 | 每棵树 13,440 个会话相同 | 786 项检查全过 |
| P5 | 3 遍；回归 1 轮 | 19,200 个会话相同；不导出新指标 | 834 项检查全过 |
| P10 修正轮 | 复核中断 | 8,320 + 102 个会话相同（实现方）| **没做** |

每个阶段的 Kind 运行都比较了未修改的上游镜像、新镜像参数关、参数开，并核对了 Pod 里二进制的 sha256。原始结果目录没有进分支，
各阶段最终一轮的 `compare.txt` 在 `sources/kind/p*/results*/`。

### 3.2 效果（数字的出处见 `sources/perf/EXPERIMENT_SUMMARY.md`）

**注意**：下面的耗时是各阶段分别量的，当时主机有其他负载，多数只跑了 1–6 轮。量级可信，精确值要以 M1/M2 为准。次数（任务试放、
事件数）是确定的。

| 目标 | 场景 | 关 | 开 |
| --- | --- | --- | --- |
| 成功路径 | 20 个作业 × 8 个 Pod，64 个机架 / 1024 个节点，一次 allocate | 2.83 s；任务试放 10,208 次；Deallocate 20,420 次 | 67 ms；160 次；0 次 |
| 成功路径 | 8 个带 SubGroup 的作业，64 个机架 | 约 2.9 s；8,192 次 | 约 50 ms；128 次 |
| 失败路径 | 碎片（每个机架总量够、放不下），20 个作业 | 89 ms | 27 ms |
| 失败路径 | 每个机架放得下 8 个里的 7 个 | 651 ms；1,280 次 | 28 ms；0 次 |
| 失败路径 | Kind：无解的 gang 每 10 秒被试放 | 30–33 次 | 0 次 |
| 少漏解 | 用户报告的反亲和缺陷（要避开一个 zone、又要跨其余的 zone）| 0/4 | 4/4 |
| 少漏解 | 硬拓扑加"首次使用才绑定"的卷 | 绑不上 | 绑上 |
| 少漏解 | 子组顺序挡住了解：设计里有解的手工场景 | 放不下 | 全部放下 |
| 少漏解 | 同上，随机场景里搜索放不下的作业 | — | 重试放下 4.6%（1,428 个里 65 个）；每个 Pod 都必需的作业 9.7% |
| 重试的成本 | 一个策略 32 个可互换子组、差一个机架（最常见的 Pending 作业）| 499 次，42 ms | 499 次，42 ms（不发起试放）|
| 重试的成本 | 2 个策略各 64 个子组 | 2,049 次，0.35 s | 28,649 次，4.5 s（×14）|
| 重试的成本 | Kind：24 个子组（3 个策略各 8 个），allocate 动作 | 44 ms | 91 ms（×2.1）|
| 可解释 | 没放下的作业的 PodGroup 条件和事件 | 只有域汇总和一个候选的原因 | 多一段 `Search: no placement found, tier-1: 1 failed verification, 3 skipped by resources` |
| 可复现 | Kind：同一个 PodGroup 重建 8 次 | 落在 3 个机架 | 8 次同一个机架 |
| 不改默认行为 | 全部开关关闭 | — | 与上游逐字节相同（上表的对照）；Kind 上与未修改的镜像表现相同 |
| 上线 | 只改 ConfigMap 切换任何一个开关 | — | 同一个调度器 Pod、0 次重启，约 30–80 秒后生效 |

开关打开后落位的变化：没有 SubGroup 的作业选中的域不变（12,000 个场景里 3 个不同，原因已查明并接受）；带 SubGroup 的作业没有
失去落位的，约 5% 换到同层的另一个域。

## 4. 待决策项

原型按推荐项实现了下面每一条，都写在用户文档里；要不要改由你定。

| # | 问题 | 现在的做法 | 代价（实测）| 备选 |
| --- | --- | --- | --- | --- |
| 1 | 重试的第一个放得下的试放就留用，作业"只能等待"（等终止中的 Pod）也算 | 留用 | 这次试放占着的节点在会话里不给后面的作业：24,000 个随机会话里 26 个本来能运行的作业 Pending，18 个从绑定变成等待 | 只留用能绑定的试放（量过：绑定的落位数相同，等待的那些变成不放）|
| 2 | 同类子组规则是有损的 | 按设计的规则 | 在同类子组常见的随机场景里丢掉重试能找到的落位的 19%（188 → 152）；Kind 上有一个确定性的例子，作业一直 Pending。没有同类规则则成本是子组个数倍（128 个子组：0.35 s → 43 s）| 改进"成倍提前"的规则（量过一个折半补试的变体：找回一部分，成本 +0.013%）；或加一个关掉同类规则的参数 |
| 3 | 决策记录的摘要在不变的集群里也可能变 | 接受并写进文档 | 排在"只能等待的作业"后面的作业，PodGroup 在 21 个调度周期里被写 9–13 次而不是 0 次；集群变化时 PodGroup 更新 +0.4%–1.9%（构造的最坏情况 ×7）。Pod 的写入不变 | 限频；两种结论合成一个数；等待的作业不换并列的域 |
| 4 | 上游既有的 Recorder 缺陷 | 不在这个堆叠里修（修了就改变开关全关时的记录）| 被放弃的试放的决定在作业同一会话再次提交时被套用，子组被记到比层上限更宽的域，它这个会话里剩下的 Pod 被拒 | 先单独提一个修复。上游的 bug 模板要求集群上的复现，草稿里还没有 |
| 5 | 各阶段已接受的行为变化 | 见 `PROPOSAL_COMMIT.md` §6.4 末（P3b 三项）、§6.6（P6 的 S1–S6）、§6.7 和 §8（注解里出现虚拟根名、Pending 作业的 Pod 状态写入变多）、§6.9（P5 的 D1 / D2 / D3 / D5 / D8）| — | 逐项确认 |
| 6 | 怎么提给上游 | 没有提 | 47 个提交里 22 个标题超过上游规定的 70 个字符；上游 `CONTRIBUTING.md` 不鼓励大块 AI 生成的 PR 和提交说明；P9a / P9c / P9b 不能当三个独立的 PR | `sources/PRE_UPSTREAM_CHECKLIST.md` |

## 5. 遗留问题

**没有验证完的**

- P10 修正轮（`6b61abbcc`）没有 Kind 证据，复核没做完。其中第一个提交改的是 P6 的行为：带 SubGroup、只能等待的作业会被再试一次，
  并列随机（默认）时第二次可能失败。修之前 400 个会话里等待着的次数是 295 / 307 / 241（不开参数 / 排序加验证 / 再加 SubGroup 作业
  排序），修之后 300 / 308 / 302。**P6 分支本身（`c9478ca04`）还带着这个问题**，修正要并回去。
- M1、M2 没有跑，所以没有最终堆叠上统一条件下的性能数字，也没有 KWOK 上上游构建对新构建的端到端对比。
- 与暴力求解器对照的漏解数没有做。

**已知的限制（都在用户文档里）**

- `deviceshare`、`resource-strategy-fit`、`tdm`、`task-topology`、`numa-aware`、`usage`、带过滤或打分的 `extender` 没有声明自己读 Pod
  的哪些标签和注解；配了它们，同类规则不生效，重试的失败路径成本回到子组个数倍。GPU 集群常配 `deviceshare`——审计并声明它是提给
  上游之前的第一个后续项。
- 重试说的是"没有找到"，不是"不存在"；`no placement exists` 只对 PodGroup 声明的 `minResources`、只对 allocate 动作成立。
- 可用域打开后，同一会话里排在后面的作业可能因为前面的作业跨域落位而放不下；一直 Pending 的作业每个会话都被试放。
- 没有覆盖的：节点抽样（一个域超过 100 个节点）下新旧流程是否选到同样的节点；真实抢占产生的提名；大规模；DRA 与重试一起。

**上游既有、与本工作无关、顺带发现的**（`PROPOSAL_COMMIT.md` §8）：Recorder 缺陷（上表第 4 条）；硬拓扑加"首次使用才绑定"的卷在上游
绑不上；提名的快速路径在只放下一部分任务时也报告成功；已删除而父域仍列着的 HyperNode 被保留并继续试放；`pkg/scheduler/api` 和
`actions/utils` 的几个测试在 `-shuffle` 下失败；两个测试都要 8081 端口。

**向上游提议之前要做的整理**：`sources/PRE_UPSTREAM_CHECKLIST.md`。

## 6. 在新环境里继续

1. 取分支：`git fetch origin 'refs/heads/feat/015-topology-filter-rank-verify-impl-*:refs/remotes/origin/feat/015-topology-filter-rank-verify-impl-*'`。
   最终代码在 `p10-fixes`；本目录在 `handover`。
2. 工具在 `sources/tools/`（门槛、基准矩阵、强制选项、变异检查、开关组合、磁盘检查）、`sources/kind/`（各阶段的 Kind 脚本和清单，
   `common/` 是公共部分）、`sources/perf/kwok/`（KWOK 端到端）。它们互相按相对路径引用，整个 `sources/` 拷到仓库之外用即可（不要在
   分支的工作树里直接跑，Kind 脚本要求工作树干净）。
3. 需要的环境：Go（`go.mod` 要求 1.26；lint 和 `make verify` 用 `GOTOOLCHAIN=go1.26.11`）、docker、kind v0.33、kubectl、helm、jq、
   `uv`（Python 脚本）、`benchstat`（`go install golang.org/x/perf/cmd/benchstat@latest`，脚本默认找 `/tmp/vc015-bin/benchstat`，可用
   `BENCHSTAT=` 指定）。Kind 脚本要本地有上游 `2006640ed` 构建的 `volcanosh/vc-scheduler`、`vc-controller-manager`、
   `vc-webhook-manager` 镜像（tag 是完整的提交号；在 `2006640ed` 的 worktree 里 `make images TAG=<完整提交号>`）和 `busybox:1.36`。
4. 资源约束（原来的主机被这项工作拖垮过两次，磁盘写满过一次）：同时至多两个重负载；`GOFLAGS=-p=4 GOMAXPROCS=8`；每条测试命令放在
   内存上限里（`systemd-run --scope -p MemoryMax=16G -p MemorySwapMax=0`，工具脚本自带）；随机对照每个进程至多约 1,000 个会话；
   Kind 节点总数至多 12 个，用完当场删；基准单独跑；变异检查和强制选项的运行会让 Go 构建缓存每次涨几十 GB（`tools/disk-guard.sh`）。
5. 接着做 §2.2 的 1–9。

## 7. 目录

| 路径 | 内容 |
| --- | --- |
| `sources/PROPOSAL_COMMIT.md` | 完整的任务记录（中文，约 1,500 行）：§0 暂停时的状态，§1 分支，§5–§6 各子代理的结论和处置，§7 各阶段的验证，§8 遗留风险，§9 提交，§10 清理和事故 |
| `sources/DESCRIPTION.md` | 任务说明 |
| `sources/design/FINAL_DESIGN_CN.md` | 被实现的设计（中文，约 2,000 行）|
| `sources/PRE_UPSTREAM_CHECKLIST.md` | 向上游提议之前的清单和待决策项 |
| `sources/perf/EXPERIMENT_SUMMARY.md`、`EXPERIMENT_PLAN.md` | 设计的七个目标逐条对应到实验和证据 |
| `sources/docs-draft/` | 上游设计文档的英文草稿和它的注记 |
| `sources/drafts/` | Recorder 缺陷的 issue 草稿、复现用例、修法补丁（未发布）|
| `sources/subagents/` | 各阶段的实现报告、代码评审、回归分析、Kind 报告、处置、给实现方的 brief |
| `sources/tools/`、`sources/kind/`、`sources/perf/` | 工具、Kind 脚本和各阶段最终一轮的对比输出、基准配置和已有的基准输出 |
| `sources/evidence/` | 门槛日志、对照汇总、变异清单、对照用的测试夹具（挑过：单个文件不超过 200 KB，被取代的运行没有带）|

记录里的本机绝对路径已换成 `<workspace>`（脚本里是 `${WORKSPACE}`）。记录引用的原始日志、Kind 结果目录、KWOK 的调度器日志没有进
分支；引用到而这里没有的路径，就是没带过来的原始材料。记录里出现的 `review/015-*`、`wip/015-*` 等 tag 只在原来的机器上。
