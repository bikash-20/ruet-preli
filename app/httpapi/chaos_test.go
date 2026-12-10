package httpapi

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"nightwatch/rules"
)

func newServerAndHTTP(t *testing.T) (*Server, *httptest.Server) {
	t.Helper()
	srv := NewServer(rules.NewCompiler(rules.Config{Mode: rules.ModeDeterministic}))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(func() {
		ts.Close()
		srv.Close()
	})
	return srv, ts
}

// TestSameSessionShuffledRushHourAndInvariantWatchdog simulates a 30-request
// rush hour hitting ONE account simultaneously in shuffled seq order, verifying
// exact sequencing, zero overdrafts, and financial ledger invariants.
func TestSameSessionShuffledRushHourAndInvariantWatchdog(t *testing.T) {
	srv, ts := newServerAndHTTP(t)
	g := newGenerator("S-RUSH-30")
	// Opening balance 100000, 30 concurrent transfers of 5000 each:
	// Exactly the first 20 (seq 2..21) MUST APPROVE (balance -> 0);
	// seq 22..31 MUST DECLINE with INSUFFICIENT_FUNDS (balance stays 0)!
	accts := accounts([3]any{"A-1", "C-1", 100000})
	if st, raw := postBytes(t, ts.URL, mustMarshal(t, g.start(accts, 5, ruleset("R-1")))); st != 200 {
		t.Fatalf("SESSION_START: %d %s", st, raw)
	}

	const total = 30
	events := make([]map[string]any, total)
	for i := 0; i < total; i++ {
		events[i] = g.transfer("A-1", 5000, "NPSB", fmt.Sprintf("X-%d", i))
	}

	// Shuffle delivery order deterministically (seeded PRNG).
	order := rand.New(rand.NewSource(42)).Perm(total)
	results := make([]map[string]any, total)
	statuses := make([]int, total)
	errs := make([]error, total)

	var wg sync.WaitGroup
	wg.Add(total)
	for _, idx := range order {
		go func(i int) {
			defer wg.Done()
			st, raw, err := postBytesSafe(ts.URL, mustMarshal(t, events[i]))
			statuses[i] = st
			errs[i] = err
			var m map[string]any
			_ = json.Unmarshal(raw, &m)
			results[i] = m
		}(idx)
	}
	wg.Wait()

	for i := 0; i < total; i++ {
		if errs[i] != nil || statuses[i] != 200 {
			t.Fatalf("transfer idx=%d (seq=%v): err=%v status=%d body=%v", i, events[i]["seq"], errs[i], statuses[i], results[i])
		}
		if i < 20 {
			wantBal := float64(100000 - (i+1)*5000)
			if results[i]["decision"] != "APPROVE" || results[i]["balance_after"] != wantBal {
				t.Fatalf("idx=%d (seq=%v): got decision=%v bal=%v, want APPROVE bal=%v",
					i, events[i]["seq"], results[i]["decision"], results[i]["balance_after"], wantBal)
			}
		} else {
			if results[i]["decision"] != "DECLINE" || results[i]["balance_after"] != float64(0) {
				t.Fatalf("idx=%d (seq=%v): got decision=%v bal=%v, want DECLINE bal=0",
					i, events[i]["seq"], results[i]["decision"], results[i]["balance_after"])
			}
		}
	}

	// Financial Invariant Watchdog check.
	if err := srv.SessionFor("S-RUSH-30").VerifyInvariants(); err != nil {
		t.Fatalf("financial invariant violated: %v", err)
	}
}

