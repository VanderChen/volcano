"""Totals over the seeds of a variant, per argument set. Usage: totals.py <dir>"""
import collections, glob, re, sys, subprocess
d = sys.argv[1]
for variant in ("single", "multi", "strict", "noterminating", "priority", "prioritymulti", "kinds", "kindsstrict", "kindsmulti", "mixed", "mixedstrict", "mixedmulti", "nominated", "nominatedmulti"):
    files = sorted(glob.glob(f"{d}/diff-{variant}-seed*.txt"))
    totals = collections.OrderedDict()
    sums = collections.defaultdict(lambda: [0, 0, 0, 0.0, 0])
    for path in files:
        section = None
        for line in open(path):
            line = line.rstrip("\n")
            if line.startswith("## "):
                section = line[3:]; totals.setdefault(section, collections.Counter()); continue
            m = re.match(r"^  (\S.*?)\s+(\d+)$", line)
            if m and section:
                totals[section][m.group(1)] += int(m.group(2)); continue
            m = re.match(r"^  sessions with other callback counts: (\d+); task attempts there: (\d+) -> (\d+); at most x([\d.]+) in one session; at most (\d+) retries", line)
            if m and section:
                s = sums[section]; s[0] += int(m.group(1)); s[1] += int(m.group(2)); s[2] += int(m.group(3)); s[3] = max(s[3], float(m.group(4))); s[4] = max(s[4], int(m.group(5)))
    if not files:
        continue
    print(f"# {variant}: {len(files)} seeds x 800 scenarios")
    for section, c in totals.items():
        s = sums[section]
        get = lambda *keys: sum(v for k, v in c.items() if any(k.startswith(x) or k == x for x in keys))
        bound = c.get("job: nothing -> bound (by the retry)", 0)
        waiting = c.get("job: nothing -> waiting (by the retry)", 0)
        print(f"  {section:<16} problems {c.get('PROBLEMS', 0)}; jobs: placed by the search {c.get('job: bound -> bound', 0) + c.get('job: waiting -> waiting', 0)}"
              f" (bound {c.get('job: bound -> bound', 0)}, waiting {c.get('job: waiting -> waiting', 0)}), unplaced both ways {c.get('job: nothing -> nothing', 0)},"
              f" placed by the retry {bound + waiting} (bound {bound}, waiting {waiting});"
              f" other jobs of those sessions that lose their place {c.get('other job of a session in which the retry places one: bound -> nothing', 0) + c.get('other job of a session in which the retry places one: bound -> waiting', 0)};"
              f" record: same {c.get('unplaced: same record', 0)}, recorded -> not recorded {c.get('unplaced: recorded -> not recorded', 0)};"
              f" record completed with a rejection that names no node {c.get('unplaced: record completed with a rejection that names no node', 0)};"
              f" candidates with a blocked SubGroup {sum(v for k, v in c.items() if k.startswith('end: '))} (succeeded {c.get('end: succeeded', 0)}, front {c.get('end: front_subgroup_unplaced', 0)}, nothing blocked {c.get('end: nothing_blocked', 0)}, promoted again {c.get('end: promoted_subgroup_blocked_again', 0)}, step bound {c.get('end: step_bound', 0)}; not tried again: same nodes {c.get('end: same_usable_nodes', 0)}, capacity {c.get('end: capacity_short', 0)}, count {c.get('end: count_short', 0)}; ended without a trial {c.get('candidates that end without a trial', 0)}), retries {c.get('retries in all', 0)};"
              f" sessions with retries {s[0]}: task attempts {s[1]} -> {s[2]} (x{(s[2] / s[1]) if s[1] else 0:.2f}), at most x{s[3]:.2f}, at most {s[4]} retries in a candidate")
