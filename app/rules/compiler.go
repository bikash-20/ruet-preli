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
	llm   *llmCompiler
}

// ConfigFromEnv builds a compiler configuration from environment variables:
//   - COMPILER_MODE: "hybrid" (default), "deterministic", or "llm"
//   - GEMINI_API_KEY: enables Gemini provider
//   - OPENAI_API_KEY / GROQ_API_KEY / LLM_API_KEY: enables OpenAI-compatible provider
//   - LLM_PROVIDER: "gemini" or "openai" (auto-detected if omitted)
//   - LLM_MODEL: override model name
//   - LLM_BASE_URL: override API base URL
func ConfigFromEnv() Config {
	mode := Mode(strings.ToLower(strings.TrimSpace(os.Getenv("COMPILER_MODE"))))
	if mode == "" {
		mode = ModeHybrid
	}
	cfg := Config{
		Mode:        mode,
		Provider:    strings.ToLower(strings.TrimSpace(os.Getenv("LLM_PROVIDER"))),
		Model:       strings.TrimSpace(os.Getenv("LLM_MODEL")),
		BaseURL:     strings.TrimSpace(os.Getenv("LLM_BASE_URL")),
		HTTPTimeout: 5,
	}
	switch {
	case os.Getenv("GEMINI_API_KEY") != "":
		if cfg.Provider == "" {
			cfg.Provider = "gemini"
		}
		cfg.APIKey = os.Getenv("GEMINI_API_KEY")
	case os.Getenv("OPENAI_API_KEY") != "":
		if cfg.Provider == "" {
			cfg.Provider = "openai"
		}
		cfg.APIKey = os.Getenv("OPENAI_API_KEY")
	case os.Getenv("GROQ_API_KEY") != "":
		if cfg.Provider == "" {
			cfg.Provider = "openai"
		}
		if cfg.BaseURL == "" {
			cfg.BaseURL = "https://api.groq.com/openai/v1"
		}
		if cfg.Model == "" {
			cfg.Model = "llama-3.3-70b-versatile"
		}
		cfg.APIKey = os.Getenv("GROQ_API_KEY")
	case os.Getenv("LLM_API_KEY") != "":
		if cfg.Provider == "" {
			cfg.Provider = "openai"
		}
		cfg.APIKey = os.Getenv("LLM_API_KEY")
	}
	return cfg
}

// NewCompiler constructs a hybrid rule compiler.
func NewCompiler(cfg Config) *Compiler {
	mode := cfg.Mode
	if mode == "" {
		mode = ModeHybrid
	}
	c := &Compiler{
		mode:  mode,
		cache: newRuleCache(),
	}
	if cfg.APIKey != "" && mode != ModeDeterministic {
		c.llm = newLLMCompiler(cfg)
	}
	return c
}

// CompileRuleset compiles every enabled rule of raw in parallel (bounded by
// 5.5 s to stay well inside the 8 s HTTP request timeout).
func (c *Compiler) CompileRuleset(ctx context.Context, raw *RawRuleset) (*domain.Ruleset, error) {
	if raw == nil {
		return nil, &CompileError{Msg: "ruleset is absent"}
	}
	def, err := parseDefault(raw.Default)
	if err != nil {
		return nil, err
	}

	compileCtx, cancel := context.WithTimeout(ctx, 5500*time.Millisecond)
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

// CompileRule compiles a single rule using Cache -> LLM (if enabled) -> Deterministic fallback.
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

	if c.llm != nil && (c.mode == ModeHybrid || c.mode == ModeLLMOnly) {
		when, out, stop, err = c.llm.compileRule(ctx, r.Text)
		if err != nil {
			slog.Warn("llm rule compilation failed, attempting fallback",
				"rule_id", r.ID, "err", err)
			if c.mode == ModeLLMOnly {
				return domain.CompiledRule{}, &CompileError{RuleID: r.ID, Msg: err.Error()}
			}
			when, out, stop, err = compileDeterministic(r.ID, r.Text)
		}
	} else {
		when, out, stop, err = compileDeterministic(r.ID, r.Text)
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

func parseDefault(raw json.RawMessage) (domain.Outcome, error) {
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
