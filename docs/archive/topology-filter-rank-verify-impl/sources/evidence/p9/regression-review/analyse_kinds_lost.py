#!/usr/bin/env python3
"""Jobs that P9c's retry places and P9b's does not (and the other way round), with what their SubGroups are.

usage: analyse_kinds_lost.py <out dir> <family> <seeds>
"""
import collections
import json
import os
import sys

OUT, FAMILY = sys.argv[1], sys.argv[2]
# the tree without kinds and the tree with them (REGR_PAIR=p9c2,p9b2 for the tips of 11:26 UTC)
P9C, P9B = os.environ.get("REGR_PAIR", "p9c,p9b").split(",")
SEEDS = sys.argv[3].split(",")


def load(tree, seed):
    r = {}
    for line in open(os.path.join(OUT, f"dump-{tree}-on-{FAMILY}-s{seed}.jsonl")):
        d = json.loads(line)
        r[(d["scenario"], d["keySet"])] = d
    return r


def describe(job):
    """the policies of a job: SubGroups x pods, sizes, and whether the pods of a SubGroup differ"""
    parts, mixed, pools = [], False, set()
    for policy in job["Policies"]:
        shapes = collections.Counter((tuple(g["Cpus"]), tuple(g["Roles"]), g["Pool"]) for g in policy["Groups"])
        for (cpus, roles, pool), n in shapes.items():
            parts.append(f"{n} x {list(cpus)}{' pool' if pool else ''} tier {policy['Tier']} size {policy['Size']} min {policy['MinGroups']}")
            mixed = mixed or len(set(cpus)) > 1
    return "; ".join(parts), mixed


c = collections.Counter()
rows = []
for seed in SEEDS:
    specs = {}
    for line in open(os.path.join(OUT, f"specs-{FAMILY}-s{seed}.jsonl")):
        d = json.loads(line)
        specs[d["scenario"]] = d["spec"]
    a, b = load(P9C, seed), load(P9B, seed)
    seen = set()
    for key in sorted(a):
        c["sessions"] += 1
        for job in a[key]["jobs"]:
            pa, pb = a[key]["jobs"][job]["class"], b[key]["jobs"][job]["class"]
            spec = next(j for j in specs[key[0]]["Jobs"] if j["Name"] == job)
            text, mixed = describe(spec)
            by_retry_c = any(e["end"] == "succeeded" and e["job"].endswith("/" + job) for e in a[key].get("ends") or [])
            if by_retry_c:
                c["job-sessions placed by the retry of p9c"] += 1
                c["  with SubGroups whose pods differ in size" if mixed else "  with SubGroups whose pods are of one size"] += 1
            if pa != "nothing" and pb == "nothing":
                kind = "lost by p9b"
            elif pa == "nothing" and pb != "nothing":
                kind = "gained by p9b"
            else:
                continue
            c[f"job-sessions {kind}"] += 1
            c[f"  {kind}, pods of a SubGroup differ in size" if mixed else f"  {kind}, pods of one size"] += 1
            if (key[0], job, kind) not in seen:
                seen.add((key[0], job, kind))
                c[f"scenarios with a job {kind}"] += 1
                ends_b = [(e["hyperNode"], e["retries"], e["end"], e["kinds"]) for e in b[key].get("ends") or [] if e["job"].endswith("/" + job)]
                ends_a = [(e["hyperNode"], e["retries"], e["end"], e["kinds"]) for e in a[key].get("ends") or [] if e["job"].endswith("/" + job)]
                rows.append(f"s{seed} scenario {key[0]} {job} [{key[1]}] {kind}: nodes/rack {specs[key[0]]['NodesPerRack']}, racks {specs[key[0]]['RacksInZone']}, jobs {len(specs[key[0]]['Jobs'])}; {text}; minMember {spec['MinMember']}; "
                            f"p9c {pa} {[e for e in ends_a if e[1] or e[2]=='succeeded']} | p9b {[e for e in ends_b if e[2] not in ('capacity_short','same_usable_nodes','count_short')]}")
for name in sorted(c):
    print(f"{c[name]:7d}  {name}")
for row in rows:
    print("  " + row[:700])
