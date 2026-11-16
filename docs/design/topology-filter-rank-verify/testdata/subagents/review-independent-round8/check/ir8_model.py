"""Independent re-check of THEORY.md section 6.3 (round 8), written from the text of the
design, not from theory/termination.py.

  uv run --no-project python ir8_model.py [h | bound | c5]

h      class H (unit tasks, one SubJob size, mixed tier limits, strict gang): Ladder with
       doubling, key (effective limit, blocked last first), stop rule, dedup of interchangeable
       orders (class signature, outcome mapped by position), random tie-breaking per trial.
       Asserts on containers with a legal placement: success; no promoted SubJob blocked;
       front SubJob never fails; the dedup never fires; retries <= sum(1+ceil(log2 m)) <= k.
bound  arbitrary jobs (sizes differ, own node sets): only the termination bound.
c5     Proposition 5C (domain totals and the per-shape node count) against brute force.
"""
from __future__ import annotations

import math
import random
import sys
from functools import lru_cache


class Topo:
    def __init__(self, free, domains):
        self.free = list(free)          # free units per node
        self.domains = domains          # list of (name, tier, frozenset(nodes))

    def inside(self, container, limit):
        _, _, cn = container
        return [d for d in self.domains if d[2] <= cn and d[1] <= limit]

    def tops(self, container, limit):
        ds = self.inside(container, limit)
        return [d for d in ds if not any(d[2] < e[2] for e in ds)]


def gen_topo(rng, tiers, fan=(1, 3), per_rack=(1, 2), caps=(0, 1, 2, 3), skip=0.0):
    free, domains, n = [], [], [0]

    def build(tier):
        n[0] += 1
        name = f"t{tier}.{n[0]}"
        if tier == 1:
            ids = []
            for _ in range(rng.randint(*per_rack)):
                free.append(rng.choice(caps))
                ids.append(len(free) - 1)
            nodes = frozenset(ids)
        else:
            nodes = frozenset()
            for _ in range(rng.randint(*fan)):
                # a branch may skip a tier
                child = tier - 1
                if child > 1 and rng.random() < skip:
                    child -= 1
                nodes |= build(child)
        domains.append((name, tier, nodes))
        return nodes

    build(tiers)
    return Topo(free, domains)


class Sub:
    def __init__(self, tasks, limit, policy, allowed=None):
        self.tasks, self.limit, self.policy, self.allowed = tuple(tasks), limit, policy, allowed


def eff(container, sub):
    return container[1] if sub.limit is None else min(sub.limit, container[1])


def trial(topo, subs, container, order, rng):
    """Runs to the end. Returns (ok, blocked list in the order met, first SubJob failed)."""
    free = list(topo.free)
    placed_any, blocked, failed, front_failed = False, [], False, False
    for pos, i in enumerate(order):
        sub = subs[i]
        cands = topo.inside(container, eff(container, sub)) if sub.limit is not None else [container]
        # narrow tier first, ties in random order: the proof must not depend on the tie-break
        cands = sorted(cands, key=lambda d: (d[1], rng.random()))
        done = False
        for d in cands:
            nodes = [x for x in d[2] if sub.allowed is None or x in sub.allowed]
            f = list(free)
            ok = True
            for demand in sub.tasks:
                fits = [x for x in nodes if f[x] >= demand]
                if not fits:
                    ok = False
                    break
                f[rng.choice(fits)] -= demand
            if ok:
                free, done = f, True
                break
        if done:
            placed_any = True
        else:
            failed = True
            if placed_any:
                blocked.append(i)
            elif pos == 0:
                front_failed = True
    return (not failed), blocked, front_failed


def feasible(topo, subs, container):
    """Brute force by the definition of a legal placement."""
    hosts = []
    for sub in subs:
        ds = topo.tops(container, eff(container, sub)) if sub.limit is not None else [container]
        hosts.append([tuple(sorted(x for x in d[2] if sub.allowed is None or x in sub.allowed)) for d in ds])

    def place(tasks, nodes, free):
        if not tasks:
            yield free
            return
        seen = set()
        for x in nodes:
            if free[x] >= tasks[0]:
                f = list(free)
                f[x] -= tasks[0]
                f = tuple(f)
                if f in seen:
                    continue
                seen.add(f)
                yield from place(tasks[1:], nodes, f)

    @lru_cache(maxsize=None)
    def rec(i, free):
        if i == len(subs):
            return True
        for nodes in hosts[i]:
            for f in set(place(subs[i].tasks, nodes, free)):
                if rec(i + 1, f):
                    return True
        return False

    return rec(0, tuple(topo.free))


