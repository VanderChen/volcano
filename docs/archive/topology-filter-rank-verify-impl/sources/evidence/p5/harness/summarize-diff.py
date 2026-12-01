"""summarize-diff.py <out directory of diff-all.sh> <summary file> <tip>: sums the tallies that TestP5Differential prints."""
import collections
import glob
import os
import re
import sys

src, dst, tip = sys.argv[1], sys.argv[2], sys.argv[3]
total = collections.Counter()
rows = []
for name in sorted(glob.glob(src + "/diff-*.txt")):
    text = open(name).read()
    processes = len(re.findall(r"^seed ", text, flags=re.M))
    passed = len(re.findall(r"^(PASS|ok)", text, flags=re.M))
    failed = len(re.findall(r"FAIL|exit \d", text))
    header = re.search(r"^seed (\d+), scenarios \d+\.\.\d+, options (\{.*?\}), extra keys (\[.*?\])", text, flags=re.M)
    tally = collections.Counter()
    # A key is padded to 70 characters; one key of the review round is longer.
    for match in re.finditer(r"^  (.*\S) +(\d+)$", text, flags=re.M):
        tally[match.group(1)] += int(match.group(2))
    total += tally
    scenarios = sum(int(b) - int(a) + 1 for a, b in re.findall(r"^seed \d+, scenarios (\d+)\.\.(\d+)", text, flags=re.M))
    rows.append((os.path.basename(name), scenarios, processes, passed, failed, tally["sessions with the record"], tally["decisions"],
                 tally["jobs that report a summary"], tally["PROBLEMS"], header.group(2), header.group(3)))
with open(dst, "w") as out:
    out.write(f"# P5 tip {tip} without and with hyperNodeDecisionRecordEnable (TestP5Differential, diff-all.sh).\n")
    out.write("# Argument sets with hyperNodeRankVerifyEnable: tie+rank, tie+rank+fit, tie+rank+fit+sg, all; a scenario is one session\n"
              "# without and one with the argument for each set; 120 scenarios (960 sessions) in a process.\n")
    out.write("# Compared: callback counts, nodes, every job (placement, reports, HyperNodes, nominations, cache record), every status\n"
              "# write and event with the summary taken out, the V(5) logs with the lines of the record taken out; checked: the invariants\n"
              "# of every record (assertDecisionInvariants), the grammar of every summary, no summary on a pod.\n\n")
    out.write("%-32s %-10s %-9s %-7s %-7s %-9s %-10s %-10s %s\n" % ("file", "scenarios", "processes", "passed", "failed", "sessions", "decisions", "summaries", "problems"))
    for row in rows:
        out.write("%-32s %-10d %-9d %-7d %-7d %-9d %-10d %-10d %d   %s %s\n" % row)
    out.write("\ntotal: %d scenarios, %d processes, %d passed, %d failed, %d sessions with the record (and as many without)\n\n" % (
        sum(row[1] for row in rows), sum(row[2] for row in rows), sum(row[3] for row in rows), sum(row[4] for row in rows), total["sessions with the record"]))
    out.write("Sums over all processes (records are the last search of each job of a session; log lines count every search):\n")
    for key in sorted(total):
        out.write("  %-74s %d\n" % (key, total[key]))
print(open(dst).read())
