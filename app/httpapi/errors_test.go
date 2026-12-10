package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"nightwatch/rules"
)

// newTestServer starts a server with a deterministic compiler.
func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := NewServer(rules.NewCompiler(rules.Config{Mode: rules.ModeDeterministic}))
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return ts
}

// postRaw sends a raw body and returns the status and the parsed error code.
func postRaw(t *testing.T, base, body string) (int, string) {
	t.Helper()
	status, raw := postBytes(t, base, []byte(body))
	var out struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &out)
	return status, out.Error
}

// postBytes sends a raw body and returns the status and the raw response.
func postBytes(t *testing.T, base string, body []byte) (int, []byte) {
	t.Helper()
	resp, err := http.Post(base+"/decide", "application/json", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		t.Fatalf("read body: %v", err)
	}
	return resp.StatusCode, buf.Bytes()
}

// postBytesSafe is postBytes for use from a goroutine.
//
// testing.T.Fatal must be called from the test's own goroutine, so a failure
// here is returned as an error instead of ending the test where it happened.
func postBytesSafe(base string, body []byte) (int, []byte, error) {
	resp, err := http.Post(base+"/decide", "application/json", bytes.NewReader(body))
	if err != nil {
		return 0, nil, fmt.Errorf("post: %w", err)
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return 0, nil, fmt.Errorf("read body: %w", err)
	}
	return resp.StatusCode, buf.Bytes(), nil
}

// TestErrorPrecedence walks the order of Appendix A.6 on a fresh night.
//
// A.6: body parses -> envelope fields present -> type known -> session_id
// known -> type-specific fields present -> field values valid -> account
// known.
func TestErrorPrecedence(t *testing.T) {
	ts := newTestServer(t)

	// A night we know about, so the session checks pass.
	start := `{"session_id":"S-E","seq":1,"type":"SESSION_START","ts":"2026-12-10T22:00:00+06:00","received_at":"2026-12-10T22:00:00+06:00",
	  "config":{"night_start":"2026-12-10T22:00:00+06:00","night_end":"2026-12-11T04:00:00+06:00","hold_capacity_per_hour":5,"gap_timeout_ms":1500,
	    "accounts":[{"account_id":"A-1","customer_id":"C-1","balance":100000}],
	    "rules":{"version":"R-1","default":{"decision":"APPROVE","reason":"NONE"},"rules":[]}}}`
	if code, body := postRaw(t, ts.URL, start); code != 200 {
		t.Fatalf("SESSION_START failed: %d %s", code, body)
	}

	const validCustomer = `{"id":"C-1","segment":"SALARIED","age_band":"26-35","account_age_days":365,"last_active_days":1,"avg_monthly_out":20000,"home_geo":"Dhaka"}`
	cases := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{
			name:   "body is not JSON",
			body:   `{"session_id":`,
			status: 400,
			code:   "MALFORMED_JSON",
		},
		{
			name:   "body is a JSON array, not an object",
			body:   `[{"session_id":"S-E"}]`,
			status: 400,
			code:   "MALFORMED_JSON",
		},
		{
			name:   "session_id absent",
			body:   `{"seq":2,"type":"LOGIN","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00"}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "seq absent",
			body:   `{"session_id":"S-E","type":"LOGIN","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00"}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "type absent",
			body:   `{"session_id":"S-E","seq":2,"ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00"}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "ts absent",
			body:   `{"session_id":"S-E","seq":2,"type":"LOGIN","received_at":"2026-12-10T22:01:00+06:00"}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "received_at absent",
			body:   `{"session_id":"S-E","seq":2,"type":"LOGIN","ts":"2026-12-10T22:01:00+06:00"}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "type is unknown",
			body:   `{"session_id":"S-E","seq":2,"type":"TELEPORT","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00"}`,
			status: 400,
			code:   "UNKNOWN_TYPE",
		},
		{
			name:   "session has had no SESSION_START",
			body:   `{"session_id":"S-NEVER","seq":2,"type":"LOGIN","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"device_id":"D-1","geo":"Dhaka","success":true}`,
			status: 400,
			code:   "UNKNOWN_SESSION",
		},
		{
			name:   "type-specific field absent",
			body:   `{"session_id":"S-E","seq":2,"type":"LOGIN","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"device_id":"D-1","geo":"Dhaka"}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "type-specific field is null",
			body:   `{"session_id":"S-E","seq":2,"type":"LOGIN","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"device_id":"D-1","geo":"Dhaka","success":null}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "counterparty.first_seen key absent",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-1","amount":5000,"rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N"}}`,
			status: 400,
			code:   "MISSING_FIELD",
		},
		{
			name:   "seq is a string (INVALID_FIELD not MALFORMED_JSON)",
			body:   `{"session_id":"S-E","seq":"two","type":"LOGIN","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"device_id":"D-1","geo":"Dhaka","success":true}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "amount is not an integer",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-1","amount":"5000","rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "amount is zero",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-1","amount":0,"rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "amount is negative",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-1","amount":-100,"rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "rail is unknown",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-1","amount":5000,"rail":"CARRIER_PIGEON","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "timestamp is malformed",
			body:   `{"session_id":"S-E","seq":2,"type":"LOGIN","ts":"10/12/2026 22:01","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"device_id":"D-1","geo":"Dhaka","success":true}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "verdict is not FRAUD or LEGIT",
			body:   `{"session_id":"S-E","seq":2,"type":"ANALYST_VERDICT","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","ref_seq":1,"verdict":"MAYBE"}`,
			status: 400,
			code:   "INVALID_FIELD",
		},
		{
			name:   "account is not one of the night's accounts",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-999","amount":5000,"rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`,
			status: 400,
			code:   "UNKNOWN_ACCOUNT",
		},
		{
			name:   "INTERNAL transfer to an account outside the night",
			body:   `{"session_id":"S-E","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCustomer + `,"account_id":"A-1","amount":5000,"rail":"INTERNAL","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"A-999","bank":"Byte City Bank","name":"N","first_seen":null}}`,
			status: 400,
			code:   "UNKNOWN_ACCOUNT",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			status, code := postRaw(t, ts.URL, tc.body)
			if status != tc.status || code != tc.code {
				t.Fatalf("got %d %s, want %d %s", status, code, tc.status, tc.code)
			}
		})
	}
}

