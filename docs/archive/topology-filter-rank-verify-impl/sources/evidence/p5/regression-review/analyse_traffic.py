"""Write traffic over consecutive sessions (P5 regression review, task 015).

Reads pairs of dumps of the same scenarios and argument sets, one without and
one with the argument of the decision record (or two given arms), each with
REGR_SESSIONS consecutive sessions on one scheduler cache, and reports, per
argument set, what the scheduler wrote: PodGroup status updates, pod status
updates, PodGroup events and pod events of the jobs under test.

usage: analyse_traffic.py <file prefix A> <file prefix B> <tag-glob> [--exact]

    A, B: e.g. sess-p5-off, sess-p5-on; the files are
          <OUT>/<prefix>-<family>-s<seed>-<tag>.jsonl for every tag matching.

What is checked beyond the counts:
  - sets with deterministicTieBreakEnable: B is A, session by session, once the
    summary is taken out (placements, reports, writes, events, callbacks);
  - a PodGroup write of B that differs from the last one written for the same
    PodGroup only in the summary ("summary-only write");
  - after the last session in which something changed in the cluster (a pod
    bound, ran, or was deleted): the PodGroup writes of the jobs, and the jobs
    whose summary is not the same in all of these sessions.
"""
import collections
import glob
import os
import re
import sys

import p5lib
from p5lib import TIE

prefix_a, prefix_b, tag_glob = sys.argv[1:4]
files_a = sorted(glob.glob(f'{p5lib.OUT}/{prefix_a}-*-{tag_glob}.jsonl'))
JOB = re.compile(r'^(job\d+)')


def job_of(line, kind):
    """The job a line of a write or an event is about, or None."""
    if kind == 'pg':
        name = line.split(':', 1)[0]
    elif kind == 'pod':
        name = line.split(':', 1)[0]
    else:  # event: "PodGroup/<name> ..." or "Pod/<name> ..."
        name = line.split(' ', 1)[0].split('/', 1)[1]
    match = JOB.match(name)
    return match.group(1) if match else None


def group(dumps):
    runs = collections.OrderedDict()
    for d in dumps:
        runs.setdefault((d['scenario'], d['mask']), []).append(d)
    return runs


class Totals:
    def __init__(self):
        self.c = collections.Counter()

    def add(self, key, n=1):
        self.c[key] += n


per_mask = collections.defaultdict(lambda: {'A': Totals(), 'B': Totals(), 'x': Totals()})
examples = collections.defaultdict(list)
names = {}
by_session = collections.Counter()
exact = collections.Counter()


def note(kind, text, limit=5):
    if len(examples[kind]) < limit:
        examples[kind].append(text)


def count_writes(run, totals, stable_from):
    for d in run:
        for kind, key in (('pg', 'pgWrites'), ('pod', 'podWrites'), ('event', 'events')):
            for line in d.get(key) or []:
                job = job_of(line, kind)
                if job is None:
                    continue
                if kind == 'event':
                    which = 'PodGroup events' if line.startswith('PodGroup/') else 'pod events'
                else:
                    which = {'pg': 'PodGroup status writes', 'pod': 'pod status writes'}[kind]
                totals.add(which)
                if d['session'] >= stable_from:
                    totals.add(which + ' (stable)')
        if d['session'] >= stable_from:
            totals.add('sessions (stable)')
        totals.add('sessions')


def last_change(run):
    """The last session in which the cluster changed: a pod was bound or
    began to run, or a pod was deleted. The sessions after it see the same
    cluster."""
    last = 0
    for d in run:
        bound = any(job['class'] == 'bound' for job in d['jobs'].values())
        if bound or d.get('ran') or d.get('deleted'):
            last = d['session']
            if d.get('deleted'):
                last = d['session']
    return last


