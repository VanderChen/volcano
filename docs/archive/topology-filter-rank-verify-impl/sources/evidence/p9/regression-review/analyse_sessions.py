#!/usr/bin/env python3
"""Analysis of the multi-session dumps of the P9 regression review (task 015).

usage: analyse_sessions.py <out dir> <tree> [families] [seeds]

Reads <out>/sess-<tree>-<arm>-c<cache>-d<delete>-<family>-s<seed>.jsonl (run-sessions.sh): consecutive
sessions on one scheduler cache with one action. Arms: off, on, onoff (first session with the argument).
Only the standard library is used (run with `uv run --no-project python`).
"""
import collections
import json
import os
import re
import sys

OUT, TREE = sys.argv[1], sys.argv[2]
FAMILIES = sys.argv[3].split(",") if len(sys.argv) > 3 else ["sub", "queue", "anti"]
SEEDS = sys.argv[4].split(",") if len(sys.argv) > 4 else ["1", "2"]
SESSION_FIELDS = ["start", "nodes", "ledger", "podWrites", "pgWrites", "events"]
JOB_FIELDS = ["class", "placed", "report", "state"]


def load(arm, cache, delete, family, seed):
    name = os.path.join(OUT, f"sess-{TREE}-{arm}-c{cache}-d{delete}-{family}-s{seed}.jsonl")
    if not os.path.exists(name):
        return None
    runs = collections.defaultdict(list)
    with open(name) as lines:
        for line in lines:
            d = json.loads(line)
            runs[(d["scenario"], d["keySet"])].append(d)
    return runs


def succeeded(sessions):
    return any(e["end"] == "succeeded" for d in sessions for e in (d.get("ends") or []))


def differences(a, b, counts):
    diff = [f for f in SESSION_FIELDS if a.get(f) != b.get(f)]
    for job in a["jobs"]:
        diff += [f"{job}.{f}" for f in JOB_FIELDS if a["jobs"][job][f] != b["jobs"][job][f]]
    if counts and a["counts"] != b["counts"]:
        diff.append("counts")
    return diff


def violations(runs):
    return [f"scenario {key[0]} [{key[1]}] session {d['session']}: {v}" for key, sessions in runs.items() for d in sessions for v in (d.get("violations") or [])]


def writes(sessions_by_run, label):
    by_session = collections.defaultdict(collections.Counter)
    for sessions in sessions_by_run:
        for d in sessions:
            c = by_session[d["session"]]
            c["pod status"] += len(d.get("podWrites") or [])
            c["PodGroup"] += len(d.get("pgWrites") or [])
            c["events"] += len(d.get("events") or [])
    print(f"    writes per session index, {label}: " + "; ".join(
        f"s{index}: {c['pod status']} pod status, {c['PodGroup']} PodGroup, {c['events']} events" for index, c in sorted(by_session.items())))


