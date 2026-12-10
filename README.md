# Night Watch

A real-time fraud-detection rule engine for a bank that thinks in "nights". It
exposes two HTTP endpoints, decides on banking events as they arrive, and is
graded by an automated harness that runs against a live public URL.

> **Status:** deployed and verified.
>
> | | |
> |---|---|
> | **Live URL** | <https://night-watch-oj1s.onrender.com> |
> | **Health** | `GET /health` → `{"status":"ok"}` |
> | **Practice set** | 7 / 7 deliveries match, replayed against the live URL |
> | **Load** | 310 concurrent `/decide` requests: 310 × HTTP 200, p99 0.79 s, max 1.10 s (contract: 8 s) |
> | **Idempotency** | 30 concurrent deliveries of one event: one decision, one money effect |
> | **Hosting** | Render free plan, Docker, `singapore` |
>
> The contract is transcribed in [`specs/spec.md`](specs/spec.md); the delivery
> plan is in [`plan.md`](plan.md).

## What the system actually is

A night is a simulated banking session. It opens with a `SESSION_START` carrying a
config (accounts, balances, hold capacity, gap timeout) and a ruleset written in
plain English. Events then arrive — logins, SIM swaps, transfers, cash-outs,
credits — and the service must answer each one with a decision.

The rules are not code. They are prose written by a bank's fraud desk, in a
constrained English, compiled at runtime into a condition tree and evaluated
against the night's history. That is the core of this system and the source of
most of its difficulty: the compiler must be deterministic, the features must be
exact, and the ledger must be right to the Taka.

## The grading problem

The grader is an opaque black box. It issues HTTP requests to a public URL and
compares responses against a contract we do not fully control: endpoint paths,
JSON field names, status codes, error codes, and a per-request time limit. There
is no partial credit for a service that is *nearly* right — a renamed response key
is indistinguishable from a service that does not work.

This shapes every decision below.

## Design principles

**The specification is the contract, not the implementation.**
Where the statement and this codebase's conventions disagree, the statement wins.
Behaviour that is not in the specification does not exist. Where the statement is
ambiguous, it is transcribed verbatim into `specs/spec.md`, the ambiguity is logged
in `specs/open_questions.md` — thirty of them, each with the readings, the default
we implement, and its status — and the resolution is recorded in
`docs/decisions.md` with its rationale. Never silently resolved by guessing.

**Ambiguity is resolved by evidence, not by preference.**
Two of the ambiguities turned out to be decidable from the shipped practice night.
PS §8.2's `facts` set looks like "the matched rule's facts"; the practice night
proves it is "all enabled rules' facts, minus `event.*`". PS §8.4's `STALE_SEQ`
looks like "a higher seq was processed"; the practice night's out-of-order wave
proves it is "a higher seq was processed *and* the gap timeout elapsed". Both
readings were found by running the evidence, not by picking the nicer one.

**Correctness is measured, not asserted.**
`scripts/replay_practice.py` replays the shipped practice night against a live
base URL in delivery order — including out-of-order waves — and diffs status and
body. It exits non-zero on any deviation. An unmeasured claim of correctness is
worth nothing against an automated grader.

**But the practice set is not the test suite.**
Night 0 has seven deliveries. It covers the ACK path, one HOLD, one out-of-order
wave, and one mid-night rules update — and none of the nine error codes, the
ledger, analyst verdicts, freezes, hold capacity, idempotent replay, or
concurrency. Those are worth 63 of the 100 marks. A synthetic night generator
builds hidden-test-shaped nights to cover the rest.

**One error path, one shape.**
Every failure — malformed request, missing field, unknown account, stale seq,
uncompilable ruleset — resolves through a single mapper that emits the
specification's exact status code and body, `{"error": "<CODE>"}`. Status and
error code are decided together in one place, so they cannot drift apart as the
codebase grows. No handler constructs error responses inline.

**Validation at the boundary.**
Input is validated at the edge, before any state is touched. Rejections name the
offending field using the specification's own vocabulary. The domain layer is
unaware of HTTP and is testable without a server.

**Measure the time budget; do not estimate it.**
Eight seconds per `/decide` is a hard contract. The handler path is benchmarked
under concurrency before deployment, and tail latency is what is reported — not
the average. The rule compiler is deterministic for the same reason a database is
absent: an external call inside the request path is a failure mode we cannot
debug after the window closes.

**Isolate by session, never globally.**
Nights are fully isolated and run concurrently. Each session carries its own lock;
the session registry's lock is held only for the map lookup. There is no global
lock anywhere in the request path — a single mutex protecting a shared map would
serialise every night against every other night, which is exactly the shape that
fails under the grader's concurrency dimension.

