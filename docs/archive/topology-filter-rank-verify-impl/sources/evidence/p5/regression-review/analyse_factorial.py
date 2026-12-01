"""Single-session differential of the P5 regression review (task 015).

For every family, seed and tag given on the command line it reads the three
dumps of the same scenarios and argument sets:

    sess-base-off-<family>-s<seed>-<tag>.jsonl   e39182339, without the argument
    sess-p5-off-<family>-s<seed>-<tag>.jsonl     9b972fccd, without the argument
    sess-p5-on-<family>-s<seed>-<tag>.jsonl      9b972fccd, with the argument

and reports

  a. off path: base against p5 without the argument, byte by byte in the sets
     with deterministicTieBreakEnable (the others are not reproducible);
  b. the argument without hyperNodeRankVerifyEnable: nothing but the warning;
  c. the argument with hyperNodeRankVerifyEnable and the tie-break: the same
     session once the summary is taken out of what the job and its PodGroup
     report; no summary in what a pod reports; grammar; counts against the
     HyperNode summary; metrics against the log lines;
  d. the sets without the tie-break: totals only.

usage: analyse_factorial.py <tag> <family:seed> [<family:seed> ...]
"""
import collections
import re
import sys

import p5lib
from p5lib import TIE, RANK

tag = sys.argv[1]
pairs = [p.split(':') for p in sys.argv[2:]]

tot = collections.Counter()
examples = collections.defaultdict(list)


def note(kind, text, limit=6):
    tot[kind] += 1
    if len(examples[kind]) < limit:
        examples[kind].append(text)


seed_now = None


def ident(d):
    return f"{d['family']} seed {seed_now} scenario {d['scenario']} set {d['keySet']} ({d['mask']})"


classes = {arm: collections.Counter() for arm in ('base-off', 'p5-off', 'p5-on')}
attempts = {arm: collections.Counter() for arm in ('base-off', 'p5-off', 'p5-on')}
kinds_total = collections.Counter()
summary_kinds = collections.Counter()
exists_jobs = []  # (family, seed, scenario, mask, job)
placed_jobs = collections.defaultdict(set)  # (family, seed, scenario, job) -> set of (tree-arm, mask, others)

