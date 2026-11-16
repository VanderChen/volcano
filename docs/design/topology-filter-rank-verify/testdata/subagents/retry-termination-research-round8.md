# Round 8：重排/修复式搜索的结束条件——文献与同类系统（社区与产品研究）

> 范围：回答 "为什么会有一个 hard code 的重试次数" 所对应的问题——成熟系统与文献里，重试/回溯/修复循环是靠"问题结构自然结束"，还是靠"常数/配置次数"？
> 约定：只用一手来源（源码固定 tag/commit、官方文档、KEP、论文原文/出版社元数据）。无法核实处明确标注 **[未核实]**。凡属我自己的推理，标注 **[推断]**。
> 版本固定：Kubernetes `v1.37.2`（kubernetes/kubernetes）；KEP 仓库 `kubernetes/enhancements@72907dea`；Kueue `v0.20.5`（最新为 v0.20.6，沿用前几轮 pin）；Slurm `slurm-26-05-6-1`；YuniKorn `yunikorn-core v1.10.0`；Volcano `volcano-sh/volcano@d423e427c`；KAI-Scheduler `2305acfc`（v0.19.0）；Koordinator `989ca85c`（v1.8.0）。
> 编号说明：R 编号按主题分配，**全文唯一但不按出现顺序严格递增**。索引：文献 R1（SWO）、R2–R5（CSP 排序 / LDS）、R6–R8（装箱/匹配）、R21–R22（重启/结构界）；系统 R9（k8s）、R10（KEP-4671/5732）、R11（Kueue）、R12（Volcano）、R13–R14 与 R17（Slurm 回填 / tree / common_topo）、R18（YuniKorn）、R15（Borg）、R16（KAI / Koordinator）；状态语义 R19；默认序 R20。
> 链接前缀简写：
> - `K8S` = `https://github.com/kubernetes/kubernetes/blob/v1.37.2/`
> - `KEP` = `https://github.com/kubernetes/enhancements/blob/72907dea/keps/sig-scheduling/`
> - `KUEUE` = `https://github.com/kubernetes-sigs/kueue/blob/v0.20.5/`
> - `SLURM` = `https://github.com/SchedMD/slurm/blob/slurm-26-05-6-1/`
> - `YK` = `https://github.com/apache/yunikorn-core/blob/v1.10.0/`
> - `VC` = `volcano-sh/volcano@d423e427c`（本地 `git show d423e427c:<path>` 核对）

---

## 1. 结论摘要

1. **两类做法都有成熟先例，适用条件不同。** "结束条件由问题结构决定"出现在：有限枚举（k8s 的 placement 列表、Volcano 的 gradient/HyperNode/SubJob 循环）、进度单调的循环（Slurm 的 `Stalled` 退出、Slurm 逐节点移除重试）、以及迭代加深型的完备搜索（Limited Discrepancy Search：迭代数 = 树深度，最后一轮穷举，"保证无解时也终止"）。**配置/常数次数**出现在：优化式启发式（Squeaky Wheel Optimization：固定迭代数，论文自认会陷入循环）、队列/回填/抢占的"尝试多少个"（Slurm `bf_max_job_test=500`、YuniKorn `maxPreemptionsPerQueue=10`）、以及抽样（k8s `percentageOfNodesToScore` 的随规模公式，下限 5%/100 节点）。
2. **最贴近本设计的先例是 Slurm `common_topo_eval_nodes`**：首轮正常选，失败后"为避免 knapsack 问题，逐个移除低资源节点再试"，循环以 `idx < res_cnt` 结束——**重试次数 ≤ 候选节点数，无任何配置项**（R17）。结构与"阶梯式重排 + 自然结束"同构：先正常，后修复，修复步数由实例规模封顶。
3. **文献中没有找到** "把失败变量提到最前并保持提升集合有序"的专有名称；最近的是 SWO 的 blame→move-forward（无终止保证）和 CSP 的 last-conflict（LC）"testing-set"。**阶梯式（|P| 严格增长 ⇒ ≤ k 次）的终止论证是标准单调度量论证，但我没有在文献中找到同样的算法**；本设计的终止性应当由自己证明，不能引用文献背书 **[推断]**。
4. **SWO 原文明确承认循环**（JAIR 1999 p.358、p.362），并用随机化 + 周期性重启 + 固定迭代数（实验为 1000）绕开——这正是原设计 "N=4 + 重复序即停" 的来源类型；阶梯式用 P 的单调增长取代了"检测重复序"。
5. **完备性必须谨慎表述**：KEP-4671 对 k8s 的默认算法明确写 "may fail to find a valid placement that could have been discovered by processing the group's pods in a different order"，同构组"期望能找到"，异构组"不保证"（R10）。FFD "大者优先"有 11/9 OPT+6/9 的一维紧界（Dósa 2007），但多维请求需选标量化方式，Panigrahy 等（2011）只给经验结论（R7）。
6. **需要额外保护的点**：阶梯消除了"重试次数"，但单个 Job 的总试放次数 = 候选域数 D × (≤ k+1)。成熟系统对"整轮工作量"几乎都另设时间/数量上限（Slurm `bf_max_time`、YuniKorn `preemptAttemptFrequency=15s`、k8s 抽样）；**唯一没有上限的是 k8s v1.37.2 的 placement 枚举**（未见上限，R9）。
7. **"搜索未完成"状态的先例**：YuniKorn 把 "Preemption max attempts exhausted"（放弃）与 "Preemption does not help"（不可行）作为不同的 AllocationLog 原因（R19）；KEP-4671 计划对"无法保证找到 placement 的特性"给出区别于普通 Unschedulable 的失败原因（R10，**仅计划，v1.37.2 代码里是 TBD**）。采用自然结束后，"预算耗尽"这一状态消失，但"本算法不保证完备"的措辞仍有 k8s 先例。
8. **默认顺序 vs 失败后重排**：没有找到任何系统默认按"约束紧度"给 SubGroup/PodSet 排序（Kueue 按 spec 顺序，KAI 按 allocation ratio，k8s 按 priority/attempts/timestamp）；唯一的"默认大者优先"是 KEP-4671 的 *未来* 方向（R10）。"先正常后修复"则有 Slurm（R17）、SWO/LC（R1、R3）先例。

