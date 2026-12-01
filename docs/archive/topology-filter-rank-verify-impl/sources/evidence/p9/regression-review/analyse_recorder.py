#!/usr/bin/env python3
"""How often a SubGroup is recorded in a wider HyperNode than its pods are in (the defect of the Recorder that
evidence/p9/recorder-stale-decision/README.md describes), in the single-session dumps, per tree and arm.

usage: analyse_recorder.py <out dir> [families] [seeds]
"""
import collections
import json
import os
import re
import sys

OUT = sys.argv[1]
FAMILIES = sys.argv[2].split(",") if len(sys.argv) > 2 else ["sub", "queue", "anti", "kinds"]
SEEDS = sys.argv[3].split(",") if len(sys.argv) > 3 else ["1", "2", "3", "4", "5", "6", "7", "8", "9", "10"]


def tier(name):
    if re.fullmatch(r"zone-\d+-rack-\d+", name):
        return 1
    if re.fullmatch(r"zone-\d+", name):
        return 2
    return 3 if name else 0


def lca_tier(nodes):
    racks = {re.match(r"(zone-\d+-rack-\d+)", n).group(1) for n in nodes}
    zones = {re.match(r"(zone-\d+)", n).group(1) for n in nodes}
    return 1 if len(racks) == 1 else 2 if len(zones) == 1 else 3


def wider(job_name, job, spec):
    """SubGroups of the job with a tier limit of their own (rack or zone) that are recorded in a HyperNode of a
    wider tier than the limit, while their pods are within the limit"""
    recorded = dict(re.findall(r'subJob ns/\S+?/(\S+): allocated "([^"]*)"', job["state"]))
    nodes = collections.defaultdict(set)
    for name, status, node in re.findall(r"task (\S+): (\w+) on \"([^\"]*)\"", job["state"]):
        m = re.match(rf"{job_name}-(p\d+)-g(\d+)-\d+$", name)
        if m and node:
            nodes[f"{m.group(1)}-{m.group(2)}"].add(node)
    found = []
    for sub_job, where in recorded.items():
        limit = spec["Policies"][int(sub_job.split("-")[0][1:])]["Tier"]
        if limit and where and nodes[sub_job] and tier(where) > limit:
            found.append((sub_job, f"limit tier {limit}", where, sorted(nodes[sub_job]), "pods within the limit" if lca_tier(nodes[sub_job]) <= limit else "PODS OUTSIDE THE LIMIT"))
    return found


for tree in ["base", "p9a", "p9c", "p9b"]:
    for arm in ["off", "on"]:
        c = collections.Counter()
        examples = []
        for family in FAMILIES:
            for seed in SEEDS:
                name = os.path.join(OUT, f"dump-{tree}-{arm}-{family}-s{seed}.jsonl")
                if not os.path.exists(name) or not os.path.exists(os.path.join(OUT, f"specs-{family}-s{seed}.jsonl")):
                    continue
                specs = {}
                for line in open(os.path.join(OUT, f"specs-{family}-s{seed}.jsonl")):
                    d = json.loads(line)
                    specs[d["scenario"]] = {j["Name"]: j for j in d["spec"]["Jobs"]}
                for line in open(name):
                    d = json.loads(line)
                    c["sessions"] += 1
                    by_retry = {e["job"].split("/")[1] for e in (d.get("ends") or []) if e["end"] == "succeeded"}
                    for job_name, job in d["jobs"].items():
                        if job["class"] != "bound":
                            continue
                        c["jobs bound"] += 1
                        c["jobs bound by the retry"] += job_name in by_retry
                        found = wider(job_name, job, specs[d["scenario"]][job_name])
                        if found:
                            c["jobs bound with a SubGroup recorded wider than its tier limit"] += 1
                            if job_name in by_retry:
                                c["  of them bound by the retry"] += 1
                            if len(examples) < 3:
                                examples.append(f"{family} s{seed} scenario {d['scenario']} [{d['keySet']}] {job_name}: {found[:2]}")
        if c["sessions"]:
            print(f"{tree} {arm}: " + "; ".join(f"{c[k]} {k.strip()}" for k in ["sessions", "jobs bound", "jobs bound by the retry", "jobs bound with a SubGroup recorded wider than its tier limit", "  of them bound by the retry"]))
            for example in examples:
                print("     " + example[:300])
