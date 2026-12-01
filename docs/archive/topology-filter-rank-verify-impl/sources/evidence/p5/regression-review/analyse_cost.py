"""Cost counts of the P5 regression review: prints, per construction, argument set and verbosity, the steady-state
session (the least of sessions 2 to 5) of base-off, p5-off and p5-on."""
import glob
import re
import p5lib

rows = []
for path in sorted(glob.glob(f'{p5lib.OUT}/sess-p5-on-cost-s1-cost-*.jsonl')):
    tag = re.search(r'cost-s1-(cost-.*)\.jsonl', path).group(1)
    kind, jobs, v = re.match(r'cost-(\w+)-j(\d+)-v(\d+)', tag).groups()
    arms = {}
    for name in ('base-off', 'p5-off', 'p5-on'):
        dumps = p5lib.load(path.replace('sess-p5-on', 'sess-' + name))
        for mask in (3, 7):
            steady = [d for d in dumps if d['mask'] == mask and d['session'] >= 2]
            arms[(name, mask)] = {
                'attempts': min(int(re.search(r'taskAttempts:(\d+)', d['counts']).group(1)) for d in steady),
                'mallocs': min(d.get('mallocs', 0) for d in steady),
                'bytes': min(d.get('bytes', 0) for d in steady),
                'heap': sorted(d.get('heapKept', 0) for d in steady)[len(steady) // 2],
                'lines': min(d.get('logLines', 0) for d in steady),
                'logBytes': min(d.get('logBytes', 0) for d in steady),
                'kinds': steady[-1].get('logKinds') or {},
                'summary': sorted({s for d in steady for j in d['jobs'].values() for s in p5lib.summaries(j['report'])}),
                'classes': sorted({j['class'] for j in steady[-1]['jobs'].values()}),
            }
    rows.append((kind, int(jobs), int(v), arms))

print('least of sessions 2-5; heap kept = median of what a session leaves (bytes); set 3 = tie+rank, 7 = tie+rank+fit')
print(f'{"kind":7} {"jobs":>4} {"v":>1} {"set":>3} | {"task attempts":>20} | {"heap objects allocated":>32} | {"bytes allocated":>35} | {"log lines":>23} | {"log bytes":>29} | lines added (on)')
for kind, jobs, v, arms in sorted(rows):
    for mask in (3, 7):
        b, o, n = arms[('base-off', mask)], arms[('p5-off', mask)], arms[('p5-on', mask)]
        def three(key):
            return f'{b[key]:>9} {o[key]:>9} {n[key]:>9}'
        ratio = lambda key: f'{(n[key] / o[key] if o[key] else 0):5.3f}'
        print(f'{kind:7} {jobs:4d} {v:1d} {mask:3d} | {b["attempts"]:6d} {o["attempts"]:6d} {n["attempts"]:6d} | {three("mallocs")} x{ratio("mallocs")} | {three("bytes")} x{ratio("bytes")} | '
              f'{b["lines"]:7d} {o["lines"]:7d} {n["lines"]:7d} | {b["logBytes"]:9d} {o["logBytes"]:9d} {n["logBytes"]:9d} | {n["kinds"]}')
print()
print('heap a session leaves behind after it is closed and collected (median of sessions 2-5, bytes): base-off / p5-off / p5-on; summary of the pending jobs')
for kind, jobs, v, arms in sorted(rows):
    for mask in (3, 7):
        b, o, n = arms[('base-off', mask)], arms[('p5-off', mask)], arms[('p5-on', mask)]
        print(f'{kind:7} {jobs:4d} v{v} set {mask}: {b["heap"]:>9} {o["heap"]:>9} {n["heap"]:>9}   {n["classes"]} {n["summary"]}')
