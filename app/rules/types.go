// Package rules compiles Byte City Bank's natural-English rulesets into
// executable domain.Ruleset ASTs using a deterministic-primary compiler backed
// by a multi-provider LLM fallback chain (OpenRouter -> OpenAI -> Anthropic
// Claude -> Google Gemini), SHA-256 caching, and strict AST validation.
package rules

import (
	"encoding/json"
	"fmt"
)

// CompileError is returned when a ruleset cannot be compiled.
// Per RL §1.8, the HTTP layer responds with 422 {"error":"COMPILATION_FAILED"}.
type CompileError struct {
	RuleID string
	Msg    string
}

func (e *CompileError) Error() string {
	if e.RuleID != "" {
		return fmt.Sprintf("rule %s: %s", e.RuleID, e.Msg)
	}
	return e.Msg
}

// RawRuleset is the JSON shape of a ruleset as it arrives in SESSION_START and
// RULES_UPDATE (PS §7.3, RL §1.1).
type RawRuleset struct {
	Version string          `json:"version"`
	Default json.RawMessage `json:"default"`
	Rules   []RawRule       `json:"rules"`
}

// RawRule is one rule of a raw ruleset.
type RawRule struct {
	ID       string `json:"id"`
	Priority int64  `json:"priority"`
	Enabled  bool   `json:"enabled"`
	Text     string `json:"text"`
}

// RawDefault is the ruleset's default outcome.
type RawDefault struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
}

// Mode controls how the compiler resolves uncached rule texts.
type Mode string

const (
	// ModeHybrid runs the deterministic parser first (<1 ms, zero external I/O)
	// and automatically falls back to the configured LLM provider chain
	// (OpenRouter -> OpenAI -> Claude -> Gemini) whenever an unseen phrasing
	// fails deterministic parsing or yields an ambiguous catch-all fact.
	ModeHybrid Mode = "hybrid"
	// ModeLLMFirst tries the configured LLM provider chain first and falls back
	// to the deterministic parser on error/timeout.
	ModeLLMFirst Mode = "llm_first"
	// ModeDeterministic disables all network LLM calls.
	ModeDeterministic Mode = "deterministic"
	// ModeLLMOnly uses only the LLM provider chain (returns CompileError on failure).
	ModeLLMOnly Mode = "llm"
)

// ProviderConfig describes one LLM provider in the fallback chain.
type ProviderConfig struct {
	Name    string // "openrouter", "openai", "anthropic", "gemini"
	APIKey  string
	Model   string
	BaseURL string
}

// Config configures a Compiler instance.
type Config struct {
	Mode Mode
	// Providers is the ordered fallback chain (e.g. OpenRouter -> OpenAI -> Anthropic -> Gemini).
	Providers []ProviderConfig
	// Legacy single-provider fields (automatically appended to Providers if APIKey != "").
	Provider    string
	APIKey      string
	Model       string
	BaseURL     string
	HTTPTimeout int // seconds per provider call (default 4)
}
