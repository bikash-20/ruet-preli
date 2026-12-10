# Implementation Plan — Night Watch

> **Target:** RUET CSE Fest 2K27, AI Hackathon, Mission 01 (Online Preliminary).
> **Deliverable:** a publicly deployed HTTPS service that the grader streams simulated
> banking nights at, graded field-by-field across 9 dimensions totalling 100 marks.
> **Hard constraints:** 8 s per `/decide`, 90 s health readiness, 48-hour uptime from
> 10 Dec 22:00 BST to 12 Dec 22:00 BST.
>
> Status: specification captured, stack decision pending.
> Last updated: 2026-12-10

---

## 0. Problem in one paragraph

We are the bank's real-time fraud engine. The grader sends us the events of many
independent simulated nights — logins, SIM swaps, transfers, card payments, salary
credits, analyst verdicts — delivered **out of order, duplicated, and sometimes
never**. Each night carries a **ruleset written in natural English** that can be
replaced mid-night. For every event we must return exactly one JSON response:
a decision (`APPROVE` / `HOLD` / `DECLINE` / `ACK`), the reason codes, the rules that
matched, any `FREEZE` action, the resulting balance, and the **facts** the live rules
read. The service keeps per-night state: balances, holds, freezes, and full event
history, so that any feature can be computed over "everything that already happened
tonight".

Three things make this hard, and they map directly onto the scoring dimensions:
the **English rule compiler** (Rule engine, 14), the **40 feature implementations**
(Facts & features, 18), the **out-of-order/gap machinery** (Out-of-order, 12), and
the **money ledger** (Ledger 10, Consequences 12).

## 1. Inputs

| Input | Status |
|---|---|
| Problem statement (PS) | ✅ Captured — `specs/spec.md` §1–14 |
| Rule Language (RL) | ✅ Captured — `specs/spec.md` RL §1–2 |
| Practice night P-03 | ✅ In `problem_set/Night_Watch_Night_0.json` |
| Ambiguity register | ✅ `specs/open_questions.md` (30 entries) |
| Deployment target | ✅ Render |
| Render CLI | ✅ v2.31.0 at `/opt/homebrew/bin/render` |
| Render auth | ⬜ `render login` required |
| LLM API key (if the hybrid parser is chosen) | ⬜ user decision |

## 2. Scoring analysis — where the marks actually are

| Dimension | Marks | What it needs |
|---|---|---|
| **Facts & features** | 18 | All ~45 features correct, and the right *set* of facts reported |
| **Rule engine** | 14 | English → condition compilation, correct operator/boundary handling, evaluation order, stop flag |
| **Concurrency** | 12 | Several nights in flight; no cross-talk; no deadlock; no double-spend |
| **Out-of-order handling** | 12 | Gap buffering, `STALE_SEQ`, correct ordering by seq |
| **Consequences (Taka)** | 12 | Correct decisions ⇒ correct Taka; also depends on the ledger |
| **Ledger** | 10 | Balances, holds/reservations, releases, captures, INTERNAL credits |
| **Idempotency** | 9 | Duplicate delivery → identical stored response; `PAYLOAD_MISMATCH` |
| **Validation** | 7 | The 8 error codes, exact status + body |
| **Isolation** | 6 | Nights fully isolated |

**Derived priorities.** Facts & features + rule engine = 32 marks and are
*entirely* about correctness of the rule compiler and feature engine. Concurrency +
out-of-order + idempotency = 33 marks and are about **session state management**,
not clever algorithms. Ledger + consequences = 22 marks and are about the money
pipeline. Validation + isolation = 13 marks and are nearly free if the state model
is right.

This says the plan: **get the state machine and the rule/feature engine right, and
the rest follows.** Notably, no dimension requires an LLM, a database, or a
distributed system.

## 3. Architecture

```
Client ──HTTPS──► Render edge ──► Go service (single container)
                                        │
                                        └── in-memory per-session state
                                            (no database required)
```

### 3.1 Stack decision

**Go.** Rationale:

- The 8-second budget is generous, but the service must survive 48 hours and handle
  ~30 concurrent requests across several nights — trivial for Go.
