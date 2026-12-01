# Harness of the P9 implementer (scratch tests and scripts; not part of any commit)

The state at the end of the second pass and of the regression review. `evidence/p9/harness/` has the earlier state.

- `zz_p9_gen_test.go`, `zz_p9_diff_test.go`: the random generator (`TestP9Dump`) and the on/off differential
  (`TestP9Differential`). Copy both into `pkg/scheduler/actions/allocate/` of a scratch worktree, build with
  `go test -c -o bin/allocate-<tree>.test ./pkg/scheduler/actions/allocate/`, and remove them again; the base tree
  (`1a520955f`) takes the generator only. Families: `P9_JOBS`, `P9_TERMINATING`, `P9_STRICT`, `P9_PRIORITY`,
  `P9_KINDS_FAMILY=1|2|3` (kinds / mixed / shuffled), `P9_NOMINATED=1`; `P9_KINDS=1` lets the differential accept fewer
  kinds than SubGroups; `P9_EXTRA_KEYS` adds arguments.
- `run-chunks.sh`: runs a test in chunks of at most 960 sessions, one process after the other, each under
  `systemd-run --scope -p MemoryMax=16G -p MemorySwapMax=0`, waiting for a quiet host.
- `off-dump.sh <label> base <tree>`: the argument off on two trees, dumps compared byte for byte.
- `retry-dump.sh <label> <treeA> <treeB>`: the argument on in two trees, dumps compared without the cache record and
  the callback counts (`P9_WITH_KINDS`, `P9_WITH_NOMINATED`, `P9_ONLY=<prefix>`); `compare-dumps.py` tells the jobs
  that differ.
- `diff-all.sh <label>`: the on/off differential of a tree (`P9_TREE`, `P9_WITH_KINDS`, `P9_WITH_NOMINATED`,
  `P9_RUNS=<regexp>`); `totals.py`, `aggregate.py` sum its outputs; `write-onoff-evidence.sh` wrote the evidence files.
- `second-pass-diffs.sh`, `second-pass-onoff.sh`: the sequences of the second pass. `final-gates.sh`, `forced.sh`,
  `extra-gates.sh`, `extra-gates-p9b.sh`: the gates of the final tips. `build-p9b-commits.sh`: rebuilds the five
  commits of P9b from the tree of a wip commit.

The scripts have the paths of the scratch directory `.015-p9-scratch/` of the run in them.
