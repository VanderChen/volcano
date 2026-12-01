"""For jobs with SubGroups that are not elastic, start from nothing (no pod of
the job runs) and are bound with both variants: is the tier of the HyperNode
recorded for the job the same? Usage: tier.py <trace> <off> <on>"""
import re
import sys

sys.path.insert(0, "analysis")
import trace as t

cases, scenarios = t.load(sys.argv[1])
off, on = sys.argv[2], sys.argv[3]
total = differ = 0
examples = []
for case, by_variant in cases.items():
    scenario = scenarios[case]
    if "running=map[]" not in scenario:
        continue
    specs = t.job_specs(scenario)
    if len(specs) != 1:
        continue
    (name, spec), = specs.items()
    if spec["groups"] == 0 or spec["elastic"]:
        continue
    a, _ = t.parse(by_variant[off])
    b, _ = t.parse(by_variant[on])
    sa, sb = a[name]["summary"], b[name]["summary"]
    if int(sa["placed"]) == 0 or int(sb["placed"]) == 0:
        continue
    total += 1
    if t.tier(sa) != t.tier(sb):
        differ += 1
        examples.append((case, t.tier(sa), t.tier(sb), spec["mode"], spec["tier"], spec["gmode"], spec["gtier"]))
print(f"{sys.argv[1]}: single jobs with SubGroups, not elastic, nothing running, bound with both: {total}; tier of the recorded HyperNode differs: {differ}")
for example in examples[:12]:
    print("  case %d: tier %d -> %d (job %s/%d, SubGroups %s/%d)" % example)
