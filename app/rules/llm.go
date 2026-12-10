package rules

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"nightwatch/domain"
)

// llmCompiler translates natural-English rules into validated RL §1.1 JSON ASTs
// using either Google Gemini API or any OpenAI-compatible Chat Completions API.
type llmCompiler struct {
	provider string // "gemini" or "openai"
	apiKey   string
	model    string
	baseURL  string
	client   *http.Client

	promptOnce sync.Once
	sysPrompt  string
}

func newLLMCompiler(cfg Config) *llmCompiler {
	timeout := time.Duration(cfg.HTTPTimeout) * time.Second
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	provider := strings.ToLower(strings.TrimSpace(cfg.Provider))
	if provider == "" {
		provider = "gemini"
	}
	model := strings.TrimSpace(cfg.Model)
	baseURL := strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
	if provider == "gemini" {
		if model == "" {
			model = "gemini-2.5-flash"
		}
		if baseURL == "" {
			baseURL = "https://generativelanguage.googleapis.com"
		}
	} else {
		if model == "" {
			model = "gpt-4o-mini"
		}
		if baseURL == "" {
			baseURL = "https://api.openai.com/v1"
		}
	}
	return &llmCompiler{
		provider: provider,
		apiKey:   cfg.APIKey,
		model:    model,
		baseURL:  baseURL,
		client:   &http.Client{Timeout: timeout},
	}
}

func (l *llmCompiler) systemPrompt() string {
	l.promptOnce.Do(func() {
		var b strings.Builder
		b.WriteString(`You are the Night Watch Rule Compiler for Byte City Bank.
Translate ONE natural-English fraud rule into a SINGLE strict JSON object matching this exact schema:
{
  "when": <condition>,
  "then": {
    "decision": "APPROVE" | "HOLD" | "DECLINE",
    "reason": "ACCOUNT_TAKEOVER" | "MULE_ACTIVITY" | "SOCIAL_ENGINEERING_SCAM" | "CARD_TESTING" | "DORMANT_REACTIVATION" | "NONE",
    "freeze": true | false
  },
  "stop": true | false
}

Condition grammar (at most 5 levels of nesting):
- Leaf: {"fact": "<keyword>", "op": "<operator>", "value": <json_value>}
- Conjunction: {"all": [<cond>, ...]}   (empty all: {"all": []} is always true)
- Disjunction: {"any": [<cond>, ...]}   (empty any: {"any": []} is always false)
- Negation: {"not": <cond>}

Operators (10 exact operators):
- eq, neq: exact equality/inequality (strict JSON type, case-sensitive strings, no trimming)
- gt, gte, lt, lte: integer comparisons (value MUST be an integer)
  - "X or more", "at least X" -> gte X
  - "X or less", "no more than X", "at most X" -> lte X
  - "more than X" -> gt X
  - "less than X" -> lt X
- in, not_in: value MUST be a JSON array (even for 1-element lists like "is none of these: \"BD\"" -> not_in ["BD"]; "is not equal to" is ALWAYS neq)
- contains_any: value MUST be a JSON array of strings (case-insensitive substring match)
- is_missing: value is null (fact is missing or null)

CRITICAL RULES:
1. STRICT TYPES: Booleans are true/false, numbers are raw integers (may exceed 32-bit), strings preserve exact case/spacing/Unicode/Bangla.
   If the text names a mismatched type (e.g. "equals the number 1" on a boolean fact, or "equals the string \"7000\"" on an integer fact), output that EXACT literal type (1 or "7000")!
2. UNKNOWN CONCEPTS: If the rule mentions a concept or time window NOT in the keyword table below (e.g. "risk score" or a 12-minute window), DO NOT invent a valid feature name or approximate window. Use "unknown.<short_slug>" as the fact name so it evaluates as missing.
3. FREEZE: true ONLY if the text says "freeze the account" AND decision is "DECLINE"; otherwise false.
4. STOP: "don't check any further rules" -> true; "keep checking the rest" -> false.
5. Output ONLY valid JSON, no markdown fences, no commentary.

=== EXHAUSTIVE KEYWORD TABLE ===

Event types (values for event.type):
LOGIN, DEVICE_CHANGE, SIM_SWAP, PASSWORD_RESET, BENEFICIARY_ADD, TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY, SALARY_CREDIT, REMITTANCE_IN, ANALYST_VERDICT

Event fields (event.<path>):
- event.type (string)
- event.amount (integer, whole Taka)
- event.account_id (string, A-...)
- event.customer.id (string, C-...)
- event.customer.segment (enum: STUDENT, SALARIED, BUSINESS, ELDERLY, EXPAT_FAMILY, GENERAL)
- event.customer.age_band (enum: "18-25", "26-35", "36-45", "46-59", "60+")
- event.customer.account_age_days (integer)
- event.customer.last_active_days (integer)
- event.customer.avg_monthly_out (integer)
- event.customer.home_geo (string)
- event.geo (string)
- event.device_id (string)
- event.rail (enum: NPSB, BEFTN, RTGS, INTERNAL)
- event.memo (string)
- event.counterparty.account_id (string)
- event.counterparty.bank (string)
- event.counterparty.name (string)
- event.counterparty.first_seen (YYYY-MM-DD or null)
- event.agent_id (string)
- event.card_id (string)
- event.merchant.id (string)
- event.merchant.category (string)
- event.merchant.country (string)
- event.entry_mode (enum: ONLINE, POS)
- event.biller_category (string)
- event.source (string)
- event.source_country (string)
- event.success (boolean)
- event.old_device_id (string)
- event.new_device_id (string)
- event.method (string, e.g. SMS_OTP, CALL_CENTER)
- event.beneficiary.account_id (string)
- event.beneficiary.bank (string)
- event.beneficiary.name (string)
- event.ref_seq (integer)
- event.verdict (enum: FRAUD, LEGIT)

Built-in facts:
- account.balance (integer): available spendable balance before this event
- txn.hour (integer, 0-23): hour in Dhaka time
- txn.geo_is_home (boolean): event.geo == customer.home_geo
- txn.amount_pct_of_monthly_avg (integer): floor(amount*100 / max(1, avg_monthly_out))
- counterparty.is_new (boolean): transfer to payee customer has never paid before (first_seen is null)
- counterparty.first_seen_days (integer): calendar days in Dhaka since first_seen
- counterparty.confirmed_fraud (boolean): analysts confirmed payee as fraudster
- counterparty.mins_since_beneficiary_add (integer): full minutes since customer last added this payee as beneficiary

Historical features (f.<name> — ONLY these 49 exist):
`)
		for _, spec := range domain.AllFeatureSpecs() {
			b.WriteString("- ")
			b.WriteString(spec.Name)
			b.WriteString(": ")
			b.WriteString(spec.Description)
			b.WriteByte('\n')
		}
		b.WriteString(`
=== WORKED EXAMPLES ===
Input: "If the customer's SIM was swapped 60 minutes ago or less, and it's a transfer to a payee they have never paid before, and on top of both of those either the amount is 50000 Taka or more or the account has already sent 1 or more outgoing payments (transfers, MFS cash-outs, card payments or bill payments) in the 10 minutes before this one, then decline it as an account takeover, freeze the account, and don't check any further rules."
Output:
{"when":{"all":[{"fact":"f.mins_since_sim_swap","op":"lte","value":60},{"fact":"counterparty.is_new","op":"eq","value":true},{"any":[{"fact":"event.amount","op":"gte","value":50000},{"fact":"f.out_count_10m","op":"gte","value":1}]}]},"then":{"decision":"DECLINE","reason":"ACCOUNT_TAKEOVER","freeze":true},"stop":true}

Input: "If the customer has failed to log in 2 or more times in the 45 minutes before this event, and their SIM was swapped 60 minutes ago or less, hold it for the analysts as an account takeover, and keep checking the rest."
Output:
{"when":{"all":[{"fact":"f.failed_logins_45m","op":"gte","value":2},{"fact":"f.mins_since_sim_swap","op":"lte","value":60}]},"then":{"decision":"HOLD","reason":"ACCOUNT_TAKEOVER","freeze":false},"stop":false}
`)
		l.sysPrompt = b.String()
	})
	return l.sysPrompt
}

