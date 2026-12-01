# Common brief for the implementation subagents of task 015

The coordinator hands the phases after P4 to implementation subagents. Each of them gets this file plus a
phase brief. The coordinator does not write the code of those phases; it runs the gates again, runs the Kind
verification, and has a separate subagent review the result.

## The task

Volcano's allocate action places a job with network topology by searching candidate HyperNodes (racks, zones).
Task 015 refactors that search into "filter → rank → verify" in phases, on stacked local branches, each phase
behind a switch that is off by default. Background, in this order of authority:

1. The design: `<workspace>/issues/features/004-topology-scheduling-refactor-reexamination-IP/final-design/README.md`
   (Chinese; §4 is the scheme, §10 the phases and switches, §11 the verification plan, §12 limits).
2. The proposal analysis for the implementation:
   `<workspace>/issues/features/015-topology-filter-rank-verify-impl-IP/subagents/proposal-analysis.md`
   (§1.5 commits per phase, §2 switches, §3 seams in the code, §4 how to build what the prototype lacks).
3. Behaviour analysis: `.../015-.../subagents/behavior-regression-analysis.md` (before/after per phase, regression list).
4. The prototype patch, for reference only, never to be applied as is:
   `<workspace>/issues/features/004-topology-scheduling-refactor-reexamination-IP/probes/prototype-round8-upstream-master-d423e427c.patch`
   (it uses environment variables as switches, has no tests of the kind the repository wants, and keeps
   structures the proposal analysis §3.5 says not to copy).
5. The task record: `.../015-.../PROPOSAL_COMMIT.md` and `DESCRIPTION.md`.

What exists already (read the code, it is the style reference):

| Phase | Switch (allocate action argument) | Where |
| --- | --- | --- |
| P2 | `deterministicTieBreakEnable` | `pkg/scheduler/actions/allocate/tie_break.go` |
| P3a | — (refactor) | `tryJobInHyperNode`, `trySubJobInHyperNode`, `adoptJobWinner`, `adoptSubJobWinner` in `allocate.go` |
| P3b | `hyperNodeRankVerifyEnable` | `rank_verify.go` |
| P4 | `hyperNodeFitBoundEnable` | `fit_bound.go`, `Session.SubJobPlacementLowerBound` |

Switches live in `searchOptions` (`allocate.go`), are read by `parseArguments` at every `Execute`, and their
keys are constants in `pkg/scheduler/conf/constants.go`. Documentation of the arguments:
`docs/user-guide/how_to_configure_scheduler.md`, section "Action Arguments".

## Host resource limits (mandatory; the host was taken down twice)

The machine is shared. Once a single `allocate.test` process of this task grew to 64 GB and triggered a global OOM
kill; once memory pressure from concurrent subagents, test runs and Kind clusters stalled the host until it had to be
rebooted, and every running subagent lost its work in progress. The rules of the workspace `AGENTS.md`, section "Host
Resource Limits", apply to you. In short:

- Before every heavy command (build, test suite, lint, benchmark, mutation run, randomized run) check `uptime` and
  `free -g`: if the 1-minute load average is above 27 (85% of the 32 CPUs) or available memory is below 15% of the
  total, wait and check again.
- Run every test, benchmark, mutation and randomized run under a hard memory cap, so that a runaway process is killed
  instead of the host: `systemd-run --scope -q -p MemoryMax=16G -p MemorySwapMax=0 -- <command>`. Exit status 137 means
  the cap was hit: make the run smaller, do not raise the cap. The scripts in `tools/` (`gates.sh`,
  `go-test-with-options.sh`, `bench-*.sh`, `mutation-check.py`) do this themselves.
- `export GOFLAGS=-p=4 GOMAXPROCS=8` for every Go command. One heavy command at a time: never two test suites,
  `-race` runs, mutation runs or benchmarks in parallel, and nothing in the background while you wait for another.
- Randomized or differential runs: at most 1,000 scheduler sessions per test process (sessions are not freed inside a
  test process), run the chunks one after another, and keep dumps out of the task folder unless they are small.
- No Kind, no docker builds, unless your prompt says so. If it does: the task may hold at most 12 Kind nodes in total
  (all clusters, control planes included) and none may be added while the host has more than 16
  (`docker ps -q --filter label=io.x-k8s.kind.cluster | wc -l`); delete the cluster in the same run, also on failure.
- Disk: the root filesystem must stay below 85%. The Go build cache grows by tens of gigabytes with every mutation run
  and forced-options run (on 2026-11-30 it had reached 349 GB and the disk was full). `tools/disk-guard.sh` (called by
  the tools) trims cache entries not used for six hours when the cache exceeds 100 GB and refuses to start a job below
  15% free; `tools/mutation-check.py` builds in a cache of its own and deletes it. Do the same in scripts of your own
  that compile many variants (`GOCACHE=$(mktemp -d)`, deleted at the end); never run `go clean -cache`. Keep bulky dumps
  out of the task folder and delete your scratch directories when you finish.
- Do not start subagents of your own.
- Commit work in progress at least every 30 minutes (`wip:` commits are fine until the end) and write intermediate
  results to the task folder, so that an interruption loses little.

## Rules that are not negotiable

- **Off means unchanged.** With the new switch off, the scheduler must behave exactly as at the starting
  commit of the phase: same placements, same messages, same events, same callbacks to plugins. Do not refactor
  what the phase does not need.
