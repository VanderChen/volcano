"""Compares traces written by TestP6Trace.

  trace.py equal <a> <b> [<variant>...]         blocks that differ between two trace files
  trace.py pair <file> <off variant> <on variant>   statistics of one variant against another
  trace.py show <file> <case> [<variant>...]    the blocks of one case
"""
import collections
import re
import sys


def load(path):
    cases, scenarios = collections.OrderedDict(), {}
    case = variant = None
    with open(path) as handle:
        for line in handle:
            line = line.rstrip("\n")
            header = re.match(r"## case (\d+) (scenario|variant) (.*)", line)
            if header:
                case = int(header.group(1))
                if header.group(2) == "scenario":
                    scenarios[case] = header.group(3)
                    cases.setdefault(case, collections.OrderedDict())
                    variant = None
                else:
                    variant = header.group(3)
                    cases[case][variant] = []
                continue
            if variant is not None:
                cases[case][variant].append(line)
    return cases, scenarios


def equal(a_path, b_path, variants):
    a, _ = load(a_path)
    b, _ = load(b_path)
    blocks = differ = 0
    shown = 0
    missing = 0
    for case, by_variant in a.items():
        for variant, lines in by_variant.items():
            if variants and variant not in variants:
                continue
            if case not in b or variant not in b[case]:
                missing += 1
                continue
            blocks += 1
            if lines != b[case][variant]:
                differ += 1
                if shown < 3:
                    shown += 1
                    print(f"--- case {case} variant {variant}")
                    for x, y in zip(lines, b[case][variant]):
                        if x != y:
                            print("  a:", x[:400])
                            print("  b:", y[:400])
                            break
    print(f"blocks compared: {blocks}, differ: {differ}, missing in b: {missing}, cases: {len(a)}")
    return differ


def equal_variants(path, first, second):
    cases, _ = load(path)
    blocks = differ = 0
    for case, by_variant in cases.items():
        if first not in by_variant or second not in by_variant:
            continue
        blocks += 1
        if by_variant[first] != by_variant[second]:
            differ += 1
            if differ <= 3:
                print(f"--- case {case}")
                for x, y in zip(by_variant[first], by_variant[second]):
                    if x != y:
                        print(f"  {first}:", x[:400])
                        print(f"  {second}:", y[:400])
                        break
    print(f"{path}: {first} against {second}: blocks compared: {blocks}, differ: {differ}")
    return differ


def parse(lines):
    """Returns {job: {...}} and the counts of a block."""
    jobs, counts = {}, {}
    for line in lines:
        if line.startswith("counts: "):
            counts = {k: int(v) for k, v in (item.split("=") for item in line[len("counts: "):].split())}
            continue
        if line.startswith("searched:"):
            counts["searched"] = [name.split("/")[-1] for name in line[len("searched:"):].split()]
            continue
        match = re.match(r"job (\S+): (.*)", line)
        if not match:
            continue
        name, rest = match.groups()
        job = jobs.setdefault(name, {"tasks": {}, "cache": [], "fit": "", "placement": "", "summary": {}, "closed": "", "subjobs": ""})
        if rest.startswith("placed="):
            summary = dict(re.findall(r"(\w+)=(\[[^\]]*\]|\"[^\"]*\"|\S+)", rest))
            job["summary"] = summary
        elif rest.startswith("placement "):
            job["placement"] = rest[len("placement "):]
        elif rest.startswith("fit "):
            job["fit"] = rest[len("fit "):]
        elif rest.startswith("task "):
            task, reason, message, nominated = re.match(r"task (\S+): (.*?) \| (.*) \| (.*)$", rest).groups()
            job["tasks"][task] = (reason, message)
        elif rest.startswith("subjobs "):
            job["subjobs"] = rest
        elif rest.startswith("closed "):
            job["closed"] = rest
        elif rest.startswith("cache "):
            job["cache"].append(rest[len("cache "):])
    return jobs, counts


def tier(summary):
    """The tier of the HyperNode recorded for the job, 0 when none is."""
    name = summary["allocated"].strip('"')
    if name == "":
        return 0
    if "-rack-" in name:
        return 1
    if name.startswith("zone-"):
        return 2
    return 3


def job_specs(scenario):
    """{job: {...}} from the scenario line."""
    specs = {}
    for name, mode, jtier, groups, gmode, gtier, need, min_member in re.findall(
            r"\{(\S+) job=(\w*)/(\d+) groups=(\d+)x\d+ units=\[[^\]]*\] group=(\w*)/(\d+) need=(\d+) extra=\S+ minMember=(\d+) ", scenario):
        specs[name] = {"mode": mode, "tier": int(jtier), "groups": int(groups), "gmode": gmode, "gtier": int(gtier), "need": int(need),
                       "elastic": int(need) > 0 or int(min_member) > 0}
    return specs


