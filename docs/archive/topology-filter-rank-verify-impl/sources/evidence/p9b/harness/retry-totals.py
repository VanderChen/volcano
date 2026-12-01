"""Totals of a retry-dump summary by family group. Usage: retry-totals.py <summary>"""
import collections, re, sys
groups = collections.OrderedDict()
def group(name):
    for prefix, g in (("nominated", "nominated"), ("kinds", "kinds"), ("mixed", "mixed"), ("shuffled", "shuffled")):
        if name.startswith(prefix):
            return g
    return "the families of P9a and P9c (single, multi, strict, priority)"
for line in open(sys.argv[1]):
    m = re.match(r"^(\w+) seed \d+ scenarios \d+\.\.\d+: placements, states, messages, nodes (\w+) \((\d+) sessions\).*cache record (\d+), with other callback counts (\d+); task attempts (\d+) -> (\d+)", line)
    if not m:
        continue
    g = groups.setdefault(group(m.group(1)), [0, 0, 0, 0, 0, 0, 0])
    g[0] += 1; g[1] += m.group(2) == "identical"; g[2] += int(m.group(3)); g[3] += int(m.group(4)); g[4] += int(m.group(5)); g[5] += int(m.group(6)); g[6] += int(m.group(7))
for name, g in groups.items():
    print(f"  {name}: {g[0]} chunks, {g[1]} identical, {g[2]} sessions; another cache record {g[3]}; other callback counts {g[4]}; task attempts {g[5]} -> {g[6]} ({100 * (g[5] - g[6]) / g[5]:.1f}% fewer)")
