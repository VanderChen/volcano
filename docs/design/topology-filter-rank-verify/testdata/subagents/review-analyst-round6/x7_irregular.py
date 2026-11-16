"""Round-6 analyst check of Proposition 4S (THEORY.md 5.1) on IRREGULAR trees.

x7 only generates trees in which every node has an ancestor at every tier. The model
(THEORY.md 2.1) allows branches that skip tiers, and the definition of the spread
constraint says: a node that lies in no tier-t domain is unusable for replicas.
This script (1) removes random inner domains from the generated trees, so that tiers are
skipped, (2) checks Proposition 4S against an oracle that implements the definition
including that clause, and (3) reports how often x7's own spread_oracle / spread_greedy,
which do not implement the clause, give a different answer on such trees.

Run:  cd theory && uv run --no-project python ../subagents/review-analyst-round6/x7_irregular.py
"""
import itertools
import random
import sys

sys.path.insert(0, ".")
from model import Domain, Topology, Job, SubJob, gen_topology, region, ranked, verify  # noqa: E402
from experiments import POLICIES, policy, fill, add_exclusion, spread_oracle, spread_count, spread_greedy  # noqa: E402


def prune(rng, topo):
    """Drop some domains below the root: their children then hang off the grandparent."""
    keep = [d for d in topo.domains if d.tier == topo.top or rng.random() > 0.3]
    return Topology(cap=topo.cap, free=topo.free, domains=keep, top=topo.top)


def covered(topo, t):
    out = set()
    for d in topo.domains:
        if d.tier == t:
            out |= d.nodes
    return frozenset(out)


def oracle_def(topo, m, size, demand, h, t, reg):
    """The definition, including: nodes outside every tier-t domain are unusable."""
    return spread_oracle(topo, m, size, demand, h, t, reg & covered(topo, t))


def greedy_def(topo, m, size, demand, h, t, reg, pol):
    return spread_greedy(topo, m, size, demand, h, t, reg & covered(topo, t), pol)


def main(n=6000, seed=11):
    rng = random.Random(seed)
    done = skipped = feasible = prop_bad = 0
    greedy_bad = {p: 0 for p in POLICIES}
    x7_oracle_differs = x7_greedy_differs = uncovered_instances = 0
    example = None
    while done < n:
        topo = prune(rng, gen_topology(rng, tiers=3, fan=(1, 3), per_rack=(1, 2), caps=(1, 2, 3, 4)))
        fill(rng, topo)
        demand, size, m = rng.choice((1, 1, 2)), rng.choice((1, 1, 2, 3)), rng.randint(1, 4)
        t = rng.randint(1, topo.top)
        h = rng.randint(1, t)
        job = Job([SubJob(f"u{i}", (demand,) * size, h) for i in range(m)])
        add_exclusion(rng, topo, job)
        reg = region(topo, job)
        done += 1
        cov = covered(topo, t)
        if cov != frozenset(range(len(topo.cap))):
            uncovered_instances += 1
        tiers_present = {d.tier for d in topo.domains}
        if len(tiers_present) < topo.top:
            skipped += 1
        want = oracle_def(topo, m, size, demand, h, t, reg)
        feasible += want
        bad = (spread_count(topo, size, demand, h, t, reg) >= m) != want
        prop_bad += bad
        if bad and example is None:
            example = ("prop", topo, m, size, demand, h, t)
        for rank, node in POLICIES:
            got = greedy_def(topo, m, size, demand, h, t, reg, policy(rank, node, seed))
            greedy_bad[(rank, node)] += got != want
        x7_oracle_differs += spread_oracle(topo, m, size, demand, h, t, reg) != want
        x7_greedy_differs += spread_greedy(topo, m, size, demand, h, t, reg, policy(*POLICIES[0], seed)) != want
    print(f"irregular trees: {n} instances, replica limit <= spread tier; {uncovered_instances} have nodes outside every tier-t domain; "
          f"{skipped} lost a whole tier; {feasible} feasible by the definition")
    print(f"  Proposition 4S count (g(C) >= m) disagrees with the definition: {prop_bad}")
    for (rank, node), bad in greedy_bad.items():
        print(f"  search without retry on usable nodes, rank={rank} node={node}: differs from the definition {bad}")
    print(f"  x7's spread_oracle as written (does not drop nodes outside every tier-t domain) differs from the definition: {x7_oracle_differs}")
    print(f"  x7's spread_greedy as written (same omission) differs from the definition: {x7_greedy_differs}")
    if example:
        _, topo, m, size, demand, h, t = example
        print("  first disagreement:", [(d.name, d.tier, sorted(d.nodes)) for d in topo.domains], "free", topo.free, "m", m, "size", size, "demand", demand, "h", h, "t", t)


if __name__ == "__main__":
    main()
