# Decision Log

Every non-obvious choice, with the reasoning. Newest at the bottom.

---

## 2026-12-10 — Project scaffolded

**Context:** the problem statement had not yet been provided; only the challenge's
meta-rules (public HTTPS API, hidden grader after 10 PM, practice set provided) were
known.

**Decision:** scaffold the repo with planning docs, spec-capture templates, and the
test/deploy harness before writing any service code.

**Why:** the contract drives every architectural choice — language, database, and
deployment target all depend on what the spec demands (stateful vs stateless, latency
budget, payload shapes). Choosing early would mean rewriting.

**How to apply:** once the statement arrives, complete `specs/spec.md` and
`specs/endpoints.md` first, then fill in the stack decision in `architecture.md` and
record it here.

---

## 2026-12-10 — Deployment target is Render

**Context:** the deployment target was open. The constraints are: a persistent public
HTTPS URL (ephemeral tunnels explicitly disallowed by the challenge rules), availability
throughout an overnight grading window, and the possibility of durable state.

**Decision:** deploy to Render as a Docker web service, with Render managed Postgres
if the specification requires durable state. The local Render CLI (v2.31.0) drives
creation and deployment.

**Why:** Render supplies a permanent `*.onrender.com` hostname with TLS termination at
the edge, a managed Postgres co-located with the web service, and a CLI usable from the
same machine as the source. It avoids the tunnel-expiry problem entirely.

**How to apply:** the service must be configured to stay warm — a paid instance type
with a minimum instance count of 1. Free-tier web services sleep after inactivity and
free Postgres instances expire after 30 days; both are disqualifying given an
overnight grader. The database connection pool must be sized below Render's
per-instance connection cap.

---

## 2026-12-10 — Verification gate is the practice-set replay

**Context:** the grader compares HTTP responses against a fixed contract. A locally
passing test suite is weak evidence that the deployed artefact behaves the same way.

**Decision:** `scripts/run_practice.sh` compares response bodies byte-for-byte against
the expected answers, and is the post-deploy gate. `scripts/deploy.sh` runs it against
the live URL after every deploy.

**Why:** the deployed instance — not the local one — is what the grader sees. A
difference between the two (environment variable missing, database not reachable,
connection pool too small under real concurrency) is invisible to local tests and
fatal to the score.

**How to apply:** never treat a deploy as complete until the practice replay passes
against the public URL. If it cannot pass locally, fix that first.

---

## 2026-12-10 — README written as an engineering document, not a getting-started guide

**Context:** the repository's audience is engineers reading it to understand what was
built and why.

**Decision:** the README leads with the problem's constraints, the design principles
that follow from them, and the architecture — not with installation instructions.

**Why:** a README that opens with setup steps tells the reader nothing about the
engineering. The non-obvious content here is the reasoning: why the contract is
treated as fixed, why correctness is measured rather than asserted, and why the
deployment configuration looks the way it does.

**How to apply:** keep the README at the level of rationale and structure. Keep
operational commands in `docs/runbook.md` where they belong.

---

## 2026-12-10 — Stack: Go, standard library only, no database

**Context:** the statement is now captured in `specs/spec.md`. The question is what
the service needs in order to answer `/decide` correctly under the grader's load:
bursts of ~30 concurrent requests, several nights in flight simultaneously, an
8-second per-request budget, and a 48-hour evaluation window.

**Decision:** Go, using only the standard library (`net/http`, `encoding/json`,
`sync`). No database. All state is in memory, keyed by `session_id`.

**Why:**

- *Go over Node/Python.* The 8-second budget is a hard contract and the grader
  measures tail latency under burst load, not averages. A compiled binary with
  goroutine-per-request concurrency and no GC pauses under load is the safe
  choice. Go's startup time also matters: `GET /health` must answer within 90 s of
  the grader's first call, and a container that starts in under a second removes
  cold-start from the risk register entirely.
- *Standard library only.* The service exposes two endpoints with fixed JSON
  shapes. A web framework would add a dependency tree to a service whose grading
  depends on exact wire behaviour, and every dependency is a supply-chain and
  version-drift risk on a 48-hour clock. The domain logic is where the score is;
  the transport is `net/http`.
- *No database.* Every byte of state (config, ruleset, balances, ledger,
  reservations, stored responses) is reachable only through a `session_id`, and
  the spec says nights are fully isolated and never resumed across a night. A
  database would add a network hop inside the 8-second budget, a connection pool
  to size against Render's cap, and a schema to migrate, in exchange for durability
  nobody needs — the grader opens a fresh night per test. The one real cost is
  that a redeploy drops in-flight nights, which is acceptable because the grader
  never resumes a night across a deploy.