// compileRule calls the configured LLM (with 1 automatic retry on validation
// error) and cross-checks the outcome against the deterministic outcome parser.
func (l *llmCompiler) compileRule(ctx context.Context, ruleText string) (domain.Condition, domain.Outcome, bool, error) {
	// Deterministic outcome anchor (RL §1.7 fixes exact outcome wording).
	detOut, detErr := extractOutcome(ruleText)

	var lastErr error
	userMsg := "Compile this rule to exact JSON:\n" + ruleText
	for attempt := 0; attempt < 2; attempt++ {
		if ctx.Err() != nil {
			return domain.Condition{}, domain.Outcome{}, false, ctx.Err()
		}
		rawResp, err := l.call(ctx, userMsg)
		if err != nil {
			lastErr = err
			continue
		}
		cond, out, stop, err := parseAndValidateWireRule([]byte(rawResp))
		if err != nil {
			lastErr = err
			userMsg = fmt.Sprintf("Previous JSON failed validation (%s). Fix it and output ONLY valid JSON for:\n%s", err.Error(), ruleText)
			continue
		}
		// Cross-check outcome against RL §1.7 deterministic extractor if it succeeded.
		if detErr == nil {
			if out.Decision != detOut.Outcome.Decision || out.Reason != detOut.Outcome.Reason ||
				out.Freeze != detOut.Outcome.Freeze || stop != detOut.Stop {
				// RL §1.7 guarantees exact outcome words, so deterministic outcome is authoritative.
				out = detOut.Outcome
				stop = detOut.Stop
			}
		}
		return cond, out, stop, nil
	}
	return domain.Condition{}, domain.Outcome{}, false, lastErr
}

func (l *llmCompiler) call(ctx context.Context, userPrompt string) (string, error) {
	if l.provider == "gemini" {
		return l.callGemini(ctx, userPrompt)
	}
	return l.callOpenAI(ctx, userPrompt)
}

func (l *llmCompiler) callGemini(ctx context.Context, userPrompt string) (string, error) {
	endpoint := fmt.Sprintf("%s/v1beta/models/%s:generateContent?key=%s", l.baseURL, l.model, l.apiKey)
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

func (l *llmCompiler) callOpenAI(ctx context.Context, userPrompt string) (string, error) {
	endpoint := l.baseURL + "/chat/completions"
	payload := map[string]any{
		"model":       l.model,
		"temperature": 0,
		"response_format": map[string]string{
			"type": "json_object",
		},
		"messages": []map[string]string{
			{"role": "system", "content": l.systemPrompt()},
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
	req.Header.Set("Authorization", "Bearer "+l.apiKey)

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
		return "", fmt.Errorf("openai HTTP %d: %s", resp.StatusCode, string(respBytes))
	}
	var parsed struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(respBytes, &parsed); err != nil {
		return "", fmt.Errorf("decode openai response: %w", err)
	}
	if len(parsed.Choices) == 0 {
		return "", fmt.Errorf("empty openai choices")
	}
	return parsed.Choices[0].Message.Content, nil
}
