"""Prints, for the hand-made cases, what the job reports without and with the
argument: the message of the PodGroup condition, of the PodGroup event and of
the pods, per argument set. usage: show_cases.py <tag> [session]"""
import sys
import p5lib

tag = sys.argv[1]
session = int(sys.argv[2]) if len(sys.argv) > 2 else 1
off = [d for d in p5lib.load(f'{p5lib.OUT}/sess-p5-off-cases-s1-{tag}.jsonl') if d['session'] == session]
on = [d for d in p5lib.load(f'{p5lib.OUT}/sess-p5-on-cases-s1-{tag}.jsonl') if d['session'] == session]
last = None
for a, b in zip(off, on):
    assert (a['case'], a['mask']) == (b['case'], b['mask'])
    if a['case'] != last:
        print(f"\n===== {a['case']}")
        last = a['case']
        shown = set()
    key = (str(a['jobs']), str(b['jobs']), str(a.get('pgWrites')), str(b.get('pgWrites')), str(a.get('events')), str(b.get('events')))
    if key in shown:
        print(f"--- set {a['keySet']}: as the set above")
        continue
    shown.add(key)
    print(f"--- set {a['keySet']} ({a['mask']}): task attempts off {a['counts'].split()[0]} on {b['counts'].split()[0]}; log kinds on {b.get('logKinds')}")
    for name in sorted(a['jobs']):
        ja, jb = a['jobs'][name], b['jobs'][name]
        print(f"  {name}: off {ja['class']} [{ja['placed']}]  on {jb['class']} [{jb['placed']}]")
        if ja['report'] == jb['report']:
            print(f"    report (same): {ja['report']}")
        else:
            print(f"    report off: {ja['report']}")
            print(f"    report on : {jb['report']}")
            if p5lib.strip(jb['report']) != ja['report']:
                print('    !!! differs beyond the summary')
    for kind in ('pgWrites', 'events', 'podWrites'):
        la = [l for l in (a.get(kind) or []) if 'occupant' not in l and 'anchor' not in l]
        lb = [l for l in (b.get(kind) or []) if 'occupant' not in l and 'anchor' not in l]
        if la == lb:
            for line in la[:3]:
                print(f"    {kind} (same): {line}")
            if len(la) > 3:
                print(f"    {kind} (same): ... {len(la) - 3} more")
        else:
            for x, y in zip(la, lb):
                if x == y:
                    print(f"    {kind} (same): {x}")
                else:
                    print(f"    {kind} off: {x}")
                    print(f"    {kind} on : {y}")
            if len(la) != len(lb):
                print(f"    !!! {kind}: {len(la)} lines off, {len(lb)} on")
