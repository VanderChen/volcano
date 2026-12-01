# Harness of P5 (the decision record)

Not part of the repository. Everything here ran in scratch worktrees under
`<workspace>/.015-p5-scratch/` (removed at the end of the phase): `base` at the base commit, `tip`
at the P5 tip, `gates` and `mut` for the gates and the mutation list.

| file | what |
| --- | --- |
| `zz_p5_gen_test.go` | the generator of scenarios of the P9 harness (`evidence/p9/harness/`), renamed, and `TestP5Dump`: every scenario runs one session for each argument set on a scheduler cache of its own with a status updater and an event recorder that record; the dump holds the state of the jobs and nodes, every status write and event, the callback counts and the hash of the V(5) logs of the action. Copy it into `pkg/scheduler/actions/allocate/` of both trees. |
| `zz_p5_diff_test.go` | `TestP5Differential` (tip only): every scenario without and with `hyperNodeDecisionRecordEnable` in one process; compares everything with the summary and the lines of the record taken out, and checks the invariants of every record. |
| `run-chunks.sh` | runs a test of a prebuilt test binary (`bin/allocate-<tree>.test`, `go test -c`) in chunks, one process after the other, at most 960 sessions each, under `MemoryMax=16G`. |
| `off-dump.sh <label>` | the off-path differential: base against tip without the argument (and with it, without `hyperNodeRankVerifyEnable`). |
| `diff-all.sh <label>` | the differential of the tip without and with the argument. |
| `summarize-diff.py` | sums the tallies of `diff-all.sh` into `differential/on-off-p5.txt`. |
| `extra-gates.sh` | the per-commit tests of the packages `tools/gates.sh` does not run (metrics, cache, conf), gofmt, a build of `pkg/` and `cmd/`. |
| `post-rebase.sh` | the order in which everything was rerun on the rebased tip `9b972fccd` (log: `../reviewed-9b972fccd/post-rebase.log`). |
| `review-round.sh <tip>` | the same for the tip of the review round (log: `../review-round.log`); the mutation run keeps its build cache in the scratch directory. `P5_MUTATION_LIST` and `P5_MUTATION_LOG` name another list and log (the rows that were rerun on the final tip). |
| `summarize-forced.py <evidence dir> <tip>` | review round: the summary of the four forced-on suites (`../suite-forced-summary.txt`). |
| `bench-e4.sh <name> <tree> <verbosity> '<fields>'` | review round, E4: one single run of the benchmark (`-benchtime=1x -benchmem`) with the options forced; outputs in `../review/e4/`. |
| `zz_p5_klog_test.go`, `bench-table.py` | review round, E4: an `init()` that sets the klog verbosity of a benchmark run from `P5_KLOG_V` and discards the output; the table of two `-benchmem` outputs. |

Environment of the tests: `P5_SEED`, `P5_SKIP`, `P5_N`, `P5_OUT`, `P5_JOBS`, `P5_TERMINATING`, `P5_STRICT`, `P5_PRIORITY`,
`P5_KEYSETS` (indices of the argument sets), `P5_EXTRA_KEYS` (arguments added to every set), `P5_DROP_LINE` (a log line
left out of the comparison), `P5_V` (verbosity), `P5_KEEP_LOGS` (the dump holds the log lines, not only their hash; used
to find which lines differ), `P5_KEEP_OPTIONS_LINE` (the key `hyperNodeDecisionRecord` is not taken out of the line of
the search options).

Since 2026-11-30 the workspace rules ask for a build cache of its own for runs that compile many variants; the two test
binaries here are built once per tree, the mutation list is run by `tools/mutation-check.py`.

Review round (after `9b972fccd`): `TestP5Differential` expects no summary in the report of a job that has a task that
waits on a node or is allocated (M1 of the code review) and counts those jobs
(`summaries that are not reported: …`). Nothing else of the harness changed; the record's fields it reads are the same.

Second pass (after `8f3f6bd99`): the rule follows S7 — only a task with resource requests that waits or is allocated
keeps the summary back (`p5PlacedTaskWithRequests`). The generator makes no pod without requests, so the counts do not
change by it.

`zz_p5_allocs_test.go` (second pass, N12): a scratch test of package `cache` — `testing.AllocsPerRun` of
`RecordJobStatusEvent` for a job without tasks and without a summary; copied into `pkg/scheduler/cache/` of a scratch
worktree at the base, at `8f3f6bd99` and at the new code (results: `../review/second-pass/n12-escape-analysis.txt`).
