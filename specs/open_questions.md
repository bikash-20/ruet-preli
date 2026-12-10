# Open Questions & Ambiguity Register

Every point where the specification admits more than one reading. Each entry records
the quoted text, the possible readings, the default we implement, and whether it still
needs a ruling.

The rule: when a reading is ambiguous, implement the **most conservative** one — the
reading that produces the same answer under every plausible grader implementation, or
the one that loses the fewest checks if wrong.

| # | Location | Quoted text | Readings | Default | Status |
|---|---|---|---|---|---|
| 1 | PS §8.2 `facts` | "the value of every feature and every built-in fact that an enabled rule of the live ruleset reads" | (a) every fact read by **any enabled rule**, whether or not it matched; (b) only facts read by the rule that **matched** | **(b)** — Night 0 seq 6 shows only R-ATO-03's facts; R-ATO-02's `event.amount` is absent | **Resolved by evidence** — practice night |
| 2 | PS §8.2 `facts` | "every feature and every built-in fact" | Does this include `event.*` fields? | Practice night includes `counterparty.is_new` (built-in) and `f.*` (features), and R-ATO-03 does not read any `event.*` field, so `event.*` inclusion is **unproven** | **Open** — see below |
| 3 | PS §6 | "Answer a duplicate with exactly the response we gave that `seq` the first time" | (a) replay the stored response verbatim; (b) re-evaluate | **(a)** — replay verbatim, including the stored `facts` | Resolved by text |
| 4 | PS §8.4 `STALE_SEQ` | "An event arrives after the night has already moved past its seq without it" | What triggers "moved past"? (a) a higher seq was processed; (b) a `gap_timeout_ms` elapsed | **(b)** with (a) as the trigger to start the timer. The grader gives 1500 ms gaps and late copies arrive ≥ 4 s later, so a seq that arrives > 1.5 s after a higher seq landed is stale | **Open** — needs care |
| 5 | PS §8.4 `PAYLOAD_MISMATCH` | "A seq we already have arrives with a different payload" | Is a duplicate with a *different* payload a 409, and does it take the seq's turn? | 409, does **not** change state (spec says only 422 takes the turn) | Resolved by text |
| 6 | RL §1.6 #2 | "including events from before the `RULES_UPDATE` where rule first read it, and whether the ruleset was live when that event arrived" | Does "whether the ruleset was live" change the count? | It is a **clarification, not a filter**: history includes all valid processed events regardless of which ruleset was live | Resolved by reading |
| 7 | RL §1.4 | "Every number in a ruleset and every numeric fact is a whole number and may exceed 32 bits" | Integer width | Use 64-bit (`int64`) throughout; amounts and sums can exceed 2^31 | Resolved |
| 8 | RL §1.6 #4 | "both ends of the window included" + "Minutes are whole minutes, rounded down" | Window is `[t-W, t]` on raw timestamps, or on minute-truncated timestamps? | **Raw timestamps**: `past.ts >= t - W*60s && past.ts <= t`. "Minutes rounded down" describes the *feature output* (e.g. `f.mins_since_sim_swap`), not the window filter | **Open** — verify against practice |
| 9 | PS §10.3 | "at most `hold_capacity_per_hour` holds in each hour, by the Dhaka clock, in which the held events happened" | Is the hour keyed on the event's `ts` (when it happened)? | Yes — `ts`, Dhaka local hour, `22:00`–`22:59` is one bucket | Resolved by text |
| 10 | PS §10.2 #5 | "The decision is HOLD and this hour's capacity is used up" | Does the *event's* hour bucket get consumed, or the hour the rule was evaluated? | The **event's** `ts` hour (matches PS §10.3 wording) | Resolved by text |
| 11 | PS §10.4 | "`LEGIT` turns the reservation into a final debit (captured), and on an `INTERNAL` transfer credits the receiving account" | On LEGIT for a non-INTERNAL transfer, is the money just gone (as if approved)? | Yes — the reservation becomes a final debit; the balance was already reduced at HOLD time, so nothing further moves for non-INTERNAL | Resolved by text |
| 12 | PS §10.4 | "`FRAUD` returns the reserved amount to the sender (released)" | Does a released INTERNAL transfer debit the receiver? | **Yes** — release must undo the credit that would have happened. But note: at HOLD time an INTERNAL transfer's receiver was **not** credited (PS §10.1), so release needs no receiver change | **Open** — depends on whether we credit receivers at HOLD time |
| 13 | PS §10.1 | "An approved `INTERNAL` transfer credits the receiving A- account immediately. A held one credits it only if an analyst later says LEGIT." | When is the receiver credited for an APPROVE? | At the same time as the debit, in step 7 | Resolved by text |
| 14 | RL §1.5 `counterparty.first_seen_days` | "How many days ago, counted on a calendar in Dhaka" | Calendar days or 24-hour periods? | **Calendar days** in Dhaka: difference between the Dhaka-local date of `first_seen` and the Dhaka-local date of the event's `ts` | **Open** |
| 15 | RL §1.6 #3 | "A current event with no value there counts no value." | For a feature keyed on payee account, when the current event is not a TRANSFER, does it get 0 or missing? | The feature is only computed for events that reach the rule engine (money-out). A non-transfer money-out event has no `counterparty.account_id`, so the feature is **missing**, not 0 | **Open** |
| 16 | PS §8.2 | `balance_after` — "omit it or send null otherwise" | For non-money events, omit or null? | **Omit** — "omit it or send null otherwise" allows both; omitting is cleaner. But the grader compares field-by-field and ignores unlisted fields, so either is safe | Resolved |
| 17 | PS §8.4 | `UNKNOWN_ACCOUNT` — "A money event's `account_id` … is not in `config.accounts`" | Does this apply to money **in** events too? | Yes — "a money event's" covers both | Resolved by text |
| 18 | PS §8.4 | `MISSING_FIELD` — "absent, or present with the value null" | Does an absent optional `memo` count? | No — `memo` is optional, so its absence is fine | Resolved by text |
| 19 | PS §5.1 | 422 allowed "only on `SESSION_START` and `RULES_UPDATE`" | What if the ruleset text mentions an undefined keyword? | RL §1.6 #5: that fact reads as **missing**, not a compile failure. A rule may "on purpose, mention something the keyword table does not define". So it compiles, and the leaf is false | Resolved by text |
| 20 | RL §1.8 | "If you cannot compile a ruleset, answer 422" | When *should* we fail to compile? | Only when the text cannot be parsed into a condition at all. Since a rule may mention undefined things and still compile, **never** fail on an unknown keyword — fail only on unparseable structure | **Open** — design decision |
| 21 | PS §7.4 | `amount` — "Positive whole Taka" | Is `amount` allowed to be 0? | No — "positive" means ≥ 1. `0` or negative → `INVALID_FIELD` | Resolved by text |
| 22 | PS §8.1 | Response for non-money events | Does a non-money event that reached the rule engine include `facts`? | Non-money events **skip all pipeline steps** (PS §10.2), so they never reach the rule engine → plain ACK with no `facts` | Resolved by text |
| 23 | RL §1.7 | Lists: "is none of these", "is one of" | Does a one-element list still work? | Yes — "also for a list of one element" | Resolved by text |
| 24 | RL §1.7 | "is not equal to" | Is `neq` ever a list operation? | No — "is not equal to is only ever `neq`". `contains_any` is the only list-ish op and is never phrased as "not equal to" | Resolved by text |
| 25 | PS §10.2 #6 | Freeze on DECLINE | Does the freeze apply to the **source** account? | Yes — "the account is frozen" = `account_id` of the event | Resolved by text |
| 26 | RL §1.4 `contains_any` | "the fact contains at least one element as a substring" | Substring of the fact, or fact contained in the element? | The **fact contains the element** as a substring (element is the needle) | Resolved by text |
| 27 | PS §8.3 | `reason_codes` ordering | When multiple rules match, is the order the rule evaluation order? | Yes — `matched_rules` is in evaluation order; `reason_codes` mirrors it | Resolved by text |
| 28 | PS §10.2 #4 | "Evaluate the live ruleset" | If **no** rule matches, what is the decision? | The ruleset's `default` (`{decision, reason}`), and `reason_codes` = `[default.reason]` | Resolved by text |
| 29 | RL §1.2 | "Ties are broken by id in ascending code-point order" | — | Sort by `(priority asc, id asc)` on the raw string bytes | Resolved by text |
| 30 | PS §6 | "Several of our nights run at the same time" | Concurrency model | Per-session locks; the `session_id` is the unit of isolation. A global lock would serialise nights and risk the 8 s budget | Resolved |

