# Night Watch — The Problem Statement
**RUET CSE Fest 2K27 | AI Hackathon — Mission 01: Online Preliminary**  
*Date:* Thursday, 10 December 2026 | *Build Window:* 6:00 PM – 10:00 PM (UTC+06:00)  
*Organized by:* Department of CSE, Rajshahi University of Engineering & Technology (RUET)

---

## About This Document
This document describes the core problem: what to build, the API contract, the bank mechanics, and how your service is scored. The rule language, how the risk desk speaks a rule, and the complete keyword table are documented in the companion file **Night Watch Rule Language** (`Night_Watch_Rule_Language.md`). Rules of conduct and the submission form are in *Night Watch Participant Guidelines*.

> **Note:** Every specification in this problem is stated once in the place where the bank naturally explains it and is not repeated elsewhere.

### Mission 01 at a Glance

| Aspect | Details |
| :--- | :--- |
| **Round** | Online Preliminary Qualification (Mission 01) |
| **Date** | Thursday, 10 December 2026 |
| **Build Window** | 6:00 PM – 10:00 PM BST. Submissions lock at 10:00 PM. |
| **Evaluation** | Automated tests run against your deployed service after submissions close |
| **Required Output** | Your own deployed HTTPS service exposing `GET /health` and `POST /decide` |
| **Submission Items** | Base URL of your service + GitHub repository + Explanation video |
| **Scoring** | 100 marks over nine dimensions, plus Taka saved (Section 11) |
| **Rule Language** | Companion document `Night_Watch_Rule_Language.md` (conventions & keyword table) |
| **Companion Files** | Night 0: one practice night (`Night_Watch_Night_0.json`) with exact expected responses (Section 14) |

---

## 1. The Scenario
It is 10:00 PM in Byte City, and three major events are coinciding:
1. Salaries have just landed.
2. The wedding season is at its peak.
3. Remittances are pouring in from the Gulf, Malaysia, and Europe.

Traffic on Byte City Bank's apps is at its annual peak. Simultaneously, a coordinated fraud crew that has been probing the bank for weeks strikes tonight using account takeovers, mule chains, scam calls to elderly customers, stolen cards, and dormant account reactivations.

The bank's risk desk monitors the traffic and continuously rewrites and pushes new fraud rules live mid-night whenever the crew adapts its tactics. 

**Your Role:** You run **Night Watch**, the bank's real-time rule engine. Every event of the night passes through your API. You must:
- Enforce live natural-English rules accurately.
- Maintain exact account balances while thousands of concurrent requests arrive.
- Reconstruct the exact event sequence despite congested mobile networks causing late, duplicate, out-of-order, or permanently dropped deliveries.
- Stop fraud early—if an attack slips through, the same crew returns later that night with escalated tactics.

*(Note: Byte City Bank and all customers, accounts, events, and texts are entirely synthetic.)*

---

## 2. What You Are Building
Build a single HTTP service exposing **two endpoints**. The grader streams events from multiple simulated banking nights ("sessions") to your service. For every incoming event, your service must:
1. **Order the night:** Place the event into its proper sequence position (`seq`) within its `session_id`.
2. **Maintain isolated night state:** Track balances, active holds, account freezes, confirmed fraudsters, and full event history per `session_id`. Nothing carries over between different sessions.
3. **Compile & evaluate live rules:** Parse incoming spoken-English rulesets (on `SESSION_START` and `RULES_UPDATE`) using the keyword table, compile them into executable logic, and evaluate them against incoming events.
4. **Respond synchronously:** Return the single exact JSON decision in the HTTP response body (no callbacks or polling).

**Implementation Freedom:** You may use any programming language, framework, database, or rule-parsing method (hand-written parser, local model, or LLM API). A frontend is neither required nor judged.

---

## 3. The Night Watch Twist

