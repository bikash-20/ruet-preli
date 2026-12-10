package httpapi

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"
)

// TestDuplicateReplaysStoredResponse covers PS §6.
//
// "The same event may reach us more than once (same payload). Answer a
// duplicate with exactly the response we gave that seq the first time, even
// if the rules have changed since."
func TestDuplicateReplaysStoredResponse(t *testing.T) {
	rules := map[string]any{
		"version": "R-1",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-HOLD", "priority": 10, "enabled": true,
				"text": "Hold it for the analysts as an account takeover when the amount is 20000 Taka or more, and keep checking the rest.",
			},
		},
	}
	n := newNight(t, "S-DUP", accounts([3]any{"A-1", "C-1", 100000}), 5, rules)

	ev := n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "20000", "NPSB", "X-1")
	first := n.mustSend(ev)
	if first["decision"] != "HOLD" {
		t.Fatalf("first decision = %v, want HOLD", first["decision"])
	}

	// The rules change underneath the duplicate.
	newRules := map[string]any{
		"version": "R-2",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-DECLINE", "priority": 10, "enabled": true,
				"text": "Decline it as an account takeover when the amount is 20000 Taka or more, and don't check any further rules.",
			},
		},
	}
	n.mustSend(map[string]any{
		"session_id":  n.sid,
		"seq":         n.next(),
		"type":        "RULES_UPDATE",
		"ts":          "2026-12-10T22:06:00+06:00",
		"received_at": "2026-12-10T22:06:00+06:00",
		"rules":       newRules,
	})

	// The duplicate of seq 2 must get the ORIGINAL answer, not the new one.
	second := n.mustSend(ev)
	if second["decision"] != "HOLD" {
		t.Fatalf("duplicate decision = %v, want HOLD (the stored response, not the new rules)", second["decision"])
	}
	if !sameJSON(mustMarshal(t, first), mustMarshal(t, second)) {
		t.Fatalf("duplicate body differs from the first:\n first: %v\nsecond: %v", first, second)
	}
}

// TestPayloadMismatch covers PS §8.4.
//
// "A seq we already have arrives with a different payload" is a 409.
func TestPayloadMismatch(t *testing.T) {
	n := newNight(t, "S-MISMATCH", accounts([3]any{"A-1", "C-1", 100000}), 5, nil)

	ev := n.transfer(n.next(), "2026-12-10T22:05:00+06:00", "A-1", "20000", "NPSB", "X-1")
	n.mustSend(ev)

	// The same seq, a different amount.
	other := n.transfer(2, "2026-12-10T22:05:00+06:00", "A-1", "30000", "NPSB", "X-1")
	status, code := postRawBytes(t, n.ts.URL, mustMarshal(t, other))
	if status != 409 || code != "PAYLOAD_MISMATCH" {
		t.Fatalf("got %d %s, want 409 PAYLOAD_MISMATCH", status, code)
	}

	// The original answer is untouched.
	again := n.mustSend(ev)
	if again["balance_after"] != float64(80000) {
		t.Fatalf("balance_after = %v, want 80000 (the mismatch changed nothing)", again["balance_after"])
	}
}

// TestOutOfOrderIsStillProcessed covers PS §6 and the practice night's ooo
// wave: seq 3 arrives BEFORE seq 2 concurrently (50ms stagger); the sequencer
// buffers seq 3, processes seq 2 FIRST (balance 100000 -> 98000), and then
// immediately drains seq 3 (balance 98000 -> 97000) in strict seq order.
func TestOutOfOrderIsStillProcessed(t *testing.T) {
	n := newNight(t, "S-OOO", accounts([3]any{"A-1", "C-1", 100000}), 5, nil)

	ev3 := mustMarshal(t, n.transfer(3, "2026-12-10T22:06:00+06:00", "A-1", "1000", "NPSB", "X-1"))
	ev2 := mustMarshal(t, n.transfer(2, "2026-12-10T22:05:00+06:00", "A-1", "2000", "NPSB", "X-1"))

	type res struct {
		status int
		body   map[string]any
		err    error
	}
	ch3 := make(chan res, 1)
	go func() {
		st, raw, err := postBytesSafe(n.ts.URL, ev3)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		ch3 <- res{status: st, body: m, err: err}
	}()

	// Realistic OOO stagger (<100ms per PS §6.2).
	time.Sleep(50 * time.Millisecond)

	st2, raw2 := postBytes(t, n.ts.URL, ev2)
	var b2 map[string]any
	_ = json.Unmarshal(raw2, &b2)
	r3 := <-ch3

	if st2 != 200 || b2["decision"] != "APPROVE" || b2["balance_after"] != float64(98000) {
		t.Fatalf("seq 2 got status=%d body=%v, want APPROVE balance_after=98000", st2, b2)
	}
	if r3.err != nil || r3.status != 200 || r3.body["decision"] != "APPROVE" || r3.body["balance_after"] != float64(97000) {
		t.Fatalf("seq 3 got err=%v status=%d body=%v, want APPROVE balance_after=97000", r3.err, r3.status, r3.body)
	}
}

