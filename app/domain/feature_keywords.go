package domain

import "strings"

// AggKind describes how a historical feature aggregates matching events.
type AggKind uint8

const (
	AggCount AggKind = iota
	AggSum
	AggMax
	AggDistinct
	AggLatest
	AggMinsSince
)

// FeatureFilter describes an optional predicate applied to candidate events.
type FeatureFilter uint8

const (
	FilterNone FeatureFilter = iota
	FilterAmountGte10000
	FilterAmountLte100
	FilterSuccessFalse
	FilterSuccessTrue
	FilterCounterpartyNew
)

// FeatureSpec is the single source of truth for every historical feature in
// RL §2 (pages 11–15 of Night_Watch_Rule_Language.pdf). Both the feature engine
// and the rule compiler derive their behaviour from this table.
type FeatureSpec struct {
	Name           string
	EventTypes     []EventType
	Filter         FeatureFilter
	GroupKey       string // dotted path with "event." prefix
	WindowMinutes  int    // 0 means whole night so far ("latest earlier")
	Agg            AggKind
	TargetField    string // dotted path with "event." prefix (for Sum/Max/Distinct/Latest)
	IncludeCurrent bool
	EmptyIsNull    bool
	Description    string // canonical RL §2 description for compiler prompts/docs
}

var outgoingTypes = []EventType{EvTransfer, EvMFSCashout, EvCardTxn, EvBillPay}

