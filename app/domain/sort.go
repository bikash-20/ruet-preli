package domain

import "sort"

// sortRules orders rules for evaluation: priority ascending, then id in
// ascending code-point order (RL §1.2).
func sortRules(rules []CompiledRule) {
	sort.SliceStable(rules, func(i, j int) bool {
		if rules[i].Priority != rules[j].Priority {
			return rules[i].Priority < rules[j].Priority
		}
		return rules[i].ID < rules[j].ID
	})
}

// sortStrings sorts a slice of strings ascending, in place.
func sortStrings(s []string) {
	sort.Strings(s)
}
