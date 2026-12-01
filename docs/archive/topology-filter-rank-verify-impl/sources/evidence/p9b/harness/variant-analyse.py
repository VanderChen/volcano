"""Totals of the variant experiment on the analyst's family: usage variant-analyse.py <out dir>"""
import collections, json, os, re, sys
OUT = sys.argv[1]
SEEDS = [str(s) for s in range(1, 11)]
def load(tree, seed):
    r = {}
    for line in open(os.path.join(OUT, f"dump-{tree}-on-kinds-s{seed}.jsonl")):
        d = json.loads(line)
        r[(d["scenario"], d["keySet"])] = d
    return r
def attempts(d):
    m = re.search(r"taskAttempts:(\d+)", d["counts"])
    return int(m.group(1)) if m else 0
trees = ["p9c", "p9b", "variant"]
tot = {t: collections.Counter() for t in trees}
pairs = collections.Counter()
rows = []
for seed in SEEDS:
    data = {t: load(t, seed) for t in trees}
    for key in sorted(data["p9c"]):
        for t in trees:
            d = data[t][key]
            tot[t]["sessions"] += 1
            tot[t]["trials of the retry"] += int(d["trials"])
            tot[t]["task attempts"] += attempts(d)
            tot[t]["violations"] += len(d.get("violations") or [])
            for e in d.get("ends") or []:
                tot[t]["candidates with trials"] += 1 if e["retries"] else 0
                tot[t]["max retries in a candidate"] = max(tot[t]["max retries in a candidate"], e["retries"])
                if e["end"] == "succeeded":
                    tot[t]["job-sessions placed by the retry"] += 1
        for job in data["p9c"][key]["jobs"]:
            c = {t: data[t][key]["jobs"][job]["class"] for t in trees}
            p = {t: data[t][key]["jobs"][job]["placed"] for t in trees}
            for a, b in (("p9c", "p9b"), ("p9c", "variant"), ("p9b", "variant")):
                if c[a] != "nothing" and c[b] == "nothing":
                    pairs[f"{a} places, {b} does not"] += 1
                    if (a, b) != ("p9c", "p9b"):
                        rows.append(f"s{seed} scenario {key[0]} {job} [{key[1]}]: {a} {c[a]}, {b} nothing")
                elif c[a] == "nothing" and c[b] != "nothing":
                    pairs[f"{b} places, {a} does not"] += 1
                    if (a, b) == ("p9b", "variant"):
                        rows.append(f"s{seed} scenario {key[0]} {job} [{key[1]}]: variant {c[b]}, p9b nothing")
                elif c[a] != c[b]:
                    pairs[f"{a} and {b}: another class"] += 1
                elif p[a] != p[b]:
                    pairs[f"{a} and {b}: placed on other nodes"] += 1
for t in trees:
    print(f"# {t}")
    for k in sorted(tot[t]):
        print(f"  {tot[t][k]:9d}  {k}")
print("# pairs (job-sessions)")
for k in sorted(pairs):
    print(f"  {pairs[k]:9d}  {k}")
print("# rows")
for r in rows[:60]:
    print("  " + r)
