"""Round 8, proposal analyst: the retry rules on the abstract model, with the details the
analysis needs and theory/termination.py does not have.

  trial()   one Job-level trial that runs to the end. Same placement and blocked list as
            model.run_all (checked by selftest), plus: the prototype's rule for a strict gang
            (the trial ends when a SubJob fails before anything was placed), cost counters,
            and an optional readiness test for elastic Jobs.
  run()     the retry inside one container under one rule.

Nothing under theory/ is modified. Python is run with `uv run --no-project python`.
"""
from __future__ import annotations

import os
import sys

sys.dont_write_bytecode = True
sys.path.insert(0, os.path.join(os.path.dirname(os.path.abspath(__file__)), "..", "..", "theory"))

from model import Domain, Job, Policy, SubJob, Topology, ranked, region, run_all, subjob_candidates, usable  # noqa: E402
from termination import eff_limit, host_count  # noqa: E402

BIG = 10 ** 9


class Cost:
    """trials: Job-level trials; subs: SubJob-level candidate trials that reached a task;
    tasks: task attempts."""

    def __init__(self):
        self.trials = self.subs = self.tasks = 0


def verify_count(free, tasks, nodes, pol):
    """model.verify, also returning the number of task attempts."""
    free = list(free)
    placed, tried = [], 0
    for demand in tasks:
        tried += 1
        fits = [n for n in sorted(nodes) if free[n] >= demand]
        if not fits:
            return None, None, tried
        if pol.node == "bestfit":
            n = min(fits, key=lambda x: (free[x], x))
        elif pol.node == "emptiest":
            n = max(fits, key=lambda x: (free[x], -x))
        else:
            n = pol.rng.choice(fits)
        free[n] -= demand
        placed.append(n)
    return free, placed, tried


def trial(topo, job, container, order, pol, cost=None, strict=True, ready=None):
    """Returns (placement or None, blocked, front).
    blocked: SubJobs that found no place after another SubJob had been placed.
    front:   a SubJob found no place although nothing had been placed (it does not fit into the
             empty container). With strict=True the trial ends there, as in the prototype.
    ready:   elastic Jobs only. ready(placement) -> bool; the trial stops as soon as it holds and
             succeeds iff it holds at the end."""
    reg = region(topo, job)
    free = list(topo.free)
    placement, blocked, failed, front = {}, [], False, False
    if cost is not None:
        cost.trials += 1
    for index in order:
        sub = job.subjobs[index]
        cands = subjob_candidates(topo, container, sub)
        node_sets = {d.name: usable(d, sub, reg) for d in cands}
        cands = [d for d in cands if node_sets[d.name]]
        demand = sum(sub.tasks)
        done = False
        for d in ranked(topo, free, cands, node_sets, demand, pol):
            nodes = node_sets[d.name]
            # Resource necessary condition of the design: such a candidate costs no task attempt.
            # It cannot change the outcome: verify would fail.
            if sum(free[n] for n in nodes) < demand:
                continue
            new_free, where, tried = verify_count(free, sub.tasks, nodes, pol)
            if cost is not None:
                cost.subs += 1
                cost.tasks += tried
            if new_free is not None:
                free, placement[index], done = new_free, where, True
                break
        if done:
            if ready is not None and ready(placement):
                return placement, blocked, front
            continue
        failed = True
        if placement:
            blocked.append(index)
        else:
            front = True
            if strict and ready is None:
                return None, blocked, True
    if ready is not None:
        return (placement if ready(placement) else None), blocked, front
    return (None if failed else placement), blocked, front


def make_key(topo, job, container, kind):
    """Smaller sorts first. Queue position is always the last component (added by run)."""
    reg = region(topo, job)
    subs = job.subjobs
    lim = [eff_limit(container, s) for s in subs]
    size = [sum(s.tasks) for s in subs]
    if kind == "queue":
        return [() for _ in subs]
    if kind == "limit":
        return [(lim[i],) for i in range(len(subs))]
    if kind == "limit_size":          # the draft: limit, larger request first
        return [(lim[i], -size[i]) for i in range(len(subs))]
    if kind == "size":
        return [(-size[i], lim[i]) for i in range(len(subs))]
    hosts = [host_count(topo, job, container, s, reg) for s in subs]
    if kind == "limit_hosts":         # the prototype with repairKey=hosts
        return [(lim[i], hosts[i], -size[i]) for i in range(len(subs))]
    if kind == "limit_size_hosts":
        return [(lim[i], -size[i], hosts[i]) for i in range(len(subs))]
    if kind == "hosts":               # candidate count before the limit
        return [(hosts[i], lim[i], -size[i]) for i in range(len(subs))]
    raise ValueError(kind)


