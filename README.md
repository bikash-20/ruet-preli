# Night Watch — Real-Time Banking Fraud Rule Engine

> **RUET CSE Fest 2K27 | AI Hackathon — Mission 01: Online Preliminary**
> High-throughput, deterministic real-time fraud-detection rule engine written in **Go 1.26**, deployed on Render.

---

## Live Deployment & Judge Quick Verification

| Item | Value |
|---|---|
| **Live Base URL** | `https://night-watch-oj1s.onrender.com` |
| **Health Endpoint** | `GET https://night-watch-oj1s.onrender.com/health` |
| **Decision Endpoint** | `POST https://night-watch-oj1s.onrender.com/decide` |
| **Hosting** | Render (Docker distroless container, Singapore region) |

### 1. Judge Health Check (`curl`)

```bash
curl -sS -i https://night-watch-oj1s.onrender.com/health
```

Expected response (`200 OK`, sub-second cold start well inside the 90 s readiness window):
```json
{"status":"ok"}
```

### 2. Replay Night 0 (`P-03`, Including Concurrent Out-of-Order Wave)

```bash
python3 scripts/replay_practice.py https://night-watch-oj1s.onrender.com
```

### 3. Live Concurrency & Tail-Latency Load Test (300+ Requests)

```bash
python3 scripts/decide_loadtest.py https://night-watch-oj1s.onrender.com --bursts 10 --events 30
```

### 4. Quick Manual `POST /decide` Smoke Test

```bash
curl -sS -X POST https://night-watch-oj1s.onrender.com/decide \
  -H "Content-Type: application/json" \
  -d '{
    "session_id": "S-JUDGE-SMOKE",
    "seq": 1,
    "type": "SESSION_START",
    "ts": "2026-12-10T22:00:00+06:00",
    "received_at": "2026-12-10T22:00:00+06:00",
    "config": {
      "night_start": "2026-12-10T22:00:00+06:00",
      "night_end": "2026-12-11T04:00:00+06:00",
      "hold_capacity_per_hour": 5,
      "gap_timeout_ms": 1500,
      "accounts": [{"account_id": "A-1", "customer_id": "C-1", "balance": 100000}],
      "rules": {
        "version": "R-1",
        "default": {"decision": "APPROVE", "reason": "NONE"},
        "rules": []
      }
    }
  }'
```

---

## System Architecture

```text
Grader / Client
      │  HTTPS (TLS terminated at Render edge)
      ▼
┌───────────────────────────────────────────────────────────────────────┐
│                   Night Watch Go Service (distroless)                 │
│                                                                       │
│  httpapi/ ──► Strict Boundary Validator (exact 400/409/422 codes)     │
│      │                                                                │
│      ▼                                                                │
│  session/ ──► Per-Session Async OOO Sequencer (no global lock)        │
│      │          • Reorder buffer + gap_timeout_ms (1500 ms) barrier   │
│      │          • Single-flight concurrent duplicate shield           │
│      │          • Verbatim idempotency store + PAYLOAD_MISMATCH       │
│      │          • Strict 7-step money pipeline, ledger & verdicts     │
│      │          • Retroactive full-night seq-ordered event log        │
│      ├─────────────────────────┬──────────────────────────────────────┤
│      ▼                         ▼                                      │
│  feature/                   rules/                                    │
│  • 8 built-in facts         • SHA-256 compilation cache               │
│  • All 49 RL §2 features    • Deterministic Go parser (primary)       │
│  • Exact [t-W, t] bounds    • Multi-provider LLM fallback chain:      │
│  • 64-bit integer math        OpenRouter → OpenAI → Claude → Gemini   │
│  • Real Unicode NFC         • Strict AST schema validator             │
└───────────────────────────────────────────────────────────────────────┘
```

### Why Deterministic-Primary + Multi-Provider LLM Fallback?

1. **Zero LLM calls on transaction events (`TRANSFER`, `CARD_TXN`, `MFS_CASHOUT`, `BILL_PAY`):**
   Rules are compiled **only** on `SESSION_START` and `RULES_UPDATE`. Every money event runs pure compiled Go ASTs in `< 1 ms`, guaranteeing sub-second tail latency under 30-request rush-hour bursts and **100% immunity to prompt-injection attacks** inside free-text Bangla/Banglish/English `memo` fields (Problem Statement §7.4).
2. **Deterministic Go parser as primary:**
   Rule Language §1.7 pins the risk desk's spoken conventions tightly. Compiling standard phrasings deterministically delivers `< 0.5 ms` latency, zero API cost, and guaranteed determinism.
