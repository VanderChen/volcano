#!/usr/bin/env bash
# facts.sh <results directory>: the numbers of the report, read from the records (prints; changes nothing).
set -uo pipefail
r="$1"
field() { sed -n "s/.* $1=\([^ ]*\).*/\1/p" <<<" $2" | sed -n 1p; }
echo "## commits"; cat "$r/commits.txt"
echo "## cleanup"; cat "$r/cleanup.txt" 2>/dev/null
echo "## verdict"; tail -n 1 "$r/compare.txt" 2>/dev/null; echo "ok: $(grep -c '^ok: ' "$r/compare.txt" 2>/dev/null) not-as-expected: $(grep -c '^NOT AS EXPECTED' "$r/compare.txt" 2>/dev/null) notes: $(grep -c '^note: ' "$r/compare.txt" 2>/dev/null)"
echo "## labels"
for l in base base-key off on on-all toggle p9c-off p9c-on p9c-on-all p9b-off p9b-on p9b-on-all; do
    e="$r/$l/environment.txt"; [[ -s "$e" ]] || { echo "$l: -"; continue; }
    echo "$l: image=$(sed -n 's/^image: //p' "$e" | sort -u | paste -sd, -) sha=$(sed -n 's/^sha256 of \/vc-scheduler in the pod: *//p' "$e" | sort -u | paste -sd, -) local=$(sed -n 's/^sha256 of \/vc-scheduler in the local image: *//p' "$e" | sort -u | paste -sd, -) pods=$(grep -c '^--- instance ' "$e") restarts=$(cat "$r/$l"/instance-*.txt | grep -o 'restarts=[0-9]*' | sort | uniq -c | tr -s ' ' | paste -sd, -)"
    echo "    options: $(sed -n 's/^search options the scheduler logged: //p' "$e" | sort -u | paste -sd'|' -)"
    echo "    counters: $(cat "$r/$l"/instance-*.txt | sed -n 's/^    metric //p' | awk '{ s[$1] += $2 } END { for (k in s) printf "%s=%d ", k, s[k] }') trials=$(cat "$r/$l"/instance-*.txt | sed -n 's/^counter volcano_subjob_order_retry_trials_total: //p' | awk '{ s += $1 } END { print s + 0 }') log: $(cat "$r/$l"/instance-*.txt | sed -n 's/^    log //p' | awk '{ s[$1] += $2 } END { for (k in s) printf "%s=%d ", k, s[k] }') undeclared-lines=$(cat "$r/$l"/instance-*.txt | sed -n 's/^log lines of the retry about a plugin that does not declare what it reads of a pod: //p' | paste -sd, -)"
done
echo "## run times"; grep '^=== ' "$r/../results-p9.console.tmp" 2>/dev/null | cut -c1-60
for f in kind1.txt reader.txt kind1x.txt kind1c.txt fallback.txt skip.txt limit.txt k32.txt k5.txt k36.txt; do
    echo "## $f"
    for l in base base-key off on on-all p9c-off p9c-on p9c-on-all p9b-off p9b-on p9b-on-all; do
        [[ -s "$r/$l/$f" ]] && sed "s/^/$l: /" "$r/$l/$f" | cut -c1-900
    done
done
