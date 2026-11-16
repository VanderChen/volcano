"""Second review: recompute the numbers of README 4.5.4 / 4.5.5 from the round-8 logs.
  uv run --no-project python check_tables.py <task dir>
"""
import re, sys, os

T = sys.argv[1]
E = os.path.join(T, "evidence/round8")
COLS = ["scheduled", "missed", "retried", "pending", "retries", "mostJob", "mostCont", "stopped", "skipped",
        "attempts", "attemptsPending", "nodeChecks", "moved", "seconds"]

def strip(line):
    return re.sub(r"^\s*zz_probe_\w+_test\.go:\d+: ", "", line.rstrip("\n"))

def parse(path):
    """family -> {'rows': {rule: {...}}, 'ends': {rule: [...]}, 'cmp': {rule: (only, gained)}, 'cost': str}"""
    out, fam, mode = {}, None, None
    for raw in open(path, encoding="utf-8"):
        line = strip(raw)
        m = re.match(r"(.*): (\d+) scenarios, (\d+) with a known legal placement", line)
        if m:
            fam = m.group(1)
            out[fam] = {"rows": {}, "ends": {}, "cmp": {}, "cost": None, "n": int(m.group(2)), "known": int(m.group(3))}
            mode = "rows"
            continue
        m = re.match(r"(.*): how the retry ended, containers", line)
        if m:
            fam, mode = m.group(1), "ends"
            continue
        m = re.match(r"(.*): Jobs pending under both the design and budget 4: (.*)", line)
        if m:
            out[m.group(1)]["cost"] = m.group(2)
            continue
        m = re.match(r"(.*): schedules (\d+) Jobs the design does not (\[[^\]]*\]); the design schedules (\d+) Jobs it does not", line)
        if m and fam:
            out[fam]["cmp"][m.group(1)] = (int(m.group(2)), int(m.group(4)), m.group(3))
            continue
        if line.startswith("|") and not line.startswith("| rule") and not line.startswith("|---") and fam:
            cells = [c.strip() for c in line.strip("|").split("|")]
            if mode == "rows":
                row = {}
                for name, cell in zip(COLS, cells[1:]):
                    row[name] = cell
                out[fam]["rows"][cells[0]] = row
            else:
                out[fam]["ends"][cells[0]] = cells[1:]
    return out

def num(row, col):
    return int(row[col].split()[0])

RULES = [
 ("不重试", "no retry"), ("预算 4", "round 6: move to front, budget 4"), ("预算 256", "move to front, budget 256"),
 ("本设计", "the design"), ("去掉计数条件", "the design without the counting condition"),
 ("不前移", "the design, a container ends as soon as a promoted SubJob is blocked again"),
 ("步数=k", "the design, a container ends after as many steps as the Job has SubJobs"),
 ("逐个", "ladder, one SubJob at a time"), ("两步", "ladder, two steps per policy"), ("整类", "ladder, whole policy at once"),
 ("逐个试放", "the design, every order tried"), ("排一次", "one sorted retry"),
 ("请求量大在前", "the design, larger request first inside the promoted set"),
 ("只按最近", "the design, blocked last goes first whatever the tier limit"),
 ("不能前移不结束", "the design, a promoted SubJob that is blocked again and cannot move does not end the container"),
]

def show(tag, log):
    data = parse(os.path.join(E, log))
    print(f"==== {tag} ({log})")
    fams = list(data)
    for label, rule in RULES:
        cells = []
        for fam in fams:
            row = data[fam]["rows"].get(rule)
            if row is None:
                cells.append("-")
                continue
            cells.append(f"{num(row,'scheduled')}/{num(row,'missed')}/{num(row,'retries')}/{num(row,'attempts')}/{num(row,'mostJob')}/{num(row,'mostCont')}/st{num(row,'stopped')}/sk{num(row,'skipped')}/ret{num(row,'retried')}/pend{num(row,'pending')}")
        print(f"  {label:12s} " + "  |  ".join(cells))
    for fam in fams:
        d = data[fam]
        n4 = d["cmp"].get("round 6: move to front, budget 4")
        print(f"  [{fam[:40]}] N4-only {n4[0]} {n4[2]}, design-only {n4[1]}; cost: {d['cost']}")
        ends = d["ends"].get("the design")
        print(f"     ends(design): ok,promotedBlocked,front,nothing,steps,counting,capacity,sameNodes,maxD = {ends}")
    return data

