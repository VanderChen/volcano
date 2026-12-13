# 021　白盒评审验证记录

[返回白盒评审](REVIEW.md) · [归档索引](../README.md)

## 版本与复现

上游至被审提交共 67 个文件，增加 26,505 行、删除 269 行，包含测试。017 分享分支提交 `5116c916f1412cd5511670cd9969246ebef6ee3e` 与被审代码的 `pkg` 树相同，均为 `10e1c2541940e09adb76f244e846dc6f223a50f4`。基准辅助提交 `9723e8291b6715271fedec2c7b012fe0b8d15ce4` 相对上游只加两个测试文件。历史性能参照 [015 实验摘录](testdata/baseline/measurements.txt) 与 [017 指标定义](https://github.com/VanderChen/volcano/blob/5116c916f1412cd5511670cd9969246ebef6ee3e/docs/design/topology-scheduling-talk/measurements.md#L39)，本轮不重复跑性能基准。

### 原树与差分

评审使用 Go 1.27.3、linux/amd64。以下命令在本归档分支的仓库根目录执行。归档分支与 `17de98e05` 的调度器源码一致。命令使用临时工作目录和 overlay，保留原有测试。需具备 Git 历史、Go 工具链、jq 及可用的 systemd 控制组。每个测试命令在 16 GiB 内存上限内串行运行。部分探针专门触发失败断言，逐个运行并对照日志。

~~~bash
git rev-parse HEAD
git diff --stat 2006640ed 17de98e05
git diff --stat 2006640ed 9723e8291
input="$(realpath docs/archive/topology-audit-and-design/021-review/testdata)"
mkdir -p "$PWD/_output"
work=$(mktemp -d "$PWD/_output/review021.XXXXXXXX")
p=pkg/scheduler/actions/allocate
mkdir -p "$work/base"
review021_run() {
  uptime && nproc && free -g && df -h / &&
  awk -v n="$(nproc)" '$1+8>=0.85*n {exit 1}' /proc/loadavg &&
  awk '/MemTotal:/ {t=$2} /MemAvailable:/ {if ($2<0.15*t+16*1024*1024) exit 1}' /proc/meminfo &&
  df -P / | awk 'NR==2 && $5+0>=85 {exit 1}' &&
  systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- \
    timeout -k 15s 480s env GOFLAGS=-p=4 GOMAXPROCS=8 "$@"
}
review021_run go test -count=1 -v ./pkg/scheduler/actions/allocate \
  ./pkg/scheduler/plugins/group-topology-affinity ./pkg/scheduler/plugins/network-topology-aware \
  ./pkg/scheduler/plugins/gang ./pkg/scheduler/framework ./pkg/scheduler/api ./pkg/scheduler/metrics
git archive 2006640ed -- go.mod go.sum pkg staging third_party cmd | tar -xf - -C "$work/base"
git show "9723e8291:$p/hypernode_search_test.go" > "$work/p1_test.go"
jq -n --arg f "$work/base/$p/compare_test.go" --arg t "$input/compare_test.go" \
  --arg help "$work/base/$p/hypernode_search_test.go" --arg p1 "$work/p1_test.go" \
  '{Replace:{($f):$t,($help):$p1}}' > "$work/base.json"
for name in compare diagnosis; do
  jq -n --arg f "$PWD/$p/${name}_test.go" --arg t "$input/${name}_test.go" \
    '{Replace:{($f):$t}}' > "$work/$name.json"
done
for i in base compare; do
  jq --arg t "$input/plan_test.go" '.Replace[(.Replace|keys[0]|sub("compare_test";"plan_test"))]=$t' \
    "$work/$i.json" > "$work/plan-$i.json"
done
pattern='^TestAllocate(CandidateCompetition|NominatedNodeGroupLimit)$'
review021_run env REVIEW_BASE=1 go -C "$work/base" test -count=1 -overlay "$work/base.json" -v -run "$pattern" "./$p"
review021_run go test -count=1 -overlay "$work/compare.json" -v -run "$pattern" "./$p"
review021_run go test -count=1 -overlay "$work/diagnosis.json" -v \
  -run '^Test(AllocateUnresolvedTierNames|RankHyperNodesRepeatedResourceScores)$' "./$p"
pattern='^TestAllocate(PlanAfterLimitChange|FailedReplayOccupancy)$'
review021_run env REVIEW_BASE=1 go -C "$work/base" test -count=1 -overlay "$work/plan-base.json" -v -run "$pattern" "./$p"
review021_run go test -count=1 -overlay "$work/plan-compare.json" -v -run "$pattern" "./$p"
~~~

- [原树 7 包](testdata/scoped.log) 均通过，共 386 个顶层 PASS，allocate 耗时 51.263 秒。[首次构建上游快照](testdata/base-setup.log) 漏了 cmd，补齐后才做正式比较。
- [compare_test.go](testdata/compare_test.go) 对应 [上游](testdata/base.log) 和 [最终](testdata/compare.log)。[diagnosis_test.go](testdata/diagnosis_test.go) 对应 [最终](testdata/diagnosis.log)。[plan_test.go](testdata/plan_test.go) 对应 [上游](testdata/plan-base.log) 和 [最终](testdata/plan-compare.log)。这五次外部探针都以断言失败退出 1，故意保留了对“原可行方案能够成功、不得超限、不得残留、不得静默跨界、固定输入排名一致”的断言，未改动项目测试。三维浮点结果计数可随运行变化。
- 可重复命令中的水位检查还给重任务预留 8 个 CPU 和 16 GiB。实际运行前的水位见各日志。未运行仓库全量测试、race、lint、生成器或 E2E。任务无实现改动，以上结果不能视为修复验收。

### 组内任务顺序实验

[order.sh](testdata/order.sh) 引入 004、015 的测试工具和 [外部探针](testdata/order_test.go)。先构建一次测试程序，再分 60 个进程，每次 100 个种子，进程级 timeout 和整个命令的 cgroup 如上。原执行退出 0。归档脚本从同级 `baseline/` 读取辅助文件。[日志](testdata/order.log) 与 [原始数据](testdata/order/) 均保留。以下重跑写入新目录。

~~~bash
sample=$(mktemp -d "$work/order-sample.XXXXXXXX")
cp "$input/order_test.go" "$sample/"
review021_run bash "$input/order.sh" "$sample"
jq -s -f "$input/distinct-order.jq" "$sample"/order/*.jsonl
jq -s -f "$input/alignment.jq" "$sample"/order/*.jsonl \
  "$input/baseline/mixed-all.jsonl"
~~~

[全样本汇总](testdata/order-summary.json) 包含随机抽到同一规格的任务。正文采用 [至少两种不同规格](testdata/distinct-order-summary.json) 且路由到域搜索的子集。判定口径、未命中种子和成功落位差异见 [distinct-order.jq](testdata/distinct-order.jq)。[历史对齐](testdata/alignment.json) 的 149 条原始落位和层级均一致。

历史对照仅存入 015 的 1,200 个全开样本中 [核对脚本](testdata/alignment.jq) 使用的字段。可直接对 `$input/order/*.jsonl` 做同样的汇总，无需重新构建调度器。

### Kind 运行记录

2026 年 12 月 12 日在独立远程主机完成 [最终实验](testdata/kind5/run.log)。共 4 组恢复和 8 组跨域及配置对照。前四次准备分别遇到队列尚未初始化、YAML 解析、Docker 网络和镜像架构问题，未计入结果。这里收录最终一轮的实验材料。

最终使用的 [Kind 配置](testdata/kind5/kind.yaml) 为 1 控制面与 3 worker，Kubernetes **v1.37.0 linux/amd64**。开始时远端 16 CPU、31 GiB 内存中可用 30 GiB、根盘 7%、Kind 节点 0。inotify 从 128 临时调整至 256，创建前使用 23，部署后 134。运行脚本逐步检查水位，退出恢复原值。

| 构建 | 调度器标签与实际运行的 imageID |
| --- | --- |
| 上游 | [2006640ed881e632119eedb9d3fac82819402301](testdata/kind5/base-image.txt)　`sha256:b190ac7f44eafe3130e95515c65c6e4c1b8595ab5828bb113d5e174be22b1d59` |
| 被审 HEAD | `volcanosh/vc-scheduler:dev-021-ikhybg`　`sha256:0238c600253870691721f830be88e3fa4868f707891bd8b98981b2e1a2b2fa32`，逐个核对 [off](testdata/kind5/off-image.txt)、[rank](testdata/kind5/rank-image.txt)、[all](testdata/kind5/all-image.txt) |

预热的上游镜像作为对照，控制器和 webhook 固定为上游。被审二进制来自本地未改动的 HEAD，与前两次构建的 SHA-256 一致，为 `42910ab405f93399979ef6949c8095f5501bdb7acf93bdea8ef969aae556bd9b`。先核对远端架构再编译，Kind 建立后核对节点架构，使用 `docker import` 和 `kind load docker-image`。主机 Docker 镜像 ID 与容器运行时报告的 imageID 分开记录，见 [构建记录](testdata/prepare-cpu.log) 和 [集群日志](testdata/kind5/run.log#L54)。

[实验脚本](testdata/kind5/script.sh) 记录了实际创建、安装、调度与清理命令。它会创建独立网络、导入镜像，并在 inotify 上限为 128 时临时调至 256，在退出时恢复。仅应在获准调整该项配置、满足资源条件的隔离验证主机上复现。脚本来自当时的实验，归档分支不会自动运行它。

- 基于 `17de98e05` 的源码构建 `CGO_ENABLED=0 GOOS=linux GOARCH=amd64 GOFLAGS=-p=4 GOMAXPROCS=2 go build -o vc-scheduler ./cmd/scheduler`。将上游 `2006640ed881e632119eedb9d3fac82819402301` 对应的 scheduler、controller-manager、webhook-manager 三个镜像一起导出为 `base.tar`。准备 linux/amd64 的 BusyBox 1.36、Helm 及脚本指定的 Kind 节点镜像。
- 建立空的 `/tmp/volcano-review021.XXXXXXXX` 临时目录，把二进制、镜像包与 `helm` 放在根目录。将被审版本的 `installer/helm/chart/volcano` 放到 `chart/`，复制 [模板与清单](testdata/baseline/kind/) 的内容到临时根目录，再将 [启动脚本](testdata/kind5/script.sh) 复制为临时根目录下的 `script.sh`。执行 `sha256sum helm base.tar vc-scheduler > SHA256SUMS`，并新建空的 `kind5/`。归档不包含二进制、镜像包和主机访问配置。
- 在该临时目录中运行已核对的脚本，参数为 `kind5`。当时用 `systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- timeout -k 75s 760s env GOFLAGS=-p=4 GOMAXPROCS=8 bash ./script.sh kind5` 限制资源。脚本会按新建集群的节点名重新生成树和工作负载，避免复用旧的 nodeName。

每种配置依次应用 [base](testdata/kind5/base-config.yaml)、[off](testdata/kind5/off-config.yaml)、[rank](testdata/kind5/rank-config.yaml)、[all](testdata/kind5/all-config.yaml)。[节点](testdata/kind5/nodes.json)、[HyperNode](testdata/kind5/tree.yaml)、[对端](testdata/kind5/peer.yaml)、[部分运行的作业](testdata/kind5/recovery.yaml) 和另四种清单、Pod、PodGroup、事件及调度器日志都在 [kind5](testdata/kind5/)。本轮未重启正在运行的业务，未进行真实硬件性能或运行时删层演练。每项结果与观察时长见 [评审第 3 节](REVIEW.md#L121)。

[退出日志](testdata/kind5/run.log#L392) 显示 4 个节点、临时镜像与独立网络已删除，inotify 恢复到 128，剩余 Kind 节点 0。取回文件按 [远端校验和](testdata/cpu-files.sha256) 复核，检查无本任务资源残留并移除远端专属目录，见 [清理记录](testdata/cpu-cleanup.log)。
原始集群快照清单可在 `021-review/testdata/` 下执行 `sha256sum -c cpu-files.sha256` 复核。清单覆盖 65 份文件，运行日志和脚本单独保留。清单内的原始日志保留了调度器输出的行尾空格，清单外部分日志整理了缩进、行尾空格与本地路径。白盒探针与原始日志均来自 021，未在本次归档时重跑。
