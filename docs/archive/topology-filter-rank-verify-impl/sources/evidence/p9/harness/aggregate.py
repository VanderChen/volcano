"""Sums the per-chunk tables of TestP9Differential outputs. Usage: aggregate.py <file>..."""
import collections
import re
import sys

for path in sys.argv[1:]:
    totals = collections.OrderedDict()
    order = []
    section = None
    problems = 0
    fails = 0
    maxima = collections.defaultdict(lambda: [0.0, 0, 0])
    sums = collections.defaultdict(lambda: [0, 0, 0])
    header = None
    for line in open(path):
        line = line.rstrip("\n")
        if line.startswith("seed "):
            header = header or line
            continue
        if line.startswith("## "):
            section = line[3:]
            if section not in totals:
                totals[section] = collections.Counter()
                order.append(section)
            continue
        m = re.match(r"^  (\S.*?)\s+(\d+)$", line)
        if m and section:
            totals[section][m.group(1)] += int(m.group(2))
            continue
        m = re.match(r"^  sessions with other callback counts: (\d+); task attempts there: (\d+) -> (\d+); at most x([\d.]+) in one session; at most (\d+) retries in a candidate, (\d+) steps", line)
        if m and section:
            s = sums[section]
            s[0] += int(m.group(1)); s[1] += int(m.group(2)); s[2] += int(m.group(3))
            mx = maxima[section]
            mx[0] = max(mx[0], float(m.group(4))); mx[1] = max(mx[1], int(m.group(5))); mx[2] = max(mx[2], int(m.group(6)))
            continue
        if line.startswith("--- FAIL") or line.startswith("FAIL") or "exit " in line and line.startswith("chunk"):
            fails += 1
    print(f"# {path.split('/')[-1]}: {header}")
    print(f"# failing chunks or tests: {fails}")
    for section in order:
        print(f"## {section}")
        for key in sorted(totals[section]):
            print(f"  {key:<58} {totals[section][key]}")
        s, mx = sums[section], maxima[section]
        ratio = s[2] / s[1] if s[1] else 0
        print(f"  sessions with other callback counts: {s[0]}; task attempts there: {s[1]} -> {s[2]} (x{ratio:.2f}); at most x{mx[0]:.2f} in one session; at most {mx[1]} retries in a candidate, {mx[2]} steps")
