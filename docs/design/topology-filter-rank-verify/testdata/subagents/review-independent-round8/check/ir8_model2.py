"""Second review (rule as revised after IR8-1..18): the retry of README 4.5.1 written again
from the text, on the model of ir8_model.py (own topology, own trial).

  uv run --no-project python ir8_model2.py [h | corner | cut | t3]

h       class H, strict gang, container with a legal placement: success; no promoted SubJob
        blocked; front never fails; "tried once" never fires; ends before D steps.
corner  runs in which no SubJob ever moved and that still end with "D steps".
cut     outside H: "a promoted SubJob is blocked again and cannot move -> end" although
        new SubJobs were blocked in the same retry, against the variant that goes on.
t3      cross-check of THEORY 6.3 table row t3 (generator and trial of theory/, own ladder).
"""
from __future__ import annotations

import math
import random
import sys

from ir8_model import Sub, eff, feasible, gen_topo, trial


def spec_of(container, sub):
    return (eff(container, sub), sub.tasks, sub.allowed)


def ladder2(subs, container, order, run, stop=True, move=True, dedup=True, steps_k=False, grow="double", stats=None):
    """run(order) -> (ok, blocked, front_failed). Returns (ok, retries, reason)."""
    k = len(subs)
    spec = [spec_of(container, s) for s in subs]
    cls = [(s.policy,) + spec[i] for i, s in enumerate(subs)]
    members = {}
    for c in cls:
        members[c] = members.get(c, 0) + 1
    D = k if (steps_k or grow == "one") else min(k, sum(1 + math.ceil(math.log2(m)) for m in members.values()))
    sig = lambda o: tuple(cls[i] for i in o)
    base = list(order)
    ok, blocked, front = run(base)
    if ok:
        return True, 0, "normal search"
    if not blocked:
        return False, 0, "not a retry candidate"
    tried = {sig(base): [base.index(i) for i in blocked]}
    P, stamp, batch, retries, steps = [], {}, 0, 0, 0
    moved_ever = False
    while True:
        again = [i for i in blocked if i in P]
        movable = move and any(eff(container, subs[a]) == eff(container, subs[i]) and spec[a] != spec[i]
                               for i in again for a in P[:P.index(i)])
        if stop and again and not movable:
            return False, retries, "promoted blocked, cannot move"
        if move and steps >= D:
            if stats is not None and not moved_ever:
                stats["steps_without_move"] = stats.get("steps_without_move", 0) + 1
            return False, retries, "steps"
        steps += 1
        fresh = [i for i in blocked if i not in P]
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
        if not add and not movable:
            return False, retries, "nothing new"
        if again and movable:
            moved_ever = True
            if stats is not None:
                stats["moves"] = stats.get("moves", 0) + 1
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
        ok, blocked, front = run(cur)
        if stats is not None and any(i in P for i in blocked):
            stats["promoted_blocked"] = stats.get("promoted_blocked", 0) + 1
        if ok:
            if stats is not None:
                stats["steps_used"] = steps
                stats["D"] = D
            return True, retries, "succeeded"
        tried[sig(cur)] = [cur.index(i) for i in blocked]
        if front:
            if stats is not None:
                stats["front"] = stats.get("front", 0) + 1
            return False, retries, "front SubJob does not fit"
        if not blocked:
            return False, retries, "no SubJob blocked"


def exp_h(n=2500000, seed=7):
    rng = random.Random(seed)
    feas = needed = at_cap = 0
    worst_slack = None
    levels = {}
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
        if total < k * s or total > k * s + 2:
            continue
        if not feasible(topo, subs, container):
            continue
        order = list(range(k))
        rng.shuffle(order)
        if rng.random() < 0.5:
            order.sort(key=lambda i: -eff(container, subs[i]))
        st = {}
        ok, retries, why = ladder2(subs, container, order, lambda o: trial(topo, subs, container, o, rng), stats=st)
        feas += 1
        assert ok, ("MISSED on class H", why, topo.free, topo.domains, [(x.tasks, x.limit, x.policy) for x in subs], container, order)
        assert not st.get("dedup") and not st.get("promoted_blocked") and not st.get("front") and not st.get("moves")
        if retries:
            needed += 1
            nl = len({eff(container, x) for x in subs})
            levels[nl] = levels.get(nl, 0) + 1
            assert st["steps_used"] < st["D"], ("success only at step D", st)
            slack = st["D"] - st["steps_used"]
            worst_slack = slack if worst_slack is None else min(worst_slack, slack)
    print(f"h: {feas} tight containers of class H with a legal placement, {needed} needed the retry "
          f"(distinct effective limits: {dict(sorted(levels.items()))}); missed 0; no promoted SubJob blocked, no move, "
          f"front never failed, 'tried once' fired 0 times; every success came before step D (smallest D - steps: {worst_slack})")


