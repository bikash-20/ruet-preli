# Night Watch — The Rule Language
**RUET CSE Fest 2K27 | AI Hackathon — Mission 01: Online Preliminary**  
*Companion Document to the Night Watch Problem Statement*

---

## About This Document
This document defines the exact formal structure of Byte City Bank's fraud rules, how the risk desk phrases rules in natural English, how compilation failures (`422`) are handled, and the exhaustive **Keyword Table** of every event type, event field, built-in fact, and historical feature.

---

## 1. The Rule Language
A **ruleset** contains a list of rules. Each **rule** consists of a condition (`when`), an outcome (`then`), and a `stop` flag. Conditions compare facts against literal values using strict typed operators. The active ruleset for any event is the one provided in `SESSION_START` or the most recent valid `RULES_UPDATE` prior to that event's `seq`.

Because the risk desk speaks rules in natural English rather than JSON ASTs, your service must:
1. Map every natural-English phrase in `rule.text` to its exact keyword in Section 2.
2. Reconstruct the exact structured rule (`when`, `then`, `stop`).
3. Evaluate the rules deterministically.

### 1.1 JSON Structure (Input vs. Compiled AST)

**Incoming Ruleset JSON:**
```json
{
  "version": "R-1",
  "default": { "decision": "APPROVE", "reason": "NONE" },
  "rules": [
    {
      "id": "R-ATO-02",
      "priority": 10,
      "enabled": true,
      "text": "Natural English rule description..."
    }
  ]
}
```

**Target Compiled Rule Representation:**
```json
{
  "id": "R-ATO-02",
  "when": {
    "all": [
      { "fact": "keyword", "op": "operator", "value": "literal" }
    ]
  },
  "then": {
    "decision": "APPROVE | HOLD | DECLINE",
    "reason": "FRAUD_FAMILY | NONE",
    "freeze": false
  },
  "stop": true
}
```

**Condition Node Grammar:**
- Leaf comparison: `{"fact": "<keyword>", "op": "<operator>", "value": <value>}`
- Conjunction: `{"all": [<cond1>, <cond2>, ...]}`
- Disjunction: `{"any": [<cond1>, <cond2>, ...]}`
- Negation: `{"not": <cond>}`

> **Guarantees:** Rulesets from the grader are always structurally well-formed with at most **5 levels of condition nesting** and follow Section 1.7 conventions. However, a rule may intentionally reference a concept *not* in the Keyword Table—which must evaluate as a **missing fact** (not a compilation error).

### 1.2 Ruleset and Rule Fields

| Field | Type | Semantics |
| :--- | :--- | :--- |
| `version` | `string` | Ruleset identifier (for logging only). |
| `default` | `object` | `{decision, reason}` returned if no enabled rule matches. |
| `id` | `string` | Unique rule ID within the ruleset; recorded in `matched_rules`. Never appears in `text`. |
| `priority` | `integer` | **Ascending evaluation order** (lower integer runs first). Ties break by `id` in **ascending Unicode code-point (ASCII/lexicographical) order**. |
| `enabled` | `boolean` | If `false`, skip the rule completely and do **not** emit its facts in `response.facts`. |
| `text` | `string` | Spoken English encoding `when`, `then`, and `stop`. |

**Parsed `text` Components:**

| Component | Type | Semantics |
| :--- | :--- | :--- |
| `when` | `condition` | Boolean AST determining if the rule matches. |
| `then.decision` | `enum` | `APPROVE`, `HOLD`, or `DECLINE`. |
| `then.reason` | `enum` | One of the 5 fraud families or `NONE`. |
| `then.freeze` | `boolean` | Only applicable to `DECLINE` rules (`false` if omitted). |
| `stop` | `boolean` | If `true` and the rule matches, halt rule evaluation immediately. Always explicitly stated in `text`. |