class Result:
    def __init__(self):
        self.placement = None
        self.retries = 0        # retries started
        self.how = ""           # ok | exhausted | hopeless | repeat | p-blocked | cap
        self.repeats = 0        # retries whose order had been tried before in this container
        self.pblocked = False   # a promoted SubJob was blocked in a retry
        self.trace = []         # (order, blocked) per trial, the normal trial first

    @property
    def ok(self):
        return self.placement is not None


def interchangeable(job):
    return [(s.limit, s.tasks, s.allowed) for s in job.subjobs]


def run(topo, job, container, order, pol, rule, key="limit_size", rest="queue", dedupe=False, pstop=False,
        cap=BIG, cost=None, strict=True, ready=None, classes=None, trace=False):
    """The retry inside one container.
    rule:   mtf     blocked SubJobs move to the front; ends at a repeated order (round 6 without budget)
            ladder  the promoted set P only grows; P first, sorted by key; ends when P does not grow
            class   ladder; a blocked SubJob takes its whole class along (classes, default: interchangeable)
            sorted  one retry with every SubJob sorted by key
            once    every SubJob is moved to the front at most once, newest first (no key)
    rest:   order of the SubJobs outside P: queue | sorted (by key)
    dedupe: do not start a retry whose order was already tried in this container
    pstop:  end the container as soon as a promoted SubJob is blocked in a retry
    cap:    budget of retries in this container (cap=4 with rule=mtf: round 6)"""
    out = Result()
    base = list(order)
    pos = {i: p for p, i in enumerate(base)}

    def go(cur):
        placement, blocked, front = trial(topo, job, container, cur, pol, cost, strict, ready)
        if trace:
            out.trace.append((list(cur), list(blocked), placement is not None))
        return placement, blocked, front

    placement, blocked, front = go(base)
    if placement is not None:
        out.placement, out.how = placement, "ok"
        return out
    if (front and strict and ready is None) or not blocked:
        out.how = "hopeless"
        return out
    keys = make_key(topo, job, container, key)
    canon = lambda i: (keys[i], pos[i])
    cls = classes or interchangeable(job)
    seen = {tuple(base)}
    promoted, recency = set(), []
    cur = base
    while True:
        if rule == "mtf":
            nxt = blocked + [i for i in cur if i not in blocked]
            if tuple(nxt) in seen:
                out.how = "exhausted"
                return out
        elif rule in ("ladder", "class"):
            if promoted and any(i in promoted for i in blocked):
                out.pblocked = True
                if pstop:
                    out.how = "p-blocked"
                    return out
            new = set(blocked) - promoted
            if rule == "class":
                kinds = {cls[i] for i in blocked}
                new = {i for i in base if cls[i] in kinds} - promoted
            if not new:
                out.how = "exhausted"
                return out
            promoted |= new
            tail = [i for i in base if i not in promoted]
            if rest == "sorted":
                tail.sort(key=canon)
            nxt = sorted(promoted, key=canon) + tail
        elif rule == "sorted":
            if out.retries >= 1:
                out.how = "exhausted"
                return out
            nxt = sorted(base, key=canon)
        elif rule == "once":
            new = [i for i in blocked if i not in promoted]
            if not new:
                out.how = "exhausted"
                return out
            promoted |= set(new)
            recency = new + recency
            nxt = new + [i for i in cur if i not in new]
        else:
            raise ValueError(rule)
        if tuple(nxt) in seen and rule != "mtf":
            out.repeats += 1
            if dedupe:
                out.how = "repeat"
                return out
        if out.retries >= cap:
            out.how = "cap"
            return out
        seen.add(tuple(nxt))
        cur = nxt
        out.retries += 1
        placement, blocked, front = go(cur)
        if placement is not None:
            out.placement, out.how = placement, "ok"
            return out
        if (front and strict and ready is None) or not blocked:
            out.how = "hopeless"
            return out


# --- small topologies ------------------------------------------------------------------------

def topo2(caps, free=None):
    """root (tier 2) over racks (tier 1), one node per rack."""
    domains = [Domain(f"r{i:02d}", 1, frozenset([i])) for i in range(len(caps))]
    domains.append(Domain("root", 2, frozenset(range(len(caps)))))
    return Topology(cap=list(caps), free=list(free or caps), domains=domains, top=2)