// TestInvalidEventChangesNoState checks that a rejected event leaves no trace.
//
// PS §8.4: "An invalid event (400) changes no state, is not stored, and does
// not take its seq's turn: the grader later sends a valid event with that seq,
// or never does."
func TestInvalidEventChangesNoState(t *testing.T) {
	ts := newTestServer(t)

	start := `{"session_id":"S-E2","seq":1,"type":"SESSION_START","ts":"2026-12-10T22:00:00+06:00","received_at":"2026-12-10T22:00:00+06:00",
	  "config":{"night_start":"2026-12-10T22:00:00+06:00","night_end":"2026-12-11T04:00:00+06:00","hold_capacity_per_hour":5,"gap_timeout_ms":1500,
	    "accounts":[{"account_id":"A-1","customer_id":"C-1","balance":100000}],
	    "rules":{"version":"R-1","default":{"decision":"APPROVE","reason":"NONE"},"rules":[]}}}`
	if code, body := postRaw(t, ts.URL, start); code != 200 {
		t.Fatalf("SESSION_START failed: %d %s", code, body)
	}

	const validCust = `{"id":"C-1","segment":"SALARIED","age_band":"26-35","account_age_days":365,"last_active_days":1,"avg_monthly_out":20000,"home_geo":"Dhaka"}`
	// An invalid event at seq 2.
	bad := `{"session_id":"S-E2","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCust + `,"account_id":"A-1","amount":0,"rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`
	if status, code := postRaw(t, ts.URL, bad); status != 400 || code != "INVALID_FIELD" {
		t.Fatalf("got %d %s, want 400 INVALID_FIELD", status, code)
	}

	// Now send a VALID event with the same seq 2. It must be accepted, which
	// proves the invalid event did not take seq 2's turn.
	good := `{"session_id":"S-E2","seq":2,"type":"TRANSFER","ts":"2026-12-10T22:01:00+06:00","received_at":"2026-12-10T22:01:00+06:00","customer":` + validCust + `,"account_id":"A-1","amount":5000,"rail":"NPSB","device_id":"D-1","geo":"Dhaka","counterparty":{"account_id":"X-1","bank":"EBL","name":"N","first_seen":null}}`
	status, body := postRaw(t, ts.URL, good)
	if status != 200 {
		t.Fatalf("valid event at the rejected seq got %d %s, want 200", status, body)
	}
}

// postRawBytes sends a raw body and returns the status and the parsed error
// code.
func postRawBytes(t *testing.T, base string, body []byte) (int, string) {
	t.Helper()
	status, raw := postBytes(t, base, body)
	var out struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(raw, &out)
	return status, out.Error
}
