"""Round 8, proposal analyst: experiments for part A (proofs and counterexamples).

Run:  uv run --no-project python exp_a.py [a1 a2 a3 a4 a5 a6]
"""
from __future__ import annotations

import random
import sys

sys.dont_write_bytecode = True

from ladder import Cost, pre_alone, pre_capacity, pre_count, root_of, run, topo2, topo3, trial  # noqa: E402
from model import Job, Policy, SubJob, hall  # noqa: E402

POLICIES = [("bestfit", "bestfit"), ("emptiest", "emptiest"), ("name", "bestfit")]


def pol(p):
    return Policy(rank=p[0], node=p[1], rng=random.Random(0))


def show(result, names):
    for n, (order, blocked, ok) in enumerate(result.trace):
        what = "normal trial" if n == 0 else f"retry {n}"
        print(f"      {what:12s} order [{' '.join(names[i] for i in order)}]  "
              + ("placed" if ok else f"blocked [{' '.join(names[i] for i in blocked)}]"))


# --- a1: the bound k - m_q of the completeness claim is attained on class H -----------------

def a1():
    """m rack-limited SubJobs N1..Nm and w SubJobs limited to the container's tier, 2 tasks each.
    m racks hold 2, and 2w racks hold 1 (usable only by a SubJob that may span racks).
    A wide SubJob tries the racks first, as every SubJob with a limit does (narrow tier first).
    Queue order: W1, N1 .. Nm, W2 .. Ww. A legal placement exists (counting condition)."""
    print("a1: class H, placeable container; retries of the ladder against the bound k - m_q")
    for w in (1, 2, 3):
        for m in (1, 2, 3, 5, 8, 16, 32):
            topo = topo2([2] * m + [1] * (2 * w))
            subs = [SubJob("W1", (1, 1), 2)] + [SubJob(f"N{i + 1}", (1, 1), 1) for i in range(m)]
            subs += [SubJob(f"W{i + 2}", (1, 1), 2) for i in range(w - 1)]
            job = Job(subs)
            root = root_of(topo)
            assert hall(topo, job, root)
            k = len(subs)
            row = []
            for p in POLICIES:
                for rule, key in (("ladder", "limit_size"), ("class", "limit_size"), ("sorted", "limit_size"), ("mtf", None)):
                    r = run(topo, job, root, list(range(k)), pol(p), rule, key or "limit")
                    assert r.ok, (w, m, p, rule)
                    row.append((p[0], rule, r.retries))
                    if rule == "ladder":
                        assert r.retries == m == k - w and not r.pblocked and r.repeats == 0
            by_rule = {rule: sorted({n for _, r2, n in row if r2 == rule}) for _, rule, _ in row}
            print(f"  k={k:2d} (narrow {m:2d}, widest class m_q={w}): bound k-m_q={k - w:2d}; retries until success: "
                  f"ladder {by_rule['ladder']}, class ladder {by_rule['class']}, one sorted retry {by_rule['sorted']}, "
                  f"move-to-front {by_rule['mtf']}")
    topo = topo2([2, 2, 2, 1, 1])
    names = ["W1", "N1", "N2", "N3"]
    job = Job([SubJob("W1", (1, 1), 2)] + [SubJob(n, (1, 1), 1) for n in names[1:]])
    r = run(topo, job, root_of(topo), [0, 1, 2, 3], pol(POLICIES[0]), "ladder", trace=True)
    print("  trace for k=4: racks hold 2,2,2,1,1")
    show(r, names)


# --- a2: k retries are attained; the last one repeats the normal trial -----------------------