- **No database.** All state is per-`session_id`, lives only for the duration of the
  evaluation window, and is never queried across sessions. A database would add
  latency, connection-pool failure modes, and a Render Postgres connection cap to
  manage, for no benefit. In-memory state with a per-session mutex is simpler,
  faster, and has no failure mode at 3 AM on the 11th.
- A compiled binary on a distroless base starts in ~1 s. The grader allows 90 s for
  readiness, so even a cold start is safe — but we should not lean on that.
- Deterministic behaviour: the same night always produces the same responses, which
  the spec requires.

**Rejected: LLM-based rule compilation.** The spec permits it, but (a) it adds a
network dependency inside the 8-second budget, (b) it makes responses
non-deterministic, which the spec explicitly forbids ("Given the same night, a correct
service always produces the same responses"), and (c) RL §1.7 pins the wording
grammar tightly enough that a deterministic parser can cover it. **Rejected: local
model.** Same non-determinism, plus model hosting cost on a small instance.

**Fallback:** if the deterministic parser provably cannot handle a hidden ruleset's
wording, an LLM fallback path can be added *behind* the deterministic one, used only
when the parser raises an "unrecognised phrase" error. This keeps determinism for
everything the parser handles and confines the fallback to the rare case. It is
Phase 6, not Phase 1.

### 3.2 Package layout

```
app/
  main.go            entrypoint: config, router, graceful shutdown
  httpapi/
    handler.go       POST /decide, GET /health
    decode.go        strict JSON decoding into typed events
    encode.go        response encoding
  domain/
    types.go         Event, Response, Rule, Condition, Value
    ruleset.go       compiled ruleset, ordering, evaluation
    compile.go       English → Condition  (the rule compiler)
    features.go      the ~45 feature implementations
    facts.go         built-in facts + event.<path> resolution
    ops.go           operator semantics (strict types, missing handling)
    pipeline.go      PS §10.2 decision pipeline
    ledger.go        balances, holds, freezes, INTERNAL credits
    verdict.go       PS §10.4 analyst verdicts
  session/
    manager.go       session registry, per-session mutex
    night.go         one night's state: history, ledger, ruleset, seq bookkeeping
```

Dependency direction: `httpapi → domain ← session`. `domain` imports nothing from
`httpapi`, so the entire rule engine and pipeline are unit-testable without a server.

## 4. Phases

### Phase 1 — Spec capture ✅ COMPLETE

- [x] Transcribe PS and RL into `specs/spec.md`
- [x] Build the ambiguity register `specs/open_questions.md` (30 entries)
- [x] Resolve the `facts` set question against practice-night evidence
- [x] Record the practice night's exact expected outputs
- [x] Write `specs/endpoints.md` as the endpoint/error checklist

**Exit criterion:** every rule in the grader's contract has a written home. ✅

### Phase 2 — Domain core (types, operators, facts) — *estimated 3–4 h*

No HTTP, no concurrency. This is the foundation everything else sits on.

- [ ] `Value` type that carries JSON's strict type distinctions: string, integer
      (int64), bool, null, array. **Booleans are not numbers** (RL §1.4).
- [ ] Operator semantics exactly per RL §1.4:
      - `eq`/`neq` — exact, case-sensitive, no trimming; type-strict
      - `gt`/`gte`/`lt`/`lte` — fact must be a number
      - `in`/`not_in` — empty array: `in` false, `not_in` true; type-strict per element
      - `contains_any` — NFC normalise + lowercase **both sides**; fact must be a string
      - `is_missing` — fact missing or null
      - **Every operator except `is_missing` yields false for a missing/null/
        wrong-typed fact, including `neq` and `not_in`.**
- [ ] `event.<path>` resolution: dotted path into the current event; absent or null
      → missing; `""` → present; unaddressable array → missing.
- [ ] Built-in facts with their availability rules (PS/RL Appendix A.2).
- [ ] Unit tests for every operator against the spec's own examples, including the
      "the number 1 never equals true" case.

**Exit criterion:** `go test ./domain/...` green, with a test per operator and a
test per missing/type-mismatch rule.

### Phase 3 — The rule compiler (English → Condition) — *estimated 6–8 h*

**This is the highest-risk component in the project and the one the practice night
cannot fully validate.** RL §1.7 fixes the grammar tightly; the parser must be
built against that grammar, not against the three example texts.

- [ ] **Tokenizer**: split on word boundaries; keep quoted strings intact (open text
      values are in double quotes, exactly, with Bangla preserved); keep numbers
      intact; lowercase only for keyword matching, never for values.
- [ ] **Phrase → keyword matcher**: a table of surface phrases per keyword.
      Built from the RL §2 keyword table's *Meaning* column, not the keyword itself.
      Priority: longest phrase wins; a phrase must match exactly one keyword
      (the spec guarantees the desk is unambiguous — "with enough detail that exactly
      one keyword of the table fits").
      - "the number of outgoing payments (transfers, MFS cash-outs, card payments or
        bill payments) from the same account in the 10 minutes before this one" →
        `f.out_count_10m`
      - "failed to log in … times in the 45 minutes before this event" →
        `f.failed_logins_45m`
      - "their SIM was swapped … minutes ago or less" → `f.mins_since_sim_swap`
      - "a payee this customer has never paid before" → `counterparty.is_new`
- [ ] **Boundary words** (RL §1.7): `gte` ← "or more", "at least", "no less than";
      `lte` ← "or less", "no more than", "at most"; `gt` ← "more than"; `lt` ←
      "less than", "under", "below". **Vague words** ("around", "about", "up to",
      "between") are *not* valid boundaries — the spec lists them under `lt`, which is
      itself a trap; see `specs/open_questions.md`.
- [ ] **Grouping parser**: `all` ← "and", "both … and …", "all of these: …",
      "three things: …"; `any` ← "either … or …", "any one of these: …",
      "or" inside a group; `not` ← "it is not the case that …", "is not", "is
      something other than" (→ `neq`), "is none of" (→ `not_in`).
- [ ] **Outcome parser**: decision word (`approve`/`hold`/`decline`), reason phrase
      ("as an account takeover", …), optional freeze ("and freeze the account"), and
      the mandatory stop flag ("don't check any further rules" → true, "keep checking
      the rest" → false). **The stop flag is always said** — its absence is a
      compile failure, not a default.
- [ ] **Value parsing**: numbers in digits exactly as written; quoted strings for open
      text values; enum values possibly in plain words ("sent by RTGS" → `"RTGS"`,
      "elderly customers" → `"ELDERLY"`, "aged 60 or more" → `"60+"`); explicit types
      ("the number 1", "the string \"7000\"").
- [ ] **Rule splitting**: split a ruleset into rules by `id` (each rule has its own
      text — the *whole* rule is one text, condition + outcome + stop).
- [ ] **Compile failure** → `422 COMPILATION_FAILED`, with the ruleset **not**
      installed (PS/RL §1.8: previous ruleset stays in force; a failed
      `SESSION_START` leaves the night with **no rules**, so every event gets the
      default).
- [ ] **Unit tests**: the two practice-night rulesets must compile to exactly the
      JSON in RL §1.7 (byte-for-byte on the condition trees), plus hand-written
      variants of every phrasing in RL §1.7.

**Exit criterion:** the RL §1.7 example compiles to the documented condition trees;
a corpus of paraphrase variants compiles correctly.

### Phase 4 — Features engine — *estimated 5–6 h*

~45 features. Implement each exactly per RL §2, driven by a shared pattern so the
window semantics are applied identically everywhere.

- [ ] **Shared feature evaluation model**:
      - Iterate the night's **history** (all valid, non-duplicate, processed events,
        in seq order) — never "events after this one".
      - Window filter: `past.ts >= t - W*60s && past.ts <= t` (both ends included).
      - Key filter: the past event must share the current event's value at the
        feature's key (account / customer / card / device / payee account). **A
        current event with no value at the key matches nothing.**
      - "Current event counts" applies to exactly 7 features (Appendix A.4).
      - Distinct counting compares **values including their types** — a string "1"
        and the integer 1 are different values.
- [ ] Counts (`f.out_count_{N}m`, `f.failed_logins_{N}m`, `f.bills_20m`, …)
- [ ] Sums (`f.out_sum_{N}m`, `f.out_sum_30m_inc`, `f.cust_amt_60m`,
      `f.out_new_sum_90m`) — skip events without `event.amount`; `int64` throughout
- [ ] Maxima (`f.card_max_30m`, `f.card_max_120m`, `f.cash_max_45m`,
      `f.tr_max_60m`) — **missing** (null) when nothing qualifies
- [ ] Distinct-value counts (`f.agents_90m`, `f.payers_60m`, `f.senders_15m`, …)
- [ ] Latest-event features (`f.last_memo`, `f.last_out_memo`, `f.last_reset_method`,
      `f.new_device`) — latest by ts; missing if the event has no such field
- [ ] Minutes-since features (`f.mins_since_sim_swap`, `f.mins_since_login`, …) —
      whole minutes, **rounded down**, from the latest matching earlier event
- [ ] **Feature → fact resolution**: a feature's value depends on the *current
      event's* key. `f.out_count_10m` on a non-transfer money-out event has no
      account key… (resolved per open question #15)
- [ ] Table-driven test suite: for each feature, a hand-built history and the
      expected value, including the "current event counts" and "missing" cases.

**Exit criterion:** every feature has ≥ 3 unit tests (counts / sums / maxima
families), and the practice night's `f.out_count_10m`=0, `f.failed_logins_45m`=2,
`f.mins_since_sim_swap`=15 come out right.

### Phase 5 — Session state & the decision pipeline — *estimated 5–6 h*

- [ ] **Session registry**: `map[session_id]*Night`, `sync.RWMutex` on the map, one
      `sync.Mutex` per session. **Nights are fully isolated** — nothing shared but
      the map itself.
- [ ] **Night state**:
      - `accounts`: account_id → {customer_id, balance (available), frozen bool}
      - `history`: ordered list of processed events (for features)
      - `responses`: seq → stored response (for idempotency and analyst verdicts)
      - `holds`: seq → open hold {amount, account_id, reserved bool}
      - `ruleset`: the compiled ruleset currently in force
      - `confirmedFraud`: set of payee account_ids marked fraud
      - `holdUsage`: map[dhakaHour]int
      - `seqState`: highest processed seq, its wall-clock time, pending buffer
- [ ] **Pipeline** (PS §10.2), exactly the seven steps in order, with steps 5–7
      always following step 4.
- [ ] **Ledger**:
      - money in → credit (even if frozen)
      - APPROVE money-out → debit
      - HOLD money-out → reserve (balance already reduced)
      - DECLINE → no change
      - INTERNAL + APPROVE → credit the receiver immediately
      - INTERNAL + HOLD → credit only on a later LEGIT verdict
- [ ] **Hold capacity**: bucket by the Dhaka hour of the event's `ts`; a final HOLD
      consumes capacity; a HOLD downgraded to APPROVE at step 5 does **not**;
      capacity never returns within the hour, even on release.
- [ ] **Freeze**: set on the source account; blocks all later money-out; money in is
      unaffected; cannot be undone.
- [ ] **Analyst verdicts** (PS §10.4): release on FRAUD, capture on LEGIT, no money
      effect in every other case; a FRAUD verdict on a transfer marks the payee as
      confirmed fraud from then on.
- [ ] **Balance correctness**: `balance_after` = available balance after the event.

**Exit criterion:** a ledger-focused test suite that replays a scripted night and
asserts the balance after every step, including the hold/release/capture cycle.

### Phase 6 — HTTP layer, ordering, idempotency, validation — *estimated 4–5 h*

- [ ] `GET /health` → `{"status":"ok"}`, 200, no auth, no dependencies.
- [ ] `POST /decide` → decode, validate, dispatch, encode.
- [ ] **Validation** (PS §8.4) with the exact eight codes. Order of checks:
      parse → envelope present → type known → session known → type-specific fields
      present → values valid → account known.
      - `MALFORMED_JSON`, `MISSING_FIELD`, `INVALID_FIELD`, `UNKNOWN_TYPE`,
        `UNKNOWN_SESSION`, `UNKNOWN_ACCOUNT` → 400
      - `PAYLOAD_MISMATCH`, `STALE_SEQ` → 409
      - `COMPILATION_FAILED` → 422
- [ ] **Out-of-order handling**:
      - seq arrives out of order (lower than the highest processed) → buffer it and
        wait for the missing seq, up to `gap_timeout_ms`
      - gap timeout expires → the missing seq is given up; a later arrival is
        `STALE_SEQ`
      - a higher seq arriving while a lower one is pending → hold the *higher* one
        too, so ordering is never violated
      - **a higher seq alone must not make a lower seq stale** (the practice night's
        ooo wave proves this)
- [ ] **Idempotency**:
      - same seq + same payload → replay the stored response verbatim
      - same seq + different payload → `409 PAYLOAD_MISMATCH`, no state change
      - a 422 also occupies its seq (RL §1.8) — a duplicate of it gets 422 again
- [ ] **Facts reporting set**: the union of facts read by **all enabled rules** of
      the live ruleset, restricted to features and built-in facts (no `event.*`),
      with `null` for missing values. Per open question #2.
- [ ] **Response encoding**: exact field set, exact enum casing, `reason_codes`
      ordering mirrors `matched_rules`.
- [ ] **`explanation`**: required on money events, not scored, but must be faithful.
      Format it from the matched rules and the fact values.

**Exit criterion:** `POST /decide` on the practice night reproduces all 7 expected
responses byte-for-byte.

### Phase 7 — Concurrency hardening — *estimated 2–3 h*

- [ ] Per-session mutex; no global lock on the hot path.
- [ ] The **duplicate-request race**: two concurrent deliveries of the same seq must
      produce one stored response and two identical replies. Solve by computing
      under the session lock and replaying from the store.
- [ ] The **same-account race**: two concurrent transfers from one account must not
      both pass the funds check. The lock must cover check-then-debit atomically.
- [ ] **Deadlock audit**: one lock (the session mutex), no nested locking, no
      channel held across a lock acquisition.
- [ ] Load test: 30 concurrent requests across several nights; assert no 5xx, no
      deadlock, and p99 well under 8 s.

**Exit criterion:** the race tests pass under `-race`.

### Phase 8 — Verification — *estimated 3–4 h*

- [ ] `scripts/run_practice.sh` replays the practice night in **delivery order**
      (including the out-of-order wave) against a local instance, comparing status
      and body exactly.
- [ ] A **synthetic night generator** that builds nights exercising:
      - every error code
      - out-of-order arrivals, duplicates, stale seqs, dropped events
      - holds → analyst verdicts (FRAUD and LEGIT)
      - INTERNAL transfers
      - freezes
      - hold-capacity exhaustion
      - mid-night `RULES_UPDATE`
      - multiple concurrent nights
      This is where the hidden-test marks are won; the practice night covers almost
      none of it.
- [ ] Property tests: the same night delivered in different orders produces the
      same per-seq responses (except where the spec says otherwise).
- [ ] `scripts/loadtest.sh` against the deployed URL.

**Exit criterion:** practice night 100%; synthetic suite green; no unexplained
failures.

### Phase 9 — Deployment (Render) — *estimated 2–3 h*

- [x] `render.yaml` blueprint drafted
- [x] `infra/Dockerfile` (multi-stage, distroless)
- [x] `scripts/deploy.sh` wired to the real Render CLI
- [ ] `render login`
- [ ] `render services create --runtime docker --plan starter --region singapore
      --num-instances 1 --health-check-path /health`
      - **The plan must not sleep.** The grader allows 90 s for readiness, so a
        free-tier sleep is survivable *for the first night*, but a service that
        sleeps between nights risks a 502 on the first request of the next night.
        **Use a paid instance with 1 instance.** If only free tier is available,
        add a self-keepalive poll (the spec's own "small free-tier instance is
        enough if our code is efficient" suggests they expect this).
      - **No database.** Nothing to provision; the service is stateless across
        restarts *within* the window — but a **restart loses all in-flight night
        state**. If Render restarts the service mid-window, the night in progress
        is lost. Mitigate: paid instances don't auto-restart, but deploys do. **Never
        deploy during the grading window.**
- [ ] Verify the public URL, then re-run the practice set against it
- [ ] Record the URL in `infra/public-url.txt`
- [ ] Submit the base URL + GitHub repo through the form before 10 PM

**Exit criterion:** the live URL passes the practice set and the load test.

## 5. Risk register

| # | Risk | Impact | Mitigation |
|---|---|---|---|
| R1 | **Rule compiler can't parse a hidden ruleset's wording** | Rule engine (14) + facts (18) + consequences (12) = 44 marks at risk | Build the parser against the RL §1.7 grammar, not the 3 example texts. Keep an **LLM fallback** behind the deterministic parser for unrecognised phrases. Log every unrecognised phrase to stderr so a live failure is diagnosable. |
| R2 | **`facts` set is wrong** | Up to 18 marks | Resolved against practice evidence (#2). If live evidence contradicts it, one-line change in `collectFacts`. |
| R3 | **Out-of-order / stale-seq semantics wrong** | 12 + 9 marks | Derive from the practice night's ooo wave; make the gap logic explicit and unit-tested. |
| R4 | **Money ledger drifts** (holds, releases, INTERNAL credits) | Ledger 10 + Consequences 12 | One ledger module, one place that mutates balances, exhaustive unit tests on the hold/release/capture cycle. |
| R5 | **Concurrency bug double-spends or double-stores** | Concurrency 12 | Per-session lock covering check-then-act; `-race` in CI; concurrent duplicate test. |
| R6 | **Service sleeps or restarts during the 48-hour window** | Catastrophic — every check on every night | Paid instance, 1 instance, no auto-deploy. Deploy only before 10 PM on the 10th. Verify uptime the morning of the 11th and the 12th. |
| R7 | **8-second budget exceeded** (e.g. a request waits on a missing seq) | Every check on that event fails | The wait is bounded by `gap_timeout_ms` (1500 ms). Add a hard 7.5 s internal deadline that returns a best-effort answer rather than timing out. |
| R8 | **Feature values computed against the wrong history** | 18 marks | The history is the single source of truth: a session-owned ordered slice, appended once on process. Features never re-derive history. |
| R9 | **Renderer platform surprise** (build failure, wrong health path, wrong port) | Deployment blocked | `render.yaml` validated before 10 PM; smoke-test the public URL the moment it is up. |
| R10 | **Strict-type bugs** (bool vs int, string "1" vs 1) | Silent wrong facts | One `Value` type with no implicit conversions; explicit type checks per operator. |

## 6. Timeline

| When | What |
|---|---|
| 10 Dec, 18:00–19:30 | Phase 2 (domain core) + Phase 3 (rule compiler) start |
| 10 Dec, 19:30–21:00 | Phase 3 complete, Phase 4 (features) start |
| 10 Dec, 21:00–22:30 | Phase 4 + Phase 5 |
| 10 Dec, 22:30–23:30 | Phase 6 + 7 |
| 10 Dec, 23:30–00:30 | Phase 8 verification |
| 10 Dec, 00:30–01:30 | Phase 9 deployment, smoke test, **submit before 10 PM on the 10th** |
| 10 Dec → 12 Dec | **No deploys.** Monitor only. |

> The deadline is **10 PM on 10 December**, which is ~4 hours from the statement
> release. The plan above is aggressive. **If the compiler is not solid by 21:00,
> the fallback is to compile with the LLM path and accept the determinism cost** —
> a working service with the LLM path scores far better than a perfect service that
> was never deployed.

## 7. Open questions needing a ruling

| # | Question | Recommendation |
|---|---|---|
| Q1 | Deterministic parser only, or deterministic + LLM fallback? | Build deterministic first; add the fallback if time permits. The fallback is strictly additive. |
| Q2 | Is an LLM API key available for that fallback? | Ask the user. Not needed for the deterministic path. |
| Q3 | Render paid instance available, or free tier only? | Determines the uptime strategy (paid vs keepalive). Ask the user. |
| Q4 | Region — Singapore vs Oregon? | Singapore is closer to Dhaka and the grader; lower latency. Default Singapore. |

## 8. Definition of done

- [ ] `GET /health` → 200 `{"status":"ok"}` on the public URL
- [ ] `POST /decide` returns the practice night's 7 expected responses byte-for-byte
- [ ] The synthetic night suite is green (errors, ordering, idempotency, ledger,
      verdicts, freezes, capacity, rules updates, concurrency)
- [ ] Every operator, every feature, and every error code has unit tests
- [ ] `go test -race ./...` is green
- [ ] p99 latency under 8 s at 30 concurrent requests
- [ ] The service is deployed on a non-sleeping Render instance and stays up for the
      full 48-hour window
- [ ] The base URL is submitted before 10 PM on 10 December