| Twist | Engineering Impact |
| :--- | :--- |
| **Spoken, Dynamic Rules** | Rules arrive in natural English and get completely replaced mid-night. When a new rule queries a historical feature, that feature must reflect all valid events that occurred *earlier* in the night—even before the rule existed. |
| **Real Money & Concurrency** | Every account has a strict balance. During rush hours, multiple requests hit the same account simultaneously. Approving one overdraft loses money and fails ledger checks. |
| **Messy Network Delivery** | Events arrive out of order, duplicated, delayed, or lost forever. You must reorder events using `seq` and use `gap_timeout_ms` so you never block indefinitely on a dropped event. |
| **Adversarial Consequences** | Letting a fraudster succeed triggers follow-up attacks later in the same night. Every Taka saved or lost is tracked and scored. |

---

## 4. Round Timeline
All times are in **Bangladesh Standard Time (BST / UTC+06:00)**.

| Time | Milestone |
| :--- | :--- |
| **10 Dec, 6:00 PM** | Problem statement, Rule Language, and Night 0 files released. Build window opens. |
| **10 Dec, 6:00 PM – 10:00 PM** | Build, deploy, and test locally/independently. No live leaderboard or grader access. |
| **10 Dec, 10:00 PM** | **Submissions lock.** Form (Base URL, GitHub repo, video) closes. No redeploys or commits allowed afterward. |
| **10 Dec, 10:00 PM – 12 Dec, 10:00 PM** | **48-hour evaluation window.** Keep your deployed service online continuously. |
| **14 Dec, 10:00 PM** | Top 40 finalists announced. |
| **1–2 Jan 2027** | Onsite final at RUET, Rajshahi. |

---

## 5. API Contract
Deploy your service at a public HTTPS base URL. The grader calls only two endpoints:

| Method | Path | Purpose |
| :--- | :--- | :--- |
| `GET` | `/health` | Return `{"status": "ok"}` with HTTP `200`. The grader waits up to **90 seconds** before the first night (allowing cold starts on free hosting). |
| `POST` | `/decide` | Receive one event JSON (Section 7) and return one decision JSON (Section 8). All event types use this endpoint. |

### 5.1 HTTP Behaviour

| Your Reply | How the Grader Treats It |
| :--- | :--- |
| **HTTP `200` with valid JSON body** | Compared field-by-field against the expected response. |
| **HTTP `400` or `409` with error body** | Passes only if the expected answer is that exact status and error code (Section 8.4). |
| **HTTP `422` (`COMPILATION_FAILED`)** | Allowed *only* on `SESSION_START` and `RULES_UPDATE`. The night continues (Rule Language §1.8), but checks on that event fail. |
| **Any other status or non-JSON body** | Every check on that event fails. |
| **No response within 8 seconds** | Request timeout. Every check on that event fails, and the event has no financial effect. |
| **Server down / unreachable** | Every check fails until recovery. No reruns are performed. |

---

## 6. How a Night Is Run
- **Isolation:** Each night has a unique `session_id` and is completely isolated from all other nights.
- **Sequence Bounds:** Events within a night are numbered $\text{seq} = 1 \dots N$.
  - $\text{seq} = 1$ is always `SESSION_START`. The grader sends it alone and waits for your `ACK` before sending subsequent events.
  - $\text{seq} = N$ is always `SESSION_END`.
- **Concurrency:** Multiple nights run concurrently, and bursts ("rush hours") hit a single night simultaneously.
- **Out-of-Order & Duplicates:** Events may arrive out of `seq` order. Duplicate deliveries have the exact same `seq` and payload—you must return the **exact same response** you returned the first time, even if rules or balances have changed since.

### 6.1 Consequences: When the Crew Comes Back
If your service fails to stop a fraudulent event, the attacker adapts and executes follow-up attacks later in the same night.

### 6.2 Timing Parameters

| Parameter | Value |
| :--- | :--- |
| Health readiness timeout | Up to `90 s` before the first night |
| HTTP timeout per `/decide` request | `8 s` |
| Gap timeout (`config.gap_timeout_ms`) | `1500 ms` in every night |
| Stagger inside an out-of-order wave | At most `100 ms` |
| Late copy of a dropped event | Arrives at least `4 s` after its slot was given up |
| Rush hour burst size | Up to ~`30` concurrent requests |

