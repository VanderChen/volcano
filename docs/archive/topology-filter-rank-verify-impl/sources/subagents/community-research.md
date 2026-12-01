# 015 社区与产品调研（提案阶段）

> 子代理：community-researcher-015（research 类型）。该子代理没有写文件的工具，下面是它返回的全文，由协调者原样保存（2026-11-28）。
> 本次调研没有运行集群、构建或基准；文中的性能数字都是上游作者的报告。PR 的状态会变化，落地前要重新核对。

## 结论摘要

- 建议每个 `allocate` 行为阶段使用独立、默认关闭的 action argument；这是代码惯例推论，并非已证实的 reviewer 明确偏好。
- 基线已有**总量资源过滤**；P4 是补充按节点碎片计算的必要条件，不是首次引入资源过滤。
- 最重要的在途重叠包括 [#5811](https://github.com/volcano-sh/volcano/pull/5811)、[#6415](https://github.com/volcano-sh/volcano/pull/6415)、[#6381](https://github.com/volcano-sh/volcano/pull/6381)、[#6325](https://github.com/volcano-sh/volcano/pull/6325) 和 [#5877](https://github.com/volcano-sh/volcano/pull/5877)。
- [#5347](https://github.com/volcano-sh/volcano/issues/5347) 已关闭，但 SubGroup affinity/anti-affinity **并未完成**；维护者明确延期。
- benchmark 的 `setup` **不创建 HyperNode CR**；默认 scheduler 配置也**未启用** `network-topology-aware`。只运行 `net-topo.yaml` 不能证明执行了拓扑调度。
- 默认 benchmark harness 要求所有 Pod 在十分钟内调度成功；长期 pending 与正常流混跑需要扩展 harness。
- 报告需同时覆盖成功、全部失败、碎片、重试、缓存及混合负载；不能只比较完成 Pod 的延迟。
- 本次未运行集群、构建或基准；以下性能数字均为上游作者报告。

## 1. Volcano 落地惯例

### 开关、命名与可观测性

`configurations[].name: allocate` 的 `arguments` 经 `GetArgOfActionFromConf` 读取；现有 `predicateErrorCacheEnable` 默认开启。推荐新增 lowerCamelCase 的、默认关闭的逐阶段布尔参数，并测试缺省、开关组合和配置重新读取。参考 [volcano-sh/volcano:pkg/scheduler/conf/scheduler_conf.go:27-49](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/conf/scheduler_conf.go#L27-L49)、[volcano-sh/volcano:pkg/scheduler/framework/arguments.go:81-107](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/framework/arguments.go#L81-L107)、[volcano-sh/volcano:pkg/scheduler/actions/allocate/allocate.go:118-148](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L118-L148)。

先例：

- `gangpreempt`/`gangreclaim` action 使用 `maxDomains`、`allowWholeBundle`；引入于 [#5250](https://github.com/volcano-sh/volcano/pull/5250)，见 [volcano-sh/volcano:pkg/scheduler/actions/gangreclaim/gangreclaim.go:32-71](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/gangreclaim/gangreclaim.go#L32-L71)。
- 插件参数有 `hypernode.binpack.*`；相关 SubGroup 和普通 Pod binpack 分别见 [#4721](https://github.com/volcano-sh/volcano/pull/4721)、[#4889](https://github.com/volcano-sh/volcano/pull/4889)。
- 跨 session 的 `UnschedulableJobCache` 使用 Alpha、默认关闭的全局 feature gate；见 [#5848](https://github.com/volcano-sh/volcano/pull/5848) 和 [volcano-sh/volcano:pkg/features/volcano_features.go:57-83](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/features/volcano_features.go#L57-L83)。局部 predicate error cache 可追溯至 [#3649](https://github.com/volcano-sh/volcano/pull/3649)，开关修复见 [#6124](https://github.com/volcano-sh/volcano/pull/6124)。
- 透明的 nodeorder 性能优化 [#5928](https://github.com/volcano-sh/volcano/pull/5928) 未加 gate；不应声称所有调度优化都必须 gate。

指标名惯用 snake_case 和单位后缀，例如 `volcano_action_scheduling_latency_milliseconds{action="allocate"}`；调度路径使用 `klog.V(3–5)`。决策明细宜放受控日志，避免默认增加 job/domain 高基数标签。[volcano-sh/volcano:pkg/scheduler/metrics/metrics.go:60-129](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/metrics/metrics.go#L60-L129)；[volcano-sh/volcano:pkg/scheduler/actions/allocate/allocate.go:455-494](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L455-L494)。

### 分 PR 与贡献要求

缓存先合设计 [#5644](https://github.com/volcano-sh/volcano/pull/5644)（3 文件、+1536 行），再合实现 [#5848](https://github.com/volcano-sh/volcano/pull/5848)（71 文件、+9397/−172），后者包含实现、索引、e2e、性能记录等逻辑提交；不意味着同等大 PR 是推荐规模。相比之下 [#5928](https://github.com/volcano-sh/volcano/pull/5928) 为 8 文件、+480/−163。建议每个语义变化独立可审查、可关闭，并携带真实主路径测试、配置说明及阶段性能证据。

上游要求逻辑提交、两个 maintainer approval、精确 commit permalink；性能问题要提供实际集群 profile/benchmark 和规模。AI 辅助须披露、自行审查和测试；PR 模板要求 release note 或 `NONE`。测试应 hermetic、并发安全，覆盖真实函数和状态。[volcano-sh/volcano:CONTRIBUTING.md:73-99](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/CONTRIBUTING.md#L73-L99)；[volcano-sh/volcano:CONTRIBUTING.md:109-157](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/CONTRIBUTING.md#L109-L157)；[volcano-sh/volcano:.github/PULL_REQUEST_TEMPLATE.md:1-29](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/.github/PULL_REQUEST_TEMPLATE.md#L1-L29)；[volcano-sh/volcano:docs/development/development.md:263-301](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/docs/development/development.md#L263-L301)。未找到直接的 DCO 强制条款，不能据此断言。

## 2. 在途工作和基线变化

下表状态均为 **open**；日期为最近更新时间 UTC，SHA 为查询时 head 缩写。P 编号沿用任务 015；风险为基于文件与语义的判断。

| PR、head、更新时间 | 涉及文件或主题 | 风险 |
|---|---|---|
| [#5811](https://github.com/volcano-sh/volcano/pull/5811) `8be3c416`，08-03，draft | allocate 候选扫描上限/提前退出 | P2/P3/P6 同一搜索循环 |
| [#6415](https://github.com/volcano-sh/volcano/pull/6415) `7d04ae82`，11-27 | allocate、测试；BestEffort gang bind | P3/P6/P9 正确性 |
| [#6381](https://github.com/volcano-sh/volcano/pull/6381) `5ae0fe84`，11-21；[#6325](https://github.com/volcano-sh/volcano/pull/6325) `bdac1b72`，11-23 | allocate、statement、job latency 指标；两者方案不同 | P3/P5 和里程碑指标口径 |
| [#5539](https://github.com/volcano-sh/volcano/pull/5539) `1eeaf9af`，09-28 | allocate/recorder，soft Job/SubJob anchor | P3/P6/P7 |
| [#5905](https://github.com/volcano-sh/volcano/pull/5905) `f6fee232`，09-02 | allocate、node/resource；未追踪资源 | P4/P7 资源判断 |
| [#5861](https://github.com/volcano-sh/volcano/pull/5861) `60302764`，08-15 | allocate、framework、simulate；SubJob comparator | P2/P6/P9 |
| [#5877](https://github.com/volcano-sh/volcano/pull/5877) `abf2db78`，08-29 | allocate、HyperNode API、framework、NTA；混合深度树 | P3/P4/P7 树和层序假设 |
| [#6025](https://github.com/volcano-sh/volcano/pull/6025) `a3e45f21`，11-17；[#6031](https://github.com/volcano-sh/volcano/pull/6031) `0d7a8a88`，11-10 | NTA cache 遍历及 idle 一致性 | P4/P7/P8 |
| [#6213](https://github.com/volcano-sh/volcano/pull/6213) `e7d8a62c`，11-05 | GTA/API；未知 preferred tier | P5/P7 |
| [#5364](https://github.com/volcano-sh/volcano/pull/5364) `82bff01b`，06-02；[#5248](https://github.com/volcano-sh/volcano/pull/5248) `b702ac1d`，11-21 | statement 恢复回滚、task-topology trial 崩溃 | P3/P9 回滚 |
| [#6182](https://github.com/volcano-sh/volcano/pull/6182) `a644c326`，11-17，draft | gangpreempt/reclaim：`maxDomains` 截断前过滤 | E4 虽不在范围，仍影响 P7/P8 边界 |
| [#5920](https://github.com/volcano-sh/volcano/pull/5920) `8769629c`，09-16；[#5995](https://github.com/volcano-sh/volcano/pull/5995) `1be36017`，11-25 | topology-aware reclaim、gang eviction/statement | P3/P7/P9 |
| [#6359](https://github.com/volcano-sh/volcano/pull/6359) `0387b3db`，11-20；[#6185](https://github.com/volcano-sh/volcano/pull/6185) `f5e864fa`，11-02 | diagnostics、多级 affinity 设计 | P5 决策记录、后续合同 |
| [#6365](https://github.com/volcano-sh/volcano/pull/6365) `6bee9828`，11-18 | device topology，135 文件含 allocate/framework/statement | P3/P4/P7 |
| [#6378](https://github.com/volcano-sh/volcano/pull/6378) `8d574c04`，11-20；[#6202](https://github.com/volcano-sh/volcano/pull/6202) `789dda48`，11-22 | predicate cache key、gang 不可调度消息 | P4/P9 缓存组合、P5 消息 |

[#5347](https://github.com/volcano-sh/volcano/issues/5347) 的 Task 1、2 已完成而 Task 3 未勾选；[关闭评论](https://github.com/volcano-sh/volcano/issues/5347#issuecomment-7211430399)明确延期 SubGroup 关系约束。相关问题还包括 [#6169](https://github.com/volcano-sh/volcano/issues/6169)（第九域被 `maxDomains=8` 截断）、[#5362](https://github.com/volcano-sh/volcano/issues/5362)（恢复失败回滚）、[#6196](https://github.com/volcano-sh/volcano/issues/6196)（Pipeline 回滚）、[#6137](https://github.com/volcano-sh/volcano/issues/6137)（未知 tier）、[#5732](https://github.com/volcano-sh/volcano/issues/5732)（混合深度）。

`d423e427c..2006640ed` 的 scheduler 增量：[#6364](https://github.com/volcano-sh/volcano/pull/6364)，commit `12e37fa08`，修正只有 `LabelSelector` 的 SubGroup policy，影响 P1/P9 测试假设；commit `3e02f4ea7` 将 PDB 过滤纳入 gang preempt/reclaim；[#6379](https://github.com/volcano-sh/volcano/pull/6379)，commit `f57236cd0`，更新依赖，影响构建与基准可比性。

**P4 注意**：现有 Job、SubJob 路径已调用 `FilterGradientsByMinResource`；它汇总节点 idle/future-idle，并对已有 placement 跳过。新必要条件应针对逐节点碎片、gang 下限及实际可用节点列表，不能替换成另一份重复总量检查。[volcano-sh/volcano:pkg/scheduler/actions/allocate/allocate.go:455-469](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L455-L469)；[volcano-sh/volcano:pkg/scheduler/actions/allocate/allocate.go:1303-1358](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L1303-L1358)。

## 3. `benchmark/` 使用与陷阱

### 本地源码流程

在**专用隔离集群**中，从 `benchmark/` 运行：

```sh
make setup ENABLE_TOPOLOGY=true KWOK_NODE_COUNT=100 TOPOLOGY_RACKS=4 TOPOLOGY_SPINES=2
make create-hypernodes TOPOLOGY_RACKS=4 TOPOLOGY_SPINES=2
# 显式应用自定义 volcano-scheduler-configmap，启用相关插件和 action 参数；
# 重启 scheduler 或确认配置已重新加载，再核验配置和实际节点落位。
make test-config SCENARIO=gang CONFIG=cases/net-topo.yaml
```

`make setup` 本地构建并加载镜像、建节点、安装 Volcano 和监控；`create-hypernodes` 是独立目标。[volcano-sh/volcano:benchmark/Makefile:32-77](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/Makefile#L32-L77)；[volcano-sh/volcano:benchmark/Makefile:123-139](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/Makefile#L123-L139)。

自定义 ConfigMap 的 `volcano-scheduler.conf` 中应保留所需 tiers，并在其下启用 `network-topology-aware`、需要时启用 `group-topology-affinity`；逐阶段开关放 `configurations: [{name: allocate, arguments: {...}}]`。基线 Helm 配置没有 NTA；无注册 gradient callback 时框架返回 root，故必须核验插件生效。[volcano-sh/volcano:installer/helm/chart/volcano/config/volcano-scheduler.conf:1-15](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/installer/helm/chart/volcano/config/volcano-scheduler.conf#L1-L15)；[volcano-sh/volcano:pkg/scheduler/framework/session_plugins.go:1160-1178](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/framework/session_plugins.go#L1160-L1178)；[volcano-sh/volcano:pkg/scheduler/framework/session_plugins.go:1202-1207](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/framework/session_plugins.go#L1202-L1207)。

Makefile 注释称场景配置会被应用，但 `run-tests.sh` 实际只设置场景环境并运行测试，**不会自动 apply scheduler config 或 queue**。[volcano-sh/volcano:benchmark/scripts/run-tests.sh:96-136](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/run-tests.sh#L96-L136)。

### 拓扑与案例

默认 KWOK `v0.7.0`、100 节点、每节点 32 CPU/256 GiB；`ENABLE_TOPOLOGY=true` 将节点按 rack/spine 标签分布，另一个脚本创建 tier-1 rack 和 tier-2 spine HyperNode。节点和 rack 数由整数除法计算；建议保证 `nodes % racks == 0`、`racks % spines == 0` 且均为正，运行后核对实际数量。若已有足够 KWOK 节点，脚本直接跳过创建，不会重新打标签。[volcano-sh/volcano:benchmark/scripts/common.sh:6-25](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/common.sh#L6-L25)；[volcano-sh/volcano:benchmark/scripts/create-kwok-nodes.sh:175-204](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/create-kwok-nodes.sh#L175-L204)；[volcano-sh/volcano:benchmark/scripts/create-hypernodes.sh:38-87](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/create-hypernodes.sh#L38-L87)。

`net-topo.yaml` 是 10 Job × 50 worker、`minAvailable=50`、每 Pod 1 CPU/1 GiB、hard tier 2；它不是大量候选、失败或多 SubGroup 基准。[volcano-sh/volcano:benchmark/testcases/gang/cases/net-topo.yaml:1-20](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/testcases/gang/cases/net-topo.yaml#L1-L20)。

可复制案例增加候选域和 partitionPolicy；现有 profile 只支持一个同形 Job 模板，且等待全部 Pod 成功，长期 pending 与持续正常流需扩展 harness 和断言。[volcano-sh/volcano:benchmark/testcases/gang/gang_test.go:38-78](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/testcases/gang/gang_test.go#L38-L78)；[volcano-sh/volcano:benchmark/testcases/gang/gang_test.go:184-229](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/testcases/gang/gang_test.go#L184-L229)。

### 结果、指标与安全性

- Kind 配置启用 audit logging；Prometheus/Grafana 映射 30003/30004。现有集群需自行保证 audit exporter 镜像和审计配置。[volcano-sh/volcano:benchmark/config/kind-config.yaml:20-30](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/config/kind-config.yaml#L20-L30)；[volcano-sh/volcano:benchmark/config/kind-config.yaml:55-61](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/config/kind-config.yaml#L55-L61)；[volcano-sh/volcano:benchmark/scripts/install-monitoring.sh:49-79](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/install-monitoring.sh#L49-L79)。
- `results/test-*.log` 保存测试输出；自动 JSON 主要含 audit Pod creation→binding P50/P90/P99、count、窗口和 URL。吞吐打印在日志中，**不写该 JSON**；查询 namespace 硬编码 `default`。Grafana 图可另行导出。Prometheus 不通时报告会跳过。[volcano-sh/volcano:benchmark/scripts/collect-report.sh:43-53](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/collect-report.sh#L43-L53)；[volcano-sh/volcano:benchmark/scripts/collect-report.sh:166-214](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/collect-report.sh#L166-L214)。
- `e2e_scheduling_latency` 是整个 session；job 指标帮助文本称 creation→last assumed，但基线在 tentative allocate/pipeline 时就采样，[#6381](https://github.com/volcano-sh/volcano/pull/6381) 和 [#6325](https://github.com/volcano-sh/volcano/pull/6325) 正在修正。不要将其当真实 binding 延迟。[volcano-sh/volcano:pkg/scheduler/actions/allocate/allocate.go:1246-1272](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/pkg/scheduler/actions/allocate/allocate.go#L1246-L1272)。
- timestamp fallback 只有秒精度且要求保留 Pod；`DRY_RUN=true` 可能留下旧资源，须隔离样本。[volcano-sh/volcano:benchmark/README.md:462-486](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/README.md#L462-L486)。
- **破坏性操作**：默认集群名 `volcano-benchmark`；创建会先删除同名集群。安装脚本删除现有 Volcano CRD；cleanup 删除 `default` 中全部 VCJob/PodGroup 及本地 results/logs。须先隔离并迁出结果。[volcano-sh/volcano:benchmark/scripts/create-cluster.sh:12-15](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/create-cluster.sh#L12-L15)；[volcano-sh/volcano:benchmark/scripts/install-volcano.sh:39-53](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/install-volcano.sh#L39-L53)；[volcano-sh/volcano:benchmark/scripts/cleanup.sh:21-25](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/cleanup.sh#L21-L25)、[volcano-sh/volcano:benchmark/scripts/cleanup.sh:45-58](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/benchmark/scripts/cleanup.sh#L45-L58)。

### 上游性能证据

缓存设计的作者报告：100 KWOK 节点、三次中位数；5000 pending 时吞吐 21.61→71.96 Job/s，平均 session 5466→2159 ms，RSS 增约 380 MiB。其混合 gang 场景明确警告：完成集合不同，不能直接比较 completed-only latency。[volcano-sh/volcano:docs/design/unschedulable-job-cache.md:1299-1302](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/docs/design/unschedulable-job-cache.md#L1299-L1302)；[volcano-sh/volcano:docs/design/unschedulable-job-cache.md:1331-1365](https://github.com/volcano-sh/volcano/blob/2006640ed881e632119eedb9d3fac82819402301/docs/design/unschedulable-job-cache.md#L1331-L1365)。

[#5928](https://github.com/volcano-sh/volcano/pull/5928) 报告 32 vCPU/64 GiB、1000 KWOK、10000 Pod、7 次去极值后平均，audit binding 吞吐 762.772→936.232 Pod/s；这是 **agent-scheduler** 结果，不是 Volcano gang 拓扑结果。

## 4. 可比项目

- **Kubernetes**：TAS KEP 要求 Alpha gate、单元/集成测试；Beta 增加大规模 placement、CI 性能和 e2e。SLO 是吞吐和延迟无显著回归，未给通用百分比；新增 candidate generation/evaluation 指标。[kubernetes/enhancements:keps/sig-scheduling/5732-topology-aware-workload-scheduling/README.md:571-605](https://github.com/kubernetes/enhancements/blob/72907dea/keps/sig-scheduling/5732-topology-aware-workload-scheduling/README.md#L571-L605)；[kubernetes/enhancements:keps/sig-scheduling/5732-topology-aware-workload-scheduling/README.md:784-809](https://github.com/kubernetes/enhancements/blob/72907dea/keps/sig-scheduling/5732-topology-aware-workload-scheduling/README.md#L784-L809)。`scheduler_perf` 使用 5000 节点、50 rack，750–2250 个四 Pod gang 或 3–9 个千 Pod gang，另测 CompositePodGroup；所查配置主要是成功规模，不能声称已有等价失败性能案例。[kubernetes/kubernetes:test/integration/scheduler_perf/podgroup/tas/performance-config.yaml:57-140](https://github.com/kubernetes/kubernetes/blob/1b2ebe523cdc23272f02130599f2c378fbf3ea8a/test/integration/scheduler_perf/podgroup/tas/performance-config.yaml#L57-L140)；[kubernetes/kubernetes:test/integration/scheduler_perf/podgroup/tas/templates/node.yaml:4-8](https://github.com/kubernetes/kubernetes/blob/1b2ebe523cdc23272f02130599f2c378fbf3ea8a/test/integration/scheduler_perf/podgroup/tas/templates/node.yaml#L4-L8)。
- **Kueue**：TAS 从 0.9 Alpha 默认关到 0.14 Beta 默认开；`TASProfileMixed` 和 `TASBalancedPlacement` 独立分期。[kubernetes-sigs/kueue:pkg/features/kube_features.go:1028-1038](https://github.com/kubernetes-sigs/kueue/blob/7e71578095b353cedbfa63607b60c9739af9d501/pkg/features/kube_features.go#L1028-L1038)；[kubernetes-sigs/kueue:pkg/features/kube_features.go:1087-1089](https://github.com/kubernetes-sigs/kueue/blob/7e71578095b353cedbfa63607b60c9739af9d501/pkg/features/kube_features.go#L1087-L1089)。性能测试为 640 节点、10 rack、15000 workloads，混合 required/preferred/balanced；CI 经十次校准 `maxWallMs=482000`、最低利用率 57%，不是可直接移植到 Volcano 的阈值。[kubernetes-sigs/kueue:test/performance/scheduler/configs/tas/generator.yaml:1-45](https://github.com/kubernetes-sigs/kueue/blob/7e71578095b353cedbfa63607b60c9739af9d501/test/performance/scheduler/configs/tas/generator.yaml#L1-L45)；[kubernetes-sigs/kueue:test/performance/scheduler/configs/tas/rangespec.yaml:1-34](https://github.com/kubernetes-sigs/kueue/blob/7e71578095b353cedbfa63607b60c9739af9d501/test/performance/scheduler/configs/tas/rangespec.yaml#L1-L34)。
- **KAI**：支持配置插件启停；其 reclaim 基准覆盖 10–1000 节点的不可调度工作，并在 100 节点单独测试 topology 和 anti-affinity。CI 以 benchstat `sec/op` 回归 >50% 且 `p<0.05` 判失败；这是该项目自身门槛。[kai-scheduler/KAI-Scheduler:deployments/kai-scheduler/values.yaml:181-197](https://github.com/kai-scheduler/KAI-Scheduler/blob/2305acfc348c9bd9cd1ab813d3feb8dfc4ab9d11/deployments/kai-scheduler/values.yaml#L181-L197)；[kai-scheduler/KAI-Scheduler:pkg/scheduler/actions/reclaim/reclaim_benchmark_test.go:40-90](https://github.com/kai-scheduler/KAI-Scheduler/blob/2305acfc348c9bd9cd1ab813d3feb8dfc4ab9d11/pkg/scheduler/actions/reclaim/reclaim_benchmark_test.go#L40-L90)；[kai-scheduler/KAI-Scheduler:.github/workflows/benchmark.yaml:20-23](https://github.com/kai-scheduler/KAI-Scheduler/blob/2305acfc348c9bd9cd1ab813d3feb8dfc4ab9d11/.github/workflows/benchmark.yaml#L20-L23)。
- **Koordinator**：`awareNetworkTopology` 是 coscheduling 参数，默认 false；未在所查拓扑提案中找到性能阈值。[koordinator-sh/koordinator:pkg/scheduler/apis/config/types.go:314-319](https://github.com/koordinator-sh/koordinator/blob/989ca85c62abcca92b303aa12fd2ccff2ed30fed/pkg/scheduler/apis/config/types.go#L314-L319)；[koordinator-sh/koordinator:pkg/scheduler/apis/config/v1/defaults.go:50-54](https://github.com/koordinator-sh/koordinator/blob/989ca85c62abcca92b303aa12fd2ccff2ed30fed/pkg/scheduler/apis/config/v1/defaults.go#L50-L54)。
- **YuniKorn**：通用调度 benchmark 测 500–5000 节点、10000 Pod，报告 nodes/s、pods/s 和 allocations；未找到可直接对应组级拓扑变更的 gate 或阈值。[apache/yunikorn-core:pkg/scheduler/tests/performance_test.go:174-199](https://github.com/apache/yunikorn-core/blob/d345f41c50c4/pkg/scheduler/tests/performance_test.go#L174-L199)。

## 5. 建议

1. 按 P1 表征、P2 并列、P3 rank→verify、P4 资源必要条件、P5 记录、P6–P9 语义变化分别提交；每个 PR 包含默认关回归、开关测试、真实路径单测，语义变化附用户文档和 e2e。组合回归单独覆盖 P10。
2. 每阶段 Go benchmark 测 `ns/op`、`B/op`、`allocs/op`；端到端至少覆盖首域成功、中/末域成功、全域失败、碎片、多 SubGroup、required anti-affinity、队列过滤、回滚/nomination/DRA、长 pending 混正常流，以及缓存开关和资源释放唤醒。
3. 独立扫描域数、节点/域、Pod/Job、SubGroup 数；至少 100、1000 节点，有条件扩至 5000。记录 candidate、verify、retry、predicate 次数，吞吐、P50/P95/P99、session/action 耗时、CPU/RSS，以及完成和未完成数。
4. 固定提交、镜像、硬件、KWOK/Kubernetes 版本、QPS 和工作负载；重复 3–7 次、保留原始数据。分别报告成功与失败路径，不假定排序必然改善全域失败。
5. 不照搬 KAI/Kueue 的数值门槛；先用本项目 CI 噪声和基线校准。不要以单元 microbenchmark 代替上游要求的集群性能证据。

## 检索范围与缺口

已读取任务 004 指定七份既有研究、任务设计与 `volcano-sh/volcano@2006640ed881e632119eedb9d3fac82819402301` 的相关实现、测试和 benchmark；检查了上述 GitHub PR/issue 及可比项目固定提交的一手资料。PR 状态会变化，落地前应重新核对。未找到 reviewer 明确要求本类变更必须使用 action argument、Koordinator 拓扑性能阈值、或 YuniKorn 等价组级拓扑 gate；这些均不能推断为不存在。