---

## 2. 文献

### 1a. Squeaky Wheel Optimization（SWO）

**R1. SWO 靠"极限/可接受解"结束，自认会循环，没有结构性上界。**
- 来源：Joslin & Clements, "Squeaky Wheel Optimization", *JAIR* 10 (1999) 353–373, DOI 10.1613/jair.561。全文：<https://jair.org/index.php/jair/article/download/10231/24345>（页码为文内页脚）。
- 摘要："This Construct/Analyze/Prioritize cycle continues until some limit is reached, or an acceptable solution is found."（p.353 摘要；p.354 概述："cycle repeats until a termination condition occurs"）。
- Prioritizer（p.354）：被"责备"（blamed）的元素向前移动，责备越大移动越远——即"move toward front"，而非固定提升集合。
- 循环（p.355）：继续运行过最优点后，SWO 会 "enter a short cycle, alternating between the last two schedules. We address this by introducing some randomization in the prioritizer."
- p.358："This does not guarantee that SWO will not become trapped in a small cycle … we have introduced small amounts of randomness … We also restart SWO periodically with a new initial sequence."
- p.359：实验中运行 "for a fixed number of iterations"；p.365："SWO terminated after 1000 iterations. IG terminated after 1000 iterations without improvement."
- p.362：SWO "is open to getting trapped in a cycle, and restarts are used as a means to escape them"；重启 cutoff 试过 10–1000 次迭代，引 Gomes, Selman & Kautz 1998。
- **结论**：SWO 是**优化**启发式，终止 = 常数迭代上限/可接受解；论文没有完备性或终止性保证，也没有"检测序列重复即停"的结论。本设计 "序列重复即停"属于自己的补强。

### 1b. CSP 变量排序（fail-first、dom/wdeg、last-conflict）

**R2. Fail-first / MRV 是树搜索内部的排序原则，完备性来自回溯。**
- Haralick & Elliott, "Increasing tree search efficiency for constraint satisfaction problems", *Artificial Intelligence* 14(3):263–313, 1980。开放副本：<http://www.haralick.org/journals/haralick_elliot.pdf>。
- 原则语句："To succeed, try first where you are most likely to fail"（摘要与 §1）；§5 讨论"选取剩余标签最少的单元作为下一个单元"以及在每个树分支内**动态**改变搜索顺序。
- 这是 MRV 的出处，也是"最受约束者优先"的理论依据。但它是**在完备回溯树里**决定分支顺序，不改变终止性（树有限）。

**R3. Last-conflict（LC）：把"最近导致死路的变量"提到最前，完备性继承自 DFS，规模参数是常数 k。**
- Lecoutre, Saïs, Tabary, Vidal, "Reasoning from last conflict(s) in constraint programming", *AIJ* 173(18):1592–1614, 2009。HAL 预印本：<https://hal.science/hal-00868108v1/file/lcAIJ.pdf>（PDF 页码）。
- p.4 定义："The last assigned variable X before reaching a dead-end becomes in priority the next variable to be selected as long as the successive assignments that involve it render the network inconsistent … the variable ordering heuristic is violated, until a backtrack to the culprit decision occurs."
- p.22 广义 LC(k)：把变量加入 "testing-set"，"the maximal size of a testing-set is limited by k"，等价于"对小子树的完备局部探索"；p.37：可嫁接到任何基于深度优先的搜索 "without any additional cost in space"。
- **与本设计的关系**：LC(k) 的 testing-set 是最接近"提升集合 P"的概念，但它的上界是**参数 k**，完备性来自外层 DFS，而非重排本身。**没有找到**对 "promote failed variable, keep promoted ones ordered" 的专有名称。

**R4. dom/wdeg：失败计数加权，同属 DFS 内的启发式。**
- Boussemart, Hemery, Lecoutre, Saïs, "Boosting systematic search by weighting constraints", ECAI 2004, pp.146–150。**[未核实全文]**：PDF 站点不可达（cse.unl.edu 失败、frontiersinai.com 404），摘要仅来自搜索结果摘录——"weights increase whenever the associated constraint is violated during search"，用于深度优先 MAC 系统搜索。
- LC 论文 p.8 对 dom/wdeg 的描述：每约束一个计数器，每当该约束牵涉死路就加一。
- 终止/完备性由外层系统搜索提供，dom/wdeg 本身不声称终止性。

