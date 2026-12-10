package domain

import "strings"

// ParseDecision parses a decision string from a ruleset.
func ParseDecision(s string) (Decision, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "APPROVE":
		return DecApprove, true
	case "HOLD":
		return DecHold, true
	case "DECLINE":
		return DecDecline, true
	case "ACK":
		return DecAck, true
	}
	return "", false
}

// ParseReason parses a reason string from a ruleset.
//
// Only fraud families and NONE are settable by rules; the system codes
// (ACCOUNT_FROZEN, INSUFFICIENT_FUNDS, HOLD_CAPACITY_EXCEEDED) are set by the
// pipeline and must never appear in a rule.
func ParseReason(s string) (Reason, bool) {
	switch strings.ToUpper(strings.TrimSpace(s)) {
	case "ACCOUNT_TAKEOVER":
		return ReasonAccountTakeover, true
	case "MULE_ACTIVITY":
		return ReasonMuleActivity, true
	case "SOCIAL_ENGINEERING_SCAM":
		return ReasonSocialEngineeringScam, true
	case "CARD_TESTING":
		return ReasonCardTesting, true
	case "DORMANT_REACTIVATION":
		return ReasonDormantReactivation, true
	case "NONE":
		return ReasonNone, true
	}
	return "", false
}
