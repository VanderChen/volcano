"""Round 8, proposal analyst: experiments for part B (adversarial model experiments).

Run:  uv run --no-project python exp_b.py [b1 b2u b2s b3 b4 b5 c1 p1 p2 d1]
"""
from __future__ import annotations

import itertools
import random
import sys
import time
from collections import Counter
from multiprocessing import Pool

sys.dont_write_bytecode = True

from ladder import (Cost, interchangeable, pre_alone, pre_capacity, pre_count, root_of, run, topo2, topo3,  # noqa: E402
                    trial)
from model import Job, Policy, SubJob, gen_topology, hall, oracle  # noqa: E402
from termination import eff_limit  # noqa: E402

POLICIES = [("bestfit", "bestfit"), ("emptiest", "emptiest"), ("name", "bestfit")]
WORKERS = 28


def pol(p=POLICIES[0]):
    return Policy(rank=p[0], node=p[1], rng=random.Random(0))


def describe(topo, job, order=None):
    racks = [d for d in topo.domains if d.tier == 1]
    parts = []
    for d in sorted(racks, key=lambda d: d.name):
        parts.append(f"{d.name}:{'+'.join(str(topo.free[n]) for n in sorted(d.nodes))}")
    subs = []
    for i in (order or range(len(job.subjobs))):
        s = job.subjobs[i]
        text = f"{s.name}(size {len(s.tasks)}, limit {s.limit}"
        if s.allowed is not None:
            text += ", nodes " + ",".join(str(n) for n in sorted(s.allowed))
        subs.append(text + ")")
    return "free " + " ".join(parts) + "; SubJobs in queue order: " + " ".join(subs)


def show(result, job):
    names = [s.name for s in job.subjobs]
    for n, (order, blocked, ok) in enumerate(result.trace):
        what = "normal trial" if n == 0 else f"retry {n}"
        print(f"        {what:12s} order [{' '.join(names[i] for i in order)}]  "
              + ("placed" if ok else f"blocked [{' '.join(names[i] for i in blocked)}]"))
    print(f"        ended: {result.how}")


class Tally:
    def __init__(self, rules):
        self.rules = rules
        self.rows = {name: Counter() for name, _ in rules}

    def add(self, topo, job, container, order, p=POLICIES[0], feasible=True, cost=False):
        out = {}
        for name, kw in self.rules:
            c = Cost() if cost else None
            r = run(topo, job, container, order, pol(p), cost=c, **kw)
            row = self.rows[name]
            row["runs"] += 1
            row["miss"] += feasible and not r.ok
            assert feasible or not r.ok
            row["retries"] += r.retries
            row["worst"] = max(row["worst"], r.retries)
            row["repeats"] += r.repeats
            row["pblocked"] += r.pblocked
            row["at_k"] += r.retries >= len(order)
            if c:
                row["tasks"] += c.tasks
                row["trials"] += c.trials
            out[name] = r
        return out

    def merge(self, other):
        for name, row in other.rows.items():
            mine = self.rows[name]
            for field, value in row.items():
                mine[field] = max(mine[field], value) if field == "worst" else mine[field] + value

    def show(self, what="missed", cost=False):
        for name, _ in self.rules:
            row = self.rows[name]
            line = (f"    {name:52s} {what} {row['miss']:6d}  retries {row['retries']:7d}  most {row['worst']:4d}"
                    f"  repeated orders {row['repeats']:5d}")
            if cost:
                line += f"  Job-level trials {row['trials']:7d}  task attempts {row['tasks']:9d}"
            print(line)


# --- b1: class H, exhaustive -----------------------------------------------------------------

B1_RULES = [
    ("ladder, key limit+size (draft)", dict(rule="ladder", key="limit_size")),
    ("ladder, key limit+hosts", dict(rule="ladder", key="limit_hosts")),
    ("ladder, draft, rest sorted", dict(rule="ladder", key="limit_size", rest="sorted")),
    ("ladder, draft, no repeated order", dict(rule="ladder", key="limit_size", dedupe=True)),
    ("ladder, draft, stop when promoted is blocked", dict(rule="ladder", key="limit_size", pstop=True)),
    ("class ladder", dict(rule="class", key="limit_size")),
    ("one sorted retry", dict(rule="sorted", key="limit_size")),
    ("move-to-front until repeat", dict(rule="mtf")),
    ("move-to-front, budget 4", dict(rule="mtf", cap=4)),
    ("ladder, no key (queue order inside P)", dict(rule="ladder", key="queue")),
    ("ladder, key hosts before limit", dict(rule="ladder", key="hosts")),
    ("promote once, newest first", dict(rule="once")),
]
B1_GUARANTEED = 7  # the first rules must never miss on a placeable container of class H