// TestConcurrentDuplicateShieldWhileBuffered verifies single-flight collapsing
// when 15 identical copies (plus 1 conflicting payload) of seq 3 arrive while
// seq 3 is waiting on missing seq 2.
func TestConcurrentDuplicateShieldWhileBuffered(t *testing.T) {
	srv, ts := newServerAndHTTP(t)
	g := newGenerator("S-SHIELD")
	accts := accounts([3]any{"A-1", "C-1", 100000})
	if st, raw := postBytes(t, ts.URL, mustMarshal(t, g.start(accts, 5, ruleset("R-1")))); st != 200 {
		t.Fatalf("SESSION_START: %d %s", st, raw)
	}

	ev2 := g.transfer("A-1", 10000, "NPSB", "X-2") // seq 2
	ev3 := g.transfer("A-1", 25000, "NPSB", "X-3") // seq 3
	ev3Bad := map[string]any{
		"session_id":  "S-SHIELD",
		"seq":         int64(3),
		"type":        "TRANSFER",
		"ts":          ev3["ts"],
		"received_at": ev3["received_at"],
		"customer":    ev3["customer"],
		"account_id":  "A-1",
		"amount":      json.Number("99999"), // different payload!
		"rail":        "NPSB",
		"device_id":   "D-1",
		"geo":         "Dhaka",
		"counterparty": map[string]any{
			"account_id": "X-3", "bank": "EBL", "name": "Payee", "first_seen": nil,
		},
	}

	const copies = 15
	ev3Bytes := mustMarshal(t, ev3)
	statuses := make([]int, copies)
	bodies := make([][]byte, copies)
	errs := make([]error, copies)

	var wg sync.WaitGroup
	wg.Add(copies)
	for i := 0; i < copies; i++ {
		go func(idx int) {
			defer wg.Done()
			statuses[idx], bodies[idx], errs[idx] = postBytesSafe(ts.URL, ev3Bytes)
		}(i)
	}

	// Give seq 3 duplicates time to park in pending[3].
	time.Sleep(40 * time.Millisecond)

	// Send conflicting seq 3 payload -> MUST immediately return 409 PAYLOAD_MISMATCH!
	badSt, badCode := postRawBytes(t, ts.URL, mustMarshal(t, ev3Bad))
	if badSt != 409 || badCode != "PAYLOAD_MISMATCH" {
		t.Fatalf("conflicting pending seq 3 got %d %s, want 409 PAYLOAD_MISMATCH", badSt, badCode)
	}

	// Now deliver seq 2 -> releases seq 2 (bal 90000) and single-flight seq 3 (bal 65000).
	st2, raw2 := postBytes(t, ts.URL, mustMarshal(t, ev2))
	if st2 != 200 {
		t.Fatalf("seq 2 failed: %d %s", st2, raw2)
	}
	wg.Wait()

	for i := 0; i < copies; i++ {
		if errs[i] != nil || statuses[i] != 200 {
			t.Fatalf("copy %d failed: err=%v status=%d body=%s", i, errs[i], statuses[i], bodies[i])
		}
		if string(bodies[i]) != string(bodies[0]) {
			t.Fatalf("copy %d diverged from copy 0: %s vs %s", i, bodies[i], bodies[0])
		}
	}

	var b3 map[string]any
	_ = json.Unmarshal(bodies[0], &b3)
	if b3["balance_after"] != float64(65000) {
		t.Fatalf("seq 3 balance_after = %v, want 65000 (100000 - 10000 - 25000)", b3["balance_after"])
	}
	if err := srv.SessionFor("S-SHIELD").VerifyInvariants(); err != nil {
		t.Fatalf("invariants violated: %v", err)
	}
}

// TestFactAutoDiscoveryUnderStopShortCircuit verifies PS §8.2:
// Even when Rule 1 (priority 10, stop:true) matches and halts evaluation,
// response.facts includes every built-in and f.* fact read by ALL enabled rules
// (Rule 1 + Rule 2), with ZERO event.* fields and ZERO facts from disabled Rule 3.
func TestFactAutoDiscoveryUnderStopShortCircuit(t *testing.T) {
	_, ts := newServerAndHTTP(t)
	g := newGenerator("S-FACTS")
	accts := accounts([3]any{"A-1", "C-1", 100000})
	rs := map[string]any{
		"version": "R-FACTS",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-1-STOP", "priority": 10, "enabled": true,
				"text": "If the amount is 10000 Taka or more, and it's a transfer to a payee they have never paid before, then decline it as an account takeover, and don't check any further rules.",
			},
			map[string]any{
				"id": "R-2-AFTER", "priority": 20, "enabled": true,
				"text": "If the customer has failed to log in 2 or more times in the 45 minutes before this event, then hold it for the analysts as an account takeover, and keep checking the rest.",
			},
			map[string]any{
				"id": "R-3-DISABLED", "priority": 5, "enabled": false,
				"text": "If the customer's SIM was swapped 60 minutes ago or less, then decline it as an account takeover, and don't check any further rules.",
			},
		},
	}
	if st, raw := postBytes(t, ts.URL, mustMarshal(t, g.start(accts, 5, rs))); st != 200 {
		t.Fatalf("SESSION_START: %d %s", st, raw)
	}

	st, raw := postBytes(t, ts.URL, mustMarshal(t, g.transfer("A-1", 15000, "NPSB", "X-1")))
	if st != 200 {
		t.Fatalf("TRANSFER: %d %s", st, raw)
	}
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	facts := out["facts"].(map[string]any)

	if _, ok := facts["counterparty.is_new"]; !ok {
		t.Fatalf("missing R-1 fact counterparty.is_new in %v", facts)
	}
	if _, ok := facts["f.failed_logins_45m"]; !ok {
		t.Fatalf("missing R-2 fact f.failed_logins_45m (despite R-1 stop:true) in %v", facts)
	}
	if _, ok := facts["event.amount"]; ok {
		t.Fatalf("event.amount must NEVER appear in facts: %v", facts)
	}
	if _, ok := facts["f.mins_since_sim_swap"]; ok {
		t.Fatalf("disabled rule fact f.mins_since_sim_swap leaked into facts: %v", facts)
	}
}

