# AGENTS.md

Working notes for anyone — human or agent — picking this repository up. It
records **what has been built and verified so far**, the state of the service in
production, and the constraints that must not be broken while the grading
window is open.

The authoritative documents are:

| Document | What it is |
|---|---|
| `specs/spec.md` | The problem statement, captured verbatim. **The contract.** |
| `specs/endpoints.md` | Request/response shapes and error codes. |
| `specs/open_questions.md` | Every ambiguity, the readings, and the default we implemented. |
| `plan.md` | The build plan. |
| `architecture.md` | The design, as built. |
| `docs/decisions.md` | Decision log — every non-obvious choice and its reasoning. |
| `docs/runbook.md` | Operational procedures. |
| `README.md` | The engineering overview. |

---

## 1. What this is

**Night Watch** — a real-time banking fraud-detection rule engine, built for
Mission 01 (Online Preliminary) of the **RUET CSE Fest 2K27 AI Hackathon**.

Two endpoints, and only two:

| Endpoint | Answer |
|---|---|
| `GET /health` | `200` `{"status":"ok"}` |
| `POST /decide` | One JSON decision per event |

The grader is an opaque black-box harness that runs hidden tests against the
public URL overnight. There is **no partial credit** — a renamed response key
scores the same as a broken service.

## 2. Live status

| | |
|---|---|
| **Live URL** | `https://night-watch-oj1s.onrender.com` |
| **Service** | `night-watch-oj1s` / `srv-dcda518m7kps73b19l00` |
| **Plan** | Render **free**, Docker, `singapore` region |
| **Health** | `GET /health` → `200 {"status":"ok"}` |
| **Practice set** | 7 / 7 deliveries match, replayed against the live URL |
| **Load** | 310 concurrent `/decide` → 310 × HTTP 200, p99 0.71 s, max 0.81 s (contract: 8 s) |
| **Idempotency** | 30 concurrent identical deliveries → one decision, one money effect |
| **Repo** | `github.com/bikash-20/ruet-preli`, branch `main` |

**Grading window: 10 Dec 22:00 → 12 Dec 22:00 BST.** The service must stay up
and warm for 48 hours. The free plan is sufficient — PS §5 says the grader
"waits up to 90 seconds for this before our first night, so cold starts on free
hosting are fine", and PS §12 makes it enforceable.

## 3. Stack

Go 1.26, **standard library only** (`net/http`, `encoding/json`, `sync`,
`sync/atomic`, `golang.org/x/text`). **No database** — all state is in memory,
keyed by `session_id`.

The reasoning is in `docs/decisions.md` under *"Stack: Go, standard library
only, no database"*. In short: the 8-second budget is a hard contract, the
grader measures tail latency under burst load, and every dependency is a
supply-chain and version-drift risk on a 48-hour clock.

## 4. Architecture as built

```
app/
  main.go              entrypoint; binds $PORT
  domain/              decisions, reasons, events, conditions, values — pure types
  feature/             the built-in feature set and its resolver
  rules/               the English rule compiler (deterministic) + LLM fallback
  session/             night state: balances, ledger, ledger holds, freeze, pipeline
  httpapi/             the HTTP boundary: routing, validation, idempotency
```

**The 7-step decision pipeline** (PS §10.2), in `app/session/pipeline.go`:

1. Money coming in → credit, `APPROVE`.
2. Account frozen → `DECLINE ["ACCOUNT_FROZEN"]`.
3. Insufficient funds → `DECLINE ["INSUFFICIENT_FUNDS"]`.
4. The rule engine evaluates the live ruleset.
5. Hold capacity: a final `HOLD` past the hour's capacity becomes `APPROVE`
   with `["HOLD_CAPACITY_EXCEEDED"]`.
6. Freeze: a final `DECLINE` with a freeze rule freezes the account.
7. Apply and store: move the money, set `balance_after`.

Steps 5–7 always follow step 4. Non-money events skip every step and get a
plain `ACK`.

**Rule compiler.** A hand-written recursive-descent parser over RL §1.7's
grammar, with a keyword table. The **reason vocabulary is closed** — "as an
account takeover", "as mule activity", "as a social engineering scam", "as card
testing", "as a dormant reactivation", and "with no fraud reason" for `NONE`.
An undefined keyword compiles to a leaf that is always false; only unparseable
*structure* is a 422 `COMPILATION_FAILED`.

## 5. Constraints — do not break these

1. **The spec is the contract, not the implementation.** Where the statement
   and this codebase disagree, the statement wins.
2. **Exact wire shapes.** Field names, casing, ordering, and presence are
   scored. A renamed key is worth zero. Compare against `specs/endpoints.md`.
3. **No partial credit.** Assume the grader is binary per check.
4. **No external dependency on the request path.** No model API call, no
   database. An API key that expires at 11 PM would cost every rule-based check.
