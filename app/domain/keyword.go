package domain

import "strings"

// The keyword table of RL §2, encoded for the compiler.
//
// Every fact a rule can read is one of three kinds:
//   - event.<path>   -- a field of the current event
//   - a built-in fact -- account.balance, txn.hour, ...
//   - f.<name>       -- a feature
//
// The compiler must recognise a rule's English and map it to exactly one
// keyword. The desk's promise (RL §1.7) is that "enough detail" is always given
// that exactly one keyword fits, so the table is matched longest-phrase-first
// against a normalised form of the text.

// FactKind distinguishes the three categories of fact.
type FactKind uint8

const (
	FactEvent FactKind = iota
	FactBuiltin
	FactFeature
)

// keyword describes one entry of the table.
type keyword struct {
	// Name is the canonical keyword, e.g. "f.out_count_10m".
	Name string
	// Kind is the category.
	Kind FactKind
	// Phrases are the ways the desk says it. Matching is case-insensitive and
	// on word boundaries.
	Phrases []string
}

// KeywordByName returns the canonical name for a keyword, and whether it
// exists. Event paths are resolved dynamically, so anything matching
// "event.<something>" is a known event field even if the current event lacks
// it (an absent field is simply missing).
func KeywordByName(name string) (string, bool) {
	if strings.HasPrefix(name, "event.") && len(name) > len("event.") {
		return name, true
	}
	if IsBuiltinFact(name) {
		return name, true
	}
	if IsFeature(name) {
		return name, true
	}
	return "", false
}

// ---------------------------------------------------------------------------
// Built-in facts
// ---------------------------------------------------------------------------

var builtinFacts = []keyword{
	{
		Name: "account.balance",
		Kind: FactBuiltin,
		Phrases: []string{
			"the available balance of the account",
			"the available balance in the account",
			"the available balance of the sending account",
			"the available balance of the account before this event",
			"the available balance",
			"the account balance",
			"the balance of the account",
			"the balance left in the account",
			"what is left to spend from the account",
		},
	},
	{
		Name: "txn.hour",
		Kind: FactBuiltin,
		Phrases: []string{
			"the hour of the day in Dhaka when this event happened",
			"the hour of the day this event happened",
			"" +
				"the hour in Dhaka when this happened",
			"the hour in Dhaka when the event happened",
			"the hour of the day",
			"the hour",
		},
	},
	{
		Name: "txn.geo_is_home",
		Kind: FactBuiltin,
		Phrases: []string{
			"the event happened in the customer's usual city",
			"the event was made in the customer's usual city",
			"the transaction happened in the customer's home city",
			"the event was made in the customer's home city",
			"it was made in the customer's usual city",
			"the geo is the customer's home geo",
			"it happened in the customer's usual city",
		},
	},
	{
		Name: "txn.amount_pct_of_monthly_avg",
		Kind: FactBuiltin,
		Phrases: []string{
			"the amount as a percentage of the customer's average monthly outgoing amount",
			"the amount as a percentage of the customer's monthly average",
			"the amount as a percentage of the average monthly outgoing amount",
			"the amount as a percentage of the customer's usual monthly spending",
			"the amount as a percentage of the monthly average",
			"the percentage of the average monthly outgoing amount",
			"the percentage of the customer's monthly average",
		},
	},
	{
		Name: "counterparty.is_new",
		Kind: FactBuiltin,
		Phrases: []string{
			"it is a transfer to a payee the customer has never paid before",
			"it is a transfer to a payee this customer has never paid before",
			"it is a transfer to a payee they have never paid before",
			"the customer has never paid this payee before",
			"the customer has never paid this payee",
			"the payee is new to the customer",
			"the payee is one the customer has never paid before",
			"the customer has never paid the payee before",
			"the payee has never been paid by the customer",
			"it is a transfer to a new payee",
			"the payee is new",
			"a new payee",
		},
	},
	{
		Name: "counterparty.first_seen_days",
		Kind: FactBuiltin,
		Phrases: []string{
			"the number of days since the customer first paid this payee",
			"how many days ago the customer first paid this payee",
			"the days since the customer first paid this payee",
			"the number of days ago the customer first paid this payee",
			"the number of days since the customer first paid this payee",
			"how many days since the customer first paid this payee",
			"how many days ago the customer first paid the payee",
			"how many days ago the customer first paid this payee",
			"the days since the customer first paid the payee",
		},
	},
	{
		Name: "counterparty.confirmed_fraud",
		Kind: FactBuiltin,
		Phrases: []string{
			"the payee has been confirmed as a fraudster by the analysts",
			"the payee was confirmed as a fraudster by the analysts",
			"the analysts have confirmed this payee as a fraudster",
			"the payee is a confirmed fraudster",
			"the payee is confirmed fraud",
			"the payee is a confirmed fraudster",
			"the payee was confirmed as a fraudster",
			"the payee has been confirmed as fraud",
			"the payee is confirmed as a fraudster",
		},
	},
	{
		Name: "counterparty.mins_since_beneficiary_add",
		Kind: FactBuiltin,
		Phrases: []string{
			"the minutes since the customer last added this payee as a beneficiary",
			"the number of minutes since the customer last added this payee as a beneficiary",
			"the minutes since the customer added this payee as a beneficiary",
			"how many minutes since the customer last added this payee as a beneficiary",
			"the minutes since the customer added this payee as a beneficiary",
			"the minutes since the payee was added as a beneficiary",
		},
	},
}

// ---------------------------------------------------------------------------
// Event fields
// ---------------------------------------------------------------------------