def a2():
    """One limit class (every SubJob is limited to a rack), 2 tasks each. k-1 racks hold 2 and two
    racks hold 1: total capacity equals the request (the gate passes), no legal placement."""
    print("a2: class H, one limit class, container not placeable although capacity suffices")
    rules = (("ladder", dict(rule="ladder")), ("ladder, no repeated order", dict(rule="ladder", dedupe=True)),
             ("ladder, stop when a promoted SubJob is blocked", dict(rule="ladder", pstop=True)),
             ("class ladder", dict(rule="class")), ("class ladder, no repeated order", dict(rule="class", dedupe=True)),
             ("one sorted retry", dict(rule="sorted")), ("one sorted retry, no repeated order", dict(rule="sorted", dedupe=True)),
             ("move-to-front until repeat", dict(rule="mtf")), ("move-to-front, budget 4", dict(rule="mtf", cap=4)))
    print("  retries / task attempts (normal trial included) | " + " | ".join(name for name, _ in rules))
    for k in (2, 3, 4, 8, 16, 32, 64):
        topo = topo2([2] * (k - 1) + [1, 1])
        job = Job([SubJob(f"u{i + 1}", (1, 1), 1) for i in range(k)])
        root = root_of(topo)
        assert pre_capacity(topo, job, root) and not hall(topo, job, root) and not pre_count(topo, job, root)
        out = []
        for name, kw in rules:
            cost = Cost()
            r = run(topo, job, root, list(range(k)), pol(POLICIES[0]), cost=cost, **kw)
            assert not r.ok
            out.append(f"{r.retries} / {cost.tasks}")
        print(f"  k={k:2d} | " + " | ".join(out))
    topo = topo2([2, 2, 1, 1])
    job = Job([SubJob(f"u{i + 1}", (1, 1), 1) for i in range(3)])
    r = run(topo, job, root_of(topo), [0, 1, 2], pol(POLICIES[0]), "ladder", trace=True)
    print("  trace for k=3: racks hold 2,2,1,1; the counting pre-check fails (3 SubJobs, racks hold 2 of them)")
    show(r, ["u1", "u2", "u3"])


# --- a3: elastic Jobs ------------------------------------------------------------------------

def elastic_ready(groups, need):
    def ready(placement):
        got = {}
        for i in placement:
            got[groups[i]] = got.get(groups[i], 0) + 1
        return all(got.get(g, 0) >= n for g, n in need.items())
    return ready