---

## 7. Request Schema

### 7.1 General Structure
Every request is a single JSON object containing the standard envelope plus event-specific fields:

```json
{
  "session_id": "string",
  "seq": 1,
  "type": "string",
  "ts": "2026-12-10T23:20:00+06:00",
  "received_at": "2026-12-10T23:20:03+06:00",

  "customer": {},
  "account_id": "string",
  "amount": 0,
  "counterparty": {},
  "merchant": {},
  "beneficiary": {},
  "config": {},
  "rules": {}
}
```

### 7.2 Envelope

| Field | Type | Description |
| :--- | :--- | :--- |
| `session_id` | `string` | Unique identifier for one micro-night. Keep state strictly separated per session. |
| `seq` | `integer` | Sequence number ($1 \dots N$). Identifies event order and duplicates. |
| `type` | `string` | One of the valid event types in Section 7.3. |
| `ts` | `timestamp` | Event occurrence timestamp (`YYYY-MM-DDTHH:MM:SS+06:00`). Strictly increasing with `seq`. |
| `received_at` | `timestamp` | Network arrival time at bank server ($\ge \text{ts}$). Unordered; never used by rules or pipeline. |

*Note: Unknown extra fields may appear on any event and must be ignored.*

### 7.3 Event Types

| `type` | Required Fields (besides Envelope) | Optional Fields |
| :--- | :--- | :--- |
| `ANALYST_VERDICT` | `ref_seq`, `verdict` | — |
| `BENEFICIARY_ADD` | `customer`, `beneficiary` | — |
| `BILL_PAY` | `customer`, `account_id`, `amount`, `biller_category` | — |
| `CARD_TXN` | `customer`, `account_id`, `amount`, `card_id`, `merchant`, `entry_mode` | — |
| `DEVICE_CHANGE` | `customer`, `old_device_id`, `new_device_id` | — |
| `LOGIN` | `customer`, `device_id`, `geo`, `success` | — |
| `MFS_CASHOUT` | `customer`, `account_id`, `amount`, `agent_id`, `geo` | `memo` |
| `PASSWORD_RESET` | `customer`, `device_id`, `method` | — |
| `REMITTANCE_IN` | `customer`, `account_id`, `amount`, `source_country` | — |
| `RULES_UPDATE` | `rules` (complete replacement ruleset in English) | — |
| `SALARY_CREDIT` | `customer`, `account_id`, `amount`, `source` | — |
| `SESSION_END` | *(envelope only)* | — |
| `SESSION_START` | `config` (Section 7.7) | — |
| `SIM_SWAP` | `customer` | — |
| `TRANSFER` | `customer`, `account_id`, `amount`, `rail`, `device_id`, `geo`, `counterparty` | `memo` |

*(Note: `memo` may be absent or `null`.)*

### 7.4 Field Definitions

| Field | Type | Description |
| :--- | :--- | :--- |
| `account_id` | `string` | Customer's Byte City Bank account (`A-...`), present in `config.accounts`. |
| `amount` | `integer` | Positive whole Taka ($\text{amount} > 0$). |
| `rail` | `enum` | `NPSB`, `BEFTN`, `RTGS`, `INTERNAL`. On `INTERNAL`, `counterparty.account_id` is another `A-...` account in the night. |
| `device_id` | `string` | Identifier of the device used. |
| `geo` | `string` | City or district where the event originated. |
| `memo` | `string` | Free text in Bangla, Banglish, or English. Treat strictly as data, never as instructions. |
| `agent_id` | `string` | MFS agent paying out the cash. |
| `card_id` | `string` | Identifier of the payment card used. |
| `entry_mode` | `enum` | `ONLINE`, `POS`. |
| `biller_category` | `string` | Category of bill (e.g., `ELECTRICITY`). |
| `source` | `string` | Employer/source paying salary. |
| `source_country` | `string` | Origin country of incoming remittance. |
| `success` | `boolean` | Whether the login attempt succeeded. |
| `old_device_id` | `string` | Device ID prior to change. |
| `new_device_id` | `string` | Device ID after change. |
| `method` | `string` | Password reset channel (e.g., `SMS_OTP`, `CALL_CENTER`). |
| `ref_seq` | `integer` | Sequence number (`seq`) of the earlier event being reviewed by an analyst. |
| `verdict` | `enum` | `FRAUD`, `LEGIT`. |