def topo3(zones):
    """root (tier 3) over zones (tier 2) over racks (tier 1), one node per rack.
    zones: list of lists of rack capacities."""
    caps, domains, everything = [], [], frozenset()
    for z, racks in enumerate(zones):
        ids = []
        for cap in racks:
            caps.append(cap)
            ids.append(len(caps) - 1)
            domains.append(Domain(f"z{z}r{len(ids) - 1}", 1, frozenset([ids[-1]])))
        domains.append(Domain(f"z{z}", 2, frozenset(ids)))
        everything |= frozenset(ids)
    domains.append(Domain("root", 3, everything))
    return Topology(cap=list(caps), free=list(caps), domains=domains, top=3)


def root_of(topo):
    return max(topo.domains, key=lambda d: d.tier)


# --- sound pre-checks (arithmetic only) ------------------------------------------------------

def maximal_sets(topo, container, h, reg):
    inside = [d for d in topo.domains if d.nodes <= container.nodes and d.tier <= h]
    out, seen = [], set()
    for d in inside:
        if any(d.nodes < e.nodes for e in inside) or d.nodes in seen:
            continue
        seen.add(d.nodes)
        out.append(d.nodes & reg)
    return out


def pre_capacity(topo, job, container):
    """The gate of the design: usable free capacity covers the whole request."""
    reg = region(topo, job)
    return sum(topo.free[n] for n in container.nodes & reg) >= sum(sum(s.tasks) for s in job.subjobs)


def pre_alone(topo, job, container):
    """Every SubJob has a candidate whose usable free capacity covers its request."""
    reg = region(topo, job)
    for sub in job.subjobs:
        need = sum(sub.tasks)
        if not any(sum(topo.free[n] for n in usable(d, sub, reg)) >= need for d in subjob_candidates(topo, container, sub)):
            return False
    return True


def pre_count(topo, job, container):
    """Counting condition as a necessary condition, for any strict gang: for every limit h and
    every threshold t, the SubJobs with limit <= h and request >= t number at most
    sum over the top-most domains D of tier <= h of floor(free(D) / t).
    Free capacity is summed per domain (no node fragmentation), admissible node sets are ignored
    unless every SubJob has the same one."""
    reg = region(topo, job)
    subs = job.subjobs
    lim = [eff_limit(container, s) for s in subs]
    size = [sum(s.tasks) for s in subs]
    for h in sorted(set(lim)):
        frees = [sum(topo.free[n] for n in nodes) for nodes in maximal_sets(topo, container, h, reg)]
        for t in sorted({size[i] for i in range(len(subs)) if lim[i] <= h}):
            need = sum(1 for i in range(len(subs)) if lim[i] <= h and size[i] >= t)
            if need > sum(f // t for f in frees):
                return False
    return True


def pre_count_nodes(topo, job, container):
    """The counting condition node by node, for SubJobs whose tasks all have one demand r: among the
    SubJobs with that demand, those with limit <= h and at least t tasks number at most
    sum over the top-most domains D of tier <= h of floor(slots(D) / t), where
    slots(D) = sum over the usable nodes of D of floor(free(node) / r)."""
    reg = region(topo, job)
    subs = job.subjobs
    lim = [eff_limit(container, s) for s in subs]
    for r in {s.tasks[0] for s in subs if len(set(s.tasks)) == 1}:
        group = [i for i in range(len(subs)) if set(subs[i].tasks) == {r}]
        for h in sorted({lim[i] for i in group}):
            slots = [sum(topo.free[n] // r for n in nodes) for nodes in maximal_sets(topo, container, h, reg)]
            for t in sorted({len(subs[i].tasks) for i in group if lim[i] <= h}):
                need = sum(1 for i in group if lim[i] <= h and len(subs[i].tasks) >= t)
                if need > sum(x // t for x in slots):
                    return False
    return True


def selftest():
    """trial() agrees with model.run_all on placement and blocked list."""
    import random
    from experiments import gen_homogeneous, policy
    rng = random.Random(1)
    checked = 0
    for _ in range(3000):
        topo, job = gen_homogeneous(rng)
        order = list(range(len(job.subjobs)))
        rng.shuffle(order)
        for pol in (("bestfit", "bestfit"), ("emptiest", "emptiest"), ("name", "bestfit")):
            for cont in topo.domains:
                a = run_all(topo, job, cont, order, policy(*pol))
                b = trial(topo, job, cont, order, policy(*pol), strict=False)
                assert a == (b[0], b[1]), (a, b)
                checked += 1
    print(f"selftest: trial() equals model.run_all on {checked} trials")


if __name__ == "__main__":
    selftest()