def b1_work(arg):
    kind, topologies = arg
    limits_set = (1, 2, None) if kind == 2 else (1, 2, 3, None)
    tally = Tally(B1_RULES)
    stats = Counter()
    worst_gap = Counter()
    for spec in topologies:
        topo = topo2(spec) if kind == 2 else topo3(spec)
        root = root_of(topo)
        for size in (1, 2):
            for k in range(2, 6):
                for limits in itertools.product(limits_set, repeat=k):
                    job = Job([SubJob(f"u{i}", (1,) * size, limits[i]) for i in range(k)])
                    feasible = hall(topo, job, root)
                    lim = [eff_limit(root, s) for s in job.subjobs]
                    mq = lim.count(max(lim))
                    order = list(range(k))
                    assert pre_count(topo, job, root) == feasible
                    for p in POLICIES:
                        stats["normal trials"] += 1
                        first = trial(topo, job, root, order, pol(p))
                        if first[0] is not None:
                            assert feasible
                            stats["placed by the normal trial"] += 1
                            continue
                        if feasible:
                            stats["placeable, normal trial fails"] += 1
                            out = tally.add(topo, job, root, order, p, True)
                            for name, _ in B1_RULES[:B1_GUARANTEED]:
                                r = out[name]
                                assert r.ok, (spec, size, limits, p, name)
                                if name.startswith("ladder"):
                                    assert r.retries <= k - mq and not r.pblocked and r.repeats == 0, (spec, size, limits, p, name)
                            draft = out[B1_RULES[0][0]]
                            stats["ladder retries == k - m_q"] += draft.retries == k - mq
                            worst_gap[(k, draft.retries)] += 1
                            continue
                        # not placeable
                        stats["not placeable"] += 1
                        if not first[1]:
                            stats["not placeable: nothing was blocked after a placement (no retry)"] += 1
                            continue
                        gate = pre_capacity(topo, job, root)
                        stats["not placeable, retry candidate"] += 1
                        stats["not placeable, retry candidate, capacity gate passes"] += gate
                        stats["not placeable, retry candidate, every SubJob alone fits"] += pre_alone(topo, job, root)
                        if not gate:
                            continue
                        for name, kw in (("ladder", dict(rule="ladder")), ("ladder dedupe", dict(rule="ladder", dedupe=True)),
                                         ("mtf", dict(rule="mtf")), ("mtf4", dict(rule="mtf", cap=4)), ("class", dict(rule="class"))):
                            r = run(topo, job, root, order, pol(p), **kw)
                            assert not r.ok and (r.retries <= k or name.startswith("mtf"))
                            stats[f"gate passes, not placeable: retries of {name}"] += r.retries
                            stats[f"gate passes, not placeable: {name} used k retries"] += r.retries == k
                            stats[f"gate passes, not placeable: most retries of {name}"] = max(
                                stats[f"gate passes, not placeable: most retries of {name}"], r.retries)
                            stats[f"gate passes, not placeable: {name} repeated an order"] += r.repeats > 0
    return tally, stats, worst_gap


