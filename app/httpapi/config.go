package httpapi

import (
	"encoding/json"
	"net/http"
	"time"

	"nightwatch/domain"
	"nightwatch/rules"
	"nightwatch/session"
)

// rawConfig is the JSON shape of the SESSION_START config block (PS §7.7).
type rawConfig struct {
	NightStart          string          `json:"night_start"`
	NightEnd            string          `json:"night_end"`
	HoldCapacityPerHour int             `json:"hold_capacity_per_hour"`
	GapTimeoutMS        int             `json:"gap_timeout_ms"`
	Accounts            []rawAccount    `json:"accounts"`
	Rules               json.RawMessage `json:"rules"`
}

// rawAccount is one account of the night (PS §7.7).
type rawAccount struct {
	AccountID  string `json:"account_id"`
	CustomerID string `json:"customer_id"`
	Balance    int64  `json:"balance"`
}

// parseConfig reads the SESSION_START config block.
//
// A.6 order: type-specific fields present -> field values valid.
func parseConfig(ev *domain.Event) (session.Config, []session.Account, *rules.RawRuleset, *apiError) {
	rawJSON, ok := ev.Raw["config"]
	if !ok {
		return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrMissingField)
	}

	var raw rawConfig
	if err := json.Unmarshal(rawJSON, &raw); err != nil {
		return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrInvalidField)
	}

	var cfg session.Config
	if raw.NightStart != "" {
		ts, err := time.Parse(time.RFC3339, raw.NightStart)
		if err != nil {
			return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrInvalidField)
		}
		cfg.NightStart = ts
	}
	if raw.NightEnd != "" {
		ts, err := time.Parse(time.RFC3339, raw.NightEnd)
		if err != nil {
			return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrInvalidField)
		}
		cfg.NightEnd = ts
	}
	if raw.HoldCapacityPerHour < 0 {
		return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrInvalidField)
	}
	cfg.HoldCapacityPerHour = raw.HoldCapacityPerHour
	cfg.GapTimeoutMS = raw.GapTimeoutMS

	accounts := make([]session.Account, 0, len(raw.Accounts))
	for _, a := range raw.Accounts {
		if a.AccountID == "" {
			return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrMissingField)
		}
		if a.Balance < 0 {
			return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrInvalidField)
		}
		accounts = append(accounts, session.Account{
			ID:         a.AccountID,
			CustomerID: a.CustomerID,
			Opening:    a.Balance,
		})
	}

	rawRules := &rules.RawRuleset{}
	if len(raw.Rules) > 0 {
		if err := json.Unmarshal(raw.Rules, rawRules); err != nil {
			return session.Config{}, nil, nil, errf(http.StatusBadRequest, ErrInvalidField)
		}
	}

	return cfg, accounts, rawRules, nil
}