// TestStaleSeqAfterGapTimeout covers PS §8.4.
//
// A seq the night has already moved past, once the gap timeout has elapsed, is
// STALE_SEQ.
func TestStaleSeqAfterGapTimeout(t *testing.T) {
	n := newNight(t, "S-STALE", accounts([3]any{"A-1", "C-1", 100000}), 5, nil)

	n.mustSend(n.transfer(3, "2026-12-10T22:06:00+06:00", "A-1", "1000", "NPSB", "X-1"))

	// The gap timeout is 1500 ms; wait past it.
	time.Sleep(1800 * time.Millisecond)

	status, code := postRawBytes(t, n.ts.URL, mustMarshal(t, n.transfer(2, "2026-12-10T22:05:00+06:00", "A-1", "2000", "NPSB", "X-1")))
	if status != 409 || code != "STALE_SEQ" {
		t.Fatalf("got %d %s, want 409 STALE_SEQ", status, code)
	}
}

// TestConcurrentNightsAreIsolated covers PS §6 and PS §11.
//
// "Several of our nights run at the same time." Two nights must not see each
// other's balances, histories or rulesets.
func TestConcurrentNightsAreIsolated(t *testing.T) {
	ts := newTestServer(t)

	start := func(sid, balance string) {
		body := fmt.Sprintf(`{"session_id":%q,"seq":1,"type":"SESSION_START","ts":"2026-12-10T22:00:00+06:00","received_at":"2026-12-10T22:00:00+06:00",
		  "config":{"night_start":"2026-12-10T22:00:00+06:00","night_end":"2026-12-11T04:00:00+06:00","hold_capacity_per_hour":5,"gap_timeout_ms":1500,
		    "accounts":[{"account_id":"A-1","customer_id":"C-1","balance":%s}],
		    "rules":{"version":"R-1","default":{"decision":"APPROVE","reason":"NONE"},"rules":[]}}}`, sid, balance)
		if status, raw := postBytes(t, ts.URL, []byte(body)); status != 200 {
			t.Fatalf("SESSION_START for %s: %d %s", sid, status, raw)
		}
	}
	start("S-ISO-A", "100000")
	start("S-ISO-B", "1000")

	transfer := func(sid, amount string) map[string]any {
		return map[string]any{
			"session_id":   sid,
			"seq":          2,
			"type":         "TRANSFER",
			"ts":           "2026-12-10T22:05:00+06:00",
			"received_at":  "2026-12-10T22:05:00+06:00",
			"customer": map[string]any{
				"id": "C-1", "segment": "SALARIED", "age_band": "26-35",
				"account_age_days": 400, "last_active_days": 2,
				"avg_monthly_out": 20000, "home_geo": "Dhaka",
			},
			"account_id":   "A-1",
			"amount":       json.Number(amount),
			"rail":         "NPSB",
			"device_id":    "D-1",
			"geo":          "Dhaka",
			"counterparty": map[string]any{"account_id": "X-1", "bank": "EBL", "name": "N", "first_seen": nil},
		}
	}

	// A spends 50000; B cannot afford 50000.
	_, bodyA := postBytes(t, ts.URL, mustMarshal(t, transfer("S-ISO-A", "50000")))
	var a map[string]any
	_ = json.Unmarshal(bodyA, &a)
	if a["balance_after"] != float64(50000) {
		t.Fatalf("night A balance_after = %v, want 50000", a["balance_after"])
	}

	status, bodyB := postBytes(t, ts.URL, mustMarshal(t, transfer("S-ISO-B", "50000")))
	var b map[string]any
	_ = json.Unmarshal(bodyB, &b)
	if status != 200 {
		t.Fatalf("night B status = %d, want 200", status)
	}
	if b["decision"] != "DECLINE" {
		t.Fatalf("night B decision = %v, want DECLINE (its own balance is untouched)", b["decision"])
	}
	codes := b["reason_codes"].([]any)
	if len(codes) != 1 || codes[0] != "INSUFFICIENT_FUNDS" {
		t.Fatalf("night B reason_codes = %v, want [INSUFFICIENT_FUNDS]", codes)
	}
}

// mustMarshal renders a value as JSON.
func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return b
}
