package rules

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"nightwatch/domain"
)

func TestHybridCompilerLLMFirstCacheAndFallback(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := calls.Add(1)
		if n == 1 {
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
		Mode:     ModeLLMFirst,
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

	// 3rd call gets 429 from mock LLM -> transparently falls back to deterministic parser!
	cr3, err := comp.CompileRule(context.Background(), RawRule{ID: "R-ATO-02", Priority: 10, Enabled: true, Text: ato02Text})
	if err != nil {
		t.Fatalf("fallback compile failed: %v", err)
	}
	if !conditionEqual(cr3.When, wantATO02) || !cr3.Then.Freeze || !cr3.Stop {
		t.Fatalf("fallback produced wrong rule: %+v", cr3)
	}
}

// TestMultiProviderFallbackChain verifies the exact fallback sequence:
// Deterministic primary (0 LLM calls on standard rules) -> on unseen phrasing,
// OpenRouter (503) -> OpenAI (429) -> Anthropic Claude (200) -> cached!
func TestMultiProviderFallbackChain(t *testing.T) {
	var openRouterHits, openAIHits, claudeHits, geminiHits atomic.Int32

	openRouterSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openRouterHits.Add(1)
		http.Error(w, "openrouter down", http.StatusServiceUnavailable)
	}))
	defer openRouterSrv.Close()

	openAISrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		openAIHits.Add(1)
		http.Error(w, "openai rate limit", http.StatusTooManyRequests)
	}))
	defer openAISrv.Close()

	claudeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		claudeHits.Add(1)
		if r.Header.Get("x-api-key") != "claude-key" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		resp := map[string]any{
			"content": []map[string]string{
				{
					"type": "text",
					"text": `{"when":{"fact":"f.small_card_10m","op":"gte","value":4},"then":{"decision":"DECLINE","reason":"CARD_TESTING","freeze":true},"stop":true}`,
				},
			},
		}
		_ = json.NewEncoder(w).Encode(resp)
	}))
	defer claudeSrv.Close()

	geminiSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		geminiHits.Add(1)
		http.Error(w, "should not be reached", http.StatusInternalServerError)
	}))
	defer geminiSrv.Close()

	comp := NewCompiler(Config{
		Mode: ModeHybrid,
		Providers: []ProviderConfig{
			{Name: "openrouter", APIKey: "or-key", Model: "anthropic/claude-3.5-haiku", BaseURL: openRouterSrv.URL},
			{Name: "openai", APIKey: "oa-key", Model: "gpt-4o-mini", BaseURL: openAISrv.URL},
			{Name: "anthropic", APIKey: "claude-key", Model: "claude-3-5-haiku-latest", BaseURL: claudeSrv.URL},
			{Name: "gemini", APIKey: "gm-key", Model: "gemini-2.5-flash", BaseURL: geminiSrv.URL},
		},
	})

	// 1. Standard Night 0 rule compiles deterministically with ZERO LLM calls.
	if _, err := comp.CompileRule(context.Background(), RawRule{ID: "R-ATO-02", Priority: 10, Enabled: true, Text: ato02Text}); err != nil {
		t.Fatalf("deterministic primary failed: %v", err)
	}
	if openRouterHits.Load() != 0 || claudeHits.Load() != 0 {
		t.Fatalf("expected 0 LLM calls on deterministic primary hit")
	}

	// 2. Creative unseen phrasing triggers OpenRouter (503) -> OpenAI (429) -> Anthropic Claude (200)!
	unseenText := "When micro-probe card charges pile up to quadruple attempts quickly, decline it as card testing and freeze the account, and don't check any further rules."
	cr, err := comp.CompileRule(context.Background(), RawRule{ID: "R-CT-1", Priority: 5, Enabled: true, Text: unseenText})
	if err != nil {
		t.Fatalf("multi-provider fallback failed: %v", err)
	}
	if cr.When.Fact != "f.small_card_10m" || cr.When.Op != domain.OpGte || !cr.When.Value.Equal(domain.Int(4)) {
		t.Fatalf("unexpected AST from Claude fallback: %s", DescribeCondition(cr.When))
	}
	if !cr.Then.Freeze || !cr.Stop || cr.Then.Decision != domain.DecDecline || cr.Then.Reason != domain.ReasonCardTesting {
		t.Fatalf("unexpected outcome: %+v", cr)
	}
	if openRouterHits.Load() != 1 || openAIHits.Load() != 1 || claudeHits.Load() != 1 || geminiHits.Load() != 0 {
		t.Fatalf("unexpected provider hit counts: or=%d oa=%d claude=%d gemini=%d",
			openRouterHits.Load(), openAIHits.Load(), claudeHits.Load(), geminiHits.Load())
	}
}