var featureSpecs = []FeatureSpec{
	{
		Name: "f.agents_90m", EventTypes: []EventType{EvMFSCashout},
		GroupKey: "event.account_id", WindowMinutes: 90, Agg: AggDistinct, TargetField: "event.agent_id",
		IncludeCurrent: true, EmptyIsNull: false,
		Description: "Distinct event.agent_id count among MFS_CASHOUT of same account_id in 90m window (includes current event). 0 if none.",
	},
	{
		Name: "f.bills_20m", EventTypes: []EventType{EvBillPay},
		GroupKey: "event.account_id", WindowMinutes: 20, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier BILL_PAY of same account_id in 20m window (excludes current). 0 if none.",
	},
	{
		Name: "f.card_30m", EventTypes: []EventType{EvCardTxn},
		GroupKey: "event.card_id", WindowMinutes: 30, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier CARD_TXN of same card_id in 30m window (excludes current). 0 if none.",
	},
	{
		Name: "f.card_cnt_5m", EventTypes: []EventType{EvCardTxn},
		GroupKey: "event.card_id", WindowMinutes: 5, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier CARD_TXN of same card_id in 5m window (excludes current). 0 if none.",
	},
	{
		Name: "f.card_count_10m", EventTypes: []EventType{EvCardTxn},
		GroupKey: "event.card_id", WindowMinutes: 10, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier CARD_TXN of same card_id in 10m window (excludes current). 0 if none.",
	},
	{
		Name: "f.card_max_120m", EventTypes: []EventType{EvCardTxn},
		GroupKey: "event.card_id", WindowMinutes: 120, Agg: AggMax, TargetField: "event.amount",
		IncludeCurrent: true, EmptyIsNull: true,
		Description: "Max event.amount among CARD_TXN of same card_id in 120m window (includes current). Missing if none.",
	},
	{
		Name: "f.card_max_30m", EventTypes: []EventType{EvCardTxn},
		GroupKey: "event.card_id", WindowMinutes: 30, Agg: AggMax, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Max event.amount among earlier CARD_TXN of same card_id in 30m window (excludes current). Missing if none.",
	},
	{
		Name: "f.card_txn_15m", EventTypes: []EventType{EvCardTxn},
		GroupKey: "event.card_id", WindowMinutes: 15, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier CARD_TXN of same card_id in 15m window (excludes current). 0 if none.",
	},
	{
		Name: "f.cash_count_60m", EventTypes: []EventType{EvMFSCashout},
		GroupKey: "event.customer.id", WindowMinutes: 60, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier MFS_CASHOUT of same customer.id in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.cash_max_45m", EventTypes: []EventType{EvMFSCashout},
		GroupKey: "event.account_id", WindowMinutes: 45, Agg: AggMax, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Max event.amount among earlier MFS_CASHOUT of same account_id in 45m window (excludes current). Missing if none.",
	},
	{
		Name: "f.cashouts_10m", EventTypes: []EventType{EvMFSCashout},
		GroupKey: "event.account_id", WindowMinutes: 10, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier MFS_CASHOUT of same account_id in 10m window (excludes current). 0 if none.",
	},
	{
		Name: "f.cp_senders_30m", EventTypes: []EventType{EvTransfer},
		GroupKey: "event.counterparty.account_id", WindowMinutes: 30, Agg: AggDistinct, TargetField: "event.account_id",
		IncludeCurrent: true, EmptyIsNull: false,
		Description: "Distinct event.account_id count among TRANSFER to same counterparty.account_id in 30m window (includes current). 0 if none.",
	},
	{
		Name: "f.cust_amt_60m", EventTypes: []EventType{EvTransfer, EvLogin},
		GroupKey: "event.customer.id", WindowMinutes: 60, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Sum of event.amount over earlier TRANSFER or LOGIN of same customer.id in 60m window (events without amount skipped; excludes current). 0 if none.",
	},
	{
		Name: "f.dev_big_60m", EventTypes: []EventType{EvTransfer, EvMFSCashout},
		Filter: FilterAmountGte10000, GroupKey: "event.device_id", WindowMinutes: 60, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier TRANSFER or MFS_CASHOUT of same device_id with event.amount >= 10000 in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.dev_fail_30m", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.device_id", WindowMinutes: 30, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier LOGIN of same device_id with event.success == false in 30m window (excludes current). 0 if none.",
	},
	{
		Name: "f.dev_people_60m", EventTypes: []EventType{EvLogin, EvTransfer},
		GroupKey: "event.device_id", WindowMinutes: 60, Agg: AggDistinct, TargetField: "event.customer.id",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Distinct event.customer.id count among earlier LOGIN or TRANSFER of same device_id in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.devices_60m", EventTypes: []EventType{EvLogin},
		GroupKey: "event.customer.id", WindowMinutes: 60, Agg: AggDistinct, TargetField: "event.device_id",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Distinct event.device_id count among earlier LOGIN of same customer.id in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.failed_25m", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.customer.id", WindowMinutes: 25, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier failed LOGIN (success == false) of same customer.id in 25m window (excludes current). 0 if none.",
	},
	{
		Name: "f.failed_logins_20m", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.customer.id", WindowMinutes: 20, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier failed LOGIN (success == false) of same customer.id in 20m window (excludes current). 0 if none.",
	},
	{
		Name: "f.failed_logins_30m", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.customer.id", WindowMinutes: 30, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier failed LOGIN (success == false) of same customer.id in 30m window (excludes current). 0 if none.",
	},
	{
		Name: "f.failed_logins_45m", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.customer.id", WindowMinutes: 45, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier failed LOGIN (success == false) of same customer.id in 45m window (excludes current). 0 if none.",
	},
	{
		Name: "f.failed_logins_60m", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.customer.id", WindowMinutes: 60, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier failed LOGIN (success == false) of same customer.id in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.last_memo", EventTypes: []EventType{EvTransfer},
		GroupKey: "event.account_id", WindowMinutes: 0, Agg: AggLatest, TargetField: "event.memo",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "event.memo of the single latest earlier TRANSFER of same account_id. Missing if none or no memo.",
	},
	{
		Name: "f.last_out_memo", EventTypes: []EventType{EvTransfer, EvMFSCashout},
		GroupKey: "event.account_id", WindowMinutes: 0, Agg: AggLatest, TargetField: "event.memo",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "event.memo of the single latest earlier TRANSFER or MFS_CASHOUT of same account_id. Missing if none or no memo.",
	},
	{
		Name: "f.last_reset_method", EventTypes: []EventType{EvPasswordReset},
		GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggLatest, TargetField: "event.method",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "event.method of the single latest earlier PASSWORD_RESET of same customer.id. Missing if none or no method.",
	},
	{
		Name: "f.mins_since_device_change", EventTypes: []EventType{EvDeviceChange},
		GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggMinsSince,
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Whole minutes (rounded down) from latest earlier DEVICE_CHANGE of same customer.id to this event. Missing if none.",
	},
	{
		Name: "f.mins_since_fail", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessFalse, GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggMinsSince,
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Whole minutes (rounded down) from latest earlier failed LOGIN (success == false) of same customer.id to this event. Missing if none.",
	},
	{
		Name: "f.mins_since_login", EventTypes: []EventType{EvLogin},
		Filter: FilterSuccessTrue, GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggMinsSince,
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Whole minutes (rounded down) from latest earlier successful LOGIN (success == true) of same customer.id to this event. Missing if none.",
	},
	{
		Name: "f.mins_since_out", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 0, Agg: AggMinsSince,
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Whole minutes (rounded down) from latest earlier outgoing payment (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id to this event. Missing if none.",
	},
	{
		Name: "f.mins_since_reset", EventTypes: []EventType{EvPasswordReset},
		GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggMinsSince,
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Whole minutes (rounded down) from latest earlier PASSWORD_RESET of same customer.id to this event. Missing if none.",
	},
	{
		Name: "f.mins_since_sim_swap", EventTypes: []EventType{EvSimSwap},
		GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggMinsSince,
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Whole minutes (rounded down) from latest earlier SIM_SWAP of same customer.id to this event. Missing if none.",
	},
	{
		Name: "f.new_device", EventTypes: []EventType{EvDeviceChange},
		GroupKey: "event.customer.id", WindowMinutes: 0, Agg: AggLatest, TargetField: "event.new_device_id",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "event.new_device_id of the single latest earlier DEVICE_CHANGE of same customer.id. Missing if none or absent.",
	},
	{
		Name: "f.out_cnt_60m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 60, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_count_10m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 10, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 10m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_count_15m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 15, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 15m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_count_20m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 20, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 20m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_count_25m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 25, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 25m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_count_30m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 30, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 30m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_new_sum_90m", EventTypes: []EventType{EvTransfer},
		Filter: FilterCounterpartyNew, GroupKey: "event.account_id", WindowMinutes: 90, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Sum of event.amount over earlier TRANSFER of same account_id whose counterparty.first_seen is missing or null in 90m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_sum_30m_inc", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 30, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: true, EmptyIsNull: false,
		Description: "Sum of event.amount over outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 30m window (includes current). 0 if none.",
	},
	{
		Name: "f.out_sum_15m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 15, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Sum of event.amount over earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 15m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_sum_30m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 30, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Sum of event.amount over earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 30m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_sum_60m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 60, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Sum of event.amount over earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 60m window (excludes current). 0 if none.",
	},
	{
		Name: "f.out_sum_90m", EventTypes: outgoingTypes,
		GroupKey: "event.account_id", WindowMinutes: 90, Agg: AggSum, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Sum of event.amount over earlier outgoing payments (TRANSFER, MFS_CASHOUT, CARD_TXN, BILL_PAY) of same account_id in 90m window (excludes current). 0 if none.",
	},
	{
		Name: "f.payers_60m", EventTypes: []EventType{EvTransfer},
		GroupKey: "event.counterparty.account_id", WindowMinutes: 60, Agg: AggDistinct, TargetField: "event.account_id",
		IncludeCurrent: true, EmptyIsNull: false,
		Description: "Distinct event.account_id count among TRANSFER to same counterparty.account_id in 60m window (includes current). 0 if none.",
	},
	{
		Name: "f.senders_15m", EventTypes: []EventType{EvTransfer},
		GroupKey: "event.counterparty.account_id", WindowMinutes: 15, Agg: AggDistinct, TargetField: "event.account_id",
		IncludeCurrent: true, EmptyIsNull: false,
		Description: "Distinct event.account_id count among TRANSFER to same counterparty.account_id in 15m window (includes current). 0 if none.",
	},
	{
		Name: "f.senders_to_cp_60m", EventTypes: []EventType{EvTransfer},
		GroupKey: "event.counterparty.account_id", WindowMinutes: 60, Agg: AggDistinct, TargetField: "event.account_id",
		IncludeCurrent: true, EmptyIsNull: false,
		Description: "Distinct event.account_id count among TRANSFER to same counterparty.account_id in 60m window (includes current). 0 if none.",
	},
	{
		Name: "f.small_card_10m", EventTypes: []EventType{EvCardTxn},
		Filter: FilterAmountLte100, GroupKey: "event.card_id", WindowMinutes: 10, Agg: AggCount,
		IncludeCurrent: false, EmptyIsNull: false,
		Description: "Count of earlier CARD_TXN of same card_id with event.amount <= 100 in 10m window (excludes current). 0 if none.",
	},
	{
		Name: "f.tr_max_60m", EventTypes: []EventType{EvTransfer},
		GroupKey: "event.account_id", WindowMinutes: 60, Agg: AggMax, TargetField: "event.amount",
		IncludeCurrent: false, EmptyIsNull: true,
		Description: "Max event.amount among earlier TRANSFER of same account_id in 60m window (excludes current). Missing if none.",
	},
}

var featureByName = func() map[string]FeatureSpec {
	m := make(map[string]FeatureSpec, len(featureSpecs))
	for _, s := range featureSpecs {
		m[s.Name] = s
	}
	return m
}()

// IsFeature reports whether a name is a defined feature of RL §2.
func IsFeature(name string) bool {
	_, ok := featureByName[name]
	return ok
}

// FeatureSpecFor returns the spec of a defined feature.
func FeatureSpecFor(name string) (FeatureSpec, bool) {
	s, ok := featureByName[name]
	return s, ok
}

// AllFeatureSpecs returns a copy of all 49 defined RL §2 feature specs.
func AllFeatureSpecs() []FeatureSpec {
	out := make([]FeatureSpec, len(featureSpecs))
	copy(out, featureSpecs)
	return out
}

// AllFeatureNames lists every feature keyword, sorted.
func AllFeatureNames() []string {
	out := make([]string, 0, len(featureSpecs))
	for _, s := range featureSpecs {
		out = append(out, s.Name)
	}
	sortStrings(out)
	return out
}

// FeaturePhrases returns every feature keyword entry, for the compiler.
func FeaturePhrases() []keyword {
	out := make([]keyword, 0, len(featureSpecs))
	for _, s := range featureSpecs {
		out = append(out, keyword{Name: s.Name, Kind: FactFeature, Phrases: featurePhrases[s.Name]})
	}
	return out
}

// BuiltinPhrases returns the built-in fact entries, for the compiler.
func BuiltinPhrases() []keyword { return builtinFacts }

// EventFieldPhrases returns the event field entries, for the compiler.
func EventFieldPhrases() []keyword { return eventFields }

// AllPhrases returns every keyword table entry.
//
// The compiler matches the longest phrase at a position, so the entries are
// ordered longest-first: "the number of outgoing payments ... in the 10
// minutes" must be tried before a shorter fragment that might match inside
// it.
func AllPhrases() []keyword {
	all := make([]keyword, 0, len(featureSpecs)+len(builtinFacts)+len(eventFields))
	all = append(all, FeaturePhrases()...)
	all = append(all, builtinFacts...)
	all = append(all, eventFields...)
	for i := 1; i < len(all); i++ {
		for j := i; j > 0 && phraseLen(all[j].Phrases) > phraseLen(all[j-1].Phrases); j-- {
			all[j], all[j-1] = all[j-1], all[j]
		}
	}
	return all
}

// phraseLen returns the length of the longest phrase of a keyword.
func phraseLen(phrases []string) int {
	m := 0
	for _, p := range phrases {
		if len(p) > m {
			m = len(p)
		}
	}
	return m
}

// NormalisePhrase lower-cases a phrase and collapses whitespace.
func NormalisePhrase(s string) string {
	s = FoldCase(s)
	var b strings.Builder
	b.Grow(len(s))
	prevSpace := false
	for _, r := range s {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			if !prevSpace {
				b.WriteRune(' ')
				prevSpace = true
			}
			continue
		}
		prevSpace = false
		b.WriteRune(r)
	}
	return strings.TrimSpace(b.String())
}
