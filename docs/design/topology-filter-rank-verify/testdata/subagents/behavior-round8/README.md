# behavior-round8：第八轮行为与回归分析的探测

报告：`../behavior-regression-analysis-round8.md`。这里只有探测源码、运行脚本和日志；产品代码没有改动，worktree 里没有写入任何文件（探测通过 `go test -overlay` 加入）。

| 路径 | 内容 |
| --- | --- |
| `build_r8.sh` | 用 overlay 把 `../../probes/<目录>` 和本目录的探测编译成 allocate 包的测试二进制。环境变量：`VC_R8_WORKTREE`（默认 `/tmp/vc-r8-bh`）、`VC_R8_DIRS`、`VC_R8_EXTRA`；第二个参数可以替换 `scope_repair.go` |
| `run_r8.sh` | 在独立进程里跑一个测试，`ulimit -v 32000000` |
| `probes/zz_r8_a_perseed_test.go` | A1：预算 4 与阶梯逐种子对照 |
| `probes/zz_r8_b_edge_test.go` | B1–B7 边界情况；C1、C2 不可调度缓存的记录；D1 提前停止的占比；D2 只换并列轮次重跑 |
| `probes-main/zz_r8_main_cache_test.go` | M1：未修改的 main 上，被总量筛选去掉的域不留拒绝记录 |
| `probes-variant/zz_r8_e_variant_test.go` + `variants/scope_repair_r8_variant.go` | E1、E2：只在 overlay 里存在的对照变体（重复顺序的计数；"最近被挡的在前、终止条件同阶梯"；按主导份额比较请求量）。不属于原型补丁 |
| `logs/` | 各次运行的输出 |

复现：

```bash
cd issues/features/004-topology-scheduling-refactor-reexamination-IP/subagents/behavior-round8
mkdir -p bin
./build_r8.sh bin/b.test                                    # A、B、C、D
VC_R8_EXTRA="probes probes-variant" ./build_r8.sh bin/e.test variants/scope_repair_r8_variant.go   # E
VC_R8_WORKTREE=/tmp/vc-r8-up0 VC_R8_DIRS=common VC_R8_EXTRA=probes-main ./build_r8.sh bin/m.test  # M（未修改的 main）

./run_r8.sh bin/b.test TestR8A1PerSeed logs/a1-planted6.log VC_R8_FAMILY=planted6
./run_r8.sh bin/b.test TestR8C1CacheRecordAfterLadder logs/TestR8C1CacheRecordAfterLadder.log
./run_r8.sh bin/e.test TestR8E1Rules logs/e1-planted6.log VC_R8_FAMILY=planted6
VC_R8_WORKTREE=/tmp/vc-r8-up0 ./run_r8.sh bin/m.test TestR8M1MainCacheRecordSkipsFilteredDomain logs/TestR8M1MainCacheRecordSkipsFilteredDomain.log
rm -rf bin gotmp                                            # 用完删除
```

`VC_R8_FAMILY` 的取值：`mixed`、`contention`、`planted6|12|24|36`、`perturbed6|12|24|36`。每个进程只跑一个族。
36 个子组的两个族剔除了 Pod 数超过 96 的场景：测试框架的事件记录器容量是 100 且没有消费者，一个会话里有 100 个以上的 Pod 调度不了时 `CloseSession` 会一直阻塞。
