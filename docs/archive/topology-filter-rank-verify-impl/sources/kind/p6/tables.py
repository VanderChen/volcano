"""Prints, as Markdown, the tables of the Kind report from what run.sh and
toggle.sh recorded: the configurations, and the scenarios by configuration.

    uv run --no-project python tables.py [<results directory>]
"""
import collections
import pathlib
import re
import sys

results = pathlib.Path(sys.argv[1] if len(sys.argv) > 1 else pathlib.Path(__file__).parent / "results-p6")
labels = [label for label in ["base", "base-key", "off", "alone", "rank", "on", "on-all", "toggle"] if (results / label).is_dir()]


def read(label, name):
    path = results / label / name
    return path.read_text() if path.exists() else ""


def field(line, name):
    match = re.search(rf"(?:^| ){re.escape(name)}=(\S*)", line)
    return match.group(1) if match else ""


def runs(label, scenario, job):
    return [line for line in read(label, f"{scenario}.txt").splitlines() if line.startswith(job + " run=")]


def distinct(values):
    seen = []
    for value in values:
        if value not in seen:
            seen.append(value)
    return " / ".join(seen) if seen else "—"


def configurations():
    commits = (results / "commits.txt").read_text() if (results / "commits.txt").exists() else ""
    p6 = re.search(r"^p6: ([0-9a-f]{9})", commits, re.M)
    print("| Configuration | Scheduler image | Built from | sha256 of `/vc-scheduler` in the pod (= in the local image) | Arguments of the allocate action |")
    print("|---|---|---|---|---|")
    for label in labels:
        environment = read(label, "environment.txt")
        image = re.search(r"^image: (\S+)", environment, re.M)
        pod = re.search(r"^sha256 of /vc-scheduler in the pod: +(\S+)", environment, re.M)
        local = re.search(r"^sha256 of /vc-scheduler in the local image: +(\S+)", environment, re.M)
        arguments = re.search(r"^ +arguments: (.*)$", environment, re.M)
        if not image:
            continue
        tag = image.group(1).split(":")[-1]
        source = "unmodified, " + tag[:9] if not tag.startswith("dev-") else (p6.group(1) if p6 else "?")
        same = "" if pod and local and pod.group(1) == local.group(1) else " (DIFFERS from the local image)"
        shown = arguments.group(1) if label != "toggle" else "changed by the ConfigMap; starts with " + arguments.group(1)
        print(f"| {label} | `{image.group(1)}` | {source} | `{pod.group(1) if pod else '?'}`{same} | `{shown}` |")


def placed_cell(label, scenario, job):
    lines = runs(label, scenario, job)
    if not lines:
        return "not run"
    cells = []
    for line in lines:
        tried = field(line, "tried")
        count = 0 if tried in ("", "none") else len(tried.split(","))
        where = field(line, "zones") or "nowhere"
        if scenario in ("plain", "waits"):
            where = field(line, "racks") or "nowhere"
        if field(line, "running").startswith("0/"):
            where = "nowhere"
        placed = f"{field(line, 'running')} in {where}"
        if where == "nowhere" and field(line, "chosen") not in ("", "none"):
            placed = f"{field(line, 'running')}, waits in {field(line, 'chosen')}"
        cells.append(f"{placed}; tried {count}" + (f" ({tried})" if count > 1 and scenario in ("bestfails", "waits", "waits-all") else ""))
    return distinct(cells) + f" ({len(lines)} runs)"


def pvc_cell(label, job):
    lines = runs(label, "pvc", job)
    if not lines:
        return "not run"
    cells = [f"{field(line, 'running')} run, claim {field(line, 'claim')}" + (f", {field(line, 'seconds')} s" if field(line, 'seconds') != "timeout" else ", not in 45 s")
             for line in lines]
    cells = [re.sub(r", \d+ s$", "", cell) for cell in cells]
    return distinct(cells) + f" ({len(lines)} runs)"


