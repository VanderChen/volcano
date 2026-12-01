# Scratch harness of the P6 review fixes

Not part of the commits. The test files were copied into `pkg/scheduler/actions/allocate/` of the worktree for a run and
removed again; they use the fixtures of the test files at `d8a41c4db`. They replace the files of the same name in
`../../scratch-harness/`, which belong to the tip before the review.

| File | What changed or is new |
|---|---|
| `zz_scratch_test.go` | scenarios can hold pods that are terminating on several nodes (`releasing`) and can build the job without SubGroup policy (`plain`) |
| `zz_scratch2_test.go` | `SCRATCH_TERM=sixth` puts a terminating pod on about one node in six; the result of a run is classified as bound, waiting or unplaced, and `TestScratchRandom` counts the pairs of classes with the switch off and on |
| `zz_scratch3_test.go` | `SCRATCH_PLAIN=1` dumps jobs without SubGroup policy |
| `zz_scratch8_test.go` | as used for `cache-differential.txt` |
| `zz_scratch10_test.go` | new: `TestScratchPlainJobs`, jobs without SubGroup policy with the switch on against off |
| `gates.sh` | the script that produced the gate logs, the forced-on logs, `off-path-equals-6cbb5f4c3.txt` and `cache-differential.txt` |
| `bench.sh` | the script that produced `benchmark.txt`; "before" replaces `rank_verify.go` and the benchmark file by those of `0edb15aad` through `go test -overlay` |
