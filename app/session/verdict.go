package session

import (
	"fmt"

	"nightwatch/domain"
)

// ApplyVerdict handles an ANALYST_VERDICT (PS §10.4).
//
// A verdict names an earlier event by ref_seq. It has a money effect only if
// the stored decision for that event was HOLD and the hold is still open:
//   - FRAUD releases the reserved amount back to the sender;
//   - LEGIT turns the reservation into a final debit and, on an INTERNAL
//     transfer, credits the receiving account.
//
// In every other case the verdict has no money effect.
//
// A FRAUD verdict on a TRANSFER also marks its payee as a fraudster, whatever
// we decided about that transfer.
//
// The caller must hold the session lock.
func (s *Session) ApplyVerdict(cur *domain.Event) *Response {
	refSeq, ok := cur.PathInt("event.ref_seq")
	if !ok {
		return ack()
	}
	verdict, ok := cur.PathString("event.verdict")
	if !ok {
		return ack()
	}

	hadStored := s.Response(refSeq) != nil
	hold := s.holds[refSeq]

	// The money effect applies only to a still-open HOLD.
	if hadStored && hold != nil {
		switch verdict {
		case "FRAUD":
			// Release the reservation: give the money back to the sender.
			s.accounts[hold.AccountID] += hold.Amount
			delete(s.holds, refSeq)
		case "LEGIT":
			// The reservation becomes a final debit. The balance was already
			// reduced at HOLD time, so nothing further moves for a non-INTERNAL
			// transfer. On an INTERNAL transfer the receiver is credited now.
			if hold.IsInternal && hold.CounterpartyAccount != "" {
				s.accounts[hold.CounterpartyAccount] += hold.Amount
			}
			delete(s.holds, refSeq)
		}
	}

	// A FRAUD verdict on a TRANSFER marks the payee as a fraudster, whatever
	// we decided about that transfer.
	if verdict == "FRAUD" {
		if ev := s.eventBySeq(refSeq); ev != nil && ev.Type == domain.EvTransfer {
			if cp := ev.CounterpartyAccountID(); cp != "" {
				s.confirmedFraud[cp] = true
			}
		}
	}

	explanation := fmt.Sprintf("ACK: analyst verdict %s on seq %d applied.", verdict, refSeq)
	if !hadStored {
		explanation = fmt.Sprintf("ACK: analyst verdict %s on seq %d; that event was never processed, so it has no money effect.",
			verdict, refSeq)
	} else if hold == nil {
		explanation = fmt.Sprintf("ACK: analyst verdict %s on seq %d; that event was not an open HOLD, so it has no money effect.",
			verdict, refSeq)
	}

	return &Response{
		Status:       200,
		Decision:     domain.DecAck,
		ReasonCodes:  []domain.Reason{domain.ReasonNone},
		MatchedRules: []string{},
		Actions:      []Action{},
		Explanation:  explanation,
	}
}

// eventBySeq returns the processed event with the given seq, if any.
func (s *Session) eventBySeq(seq int64) *domain.Event {
	for _, e := range s.history {
		if e.Seq == seq {
			return e
		}
	}
	return nil
}

// OpenHoldCount returns how many holds are still open.
func (s *Session) OpenHoldCount() int { return len(s.holds) }
