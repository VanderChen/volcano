"""bench-table.py <out dir> <name> ...: one line per benchmark row with ns/op, B/op and allocs/op of each named run."""
import re
import sys

out, names = sys.argv[1], sys.argv[2:]
runs = {}
order = []
for name in names:
    rows = {}
    text = open(f"{out}/bench-{name}.txt").read().replace("\n \t", " \t")
    for line in text.splitlines():
        if not line.startswith("Benchmark"):
            continue
        fields = line.split()
        row = fields[0].split("BenchmarkAllocateWithHyperNodeSearch/")[-1]
        row = re.sub(r"-\d+$", "", row)
        values = {fields[i + 1]: float(fields[i]) for i in range(2, len(fields) - 1, 2)}
        key = row
        n = 2
        while key in rows:
            key = f"{row}#{n}"
            n += 1
        rows[key] = values
        if key not in order:
            order.append(key)
    runs[name] = rows
print("row | " + " | ".join(f"{name}: ms/op, MB/op, allocs/op" for name in names))
for key in order:
    cells = []
    for name in names:
        v = runs[name].get(key)
        cells.append("-" if v is None else "%.1f, %.2f, %d" % (v["ns/op"] / 1e6, v["B/op"] / 1e6, v["allocs/op"]))
    print(key[:95] + " | " + " | ".join(cells))