*Note on Multiple Matched Rules:* When multiple rules match (because `stop` is `false`), `matched_rules` collects their `id`s in evaluation order, `reason_codes` collects their `reason`s in evaluation order (check `Night_Watch_Night_0.json` for exact deduplication/ordering nuances if any), and the final `decision` is determined by the matching rules (typically highest severity `DECLINE > HOLD > APPROVE` or last-wins—verify against `Night_Watch_Night_0.json`).

### 1.3 Condition Evaluation Semantics

| AST Form | Evaluates to `true` when... |
| :--- | :--- |
| `{"fact": f, "op": o, "value": v}` | Comparison of fact `f` with `v` under operator `o` is `true` (Section 1.4). |
| `{"all": [c1, c2, ...]}` | Every child condition is `true`. **Empty `all: []` is `true`.** |
| `{"any": [c1, c2, ...]}` | At least one child condition is `true`. **Empty `any: []` is `false`.** |
| `{"not": c}` | Child condition `c` is `false`. |

Conditions strictly evaluate to `true` or `false` (two-valued logic; never throws an error).

### 1.4 Operators & Strict Typing

| Operator | Expected `value` Type | Evaluates to `true` when... |
| :--- | :--- | :--- |
| `eq`, `neq` | Same JSON type as fact | Exact equality / inequality. Strings are **case-sensitive** with **no whitespace trimming**. |
| `gt`, `gte`, `lt`, `lte` | `integer` | Strict numeric comparison (`>`, `>=`, `<`, `<=`). Fact must be an integer. |
| `in`, `not_in` | `array` | Fact equals at least one / none of the elements (strict type match per element). For `[]`: `in` is `false`, `not_in` is `true`. |
| `contains_any` | `array` of `string` | Both fact (must be `string`) and array elements undergo **Unicode NFC normalization** and **lower-casing**; `true` if fact contains at least one element as a substring. `[]` is `false`; `""` matches any present string. |
| `is_missing` | *(ignored)* | Fact is absent, undefined, or `null`. |

> **CRITICAL RULE — Missing Facts & Type Mismatches:**  
> For **every operator except `is_missing`**, a leaf comparison evaluates to **`false`** if the fact is missing, `null`, or of an incompatible type (including `neq` and `not_in`!). Wrapping that leaf in `{"not": ...}` flips `false` to `true`, which is intentional.  
> - Booleans are **not** numbers (`true != 1`).  
> - All numeric values in rules and facts are integers and may exceed 32-bit bounds (use 64-bit integers / BigInt).

### 1.5 Fact Categories
Every leaf `fact` is one of three kinds (anything not in Section 2 counts as missing):

1. **Event Fields (`event.<path>`):** Direct lookup on the current event JSON (e.g., `event.amount`, `event.customer.segment`). Absent or `null` fields are missing; empty string `""` is present.
2. **Built-in Facts:** Derived properties of the current event/account state (Section 2).
3. **Historical Features (`f.<name>`):** Aggregations computed over the current night's history (Section 1.6 & Section 2).

### 1.6 Feature Computation Rules
1. **History Scope:** History consists of every **valid, non-duplicate event** already processed in the current session in ascending `seq` order, regardless of its decision (`APPROVE`, `HOLD`, `DECLINE`, or `ACK`). Dropped, invalid (`400`), or future events are excluded.
2. **Retroactive Visibility:** Features always query the entire night's history so far—even events that occurred *before* a `RULES_UPDATE` introduced the rule reading that feature.
3. **Key Matching:** Past events only count if their grouping key (`account_id`, `customer.id`, `card_id`, `device_id`, or `counterparty.account_id`) matches the current event's key (with exact type equality). If the current event lacks that key, the feature is **missing** (`null`).
4. **Time Windows:** *"In the $W$ minutes before this event (both ends of the window included)"* means the past event's timestamp $t_{\text{past}}$ satisfies:
   $$t_{\text{current}} - W\text{ minutes} \le t_{\text{past}} \le t_{\text{current}}$$
   *(Note: Since events are processed in `seq` order and `ts` is strictly increasing, "earlier" events have $\text{seq}_{\text{past}} < \text{seq}_{\text{current}}$ and $t_{\text{past}} \le t_{\text{current}}$. Check each feature definition in Section 2 to see whether the current event itself is included or excluded!)*
