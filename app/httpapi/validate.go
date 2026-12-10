// Package httpapi is the HTTP boundary of Night Watch: it parses, validates,
// sequences, dispatches, and renders responses for GET /health and POST /decide.
package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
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

type errorResponse struct {
	Error ErrorCode `json:"error"`
}

type apiError struct {
	Status int
	Code   ErrorCode
}

func (e *apiError) Error() string { return string(e.Code) }

func errf(status int, code ErrorCode) *apiError {
	return &apiError{Status: status, Code: code}
}

type envelope struct {
	SessionID  string
	Seq        int64
	Type       string
	TS         string
	ReceivedAt string
}

type decoded struct {
	Env  envelope
	Raw  map[string]json.RawMessage
	Tree any // decoded with json.Decoder.UseNumber() for exact canonical hashing
	Body []byte
}

// decode parses the request body into a JSON object (PS §8.4 MALFORMED_JSON)
// and extracts the generic JSON tree with exact number precision.
func decode(body []byte) (*decoded, *apiError) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(body, &raw); err != nil || raw == nil {
		return nil, errf(http.StatusBadRequest, ErrMalformedJSON)
	}

	var tree any
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber()
	if err := dec.Decode(&tree); err != nil {
		return nil, errf(http.StatusBadRequest, ErrMalformedJSON)
	}

	return &decoded{Raw: raw, Tree: tree, Body: body}, nil
}

// validateEnvelope checks required envelope fields (PS §7.2):
//   - absent or explicit null -> 400 MISSING_FIELD
//   - wrong JSON type, seq <= 0, or non-integer seq -> 400 INVALID_FIELD
func (d *decoded) validateEnvelope() *apiError {
	// session_id (non-empty string)
	sid, apiErr := requireStringField(d.Raw, "session_id")
	if apiErr != nil {
		return apiErr
	}
	if sid == "" {
		return errf(http.StatusBadRequest, ErrInvalidField)
	}
	d.Env.SessionID = sid

	// seq (positive integer)
	seq, apiErr := requireIntField(d.Raw, "seq")
	if apiErr != nil {
		return apiErr
	}
	if seq <= 0 {
		return errf(http.StatusBadRequest, ErrInvalidField)
	}
	d.Env.Seq = seq

	// type (string)
	evType, apiErr := requireStringField(d.Raw, "type")
	if apiErr != nil {
		return apiErr
	}
	if evType == "" {
		return errf(http.StatusBadRequest, ErrInvalidField)
	}
	d.Env.Type = evType

	// ts (string)
	ts, apiErr := requireStringField(d.Raw, "ts")
	if apiErr != nil {
		return apiErr
	}
	d.Env.TS = ts

	// received_at (string)
	recAt, apiErr := requireStringField(d.Raw, "received_at")
	if apiErr != nil {
		return apiErr
	}
	d.Env.ReceivedAt = recAt

	return nil
}

func requireStringField(obj map[string]json.RawMessage, key string) (string, *apiError) {
	raw, ok := obj[key]
	if !ok || isJSONNull(raw) {
		return "", errf(http.StatusBadRequest, ErrMissingField)
	}
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", errf(http.StatusBadRequest, ErrInvalidField)
	}
	return s, nil
}

func requireIntField(obj map[string]json.RawMessage, key string) (int64, *apiError) {
	raw, ok := obj[key]
	if !ok || isJSONNull(raw) {
		return 0, errf(http.StatusBadRequest, ErrMissingField)
	}
	v := domain.FromJSON(raw)
	if v.Kind() != domain.KindInt {
		return 0, errf(http.StatusBadRequest, ErrInvalidField)
	}
	return v.Int(), nil
}

func requireBoolField(obj map[string]json.RawMessage, key string) (bool, *apiError) {
	raw, ok := obj[key]
	if !ok || isJSONNull(raw) {
		return false, errf(http.StatusBadRequest, ErrMissingField)
	}
	var b bool
	if err := json.Unmarshal(raw, &b); err != nil {
		return false, errf(http.StatusBadRequest, ErrInvalidField)
	}
	return b, nil
}

func requireObjectField(obj map[string]json.RawMessage, key string) (map[string]json.RawMessage, *apiError) {
	raw, ok := obj[key]
	if !ok || isJSONNull(raw) {
		return nil, errf(http.StatusBadRequest, ErrMissingField)
	}
	var sub map[string]json.RawMessage
	if err := json.Unmarshal(raw, &sub); err != nil || sub == nil {
		return nil, errf(http.StatusBadRequest, ErrInvalidField)
	}
	return sub, nil
}

