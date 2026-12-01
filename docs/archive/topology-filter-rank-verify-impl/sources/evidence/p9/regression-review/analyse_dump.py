#!/usr/bin/env python3
"""Analysis of the single-session dumps of the P9 regression review (task 015).

usage: analyse_dump.py <out dir> [families] [seeds]

Reads <out>/dump-<tree>-<arm>-<family>-s<seed>.jsonl (written by run-dump.sh) and prints
  1. the off path: every tree without the argument, and 1a520955f with the key, against 1a520955f;
  2. on against off, per tree;
  3. P9c against P9a and P9b against P9c, with the argument.
Only the standard library is used (run with `uv run --no-project python`).
"""
import collections
import hashlib
import json
import os
import re
import sys

OUT = sys.argv[1]
FAMILIES = sys.argv[2].split(",") if len(sys.argv) > 2 else ["sub", "queue", "anti"]
SEEDS = sys.argv[3].split(",") if len(sys.argv) > 3 else ["1", "2", "3", "4", "5"]
# The three trees with the retry, in the order P9a, P9c, P9b. REGR_TREES names other worktrees (the tips of 11:26 UTC:
# p9a2,p9c2,p9b2). REGR_COMPARE lists further pairs "old:new" to compare with the argument.
RETRY_TREES = os.environ.get("REGR_TREES", "p9a,p9c,p9b").split(",")
TREES = ["base"] + RETRY_TREES
JOB_FIELDS = ["class", "placed", "report", "state", "record"]


def path(tree, arm, family, seed):
    return os.path.join(OUT, f"dump-{tree}-{arm}-{family}-s{seed}.jsonl")


def load(tree, arm, family, seed):
    sessions = {}
    with open(path(tree, arm, family, seed)) as lines:
        for line in lines:
            d = json.loads(line)
            sessions[(d["scenario"], d["keySet"])] = d
    return sessions


