package session

import (
	"fmt"
	"sort"
	"strings"

	"nightwatch/domain"
	"nightwatch/feature"
)

// Response is what the service answers for one event.
type Response struct {
	// Status is the HTTP status code.
	Status int
	// Decision is the pipeline decision, empty on errors.
	Decision domain.Decision
	// ReasonCodes are the ordered reason codes.
	ReasonCodes []domain.Reason
	// MatchedRules are the ids of the matched rules, in evaluation order.
	MatchedRules []string
	// Actions holds the applied actions (FREEZE).
	Actions []Action
	// BalanceAfter is the available balance after the event, for money events.
	BalanceAfter int64
	// HasBalance says whether balance_after applies.
	HasBalance bool
	// Facts are the facts read by the live ruleset, for events that reached
	// the rule engine.
	Facts map[string]domain.Value
	// HasFacts says whether the facts map applies.
	HasFacts bool
	// Explanation is the human-readable summary.
	Explanation string
}

// Action is one applied action (PS §8.1).
type Action struct {
	Type      string `json:"type"`
	AccountID string `json:"account_id"`
}

// ack is the plain answer for a non-money event (PS §8.2).
func ack() *Response {
	return &Response{
		Status:       200,
		Decision:     domain.DecAck,
		ReasonCodes:  []domain.Reason{domain.ReasonNone},
		MatchedRules: []string{},
		Actions:      []Action{},
	}
}

// Decide runs the PS §10.2 decision pipeline for a money event.
//
// The caller must hold the session lock.
//
// Steps, in order:
//  1. Money coming in: credit the amount, APPROVE with ["NONE"].
//  2. Frozen account: DECLINE with ["ACCOUNT_FROZEN"].
//  3. Funds: available balance below amount, DECLINE ["INSUFFICIENT_FUNDS"].
//  4. Rule engine.
//  5. Hold capacity: a HOLD that overruns the hour's capacity becomes APPROVE
//     with ["HOLD_CAPACITY_EXCEEDED"].
//  6. Freeze: a final DECLINE with a matched freeze:true rule freezes the
//     account.
//  7. Apply and store: move the money, set balance_after.
//
// Steps 5 to 7 always follow step 4.
func (s *Session) Decide(cur *domain.Event) *Response {
	// Step 1: money coming in.
	if cur.Class() == domain.ClassMoneyIn {
		s.credit(cur)
		resp := &Response{
			Status:       200,
			Decision:     domain.DecApprove,
			ReasonCodes:  []domain.Reason{domain.ReasonNone},
			MatchedRules: []string{},
			Actions:      []Action{},
			BalanceAfter: s.accounts[cur.AccountID()],
			HasBalance:   true,
			Explanation: fmt.Sprintf("APPROVE: %s credits %d to %s. Money coming in is always credited.",
				cur.Type, cur.Amount(), cur.AccountID()),
		}
		return resp
	}

	accountID := cur.AccountID()

	// Step 2: the account is frozen.
	if s.frozen[accountID] {
		return &Response{
			Status:       200,
			Decision:     domain.DecDecline,
			ReasonCodes:  []domain.Reason{domain.ReasonAccountFrozen},
			MatchedRules: []string{},
			Actions:      []Action{},
			BalanceAfter: s.accounts[accountID],
			HasBalance:   true,
			Explanation: fmt.Sprintf("DECLINE: account %s is frozen for the rest of the night.",
				accountID),
		}
	}

	// Step 3: not enough money.
	if s.accounts[accountID] < cur.Amount() {
		return &Response{
			Status:       200,
			Decision:     domain.DecDecline,
			ReasonCodes:  []domain.Reason{domain.ReasonInsufficientFunds},
			MatchedRules: []string{},
			Actions:      []Action{},
			BalanceAfter: s.accounts[accountID],
			HasBalance:   true,
			Explanation: fmt.Sprintf("DECLINE: available balance %d is below the amount %d.",
				s.accounts[accountID], cur.Amount()),
		}
	}

	// Step 4: the rule engine.
	eval, facts := s.evaluateRules(cur)

	decision := eval.Decision
	reasonCodes := eval.ReasonCodes

	// Step 5: hold capacity. Only a final HOLD consumes capacity, and it
	// consumes the hour bucket of the event's own ts.
	if decision == domain.DecHold {
		bucket := DhakaHour(cur.TS)
		if s.holdUsed[bucket] >= s.cfg.HoldCapacityPerHour {
			decision = domain.DecApprove
			reasonCodes = []domain.Reason{domain.ReasonHoldCapacityExceeded}
		}
	}

	// Step 6: freeze.
	var actions []Action
	if decision == domain.DecDecline && eval.Freeze {
		s.frozen[accountID] = true
		actions = append(actions, Action{Type: "FREEZE", AccountID: accountID})
	}
	if actions == nil {
		actions = []Action{}
	}

	// Step 7: apply and store.
	switch decision {
	case domain.DecApprove:
		s.debit(cur)
	case domain.DecHold:
		s.reserve(cur)
		bucket := DhakaHour(cur.TS)
		s.holdUsed[bucket]++
	case domain.DecDecline:
		// DECLINE changes nothing.
	}

	resp := &Response{
		Status:       200,
		Decision:     decision,
		ReasonCodes:  reasonCodes,
		MatchedRules: eval.MatchedRules,
		Actions:      actions,
		BalanceAfter: s.accounts[accountID],
		HasBalance:   true,
		Facts:        facts,
		HasFacts:     true,
		Explanation:  s.explain(decision, reasonCodes, eval.MatchedRules, facts),
	}
	return resp
}

