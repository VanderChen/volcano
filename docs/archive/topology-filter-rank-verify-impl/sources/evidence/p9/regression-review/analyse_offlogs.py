#!/usr/bin/env python3
"""What the allocate action logs without the argument: P9b against 1a520955f (TestP9RegrOffLogs, run-extra.sh).

usage: analyse_offlogs.py <out dir>
-v=3: per session, checksum of the sorted lines without their klog headers. -v=4: the lines themselves, for the
family sub (offlogtext-*), because lines of the order functions differ between two runs of one tree.
"""
import collections
import json
import re
import sys

OUT = sys.argv[1]


def load(name):
    return [json.loads(line) for line in open(f"{OUT}/{name}.jsonl")]


for v in (3, 4):
    for family in ("sub", "queue", "anti", "kinds"):
        a, b, c = load(f"offlogs-base-v{v}-{family}"), load(f"offlogs-base-again-v{v}-{family}"), load(f"offlogs-p9b-v{v}-{family}")
        print(f"-v={v} {family}: {len(a)} sessions, {sum(x['lines'] for x in a)} lines; 1a520955f twice: {sum(x['sha'] == y['sha'] for x, y in zip(a, b))} sessions with the same checksum; "
              f"1a520955f against P9b: {sum(x['sha'] == y['sha'] for x, y in zip(a, c))} with the same checksum, {sum(x['lines'] == y['lines'] for x, y in zip(a, c))} with the same number of lines; "
              f"lines 'Search options ... changed' of P9b from which ' subJobOrderRetry=false' was taken: {sum(y['optionKeys'] for y in c)}")

# Lines whose number or text differs between two runs of the same tree: the traces of the order functions (their
# number follows the comparisons of the priority queues), the readiness traces they cause, and the session UID.
unstable = re.compile(r"OrderFn:|TaskOrder:|SubJob not ready, reason|SubJob not pipelined, reason|is ready: (true|false)|HyperNode tiers in session")
a, b, c = load("offlogtext-base-v4-sub"), load("offlogtext-base-again-v4-sub"), load("offlogtext-p9b-v4-sub")
for name, (x, y) in {"1a520955f twice": (a, b), "1a520955f against P9b": (a, c)}.items():
    differ, kept, left_out = 0, 0, 0
    templates = collections.Counter()
    for sx, sy in zip(x, y):
        tx = [line for line in sx["text"] if not unstable.search(line)]
        ty = [line for line in sy["text"] if not unstable.search(line)]
        kept += len(tx)
        left_out += len(sx["text"]) - len(tx)
        d = (collections.Counter(tx) - collections.Counter(ty)) + (collections.Counter(ty) - collections.Counter(tx))
        differ += bool(d)
        for line, n in d.items():
            templates[re.sub(r"\d+(\.\d+)?", "#", line)[:120]] += n
    print(f"-v=4 sub, text, {name}: {len(x)} sessions, {kept} lines compared, {left_out} unstable lines left out; sessions that differ: {differ}")
    for template, n in templates.most_common(5):
        print(f"     {n} x {template}")