if __name__ == "__main__":
    t1 = show("T1", "upstream-prototype-termination-t1-oracle-families.log")
    t2 = show("T2", "upstream-prototype-termination-t2-scale-planted.log")
    t3 = show("T3", "upstream-prototype-termination-t3-scale-perturbed.log")
    t8 = show("T8", "upstream-prototype-termination-t8-node-pools.log")
    # derived
    def at(data, rule, col):
        return [num(d["rows"][rule], col) for d in data.values()]
    D, N4, N256, NONE = "the design", "round 6: move to front, budget 4", "move to front, budget 256", "no retry"
    ONE, K, END, CLS = "ladder, one SubJob at a time", RULES[6][1], RULES[5][1], "ladder, whole policy at once"
    print("==== derived")
    print("T1 retries design/N4:", [round(a / b, 3) for a, b in zip(at(t1, D, "retries"), at(t1, N4, "retries"))])
    for tag, data in (("T2", t2), ("T3", t3)):
        print(tag, "N256/design attempts:", [round(a / b, 2) for a, b in zip(at(data, N256, "attempts"), at(data, D, "attempts"))])
        print(tag, "one/design attempts:", [round(a / b, 3) for a, b in zip(at(data, ONE, "attempts"), at(data, D, "attempts"))], "sched one-design", [a - b for a, b in zip(at(data, ONE, "scheduled"), at(data, D, "scheduled"))])
        print(tag, "k/design attempts:", [round(a / b, 3) for a, b in zip(at(data, K, "attempts"), at(data, D, "attempts"))], "sched k-design", [a - b for a, b in zip(at(data, K, "scheduled"), at(data, D, "scheduled"))])
        print(tag, "design/end attempts:", [round(a / b, 3) for a, b in zip(at(data, D, "attempts"), at(data, END, "attempts"))], "sched design-end", [a - b for a, b in zip(at(data, D, "scheduled"), at(data, END, "scheduled"))])
        print(tag, "design-N4 sched:", [a - b for a, b in zip(at(data, D, "scheduled"), at(data, N4, "scheduled"))], "design-class sched:", [a - b for a, b in zip(at(data, D, "scheduled"), at(data, CLS, "scheduled"))])
        print(tag, "design/none attempts:", [round(a / b, 2) for a, b in zip(at(data, D, "attempts"), at(data, NONE, "attempts"))], "design/N4 attempts:", [round(a / b, 2) for a, b in zip(at(data, D, "attempts"), at(data, N4, "attempts"))])
    print("T1 design/N4 attempts:", [round(a / b, 2) for a, b in zip(at(t1, D, "attempts"), at(t1, N4, "attempts"))])
    tot_only = sum(d["cmp"][N4][0] for data in (t1, t2, t3) for d in data.values())
    tot_gain = sum(d["cmp"][N4][1] for data in (t1, t2, t3) for d in data.values())
    print("ten groups: N4-only", tot_only, "design-only", tot_gain)
    print("T8 design/end attempts", [round(a / b, 3) for a, b in zip(at(t8, D, "attempts"), at(t8, END, "attempts"))], "design/N4", [round(a / b, 3) for a, b in zip(at(t8, D, "attempts"), at(t8, N4, "attempts"))])
    for other in ("the design, larger request first inside the promoted set", "the design, blocked last goes first whatever the tier limit"):
        diffs = []
        for data in (t1, t2, t3):
            diffs += [a - b for a, b in zip(at(data, D, "scheduled"), at(data, other, "scheduled"))]
        print("design -", other[12:40], diffs)