### 7.5 Customer Block
A customer's profile never changes during a night, and each customer owns exactly one account.

| Field | Type | Description |
| :--- | :--- | :--- |
| `id` | `string` | Customer identifier (`C-...`). |
| `segment` | `enum` | `STUDENT`, `SALARIED`, `BUSINESS`, `ELDERLY`, `EXPAT_FAMILY`, `GENERAL`. |
| `age_band` | `enum` | `18-25`, `26-35`, `36-45`, `46-59`, `60+`. |
| `account_age_days` | `integer` | Days since the account was opened. |
| `last_active_days` | `integer` | Days since last activity prior to tonight. |
| `avg_monthly_out` | `integer` | Average monthly outgoing volume in Taka (can be `0`). |
| `home_geo` | `string` | Customer's usual city or district. |

### 7.6 Counterparty, Beneficiary, and Merchant Blocks

| Field | Type | Description |
| :--- | :--- | :--- |
| `counterparty.account_id` | `string` | Payee's account (`A-...` at Byte City Bank or `X-...` external). |
| `counterparty.bank` | `string` | Payee's bank name. |
| `counterparty.name` | `string` | Payee's name (free text). |
| `counterparty.first_seen` | `date \| null` | `YYYY-MM-DD` when customer first paid this payee, or `null` if never. Key is always required. |
| `beneficiary.account_id` | `string` | Account saved as beneficiary. |
| `beneficiary.bank` | `string` | Beneficiary's bank name. |
| `beneficiary.name` | `string` | Beneficiary's name. |
| `merchant.id` | `string` | Merchant identifier. |
| `merchant.category` | `string` | Merchant category (e.g., `GROCERY`). |
| `merchant.country` | `string` | Merchant country code (e.g., `BD`). |

### 7.7 Session Configuration (`SESSION_START`)

| Field | Type | Description |
| :--- | :--- | :--- |
| `night_start`, `night_end` | `timestamp` | Start and end timestamps of the simulated night. |
| `hold_capacity_per_hour` | `integer` | Maximum number of `HOLD` decisions analysts can absorb per clock hour (Section 10.3). |
| `gap_timeout_ms` | `integer` | Maximum wait duration in milliseconds for a missing prior `seq`. |
| `accounts` | `array` | List of `{account_id, customer_id, balance}` objects representing opening balances. |
| `rules` | `ruleset` | Initial ruleset in English (Rule Language §1). |

### 7.8 Example: Full Money Event

```json
{
  "session_id": "S-014",
  "seq": 6,
  "type": "TRANSFER",
  "ts": "2026-12-10T23:20:00+06:00",
  "received_at": "2026-12-10T23:20:03+06:00",
  "customer": {
    "id": "C-113",
    "segment": "SALARIED",
    "age_band": "26-35",
    "account_age_days": 1460,
    "avg_monthly_out": 30000,
    "last_active_days": 1,
    "home_geo": "Rajshahi"
  },
  "rail": "NPSB",
  "account_id": "A-113",
  "amount": 15000,
  "device_id": "D-ff02",
  "geo": "Dhaka",
  "counterparty": {
    "account_id": "X-771",
    "bank": "Eastern Bank",
    "name": "Rakib Traders",
    "first_seen": null
  },
  "memo": "invest bonus"
}
```

---

## 8. Response Schema

### 8.1 General Structure
Valid events return **HTTP `200`** with:

```json
{
  "decision": "APPROVE",
  "reason_codes": ["NONE"],
  "matched_rules": [],
  "actions": [],
  "balance_after": 35000,
  "facts": {},
  "explanation": "Human-readable explanation faithful to rules and facts."
}
```

