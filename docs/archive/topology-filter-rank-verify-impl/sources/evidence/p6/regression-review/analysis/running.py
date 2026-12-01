"""Jobs with SubGroups of which one SubGroup runs already: where the rest is
placed, relative to the running part. Usage: running.py <trace> <off> <on>"""
import collections
import re
import sys

sys.path.insert(0, "analysis")
import trace as t

stats = collections.Counter()
examples = collections.defaultdict(list)
for path in sys.argv[3:]:
    cases, scenarios = t.load(path)
    off, on = sys.argv[1], sys.argv[2]
    for case, by_variant in cases.items():
        scenario = scenarios[case]
        running = re.search(r"running=map\[0:(zone-\d+)-rack-\d+-node-\d+\]", scenario)
        if not running:
            continue
        specs = t.job_specs(scenario)
        if len(specs) != 1:
            continue
        (name, spec), = specs.items()
        a, _ = t.parse(by_variant[off])
        b, _ = t.parse(by_variant[on])
        sa, sb = a[name]["summary"], b[name]["summary"]
        if int(sa["placed"]) == 0 or int(sb["placed"]) == 0:
            continue
        stats["jobs with a running SubGroup, bound with both"] += 1
        kind = "hard job" if spec["mode"] == "hard" else "job without hard topology"
        stats[kind] += 1
        home = running.group(1)
        zones_a = set(sa["zones"].strip("[]").split())
        zones_b = set(sb["zones"].strip("[]").split())
        away_a, away_b = zones_a != {home}, zones_b != {home}
        if away_a != away_b:
            key = f"{kind}: new pods leave the zone of the running SubGroup only with " + ("on" if away_b else "off")
            stats[key] += 1
            examples[key].append(case)
        ta, tb = t.tier(sa), t.tier(sb)
        if ta != tb:
            key = f"{kind}: recorded HyperNode " + ("wider" if tb > ta else "narrower") + " with on"
            stats[key] += 1
            examples[key].append(case)
for key in sorted(stats):
    print(f"  {key}: {stats[key]}" + (f"  e.g. {examples[key][:6]}" if key in examples else ""))
