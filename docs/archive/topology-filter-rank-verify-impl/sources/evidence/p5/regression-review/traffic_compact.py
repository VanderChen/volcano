"""Compact markdown table for the report: per argument set, averages per run of 20 sessions (one scenario of one to
three jobs), without and with the argument, without and with the unschedulable job cache."""
import re
import sys


def blocks(path):
    out = {}
    for block in re.split(r'\n(?==== )', open(path).read()):
        head = re.match(r'=== set (\S+) \((\d+)\): (\d+) runs of consecutive sessions; (.*)', block)
        if not head:
            continue
        values = {}
        for line in block.splitlines()[2:]:
            m = re.match(r'\s+(.*?)\s+(\d+)\s+(\d+)\s*$', line)
            if m:
                values[m.group(1)] = (int(m.group(2)), int(m.group(3)))
        exact = re.search(r'compared exactly: (\d+) sessions, (\d+) differ', head.group(4))
        out[int(head.group(2))] = (head.group(1), int(head.group(3)), values, exact)
    return out


plain, cached = blocks(sys.argv[1]), blocks(sys.argv[2])
print('| argument set | runs | PodGroup updates off / on | pod updates off / on | PodGroup events off / on | pod events off / on | only for the summary (on), total | … in an unchanged cluster | with the job cache: PodGroup updates off / on | pod updates off / on | only for the summary, total |')
print('|---|---|---|---|---|---|---|---|---|---|---|')
for mask in sorted(plain, key=lambda m: (m & 64, not m & 1, m)):
    name, runs, v, exact = plain[mask]
    cname, cruns, cv, cexact = cached[mask]
    def avg(values, key, n):
        a, b = values.get(key, (0, 0))
        return f'{a / n:.2f} / {b / n:.2f}'
    mark = '' if mask & 1 else ' (ties at random)'
    print(f'| `{name}`{mark} | {runs} | {avg(v, "PodGroup status writes", runs)} | {avg(v, "pod status writes", runs)} | {avg(v, "PodGroup events", runs)} | {avg(v, "pod events", runs)} | '
          f'{v.get("SUMMARY-ONLY PodGroup writes", (0, 0))[1]} | {v.get("SUMMARY-ONLY PodGroup writes in the stable sessions", (0, 0))[1]} | '
          f'{avg(cv, "PodGroup status writes", cruns)} | {avg(cv, "pod status writes", cruns)} | {cv.get("SUMMARY-ONLY PodGroup writes", (0, 0))[1]} |')
