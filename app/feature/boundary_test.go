package feature

import (
	"fmt"
	"testing"
	"time"

	"nightwatch/domain"
)

// TestTemporalFeatureBoundaryGenerator programmatically verifies ALL 49 RL §2
// features across:
//   - window+1s (outside window -> excluded)
//   - window    (exact inclusive boundary -> included)
//   - window-1s (inside window -> included)
//   - IncludeCurrent (exact 6 true / 43 false)
//   - missing grouping key on current event -> Missing() (never 0)
func TestTemporalFeatureBoundaryGenerator(t *testing.T) {
	baseTS, _ := time.Parse(time.RFC3339, "2026-12-10T23:30:00+06:00")

	for _, spec := range domain.AllFeatureSpecs() {
		t.Run(spec.Name, func(t *testing.T) {
			evType := spec.EventTypes[0]
			cur := buildQualifyingEvent(t, evType, spec, baseTS, 1, "CUR")

			// 1. Missing grouping key test: empty event without spec.GroupKey MUST yield Missing().
			bareCur := makeEvent(t, baseTS.Format(time.RFC3339), map[string]any{"type": string(evType)})
			if got := ComputeFeature(spec.Name, nil, bareCur); !got.IsMissing() {
				t.Fatalf("missing key %s: got %v, want Missing()", spec.GroupKey, got)
			}

			// 2. Empty history test: verify EmptyIsNull + IncludeCurrent semantics.
			emptyGot := ComputeFeature(spec.Name, nil, cur)
			if spec.IncludeCurrent {
				switch spec.Agg {
				case domain.AggDistinct:
					if !emptyGot.Equal(domain.Int(1)) {
						t.Fatalf("empty history (IncludeCurrent=true): got %v, want 1", emptyGot)
					}
				case domain.AggSum, domain.AggMax:
					wantAmt, _ := cur.PathInt("event.amount")
					if !emptyGot.Equal(domain.Int(wantAmt)) {
						t.Fatalf("empty history (IncludeCurrent=true): got %v, want %d", emptyGot, wantAmt)
					}
				}
			} else {
				if spec.EmptyIsNull {
					if !emptyGot.IsMissing() {
						t.Fatalf("empty history: got %v, want Missing()", emptyGot)
					}
				} else {
					if !emptyGot.Equal(domain.Int(0)) {
						t.Fatalf("empty history: got %v, want 0", emptyGot)
					}
				}
			}

			// 3. Window boundary test for every windowed feature (window+1s vs window vs window-1s).
			if spec.WindowMinutes > 0 {
				win := time.Duration(spec.WindowMinutes) * time.Minute
				evOutside := buildQualifyingEvent(t, evType, spec, baseTS.Add(-win-time.Second), 100, "OUT")
				evExact := buildQualifyingEvent(t, evType, spec, baseTS.Add(-win), 200, "EXACT")
				evInside := buildQualifyingEvent(t, evType, spec, baseTS.Add(-win+time.Second), 300, "IN")

				history := []*domain.Event{evOutside, evExact, evInside}
				got := ComputeFeature(spec.Name, history, cur)

				switch spec.Agg {
				case domain.AggCount:
					want := int64(2) // evExact + evInside (evOutside excluded!)
					if spec.IncludeCurrent {
						want++
					}
					if !got.Equal(domain.Int(want)) {
						t.Fatalf("boundary count: got %v, want %d", got, want)
					}
				case domain.AggSum:
					aExact, _ := evExact.PathInt("event.amount")
					aInside, _ := evInside.PathInt("event.amount")
					want := aExact + aInside
					if spec.IncludeCurrent {
						aCur, _ := cur.PathInt("event.amount")
						want += aCur
					}
					if !got.Equal(domain.Int(want)) {
						t.Fatalf("boundary sum: got %v, want %d", got, want)
					}
				case domain.AggMax:
					aInside, _ := evInside.PathInt("event.amount")
					want := aInside
					if spec.IncludeCurrent {
						if aCur, _ := cur.PathInt("event.amount"); aCur > want {
							want = aCur
						}
					}
					if !got.Equal(domain.Int(want)) {
						t.Fatalf("boundary max: got %v, want %d", got, want)
					}
				case domain.AggDistinct:
					want := int64(2) // EXACT + IN (OUT excluded!)
					if spec.IncludeCurrent {
						want++ // + CUR
					}
					if !got.Equal(domain.Int(want)) {
						t.Fatalf("boundary distinct: got %v, want %d", got, want)
					}
				}
			}

			// 4. Whole-night features (AggMinsSince and AggLatest).
			if spec.Agg == domain.AggMinsSince {
				past := buildQualifyingEvent(t, evType, spec, baseTS.Add(-(12*time.Minute + 59*time.Second)), 10, "P")
				got := ComputeFeature(spec.Name, []*domain.Event{past}, cur)
				// 12m 59s rounded down MUST be 12!
				if !got.Equal(domain.Int(12)) {
					t.Fatalf("mins_since floor: got %v, want 12", got)
				}
			}
			if spec.Agg == domain.AggLatest {
				older := buildQualifyingEvent(t, evType, spec, baseTS.Add(-10*time.Minute), 10, "OLD")
				newer := buildQualifyingEvent(t, evType, spec, baseTS.Add(-5*time.Minute), 11, "NEW")
				got := ComputeFeature(spec.Name, []*domain.Event{older, newer}, cur)
				want := newer.Path(spec.TargetField)
				if !got.Equal(want) {
					t.Fatalf("latest: got %v, want %v", got, want)
				}
			}
		})
	}
}