def digest(tree, arm, family, seed):
    with open(path(tree, arm, family, seed), "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def strip_arm(d):
    d = dict(d)
    d.pop("arm", None)
    return d


def attempts(d):
    return int(re.search(r"taskAttempts:(\d+)", d["counts"]).group(1))


def retried_jobs(d):
    """jobs of the session by the trials the retry made for them, from the summary lines"""
    retries = collections.Counter()
    for end in d.get("ends") or []:
        retries[end["job"].split("/")[1]] += end["retries"]
    return retries


def parse_record(record):
    """{plugin/source: (tasks, keys)} of a record as regrDescribeRejections writes it"""
    parsed = {}
    for line in record.split(" | "):
        m = re.match(r"(\S+) tasks=\[(.*?)\] keys=\[(.*)\]$", line)
        if m:
            parsed[m.group(1)] = (set(m.group(2).split()), m.group(3))
    return parsed


def completed(off, on):
    """The record with the argument is the record without it, except that the rejection by the
    resources names no node (no keys) and at least the tasks it named: the session merges the
    rejections of a plugin, and one without keys makes the merged one key-less."""
    if on == "not recorded":
        return False
    a = parse_record(off) if off != "not recorded" else {}
    b = parse_record(on)
    fit = "predicates-resource-fit/predicate"
    if fit not in b or b[fit][1] != "":
        return False
    if fit in a and not a[fit][0] <= b[fit][0]:
        return False
    return {k: v for k, v in a.items() if k != fit} == {k: v for k, v in b.items() if k != fit}


def ends_of(d, job):
    return [e for e in (d.get("ends") or []) if e["job"].split("/")[1] == job]


print("=" * 100)
print("1. OFF PATH: sessions without the argument, against 1a520955f (byte comparison of the dump files)")
print("=" * 100)
total = collections.Counter()
for family in FAMILIES:
    for seed in SEEDS:
        base = digest("base", "off", family, seed)
        n = len(load("base", "off", family, seed))
        row = [f"{family} seed {seed}: {n} sessions"]
        for tree in RETRY_TREES:
            same = digest(tree, "off", family, seed) == base
            row.append(f"{tree} off {'identical' if same else 'DIFFERENT'}")
            total[(tree, same)] += n
        # 1a520955f given the key: the dump differs in the field "arm" only.
        if os.path.exists(path("base", "on", family, seed)):
            on = load("base", "on", family, seed)
            off = load("base", "off", family, seed)
            same = all(strip_arm(on[k]) == strip_arm(off[k]) for k in off) and len(on) == len(off)
            row.append(f"1a520955f with the key {'identical' if same else 'DIFFERENT'}")
            total[("base+key", same)] += n
        print("  " + "; ".join(row))
print("  totals (sessions):", dict(total))


def check_on_off(tree):
    print()
    print("=" * 100)
    print(f"2. ON AGAINST OFF, tree {tree}")
    print("=" * 100)
    problems = []
    stats = collections.Counter()
    by_family = collections.defaultdict(collections.Counter)
    ends_count = collections.Counter()
    attempts_off = attempts_on = 0
    worst = 0.0
    for family in FAMILIES:
        for seed in SEEDS:
            off = load(tree, "off", family, seed)
            on = load(tree, "on", family, seed)
            if off.keys() != on.keys():
                problems.append(f"{family} s{seed}: other sessions")
                continue
            for key in sorted(off):
                o, n = off[key], on[key]
                where = f"{family} s{seed} scenario {key[0]} [{key[1]}]"
                c = by_family[family]
                c["sessions"] += 1
                for side, d in (("off", o), ("on", n)):
                    for violation in d.get("violations") or []:
                        problems.append(f"{where}: {side}: VIOLATION {violation}")
                if o["trials"] != 0 or o.get("ends") or o["candidates"]:
                    problems.append(f"{where}: retry reported without the argument")
                retries = retried_jobs(n)
                if sum(retries.values()) != n["trials"]:
                    problems.append(f"{where}: counter of trials {n['trials']} != retries logged {sum(retries.values())}")
                logged = collections.Counter(e["end"] for e in n.get("ends") or [])
                if dict(logged) != {k: int(v) for k, v in n["candidates"].items()}:
                    problems.append(f"{where}: counter of candidates {n['candidates']} != ends logged {dict(logged)}")
                seen = set()
                for e in n.get("ends") or []:
                    ends_count[e["end"]] += 1
                    if e["retries"] == 0:
                        ends_count["(without a trial)"] += 1
                    if (e["job"], e["hyperNode"]) in seen:
                        problems.append(f"{where}: two ends for {e['job']} in {e['hyperNode']}")
                    seen.add((e["job"], e["hyperNode"]))
                    if e["retries"] > e["maxSteps"]:
                        problems.append(f"{where}: {e['retries']} retries > maxSteps {e['maxSteps']}")
                    if e["kinds"] > e["maxSteps"]:
                        problems.append(f"{where}: kinds {e['kinds']} > maxSteps {e['maxSteps']}")
                # Which jobs did the retry place?
                placed_by_retry = [j for j in n["jobs"] if any(e["end"] == "succeeded" for e in ends_of(n, j))]
                for job in n["jobs"]:
                    jo, jn = o["jobs"][job], n["jobs"][job]
                    same = all(jo[f] == jn[f] for f in JOB_FIELDS)
                    job_ends = ends_of(n, job)
                    if job in placed_by_retry:
                        if jn["class"] == "nothing":
                            problems.append(f"{where}: {job}: end succeeded, and nothing is placed")
                        if jo["class"] != "nothing":
                            # Only legitimate when another job changed the session before it.
                            if len(placed_by_retry) < 2:
                                problems.append(f"{where}: {job}: placed by the retry although the search places it without the argument")
                            c["placed by the retry after another retry changed the session"] += 1
                        else:
                            c[f"placed by the retry ({jn['class']})"] += 1
                        continue
                    if jo["class"] != "nothing":
                        # The search places the job without the argument.
                        if job_ends and not placed_by_retry:
                            problems.append(f"{where}: {job}: the search places it and the retry was entered: {job_ends}")
                        if same:
                            c[f"placed by the search, identical ({jo['class']})"] += 1
                        elif placed_by_retry:
                            if jn["class"] == "nothing":
                                c["other job that loses its place to a job the retry placed"] += 1
                            elif jn["placed"] != jo["placed"]:
                                c["other job that is placed elsewhere after a job the retry placed"] += 1
                            else:
                                c["other job with another report after a job the retry placed"] += 1
                        else:
                            diff = [f for f in JOB_FIELDS if jo[f] != jn[f]]
                            problems.append(f"{where}: {job}: placed by the search ({jo['class']}) and differs with the argument in {diff}")
                    else:
                        if jn["class"] != "nothing":
                            if placed_by_retry:
                                c["other job that gains a place after a job the retry placed"] += 1
                            else:
                                problems.append(f"{where}: {job}: placed with the argument without a successful retry")
                            continue
                        c["unplaced both ways"] += 1
                        tried = retries[job] > 0
                        if tried:
                            c["unplaced both ways, tried again"] += 1
                        left_out = any(e["end"] in ("capacity_short", "count_short") for e in job_ends)
                        if jo["report"] != jn["report"] or jo["state"] != jn["state"]:
                            if placed_by_retry:
                                c["unplaced job with another report after a job the retry placed"] += 1
                            else:
                                diff = [f for f in ("report", "state") if jo[f] != jn[f]]
                                problems.append(f"{where}: {job}: unplaced both ways and differs in {diff}")
                        if jo["record"] != jn["record"]:
                            if jn["record"] == "not recorded" and tried:
                                c["record: recorded -> not recorded (tried again)"] += 1
                            elif left_out and not tried and completed(jo["record"], jn["record"]):
                                c["record: completed (a candidate was left out for its resources)"] += 1
                            elif placed_by_retry:
                                c["record: differs after a job the retry placed"] += 1
                            else:
                                problems.append(f"{where}: {job}: record differs: off={jo['record'][:200]} on={jn['record'][:200]}")
                        elif tried and jo["record"] != "not recorded":
                            problems.append(f"{where}: {job}: tried again and still recorded: {jn['record'][:200]}")
                if not placed_by_retry:
                    if o["nodes"] != n["nodes"] or o["ledger"] != n["ledger"]:
                        problems.append(f"{where}: no job placed by the retry, and the nodes or the plugin ledger differ")
                    if n["trials"] == 0 and o["counts"] != n["counts"]:
                        problems.append(f"{where}: no trial of the retry, and the callback counts differ: {o['counts']} / {n['counts']}")
                if n["trials"] > 0:
                    c["sessions with trials of the retry"] += 1
                    attempts_off += attempts(o)
                    attempts_on += attempts(n)
                    worst = max(worst, attempts(n) / max(1, attempts(o)))
    for family in FAMILIES:
        print(f"  [{family}]")
        for name in sorted(by_family[family]):
            print(f"    {by_family[family][name]:7d}  {name}")
            stats[name] += by_family[family][name]
    print("  [all families]")
    for name in sorted(stats):
        print(f"    {stats[name]:7d}  {name}")
    print(f"  ends of the candidates: {dict(sorted(ends_count.items()))}")
    if attempts_off:
        print(f"  task attempts in the sessions with trials of the retry: {attempts_off} -> {attempts_on} (x {attempts_on / attempts_off:.2f}), at most x {worst:.1f} in one session")
    print(f"  PROBLEMS: {len(problems)}")
    for problem in problems[:40]:
        print("    " + problem)
    return problems


def compare_trees(old, new):
    print()
    print("=" * 100)
    print(f"3. {new} AGAINST {old}, both with the argument")
    print("=" * 100)
    c = collections.Counter()
    examples = collections.defaultdict(list)
    attempts_old = attempts_new = 0
    for family in FAMILIES:
        for seed in SEEDS:
            a = load(old, "on", family, seed)
            b = load(new, "on", family, seed)
            for key in sorted(a):
                da, db = a[key], b[key]
                where = f"{family} s{seed} scenario {key[0]} [{key[1]}]"
                c["sessions"] += 1
                same_session = True
                for job in da["jobs"]:
                    ja, jb = da["jobs"][job], db["jobs"][job]
                    c["jobs"] += 1
                    placed_a, placed_b = ja["class"] != "nothing", jb["class"] != "nothing"
                    if placed_a and not placed_b:
                        c[f"jobs placed by {old} and not by {new}"] += 1
                        examples["lost"].append(f"{where} {job}: {old} {ja['class']} {ja['placed']} | {new} ends {ends_of(db, job)}")
                        same_session = False
                    elif placed_b and not placed_a:
                        c[f"jobs placed by {new} and not by {old}"] += 1
                        examples["gained"].append(f"{where} {job}: {new} {jb['class']} {jb['placed']} | {old} ends {ends_of(da, job)}")
                        same_session = False
                    elif ja["placed"] != jb["placed"]:
                        c["jobs placed by both on other nodes"] += 1
                        examples["moved"].append(f"{where} {job}")
                        same_session = False
                    elif ja["class"] != jb["class"]:
                        c["jobs with another class on the same nodes"] += 1
                        same_session = False
                    else:
                        if ja["report"] != jb["report"]:
                            c["jobs with the same placement and another report"] += 1
                            examples["report"].append(f"{where} {job}")
                        if ja["state"] != jb["state"]:
                            c["jobs with the same placement and another state (tasks, HyperNodes recorded)"] += 1
                            examples["state"].append(f"{where} {job}")
                        if ja["record"] != jb["record"]:
                            c["jobs with the same placement and another cache record"] += 1
                if same_session and da["nodes"] != db["nodes"]:
                    c["sessions with the same placements and other node resources"] += 1
                    examples["nodes"].append(where)
                if not same_session:
                    c["sessions that differ in placements"] += 1
                if da["trials"] > 0 or db["trials"] > 0:
                    c["sessions with trials of the retry in either tree"] += 1
                    attempts_old += attempts(da)
                    attempts_new += attempts(db)
                c[f"trials of the retry, {old}"] += int(da["trials"])
                c[f"trials of the retry, {new}"] += int(db["trials"])
                for d, tree in ((da, old), (db, new)):
                    for violation in d.get("violations") or []:
                        c[f"VIOLATIONS in {tree}"] += 1
    for name in sorted(c):
        print(f"    {c[name]:7d}  {name}")
    if attempts_old:
        print(f"  task attempts in the sessions with trials of the retry: {attempts_old} -> {attempts_new} ({(attempts_new / attempts_old - 1) * 100:+.1f} %)")
    for kind in ("lost", "gained", "moved", "report", "state", "nodes"):
        for example in examples[kind][:12]:
            print(f"    {kind}: {example[:400]}")
        if len(examples[kind]) > 12:
            print(f"    {kind}: ... {len(examples[kind])} in all")


all_problems = []
for tree in RETRY_TREES:
    all_problems += check_on_off(tree)
compare_trees(RETRY_TREES[0], RETRY_TREES[1])
compare_trees(RETRY_TREES[1], RETRY_TREES[2])
for pair in filter(None, os.environ.get("REGR_COMPARE", "").split(",")):
    compare_trees(*pair.split(":"))
print()
print(f"TOTAL PROBLEMS on against off: {len(all_problems)}")
