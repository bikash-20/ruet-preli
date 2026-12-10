package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"

	"nightwatch/domain"
)

// llmChain translates natural-English rules into validated RL §1.1 JSON ASTs
// across an ordered fallback chain of providers:
//
//	OpenRouter -> OpenAI -> Anthropic Claude -> Google Gemini
//
// Each provider output is strictly validated against the RL §1.1–§1.5 AST
// schema and cross-checked against the deterministic RL §1.7 outcome parser.
type llmChain struct {
	providers []ProviderConfig
	client    *http.Client

	promptOnce sync.Once
	sysPrompt  string
}

func newLLMChain(providers []ProviderConfig, timeoutSec int) *llmChain {
	timeout := time.Duration(timeoutSec) * time.Second
	if timeout <= 0 {
		timeout = 3 * time.Second
	}
	norm := make([]ProviderConfig, 0, len(providers))
	for _, p := range providers {
		if strings.TrimSpace(p.APIKey) == "" {
			continue
		}
		norm = append(norm, normalizeProvider(p))
	}
	if len(norm) == 0 {
		return nil
	}
	// Bound each individual HTTP call to 4.5 s (well inside the 6.5 s compile
	// budget and 8 s /decide HTTP timeout; free models are raced in parallel
	// so total latency equals the fastest healthy model, not their sum).
	if timeout < 4500*time.Millisecond {
		timeout = 4500 * time.Millisecond
	}
	return &llmChain{
		providers: norm,
		client:    &http.Client{Timeout: timeout},
	}
}

func normalizeProvider(p ProviderConfig) ProviderConfig {
	name := strings.ToLower(strings.TrimSpace(p.Name))
	if name == "" {
		name = "openai"
	}
	model := strings.TrimSpace(p.Model)
	baseURL := strings.TrimRight(strings.TrimSpace(p.BaseURL), "/")

	switch name {
	case "openrouter":
		if model == "" {
			model = DefaultOpenRouterModels[0]
		}
		if baseURL == "" {
			baseURL = "https://openrouter.ai/api/v1"
		}
	case "anthropic", "claude":
		name = "anthropic"
		if model == "" {
			model = "claude-haiku-4-5"
		}
		if baseURL == "" {
			baseURL = "https://api.anthropic.com"
		}
	case "gemini":
		if model == "" {
			model = "gemini-2.5-flash-lite"
		}
		if baseURL == "" {
			baseURL = "https://generativelanguage.googleapis.com"
		}
	default: // "openai" or any OpenAI-compatible endpoint
		name = "openai"
		if model == "" {
			model = "gpt-4.1-mini"
		}
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
	}

	return ProviderConfig{
		Name:    name,
		APIKey:  p.APIKey,
		Model:   model,
		BaseURL: baseURL,
	}
}

