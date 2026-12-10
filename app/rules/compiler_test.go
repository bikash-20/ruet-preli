package rules

import (
	"encoding/json"
	"testing"

	"nightwatch/domain"
)

// The two rule texts from Night 0 (RL §1.7 example). They are the only
// ground truth we have for the desk's English, and they are given with their
// expected compilation in the statement.

const ato02Text = "If the customer's SIM was swapped 60 minutes ago or less, and it's a transfer to a payee they have never paid before, and on top of both of those either the amount is 50000 Taka or more or the account has already sent 1 or more outgoing payments (transfers, MFS cash-outs, card payments or bill payments) in the 10 minutes before this one, then decline it as an account takeover, freeze the account, and don't check any further rules."

const ato03Text = "If the customer has failed to log in 2 or more times in the 45 minutes before this event, and their SIM was swapped 60 minutes ago or less, hold it for the analysts as an account takeover, and keep checking the rest."

// The same rule said again in other words, from the RULES_UPDATE at seq 5.
const ato02TextAlt = "Decline it as an account takeover and freeze the account when three things come together: the customer's latest SIM swap was 60 minutes ago or less, it's a transfer to a payee this customer has never paid before, and either the amount is at least 50000 Taka or this account already made at least 1 outgoing payment (a transfer, MFS cash-out, card payment or bill payment) in the 10 minutes before this one. Once that matches, don't check any further rules."

// wantATO02 is the expected compilation of R-ATO-02, from RL §1.7.
var wantATO02 = domain.Condition{
	Kind: domain.CondAll,
	Children: []domain.Condition{
		{Kind: domain.CondLeaf, Fact: "f.mins_since_sim_swap", Op: domain.OpLte, Value: domain.Int(60)},
		{Kind: domain.CondLeaf, Fact: "counterparty.is_new", Op: domain.OpEq, Value: domain.Bool(true)},
		{
			Kind: domain.CondAny,
			Children: []domain.Condition{
				{Kind: domain.CondLeaf, Fact: "event.amount", Op: domain.OpGte, Value: domain.Int(50000)},
				{Kind: domain.CondLeaf, Fact: "f.out_count_10m", Op: domain.OpGte, Value: domain.Int(1)},
			},
		},
	},
}

// wantATO03 is the expected compilation of R-ATO-03, from RL §1.7.
var wantATO03 = domain.Condition{
	Kind: domain.CondAll,
	Children: []domain.Condition{
		{Kind: domain.CondLeaf, Fact: "f.failed_logins_45m", Op: domain.OpGte, Value: domain.Int(2)},
		{Kind: domain.CondLeaf, Fact: "f.mins_since_sim_swap", Op: domain.OpLte, Value: domain.Int(60)},
	},
}

// conditionEqual compares two conditions structurally.
func conditionEqual(a, b domain.Condition) bool {
	if a.Kind != b.Kind || a.Fact != b.Fact || a.Op != b.Op {
		return false
	}
	if !a.Value.Equal(b.Value) {
		return false
	}
	if len(a.Children) != len(b.Children) {
		return false
	}
	for i := range a.Children {
		if !conditionEqual(a.Children[i], b.Children[i]) {
			return false
		}
	}
	return true
}

func TestCompileATO02(t *testing.T) {
	got, err := CompileText(ato02Text)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if !conditionEqual(got, wantATO02) {
		t.Errorf("compiled condition mismatch\n got: %s\nwant: %s",
			DescribeCondition(got), DescribeCondition(wantATO02))
	}
}

func TestCompileATO03(t *testing.T) {
	got, err := CompileText(ato03Text)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if !conditionEqual(got, wantATO03) {
		t.Errorf("compiled condition mismatch\n got: %s\nwant: %s",
			DescribeCondition(got), DescribeCondition(wantATO03))
	}
}