// parseTS parses an RFC3339 timestamp (PS §7.2: YYYY-MM-DDTHH:MM:SS+06:00).
func parseTS(s string) (time.Time, *apiError) {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return time.Time{}, errf(http.StatusBadRequest, ErrInvalidField)
	}
	return t, nil
}

func knownType(t string) bool {
	for _, x := range domain.AllEventTypes {
		if string(x) == t {
			return true
		}
	}
	return false
}

// requiredFields lists the top-level fields required per event type (PS §7.3).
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

// checkRequired verifies every required top-level field (and required nested
// keys of customer/counterparty/beneficiary/merchant) is present and non-null.
func checkRequired(d *decoded, t domain.EventType) *apiError {
	for _, f := range requiredFields[t] {
		raw, ok := d.Raw[f]
		if !ok || isJSONNull(raw) {
			return errf(http.StatusBadRequest, ErrMissingField)
		}
	}

	// Validate nested object required keys.
	if hasField(requiredFields[t], "customer") {
		cust, apiErr := requireObjectField(d.Raw, "customer")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"id", "segment", "age_band", "account_age_days", "last_active_days", "avg_monthly_out", "home_geo"} {
			if raw, ok := cust[k]; !ok || isJSONNull(raw) {
				return errf(http.StatusBadRequest, ErrMissingField)
			}
		}
	}

	if t == domain.EvTransfer {
		cp, apiErr := requireObjectField(d.Raw, "counterparty")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"account_id", "bank", "name"} {
			if raw, ok := cp[k]; !ok || isJSONNull(raw) {
				return errf(http.StatusBadRequest, ErrMissingField)
			}
		}
		// PS §7.6: counterparty.first_seen key itself is required (value may be null).
		if _, ok := cp["first_seen"]; !ok {
			return errf(http.StatusBadRequest, ErrMissingField)
		}
	}

	if t == domain.EvBeneficiaryAdd {
		ben, apiErr := requireObjectField(d.Raw, "beneficiary")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"account_id", "bank", "name"} {
			if raw, ok := ben[k]; !ok || isJSONNull(raw) {
				return errf(http.StatusBadRequest, ErrMissingField)
			}
		}
	}

	if t == domain.EvCardTxn {
		mer, apiErr := requireObjectField(d.Raw, "merchant")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"id", "category", "country"} {
			if raw, ok := mer[k]; !ok || isJSONNull(raw) {
				return errf(http.StatusBadRequest, ErrMissingField)
			}
		}
	}

	return nil
}