def nofit_cell(label):
    text = read(label, "nofit.txt")
    if not text:
        return "not run"
    import hashlib
    digest = hashlib.sha256((results / label / "nofit-reported.txt").read_bytes()).hexdigest()[:12]
    written = re.search(r"unchanged over 22 s: (\w+).*MODIFIED events in a watch of 22 s: (\d+)", text)
    pods = re.search(r"MODIFIED events of the 6 pods in the same 22 s: (\d+)", text)
    trials = re.search(r"trials of the job per session: ([\d.]+)", text)
    return (f"6 Pending; report `{digest}`; PodGroup written {written.group(2) if written else '?'} times, pods {pods.group(1) if pods else '?'} times in 22 s; "
            f"{trials.group(1) if trials else '?'} trials per session")


def waits_cell(label):
    cell = placed_cell(label, "waits", "waits")
    released = read(label, "waits-released.txt")
    match = re.search(r"pods running before (\S+); all running after (\S+) s; .*racks=(\S*)", released)
    if match:
        cell += f"; once the terminating pod is removed: {match.group(1)} → 2/2 after {match.group(2)} s in {match.group(3)}"
    return cell


def waitsall_cell(label):
    cell = placed_cell(label, "waits-all", "waitsall")
    released = [line for line in read(label, "waits-all-released.txt").splitlines() if line.startswith("waitsall run=")]
    if released:
        after = distinct([f"{field(line, 'running')} in {field(line, 'zones')} ({field(line, 'racks')})" for line in released])
        seconds = sorted({re.search(r"all running after (\S+) s", line).group(1) for line in released}, key=lambda value: (len(value), value))
        cell += f"; once the terminating pods are removed: {after} after {'–'.join(dict.fromkeys([seconds[0], seconds[-1]]))} s ({len(released)} runs)"
    return cell


def options_cell(label):
    text = read(label, "options.txt")
    if not text:
        return "—"
    sessions = re.search(r"sessions since the scheduler started: (\d+)", text)
    warnings = re.search(r"is ignored': (\d+)", text)
    changed = re.search(r'"Search options of the allocate action changed" (.*)', text)
    return f"warnings: {warnings.group(1) if warnings else '?'} in {sessions.group(1) if sessions else '?'} sessions" + (f"; options logged: `{changed.group(1)}`" if changed else "; no options record")


def scenarios():
    columns = [label for label in labels if label != "toggle"]
    print("| Scenario | " + " | ".join(columns) + " |")
    print("|---|" + "---|" * len(columns))
    rows = [
        ("zones, job hard at the zone (`zhard`)", lambda label: placed_cell(label, "zones", "zhard")),
        ("zones, hard at the region (`zregion`)", lambda label: placed_cell(label, "zones", "zregion")),
        ("zones, soft (`zsoft`)", lambda label: placed_cell(label, "zones", "zsoft")),
        ("zones, no topology of the job (`znone`)", lambda label: placed_cell(label, "zones", "znone")),
        ("differs", lambda label: placed_cell(label, "differs", "differs")),
        ("bestfails", lambda label: placed_cell(label, "bestfails", "bestfails")),
        ("nofit", nofit_cell),
        ("pvc, the job goes to the first zone by name (`pvcfirst`)", lambda label: pvc_cell(label, "pvcfirst")),
        ("pvc, to the last zone by name (`pvclast`)", lambda label: pvc_cell(label, "pvclast")),
        ("elastic", lambda label: placed_cell(label, "elastic", "elastic")),
        ("plain, hard at the rack (`plainrack`)", lambda label: placed_cell(label, "plain", "plainrack")),
        ("plain, soft (`plainsoft`)", lambda label: placed_cell(label, "plain", "plainsoft")),
        ("waits", waits_cell),
        ("waits-all (`waitsall`)", waitsall_cell),
        ("warnings and options logged", options_cell),
    ]
    for name, cell in rows:
        print(f"| {name} | " + " | ".join(cell(label) for label in columns) + " |")


print("### Configurations\n")
configurations()
print("\n### Scenarios by configuration\n")
print("A cell is: pods running of pods created, the zone (for `plain` and `waits` the rack) they run in, and the number of job-level candidates the job was tried in during the first session that searched for it (a candidate that is tried twice counts twice). Distinct results of the runs are separated by ` / `.\n")
scenarios()
