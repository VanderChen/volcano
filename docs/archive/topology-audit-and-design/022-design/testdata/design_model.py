"""Finite design checks only. No Volcano import or production scheduler changes.

The score oracle evaluates every feasible item. The test subject may see one
eligibility bit only on demand. Raw network score, possible bonus and a stable
second plugin use small integers, with ascending index as the final tie order.
"""
import json
from itertools import product


def oracle(rows, mask):
    feasible = [i for i in range(len(rows)) if (mask >> i) & 1]
    if not feasible:
        return None
    top = max(rows[i][0] for i in feasible)
    tied = [i for i in feasible if rows[i][0] == top]
    values = {}
    for i in feasible:
        raw, bonus, other = rows[i]
        values[i] = raw + other + (bonus if len(tied) > 1 and i in tied else 0)
    win = max(feasible, key=lambda i: (values[i], -i))
    return win, values[win]


def tables(rows):
    by_raw = {}
    for i, (r, a, o) in enumerate(rows):
        by_raw.setdefault(r, []).append(i)
    base = sorted((-(r + o), i) for i, (r, _, o) in enumerate(rows))
    buckets = []
    for r in sorted(by_raw, reverse=True):
        ids = by_raw[r]
        if len(ids) > 1 and any(rows[i][1] for i in ids):
            buckets.append(sorted((-sum(rows[i]), i) for i in ids))
        else:
            buckets.append(sorted((-(r + rows[i][2]), i) for i in ids))
    independent = all(len(ids) == 1 or not any(rows[i][1] for i in ids)
                      for ids in by_raw.values())
    return base, buckets, independent


def exact_search(rows, compiled, check):
    base, buckets, independent = compiled
    if independent:
        for neg, i in base:
            if check(i):
                return i, -neg
        return None
    for group in buckets:
        first = None
        for key in group:
            if not check(key[1]):
                continue
            if first is not None:  # bonus now known to be active for this group
                winner = first
                break
            first = key
        else:
            if first is None:
                continue
            i = first[1]           # no second feasible item in this group
            winner = (-(rows[i][0] + rows[i][2]), i)
        top_raw = rows[winner[1]][0]
        for key in base:
            if key >= winner:
                break
            if rows[key[1]][0] < top_raw and check(key[1]):
                return key[1], -key[0]
        return winner[1], -winner[0]
    return None


def run_one(rows, compiled, mask):
    seen = 0

    def check(i):
        nonlocal seen
        assert not (seen & (1 << i)), (rows, mask, i)
        seen |= 1 << i
        return bool(mask & (1 << i))

    actual = exact_search(rows, compiled, check)
    expected = oracle(rows, mask)
    assert actual == expected, (rows, mask, actual, expected)
    return actual, seen.bit_count()


def score_cases():
    values = tuple(product((0, 1, 2), (0, 2), (0, 1, 3)))
    stats = []
    for h in range(1, 5):
        cases = probes = max_probes = first = naive_wrong = wrong_value_only = 0
        for rows in product(values, repeat=h):
            compiled = tables(rows)
            # Freeze full-set scores, then take the first feasible item.
            top = max(r for r, _, _ in rows)
            tied = sum(r == top for r, _, _ in rows) > 1
            static = sorted((-(r + o + (a if tied and r == top else 0)), i)
                            for i, (r, a, o) in enumerate(rows))
            for mask in range(1 << h):
                expected, count = run_one(rows, compiled, mask)
                probes += count
                first += count == 1
                cases += 1
                max_probes = max(count, max_probes)
                if expected is not None:
                    neg, idx = next(key for key in static if mask & (1 << key[1]))
                    naive_wrong += idx != expected[0]
                    wrong_value_only += idx == expected[0] and -neg != expected[1]
        assert max_probes <= h
        stats.append(dict(h=h, cases=cases, probes=probes, max=max_probes,
                          one_probe=first, naive_wrong_winner=naive_wrong,
                          naive_only_wrong_value=wrong_value_only, discrepancies=0))
    return stats


def witnesses():
    # Twice the single-resource numbers observed on Kind, to keep integers.
    kind = ((150, 100, 160), (150, 0, 200), (175, 0, 200))
    assert run_one(kind, tables(kind), 3)[0] == (0, 410)
    # C cannot win but can decide the winner by changing whether A gets its bonus.
    decider = ((50, 50, 0), (40, 0, 30), (50, 0, 0))
    # Same winner, changed score. A sibling parent with score 75 would overtake.
    parent = ((50, 50, 0), (40, 0, 0), (50, 0, 0))
    assert [run_one(decider, tables(decider), m)[0] for m in (3, 7)] == [(1, 70), (0, 100)]
    assert [run_one(parent, tables(parent), m)[0] for m in (3, 7)] == [(0, 50), (0, 100)]
    return dict(kind_A_score=205, C_changes_winner=True, C_changes_parent=True)