def gen_general(rng):
    topo = gen_topo(rng, rng.choice((2, 3)), fan=(2, 4), per_rack=(1, 2), caps=(0, 1, 2, 3, 4))
    nodes = list(range(len(topo.free)))
    k = rng.randint(2, 7)
    npol = rng.randint(1, 4)
    pol = [(p, rng.choice((1, 1, 2, None)), rng.randint(1, 2), rng.choice((1, 1, 2)),
            None if rng.random() < 0.5 else frozenset(rng.sample(nodes, rng.randint(1, len(nodes))))) for p in range(npol)]
    subs = []
    for _ in range(k):
        p, lim, size, demand, allowed = rng.choice(pol)
        if rng.random() < 0.3:      # same policy, pods differ
            allowed = None if rng.random() < 0.5 else frozenset(rng.sample(nodes, rng.randint(1, len(nodes))))
        subs.append(Sub((demand,) * size, lim, p, allowed))
    return topo, subs, topo.domains[-1]


def exp_corner(n=200000, seed=3):
    rng = random.Random(seed)
    runs = ends_steps = without_move = 0
    example = None
    for _ in range(n):
        topo, subs, container = gen_general(rng)
        order = list(range(len(subs)))
        rng.shuffle(order)
        det = random.Random(rng.random())
        seedv = det.random()
        run = lambda o: trial(topo, subs, container, o, random.Random(seedv))
        st = {}
        ok, retries, why = ladder2(subs, container, order, run, stats=st)
        runs += 1
        if why == "steps":
            ends_steps += 1
            if st.get("steps_without_move"):
                without_move += 1
                if example is None or len(subs) < len(example[1]):
                    example = (topo.free, [(x.tasks, x.limit, x.policy, x.allowed and sorted(x.allowed)) for x in subs], order, retries)
    print(f"corner: {runs} runs on arbitrary jobs; {ends_steps} ended with 'D steps'; in {without_move} of them no SubJob had moved before "
          f"(the next step would have been the first move). Smallest: {example}")


def exp_cut(n=400000, seed=5):
    rng = random.Random(seed)
    feas = miss_design = miss_goon = only_goon = only_design = cut_with_fresh = 0
    extra_retries = 0
    example = None
    for _ in range(n):
        topo, subs, container = gen_general(rng)
        if len(topo.free) > 9 or sum(len(s.tasks) for s in subs) > 10:
            continue
        if not feasible(topo, subs, container):
            continue
        order = list(range(len(subs)))
        rng.shuffle(order)
        seedv = rng.random()
        run = lambda o: trial(topo, subs, container, o, random.Random(seedv))
        ok0, _, _ = run(order)
        if ok0:
            continue
        feas += 1
        ok_d, r_d, why_d = ladder2(subs, container, order, run)
        ok_g, r_g, why_g = ladder2(subs, container, order, run, stop=False)
        miss_design += not ok_d
        miss_goon += not ok_g
        extra_retries += r_g - r_d
        if ok_g and not ok_d:
            only_goon += 1
            if example is None or len(subs) < len(example[1]):
                example = (topo.free, [(x.tasks, x.limit, x.policy, x.allowed and sorted(x.allowed)) for x in subs],
                           [(d[0], d[1], sorted(d[2])) for d in topo.domains], order, why_d, r_d, r_g)
        if ok_d and not ok_g:
            only_design += 1
    print(f"cut: {feas} feasible instances outside H that need the retry (sizes, node sets and limits differ). "
          f"The design misses {miss_design}; the variant that does not end when a promoted SubJob is blocked and cannot move "
          f"(it goes on while new SubJobs are blocked) misses {miss_goon}. Found only by the variant: {only_goon}; only by the design: {only_design}; "
          f"extra retries of the variant: {extra_retries}")
    print(f"cut: smallest instance found only by the variant: {example}")