**R5. Limited Discrepancy Search（LDS）——"迭代放宽 + 最后一轮穷举"，迭代数由深度决定。**
- Harvey & Ginsberg, "Limited Discrepancy Search", IJCAI-95。PDF：<https://www.ijcai.org/Proceedings/95-1/Papers/080.pdf>（引文取自 PDF 第 608 页前后；起止页码 [未核对]）。
- 原文："The first iteration, with a limit of zero discrepancies, is just like 1-samp. The next iteration searches all possibilities with at most one discrepancy, and so on."
- 原文："[when z] reaches d, the maximum depth of the tree, LDS-PROBE searches the entire tree exhaustively. Thus the search is guaranteed to find a goal node if one exists and is guaranteed to terminate if there are no goal nodes."
- 原文："the number of nodes expanded by LDS with a discrepancy limit of z is bounded by d^{z+1}"。
- **价值**：这是"结束条件由结构（深度 d）决定"而不是"配置次数"的经典先例；其轮数 = d+1，正如阶梯的轮数 ≤ k+1。但注意 LDS 的最后一轮是指数级穷举，阶梯不是穷举——阶梯用多项式的轮数换来的是**不完备**。

### 1c. 装箱 / 指派 / 匹配

**R6. FFD "大者优先"的保证（一维）。**
- Johnson, Demers, Ullman, Garey, Graham, "Worst-case performance bounds for simple one-dimensional packing algorithms", *SIAM J. Comput.* 3(4):299–325, 1974, DOI 10.1137/0203025。摘要：FF/BF ≤ 17/10·L*+2；"if L is in decreasing order … neither algorithm will use more than 11/9·L*+4 bins"，且基本紧。
- Dósa, "The Tight Bound of First Fit Decreasing Bin-Packing Algorithm Is FFD(I) ≤ 11/9 OPT(I) + 6/9", ESCAPE 2007, LNCS 4614, pp.1–11, DOI 10.1007/978-3-540-74450-4_1（摘要核实）。
- 这些是**一维**界；对我们的"larger request"需要多资源标量化，见 R7。

**R7. 多维（向量）装箱：没有 FFD 的 11/9 保证，"larger" 的定义需要选择，结论是经验性的。**
- Panigrahy, Talwar, Uyeda, Wieder, "Heuristics for Vector Bin Packing", ESA 2011（Microsoft Research）：<https://www.microsoft.com/en-us/research/wp-content/uploads/2011/01/VBPackingESA11.pdf>。检索摘录（未通读全文）："In multiple dimensions, any definition of 'largest' will lead to a generalization of FFD."；"We identify which FFD variants work best in most cases and show that our new heuristics usually outperform FFD-based heuristics"——**经验评估**，非保证。
- 含义 **[推断]**：设计里"larger request first"在多资源（CPU/GPU/内存）下必须指定标量化（如主导资源份额或字典序）；不能引用 Dósa 的 11/9 界为其背书。

**R8. 嵌套/层次（laminar）约束与精确多项式替代方案。**
- 拉米纳（laminar）族的定义：Fife & Oxley, "Laminar matroids", *European J. Combin.* 62 (2017) 206–216, arXiv:1606.08354（定义取自检索摘录：任意两相交集合必有包含关系；容量函数 c 下 {I : |I∩A| ≤ c(A) ∀A} 构成拟阵）。
- 拟阵上的贪心最优性：Edmonds, "Matroids and the greedy algorithm", *Math. Programming* 1 (1971) 127–136, DOI 10.1007/BF01584082（仅核实元数据，摘要不可得）。
- 凸二部图的贪心匹配：Glover, "Maximum matching in a convex bipartite graph", *Naval Research Logistics Quarterly* 14 (1967) 313–316（Crossref 摘要）："match objects a_i and b_j if they satisfy a local optimality criterion based on a ranking of currently unmatched objects. When no a_i and b_j remain that can be matched, the largest number of acceptable matches has been found."
- 嵌套（"inclusive"）处理集的并行机调度：Ou, Leung, Li, *Naval Research Logistics* 55 (2008) 328–338, DOI 10.1002/nav.20286（Crossref 摘要）："machines can be linearly ordered such that a higher-indexed machine can process all those jobs that a lower-indexed machine can process"；给出 4/3+ε 近似与 PTAS。Hwang, Chang, Lee, "Parallel machine scheduling under a grade of service provision", *Computers & OR* 31 (2004) 2055–2061（仅元数据）。
- 一般二部图最大匹配：Hopcroft & Karp, *SIAM J. Comput.* 2(4):225–231, 1973, DOI 10.1137/0202019——时间 ∝ (m+n)√n。
- **解读（带限制）**：这些文献说明 (i) 嵌套/区间资格结构下，按"局部最优准则"（排序）的贪心对**单位**实例是精确的（Glover）；(ii) 带容量的单位实例可用匹配精确求解；(iii) 一旦引入**非单位大小**，嵌套资格下最小化 makespan 的文献转向近似方案（Ou–Leung–Li 给出 4/3+ε 近似与 PTAS；摘要未明说 NP-hard，"一般实例是难问题"为我的 **[推断]**）。**我没有在上述来源中核实"窄限制者优先"这一具体规则的原文表述**（Glover 摘要只说"基于排序的局部最优准则"）；"narrower tier first 对单位/匹配实例完备"应引用本任务自己的 Theorem 6，而非这些论文 **[推断]**。

### 1d. 由实例规模或常数决定的重启/迭代界

