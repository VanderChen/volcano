"""summarize-forced.py <evidence dir> <tip>: the summary of the four forced-on suites.

Reads suite-forced-p5-{1,1-without-record,2,2-without-record}.log (the lines ok / FAIL / --- FAIL of go test) and
prints, for each set, which tests and subtests fail only with decisionRecord forced on, which only without it, and
which tests of P5 fail in both runs.
"""
import collections
import pathlib
import re
import sys

evidence, tip = pathlib.Path(sys.argv[1]), sys.argv[2]


def read(name):
    ok, failed_packages, failing = 0, [], []
    for line in (evidence / f"suite-forced-p5-{name}.log").read_text().splitlines():
        if line.startswith("ok"):
            ok += 1
        elif re.match(r"FAIL\s+\S+", line):
            failed_packages.append(line.split()[1].replace("volcano.sh/volcano/", ""))
        else:
            match = re.match(r"\s*--- FAIL: (\S+)", line)
            if match:
                failing.append(match.group(1))
    return ok, failed_packages, failing


print(f"# Forced-on suites on {tip} (P5 on e39182339): tools/go-test-with-options.sh <worktree> '<fields>' -count=1 ./pkg/scheduler/...")
print("# set 1 = deterministicTieBreak, rankVerify, decisionRecord; set 2 = every option of searchOptions;")
print("# '-without-record' = the same set without decisionRecord. Counts: packages ok / packages failed / failing tests and subtests.")
runs = {name: read(name) for name in ("1", "1-without-record", "2", "2-without-record")}
for name, (ok, packages, failing) in runs.items():
    print(f"set {name}: {ok} ok / {len(packages)} failed ({', '.join(packages)}) / {len(failing)}")
for name in ("1", "2"):
    with_record, without = set(runs[name][2]), set(runs[name + "-without-record"][2])
    only_with = sorted(with_record - without)
    print(f"\n## set {name}: tests and subtests that fail only with decisionRecord forced on, by top-level test "
          "(the count includes the top-level test itself when it fails only then)")
    for test, count in sorted(collections.Counter(t.split("/")[0] for t in only_with).items()):
        print(f"{count:7d} {test}")
    only_without = sorted(without - with_record)
    print(f"## set {name}: tests that fail only without it: {len(only_without)}")
    for test in only_without:
        print("  " + test)
    print(f"## set {name}: tests of P5 that fail with and without decisionRecord forced "
          "(they pin a result for arguments that the forcing changes)")
    for test in runs[name][2]:
        if test in without and (test.startswith("TestAllocateDecisionRecord") or test.startswith("TestLayerVerdicts")
                                or test.startswith("TestSearchSummary")):
            print("  " + test)
    print(f"## set {name}: top-level tests that fail without decisionRecord forced")
    print(" ".join(t for t in runs[name + "-without-record"][2] if "/" not in t))