**Provision for the actual grading window.**
The grader runs overnight for 48 hours. The deployment must not sleep, cold-start,
or scale to zero during that window, and must not terminate an in-flight request
during a rolling deploy. Infrastructure decisions are subordinate to that
constraint.

## Architecture

```
                     TLS termination
                          │
                   ┌──────▼──────┐
                   │   Render    │  edge proxy, health checks
                   └──────┬──────┘
                          │
             ┌────────────▼────────────┐
             │   Go service container  │
             │                          │
             │  httpapi ── session ── domain
             │                │          │
             │           (per-night      │
             │            state)     rules │ feature
             └────────────────────────────┘
```

Layers are strictly one-directional: `httpapi -> session -> domain`, with `rules`
and `feature` depending only on `domain`. The critical distinction is between
`domain` (pure: what does this rule say about this event) and `session`
(stateful: the mutation). Nothing below `session` mutates anything.

There is no database. Every byte of state is reachable only through a
`session_id`, and the specification says nights are isolated and never resumed.
A database would add a network hop inside the eight-second budget, a connection
pool to size against Render's cap, and a schema to migrate, in exchange for
durability nobody needs.

Two components carry the score, and they are isolated so they can be tested
exhaustively on their own:

- **the rule compiler** (`rules`) — a deterministic recursive-descent parser over
  RL §1.7's grammar. Not an LLM call: non-determinism would produce a 422 where
  200 was expected, a network call would eat most of the time budget, and a key
  that expires at 11 PM would cost every rule-based check.
- **the feature engine** (`feature`) — ~45 windowed features over the night's
  history. These are 18 of the 100 marks, and the failure mode is a silent
  off-by-one that still looks plausible.

The full rationale, including the rejected alternatives, is in
[`architecture.md`](architecture.md).

## Repository layout

| Path | Contents |
|---|---|
| `specs/` | The statement transcribed; endpoint/error reference; the ambiguity register |
| `app/` | Service source: `httpapi`, `session`, `domain`, `rules`, `feature` |
| `tests/` | Unit, integration, and contract suites; the synthetic night generator |
| `scripts/` | Local run, practice replay, load test, deployment |
| `infra/` | Container build, platform configuration |
| `docs/` | Decision log, operational runbook |

## Verification

```bash
# Replay the shipped practice night against a local instance
bash scripts/run_practice.sh

# Replay it against the deployed URL
python3 scripts/replay_practice.py https://night-watch-oj1s.onrender.com

# Latency distribution of /decide under concurrency
python3 scripts/decide_loadtest.py https://night-watch-oj1s.onrender.com
```

The replay compares status codes and response bodies, order-insensitively for JSON
objects and order-sensitively for arrays. Anything else — a reordered key, an
extra field, a different error envelope — is a failure. The `explanation` string
is excluded from the comparison, because PS §8.2 says it is not scored and its
fact ordering is unspecified.

## Deployment

Target: **Render**, as a Docker web service on the free plan. The spec settles
the question: PS §5 says the grader "waits up to 90 seconds for this before our
first night, so cold starts on free hosting are fine", and PS §12 makes it
enforced — `/health` must answer within 90 s of the grader's first call. A Go
static binary in a distroless image starts in well under a second, so a
wake-from-sleep fits comfortably inside that window. The health check path is
`/health`; Render's probes keep the instance warm during the evaluation
window. The Render CLI drives creation and deployment; `scripts/deploy.sh` runs
the sequence and gates on the practice replay against the live URL as a
post-deploy step.

```
bash scripts/deploy.sh
```

The service was created from the blueprint in `render.yaml` via
`render ea blueprints create` and `render ea blueprints approve`; the whole
sequence is scripted in `scripts/blueprint_launch.sh`. The public URL is
recorded in `infra/public-url.txt`. No secrets are baked into the image, and
there is no database credential to manage.

## Operational notes

`docs/runbook.md` carries the pre-grading checklist, the log-based triage table
for post-grader diagnosis, and the redeploy procedure. Every request is logged
with its method, path, status, and duration; every decision is logged with its
matched rule ids and reason codes. Those logs are the primary artefact when a
hidden test fails, and the only way to reconstruct what happened after the window
closes.

## Further reading

| Document | Purpose |
|---|---|
| [specs/spec.md](specs/spec.md) | The contract, transcribed — PS §§1–14, RL §§1–2, plus a derived quick reference |
| [specs/endpoints.md](specs/endpoints.md) | Endpoint and error-catalogue reference |
| [specs/open_questions.md](specs/open_questions.md) | Every ambiguity, its readings, our default, its status |
| [plan.md](plan.md) | Phased delivery plan, scoring analysis, risk register |
| [architecture.md](architecture.md) | Stack rationale, layering, cross-cutting concerns |
| [docs/decisions.md](docs/decisions.md) | Dated decisions with rationale |
| [docs/runbook.md](docs/runbook.md) | Operational procedures |