def chunks(items, n):
    size = max(1, len(items) // n)
    return [items[i:i + size] for i in range(0, len(items), size)]


def b1():
    started = time.time()
    two = [caps for r in range(1, 5) for caps in itertools.product(range(4), repeat=r)]
    shapes = [caps for r in range(1, 4) for caps in itertools.product(range(3), repeat=r)]
    three = [[list(a), list(b)] for a in shapes for b in shapes]
    jobs = [(2, part) for part in chunks(two, WORKERS)] + [(3, part) for part in chunks(three, WORKERS * 4)]
    tally, stats, gap = Tally(B1_RULES), Counter(), Counter()
    with Pool(WORKERS) as pool:
        for t, s, g in pool.imap_unordered(b1_work, jobs):
            tally.merge(t)
            gap.update(g)
            for field, value in s.items():
                stats[field] = max(stats[field], value) if "most retries" in field else stats[field] + value
    print(f"b1: class H, exhaustive. Two tiers: 1-4 racks holding 0-3 ({len(two)} topologies), limits rack / container tier / none. "
          f"Three tiers: 2 zones of 1-3 racks holding 0-2 ({len(three)} topologies), limits rack / zone / container tier / none. "
          f"2-5 SubJobs of 1 or 2 tasks, every sequence of limits, 3 choice policies ({time.time() - started:.0f}s)")
    for field in sorted(stats):
        print(f"    {field}: {stats[field]}")
    print("  placeable containers whose normal trial fails:")
    tally.show()
    print("  draft ladder, retries until success by number of SubJobs (k: retries -> runs):")
    for k in range(2, 6):
        print(f"    k={k}: " + ", ".join(f"{r} -> {gap[(kk, r)]}" for kk, r in sorted(gap) if kk == k))


# --- b2u: SubJobs with their own node sets (unit class), exhaustive --------------------------

def has_matching(allowed, n):
    match = [-1] * n

    def augment(i, seen):
        for node in allowed[i]:
            if node in seen:
                continue
            seen.add(node)
            if match[node] < 0 or augment(match[node], seen):
                match[node] = i
                return True
        return False

    return all(augment(i, set()) for i in range(len(allowed)))


B2U_RULES = [
    ("move-to-front until repeat", dict(rule="mtf")),
    ("move-to-front, budget 4", dict(rule="mtf", cap=4)),
    ("ladder, key limit+size (draft)", dict(rule="ladder", key="limit_size")),
    ("ladder, key limit+hosts", dict(rule="ladder", key="limit_hosts")),
    ("ladder, key limit+hosts, rest sorted", dict(rule="ladder", key="limit_hosts", rest="sorted")),
    ("class ladder, key limit+hosts", dict(rule="class", key="limit_hosts")),
    ("one sorted retry, key limit+hosts", dict(rule="sorted", key="limit_hosts")),
    ("promote once, newest first", dict(rule="once")),
]


def b2u_work(arg):
    n, k, firsts = arg
    subsets = [frozenset(c) for r in range(1, n + 1) for c in itertools.combinations(range(n), r)]
    topo = topo2([1] * n)
    root = root_of(topo)
    tally = Tally(B2U_RULES)
    stats = Counter()
    smallest = {}
    for first in firsts:
        for rest in itertools.product(subsets, repeat=k - 1):
            allowed = (first,) + rest
            if not has_matching(allowed, n):
                continue
            stats["feasible"] += 1
            job = Job([SubJob(f"u{i + 1}", (1,), 1, allowed[i]) for i in range(k)])
            order = list(range(k))
            if trial(topo, job, root, order, pol(("name", "bestfit")))[0] is not None:
                continue
            stats["feasible, normal trial fails"] += 1
            out = tally.add(topo, job, root, order, ("name", "bestfit"), True)
            assert out["move-to-front until repeat"].ok
            weight = (sum(len(a) for a in allowed), tuple(sorted(a) for a in allowed))
            for name, r in out.items():
                if not r.ok and (name not in smallest or weight < smallest[name][0]):
                    smallest[name] = (weight, allowed)
    return n, k, tally, stats, smallest


def b2u():
    print("b2u: one task per SubJob, one slot per rack, every SubJob has its own rack set (unit class); "
          "exhaustive over the rack sets, preference by rack name")
    for n, k in ((2, 2), (3, 2), (3, 3), (4, 3), (4, 4), (5, 4), (5, 5)):
        started = time.time()
        subsets = [frozenset(c) for r in range(1, n + 1) for c in itertools.combinations(range(n), r)]
        with Pool(WORKERS) as pool:
            parts = pool.map(b2u_work, [(n, k, part) for part in chunks(subsets, WORKERS)])
        tally, stats, smallest = Tally(B2U_RULES), Counter(), {}
        for _, _, t, s, sm in parts:
            tally.merge(t)
            stats.update(s)
            for name, item in sm.items():
                if name not in smallest or item[0] < smallest[name][0]:
                    smallest[name] = item
        print(f"  {k} SubJobs, {n} racks: {stats['feasible']} feasible, {stats['feasible, normal trial fails']} of them fail "
              f"the normal trial ({time.time() - started:.0f}s)")
        tally.show()
        for name, (weight, allowed) in sorted(smallest.items()):
            topo = topo2([1] * n)
            job = Job([SubJob(f"u{i + 1}", (1,), 1, allowed[i]) for i in range(k)])
            print(f"    smallest instance missed by '{name}': " + describe(topo, job))
            if (n, k) in ((4, 4), (4, 3), (3, 3)) and name in ("ladder, key limit+size (draft)", "ladder, key limit+hosts",
                                                                 "move-to-front, budget 4"):
                kw = dict(B2U_RULES)[name]
                show(run(topo, job, root_of(topo), list(range(k)), pol(("name", "bestfit")), trace=True, **kw), job)
                print("      move-to-front until repeat on the same instance:")
                show(run(topo, job, root_of(topo), list(range(k)), pol(("name", "bestfit")), "mtf", trace=True), job)


# --- b2s: SubJobs of different sizes, exhaustive ----------------------------------------------

B2S_RULES = [
    ("move-to-front until repeat", dict(rule="mtf")),
    ("move-to-front, budget 4", dict(rule="mtf", cap=4)),
    ("ladder, key limit+size (draft)", dict(rule="ladder", key="limit_size")),
    ("ladder, key limit only", dict(rule="ladder", key="limit")),
    ("ladder, key limit+hosts", dict(rule="ladder", key="limit_hosts")),
    ("ladder, draft, rest sorted", dict(rule="ladder", key="limit_size", rest="sorted")),
    ("ladder, draft, stop when promoted is blocked", dict(rule="ladder", key="limit_size", pstop=True)),
    ("class ladder, key limit+size", dict(rule="class", key="limit_size")),
    ("one sorted retry, key limit+size", dict(rule="sorted", key="limit_size")),
]


def b2s_work(arg):
    k, caps_list = arg
    tally = Tally(B2S_RULES)
    stats = Counter()
    smallest = {}
    for caps in caps_list:
        topo = topo2(caps)
        root = root_of(topo)
        for sizes in itertools.product(range(1, min(4, max(caps)) + 1), repeat=k):
            if sum(sizes) > sum(caps):
                continue
            job = Job([SubJob(f"u{i + 1}", (1,) * sizes[i], 1) for i in range(k)])
            order = list(range(k))
            if trial(topo, job, root, order, pol())[0] is not None:
                continue
            if oracle(topo, job) is None:
                continue
            stats["feasible, normal trial fails"] += 1
            out = tally.add(topo, job, root, order, POLICIES[0], True)
            weight = (sum(caps), sum(sizes), caps, sizes)
            a, b = out["move-to-front until repeat"].ok, out["ladder, key limit+size (draft)"].ok
            for label, hit in (("move-to-front until repeat misses, draft ladder finds", b and not a),
                               ("draft ladder misses, move-to-front until repeat finds", a and not b),
                               ("both miss", not a and not b),
                               ("every rule misses", not any(r.ok for r in out.values()))):
                if hit:
                    stats[label] += 1
                    if label not in smallest or weight < smallest[label][0]:
                        smallest[label] = (weight, caps, sizes)
    return k, tally, stats, smallest


def b2s():
    print("b2s: SubJobs of different sizes, each limited to one rack; exhaustive: racks hold 1-6, sizes 1-4, bestfit choices")
    for racks, k in ((2, 3), (2, 4), (3, 3), (3, 4), (3, 5), (4, 4)):
        started = time.time()
        caps_all = list(itertools.product(range(1, 7), repeat=racks))
        with Pool(WORKERS) as pool:
            parts = pool.map(b2s_work, [(k, part) for part in chunks(caps_all, WORKERS * 2)])
        tally, stats, smallest = Tally(B2S_RULES), Counter(), {}
        for _, t, s, sm in parts:
            tally.merge(t)
            stats.update(s)
            for label, item in sm.items():
                if label not in smallest or item[0] < smallest[label][0]:
                    smallest[label] = item
        print(f"  {k} SubJobs, {racks} racks: {stats['feasible, normal trial fails']} feasible instances fail the normal trial "
              f"({time.time() - started:.0f}s)")
        tally.show()
        for label in sorted(smallest):
            _, caps, sizes = smallest[label]
            topo = topo2(caps)
            job = Job([SubJob(f"u{i + 1}", (1,) * sizes[i], 1) for i in range(k)])
            print(f"    {label}: {stats[label]} instances; smallest: " + describe(topo, job))
            if (racks, k) in ((2, 3), (2, 4), (3, 3), (3, 4)) and label != "every rule misses":
                for name in ("ladder, key limit+size (draft)", "move-to-front until repeat"):
                    print(f"      {name}:")
                    show(run(topo, job, root_of(topo), list(range(k)), pol(), trace=True, **dict(B2S_RULES)[name]), job)


# --- b3: key choices and the order of the SubJobs outside P -----------------------------------

def b3_rules():
    rules = [("move-to-front, budget 4", dict(rule="mtf", cap=4)), ("move-to-front until repeat", dict(rule="mtf"))]
    for key in ("queue", "limit", "limit_size", "limit_hosts", "limit_size_hosts", "size", "hosts"):
        rules.append((f"ladder, key {key}", dict(rule="ladder", key=key)))
    for key in ("limit_size", "limit_hosts"):
        rules.append((f"ladder, key {key}, rest sorted", dict(rule="ladder", key=key, rest="sorted")))
        rules.append((f"ladder, key {key}, stop when promoted is blocked", dict(rule="ladder", key=key, pstop=True)))
        rules.append((f"ladder, key {key}, no repeated order", dict(rule="ladder", key=key, dedupe=True)))
        rules.append((f"class ladder (interchangeable), key {key}", dict(rule="class", key=key)))
        rules.append((f"one sorted retry, key {key}", dict(rule="sorted", key=key)))
    rules.append(("promote once, newest first", dict(rule="once")))
    return rules


def family_t2(n=40000, seed=3):
    """The instances of termination.py t2."""
    rng = random.Random(seed)
    for _ in range(n):
        topo = gen_topology(rng, tiers=2, fan=(2, 3), per_rack=(1, 1), caps=(3, 4, 5, 6, 7, 8))
        m = rng.randint(3, 6)
        job = Job([SubJob(f"u{i}", (1,) * rng.randint(1, 4), 1) for i in range(m)])
        if sum(len(u.tasks) for u in job.subjobs) < sum(topo.cap) - 1 or oracle(topo, job) is None:
            continue
        yield topo, job


def family_t3(n=40000, seed=5):
    """The instances of termination.py t3."""
    rng = random.Random(seed)
    for _ in range(n):
        topo = gen_topology(rng, tiers=2, fan=(3, 6), per_rack=(1, 1), caps=(1, 1, 2))
        nodes = list(range(len(topo.cap)))
        m = rng.randint(3, 6)
        subs = [SubJob(f"u{i}", (1,), 1, frozenset(rng.sample(nodes, rng.randint(1, min(3, len(nodes)))))) for i in range(m)]
        job = Job(subs)
        if oracle(topo, job) is None:
            continue
        yield topo, job


def family_mixed(n=60000, seed=17):
    """Three tiers, SubJobs of 1-3 tasks, limits rack / zone / none, a third of the SubJobs pinned to
    a pool of nodes; capacity tight. Outside class H in every respect."""
    rng = random.Random(seed)
    for _ in range(n):
        topo = gen_topology(rng, tiers=3, fan=(2, 3), per_rack=(1, 2), caps=(1, 2, 2, 3, 4))
        nodes = list(range(len(topo.cap)))
        pool = frozenset(rng.sample(nodes, max(1, len(nodes) // 2)))
        m = rng.randint(3, 6)
        subs = []
        for i in range(m):
            subs.append(SubJob(f"u{i}", (1,) * rng.randint(1, 3), rng.choice((1, 1, 2, None)),
                               pool if rng.random() < 0.33 else None))
        job = Job(subs)
        if sum(len(u.tasks) for u in subs) < sum(topo.cap) - 3 or oracle(topo, job) is None:
            continue
        yield topo, job


def b3():
    for label, family in (("t2: SubJobs of different sizes, one rack each, tight", family_t2),
                          ("t3: same-size SubJobs with their own node sets", family_t3),
                          ("mixed: sizes, limits and node pools all differ, tight", family_mixed)):
        started = time.time()
        tally = Tally(b3_rules())
        feasible = entered = 0
        for topo, job in family():
            feasible += 1
            order = list(range(len(job.subjobs)))
            if trial(topo, job, root_of(topo), order, pol())[0] is not None:
                continue
            entered += 1
            tally.add(topo, job, root_of(topo), order, POLICIES[0], True, cost=True)
        print(f"b3 {label}: {feasible} feasible instances, {entered} fail the normal trial ({time.time() - started:.0f}s)")
        tally.show(cost=True)


# --- b4: can k retries with k different orders happen? ----------------------------------------

def b4(seed=23, n=600000):
    """Random search outside class H for runs of the ladder that use k retries, none of them a repeated
    order, in containers that pass the capacity gate."""
    rng = random.Random(seed)
    best = {}
    seen = Counter()
    for _ in range(n):
        racks = rng.randint(2, 4)
        topo = topo2([rng.randint(1, 6) for _ in range(racks)])
        k = rng.randint(2, 5)
        subs = [SubJob(f"u{i + 1}", (1,) * rng.randint(1, 4), rng.choice((1, 1, 2))) for i in range(k)]
        job = Job(subs)
        root = root_of(topo)
        if not pre_capacity(topo, job, root):
            continue
        r = run(topo, job, root, list(range(k)), pol(), "ladder", key="limit_size", dedupe=True)
        seen[(k, r.retries)] += 1
        if r.retries == k:
            weight = (sum(topo.cap), sum(len(s.tasks) for s in subs))
            slot = (k, r.ok)
            if slot not in best or weight < best[slot][0]:
                best[slot] = (weight, topo, job)
    print("b4: ladder with the repeated-order check, random instances with SubJobs of different sizes and limits that pass "
          f"the capacity gate ({sum(seen.values())} instances): retries started (k: retries -> runs)")
    for k in range(2, 6):
        print(f"    k={k}: " + ", ".join(f"{r} -> {c}" for (kk, r), c in sorted(seen.items()) if kk == k))
    for (k, ok), (_, topo, job) in sorted(best.items()):
        feasible = oracle(topo, job) is not None
        print(f"  k={k}: smallest instance found with k retries, all orders different, "
              f"{'placed by the last retry' if ok else 'not placed'} (a legal placement {'exists' if feasible else 'does not exist'}): "
              + describe(topo, job))
        show(run(topo, job, root_of(topo), list(range(k)), pol(), "ladder", key="limit_size", dedupe=True, trace=True), job)


# --- b5: containers without a placement, growth with k ----------------------------------------

B5_RULES = [
    ("move-to-front, budget 4", dict(rule="mtf", cap=4)),
    ("ladder (draft)", dict(rule="ladder", key="limit_size")),
    ("ladder, no repeated order", dict(rule="ladder", key="limit_size", dedupe=True)),
    ("ladder, stop when promoted is blocked", dict(rule="ladder", key="limit_size", pstop=True)),
    ("ladder, both", dict(rule="ladder", key="limit_size", pstop=True, dedupe=True)),
    ("class ladder", dict(rule="class", key="limit_size")),
    ("one sorted retry", dict(rule="sorted", key="limit_size")),
]


def big_grid(rng, k, size):
    """A grid whose free capacity is about 1.0-1.3 times the request of k SubJobs of `size` tasks."""
    from termination import grid
    cap = rng.choice((2, 3, 4))
    used = rng.choice((0.2, 0.5, 0.8))
    zones = rng.choice((2, 4, 8))
    per_rack = 2 * cap * (1 - used / 2)
    racks = max(2, round(k * size * rng.uniform(1.0, 1.3) / per_rack / zones))
    return grid(rng, zones, racks, 2, cap, used=used)


def big_h(rng, k, feasible):
    """Class H at any k: capacity suffices; the counting condition holds (feasible) or not."""
    from termination import scale_job
    while True:
        size = rng.choice((2, 3, 4))
        topo = big_grid(rng, k, size)
        job = scale_job(rng, k, size, weights=rng.choice(((1, 1, 1), (3, 1, 1), (1, 3, 1), (1, 1, 3))))
        root = root_of(topo)
        if sum(topo.free) >= k * size and hall(topo, job, root) == feasible:
            return topo, job, root


def b5_h_work(arg):
    k, seed, n = arg
    rng = random.Random(seed)
    tally = Tally(B5_RULES)
    stats = Counter()
    for _ in range(n):
        topo, job, root = big_h(rng, k, False)
        order = list(range(k))
        rng.shuffle(order)
        stats["limit classes, mean x100"] += 100 * len({eff_limit(root, s) for s in job.subjobs})
        stats["counting pre-check fails"] += not pre_count(topo, job, root)
        stats["some SubJob alone does not fit"] += not pre_alone(topo, job, root)
        first = trial(topo, job, root, order, pol())
        stats["retry candidates"] += bool(first[1])
        tally.add(topo, job, root, order, POLICIES[0], False, cost=True)
    return k, tally, stats


def big_sizes(rng, k):
    """Outside class H at any k: SubJobs of 1-4 tasks with limits rack / zone / none; capacity tight."""
    while True:
        topo = big_grid(rng, k, 2.5)
        weights = rng.choice(((1, 1, 1), (3, 1, 1), (1, 3, 1), (1, 1, 3)))
        limits = rng.choices((1, 2, None), weights=weights, k=k)
        job = Job([SubJob(f"u{i}", (1,) * rng.randint(1, 4), limits[i]) for i in range(k)])
        demand = sum(len(s.tasks) for s in job.subjobs)
        if demand <= sum(topo.free) <= demand * 1.25:
            return topo, job, root_of(topo)


def b5_s_work(arg):
    k, seed, n = arg
    rng = random.Random(seed)
    tally = Tally(B5_RULES)
    stats = Counter()
    got = 0
    while got < n:
        topo, job, root = big_sizes(rng, k)
        order = list(range(k))
        first = trial(topo, job, root, order, pol())
        stats["containers generated"] += 1
        if first[0] is not None or not first[1]:
            continue
        stats["entered the retry"] += 1
        r = run(topo, job, root, order, pol(), "ladder", key="limit_size")
        if r.ok:
            stats["entered the retry and the draft ladder placed it"] += 1
            stats["retries of the draft ladder when it placed the Job"] += r.retries
            stats["most retries of the draft ladder when it placed the Job"] = max(
                stats["most retries of the draft ladder when it placed the Job"], r.retries)
            continue
        got += 1
        stats["counting pre-check fails (proved not placeable)"] += not pre_count(topo, job, root)
        stats["some SubJob alone does not fit"] += not pre_alone(topo, job, root)
        for name, kw in B5_RULES:
            c = Cost()
            rr = run(topo, job, root, order, pol(), cost=c, **kw)
            row = tally.rows[name]
            row["runs"] += 1
            row["miss"] += rr.ok          # here: placed although the draft ladder did not
            row["retries"] += rr.retries
            row["worst"] = max(row["worst"], rr.retries)
            row["repeats"] += rr.repeats
            row["tasks"] += c.tasks
            row["trials"] += c.trials
    return k, tally, stats


def b5():
    per = {8: 40, 16: 40, 32: 20, 64: 10, 128: 4}
    for label, work in (("class H, no placement in the container although capacity suffices", b5_h_work),
                        ("SubJobs of different sizes and limits, tight capacity; containers where the draft ladder ends "
                         "without a placement (whether one exists is not known)", b5_s_work)):
        print(f"b5 {label}")
        for k in (8, 16, 32, 64, 128):
            started = time.time()
            with Pool(16) as pool:
                parts = pool.map(work, [(k, 1000 * k + i, per[k]) for i in range(16)])
            tally, stats = Tally(B5_RULES), Counter()
            for _, t, s in parts:
                tally.merge(t)
                for f, v in s.items():
                    stats[f] = max(stats[f], v) if f.startswith("most") else stats[f] + v
            runs = tally.rows[B5_RULES[0][0]]["runs"]
            print(f"  k={k}: {runs} containers ({time.time() - started:.0f}s); " + "; ".join(f"{f}: {v}" for f, v in sorted(stats.items())))
            for name, _ in B5_RULES:
                row = tally.rows[name]
                print(f"    {name:40s} retries per container {row['retries'] / runs:6.2f}  most {row['worst']:4d}  "
                      f"task attempts per container {row['tasks'] / runs:9.1f}  repeated orders {row['repeats']:5d}"
                      + (f"  placed {row['miss']}" if row["miss"] else ""))
            sys.stdout.flush()


# --- c1: class H at scale, placeable, adversarial initial order -------------------------------

C1_RULES = [
    ("move-to-front, budget 4", dict(rule="mtf", cap=4)),
    ("move-to-front until repeat (stopped at 2000)", dict(rule="mtf", cap=2000)),
    ("ladder (draft)", dict(rule="ladder", key="limit_size")),
    ("ladder, rest sorted", dict(rule="ladder", key="limit_size", rest="sorted")),
    ("class ladder", dict(rule="class", key="limit_size")),
    ("one sorted retry", dict(rule="sorted", key="limit_size")),
]


def c1_work(arg):
    k, seed, n = arg
    rng = random.Random(seed)
    tally = Tally(C1_RULES)
    stats = Counter()
    got = 0
    while got < n:
        topo, job, root = big_h(rng, k, True)
        stats["placeable containers generated"] += 1
        lim = [eff_limit(root, s) for s in job.subjobs]
        order = list(range(k))
        rng.shuffle(order)
        order.sort(key=lambda i: -lim[i])          # widest first: the worst queue order for class H
        if trial(topo, job, root, order, pol())[0] is not None:
            continue
        got += 1
        mq = lim.count(max(lim))
        out = tally.add(topo, job, root, order, POLICIES[0], True, cost=True)
        draft = out["ladder (draft)"]
        assert draft.ok and draft.retries <= k - mq and not draft.pblocked and draft.repeats == 0
        stats["bound k - m_q, sum"] += k - mq
        stats["mtf stopped at 2000"] += out["move-to-front until repeat (stopped at 2000)"].how == "cap"
    return k, tally, stats


def c1():
    per = {8: 40, 16: 40, 32: 20, 64: 10, 128: 3}
    print("c1: class H at scale, placeable container, queue order widest first, capacity 1.0-1.3 times the request; "
          "only containers whose normal trial fails")
    for k in (8, 16, 32, 64, 128):
        started = time.time()
        with Pool(16) as pool:
            parts = pool.map(c1_work, [(k, 77 * k + i, per[k]) for i in range(16)])
        tally, stats = Tally(C1_RULES), Counter()
        for _, t, s in parts:
            tally.merge(t)
            stats.update(s)
        runs = tally.rows[C1_RULES[0][0]]["runs"]
        print(f"  k={k}: {runs} containers ({time.time() - started:.0f}s); " + "; ".join(f"{f}: {v}" for f, v in sorted(stats.items())))
        for name, _ in C1_RULES:
            row = tally.rows[name]
            print(f"    {name:46s} missed {row['miss']:4d}  retries per container {row['retries'] / runs:7.2f}  most {row['worst']:5d}  "
                  f"task attempts per container {row['tasks'] / runs:10.1f}")
        sys.stdout.flush()


# --- p1: the pre-checks are necessary conditions ----------------------------------------------

def p1_work(arg):
    seed, n = arg
    from model import _placeable, region
    rng = random.Random(seed)
    stats = Counter()
    for _ in range(n):
        zones = [[rng.choice((0, 1, 2, 3, 4)) for _ in range(rng.randint(1, 3))] for _ in range(rng.randint(1, 3))]
        topo = topo3(zones)
        k = rng.randint(2, 5)
        same = rng.random() < 0.3
        size = rng.randint(1, 3)
        subs = [SubJob(f"u{i}", (1,) * (size if same else rng.randint(1, 4)), rng.choice((1, 2, 3, None))) for i in range(k)]
        job = Job(subs)
        for cont in topo.domains:
            if cont.tier == 1:
                continue
            feasible = _placeable(topo, job, cont, region(topo, job))
            gate, alone, count = pre_capacity(topo, job, cont), pre_alone(topo, job, cont), pre_count(topo, job, cont)
            stats["containers"] += 1
            stats["placeable"] += feasible
            assert not feasible or (gate and alone and count), (zones, subs, cont.name)
            assert not count or alone, "the counting check implies the check of every SubJob alone"
            if feasible:
                continue
            stats["not placeable"] += 1
            stats["not placeable, capacity gate passes"] += gate
            if gate:
                stats["not placeable, gate passes, a SubJob alone does not fit"] += not alone
                stats["not placeable, gate passes, counting check fails"] += not count
                if same:
                    stats["same size: not placeable, gate passes"] += 1
                    stats["same size: not placeable, gate passes, counting check fails"] += not count
    return stats


def p1():
    with Pool(WORKERS) as pool:
        parts = pool.map(p1_work, [(900 + i, 4000) for i in range(WORKERS)])
    stats = Counter()
    for part in parts:
        stats.update(part)
    print("p1: random Jobs (2-5 SubJobs of 1-4 tasks, limits rack / zone / container tier / none; 30% with one size) on "
          "three-tier topologies; every zone and the root as container; exact answer by exhaustive search. "
          "No placeable container fails a pre-check (asserted).")
    for field in sorted(stats):
        print(f"    {field}: {stats[field]}")


def p2_work(arg):
    seed, n = arg
    from model import Domain, Topology, _placeable, region
    from ladder import pre_count_nodes
    rng = random.Random(seed)
    stats = Counter()
    for _ in range(n):
        # two zones of 1-2 racks of 1-2 nodes; nodes hold 0-5; tasks of 1-3 units
        caps, domains, everything = [], [], frozenset()
        for z in range(2):
            zone = frozenset()
            for r in range(rng.randint(1, 2)):
                ids = []
                for _ in range(rng.randint(1, 2)):
                    caps.append(rng.randint(0, 5))
                    ids.append(len(caps) - 1)
                domains.append(Domain(f"z{z}r{r}", 1, frozenset(ids)))
                zone |= frozenset(ids)
            domains.append(Domain(f"z{z}", 2, zone))
            everything |= zone
        domains.append(Domain("root", 3, everything))
        topo = Topology(cap=list(caps), free=list(caps), domains=domains, top=3)
        k = rng.randint(2, 4)
        one = rng.random() < 0.5
        demand = rng.randint(1, 3)
        subs = [SubJob(f"u{i}", (demand if one else rng.randint(1, 3),) * rng.randint(1, 3), rng.choice((1, 2, None))) for i in range(k)]
        job = Job(subs)
        for cont in topo.domains:
            if cont.tier == 1:
                continue
            feasible = _placeable(topo, job, cont, region(topo, job))
            gate, count, nodes = pre_capacity(topo, job, cont), pre_count(topo, job, cont), pre_count_nodes(topo, job, cont)
            stats["containers"] += 1
            stats["placeable"] += feasible
            assert not feasible or (gate and count and nodes), (caps, subs, cont.name)
            if feasible or not gate:
                continue
            stats["not placeable, capacity gate passes"] += 1
            stats["... counting check on domain totals fails"] += not count
            stats["... counting check per node fails"] += not nodes
            stats["... either fails"] += not (count and nodes)
    return stats


def p2():
    with Pool(WORKERS) as pool:
        parts = pool.map(p2_work, [(1900 + i, 4000) for i in range(WORKERS)])
    stats = Counter()
    for part in parts:
        stats.update(part)
    print("p2: tasks of 1-3 units on nodes holding 0-5 (node fragmentation matters), 2-4 SubJobs of 1-3 equal tasks, "
          "limits rack / zone / none; every zone and the root as container; exact answer by exhaustive search. "
          "No placeable container fails a pre-check (asserted).")
    for field in sorted(stats):
        print(f"    {field}: {stats[field]}")


# --- d1: sorting the SubJobs in the normal search ---------------------------------------------

def d1():
    """What 'always sort most-constrained first' would change for Jobs that are placed today."""
    for label, family in (("class H (random limits)", None), ("t2: different sizes", family_t2), ("t3: own node sets", family_t3),
                          ("mixed", family_mixed)):
        stats = Counter()
        if family is None:
            from experiments import gen_homogeneous
            rng = random.Random(41)

            def gen():
                made = 0
                while made < 20000:
                    topo, job = gen_homogeneous(rng)
                    if len(job.subjobs) >= 2 and oracle(topo, job) is not None:
                        made += 1
                        yield topo, job
            family = gen
        for topo, job in family():
            root = root_of(topo)
            order = list(range(len(job.subjobs)))
            if oracle(topo, Job(job.subjobs, limit=None)) is None:
                continue
            stats["feasible"] += 1
            queue = trial(topo, job, root, order, pol())[0]
            for key in ("limit_size", "limit_hosts"):
                from ladder import make_key
                keys = make_key(topo, job, root, key)
                first = sorted(order, key=lambda i: (keys[i], i))
                srt = trial(topo, job, root, first, pol())[0]
                stats[f"{key}: placed in queue order, not placed when sorted"] += queue is not None and srt is None
                stats[f"{key}: not placed in queue order, placed when sorted"] += queue is None and srt is not None
                stats[f"{key}: placed by both, on different nodes"] += queue is not None and srt is not None and queue != srt
                stats[f"{key}: placed when sorted"] += srt is not None
            stats["placed in queue order"] += queue is not None
        print(f"d1 {label}: " + "; ".join(f"{f}: {v}" for f, v in sorted(stats.items())))


if __name__ == "__main__":
    for name in sys.argv[1:] or ["b1", "b2u", "b2s", "b3", "b4", "b5", "c1", "p1", "p2", "d1"]:
        globals()[name]()
        sys.stdout.flush()
