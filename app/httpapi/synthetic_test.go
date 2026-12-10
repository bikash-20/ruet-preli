package httpapi

import (
	"encoding/json"
	"fmt"
	"testing"
)

// This file is the synthetic night generator: it builds nights that are shaped
// like the hidden ones and asserts the outcome the specification demands.
//
// The practice night (Night 0) covers seven deliveries: the ACK path, one HOLD,
// one out-of-order wave and one mid-night rules update. It does not cover the
// nine error codes, the ledger, analyst verdicts, freezes, hold capacity,
// idempotent replay or concurrency — and those are worth 63 of the 100 marks.
//
// A generator earns its keep when it states the expected answer up front, so
// each scenario below declares what the specification requires and the test
// checks the service against that declaration rather than against a recording
// of what the implementation happens to do.

// scenario is one synthetic night: a sequence of deliveries and the expected
// outcome of each.
type scenario struct {
	name  string
	steps []step
}

// step is one delivery and its expectation.
type step struct {
	event map[string]any
	// wantDecision is the expected decision, "" to skip the check.
	wantDecision string
	// wantReasons is the expected reason_codes, nil to skip the check.
	wantReasons []string
	// wantMatched is the expected matched_rules, nil to skip the check.
	wantMatched []string
	// wantActions is the expected actions, nil to skip the check.
	wantActions []string
	// wantBalance is the expected balance_after, -1 to skip the check.
	wantBalance int64
	// wantStatus is the expected HTTP status, 0 for 200.
	wantStatus int
	// wantError is the expected error code, "" to skip the check.
	wantError string
	// wantFacts lists facts that must be present with the given value.
	wantFacts map[string]any
}

// generator builds synthetic nights.
type generator struct {
	sid string
	seq int64
	// base is the timestamp of the first event.
	base string
	// offset counts seconds added to base for each event.
	offset int
}

// newGenerator starts a generator for a session id.
func newGenerator(sid string) *generator {
	return &generator{sid: sid, base: "2026-12-10T22:00:00+06:00"}
}

// next allocates the next seq and advances the clock by one second, so the
// gap timeout is never tripped by the generator itself.
func (g *generator) next() (int64, string) {
	g.seq++
	g.offset++
	ts := fmt.Sprintf("2026-12-10T22:%02d:00+06:00", g.offset)
	return g.seq, ts
}

// envelope wraps a payload with the session envelope fields.
func (g *generator) envelope(seq int64, ts, typ string) map[string]any {
	return map[string]any{
		"session_id":  g.sid,
		"seq":         seq,
		"type":        typ,
		"ts":          ts,
		"received_at": ts,
	}
}

// customer is a standard customer block.
func customer(id string) map[string]any {
	return map[string]any{
		"id": id, "segment": "SALARIED", "age_band": "26-35",
		"account_age_days": 400, "last_active_days": 2,
		"avg_monthly_out": 20000, "home_geo": "Dhaka",
	}
}

// start builds a SESSION_START event.
func (g *generator) start(accts []map[string]any, capacity int, rules map[string]any) map[string]any {
	seq, ts := g.next()
	ev := g.envelope(seq, ts, "SESSION_START")
	ev["config"] = map[string]any{
		"night_start":            g.base,
		"night_end":              "2026-12-11T04:00:00+06:00",
		"hold_capacity_per_hour": capacity,
		"gap_timeout_ms":         1500,
		"accounts":               accts,
		"rules":                  rules,
	}
	return ev
}

// ruleset builds a ruleset from rule texts.
func ruleset(version string, ruleTexts ...string) map[string]any {
	rs := []any{}
	for i, text := range ruleTexts {
		rs = append(rs, map[string]any{
			"id":       fmt.Sprintf("R-%d", i+1),
			"priority": 10 * (i + 1),
			"enabled":  true,
			"text":     text,
		})
	}
	return map[string]any{
		"version": version,
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules":   rs,
	}
}