// TestSubtleVerdictAnd422Traps covers:
//   - Trap A: FRAUD verdict on a DECLINED transfer STILL sets counterparty.confirmed_fraud=true.
//   - Trap B: 422 COMPILATION_FAILED on SESSION_START STILL initializes session with accounts/default.
//   - Trap C: Duplicate of a 422 SESSION_START replays 422 (seq consumed per RL §1.8).
//   - Trap D: UNKNOWN_SESSION leaks zero ghost sessions in memory.
func TestSubtleVerdictAnd422Traps(t *testing.T) {
	srv, ts := newServerAndHTTP(t)

	// Trap D: UNKNOWN_SESSION must not create ghost session entries.
	before := srv.SessionCount()
	st, code := postRaw(t, ts.URL, `{"session_id":"S-GHOST","seq":2,"type":"SESSION_END","ts":"2026-12-10T22:05:00+06:00","received_at":"2026-12-10T22:05:00+06:00"}`)
	if st != 400 || code != "UNKNOWN_SESSION" {
		t.Fatalf("want 400 UNKNOWN_SESSION, got %d %s", st, code)
	}
	if srv.SessionCount() != before {
		t.Fatalf("UNKNOWN_SESSION leaked ghost session: count %d -> %d", before, srv.SessionCount())
	}

	// Trap A: FRAUD verdict on DECLINED transfer still marks counterparty.confirmed_fraud = true!
	g := newGenerator("S-TRAP-A")
	accts := accounts([3]any{"A-1", "C-1", 100000})
	rs := ruleset("R-1",
		"If the amount is 50000 Taka or more, then decline it as mule activity, and don't check any further rules.",
		"If the payee is a confirmed fraudster, then decline it as mule activity, and don't check any further rules.",
	)
	if st, raw := postBytes(t, ts.URL, mustMarshal(t, g.start(accts, 5, rs))); st != 200 {
		t.Fatalf("SESSION_START: %d %s", st, raw)
	}
	// Seq 2: 60000 -> DECLINE (NOT HOLD!)
	tr1 := g.transfer("A-1", 60000, "NPSB", "X-BAD")
	refSeq := tr1["seq"].(int64)
	_, raw1 := postBytes(t, ts.URL, mustMarshal(t, tr1))
	var out1 map[string]any
	_ = json.Unmarshal(raw1, &out1)
	if out1["decision"] != "DECLINE" {
		t.Fatalf("seq 2 want DECLINE, got %v", out1)
	}
	// Seq 3: ANALYST_VERDICT FRAUD on seq 2 (which was DECLINED)
	if st, raw := postBytes(t, ts.URL, mustMarshal(t, g.verdict(refSeq, "FRAUD"))); st != 200 {
		t.Fatalf("verdict failed: %d %s", st, raw)
	}
	// Seq 4: small 1000 transfer to SAME payee X-BAD -> MUST see counterparty.confirmed_fraud == true and DECLINE!
	_, raw4 := postBytes(t, ts.URL, mustMarshal(t, g.transfer("A-1", 1000, "NPSB", "X-BAD")))
	var out4 map[string]any
	_ = json.Unmarshal(raw4, &out4)
	if out4["decision"] != "DECLINE" {
		t.Fatalf("seq 4 after FRAUD verdict on DECLINED transfer: want DECLINE, got %v", out4)
	}
	if facts := out4["facts"].(map[string]any); facts["counterparty.confirmed_fraud"] != true {
		t.Fatalf("expected counterparty.confirmed_fraud=true, got %v", facts)
	}

	// Traps B & C: 422 on SESSION_START initializes accounts/default and replays 422 on duplicate!
	g422 := newGenerator("S-422-START")
	badStart := g422.start(accounts([3]any{"A-1", "C-1", 50000}), 5, map[string]any{
		"version": "R-BAD",
		"default": map[string]any{"decision": "APPROVE", "reason": "NONE"},
		"rules": []any{
			map[string]any{
				"id": "R-BROKEN", "priority": 10, "enabled": true,
				"text": "totally unparseable gibberish without any outcome or stop phrase",
			},
		},
	})
	badStartBytes := mustMarshal(t, badStart)
	if st, code := postRawBytes(t, ts.URL, badStartBytes); st != 422 || code != "COMPILATION_FAILED" {
		t.Fatalf("bad SESSION_START got %d %s, want 422 COMPILATION_FAILED", st, code)
	}
	// Duplicate of 422 SESSION_START MUST replay 422!
	if st, code := postRawBytes(t, ts.URL, badStartBytes); st != 422 || code != "COMPILATION_FAILED" {
		t.Fatalf("duplicate bad SESSION_START got %d %s, want 422 COMPILATION_FAILED", st, code)
	}
	// Subsequent seq 2 transfer MUST succeed with rules.default (APPROVE) instead of UNKNOWN_SESSION!
	st2, raw2 := postBytes(t, ts.URL, mustMarshal(t, g422.transfer("A-1", 10000, "NPSB", "X-1")))
	var out2 map[string]any
	_ = json.Unmarshal(raw2, &out2)
	if st2 != 200 || out2["decision"] != "APPROVE" || out2["balance_after"] != float64(40000) {
		t.Fatalf("post-422 SESSION_START transfer got status=%d body=%v, want 200 APPROVE bal=40000", st2, out2)
	}
}

