# Architecture

> Status: stack decided (Go, no database). Platform confirmed (Render).

## Runtime

| Item | Choice | Rationale |
|---|---|---|
| Language / runtime | **Go 1.23** | Static binary, sub-second cold start, no runtime to patch mid-grading, first-class concurrency primitives for per-session locking, trivial container image (~15 MB). |
| Framework | **net/http (stdlib)** | Two endpoints. A framework buys routing we do not need and adds a dependency surface to a service graded on exact wire behaviour. |
| Database | **None** | See "Why no database" below. |
| Deployment platform | **Render** | Confirmed. Docker web service, persistent public hostname, no tunnel expiry. |
| Public URL | _TBD_ | `*.onrender.com`; recorded in `infra/public-url.txt`. |

## Why no database

The spec is explicit (PS §10.4, PS §6): a night's state is the config, the ruleset,
the balances, the ledger, the held reservations, and the stored responses — and it
lives for the duration of that night. "Several of our nights run at the same time"
and nights are "fully isolated": nothing is ever queried across sessions.

That makes every byte of state reachable only through a `session_id` key. A database
would add a network hop inside the 8-second per-request budget, a connection pool to
size against Render's cap, a schema to migrate, and a failure mode (unreachable DB)
that is invisible in local testing — in exchange for durability we do not need,
because the grader creates a fresh night per test and never resumes one.

State therefore lives in memory, keyed by `session_id`, in a registry of per-session
objects. Two things follow, and both are deliberate:

- **Eviction.** Sessions are removed when they are closed (`SESSION_END`) and by a
  TTL sweep for nights that never send one. Without eviction a long-lived instance
  would grow without bound; with it, the working set stays at the handful of nights
  in flight.
- **Restart = amnesia.** A redeploy mid-window drops in-flight nights. The grader
  opens a night, sends `SESSION_START`, and works within it; it does not resume a
  night across a deploy. We accept this over the operational cost of durable state.

The one thing that must survive a restart is readiness, not data: `GET /health` must
answer within 90 s of the first call, which a sub-second-starting binary does easily.

## Service shape

```
Client -> HTTPS (TLS terminated at Render's edge) -> [Go container] -> [in-memory session registry]
```

One process. No sidecars, no broker, no cache tier.

## Layers

```
app/
  main.go        composition root: config, routes, shutdown
  httpapi/       transport: routing, decoding, validation, error mapping, logging
  domain/        pure logic: facts, features, operators, conditions, decisions
  rules/         the English -> Condition compiler
  session/       per-night state: ledger, balances, ruleset, idempotency, ordering
  feature/       feature computation over a session's history
```

Dependency direction: `httpapi -> session -> domain`, with `rules` and `feature`
depending only on `domain`. The domain layer knows nothing about HTTP, so the rule
engine, the operators, and the ledger are testable without a server.

The critical distinction is between `domain` (pure) and `session` (stateful).
`domain` answers "what does this rule say about this event, given this history".
`session` owns the mutation. Nothing below `session` mutates anything.

## The two pieces of hard logic

Everything else in this service is plumbing. Two components carry the score, and
they are deliberately isolated so they can be tested exhaustively in isolation.

### 1. The rule compiler (`rules`)

Rules arrive as English prose. RL §1.7 fixes the grammar; RL §1.8 says a ruleset
that cannot be compiled must be answered with 422 `COMPILATION_FAILED`.

The compiler is a deterministic, hand-written recursive-descent parser over a
token stream. It is **not** an LLM call, for reasons that are about grading rather
than engineering taste:

- **Determinism.** The grader may send the same ruleset more than once and expect
  the same answer. A non-deterministic compiler produces a 422 where a 200 was
  expected, and there is no way to debug it after the window closes.
- **Latency.** The 8-second budget covers compilation. A network call to an LLM
  would consume most of it and fail open under burst load.
- **Availability.** An API key that expires or rate-limits at 11 PM costs every
  rule-based check in the scoring matrix.

RL §1.6 #5 also settles the hard case that an LLM would handle badly: a rule may
mention something the keyword table does not define. That is *not* a compile
failure — it compiles, and the resulting leaf evaluates to false. Only unparseable
structure fails.

