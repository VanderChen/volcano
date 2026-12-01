"""Elastic jobs with SubGroups (minSubGroups below the number of SubGroups)
that are searched in the same cluster with both variants: tasks bound.
Usage: elastic.py <off> <on> <trace>..."""
import collections
import sys

sys.path.insert(0, "analysis")
import trace as t

stats = collections.Counter()
delta = collections.Counter()
off, on = sys.argv[1], sys.argv[2]
for path in sys.argv[3:]:
    cases, scenarios = t.load(path)
    for case, by_variant in cases.items():
        specs = t.job_specs(scenarios[case])
        if len(specs) != 1:
            continue
        (name, spec), = specs.items()
        if spec["groups"] == 0 or spec["need"] == 0 or spec["need"] >= spec["groups"]:
            continue
        a, _ = t.parse(by_variant[off])
        b, _ = t.parse(by_variant[on])
        pa, pb = int(a[name]["summary"]["placed"]), int(b[name]["summary"]["placed"])
        if pa == 0 and pb == 0:
            continue
        stats["elastic jobs bound with at least one variant"] += 1
        if pa > 0 and pb > 0:
            stats["bound with both"] += 1
            if pb < pa:
                stats["fewer tasks bound with on"] += 1
                delta["tasks lost"] += pa - pb
            elif pb > pa:
                stats["more tasks bound with on"] += 1
                delta["tasks gained"] += pb - pa
            else:
                stats["same number of tasks"] += 1
        elif pa > 0:
            stats["bound only with off (on waits)"] += 1
        else:
            stats["bound only with on"] += 1
for key, value in list(stats.items()) + list(delta.items()):
    print(f"  {key}: {value}")
