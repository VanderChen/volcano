"""PodGroup and pod status writes of the jobs by session, tie-break sets only.
usage: per_session.py <tag glob> (files sess-p5-{off,on}-*-<tag glob>.jsonl)"""
import collections
import glob
import re
import sys
import p5lib

JOB = re.compile(r'^(job\d+)')
for arm in ('off', 'on'):
    pg, pod, runs = collections.Counter(), collections.Counter(), set()
    pending = collections.Counter()
    for path in sorted(glob.glob(f'{p5lib.OUT}/sess-p5-{arm}-*-{sys.argv[1]}.jsonl')):
        for d in p5lib.load(path):
            if not d['mask'] & 1:
                continue
            runs.add((path, d['scenario'], d['mask']))
            pg[d['session']] += sum(1 for l in d.get('pgWrites') or [] if JOB.match(l))
            pod[d['session']] += sum(1 for l in d.get('podWrites') or [] if JOB.match(l))
            pending[d['session']] += sum(1 for j in d['jobs'].values() if j['class'] == 'nothing' and 'pod group is not ready' in j['report'])
    n = max(pg) if pg else 0
    print(f'{arm:3} {len(runs)} runs; sessions 1..{n}')
    print('    PodGroup updates:', ' '.join(f'{pg[s]:4d}' for s in range(1, n + 1)), ' total', sum(pg.values()))
    print('    pod updates     :', ' '.join(f'{pod[s]:4d}' for s in range(1, n + 1)), ' total', sum(pod.values()))
    print('    unplaced jobs   :', ' '.join(f'{pending[s]:4d}' for s in range(1, n + 1)))