def ladder(topo, subs, container, order, rng, dedup=True, stop=True, grow="double", stats=None):
    """The retry of README 4.5.1 for a strict gang in one container.
    Returns (ok, retries, end reason)."""
    k = len(subs)
    cls = [(s.policy, s.tasks, eff(container, s)) for s in subs]
    sig = lambda o: tuple(cls[i] for i in o)
    base = list(order)
    ok, blocked, front = trial(topo, subs, container, base, rng)
    if ok:
        return True, 0, "normal search"
    if not blocked:
        return False, 0, "not a retry candidate"
    tried = {sig(base): [base.index(i) for i in blocked]}
    P, stamp, batch, retries = [], {}, 0, 0
    while True:
        if stop and any(i in P for i in blocked):
            return False, retries, "promoted blocked again"
        fresh = [i for i in blocked if i not in P]
        if not fresh:
            return False, retries, "nothing new blocked"
        had = {}
        for i in P:
            had[cls[i]] = had.get(cls[i], 0) + 1
        add = list(fresh)
        if grow == "double":
            for c in {cls[i] for i in fresh if had.get(cls[i])}:
                have = had[c] + sum(1 for i in add if cls[i] == c)
                for i in reversed(base):
                    if have >= 2 * had[c]:
                        break
                    if cls[i] == c and i not in P and i not in add:
                        add.append(i)
                        have += 1
        batch += 1
        met = 0
        for i in blocked:
            stamp[i] = (batch, met)
            met += 1
        for i in base:
            if i in add and i not in stamp:
                stamp[i] = (batch, met)
                met += 1
        P = sorted(set(P) | set(add), key=lambda i: (eff(container, subs[i]), -stamp[i][0], stamp[i][1]))
        cur = P + [i for i in base if i not in P]
        if dedup and sig(cur) in tried:
            if stats is not None:
                stats["dedup"] = stats.get("dedup", 0) + 1
            blocked = [cur[p] for p in tried[sig(cur)]]
            continue
        retries += 1
        ok, blocked, front = trial(topo, subs, container, cur, rng)
        if stats is not None and any(i in P for i in blocked):
            stats["promoted_blocked"] = stats.get("promoted_blocked", 0) + 1
        if ok:
            return True, retries, "succeeded"
        tried[sig(cur)] = [cur.index(i) for i in blocked]
        if front:
            if stats is not None:
                stats["front"] = stats.get("front", 0) + 1
            return False, retries, "front SubJob does not fit"
        if not blocked:
            return False, retries, "no SubJob blocked"


def bounds(subs, container):
    per = {}
    for s in subs:
        c = (s.policy, s.tasks, eff(container, s))
        per[c] = per.get(c, 0) + 1
    return sum(1 + math.ceil(math.log2(m)) for m in per.values()), len(subs)


def exp_h(n=400000, seed=7):
    rng = random.Random(seed)
    feas = needed = 0
    stats = {}
    worst = 0
    levels = {}
    by_k = {}
    for _ in range(n):
        tiers = rng.choice((2, 3, 3, 4))
        topo = gen_topo(rng, tiers, fan=(1, 3), per_rack=(1, 2), caps=(0, 1, 1, 2), skip=0.25)
        if len(topo.free) > 10:
            continue
        s = rng.choice((1, 1, 2))
        k = rng.randint(2, 7)
        npol = rng.randint(1, 4)
        pol = [(p, rng.choice([1, 2, 3, None][:tiers] + [None])) for p in range(npol)]
        subs = []
        for _ in range(k):
            p, lim = rng.choice(pol)
            subs.append(Sub((1,) * s, lim, p))
        container = rng.choice([d for d in topo.domains if d[1] >= 2] or [topo.domains[-1]])
        total = sum(topo.free[x] for x in container[2])
        # tight containers only: that is where the order matters
        if total < k * s or total > k * s + 2:
            continue
        ok_exists = feasible(topo, subs, container)
        order = list(range(k))
        rng.shuffle(order)
        if rng.random() < 0.5:   # widest limit first: the worst queue order
            order.sort(key=lambda i: -eff(container, subs[i]))
        st = {}
        ok, retries, why = ladder(topo, subs, container, order, rng, stats=st)
        dbl, kk = bounds(subs, container)
        assert retries <= min(dbl, kk), (retries, dbl, kk)
        assert not (ok and not ok_exists)
        if ok_exists:
            feas += 1
            if retries:
                needed += 1
                nl = len({eff(container, x) for x in subs})
                levels[nl] = levels.get(nl, 0) + 1
                by_k[k] = by_k.get(k, 0) + 1
            assert ok, ("MISSED on class H", topo.free, topo.domains, [(x.tasks, x.limit, x.policy) for x in subs], container, order, why)
            assert not st.get("dedup"), "dedup fired in a container with a legal placement"
            assert not st.get("promoted_blocked") and not st.get("front")
            worst = max(worst, retries)
        for key, v in st.items():
            stats[key] = stats.get(key, 0) + v
    print(f"h: {feas} tight containers with a legal placement, {needed} of them needed the retry "
          f"(by number of distinct effective limits: {dict(sorted(levels.items()))}; by number of SubJobs: {dict(sorted(by_k.items()))}); "
          f"missed 0; most retries {worst}; dedup fired 0 times there. Over all containers (also without a placement): "
          f"dedup fired {stats.get('dedup', 0)} times, promoted blocked {stats.get('promoted_blocked', 0)}, front failed {stats.get('front', 0)}")