for path_a in files_a:
    path_b = path_a.replace(prefix_a, prefix_b, 1)
    if not os.path.exists(path_b):
        print(f'missing {path_b}')
        continue
    label = os.path.basename(path_a)[len(prefix_a) + 1:-6]
    runs_a, runs_b = group(p5lib.load(path_a)), group(p5lib.load(path_b))
    assert list(runs_a) == list(runs_b), label
    for key in runs_a:
        run_a, run_b = runs_a[key], runs_b[key]
        mask = key[1]
        names[mask] = run_a[0]['keySet']
        t = per_mask[mask]
        t['x'].add('runs')
        # The cluster is the same for a session from the session after the
        # last change in both arms on.
        stable_from = max(last_change(run_a), last_change(run_b)) + 2
        count_writes(run_a, t['A'], stable_from)
        count_writes(run_b, t['B'], stable_from)
        if mask & TIE:
            for arm, run in (('A', run_a), ('B', run_b)):
                for d in run:
                    exact[(arm, 'PodGroup status writes')] += sum(1 for l in d.get('pgWrites') or [] if job_of(l, 'pg'))
                    exact[(arm, 'pod status writes')] += sum(1 for l in d.get('podWrites') or [] if job_of(l, 'pod'))
                    exact[(arm, 'PodGroup events')] += sum(1 for l in d.get('events') or [] if l.startswith('PodGroup/') and job_of(l, 'event'))
                    exact[(arm, 'pod events')] += sum(1 for l in d.get('events') or [] if l.startswith('Pod/') and job_of(l, 'event'))
                    exact[(arm, 'sessions')] += 1
        ident = f'{label} scenario {key[0]} set {run_a[0]["keySet"]} ({mask})'
        # exact comparison where ties are broken deterministically
        if mask & TIE:
            for a, b in zip(run_a, run_b):
                t['x'].add('sessions compared exactly')
                sa, sb = p5lib.strip_session(a), p5lib.strip_session(b)
                if sa != sb:
                    t['x'].add('SESSIONS THAT DIFFER beyond the summary')
                    note('differs beyond the summary', f'{ident} session {a["session"]}: {p5lib.diff_fields(sa, sb)}')
        for arm, run in (('A', run_a), ('B', run_b)):
            last_written = {}
            summaries = collections.defaultdict(list)   # job -> [(session, summary, stripped report)]
            for d in run:
                for line in d.get('pgWrites') or []:
                    job = job_of(line, 'pg')
                    if job is None:
                        continue
                    if job in last_written and p5lib.strip(last_written[job]) == p5lib.strip(line):
                        t[arm].add('SUMMARY-ONLY PodGroup writes')
                        if d['session'] >= stable_from:
                            t[arm].add('SUMMARY-ONLY PodGroup writes in the stable sessions')
                        by_session[d['session']] += 1
                        note(f'summary-only write ({arm})', f'{ident} session {d["session"]} {job}:\n        was {last_written[job][-260:]}\n        now {line[-260:]}')
                    last_written[job] = line
                for line in (d.get('podWrites') or []):
                    if 'Search:' in line:
                        t[arm].add('SUMMARY IN A POD STATUS')
                for line in (d.get('events') or []):
                    if line.startswith('Pod/') and 'Search:' in line:
                        t[arm].add('SUMMARY IN A POD EVENT')
                for name, job in d['jobs'].items():
                    found = p5lib.summaries(job['report'])
                    if 'Search:' in job['report'] and len(found) != 1:
                        t[arm].add('SUMMARY OUTSIDE THE GRAMMAR')
                    summaries[name].append((d['session'], found[0] if found else '', p5lib.strip(job['report']), job['class'], job.get('skip', '')))
            for name, seq in summaries.items():
                stable = [item for item in seq if item[0] >= stable_from]
                if len(stable) < 2:
                    continue
                t[arm].add('jobs seen in the stable sessions')
                if any(item[1] for item in stable):
                    t[arm].add('jobs with a summary in the stable sessions')
                distinct = {item[1] for item in stable}
                distinct_rest = {item[2] for item in stable}
                if len(distinct) > 1:
                    t[arm].add('jobs whose summary changes in the stable sessions')
                    if len(distinct_rest) == 1:
                        t[arm].add('JOBS WHOSE SUMMARY CHANGES WHILE THE REST OF THE MESSAGE DOES NOT')
                        note(f'summary changes alone ({arm})', f'{ident} {name}: ' + ' | '.join(f'{s}:{summ or "-"}' for s, summ, *_ in stable[:8]))
                    else:
                        note(f'summary changes with the message ({arm})', f'{ident} {name}: ' + ' | '.join(f'{s}:[{c}{"/" + k if k else ""}] {summ or "-"}' for s, summ, _, c, k in stable[:8]), limit=4)
                if len(distinct_rest) > 1:
                    t[arm].add('jobs whose message without the summary changes in the stable sessions')

print(f'{prefix_a} (A) against {prefix_b} (B), tags {tag_glob}: {len(files_a)} file pairs')
rows = ['PodGroup status writes', 'pod status writes', 'PodGroup events', 'pod events', 'sessions',
        'PodGroup status writes (stable)', 'pod status writes (stable)', 'PodGroup events (stable)', 'pod events (stable)', 'sessions (stable)',
        'jobs seen in the stable sessions', 'jobs with a summary in the stable sessions',
        'jobs whose message without the summary changes in the stable sessions', 'jobs whose summary changes in the stable sessions',
        'JOBS WHOSE SUMMARY CHANGES WHILE THE REST OF THE MESSAGE DOES NOT', 'SUMMARY-ONLY PodGroup writes',
        'SUMMARY-ONLY PodGroup writes in the stable sessions',
        'SUMMARY IN A POD STATUS', 'SUMMARY IN A POD EVENT', 'SUMMARY OUTSIDE THE GRAMMAR']
grand = {'A': collections.Counter(), 'B': collections.Counter(), 'x': collections.Counter()}
for mask in sorted(per_mask):
    t = per_mask[mask]
    print(f'\n=== set {names[mask]} ({mask}): {t["x"].c["runs"]} runs of consecutive sessions'
          + (f'; compared exactly: {t["x"].c["sessions compared exactly"]} sessions, {t["x"].c["SESSIONS THAT DIFFER beyond the summary"]} differ' if mask & TIE else '; ties at random: counts only'))
    print(f'    {"":72} {"A":>9} {"B":>9}')
    for row in rows:
        a, b = t['A'].c[row], t['B'].c[row]
        if a or b or not row.isupper():
            print(f'    {row:72} {a:9d} {b:9d}')
    for arm in ('A', 'B', 'x'):
        grand[arm].update(t[arm].c)
print(f'\n=== all sets: {grand["x"]["runs"]} runs; compared exactly {grand["x"]["sessions compared exactly"]} sessions, {grand["x"]["SESSIONS THAT DIFFER beyond the summary"]} differ beyond the summary')
print(f'    {"":72} {"A":>9} {"B":>9}')
for row in rows:
    print(f'    {row:72} {grand["A"][row]:9d} {grand["B"][row]:9d}')
print('\n=== the sets with deterministicTieBreakEnable only (the two arms see the same ties)')
for row in ('PodGroup status writes', 'pod status writes', 'PodGroup events', 'pod events', 'sessions'):
    print(f'    {row:72} {exact[("A", row)]:9d} {exact[("B", row)]:9d}')
print(f'\n=== summary-only PodGroup writes by session: {dict(sorted(by_session.items()))}')
for kind in sorted(examples):
    print(f'--- {kind}')
    for text in examples[kind]:
        print(f'    {text}')
