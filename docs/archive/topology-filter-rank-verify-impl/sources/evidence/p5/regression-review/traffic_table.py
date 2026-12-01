"""Markdown table of the write traffic from the outputs of analyse_traffic.py.
usage: traffic_table.py <analysis file> [<analysis file> ...]"""
import re
import sys

ROWS = ['PodGroup status writes', 'PodGroup status writes (stable)', 'pod status writes', 'PodGroup events', 'pod events']


def blocks(path):
    text = open(path).read()
    for block in re.split(r'\n(?==== )', text):
        head = re.match(r'=== set (\S+) \((\d+)\): (\d+) runs of consecutive sessions; (.*)', block)
        if not head:
            continue
        values = {}
        for line in block.splitlines()[2:]:
            m = re.match(r'\s+(.*?)\s+(\d+)\s+(\d+)\s*$', line)
            if m:
                values[m.group(1)] = (int(m.group(2)), int(m.group(3)))
        exact = re.search(r'compared exactly: (\d+) sessions, (\d+) differ', head.group(4))
        yield head.group(1), int(head.group(2)), int(head.group(3)), values, exact


print('| run | argument set | runs x 20 sessions | PodGroup updates off / on | of them in sessions that see an unchanged cluster off / on | pod updates off / on | PodGroup events off / on | pod events off / on | summary-only PodGroup updates (on) | of them in an unchanged cluster | sessions that differ beyond the summary |')
print('|---|---|---|---|---|---|---|---|---|---|---|')
for spec in sys.argv[1:]:
    label, path = spec.split('=', 1)
    for name, mask, runs, values, exact in blocks(path):
        cells = [f'{values.get(row, (0, 0))[0]} / {values.get(row, (0, 0))[1]}' for row in ROWS]
        only = values.get('SUMMARY-ONLY PodGroup writes', (0, 0))[1]
        stable = values.get('SUMMARY-ONLY PodGroup writes in the stable sessions', (0, 0))[1]
        differ = f'{exact.group(2)} of {exact.group(1)}' if exact else 'ties at random'
        print(f'| {label} | `{name}` | {runs} | ' + ' | '.join(cells) + f' | {only} | {stable} | {differ} |')
