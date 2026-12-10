package httpapi

import (
	"bytes"
	"encoding/json"

	"nightwatch/domain"
	"nightwatch/session"
)

// wireResponse is the JSON shape of a successful reply (PS §8.1).
//
// The field order matches the spec's example so a human reading the raw body
// sees the same shape the spec shows.
type wireResponse struct {
	Decision     string           `json:"decision"`
	ReasonCodes  []string         `json:"reason_codes"`
	MatchedRules []string         `json:"matched_rules"`
	Actions      []session.Action `json:"actions"`
	BalanceAfter *int64           `json:"balance_after,omitempty"`
	Facts        map[string]any   `json:"facts,omitempty"`
	Explanation  string           `json:"explanation,omitempty"`
}

// renderResponse turns a session response into the JSON body we return.
//
// A 422 has no body beyond the error code (PS §5.1: 422 COMPILATION_FAILED).
func renderResponse(resp *session.Response) []byte {
	if resp.Status == 422 {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(errorResponse{Error: ErrCompilationFail})
		return buf.Bytes()
	}

	out := wireResponse{
		Decision:     string(resp.Decision),
		ReasonCodes:  []string{},
		MatchedRules: []string{},
		Actions:      []session.Action{},
		Explanation:  resp.Explanation,
	}
	for _, r := range resp.ReasonCodes {
		out.ReasonCodes = append(out.ReasonCodes, string(r))
	}
	for _, id := range resp.MatchedRules {
		out.MatchedRules = append(out.MatchedRules, id)
	}
	if resp.Actions != nil {
		out.Actions = resp.Actions
	}
	if resp.HasBalance {
		b := resp.BalanceAfter
		out.BalanceAfter = &b
	}
	if resp.HasFacts && len(resp.Facts) > 0 {
		facts := make(map[string]any, len(resp.Facts))
		for k, v := range resp.Facts {
			facts[k] = factValue(v)
		}
		out.Facts = facts
	}

	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(out)
	return buf.Bytes()
}

// factValue renders a fact value for the response.
//
// PS §8.2: "with null for a missing value". A missing fact is null; a present
// fact keeps its JSON type.
func factValue(v domain.Value) any {
	switch v.Kind() {
	case domain.KindMissing, domain.KindNull:
		return nil
	case domain.KindBool:
		return v.Bool()
	case domain.KindInt:
		return v.Int()
	case domain.KindString:
		return v.Str()
	case domain.KindArray:
		return v.Arr()
	}
	return nil
}