5. **No global lock.** Per-session locks only. The concurrency dimension is 12
   of 100 marks and nights run in parallel.
6. **The service must be warm.** Deploy before 10 PM; a deploy in flight during
   grading risks a window with no ready instance.

## 6. Known open items

These are deliberate, documented, and **not** blocking. Each is recorded in
`specs/open_questions.md` with its readings and default.

| # | Item | Where | Note |
|---|---|---|---|
| 1 | Compiler ordering: the code tries cache → LLM → deterministic; the decision log says deterministic must be primary. | `app/rules/compiler.go` | The LLM path only activates when `COMPILER_MODE` is `hybrid`/`llm` **and** an API key is present. The deployed service has neither, so the live path is deterministic. The docs should be reconciled. |
| 2 | `facts` set: "all enabled rules" vs "rules evaluated up to a stop". | `app/session/pipeline.go` | Implemented as "all enabled rules of the live ruleset" — the literal PS §8.2 reading. The practice night cannot distinguish the two. |
| 3 | `STALE_SEQ` trigger. | `app/httpapi/server.go` | Implemented as: a higher seq **plus** an elapsed `gap_timeout_ms`. A higher seq alone must not reject a lower seq — the out-of-order wave depends on it. |
| 4 | Feature window boundaries (raw timestamps vs minute-truncated). | `app/feature/` | Raw timestamps. "Minutes rounded down" describes the feature *output*, not the window filter. |

## 7. How to work on this

```bash
cd app && go vet ./... && go test -race ./...   # the gate; -race is not optional
```

**`go test -race` is part of the gate, not an extra.** It caught a real data
race that was live in production: the stored-response map was read on the HTTP
fast path *before* the session lock was taken, and written under it. The
symptom — a corrupted map — is silent and rare. The fix gave the map its own
`RWMutex` and made the "opened" flag an `atomic.Bool`.

### Deploying

```bash
bash scripts/deploy.sh          # tests → race detector → deploy → health → practice → latency
bash scripts/deploy.sh --skip-tests
```

`autoDeploy` is `false` in `render.yaml`, so **every code change needs an
explicit deploy**. The live service will not pick it up on its own.

Operational commands are in `docs/runbook.md`.

### Testing philosophy

The practice night (Night 0, 7 deliveries) is the **deploy gate**, not the
verification strategy. It touches none of the nine error codes, no ledger
movement, no analyst verdicts, no freeze, no hold capacity, no idempotent
replay, and no concurrency — those are worth **63 of the 100 marks**.

So `app/httpapi/synthetic_test.go` generates nights shaped like the hidden
tests, and **every generated night declares its expected answer up front** — the
decision, reason codes, matched rules, actions, balance and facts. The test
checks the service against that declaration, so a failure names the broken rule
rather than diffing against a recording. When a generated night fails, decide
from the specification whether the implementation or the expectation is wrong.

### The `explanation` field

`explanation` is **not scored** (PS §8.2: "It is not scored."). The practice
file's expected `explanation` carries a free-text sentence whose fact ordering
is not specified, so `scripts/replay_practice.py` strips the field from both
sides before comparing. Everything else in the body is compared exactly.

## 8. Local facts worth knowing

- **Render CLI v2.43.0.** Blueprint operations are a public alpha:
  `render ea blueprints create|plan|approve`. There is **no**
  `render blueprint launch` — that command does not exist.
- `render services --output json` returns a list of `{"service": {...}}`
  wrappers, not a flat list of services.
- `render logs` requires `--resources`.
- A Blueprint approval can return 409 with "its latest sync is in state
  success; expected created" — that is a **no-op**, not a failure. Re-plan
  instead.
- `render ea blueprints create` needs `--repo`, `--branch`, `--path`, `--name`
  and `--auto-sync=false`.
- The CLI's `services create` cannot set `dockerfilePath`; the Blueprint is
  the source of truth and can.

## 9. If something breaks

1. `curl -sS -o /dev/null -w '%{http_code}\n' "$URL/health"` — is it up?
2. `render logs --resources srv-dcda518m7kps73b19l00 --limit 200` — what
   failed, and how long did it take?
3. `BASE_URL="$URL" bash scripts/run_practice.sh` — does the contract still
   hold against the live URL?
4. `python3 scripts/decide_loadtest.py "$URL" --bursts 10 --events 30` — is it
   still inside the 8-second budget?
5. Reproduce locally: `bash scripts/run_practice.sh`.

The symptom table is in `docs/runbook.md`.

## 10. Conventions

- Go doc comments on exported identifiers; comments explain **why**, not what.
- Errors are typed at the boundary: the HTTP layer maps domain outcomes to
  `apiError` values, and nothing else writes a status code.
- No third-party dependencies without a recorded decision in
  `docs/decisions.md`.
- Commits are pushed to `main` as they are made.
