package rules

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestHybridCompilerLLMAndCacheAndFallback(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if r.Header.Get("X-Fail") == "1" {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		if n == 1 {
			// Return Gemini structured response for R-ATO-03.
			resp := map[string]any{
				"candidates": []map[string]any{
					{
						"content": map[string]any{
							"parts": []map[string]string{
								{
									"text": `{"when":{"all":[{"fact":"f.failed_logins_45m","op":"gte","value":2},{"fact":"f.mins_since_sim_swap","op":"lte","value":60}]},"then":{"decision":"HOLD","reason":"ACCOUNT_TAKEOVER","freeze":false},"stop":false}`,
								},
							},
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
			return
		}
		http.Error(w, "rate limit", http.StatusTooManyRequests)
	}))
	defer srv.Close()

	comp := NewCompiler(Config{
		Mode:     ModeHybrid,
		Provider: "gemini",
		APIKey:   "test-key",
		Model:    "gemini-2.5-flash",
		BaseURL:  srv.URL,
	})

	// 1st call hits mock LLM.
	cr1, err := comp.CompileRule(context.Background(), RawRule{ID: "R-ATO-03", Priority: 20, Enabled: true, Text: ato03Text})
	if err != nil {
		t.Fatalf("LLM compile failed: %v", err)
	}
	if !conditionEqual(cr1.When, wantATO03) {
		t.Fatalf("LLM condition mismatch: %s", DescribeCondition(cr1.When))
	}
	if calls.Load() != 1 {
		t.Fatalf("expected 1 LLM call, got %d", calls.Load())
	}

	// 2nd call with identical text hits SHA-256 cache (0 extra LLM calls).
	cr2, err := comp.CompileRule(context.Background(), RawRule{ID: "R-ATO-03-COPY", Priority: 25, Enabled: true, Text: ato03Text})
	if err != nil {
		t.Fatalf("cached compile failed: %v", err)
	}
	if calls.Load() != 1 {
		t.Fatalf("expected cache hit with still 1 LLM call, got %d", calls.Load())
	}
	if !conditionEqual(cr2.When, wantATO03) {
		t.Fatalf("cached condition mismatch")
	}

	// 3rd call with different text gets 429 from mock LLM -> transparently falls back to deterministic parser!
	cr3, err := comp.CompileRule(context.Background(), RawRule{ID: "R-ATO-02", Priority: 10, Enabled: true, Text: ato02Text})
	if err != nil {
		t.Fatalf("fallback compile failed: %v", err)
	}
	if !conditionEqual(cr3.When, wantATO02) || !cr3.Then.Freeze || !cr3.Stop {
		t.Fatalf("fallback produced wrong rule: %+v", cr3)
	}
}