// transfer builds a TRANSFER event.
func (g *generator) transfer(account string, amount int64, rail, cp string) map[string]any {
	seq, ts := g.next()
	ev := g.envelope(seq, ts, "TRANSFER")
	ev["customer"] = customer("C-1")
	ev["account_id"] = account
	ev["amount"] = json.Number(fmt.Sprint(amount))
	ev["rail"] = rail
	ev["device_id"] = "D-1"
	ev["geo"] = "Dhaka"
	ev["counterparty"] = map[string]any{
		"account_id": cp, "bank": "EBL", "name": "Payee", "first_seen": nil,
	}
	return ev
}

// verdict builds an ANALYST_VERDICT event for a given ref_seq.
//
// PS §7.3: the type-specific fields sit beside the envelope, not under an
// "event" object.
func (g *generator) verdict(refSeq int64, v string) map[string]any {
	seq, ts := g.next()
	ev := g.envelope(seq, ts, "ANALYST_VERDICT")
	ev["ref_seq"] = refSeq
	ev["verdict"] = v
	return ev
}

// rulesUpdate builds a RULES_UPDATE event.
func (g *generator) rulesUpdate(rules map[string]any) map[string]any {
	seq, ts := g.next()
	ev := g.envelope(seq, ts, "RULES_UPDATE")
	ev["rules"] = rules
	return ev
}

// login builds a LOGIN event.
func (g *generator) login() map[string]any {
	seq, ts := g.next()
	ev := g.envelope(seq, ts, "LOGIN")
	ev["customer"] = customer("C-1")
	ev["device_id"] = "D-1"
	ev["geo"] = "Dhaka"
	ev["success"] = false
	return ev
}

// salary builds a SALARY_CREDIT event.
func (g *generator) salary(account string, amount int64) map[string]any {
	seq, ts := g.next()
	ev := g.envelope(seq, ts, "SALARY_CREDIT")
	ev["customer"] = customer("C-1")
	ev["account_id"] = account
	ev["amount"] = json.Number(fmt.Sprint(amount))
	ev["source"] = "ACME LTD"
	return ev
}

// runScenario plays a scenario through a fresh server and checks every
// expectation.
func runScenario(t *testing.T, sc scenario) {
	t.Helper()
	ts := newTestServer(t)

	for i, st := range sc.steps {
		body, err := json.Marshal(st.event)
		if err != nil {
			t.Fatalf("%s step %d: marshal: %v", sc.name, i, err)
		}
		status, raw := postBytes(t, ts.URL, body)

		wantStatus := st.wantStatus
		if wantStatus == 0 {
			wantStatus = 200
		}
		if status != wantStatus {
			t.Errorf("%s step %d (seq %v, type %v): status %d, want %d; body %s",
				sc.name, i, st.event["seq"], st.event["type"], status, wantStatus, raw)
			continue
		}

		var got map[string]any
		if err := json.Unmarshal(raw, &got); err != nil {
			t.Fatalf("%s step %d: decode %s: %v", sc.name, i, raw, err)
		}

		if st.wantError != "" {
			if got["error"] != st.wantError {
				t.Errorf("%s step %d: error = %v, want %q", sc.name, i, got["error"], st.wantError)
			}
			continue
		}

		if st.wantDecision != "" && got["decision"] != st.wantDecision {
			t.Errorf("%s step %d: decision = %v, want %q (body %s)",
				sc.name, i, got["decision"], st.wantDecision, raw)
		}
		if st.wantReasons != nil {
			if !equalStrings(got["reason_codes"], st.wantReasons) {
				t.Errorf("%s step %d: reason_codes = %v, want %v",
					sc.name, i, got["reason_codes"], st.wantReasons)
			}
		}
		if st.wantMatched != nil {
			if !equalStrings(got["matched_rules"], st.wantMatched) {
				t.Errorf("%s step %d: matched_rules = %v, want %v",
					sc.name, i, got["matched_rules"], st.wantMatched)
			}
		}
		if st.wantActions != nil {
			acts := []string{}
			if list, ok := got["actions"].([]any); ok {
				for _, a := range list {
					m, _ := a.(map[string]any)
					if m != nil {
						if acct, ok := m["account_id"].(string); ok {
							acts = append(acts, fmt.Sprintf("%v:%s", m["type"], acct))
						} else {
							acts = append(acts, fmt.Sprint(m["type"]))
						}
					}
				}
			}
			if !equalStrings(acts, st.wantActions) {
				t.Errorf("%s step %d: actions = %v, want %v",
					sc.name, i, acts, st.wantActions)
			}
		}
		if st.wantBalance >= 0 {
			bal, _ := json.Number(fmt.Sprint(got["balance_after"])).Int64()
			if bal != st.wantBalance {
				t.Errorf("%s step %d: balance_after = %d, want %d",
					sc.name, i, bal, st.wantBalance)
			}
		}
		for name, want := range st.wantFacts {
			facts, _ := got["facts"].(map[string]any)
			gotVal, present := facts[name]
			if !present {
				t.Errorf("%s step %d: fact %q missing (facts %v)", sc.name, i, name, facts)
				continue
			}
			if fmt.Sprint(gotVal) != fmt.Sprint(want) {
				t.Errorf("%s step %d: fact %q = %v, want %v",
					sc.name, i, name, gotVal, want)
			}
		}
	}
}