// TestOpenRouterFreeToPaidCascade verifies that setting a single
// OPENROUTER_API_KEY automatically expands into the 6-model Free-first ->
// Paid-backup cascade (Nemotron:free -> Gemma:free -> openrouter/free ->
// Claude Haiku -> GPT-4.1 Mini -> Gemini Flash Lite) and seamlessly fails over
// from free models to paid models when free tiers are rate-limited.
func TestOpenRouterFreeToPaidCascade(t *testing.T) {
	var seenModels []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		seenModels = append(seenModels, req.Model)

		switch req.Model {
		case "nvidia/nemotron-3.5-super-vl:free",
			"google/gemma-4-26b-a4b-it:free",
			"openrouter/free":
			http.Error(w, "free tier rate limited", http.StatusTooManyRequests)
		case "anthropic/claude-haiku-4.5":
			// Also test prose-wrapped JSON extraction.
			resp := map[string]any{
				"choices": []map[string]any{
					{
						"message": map[string]string{
							"content": "Here is the compiled rule:\n```json\n{\"when\":{\"fact\":\"f.small_card_10m\",\"op\":\"gte\",\"value\":3},\"then\":{\"decision\":\"DECLINE\",\"reason\":\"CARD_TESTING\",\"freeze\":true},\"stop\":true}\n```",
						},
					},
				},
			}
			_ = json.NewEncoder(w).Encode(resp)
		default:
			http.Error(w, "unexpected model "+req.Model, http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	t.Setenv("COMPILER_MODE", "hybrid")
	t.Setenv("OPENROUTER_API_KEY", "or-live-key")
	t.Setenv("OPENROUTER_BASE_URL", srv.URL)
	t.Setenv("OPENROUTER_MODELS", "")
	t.Setenv("OPENROUTER_MODEL", "")
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("ANTHROPIC_API_KEY", "")
	t.Setenv("GEMINI_API_KEY", "")

	cfg := ConfigFromEnv()
	comp := NewCompiler(cfg)
	gotProviders := comp.Providers()
	if len(gotProviders) != 6 {
		t.Fatalf("expected 6 OpenRouter cascade models (3 free + 3 paid), got %v", gotProviders)
	}

	unseen := "When tiny probing card swipes happen three times quickly, decline it as card testing and freeze the account, and don't check any further rules."
	cr, err := comp.CompileRule(context.Background(), RawRule{ID: "R-CASCADE", Priority: 10, Enabled: true, Text: unseen})
	if err != nil {
		t.Fatalf("free-to-paid OpenRouter cascade failed: %v", err)
	}
	if cr.When.Fact != "f.small_card_10m" || !cr.When.Value.Equal(domain.Int(3)) {
		t.Fatalf("unexpected AST: %s", DescribeCondition(cr.When))
	}
	wantOrder := []string{
		"nvidia/nemotron-3.5-super-vl:free",
		"google/gemma-4-26b-a4b-it:free",
		"openrouter/free",
		"anthropic/claude-haiku-4.5",
	}
	if len(seenModels) != len(wantOrder) {
		t.Fatalf("unexpected failover sequence: got %v, want %v", seenModels, wantOrder)
	}
	for i := range wantOrder {
		if seenModels[i] != wantOrder[i] {
			t.Fatalf("hop %d = %q, want %q", i, seenModels[i], wantOrder[i])
		}
	}
}