for family, seed in pairs:
    seed_now = seed
    files = {}
    for tree, arm in (('base', 'off'), ('p5', 'off'), ('p5', 'on')):
        files[f'{tree}-{arm}'] = p5lib.load(f'{p5lib.OUT}/sess-{tree}-{arm}-{family}-s{seed}-{tag}.jsonl')
    n = len(files['base-off'])
    assert n == len(files['p5-off']) == len(files['p5-on']), (family, seed, n)
    for base, off, on in zip(files['base-off'], files['p5-off'], files['p5-on']):
        assert (base['scenario'], base['mask']) == (off['scenario'], off['mask']) == (on['scenario'], on['mask'])
        mask = base['mask']
        tie, rank = bool(mask & TIE), bool(mask & RANK)
        tot['sessions per arm'] += 1
        for name, dump in (('base-off', base), ('p5-off', off), ('p5-on', on)):
            for job in dump['jobs'].values():
                classes[name][(tie, rank, job['class'])] += 1
            m = re.search(r'taskAttempts:(\d+)', dump['counts'])
            attempts[name][(tie, rank)] += int(m.group(1))
            if dump['violations']:
                note(f'violations in {name}', f"{ident(dump)}: {dump['violations'][:2]}")
            for jobname, job in dump['jobs'].items():
                others = tuple(sorted((o, j['placed']) for o, j in dump['jobs'].items() if o != jobname))
                if job['class'] != 'nothing':
                    placed_jobs[(family, seed, dump['scenario'], jobname)].add((name, mask, others))

        # a. off path
        if tie:
            tot['a. off path, tie-break sets: sessions compared'] += 1
            # The line of the search options has one key more on p5: its
            # bytes differ, nothing else may.
            fields = [f for f in p5lib.diff_fields(base, off) if f != 'logBytes']
            if fields:
                note('a. OFF PATH DIFFERS (base vs p5 without the argument)', f'{ident(base)}: {fields}')
            if base.get('logBytes') != off.get('logBytes'):
                tot['a. off path: sessions whose log differs in bytes (the key hyperNodeDecisionRecord=false)'] += 1
        else:
            tot['a. off path, sets without tie-break: sessions (not comparable)'] += 1
        # nothing of the record without the argument
        text = str(off['jobs']) + str(off.get('podWrites')) + str(off.get('pgWrites')) + str(off.get('events'))
        if 'Search:' in text:
            note('a. SUMMARY WITHOUT THE ARGUMENT', ident(off))
        if any(k.startswith('volcano_hypernode_search_') for k in (off.get('metrics') or {})):
            note('a. RECORD METRICS WITHOUT THE ARGUMENT', ident(off))
        if off.get('logKinds'):
            note('a. RECORD LOG LINES WITHOUT THE ARGUMENT', f"{ident(off)}: {off['logKinds']}")

        kinds = on.get('logKinds') or {}
        for kind, count in kinds.items():
            kinds_total[(rank, kind)] += count
        metrics = on.get('metrics') or {}
        search_metrics = {k: v for k, v in metrics.items() if k.startswith('volcano_hypernode_search_')}
        on_text = str(on['jobs']) + str(on.get('podWrites')) + str(on.get('pgWrites')) + str(on.get('events'))

        if not rank:
            # b. the argument alone
            tot['b. argument without rankVerify: sessions'] += 1
            if 'Search:' in on_text:
                note('b. SUMMARY ALTHOUGH THE ARGUMENT IS IGNORED', ident(on))
            if search_metrics:
                note('b. RECORD METRICS ALTHOUGH THE ARGUMENT IS IGNORED', ident(on))
            # klog writes a warning to two outputs, which are one in the harness.
            if kinds.get('ignored', 0) != 2 or len(kinds) != 1:
                note('b. warning not logged exactly once', f'{ident(on)}: {kinds}')
            if tie:
                tot['b. tie-break sets compared'] += 1
                a, b = p5lib.strip_session(off), p5lib.strip_session(on)
                if a != b:
                    note('b. IGNORED ARGUMENT CHANGES THE SESSION', f'{ident(on)}: {p5lib.diff_fields(a, b)}')
            continue

        # c./d. the argument in effect
        tot['c. argument with rankVerify: sessions'] += 1
        if kinds.get('ignored') or kinds.get('inconsistent'):
            note('c. WARNING OR INCONSISTENT RECORD', f'{ident(on)}: {kinds}')
        for line in (on.get('podWrites') or []):
            if 'Search:' in line:
                note('c. SUMMARY IN A POD STATUS', f'{ident(on)}: {line[:200]}')
        for line in (on.get('events') or []):
            if line.startswith('Pod/') and 'Search:' in line:
                note('c. SUMMARY IN A POD EVENT', f'{ident(on)}: {line[:200]}')
        for name, job in on['jobs'].items():
            report = job['report']
            found = p5lib.summaries(report)
            if 'Search:' in report and len(found) != 1:
                note('c. SUMMARY DOES NOT MATCH THE GRAMMAR', f'{ident(on)} {name}: {report[:300]}')
                continue
            if not found:
                continue
            summary = found[0]
            tot['c. summaries'] += 1
            kind = 'no hyperNode is available' if 'no hyperNode' in summary else summary.split(',')[0]
            summary_kinds[(kind, job['class'])] += 1
            if len(summary) > 512:
                note('c. SUMMARY LONGER THAN 512 BYTES', f'{ident(on)} {name}')
            if job['class'] != 'nothing' and 'pod group is ready' not in report:
                note('c. SUMMARY OF A JOB THAT IS PLACED AND NOT READY', f'{ident(on)} {name} {job["class"]}: {report[:260]}')
            if kind == 'no placement exists' or kind == 'no hyperNode is available':
                exists_jobs.append((family, seed, on['scenario'], mask, name, job['class'], summary))
            # counts against the HyperNode summary of the same report
            available = p5lib.hypernode_available(report)
            tiers = p5lib.tier_counts(summary)
            if available is None:
                note('c. no HyperNode summary to compare the counts with', f'{ident(on)} {name}: {report[:200]}')
            elif 'no hyperNode' in summary:
                tot['c. counts compared with the HyperNode summary'] += 1
                if any(a for a, _ in available.values()):
                    note('c. "no hyperNode is available" BUT THE HYPERNODE SUMMARY HAS SOME', f'{ident(on)} {name}: {report[:300]}')
            else:
                tot['c. counts compared with the HyperNode summary'] += 1
                for tier, (avail, _total) in available.items():
                    counted = sum(tiers.get(tier, {}).values())
                    if counted != avail:
                        note('c. COUNTS OF A TIER DIFFER FROM THE HYPERNODE SUMMARY', f'{ident(on)} {name}: {tier} {counted} != {avail}: {report[:330]}')
                        break
                for tier in tiers:
                    if tier not in available:
                        note('c. TIER OF THE SUMMARY NOT IN THE HYPERNODE SUMMARY', f'{ident(on)} {name}: {tier}: {report[:330]}')
        # metrics: internal consistency and against the log
        def metric(name, **labels):
            total = 0
            for series, value in search_metrics.items():
                if series.startswith('volcano_hypernode_search_' + name) and all(f'{k}={v}' in series for k, v in labels.items()):
                    if name.endswith('_total') or series.endswith('_count'):
                        total += value
            return total
        for unit in ('job', 'subjob'):
            decisions = metric('decisions_total', unit=unit)
            for histogram in ('candidates{', 'trials{', 'candidates_left_out{'):
                if metric(histogram, unit=unit) != decisions:
                    note('c. METRICS: histogram count differs from decisions', f'{ident(on)} {unit} {histogram}')
            if metric('winner_rank{', unit=unit) > metric('decisions_total', unit=unit, result='placed'):
                note('c. METRICS: more winner ranks than placed', f'{ident(on)} {unit}')
        if kinds.get('selected', 0) != metric('decisions_total', unit='job', result='placed'):
            note('c. METRICS: placed job searches differ from the log lines', f"{ident(on)}: {kinds.get('selected', 0)} lines")
        if kinds.get('notFound') or kinds.get('jobTable') or kinds.get('subJobTable'):
            note('c. V(4) LINES AT VERBOSITY 3', f'{ident(on)}: {kinds}')
        for series in search_metrics:
            if 'job=' in series.replace('unit=job', '') or 'name' in series:
                note('c. METRIC LABEL NAMES A JOB', series)
        if tie:
            tot['c. tie-break sets compared'] += 1
            a, b = p5lib.strip_session(off), p5lib.strip_session(on)
            if a != b:
                note('c. THE RECORD CHANGES THE SESSION (after the summary is taken out)', f'{ident(on)}: {p5lib.diff_fields(a, b)}')
            # the summary is where it belongs: PodGroup condition and event of the job
            for name, job in on['jobs'].items():
                found = p5lib.summaries(job['report'])
                in_pg = [line for line in (on.get('pgWrites') or []) if line.startswith(name + ':') and 'Search:' in line]
                in_event = [line for line in (on.get('events') or []) if line.startswith(f'PodGroup/{name} ') and 'Search:' in line]
                ready = 'pod group is ready' in job['report']
                if found and job['class'] == 'nothing' and ready:
                    # A job that was ready before the session (its PodGroup is
                    # Running) and has pods left that find no HyperNode: no
                    # condition and no event of the PodGroup tells it, with or
                    # without the argument.
                    tot['c. ready jobs searched for pods left, nothing placed: summary set'] += 1
                    if in_pg or in_event:
                        tot['c. ... of which written to the PodGroup or its event'] += 1
                elif found and job['class'] == 'nothing':
                    tot['c. unplaced jobs with a summary'] += 1
                    if len(in_pg) != 1 or len(in_event) != 1:
                        note('c. unplaced job: summary not once in the PodGroup write and once in its event', f'{ident(on)} {name}: {len(in_pg)} {len(in_event)}')
                elif found:
                    tot['c. placed (ready) jobs with a summary of a second search'] += 1
                    if in_pg:
                        note('c. READY JOB: SUMMARY IN THE PODGROUP STATUS', f'{ident(on)} {name}')
                    tot[f'c. ... of which in the PodGroup event: {len(in_event)}'] += 1
                elif in_pg or in_event:
                    note('c. SUMMARY WRITTEN FOR A JOB THAT REPORTS NONE', f'{ident(on)} {name}')