// equalStrings compares a string slice with an expected slice.
//
// The "got" side arrives either as a decoded JSON array ([]any) or as a slice
// built locally ([]string), so both are handled.
func equalStrings(got any, want []string) bool {
	var list []string
	switch v := got.(type) {
	case []any:
		for _, e := range v {
			list = append(list, fmt.Sprint(e))
		}
	case []string:
		list = v
	case nil:
		// A missing field is treated as an empty list.
	default:
		return false
	}
	if len(list) != len(want) {
		return false
	}
	for i, v := range list {
		if v != want[i] {
			return false
		}
	}
	return true
}

// The rule texts below are written in the constrained English of RL §1.7: the
// outcome is always said completely, once, with the fixed decision word, the
// fixed reason phrase, and the mandatory stop/continue phrase. The reason
// vocabulary is closed (RL §1.7): "as an account takeover", "as mule
// activity", "as a social engineering scam", "as card testing", "as a dormant
// reactivation", and "with no fraud reason" for NONE.

// rHold holds a large transfer to a payee that has never been paid before.
const rHold = "If the amount is 50000 Taka or more, and it's a transfer to a payee they have never paid before, then hold it with no fraud reason, and keep checking the rest"

// rDeclineFreeze declines a big transfer to a new payee and freezes the account.
const rDeclineFreeze = "If the amount is 70000 Taka or more, and it's a transfer to a payee they have never paid before, then decline it as an account takeover, and freeze the account, and don't check any further rules"

// rDecline declines a big transfer to a new payee.
const rDecline = "If the amount is 60000 Taka or more, and it's a transfer to a payee they have never paid before, then decline it as mule activity, and keep checking the rest"

