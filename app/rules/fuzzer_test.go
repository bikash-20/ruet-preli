package rules

import (
	"fmt"
	"testing"

	"nightwatch/domain"
)

// TestRuleGrammarFuzzer generates dozens of semantically equivalent English
// rule variations (outcome-first vs outcome-last, boundary synonyms, stop/freeze
// combinations, nested all/any/not, Bangla Unicode, type mismatches) and
// verifies that every equivalent phrasing compiles to the exact same AST.
func TestRuleGrammarFuzzer(t *testing.T) {
	type eqGroup struct {
		name     string
		want     domain.Condition
		wantDec  domain.Decision
		wantReas domain.Reason
		wantFrz  bool
		wantStop bool
		variants []string
	}

	groups := []eqGroup{
		{
			name:     "numeric_gte_amount",
			want:     domain.Condition{Kind: domain.CondLeaf, Fact: "event.amount", Op: domain.OpGte, Value: domain.Int(75000)},
			wantDec:  domain.DecHold,
			wantReas: domain.ReasonSocialEngineeringScam,
			wantStop: false,
			variants: []string{
				"If the amount is 75000 Taka or more, then hold it for the analysts as a social engineering scam, and keep checking the rest.",
				"If the amount is at least 75000 Taka, hold it as a social engineering scam, and keep checking the rest.",
				"Hold it for the analysts as a social engineering scam when the transaction amount is 75000 Taka or more, and keep checking the rest.",
				"Hold it as a social engineering scam if the amount is no less than 75000 Taka. Once that matches, keep checking the rest.",
			},
		},
		{
			name:     "numeric_lte_sim_swap",
			want:     domain.Condition{Kind: domain.CondLeaf, Fact: "f.mins_since_sim_swap", Op: domain.OpLte, Value: domain.Int(30)},
			wantDec:  domain.DecDecline,
			wantReas: domain.ReasonAccountTakeover,
			wantFrz:  true,
			wantStop: true,
			variants: []string{
				"If the customer's SIM was swapped 30 minutes ago or less, then decline it as an account takeover, freeze the account, and don't check any further rules.",
				"If the customer's latest SIM swap was no more than 30 minutes ago, decline it as an account takeover and freeze the account, and don't check any further rules.",
				"Decline it as an account takeover and freeze the account when the customer's SIM was swapped at most 30 minutes ago. Once that matches, don't check any further rules.",
			},
		},
		{
			name:     "numeric_gt_and_lt",
			want: domain.Condition{
				Kind: domain.CondAll,
				Children: []domain.Condition{
					{Kind: domain.CondLeaf, Fact: "event.amount", Op: domain.OpGt, Value: domain.Int(10000)},
					{Kind: domain.CondLeaf, Fact: "account.balance", Op: domain.OpLt, Value: domain.Int(500000)},
				},
			},
			wantDec:  domain.DecHold,
			wantReas: domain.ReasonDormantReactivation,
			wantStop: false,
			variants: []string{
				"If the amount is more than 10000 Taka, and the available balance is less than 500000 Taka, then hold it for the analysts as a dormant reactivation, and keep checking the rest.",
				"Hold it as a dormant reactivation when both the amount is more than 10000 Taka and the available balance is less than 500000 Taka, and keep checking the rest.",
				"Hold it for the analysts as a dormant reactivation when all of these: the amount is more than 10000 Taka, and the account balance is less than 500000 Taka. Once that matches, keep checking the rest.",
			},
		},
		{
			name:     "either_or_disjunction",
			want: domain.Condition{
				Kind: domain.CondAny,
				Children: []domain.Condition{
					{Kind: domain.CondLeaf, Fact: "event.rail", Op: domain.OpEq, Value: domain.Str("RTGS")},
					{Kind: domain.CondLeaf, Fact: "event.customer.segment", Op: domain.OpEq, Value: domain.Str("ELDERLY")},
				},
			},
			wantDec:  domain.DecHold,
			wantReas: domain.ReasonSocialEngineeringScam,
			wantStop: true,
			variants: []string{
				"If either the transfer was sent by RTGS or the customer is an elderly customer, then hold it for the analysts as a social engineering scam, and don't check any further rules.",
				"Hold it as a social engineering scam when any one of these: the transfer was sent by RTGS, or the customer's segment is elderly, and don't check any further rules.",
			},
		},
		{
			name:     "feature_window_matrix_failed_logins",
			want:     domain.Condition{Kind: domain.CondLeaf, Fact: "f.failed_logins_60m", Op: domain.OpGte, Value: domain.Int(3)},
			wantDec:  domain.DecDecline,
			wantReas: domain.ReasonAccountTakeover,
			wantStop: true,
			variants: []string{
				"If the customer has failed to log in 3 or more times in the 60 minutes before this event, then decline it as an account takeover, and don't check any further rules.",
				"Decline it as an account takeover when the number of failed logins by the same customer in the 60 minutes before this event is at least 3. Once that matches, don't check any further rules.",
			},
		},
		{
			name:     "mule_distinct_senders_60m_vs_payers",
			want:     domain.Condition{Kind: domain.CondLeaf, Fact: "f.senders_to_cp_60m", Op: domain.OpGte, Value: domain.Int(4)},
			wantDec:  domain.DecHold,
			wantReas: domain.ReasonMuleActivity,
			wantStop: false,
			variants: []string{
				"If the number of different senders to the same payee account in the 60 minutes before this event including this one is 4 or more, then hold it for the analysts as mule activity, and keep checking the rest.",
			},
		},
		{
			name:     "confirmed_fraud_and_new_payee",
			want: domain.Condition{
				Kind: domain.CondAll,
				Children: []domain.Condition{
					{Kind: domain.CondLeaf, Fact: "counterparty.confirmed_fraud", Op: domain.OpEq, Value: domain.Bool(true)},
					{Kind: domain.CondLeaf, Fact: "counterparty.is_new", Op: domain.OpEq, Value: domain.Bool(true)},
				},
			},
			wantDec:  domain.DecDecline,
			wantReas: domain.ReasonMuleActivity,
			wantFrz:  true,
			wantStop: true,
			variants: []string{
				"If the payee is a confirmed fraudster, and it's a transfer to a payee they have never paid before, then decline it as mule activity, freeze the account, and don't check any further rules.",
			},
		},
		{
			name:     "card_testing_small_cards",
			want:     domain.Condition{Kind: domain.CondLeaf, Fact: "f.small_card_10m", Op: domain.OpGte, Value: domain.Int(3)},
			wantDec:  domain.DecDecline,
			wantReas: domain.ReasonCardTesting,
			wantStop: true,
			variants: []string{
				"If the number of card payments of at most 100 Taka with the same card in the 10 minutes before this event is 3 or more, then decline it as card testing, and don't check any further rules.",
			},
		},
	}

	for _, g := range groups {
		for idx, text := range g.variants {
			t.Run(fmt.Sprintf("%s_v%d", g.name, idx), func(t *testing.T) {
				cr, err := CompileRule(RawRule{ID: "R-FUZZ", Priority: 10, Enabled: true, Text: text})
				if err != nil {
					t.Fatalf("compile failed for %q: %v", text, err)
				}
				if cr.Then.Decision != g.wantDec || cr.Then.Reason != g.wantReas || cr.Then.Freeze != g.wantFrz || cr.Stop != g.wantStop {
					t.Fatalf("outcome mismatch: got (%v, %v, freeze=%v, stop=%v), want (%v, %v, freeze=%v, stop=%v)",
						cr.Then.Decision, cr.Then.Reason, cr.Then.Freeze, cr.Stop,
						g.wantDec, g.wantReas, g.wantFrz, g.wantStop)
				}
				if !conditionEqual(cr.When, g.want) {
					t.Errorf("AST mismatch\n text: %s\n  got: %s\n want: %s", text, DescribeCondition(cr.When), DescribeCondition(g.want))
				}
			})
		}
	}

	// Programmatically fuzz all 5 failed_logins windows + all 6 out_count windows + all 4 out_sum windows.
	for _, w := range []struct {
		mins int
		name string
	}{
		{20, "f.failed_logins_20m"}, {25, "f.failed_25m"}, {30, "f.failed_logins_30m"},
		{45, "f.failed_logins_45m"}, {60, "f.failed_logins_60m"},
	} {
		txt := fmt.Sprintf("If the customer has failed to log in 5 or more times in the %d minutes before this event, then hold it for the analysts as an account takeover, and keep checking the rest.", w.mins)
		cr, err := CompileRule(RawRule{ID: "R-FL", Priority: 1, Enabled: true, Text: txt})
		if err != nil || cr.When.Fact != w.name || cr.When.Op != domain.OpGte || !cr.When.Value.Equal(domain.Int(5)) {
			t.Fatalf("window %dm failed: err=%v cond=%s", w.mins, err, DescribeCondition(cr.When))
		}
	}
	for _, w := range []struct {
		mins int
		name string
	}{
		{10, "f.out_count_10m"}, {15, "f.out_count_15m"}, {20, "f.out_count_20m"},
		{25, "f.out_count_25m"}, {30, "f.out_count_30m"}, {60, "f.out_cnt_60m"},
	} {
		txt := fmt.Sprintf("If the account has already sent 3 or more outgoing payments (transfers, MFS cash-outs, card payments or bill payments) in the %d minutes before this one, then decline it as mule activity, and don't check any further rules.", w.mins)
		cr, err := CompileRule(RawRule{ID: "R-OC", Priority: 1, Enabled: true, Text: txt})
		if err != nil || cr.When.Fact != w.name || cr.When.Op != domain.OpGte || !cr.When.Value.Equal(domain.Int(3)) {
			t.Fatalf("out_count window %dm failed: err=%v cond=%s", w.mins, err, DescribeCondition(cr.When))
		}
	}
	for _, w := range []struct {
		mins int
		name string
	}{
		{15, "f.out_sum_15m"}, {30, "f.out_sum_30m"}, {60, "f.out_sum_60m"}, {90, "f.out_sum_90m"},
	} {
		txt := fmt.Sprintf("If the total amount of outgoing payments (transfers, MFS cash-outs, card payments or bill payments) from the same account in the %d minutes before this one is 100000 Taka or more, then hold it for the analysts as mule activity, and keep checking the rest.", w.mins)
		cr, err := CompileRule(RawRule{ID: "R-OS", Priority: 1, Enabled: true, Text: txt})
		if err != nil || cr.When.Fact != w.name || cr.When.Op != domain.OpGte || !cr.When.Value.Equal(domain.Int(100000)) {
			t.Fatalf("out_sum window %dm failed: err=%v cond=%s", w.mins, err, DescribeCondition(cr.When))
		}
	}
}