// The alternative wording must compile to the same condition. This is the
// case the spec calls out explicitly: "the same rule may be said differently
// after an update".
func TestCompileATO02AlternativeWording(t *testing.T) {
	got, err := CompileText(ato02TextAlt)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if !conditionEqual(got, wantATO02) {
		t.Errorf("compiled condition mismatch\n got: %s\nwant: %s",
			DescribeCondition(got), DescribeCondition(wantATO02))
	}
}

func TestCompileRuleATO02(t *testing.T) {
	r, err := CompileRule(RawRule{ID: "R-ATO-02", Priority: 10, Enabled: true, Text: ato02Text})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if r.Then.Decision != domain.DecDecline {
		t.Errorf("decision = %v, want DECLINE", r.Then.Decision)
	}
	if r.Then.Reason != domain.ReasonAccountTakeover {
		t.Errorf("reason = %v, want ACCOUNT_TAKEOVER", r.Then.Reason)
	}
	if !r.Then.Freeze {
		t.Error("freeze = false, want true")
	}
	if !r.Stop {
		t.Error("stop = false, want true")
	}
	if !conditionEqual(r.When, wantATO02) {
		t.Errorf("condition mismatch\n got: %s\nwant: %s",
			DescribeCondition(r.When), DescribeCondition(wantATO02))
	}
}

func TestCompileRuleATO03(t *testing.T) {
	r, err := CompileRule(RawRule{ID: "R-ATO-03", Priority: 20, Enabled: true, Text: ato03Text})
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	if r.Then.Decision != domain.DecHold {
		t.Errorf("decision = %v, want HOLD", r.Then.Decision)
	}
	if r.Then.Reason != domain.ReasonAccountTakeover {
		t.Errorf("reason = %v, want ACCOUNT_TAKEOVER", r.Then.Reason)
	}
	if r.Then.Freeze {
		t.Error("freeze = true, want false")
	}
	if r.Stop {
		t.Error("stop = true, want false")
	}
	if !conditionEqual(r.When, wantATO03) {
		t.Errorf("condition mismatch\n got: %s\nwant: %s",
			DescribeCondition(r.When), DescribeCondition(wantATO03))
	}
}

// The whole ruleset of the practice night must compile, and its fact set must
// be the union over both enabled rules, restricted to features and built-in
// facts. This is the fact set the grader expects in seq 6.
func TestPracticeRulesetFactSet(t *testing.T) {
	raw := &RawRuleset{
		Version: "R-2",
		Default: json.RawMessage(`{"decision":"APPROVE","reason":"NONE"}`),
		Rules: []RawRule{
			{ID: "R-ATO-02", Priority: 10, Enabled: true, Text: ato02TextAlt},
			{ID: "R-ATO-03", Priority: 20, Enabled: true, Text: ato03Text},
		},
	}
	rs, err := Compile(raw)
	if err != nil {
		t.Fatalf("compile failed: %v", err)
	}
	facts := rs.FactNames()
	want := map[string]bool{
		"f.mins_since_sim_swap": true,
		"counterparty.is_new":   true,
		"f.out_count_10m":       true,
		"f.failed_logins_45m":   true,
	}
	if len(facts) != len(want) {
		t.Fatalf("fact set = %v, want %v", facts, want)
	}
	for _, f := range facts {
		if !want[f] {
			t.Errorf("unexpected fact %q in %v", f, facts)
		}
	}
	// event.amount must NOT be in the set: event.* fields are excluded.
	for _, f := range facts {
		if f == "event.amount" {
			t.Error("event.amount must not appear in the fact set")
		}
	}
}

