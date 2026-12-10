package domain

// featurePhrases is the desk's vocabulary for each feature: the ways a rule's
// English can name it.
//
// It is kept apart from featureSpecs (which describes what a feature MEANS)
// because the two change for different reasons. The semantics are fixed by the
// keyword table; the wording is what the desk varies from rule to rule.
//
// The phrases name only the fact. The comparison that follows -- "2 or more",
// "60 minutes ago or less" -- is part of the rule, not part of the name, so it
// must NOT appear here. A phrase that swallowed its own comparison would leave
// the parser with no operator to read.
//
// The window is likewise part of the rule when it is stated in the sentence
// ("... in the 45 minutes before this event"), and the compiler matches the
// windowed shape separately. The phrases below are therefore the *distinctive
// middle words* of each feature: what is counted, and whose.
var featurePhrases = map[string][]string{
	// --- outgoing payments, by account -------------------------------------
	//
	// The counts and sums are matched by the windowed path, where the
	// window in the sentence selects the feature. Their bare names are
	// therefore ambiguous across the table's windows and must not be matched
	// by the general phrase matcher.
	"f.out_count_10m":   {},
	"f.out_count_15m":   {},
	"f.out_count_20m":   {},
	"f.out_count_25m":   {},
	"f.out_count_30m":   {},
	"f.out_cnt_60m":     {},
	"f.out_sum_15m":     {},
	"f.out_sum_30m":     {},
	"f.out_sum_60m":     {},
	"f.out_sum_90m":     {},
	"f.out_sum_30m_inc": {},
	"f.mins_since_out": {
		"the minutes since the latest outgoing payment from the same account",
		"the minutes since the last outgoing payment from the same account",
		"the minutes since the same account last made an outgoing payment",
	},
	"f.last_out_memo": {
		"the memo of the latest outgoing payment from the same account",
		"the memo of the latest transfer or cash-out from the same account",
		"the last outgoing payment's memo",
	},

	// --- failed logins, by customer ----------------------------------------
	"f.failed_logins_20m": {},
	"f.failed_logins_30m": {},
	"f.failed_logins_45m": {},
	"f.failed_logins_60m": {},
	"f.failed_25m":        {},
	"f.mins_since_fail": {
		"the minutes since the latest failed login by the same customer",
		"the minutes since the same customer last failed to log in",
	},

	// --- MFS cash-outs ------------------------------------------------------
	"f.agents_90m":     {},
	"f.cash_count_60m": {},
	"f.cash_max_45m":   {},
	"f.cashouts_10m":   {},

	// --- card payments, by card ---------------------------------------------
	"f.card_30m":       {},
	"f.card_cnt_5m":    {},
	"f.card_count_10m": {},
	"f.card_max_120m":  {},
	"f.card_max_30m":   {},
	"f.card_txn_15m":   {},
	"f.small_card_10m": {
		"the number of card payments of at most 100 Taka with the same card",
		"the number of small card payments with the same card",
		"the number of card payments of 100 Taka or less",
	},

	// --- bill payments, by account ------------------------------------------
	"f.bills_20m": {},

	// --- transfers ----------------------------------------------------------
	"f.tr_max_60m":      {},
	"f.out_new_sum_90m": {},
	"f.last_memo": {
		"the memo of the latest transfer from the same account",
		"the memo on the last transfer from the same account",
		"the last transfer's memo",
	},
	"f.cp_senders_30m":    {},
	"f.payers_60m":        {},
	"f.senders_15m":       {},
	"f.senders_to_cp_60m": {},

	// --- by customer --------------------------------------------------------
	"f.cust_amt_60m": {},
	"f.devices_60m": {
		"the number of different devices the same customer logged in from",
		"the number of different devices used by the same customer",
	},
	"f.mins_since_login": {
		"the minutes since the latest login by the same customer",
		"the minutes since the same customer last logged in",
	},
	"f.mins_since_reset": {
		"the minutes since the latest password reset by the same customer",
		"the minutes since the same customer last reset the password",
	},
	"f.last_reset_method": {
		"the method of the latest password reset by the same customer",
		"the method used in the last password reset by the same customer",
		"the last password reset's method",
	},

	// --- by device ----------------------------------------------------------
	"f.dev_big_60m": {
		"the number of transfers or cash-outs of 10000 Taka or more from the same device",
		"the number of big transfers or cash-outs from the same device",
		"the number of payments of at least 10000 Taka from the same device",
	},
	"f.dev_fail_30m": {
		"the number of failed logins from the same device",
		"the number of failed logins on the same device",
	},
	"f.dev_people_60m": {
		"the number of different customers who logged in or transferred from the same device",
		"the number of different customers on the same device",
		"the number of different people using the same device",
	},

	// --- device changes and SIM swaps ---------------------------------------
	"f.mins_since_device_change": {
		"the minutes since the latest device change by the same customer",
		"the minutes since the same customer last changed device",
	},
	"f.new_device": {
		"the new device from the latest device change by the same customer",
		"the new device of the most recent device change by the same customer",
		"the new device after the last device change",
	},
	"f.mins_since_sim_swap": {
		"the minutes since the latest SIM swap by the same customer",
		"the minutes since the same customer last swapped their SIM",
		"the customer's SIM was swapped",
	},
}
