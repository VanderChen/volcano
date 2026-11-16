"""Round 8: how should the SubJob-order retry end?

Compares termination rules of the retry inside one container on the abstract model
(model.py). Every rule uses the same trial as the prototype: a trial runs to the end and
reports every SubJob that found no place after another SubJob had been placed.
Interchangeable SubJobs (a class): same tasks, same tier limit, same admissible nodes.

Run:  uv run --no-project python termination.py [t1 t2 ...]
"""
from __future__ import annotations

import itertools
import random
import sys
import time

from model import (Domain, Job, Policy, SubJob, Topology, containers, gen_topology, hall, oracle, region, run_all,
                   subjob_candidates, usable)
from experiments import gen_homogeneous, policy

BIG = 200_000


# --- constraint keys: smaller sorts first (more constrained) -------------------------------

def eff_limit(container, sub):
    return container.tier if sub.limit is None else min(sub.limit, container.tier)


def host_count(topo, job, container, sub, reg):
    """Maximal candidate domains of the SubJob whose usable free capacity covers its request."""
    sets = {usable(d, sub, reg) for d in subjob_candidates(topo, container, sub)}
    maximal = [s for s in sets if s and not any(s < other for other in sets)]
    demand = sum(sub.tasks)
    return sum(1 for s in maximal if sum(topo.free[n] for n in s) >= demand)


def make_key(topo, job, container, kind):
    reg = region(topo, job)
    subs = job.subjobs
    if kind in ("limit", "limit_recent"):
        return [(eff_limit(container, s),) for s in subs]
    if kind == "limit_size":
        return [(eff_limit(container, s), -sum(s.tasks)) for s in subs]
    if kind == "limit_hosts":
        return [(eff_limit(container, s), host_count(topo, job, container, s, reg), -sum(s.tasks)) for s in subs]
    raise ValueError(kind)


# --- termination rules ---------------------------------------------------------------------
#
# mtf        every SubJob blocked in a trial moves to the front; ends at a repeated order (or cap)
# once       the same order, but a container is finished when a trial blocks nothing new
# ladder     the promoted set only grows; it goes first, sorted by the key; the rest keeps the
#            given order; finished when a trial blocks no SubJob outside the set.
#            Key of the design ("limit_recent"): narrower effective tier limit first; with the
#            same limit, the SubJobs blocked last go first
# double     ladder; when a class of interchangeable SubJobs that already has promoted members
#            is blocked again, the number of its promoted members doubles (taken from the end
#            of the given order)                                   <- the design of round 8
# twostep    ladder; ... the whole class is promoted
# equiv      ladder; a blocked SubJob takes its whole class along
# canonical  one retry with every SubJob sorted by the key
# "+stop"    a ladder also ends as soon as a promoted SubJob is blocked again
#            (without it: only when a trial blocks nothing new)
# "+cross"   a promoted SubJob that is blocked again sorts from then on with the narrowest
#            tier limit of the promoted set (blocked last first), provided a promoted SubJob
#            ahead of it is not interchangeable with it; with "+stop" the container ends only
#            when it cannot move. A container ends after as many retries as the promoted set
#            needs at most to take in every SubJob ("steps"): doubling, the sum over the
#            classes of 1 + ceil(log2(members)); one at a time, the number of SubJobs.
#            "+k": after as many retries as SubJobs.
#            double+stop+cross is the design of round 8.
# "+move"    the same, but the SubJob only moves in front of the promoted SubJobs with its
#            own tier limit.

