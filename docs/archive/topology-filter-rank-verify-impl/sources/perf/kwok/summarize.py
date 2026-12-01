"""Summarize benchmark results of task 015.

Usage: uv run --no-project python summarize.py <results/label> [<results/label> ...]

For every run directory below the given label directories it prints the pod
scheduling latency and throughput reported by the benchmark framework (from
apiserver audit events) and what the scheduler's own metrics say about the
sessions that ran during the case: number of sessions, total and mean time of
the allocate action, and the slowest session bucket that was hit.
"""

import json
import pathlib
import re
import sys

SAMPLE = re.compile(r'^([a-zA-Z_:][a-zA-Z0-9_:]*)(\{[^}]*\})?\s+([0-9eE+.\-]+|NaN|\+Inf)$')


def scrape(path):
    samples = {}
    for line in path.read_text().splitlines():
        if line.startswith("#"):
            continue
        match = SAMPLE.match(line)
        if match:
            samples[(match.group(1), match.group(2) or "")] = float(match.group(3))
    return samples


def delta(before, after, name, labels=""):
    return after.get((name, labels), 0.0) - before.get((name, labels), 0.0)


def slowest_bucket(before, after, name, label_filter):
    """Upper bound of the highest histogram bucket that received a sample."""
    buckets = []
    for (metric, labels), value in after.items():
        if metric != name + "_bucket" or label_filter not in labels:
            continue
        le = re.search(r'le="([^"]+)"', labels).group(1)
        buckets.append((float("inf") if le == "+Inf" else float(le), value - before.get((metric, labels), 0.0)))
    buckets.sort()
    previous, slowest = 0.0, None
    for bound, cumulative in buckets:
        if cumulative > previous:
            slowest = bound
        previous = cumulative
    return slowest


def summarize(run):
    before, after = scrape(run / "metrics-before.txt"), scrape(run / "metrics-after.txt")
    row = {"run": run.name}
    reports = sorted(run.glob("report-*.json"))
    if reports:
        latency = json.loads(reports[-1].read_text())["pod_scheduling_latency_seconds"]
        row.update(pods=latency["count"], p50=latency["p50"], p90=latency["p90"], p99=latency["p99"])
    log = (run / "test.log").read_text()
    throughput = re.search(r"Pod scheduling throughput: ([0-9.]+) pods/sec", log)
    if throughput:
        row["pods_per_sec"] = float(throughput.group(1))
    action = "volcano_action_scheduling_latency_milliseconds"
    labels = '{action="allocate"}'
    row["allocate_runs"] = int(delta(before, after, action + "_count", labels))
    row["allocate_total_s"] = delta(before, after, action + "_sum", labels) / 1000
    row["allocate_slowest_bucket_ms"] = slowest_bucket(before, after, action, 'action="allocate"')
    session = "volcano_e2e_scheduling_latency_milliseconds"
    row["sessions"] = int(delta(before, after, session + "_count"))
    row["sessions_total_s"] = delta(before, after, session + "_sum") / 1000
    return row


def main():
    columns = ["run", "pods", "p50", "p90", "p99", "pods_per_sec", "sessions", "sessions_total_s",
               "allocate_runs", "allocate_total_s", "allocate_slowest_bucket_ms"]
    for label_dir in sys.argv[1:]:
        label_dir = pathlib.Path(label_dir)
        print(f"## {label_dir.name}")
        print("| " + " | ".join(columns) + " |")
        print("|" + " --- |" * len(columns))
        for run in sorted(path for path in label_dir.iterdir() if (path / "metrics-after.txt").exists()):
            row = summarize(run)
            cells = []
            for column in columns:
                value = row.get(column, "")
                cells.append(f"{value:.2f}" if isinstance(value, float) else str(value))
            print("| " + " | ".join(cells) + " |")
        print()


if __name__ == "__main__":
    main()
