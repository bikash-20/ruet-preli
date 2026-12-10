package feature

import (
	"encoding/json"
	"testing"
	"time"

	"nightwatch/domain"
)

func makeEvent(t *testing.T, ts string, payload map[string]any) *domain.Event {
	t.Helper()
	parsedTS, err := time.Parse(time.RFC3339, ts)
	if err != nil {
		t.Fatalf("bad ts %q: %v", ts, err)
	}
	b, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	evType, _ := payload["type"].(string)
	return &domain.Event{
		Type: domain.EventType(evType),
		TS:   parsedTS,
		Raw:  raw,
		Body: b,
	}
}

func TestBuiltinsAndCalendarDays(t *testing.T) {
	ben := makeEvent(t, "2026-12-10T23:05:30+06:00", map[string]any{
		"type":     "BENEFICIARY_ADD",
		"customer": map[string]any{"id": "C-1"},
		"beneficiary": map[string]any{
			"account_id": "X-99", "bank": "EBL", "name": "Test",
		},
	})
	tr := makeEvent(t, "2026-12-10T23:20:00+06:00", map[string]any{
		"type":       "TRANSFER",
		"account_id": "A-1",
		"amount":     15000,
		"geo":        "Dhaka",
		"customer": map[string]any{
			"id": "C-1", "avg_monthly_out": 0, "home_geo": "Rajshahi",
		},
		"counterparty": map[string]any{
			"account_id": "X-99", "bank": "EBL", "name": "Test", "first_seen": "2026-12-08",
		},
	})

	r := NewResolver([]*domain.Event{ben}, tr, BuiltinState{
		AvailableBalance: 80000,
		ConfirmedFraud:   map[string]bool{"X-99": true},
	})

	if got := r.Lookup("account.balance"); !got.Equal(domain.Int(80000)) {
		t.Fatalf("account.balance = %v", got)
	}
	if got := r.Lookup("txn.hour"); !got.Equal(domain.Int(23)) {
		t.Fatalf("txn.hour = %v", got)
	}
	if got := r.Lookup("txn.geo_is_home"); !got.Equal(domain.Bool(false)) {
		t.Fatalf("txn.geo_is_home = %v", got)
	}
	// avg_monthly_out=0 -> max(1, 0)=1 -> 15000*100/1 = 1500000
	if got := r.Lookup("txn.amount_pct_of_monthly_avg"); !got.Equal(domain.Int(1500000)) {
		t.Fatalf("txn.amount_pct_of_monthly_avg = %v", got)
	}
	if got := r.Lookup("counterparty.is_new"); !got.Equal(domain.Bool(false)) {
		t.Fatalf("counterparty.is_new = %v", got)
	}
	if got := r.Lookup("counterparty.first_seen_days"); !got.Equal(domain.Int(2)) {
		t.Fatalf("counterparty.first_seen_days = %v, want 2", got)
	}
	if got := r.Lookup("counterparty.confirmed_fraud"); !got.Equal(domain.Bool(true)) {
		t.Fatalf("counterparty.confirmed_fraud = %v", got)
	}
	// 23:20:00 - 23:05:30 = 14m 30s -> floor = 14
	if got := r.Lookup("counterparty.mins_since_beneficiary_add"); !got.Equal(domain.Int(14)) {
		t.Fatalf("mins_since_beneficiary_add = %v, want 14", got)
	}
}

func TestNight0Seq6ExactFeatures(t *testing.T) {
	// Replicate Night 0 seq 2 (22:40), seq 3 (23:03), seq 4 (23:05), and seq 6 (23:20).
	h := []*domain.Event{
		makeEvent(t, "2026-12-10T22:40:00+06:00", map[string]any{
			"type": "LOGIN", "customer": map[string]any{"id": "C-113"}, "device_id": "D-ff02", "success": false,
		}),
		makeEvent(t, "2026-12-10T23:03:00+06:00", map[string]any{
			"type": "LOGIN", "customer": map[string]any{"id": "C-113"}, "device_id": "D-ff02", "success": false,
		}),
		makeEvent(t, "2026-12-10T23:05:00+06:00", map[string]any{
			"type": "SIM_SWAP", "customer": map[string]any{"id": "C-113"},
		}),
	}
	cur := makeEvent(t, "2026-12-10T23:20:00+06:00", map[string]any{
		"type":       "TRANSFER",
		"account_id": "A-113",
		"amount":     15000,
		"customer":   map[string]any{"id": "C-113"},
		"counterparty": map[string]any{
			"account_id": "X-771", "first_seen": nil,
		},
	})
	r := NewResolver(h, cur, BuiltinState{AvailableBalance: 80000})

	if got := r.Lookup("f.mins_since_sim_swap"); !got.Equal(domain.Int(15)) {
		t.Fatalf("f.mins_since_sim_swap = %v, want 15", got)
	}
	if got := r.Lookup("counterparty.is_new"); !got.Equal(domain.Bool(true)) {
		t.Fatalf("counterparty.is_new = %v, want true", got)
	}
	if got := r.Lookup("f.out_count_10m"); !got.Equal(domain.Int(0)) {
		t.Fatalf("f.out_count_10m = %v, want 0", got)
	}
	// 22:40 is 40m before 23:20 (inside 45m), 23:03 is 17m before 23:20 -> 2!
	if got := r.Lookup("f.failed_logins_45m"); !got.Equal(domain.Int(2)) {
		t.Fatalf("f.failed_logins_45m = %v, want 2", got)
	}
}

