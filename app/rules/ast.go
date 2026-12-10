package rules

import (
	"encoding/json"
	"fmt"
	"strings"

	"nightwatch/domain"
)

// wireCompiledRule is the strict JSON AST shape matching RL §1.1.
type wireCompiledRule struct {
	When wireCondition `json:"when"`
	Then wireOutcome   `json:"then"`
	Stop *bool         `json:"stop"`
}

type wireOutcome struct {
	Decision string `json:"decision"`
	Reason   string `json:"reason"`
	Freeze   bool   `json:"freeze"`
}

type wireCondition struct {
	Fact  string          `json:"fact,omitempty"`
	Op    string          `json:"op,omitempty"`
	Value json.RawMessage `json:"value,omitempty"`
	All   []wireCondition `json:"all,omitempty"`
	Any   []wireCondition `json:"any,omitempty"`
	Not   *wireCondition  `json:"not,omitempty"`

	// Track explicit presence of "all" / "any" keys so empty arrays {"all":[]}
	// and {"any":[]} distinguish from absent fields!
	hasAll bool
	hasAny bool
}

func (wc *wireCondition) UnmarshalJSON(data []byte) error {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(data, &raw); err != nil {
		return fmt.Errorf("condition must be a JSON object: %w", err)
	}
	if v, ok := raw["fact"]; ok {
		if err := json.Unmarshal(v, &wc.Fact); err != nil {
			return fmt.Errorf("condition.fact must be a string: %w", err)
		}
	}
	if v, ok := raw["op"]; ok {
		if err := json.Unmarshal(v, &wc.Op); err != nil {
			return fmt.Errorf("condition.op must be a string: %w", err)
		}
	}
	if v, ok := raw["value"]; ok {
		wc.Value = v
	}
	if v, ok := raw["all"]; ok {
		wc.hasAll = true
		if err := json.Unmarshal(v, &wc.All); err != nil {
			return fmt.Errorf("condition.all must be an array: %w", err)
		}
	}
	if v, ok := raw["any"]; ok {
		wc.hasAny = true
		if err := json.Unmarshal(v, &wc.Any); err != nil {
			return fmt.Errorf("condition.any must be an array: %w", err)
		}
	}
	if v, ok := raw["not"]; ok {
		var sub wireCondition
		if err := json.Unmarshal(v, &sub); err != nil {
			return fmt.Errorf("condition.not invalid: %w", err)
		}
		wc.Not = &sub
	}
	return nil
}

// parseAndValidateWireRule decodes a JSON AST (from LLM or tests) and validates
// every RL §1.1–§1.5 invariant.
func parseAndValidateWireRule(rawJSON []byte) (domain.Condition, domain.Outcome, bool, error) {
	cleaned := stripMarkdownFences(strings.TrimSpace(string(rawJSON)))
	var wr wireCompiledRule
	if err := json.Unmarshal([]byte(cleaned), &wr); err != nil {
		return domain.Condition{}, domain.Outcome{}, false, fmt.Errorf("invalid AST JSON: %w", err)
	}
	if wr.Stop == nil {
		return domain.Condition{}, domain.Outcome{}, false, fmt.Errorf("missing required stop boolean")
	}
	dec, ok := domain.ParseDecision(wr.Then.Decision)
	if !ok || dec == domain.DecAck {
		return domain.Condition{}, domain.Outcome{}, false, fmt.Errorf("invalid decision %q", wr.Then.Decision)
	}
	reason, ok := domain.ParseReason(wr.Then.Reason)
	if !ok {
		return domain.Condition{}, domain.Outcome{}, false, fmt.Errorf("invalid reason %q", wr.Then.Reason)
	}
	freeze := wr.Then.Freeze && dec == domain.DecDecline

	cond, err := convertWireCondition(wr.When, 0)
	if err != nil {
		return domain.Condition{}, domain.Outcome{}, false, err
	}
	return cond, domain.Outcome{Decision: dec, Reason: reason, Freeze: freeze}, *wr.Stop, nil
}