def a3(n=40000, seed=7):
    """Elastic Jobs of class H: a policy needs only `need` of its SubJobs. The trial stops as soon as
    the Job is ready; a legal placement exists iff the required number of every policy satisfies the
    counting condition (SubJobs of one policy are interchangeable)."""
    print("a3: elastic Jobs of class H (a policy needs only some of its SubJobs)")
    # the concrete counterexample
    topo = topo2([1, 1])
    names = ["B1", "A1", "A2", "B2"]
    job = Job([SubJob(nm, (1,), 1) for nm in names])
    groups = ["B", "A", "A", "B"]
    ready = elastic_ready(groups, {"B": 2, "A": 0})
    print("  counterexample: two racks hold one SubJob each; policy A: 2 SubJobs, none required; "
          "policy B: 2 SubJobs, both required; all limited to a rack; queue order B1 A1 A2 B2")
    for name, kw in (("ladder", dict(rule="ladder")), ("class ladder", dict(rule="class", classes=groups)),
                     ("move-to-front until repeat", dict(rule="mtf")), ("one sorted retry", dict(rule="sorted"))):
        r = run(topo, job, root_of(topo), [0, 1, 2, 3], pol(POLICIES[0]), ready=ready, trace=True, **kw)
        print(f"    {name}: {'placed' if r.ok else 'not placed'} after {r.retries} retries ({r.how})")
        show(r, names)
    # random elastic Jobs
    rng = random.Random(seed)
    rules = [("no retry", None), ("ladder", dict(rule="ladder")), ("class ladder", dict(rule="class")),
             ("one sorted retry", dict(rule="sorted")), ("move-to-front until repeat", dict(rule="mtf")),
             ("move-to-front, budget 4", dict(rule="mtf", cap=4)), ("ladder on the required SubJobs only", "core")]
    miss = {name: 0 for name, _ in rules}
    worst = {name: 0 for name, _ in rules}
    feasible = entered = 0
    for _ in range(n):
        zones = [[rng.choice((0, 1, 1, 2, 2, 3)) for _ in range(rng.randint(1, 3))] for _ in range(rng.randint(1, 2))]
        topo = topo3(zones)
        size = rng.choice((1, 2))
        subs, groups, need = [], [], {}
        for g in range(rng.randint(1, 3)):
            count = rng.randint(1, 3)
            limit = rng.choice((1, 2, None))
            need[g] = rng.randint(0, count)
            for _ in range(count):
                subs.append(SubJob(f"p{g}-{len(subs)}", (1,) * size, limit))
                groups.append(g)
        if not any(need.values()):
            continue
        order = list(range(len(subs)))
        rng.shuffle(order)
        job = Job(subs)
        root = root_of(topo)
        # oracle: exactly the required number of every policy
        required = Job([SubJob(f"q{g}-{j}", (1,) * size, next(s.limit for s, gg in zip(subs, groups) if gg == g))
                        for g, cnt in need.items() for j in range(cnt)])
        if not hall(topo, required, root):
            continue
        feasible += 1
        ready = elastic_ready(groups, need)
        first = trial(topo, job, root, order, pol(POLICIES[0]), ready=ready)
        if first[0] is not None:
            continue
        entered += 1
        for name, kw in rules:
            if kw is None:
                miss[name] += 1
                continue
            if kw == "core":
                # strict gang made of the first `need` SubJobs of every policy, in queue order
                taken, core = {}, []
                for i in order:
                    if taken.get(groups[i], 0) < need[groups[i]]:
                        taken[groups[i]] = taken.get(groups[i], 0) + 1
                        core.append(i)
                r = run(topo, job, root, core, pol(POLICIES[0]), rule="ladder")
                r.placement = r.placement if r.ok and ready(r.placement) else None
                miss[name] += not r.ok
                worst[name] = max(worst[name], r.retries)
                continue
            kw = dict(kw)
            if kw["rule"] == "class":
                kw["classes"] = groups
            r = run(topo, job, root, order, pol(POLICIES[0]), ready=ready, **kw)
            miss[name] += not r.ok
            worst[name] = max(worst[name], r.retries)
            assert r.retries <= len(subs) or kw["rule"] == "mtf"
    print(f"  random elastic Jobs: {feasible} with a legal placement, {entered} of them fail the normal trial")
    for name, _ in rules:
        print(f"    {name:28s} missed {miss[name]:5d}  most retries {worst[name]}")


# --- a4: a promoted SubJob that does not fit into the empty container ------------------------

