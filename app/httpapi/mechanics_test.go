package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"testing"
)

// night is a small helper for driving a night through the HTTP handler.
type night struct {
	t   *testing.T
	ts  *httptest.Server
	sid string
	seq int64
}

// newNight starts a night with the given accounts, capacity and rules.
func newNight(t *testing.T, sid string, accounts []map[string]any, capacity int, rules map[string]any) *night {
	t.Helper()
	ts := newTestServer(t)
	n := &night{t: t, ts: ts, sid: sid, seq: 0}

	if rules == nil {
		rules = map[string]any{
			"version": "R-1",
			"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
			"rules":   []any{},
		}
	}

	n.send(map[string]any{
		"session_id":  sid,
		"seq":         n.next(),
		"type":        "SESSION_START",
		"ts":          "2026-12-10T22:00:00+06:00",
		"received_at": "2026-12-10T22:00:00+06:00",
		"config": map[string]any{
			"night_start":            "2026-12-10T22:00:00+06:00",
			"night_end":              "2026-12-11T04:00:00+06:00",
			"hold_capacity_per_hour": capacity,
			"gap_timeout_ms":         1500,
			"accounts":               accounts,
			"rules":                  rules,
		},
	})
	return n
}

// next allocates the next seq.
func (n *night) next() int64 {
	n.seq++
	return n.seq
}

// send posts an event and returns the status and the decoded body.
func (n *night) send(ev map[string]any) (int, map[string]any) {
	n.t.Helper()
	body, err := json.Marshal(ev)
	if err != nil {
		n.t.Fatalf("marshal: %v", err)
	}
	status, raw := postBytes(n.t, n.ts.URL, body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		n.t.Fatalf("decode %s: %v", raw, err)
	}
	return status, out
}

// mustSend posts an event and fails the test unless it returns 200.
func (n *night) mustSend(ev map[string]any) map[string]any {
	n.t.Helper()
	status, body := n.send(ev)
	if status != 200 {
		n.t.Fatalf("event seq %v: status %d, body %v", ev["seq"], status, body)
	}
	return body
}

// transfer builds a TRANSFER event.
func (n *night) transfer(seq int64, ts, account, amount string, rail, cp string) map[string]any {
	ev := map[string]any{
		"session_id":  n.sid,
		"seq":         seq,
		"type":        "TRANSFER",
		"ts":          ts,
		"received_at": ts,
		"customer": map[string]any{
			"id": "C-1", "segment": "SALARIED", "age_band": "26-35",
			"account_age_days": 400, "last_active_days": 2,
			"avg_monthly_out": 20000, "home_geo": "Dhaka",
		},
		"account_id":   account,
		"amount":       json.Number(amount),
		"rail":         rail,
		"device_id":    "D-1",
		"geo":          "Dhaka",
		"counterparty": map[string]any{"account_id": cp, "bank": "EBL", "name": "Payee", "first_seen": nil},
	}
	return ev
}

// accounts builds the config.accounts array.
func accounts(list ...[3]any) []map[string]any {
	out := make([]map[string]any, 0, len(list))
	for _, a := range list {
		out = append(out, map[string]any{
			"account_id":  a[0],
			"customer_id": a[1],
			"balance":     json.Number(fmt.Sprint(a[2])),
		})
	}
	return out
}

// TestMoneyInAlwaysCredited covers PS §10.1.
//
// Money coming in is always credited, even into a frozen account, and never
// runs the rules.
func TestMoneyInAlwaysCredited(t *testing.T) {
	n := newNight(t, "S-IN", accounts([3]any{"A-1", "C-1", 10000}), 5, nil)

	body := n.mustSend(map[string]any{
		"session_id":  n.sid,
		"seq":         n.next(),
		"type":        "SALARY_CREDIT",
		"ts":          "2026-12-10T22:05:00+06:00",
		"received_at": "2026-12-10T22:05:00+06:00",
		"customer": map[string]any{
			"id": "C-1", "segment": "SALARIED", "age_band": "26-35",
			"account_age_days": 400, "last_active_days": 2,
			"avg_monthly_out": 1000, "home_geo": "Dhaka",
		},
		"account_id":  "A-1",
		"amount":      json.Number("25000"),
		"source":      "ACME",
	})

	if body["decision"] != "APPROVE" {
		t.Fatalf("decision = %v, want APPROVE", body["decision"])
	}
	if got := body["balance_after"]; got != float64(35000) {
		t.Fatalf("balance_after = %v, want 35000", got)
	}
	codes := body["reason_codes"].([]any)
	if len(codes) != 1 || codes[0] != "NONE" {
		t.Fatalf("reason_codes = %v, want [NONE]", codes)
	}
}