**R21. Luby 重启：与实例无关的通用序列，适用于随机化 Las Vegas 算法。**
- Luby, Sinclair, Zuckerman, "Optimal speedup of Las Vegas algorithms", *Inf. Process. Lett.* 47(4):173–180, 1993, DOI 10.1016/0020-0190(93)90029-9；作者副本 <https://people.eecs.berkeley.edu/~sinclair/vegas.pdf>。摘要：通用策略 S_univ 的期望时间 T = O(l_A · log l_A)，且对任何通用策略在常数因子内最优。
- Gomes, Selman, Kautz, "Boosting Combinatorial Search Through Randomization", AAAI-98 pp.431–437（<https://www.cs.cornell.edu/selman/papers/pdf/98.aaai.boost.pdf>；摘要核实）：对**完备**搜索引入受控随机化，"provably eliminate heavy-tails to the right of the median"，倾向**短运行 + 重启**。
- **适用性 [推断]**：重启序列与实例大小无关，且只对**随机化**算法有意义；本设计的试放顺序是确定性的（由 P 唯一确定），重启论不适用；对本问题更相关的"结构性上界"是 LDS（R5）和单调集合增长。

**R22. 文献里"由结构派生"的界 vs "配置常数"小结**：LDS（轮数 = 深度 + 1，R5）；Hopcroft–Karp（阶段数 O(√n)，R8）；Slurm 的逐节点移除（≤ 候选节点数，R17）。"配置常数"：SWO 的 1000 次迭代（R1）、LC(k)（R3）。

---

## 3. 同类系统

### Kubernetes kube-scheduler（`v1.37.2`）

**R9. 周期内不回溯；节点抽样数随集群规模派生；placement 枚举没有上限。**
- `numFeasibleNodesToFind`：`K8S pkg/scheduler/schedule_one.go` L53–62 定义 `minFeasibleNodesToFind = 100`、`minFeasibleNodesPercentageToFind = 5`（注释均为 "semi-arbitrary"）；L864–893：节点数 < 100 则全查；百分比为 0 时取自适应公式 `50 − numAllNodes/125`，下限 5%；结果至少 100。**随规模派生 + 常数下限**。默认值 `DefaultPercentageOfNodesToScore = 0`（自适应）在 `pkg/scheduler/apis/config/types.go` L224–227。`findNodesThatPassFilters`（L779–790）：没有 score 插件/extender 时只找 1 个。
- 抢占候选数：`pkg/scheduler/apis/config/v1/defaults.go` L129–130、L180–184：`MinCandidateNodesPercentage = 10`、`MinCandidateNodesAbsolute = 100`；`pkg/scheduler/framework/plugins/defaultpreemption/default_preemption.go` L244–258 `calculateNumCandidates`：`n = numNodes*pct/100`，不足取 absolute，且不超过 numNodes。**配置项 + 规模比例**。
- Pod 组算法 `pkg/scheduler/schedule_one_podgroup.go`：
  - L556–652 `podGroupSchedulingDefaultAlgorithm`：按队列顺序逐 Pod 处理（循环 L605），**无回溯**；`PlacementFeasible` 插件在每个 Pod 前后运行，一旦不可行即早停。
  - L966–1066 `podGroupSchedulingPlacementAlgorithm`：Generate 插件产生 placement 列表，**每个 placement 都用默认算法试跑并回滚**（`AssumePlacement`/`ForgetPlacement`），收集结果后由 Score 插件选优。**我没有看到 placement 数量上限**（grep `maxPlacements` 等无结果）。全部不可行时（约 L1040）：`"0/%d placements are available, first placement status: …"`，状态为 Unschedulable。
  - `framework/plugins/topologyaware/topology_placement.go`：`GeneratePlacements` 按单一拓扑键 `Topology[0]` 把父 placement 的节点分组，每个域一个 placement——有限枚举。
  - L878–881：`// TBD: Add a message to status if the pod used features for which finding a placement cannot be guaranteed, such as heterogeneous pod group or using inter-pod dependencies.`（**尚未实现**）。
  - `pkg/scheduler/framework/types.go` L889–921 `PodGroupMemberPodsOrderingFunc`：priority 降序 → **attempts 降序**（注释："pods with higher attempts (i.e. older pods) should appear first"）→ timestamp → name。
- 结论：k8s 对"尝试多少次"的做法是——**不重试**（顺序单趟）；规模控制靠抽样公式（随规模）与候选数（配置 + 比例）。