func buildQualifyingEvent(t *testing.T, evType domain.EventType, spec domain.FeatureSpec, ts time.Time, seq int64, tag string) *domain.Event {
	t.Helper()
	amt := int64(500 + seq)
	if spec.Filter == domain.FilterAmountGte10000 {
		amt = 10000 + seq
	} else if spec.Filter == domain.FilterAmountLte100 {
		amt = 50
	}

	acctID := "A-1"
	custID := "C-1"
	devID := "D-1"
	agentID := "AG-1"

	// For distinct-value features, vary ONLY the target field while keeping GroupKey constant!
	if spec.Agg == domain.AggDistinct {
		switch spec.TargetField {
		case "event.account_id":
			acctID = fmt.Sprintf("A-%s", tag)
		case "event.customer.id":
			custID = fmt.Sprintf("C-%s", tag)
		case "event.device_id":
			devID = fmt.Sprintf("D-%s", tag)
		case "event.agent_id":
			agentID = fmt.Sprintf("AG-%s", tag)
		}
	}

	payload := map[string]any{
		"type":            string(evType),
		"seq":             seq,
		"account_id":      acctID,
		"amount":          amt,
		"card_id":         "CARD-1",
		"device_id":       devID,
		"agent_id":        agentID,
		"geo":             "Dhaka",
		"rail":            "NPSB",
		"memo":            "memo-" + tag,
		"method":          "METHOD-" + tag,
		"old_device_id":   "D-OLD",
		"new_device_id":   "D-NEW-" + tag,
		"biller_category": "ELECTRICITY",
		"customer": map[string]any{
			"id": custID, "segment": "SALARIED", "age_band": "26-35",
			"account_age_days": 365, "last_active_days": 1,
			"avg_monthly_out": 20000, "home_geo": "Dhaka",
		},
		"counterparty": map[string]any{
			"account_id": "X-TARGET", "bank": "EBL", "name": "Payee", "first_seen": nil,
		},
	}

	if spec.Filter == domain.FilterSuccessFalse {
		payload["success"] = false
	} else if spec.Filter == domain.FilterSuccessTrue {
		payload["success"] = true
	} else {
		payload["success"] = false
	}

	return makeEvent(t, ts.Format(time.RFC3339), payload)
}

func Test64BitSumOverflowSafety(t *testing.T) {
	baseTS, _ := time.Parse(time.RFC3339, "2026-12-10T23:30:00+06:00")
	// Amounts exceeding 32-bit int max (2,147,483,647) per RL §1.4!
	h := []*domain.Event{
		makeEvent(t, "2026-12-10T23:10:00+06:00", map[string]any{
			"type": "TRANSFER", "account_id": "A-1", "amount": int64(3_000_000_000),
		}),
		makeEvent(t, "2026-12-10T23:20:00+06:00", map[string]any{
			"type": "TRANSFER", "account_id": "A-1", "amount": int64(4_000_000_000),
		}),
	}
	cur := makeEvent(t, baseTS.Format(time.RFC3339), map[string]any{
		"type": "TRANSFER", "account_id": "A-1", "amount": int64(5_000_000_000),
	})
	if got := ComputeFeature("f.out_sum_30m", h, cur); !got.Equal(domain.Int(7_000_000_000)) {
		t.Fatalf("f.out_sum_30m 64-bit = %v, want 7000000000", got)
	}
	if got := ComputeFeature("f.out_sum_30m_inc", h, cur); !got.Equal(domain.Int(12_000_000_000)) {
		t.Fatalf("f.out_sum_30m_inc 64-bit = %v, want 12000000000", got)
	}
}

// TestExactIncludeCurrentFeatureSet pins the exact 6 RL §2 features whose table
// definitions state "The current event also counts if it qualifies" (Pages 11–15).
func TestExactIncludeCurrentFeatureSet(t *testing.T) {
	wantInclude := map[string]bool{
		"f.agents_90m":        true,
		"f.card_max_120m":     true,
		"f.cp_senders_30m":    true,
		"f.out_sum_30m_inc":   true,
		"f.senders_15m":       true,
		"f.senders_to_cp_60m": true,
	}
	specs := domain.AllFeatureSpecs()
	if len(specs) != 49 {
		t.Fatalf("feature spec count = %d, want 49", len(specs))
	}
	gotCount := 0
	for _, s := range specs {
		if s.IncludeCurrent {
			gotCount++
		}
		if s.IncludeCurrent != wantInclude[s.Name] {
			t.Errorf("feature %s: IncludeCurrent=%v, want %v (RL §2 PDF p.11-15)",
				s.Name, s.IncludeCurrent, wantInclude[s.Name])
		}
	}
	if gotCount != len(wantInclude) {
		t.Fatalf("IncludeCurrent count = %d, want %d", gotCount, len(wantInclude))
	}
}
