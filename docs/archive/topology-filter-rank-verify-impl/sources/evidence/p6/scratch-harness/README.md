# Scratch harness of the P6 implementer

These test files are not part of the commits. They were copied into
`pkg/scheduler/actions/allocate/` of the worktree for a run and removed again; they use the fixtures of
`hypernode_search_test.go` and `rank_verify_test.go` at `0edb15aad`.

| File | Test | What it does |
|---|---|---|
| `zz_scratch_test.go` | `TestScratchCallbacks` | callback counts by number of zones; also `scratchScenario` and its fixture |
| `zz_scratch2_test.go` | `TestScratchRandom` | random scenarios of one job with SubGroup policy, switch on against off (`SCRATCH_SEED`, `SCRATCH_N`) |
| `zz_scratch3_test.go` | `TestScratchDump` | dumps every scenario for the key sets that exist at the starting commit (off path against `6cbb5f4c3`, run once on the tip and once with `go test -overlay` replacing the changed files by those of `6cbb5f4c3`) |
| `zz_scratch4_test.go` | `TestScratchDRA` | a pod with a ResourceClaim in a job with SubGroups |
| `zz_scratch5_test.go` | `TestScratchPipelined` | a candidate in which the job can only wait |
| `zz_scratch6_test.go` | `TestScratchFailing` | reports of a job that fits no candidate |
| `zz_scratch7_test.go` | `TestScratchLeftover` | tasks left over by the kept trial |
| `zz_scratch8_test.go` | `TestScratchCache` | what the unschedulable job cache records, switch on against off |
| `zz_scratch9_test.go` | `TestScratchOne` | one scenario with the log of the search (`SCRATCH_ON=1` adds the switch, `SCRATCH_V` is the klog verbosity) |