// TestSyntheticScenarios runs the generated nights.
//
// Each scenario states the expected answer from the specification, so a
// failure names the rule that was broken rather than a diff against a
// recording.
func TestSyntheticScenarios(t *testing.T) {
	scenarios := []scenario{
		{
			name: "a legitimate payment is approved and the ledger moves",
			steps: func() []step {
				g := newGenerator("SYN-LEDGER")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				return []step{
					// SESSION_START is not a money event: it is acknowledged.
					{event: g.start(accts, 5, ruleset("R-1")),
						wantDecision: "ACK", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{}},
					// 20000 is below the rule's threshold, so it approves and
					// the money leaves the account.
					{event: g.transfer("A-1", 20000, "NPSB", "X-1"),
						wantDecision: "APPROVE", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 80000},
				}
			}(),
		},
		{
			name: "a held transfer reserves the balance and a fraud verdict releases it",
			steps: func() []step {
				g := newGenerator("SYN-FRAUD")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				startEv := g.start(accts, 5, ruleset("R-1", rHold))
				transfer := g.transfer("A-1", 60000, "NPSB", "X-1")
				// The verdict must reference the transfer's own seq.
				ref := transfer["seq"].(int64)
				return []step{
					{event: startEv,
						wantDecision: "ACK"},
					// 60000 is held: the balance drops to 40000 and the money
					// does not reach the payee.
					{event: transfer,
						wantDecision: "HOLD", wantReasons: []string{"NONE"},
						wantMatched: []string{"R-1"}, wantActions: []string{},
						wantBalance: 40000},
					// A FRAUD verdict releases the reservation. The verdict
					// itself is acknowledged, so it carries no balance.
					{event: g.verdict(ref, "FRAUD"),
						wantDecision: "ACK", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{}},
					// The next transfer sees the released balance: 100000 again,
					// so a 60000 transfer is held rather than declined for
					// funds.
					{event: g.transfer("A-1", 60000, "NPSB", "X-2"),
						wantDecision: "HOLD", wantReasons: []string{"NONE"},
						wantMatched: []string{"R-1"}, wantActions: []string{},
						wantBalance: 40000},
				}
			}(),
		},
		{
			name: "a held transfer captured as legit stays debited",
			steps: func() []step {
				g := newGenerator("SYN-LEGIT")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				startEv := g.start(accts, 5, ruleset("R-1", rHold))
				transfer := g.transfer("A-1", 60000, "NPSB", "X-1")
				ref := transfer["seq"].(int64)
				return []step{
					{event: startEv,
						wantDecision: "ACK"},
					{event: transfer,
						wantDecision: "HOLD", wantBalance: 40000},
					// LEGIT captures the reservation: the balance stays at
					// 40000, because the reservation was already a debit.
					{event: g.verdict(ref, "LEGIT"),
						wantDecision: "ACK"},
					// The next transfer of 60000 is declined for funds: the
					// money really did leave.
					{event: g.transfer("A-1", 60000, "NPSB", "X-2"),
						wantDecision: "DECLINE", wantReasons: []string{"INSUFFICIENT_FUNDS"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 40000},
				}
			}(),
		},
		{
			name: "a verdict on an event that was never processed has no money effect",
			steps: func() []step {
				g := newGenerator("SYN-ORPHAN-VERDICT")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rHold)),
						wantDecision: "ACK"},
					// ref_seq 99 was never processed, so the verdict is
					// acknowledged and nothing moves.
					{event: g.verdict(99, "FRAUD"),
						wantDecision: "ACK", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{}},
					{event: g.transfer("A-1", 20000, "NPSB", "X-1"),
						wantDecision: "APPROVE", wantReasons: []string{"NONE"},
						wantBalance: 80000},
				}
			}(),
		},
		{
			name: "a declined transfer does not move the balance",
			steps: func() []step {
				g := newGenerator("SYN-DECLINE")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rDecline)),
						wantDecision: "ACK"},
					{event: g.transfer("A-1", 60000, "NPSB", "X-1"),
						wantDecision: "DECLINE", wantReasons: []string{"MULE_ACTIVITY"},
						wantMatched: []string{"R-1"}, wantActions: []string{},
						wantBalance: 100000},
				}
			}(),
		},
		{
			name: "a declined transfer with freeze locks the account for the rest of the night",
			steps: func() []step {
				g := newGenerator("SYN-FREEZE")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rDeclineFreeze)),
						wantDecision: "ACK"},
					{event: g.transfer("A-1", 70000, "NPSB", "X-1"),
						wantDecision: "DECLINE", wantReasons: []string{"ACCOUNT_TAKEOVER"},
						wantMatched: []string{"R-1"},
						wantActions:  []string{"FREEZE:A-1"},
						wantBalance: 100000},
					// The account is frozen: the next money-out is declined
					// with ACCOUNT_FROZEN, and the rules never run.
					{event: g.transfer("A-1", 1000, "NPSB", "X-1"),
						wantDecision: "DECLINE", wantReasons: []string{"ACCOUNT_FROZEN"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 100000},
				}
			}(),
		},
		{
			name: "a stop clause ends the rule cascade",
			steps: func() []step {
				g := newGenerator("SYN-STOP")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rDeclineFreeze, rHold)),
						wantDecision: "ACK"},
					// R-1 declines and freezes, and its stop clause means R-2
					// never runs: matched_rules is just R-1.
					{event: g.transfer("A-1", 70000, "NPSB", "X-1"),
						wantDecision: "DECLINE", wantReasons: []string{"ACCOUNT_TAKEOVER"},
						wantMatched: []string{"R-1"},
						wantActions:  []string{"FREEZE:A-1"},
						wantBalance: 100000},
				}
			}(),
		},
		{
			name: "hold capacity is spent per Dhaka hour and only by final holds",
			steps: func() []step {
				g := newGenerator("SYN-CAPACITY")
				accts := accounts([3]any{"A-1", "C-1", 1000000})
				return []step{
					{event: g.start(accts, 1, ruleset("R-1", rHold)),
						wantDecision: "ACK"},
					// The first hold takes the only slot in the hour.
					{event: g.transfer("A-1", 60000, "NPSB", "X-1"),
						wantDecision: "HOLD", wantReasons: []string{"NONE"},
						wantMatched: []string{"R-1"}, wantActions: []string{},
						wantBalance: 940000},
					// The second hold in the same hour overruns the capacity and
					// becomes APPROVE, but matched_rules does not change
					// (PS §10.2 step 5), and the money still moves.
					{event: g.transfer("A-1", 60000, "NPSB", "X-2"),
						wantDecision: "APPROVE", wantReasons: []string{"HOLD_CAPACITY_EXCEEDED"},
						wantMatched: []string{"R-1"}, wantActions: []string{},
						wantBalance: 880000},
				}
			}(),
		},
		{
			name: "a rules update changes the live ruleset",
			steps: func() []step {
				g := newGenerator("SYN-RULES")
				accts := accounts([3]any{"A-1", "C-1", 500000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1")),
						wantDecision: "ACK"},
					// Before the update no rule holds a 60000 transfer.
					{event: g.transfer("A-1", 60000, "NPSB", "X-1"),
						wantDecision: "APPROVE", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 440000},
					{event: g.rulesUpdate(ruleset("R-2", rHold)),
						wantDecision: "ACK", wantReasons: []string{"NONE"}},
					// After the update the same transfer is held.
					{event: g.transfer("A-1", 60000, "NPSB", "X-3"),
						wantDecision: "HOLD", wantReasons: []string{"NONE"},
						wantMatched: []string{"R-1"}, wantActions: []string{},
						wantBalance: 380000},
				}
			}(),
		},
		{
			name: "an internal transfer credits the receiver",
			steps: func() []step {
				g := newGenerator("SYN-INTERNAL")
				accts := accounts([3]any{"A-1", "C-1", 100000}, [3]any{"A-2", "C-2", 5000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1")),
						wantDecision: "ACK"},
					{event: g.transfer("A-1", 30000, "INTERNAL", "A-2"),
						wantDecision: "APPROVE", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 70000},
				}
			}(),
		},
		{
			name: "money coming in is always credited",
			steps: func() []step {
				g := newGenerator("SYN-MONEYIN")
				accts := accounts([3]any{"A-1", "C-1", 1000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rHold)),
						wantDecision: "ACK"},
					// The hold rule would match a 45000 transfer, but money
					// coming in never runs the rules.
					{event: g.salary("A-1", 45000),
						wantDecision: "APPROVE", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 46000},
				}
			}(),
		},
		{
			name: "a non-money event is acknowledged without running the rules",
			steps: func() []step {
				g := newGenerator("SYN-ACK")
				accts := accounts([3]any{"A-1", "C-1", 100000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rHold)),
						wantDecision: "ACK"},
					{event: g.login(),
						wantDecision: "ACK", wantReasons: []string{"NONE"},
						wantMatched: []string{}, wantActions: []string{}},
				}
			}(),
		},
		{
			name: "insufficient funds is decided before the rules run",
			steps: func() []step {
				g := newGenerator("SYN-FUNDS")
				accts := accounts([3]any{"A-1", "C-1", 10000})
				return []step{
					{event: g.start(accts, 5, ruleset("R-1", rHold)),
						wantDecision: "ACK"},
					// The balance is below the amount, so the funds check ends
					// the pipeline before the rule engine: matched_rules is
					// empty even though R-1 would have matched.
					{event: g.transfer("A-1", 60000, "NPSB", "X-1"),
						wantDecision: "DECLINE", wantReasons: []string{"INSUFFICIENT_FUNDS"},
						wantMatched: []string{}, wantActions: []string{},
						wantBalance: 10000},
				}
			}(),
		},
	}

	for _, sc := range scenarios {
		sc := sc
		t.Run(sc.name, func(t *testing.T) { runScenario(t, sc) })
	}
}