// TestInsufficientFunds covers PS §10.2 step 3.
func TestInsufficientFunds(t *testing.T) {
	n := newNight(t, "S-FUNDS", accounts([3]any{"A-1", "C-1", 10000}), 5, nil)

	body := n.mustSend(n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "50000", "NPSB", "X-1"))

	if body["decision"] != "DECLINE" {
		t.Fatalf("decision = %v, want DECLINE", body["decision"])
	}
	codes := body["reason_codes"].([]any)
	if len(codes) != 1 || codes[0] != "INSUFFICIENT_FUNDS" {
		t.Fatalf("reason_codes = %v, want [INSUFFICIENT_FUNDS]", codes)
	}
	if matched := body["matched_rules"].([]any); len(matched) != 0 {
		t.Fatalf("matched_rules = %v, want []", matched)
	}
	if got := body["balance_after"]; got != float64(10000) {
		t.Fatalf("balance_after = %v, want 10000 (nothing moved)", got)
	}
}

// TestFreezeLocksTheAccount covers PS §10.2 step 6 and PS §10.5.
//
// A DECLINE with a matched freeze:true rule freezes the account. Every later
// money-out event from it is declined with ACCOUNT_FROZEN, but money coming
// in is still credited.
func TestFreezeLocksTheAccount(t *testing.T) {
	rules := map[string]any{
		"version": "R-F",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-FREEZE", "priority": 10, "enabled": true,
				"text": "Decline it as an account takeover and freeze the account when the amount is 40000 Taka or more, and don't check any further rules.",
			},
		},
	}
	n := newNight(t, "S-FREEZE", accounts([3]any{"A-1", "C-1", 100000}), 5, rules)

	body := n.mustSend(n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "40000", "NPSB", "X-1"))
	if body["decision"] != "DECLINE" {
		t.Fatalf("decision = %v, want DECLINE", body["decision"])
	}
	actions := body["actions"].([]any)
	if len(actions) != 1 {
		t.Fatalf("actions = %v, want one FREEZE", actions)
	}
	act := actions[0].(map[string]any)
	if act["type"] != "FREEZE" || act["account_id"] != "A-1" {
		t.Fatalf("action = %v, want FREEZE A-1", act)
	}
	if got := body["balance_after"]; got != float64(100000) {
		t.Fatalf("balance_after = %v, want 100000 (DECLINE moves nothing)", got)
	}

	// A later money-out event from the frozen account.
	body = n.mustSend(n.transfer(n.next(), "2026-12-10T22:10:00+06:00", "A-1", "1000", "NPSB", "X-1"))
	if body["decision"] != "DECLINE" {
		t.Fatalf("decision = %v, want DECLINE", body["decision"])
	}
	codes := body["reason_codes"].([]any)
	if len(codes) != 1 || codes[0] != "ACCOUNT_FROZEN" {
		t.Fatalf("reason_codes = %v, want [ACCOUNT_FROZEN]", codes)
	}
	if actions := body["actions"].([]any); len(actions) != 0 {
		t.Fatalf("actions = %v, want []", actions)
	}

	// Money coming in is still credited into a frozen account.
	body = n.mustSend(map[string]any{
		"session_id":     n.sid,
		"seq":            n.next(),
		"type":           "REMITTANCE_IN",
		"ts":             "2026-12-10T22:15:00+06:00",
		"received_at":    "2026-12-10T22:15:00+06:00",
		"customer": map[string]any{
			"id": "C-1", "segment": "SALARIED", "age_band": "26-35",
			"account_age_days": 400, "last_active_days": 2,
			"avg_monthly_out": 20000, "home_geo": "Dhaka",
		},
		"account_id":     "A-1",
		"amount":         json.Number("7000"),
		"source_country": "AE",
	})
	if body["decision"] != "APPROVE" {
		t.Fatalf("decision = %v, want APPROVE (money in is credited even when frozen)", body["decision"])
	}
	if got := body["balance_after"]; got != float64(107000) {
		t.Fatalf("balance_after = %v, want 107000", got)
	}
}

