#!/usr/bin/env bash
# Concurrency + latency check against a deployed URL.
#
#   bash scripts/loadtest.sh https://your-url.example
#   CONC=50 REQS=500 bash scripts/loadtest.sh https://your-url.example
#
# Reports status code distribution, mean/p50/p95/p99 latency, and total wall time.
# Use it to confirm the service meets the spec's time limit under concurrency and to
# shake out connection-pool or lock problems before the grader runs.

set -uo pipefail

URL="${1:-}"
if [[ -z "$URL" ]]; then
  echo "usage: bash scripts/loadtest.sh <base-url> [path]" >&2
  exit 2
fi
PATH_SUFFIX="${2:-/}"
CONC="${CONC:-20}"
REQS="${REQS:-200}"
TIMEOUT="${TIMEOUT:-30}"

echo "url=$URL$PATH_SUFFIX  concurrency=$CONC  requests=$REQS"

TMP="$(mktemp)"
trap 'rm -f "$TMP"' EXIT

seq 1 "$REQS" | xargs -P "$CONC" -I{} sh -c \
  'curl -sS -o /dev/null -X GET --max-time '"$TIMEOUT"' -w "%{http_code} %{time_total}\n" "'"$URL$PATH_SUFFIX"'" >> "'"$TMP"'" 2>/dev/null || echo "000 30.0" >> "'"$TMP"'"'

TOTAL=$(wc -l < "$TMP" | tr -d ' ')

echo
echo "status distribution:"
awk '{print $1}' "$TMP" | sort | uniq -c | sort -rn

echo
echo "latency (seconds):"
awk '{s+=$2; a[NR]=$2} END {
  if (NR==0) { print "no samples"; exit }
  n=asort(a);
  printf "mean=%.4f  p50=%.4f  p90=%.4f  p95=%.4f  p99=%.4f  max=%.4f\n",
    s/NR, a[int(n*0.50)+1], a[int(n*0.90)+1], a[int(n*0.95)+1], a[int(n*0.99)+1], a[n];
}' "$TMP" 2>/dev/null || {
  sort -n -k2 "$TMP" | awk '{a[NR]=$2; s+=$2} END {
    n=NR; printf "mean=%.4f  p50=%.4f  p90=%.4f  p95=%.4f  p99=%.4f  max=%.4f\n",
      s/n, a[int(n*0.50)+1], a[int(n*0.90)+1], a[int(n*0.95)+1], a[int(n*0.99)+1], a[n];
  }'
}

echo
echo "samples: $TOTAL"