### 2. The feature engine (`feature`)

~45 features over the night's history, each with a defined window (RL §1.6). These
carry 18 of the 100 marks — the largest single dimension — and several of them
(windowed counts, "distinct counterparties", "minutes since") are where an
off-by-one silently produces a wrong answer that still looks plausible.

The features are computed from a per-session history index rather than by scanning
raw events: the history is append-only and the queries are windowed counts, so the
session keeps the small derived counters it needs.

## Cross-cutting concerns

### Errors
Every failure path returns the spec's exact error shape, `{"error": "<CODE>"}`.
One mapper builds it; no hand-rolled error JSON at call sites. Status and code are
decided together in one place, so they can never drift. The catalogue is nine
codes across 400/409/422 and is reproduced in `specs/endpoints.md`.

Validation order matters and is fixed by the spec: envelope fields, then type, then
required fields per type, then field validity, then session and account
existence. `specs/spec.md` Appendix A.6 records the precedence.

### Validation
Validate at the edge, before any state is touched. A rejected event changes no
state and does not take its seq's turn — so validation must be complete before the
first mutation, not partway through it.

### Time limits
8 s per `/decide`; 90 s for the first `/health`. The handler path is measured, not
assumed. The expensive parts are (a) rule compilation, (b) feature computation over
a long night, and (c) the out-of-order wait. Each has a bounded cost:

- compilation is cached per ruleset — a `RULES_UPDATE` compiles once, and the
  compiled artifact is reused for every subsequent event in that night;
- feature computation is incremental over an append-only history, not a re-scan;
- the out-of-order wait is capped by the night's own `gap_timeout_ms` (1500 ms),
  well inside the budget.

No database means no network round trip inside the request path at all.

### Concurrency
The grader issues bursts of ~30 concurrent requests, and several nights run
simultaneously. The isolation unit is `session_id`:

- each session has its own mutex, so events within a night are serialised
  (they must be — the ledger and balances are not commutative);
- sessions do not contend, so a burst on one night cannot delay another;
- there is no global lock anywhere in the request path.

That last point is the one a naive implementation gets wrong: a single mutex
protecting a shared map serialises every night against every other night, which is
exactly the shape that fails under the grader's concurrency dimension. The session
registry uses a `sync.RWMutex` held only for the map lookup, never for the request.

### Ordering and idempotency
The subtle requirements, from PS §6 and PS §8.4:

- **Duplicates** (same seq, same payload) replay the stored response verbatim,
  including the stored `facts` — the response is not re-evaluated.
- **Payload mismatch** (same seq, different payload) is 409 and changes no state.
- **Staleness** requires *both* a higher seq to have been processed *and* the
  night's `gap_timeout_ms` to have elapsed. A higher seq alone does not make a
  lower seq stale — the practice night's out-of-order wave proves this.
- **Gaps** wait: a seq below the highest processed, arriving within the gap
  timeout, is buffered and the request is held open until the missing seq arrives
  or the timeout expires. The wait is bounded by the gap timeout, inside the 8 s.

400 and 409 do not take the seq's turn; 422 does. This asymmetry is easy to get
wrong and is stated explicitly in `specs/endpoints.md`.

### Observability
Structured logs to stdout (Render collects them into the dashboard's log viewer).
Log method, path, status, and duration for every request — a failing hidden test is
diagnosed after the fact from the log viewer. Within `/decide`, also log the
decision, the matched rule ids, and the reason codes; the grader's expected
answers are the only ground truth available after the window, so the service
should be able to explain itself in its own logs.

## Deployment

Container build -> registry -> Render web service. Health check path configured so
Render's orchestrator routes traffic only to a ready instance. Graceful shutdown on
SIGTERM so a rolling deploy does not drop in-flight requests.

The binary binds `PORT` from the environment. `/health` is the health check path.
`plan: starter` keeps the instance warm for the whole 48-hour window — free-tier
services spin down after inactivity, which is disqualifying.

The Render CLI drives creation and deployment; `scripts/deploy.sh` runs the
sequence and gates on the practice replay against the live URL.

## Decision log

See `docs/decisions.md`.
