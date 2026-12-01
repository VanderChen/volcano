"""Rollout and recovery (P5 regression review): PodGroup status writes per session when the argument is switched
after session 8, and when the scheduler is restarted before session 9, against the runs that never switch.
Family/seed/skips as run-traffic.sh switch (G1, seed 21, skips 0 6 12). Sets with deterministicTieBreakEnable only."""
import collections
import glob
import re
import p5lib
from p5lib import TIE

JOB = re.compile(r'^(job\d+):')


def per_session(prefix, tag, cache):
    writes = collections.Counter()
    pods = collections.Counter()
    stale = 0
    with_summary_at_8 = 0
    runs = 0
    files = sorted(glob.glob(f'{p5lib.OUT}/{prefix}-*-s21-{tag}-G1-c{cache}-k*.jsonl'))
    files = [f for f in files if re.search(r'-k(0|6|12)\.jsonl$', f)]
    for path in files:
        last = {}
        key_now = None
        for d in p5lib.load(path):
            if not d['mask'] & TIE:
                continue
            key = (d['scenario'], d['mask'])
            if key != key_now:
                stale += sum(1 for line in last.values() if 'Search:' in line)
                last = {}
                key_now = key
                runs += 1
            for line in d.get('pgWrites') or []:
                m = JOB.match(line)
                if m:
                    writes[d['session']] += 1
                    last[m.group(1)] = line
            pods[d['session']] += sum(1 for line in d.get('podWrites') or [] if line.startswith('job'))
            if d['session'] == 8:
                with_summary_at_8 += sum(1 for line in last.values() if 'Unschedulable=True' in line.split(' ; ')[0] and 'Search:' in line.split(' ; ')[0])
        stale += sum(1 for line in last.values() if 'Search:' in line)
    return writes, pods, stale, with_summary_at_8, runs, len(files)


for cache in (0, 1):
    print(f'\n=== unschedulable job cache {"on" if cache else "off"}: PodGroup status writes of the jobs by session (tie-break sets of G1, seed 21, 18 scenarios per family)')
    print(f'{"run":44} {"runs":>5} ' + ' '.join(f'{s:>4}' for s in range(1, 21)) + '  | PodGroups whose last written status still holds "Search:" after session 20')
    for label, prefix, tag in (
            ('never the argument', 'sess-p5-off', 'tr'),
            ('always the argument', 'sess-p5-on', 'tr'),
            ('argument on, off after session 8', 'sess-p5-on', 'tronoff'),
            ('argument off, on after session 8', 'sess-p5-off', 'troffon'),
            ('never, restart before session 9', 'sess-p5-off', 'trrestart'),
            ('always, restart before session 9', 'sess-p5-on', 'trrestart')):
        writes, pods, stale, at8, runs, files = per_session(prefix, tag, cache)
        if not files:
            print(f'{label:44} (no files)')
            continue
        print(f'{label:44} {runs:5d} ' + ' '.join(f'{writes[s]:4d}' for s in range(1, 21)) + f'  | {stale}   (written Unschedulable conditions with a summary at session 8: {at8})')
    print('pod status writes of the jobs by session')
    for label, prefix, tag in (
            ('never the argument', 'sess-p5-off', 'tr'),
            ('always the argument', 'sess-p5-on', 'tr'),
            ('argument on, off after session 8', 'sess-p5-on', 'tronoff'),
            ('argument off, on after session 8', 'sess-p5-off', 'troffon'),
            ('never, restart before session 9', 'sess-p5-off', 'trrestart'),
            ('always, restart before session 9', 'sess-p5-on', 'trrestart')):
        writes, pods, stale, at8, runs, files = per_session(prefix, tag, cache)
        if files:
            print(f'{label:44} {runs:5d} ' + ' '.join(f'{pods[s]:4d}' for s in range(1, 21)))
