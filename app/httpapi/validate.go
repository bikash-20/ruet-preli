// Package httpapi is the HTTP boundary of the service: it parses, validates,
// orders, dispatches and answers.
//
// The two routes are fixed by PS §5: GET /health and POST /decide.
package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	"nightwatch/domain"
)

// ErrorCode is a PS §8.4 error code.
type ErrorCode string

const (
	ErrMalformedJSON   ErrorCode = "MALFORMED_JSON"
	ErrMissingField    ErrorCode = "MISSING_FIELD"
	ErrInvalidField    ErrorCode = "INVALID_FIELD"
	ErrUnknownType     ErrorCode = "UNKNOWN_TYPE"
	ErrUnknownSession  ErrorCode = "UNKNOWN_SESSION"
	ErrUnknownAccount  ErrorCode = "UNKNOWN_ACCOUNT"
	ErrPayloadMismatch ErrorCode = "PAYLOAD_MISMATCH"
	ErrStaleSeq        ErrorCode = "STALE_SEQ"
	ErrCompilationFail ErrorCode = "COMPILATION_FAILED"
)

// errorResponse is the body of every error reply (PS §8.4).
type errorResponse struct {
	Error ErrorCode `json:"error"`
}

// apiError is an error carrying the HTTP status and the code.
type apiError struct {
	Status int
	Code   ErrorCode
}

func (e *apiError) Error() string { return string(e.Code) }

// errf builds an apiError.
func errf(status int, code ErrorCode) *apiError {
	return &apiError{Status: status, Code: code}
}

// envelope is the part of every event (PS §7.2).
type envelope struct {
	SessionID  string `json:"session_id"`
	Seq        *int64 `json:"seq"`
	Type       string `json:"type"`
	TS         string `json:"ts"`
	ReceivedAt string `json:"received_at"`
}

// decoded is a parsed request: the envelope plus the raw tree.
type decoded struct {
	Env envelope
	Raw map[string]json.RawMessage
	// Tree is the decoded body as a generic JSON value, for the payload
	// fingerprint.
	Tree any
	// Body is the original bytes.
	Body []byte
}

// decode parses the request body into the envelope and the raw tree.
//
// PS §8.4: a body that is not valid JSON, or not a JSON object, is
// MALFORMED_JSON.
func decode(body []byte) (*decoded, *apiError) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, errf(http.StatusBadRequest, ErrMalformedJSON)
	}
	if raw == nil {
		return nil, errf(http.StatusBadRequest, ErrMalformedJSON)
	}
	var env envelope
	if err := json.Unmarshal(body, &env); err != nil {
		return nil, errf(http.StatusBadRequest, ErrMalformedJSON)
	}
	var tree any
	if err := json.Unmarshal(body, &tree); err != nil {
		return nil, errf(http.StatusBadRequest, ErrMalformedJSON)
	}
	return &decoded{Env: env, Raw: raw, Tree: tree, Body: body}, nil
}

// validateEnvelope checks the envelope fields (PS §7.2).
//
// A.6 order: body parses -> envelope fields present -> type known.
func (d *decoded) validateEnvelope() *apiError {
	if d.Env.SessionID == "" {
		return errf(http.StatusBadRequest, ErrMissingField)
	}
	if d.Env.Seq == nil {
		return errf(http.StatusBadRequest, ErrMissingField)
	}
	if d.Env.Type == "" {
		return errf(http.StatusBadRequest, ErrMissingField)
	}
	if d.Env.TS == "" {
		return errf(http.StatusBadRequest, ErrMissingField)
	}
	if d.Env.ReceivedAt == "" {
		return errf(http.StatusBadRequest, ErrMissingField)
	}
	return nil
}

// parseTS parses a Bangladesh-time timestamp (PS §7.2).
//
// Timestamps arrive as YYYY-MM-DDTHH:MM:SS+06:00: whole seconds, always with
// the +06:00 offset. A malformed timestamp is INVALID_FIELD.
func parseTS(s string) (time.Time, *apiError) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, errf(http.StatusBadRequest, ErrInvalidField)
	}
	return t, nil
}

