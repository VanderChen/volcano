"""Second review: does a move across tier limits break Theorem 5'(b)?
README 4.5.4 / THEORY 6.3 say a promoted SubJob that is blocked again may only move in front of
promoted SubJobs with ITS tier limit, "because a move across limits breaks the guarantee".
Variant tested here: a promoted SubJob that is blocked again may also move in front of promoted
SubJobs with a narrower limit (it sorts with the narrowest limit of the promoted set; inside one
limit the order stays "blocked last first") when a promoted SubJob ahead of it differs from it.

  uv run --no-project python ir8_model3.py [h | gen]
"""
from __future__ import annotations

import math
import random
import sys

from ir8_model import Sub, eff, feasible, gen_topo, trial
from ir8_model2 import gen_general, ladder2, spec_of


def ladder_cross(subs, container, order, run, stats=None):
    """The design, except: a re-blocked promoted SubJob moves to the front of the whole promoted set."""
    k = len(subs)
    spec = [spec_of(container, s) for s in subs]
    cls = [(s.policy,) + spec[i] for i, s in enumerate(subs)]
    members = {}
    for c in cls:
        members[c] = members.get(c, 0) + 1
    D = min(k, sum(1 + math.ceil(math.log2(m)) for m in members.values()))
    sig = lambda o: tuple(cls[i] for i in o)
    base = list(order)
    ok, blocked, front = run(base)
    if ok:
        return True, 0, "normal search"
    if not blocked:
        return False, 0, "not a retry candidate"
    tried = {sig(base): [base.index(i) for i in blocked]}
    P, stamp, batch, retries, steps = [], {}, 0, 0, 0
    lifted = {}          # SubJob -> batch in which it was moved to the very front
    while True:
        again = [i for i in blocked if i in P]
        movable = any(spec[a] != spec[i] for i in again for a in P[:P.index(i)])
        if again and not movable:
            return False, retries, "promoted blocked, cannot move"
        if steps >= D:
            return False, retries, "steps"
        steps += 1
        fresh = [i for i in blocked if i not in P]
        had = {}
        for i in P:
            had[cls[i]] = had.get(cls[i], 0) + 1
        add = list(fresh)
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
            if i in again:
                lifted[i] = batch
                if stats is not None:
                    stats["cross_moves"] = stats.get("cross_moves", 0) + 1
        for i in base:
            if i in add and i not in stamp:
                stamp[i] = (batch, met)
                met += 1
        # a SubJob that moved sorts as if it had the narrowest tier limit of the promoted set;
        # inside one limit the order is the design's: blocked last first
        members = set(P) | set(add)
        low = min(eff(container, subs[i]) for i in members)
        P = sorted(members, key=lambda i: (low if i in lifted else eff(container, subs[i]), -stamp[i][0], stamp[i][1]))
        cur = P + [i for i in base if i not in P]
        if sig(cur) in tried:
            if stats is not None:
                stats["dedup"] = stats.get("dedup", 0) + 1
            blocked = [cur[p] for p in tried[sig(cur)]]
            continue
        retries += 1
        ok, blocked, front = run(cur)
        if ok:
            return True, retries, "succeeded"
        tried[sig(cur)] = [cur.index(i) for i in blocked]
        if front:
            return False, retries, "front SubJob does not fit"
        if not blocked:
            return False, retries, "no SubJob blocked"


def exp_h(n=1500000, seed=7):
    rng = random.Random(seed)
    feas = needed = 0
    for _ in range(n):
        tiers = rng.choice((2, 3, 3, 4))
        topo = gen_topo(rng, tiers, fan=(1, 3), per_rack=(1, 2), caps=(0, 1, 1, 2), skip=0.25)
        if len(topo.free) > 10:
            continue
        s = rng.choice((1, 1, 2))
        k = rng.randint(2, 7)
        pol = [(p, rng.choice([1, 2, 3, None][:tiers] + [None])) for p in range(rng.randint(1, 4))]
        subs = []
        for _ in range(k):
            p, lim = rng.choice(pol)
            subs.append(Sub((1,) * s, lim, p))
        container = rng.choice([d for d in topo.domains if d[1] >= 2] or [topo.domains[-1]])
        total = sum(topo.free[x] for x in container[2])
        if total < k * s or total > k * s + 2 or not feasible(topo, subs, container):
            continue
        order = list(range(k))
        rng.shuffle(order)
        if rng.random() < 0.5:
            order.sort(key=lambda i: -eff(container, subs[i]))
        st = {}
        ok, retries, why = ladder_cross(subs, container, order, lambda o: trial(topo, subs, container, o, rng), stats=st)
        feas += 1
        needed += retries > 0
        assert ok, ("MISSED on class H with moves across limits", why)
        assert not st.get("cross_moves") and not st.get("dedup")
    print(f"h: moves across tier limits allowed: {feas} tight containers of class H with a legal placement, {needed} needed the retry; "
          f"missed 0; a promoted SubJob never moved (it is never blocked again)")


def exp_gen(n=400000, seed=5):
    rng = random.Random(seed)
    feas = miss_d = miss_c = only_c = only_d = r_d = r_c = 0
    for _ in range(n):
        topo, subs, container = gen_general(rng)
        if len(topo.free) > 9 or sum(len(s.tasks) for s in subs) > 10 or not feasible(topo, subs, container):
            continue
        order = list(range(len(subs)))
        rng.shuffle(order)
        seedv = rng.random()
        run = lambda o: trial(topo, subs, container, o, random.Random(seedv))
        if run(order)[0]:
            continue
        feas += 1
        ok_d, rd, _ = ladder2(subs, container, order, run)
        ok_c, rc, _ = ladder_cross(subs, container, order, run)
        miss_d += not ok_d
        miss_c += not ok_c
        only_c += ok_c and not ok_d
        only_d += ok_d and not ok_c
        r_d += rd
        r_c += rc
    print(f"gen: {feas} feasible instances outside H that need the retry (sizes, node sets, limits differ): the design misses {miss_d} "
          f"({r_d} retries); with moves across tier limits {miss_c} ({r_c} retries); found only with moves across limits {only_c}, only by the design {only_d}")


if __name__ == "__main__":
    for name in sys.argv[1:] or ["h", "gen"]:
        {"h": exp_h, "gen": exp_gen}[name]()
        sys.stdout.flush()