---

## The two that matter most

### #2 — Does `facts` include `event.*` fields?

The spec says "every feature and every built-in fact that an enabled rule … reads".
`event.*` fields are neither features nor built-in facts — they are the third category
of fact (RL §1.5). Two readings:

- (a) Only features and built-in facts → `event.amount` never appears in `facts`.
- (b) All three categories → `event.amount` appears when a matched rule reads it.

**Evidence.** Night 0 seq 6, rule R-ATO-03, matched. Its facts are exactly:
`f.mins_since_sim_swap`, `counterparty.is_new`, `f.out_count_10m`, `f.failed_logins_45m`.

R-ATO-03's text: *"If the customer has failed to log in 2 or more times in the 45
minutes before this event, and their SIM was swapped 60 minutes ago or less, hold it
for the analysts as an account takeover, and keep checking the rest."*

It reads exactly two things: `f.failed_logins_45m` and `f.mins_since_sim_swap`. But
the expected `facts` contains **four** entries, including `counterparty.is_new` and
`f.out_count_10m` — which R-ATO-03 does **not** read. Those are R-ATO-02's facts.

So the actual behaviour is **not** "facts of the matched rule". It is closer to:
*facts of the enabled rules of the live ruleset* — which would be all of
R-ATO-02's and R-ATO-03's facts, minus `event.amount`.

