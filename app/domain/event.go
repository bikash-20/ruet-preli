package domain

import (
	"encoding/json"
	"strings"
	"time"
)

// EventType is one of the fifteen event types of PS §7.3.
type EventType string

const (
	EvSessionStart   EventType = "SESSION_START"
	EvSessionEnd     EventType = "SESSION_END"
	EvRulesUpdate    EventType = "RULES_UPDATE"
	EvLogin          EventType = "LOGIN"
	EvSimSwap        EventType = "SIM_SWAP"
	EvDeviceChange   EventType = "DEVICE_CHANGE"
	EvPasswordReset  EventType = "PASSWORD_RESET"
	EvBeneficiaryAdd EventType = "BENEFICIARY_ADD"
	EvAnalystVerdict EventType = "ANALYST_VERDICT"
	EvTransfer       EventType = "TRANSFER"
	EvMFSCashout     EventType = "MFS_CASHOUT"
	EvCardTxn        EventType = "CARD_TXN"
	EvBillPay        EventType = "BILL_PAY"
	EvSalaryCredit   EventType = "SALARY_CREDIT"
	EvRemittanceIn   EventType = "REMITTANCE_IN"
)

// AllEventTypes lists every valid type, for the UNKNOWN_TYPE check.
var AllEventTypes = []EventType{
	EvSessionStart, EvSessionEnd, EvRulesUpdate,
	EvLogin, EvSimSwap, EvDeviceChange, EvPasswordReset, EvBeneficiaryAdd,
	EvAnalystVerdict,
	EvTransfer, EvMFSCashout, EvCardTxn, EvBillPay,
	EvSalaryCredit, EvRemittanceIn,
}

// MoneyClass categorises an event for the pipeline (PS §10.1).
type MoneyClass uint8

const (
	// ClassNonMoney: no money moves. These skip the whole pipeline and get
	// the plain ACK.
	ClassNonMoney MoneyClass = iota
	// ClassMoneyIn: money comes in. Always credited, always APPROVE.
	ClassMoneyIn
	// ClassMoneyOut: money leaves the account. The full pipeline applies.
	ClassMoneyOut
)

// ClassOf returns the money class of an event type.
func ClassOf(t EventType) MoneyClass {
	switch t {
	case EvSalaryCredit, EvRemittanceIn:
		return ClassMoneyIn
	case EvTransfer, EvMFSCashout, EvCardTxn, EvBillPay:
		return ClassMoneyOut
	default:
		return ClassNonMoney
	}
}

// IsMoneyEvent reports whether the event touches money at all.
func (t EventType) IsMoneyEvent() bool { return ClassOf(t) != ClassNonMoney }

// Dhaka is the timezone every timestamp and every hour bucket is expressed in.
// PS §7.2 fixes timestamps at +06:00 and PS §10.3 buckets holds by "the Dhaka
// clock".
var Dhaka = time.FixedZone("Asia/Dhaka", 6*60*60)

// Event is a decoded incoming event. It keeps the raw JSON alongside the
// parsed fields, because:
//   - the payload hash for PAYLOAD_MISMATCH is taken over the raw bytes;
//   - event.<path> facts resolve against arbitrary dotted paths, so the raw
//     tree is the natural source.
type Event struct {
	SessionID string
	Seq       int64
	Type      EventType
	TS        time.Time
	Received  time.Time

	// Raw is the original JSON object as received.
	Raw map[string]json.RawMessage
	// Body is the original bytes, for payload hashing.
	Body []byte
}

// Class returns the money class of the event.
func (e *Event) Class() MoneyClass { return ClassOf(e.Type) }

// Path resolves an event field by dotted path, e.g. "event.customer.segment".
//
// RL §1.5: "A path that is absent in this event, or whose value is null, is
// missing. An empty string "" is present. An array that cannot be addressed
// is missing."
//
// The prefix "event." is stripped; anything else is not an event field.
func (e *Event) Path(path string) Value {
	if !strings.HasPrefix(path, "event.") {
		return Missing()
	}
	rest := strings.TrimPrefix(path, "event.")
	if rest == "" {
		return Missing()
	}
	return lookupPath(e.Raw, strings.Split(rest, "."))
}

// lookupPath walks a dotted path through a decoded JSON tree.
func lookupPath(root map[string]json.RawMessage, parts []string) Value {
	cur := root
	for i, p := range parts {
		raw, ok := cur[p]
		if !ok {
			return Missing()
		}
		if i == len(parts)-1 {
			return FromJSON(raw)
		}
		// Need to descend into an object.
		var next map[string]json.RawMessage
		if err := json.Unmarshal(raw, &next); err != nil {
			// Not an object: the path cannot be addressed.
			return Missing()
		}
		cur = next
	}
	return Missing()
}

// PathString reads a string field of the event, returning "" and false when
// the field is absent, null, or not a string.
func (e *Event) PathString(path string) (string, bool) {
	v := e.Path(path)
	if v.kind != KindString {
		return "", false
	}
	return v.s, true
}

// PathInt reads an integer field of the event.
func (e *Event) PathInt(path string) (int64, bool) {
	v := e.Path(path)
	if v.kind != KindInt {
		return 0, false
	}
	return v.i, true
}

// PathBool reads a boolean field of the event.
func (e *Event) PathBool(path string) (bool, bool) {
	v := e.Path(path)
	if v.kind != KindBool {
		return false, false
	}
	return v.b, true
}

// HasPath reports whether a dotted path is present and non-null.
func (e *Event) HasPath(path string) bool {
	v := e.Path(path)
	return v.kind != KindMissing && v.kind != KindNull
}

// AccountID returns the event's account, or "" when it has none.
func (e *Event) AccountID() string {
	s, _ := e.PathString("event.account_id")
	return s
}

// Amount returns the event's amount, or 0 when it has none.
func (e *Event) Amount() int64 {
	i, _ := e.PathInt("event.amount")
	return i
}

// CounterpartyAccountID returns the payee's account, or "" when the event has
// no counterparty.
func (e *Event) CounterpartyAccountID() string {
	s, _ := e.PathString("event.counterparty.account_id")
	return s
}

// FieldString reads a top-level string field of the raw event.
func (e *Event) FieldString(name string) (string, bool) {
	raw, ok := e.Raw[name]
	if !ok {
		return "", false
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", false
	}
	return s, true
}

// FieldInt reads a top-level integer field of the raw event.
func (e *Event) FieldInt(name string) (int64, bool) {
	raw, ok := e.Raw[name]
	if !ok {
		return 0, false
	}
	var i int64
	if err := json.Unmarshal(raw, &i); err != nil {
		return 0, false
	}
	return i, true
}

// FieldBool reads a top-level boolean field of the raw event.
func (e *Event) FieldBool(name string) (bool, bool) {
	raw, ok := e.Raw[name]
	if !ok {
		return false, false
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, false
	}
	return b, true
}