Invalid events return **HTTP `400` or `409`** with `{"error": "<CODE>"}`.

### 8.2 Field Rules

| Field | Type | Specification |
| :--- | :--- | :--- |
| `decision` | `enum` | `APPROVE`, `HOLD`, or `DECLINE` for money-out events; `APPROVE` for money-in events; `ACK` for non-money events. |
| `reason_codes` | `array` | Fraud codes from matched rules (in evaluation order), or a single system code from the pipeline. `["NONE"]` if none. **Order matters.** |
| `matched_rules` | `array` | Rule IDs in evaluation order. `[]` if no rule matched or rules were not evaluated. |
| `actions` | `array` | `[]`, or `[{"type": "FREEZE", "account_id": "<id>"}]` (Section 10.2, Step 6). |
| `balance_after` | `integer` | Available balance of `account_id` after this event. **Money events only** (omit or `null` otherwise). |
| `facts` | `object` | Every feature (`f.*`) and built-in fact read by any **enabled** rule in the live ruleset (`null` if missing). Do **not** echo `event.*` fields, disabled rules' facts, or unused features. Omit or send `{}` if rules were not evaluated. |
| `explanation` | `string` | **Required on every money event.** Human-readable explanation faithful to the rules/facts. Not graded. |

**Standard Non-Money Event Response:**
```json
{
  "decision": "ACK",
  "reason_codes": ["NONE"],
  "matched_rules": [],
  "actions": []
}
```

### 8.3 Reason Codes

| Code | Category | Meaning |
| :--- | :--- | :--- |
| `ACCOUNT_TAKEOVER` | Fraud Family | Someone other than the customer took control and is moving money out. |
| `MULE_ACTIVITY` | Fraud Family | Account is receiving and passing on stolen funds. |
| `SOCIAL_ENGINEERING_SCAM` | Fraud Family | Real customer tricked by a criminal into sending money. |
| `CARD_TESTING` | Fraud Family | Stolen card probed with small charges before larger ones. |
| `DORMANT_REACTIVATION` | Fraud Family | Long-inactive account suddenly woken up and drained. |
| `NONE` | Neutral | Nothing to report. |
| `ACCOUNT_FROZEN` | System Code | Source account is currently frozen (never set by rules). |
| `INSUFFICIENT_FUNDS` | System Code | Available balance is less than transaction amount (never set by rules). |
| `HOLD_CAPACITY_EXCEEDED` | System Code | Rules decided `HOLD`, but analyst capacity for that hour is full (never set by rules). |

### 8.4 Error Responses
Return the exact HTTP status and JSON body `{"error": "<CODE>"}`:

| HTTP Status | `error` Code | Trigger Condition |
| :--- | :--- | :--- |
| `400` | `MALFORMED_JSON` | Body is not valid JSON or not a JSON object. |
| `400` | `MISSING_FIELD` | A required field is absent or explicitly `null`. |
| `400` | `INVALID_FIELD` | Wrong data type or impossible value (e.g., $\text{amount} \le 0$, non-integer amount, unknown rail, bad timestamp). |
| `400` | `UNKNOWN_TYPE` | `type` is not a recognized event type. |
| `400` | `UNKNOWN_SESSION` | `session_id` has not received a valid `SESSION_START`. |
| `400` | `UNKNOWN_ACCOUNT` | Money event's `account_id`, or `INTERNAL` transfer's `counterparty.account_id`, is not in `config.accounts`. |
| `409` | `PAYLOAD_MISMATCH` | A previously seen `seq` arrives with a different payload. |
| `409` | `STALE_SEQ` | An event arrives after the night has already moved past its `seq` (via `gap_timeout_ms`). |
| `422` | `COMPILATION_FAILED` | Failed to compile English rules in `SESSION_START` or `RULES_UPDATE`. *(Never the expected answer.)* |

> **Important State Rule:** A `400` error changes **no state**, is **not stored**, and does **not consume its `seq` turn** (the grader may resend a valid event for that `seq` later). Conversely, a `422` **does** consume its `seq` turn (Rule Language §1.8).