**R10. KEP-4671 / KEP-5732：明确承认单趟顺序算法不完备，并预告"不保证"的专用失败原因。**
- KEP-4671：`KEP 4671-gang-scheduling/README.md@72907dea` L1146–1165：Pod 被分成同构子组，"These sub-groups are sorted in a consistent way using timestamps. In the future, sorting may use the size of the sub-group (larger groups first) to tackle the hardest placement problems early. Crucially, the ordering should be deterministic and stable"。
- 同文件 L1296–1331 "Algorithm Limitations"：默认算法 "may fail to find a valid placement that could have been discovered by processing the group's pods in a different order"；"the scheduler cannot exhaustively analyze all possible placement permutations"；同构组期望总能找到，异构组与有 inter-pod 依赖者**不保证**；计划在拒绝消息中 "explicitly indicate that the rejection may be due to the use of features for which finding an existing placement cannot be guaranteed … distinguishing it from a generic Unschedulable reason"（用于 Cluster Autoscaler/Karpenter 区分）。
- KEP-5732：`KEP 5732-topology-aware-workload-scheduling/README.md@72907dea` L167–168 非目标："complex multi pod dependency resolution with backtracking or parallel processing in the initial version"；L209–213 风险："We support only sequential processing of pods within a PodGroup, avoiding complex backtracking"；L850 复杂度 O(#pods × #nodes)。
- **含义**：上游 k8s 选择"不回溯 + 声明不完备 + 计划区分失败原因"，而不是"回溯 + 次数上限"。

### Kueue Topology-Aware Scheduling（`v0.20.5`）

**R11. 单趟、无回溯；首个失败的 PodSet 组即返回；终止由有限的"排序 → 选域 → 下钻"阶段决定。**
- `KUEUE pkg/cache/scheduler/tas_flavor_snapshot.go`：
  - L896–991 `FindTopologyAssignmentsForFlavor`：PodSet 按 `GroupKeyForPodSet` 分组，保持 `Spec.PodSets` 首次出现顺序（L917–928）；每组调用一次 `assignPodSetGroup`（L996–1013 → `findTopologyAssignment`）；**第一个失败组立即返回**（L943–944、L985–986）；已分配用量在组间累积。**无重排、无回溯。**
  - L1478–1492 算法概览：阶段 1 自底向上计算各域 pod/slice 数；阶段 2：(a) 按所选策略给域排序 (b) 在请求层级选取连续可容纳的域 (c) 逐层下钻、优化域个数 (d) 构造分配。
  - L1932–2000 `findBestFitDomain*`：选 count ≥ 所需的最小 count 域。L2190–2200 `useBestFitAlgorithm`/`useLeastFreeCapacityAlgorithm`（TASProfileMixed，KEP-2724；`pkg/features/kube_features.go` L150–158：TASProfileMixed 自 0.15 Beta 默认开）。L2534–2605 `sortedDomains`：BestFit 按 sliceCount 降序、podCount 升序、层值排序；LeastFreeCapacity 按 sliceCount 升序。
  - Leader/Worker 共置：`findLeaderAndWorkers`（L1078）在同一次 `findTopologyAssignment` 里共置；slice（`podset-slice-required-topology`）经 `sliceCount`/`buildSliceSizeAtLevel`（L1774）处理。
  - L861–868 `WithSimulateEmpty`：假设所有 TAS 工作负载被抢占后再求分配，用于区分"清空后能放下"与"现在放不下"——**与本设计"前置 SubGroup 在空域里也放不下 ⇒ 结束该域"的判据同类**。
  - 排序 PodSet：`pkg/scheduler/flavorassigner/flavorassigner.go` L334–393 用 `orderedgroups`（spec 顺序），**没有"最受约束优先"排序**。
- 常数先例（不同场景）：`pkg/features/kube_features.go` L219–222：`TASReplaceMultipleFailedNodes` "allows up to eight unhealthy nodes per Workload"——硬编码上限 8，用于节点替换（非放置搜索）。
- 失败消息：`L3062–3085 notFitMessage`："topology %q doesn't allow to fit any of %d pod(s)" / "allows to fit only %d out of %d"——单趟，没有"搜索未完成"状态。Kueue 的 flavor 分配有 Fit/Preempt/NoFit 三值（`flavorassigner.go` 约 L125–210，前几轮核实，本轮未复核）。

### Volcano（`d423e427c`）

**R12. allocate 内没有常数重试界；循环都在有限集合上，自然终止。节点数用 k8s 同款随规模公式抽样。**
- `VC pkg/scheduler/actions/allocate/allocate.go`：`allocateForJob`（L455–575）——L466 取 `HyperNodeGradientForJobFn`，L478 `for gradient, hyperNodes := range hyperNodeGradients` → 内层逐 hyperNode → L496 `for !jobWorksheetCopy.subJobs.Empty()`；SubJob 弹出，仅当本轮有进展且仍有剩余 task 时才压回；每个候选域都是试放后 `stmt.Discard()`（L540，dry-run）。SubJob 梯度循环同构：L606–646（L618 循环，L646 注释 "dry run in every hyperNode"）。
- `git grep` 搜 `maxRetry|retry|backtrack|budget` 在 `pkg/scheduler/actions` 下**无结果**（已核实）。backfill、reclaim 同样没有有界重试。
- 节点抽样：L945 与 L965 `numNodesToFind := util.CalculateNumOfFeasibleNodesToFind(...)`；`pkg/scheduler/util/scheduler_helper.go` L46–76 是 k8s 公式的拷贝（基线 `50 − n/125`，最低百分比/最低节点数取自选项）；默认值在 `cmd/scheduler/app/options/options.go` L51–53、L197–203：`minimum-feasible-nodes=100`、`minimum-percentage-nodes-to-find=5`、`percentage-nodes-to-find=0`（自适应）。
- 抢占：`pkg/scheduler/actions/preempt/preempt.go` L50–80 动作参数 `minCandidateNodesPercentage=10`、`minCandidateNodesAbsolute=1`、`maxCandidateNodesAbsolute=100`、`topologyAwarePreemptWorkerNum=16`（均可配置）；L605–621 `calculateNumCandidates`（比例 + 上下限钳制）；L629–631 随机偏移。
- SubJob 顺序：`pkg/scheduler/plugins/gang/gang.go` L165–189 `subJobOrderFn`——仅按 "是否 ready" 排序（均 ready 返回 0）；`allocate.go` L266–300 先把"满足 minSubJobs 所需的 subJob"（`requireSubJobs`）提前，再用 `SubJobOrderFn`。priority 插件（`priority.go` L91–109）按优先级。**没有按"约束紧度"排序。**

### Slurm（`slurm-26-05-6-1`）

**R13. 回填：常数 + 配置项 + 时间上限三重保护。**
- 文档 <https://slurm.schedmd.com/slurm.conf.html>：`bf_max_job_test` 默认 500（范围 1–1,000,000）；`bf_max_time` 默认等于 `bf_interval`（30 秒，最大 3600）；`bf_interval` 默认 30（最大 10800）；`bf_window` 默认 1440 分钟；`bf_max_job_part`/`bf_max_job_start` 默认 0（无限制）。
- 源码：`SLURM src/plugins/sched/backfill/backfill.c` L102 `BACKFILL_INTERVAL 30`、L116 `DEF_BF_MAX_JOB_TEST 500`、L209 `bf_max_time = BACKFILL_INTERVAL`、L747–782 解析。
- 分类：**配置化常数 + 时间上限**，作用对象是"本轮试多少作业"（工作量），不是"单个作业的修复步数"。

**R14. `topology/tree`：最佳匹配选叶交换机，循环靠"无进展即停"自然结束。**
- 文档 <https://slurm.schedmd.com/topology.html>："identify the lowest level switch in the hierarchy that can satisfy a job's request and then allocate resources on its underlying leaf switches using a best-fit algorithm"；block 插件选能容纳的最小 block 层。
- 源码 `SLURM src/plugins/topology/tree/eval_nodes_tree.c`：`_eval_nodes_topo`（L773+）用 `_topo_choose_best_switch` 选交换机；L1281–1287：`prev_rem_nodes = rem_nodes + 1; … if (prev_rem_nodes == rem_nodes) break; /* Stalled */`；`_eval_nodes_dfly` 同样（L648–652）。失败时 L1356 设置 `eval_action = EVAL_ACTION_RETRY_HINT`；`SLURM src/interfaces/topology.h` L149–155 `eval_action_t` = NONE/BREAK/RETRY/RETRY_HINT/RETRY_DEFAULT。
- 分类：**自然终止（进度单调）**。

**R17. `common_topo_eval_nodes`：首轮失败后"逐节点移除再试"，循环次数 ≤ 候选节点数，无配置项（最贴近本设计）。**
- `SLURM src/plugins/topology/common/common_topo.c`：
  - L341–343：首轮成功/不支持/拓扑配置不可用则直接 `goto fini`。
  - L346–349 原文注释："This nodeset didn't work. To avoid a possible knapsack problem, incrementally remove nodes with low resource (product of CPU and GPU count if using GPUs, otherwise the CPU count) and retry"。
  - L358 `do {` … L450 `} while (idx < res_cnt);`：按 `_cmp_res`（L84，`avail_res_prod` 升序）排序后每次清除一个低资源节点（L440 前后：`bit_clear(orig_node_map, …); --rem_nodes; idx++`）；遇 `EVAL_ACTION_BREAK`、`idx == res_cnt` 或成功即退出。
  - 因此重试次数 ≤ `res_cnt`（候选节点数），**不是常数也不是配置**。
- 要点：(i) "先正常、失败后再修复"；(ii) 修复序按单一确定性键（资源升序）；(iii) 每步缩小问题（`rem_nodes` 严格递减）⇒ 自然终止。**本设计 "每次重试 |P| 增大" 与此同构**（一个是缩小候选集，一个是扩大提升集，都是单调度量）。

**Slurm het jobs 的组内排序、`sdiag` 的回填统计字段**：**[未核实]**（本轮未查）。

### YuniKorn（`yunikorn-core v1.10.0`）

**R18. 抢占尝试有常数上限（包级变量）+ 时间频率限制；gang 有超时。**
- `YK pkg/scheduler/objects/queue.go` L48：`maxPreemptionsPerQueue = 10`（注释 "maximum number of asks to attempt to preempt for in a single queue"）；是包级 `var`，**不读配置**；L1710 `preemptAttemptsRemaining := maxPreemptionsPerQueue`。
- `YK pkg/scheduler/objects/preemption.go` L37–38：`preemptAttemptFrequency = 15 * time.Second`（按 ask 的时间限频）、`preemptCheckConcurrency = 10`。
- `YK pkg/scheduler/objects/application.go` L55：`defaultPlaceholderTimeout = 15 * time.Minute`；官方文档 <https://yunikorn.apache.org/docs/user_guide/gang_scheduling>：`placeholderTimeoutInSeconds` "defines the reservation timeout for how long the scheduler should wait until giving up allocating all the placeholders"；`gangSchedulingStyle` Soft（默认，失败回退为普通调度）/Hard（超时即失败，不再重试）。
- 分类：**常数 + 时间**，对象是"尝试放弃前做多少次"，而非随工作负载派生。

### 其他系统

**R15. Borg（Verma et al., EuroSys 2015）：无回溯；用等价类、分数缓存与"relaxed randomization"控制工作量。**
- 论文：<https://storage.googleapis.com/gweb-research2023-media/pubtools/pdf/43438.pdf>（§3.2–3.4）。调度分"可行性检查 + 打分"两步，按优先级从高到低扫描、同优先级内轮转（"to ensure fairness across users and avoid head-of-line blocking behind a large job"）；"Equivalence classes … Borg only does feasibility and scoring for one task per equivalence class"；"Relaxed randomization … examines machines in a random order until it has found 'enough' feasible machines to score"——**"enough" 的具体数值论文未给出**。没有 SubGroup 排序/回溯的描述。这与 R9 的抽样类似：工作量上限靠"够了就停"。

**R16. KAI-Scheduler（`2305acfc`，v0.19.0）与 Koordinator（`989ca85c`，v1.8.0）。**
- KAI：`pkg/scheduler/actions/common/allocate.go` L62–67 对每个 NodeSet `stmt.Checkpoint()` / `stmt.Rollback(cp)`；L82、L339–343 `orderedMembers` 用 `ssn.SubGroupOrderFn`；**无成员重排重试**。`SubGroupOrderFn` 的实现"按 allocation ratio 而非约束紧度"来自前几轮核实，本轮未复核。
- Koordinator：`pkg/scheduler/plugins/coscheduling/core/network_topology_workflow.go` L42–45 FIXME（"no Bound member Pods / total number of Job member Pods is equal to the minimum number / pods have no other topological requirements"）；L88–93 `extension.SortPodsByIndex`；L148–160 一次 `PlacePods`。`network_topology_solver.go` 有 `sort.Slice`（L74、L381、L400），**排序键本轮未读 [未核实]**。

### 3.x 用户可见状态：不可行 vs 放弃

**R19. 区分"不可行"与"放弃"的先例。**
- YuniKorn `YK pkg/common/errors.go` L37–46：AllocationLog 原因含 `PreemptionDoesNotHelp`（"Preemption does not help"，不可行）、`PreemptionShortfall`（"Preemption helped but short of resources"）、`PreemptionPreconditionsFailed`、`PreemptionMaxAttemptsExhausted`（"Preemption max attempts exhausted"，**放弃**）；`application.go` L1667–1690 `tryPreemption`：remaining == 0 时日志 "Max queue preemption attempts exhausted" 并调用 `ask.LogAllocationFailure(common.PreemptionMaxAttemptsExhausted, true)`。→ **明确区分 "放弃" 与 "不可行"。**
- k8s `K8S staging/src/k8s.io/kube-scheduler/framework/interface.go` L56–76：`Unschedulable`（"it is possible that the pod can get scheduled after running other postFilter plugins"）vs `UnschedulableAndUnresolvable`（"other postFilter plugins like preemption would not change anything"）。这是"可能可解 / 确定不可解"的区分，但**并非**"放弃"语义。
- KEP-4671（R10）：计划增加区别于普通 Unschedulable 的失败原因；v1.37.2 代码里仍是 TBD。
- Kueue `notFitMessage`（R11）：只有"放不下/只能放 x/y"，无"未完成"；Slurm 作业 reason code 与 `sdiag`：**[未核实]**。
- 结论：有"放弃"状态的系统（YuniKorn）恰恰是用**常数上限**的系统；单趟系统（k8s、Kueue）没有该状态，只在文档层面声明"不保证"。

**R20. "默认最受约束者优先" vs "失败后重排"。**
- 默认序先例仅见：KEP-4671 "In the future … larger groups first"（R10，未来；`PodGroupMemberPodsOrderingFunc` 现为 priority → attempts 降序 → timestamp → name，R9）；FFD 的"先排序"是**算法定义本身**（R6）；MRV 是**每个树节点**重新选变量（R2）。
- 失败后重排先例：SWO（R1）、LC（R3，仅在死路后提升变量）、Slurm `common_topo_eval_nodes`（R17，首轮失败后才进入修复序）、k8s attempts 降序（跨周期"尝试过的靠前"，但动机是公平/年龄，非约束紧度）。
- 未发现任何系统在默认路径上按"约束紧度"排序 PodSet/SubGroup（Kueue spec 序，R11；KAI allocation ratio，R16；Volcano `subJobOrderFn` 仅看 ready，R12）。
- 含义 **[推断]**：若默认路径改为"最受约束者优先"，行为改变面大而且缺乏同类先例；"先正常、失败后修复"与 Slurm、SWO、LC 一致，兼容性论证更稳。

---

## 4. 对本设计的含义

### 4.1 支持"阶梯式重排 + 自然结束"的做法

1. **结构性终止有成熟先例**：LDS（轮数 = 深度 + 1，且"无解时保证终止"，R5）；Slurm 逐节点移除（次数 ≤ 候选节点数，无配置，R17）；Slurm/Volcano 的"无进展即停"（R14、R12）；k8s 对有限 placement 全量枚举（R9）。阶梯的 "每次重试 |P| 严格增大 ⇒ ≤ k 次重试/候选域" 属同一类单调度量论证（**终止性本身我没有在文献里找到现成定理，需由本设计自行证明，[推断]**）。
2. **"先正常、失败后修复"的先例**：Slurm（R17）、SWO/LC（R1、R3）。与当前设计"所有常规搜索失败后才重排"一致，不改变默认行为。
3. **修复序用单一确定性键**：Slurm 用资源升序（R17）；阶梯里 P 的排序键（"更窄的 tier 优先，再比请求大小"）也只依赖 P，因此"序 = f(P)"，P 不重复 ⇒ 序不重复，**避免 SWO 承认的循环**（R1：p.358/p.362）。这是对 SWO 不足的直接回应 **[推断]**。
4. **"larger first" 的方向有依据，但仅限一维**：FFD 紧界（R6）；KEP-4671 也把"larger groups first"列为未来方向（R10）。多资源需选标量化（R7）。
5. **"前置 SubGroup 空域也放不下 ⇒ 结束"** 与 Kueue `WithSimulateEmpty`（R11）同类。

### 4.2 提示需要额外保护的点

1. **阶梯消除了"重试次数"，但没有消除"总工作量"**：单 Job 试放次数 ≤ D × (k+1)（D = 候选域数，**[推断]**），每次试放本身还要做节点过滤/打分。几乎所有同类系统都在"整轮"层面另设上限：Slurm `bf_max_job_test=500` + `bf_max_time`（R13）、YuniKorn `maxPreemptionsPerQueue=10` + 15 s（R18）、k8s 与 Volcano 的节点抽样公式（R9、R12）。**唯一的反例**是 k8s v1.37.2 的 placement 枚举——未见上限（R9）。
2. 若保留一个运维保险阀，**先例倾向于用"整轮/整 Job 的时间或试放总数"而不是"重试次数"**（Slurm、YuniKorn 的时间项），并且应当把预算耗尽单列为可区分状态（R19，YuniKorn）。是否保留属于设计决策，**与设计 owner 的偏好（去掉 hard code）有张力**；这里仅陈述先例。
3. 阶梯每域最多 k 次重试，k 随 SubGroup 数增长；当 k 很大且候选域很多时，Σ 开销可能显著。k8s KEP-5732 用 O(#pods × #nodes) 声明复杂度（R10）；建议本设计同样给出 O(D·k·trial) 的上界说明 **[推断]**。

### 4.3 必须保留的限制

1. **不得声称完备**：KEP-4671 对同类问题明确写"不保证"（R10）。阶梯法在一般（非单位、异构）实例上是启发式；只有"单位/匹配"类实例才可引用自己的 Theorem 6；多资源大小排序没有保证（R7、R8）。
2. 精确替代：单位实例可用匹配（Hopcroft–Karp，R8）；非单位大小的一般实例，文献转向近似方案（R8，Ou–Leung–Li；难度判断为 **[推断]**）。
3. "窄限制者优先"的具体规则，在我检索到的论文摘要中**没有原文支持**（R8）；应由本设计自己的定理/实验支撑。

### 4.4 状态语义

- 采用自然结束后，"搜索未完成/预算耗尽"这一状态消失（只有"不可行"）；这与 k8s/Kueue 单趟系统一致，也避免了 YuniKorn 式"放弃"状态的歧义（R19）。
- 仍建议在文案里加"本算法在异构 SubGroup 上不保证找到已存在的放置"之类声明——有 KEP-4671 的先例（R10）；注意该声明在 k8s 里仍是**计划**而非已实现。
- 若引入时间保险阀，则必须新增"放弃"原因并与"不可行"区分（YuniKorn 先例，R19）。

---

## 5. 检索范围与空白

**已查**：SWO 全文（JAIR）；Haralick–Elliott 全文；Lecoutre 等 LC 论文（HAL 预印本）；LDS（IJCAI-95 PDF）；Dósa 2007 / Johnson 等 1974 / Hopcroft–Karp / Luby 等 / Gomes–Selman–Kautz 的摘要或元数据；Borg 论文调度章节；k8s v1.37.2 `schedule_one.go`、`schedule_one_podgroup.go`、`default_preemption.go`、配置默认值、`framework/types.go`、`topologyaware`；KEP-4671/5732；Kueue v0.20.5 `tas_flavor_snapshot.go`、`flavorassigner.go`、`kube_features.go`；Volcano `d423e427c` 的 allocate/preempt/options/scheduler_helper/gang；Slurm `slurm-26-05-6-1` 的 backfill、common_topo、eval_nodes_tree、文档；YuniKorn v1.10.0 的 queue/application/preemption/errors 与 gang 文档。

**未核实 / 空白（明确列出）**：
- Boussemart 等 ECAI 2004 全文不可达（仅有摘要摘录，R4）；Lecoutre 等 2007 nogood-restart、Minton 1992 min-conflicts、GSAT 的 `max_steps`/`MAX-FLIPS`：**未打开**。
- Edmonds 1971、Hwang–Chang–Lee 2004、Fife–Oxley 2017 的正文：仅元数据/摘录；Glover 1967 仅 Crossref 摘要，**没有核实"窄限制者优先"是否为其规则原文**（R8）。
- Panigrahy 等 2011 只读了摘要与片段（R7）。
- Haralick–Elliott 之后"promote failed variable, keep promoted variables ordered"的专有名称：**没有找到**（最接近 LC "testing-set"、SWO "blame/move-forward"）。
- Slurm het jobs 的排序、`sdiag` 回填统计、作业 reason code：**[未核实]**；Mesos/Omega/Firmament：**未查**（未发现需要的一手终止规则来源，也没有深入）。
- Kueue 官方 TAS 文档页面（kueue.sigs.k8s.io）未读；Kueue 三值 flavor 分配、KAI `SubGroupOrderFn` 的行为来自前几轮报告，本轮未复核；Koordinator `sort.Slice` 排序键未读。
- Borg 论文没有给出 "enough feasible machines" 的数值。
- Kueue 最新版本为 v0.20.6，本轮仍引用 v0.20.5（与前几轮保持一致）；两版差异未核对。
- Volcano 本地 HEAD 与 `d423e427c` 不同，所有 Volcano 引用均通过 `git show d423e427c:<path>` 核对；行号以该 commit 为准。

**文件/临时物**：本轮只通过标准输出读取外部资源，未创建临时文件或克隆；未创建 issue/PR/评论；仅写入本文件。