print(f'tag {tag}, {len(pairs)} family/seed pairs: {" ".join(":".join(p) for p in pairs)}')
for key in sorted(tot):
    print(f'{tot[key]:8d}  {key}')
for key in sorted(examples):
    if key.upper() == key or any(c.isupper() for c in key[3:8]):
        pass
    print(f'--- {key}')
    for text in examples[key]:
        print(f'    {text}')
print('--- jobs by class (tie-break, rankVerify, class): base-off / p5-off / p5-on')
for key in sorted(set(classes['base-off']) | set(classes['p5-off']) | set(classes['p5-on'])):
    print(f'    tie={key[0]!s:5} rank={key[1]!s:5} {key[2]:8}: {classes["base-off"][key]:7d} {classes["p5-off"][key]:7d} {classes["p5-on"][key]:7d}')
print('--- task attempts (tie-break, rankVerify): base-off / p5-off / p5-on')
for key in sorted(attempts['base-off']):
    print(f'    tie={key[0]!s:5} rank={key[1]!s:5}: {attempts["base-off"][key]:9d} {attempts["p5-off"][key]:9d} {attempts["p5-on"][key]:9d}')
print('--- log lines the argument adds at verbosity 3 (rankVerify, kind)')
for key in sorted(kinds_total):
    print(f'    rank={key[0]!s:5} {key[1]:12}: {kinds_total[key]}')