func hasField(fields []string, target string) bool {
	for _, f := range fields {
		if f == target {
			return true
		}
	}
	return false
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// checkValues validates data types, enums, and value bounds (PS §7.4–7.6, §8.4).
func checkValues(d *decoded, t domain.EventType, ev *domain.Event) *apiError {
	// Money events: positive whole-Taka amount + string account_id.
	switch t {
	case domain.EvTransfer, domain.EvMFSCashout, domain.EvBillPay, domain.EvCardTxn,
		domain.EvSalaryCredit, domain.EvRemittanceIn:
		if _, apiErr := requireStringField(d.Raw, "account_id"); apiErr != nil {
			return apiErr
		}
		amt, apiErr := requireIntField(d.Raw, "amount")
		if apiErr != nil {
			return apiErr
		}
		if amt <= 0 {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	// Optional memo on TRANSFER and MFS_CASHOUT: may be absent or null, else string.
	if t == domain.EvTransfer || t == domain.EvMFSCashout {
		if rawMemo, ok := d.Raw["memo"]; ok && !isJSONNull(rawMemo) {
			var s string
			if err := json.Unmarshal(rawMemo, &s); err != nil {
				return errf(http.StatusBadRequest, ErrInvalidField)
			}
		}
	}

	// Customer block value types & enums.
	if hasField(requiredFields[t], "customer") {
		cust, apiErr := requireObjectField(d.Raw, "customer")
		if apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireStringField(cust, "id"); apiErr != nil {
			return apiErr
		}
		seg, apiErr := requireStringField(cust, "segment")
		if apiErr != nil {
			return apiErr
		}
		switch seg {
		case "STUDENT", "SALARIED", "BUSINESS", "ELDERLY", "EXPAT_FAMILY", "GENERAL":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		band, apiErr := requireStringField(cust, "age_band")
		if apiErr != nil {
			return apiErr
		}
		switch band {
		case "18-25", "26-35", "36-45", "46-59", "60+":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if v, apiErr := requireIntField(cust, "account_age_days"); apiErr != nil || v < 0 {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if v, apiErr := requireIntField(cust, "last_active_days"); apiErr != nil || v < 0 {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if v, apiErr := requireIntField(cust, "avg_monthly_out"); apiErr != nil || v < 0 {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if _, apiErr := requireStringField(cust, "home_geo"); apiErr != nil {
			return apiErr
		}
	}

	switch t {
	case domain.EvTransfer:
		rail, apiErr := requireStringField(d.Raw, "rail")
		if apiErr != nil {
			return apiErr
		}
		switch rail {
		case "NPSB", "BEFTN", "RTGS", "INTERNAL":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		if _, apiErr := requireStringField(d.Raw, "device_id"); apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireStringField(d.Raw, "geo"); apiErr != nil {
			return apiErr
		}
		cp, apiErr := requireObjectField(d.Raw, "counterparty")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"account_id", "bank", "name"} {
			if _, apiErr := requireStringField(cp, k); apiErr != nil {
				return apiErr
			}
		}
		if rawFS := cp["first_seen"]; !isJSONNull(rawFS) {
			var fs string
			if err := json.Unmarshal(rawFS, &fs); err != nil {
				return errf(http.StatusBadRequest, ErrInvalidField)
			}
			if _, err := time.Parse("2006-01-02", fs); err != nil {
				return errf(http.StatusBadRequest, ErrInvalidField)
			}
		}

	case domain.EvMFSCashout:
		if _, apiErr := requireStringField(d.Raw, "agent_id"); apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireStringField(d.Raw, "geo"); apiErr != nil {
			return apiErr
		}

	case domain.EvCardTxn:
		if _, apiErr := requireStringField(d.Raw, "card_id"); apiErr != nil {
			return apiErr
		}
		mode, apiErr := requireStringField(d.Raw, "entry_mode")
		if apiErr != nil {
			return apiErr
		}
		switch mode {
		case "ONLINE", "POS":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		mer, apiErr := requireObjectField(d.Raw, "merchant")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"id", "category", "country"} {
			if _, apiErr := requireStringField(mer, k); apiErr != nil {
				return apiErr
			}
		}

	case domain.EvBillPay:
		if _, apiErr := requireStringField(d.Raw, "biller_category"); apiErr != nil {
			return apiErr
		}

	case domain.EvSalaryCredit:
		if _, apiErr := requireStringField(d.Raw, "source"); apiErr != nil {
			return apiErr
		}

	case domain.EvRemittanceIn:
		if _, apiErr := requireStringField(d.Raw, "source_country"); apiErr != nil {
			return apiErr
		}

	case domain.EvLogin:
		if _, apiErr := requireStringField(d.Raw, "device_id"); apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireStringField(d.Raw, "geo"); apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireBoolField(d.Raw, "success"); apiErr != nil {
			return apiErr
		}

	case domain.EvDeviceChange:
		if _, apiErr := requireStringField(d.Raw, "old_device_id"); apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireStringField(d.Raw, "new_device_id"); apiErr != nil {
			return apiErr
		}

	case domain.EvPasswordReset:
		if _, apiErr := requireStringField(d.Raw, "device_id"); apiErr != nil {
			return apiErr
		}
		if _, apiErr := requireStringField(d.Raw, "method"); apiErr != nil {
			return apiErr
		}

	case domain.EvBeneficiaryAdd:
		ben, apiErr := requireObjectField(d.Raw, "beneficiary")
		if apiErr != nil {
			return apiErr
		}
		for _, k := range []string{"account_id", "bank", "name"} {
			if _, apiErr := requireStringField(ben, k); apiErr != nil {
				return apiErr
			}
		}

	case domain.EvAnalystVerdict:
		v, apiErr := requireStringField(d.Raw, "verdict")
		if apiErr != nil {
			return apiErr
		}
		switch v {
		case "FRAUD", "LEGIT":
		default:
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
		refSeq, apiErr := requireIntField(d.Raw, "ref_seq")
		if apiErr != nil || refSeq <= 0 {
			return errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	return nil
}

func errText(e *apiError) string {
	return fmt.Sprintf("%d %s", e.Status, e.Code)
}