func convertWireCondition(wc wireCondition, depth int) (domain.Condition, error) {
	if depth > 12 {
		return domain.Condition{}, fmt.Errorf("condition nesting exceeds limit")
	}
	modes := 0
	if wc.hasAll {
		modes++
	}
	if wc.hasAny {
		modes++
	}
	if wc.Not != nil {
		modes++
	}
	if wc.Fact != "" || wc.Op != "" {
		modes++
	}
	if modes != 1 {
		return domain.Condition{}, fmt.Errorf("condition node must specify exactly one of all/any/not/leaf (got %d)", modes)
	}

	if wc.hasAll {
		children := make([]domain.Condition, 0, len(wc.All))
		for _, ch := range wc.All {
			c, err := convertWireCondition(ch, depth+1)
			if err != nil {
				return domain.Condition{}, err
			}
			children = append(children, c)
		}
		return domain.Condition{Kind: domain.CondAll, Children: children}, nil
	}

	if wc.hasAny {
		children := make([]domain.Condition, 0, len(wc.Any))
		for _, ch := range wc.Any {
			c, err := convertWireCondition(ch, depth+1)
			if err != nil {
				return domain.Condition{}, err
			}
			children = append(children, c)
		}
		return domain.Condition{Kind: domain.CondAny, Children: children}, nil
	}

	if wc.Not != nil {
		sub, err := convertWireCondition(*wc.Not, depth+1)
		if err != nil {
			return domain.Condition{}, err
		}
		return domain.Condition{Kind: domain.CondNot, Children: []domain.Condition{sub}}, nil
	}

	// Leaf node.
	if wc.Fact == "" {
		return domain.Condition{}, fmt.Errorf("leaf condition missing fact")
	}
	op, ok := parseOperator(wc.Op)
	if !ok {
		return domain.Condition{}, fmt.Errorf("unknown operator %q", wc.Op)
	}

	val := domain.Null()
	if len(wc.Value) > 0 {
		val = domain.FromJSON(wc.Value)
	}
	// Validate operator/value shape per RL §1.4.
	switch op {
	case domain.OpGt, domain.OpGte, domain.OpLt, domain.OpLte:
		if val.Kind() != domain.KindInt {
			return domain.Condition{}, fmt.Errorf("numeric operator %s requires integer value, got %s", op, string(wc.Value))
		}
	case domain.OpIn, domain.OpNotIn, domain.OpContainsAny:
		if val.Kind() != domain.KindArray {
			return domain.Condition{}, fmt.Errorf("array operator %s requires array value, got %s", op, string(wc.Value))
		}
	}

	// RL §1.6 #5: unknown keywords are valid leaves that read a missing fact.
	factName := strings.TrimSpace(wc.Fact)
	return domain.Condition{
		Kind:  domain.CondLeaf,
		Fact:  factName,
		Op:    op,
		Value: val,
	}, nil
}

func parseOperator(s string) (domain.Operator, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "eq":
		return domain.OpEq, true
	case "neq":
		return domain.OpNeq, true
	case "gt":
		return domain.OpGt, true
	case "gte":
		return domain.OpGte, true
	case "lt":
		return domain.OpLt, true
	case "lte":
		return domain.OpLte, true
	case "in":
		return domain.OpIn, true
	case "not_in":
		return domain.OpNotIn, true
	case "contains_any":
		return domain.OpContainsAny, true
	case "is_missing":
		return domain.OpIsMissing, true
	default:
		return "", false
	}
}

func stripMarkdownFences(s string) string {
	s = strings.TrimSpace(s)
	if strings.HasPrefix(s, "```") {
		if idx := strings.IndexByte(s, '\n'); idx >= 0 {
			s = s[idx+1:]
		}
		if end := strings.LastIndex(s, "```"); end >= 0 {
			s = s[:end]
		}
		s = strings.TrimSpace(s)
	}
	// If a free model adds brief prose before/after the JSON object, extract
	// the first balanced top-level {...} JSON object cleanly.
	if !strings.HasPrefix(s, "{") {
		if start := strings.IndexByte(s, '{'); start >= 0 {
			if extracted := extractBalancedJSONObject(s[start:]); extracted != "" {
				return extracted
			}
		}
	}
	return s
}

func extractBalancedJSONObject(s string) string {
	depth := 0
	inString := false
	escaped := false
	for i := 0; i < len(s); i++ {
		ch := s[i]
		if escaped {
			escaped = false
			continue
		}
		if inString {
			if ch == '\\' {
				escaped = true
			} else if ch == '"' {
				inString = false
			}
			continue
		}
		switch ch {
		case '"':
			inString = true
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return s[:i+1]
			}
		}
	}
	return ""
}

// DescribeCondition renders a condition as canonical JSON for logs and tests.
func DescribeCondition(c domain.Condition) string {
	b, err := json.Marshal(conditionToWire(c))
	if err != nil {
		return fmt.Sprintf("%v", c)
	}
	return string(b)
}

func conditionToWire(c domain.Condition) map[string]any {
	switch c.Kind {
	case domain.CondAll:
		arr := make([]any, 0, len(c.Children))
		for _, ch := range c.Children {
			arr = append(arr, conditionToWire(ch))
		}
		return map[string]any{"all": arr}
	case domain.CondAny:
		arr := make([]any, 0, len(c.Children))
		for _, ch := range c.Children {
			arr = append(arr, conditionToWire(ch))
		}
		return map[string]any{"any": arr}
	case domain.CondNot:
		if len(c.Children) > 0 {
			return map[string]any{"not": conditionToWire(c.Children[0])}
		}
		return map[string]any{"not": map[string]any{}}
	default:
		return map[string]any{
			"fact":  c.Fact,
			"op":    string(c.Op),
			"value": c.Value.JSON(),
		}
	}
}