5. **"Minutes Since" Rounding:** Always whole minutes, **rounded down** (`floor((t_current - t_past_seconds) / 60)`).
6. **Undefined Features:** If a rule mentions a metric not in Section 2 (e.g., an undefined time window or "risk score"), treat it as **missing** (`null`). Never invent custom features.
7. **Evaluation Timing:** Features are only computed when an event reaches Step 4 (Rule Engine) of the decision pipeline.

---

## 1.7 How the Risk Desk Speaks (Parsing Conventions)
The risk desk varies sentence structure freely, but strictly adheres to these exact phrasing conventions so every English text maps unambiguously to one AST:

| Element | Spoken Convention |
| :--- | :--- |
| **Fact & Event Names** | Never uses code identifiers (`f.*`, `event.*`). Uses full descriptive phrases matching Section 2 (e.g., *"outgoing payments (transfers, MFS cash-outs, card payments or bill payments)"*). |
| **Numbers** | Always written in raw digits (`50000`, `60`, `-5`). Never spelled out ("sixty"), abbreviated ("50k", "an hour"), or comma-separated. |
| **Open Strings** | Memos, names, geos, categories, and reset methods appear in double quotes with exact case/spacing/Unicode preserved: `"Cash"`, `"GROCERY"`. |
| **Enum Values** | Expressed via unambiguous plain terms: `"sent by RTGS"` $\rightarrow$ `"RTGS"`, `"elderly customers"` $\rightarrow$ `"ELDERLY"`, `"aged 60 or more"` $\rightarrow$ `"60+"`. |
| **Explicit Type Mismatches** | Booleans are `true`/`false`; `null` is `null`. Intentional type mismatches explicitly state the type: *"the number 1"*, *"the string \"7000\""*. |
| **Boundaries** | `gte`: *"X or more"*, *"at least X"*<br>`lte`: *"X or less"*, *"no more than X"*<br>`gt`: *"more than X"*<br>`lt`: *"less than X"*<br>*(Never uses vague words like "over", "under", "within", "between", "around".)* |
| **Negation & Missing** | `neq`: *"is not equal to"*, *"is something other than"*<br>`not`: *"it is not the case that ..."* (covers the full group following it)<br>`is_missing`: *"is missing or null"*<br>*(Never uses "unless".)* |
| **Lists & Substrings** | `in`: *"is one of"*<br>`not_in`: *"is none of"* (used even for 1-item lists: *"is none of these: \"BD\""*)<br>`contains_any`: *"contains any of these, ignoring case: ..."*<br>Empty lists/groups explicitly state their truth value (e.g., *"one of an empty list of values, which is never true"*). |
| **Logical Grouping** | Never emits ambiguous *"A and B or C"*. Uses explicit grouping: *"both ... and ..."*, *"either ... or ..."*, *"all of these: ..."*, *"any one of these: ..."*, or *"three things: ..."*. |

**Outcome Phrasing (Always Present Once):**

| Outcome Part | Exact Spoken Phrase | AST Mapping |
| :--- | :--- | :--- |
| **Decision** | *"approve it"* / *"hold it (for the analysts)"* / *"decline it"* | `APPROVE` / `HOLD` / `DECLINE` |
| **Reason** | *"as an account takeover"*<br>*"as mule activity"*<br>*"as a social engineering scam"*<br>*"as card testing"*<br>*"as a dormant reactivation"*<br>*"with no fraud reason"* | `ACCOUNT_TAKEOVER`<br>`MULE_ACTIVITY`<br>`SOCIAL_ENGINEERING_SCAM`<br>`CARD_TESTING`<br>`DORMANT_REACTIVATION`<br>`NONE` |
| **Freeze** | *"and freeze the account"* (omitted if `false`) | `"freeze": true` |
| **Stop** | *"and don't check any further rules"*<br>*"and keep checking the rest"* | `"stop": true`<br>`"stop": false` |

