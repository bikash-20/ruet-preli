#!/usr/bin/env python3
"""Replay Night 0 (P-03) against a running Night Watch service and diff every
graded field, including concurrent out-of-order (OOO) wave dispatch.

Usage:
    python3 scripts/replay_practice.py http://127.0.0.1:8080
    python3 scripts/replay_practice.py https://night-watch-oj1s.onrender.com

Exit codes: 0 = all deliveries match, 1 = mismatch, 2 = setup/health failure.
"""

import concurrent.futures
import json
import os
import sys
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PRACTICE = os.path.join(ROOT, "app", "testdata", "Night_Watch_Night_0.json")
if not os.path.exists(PRACTICE):
    PRACTICE = os.path.join(ROOT, "problem_set", "Night_Watch_Night_0.json")


def post_json(url, payload, timeout=8.0):
    body = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        url, data=body, headers={"Content-Type": "application/json"}, method="POST"
    )
    t0 = time.time()
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8"), (time.time() - t0) * 1000
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8"), (time.time() - t0) * 1000


def get_json(url, timeout=90.0):
    req = urllib.request.Request(url, method="GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8")


def canon(obj, strip_unscored=True):
    """Order-insensitive comparison for JSON objects; order-sensitive for arrays.
    Strips `explanation` because PS §8.2 states it is not scored (only required non-empty on money events).
    """
    if isinstance(obj, dict):
        return {
            k: canon(v, strip_unscored=False)
            for k, v in sorted(obj.items())
            if not (strip_unscored and k == "explanation")
        }
    if isinstance(obj, list):
        return [canon(v, strip_unscored=False) for v in obj]
    return obj


def verify_delivery(dlv, got_status, got_body, elapsed):
    event = dlv["event"]
    seq = event.get("seq")
    etype = event.get("type")
    wave = dlv.get("wave", "seq")
    expect_status = dlv.get("status", 200)
    expect_body = dlv.get("body")
    label = f"seq={seq} {etype} [{wave}]"

    if got_status != expect_status:
        print(f"FAIL {label}: status {got_status} != {expect_status}")
        print(f"     got:  {got_body.strip()[:400]}")
        print(f"     want: {json.dumps(expect_body)[:400]}")
        return False

    if expect_body is not None:
        try:
            got_obj = json.loads(got_body)
        except json.JSONDecodeError:
            print(f"FAIL {label}: response body is not JSON: {got_body.strip()[:300]}")
            return False

        # Verify required non-empty explanation on money events (PS §8.2).
        if "explanation" in expect_body:
            if not isinstance(got_obj.get("explanation"), str) or not got_obj["explanation"].strip():
                print(f"FAIL {label}: missing/empty required explanation on money event")
                return False

        if canon(got_obj) != canon(expect_body):
            print(f"FAIL {label}: body mismatch")
            print(f"     got:  {json.dumps(canon(got_obj), sort_keys=True)[:600]}")
            print(f"     want: {json.dumps(canon(expect_body), sort_keys=True)[:600]}")
            return False

    print(f"ok   {label}  ({elapsed:.0f} ms)")
    return True


def main():
    base = (sys.argv[1] if len(sys.argv) > 1 else os.environ.get("BASE_URL", "")).rstrip("/")
    if not base:
        print("usage: replay_practice.py <base-url>", file=sys.stderr)
        return 2
    if not os.path.exists(PRACTICE):
        print(f"FAIL: practice file missing at {PRACTICE}", file=sys.stderr)
        return 2

    with open(PRACTICE) as fh:
        night = json.load(fh)

    # Use a fresh session_id per replay so repeated runs against a live instance
    # exercise the full pipeline rather than cached duplicates.
    run_suffix = f"-{int(time.time() * 1000) % 100000}"
    deliveries = night["deliveries"]
    for dlv in deliveries:
        dlv["event"]["session_id"] = dlv["event"]["session_id"] + run_suffix

    print(f"night {night['night']}  ({len(deliveries)} deliveries) -> {base}")

    status, body = get_json(base + "/health")
    print(f"health -> {status} {body.strip()[:120]}")
    if status != 200:
        print("FAIL: /health did not return 200", file=sys.stderr)
        return 2

    waves_meta = night.get("waves", [])
    passed = failed = 0
    i = 0
    while i < len(deliveries):
        dlv = deliveries[i]
        if dlv.get("wave") == "ooo":
            block_id = dlv.get("block", 0)
            block = []
            while i < len(deliveries) and deliveries[i].get("wave") == "ooo" and deliveries[i].get("block", 0) == block_id:
                block.append(deliveries[i])
                i += 1
            by_seq = {d["event"]["seq"]: d for d in block}
            order = waves_meta[block_id]["order"] if block_id < len(waves_meta) else [d["event"]["seq"] for d in block]
            # Dispatch concurrently in waves[].order with 50 ms stagger (PS §6.2: <= 100 ms).
            with concurrent.futures.ThreadPoolExecutor(max_workers=len(order)) as pool:
                futures = {}
                for pos, seq in enumerate(order):
                    if pos > 0:
                        time.sleep(0.05)
                    futures[seq] = pool.submit(post_json, base + "/decide", by_seq[seq]["event"])
                for seq in order:
                    st, body_out, ms = futures[seq].result()
                    if verify_delivery(by_seq[seq], st, body_out, ms):
                        passed += 1
                    else:
                        failed += 1
        else:
            st, body_out, ms = post_json(base + "/decide", dlv["event"])
            if verify_delivery(dlv, st, body_out, ms):
                passed += 1
            else:
                failed += 1
            i += 1

    print()
    print(f"passed: {passed}   failed: {failed}")
    return 1 if failed else 0


if __name__ == "__main__":
    sys.exit(main())
