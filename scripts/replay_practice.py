#!/usr/bin/env python3
"""Replay the Night 0 practice file against a running service and diff the answers.

The practice file (`problem_set/Night_Watch_Night_0.json`) lists the deliveries in
the order the grader sends them, each with its expected status and body. This script
replays them against a live base URL, in delivery order (including out-of-order
waves), and compares status + body.

    python3 scripts/replay_practice.py                       # http://127.0.0.1:8080
    python3 scripts/replay_practice.py https://host.example

Exit code is 0 when every delivery matches, 1 on any mismatch, 2 on a setup problem.
"""

import json
import os
import sys
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
PRACTICE = os.path.join(ROOT, "problem_set", "Night_Watch_Night_0.json")


def post_json(url, payload, timeout=8.0):
    body = json.dumps(payload).encode("utf-8")
    req = urllib.request.Request(
        url, data=body, headers={"Content-Type": "application/json"}, method="POST"
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8")


def get_json(url, timeout=10.0):
    req = urllib.request.Request(url, method="GET")
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, resp.read().decode("utf-8")
    except urllib.error.HTTPError as e:
        return e.code, e.read().decode("utf-8")


def canon(obj):
    """Order-insensitive comparison for JSON objects; order-sensitive for arrays."""
    if isinstance(obj, dict):
        return {k: canon(v) for k, v in sorted(obj.items())}
    if isinstance(obj, list):
        return [canon(v) for v in obj]
    return obj


def strip_unscored(obj):
    """Drop `explanation` from a response body.

    PS §8.2: the explanation "is not scored". The expected bodies in the
    practice file carry a free-text sentence whose fact ordering is not
    specified, so comparing it would fail for reasons the grader does not
    care about. Everything else in the body is compared exactly.
    """
    if isinstance(obj, dict):
        return {k: strip_unscored(v) for k, v in obj.items() if k != "explanation"}
    if isinstance(obj, list):
        return [strip_unscored(v) for v in obj]
    return obj


def main():
    base = (sys.argv[1] if len(sys.argv) > 1 else os.environ.get("BASE_URL", "")).rstrip("/")
    if not base:
        print("usage: replay_practice.py [base-url]", file=sys.stderr)
        return 2
    if not os.path.exists(PRACTICE):
        print(f"FAIL: practice file missing at {PRACTICE}", file=sys.stderr)
        return 2

    with open(PRACTICE) as fh:
        night = json.load(fh)

    print(f"night {night['night']}  ({len(night['deliveries'])} deliveries) -> {base}")

    status, body = get_json(base + "/health")
    print(f"health -> {status} {body.strip()[:120]}")
    if status != 200:
        print("FAIL: /health did not return 200", file=sys.stderr)
        return 2

    passed = failed = 0
    for dlv in night["deliveries"]:
        event = dlv["event"]
        seq = event.get("seq")
        etype = event.get("type")
        wave = dlv.get("wave", "seq")
        expect_status = dlv.get("status", 200)
        expect_body = dlv.get("body")

        t0 = time.time()
        got_status, got_body = post_json(base + "/decide", event)
        elapsed = (time.time() - t0) * 1000

        label = f"seq={seq} {etype} [{wave}]"
        if got_status != expect_status:
            print(f"FAIL {label}: status {got_status} != {expect_status}")
            print(f"     got:  {got_body.strip()[:400]}")
            print(f"     want: {json.dumps(expect_body)[:400]}")
            failed += 1
            continue

        if expect_body is not None:
            try:
                got_json_obj = json.loads(got_body)
            except json.JSONDecodeError:
                print(f"FAIL {label}: response body is not JSON: {got_body.strip()[:300]}")
                failed += 1
                continue
            if canon(strip_unscored(got_json_obj)) != canon(strip_unscored(expect_body)):
                print(f"FAIL {label}: body mismatch")
                print(f"     got:  {json.dumps(got_json_obj, sort_keys=True)[:600]}")
                print(f"     want: {json.dumps(expect_body, sort_keys=True)[:600]}")
                failed += 1
                continue

        print(f"ok   {label}  ({elapsed:.0f} ms)")
        passed += 1

    print()
    print(f"passed: {passed}   failed: {failed}")
    if failed:
        return 1
    return 0


if __name__ == "__main__":
    sys.exit(main())