*(Forbidden outcome words: "stop", "block", "reject", "flag", "allow".)*

### Worked Compilation Example (Night 0, `P-03`)

**Input English (`R-ATO-02`):**
> *"If the customer's SIM was swapped 60 minutes ago or less, and it's a transfer to a payee they have never paid before, and on top of both of those either the amount is 50000 Taka or more or the account has already sent 1 or more outgoing payments (transfers, MFS cash-outs, card payments or bill payments) in the 10 minutes before this one, then decline it as an account takeover, freeze the account, and don't check any further rules."*

**Compiled AST:**
```json
{
  "id": "R-ATO-02",
  "when": {
    "all": [
      { "fact": "f.mins_since_sim_swap", "op": "lte", "value": 60 },
      { "fact": "counterparty.is_new", "op": "eq", "value": true },
      {
        "any": [
          { "fact": "event.amount", "op": "gte", "value": 50000 },
          { "fact": "f.out_count_10m", "op": "gte", "value": 1 }
        ]
      }
    ]
  },
  "then": {
    "decision": "DECLINE",
    "reason": "ACCOUNT_TAKEOVER",
    "freeze": true
  },
  "stop": true
}
```

---

## 1.8 Compilation Failures (`422`)
- **Success:** Respond with standard `200` `ACK`.
- **Failure:** If your parser/compiler cannot translate a ruleset in `SESSION_START` or `RULES_UPDATE`, return **HTTP `422`** with `{"error": "COMPILATION_FAILED"}`.
- **State Behavior on `422`:**
  - The event **still consumes its `seq` turn** (duplicates of it must also return `422`).
  - If `SESSION_START` fails with `422`, the session is initialized with its `config` and `accounts` but an **empty ruleset** (every event reaching Step 4 receives `rules.default`).
  - If `RULES_UPDATE` fails with `422`, the **previous ruleset remains active**.
- **Penalty:** The expected answer is always `200` `ACK`, so returning `422` automatically fails checks on that event and risks wrong decisions on subsequent events. Compilation time counts toward the `8 s` request timeout.

---

## 2. Exhaustive Keyword Table

### 2.1 Event Types (`event.type`)

| Keyword | Plain Name | Meaning |
| :--- | :--- | :--- |
| `LOGIN` | login | Customer login attempt (`success` indicates outcome). |
| `DEVICE_CHANGE` | device change | Customer switched from `old_device_id` to `new_device_id`. |
| `SIM_SWAP` | SIM swap | Customer's SIM card was replaced. |
| `PASSWORD_RESET` | password reset | Customer reset password via `method` (e.g., `SMS_OTP`, `CALL_CENTER`). |
| `BENEFICIARY_ADD` | beneficiary add | Customer saved a new beneficiary payee. |
| `TRANSFER` | transfer | Outgoing account-to-account transfer over a `rail`. |
| `MFS_CASHOUT` | MFS cash-out | Cash withdrawal via an MFS agent (`agent_id`). |
| `CARD_TXN` | card payment | Card payment at a merchant (`ONLINE` or `POS`). |
| `BILL_PAY` | bill payment | Utility/service bill payment (`biller_category`). |
| `SALARY_CREDIT` | salary credit | Incoming salary deposit (`source`). |
| `REMITTANCE_IN` | incoming remittance | Incoming foreign remittance (`source_country`). |
| `ANALYST_VERDICT` | analyst verdict | Analyst review (`FRAUD` or `LEGIT`) on an earlier `ref_seq`. |

### 2.2 Event Fields (`event.<path>`)