var eventFields = []keyword{
	{Name: "event.type", Kind: FactEvent, Phrases: []string{
		"the type of this event", "the event type",
	}},
	{Name: "event.amount", Kind: FactEvent, Phrases: []string{
		"the amount", "the transaction amount", "the transferred amount",
	}},
	{Name: "event.account_id", Kind: FactEvent, Phrases: []string{
		"the sending account", "the account the money is sent from",
		"the customer's own account", "the account used",
	}},
	{Name: "event.customer.id", Kind: FactEvent, Phrases: []string{
		"the customer", "the customer's id", "the customer id",
	}},
	{Name: "event.customer.segment", Kind: FactEvent, Phrases: []string{
		"the customer's segment", "the customer segment", "the segment",
	}},
	{Name: "event.customer.age_band", Kind: FactEvent, Phrases: []string{
		"the customer's age band", "the customer age band", "the age band",
	}},
	{Name: "event.customer.account_age_days", Kind: FactEvent, Phrases: []string{
		"the age of the account in days", "the account age in days",
		"the account's age in days",
	}},
	{Name: "event.customer.last_active_days", Kind: FactEvent, Phrases: []string{
		"the days since the customer was last active",
		"the number of days since the customer was last active",
	}},
	{Name: "event.customer.avg_monthly_out", Kind: FactEvent, Phrases: []string{
		"the customer's average monthly outgoing amount",
		"the customer's average monthly outgoing",
		"the average monthly outgoing amount",
		"the average monthly outgoing",
		"the customer's usual monthly outgoing amount",
		"the customer's average monthly spend",
	}},
	{Name: "event.customer.home_geo", Kind: FactEvent, Phrases: []string{
		"the customer's usual city", "the customer's home city",
		"the customer's home district", "the customer's usual district",
	}},
	{Name: "event.geo", Kind: FactEvent, Phrases: []string{
		"the city where this event was made", "where this event was made",
		"the place this event was made", "the location of this event",
		"the geo of this event", "the city of the event", "the city",
	}},
	{Name: "event.device_id", Kind: FactEvent, Phrases: []string{
		"the device used", "the device this was made from", "the device",
	}},
	{Name: "event.rail", Kind: FactEvent, Phrases: []string{
		"the transfer rail", "the rail", "the transfer was sent by",
	}},
	{Name: "event.memo", Kind: FactEvent, Phrases: []string{
		"the memo", "the memo written by the customer",
		"the note written by the customer", "the message written by the customer",
	}},
	{Name: "event.counterparty.account_id", Kind: FactEvent, Phrases: []string{
		"the payee's account", "the payee account", "the receiving account",
		"the account of the payee",
	}},
	{Name: "event.counterparty.bank", Kind: FactEvent, Phrases: []string{
		"the payee's bank", "the payee bank",
	}},
	{Name: "event.counterparty.name", Kind: FactEvent, Phrases: []string{
		"the payee's name", "the payee name",
	}},
	{Name: "event.counterparty.first_seen", Kind: FactEvent, Phrases: []string{
		"the date the customer first paid this payee",
		"the date this customer first paid the payee",
		"the first time the customer paid this payee",
	}},
	{Name: "event.agent_id", Kind: FactEvent, Phrases: []string{
		"the agent who paid out the cash", "the MFS agent",
		"the mobile financial services agent", "the agent",
	}},
	{Name: "event.card_id", Kind: FactEvent, Phrases: []string{
		"the card used", "the card",
	}},
	{Name: "event.merchant.id", Kind: FactEvent, Phrases: []string{
		"the merchant", "the merchant's id",
	}},
	{Name: "event.merchant.category", Kind: FactEvent, Phrases: []string{
		"the merchant's category", "the merchant category",
		"what the merchant sells", "the category of the merchant",
	}},
	{Name: "event.merchant.country", Kind: FactEvent, Phrases: []string{
		"the merchant's country", "the merchant country",
	}},
	{Name: "event.entry_mode", Kind: FactEvent, Phrases: []string{
		"how the card was used", "the entry mode", "the card entry mode",
	}},
	{Name: "event.biller_category", Kind: FactEvent, Phrases: []string{
		"the kind of bill", "the biller's category", "the bill category",
		"the biller category",
	}},
	{Name: "event.source", Kind: FactEvent, Phrases: []string{
		"who paid the salary", "the salary payer", "the source",
	}},
	{Name: "event.source_country", Kind: FactEvent, Phrases: []string{
		"where the remittance came from", "the remittance's source country",
		"the source country",
	}},
	{Name: "event.success", Kind: FactEvent, Phrases: []string{
		"whether the login worked", "whether the login succeeded",
		"the login succeeded", "the login worked",
	}},
	{Name: "event.old_device_id", Kind: FactEvent, Phrases: []string{
		"the device before the change", "the old device",
		"the previous device",
	}},
	{Name: "event.new_device_id", Kind: FactEvent, Phrases: []string{
		"the device after the change", "the new device",
	}},
	{Name: "event.method", Kind: FactEvent, Phrases: []string{
		"how the password was reset", "the reset method",
		"the password reset method",
	}},
	{Name: "event.beneficiary.account_id", Kind: FactEvent, Phrases: []string{
		"the account added as a beneficiary", "the beneficiary account",
		"the saved payee's account",
	}},
	{Name: "event.beneficiary.bank", Kind: FactEvent, Phrases: []string{
		"the saved payee's bank", "the beneficiary's bank",
	}},
	{Name: "event.beneficiary.name", Kind: FactEvent, Phrases: []string{
		"the saved payee's name", "the beneficiary's name",
	}},
	{Name: "event.ref_seq", Kind: FactEvent, Phrases: []string{
		"the seq of the earlier event the verdict is about",
		"the seq of the event the verdict is about",
	}},
	{Name: "event.verdict", Kind: FactEvent, Phrases: []string{
		"the verdict", "the analysts' verdict",
	}},
}