// TestHoldReservesAndFraudReleases covers PS §10.1 and PS §10.4.
//
// A HOLD reserves the money, lowering the available balance. A FRAUD verdict
// returns the reserved amount to the sender.
func TestHoldReservesAndFraudReleases(t *testing.T) {
	rules := map[string]any{
		"version": "R-H",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-HOLD", "priority": 10, "enabled": true,
				"text": "Hold it for the analysts as an account takeover when the amount is 20000 Taka or more, and keep checking the rest.",
			},
		},
	}
	n := newNight(t, "S-HOLD", accounts([3]any{"A-1", "C-1", 100000}), 5, rules)

	body := n.mustSend(n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "20000", "NPSB", "X-1"))
	if body["decision"] != "HOLD" {
		t.Fatalf("decision = %v, want HOLD", body["decision"])
	}
	if got := body["balance_after"]; got != float64(80000) {
		t.Fatalf("balance_after = %v, want 80000 (HOLD reserves)", got)
	}

	// A FRAUD verdict releases the reservation.
	body = n.mustSend(map[string]any{
		"session_id":  n.sid,
		"seq":         n.next(),
		"type":        "ANALYST_VERDICT",
		"ts":          "2026-12-10T22:10:00+06:00",
		"received_at": "2026-12-10T22:10:00+06:00",
		"ref_seq":     json.Number("2"),
		"verdict":     "FRAUD",
	})
	if body["decision"] != "ACK" {
		t.Fatalf("decision = %v, want ACK", body["decision"])
	}

	// The money is back: the balance is the full 100000 again, so a transfer
	// of 90000 now clears the funds check (before the release it would not
	// have: only 80000 was available).
	body = n.mustSend(n.transfer(n.next(), "2026-12-10T22:15:00+06:00", "A-1", "90000", "NPSB", "X-2"))
	if body["decision"] != "HOLD" {
		t.Fatalf("decision = %v, want HOLD (the funds check passed, so the release worked)", body["decision"])
	}
	if got := body["balance_after"]; got != float64(10000) {
		t.Fatalf("balance_after = %v, want 10000 (100000 released minus 90000 held again)", got)
	}
}

// TestHoldReservesAndLegitCaptures covers PS §10.4.
//
// A LEGIT verdict turns the reservation into a final debit. The balance was
// already reduced at HOLD time, so nothing further moves.
func TestHoldReservesAndLegitCaptures(t *testing.T) {
	rules := map[string]any{
		"version": "R-H",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-HOLD", "priority": 10, "enabled": true,
				"text": "Hold it for the analysts as an account takeover when the amount is 20000 Taka or more, and keep checking the rest.",
			},
		},
	}
	n := newNight(t, "S-LEGIT", accounts([3]any{"A-1", "C-1", 100000}), 5, rules)

	body := n.mustSend(n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "20000", "NPSB", "X-1"))
	if got := body["balance_after"]; got != float64(80000) {
		t.Fatalf("balance_after = %v, want 80000", got)
	}

	n.mustSend(map[string]any{
		"session_id":  n.sid,
		"seq":         n.next(),
		"type":        "ANALYST_VERDICT",
		"ts":          "2026-12-10T22:10:00+06:00",
		"received_at": "2026-12-10T22:10:00+06:00",
		"ref_seq":     json.Number("2"),
		"verdict":     "LEGIT",
	})

	// The money stays gone: 80000 remains, so 90000 is still too much.
	body = n.mustSend(n.transfer(n.next(), "2026-12-10T22:15:00+06:00", "A-1", "90000", "NPSB", "X-2"))
	codes := body["reason_codes"].([]any)
	if len(codes) != 1 || codes[0] != "INSUFFICIENT_FUNDS" {
		t.Fatalf("reason_codes = %v, want [INSUFFICIENT_FUNDS] (LEGIT captured the hold)", codes)
	}
}