| Keyword | Applicable Events | Meaning |
| :--- | :--- | :--- |
| `event.type` | All | Event type string. |
| `event.amount` | Money events | Transaction amount in whole Taka. |
| `event.account_id` | Money events | Customer's Byte City Bank account ID (`A-...`). |
| `event.customer.id` | Customer events | Customer ID (`C-...`). |
| `event.customer.segment` | Customer events | `STUDENT`, `SALARIED`, `BUSINESS`, `ELDERLY`, `EXPAT_FAMILY`, `GENERAL`. |
| `event.customer.age_band` | Customer events | `18-25`, `26-35`, `36-45`, `46-59`, `60+`. |
| `event.customer.account_age_days` | Customer events | Days since account opening. |
| `event.customer.last_active_days` | Customer events | Days since last activity before tonight. |
| `event.customer.avg_monthly_out` | Customer events | Average monthly outgoing Taka. |
| `event.customer.home_geo` | Customer events | Customer's usual city/district. |
| `event.geo` | `TRANSFER`, `MFS_CASHOUT`, `LOGIN` | City/district where event occurred. |
| `event.device_id` | `TRANSFER`, `LOGIN`, `PASSWORD_RESET` | Device identifier used. |
| `event.rail` | `TRANSFER` | `NPSB`, `BEFTN`, `RTGS`, `INTERNAL`. |
| `event.memo` | `TRANSFER`, `MFS_CASHOUT` | Customer-entered memo text (may be absent/`null`). |
| `event.counterparty.account_id` | `TRANSFER` | Payee account ID (`A-...` or `X-...`). |
| `event.counterparty.bank` | `TRANSFER` | Payee bank name. |
| `event.counterparty.name` | `TRANSFER` | Payee name. |
| `event.counterparty.first_seen` | `TRANSFER` | Date (`YYYY-MM-DD`) customer first paid payee, or `null`. |
| `event.agent_id` | `MFS_CASHOUT` | MFS agent ID. |
| `event.card_id` | `CARD_TXN` | Card ID used. |
| `event.merchant.id` | `CARD_TXN` | Merchant ID. |
| `event.merchant.category` | `CARD_TXN` | Merchant category (e.g., `GROCERY`). |
| `event.merchant.country` | `CARD_TXN` | Merchant country code (e.g., `BD`). |
| `event.entry_mode` | `CARD_TXN` | `ONLINE` or `POS`. |
| `event.biller_category` | `BILL_PAY` | Bill category (e.g., `ELECTRICITY`). |
| `event.source` | `SALARY_CREDIT` | Salary payer/source. |
| `event.source_country` | `REMITTANCE_IN` | Country of remittance origin. |
| `event.success` | `LOGIN` | Boolean indicating login success. |
| `event.old_device_id` | `DEVICE_CHANGE` | Previous device ID. |
| `event.new_device_id` | `DEVICE_CHANGE` | New device ID. |
| `event.method` | `PASSWORD_RESET` | Reset method (e.g., `SMS_OTP`, `CALL_CENTER`). |
| `event.beneficiary.account_id` | `BENEFICIARY_ADD` | Saved beneficiary account ID. |
| `event.beneficiary.bank` | `BENEFICIARY_ADD` | Saved beneficiary bank. |
| `event.beneficiary.name` | `BENEFICIARY_ADD` | Saved beneficiary name. |
| `event.ref_seq` | `ANALYST_VERDICT` | Target `seq` of the analyst verdict. |
| `event.verdict` | `ANALYST_VERDICT` | `FRAUD` or `LEGIT`. |

### 2.3 Built-in Facts

| Keyword | Type | Scope | Definition |
| :--- | :--- | :--- | :--- |
| `account.balance` | `integer` | Money-out only | Available spendable balance of `account_id` immediately *before* this event. |
| `txn.hour` | `integer` | Money-out only | Hour (`0`–`23`) in Dhaka time (`UTC+06:00`) when the event occurred. |
| `txn.geo_is_home` | `boolean` | Money-out with `geo` | `true` iff `event.geo === event.customer.home_geo`. Missing on events without `geo`. |
| `txn.amount_pct_of_monthly_avg` | `integer` | Money-out only | $\lfloor (\text{amount} \times 100) / \max(1, \text{avg\_monthly\_out}) \rfloor$. |
| `counterparty.is_new` | `boolean` | `TRANSFER` only | `true` iff `event.counterparty.first_seen === null`. |
| `counterparty.first_seen_days` | `integer` | `TRANSFER` only | Calendar days in Dhaka time between `first_seen` and event `ts`. Missing if `first_seen` is `null`. |
| `counterparty.confirmed_fraud` | `boolean` | `TRANSFER` only | `true` if an earlier `ANALYST_VERDICT` with `verdict == "FRAUD"` targeted any `TRANSFER` to this `counterparty.account_id`. |
| `counterparty.mins_since_beneficiary_add` | `integer` | `TRANSFER` only | Full minutes ($\lfloor \Delta t / 60 \rfloor$) since this customer last added `beneficiary.account_id == counterparty.account_id`. Missing if never added tonight. |