**Why `event.amount` is absent.** R-ATO-02 reads `event.amount`. If the set were
"all facts read by all enabled rules", `event.amount` would be present. It is not.
So `event.*` fields are excluded — reading (a) — but the set spans **all enabled
rules**, not just the matched one.

**Working conclusion.** `facts` = the union of facts read by **all enabled rules of
the live ruleset**, restricted to **features and built-in facts** (no `event.*`
fields), evaluated for the current event.

This is consistent with:
- PS §8.2 "an enabled rule of the live ruleset reads" — the live ruleset, not the
  matched rule;
- "Do not echo `event.*` fields, disabled rules' facts, or features no rule reads" —
  three explicit exclusions, and `event.*` is listed first and separately from
  "disabled rules' facts", which only makes sense if the inclusion rule covers
  features + built-ins and `event.*` is excluded as a *category*;
- the practice night: R-ATO-02 is enabled but did not match, yet its
  `f.out_count_10m` and `counterparty.is_new` are present.

**Remaining doubt.** Whether the set is "all enabled rules" or "the rules evaluated
up to the point of a stop". In the practice night R-ATO-02 (priority 10) is evaluated
before R-ATO-03 (priority 20), R-ATO-02 does not match, R-ATO-03 matches with
`stop: false` → both evaluated. Both readings agree here. If a rule with
`stop: true` matched first, "rules evaluated up to the stop" would exclude later
rules' facts. **We implement "all enabled rules in the live ruleset"** — the
literal reading of PS §8.2 — and revisit if a discrepancy appears.

**Facts of a rule that never matched are still computed.** Confirmed by the practice
night: `f.out_count_10m` = 0 and `counterparty.is_new` = true are R-ATO-02's facts
and R-ATO-02 did not match.

### #4 — When is a seq "stale"?

PS §8.4: `STALE_SEQ` = "An event arrives after the night has already moved past its
seq without it."

The night "moves past" a seq when a higher seq has been processed **and** the
`gap_timeout_ms` (1500 ms) has elapsed since. The grader's timing rules confirm
this: "A late copy of a dropped event arrives at least 4 s after its slot was given
up" — 4 s > 1.5 s, so a late copy of a dropped event must be answered `STALE_SEQ`,
not processed.

The alternative — a higher seq alone triggers staleness — would break the
out-of-order wave: in Night 0, seq 4 arrives before seq 3. If seq 4 made seq 3
stale, seq 3 would be rejected. But the expected answer for seq 3 is a normal ACK.
So a higher seq alone must **not** make a lower seq stale; only the elapsed gap
timeout does.

**Implementation.** Per session, track the highest processed seq and the wall-clock
time it was processed. When an event arrives with seq < highest processed:
- if `now - processedAt(highest) > gap_timeout_ms` → `STALE_SEQ` (409);
- else → hold it in a pending buffer and **wait** for the missing seq, up to the
  remaining gap timeout, then re-evaluate.

The 8 s per-request budget bounds the wait: 1.5 s gap timeout + processing is well
inside 8 s.

**Waiting on a missing seq.** This is the "never wait forever for an event that is
lost" requirement (PS §3). We must hold the request open until either the missing seq
arrives or the gap timeout expires. The grader's "stagger inside an out-of-order wave
is at most 100 ms" means the wait is short in practice.