func (l *llmChain) systemPrompt() string {
	l.promptOnce.Do(func() {
		// Compact (~750-token) schema + exhaustive keyword table for fast TTFT
		// on free OpenRouter models and low-credit paid fallbacks.
		l.sysPrompt = `Compile ONE Byte City Bank English fraud rule into ONLY a single raw JSON object (no markdown, no prose):
{"when":<cond>,"then":{"decision":"APPROVE|HOLD|DECLINE","reason":"ACCOUNT_TAKEOVER|MULE_ACTIVITY|SOCIAL_ENGINEERING_SCAM|CARD_TESTING|DORMANT_REACTIVATION|NONE","freeze":bool},"stop":bool}

cond: {"fact":"<kw>","op":"<op>","value":<val>} | {"all":[<cond>...]} | {"any":[<cond>...]} | {"not":<cond>}
ops: eq,neq,gt,gte,lt,lte,in,not_in,contains_any,is_missing (is_missing value=null; in/not_in/contains_any value=array; gt/gte/lt/lte value=int).
Strict types: keep literal type if explicitly typed ("the number 1"->1, "the string \"7000\""->"7000").
Unknown concepts/windows not in table -> fact="unknown.<slug>".
freeze=true ONLY if "freeze the account" AND decision=="DECLINE". stop=true if "don't check any further rules", false if "keep checking the rest".

event.type enum: LOGIN,DEVICE_CHANGE,SIM_SWAP,PASSWORD_RESET,BENEFICIARY_ADD,TRANSFER,MFS_CASHOUT,CARD_TXN,BILL_PAY,SALARY_CREDIT,REMITTANCE_IN,ANALYST_VERDICT
event fields: event.type,event.amount,event.account_id,event.customer.id,event.customer.segment(STUDENT|SALARIED|BUSINESS|ELDERLY|EXPAT_FAMILY|GENERAL),event.customer.age_band(18-25|26-35|36-45|46-59|60+),event.customer.account_age_days,event.customer.last_active_days,event.customer.avg_monthly_out,event.customer.home_geo,event.geo,event.device_id,event.rail(NPSB|BEFTN|RTGS|INTERNAL),event.memo,event.counterparty.account_id,event.counterparty.bank,event.counterparty.name,event.counterparty.first_seen,event.agent_id,event.card_id,event.merchant.id,event.merchant.category,event.merchant.country,event.entry_mode(ONLINE|POS),event.biller_category,event.source,event.source_country,event.success,event.old_device_id,event.new_device_id,event.method,event.beneficiary.account_id,event.beneficiary.bank,event.beneficiary.name,event.ref_seq,event.verdict(FRAUD|LEGIT)
built-ins: account.balance,txn.hour(Dhaka 0-23),txn.geo_is_home(bool),txn.amount_pct_of_monthly_avg(int),counterparty.is_new(bool,never paid before),counterparty.first_seen_days,counterparty.confirmed_fraud(bool),counterparty.mins_since_beneficiary_add
features(ONLY these 49):
f.agents_90m(distinct agent_id,MFS_CASHOUT,inc),f.bills_20m(BILL_PAY cnt),f.card_cnt_5m,f.card_count_10m,f.card_txn_15m,f.card_30m(CARD_TXN cnt),f.card_max_30m,f.card_max_120m(inc),f.small_card_10m(CARD_TXN<=100),f.cashouts_10m(acct),f.cash_count_60m(cust),f.cash_max_45m,f.cp_senders_30m(inc),f.senders_15m(inc),f.senders_to_cp_60m(inc),f.payers_60m(excl),f.cust_amt_60m(TRANSFER/LOGIN sum),f.dev_big_60m(>=10000),f.dev_fail_30m,f.dev_people_60m,f.devices_60m,f.failed_25m,f.failed_logins_20m,f.failed_logins_30m,f.failed_logins_45m,f.failed_logins_60m,f.last_memo,f.last_out_memo,f.last_reset_method,f.new_device,f.mins_since_device_change,f.mins_since_fail,f.mins_since_login,f.mins_since_out,f.mins_since_reset,f.mins_since_sim_swap,f.out_count_10m,f.out_count_15m,f.out_count_20m,f.out_count_25m,f.out_count_30m,f.out_cnt_60m,f.out_new_sum_90m,f.out_sum_15m,f.out_sum_30m,f.out_sum_30m_inc(inc),f.out_sum_60m,f.out_sum_90m,f.tr_max_60m

Example: "If the customer's SIM was swapped 60 minutes ago or less and it's a transfer to a new payee, hold it for the analysts as an account takeover, and keep checking the rest." ->
{"when":{"all":[{"fact":"f.mins_since_sim_swap","op":"lte","value":60},{"fact":"counterparty.is_new","op":"eq","value":true}]},"then":{"decision":"HOLD","reason":"ACCOUNT_TAKEOVER","freeze":false},"stop":false}`
	})
	return l.sysPrompt
}

func isFreeOpenRouter(p ProviderConfig) bool {
	return p.Name == "openrouter" && (strings.HasSuffix(p.Model, ":free") || p.Model == "openrouter/free")
}

type providerOutcome struct {
	provider ProviderConfig
	cond     domain.Condition
	out      domain.Outcome
	stop     bool
	err      error
}

