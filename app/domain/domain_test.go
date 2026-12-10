package domain

import (
	"encoding/json"
	"testing"
)

func TestStrictOperatorsAndTypes(t *testing.T) {
	// RL §1.4: booleans are NOT numbers.
	if Evaluate(OpEq, Bool(true), Int(1)) {
		t.Fatal("Bool(true) eq Int(1) must be false")
	}
	if Evaluate(OpNeq, Bool(true), Int(1)) {
		t.Fatal("Bool(true) neq Int(1) must be false (type mismatch)")
	}
	if Evaluate(OpEq, Int(7000), Str("7000")) {
		t.Fatal("Int(7000) eq Str(\"7000\") must be false")
	}
	if Evaluate(OpNeq, Int(7000), Str("7000")) {
		t.Fatal("Int(7000) neq Str(\"7000\") must be false (type mismatch)")
	}

	// Missing / null facts: every operator except is_missing is false (including neq, not_in).
	for _, fact := range []Value{Missing(), Null()} {
		if !Evaluate(OpIsMissing, fact, Null()) {
			t.Fatalf("is_missing on %v must be true", fact)
		}
		for _, op := range []Operator{OpEq, OpNeq, OpGt, OpGte, OpLt, OpLte, OpIn, OpNotIn, OpContainsAny} {
			if Evaluate(op, fact, Int(1)) {
				t.Fatalf("op %s on %v must be false", op, fact)
			}
			if Evaluate(op, fact, Arr()) {
				t.Fatalf("op %s with empty array on %v must be false", op, fact)
			}
		}
	}

	// Empty array semantics for in / not_in / contains_any when fact is present.
	if Evaluate(OpIn, Str("BD"), Arr()) {
		t.Fatal("in empty array must be false")
	}
	if !Evaluate(OpNotIn, Str("BD"), Arr()) {
		t.Fatal("not_in empty array must be true for present fact")
	}
	if Evaluate(OpContainsAny, Str("hello"), Arr()) {
		t.Fatal("contains_any empty array must be false")
	}

	// in / not_in type strictness: element of different type never equals fact.
	if Evaluate(OpIn, Int(1), Arr(Str("1"), Bool(true))) {
		t.Fatal("Int(1) in [\"1\", true] must be false")
	}
	if !Evaluate(OpNotIn, Int(1), Arr(Str("1"), Bool(true))) {
		t.Fatal("Int(1) not_in [\"1\", true] must be true")
	}

	// String eq/neq is case-sensitive, no whitespace trimming.
	if Evaluate(OpEq, Str("Cash"), Str("cash")) {
		t.Fatal("eq must be case-sensitive")
	}
	if Evaluate(OpEq, Str("Cash "), Str("Cash")) {
		t.Fatal("eq must not trim whitespace")
	}
	if !Evaluate(OpNeq, Str("Cash"), Str("cash")) {
		t.Fatal("neq on different-case strings must be true")
	}

	// contains_any: Unicode NFC + lower-casing on BOTH sides (Bangla decomposed vs composed nukta!).
	// Decomposed: ড (U+09A1) + ় (U+09BC) vs Composed: ড় (U+09DC)
	decomposed := "বা\u09A1\u09BCি ভাড়া" // বাড়ি ভাড়া with decomposed ড়
	composed := "\u09DCি"                // ড়ি composed
	if !Evaluate(OpContainsAny, Str(decomposed), Arr(Str(composed))) {
		t.Fatal("contains_any must normalize Unicode NFC for Bangla")
	}
	// Empty-string element matches any present string, even "".
	if !Evaluate(OpContainsAny, Str(""), Arr(Str(""))) {
		t.Fatal("contains_any with empty-string element must match empty string")
	}
	// Non-string fact with contains_any is false.
	if Evaluate(OpContainsAny, Int(123), Arr(Str("123"))) {
		t.Fatal("contains_any on int must be false")
	}

	// 64-bit integer (> 32-bit) comparisons.
	bigVal := int64(5_000_000_000)
	if !Evaluate(OpGt, Int(bigVal), Int(4_000_000_000)) {
		t.Fatal("64-bit gt failed")
	}

	// Float in JSON never equals string or int.
	fl := FromJSON(json.RawMessage(`12.5`))
	if Evaluate(OpEq, fl, Str("12.5")) || Evaluate(OpEq, fl, Int(12)) {
		t.Fatal("JSON float must never equal string or int")
	}
}