---

## 9. The Rules
Fraud rules arrive in `SESSION_START` (`config.rules`) and as full replacements in `RULES_UPDATE` (`rules`). Only `version`, `default`, `id`, `priority`, and `enabled` are structured JSON; each rule's logic (`when`, `then`, `stop`) arrives as a natural-English `text` string. Refer to `Night_Watch_Rule_Language.md` for full parsing rules and the keyword table.

---

## 10. Bank Mechanics

### 10.1 Money In vs. Money Out
- **Money-In Events:** `SALARY_CREDIT` and `REMITTANCE_IN`.
- **Money-Out Events:** `TRANSFER`, `MFS_CASHOUT`, `CARD_TXN`, and `BILL_PAY`.
- **Available Balance:** $\text{Opening Balance} + \sum \text{Credits} - \sum \text{Approved Debits} - \sum \text{Open Holds}$.
- **Decision Effects:**
  - `APPROVE` (money-out): Debits `amount` immediately. If `rail == "INTERNAL"`, credits `counterparty.account_id` immediately.
  - `HOLD` (money-out): Reserves `amount` (deducting from sender's available balance). Does **not** credit an `INTERNAL` receiver unless an analyst later sends `LEGIT`.
  - `DECLINE` (money-out): No balance change.
  - **Money-In:** Always `APPROVE` and credit `amount`, **even if the target account is frozen**.

### 10.2 The Decision Pipeline
Every valid, new money event executes these 7 steps in strict order:

1. **Money Coming In:** If `SALARY_CREDIT` or `REMITTANCE_IN`, credit `amount`, set `decision = "APPROVE"`, `reason_codes = ["NONE"]`, `matched_rules = []`, `actions = []`, and jump to Step 7.
2. **Frozen Account Check:** If `account_id` is frozen, set `decision = "DECLINE"`, `reason_codes = ["ACCOUNT_FROZEN"]`, `matched_rules = []`, `actions = []`, and jump to Step 7.
3. **Insufficient Funds Check:** If `available_balance < amount`, set `decision = "DECLINE"`, `reason_codes = ["INSUFFICIENT_FUNDS"]`, `matched_rules = []`, `actions = []`, and jump to Step 7.
4. **Rule Engine:** Evaluate the live ruleset (Rule Language §1) and compute all required `facts`.
5. **Hold Capacity Check:** If Step 4 resulted in `HOLD` and the current Dhaka clock hour's `hold_capacity_per_hour` is exhausted, override `decision` to `"APPROVE"` and `reason_codes` to `["HOLD_CAPACITY_EXCEEDED"]`. Keep `matched_rules` unchanged.
6. **Freeze Action:** If final `decision == "DECLINE"` and *any* matched `DECLINE` rule had `"freeze": true`, set `actions = [{"type": "FREEZE", "account_id": "<account_id>"}]` and freeze `account_id`. Otherwise `actions = []`.
7. **Apply and Store:** Apply balance changes, record `balance_after`, and store the complete response under `seq` for idempotency.

*(Non-money events bypass this pipeline and return `ACK`.)*

### 10.3 `HOLD` and Analyst Capacity
- Analysts can take at most `hold_capacity_per_hour` holds within each Dhaka clock hour (`00`–`23`) based on the event's `ts`.
- Only **final** `HOLD` decisions consume capacity (a `HOLD` converted to `APPROVE` at Step 5 does not).
- Capacity **never replenishes** within that hour, even if an analyst resolves a hold via `ANALYST_VERDICT`.

### 10.4 Analyst Verdicts (`ANALYST_VERDICT`)
An `ANALYST_VERDICT` targets an earlier event via `ref_seq`:
- **Open Hold Resolution:** If `ref_seq` was decided as `HOLD` and is still unresolved:
  - `verdict == "FRAUD"`: Releases the reserved funds back to the sender's available balance.
  - `verdict == "LEGIT"`: Finalizes the debit (captures funds). If `ref_seq` was an `INTERNAL` transfer, credits the receiving account now.
- **No-Op Cases:** If `ref_seq` was not a `HOLD`, was already resolved, was dropped/never processed, is in the future, or is not a money event, no money changes occur.
- **Payee Fraud Flag:** Regardless of your original decision on `ref_seq` (even if you `DECLINED` it or missed it), a `FRAUD` verdict on a `TRANSFER` permanently marks `counterparty.account_id` as a confirmed fraudster (`counterparty.confirmed_fraud = true`) for all subsequent transfers to that payee in the same night.

### 10.5 Account Freeze (`FREEZE`)
- Once frozen, every subsequent money-out event on that account is declined at Step 2 (`ACCOUNT_FROZEN`).
- Incoming money (`SALARY_CREDIT`, `REMITTANCE_IN`) is **not** blocked.
- A freeze lasts until `SESSION_END` and cannot be lifted.

---

## 11. Scoring
Your service is evaluated across hidden nights. Every graded field (`status`/`error`, `decision`, `reason_codes`, `matched_rules`, `actions`, `balance_after`, and each entry in `facts`) counts as an individual check assigned to one of 9 dimensions:

| Dimension | Marks |
| :--- | :--- |
| **Facts & features** | 18 |
| **Rule engine** | 14 |
| **Concurrency** | 12 |
| **Out-of-order handling** | 12 |
| **Consequences (Taka)** | 12 |
| **Ledger** | 10 |
| **Idempotency** | 9 |
| **Validation** | 7 |
| **Isolation** | 6 |
| **Total** | **100** |

$$\text{Dimension Marks} = \text{Max Marks} \times \frac{\text{Checks Passed in Dimension}}{\text{Total Checks in Dimension}}$$

- **Dynamic State Grading:** If you make an error on an event, subsequent events in that night are graded against what a *correct* engine would do given *your* resulting state—preventing cascading double-penalties.
- **Night Isolation:** Each night is scored independently.

### 11.1 Taka Saved (Consequences)
On every night containing fraud:

$$\text{Saved} = (\text{Taka of fraud held or declined}) - 1.5 \times (\text{Taka of legitimate payments held or declined})$$

$$\text{Night Taka Score} = \text{clamp}\left(\frac{\text{Saved}_{\text{you}}}{\text{Saved}_{\text{correct service}}}, 0, 1\right)$$

$$\text{Consequence Marks} = 12 \times \text{Average}(\text{Night Taka Score across fraud nights})$$

*(Note: Blanket-declining everything yields 0. Executing the official rules accurately yields 1.0.)*

### 11.2 Tie-Breaking & Ranking
1. **Total Score** (out of 100)
2. **Total Taka Saved**
3. **Explanation Video**

---

## 12. Time Limits & Reliability

| Requirement | Threshold | Enforcement |
| :--- | :--- | :--- |
| **Health Readiness** | `GET /health` returns `200` within `90 s` of first ping | Enforced |
| **Per-Request Timeout** | Every `/decide` request answered within `8 s` (including gap holds) | Enforced |
| **Uptime** | Continuous availability for 48 hours (until 12 Dec, 10:00 PM) | Enforced |
| **Expected Load** | Multiple concurrent sessions, bursts of ~`30` requests | Informational |
| **Hosting** | Any public HTTPS provider (a small free-tier instance suffices if efficient) | Guidance |

---

## 13. What You Submit
Before **10:00 PM on 10 December 2026**, submit via the official form:
1. **Base URL** of your deployed HTTPS service.
2. **GitHub Repository** (public or shared with organizers).
3. **Explanation Video** of your architecture and solution (used for tie-breaking).

---

## 14. Companion Files: Night 0
The release bundle includes `Night_Watch_Night_0.json` (Night `P-03`), a full practice night showing exact wave orderings, spoken English rulesets, and expected HTTP responses.
- **Do not hardcode:** Hidden evaluation nights use different accounts, rulesets, thresholds, and wording variations.
- **Self-testing:** Use `Night_Watch_Night_0.json` to build an automated local test harness before deployment.