**How to apply:** no persistence layer, no ORM, no migrations. If a future change
appears to need shared cross-session state, re-read PS §6 and PS §10.4 first —
almost certainly it does not. Session eviction (on `SESSION_END` and by TTL) is
mandatory, not optional, or memory grows across a 48-hour window.

---

## 2026-12-10 — The rule compiler is deterministic, not LLM-backed

**Context:** RL §1 gives the rules a natural-language surface syntax, and RL §1.8
requires an answer of 422 `COMPILATION_FAILED` when a ruleset cannot be compiled.
RL §1.6 #5 adds the hard case: a rule may "on purpose, mention something the
keyword table does not define". An LLM-backed compiler handles that case
plausibly. A deterministic one must be told how to.

**Decision:** a hand-written recursive-descent parser over RL §1.7's grammar. An
undefined keyword compiles to a leaf that is always false. Only unparseable
*structure* produces 422.

**Why:**

- *Determinism.* The grader can send the same ruleset twice and expect the same
  answer. A non-deterministic compiler produces 422 where 200 was expected, and
  that failure is invisible after the window closes.
- *Latency.* 8 seconds covers compilation, and the grader bursts ~30 requests. A
  network call to a model would consume most of the budget and would fail open
  under exactly the load that matters.
- *Availability.* An API key that expires, rate-limits, or bills unpredictably at
  11 PM would cost every rule-based check in the scoring matrix. The service must
  not have an external dependency on the request path at all.
- *The undefined-keyword case does not need a model.* RL §1.6 #5 says such a
  leaf reads as missing, and RL §1.4 says every operator except `is_missing` is
  false for a missing fact. So the undefined keyword is false by construction.
  A model would only add ways to be wrong.

**How to apply:** treat the compiler as a parser, with a keyword table and a
grammar, and test it against RL §1.7's constructs exhaustively. An LLM fallback may
be added later as a *parallel* path that only runs when the deterministic parser
fails — never as the primary path, and never for rules that parse.

---

## 2026-12-10 — `facts` is the union over all enabled rules, excluding `event.*`

**Context:** PS §8.2 says `facts` is "every feature and every built-in fact that an
enabled rule of the live ruleset reads". Two readings are possible — the matched
rule's facts, or all enabled rules' facts — and the practice night discriminates
between them.

**Evidence:** in Night 0 seq 6, rule R-ATO-03 matches. Its expected `facts` are
`f.mins_since_sim_swap`, `counterparty.is_new`, `f.out_count_10m`,
`f.failed_logins_45m`. R-ATO-03 reads only the first and the last. The middle
two belong to R-ATO-02, which is enabled but did **not** match. And `event.amount`
— which R-ATO-02 *does* read — is absent.

**Decision:** `facts` = the union of features and built-in facts read by **all
enabled rules of the live ruleset**, evaluated for the current event, with
`event.*` fields excluded as a category.