// compileRule runs a two-tier strategy:
//  1. Free OpenRouter models (if present) are raced IN PARALLEL (hedged
//     request, capped at 4.5 s): the FIRST model returning a strictly validated
//     AST wins immediately at $0 cost and cancels the remaining requests.
//  2. If all free models fail/rate-limit/timeout, falls through sequentially to
//     the paid backup chain (e.g. Gemini Flash Lite -> GPT-4.1 Nano -> Claude Haiku).
func (l *llmChain) compileRule(ctx context.Context, ruleText string) (domain.Condition, domain.Outcome, bool, error) {
	detOut, detErr := extractOutcome(ruleText)
	var freeTier, paidTier []ProviderConfig
	for _, p := range l.providers {
		if isFreeOpenRouter(p) {
			freeTier = append(freeTier, p)
		} else {
			paidTier = append(paidTier, p)
		}
	}

	var errs []string

	// Tier 1: Parallel hedged race across all configured free models.
	if len(freeTier) > 0 {
		raceTimeout := 4500 * time.Millisecond
		if len(paidTier) == 0 {
			raceTimeout = 6000 * time.Millisecond
		}
		raceCtx, cancel := context.WithTimeout(ctx, raceTimeout)
		ch := make(chan providerOutcome, len(freeTier))
		for _, p := range freeTier {
			go func(prov ProviderConfig) {
				cond, out, stop, err := l.compileWithProvider(raceCtx, prov, ruleText, detOut, detErr)
				ch <- providerOutcome{provider: prov, cond: cond, out: out, stop: stop, err: err}
			}(p)
		}

		for i := 0; i < len(freeTier); i++ {
			res := <-ch
			if res.err == nil {
				cancel()
				slog.Info("llm free tier compiled rule",
					"provider", res.provider.Name, "model", res.provider.Model)
				return res.cond, res.out, res.stop, nil
			}
			slog.Warn("llm free model failed",
				"provider", res.provider.Name, "model", res.provider.Model, "err", res.err)
			errs = append(errs, fmt.Sprintf("%s(%s): %v", res.provider.Name, res.provider.Model, res.err))
		}
		cancel()
	}

	// Tier 2: Paid / direct fallback chain.
	for _, p := range paidTier {
		if ctx.Err() != nil {
			return domain.Condition{}, domain.Outcome{}, false, ctx.Err()
		}
		cond, out, stop, err := l.compileWithProvider(ctx, p, ruleText, detOut, detErr)
		if err == nil {
			slog.Info("llm paid fallback compiled rule",
				"provider", p.Name, "model", p.Model)
			return cond, out, stop, nil
		}
		slog.Warn("llm provider failed, trying next fallback",
			"provider", p.Name, "model", p.Model, "err", err)
		errs = append(errs, fmt.Sprintf("%s(%s): %v", p.Name, p.Model, err))
	}

	return domain.Condition{}, domain.Outcome{}, false, fmt.Errorf("all LLM providers failed (%s)", strings.Join(errs, "; "))
}

func (l *llmChain) compileWithProvider(
	ctx context.Context,
	p ProviderConfig,
	ruleText string,
	detOut parsedOutcome,
	detErr error,
) (domain.Condition, domain.Outcome, bool, error) {
	userMsg := "Compile this rule to exact JSON:\n" + ruleText
	var lastErr error

	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return domain.Condition{}, domain.Outcome{}, false, ctx.Err()
		}
		rawResp, err := l.callProvider(ctx, p, userMsg)
		if err != nil {
			// Network / HTTP / quota error: move immediately to the next provider in the chain.
			return domain.Condition{}, domain.Outcome{}, false, err
		}
		cond, out, stop, err := parseAndValidateWireRule([]byte(rawResp))
		if err != nil {
			lastErr = err
			userMsg = fmt.Sprintf("Previous JSON failed validation (%s). Fix it and output ONLY valid JSON for:\n%s", err.Error(), ruleText)
			continue
		}
		// RL §1.7 guarantees exact outcome words; anchor decision/reason/freeze/stop.
		if detErr == nil {
			if out.Decision != detOut.Outcome.Decision || out.Reason != detOut.Outcome.Reason ||
				out.Freeze != detOut.Outcome.Freeze || stop != detOut.Stop {
				out = detOut.Outcome
				stop = detOut.Stop
			}
		}
		return cond, out, stop, nil
	}
	return domain.Condition{}, domain.Outcome{}, false, lastErr
}

