// Package rules compiles Byte City Bank's natural-English rulesets into
// executable domain.Ruleset ASTs using a hybrid compiler (SHA-256 cache,
// structured-output LLM with strict AST validation, and a deterministic Go
// parser fallback).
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

// Mode controls how the hybrid compiler resolves uncached rule texts.
type Mode string

const (
	ModeHybrid        Mode = "hybrid"        // LLM if configured, else deterministic; falls back to deterministic on LLM error
	ModeDeterministic Mode = "deterministic" // pure deterministic Go parser (no network)
	ModeLLMOnly       Mode = "llm"           // LLM only (returns CompileError on LLM failure)
)

// Config configures a Compiler instance.
type Config struct {
	Mode Mode
	// LLM settings (auto-populated from environment via ConfigFromEnv).
	Provider    string // "gemini" or "openai"
	APIKey      string
	Model       string
	BaseURL     string
	HTTPTimeout int // seconds per LLM request (default 5)
}