def exp_t3():
    sys.path.insert(0, "../../../theory")
    import model as M
    from experiments import policy
    rng = random.Random(5)
    feas = 0
    miss = {"design": 0, "end": 0, "goon": 0, "k": 0}
    retries = {"design": 0, "end": 0}
    for _ in range(40000):
        topo = M.gen_topology(rng, tiers=2, fan=(3, 6), per_rack=(1, 1), caps=(1, 1, 2))
        nodes = list(range(len(topo.cap)))
        m = rng.randint(3, 6)
        msubs = [M.SubJob(f"u{i}", (1,), 1, frozenset(rng.sample(nodes, rng.randint(1, min(3, len(nodes)))))) for i in range(m)]
        job = M.Job(msubs)
        if M.oracle(topo, job) is None:
            continue
        feas += 1
        root = max(topo.domains, key=lambda d: d.tier)
        cont = (root.name, root.tier, root.nodes)
        subs = [Sub(s.tasks, s.limit, 0, s.allowed) for s in msubs]   # one policy; specs differ by node set
        pol = policy("bestfit", "bestfit")

        def run(o):
            placement, blocked = M.run_all(topo, job, root, list(o), pol)
            return placement is not None, blocked, False
        for name, kw in (("design", {}), ("end", {"move": False}), ("goon", {"stop": False}), ("k", {"steps_k": True})):
            ok, r, why = ladder2(subs, cont, list(range(m)), run, **kw)
            miss[name] += not ok
            if name in retries:
                retries[name] += r
    print(f"t3 (generator and trial of theory/, own ladder): {feas} feasible instances; missed: the design {miss['design']}, "
          f"ends as soon as a promoted SubJob is blocked again {miss['end']}, does not end when it cannot move {miss['goon']}, "
          f"as many steps as SubJobs {miss['k']}; retries: the design {retries['design']}, ends as soon as {retries['end']}")





def exp_cut2(n=600000, seed=17):
    """Sizes and limits differ, capacity tight, all nodes usable: here a promoted SubJob with a
    wide limit can be blocked again behind narrower ones (cannot move) while new SubJobs are blocked."""
    rng = random.Random(seed)
    feas = miss_design = miss_goon = only_goon = only_design = cut_fresh = 0
    example = None
    for _ in range(n):
        topo = gen_topo(rng, 3, fan=(2, 3), per_rack=(1, 2), caps=(0, 1, 2, 3))
        if len(topo.free) > 9:
            continue
        k = rng.randint(3, 6)
        subs = [Sub((1,) * rng.randint(1, 3), rng.choice((1, 1, 2, None)), i) for i in range(k)]
        container = topo.domains[-1]
        total = sum(topo.free)
        need = sum(len(s.tasks) for s in subs)
        if total < need or total > need + 1:
            continue
        order = list(range(k))
        rng.shuffle(order)
        seedv = rng.random()
        run = lambda o: trial(topo, subs, container, o, random.Random(seedv))
        if run(order)[0]:
            continue
        if not feasible(topo, subs, container):
            continue
        feas += 1
        ok_d, r_d, why_d = ladder2(subs, container, order, run)
        ok_g, r_g, why_g = ladder2(subs, container, order, run, stop=False)
        miss_design += not ok_d
        miss_goon += not ok_g
        cut_fresh += (why_d == "promoted blocked, cannot move" and r_g > r_d)
        if ok_g and not ok_d:
            only_goon += 1
            if example is None or len(subs) < len(example[1]):
                example = (topo.free, [(len(x.tasks), x.limit) for x in subs], [(d[0], d[1], sorted(d[2])) for d in topo.domains], order, r_d, r_g)
        only_design += ok_d and not ok_g
    print(f"cut2: {feas} feasible instances (sizes and limits differ, tight) that need the retry. The design misses {miss_design}, "
          f"the variant {miss_goon}. The design ended with 'promoted blocked, cannot move' while the variant went on: {cut_fresh}. "
          f"Found only by the variant: {only_goon}; only by the design: {only_design}")
    print(f"cut2: smallest instance found only by the variant (free per node; (size, limit) per SubJob; domains; order; retries design/variant): {example}")


if __name__ == "__main__":
    for name in sys.argv[1:] or ["h", "corner", "cut", "t3"]:
        {"h": exp_h, "corner": exp_corner, "cut": exp_cut, "cut2": exp_cut2, "t3": exp_t3}[name]()
        sys.stdout.flush()