def retry(topo, job, container, order, pol, rule, key=None, cap=BIG):
    """Returns (placement or None, retries started, ended by: ok | exhausted | cap | hopeless)."""
    stop, cross, ksteps = "+stop" in rule, "+cross" in rule, "+k" in rule
    move = "+move" in rule or cross
    rule = rule.split("+")[0]
    lifted = set()
    base = list(order)
    position = {i: p for p, i in enumerate(base)}
    placement, blocked = run_all(topo, job, container, base, pol)
    if placement is not None:
        return placement, 0, "ok"
    if not blocked:
        return None, 0, "hopeless"
    stamp, batch = {}, 0
    if key == "limit_recent":
        # narrower limit first; with the same limit, the SubJobs blocked last go first
        keys = make_key(topo, job, container, key)
        low = lambda: min(keys[j] for j in promoted)
        canon = lambda i: (low() if i in lifted else keys[i], -stamp[i][0], stamp[i][1])
    elif key is not None:
        keys = make_key(topo, job, container, key)
        canon = lambda i: (keys[i], position[i])
    equiv = [(s.tasks, s.limit, s.allowed) for s in job.subjobs]
    members = {}
    for kind in equiv:
        members[kind] = members.get(kind, 0) + 1
    if ksteps or rule == "ladder":
        max_steps = len(base)
    elif rule == "double":
        max_steps = sum(1 + (m - 1).bit_length() for m in members.values())
    elif rule == "twostep":
        max_steps = 2 * len(members)
    else:
        max_steps = len(members)
    max_steps = min(max_steps, len(base))
    retries = 0
    cur = base
    seen = {tuple(cur)}
    promoted = []
    while True:
        if rule == "mtf":
            cur = blocked + [i for i in cur if i not in blocked]
            if tuple(cur) in seen:
                return None, retries, "exhausted"
            seen.add(tuple(cur))
        elif rule == "once":
            new = [i for i in blocked if i not in promoted]
            if not new:
                return None, retries, "exhausted"
            promoted = new + promoted
            cur = blocked + [i for i in cur if i not in blocked]
        elif rule in ("ladder", "double", "twostep", "equiv"):
            again = [i for i in blocked if i in promoted]
            if cross:
                worth = any(equiv[a] != equiv[i] for i in again for a in promoted[:promoted.index(i)])
            else:
                worth = move and any(keys[a] == keys[i] and equiv[a] != equiv[i]
                                     for i in again for a in promoted[:promoted.index(i)])
            if stop and again and not worth:
                return None, retries, "exhausted"
            if move and retries >= max_steps:
                return None, retries, "steps"
            fresh = [i for i in blocked if i not in promoted]
            had = {}
            for i in promoted:
                had[equiv[i]] = had.get(equiv[i], 0) + 1
            add = set(fresh)
            if rule == "equiv":
                kinds = {equiv[i] for i in fresh}
                add |= {i for i in base if equiv[i] in kinds and i not in promoted}
            elif rule == "twostep":
                again = {equiv[i] for i in fresh if had.get(equiv[i])}
                add |= {i for i in base if equiv[i] in again and i not in promoted}
            elif rule == "double":
                for kind in {equiv[i] for i in fresh if had.get(equiv[i])}:
                    have = had[kind] + sum(1 for i in add if equiv[i] == kind)
                    for i in reversed(base):
                        if have >= 2 * had[kind]:
                            break
                        if equiv[i] == kind and i not in promoted and i not in add:
                            add.add(i)
                            have += 1
            if not add and not worth:
                return None, retries, "exhausted"
            batch += 1
            met = 0
            for i in blocked:            # blocked now, also when promoted before
                stamp[i] = (batch, met)
                met += 1
            for i in base:               # promoted along with their class
                if i in add and i not in stamp:
                    stamp[i] = (batch, met)
                    met += 1
            if cross and worth:
                lifted |= set(again)
            promoted = promoted + [i for i in base if i in add]
            promoted = sorted(promoted, key=canon)
            cur = promoted + [i for i in base if i not in promoted]
        elif rule == "canonical":
            if retries == 1:
                return None, retries, "exhausted"
            cur = sorted(base, key=canon)
        else:
            raise ValueError(rule)
        if retries >= cap:
            return None, retries, "cap"
        retries += 1
        placement, blocked = run_all(topo, job, container, cur, pol)
        if placement is not None:
            return placement, retries, "ok"
        if not blocked:
            return None, retries, "hopeless"


RULES = [
    ("move to front, cap 4", "mtf", None, 4),
    ("move to front until an order repeats", "mtf", None, BIG),
    ("ladder, doubling per class (the design)", "double+stop+cross", "limit_recent", BIG),
    ("the design, ends as soon as a promoted SubJob is blocked again", "double+stop", "limit_recent", BIG),
    ("the design, a blocked promoted SubJob moves only inside its tier limit", "double+stop+move", "limit_recent", BIG),
    ("the design, as many steps as SubJobs", "double+stop+cross+k", "limit_recent", BIG),
    ("the design, a blocked promoted SubJob that cannot move does not end", "double+cross", "limit_recent", BIG),
    ("ladder, one SubJob at a time", "ladder+stop+cross", "limit_recent", BIG),
    ("ladder, two steps per class", "twostep+stop+cross", "limit_recent", BIG),
    ("ladder, whole class at once", "equiv+stop+cross", "limit_recent", BIG),
    ("one sorted retry", "canonical", "limit_size", BIG),
    ("the design, larger request first inside the promoted set", "double+stop", "limit_size", BIG),
    ("the design, given order inside the promoted set", "double+stop", "limit", BIG),
    ("the design, candidate count then size inside the set", "double+stop", "limit_hosts", BIG),
    ("blocked last goes first whatever the tier limit", "once", None, BIG),
]


