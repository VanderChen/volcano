"""Second review: read the round-8 probe logs and print compact tables.
  uv run --no-project python parse_logs.py <log> [short]
"""
import re, sys

SHORT = {
 "no retry": "none", "round 6: move to front, budget 4": "N4", "move to front, budget 256": "N256",
 "the design": "design", "the design without the counting condition": "noCount",
 "the design, a promoted SubJob that is blocked again and cannot move does not end the container": "noStop",
 "the design, every order tried": "noDedup", "ladder, one SubJob at a time": "one",
 "ladder, two steps per policy": "two", "ladder, whole policy at once": "class", "one sorted retry": "sorted",
 "the design, larger request first inside the promoted set": "bySize",
 "the design, blocked last goes first whatever the tier limit": "recent",
 "the design, a container ends as soon as a promoted SubJob is blocked again": "end",
 "the design, a container ends after as many steps as the Job has SubJobs": "k",
}

def strip(line):
    return re.sub(r"^\s*zz_probe_\w+_test\.go:\d+: ", "", line.rstrip("\n"))

def main(path):
    section = None
    for raw in open(path, encoding="utf-8"):
        line = strip(raw)
        if line.startswith("| rule |") or line.startswith("|---"):
            continue
        if line.startswith("|"):
            cells = [c.strip() for c in line.strip("|").split("|")]
            name = SHORT.get(cells[0], cells[0])
            print(f"  {name:8s} " + " ".join(cells[1:]))
        else:
            print(line[:300])

if __name__ == "__main__":
    main(sys.argv[1])
