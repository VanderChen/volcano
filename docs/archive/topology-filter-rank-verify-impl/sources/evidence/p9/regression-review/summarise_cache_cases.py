#!/usr/bin/env python3
"""One line per case, tree, arm and deletion from runs/cache-cases-<tree>.txt (TestP9RegrCacheCases)."""
import re
import sys

rows = []
for tree in ["base", "p9a", "p9c", "p9b"]:
    for suffix, cache in (("", "cache"), ("-without-cache", "no cache")):
        case = None
        for line in open(f"runs/cache-cases-{tree}{suffix}.txt"):
            if line.startswith("### "):
                case = line[4:].split()[0]
            elif line.startswith("## "):
                m = re.search(r"argument=(\w+) .*occupant of zone-0-(rack-\d)", line)
                cur = {"case": case, "tree": tree, "cache": cache, "arg": m.group(1), "deleted": m.group(2), "s": {}}
                rows.append(cur)
            elif line.startswith("  session"):
                m = re.search(r"session (\d): cache leaves out: job=(\w+) tasks=(\d+); record at the start: (.*)", line)
                cur["s"][int(m.group(1))] = {"skip": m.group(2) == "true" or m.group(3) != "0", "record": m.group(4)}
                last = int(m.group(1))
            elif "->" in line:
                m = re.search(r"-> (\w+), placed \[(.*?)\], task attempts (\d+), retry \[(.*?)\]", line)
                cur["s"][last].update({"class": m.group(1), "placed": len([p for p in m.group(2).split(",") if p]), "attempts": int(m.group(3)),
                                       "trials": sum(int(e.split(":")[1]) for e in m.group(4).split() if ":" in e)})
print("| Case | Tree | Argument | Session 1 | Recorded after session 1 | Session 2 | Deleted | Session 3 | Session 4 |")
print("|---|---|---|---|---|---|---|---|---|")
for r in rows:
    if r["cache"] != "cache":
        continue
    s = r["s"]
    def cell(i):
        return f"{'left out' if s[i]['skip'] else 'searched'}: {s[i]['class']} ({s[i]['placed']} pods), {s[i]['trials']} retries"
    record = s[2]["record"]
    record = re.sub(r"tasks=\[[^\]]*\]", lambda m: f"{len(m.group(0).split())} pods", record)
    record = re.sub(r"keys=\[\]", "no keys", record)
    record = re.sub(r"keys=\[[^\]]+\]", "keys of the node", record)
    print(f"| {r['case']} | {r['tree']} | {'on' if r['arg']=='true' else 'off'} | {s[1]['class']} ({s[1]['placed']} pods), {s[1]['trials']} retries | {record} | {cell(2)} | {r['deleted']} | {cell(3)} | {cell(4)} |")
print()
print("Reference without the unschedulable job cache: class and pods placed in sessions 1-4")
for r in rows:
    if r["cache"] == "no cache":
        s = r["s"]
        print(f"  {r['case']} {r['tree']} argument={r['arg']} deleted {r['deleted']}: " + ", ".join(f"{s[i]['class']}({s[i]['placed']})" for i in sorted(s)))
