package httpapi

import (
	"bytes"
	"encoding/json"

	"nightwatch/domain"
	"nightwatch/session"
)

// wireResponse is the exact JSON shape of a PS §8.1 reply.
type wireResponse struct {
	Decision     string           `json:"decision"`
	ReasonCodes  []string         `json:"reason_codes"`
	MatchedRules []string         `json:"matched_rules"`
	Actions      []session.Action `json:"actions"`
	BalanceAfter *int64           `json:"balance_after,omitempty"`
	Facts        map[string]any   `json:"facts,omitempty"`
	Explanation  string           `json:"explanation,omitempty"`
}

// renderResponse turns a session response into its wire JSON body.
func renderResponse(resp *session.Response) []byte {
	if resp.Status == 422 {
		var buf bytes.Buffer
		_ = json.NewEncoder(&buf).Encode(errorResponse{Error: ErrCompilationFail})
		return buf.Bytes()
	}

	out := wireResponse{
		Decision:     string(resp.Decision),
		ReasonCodes:  make([]string, 0, len(resp.ReasonCodes)),
		MatchedRules: make([]string, 0, len(resp.MatchedRules)),
		Actions:      []session.Action{},
		Explanation:  resp.Explanation,
	}
	for _, r := range resp.ReasonCodes {
		out.ReasonCodes = append(out.ReasonCodes, string(r))
	}
	out.MatchedRules = append(out.MatchedRules, resp.MatchedRules...)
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

// factValue renders a domain.Value cleanly for JSON serialization (PS §8.2).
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
		elems := v.Arr()
		out := make([]any, len(elems))
		for i, e := range elems {
			out[i] = factValue(e)
		}
		return out
	}
	return nil
}
