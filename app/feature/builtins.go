// Package feature computes Byte City Bank's 8 built-in facts and 49 historical
// features over a night's processed event history (RL §1.5, §1.6, §2).
//
// Everything in this package is pure and read-only.
package feature

import (
	"math/big"
	"time"

	"nightwatch/domain"
)

// BuiltinState supplies the point-in-time session state needed by built-in
// facts at Step 4 of the decision pipeline.
type BuiltinState struct {
	// AvailableBalance is the spendable balance of cur.account_id immediately
	// BEFORE cur is applied.
	AvailableBalance int64
	// ConfirmedFraud maps counterparty account_ids confirmed as fraud by an
	// earlier ANALYST_VERDICT (verdict == "FRAUD") on a TRANSFER.
	ConfirmedFraud map[string]bool
}

// ComputeBuiltin computes one of the 8 RL §2 built-in facts for cur.
func ComputeBuiltin(name string, history []*domain.Event, cur *domain.Event, state BuiltinState) domain.Value {
	isMoneyOut := cur.Class() == domain.ClassMoneyOut

	switch name {
	case "account.balance":
		if !isMoneyOut {
			return domain.Missing()
		}
		return domain.Int(state.AvailableBalance)

	case "txn.hour":
		if !isMoneyOut {
			return domain.Missing()
		}
		return domain.Int(int64(cur.TS.In(domain.Dhaka).Hour()))

	case "txn.geo_is_home":
		if !isMoneyOut {
			return domain.Missing()
		}
		geo, okGeo := cur.PathString("event.geo")
		homeGeo, okHome := cur.PathString("event.customer.home_geo")
		if !okGeo || !okHome {
			return domain.Missing()
		}
		return domain.Bool(geo == homeGeo)

	case "txn.amount_pct_of_monthly_avg":
		if !isMoneyOut {
			return domain.Missing()
		}
		amt, okAmt := cur.PathInt("event.amount")
		avg, okAvg := cur.PathInt("event.customer.avg_monthly_out")
		if !okAmt || !okAvg {
			return domain.Missing()
		}
		denom := avg
		if denom < 1 {
			denom = 1
		}
		// Exact arbitrary-precision floor(amount * 100 / max(1, avg_monthly_out)).
		num := new(big.Int).Mul(big.NewInt(amt), big.NewInt(100))
		res := new(big.Int).Quo(num, big.NewInt(denom))
		return domain.Int(res.Int64())

	case "counterparty.is_new":
		if cur.Type != domain.EvTransfer {
			return domain.Missing()
		}
		return domain.Bool(!cur.HasPath("event.counterparty.first_seen"))

	case "counterparty.first_seen_days":
		if cur.Type != domain.EvTransfer {
			return domain.Missing()
		}
		fs, ok := cur.PathString("event.counterparty.first_seen")
		if !ok || fs == "" {
			return domain.Missing()
		}
		fsDate, err := time.Parse("2006-01-02", fs)
		if err != nil {
			return domain.Missing()
		}
		dhakaTS := cur.TS.In(domain.Dhaka)
		curDate := time.Date(dhakaTS.Year(), dhakaTS.Month(), dhakaTS.Day(), 0, 0, 0, 0, time.UTC)
		fsUTC := time.Date(fsDate.Year(), fsDate.Month(), fsDate.Day(), 0, 0, 0, 0, time.UTC)
		days := int64(curDate.Sub(fsUTC) / (24 * time.Hour))
		return domain.Int(days)

	case "counterparty.confirmed_fraud":
		if cur.Type != domain.EvTransfer {
			return domain.Missing()
		}
		cpAcc, ok := cur.PathString("event.counterparty.account_id")
		if !ok {
			return domain.Missing()
		}
		return domain.Bool(state.ConfirmedFraud[cpAcc])

	case "counterparty.mins_since_beneficiary_add":
		if cur.Type != domain.EvTransfer {
			return domain.Missing()
		}
		custID, okCust := cur.PathString("event.customer.id")
		cpAcc, okCP := cur.PathString("event.counterparty.account_id")
		if !okCust || !okCP {
			return domain.Missing()
		}
		for i := len(history) - 1; i >= 0; i-- {
			ev := history[i]
			if ev.Type != domain.EvBeneficiaryAdd {
				continue
			}
			evCust, ok1 := ev.PathString("event.customer.id")
			evBen, ok2 := ev.PathString("event.beneficiary.account_id")
			if ok1 && ok2 && evCust == custID && evBen == cpAcc {
				return domain.Int(floorMinutes(cur.TS, ev.TS))
			}
		}
		return domain.Missing()
	}

	return domain.Missing()
}

func floorMinutes(curTS, pastTS time.Time) int64 {
	diffSec := curTS.Unix() - pastTS.Unix()
	if diffSec >= 0 {
		return diffSec / 60
	}
	// Mathematical floor for negative differences (defensive; ts is strictly increasing).
	return (diffSec - 59) / 60
}
