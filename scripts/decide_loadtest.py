#!/usr/bin/env python3
"""Concurrency and latency check for POST /decide against a deployed service.

    python3 scripts/decide_loadtest.py https://host.example

PS §12 gives /decide eight seconds per request. The grader sends bursts of
around thirty requests and runs several nights concurrently, so the number
that matters is the tail latency of /decide under concurrent load, not the
mean latency of a single request.

Each virtual session opens its own night (its own session_id) and then
replays a burst of events into it, so the measurement exercises the real
path: validation, the per-session lock, the rule engine and the ledger.
"""

import argparse
import json
import statistics
import sys
import threading
import time
import urllib.error
import urllib.request

SESSION_ID = "night-watch-loadtest"
RULE_TEXT = (
    "If the customer's SIM was swapped 60 minutes ago or less, and it's a "
    "transfer to a payee they have never paid before, then hold it as an "
    "account takeover, and keep checking the rest"
)
START_EVENT = {
    "type": "SESSION_START",
    "seq": 1,
    "received_at": "2026-12-10T22:30:00+06:00",
    "ts": "2026-12-10T22:30:00+06:00",
    "session_id": SESSION_ID,
    "config": {
        "night_start": "2026-12-10T22:30:00+06:00",
        "night_end": "2026-12-11T04:00:00+06:00",
        "hold_capacity_per_hour": 5,
        "gap_timeout_ms": 1500,
        "accounts": [
            {"account_id": "A-1", "customer_id": "C-1", "balance": 100000},
            {"account_id": "X-1", "customer_id": "C-9", "balance": 0},
        ],
        "rules": {
            "version": "R-1",
            "default": {"decision": "APPROVE", "reason": "NONE"},
            "rules": [
                {
                    "id": "R-ATO-02",
                    "priority": 10,
                    "enabled": True,
                    "text": RULE_TEXT,
                }
            ],
        },
    },
}
BURST_EVENT = {
    "type": "TRANSFER",
    "seq": 2,
    "received_at": "2026-12-10T22:40:00+06:00",
    "ts": "2026-12-10T22:40:00+06:00",
    "session_id": SESSION_ID,
    "customer": {
        "id": "C-1",
        "segment": "SALARIED",
        "age_band": "26-35",
        "avg_monthly_out": 30000,
        "home_geo": "Rajshahi",
        "account_age_days": 1460,
        "last_active_days": 1,
    },
    "account_id": "A-1",
    "rail": "NPSB",
    "device_id": "D-1",
    "geo": "Dhaka",
    "counterparty": {
        "account_id": "X-1",
        "bank": "Eastern Bank",
        "name": "Rakib Traders",
        "first_seen": None,
    },
    "amount": 15000,
    "memo": "load test",
}


def post(url, payload, timeout):
    body = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        url, data=body, headers={"Content-Type": "application/json"}, method="POST"
    )
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            resp.read()
            status = resp.status
    except urllib.error.HTTPError as e:
        e.read()
        status = e.code
    except Exception:
        status = 0
    return status, time.time() - t0


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("base_url")
    ap.add_argument("--bursts", type=int, default=10, help="concurrent bursts")
    ap.add_argument("--events", type=int, default=30, help="events per burst")
    ap.add_argument("--timeout", type=float, default=8.0, help="per-request timeout")
    args = ap.parse_args()

    base = args.base_url.rstrip("/")
    print(f"url={base}/decide  bursts={args.bursts}  events/burst={args.events}")

    results = []
    lock = threading.Lock()

    def run_burst(idx):
        local = []
        # Every burst gets its own night so the per-session locks do not
        # serialise against each other: the grader runs several nights
        # concurrently.
        sess = f"{SESSION_ID}-{idx}"
        start = dict(START_EVENT, session_id=sess)
        local.append(post(f"{base}/decide", start, args.timeout))
        for i in range(args.events):
            ev = json.loads(json.dumps(BURST_EVENT))
            ev["seq"] = 2 + i
            ev["session_id"] = sess
            # Advance the clock one second per event so the gap timeout
            # (1500 ms) is never tripped by our own burst.
            ev["ts"] = f"2026-12-10T22:40:{i:02d}+06:00"
            ev["received_at"] = ev["ts"]
            local.append(post(f"{base}/decide", ev, args.timeout))
        with lock:
            results.extend(local)

    t0 = time.time()
    threads = [threading.Thread(target=run_burst, args=(i,)) for i in range(args.bursts)]
    for t in threads:
        t.start()
    for t in threads:
        t.join()
    wall = time.time() - t0

    statuses = {}
    for status, _ in results:
        statuses[status] = statuses.get(status, 0) + 1
    latencies = sorted(d for _, d in results)

    print(f"\nstatus distribution: {statuses}")
    print(f"requests: {len(results)}   wall: {wall:.2f}s")

    if not latencies:
        print("no samples")
        return 1

    def pct(p):
        return latencies[min(len(latencies) - 1, int(len(latencies) * p))]

    print(f"latency seconds: mean={statistics.mean(latencies):.4f} "
          f"p50={pct(0.50):.4f} p95={pct(0.95):.4f} p99={pct(0.99):.4f} "
          f"max={latencies[-1]:.4f}")

    over = [d for d in latencies if d > 8.0]
    print(f"over the 8s contract: {len(over)}")
    failures = sum(v for k, v in statuses.items() if k != 200)
    if failures:
        print(f"FAIL: {failures} non-200 responses")
        return 1
    if over:
        print("FAIL: the tail latency breached the 8-second contract")
        return 1
    print("PASS")
    return 0


if __name__ == "__main__":
    sys.exit(main())