func TestConditionTreeAndNotOverMissing(t *testing.T) {
	// Empty all is true; empty any is false.
	if !(Condition{Kind: CondAll}).Eval(func(string) Value { return Missing() }) {
		t.Fatal("empty all must be true")
	}
	if (Condition{Kind: CondAny}).Eval(func(string) Value { return Missing() }) {
		t.Fatal("empty any must be false")
	}
	// NOT wrapping missing leaf flips false to true (RL §1.4).
	notCond := Condition{
		Kind: CondNot,
		Children: []Condition{{
			Kind:  CondLeaf,
			Fact:  "event.merchant.category",
			Op:    OpEq,
			Value: Str("GROCERY"),
		}},
	}
	if !notCond.Eval(func(string) Value { return Missing() }) {
		t.Fatal("not(missing == X) must be true")
	}
}

func TestRulesetMultiMatchAndPrecedence(t *testing.T) {
	rs := &Ruleset{
		Version: "R-test",
		Default: Outcome{Decision: DecApprove, Reason: ReasonNone},
		Rules: []CompiledRule{
			{
				ID: "R-B", Priority: 10, Enabled: true,
				When: Condition{Kind: CondAll},
				Then: Outcome{Decision: DecDecline, Reason: ReasonMuleActivity, Freeze: true},
				Stop: false,
			},
			{
				ID: "R-A", Priority: 10, Enabled: true, // tie broken by id asc: R-A before R-B
				When: Condition{Kind: CondAll},
				Then: Outcome{Decision: DecHold, Reason: ReasonAccountTakeover, Freeze: false},
				Stop: false,
			},
			{
				ID: "R-C", Priority: 20, Enabled: true,
				When: Condition{Kind: CondAll},
				Then: Outcome{Decision: DecHold, Reason: ReasonAccountTakeover, Freeze: false}, // duplicate reason
				Stop: true,
			},
			{
				ID: "R-D", Priority: 30, Enabled: true, // blocked by R-C stop:true
				When: Condition{Kind: CondAll},
				Then: Outcome{Decision: DecDecline, Reason: ReasonCardTesting, Freeze: false},
				Stop: false,
			},
			{
				ID: "R-DISABLED", Priority: 1, Enabled: false,
				When: Condition{Kind: CondLeaf, Fact: "f.card_30m", Op: OpGte, Value: Int(0)},
				Then: Outcome{Decision: DecDecline, Reason: ReasonCardTesting, Freeze: true},
				Stop: true,
			},
		},
	}

	ev := rs.Evaluate(func(string) Value { return Missing() })
	if ev.Decision != DecDecline {
		t.Fatalf("want DECLINE, got %s", ev.Decision)
	}
	if !ev.Freeze {
		t.Fatal("want Freeze=true because matched DECLINE rule R-B has freeze:true")
	}
	if len(ev.MatchedRules) != 3 || ev.MatchedRules[0] != "R-A" || ev.MatchedRules[1] != "R-B" || ev.MatchedRules[2] != "R-C" {
		t.Fatalf("unexpected matched_rules: %v", ev.MatchedRules)
	}
	if len(ev.ReasonCodes) != 2 || ev.ReasonCodes[0] != ReasonAccountTakeover || ev.ReasonCodes[1] != ReasonMuleActivity {
		t.Fatalf("unexpected reason_codes: %v", ev.ReasonCodes)
	}
	// Disabled rule's facts must NOT appear in FactNames.
	for _, f := range rs.FactNames() {
		if f == "f.card_30m" {
			t.Fatal("disabled rule fact leaked into FactNames")
		}
	}
}

func TestFeatureTableCompleteness(t *testing.T) {
	specs := AllFeatureSpecs()
	if len(specs) != 49 {
		t.Fatalf("expected 49 feature specs (RL §2), got %d", len(specs))
	}
	incCount := 0
	for _, s := range specs {
		if s.IncludeCurrent {
			incCount++
		}
	}
	// RL §2 (PDF pages 11–15) lists exactly six features whose computation
	// includes the current event: f.agents_90m, f.card_max_120m,
	// f.cp_senders_30m, f.out_sum_30m_inc, f.senders_15m, and
	// f.senders_to_cp_60m. f.payers_60m explicitly excludes the current event.
	if incCount != 6 {
		t.Fatalf("expected exactly 6 IncludeCurrent features per RL §2, got %d", incCount)
	}
	if s, _ := FeatureSpecFor("f.agents_90m"); !s.IncludeCurrent {
		t.Fatal("f.agents_90m must have IncludeCurrent=true")
	}
	// RL §2 p.14: "The current event does not count."
	if s, _ := FeatureSpecFor("f.payers_60m"); s.IncludeCurrent {
		t.Fatal("f.payers_60m must have IncludeCurrent=false")
	}
}