// knownType reports whether the type is one of the fifteen event types.
func knownType(t string) bool {
	for _, x := range domain.AllEventTypes {
		if string(x) == t {
			return true
		}
	}
	return false
}

// requiredFields lists the fields each event type must carry (PS §7.3).
//
// "Every listed field is required, except memo, which may be absent or null."
var requiredFields = map[domain.EventType][]string{
	domain.EvAnalystVerdict: {"ref_seq", "verdict"},
	domain.EvBeneficiaryAdd: {"customer", "beneficiary"},
	domain.EvBillPay:        {"customer", "account_id", "amount", "biller_category"},
	domain.EvCardTxn:        {"customer", "account_id", "amount", "card_id", "merchant", "entry_mode"},
	domain.EvDeviceChange:   {"customer", "old_device_id", "new_device_id"},
	domain.EvLogin:          {"customer", "device_id", "geo", "success"},
	domain.EvMFSCashout:     {"customer", "account_id", "amount", "agent_id", "geo"},
	domain.EvPasswordReset:  {"customer", "device_id", "method"},
	domain.EvRemittanceIn:   {"customer", "account_id", "amount", "source_country"},
	domain.EvSalaryCredit:   {"customer", "account_id", "amount", "source"},
	domain.EvSimSwap:        {"customer"},
	domain.EvTransfer:       {"customer", "account_id", "amount", "rail", "device_id", "geo", "counterparty"},
	domain.EvSessionEnd:     {},
	domain.EvSessionStart:   {"config"},
	domain.EvRulesUpdate:    {"rules"},
}

// checkRequired verifies that every required field of the type is present and
// not null (PS §8.4: MISSING_FIELD when "absent, or present with the value
// null").
func checkRequired(d *decoded, t domain.EventType) *apiError {
	for _, f := range requiredFields[t] {
		raw, ok := d.Raw[f]
		if !ok {
			return errf(http.StatusBadRequest, ErrMissingField)
		}
		if isJSONNull(raw) {
			return errf(http.StatusBadRequest, ErrMissingField)
		}
	}
	return nil
}

// isJSONNull reports whether a raw JSON value is null.
func isJSONNull(raw json.RawMessage) bool {
	trimmed := string(raw)
	for len(trimmed) > 0 && (trimmed[0] == ' ' || trimmed[0] == '\n' || trimmed[0] == '\t' || trimmed[0] == '\r') {
		trimmed = trimmed[1:]
	}
	return trimmed == "null"
}

// checkValues validates the field values of an event (PS §8.4 INVALID_FIELD).
//
// A.6 order: field values valid comes after type-specific fields are present.
func checkValues(d *decoded, t domain.EventType, ev *domain.Event) *apiError {
	switch t {
	case domain.EvTransfer, domain.EvMFSCashout, domain.EvBillPay, domain.EvCardTxn,
		domain.EvSalaryCredit, domain.EvRemittanceIn:
		amt, ok := ev.PathInt("event.amount")
		if !ok {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if amt <= 0 {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	if t == domain.EvTransfer {
		rail, ok := ev.PathString("event.rail")
		if !ok {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		switch rail {
		case "NPSB", "BEFTN", "RTGS", "INTERNAL":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	if t == domain.EvCardTxn {
		mode, ok := ev.PathString("event.entry_mode")
		if !ok {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		switch mode {
		case "ONLINE", "POS":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	if t == domain.EvAnalystVerdict {
		v, ok := ev.PathString("event.verdict")
		if !ok {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		switch v {
		case "FRAUD", "LEGIT":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if _, ok := ev.PathInt("event.ref_seq"); !ok {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	// customer.segment and customer.age_band are enums (PS §7.5).
	if seg, ok := ev.PathString("event.customer.segment"); ok {
		switch seg {
		case "STUDENT", "SALARIED", "BUSINESS", "ELDERLY", "EXPAT_FAMILY", "GENERAL":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}
	if band, ok := ev.PathString("event.customer.age_band"); ok {
		switch band {
		case "18-25", "26-35", "36-45", "46-59", "60+":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	return nil
}

// errText renders an apiError for logs.
func errText(e *apiError) string {
	return fmt.Sprintf("%d %s", e.Status, e.Code)
}