def exp_bound(n=60000, seed=9):
    rng = random.Random(seed)
    runs = worst_ratio = 0
    hit = 0
    reasons = {}
    for _ in range(n):
        topo = gen_topo(rng, rng.choice((2, 3)), fan=(2, 4), per_rack=(1, 2), caps=(0, 1, 2, 3, 4))
        nodes = list(range(len(topo.free)))
        k = rng.randint(2, 9)
        npol = rng.randint(1, 3)
        pol = [(p, rng.choice((1, 2, None)), rng.randint(1, 3), rng.choice((1, 1, 2)),
                None if rng.random() < 0.6 else frozenset(rng.sample(nodes, rng.randint(1, len(nodes))))) for p in range(npol)]
        subs = []
        for _ in range(k):
            p, lim, size, demand, allowed = rng.choice(pol)
            subs.append(Sub((demand,) * size, lim, p, allowed))
        container = topo.domains[-1]
        order = list(range(k))
        rng.shuffle(order)
        for grow in ("double", "one"):
            ok, retries, why = ladder(topo, subs, container, order, rng, dedup=rng.random() < 0.5, stop=rng.random() < 0.5, grow=grow)
            dbl, kk = bounds(subs, container)
            bound = min(dbl, kk) if grow == "double" else kk
            assert retries <= bound, (grow, retries, bound)
            runs += 1
            hit += retries == bound and retries > 0
            reasons[why] = reasons.get(why, 0) + 1
    print(f"bound: {runs} runs on arbitrary jobs, bound never exceeded, reached {hit} times; end reasons {reasons}")


def c5_domain(topo, subs, container):
    limits = sorted({eff(container, s) for s in subs})
    for h in limits:
        room_of = [sum(topo.free[x] for x in d[2]) for d in topo.tops(container, h)]
        for t in {sum(s.tasks) for s in subs if eff(container, s) <= h}:
            need = sum(1 for s in subs if eff(container, s) <= h and sum(s.tasks) >= t)
            if need > sum(r // t for r in room_of):
                return False
    return True


def c5_nodes(topo, subs, container, literal=False):
    """Per-node version. literal=False: per task shape (what the prototype does).
    literal=True: one reading of the sentence in THEORY.md - all SubJobs whose tasks are
    alike, room measured with the request of the first of them."""
    groups = {}
    for s in subs:
        if len(set(s.tasks)) == 1:
            groups.setdefault(None if literal else s.tasks[0], []).append(s)
    for shape, group in groups.items():
        r = group[0].tasks[0] if literal else shape
        for h in sorted({eff(container, s) for s in group}):
            room = [sum(topo.free[x] // r for x in d[2]) for d in topo.tops(container, h)]
            for t in {len(s.tasks) for s in group if eff(container, s) <= h}:
                need = sum(1 for s in group if eff(container, s) <= h and len(s.tasks) >= t)
                if need > sum(x // t for x in room):
                    return False
    return True


def exp_c5(n=40000, seed=13):
    rng = random.Random(seed)
    feas = infeas = dom = nod = lit_wrong = 0
    example = None
    for _ in range(n):
        topo = gen_topo(rng, rng.choice((2, 3)), fan=(1, 3), per_rack=(1, 2), caps=(0, 1, 2, 3, 4, 5), skip=0.2)
        if len(topo.free) > 7:
            continue
        k = rng.randint(1, 4)
        subs = []
        for p in range(k):
            demand = rng.choice((1, 1, 2, 3))
            size = rng.randint(1, 3)
            tasks = (demand,) * size if rng.random() < 0.8 else tuple(rng.choice((1, 2, 3)) for _ in range(size))
            subs.append(Sub(tasks, rng.choice((1, 2, None)), p))
        for container in [d for d in topo.domains if d[1] >= 2]:
            ok = feasible(topo, subs, container)
            d, nd, lit = c5_domain(topo, subs, container), c5_nodes(topo, subs, container), c5_nodes(topo, subs, container, literal=True)
            if ok:
                feas += 1
                assert d and nd, ("5C rejects a container with a legal placement", topo.free, topo.domains, [(s.tasks, s.limit) for s in subs], container)
                if not lit:
                    lit_wrong += 1
                    if example is None:
                        example = (topo.free, [(dn, dt, sorted(dx)) for dn, dt, dx in topo.domains], [(s.tasks, s.limit) for s in subs], container[0])
            elif sum(topo.free[x] for x in container[2]) >= sum(sum(s.tasks) for s in subs):
                infeas += 1
                dom += not d
                nod += not (d and nd)
    print(f"c5: {feas} containers with a legal placement: rejected by the domain version 0, by the per-shape node version 0; "
          f"{infeas} containers without one that pass the capacity gate: domain version proves {dom}, with the node version {nod}")
    print(f"c5: the node version computed over SubJobs of different task shapes with one room measure (literal reading) "
          f"rejects {lit_wrong} containers that have a legal placement; first: {example}")


if __name__ == "__main__":
    for name in sys.argv[1:] or ["h", "bound", "c5"]:
        {"h": exp_h, "bound": exp_bound, "c5": exp_c5}[name]()
        sys.stdout.flush()