func (l *llmChain) callProvider(ctx context.Context, p ProviderConfig, userPrompt string) (string, error) {
	switch p.Name {
	case "gemini":
		return l.callGemini(ctx, p, userPrompt)
	case "anthropic":
		return l.callAnthropic(ctx, p, userPrompt)
	default: // "openrouter", "openai"
		return l.callOpenAICompat(ctx, p, userPrompt)
	}
}

func (l *llmChain) callOpenAICompat(ctx context.Context, p ProviderConfig, userPrompt string) (string, error) {
	endpoint := p.BaseURL + "/chat/completions"
	// Free OpenRouter models get generous 1024 max_tokens ($0 cost) plus
	// reasoning disabled so reasoning-capable models don't truncate JSON or
	// waste latency on chain-of-thought. Paid models use compact 240 tokens.
	maxToks := 240
	if isFreeOpenRouter(p) {
		maxToks = 1024
	}
	payload := map[string]any{
		"model":       p.Model,
		"max_tokens":  maxToks,
		"temperature": 0,
		"response_format": map[string]string{
			"type": "json_object",
		},
		"messages": []map[string]string{
			{"role": "system", "content": l.systemPrompt()},
			{"role": "user", "content": userPrompt},
		},
	}
	if isFreeOpenRouter(p) {
		// Nemotron supports effort:"none"; other free reasoning endpoints
		// require minimal reasoning (effort:"low") and reject effort:"none".
		effort := "low"
		if strings.Contains(p.Model, "nemotron") {
			effort = "none"
		}
		payload["reasoning"] = map[string]any{
			"effort":  effort,
			"exclude": true,
		}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+p.APIKey)
	if p.Name == "openrouter" {
		req.Header.Set("HTTP-Referer", "https://night-watch-oj1s.onrender.com")
		req.Header.Set("X-Title", "Night Watch Rule Compiler")
	}

	resp, err := l.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("%s HTTP %d: %s", p.Name, resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode %s response: %w", p.Name, err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("empty %s choices", p.Name)
	}
	return parsed.Choices[0].Message.Content, nil
}

func (l *llmChain) callAnthropic(ctx context.Context, p ProviderConfig, userPrompt string) (string, error) {
	endpoint := p.BaseURL + "/v1/messages"
	payload := map[string]any{
		"model":       p.Model,
		"max_tokens":  1024,
		"temperature": 0,
		"system":      l.systemPrompt(),
		"messages": []map[string]string{
			{"role": "user", "content": userPrompt},
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("x-api-key", p.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")

	resp, err := l.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("anthropic HTTP %d: %s", resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Content []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode anthropic response: %w", err)
	}
	for _, blk := range parsed.Content {
		if blk.Type == "text" && strings.TrimSpace(blk.Text) != "" {
			return blk.Text, nil
		}
	}
	return "", fmt.Errorf("empty anthropic content")
}

func (l *llmChain) callGemini(ctx context.Context, p ProviderConfig, userPrompt string) (string, error) {
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s", p.BaseURL, p.Model, p.APIKey)
	payload := map[string]any{
		"systemInstruction": map[string]any{
			"parts": []map[string]string{{"text": l.systemPrompt()}},
		},
		"contents": []map[string]any{
			{
				"role":  "user",
				"parts": []map[string]string{{"text": userPrompt}},
			},
		},
		"generationConfig": map[string]any{
			"temperature":      0,
			"responseMimeType": "application/json",
		},
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := l.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	respBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return "", err
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("gemini HTTP %d: %s", resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Candidates []struct {
			Content struct {
				Parts []struct {
					Text string `json:"text"`
				} `json:"parts"`
			} `json:"content"`
		} `json:"candidates"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode gemini response: %w", err)
	}
	if len(parsed.Candidates) == 0 || len(parsed.Candidates[0].Content.Parts) == 0 {
		return "", fmt.Errorf("empty gemini candidates")
	}
	return parsed.Candidates[0].Content.Parts[0].Text, nil
}
