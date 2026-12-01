"""Jobs with SubGroups that are bound with the first variant: how many only
wait with the second one, by whether a pod is terminating in the cluster.
Usage: waits.py <off> <on> <trace>..."""
import collections
import sys

sys.path.insert(0, "analysis")
import trace as t

stats = collections.Counter()
examples = []
off, on = sys.argv[1], sys.argv[2]
for path in sys.argv[3:]:
    cases, scenarios = t.load(path)
    for case, by_variant in cases.items():
        scenario = scenarios[case]
        specs = t.job_specs(scenario)
        if len(specs) != 1:
            continue
        (name, spec), = specs.items()
        if spec["groups"] == 0:
            continue
        a, _ = t.parse(by_variant[off])
        b, _ = t.parse(by_variant[on])
        sa, sb = a[name]["summary"], b[name]["summary"]
        pa, wa, pb, wb = int(sa["placed"]), int(sa["waiting"]), int(sb["placed"]), int(sb["waiting"])
        terminating = "terminating= " not in scenario
        key = "a pod is terminating" if terminating else "no pod is terminating"
        if pa > 0:
            stats[f"{key}: bound with off"] += 1
            if pb == 0 and wb > 0:
                stats[f"{key}: bound with off, only waits with on"] += 1
                examples.append(case)
            elif pb == 0:
                stats[f"{key}: bound with off, nothing with on"] += 1
        if pa == 0 and wa > 0:
            stats[f"{key}: only waits with off"] += 1
            if pb > 0:
                stats[f"{key}: only waits with off, bound with on"] += 1
            elif wb > 0:
                stats[f"{key}: only waits with both"] += 1
for key in sorted(stats):
    print(f"  {key}: {stats[key]}")
print("  examples:", examples[:10])
