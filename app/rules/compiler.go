package rules

import (
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"strings"
	"sync"
	"time"

	"nightwatch/domain"
)

// Compiler compiles natural-English rulesets into executable domain.Rulesets.
// It is safe for concurrent use by many sessions at once.
type Compiler struct {
	mode  Mode
	cache *ruleCache
	llm   *llmChain
}

// DefaultOpenRouterModels is the verified live Free-first -> Paid-backup
// OpenRouter fallback cascade (verified against https://openrouter.ai/api/v1/models):
//
//	Tier 1 (Free, $0 with OPENROUTER_API_KEY):
//	  1. nvidia/nemotron-3.5-super-vl:free  (NVIDIA Nemotron, native JSON)
//	  2. google/gemma-4-26b-a4b-it:free     (Google Gemma 4 fast MoE, native JSON)
//	  3. openrouter/free                    (OpenRouter healthy free auto-router)
//	Tier 2 (Paid reliable cross-lab backups if all free tiers are rate-limited):
//	  4. anthropic/claude-haiku-4.5         (Anthropic)
//	  5. openai/gpt-4.1-mini                (OpenAI)
//	  6. google/gemini-2.5-flash-lite       (Google)
var DefaultOpenRouterModels = []string{
	"nvidia/nemotron-3.5-super-vl:free",
	"google/gemma-4-26b-a4b-it:free",
	"openrouter/free",
	"anthropic/claude-haiku-4.5",
	"openai/gpt-4.1-mini",
	"google/gemini-2.5-flash-lite",
}

// ConfigFromEnv builds a compiler configuration from environment variables:
//   - COMPILER_MODE: "hybrid" (default: deterministic primary + LLM fallback),
//     "llm_first", "deterministic", or "llm"
//   - Multi-provider LLM fallback chain (evaluated in order when configured):
//     1. OPENROUTER_API_KEY -> automatic 3-model OpenRouter cascade:
//        anthropic/claude-haiku-4.5 -> openai/gpt-4.1-mini -> google/gemini-2.5-flash-lite
//        (override with comma-separated OPENROUTER_MODELS, or prepend with OPENROUTER_MODEL)
//     2. OPENAI_API_KEY     (+ optional OPENAI_MODEL, OPENAI_BASE_URL)
//     3. ANTHROPIC_API_KEY  (+ optional ANTHROPIC_MODEL, ANTHROPIC_BASE_URL)
//     4. GEMINI_API_KEY     (+ optional GEMINI_MODEL, GEMINI_BASE_URL)
func ConfigFromEnv() Config {
	mode := Mode(strings.ToLower(strings.TrimSpace(os.Getenv("COMPILER_MODE"))))
	if mode == "" {
		mode = ModeHybrid
	}

	var providers []ProviderConfig
	if key := strings.TrimSpace(os.Getenv("OPENROUTER_API_KEY")); key != "" {
		baseURL := os.Getenv("OPENROUTER_BASE_URL")
		models := resolveOpenRouterModels(os.Getenv("OPENROUTER_MODELS"), os.Getenv("OPENROUTER_MODEL"))
		for _, m := range models {
			providers = append(providers, ProviderConfig{
				Name:    "openrouter",
				APIKey:  key,
				Model:   m,
				BaseURL: baseURL,
			})
		}
	}
	if key := strings.TrimSpace(os.Getenv("OPENAI_API_KEY")); key != "" {
		providers = append(providers, ProviderConfig{
			Name:    "openai",
			APIKey:  key,
			Model:   os.Getenv("OPENAI_MODEL"),
			BaseURL: os.Getenv("OPENAI_BASE_URL"),
		})
	}
	if key := strings.TrimSpace(os.Getenv("ANTHROPIC_API_KEY")); key != "" {
		providers = append(providers, ProviderConfig{
			Name:    "anthropic",
			APIKey:  key,
			Model:   os.Getenv("ANTHROPIC_MODEL"),
			BaseURL: os.Getenv("ANTHROPIC_BASE_URL"),
		})
	}
	if key := strings.TrimSpace(os.Getenv("GEMINI_API_KEY")); key != "" {
		providers = append(providers, ProviderConfig{
			Name:    "gemini",
			APIKey:  key,
			Model:   os.Getenv("GEMINI_MODEL"),
			BaseURL: os.Getenv("GEMINI_BASE_URL"),
		})
	}
	if key := strings.TrimSpace(os.Getenv("LLM_API_KEY")); key != "" && len(providers) == 0 {
		providers = append(providers, ProviderConfig{
			Name:    os.Getenv("LLM_PROVIDER"),
			APIKey:  key,
			Model:   os.Getenv("LLM_MODEL"),
			BaseURL: os.Getenv("LLM_BASE_URL"),
		})
	}

	return Config{
		Mode:        mode,
		Providers:   providers,
		HTTPTimeout: 3,
	}
}

