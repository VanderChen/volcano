"""Compares two dumps of TestP9Dump (the same scenarios on two trees), job by job.
Usage: compare-dumps.py <dump of tree A> <dump of tree B> [show=N]
Prints, per argument set and in all: jobs with the same outcome, jobs placed (bound or waiting) by A and not by B
("lost by B"), by B and not by A ("gained by B"), placed by both on other nodes, and the task attempts of the sessions.
With show=N the first N scenarios with a lost or gained job are printed (scenario line and the two job lines)."""
import collections, re, sys

def parse(path):
    sessions = collections.OrderedDict()   # (scenario, keyset) -> {"jobs": {name: (class, placed)}, "attempts": int}
    scenario, keyset, text = None, None, {}
    for line in open(path, errors="replace"):
        line = line.rstrip("\n")
        if line.startswith("### scenario "):
            scenario = int(line.split()[2].rstrip(":"))
            text[scenario] = line
            continue
        if line.startswith("## "):
            keyset = line[3:]
            sessions[(scenario, keyset)] = {"jobs": {}, "attempts": 0}
            continue
        m = re.match(r"^  job (\S+): (\w+); placed ([^;]*);", line)
        if m:
            sessions[(scenario, keyset)]["jobs"][m.group(1)] = (m.group(2), m.group(3))
            continue
        m = re.match(r"^  counts .*taskAttempts:(\d+)", line)
        if m:
            sessions[(scenario, keyset)]["attempts"] = int(m.group(1))
    return sessions, text

a, text = parse(sys.argv[1])
b, _ = parse(sys.argv[2])
show = 0
for arg in sys.argv[3:]:
    if arg.startswith("show="):
        show = int(arg[5:])
totals = collections.defaultdict(collections.Counter)
shown = 0
for key, sa in a.items():
    sb = b[key]
    scenario, keyset = key
    c = totals[keyset]
    c["sessions"] += 1
    c["attempts A"] += sa["attempts"]
    c["attempts B"] += sb["attempts"]
    if sa["attempts"] != sb["attempts"]:
        c["sessions with other task attempts"] += 1
        c["attempts A there"] += sa["attempts"]
        c["attempts B there"] += sb["attempts"]
    for name, (class_a, placed_a) in sa["jobs"].items():
        class_b, placed_b = sb["jobs"][name]
        if class_a == "nothing" and class_b == "nothing":
            c["unplaced by both"] += 1
        elif class_a != "nothing" and class_b == "nothing":
            c["LOST by B (placed by A only)"] += 1
        elif class_a == "nothing" and class_b != "nothing":
            c["GAINED by B (placed by B only)"] += 1
        elif (class_a, placed_a) == (class_b, placed_b):
            c["placed the same"] += 1
        else:
            c["placed by both, differently"] += 1
        if (class_a == "nothing") != (class_b == "nothing") and shown < show:
            shown += 1
            print(f"--- {keyset}: {name}: A {class_a} [{placed_a}] / B {class_b} [{placed_b}]\n    {text[scenario][:1500]}")
for keyset, c in totals.items():
    print(f"## {keyset}")
    for k in sorted(c):
        print(f"  {k:<40} {c[k]}")
