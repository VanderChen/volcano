#!/usr/bin/env python3
"""The customer-visible symptom of the Recorder defect (evidence/p9/recorder-stale-decision): a job that is bound
with pods left, of which a SubGroup with a tier limit of its own is recorded in a wider HyperNode than the limit,
and whose pod left reports `subJob ...: 0/n hyperNodes available`. Counted per tree and arm, for the jobs the
search bound and for those the retry bound.

usage: analyse_recorder_symptom.py <out dir>
"""
import collections
import json
import re
import sys

OUT = sys.argv[1]
FAMILIES = {"sub": range(1, 6), "queue": range(1, 6), "anti": range(1, 6), "kinds": range(1, 11)}


def tier(name):
    if re.fullmatch(r"zone-\d+-rack-\d+", name):
        return 1
    if re.fullmatch(r"zone-\d+", name):
        return 2
    return 3 if name else 0


import os
for tree, arm in [("base", "off")] + [(tree, "on") for tree in os.environ.get("REGR_TREES", "p9a,p9c,p9b").split(",")]:
    c = collections.Counter()
    examples = []
    for family, seeds in FAMILIES.items():
        for seed in seeds:
            specs = {}
            for line in open(f"{OUT}/specs-{family}-s{seed}.jsonl"):
                d = json.loads(line)
                specs[d["scenario"]] = {j["Name"]: j for j in d["spec"]["Jobs"]}
            for line in open(f"{OUT}/dump-{tree}-{arm}-{family}-s{seed}.jsonl"):
                d = json.loads(line)
                by_retry = {e["job"].split("/")[1] for e in (d.get("ends") or []) if e["end"] == "succeeded"}
                for name, job in d["jobs"].items():
                    if job["class"] != "bound":
                        continue
                    spec = specs[d["scenario"]][name]
                    recorded = dict(re.findall(r'subJob ns/\S+?/(\S+): allocated "([^"]*)"', job["state"]))
                    nodes, pending = collections.defaultdict(set), collections.defaultdict(list)
                    for task, status, node, rest in re.findall(r'task (\S+): (\w+) on "([^"]*)"(.*)', job["state"]):
                        m = re.match(rf"{name}-(p\d+)-g(\d+)-\d+$", task)
                        if not m:
                            continue
                        sub_job = f"{m.group(1)}-{m.group(2)}"
                        if node:
                            nodes[sub_job].add(node)
                        if status == "Pending":
                            pending[sub_job].append(rest)
                    who = "retry" if name in by_retry else "search"
                    c[f"{who}: jobs bound"] += 1
                    c[f"{who}: jobs bound with pods left"] += any(pending.values())
                    wide = stuck = False
                    for sub_job, where in recorded.items():
                        limit = spec["Policies"][int(sub_job.split("-")[0][1:])]["Tier"]
                        if limit and where and nodes[sub_job] and tier(where) > limit:
                            wide = True
                            if pending[sub_job] and any(re.search(r"\b0/\d+ hyperNodes available", rest) for rest in pending[sub_job]):
                                stuck = True
                                if len(examples) < 2:
                                    examples.append(f"{family} s{seed} scenario {d['scenario']} [{d['keySet']}] {name} {sub_job} (limit tier {limit}) recorded in {where}, pods on {sorted(nodes[sub_job])}: {pending[sub_job][0][-230:]}")
                    c[f"{who}: jobs with a SubGroup recorded wider than its tier limit"] += wide
                    c[f"{who}: jobs with a pod left that reports 0/n hyperNodes for such a SubGroup"] += stuck
    print(f"{tree} {arm}")
    for key in sorted(c):
        print(f"   {c[key]:6d}  {key}")
    for example in examples:
        print("      " + example)