def job_kinds(scenario):
    """{job: (has SubGroups, elastic)} from the scenario line."""
    kinds = {}
    for name, groups, need in re.findall(r"\{(\S+) job=\S+ groups=(\d+)x\d+ .*? need=(\d+) ", scenario):
        kinds[name] = (int(groups) > 0, int(need) > 0)
    return kinds


def pair(path, off, on):
    cases, scenarios = load(path)
    stats = collections.Counter()
    sums = collections.Counter()
    examples = collections.defaultdict(list)

    def note(key, case):
        stats[key] += 1
        if len(examples[key]) < 6:
            examples[key].append(case)

    for case, by_variant in cases.items():
        if off not in by_variant or on not in by_variant:
            continue
        stats["cases"] += 1
        kinds = job_kinds(scenarios[case])
        off_jobs, off_counts = parse(by_variant[off])
        on_jobs, on_counts = parse(by_variant[on])
        off_order, on_order = off_counts.pop("searched", []), on_counts.pop("searched", [])
        specs = job_specs(scenarios[case])
        for key in off_counts:
            sums["off " + key] += off_counts[key]
            sums["on " + key] += on_counts[key]
            if on_counts[key] > off_counts[key]:
                note(f"count {key} higher with on", case)
            if on_counts[key] < off_counts[key]:
                note(f"count {key} lower with on", case)
        # The work of a session by its outcome, for cases of one job with SubGroups.
        if len(off_jobs) == 1:
            (only, a), = off_jobs.items()
            b = on_jobs[only]
            if kinds.get(only, (False, False))[0]:
                got_a = int(a["summary"]["placed"]) + int(a["summary"]["waiting"])
                got_b = int(b["summary"]["placed"]) + int(b["summary"]["waiting"])
                outcome = "unplaced with both" if got_a == 0 and got_b == 0 else "placed with both" if got_a > 0 and got_b > 0 else "mixed"
                sums[f"single SubGroup job, {outcome}: cases"] += 1
                for key in off_counts:
                    sums[f"single SubGroup job, {outcome}: off {key}"] += off_counts[key]
                    sums[f"single SubGroup job, {outcome}: on {key}"] += on_counts[key]
                    if outcome == "unplaced with both" and on_counts[key] > off_counts[key] and key != "orders":
                        note(f"unplaced single job: {key} higher with on", case)
        any_subgroup_job_differs = False
        for name in off_jobs:
            a, b = off_jobs[name], on_jobs[name]
            subgroups, elastic = kinds.get(name, (False, False))
            if subgroups and (a["placement"] != b["placement"]):
                any_subgroup_job_differs = True
        if by_variant[off] == by_variant[on]:
            note("block identical", case)

        def earlier(name):
            before = set()
            for order in (off_order, on_order):
                if name in order:
                    before.update(order[:order.index(name)])
                else:
                    before.update(order)
            return before

        for name in off_jobs:
            a, b = off_jobs[name], on_jobs[name]
            subgroups, elastic = kinds.get(name, (False, False))
            kind = "SubGroup job" if subgroups else "job without SubGroups"
            stats[kind] += 1
            # A job that is searched after a job that was placed differently
            # does not see the same cluster in both variants.
            # An elastic job is visited again after the jobs that follow it.
            others = set(off_jobs) - {name} if specs.get(name, {}).get("elastic") else earlier(name) - {name}
            if any(off_jobs[other]["placement"] != on_jobs[other]["placement"] for other in others):
                stats[kind + ": searched after a job that is placed differently (side effects)"] += 1
                sa, sb = a["summary"], b["summary"]
                got_a, got_b = int(sa["placed"]) + int(sa["waiting"]), int(sb["placed"]) + int(sb["waiting"])
                if got_a > 0 and got_b == 0:
                    note("side effect: a later job is placed with off and not with on", case)
                elif got_a == 0 and got_b > 0:
                    note("side effect: a later job is placed with on and not with off", case)
                elif a["placement"] != b["placement"]:
                    note("side effect: a later job is placed elsewhere", case)
                elif (a["tasks"], a["fit"], a["closed"]) != (b["tasks"], b["fit"], b["closed"]):
                    note("side effect: a later job reports differently", case)
                continue
            spec = specs.get(name, {})
            if subgroups and spec:
                zones_on = b["summary"]["zones"].strip("[]").split()
                if spec["gmode"] == "hard" and spec["gtier"] == 1 and int(b["summary"]["split"]) > 0:
                    note("VIOLATION with on: a SubGroup that must fit a rack is spread over racks", case)
                if spec["mode"] == "hard" and spec["tier"] <= 2 and len(zones_on) > 1:
                    note("VIOLATION with on: a job that must fit a zone is spread over zones", case)
            sa, sb = a["summary"], b["summary"]
            pa, pb = int(sa["placed"]), int(sb["placed"])
            wa, wb = int(sa["waiting"]), int(sb["waiting"])
            if not subgroups:
                if (a["placement"], a["tasks"], a["fit"], a["closed"], a["cache"]) != (b["placement"], b["tasks"], b["fit"], b["closed"], b["cache"]):
                    note("job without SubGroups: DIFFERS although no earlier job is placed differently", case)
                else:
                    stats["job without SubGroups: identical"] += 1
                continue
            if pa + wa > 0:
                stats["SubGroup job: placed or waiting with off"] += 1
            if pa + wa == 0 and pb + wb == 0:
                stats["SubGroup job: unplaced with both"] += 1
                if a["fit"] != b["fit"]:
                    note("unplaced: job summary differs", case)
                if a["tasks"] != b["tasks"]:
                    note("unplaced: task reason or message differs", case)
                if a["closed"] != b["closed"]:
                    note("unplaced: PodGroup condition differs", case)
                if a["cache"] != b["cache"]:
                    note("unplaced: cache record differs", case)
                    if (a["cache"] == ["not recorded"]) != (b["cache"] == ["not recorded"]):
                        note("unplaced: recorded on one side only", case)
                continue
            if pa + wa > 0 and pb + wb == 0:
                note("LOST: placed or waiting with off, nothing with on", case)
                continue
            if pa + wa == 0 and pb + wb > 0:
                note("gained: nothing with off, placed or waiting with on", case)
                continue
            if (pa > 0) != (pb > 0):
                note("bound with one, only waiting with the other" + (" (off bound)" if pa > 0 else " (on bound)"), case)
            ta, tb = tier(sa), tier(sb)
            if ta != tb:
                note(f"tier of the recorded HyperNode differs ({ta} -> {tb})" + (" elastic" if elastic else " NOT elastic") + (" (a side waits)" if (wa > 0 or wb > 0) else ""), case)
            if int(sb["racks"]) != int(sa["racks"]) and not elastic:
                note("not elastic: number of racks used " + ("higher" if int(sb["racks"]) > int(sa["racks"]) else "lower") + " with on", case)
            if a["placement"] == b["placement"]:
                stats["placed with both: same nodes"] += 1
            else:
                note("placed with both: placement differs", case)
                if sa["zones"] != sb["zones"]:
                    note("placed with both: other zone(s)", case)
                elif sa["allocated"] != sb["allocated"]:
                    note("placed with both: same zone, other HyperNode recorded", case)
                else:
                    note("placed with both: same zone and HyperNode, other nodes", case)
            if pa + wa != pb + wb:
                if elastic:
                    note("elastic: more tasks with on" if pb + wb > pa + wa else "elastic: fewer tasks with on", case)
                else:
                    note("NOT elastic: number of tasks differs", case)
            # What is reported for a job that is placed or waits.
            changed = [(task, a["tasks"][task][0], b["tasks"][task][0]) for task in a["tasks"] if a["tasks"][task][0] != b["tasks"][task][0]]
            if a["placement"] == b["placement"]:
                for _, x, y in changed:
                    note(f"same placement: task reason {x} -> {y}", case)
                if a["fit"] != b["fit"]:
                    note("same placement: job summary differs", case)
                if a["closed"] != b["closed"]:
                    note("same placement: PodGroup condition differs", case)
                if [m for t, (r, m) in a["tasks"].items() if b["tasks"][t][1] != m and b["tasks"][t][0] == r]:
                    note("same placement: task message differs, same reason", case)
            recorded_a, recorded_b = a["cache"] != ["not recorded"], b["cache"] != ["not recorded"]
            if recorded_a and not recorded_b:
                note("placed: cache record only with off", case)
            elif recorded_b and not recorded_a:
                note("placed: cache record only with on", case)
            elif recorded_a and recorded_b:
                note("placed: cache record with both" + ("" if a["cache"] == b["cache"] else ", content differs"), case)
    print(f"{path}: {off} against {on}")
    for key in sorted(stats):
        extra = f"  e.g. cases {examples[key]}" if key in examples and key not in ("block identical",) else ""
        print(f"  {key}: {stats[key]}{extra}")
    for key in sorted(sums):
        print(f"  sum {key}: {sums[key]}")


def show(path, case, variants):
    cases, scenarios = load(path)
    print("scenario:", scenarios[case])
    for variant, lines in cases[case].items():
        if variants and variant not in variants:
            continue
        print("##", variant)
        for line in lines:
            print("  ", line[:600])


if __name__ == "__main__":
    command = sys.argv[1]
    if command == "equal":
        sys.exit(1 if equal(sys.argv[2], sys.argv[3], sys.argv[4:]) else 0)
    elif command == "equalv":
        sys.exit(1 if equal_variants(sys.argv[2], sys.argv[3], sys.argv[4]) else 0)
    elif command == "pair":
        pair(sys.argv[2], sys.argv[3], sys.argv[4])
    elif command == "show":
        show(sys.argv[2], int(sys.argv[3]), sys.argv[4:])