// TestInternalTransferCreditsReceiver covers PS §10.1.
//
// An approved INTERNAL transfer credits the receiving A- account immediately.
// A held one credits it only if an analyst later says LEGIT.
func TestInternalTransferCreditsReceiver(t *testing.T) {
	n := newNight(t, "S-INT", accounts([3]any{"A-1", "C-1", 100000}, [3]any{"A-2", "C-2", 5000}), 5, nil)

	body := n.mustSend(n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "10000", "INTERNAL", "A-2"))
	if body["decision"] != "APPROVE" {
		t.Fatalf("decision = %v, want APPROVE", body["decision"])
	}
	if got := body["balance_after"]; got != float64(90000) {
		t.Fatalf("sender balance_after = %v, want 90000", got)
	}

	// The receiver has been credited: it can now spend the 10000 it received.
	body = n.mustSend(n.transfer(n.next(), "2026-12-10T22:10:00+06:00", "A-2", "10000", "NPSB", "X-1"))
	if body["decision"] != "APPROVE" {
		t.Fatalf("decision = %v, want APPROVE (the receiver was credited)", body["decision"])
	}
	if got := body["balance_after"]; got != float64(5000) {
		t.Fatalf("receiver balance_after = %v, want 5000", got)
	}
}

// TestHoldCapacityIsPerHour covers PS §10.3 and PS §10.2 step 5.
//
// Only final HOLDS use capacity. A HOLD turned into APPROVE at step 5 does
// not. Capacity never comes back during the hour, even when an analyst
// resolves a hold.
func TestHoldCapacityIsPerHour(t *testing.T) {
	rules := map[string]any{
		"version": "R-H",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-HOLD", "priority": 10, "enabled": true,
				"text": "Hold it for the analysts as an account takeover when the amount is 20000 Taka or more, and keep checking the rest.",
			},
		},
	}
	// Capacity 2.
	n := newNight(t, "S-CAP", accounts([3]any{"A-1", "C-1", 1000000}), 2, rules)

	// Two holds fill the 22:00 bucket.
	for i := 0; i < 2; i++ {
		body := n.mustSend(n.transfer(n.next(), fmt.Sprintf("2026-12-10T22:%02d:00+06:00", 5+i), "A-1", "20000", "NPSB", "X-1"))
		if body["decision"] != "HOLD" {
			t.Fatalf("hold %d: decision = %v, want HOLD", i, body["decision"])
		}
	}

	// The third hold overruns the capacity: it becomes APPROVE.
	body := n.mustSend(n.transfer(n.next(), "2026-12-10T22:07:00+06:00", "A-1", "20000", "NPSB", "X-1"))
	if body["decision"] != "APPROVE" {
		t.Fatalf("decision = %v, want APPROVE (capacity exceeded)", body["decision"])
	}
	codes := body["reason_codes"].([]any)
	if len(codes) != 1 || codes[0] != "HOLD_CAPACITY_EXCEEDED" {
		t.Fatalf("reason_codes = %v, want [HOLD_CAPACITY_EXCEEDED]", codes)
	}
	// matched_rules does not change at step 5.
	matched := body["matched_rules"].([]any)
	if len(matched) != 1 || matched[0] != "R-HOLD" {
		t.Fatalf("matched_rules = %v, want [R-HOLD]", matched)
	}

	// A new hour has its own capacity.
	body = n.mustSend(n.transfer(n.next(), "2026-12-10T23:05:00+06:00", "A-1", "20000", "NPSB", "X-1"))
	if body["decision"] != "HOLD" {
		t.Fatalf("decision = %v, want HOLD (a new hour has fresh capacity)", body["decision"])
	}
}