// evaluateRules runs the live ruleset and collects the facts it reads.
func (s *Session) evaluateRules(cur *domain.Event) (domain.Evaluation, map[string]domain.Value) {
	if s.rules == nil {
		return domain.Evaluation{
			Decision:     domain.DecApprove,
			ReasonCodes:  []domain.Reason{domain.ReasonNone},
			MatchedRules: []string{},
		}, nil
	}

	resolver := feature.NewResolver(s.history, cur, feature.BuiltinState{
		AvailableBalance: s.accounts[cur.AccountID()],
		ConfirmedFraud:   s.confirmedFraud,
	})

	eval := s.rules.Evaluate(resolver.Lookup)

	// The facts map is the union over all enabled rules of the live ruleset,
	// restricted to features and built-in facts (PS §8.2, no event.* fields).
	facts := map[string]domain.Value{}
	for _, name := range s.rules.FactNames() {
		facts[name] = resolver.Lookup(name)
	}
	return eval, facts
}

// explain builds the human-readable explanation. It is not scored (PS §8.2),
// but it must be faithful to the rules and facts that produced the decision.
func (s *Session) explain(decision domain.Decision, reasons []domain.Reason, matched []string, facts map[string]domain.Value) string {
	var b strings.Builder
	b.WriteString(string(decision))
	if len(matched) > 0 {
		b.WriteString(" by ")
		b.WriteString(strings.Join(matched, ", "))
	}
	if len(reasons) > 0 {
		b.WriteString(" (")
		b.WriteString(joinReasons(reasons))
		b.WriteString(")")
	}
	if len(facts) > 0 {
		b.WriteString("; facts: ")
		b.WriteString(joinFacts(facts))
		b.WriteString(".")
	}
	return b.String()
}

// joinReasons renders the reason codes.
func joinReasons(reasons []domain.Reason) string {
	parts := make([]string, 0, len(reasons))
	for _, r := range reasons {
		parts = append(parts, string(r))
	}
	return strings.Join(parts, ", ")
}

// joinFacts renders the facts map in a stable order.
func joinFacts(facts map[string]domain.Value) string {
	names := make([]string, 0, len(facts))
	for n := range facts {
		names = append(names, n)
	}
	sort.Strings(names)
	parts := make([]string, 0, len(names))
	for _, n := range names {
		parts = append(parts, n+"="+facts[n].String())
	}
	return strings.Join(parts, ", ")
}

// credit adds money to an account (PS §10.1).
//
// Money coming in is always credited, even into a frozen account.
func (s *Session) credit(cur *domain.Event) {
	s.accounts[cur.AccountID()] += cur.Amount()
}

// debit takes money out of an account and, for an INTERNAL transfer, credits
// the receiver (PS §10.1).
func (s *Session) debit(cur *domain.Event) {
	s.accounts[cur.AccountID()] -= cur.Amount()
	if s.isInternalTransfer(cur) {
		cp := cur.CounterpartyAccountID()
		if cp != "" {
			s.accounts[cp] += cur.Amount()
		}
	}
}

// reserve lowers the available balance by the held amount (PS §10.1).
//
// A held INTERNAL transfer does NOT credit the receiver: it does so only if an
// analyst later says LEGIT (PS §10.1, §10.4).
func (s *Session) reserve(cur *domain.Event) {
	s.accounts[cur.AccountID()] -= cur.Amount()
	s.holds[cur.Seq] = &Hold{
		Seq:                 cur.Seq,
		AccountID:           cur.AccountID(),
		Amount:              cur.Amount(),
		CounterpartyAccount: s.internalCounterparty(cur),
		IsInternal:          s.isInternalTransfer(cur),
		TS:                  cur.TS,
	}
}

// internalCounterparty returns the receiving A- account of an INTERNAL
// transfer, or "".
func (s *Session) internalCounterparty(cur *domain.Event) string {
	if !s.isInternalTransfer(cur) {
		return ""
	}
	return cur.CounterpartyAccountID()
}

// isInternalTransfer reports whether the event is an INTERNAL transfer.
func (s *Session) isInternalTransfer(cur *domain.Event) bool {
	if cur.Type != domain.EvTransfer {
		return false
	}
	rail, ok := cur.PathString("event.rail")
	return ok && rail == "INTERNAL"
}