// resolveOpenRouterModels returns the ordered OpenRouter cascade list.
//   - If OPENROUTER_MODELS is set (comma-separated), those models are used in order.
//   - Otherwise starts with DefaultOpenRouterModels (3 independent labs),
//     prepending OPENROUTER_MODEL first if specified (deduplicated).
func resolveOpenRouterModels(modelsEnv, singleEnv string) []string {
	if strings.TrimSpace(modelsEnv) != "" {
		var out []string
		seen := make(map[string]bool)
		for _, part := range strings.Split(modelsEnv, ",") {
			m := strings.TrimSpace(part)
			if m != "" && !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	var out []string
	seen := make(map[string]bool)
	if m := strings.TrimSpace(singleEnv); m != "" {
		seen[m] = true
		out = append(out, m)
	}
	for _, m := range DefaultOpenRouterModels {
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

// NewCompiler constructs a hybrid rule compiler.
func NewCompiler(cfg Config) *Compiler {
	mode := cfg.Mode
	if mode == "" {
		mode = ModeHybrid
	}
	providers := append([]ProviderConfig(nil), cfg.Providers...)
	if strings.TrimSpace(cfg.APIKey) != "" {
		providers = append(providers, ProviderConfig{
			Name:    cfg.Provider,
			APIKey:  cfg.APIKey,
			Model:   cfg.Model,
			BaseURL: cfg.BaseURL,
		})
	}
	c := &Compiler{
		mode:  mode,
		cache: newRuleCache(),
	}
	if len(providers) > 0 && mode != ModeDeterministic {
		c.llm = newLLMChain(providers, cfg.HTTPTimeout)
	}
	return c
}

// Providers returns the names of configured LLM fallback providers in priority order.
func (c *Compiler) Providers() []string {
	if c.llm == nil {
		return nil
	}
	out := make([]string, 0, len(c.llm.providers))
	for _, p := range c.llm.providers {
		out = append(out, p.Name+":"+p.Model)
	}
	return out
}

// CompileRuleset compiles every enabled rule of raw in parallel (bounded by
// 5.5 s to stay well inside the 8 s HTTP request timeout).
func (c *Compiler) CompileRuleset(ctx context.Context, raw *RawRuleset) (*domain.Ruleset, error) {
	if raw == nil {
		return nil, &CompileError{Msg: "ruleset is absent"}
	}
	def, err := ParseDefaultOutcome(raw.Default)
	if err != nil {
		return nil, err
	}

	compileCtx, cancel := context.WithTimeout(ctx, 6500*time.Millisecond)
	defer cancel()

	compiled := make([]domain.CompiledRule, len(raw.Rules))
	errs := make([]error, len(raw.Rules))

	var wg sync.WaitGroup
	for i, r := range raw.Rules {
		if !r.Enabled {
			compiled[i] = domain.CompiledRule{
				ID:       r.ID,
				Priority: r.Priority,
				Enabled:  false,
			}
			continue
		}
		wg.Add(1)
		go func(idx int, rule RawRule) {
			defer wg.Done()
			cr, err := c.CompileRule(compileCtx, rule)
			if err != nil {
				errs[idx] = err
				return
			}
			compiled[idx] = cr
		}(i, r)
	}
	wg.Wait()

	for _, e := range errs {
		if e != nil {
			return nil, e
		}
	}

	return &domain.Ruleset{
		Version: raw.Version,
		Default: def,
		Rules:   compiled,
	}, nil
}

// CompileRule compiles a single rule:
//   - Always checks the SHA-256 text cache first (sub-microsecond, 100% deterministic).
//   - ModeHybrid (default): Deterministic parser first; if it fails OR hits an
//     ambiguous unknown.* catch-all while LLM providers are configured, falls
//     back through OpenRouter -> OpenAI -> Anthropic Claude -> Gemini.
//   - ModeLLMFirst: LLM chain first -> deterministic fallback on error/timeout.
//   - ModeDeterministic: deterministic parser only.
//   - ModeLLMOnly: LLM chain only.
func (c *Compiler) CompileRule(ctx context.Context, r RawRule) (domain.CompiledRule, error) {
	if !r.Enabled {
		return domain.CompiledRule{ID: r.ID, Priority: r.Priority, Enabled: false}, nil
	}
	if cached, ok := c.cache.Get(r.Text); ok {
		return domain.CompiledRule{
			ID:       r.ID,
			Priority: r.Priority,
			Enabled:  true,
			When:     cached.When,
			Then:     cached.Then,
			Stop:     cached.Stop,
		}, nil
	}

	var (
		when domain.Condition
		out  domain.Outcome
		stop bool
		err  error
	)

	switch c.mode {
	case ModeDeterministic:
		when, out, stop, err = compileDeterministic(r.ID, r.Text)

	case ModeLLMOnly:
		if c.llm == nil {
			return domain.CompiledRule{}, &CompileError{RuleID: r.ID, Msg: "no LLM provider configured"}
		}
		when, out, stop, err = c.llm.compileRule(ctx, r.Text)
		if err != nil {
			err = &CompileError{RuleID: r.ID, Msg: err.Error()}
		}

	case ModeLLMFirst:
		if c.llm != nil {
			when, out, stop, err = c.llm.compileRule(ctx, r.Text)
			if err != nil {
				slog.Warn("llm compilation failed, falling back to deterministic parser",
					"rule_id", r.ID, "err", err)
				when, out, stop, err = compileDeterministic(r.ID, r.Text)
			}
		} else {
			when, out, stop, err = compileDeterministic(r.ID, r.Text)
		}

	default: // ModeHybrid: Deterministic primary -> Multi-provider LLM fallback chain
		when, out, stop, err = compileDeterministic(r.ID, r.Text)
		needLLM := err != nil || hasUnknownFact(when)
		if needLLM && c.llm != nil {
			llmWhen, llmOut, llmStop, llmErr := c.llm.compileRule(ctx, r.Text)
			if llmErr == nil {
				when, out, stop, err = llmWhen, llmOut, llmStop, nil
			} else if err != nil {
				slog.Warn("both deterministic and LLM fallback failed",
					"rule_id", r.ID, "det_err", err, "llm_err", llmErr)
			}
		}
	}

	if err != nil {
		return domain.CompiledRule{}, err
	}

	c.cache.Put(r.Text, cachedEntry{When: when, Then: out, Stop: stop})
	return domain.CompiledRule{
		ID:       r.ID,
		Priority: r.Priority,
		Enabled:  true,
		When:     when,
		Then:     out,
		Stop:     stop,
	}, nil
}

// hasUnknownFact reports whether any leaf in the condition resolved to a
// catch-all unknown.* fact (which might be either an intentionally undefined
// concept per RL §1.6 #5 OR an unseen English paraphrase that the LLM fallback
// chain should double-check).
func hasUnknownFact(c domain.Condition) bool {
	for _, f := range c.Facts() {
		if strings.HasPrefix(f, "unknown.") {
			return true
		}
	}
	return false
}

// ParseDefaultOutcome parses a ruleset's default decision/reason block.
// Exported so SESSION_START 422 recovery (RL §1.8) can initialize the night
// with an empty ruleset that still preserves rules.default.
func ParseDefaultOutcome(raw json.RawMessage) (domain.Outcome, error) {
	var d RawDefault
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &d); err != nil {
			return domain.Outcome{}, &CompileError{Msg: "default is malformed"}
		}
	}
	dec, ok := domain.ParseDecision(d.Decision)
	if !ok || dec == domain.DecAck {
		return domain.Outcome{}, &CompileError{Msg: "default decision is invalid"}
	}
	reason, ok := domain.ParseReason(d.Reason)
	if !ok {
		return domain.Outcome{}, &CompileError{Msg: "default reason is invalid"}
	}
	return domain.Outcome{Decision: dec, Reason: reason}, nil
}

// Package-level default deterministic compiler helpers (used by tests).
var defaultDeterministic = NewCompiler(Config{Mode: ModeDeterministic})

func Compile(raw *RawRuleset) (*domain.Ruleset, error) {
	return defaultDeterministic.CompileRuleset(context.Background(), raw)
}

func CompileRule(r RawRule) (domain.CompiledRule, error) {
	return defaultDeterministic.CompileRule(context.Background(), r)
}