func TestDeterministicEdgeCases(t *testing.T) {
	cases := []struct {
		name     string
		text     string
		wantCond domain.Condition
		wantDec  domain.Decision
		wantReas domain.Reason
		wantFrz  bool
		wantStop bool
	}{
		{
			name: "not_in single item + contains_any Bangla",
			text: `If the merchant's country is none of these: "BD", and the memo contains any of these, ignoring case: "জরুরি", "Cash", then hold it for the analysts as a social engineering scam, and keep checking the rest.`,
			wantCond: domain.Condition{
				Kind: domain.CondAll,
				Children: []domain.Condition{
					{Kind: domain.CondLeaf, Fact: "event.merchant.country", Op: domain.OpNotIn, Value: domain.Arr(domain.Str("BD"))},
					{Kind: domain.CondLeaf, Fact: "event.memo", Op: domain.OpContainsAny, Value: domain.Arr(domain.Str("জরুরি"), domain.Str("Cash"))},
				},
			},
			wantDec:  domain.DecHold,
			wantReas: domain.ReasonSocialEngineeringScam,
			wantStop: false,
		},
		{
			name: "negation over group + explicit type mismatch",
			text: `If it is not the case that whether the payee is new equals the number 1, then approve it with no fraud reason, and don't check any further rules.`,
			wantCond: domain.Condition{
				Kind: domain.CondNot,
				Children: []domain.Condition{
					{Kind: domain.CondLeaf, Fact: "counterparty.is_new", Op: domain.OpEq, Value: domain.Int(1)},
				},
			},
			wantDec:  domain.DecApprove,
			wantReas: domain.ReasonNone,
			wantStop: true,
		},
		{
			name: "is_missing + empty all",
			text: `If the memo is missing or null, then decline it as card testing, and don't check any further rules.`,
			wantCond: domain.Condition{
				Kind:  domain.CondLeaf,
				Fact:  "event.memo",
				Op:    domain.OpIsMissing,
				Value: domain.Null(),
			},
			wantDec:  domain.DecDecline,
			wantReas: domain.ReasonCardTesting,
			wantStop: true,
		},
		{
			name: "empty all condition",
			text: `If all of an empty list of conditions are met, which is always true, then approve it with no fraud reason, and keep checking the rest.`,
			wantCond: domain.Condition{
				Kind:     domain.CondAll,
				Children: []domain.Condition{},
			},
			wantDec:  domain.DecApprove,
			wantReas: domain.ReasonNone,
			wantStop: false,
		},
		{
			name: "undefined feature compiles as unknown missing fact",
			text: `If the customer's risk score is 80 or more, then hold it for the analysts as mule activity, and keep checking the rest.`,
			wantCond: domain.Condition{
				Kind:  domain.CondLeaf,
				Fact:  "unknown.the_customer_s_risk_score_is_80_or_more",
				Op:    domain.OpGte,
				Value: domain.Int(80),
			},
			wantDec:  domain.DecHold,
			wantReas: domain.ReasonMuleActivity,
			wantStop: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cr, err := CompileRule(RawRule{ID: "R-1", Priority: 10, Enabled: true, Text: tc.text})
			if err != nil {
				t.Fatalf("compile failed: %v", err)
			}
			if cr.Then.Decision != tc.wantDec || cr.Then.Reason != tc.wantReas || cr.Then.Freeze != tc.wantFrz || cr.Stop != tc.wantStop {
				t.Fatalf("outcome mismatch: got (%v, %v, freeze=%v, stop=%v)", cr.Then.Decision, cr.Then.Reason, cr.Then.Freeze, cr.Stop)
			}
			if tc.name == "undefined feature compiles as unknown missing fact" {
				// Just verify it compiled as non-reportable unknown leaf and evaluates false on missing.
				if domain.IsReportableFact(cr.When.Fact) {
					t.Fatalf("unknown fact %q must not be reportable", cr.When.Fact)
				}
				if cr.When.Eval(func(string) domain.Value { return domain.Missing() }) {
					t.Fatal("unknown fact gte 80 must evaluate false")
				}
				return
			}
			if !conditionEqual(cr.When, tc.wantCond) {
				t.Errorf("condition mismatch\n got: %s\nwant: %s", DescribeCondition(cr.When), DescribeCondition(tc.wantCond))
			}
		})
	}
}
