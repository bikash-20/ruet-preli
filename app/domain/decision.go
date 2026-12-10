package domain

import "strings"

// Decision is a pipeline outcome (PS §8.1).
type Decision string

const (
	DecApprove Decision = "APPROVE"
	DecHold    Decision = "HOLD"
	DecDecline Decision = "DECLINE"
	DecAck     Decision = "ACK"
)

// Reason is a fraud family or a system code (PS §8.3).
type Reason string

const (
	// Fraud families, settable by rules.
	ReasonAccountTakeover       Reason = "ACCOUNT_TAKEOVER"
	ReasonMuleActivity          Reason = "MULE_ACTIVITY"
	ReasonSocialEngineeringScam Reason = "SOCIAL_ENGINEERING_SCAM"
	ReasonCardTesting           Reason = "CARD_TESTING"
	ReasonDormantReactivation   Reason = "DORMANT_REACTIVATION"
	ReasonNone                  Reason = "NONE"

	// System codes, set by the pipeline, never by rules.
	ReasonAccountFrozen        Reason = "ACCOUNT_FROZEN"
	ReasonInsufficientFunds    Reason = "INSUFFICIENT_FUNDS"
	ReasonHoldCapacityExceeded Reason = "HOLD_CAPACITY_EXCEEDED"
)

// Outcome is what a compiled rule says to do (RL §1.2).
type Outcome struct {
	Decision Decision
	Reason   Reason
	Freeze   bool
}

// CompiledRule is one rule of a live ruleset (RL §1.1).
type CompiledRule struct {
	ID       string
	Priority int64
	Enabled  bool
	When     Condition
	Then     Outcome
	Stop     bool
}

// Ruleset is a compiled ruleset in force for a stretch of the night.
type Ruleset struct {
	Version string
	Default Outcome
	Rules   []CompiledRule
}

// Ordered returns the enabled rules in evaluation order.
//
// RL §1.2: "Lower is evaluated first. Ties are broken by id in ascending
// code-point order."
//
// The sort is stable and total: priority asc, then id asc by raw byte
// comparison, which is code-point order for the ASCII ids the spec uses.
func (rs *Ruleset) Ordered() []CompiledRule {
	out := make([]CompiledRule, 0, len(rs.Rules))
	for _, r := range rs.Rules {
		if r.Enabled {
			out = append(out, r)
		}
	}
	sortRules(out)
	return out
}

// FactNames returns every feature and built-in fact read by ANY enabled rule
// of the ruleset.
//
// This is the set the response's facts map is built from: the union over all
// enabled rules, restricted to features and built-in facts, with event.* fields
// excluded. See specs/open_questions.md #2.
//
// A fact read only by a disabled rule is not included. A fact read by no rule
// is not included.
func (rs *Ruleset) FactNames() []string {
	seen := make(map[string]bool)
	var out []string
	for _, r := range rs.Rules {
		if !r.Enabled {
			continue
		}
		for _, f := range r.When.Facts() {
			if !IsReportableFact(f) {
				continue
			}
			if seen[f] {
				continue
			}
			seen[f] = true
			out = append(out, f)
		}
	}
	sortStrings(out)
	return out
}

// IsReportableFact reports whether a fact name belongs in the response's facts
// map.
//
// PS §8.2: "Every response that reached the rule engine carries the value of
// every feature and every built-in fact that an enabled rule of the live
// ruleset reads, computed for this event, with null for a missing value. Do not
// echo event.* fields, disabled rules' facts, or features no rule reads. Names
// that are not in the keyword table are not graded: echo them as null or leave
// them out."
func IsReportableFact(name string) bool {
	if strings.HasPrefix(name, "event.") {
		return false
	}
	return IsFeature(name) || IsBuiltinFact(name)
}

// IsBuiltinFact reports whether a name is one of the eight built-in facts.
func IsBuiltinFact(name string) bool {
	switch name {
	case "account.balance",
		"txn.hour",
		"txn.geo_is_home",
		"txn.amount_pct_of_monthly_avg",
		"counterparty.is_new",
		"counterparty.first_seen_days",
		"counterparty.confirmed_fraud",
		"counterparty.mins_since_beneficiary_add":
		return true
	}
	return false
}

// Evaluation is the result of running a ruleset against one event.
type Evaluation struct {
	// Decision is the combined outcome from matched rules, or the ruleset's
	// default when no rule matched.
	Decision Decision
	// ReasonCodes are the ordered reason codes from matched rules, or
	// [Default.Reason] when no rule matched.
	ReasonCodes []Reason
	// MatchedRules are the ids of all matching rules in evaluation order.
	MatchedRules []string
	// Freeze is true iff Decision == DecDecline and any matched DECLINE rule
	// had freeze: true (PS §10.2 step 6).
	Freeze bool
	// Stopped records that a matching rule had stop: true.
	Stopped bool
}

func decisionSeverity(d Decision) int {
	switch d {
	case DecDecline:
		return 3
	case DecHold:
		return 2
	case DecApprove:
		return 1
	default:
		return 0
	}
}

// Evaluate runs the ruleset against a fact lookup and returns the combined
// outcome per RL §1.2 and PS §8.2 / §10.2.
//
// Rules are evaluated in (priority asc, id asc) order.
//   - A rule with stop:true halts further evaluation ONLY if it matches.
//   - When multiple rules match, matched_rules records all their IDs in
//     evaluation order, the winning decision follows strictness
//     (DECLINE > HOLD > APPROVE), reason_codes preserves evaluation order
//     (deduplicated, dropping NONE when any fraud reason matched), and Freeze is
//     true iff the final decision is DECLINE and any matched DECLINE rule has
//     freeze:true.
//   - If no rule matches, the ruleset's default applies.
func (rs *Ruleset) Evaluate(lookup func(string) Value) Evaluation {
	ordered := rs.Ordered()
	var matched []CompiledRule
	stopped := false

	for _, r := range ordered {
		if !r.When.Eval(lookup) {
			continue
		}
		matched = append(matched, r)
		if r.Stop {
			stopped = true
			break
		}
	}

	if len(matched) == 0 {
		defReason := rs.Default.Reason
		if defReason == "" {
			defReason = ReasonNone
		}
		defDec := rs.Default.Decision
		if defDec == "" {
			defDec = DecApprove
		}
		return Evaluation{
			Decision:     defDec,
			ReasonCodes:  []Reason{defReason},
			MatchedRules: []string{},
		}
	}

	bestDec := matched[0].Then.Decision
	matchedIDs := make([]string, 0, len(matched))
	seenReason := make(map[Reason]bool, len(matched))
	var reasons []Reason

	for _, r := range matched {
		matchedIDs = append(matchedIDs, r.ID)
		if decisionSeverity(r.Then.Decision) > decisionSeverity(bestDec) {
			bestDec = r.Then.Decision
		}
		if r.Then.Reason != "" && r.Then.Reason != ReasonNone && !seenReason[r.Then.Reason] {
			seenReason[r.Then.Reason] = true
			reasons = append(reasons, r.Then.Reason)
		}
	}
	if len(reasons) == 0 {
		reasons = []Reason{ReasonNone}
	}

	freeze := false
	if bestDec == DecDecline {
		for _, r := range matched {
			if r.Then.Decision == DecDecline && r.Then.Freeze {
				freeze = true
				break
			}
		}
	}

	return Evaluation{
		Decision:     bestDec,
		ReasonCodes:  reasons,
		MatchedRules: matchedIDs,
		Freeze:       freeze,
		Stopped:      stopped,
	}
}