class Tally:
    def __init__(self):
        self.rows = {name: dict(miss=0, retries=0, worst=0, capped=0, runs=0) for name, *_ in RULES}

    def add(self, topo, job, container, order, pol, feasible):
        for name, rule, key, cap in RULES:
            placement, retries, how = retry(topo, job, container, order, pol, rule, key, cap)
            row = self.rows[name]
            row["runs"] += 1
            row["miss"] += feasible and placement is None
            assert feasible or placement is None
            row["retries"] += retries
            row["worst"] = max(row["worst"], retries)
            row["capped"] += how == "cap"

    def show(self, what="missed"):
        for name, *_ in RULES:
            row = self.rows[name]
            print(f"  {name:58s} {what} {row['miss']:6d}  retries total {row['retries']:8d}  most in one run {row['worst']:6d}"
                  + (f"  stopped by cap {row['capped']}" if row["capped"] else ""))


def root_of(topo):
    return max(topo.domains, key=lambda d: d.tier)


# --- t1: class H, small, exact ---------------------------------------------------------------

def t1(n=1500, seed=11):
    """Class H (one task shape, one SubJob size, mixed limits), placeable container, every initial order."""
    rng = random.Random(seed)
    tally = Tally()
    checked = 0
    while checked < n:
        topo, job = gen_homogeneous(rng)
        m = len(job.subjobs)
        if m < 2 or oracle(topo, job) is None:
            continue
        conts = [c for c in containers(topo, job, "region") if hall(topo, job, c)]
        if not conts or len({eff_limit(conts[0], s) for s in job.subjobs}) < 2:
            continue
        checked += 1
        for order in itertools.permutations(range(m)):
            tally.add(topo, job, conts[0], order, policy("bestfit", "bestfit"), True)
    print(f"t1: class H, {checked} placeable containers with at least two limit classes, every initial order "
          f"({tally.rows[RULES[0][0]]['runs']} runs)")
    tally.show()


# --- t2: SubJobs of different sizes, tight ---------------------------------------------------

def t2(n=40000, seed=3):
    rng = random.Random(seed)
    tally = Tally()
    feasible = 0
    for _ in range(n):
        topo = gen_topology(rng, tiers=2, fan=(2, 3), per_rack=(1, 1), caps=(3, 4, 5, 6, 7, 8))
        m = rng.randint(3, 6)
        job = Job([SubJob(f"u{i}", (1,) * rng.randint(1, 4), 1) for i in range(m)])
        if sum(len(u.tasks) for u in job.subjobs) < sum(topo.cap) - 1 or oracle(topo, job) is None:
            continue
        feasible += 1
        tally.add(topo, job, root_of(topo), list(range(m)), policy("bestfit", "bestfit"), True)
    print(f"t2: SubJobs of different sizes, limit tier 1, tight capacity: {feasible} feasible instances, given order")
    tally.show()


# --- t3: same size, own admissible node sets (matching) --------------------------------------

def t3(n=40000, seed=5):
    rng = random.Random(seed)
    tally = Tally()
    feasible = 0
    for _ in range(n):
        topo = gen_topology(rng, tiers=2, fan=(3, 6), per_rack=(1, 1), caps=(1, 1, 2))
        nodes = list(range(len(topo.cap)))
        m = rng.randint(3, 6)
        subs = [SubJob(f"u{i}", (1,), 1, frozenset(rng.sample(nodes, rng.randint(1, min(3, len(nodes)))))) for i in range(m)]
        job = Job(subs)
        if oracle(topo, job) is None:
            continue
        feasible += 1
        tally.add(topo, job, root_of(topo), list(range(m)), policy("bestfit", "bestfit"), True)
    print(f"t3: same-size SubJobs with their own admissible node sets: {feasible} feasible instances, given order")
    tally.show()


# --- t4/t5: scale ----------------------------------------------------------------------------