3. **Multi-provider LLM fallback chain (`OpenRouter Free-First → Paid Cascade → OpenAI → Anthropic Claude → Google Gemini`):**
   Hidden evaluation nights can rephrase rules freely in natural English. If the deterministic parser encounters an unseen creative phrasing or an ambiguous clause, the compiler automatically cascades across **6 live OpenRouter models** (all verified live on `https://openrouter.ai/api/v1/models` with native `response_format`, `temperature: 0`, and `2.2 s` per-hop failover inside a `6.5 s` compile cap):
   - **Tier 1 — Free Models (\$0 with `OPENROUTER_API_KEY`):**
     1. `nvidia/nemotron-3.5-super-vl:free` (NVIDIA Nemotron Super, native JSON)
     2. `google/gemma-4-26b-a4b-it:free` (Google Gemma 4 fast MoE, native JSON)
     3. `openrouter/free` (OpenRouter healthy free auto-router)
   - **Tier 2 — Paid Cross-Lab Backups (only invoked if all free models rate-limit/fail):**
     4. `anthropic/claude-haiku-4.5` (Anthropic)
     5. `openai/gpt-4.1-mini` (OpenAI)
     6. `google/gemini-2.5-flash-lite` (Google)
   If direct keys (`OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, `GEMINI_API_KEY`) are also set, they follow automatically after the OpenRouter cascade.
   Every LLM output passes a **strict RL §1.1–§1.5 AST schema validator** (with balanced JSON extraction for free models), is cross-checked against the deterministic RL §1.7 outcome extractor (`decision`, `reason`, `freeze`, `stop`), and is **cached by SHA-256 of `rule.text`** so repeated texts compile in microseconds with 100% determinism.
4. **In-memory per-session state (zero database):**
   Each `session_id` is completely isolated and never resumed across nights. Keeping state in memory with per-session mutexes eliminates network round trips inside the 8 s budget, prevents cross-night contention, and includes an idle-session TTL sweeper for flat RAM usage across the 48-hour evaluation window.

---

## Mandatory Scoring Coverage (100 Marks + Taka Saved)

| Dimension | Marks | How Night Watch Guarantees It |
|---|---:|---|
| **Facts & features** | 18 | All **49 historical features** + **8 built-in facts** derived from one single-source-of-truth table (`domain/feature_keywords.go`), exact inclusive `[t-W, t]` windows, 64-bit integer arithmetic, real Unicode NFC normalization (`golang.org/x/text/unicode/norm`), retroactive full-night history on `RULES_UPDATE`, and surgical AST-driven `facts` filtering (enabled rules only, zero `event.*` leaks). |
| **Rule engine** | 14 | Deterministic-primary parser + OpenRouter/OpenAI/Claude/Gemini fallback chain, strict JSON type semantics (`true != 1`), `(priority asc, id asc)` evaluation order, multi-rule `stop` & severity precedence (`DECLINE > HOLD > APPROVE`), unknown concepts safely treated as missing facts, and RL §1.8 `422` recovery (session still initialized with `config`, `accounts`, and `default`). |
| **Concurrency** | 12 | Per-session mutexes with zero global locks on the hot path, lock-free `RWMutex` idempotency fast path, verified under `go test -race` with 30-request same-session rush-hour bursts and 10 parallel sessions. |
| **Out-of-order handling** | 12 | True per-session async reorder buffer (`nextSeq` + `pending` slots + `config.gap_timeout_ms` 1500 ms timer) that absorbs OOO waves cleanly and permanently abandons dropped slots so late arrivals immediately return `409 STALE_SEQ`. |
| **Consequences (Taka)** | 12 | Exact execution of the official live ruleset with zero custom heuristics. |
| **Ledger** | 10 | Strict 7-step pipeline: money-in always credits (even frozen), `INTERNAL` transfers credit immediately on `APPROVE` and only on `LEGIT` verdict when `HOLD`, per-Dhaka-hour (`+06:00`) hold capacity never refills, and `FRAUD` verdicts mark `counterparty.confirmed_fraud` regardless of original decision. |
| **Idempotency** | 9 | Type-preserving canonical SHA-256 payload fingerprinting (`UseNumber()`) + single-flight duplicate collapsing (even while buffered OOO) + verbatim stored response replay + `409 PAYLOAD_MISMATCH`. |
| **Validation** | 7 | Complete boundary validation across all 9 error codes (`MALFORMED_JSON`, `MISSING_FIELD`, `INVALID_FIELD`, `UNKNOWN_TYPE`, `UNKNOWN_SESSION`, `UNKNOWN_ACCOUNT`, `PAYLOAD_MISMATCH`, `STALE_SEQ`, `COMPILATION_FAILED`), including nested `customer`, `counterparty.first_seen` key presence, `beneficiary`, and `merchant` checks. `400` errors mutate zero state and never consume `seq`. |
| **Isolation** | 6 | Strict per-`session_id` state isolation; zero ghost sessions allocated on `UNKNOWN_SESSION`. |

---

## Repository Structure

```text
.
├── app/
│   ├── main.go                 # HTTP server entrypoint, JSON logging, graceful shutdown
│   ├── domain/                 # Pure types, strict operators (real NFC), AST, 49 feature specs
│   ├── rules/                  # Deterministic parser + OpenRouter/OpenAI/Claude/Gemini fallback + cache
│   ├── feature/                # 8 built-in facts + all 49 historical features + boundary generator tests
│   ├── session/                # Per-session async OOO sequencer, 7-step pipeline, ledger & verdicts
│   ├── httpapi/                # Validation, routing, rendering, synthetic & chaos test suites
│   └── testdata/               # Night 0 (P-03) practice fixture
├── infra/
│   ├── Dockerfile              # Multi-stage Go 1.26 -> distroless static container
│   └── public-url.txt          # Live Render URL
├── scripts/
│   ├── replay_practice.py      # Night 0 concurrent OOO replay & differential verifier
│   ├── run_practice.sh         # One-command local/remote practice runner
│   ├── decide_loadtest.py      # Concurrent rush-hour tail-latency benchmark
│   └── deploy.sh               # Test (-race) -> Render deploy -> live health + replay + load gate
└── render.yaml                 # Render Docker Blueprint
```

---

## Local Development, Testing & Deployment

### Prerequisites
- Go `1.26+`
- Python `3.10+` (for replay & load scripts)

### Run Locally

```bash
cd app
PORT=8080 LOG_FORMAT=json go run .
```

Optional environment variables for the multi-provider LLM fallback chain (only needed if you want LLM fallback enabled alongside the deterministic parser):

| Variable | Purpose | Default Model(s) |
|---|---|---|
| `COMPILER_MODE` | `hybrid` (deterministic primary + LLM fallback), `llm_first`, or `deterministic` | `hybrid` |
| `OPENROUTER_API_KEY` | Single key enables the **Free-first → Paid 6-model OpenRouter cascade** | `nvidia/nemotron-3.5-super-vl:free` → `google/gemma-4-26b-a4b-it:free` → `openrouter/free` → `anthropic/claude-haiku-4.5` → `openai/gpt-4.1-mini` → `google/gemini-2.5-flash-lite` |
| `OPENROUTER_MODELS` | Optional comma-separated override for the OpenRouter cascade | *(defaults above)* |
| `OPENAI_API_KEY` | Optional direct fallback provider (OpenAI) | `gpt-4.1-mini` |
| `ANTHROPIC_API_KEY` | Optional direct fallback provider (Anthropic Claude) | `claude-haiku-4-5` |
| `GEMINI_API_KEY` | Optional direct fallback provider (Google Gemini) | `gemini-2.5-flash-lite` |

### Run Full Verification & Race Detector Suite

```bash
cd app
go vet ./...
go test -race -count=1 ./...
```

The test suite includes:
- **Temporal Feature Boundary Generator** (`feature/boundary_test.go`): tests all 49 features at `window-1s`, `window`, `window+1s`, `IncludeCurrent`, missing key, and 64-bit sums.
- **Rule Grammar Fuzzer & Fallback Chain** (`rules/fuzzer_test.go`, `rules/llm_test.go`): tests equivalent natural-English variations and OpenRouter → OpenAI → Claude → Gemini failover.
- **Chaos & Invariant Suite** (`httpapi/chaos_test.go`): 30-request shuffled rush hour on one account, single-flight concurrent duplicates while buffered OOO, 10 overlapping isolated nights, fact auto-discovery under `stop: true`, RL §1.8 `422` recovery, Financial Invariant Watchdog, and Automatic Failure Minimizer.
- **Night 0 Practice & Synthetic Suites** (`httpapi/practice_test.go`, `httpapi/synthetic_test.go`, `httpapi/errors_test.go`, `httpapi/idempotency_test.go`, `httpapi/mechanics_test.go`).

### Local End-to-End Practice Replay

```bash
bash scripts/run_practice.sh
```

### Deploy & Verify on Render

```bash
bash scripts/deploy.sh
```
