# Endpoint Reference

> The grader calls only these two endpoints (PS §5).
> Status: **complete.** Every row below is a contract we must honour exactly.

| # | Method | Path | Request | Success | Errors |
|---|---|---|---|---|---|
| 1 | GET | `/health` | none | 200 `{"status":"ok"}` | — |
| 2 | POST | `/decide` | one event object (PS §7) | 200, response object (PS §8) | 400 / 409 / 422 (PS §8.4) |

**Auth:** none.
**Content type:** `application/json` in and out.
**Timeouts:** 8 s per `/decide`; 90 s for the first `/health`.

---

## Error catalogue

| Status | Code | Trigger |
|---|---|---|
| 400 | `MALFORMED_JSON` | Body is not valid JSON, or is not a JSON object. |
| 400 | `MISSING_FIELD` | A required field is absent, or present with the value `null`. |
| 400 | `INVALID_FIELD` | Wrong type or impossible value: non-integer or non-positive amount, unknown rail, malformed timestamp, etc. |
| 400 | `UNKNOWN_TYPE` | `type` is not one of the 15 event types. |
| 400 | `UNKNOWN_SESSION` | `session_id` has had no `SESSION_START`. |
| 400 | `UNKNOWN_ACCOUNT` | A money event's `account_id`, or an INTERNAL transfer's `counterparty.account_id`, is not in `config.accounts`. |
| 409 | `PAYLOAD_MISMATCH` | A seq we already have arrives with a different payload. |
| 409 | `STALE_SEQ` | The event arrives after the night moved past its seq without it. |
| 422 | `COMPILATION_FAILED` | A valid `SESSION_START` / `RULES_UPDATE` whose English we cannot compile into rules. |

Body shape for every error: `{"error": "<CODE>"}`. **Status and code are both graded.**

**State effects of an error:**
- A 400 or 409 changes no state, is not stored, and **does not take its seq's turn** —
  the grader may later send a valid event with that seq.
- A 422 **does take its seq's turn** (RL §1.8). A duplicate of it gets 422 again.
- After a failed `SESSION_START` the night exists with its config and accounts but
  **no rules** → every event that reaches the rule engine gets the ruleset default.
- After a failed `RULES_UPDATE` the **previous ruleset stays in force.**

---

## Conventions

| Concern | Value |
|---|---|
| Base path | none — the grader calls `/health` and `/decide` at the root |
| Versioning | none |
| Timestamps | `YYYY-MM-DDTHH:MM:SS+06:00` only, whole seconds, Bangladesh time |
| Amounts | integer Taka, positive, may exceed 32 bits → use `int64` |
| IDs | opaque strings (`S-…`, `A-…`, `C-…`, `X-…`, `D-…`) |
| Pagination | none |
| Filtering / sorting | none |
| Auth | none |
| Rate limits | none stated; bursts of ~30 concurrent requests |
| Time limit per request | 8 s |
| Idempotency | same `seq` + same payload → the stored response, replayed verbatim |
| Concurrency | several nights in flight at once; nights fully isolated |

---

## `GET /health`

**Request** — none.

**Success** — HTTP 200

```json
{"status": "ok"}
```

**Behaviour notes**
- Must answer within 90 s of the grader's first call. A cold start is survivable.
- Must not depend on any other resource.
- No error path is specified; a 2xx with `{"status":"ok"}` is what the grader wants.

---

## `POST /decide`

**Request** — one event object.

```json
{
  "session_id": "S-014",
  "seq": 6,
  "type": "TRANSFER",
  "ts": "2026-12-10T23:20:00+06:00",
  "received_at": "2026-12-10T23:20:03+06:00",
  "customer": { "id": "C-113", "segment": "SALARIED", "age_band": "26-35",
                "account_age_days": 1460, "last_active_days": 1,
                "avg_monthly_out": 30000, "home_geo": "Rajshahi" },
  "account_id": "A-113",
  "amount": 15000,
  "rail": "NPSB",
  "device_id": "D-ff02",
  "geo": "Dhaka",
  "counterparty": { "account_id": "X-771", "bank": "Eastern Bank",
                    "name": "Rakib Traders", "first_seen": null },
  "memo": "invest bonus"
}
```