// TestSessionIsolationAttack runs 10 concurrent sessions with identical account
// IDs (A-1) and customer IDs (C-1) but distinct balances, freezes, and rulesets.
func TestSessionIsolationAttack(t *testing.T) {
	srv, ts := newServerAndHTTP(t)
	const sessions = 10
	var wg sync.WaitGroup
	errs := make(chan error, sessions)

	for i := 0; i < sessions; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			sid := fmt.Sprintf("S-ISO-ATK-%d", idx)
			g := newGenerator(sid)
			opening := int64((idx + 1) * 10000)
			// Even sessions freeze on >= 5000; odd sessions approve everything.
			var rs map[string]any
			if idx%2 == 0 {
				rs = ruleset("R-FREEZE", "If the amount is 5000 Taka or more, then decline it as an account takeover, freeze the account, and don't check any further rules.")
			} else {
				rs = ruleset("R-OPEN")
			}
			if st, raw, err := postBytesSafe(ts.URL, mustMarshal(t, g.start(accounts([3]any{"A-1", "C-1", opening}), 5, rs))); err != nil || st != 200 {
				errs <- fmt.Errorf("%s start: err=%v st=%d raw=%s", sid, err, st, raw)
				return
			}
			// Transfer 5000
			st, raw, err := postBytesSafe(ts.URL, mustMarshal(t, g.transfer("A-1", 5000, "NPSB", "X-1")))
			if err != nil || st != 200 {
				errs <- fmt.Errorf("%s tr1: err=%v st=%d", sid, err, st)
				return
			}
			var out map[string]any
			_ = json.Unmarshal(raw, &out)
			if idx%2 == 0 {
				if out["decision"] != "DECLINE" || out["balance_after"] != float64(opening) {
					errs <- fmt.Errorf("%s even tr1: got %v, want DECLINE bal=%d", sid, out, opening)
					return
				}
			} else {
				if out["decision"] != "APPROVE" || out["balance_after"] != float64(opening-5000) {
					errs <- fmt.Errorf("%s odd tr1: got %v, want APPROVE bal=%d", sid, out, opening-5000)
					return
				}
			}
			if invErr := srv.SessionFor(sid).VerifyInvariants(); invErr != nil {
				errs <- fmt.Errorf("%s invariant: %w", sid, invErr)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

// minimizeFailingSequence is an automatic delta-debugging failure minimizer:
// given a failing event sequence and predicate failing(seq), it shrinks the
// slice to the smallest subsequence that still reproduces the failure.
func minimizeFailingSequence[T any](items []T, failing func([]T) bool) []T {
	cur := append([]T(nil), items...)
	if !failing(cur) {
		return nil
	}
	granularity := 2
	for len(cur) > 1 {
		reduced := false
		chunkSize := len(cur) / granularity
		if chunkSize < 1 {
			chunkSize = 1
		}
		for start := 0; start < len(cur); start += chunkSize {
			end := start + chunkSize
			if end > len(cur) {
				end = len(cur)
			}
			cand := make([]T, 0, len(cur)-(end-start))
			cand = append(cand, cur[:start]...)
			cand = append(cand, cur[end:]...)
			if len(cand) > 0 && failing(cand) {
				cur = cand
				reduced = true
				break
			}
		}
		if !reduced {
			if granularity >= len(cur) {
				break
			}
			granularity *= 2
			if granularity > len(cur) {
				granularity = len(cur)
			}
		}
	}
	return cur
}

func TestAutomaticFailureMinimizer(t *testing.T) {
	input := []int{1, 2, 3, 4, 5, 6, 7, 8, 9, 10}
	// Synthetic failure triggered only when both 3 and 8 are present.
	min := minimizeFailingSequence(input, func(s []int) bool {
		has3, has8 := false, false
		for _, v := range s {
			if v == 3 {
				has3 = true
			}
			if v == 8 {
				has8 = true
			}
		}
		return has3 && has8
	})
	if len(min) != 2 || min[0] != 3 || min[1] != 8 {
		t.Fatalf("minimizer returned %v, want [3 8]", min)
	}
}
