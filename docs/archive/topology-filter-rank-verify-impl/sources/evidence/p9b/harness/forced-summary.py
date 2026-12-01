"""Summary of the forced-on suites: usage forced-summary.py <evidence dir> <label> [<before dir>]"""
import re, sys, os
d, label = sys.argv[1], sys.argv[2]
before = sys.argv[3] if len(sys.argv) > 3 else None
def read(path):
    ok = fail_pkgs = 0; top = []; lines = 0
    for line in open(path):
        if line.startswith('ok'): ok += 1
        elif re.match(r'^FAIL\s+\S', line): fail_pkgs += 1
        if '--- FAIL' in line:
            lines += 1
            m = re.match(r'^--- FAIL: (\S+)', line)
            if m: top.append(m.group(1))
    return ok, fail_pkgs, top, lines
for i in range(1, 5):
    path = os.path.join(d, f'suite-forced-{label}-{i}.log')
    if not os.path.exists(path):
        continue
    head = open(path).readline().strip()
    ok, fp, top, lines = read(path)
    extra = ''
    if before and os.path.exists(os.path.join(before, f'suite-forced-{label}-{i}.log')):
        _, _, top0, lines0 = read(os.path.join(before, f'suite-forced-{label}-{i}.log'))
        extra = f"; before: {len(top0)} / {lines0}; new failing top-level tests: {sorted(set(top) - set(top0))}; no longer failing: {sorted(set(top0) - set(top))}"
    print(f"{label}-{i}: {head[10:90]}...: {ok} ok, {fp} failing packages, {len(top)} failing top-level tests, {lines} failing tests and subtests{extra}")