- **No environment variables, no globals** as switches in production code.
- **Generated files** (`zz_generated_*.go`, CRDs, client code) are never edited by hand.
- **Work only in the worktree and on the branch the phase brief names.** Never touch
  `<workspace>/volcano`, `/tmp/vc015-base`, `/tmp/vc015-gates`, other projects of the
  workspace, or the task folder under `issues/` (the coordinator records). Never push, never create issues,
  pull requests or comments anywhere. No Kind clusters, no docker builds: the coordinator runs those.
- **Commits**: small, each compiles and passes the tests of the packages it touches. Use
  `git commit -s --no-verify` with the configured identity, and end every message with the trailer
  `Co-authored-by: Copilot <223556219+Copilot@users.noreply.github.com>` (after a blank line, before the
  `Signed-off-by` that `-s` adds is fine). Conventional prefixes as in the existing history
  (`feat(allocate): …`, `feat(framework): …`, `refactor(allocate): …`, `fix(…)`, `test(…)`, `docs: …`).
  The body says why and what changes for a user, in plain sentences.
  **Commit work in progress at least every 30 minutes** (a `wip:` commit you squash later is fine): the host
  can restart, and uncommitted work is lost.
- **Python** only through `uv` (`uv run --no-project python …`). Never `pip install`.
- **Go**: the host has go1.27; the repository pins 1.26.11. Use the host toolchain; if lint or code
  generation fails on the version, prefix the command with `GOTOOLCHAIN=go1.26.11`.
- Clean up: no stray files in the worktree (`git status --short` empty when you finish), no temporary
  worktrees, no files under `/tmp` that you created.

## Tests

Follow `docs/development/development.md#unit-test-standards`: table-driven, one behaviour per test function,
rows with a name that says what is special, no repetition "to be sure", extend an existing test when the
behaviour belongs there. Assertions state the expected value; never weaken an existing assertion to make it
pass. If an existing test fails with your switch **off**, your change is wrong.

Fixtures to reuse in `pkg/scheduler/actions/allocate/`:

- `hypernode_search_test.go`: `newRackTree(racksInZone, nodesPerRack, allocatable)`, `tree.labelRack`,
  `tree.taintNodes`, `searchFixture{tree, podGroups, pods, prepare, tiers, plugins, sessionOptions}` with
  `.execute(t, callbacks, keys...)` (session closed at the end of the test) and `.run(callbacks, keys...)`
  (returns the close function), `searchCallbacks` (counts task attempts, predicates, allocate and deallocate
  events, HyperNode scorings; can make HyperNodes unscorable or give them scores), `searchTestRackJob`,
  `searchTestTask`, `searchTestOccupants`, `placedNodes(job)`, `describeSearchResult(ssn)` (placements plus
  what the job and each task report), `searchConfiguration(keys...)`.
- `hypernode_search_benchmark_test.go`: `searchBenchShape`, `searchBenchWorkload`, `newSearchBenchFixture`,
  `searchBenchTestCases()`, `BenchmarkAllocateWithHyperNodeSearch`.
- `fakeUnschedulableCacheForAllocate` in `allocate_test.go` for the unschedulable job cache.

Every phase needs, at least:

1. Tests of the new behaviour with the switch on, including the cases the phase brief lists.
2. A test that the switch is read and returns to its default (`TestParseArgs` in `allocate_test.go`).
3. For a phase that must not change placements: a differential test, switch on against off, over the
   benchmark test cases and the scenarios of the phase, comparing `describeSearchResult` or placements.
4. A benchmark row when the phase claims to be faster or risks being slower.

## Gates before you report

Run them in the worktree and put the last lines of each into your report:

```bash
gofmt -l pkg/ cmd/                      # prints nothing
go build ./...
go vet ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ <packages you touched>
go test -count=1 ./pkg/scheduler/...
go test -race -shuffle=on -count=1 ./pkg/scheduler/actions/allocate/ ./pkg/scheduler/framework/ <plugin packages you touched>
GOTOOLCHAIN=go1.26.11 make lint
```

(`-shuffle=on` only for those packages: `pkg/scheduler/actions/utils` is order-dependent on the baseline.)

The existing tests with every switch forced on, to see what the new path changes for them:

```bash
<workspace>/issues/features/015-topology-filter-rank-verify-impl-IP/tools/go-test-with-options.sh \
    <worktree> '<field>: true[, <field>: true…]' -count=1 ./pkg/scheduler/... 2>&1 | grep -E '^(--- FAIL|FAIL|ok)'
```

The fields are those of `searchOptions`. Failures there are expected only in tests that assert the behaviour
with the switch off or compare the two; list every failing test in your report with the reason. Any other
failure is a finding.

## Report

Your final answer is the report (markdown, English). It must contain:

1. The commits (`git log --oneline <start>..HEAD`) and, per commit, one line on what it does.
2. What the switch changes for a user, and what it does not: placements, messages on pods and the PodGroup,
   events, metrics, unschedulable job cache, cost.
3. Decisions you took where the design left a choice, each with the alternative you rejected and why.
4. Deviations from the design or the phase brief, each with the reason.
5. Gate results (the commands above with their last lines) and benchmark numbers if any.
6. What is not done, not tested, or uncertain. Be explicit; do not claim what you did not run.
