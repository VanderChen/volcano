"""Shared helpers of the P5 regression review analyses (task 015).

A dump file holds one JSON object per session (see regrSessionDump in
zz_p5regr_run_test.go).
"""
import json
import re

OUT = '${WORKSPACE}/.015-p5-regr-scratch/out'

TIE, RANK, FIT, SG, QUEUE, RETRY, REGION = 1, 2, 4, 8, 16, 32, 64

# The summary of a search as the user guide gives its grammar. A tier name has
# no ':', ';' or ','; the parts that follow a summary in a message ("; Node: "
# and, in the lines of the harness, " ; <condition>") do not match a tier.
VERDICT = r'(?:failed verification|skipped by resources|not selected|not evaluated)'
TIER = r'[^:;,]+: \d+ ' + VERDICT + r'(?:, \d+ ' + VERDICT + r')*'
SUMMARY = (r'no placement (?:found|exists), (?:no hyperNode is available|' + TIER + r'(?:; ' + TIER + r')*'
           r'(?:; and \d+ more tiers)?)')
SEARCH = re.compile(r'(?:; )?Search: (' + SUMMARY + r')')
SEARCH_FIRST = re.compile(r'Search: (' + SUMMARY + r')(?:; )?')
ANY_SEARCH = re.compile(r'Search:')


def load(path):
    with open(path) as handle:
        return [json.loads(line) for line in handle]


def strip(text):
    """Takes the part Search: out of a message, with one separator."""
    if text is None:
        return text
    stripped = SEARCH.sub('', text)
    if 'Search:' in stripped:
        stripped = SEARCH_FIRST.sub('', stripped)
    return stripped


def summaries(text):
    return SEARCH.findall(text or '') or [m for m in SEARCH_FIRST.findall(text or '')]


def strip_session(dump):
    """A copy of the dump of a session without the summaries and without what
    only the arm with the record has (its metrics, its log lines, the arm)."""
    out = dict(dump)
    out.pop('arm', None)
    out['jobs'] = {name: dict(job, report=strip(job['report'])) for name, job in dump['jobs'].items()}
    for key in ('podWrites', 'pgWrites', 'events'):
        if dump.get(key):
            out[key] = [strip(line) for line in dump[key]]
    metrics = {k: v for k, v in (dump.get('metrics') or {}).items() if not k.startswith('volcano_hypernode_search_')}
    if metrics:
        out['metrics'] = metrics
    else:
        out.pop('metrics', None)
    kinds = dict(dump.get('logKinds') or {})
    added = sum(kinds.values())
    out.pop('logKinds', None)
    out.pop('logBytes', None)
    if 'logLines' in out:
        out['logLines'] = out['logLines'] - added
    return out


def diff_fields(a, b):
    fields = []
    for key in sorted(set(a) | set(b)):
        if a.get(key) != b.get(key):
            if isinstance(a.get(key), dict) and isinstance(b.get(key), dict):
                for sub in sorted(set(a[key]) | set(b[key])):
                    if a[key].get(sub) != b[key].get(sub):
                        fields.append(f'{key}.{sub}')
            else:
                fields.append(key)
    return fields


HN = re.compile(r'HyperNode: (\d+)/(\d+) hyperNodes available(?: \([^)]*\))?: (.*?)(?:; subJob |; Search:|; Node:|$)')
HN_TIER = re.compile(r'(tier-\d+) (\d+)/(\d+)')
SUM_TIER = re.compile(r'(tier-\d+): ((?:\d+ ' + VERDICT + r'(?:, )?)+)')
COUNT = re.compile(r'(\d+) (' + VERDICT + ')')


def tier_counts(summary):
    """{tier: {verdict: n}} of a summary."""
    tiers = {}
    for tier, counts in SUM_TIER.findall(summary):
        tiers[tier] = {verdict: int(n) for n, verdict in COUNT.findall(counts)}
    return tiers


def hypernode_available(report):
    """{tier: (available, total)} of the leading HyperNode summary of a report, or None."""
    match = HN.search(report)
    if not match:
        return None
    return {tier: (int(a), int(b)) for tier, a, b in HN_TIER.findall(match.group(3))}