def greedy(cap, requests, allowed, change=None):
    # Entire suffix is recomputed after a single forced alternative.
    free = list(cap)
    prefix = []
    for j, need in enumerate(requests):
        options = [r for r in range(3) if allowed[j] & (1 << r) and free[r] >= need]
        if not options:
            break
        rack = options[0]
        if change and j == change[0]:
            rack = change[1]
            if rack not in options:
                break
        free[rack] -= need
        prefix.append(rack)
    return tuple(prefix)


def legal(cap, requests, allowed, solution):
    if len(solution) != len(requests):
        return False
    if not all(m & (1 << r) for m, r in zip(allowed, solution)):
        return False
    return all(sum(n for n, rack in zip(requests, solution) if rack == i) <= slots
               for i, slots in enumerate(cap))


def repair(cap, requests, allowed):
    initial = greedy(cap, requests, allowed)
    k = len(initial)
    if k == len(requests):
        return initial, 0
    attempts = 0
    for j in reversed(range(k)):
        # The blocked role could use this rack by itself, and the earlier
        # decision consumed it. This is a repair hint, never an impossibility proof.
        if not (allowed[k] & (1 << initial[j])) or cap[initial[j]] < requests[k]:
            continue
        for dest in range(3):
            if dest == initial[j] or not (allowed[j] & (1 << dest)):
                continue
            attempts += 1
            branch = greedy(cap, requests, allowed, (j, dest))
            if len(branch) == len(requests):
                return branch, attempts
    return (), attempts


def repair_cases():
    stats = []
    for g in (2, 3):
        cases = valid = original = fixed = worst = 0
        assignments = list(product(range(3), repeat=g))
        for cap in product(range(3), repeat=3):
            for requests in product((1, 2), repeat=g):
                for allowed in product(range(1, 8), repeat=g):
                    cases += 1
                    feasible = any(legal(cap, requests, allowed, p) for p in assignments)
                    valid += feasible
                    init = greedy(cap, requests, allowed)
                    result, attempts = repair(cap, requests, allowed)
                    assert attempts <= (g-1)*2
                    worst = max(worst, attempts)
                    if len(init) == g:
                        original += 1
                        assert result == init and attempts == 0
                    if result:
                        assert feasible and legal(cap, requests, allowed, result)
                        fixed += 1
        stats.append(dict(groups=g, cases=cases, feasible=valid, baseline=original,
                          after=fixed, rescued=fixed-original, missed=valid-fixed,
                          new_losses=0, illegal=0, max_extra_attempts=worst))
    # With Z requiring all of A both earlier groups must move.
    example = ((2, 1, 1), (1, 1, 2), (3, 5, 1))
    assert legal(*example, (1, 2, 0)) and not repair(*example)[0]
    return stats


def transaction_cases():
    checked = faults = old_oversubscribed = 0
    for limit in (4, 8, 12):
        for used in range(limit + 1):
            for n in range(1, 5):
                for amounts in product((1, 2, 3, 6), repeat=n):
                    checked += 1
                    fits = used + sum(amounts) <= limit
                    old_oversubscribed += (not fits and max(amounts) + used <= limit)
                    # Journal of the modeled task, quota and reservation mutations.
                    initial = (used, 0, 0)
                    for fail in (None, *range(3*n)):
                        state = list(initial)
                        log = []
                        ok = True
                        for i, amount in enumerate(amounts):
                            if state[0] + amount > limit:
                                ok = False
                                break
                            for step, delta in enumerate((amount, 1, 1)):
                                log.append((step, state[step]))
                                state[step] += delta
                                if fail == 3*i + step:
                                    ok = False
                                    faults += 1
                                    break
                            if not ok:
                                break
                        if not ok:
                            for step, old in reversed(log):
                                state[step] = old
                            assert tuple(state) == initial
                        else:
                            assert fits and state == [used + sum(amounts), n, n]
                        assert ok == (fits and fail is None)
    return dict(inputs=checked, injected_faults=faults, old_batch_over_limit=old_oversubscribed,
                invalid_accepts=0, leaked_prefixes=0)


if __name__ == "__main__":
    if not __debug__:
        raise RuntimeError("assertions must be enabled")
    print(json.dumps(dict(scores=score_cases(), witnesses=witnesses(),
                          repair=repair_cases(), transaction=transaction_cases()), indent=2))

