import itertools, sys
M = (1 << 64) - 1
def fnv1a(h, s):
    for c in s.encode():
        h ^= c
        h = (h * 1099511628211) & M
    return h
def mix64(x):
    x ^= x >> 30; x = (x * 0xbf58476d1ce4e5b9) & M
    x ^= x >> 27; x = (x * 0x94d049bb133111eb) & M
    x ^= x >> 31
    return x
def key(unit, cand, rnd=0):
    u = fnv1a(fnv1a(14695981039346656037, unit), "\x00")
    return mix64((fnv1a(u, cand) + rnd * 0x9e3779b97f4a7c15) & M)
N0, N1 = "zone-0-rack-0-node-0", "zone-0-rack-0-node-1"
def pref(uid):
    return 0 if key(uid, N0) < key(uid, N1) else 1

sizes = [2, 2, 2, 2, 3, 3]
def place(order, prefs, free=(8, 6)):
    free = list(free); blocked = []
    for i in order:
        p = prefs[i]
        for n in (p, 1 - p):
            if free[n] >= sizes[i]:
                free[n] -= sizes[i]; break
        else:
            blocked.append(i)
    return blocked
seq = [([0, 1, 2, 3, 4, 5], [5]), ([5, 0, 1, 2, 3, 4], [4]), ([4, 5, 0, 1, 2, 3], [3]), ([3, 4, 5, 0, 1, 2], [2]), ([2, 3, 4, 5, 0, 1], [1]), ([1, 2, 3, 4, 5, 0], [])]
good = [v for v in itertools.product((0, 1), repeat=6) if all(place(o, v) == b for o, b in seq)]
print("vectors that give the sequence:", good)
for names in (["job-p0-g0-0", "job-p0-g1-0", "job-p0-g2-0", "job-p0-g3-0", "job-p1-g4-0", "job-p1-g5-0"],
              ["job1-p0-g0-0", "job1-p0-g1-0", "job1-p0-g2-0", "job1-p0-g3-0", "job1-p1-g4-0", "job1-p1-g5-0"]):
    v = tuple(pref("ns-" + n) for n in names)
    print(names[0], v, [place(o, v) for o, b in seq])

good = set(good)
schemes = {
    "small-N/large-N": [f"job-small-{i}" for i in range(4)] + [f"job-large-{i}" for i in range(2)],
    "small-N/large-N (4,5)": [f"job-small-{i}" for i in range(4)] + [f"job-large-{i}" for i in (4, 5)],
    "s-N/l-N": [f"job-s-{i}" for i in range(4)] + [f"job-l-{i}" for i in range(2)],
    "a-N/b-N": [f"job-a-{i}" for i in range(4)] + [f"job-b-{i}" for i in range(2)],
    "aN/bN": [f"job-a{i}" for i in range(4)] + [f"job-b{i}" for i in range(2)],
    "aN/bN from 1": [f"job-a{i}" for i in range(1, 5)] + [f"job-b{i}" for i in range(1, 3)],
    "worker-N/master-N": [f"job-worker-{i}" for i in range(4)] + [f"job-master-{i}" for i in range(2)],
    "two-N/three-N": [f"job-two-{i}" for i in range(4)] + [f"job-three-{i}" for i in range(2)],
    "p-N": [f"job-p-{i}" for i in range(6)],
    "pN": [f"job-p{i}" for i in range(6)],
    "light-N/heavy-N": [f"job-light-{i}" for i in range(4)] + [f"job-heavy-{i}" for i in range(2)],
    "x-N/y-N": [f"job-x-{i}" for i in range(4)] + [f"job-y-{i}" for i in range(2)],
    "xN/yN": [f"job-x{i}" for i in range(4)] + [f"job-y{i}" for i in range(2)],
    "xN/yN from 1": [f"job-x{i}" for i in range(1, 5)] + [f"job-y{i}" for i in range(1, 3)],
    "small-N/big-N": [f"job-small-{i}" for i in range(4)] + [f"job-big-{i}" for i in range(2)],
    "smallN/bigN": [f"job-small{i}" for i in range(4)] + [f"job-big{i}" for i in range(2)],
    "sN/bN": [f"job-s{i}" for i in range(4)] + [f"job-b{i}" for i in range(2)],
    "w-N/m-N": [f"job-w-{i}" for i in range(4)] + [f"job-m-{i}" for i in range(2)],
    "decode-N/prefill-N": [f"job-decode-{i}" for i in range(4)] + [f"job-prefill-{i}" for i in range(2)],
    "worker-N/leader-N": [f"job-worker-{i}" for i in range(4)] + [f"job-leader-{i}" for i in range(2)],
    "worker-N/ps-N": [f"job-worker-{i}" for i in range(4)] + [f"job-ps-{i}" for i in range(2)],
}
for name, names in schemes.items():
    v = tuple(pref("ns-" + n) for n in names)
    print(("GOOD " if v in good else "     ") + name, v)