func TestIncludeCurrentAndBoundaryAndLatestNull(t *testing.T) {
	// Boundary test: exact 30m inclusive, 30m+1s excluded.
	h := []*domain.Event{
		// Exactly 30m01s before 23:30:00 -> EXCLUDED from 30m window
		makeEvent(t, "2026-12-10T22:59:59+06:00", map[string]any{
			"type": "TRANSFER", "account_id": "A-1", "amount": 500, "memo": "old",
			"counterparty": map[string]any{"account_id": "X-1", "first_seen": nil},
		}),
		// Exactly 30m00s before 23:30:00 -> INCLUDED in 30m window!
		makeEvent(t, "2026-12-10T23:00:00+06:00", map[string]any{
			"type": "TRANSFER", "account_id": "A-1", "amount": 1000, "memo": "in-window",
			"counterparty": map[string]any{"account_id": "X-1", "first_seen": nil},
		}),
		// Latest transfer has NO memo -> f.last_memo MUST return missing (do not look further back!)
		makeEvent(t, "2026-12-10T23:10:00+06:00", map[string]any{
			"type": "TRANSFER", "account_id": "A-1", "amount": 2000,
			"counterparty": map[string]any{"account_id": "X-1", "first_seen": nil},
		}),
		// Different sender to same payee X-1
		makeEvent(t, "2026-12-10T23:15:00+06:00", map[string]any{
			"type": "TRANSFER", "account_id": "A-2", "amount": 300,
			"counterparty": map[string]any{"account_id": "X-1", "first_seen": nil},
		}),
	}
	cur := makeEvent(t, "2026-12-10T23:30:00+06:00", map[string]any{
		"type": "TRANSFER", "account_id": "A-3", "amount": 400,
		"counterparty": map[string]any{"account_id": "X-1", "first_seen": nil},
	})

	// RL §2 / Appendix A.4: f.payers_60m, f.senders_15m and f.senders_to_cp_60m
	// all include the current event. So all three see A-1, A-2 and A-3.
	if got := ComputeFeature("f.payers_60m", h, cur); !got.Equal(domain.Int(3)) {
		t.Fatalf("f.payers_60m = %v, want 3", got)
	}
	if got := ComputeFeature("f.senders_to_cp_60m", h, cur); !got.Equal(domain.Int(3)) {
		t.Fatalf("f.senders_to_cp_60m = %v, want 3", got)
	}
	// f.senders_15m: 23:15 (exact 15m boundary, A-2) + current 23:30 (A-3) = 2!
	if got := ComputeFeature("f.senders_15m", h, cur); !got.Equal(domain.Int(2)) {
		t.Fatalf("f.senders_15m = %v, want 2", got)
	}

	// Now check for A-1: f.out_sum_30m (1000+2000=3000), f.out_sum_30m_inc (+400=3400), f.last_memo (missing!).
	curA1 := makeEvent(t, "2026-12-10T23:30:00+06:00", map[string]any{
		"type": "TRANSFER", "account_id": "A-1", "amount": 400,
		"counterparty": map[string]any{"account_id": "X-1", "first_seen": nil},
	})
	if got := ComputeFeature("f.out_sum_30m", h, curA1); !got.Equal(domain.Int(3000)) {
		t.Fatalf("f.out_sum_30m = %v, want 3000", got)
	}
	if got := ComputeFeature("f.out_sum_30m_inc", h, curA1); !got.Equal(domain.Int(3400)) {
		t.Fatalf("f.out_sum_30m_inc = %v, want 3400", got)
	}
	if got := ComputeFeature("f.last_memo", h, curA1); !got.IsMissing() {
		t.Fatalf("f.last_memo = %v, want missing (latest transfer had no memo)", got)
	}

	// Missing key on current event (CARD_TXN has no counterparty.account_id) -> missing, NOT 0!
	card := makeEvent(t, "2026-12-10T23:30:00+06:00", map[string]any{
		"type": "CARD_TXN", "account_id": "A-1", "card_id": "CARD-1", "amount": 500,
	})
	if got := ComputeFeature("f.senders_to_cp_60m", h, card); !got.IsMissing() {
		t.Fatalf("f.senders_to_cp_60m on CARD_TXN = %v, want missing", got)
	}
	// f.card_max_120m includes current CARD_TXN -> 500; f.card_max_30m excludes current -> missing!
	if got := ComputeFeature("f.card_max_120m", h, card); !got.Equal(domain.Int(500)) {
		t.Fatalf("f.card_max_120m = %v, want 500", got)
	}
	if got := ComputeFeature("f.card_max_30m", h, card); !got.IsMissing() {
		t.Fatalf("f.card_max_30m = %v, want missing", got)
	}
}