**Why:** this is the only reading consistent with all three of PS §8.2's
exclusions ("Do not echo `event.*` fields, disabled rules' facts, or features no
rule reads"), which list `event.*` separately from "disabled rules' facts" — that
separation only makes sense if inclusion covers features plus built-ins and
`event.*` is excluded as a category. It also matches the practice night's
evidence exactly.

**How to apply:** compute the fact set from the *live ruleset* at evaluation time,
not from the matched rule, and not from the rules evaluated so far. The residual
ambiguity — whether a `stop: true` match truncates the set — is resolved in
favour of "all enabled rules" (the literal reading of PS §8.2); the practice night
cannot distinguish the two because its matching rule has `stop: false`. Logged as
`specs/open_questions.md` #2.

---

## 2026-12-10 — STALE_SEQ requires an elapsed gap timeout, not just a higher seq

**Context:** PS §8.4 defines `STALE_SEQ` as "an event arrives after the night has
already moved past its seq without it". "Moved past" could mean a higher seq was
processed, or that the night's `gap_timeout_ms` (1500 ms) elapsed.

**Evidence:** the practice night sends seq 4 before seq 3 in its out-of-order wave,
and the expected answer for seq 3 is a normal ACK. If a higher seq alone made a
lower seq stale, seq 3 would have been rejected. Separately, the grader states a
late copy of a dropped event arrives at least 4 s after its slot was given up —
4 s > 1.5 s — so a late copy must be answered 409.

**Decision:** a seq below the highest processed is stale only if the gap timeout
has elapsed since that higher seq was processed. Within the timeout the event is
buffered and the request is held open until the missing seq arrives or the timeout
expires.

**Why:** the two facts together pin the semantics exactly. A higher seq alone is
not enough (practice night); elapsed time alone is not enough either, because the
grader's out-of-order stagger is at most 100 ms — well inside the timeout — so
those events must wait and then be processed normally.

**How to apply:** track the highest processed seq per session and its wall-clock
processing time. Never reject a lower seq purely because a higher one landed.
The wait is bounded by `gap_timeout_ms`, comfortably inside the 8-second budget.
Logged as `specs/open_questions.md` #4.

---

## 2026-12-10 — The practice night is necessary but far from sufficient

**Context:** the practice set ships with the problem and is the only ground truth
available before the grader runs.

**Decision:** the practice replay is the *deploy gate*, not the *verification
strategy*. A synthetic night generator that produces hidden-test-shaped nights is
built alongside it.

**Why:** Night 0 has 7 deliveries. It exercises the ACK path, one HOLD, one
out-of-order wave, and one mid-night `RULES_UPDATE`. It touches none of the
nine error codes, no ledger movement, no analyst verdicts, no freeze, no hold
capacity, no idempotent replay, and no concurrency. Those are worth 63 of the 100
marks. Passing the practice night 100% is therefore a *necessary* condition and
close to worthless as a sufficiency signal.

**How to apply:** build the synthetic generator before the practice set is
considered a pass. Cover, at minimum: every error code and its precedence, the
ledger's debit/reserve/release/capture paths, freeze semantics, hold-capacity
bucketing by Dhaka hour, analyst verdicts including `ANALYST_VERDICT` on an
INTERNAL transfer, idempotent duplicate replay, payload mismatch, late-copy
staleness, and concurrent bursts on one and many sessions.

---

## 2026-12-10 — The free plan is the right plan

**Context:** the deployment needed a compute plan. The obvious instinct is to pay
for a paid instance so the service never sleeps.

**Decision:** the Render **free** plan, with a Docker web service in `singapore`.

**Why:** the specification settles it. PS §5 says the grader "waits up to 90
seconds for this before our first night, so cold starts on free hosting are
fine", and PS §12 makes the same promise enforceable: "`GET /health` returns 200
within 90 s of the grader's first call". A Go static binary in a distroless
image starts in well under a second, so a wake-from-sleep costs far less than
the readiness window allows. A paid plan would buy nothing the specification
asks for.

The one thing free tier does cost is a cold start *mid-night*, when the grader
is already sending events. Render's health check probes the service
continuously, and a service that answers promptly does not spin down.

**How to apply:** keep the health check path at `/health` and keep the container
small. If the 90-second window is ever violated, revisit the plan — but only
then.

---

## 2026-12-10 — The response map has its own lock

**Context:** the HTTP layer answers a duplicate delivery from a "fast path" that
runs *before* the session lock is taken, so a duplicate does not have to wait
for the night to finish whatever it was doing. That fast path read the
stored-response map, and the locked write that stores a new response touched
the same map. The race detector found it: two concurrent deliveries of one seq
could interleave a map read with a map write.

**Decision:** the stored-response map gets its own `RWMutex`, separate from the
per-session mutex. The "opened" flag becomes an `atomic.Bool` for the same
reason — it is read on the fast path and written once by `Init` under the
session lock.

**Why:** the map is the only state touched both on the fast path and under the
session lock. Giving it its own lock keeps the fast path lock-free without
making the map unsafe. Both locks are per session, so concurrent nights still
run in parallel — the property the concurrency dimension (12 of the 100 marks)
depends on. A global lock would have been simpler and would have serialised
every night against every other night.

**How to apply:** any new state read on the fast path needs its own
synchronisation. Run `go test -race ./...` before every deploy; it is the only
thing that catches this class of bug, and the symptom without it — a corrupted
map — is silent and rare.

---

## 2026-12-10 — Synthetic nights declare their expected answers

**Context:** the synthetic night generator had to decide what a generated night
asserts. Two options: record what the implementation happens to return, or
state what the specification requires.

**Decision:** every generated night declares the expected decision, reason
codes, matched rules, actions, balance and facts up front, and the test checks
the service against that declaration.

**Why:** a generator that records the current behaviour only proves that the
behaviour has not changed. A generator that states the expected answer names
the rule that was broken when it fails. The reason vocabulary is closed (RL
§1.7), so the expectations are derivable from the specification rather than
from the code.

**How to apply:** when a generated night fails, decide from the specification
whether the implementation or the expectation is wrong — and fix the
expectation only after checking PS §10 and RL §1.7. Two failures during
development were test bugs (a wrong `ref_seq` and a wrong expectation that
`SESSION_START` is acknowledged rather than approved), and one was a real data
race in the service.