### 2.4 Historical Features (`f.<name>`)

> **Legend:**  
> - **Inc?** = Whether the **current event** is included if it matches the event type/filter (`Yes` vs `No`).  
> - **Empty** = Value returned when zero historical events match (`0` vs `null`/missing).  
> - All windows $[t - W, t]$ are inclusive of both endpoints.

| Keyword | Event Types | Filter | Group Key | Window ($W$) | Aggregation | Inc? | Empty |
| :--- | :--- | :--- | :--- | :--- | :--- | :--- | :--- |
| `f.agents_90m` | `MFS_CASHOUT` | — | `account_id` | `90 m` | Distinct `event.agent_id` count | **Yes** | `0` |
| `f.bills_20m` | `BILL_PAY` | — | `account_id` | `20 m` | Event count | No | `0` |
| `f.card_30m` | `CARD_TXN` | — | `card_id` | `30 m` | Event count | No | `0` |
| `f.card_cnt_5m` | `CARD_TXN` | — | `card_id` | `5 m` | Event count | No | `0` |
| `f.card_count_10m` | `CARD_TXN` | — | `card_id` | `10 m` | Event count | No | `0` |
| `f.card_max_120m` | `CARD_TXN` | — | `card_id` | `120 m` | Max `event.amount` | **Yes** | `null` |
| `f.card_max_30m` | `CARD_TXN` | — | `card_id` | `30 m` | Max `event.amount` | No | `null` |
| `f.card_txn_15m` | `CARD_TXN` | — | `card_id` | `15 m` | Event count | No | `0` |
| `f.cash_count_60m` | `MFS_CASHOUT` | — | `customer.id` | `60 m` | Event count | No | `0` |
| `f.cash_max_45m` | `MFS_CASHOUT` | — | `account_id` | `45 m` | Max `event.amount` | No | `null` |
| `f.cashouts_10m` | `MFS_CASHOUT` | — | `account_id` | `10 m` | Event count | No | `0` |
| `f.cp_senders_30m` | `TRANSFER` | — | `counterparty.account_id` | `30 m` | Distinct `event.account_id` count | **Yes** | `0` |
| `f.cust_amt_60m` | `TRANSFER`, `LOGIN` | Has `amount` | `customer.id` | `60 m` | Sum of `event.amount` | No | `0` |
| `f.dev_big_60m` | `TRANSFER`, `MFS_CASHOUT` | `amount >= 10000` | `device_id` | `60 m` | Event count | No | `0` |
| `f.dev_fail_30m` | `LOGIN` | `success == false` | `device_id` | `30 m` | Event count | No | `0` |
| `f.dev_people_60m` | `LOGIN`, `TRANSFER` | — | `device_id` | `60 m` | Distinct `event.customer.id` count | No | `0` |
| `f.devices_60m` | `LOGIN` | — | `customer.id` | `60 m` | Distinct `event.device_id` count | No | `0` |
| `f.failed_25m` | `LOGIN` | `success == false` | `customer.id` | `25 m` | Event count | No | `0` |
| `f.failed_logins_{N}m`<br>*($N \in \{20, 30, 45, 60\}$)* | `LOGIN` | `success == false` | `customer.id` | $N\text{ m}$ | Event count | No | `0` |
| `f.last_memo` | `TRANSFER` | Latest earlier | `account_id` | Tonight | `event.memo` of latest earlier transfer | No | `null` |
| `f.last_out_memo` | `TRANSFER`, `MFS_CASHOUT` | Latest earlier | `account_id` | Tonight | `event.memo` of latest earlier event | No | `null` |
| `f.last_reset_method` | `PASSWORD_RESET` | Latest earlier | `customer.id` | Tonight | `event.method` of latest earlier reset | No | `null` |
| `f.mins_since_device_change` | `DEVICE_CHANGE` | Latest earlier | `customer.id` | Tonight | $\lfloor (t - t_{\text{latest}}) / 60 \rfloor$ | No | `null` |
| `f.mins_since_fail` | `LOGIN` | `success == false` | `customer.id` | Tonight | $\lfloor (t - t_{\text{latest}}) / 60 \rfloor$ | No | `null` |
| `f.mins_since_login` | `LOGIN` | `success == true` | `customer.id` | Tonight | $\lfloor (t - t_{\text{latest}}) / 60 \rfloor$ | No | `null` |
| `f.mins_since_out` | `TRANSFER`, `MFS_CASHOUT`, `CARD_TXN`, `BILL_PAY` | Latest earlier | `account_id` | Tonight | $\lfloor (t - t_{\text{latest}}) / 60 \rfloor$ | No | `null` |
| `f.mins_since_reset` | `PASSWORD_RESET` | Latest earlier | `customer.id` | Tonight | $\lfloor (t - t_{\text{latest}}) / 60 \rfloor$ | No | `null` |
| `f.mins_since_sim_swap` | `SIM_SWAP` | Latest earlier | `customer.id` | Tonight | $\lfloor (t - t_{\text{latest}}) / 60 \rfloor$ | No | `null` |
| `f.new_device` | `DEVICE_CHANGE` | Latest earlier | `customer.id` | Tonight | `event.new_device_id` of latest earlier change | No | `null` |
| `f.out_cnt_60m` | `TRANSFER`, `MFS_CASHOUT`, `CARD_TXN`, `BILL_PAY` | — | `account_id` | `60 m` | Event count | No | `0` |
| `f.out_count_{N}m`<br>*($N \in \{10, 15, 20, 25, 30\}$)* | `TRANSFER`, `MFS_CASHOUT`, `CARD_TXN`, `BILL_PAY` | — | `account_id` | $N\text{ m}$ | Event count | No | `0` |
| `f.out_new_sum_90m` | `TRANSFER` | `counterparty.first_seen == null` | `account_id` | `90 m` | Sum of `event.amount` | No | `0` |
| `f.out_sum_30m_inc` | `TRANSFER`, `MFS_CASHOUT`, `CARD_TXN`, `BILL_PAY` | — | `account_id` | `30 m` | Sum of `event.amount` | **Yes** | `0` |
| `f.out_sum_{N}m`<br>*($N \in \{15, 30, 60, 90\}$)* | `TRANSFER`, `MFS_CASHOUT`, `CARD_TXN`, `BILL_PAY` | — | `account_id` | $N\text{ m}$ | Sum of `event.amount` | No | `0` |
| `f.payers_60m` | `TRANSFER` | — | `counterparty.account_id` | `60 m` | Distinct `event.account_id` count | No | `0` |
| `f.senders_15m` | `TRANSFER` | — | `counterparty.account_id` | `15 m` | Distinct `event.account_id` count | **Yes** | `0` |
| `f.senders_to_cp_60m` | `TRANSFER` | — | `counterparty.account_id` | `60 m` | Distinct `event.account_id` count | **Yes** | `0` |
| `f.small_card_10m` | `CARD_TXN` | `amount <= 100` | `card_id` | `10 m` | Event count | No | `0` |
| `f.tr_max_60m` | `TRANSFER` | — | `account_id` | `60 m` | Max `event.amount` | No | `null` |

*(Note: For `f.last_memo`, `f.last_out_memo`, `f.last_reset_method`, and `f.new_device`, look at the **single latest earlier event** of the matching type(s); if that specific latest event lacks the target field or has it as `null`, return `null` rather than searching further back.)*