**Success** — HTTP 200, one of two shapes.

*Non-money event* — every event that is not a money event:

```json
{"decision":"ACK","reason_codes":["NONE"],"matched_rules":[],"actions":[]}
```

*Money event* — money in, money out, or any event that reached the rule engine:

```json
{
  "decision": "HOLD",
  "reason_codes": ["ACCOUNT_TAKEOVER"],
  "matched_rules": ["R-ATO-03"],
  "actions": [],
  "balance_after": 65000,
  "facts": {
    "f.mins_since_sim_swap": 15,
    "counterparty.is_new": true,
    "f.out_count_10m": 0,
    "f.failed_logins_45m": 2
  },
  "explanation": "HOLD by R-ATO-03 (ACCOUNT_TAKEOVER); facts: f.mins_since_sim_swap=15, counterparty.is_new=true, f.out_count_10m=0, f.failed_logins_45m=2."
}
```

**Behaviour notes**

- `decision`: `APPROVE` / `HOLD` / `DECLINE` for money-out; `APPROVE` for money in;
  `ACK` for everything else.
- `reason_codes`: from the matched rules, or one system code. **Order matters.**
  `["NONE"]` when there is nothing to report.
- `matched_rules`: rule ids **in evaluation order**. `[]` if no rule matched.
- `actions`: `[]` or exactly one `{"type":"FREEZE","account_id":"A-113"}`.
- `balance_after`: money events only. Omit otherwise.
- `facts`: the union of facts read by **all enabled rules of the live ruleset**,
  restricted to features and built-in facts. **No `event.*` fields.** `null` for a
  missing value. See `specs/open_questions.md` #2.
- `explanation`: required on every money event, not scored, must be faithful.
- Fields not listed in PS §8.2 are ignored by the grader — do not send extras.

**Pipeline** (PS §10.2), in order, with steps 5–7 always following step 4:

```
1. money in              → APPROVE, ["NONE"], credit
2. frozen account        → DECLINE, ["ACCOUNT_FROZEN"]
3. insufficient funds    → DECLINE, ["INSUFFICIENT_FUNDS"]
4. rule engine           → decision / reasons / matched rules
5. hold capacity         → HOLD becomes APPROVE, ["HOLD_CAPACITY_EXCEEDED"]
6. freeze                → DECLINE + freeze:true → actions:[FREEZE], freeze account
7. apply and store       → money effect, balance_after, store under seq
```

Non-money events skip all of it and return the plain ACK.

---

## Event types → required fields

From PS §7.3. Every listed field is required; `memo` may be absent or null.

| type | Required fields | Class |
|---|---|---|
| `SESSION_START` | `config` | non-money |
| `SESSION_END` | — | non-money |
| `RULES_UPDATE` | `rules` | non-money |
| `LOGIN` | `customer`, `device_id`, `geo`, `success` | non-money |
| `SIM_SWAP` | `customer` | non-money |
| `DEVICE_CHANGE` | `customer`, `old_device_id`, `new_device_id` | non-money |
| `PASSWORD_RESET` | `customer`, `device_id`, `method` | non-money |
| `BENEFICIARY_ADD` | `customer`, `beneficiary` | non-money |
| `ANALYST_VERDICT` | `ref_seq`, `verdict` | non-money |
| `TRANSFER` | `customer`, `account_id`, `amount`, `rail`, `device_id`, `geo`, `counterparty`, `memo`(opt) | money-out |
| `MFS_CASHOUT` | `customer`, `account_id`, `amount`, `agent_id`, `geo`, `memo`(opt) | money-out |
| `CARD_TXN` | `customer`, `account_id`, `amount`, `card_id`, `merchant`, `entry_mode` | money-out |
| `BILL_PAY` | `customer`, `account_id`, `amount`, `biller_category` | money-out |
| `SALARY_CREDIT` | `customer`, `account_id`, `amount`, `source` | money-in |
| `REMITTANCE_IN` | `customer`, `account_id`, `amount`, `source_country` | money-in |

Envelope on every event: `session_id`, `seq`, `type`, `ts`, `received_at`.