def grid(rng, zones, racks, nodes, cap, used=0.3):
    """Three tiers: root, zones, racks. Returns a topology with some capacity already used."""
    caps, domains, zone_nodes_all = [], [], frozenset()
    for z in range(zones):
        zone_nodes = frozenset()
        for r in range(racks):
            ids = []
            for _ in range(nodes):
                caps.append(cap)
                ids.append(len(caps) - 1)
            domains.append(Domain(f"z{z:02d}r{r:02d}", 1, frozenset(ids)))
            zone_nodes |= frozenset(ids)
        domains.append(Domain(f"z{z:02d}", 2, zone_nodes))
        zone_nodes_all |= zone_nodes
    domains.append(Domain("root", 3, zone_nodes_all))
    free = [c - (rng.randint(0, c) if rng.random() < used else 0) for c in caps]
    return Topology(cap=caps, free=free, domains=domains, top=3)


def scale_job(rng, k, size, weights=(1, 1, 1)):
    limits = rng.choices((1, 2, None), weights=weights, k=k)
    return Job([SubJob(f"u{i}", (1,) * size, limits[i]) for i in range(k)])


def scale_family(rng, k, feasible, tries=4000):
    """Homogeneous jobs with k SubJobs on a grid sized so that capacity is tight."""
    for _ in range(tries):
        size = rng.choice((2, 3, 4))
        zones, racks = rng.choice(((2, 4), (4, 4), (4, 8), (8, 4)))
        nodes, cap = 2, rng.choice((2, 3, 4))
        topo = grid(rng, zones, racks, nodes, cap, used=rng.choice((0.2, 0.5, 0.8)))
        job = scale_job(rng, k, size, weights=rng.choice(((1, 1, 1), (3, 1, 1), (1, 3, 1), (1, 1, 3))))
        root = root_of(topo)
        if sum(topo.free) < k * size:
            continue
        if hall(topo, job, root) == feasible:
            return topo, job, root
    return None


def t4(n=300, seed=21):
    """Class H at larger scale: the root container is placeable (counting condition), random order."""
    for k in (8, 16, 32):
        rng = random.Random(seed + k)
        tally = Tally()
        got = 0
        started = time.time()
        while got < n:
            inst = scale_family(rng, k, True)
            if inst is None:
                continue
            topo, job, root = inst
            order = list(range(k))
            rng.shuffle(order)
            got += 1
            tally.add(topo, job, root, order, policy("bestfit", "bestfit"), True)
        print(f"t4: class H, {k} SubJobs, {got} placeable root containers, random initial order ({time.time() - started:.0f}s)")
        tally.show()


def t5(n=300, seed=31):
    """Class H at larger scale: total capacity suffices, but no placement exists in the root container."""
    for k in (8, 16, 32):
        rng = random.Random(seed + k)
        tally = Tally()
        got = 0
        started = time.time()
        while got < n:
            inst = scale_family(rng, k, False)
            if inst is None:
                continue
            topo, job, root = inst
            order = list(range(k))
            rng.shuffle(order)
            got += 1
            tally.add(topo, job, root, order, policy("bestfit", "bestfit"), False)
        print(f"t5: class H, {k} SubJobs, {got} root containers without a placement (capacity alone suffices), "
              f"random initial order ({time.time() - started:.0f}s)")
        tally.show(what="found ")


# --- t6: nested chain ------------------------------------------------------------------------

def t6():
    """SubJob i may use racks 0..i, one slot per rack, widest SubJob first. Move-to-front needs
    about 2^(m-1) retries here."""
    for m in (4, 8, 12, 16):
        caps = [1] * m
        domains = [Domain(f"r{i:02d}", 1, frozenset([i])) for i in range(m)] + [Domain("root", 2, frozenset(range(m)))]
        topo = Topology(cap=caps, free=list(caps), domains=domains, top=2)
        job = Job([SubJob(f"u{i}", (1,), 1, frozenset(range(i + 1))) for i in range(m)])
        order = list(range(m - 1, -1, -1))
        out = []
        for name, rule, key, cap in RULES:
            placement, retries, how = retry(topo, job, root_of(topo), order, Policy(rank="name", node="bestfit"), rule, key, cap)
            out.append(f"{name}: {'ok' if placement else how} after {retries}")
        print(f"t6: nested chain, {m} SubJobs, widest first: " + "; ".join(out))


if __name__ == "__main__":
    wanted = sys.argv[1:] or ["t1", "t2", "t3", "t4", "t5", "t6"]
    for name in wanted:
        globals()[name]()
        sys.stdout.flush()
