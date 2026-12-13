# Volcano 拓扑调度白盒审计与架构设计

2026 年 12 月 12 日完成。审计基线为 [015 的实现 17de98e05](https://github.com/VanderChen/volcano/commit/17de98e0524ff42cb240a252e07cead54f94a116)，行为参照为 [上游 2006640ed](https://github.com/volcano-sh/volcano/commit/2006640ed881e632119eedb9d3fac82819402301)。

## 021　白盒审计

[审计报告](021-review/REVIEW.md) · [复现与验证记录](021-review/VERIFICATION.md) · [Kind 快照](021-review/testdata/kind5/) · [顺序实验](021-review/testdata/distinct-order-summary.json)

可用域过滤能让原来受阻的四个 Pod 跨 B、C 两个域落位。默认放量前需处理三个问题。

| 风险 | 观察结果 | 证据 |
| --- | --- | --- |
| 恢复时提前评分 | 一个不可行的候选改变了另两个候选的排序，新增绑定从 3 变为 0 | [关闭预排序](021-review/testdata/kind5/off-recovery-pods.txt) · [仅开预排序](021-review/testdata/kind5/rank-recovery-pods.txt) |
| 节点组限额变化 | 两个 6 核的旧提名在 8 核限额下通过，实际复现到调度器 Binding 状态 | [白盒探针](021-review/testdata/plan_test.go) · [结果](021-review/testdata/plan-compare.log) |
| 硬拓扑层名缺失 | 层名无法解析时产生了跨域绑定 | [输入](021-review/testdata/kind5/missing.yaml) · [Pod 快照](021-review/testdata/kind5/all-missing-pods.txt) |

## 022　架构设计

[架构主文档](022-design/DESIGN.md) · [算法与正确性条件](022-design/ALGORITHMS.md) · [迁移与验收](022-design/ROLLOUT.md) · [验证记录](022-design/VERIFICATION.md)

建议保留分层搜索，统一硬规则解析与逐项试放事务。只有能保持可行集上的胜者和上层需要的精确分数时，才允许提前停止。常规搜索失败后可另行启用有预算的单步换域。

[独立模型](022-design/testdata/design_model.py) 在 1,727,604 个有限评分输入上与完整评选一致。三组竞争样本中，单步换域仍漏掉 348 个可行解。[原始结果](022-design/testdata/results.json) 只验证有限模型。022 处于设计阶段，尚未在调度器或新集群中验证。

## 归档说明

本分支只在 `docs/archive/topology-audit-and-design/` 下增加材料。探针与样本放在 `testdata/`，不会作为调度器包测试自动运行。验证页说明观察窗口、对照组和复现依赖。

审计和设计引用的历史材料按原提交定位。015 最终性能记录仅摘录本次使用的部分，保留原行号。日志中的本地工作区路径已替换为 `<workspace>`。为保持校验和一致，原始 Kind 日志与模型脚本保留输出时的空白。最终 Kind 快照可用 [原校验和清单](021-review/testdata/cpu-files.sha256) 核验。归档未收录临时集群的访问配置、镜像归档或二进制文件。
