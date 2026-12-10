#!/usr/bin/env python3
"""Wave-aware HTTP runner for app/testdata/monster_suite.json.

Replays all 22 adversarial nights (including concurrent OOO bursts, parallel
session isolation groups, and late-arrival gap-timeout delays) against any
running Night Watch URL (local or live Render). Uses unique session ID suffixes
so repeated runs against a long-lived server never collide with prior sessions.
"""
from __future__ import annotations

import concurrent.futures
import copy
import json
import sys
import time
import urllib.error
import urllib.request
import uuid
from pathlib import Path


def post_event(base_url: str, event: dict, timeout: float = 8.0) -> tuple[int, dict]:
    body = json.dumps(event, ensure_ascii=False).encode("utf-8")
    req = urllib.request.Request(
        f"{base_url.rstrip('/')}/decide",
        data=body,
        headers={"Content-Type": "application/json"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=timeout) as resp:
            return resp.status, json.loads(resp.read().decode("utf-8"))
    except urllib.error.HTTPError as exc:
        raw = exc.read().decode("utf-8")
        return exc.code, json.loads(raw)


def normalize_body(body: dict) -> dict:
    out = copy.deepcopy(body)
    out.pop("explanation", None)
    facts = out.get("facts")
    if facts is None or facts == {}:
        out.pop("facts", None)
    return out


def assert_delivery(night_id: str, delivery: dict, status: int, got: dict) -> list[str]:
    errs: list[str] = []
    seq = delivery["event"].get("seq")
    want_status = delivery["status"]
    want_body = delivery["body"]
    if status != want_status:
        errs.append(
            f"{night_id} seq={seq}: status={status}, want={want_status} body={json.dumps(got)}"
        )
        return errs
    if "explanation" in want_body:
        exp = got.get("explanation")
        if not isinstance(exp, str) or not exp.strip():
            errs.append(f"{night_id} seq={seq}: missing non-empty explanation")
    g_norm = normalize_body(got)
    w_norm = normalize_body(want_body)
    if g_norm != w_norm:
        errs.append(
            f"{night_id} seq={seq}: mismatch\n  got : {json.dumps(g_norm, sort_keys=True)}\n  want: {json.dumps(w_norm, sort_keys=True)}"
        )
    return errs


def rewrite_session(delivery: dict, suffix: str) -> dict:
    ev = copy.deepcopy(delivery["event"])
    if "session_id" in ev and ev["session_id"]:
        ev["session_id"] = f"{ev['session_id']}-{suffix}"
    return ev


def run_night(base_url: str, night: dict, run_suffix: str) -> tuple[str, list[str], float]:
    t0 = time.monotonic()
    night_id = night["night"]
    deliveries = night["deliveries"]
    waves = night.get("waves", [])
    errors: list[str] = []

    i = 0
    while i < len(deliveries):
        d = deliveries[i]
        if d.get("wave") == "ooo" and d.get("block") is not None:
            block_id = d["block"]
            j = i
            by_seq: dict[int, dict] = {}
            while (
                j < len(deliveries)
                and deliveries[j].get("wave") == "ooo"
                and deliveries[j].get("block") == block_id
            ):
                by_seq[deliveries[j]["event"]["seq"]] = deliveries[j]
                j += 1

            order = (
                waves[block_id]["order"]
                if 0 <= block_id < len(waves) and waves[block_id].get("order")
                else [deliveries[k]["event"]["seq"] for k in range(i, j)]
            )
            stagger = 0.05 if len(order) <= 5 else 0.005

            def send_ooo(idx: int, seq: int) -> tuple[dict, int, dict]:
                if idx > 0:
                    time.sleep(idx * stagger)
                deliv = by_seq[seq]
                st, body = post_event(base_url, rewrite_session(deliv, run_suffix))
                return deliv, st, body

            with concurrent.futures.ThreadPoolExecutor(max_workers=len(order)) as pool:
                futs = [pool.submit(send_ooo, idx, seq) for idx, seq in enumerate(order)]
                for fut in futs:
                    deliv, st, body = fut.result()
                    errors.extend(assert_delivery(night_id, deliv, st, body))
            i = j
            continue

        delay_ms = d.get("delivery_delay_ms", 0)
        if delay_ms > 0:
            wait = (delay_ms / 1000.0) - (time.monotonic() - t0)
            if wait > 0:
                time.sleep(wait)

        st, body = post_event(base_url, rewrite_session(d, run_suffix))
        errors.extend(assert_delivery(night_id, d, st, body))
        i += 1

    return night_id, errors, time.monotonic() - t0


def main() -> int:
    if len(sys.argv) < 2:
        print("Usage: python3 scripts/run_monster_suite.py <BASE_URL> [SUITE_JSON]", file=sys.stderr)
        return 2
    base_url = sys.argv[1]
    suite_path = Path(sys.argv[2]) if len(sys.argv) > 2 else Path("app/testdata/monster_suite.json")
    suite = json.loads(suite_path.read_text(encoding="utf-8"))
    run_suffix = uuid.uuid4().hex[:6]

    standalone: list[dict] = []
    groups: dict[str, list[dict]] = {}
    for n in suite["nights"]:
        pg = n.get("test_meta", {}).get("parallel_group")
        if pg:
            groups.setdefault(pg, []).append(n)
        else:
            standalone.append(n)

    total_errors = 0
    total_nights = 0

    for n in standalone:
        nid, errs, elapsed = run_night(base_url, n, run_suffix)
        total_nights += 1
        if errs:
            total_errors += len(errs)
            print(f"FAIL {nid} ({elapsed:.2f}s):")
            for e in errs:
                print(f"  {e}")
        else:
            print(f"PASS {nid} ({elapsed:.2f}s) - {n.get('test_meta', {}).get('name', '')}")

    for pg, nights in groups.items():
        with concurrent.futures.ThreadPoolExecutor(max_workers=len(nights)) as pool:
            futs = [pool.submit(run_night, base_url, n, run_suffix) for n in nights]
            for fut in futs:
                nid, errs, elapsed = fut.result()
                total_nights += 1
                if errs:
                    total_errors += len(errs)
                    print(f"FAIL {nid} [group={pg}] ({elapsed:.2f}s):")
                    for e in errs:
                        print(f"  {e}")
                else:
                    print(f"PASS {nid} [group={pg}] ({elapsed:.2f}s)")

    print(f"\nMonster Suite summary: {total_nights} nights, {total_errors} mismatches.")
    return 0 if total_errors == 0 else 1


if __name__ == "__main__":
    raise SystemExit(main())