print('--- summaries by kind and class of the job')
for key in sorted(summary_kinds):
    print(f'    {key[0]:28} {key[1]:8}: {summary_kinds[key]}')

# Truth, cross-arm: a job that reports "no placement exists" in one set and is
# placed in another set of the same scenario in which the other jobs are
# placed the same way (so that it was searched in the same cluster state).
print('--- "no placement exists" against the other argument sets and trees')
false_claims = 0
checked = 0
seen = set()
by_dump = {}
for family, seed, scenario, mask, name, klass, summary in exists_jobs:
    checked += 1
    key = (family, seed, scenario, name)
    if key not in placed_jobs:
        continue
    by_dump.setdefault((family, seed), None)
print(f'    jobs that report it: {checked}')
# others of the claiming session
claims = collections.defaultdict(list)
for family, seed in pairs:
    for d in p5lib.load(f'{p5lib.OUT}/sess-p5-on-{family}-s{seed}-{tag}.jsonl'):
        for name, job in d['jobs'].items():
            found = p5lib.summaries(job['report'])
            if found and 'exists' in found[0]:
                others = tuple(sorted((o, j['placed']) for o, j in d['jobs'].items() if o != name))
                claims[(family, seed, d['scenario'], name)].append((d['mask'], others, job['class'], found[0]))
for key, items in sorted(claims.items()):
    for mask, others, klass, summary in items:
        if klass != 'nothing':
            continue  # the summary is that of the pods left of a ready job
        for arm, other_mask, other_others in placed_jobs.get(key, ()):
            if other_others == others:
                false_claims += 1
                if false_claims <= 12:
                    print(f'    CONTRADICTED: {key} set {mask} says "{summary}", placed in {arm} set {other_mask} with the other jobs placed the same')
                break
print(f'    contradicted by a placement in another set or tree with the other jobs placed the same: {false_claims}')