def a4():
    """Outside class H (SubJobs of different sizes). Zone z0: m racks hold 2, two racks hold 1.
    j more zones hold 3 in three racks of 1. SubJobs: W (2 tasks, may span the cluster), n1..nm
    (2 tasks, one rack), big (2m+3 tasks, one zone). big fits into no zone, total capacity suffices."""
    print("a4: a blocked SubJob that fits into no candidate even when the container is empty")
    rules = (("ladder", dict(rule="ladder")), ("ladder, stop when a promoted SubJob is blocked", dict(rule="ladder", pstop=True)),
             ("class ladder", dict(rule="class")), ("one sorted retry", dict(rule="sorted")),
             ("move-to-front until repeat", dict(rule="mtf")), ("move-to-front, budget 4", dict(rule="mtf", cap=4)))
    print("  retries / task attempts (normal trial included) | " + " | ".join(name for name, _ in rules) + " | pre-checks")
    for m in (2, 6, 14, 30):
        extra = -(-(2 * m + 3) // 3)
        topo = topo3([[2] * m + [1, 1]] + [[1, 1, 1]] * extra)
        subs = [SubJob("W", (1, 1), 3)] + [SubJob(f"n{i + 1}", (1, 1), 1) for i in range(m)]
        subs += [SubJob("big", (1,) * (2 * m + 3), 2)]
        job = Job(subs)
        root = root_of(topo)
        out = []
        for name, kw in rules:
            cost = Cost()
            r = run(topo, job, root, list(range(len(subs))), pol(POLICIES[0]), cost=cost, **kw)
            assert not r.ok
            out.append(f"{r.retries} / {cost.tasks}")
        checks = (f"capacity gate {'passes' if pre_capacity(topo, job, root) else 'fails'}, "
                  f"each SubJob alone {'passes' if pre_alone(topo, job, root) else 'fails'}, "
                  f"counting {'passes' if pre_count(topo, job, root) else 'fails'}")
        print(f"  k={len(subs):2d} | " + " | ".join(out) + " | " + checks)
    topo = topo3([[2, 2, 1, 1], [1, 1, 1], [1, 1, 1], [1, 1, 1]])
    names = ["W", "n1", "n2", "big"]
    job = Job([SubJob("W", (1, 1), 3), SubJob("n1", (1, 1), 1), SubJob("n2", (1, 1), 1), SubJob("big", (1,) * 7, 2)])
    for rule in ("ladder", "mtf"):
        r = run(topo, job, root_of(topo), [0, 1, 2, 3], pol(POLICIES[0]), rule, trace=True)
        print(f"  trace for k=4, {rule}: ended as {r.how}")
        show(r, names)


# --- a5: the limit must be the first component of the key -------------------------------------

def a5():
    """Class H, placeable. Zone z0: racks hold 2,2,1,1; zones z1, z2: one rack holding 1. 2 tasks per SubJob.
    R may span the cluster, Z one zone, N1 and N2 one rack. Legal: N1, N2 in the racks of 2, Z in the two
    racks of 1 of z0, R across z1 and z2. Candidate counts in the empty container: R 1, Z 1, N 2."""
    print("a5: class H, placeable container; a key that puts the candidate count before the limit")
    topo = topo3([[2, 2, 1, 1], [1], [1]])
    names = ["R", "Z", "N1", "N2"]
    job = Job([SubJob("R", (1, 1), 3), SubJob("Z", (1, 1), 2), SubJob("N1", (1, 1), 1), SubJob("N2", (1, 1), 1)])
    root = root_of(topo)
    assert hall(topo, job, root)
    for key in ("limit_size", "limit_hosts", "hosts", "queue"):
        r = run(topo, job, root, [0, 1, 2, 3], pol(POLICIES[0]), "ladder", key=key, trace=True)
        print(f"    ladder, key {key}: {'placed' if r.ok else 'not placed'} after {r.retries} retries ({r.how}); "
              f"a promoted SubJob was blocked: {r.pblocked}")
        show(r, names)


# --- a6: is "does not fit into the empty container" a proof when task sizes differ? ----------

def a6():
    """One rack of 2-3 nodes holding 1-6. SubJob x has 3-4 tasks of 1-4 units, SubJob y has 1-2 tasks.
    Looks for instances where x fails in the empty container (front failure) although the order
    y, x places the whole Job."""
    import itertools
    from model import Domain, Topology
    found = fails = 0
    for nn in (2, 3):
        ids = frozenset(range(nn))
        for nodes in itertools.product(range(1, 7), repeat=nn):
            for xl in (3, 4):
                for xt in itertools.product(range(1, 5), repeat=xl):
                    for yt in ((1,), (2,), (3,), (1, 1), (2, 1), (1, 2)):
                        if sum(xt) + sum(yt) > sum(nodes):
                            continue
                        topo = Topology(cap=list(nodes), free=list(nodes),
                                        domains=[Domain("r0", 1, ids), Domain("root", 2, ids)], top=2)
                        job = Job([SubJob("x", xt, 1), SubJob("y", yt, 1)])
                        for node in ("bestfit", "emptiest"):
                            p = Policy(rank="bestfit", node=node, rng=random.Random(0))
                            first = trial(topo, job, root_of(topo), [0, 1], p)
                            if not first[2]:
                                continue
                            fails += 1
                            found += trial(topo, job, root_of(topo), [1, 0], p)[0] is not None
    print(f"a6: SubJob with tasks of different sizes: {fails} runs where it does not fit into the empty container; "
          f"in {found} of them the Job is placed when the other SubJob goes first")


if __name__ == "__main__":
    for name in sys.argv[1:] or ["a1", "a2", "a3", "a4", "a5", "a6"]:
        globals()[name]()
        sys.stdout.flush()
