# 022　架构设计依据与验证记录

[返回设计](DESIGN.md) · [算法与有限验证](ALGORITHMS.md) · [归档索引](../README.md)

基线为 Volcano `17de98e0524ff42cb240a252e07cead54f94a116`，以 `2006640ed881e632119eedb9d3fac82819402301` 为上游行为参照。

## 设计结论与交付

建议保留 015 的分层筛选、评分、验证和失败重试。将规则解析、动态记账与评分提前停止的依据分别落实到 Session、试放事务和评选策略。普通参考路径必须能独立解决三项问题，后续增加的搜索只对剩余漏解负责。

| 文档 | 用途 |
| --- | --- |
| [架构设计](DESIGN.md) | 共同约束、事务状态和交接边界，三个故障推演，备选方案及原 G1–G7 对照 |
| [算法与验证](ALGORITHMS.md) | 精确评选和父级分数、早停证明、单步换域及其局限、模型对照 |
| [接口、发布与验收](ROLLOUT.md) | 现有代码接入点、插件能力、对外行为变化、缓存、回滚和实施检查清单 |

### 原始依据与复现场景

004 参考设计提交 `0cf15bde249df6e258f49a9db054388b0c2af7ee`。历史问题与本轮新证据分开记录。既有真实集群观察的版本和时间窗以 [021 记录](../021-review/REVIEW.md#L123) 为准。

| 问题 | 历史证据与复现方法 | 拟议验收 |
| --- | --- | --- |
| 原始跨域需求 | [原三域六节点输入](https://github.com/VanderChen/volcano/blob/0cf15bde249df6e258f49a9db054388b0c2af7ee/docs/design/topology-filter-rank-verify/testdata/DESCRIPTION.md#L60) 排除 A，B、C 各容纳两组。[021](../021-review/REVIEW.md#L22) 比对可用域开关 | 保留共同祖先下的 B∪C 和子组硬边界，合法单域上限禁止跨越 |
| 恢复漏解 | [真实 Kind](../021-review/testdata/kind5/recovery.yaml) 预置运行成员与负载，X 待放 leader，Y 依赖 X 且只能去 B。比较 [关闭](../021-review/testdata/kind5/off-recovery-pods.txt) 和 [预排序](../021-review/testdata/kind5/rank-recovery-pods.txt) | 在共同父域内排除不可行的 C 后选 A，新增 3/3，不借助换域补救。另对照 [不同资源维度的白盒输入](../021-review/testdata/compare.log#L10)，两者数值不同 |
| 提名超限 | [真实插件探针](../021-review/testdata/plan_test.go#L17) 在 12 核下规划，再于 8 核下消费两个 6 核提名。[结果](../021-review/testdata/plan-compare.log#L10) 是两个 Session 间手动传递的观察 | 每一步看到已暂分用量。8 核时整组 0/2，撤销后不泄漏。真实抢占、提名写回至绑定全过程留待实施验证 |
| 硬层名未解析 | 以 [合法引用](../021-review/testdata/kind5/hard.yaml) 和 [缺失引用](../021-review/testdata/kind5/missing.yaml) 对照，[日志](../021-review/testdata/kind5/all-missing.log#L52) 只告警 | 缺失引用暂停新增落位，层名恢复后按范围重试，不误报资源无解 |
| 重放和浮点次序 | [021 注入失败与重复排序](../021-review/REVIEW.md#L108) | 恢复完整前缀，记录所有权，固定合分次序，覆盖跨层分数和状态回调 |

上述观察来自已归档的历史任务。本任务没有新建 Kind，也没有占用本机或远端的集群资源。实施后需在独立验证主机按新节点名重建相同角色和占用。

## 同类项目的依据

- [Volcano v1.11 的网络拓扑语义](https://volcano.sh/docs/v1.11.0/keyfeatures/networktopologyaware/) 区分硬范围与软偏好。[不可调度作业缓存设计，fde2e48](https://github.com/volcano-sh/volcano/blob/fde2e484326769365f96acf890a176e9bcf869bf/docs/design/unschedulable-job-cache.md) 要求拒绝原因有相应唤醒路径。022 把未解析依赖与普通资源不足拆开。
- 与 [当前依赖](../../../../go.mod#L47) 同版的 Kubernetes v1.37.2 在 [候选评估](https://github.com/kubernetes/kubernetes/blob/v1.37.2/pkg/scheduler/schedule_one_podgroup.go#L995-L1068) 中分别处理候选试放、恢复与错误，[重放失败](https://github.com/kubernetes/kubernetes/blob/v1.37.2/pkg/scheduler/schedule_one_podgroup.go#L1388-L1418) 时恢复成功前缀。[CycleState 克隆](https://github.com/kubernetes/kubernetes/blob/v1.37.2/pkg/scheduler/framework/cycle_state.go#L143-L166) 仍共享部分组与候选状态。参考 [v1.36 调度框架的 Reserve 说明](https://v1-36.docs.kubernetes.io/docs/concepts/scheduling-eviction/scheduling-framework/#reserve) 明确逆序释放和幂等要求。该机制不能直接证明 Volcano 插件可重建。
- [Kueue v0.21.0 的额度核对](https://github.com/kubernetes-sigs/kueue/blob/v0.21.0/pkg/scheduler/flavorassigner/flavorassigner.go#L1192-L1237) 包含先前 PodSet 已占用的部分。[拓扑层解析](https://github.com/kubernetes-sigs/kueue/blob/v0.21.0/pkg/cache/scheduler/tas_flavor_snapshot.go#L1801-L1818) 与 [设备分配相关的缓存限制](https://github.com/kubernetes-sigs/kueue/blob/v0.21.0/pkg/cache/scheduler/tas_flavor_snapshot.go#L1861-L1875) 支持按依赖选择是否复用。[分域结果](https://kueue.sigs.k8s.io/v0.21/docs/tasks/run/topology_aware_scheduling/#4-optional-monitor-the-topology-assignment) 描述准入分配，不能用来断言逐 Pod 绑定成功。
- [Slurm 26.11.0 的 sdiag](https://github.com/SchedMD/slurm/blob/slurm-26-11-0-1/doc/man/man1/sdiag.1#L332-L376) 分开报告完成、状态变化与搜索限制。采纳终止原因分类，未复制其预算参数。

在上述来源范围内，没有找到同时保证跨子组依赖、集合评分、节点抽样和外部副作用等价的通用算法。022 的早停条件和分桶算法单独推导。其他系统只作为接口与恢复设计的参照。

## 本次可复现验证

[脚本](testdata/design_model.py) 只使用 Python 标准库。在本分支的仓库根目录运行以下命令。先检查负载、内存与磁盘，示例保留当时对单进程与硬内存上限的额外余量。输出送到标准输出，不覆盖归档证据。

~~~sh
evidence=$(realpath docs/archive/topology-audit-and-design/022-design/testdata)
uptime && nproc && free -g && df -h / &&
awk -v n="$(nproc)" '$1+1>=0.85*n {exit 1}' /proc/loadavg &&
awk '/MemTotal:/ {t=$2} /MemAvailable:/ {if ($2<0.15*t+16*1024*1024) exit 1}' /proc/meminfo &&
df -P / | awk 'NR==2 && $5+0>=85 {exit 1}' &&
sha256sum "$evidence/design_model.py" && uv --version &&
systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- \
    timeout -k 5s 120s uv run --offline --no-cache --no-project "$evidence/design_model.py"
~~~

- [首次失败](testdata/initial-check.log) 保留四候选反例。初版在无加分桶内漏掉其他插件分数。修正桶内总分比较，没有修改完整评选参照或放宽断言。
- [修正后执行记录](testdata/model.log) 为退出码 0，保留运行时的 `-IP` 路径。脚本 SHA-256 为 `e09496209a3126594a315c0d83649304c62e9529d65b8d82b3824859384adc77`。[结果](testdata/results.json) 的 SHA-256 为 `000016998a8e0a4b5d3f7cb483cbbaf456a98cafb66bb08cb96fae66d8698011`。
- 1,727,604 个有限评分输入中，修正后胜者和分数均与完整评选一致。单步换域模型在两组、三组输入中分别多找回 162、2,150 个解，三组仍漏 348 个。9,180 个额度输入、36,807 个写后注入点中未发现非法接纳或未恢复前缀。
- 该模型未接入 Volcano 代码。它不验证真实插件生命周期、错误补偿、浮点数、P9 与补救的联合作用、额外工作上限、无故障运行以外的早停等价性或生产性能。没有在本任务运行产品单测、lint、生成、端到端套件或 Kind。实施后按 [验收清单](ROLLOUT.md) 补齐。


## 独立评审与处置

| 评审方向 | 发现与处置 |
| --- | --- |
| 评分与搜索 | 评分早停需同时保留胜者和父级读取的值。已加入单独改变父级分数的反例。未触发的运行时错误不在等价保证之内 |
| 回调与交接 | 撤销信息须在状态写入前登记，交接前重验可发布成员的依赖。跨操作释放按持有量核销，进程重启以真实对象核对 |
| 回归与迁移 | 零请求回填与 6 核提名用例分开。单列 minResources 行为变化。保持诊断与补救独立，即使日志截断也不能改变搜索 |
| 最终复核 | 上述问题已落实到设计和验收清单。实际插件与线上性能仍需在实现后独立验证 |
