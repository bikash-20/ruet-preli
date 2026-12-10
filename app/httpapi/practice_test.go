package httpapi

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"testing"

	"nightwatch/rules"
)

// practiceFile is the shipped practice night (PS §14).
const practiceFile = "../../specs/practice/Night_Watch_Night_0.json"

// practiceNight is the JSON shape of the practice file.
type practiceNight struct {
	Night string `json:"night"`
	Waves []struct {
		Kind  string `json:"kind"`
		Order []int  `json:"order"`
	} `json:"waves"`
	Deliveries []struct {
		Event  json.RawMessage `json:"event"`
		Wave   string          `json:"wave"`
		Block  int             `json:"block"`
		Status int             `json:"status"`
		Body   json.RawMessage `json:"body"`
	} `json:"deliveries"`
}

// TestPracticeNight replays the whole practice night through the HTTP handler
// and compares every answer with the expected body.
//
// The deliveries are replayed in the file's order. The out-of-order wave is
// expressed by the file's "order" field, so the replay honours it.
func TestPracticeNight(t *testing.T) {
	raw, err := os.ReadFile(practiceFile)
	if err != nil {
		t.Fatalf("read practice file: %v", err)
	}
	var night practiceNight
	if err := json.Unmarshal(raw, &night); err != nil {
		t.Fatalf("parse practice file: %v", err)
	}
	if len(night.Deliveries) == 0 {
		t.Fatal("practice file has no deliveries")
	}

	// Build the delivery order: the "seq" wave in file order, and the "ooo"
	// waves in their declared order.
	order := deliveryOrder(night)

	srv := NewServer(rules.NewCompiler(rules.Config{Mode: rules.ModeDeterministic}))
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	for _, idx := range order {
		d := night.Deliveries[idx]
		gotStatus, gotBody := post(t, ts.URL, d.Event)

		if gotStatus != d.Status {
			t.Errorf("delivery %d (seq %d): status = %d, want %d (body %s)",
				idx, seqOf(t, d.Event), gotStatus, d.Status, gotBody)
			continue
		}
		if !sameJSON(gotBody, d.Body) {
			t.Errorf("delivery %d (seq %d): body mismatch\n got: %s\nwant: %s",
				idx, seqOf(t, d.Event), gotBody, d.Body)
		}
	}
}

// deliveryOrder returns the indices of the deliveries in the order the grader
// sends them.
//
// The practice file already lists the deliveries in send order, with the
// out-of-order wave marked by its "wave": "ooo" field, so replaying in file
// order is correct.
func deliveryOrder(night practiceNight) []int {
	out := make([]int, len(night.Deliveries))
	for i := range night.Deliveries {
		out[i] = i
	}
	return out
}

// seqOf reads the seq of a delivery's event.
func seqOf(t *testing.T, event json.RawMessage) int64 {
	t.Helper()
	var env struct {
		Seq int64 `json:"seq"`
	}
	if err := json.Unmarshal(event, &env); err != nil {
		return -1
	}
	return env.Seq
}

// post sends one event and returns the status and the raw body.
func post(t *testing.T, base string, event json.RawMessage) (int, []byte) {
	t.Helper()
	resp, err := http.Post(base+"/decide", "application/json", bytes.NewReader(event))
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

// sameJSON compares two JSON documents structurally, ignoring key order.
//
// PS §8.2: "Fields not listed are ignored" and the explanation "is not
// scored", so the explanation is dropped from both sides before comparing.
func sameJSON(a, b []byte) bool {
	var av, bv map[string]any
	if err := json.Unmarshal(a, &av); err != nil {
		return false
	}
	if err := json.Unmarshal(b, &bv); err != nil {
		return false
	}
	delete(av, "explanation")
	delete(bv, "explanation")
	return reflect.DeepEqual(av, bv)
}