def compare(name, reference, other, delete, cache, from_session=1, quiet_arm="other", allow_placing=False):
    """`other` against `reference`, session by session, in the scenarios in which the retry places no job."""
    print()
    print(f"--- {name} (delete after session {delete}, unschedulable job cache {'on' if cache else 'off'})")
    c = collections.Counter()
    problems = []
    quiet_ref, quiet_other = [], []
    for family in FAMILIES:
        for seed in SEEDS:
            ref, oth = load(reference, cache, delete, family, seed), load(other, cache, delete, family, seed)
            if ref is None or oth is None:
                continue
            for v in violations(ref) + violations(oth):
                problems.append(f"{family} s{seed}: VIOLATION {v}")
            for key in sorted(ref):
                c["scenario x argument set"] += 1
                a, b = ref[key], oth[key]
                placing = succeeded(b) or succeeded(a)
                if placing and not allow_placing:
                    c["with a job the retry places (not compared)"] += 1
                    continue
                c["compared, with a job the retry placed"] += placing
                later_trials = sum(d["trials"] for d in (b if quiet_arm == "other" else a) if d["session"] >= from_session)
                if from_session > 1 and later_trials:
                    c["with trials of the retry in a later session (not compared)"] += 1
                    continue
                c["compared"] += 1
                quiet_ref.append(a)
                quiet_other.append(b)
                unplaced = any(j["class"] == "nothing" for d in a for j in d["jobs"].values())
                c["compared, with a job that stays unplaced in some session"] += unplaced
                if any(d["trials"] > 0 for d in b):
                    c["compared, with trials of the retry"] += 1
                for da, db in zip(a, b):
                    if da["session"] < from_session:
                        continue
                    c["sessions compared"] += 1
                    c["sessions compared with trials of the retry"] += db["trials"] > 0
                    diff = differences(da, db, counts=db["trials"] == 0 and da["trials"] == 0)
                    if diff:
                        c["sessions that differ"] += 1
                        problems.append(f"{family} s{seed} scenario {key[0]} [{key[1]}] session {da['session']}: differs in {diff}")
    for label in sorted(c):
        print(f"    {c[label]:6d}  {label}")
    writes(quiet_ref, reference)
    writes(quiet_other, other)
    print(f"    PROBLEMS: {len(problems)}")
    for problem in problems[:25]:
        print("      " + problem[:330])
    return problems


def sleepers(arm, delete):
    """Jobs that the run with the unschedulable job cache leaves unplaced at the end although the same
    run without the cache places them: the cache keeps them asleep after the pod was deleted."""
    print()
    print(f"--- unschedulable job cache, arm {arm}: jobs left unplaced at the end that the run without the cache places (delete after session {delete})")
    c = collections.Counter()
    examples = []
    for family in FAMILIES:
        for seed in SEEDS:
            plain, cached = load(arm, 0, delete, family, seed), load(arm, 1, delete, family, seed)
            if plain is None or cached is None:
                continue
            for key in sorted(plain):
                a, b = plain[key], cached[key]
                c["scenario x argument set"] += 1
                skipped = collections.Counter()
                for d in b:
                    for job in re.findall(r"job (\S+): allocated \S+ skip allocate=true", d["start"]):
                        skipped[job] += 1
                for job in a[-1]["jobs"]:
                    ja, jb = a[-1]["jobs"][job], b[-1]["jobs"][job]
                    c["jobs"] += 1
                    c["jobs left out by the cache in at least one session"] += skipped[job] > 0
                    if ja["class"] != "nothing" and jb["class"] == "nothing":
                        c["placed without the cache, unplaced with it at the end"] += 1
                        # Was it placed before the deletion without the cache as well? Then the cache is not the reason.
                        examples.append(f"{family} s{seed} scenario {key[0]} [{key[1]}] {job}: left out in {skipped[job]} sessions; without the cache {[d['jobs'][job]['class'] for d in a]}; with it {[d['jobs'][job]['class'] for d in b]}")
                    elif ja["class"] == "nothing" and jb["class"] != "nothing":
                        c["unplaced without the cache, placed with it at the end"] += 1
                    elif ja["placed"] != jb["placed"]:
                        c["placed on other nodes"] += 1
    for label in sorted(c):
        print(f"    {c[label]:6d}  {label}")
    for example in examples[:15]:
        print("      " + example[:400])
    return c, examples


all_problems = []
for delete in ((0,) if os.environ.get("REGR_ONLY_D0") else (0, 2)):
    all_problems += compare("on against off", "off", "on", delete, 0)
    all_problems += compare("the argument only in the first session (onoff) against off", "off", "onoff", delete, 0)
    all_problems += compare("the argument only in the first session (onoff) against always on, from session 2, where on makes no trial later", "on", "onoff", delete, 0, from_session=2, quiet_arm="ref", allow_placing=True)
compare("on against off WITH the cache: differences are expected where one arm caches the job", "off", "on", 2, 1)
sleepers("off", 2)
sleepers("on", 2)
print()
print(f"TOTAL PROBLEMS without the cache: {len(all_problems)}")
