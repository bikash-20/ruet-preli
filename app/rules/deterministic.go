package rules

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"nightwatch/domain"
)

// compileDeterministic parses a single natural-English rule text into its
// Condition, Outcome, and Stop flag without any network call.
func compileDeterministic(ruleID, text string) (domain.Condition, domain.Outcome, bool, error) {
	po, err := extractOutcome(text)
	if err != nil {
		return domain.Condition{}, domain.Outcome{}, false, &CompileError{RuleID: ruleID, Msg: err.Error()}
	}
	cond, err := parseConditionClause(po.ConditionText)
	if err != nil {
		return domain.Condition{}, domain.Outcome{}, false, &CompileError{RuleID: ruleID, Msg: err.Error()}
	}
	return cond, po.Outcome, po.Stop, nil
}

// CompileText compiles a condition or full rule text deterministically (used in
// unit tests and synthetic suites).
func CompileText(text string) (domain.Condition, error) {
	if po, err := extractOutcome(text); err == nil {
		return parseConditionClause(po.ConditionText)
	}
	return parseConditionClause(cleanConditionShell(text))
}

var (
	reNotPrefix      = regexp.MustCompile(`(?i)^it\s+is\s+not\s+the\s+case\s+that\s+(.+)$`)
	reAllColonPrefix = regexp.MustCompile(`(?i)^(?:all\s+of\s+(?:these|the\s+following)|(?:two|three|four|five|six|seven|eight|nine|ten|\d+)\s+(?:things|conditions)(?:\s+(?:come\s+together|hold|are\s+true|must\s+hold|apply))?)\s*:\s*(.+)$`)
	reAnyColonPrefix = regexp.MustCompile(`(?i)^(?:any\s+(?:one\s+)?of\s+(?:these|the\s+following)|at\s+least\s+one\s+of\s+(?:these|the\s+following))\s*:\s*(.+)$`)
	reEmptyAll       = regexp.MustCompile(`(?i)all\s+of\s+an\s+empty\s+list\s+of\s+conditions`)
	reEmptyAny       = regexp.MustCompile(`(?i)any\s+(?:one\s+)?of\s+an\s+empty\s+list\s+of\s+conditions`)
	reBothPrefix     = regexp.MustCompile(`(?i)^both\s+(.+)$`)
	reEitherPrefix   = regexp.MustCompile(`(?i)^either\s+(.+)$`)
	reOnTopOf        = regexp.MustCompile(`(?i),?\s+and\s+on\s+top\s+of\s+(?:both\s+of\s+those|all\s+of\s+those|that)\s+`)
	reNumberInText   = regexp.MustCompile(`(?:^|[^a-zA-Z0-9_])(-?\d+)(?:$|[^a-zA-Z0-9_])`)
	reWindowMinutes  = regexp.MustCompile(`(?i)\b(?:in\s+the\s+(?:last\s+|past\s+)?)?(\d+)\s+minutes?\s+(?:before|prior\s+to)\b|\bin\s+the\s+(?:last|past)\s+(\d+)\s+minutes?\b`)
	reQuotedString   = regexp.MustCompile(`"((?:[^"\\]|\\.)*)"`)
	reTypedString    = regexp.MustCompile(`(?i)\bthe\s+string\s+"((?:[^"\\]|\\.)*)"`)
	reTypedNumber    = regexp.MustCompile(`(?i)\bthe\s+number\s+(-?\d+)\b`)
	reContainsAny    = regexp.MustCompile(`(?i)\bcontains?\s+any\s+of\s+(?:these|the\s+following)(?:\s*,\s*ignoring\s+case)?\s*:\s*(.+)$`)
	reNotIn          = regexp.MustCompile(`(?i)\bis\s+none\s+of(?:\s+(?:these|the\s+following)\s*:?)?\s*(.+)$`)
	reIn             = regexp.MustCompile(`(?i)\bis\s+one\s+of(?:\s+(?:these|the\s+following)\s*:?)?\s*(.+)$`)
	reIsMissing      = regexp.MustCompile(`(?i)\bis\s+(?:missing\s+or\s+null|null\s+or\s+missing|missing|null)\s*$`)
	reNeq            = regexp.MustCompile(`(?i)\b(?:is\s+not\s+equal\s+to|does\s+not\s+equal|is\s+something\s+other\s+than)\s+(.+)$`)
	reEqExplicit     = regexp.MustCompile(`(?i)\b(?:is\s+equal\s+to|equals)\s+(.+)$`)
)

func parseConditionClause(raw string) (domain.Condition, error) {
	s := strings.TrimSpace(raw)
	s = strings.TrimRight(s, ".;, ")
	s = stripOuterParens(s)
	if s == "" {
		return domain.Condition{}, fmt.Errorf("empty condition clause")
	}

	// Empty condition lists (RL §1.7).
	if reEmptyAll.MatchString(s) {
		return domain.Condition{Kind: domain.CondAll, Children: []domain.Condition{}}, nil
	}
	if reEmptyAny.MatchString(s) {
		return domain.Condition{Kind: domain.CondAny, Children: []domain.Condition{}}, nil
	}

	// Negation: "it is not the case that ..." (RL §1.7: covers the full group following it).
	if m := reNotPrefix.FindStringSubmatch(s); m != nil {
		sub, err := parseConditionClause(m[1])
		if err != nil {
			return domain.Condition{}, err
		}
		return domain.Condition{Kind: domain.CondNot, Children: []domain.Condition{sub}}, nil
	}

	// Explicit colon-introduced ALL group ("all of these: ...", "three things come together: ...").
	if m := reAllColonPrefix.FindStringSubmatch(s); m != nil {
		parts := splitListClauses(m[1], "and")
		children := make([]domain.Condition, 0, len(parts))
		for _, p := range parts {
			ch, err := parseConditionClause(p)
			if err != nil {
				return domain.Condition{}, err
			}
			children = append(children, ch)
		}
		return domain.Condition{Kind: domain.CondAll, Children: children}, nil
	}

	// Explicit colon-introduced ANY group ("any one of these: ...").
	if m := reAnyColonPrefix.FindStringSubmatch(s); m != nil {
		parts := splitListClauses(m[1], "or")
		children := make([]domain.Condition, 0, len(parts))
		for _, p := range parts {
			ch, err := parseConditionClause(p)
			if err != nil {
				return domain.Condition{}, err
			}
			children = append(children, ch)
		}
		return domain.Condition{Kind: domain.CondAny, Children: children}, nil
	}

	// Normalize "and on top of both of those <X>" into ", and <X>" at top level.
	if reOnTopOf.MatchString(s) {
		normalized := reOnTopOf.ReplaceAllString(s, ", and ")
		parts := splitTopLevelConjunction(normalized, "and")
		if len(parts) > 1 {
			children := make([]domain.Condition, 0, len(parts))
			for _, p := range parts {
				ch, err := parseConditionClause(p)
				if err != nil {
					return domain.Condition{}, err
				}
				children = append(children, ch)
			}
			return domain.Condition{Kind: domain.CondAll, Children: children}, nil
		}
	}

	// Check for top-level "and" splits (respecting "either ... or ...", "both ... and ...",
	// quotes, parens, and list clauses).
	if parts := splitTopLevelConjunction(s, "and"); len(parts) > 1 {
		children := make([]domain.Condition, 0, len(parts))
		for _, p := range parts {
			ch, err := parseConditionClause(p)
			if err != nil {
				return domain.Condition{}, err
			}
			children = append(children, ch)
		}
		return domain.Condition{Kind: domain.CondAll, Children: children}, nil
	}

	// Explicit "both A and B".
	if m := reBothPrefix.FindStringSubmatch(s); m != nil {
		parts := splitTopLevelConjunction(m[1], "and")
		if len(parts) > 1 {
			children := make([]domain.Condition, 0, len(parts))
			for _, p := range parts {
				ch, err := parseConditionClause(p)
				if err != nil {
					return domain.Condition{}, err
				}
				children = append(children, ch)
			}
			return domain.Condition{Kind: domain.CondAll, Children: children}, nil
		}
	}

	// Explicit "either A or B".
	if m := reEitherPrefix.FindStringSubmatch(s); m != nil {
		parts := splitTopLevelConjunction(m[1], "or")
		if len(parts) > 1 {
			children := make([]domain.Condition, 0, len(parts))
			for _, p := range parts {
				ch, err := parseConditionClause(p)
				if err != nil {
					return domain.Condition{}, err
				}
				children = append(children, ch)
			}
			return domain.Condition{Kind: domain.CondAny, Children: children}, nil
		}
	}

	// Top-level "or" splits (avoiding "or more" / "or less" / "or null" / "or older" / "or bill payments" / "or MFS cash-outs").
	if parts := splitTopLevelConjunction(s, "or"); len(parts) > 1 {
		children := make([]domain.Condition, 0, len(parts))
		for _, p := range parts {
			ch, err := parseConditionClause(p)
			if err != nil {
				return domain.Condition{}, err
			}
			children = append(children, ch)
		}
		return domain.Condition{Kind: domain.CondAny, Children: children}, nil
	}

	return parseAtomicLeaf(s)
}

func stripOuterParens(s string) string {
	for len(s) >= 2 && s[0] == '(' && s[len(s)-1] == ')' {
		depth := 0
		balanced := true
		for i := 0; i < len(s)-1; i++ {
			if s[i] == '(' {
				depth++
			} else if s[i] == ')' {
				depth--
				if depth == 0 {
					balanced = false
					break
				}
			}
		}
		if !balanced {
			break
		}
		s = strings.TrimSpace(s[1 : len(s)-1])
	}
	return s
}

// splitListClauses splits a colon-introduced list like "A, B, and either C or D"
// respecting nested "either ... or ...", "both ... and ...", quotes, and parens.
func splitListClauses(s, conj string) []string {
	var parts []string
	var cur strings.Builder
	inQuote := false
	parenDepth := 0
	eitherDepth := 0
	bothDepth := 0
	inListExpr := false

	lower := strings.ToLower(s)
	n := len(s)
	for i := 0; i < n; {
		ch := s[i]
		if ch == '"' && (i == 0 || s[i-1] != '\\') {
			inQuote = !inQuote
			cur.WriteByte(ch)
			i++
			continue
		}
		if inQuote {
			cur.WriteByte(ch)
			i++
			continue
		}
		if ch == '(' {
			parenDepth++
			cur.WriteByte(ch)
			i++
			continue
		}
		if ch == ')' && parenDepth > 0 {
			parenDepth--
			cur.WriteByte(ch)
			i++
			continue
		}
		if parenDepth > 0 {
			cur.WriteByte(ch)
			i++
			continue
		}

		// Track "either ... or ..." and "both ... and ..." so we don't split inside them.
		if isWordAt(lower, i, "either") {
			eitherDepth++
		} else if isWordAt(lower, i, "both") {
			bothDepth++
		} else if isWordAt(lower, i, "is one of") || isWordAt(lower, i, "is none of") || isWordAt(lower, i, "contains any of") {
			inListExpr = true
		}

		if eitherDepth == 0 && bothDepth == 0 && !inListExpr {
			// Check for ", and " or ", or " or "; " or ", " at top level.
			if ch == ';' {
				if p := strings.TrimSpace(cur.String()); p != "" {
					parts = append(parts, p)
				}
				cur.Reset()
				i++
				continue
			}
			if ch == ',' {
				// Look ahead for optional ", and " / ", or "
				rest := strings.TrimLeft(lower[i+1:], " \t")
				skip := (len(lower[i+1:]) - len(rest)) + 1
				if strings.HasPrefix(rest, conj+" ") && !isModifierPhrase(rest) {
					if p := strings.TrimSpace(cur.String()); p != "" {
						parts = append(parts, p)
					}
					cur.Reset()
					i += skip + len(conj) + 1
					continue
				}
				// Plain comma between clauses in a colon list:
				if p := strings.TrimSpace(cur.String()); p != "" {
					parts = append(parts, p)
				}
				cur.Reset()
				i++
				continue
			}
		}

		// Close nested either/both when matching conjunction passes.
		if eitherDepth > 0 && isWordAt(lower, i, "or") && !isOrModifier(lower, i) {
			eitherDepth--
		}
		if bothDepth > 0 && isWordAt(lower, i, "and") {
			bothDepth--
		}

		cur.WriteByte(ch)
		i++
	}
	if p := strings.TrimSpace(cur.String()); p != "" {
		// Trim leading conjunction if present.
		pl := strings.ToLower(p)
		if strings.HasPrefix(pl, conj+" ") {
			p = strings.TrimSpace(p[len(conj)+1:])
		}
		parts = append(parts, p)
	}
	return parts
}

// splitTopLevelConjunction splits s on top-level "and" or "or", ignoring
// occurrences inside quotes, parentheses, "either ... or ...", "both ... and ...",
// list expressions, or idiomatic modifiers ("or more", "or less", "or null",
// "transfers or MFS cash-outs", "logins or transfers", etc.).
func splitTopLevelConjunction(s, conj string) []string {
	var parts []string
	var cur strings.Builder
	inQuote := false
	parenDepth := 0
	eitherDepth := 0
	bothDepth := 0
	inListExpr := false

	lower := strings.ToLower(s)
	n := len(s)
	for i := 0; i < n; {
		ch := s[i]
		if ch == '"' && (i == 0 || s[i-1] != '\\') {
			inQuote = !inQuote
			cur.WriteByte(ch)
			i++
			continue
		}
		if inQuote {
			cur.WriteByte(ch)
			i++
			continue
		}
		if ch == '(' {
			parenDepth++
			cur.WriteByte(ch)
			i++
			continue
		}
		if ch == ')' && parenDepth > 0 {
			parenDepth--
			cur.WriteByte(ch)
			i++
			continue
		}
		if parenDepth > 0 {
			cur.WriteByte(ch)
			i++
			continue
		}

		if isWordAt(lower, i, "either") {
			eitherDepth++
		} else if isWordAt(lower, i, "both") {
			bothDepth++
		} else if isWordAt(lower, i, "is one of") || isWordAt(lower, i, "is none of") || isWordAt(lower, i, "contains any of") {
			inListExpr = true
		}

		// Close nested either/both when opposite conjunction appears.
		if conj == "and" && eitherDepth > 0 && isWordAt(lower, i, "or") && !isOrModifier(lower, i) {
			eitherDepth--
		}
		if conj == "or" && bothDepth > 0 && isWordAt(lower, i, "and") {
			bothDepth--
		}

		if eitherDepth == 0 && bothDepth == 0 && isWordAt(lower, i, conj) {
			if inListExpr {
				// List items can be separated by "and"/"or" (e.g. `"A", "B" or "C"`).
				// A new clause begins after a list when the token after the conjunction
				// starts a clause subject ("the ", "it ", "it's ", "this ", "their ", "either ", "both ", "whether ", "all ", "any ").
				afterConj := strings.TrimLeft(lower[i+len(conj):], " \t")
				if !startsNewClause(afterConj) {
					cur.WriteByte(ch)
					i++
					continue
				}
				inListExpr = false
			}
			if conj == "or" && isOrModifier(lower, i) {
				cur.WriteByte(ch)
				i++
				continue
			}
			if conj == "and" && isAndModifier(lower, i) {
				cur.WriteByte(ch)
				i++
				continue
			}
			p := strings.TrimSpace(strings.TrimRight(cur.String(), ",; "))
			if p != "" {
				parts = append(parts, p)
			}
			cur.Reset()
			i += len(conj)
			// Skip trailing whitespace.
			for i < n && (s[i] == ' ' || s[i] == '\t') {
				i++
			}
			continue
		}

		cur.WriteByte(ch)
		i++
	}
	if p := strings.TrimSpace(cur.String()); p != "" {
		parts = append(parts, p)
	}
	return parts
}

func isWordAt(lower string, i int, word string) bool {
	if i+len(word) > len(lower) {
		return false
	}
	if lower[i:i+len(word)] != word {
		return false
	}
	if i > 0 && isAlphaNum(lower[i-1]) {
		return false
	}
	end := i + len(word)
	if end < len(lower) && isAlphaNum(lower[end]) {
		return false
	}
	return true
}

func isAlphaNum(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= '0' && b <= '9') || b == '_'
}

func isModifierPhrase(rest string) bool {
	for _, p := range []string{"or more", "or less", "or null", "or missing", "or older", "or above"} {
		if strings.HasPrefix(rest, p) {
			return true
		}
	}
	return false
}

// isOrModifier returns true when "or" at index i is part of a value/noun phrase
// rather than a boolean disjunction between two conditions.
func isOrModifier(lower string, i int) bool {
	after := strings.TrimLeft(lower[i+2:], " \t")
	for _, p := range []string{
		"more", "less", "null", "missing", "older", "above", "below",
		"mfs cash-out", "mfs cashout", "cash-out", "cashout", "bill payment", "card payment",
		"login", "transfer", "district", "fewer", "higher", "lower",
	} {
		if strings.HasPrefix(after, p) {
			return true
		}
	}
	// Check prefix right before "or" for noun pairs like "transfers or ...", "logins or ...", "missing or ...".
	before := strings.TrimRight(lower[:i], " \t")
	for _, p := range []string{"transfers", "transfer", "logins", "login", "missing", "null", "city", "60", "mfs cash-outs", "card payments"} {
		if strings.HasSuffix(before, p) {
			return true
		}
	}
	return false
}

func startsNewClause(after string) bool {
	for _, p := range []string{
		"the ", "it ", "it's ", "it’s ", "this ", "their ", "there ",
		"either ", "both ", "whether ", "all ", "any ", "how ", "a ", "an ",
		"no ", "not ", "on top of ",
	} {
		if strings.HasPrefix(after, p) {
			return true
		}
	}
	return false
}

func isAndModifier(lower string, i int) bool {
	// Avoid splitting "transfers and logins" inside a feature description.
	before := strings.TrimRight(lower[:i], " \t")
	after := strings.TrimLeft(lower[i+3:], " \t")
	if strings.HasSuffix(before, "transfers") && strings.HasPrefix(after, "logins") {
		return true
	}
	if strings.HasSuffix(before, "logins") && strings.HasPrefix(after, "transfers") {
		return true
	}
	return false
}

// parseAtomicLeaf converts a single spoken condition clause into a domain.Condition leaf.
func parseAtomicLeaf(s string) (domain.Condition, error) {
	s = strings.TrimSpace(s)
	lower := strings.ToLower(s)

	// 1. Check contains_any ("... contains any of these, ignoring case: ...").
	if m := reContainsAny.FindStringSubmatchIndex(s); m != nil {
		subject := strings.TrimSpace(s[:m[0]])
		rhs := strings.TrimSpace(s[m[2]:m[3]])
		fact := resolveFactFromPhrase(subject, lower)
		arr := parseListValues(rhs, true)
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpContainsAny, Value: domain.Arr(arr...)}, nil
	}

	// 2. Check not_in ("... is none of ...").
	if m := reNotIn.FindStringSubmatchIndex(s); m != nil {
		subject := strings.TrimSpace(s[:m[0]])
		rhs := strings.TrimSpace(s[m[2]:m[3]])
		fact := resolveFactFromPhrase(subject, lower)
		arr := parseListValues(rhs, false)
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpNotIn, Value: domain.Arr(arr...)}, nil
	}

	// 3. Check in ("... is one of ...").
	if m := reIn.FindStringSubmatchIndex(s); m != nil {
		subject := strings.TrimSpace(s[:m[0]])
		rhs := strings.TrimSpace(s[m[2]:m[3]])
		fact := resolveFactFromPhrase(subject, lower)
		arr := parseListValues(rhs, false)
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpIn, Value: domain.Arr(arr...)}, nil
	}

	// 4. Check is_missing ("... is missing or null").
	if m := reIsMissing.FindStringSubmatchIndex(s); m != nil {
		subject := strings.TrimSpace(s[:m[0]])
		fact := resolveFactFromPhrase(subject, lower)
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpIsMissing, Value: domain.Null()}, nil
	}

	// 5. Check explicit neq ("... is not equal to ..." / "... is something other than ...").
	if m := reNeq.FindStringSubmatchIndex(s); m != nil {
		subject := strings.TrimSpace(s[:m[0]])
		rhs := strings.TrimSpace(s[m[2]:m[3]])
		fact := resolveFactFromPhrase(subject, lower)
		val, ok := parseSingleLiteral(rhs, fact)
		if !ok {
			return domain.Condition{}, fmt.Errorf("cannot parse neq value %q in %q", rhs, s)
		}
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpNeq, Value: val}, nil
	}

	// 6. Check explicit eq ("... equals ..." / "... is equal to ...").
	if m := reEqExplicit.FindStringSubmatchIndex(s); m != nil {
		subject := strings.TrimSpace(s[:m[0]])
		rhs := strings.TrimSpace(s[m[2]:m[3]])
		fact := resolveFactFromPhrase(subject, lower)
		val, ok := parseSingleLiteral(rhs, fact)
		if !ok {
			return domain.Condition{}, fmt.Errorf("cannot parse eq value %q in %q", rhs, s)
		}
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpEq, Value: val}, nil
	}

	// 7. Check numeric comparison boundaries (RL §1.7: gte/lte/gt/lt).
	// Strip any window specification ("in the N minutes before...") before finding
	// the comparison threshold number, so window N is never mistaken for threshold!
	if cond, ok := parseNumericComparison(s, lower); ok {
		return cond, nil
	}

	// 8. Boolean & enum shorthand predicates (e.g. "it's a transfer to a payee
	// they have never paid before", "the payee is a confirmed fraudster",
	// "the transfer was sent by RTGS", "elderly customers", "aged 60 or more").
	if cond, ok := parseImplicitBooleanOrEnum(s, lower); ok {
		return cond, nil
	}

	return domain.Condition{}, fmt.Errorf("could not parse condition leaf %q", s)
}

var (
	reGtePost = regexp.MustCompile(`(?i)(-?\d+)\s*(?:taka|minutes?\s+ago|minutes?|days?\s+ago|days?|times?|%|percent|outgoing\s+payments?|payments?|transfers?|card\s+payments?|bill\s+payments?|cash-?outs?|agents?|senders?|devices?|customers?|people)?\s+or\s+more\b`)
	reGtePre  = regexp.MustCompile(`(?i)\b(?:at\s+least|no\s+less\s+than)\s+(-?\d+)\b`)
	reLtePost = regexp.MustCompile(`(?i)(-?\d+)\s*(?:taka|minutes?\s+ago|minutes?|days?\s+ago|days?|times?|%|percent|outgoing\s+payments?|payments?|transfers?|card\s+payments?|bill\s+payments?|cash-?outs?|agents?|senders?|devices?|customers?|people)?\s+or\s+less\b`)
	reLtePre  = regexp.MustCompile(`(?i)\b(?:no\s+more\s+than|at\s+most)\s+(-?\d+)\b`)
	reGtPre   = regexp.MustCompile(`(?i)\bmore\s+than\s+(-?\d+)\b`)
	reLtPre   = regexp.MustCompile(`(?i)\bless\s+than\s+(-?\d+)\b`)
)

func parseNumericComparison(s, lower string) (domain.Condition, bool) {
	// Skip "aged 60 or more" — that's an age_band enum ("60+"), not an integer comparison!
	if strings.Contains(lower, "aged 60 or more") || strings.Contains(lower, "age band") {
		return domain.Condition{}, false
	}

	// Mask out window expressions ("in the 45 minutes before...", "in the last 10 minutes")
	// and fixed filter constants ("of at least 10000", "of at most 100", "100 Taka or less" inside small_card)
	// ONLY for finding the primary comparison number.
	masked := reWindowMinutes.ReplaceAllString(s, " [WINDOW] ")
	// Mask fixed feature filter phrases so we don't confuse them with the rule threshold.
	masked = regexp.MustCompile(`(?i)\bof\s+(?:at\s+least\s+10000|10000\s+taka\s+or\s+more|at\s+most\s+100|100\s+taka\s+or\s+less)\b`).ReplaceAllString(masked, " [FILTER] ")

	type cand struct {
		op  domain.Operator
		num int64
	}
	var found *cand
	try := func(re *regexp.Regexp, op domain.Operator) {
		if found != nil {
			return
		}
		if m := re.FindStringSubmatch(masked); m != nil {
			if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
				found = &cand{op: op, num: n}
			}
		}
	}
	try(reGtePost, domain.OpGte)
	try(reGtePre, domain.OpGte)
	try(reLtePost, domain.OpLte)
	try(reLtePre, domain.OpLte)
	try(reGtPre, domain.OpGt)
	try(reLtPre, domain.OpLt)

	if found == nil {
		return domain.Condition{}, false
	}

	fact := resolveFactFromPhrase(s, lower)
	return domain.Condition{
		Kind:  domain.CondLeaf,
		Fact:  fact,
		Op:    found.op,
		Value: domain.Int(found.num),
	}, true
}

func parseImplicitBooleanOrEnum(s, lower string) (domain.Condition, bool) {
	// Built-in boolean facts
	if strings.Contains(lower, "never paid before") || strings.Contains(lower, "never paid this payee") ||
		strings.Contains(lower, "never paid the payee") || strings.Contains(lower, "new payee") ||
		strings.Contains(lower, "payee is new") {
		val := true
		if strings.Contains(lower, "not a new payee") || strings.Contains(lower, "is false") {
			val = false
		}
		return domain.Condition{Kind: domain.CondLeaf, Fact: "counterparty.is_new", Op: domain.OpEq, Value: domain.Bool(val)}, true
	}
	if strings.Contains(lower, "confirmed") && strings.Contains(lower, "fraud") {
		val := !strings.Contains(lower, "not confirmed") && !strings.Contains(lower, "is false")
		return domain.Condition{Kind: domain.CondLeaf, Fact: "counterparty.confirmed_fraud", Op: domain.OpEq, Value: domain.Bool(val)}, true
	}
	if (strings.Contains(lower, "home city") || strings.Contains(lower, "usual city") || strings.Contains(lower, "home district") || strings.Contains(lower, "home geo")) &&
		(strings.Contains(lower, "happened in") || strings.Contains(lower, "made in") || strings.Contains(lower, "outside") || strings.Contains(lower, "matches")) {
		val := !strings.Contains(lower, "outside") && !strings.Contains(lower, "not in") && !strings.Contains(lower, "is false")
		return domain.Condition{Kind: domain.CondLeaf, Fact: "txn.geo_is_home", Op: domain.OpEq, Value: domain.Bool(val)}, true
	}

	// Event type checks ("it is a transfer", "the event is a card payment", etc.)
	if evType, ok := matchEventTypeShorthand(lower); ok {
		return domain.Condition{Kind: domain.CondLeaf, Fact: "event.type", Op: domain.OpEq, Value: domain.Str(string(evType))}, true
	}

	// Enum shorthands: rail, segment, age_band, entry_mode
	if rail, ok := matchRail(lower); ok {
		return domain.Condition{Kind: domain.CondLeaf, Fact: "event.rail", Op: domain.OpEq, Value: domain.Str(rail)}, true
	}
	if seg, ok := matchSegment(lower); ok {
		return domain.Condition{Kind: domain.CondLeaf, Fact: "event.customer.segment", Op: domain.OpEq, Value: domain.Str(seg)}, true
	}
	if age, ok := matchAgeBand(lower); ok {
		return domain.Condition{Kind: domain.CondLeaf, Fact: "event.customer.age_band", Op: domain.OpEq, Value: domain.Str(age)}, true
	}
	if em, ok := matchEntryMode(lower); ok {
		return domain.Condition{Kind: domain.CondLeaf, Fact: "event.entry_mode", Op: domain.OpEq, Value: domain.Str(em)}, true
	}

	// Quoted string eq fallback ("the merchant category is \"GROCERY\"")
	if qs := reQuotedString.FindStringSubmatch(s); qs != nil {
		fact := resolveFactFromPhrase(s, lower)
		return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpEq, Value: domain.Str(unescapeQuotes(qs[1]))}, true
	}

	// Explicit "is <int>" (e.g. "the hour in Dhaka is 3")
	if m := regexp.MustCompile(`(?i)\bis\s+(-?\d+)\b`).FindStringSubmatch(s); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			fact := resolveFactFromPhrase(s, lower)
			return domain.Condition{Kind: domain.CondLeaf, Fact: fact, Op: domain.OpEq, Value: domain.Int(n)}, true
		}
	}

	return domain.Condition{}, false
}

func extractWindowMinutes(lower string) int {
	if m := reWindowMinutes.FindStringSubmatch(lower); m != nil {
		numStr := m[1]
		if numStr == "" {
			numStr = m[2]
		}
		if n, err := strconv.Atoi(numStr); err == nil {
			return n
		}
	}
	return 0
}

// resolveFactFromPhrase maps a natural-English clause to its exact RL §2 keyword
// (one of the 49 features, 8 built-ins, or 34 event fields). If the concept is
// intentionally undefined in RL §2, returns "unknown.<slug>" so it evaluates as
// missing per RL §1.6 #5.
func resolveFactFromPhrase(orig, fullLower string) string {
	l := strings.ToLower(orig)
	win := extractWindowMinutes(fullLower)
	if win == 0 {
		win = extractWindowMinutes(l)
	}
	incCurrent := strings.Contains(fullLower, "including this") || strings.Contains(fullLower, "also counts") || strings.Contains(l, "including this")

	// ---- 1. Historical Features (f.*) ----

	// Minutes since ...
	if strings.Contains(l, "sim") && strings.Contains(l, "swap") {
		return "f.mins_since_sim_swap"
	}
	if (strings.Contains(l, "minute") || strings.Contains(l, "ago")) && strings.Contains(l, "device change") ||
		(strings.Contains(l, "changed") && strings.Contains(l, "device") && strings.Contains(l, "minute")) {
		return "f.mins_since_device_change"
	}
	if strings.Contains(l, "beneficiary") && (strings.Contains(l, "minute") || strings.Contains(l, "added")) {
		if strings.Contains(l, "minute") || strings.Contains(l, "ago") || strings.Contains(l, "since") {
			return "counterparty.mins_since_beneficiary_add"
		}
	}
	if (strings.Contains(l, "password reset") || strings.Contains(l, "reset") && strings.Contains(l, "password")) &&
		(strings.Contains(l, "minute") || strings.Contains(l, "ago") || strings.Contains(l, "since")) &&
		!strings.Contains(l, "method") {
		return "f.mins_since_reset"
	}
	if strings.Contains(l, "minute") && strings.Contains(l, "failed") && strings.Contains(l, "log") && win == 0 {
		return "f.mins_since_fail"
	}
	if strings.Contains(l, "minute") && (strings.Contains(l, "logged in") || strings.Contains(l, "login")) &&
		!strings.Contains(l, "fail") && win == 0 {
		return "f.mins_since_login"
	}
	if strings.Contains(l, "minute") && strings.Contains(l, "outgoing payment") && win == 0 {
		return "f.mins_since_out"
	}

	// Latest-event features
	if (strings.Contains(l, "latest") || strings.Contains(l, "last") || strings.Contains(l, "most recent")) && strings.Contains(l, "memo") {
		if strings.Contains(l, "cash-out") || strings.Contains(l, "cashout") || strings.Contains(l, "outgoing") {
			return "f.last_out_memo"
		}
		return "f.last_memo"
	}
	if (strings.Contains(l, "latest") || strings.Contains(l, "last") || strings.Contains(l, "most recent")) &&
		strings.Contains(l, "reset") && strings.Contains(l, "method") {
		return "f.last_reset_method"
	}
	if (strings.Contains(l, "latest") || strings.Contains(l, "last") || strings.Contains(l, "most recent")) &&
		strings.Contains(l, "device change") && strings.Contains(l, "new device") {
		return "f.new_device"
	}

	// Windowed features (only valid when win matches a defined RL §2 window!).
	if win > 0 {
		// Failed logins
		if (strings.Contains(l, "fail") && (strings.Contains(l, "log in") || strings.Contains(l, "login"))) ||
			strings.Contains(l, "failed login") {
			if strings.Contains(l, "same device") || strings.Contains(l, "from this device") || strings.Contains(l, "on this device") {
				if win == 30 {
					return "f.dev_fail_30m"
				}
				return fmt.Sprintf("unknown.dev_fail_%dm", win)
			}
			switch win {
			case 20:
				return "f.failed_logins_20m"
			case 25:
				return "f.failed_25m"
			case 30:
				return "f.failed_logins_30m"
			case 45:
				return "f.failed_logins_45m"
			case 60:
				return "f.failed_logins_60m"
			default:
				return fmt.Sprintf("unknown.failed_logins_%dm", win)
			}
		}

		// Outgoing payments (transfers, MFS cash-outs, card payments or bill payments)
		if strings.Contains(l, "outgoing payment") ||
			(strings.Contains(l, "transfer") && strings.Contains(l, "cash-out") && strings.Contains(l, "card") && strings.Contains(l, "bill")) {
			isSum := strings.Contains(l, "total") || strings.Contains(l, "sum") || strings.Contains(l, "amount")
			if isSum {
				if incCurrent && win == 30 {
					return "f.out_sum_30m_inc"
				}
				switch win {
				case 15:
					return "f.out_sum_15m"
				case 30:
					return "f.out_sum_30m"
				case 60:
					return "f.out_sum_60m"
				case 90:
					return "f.out_sum_90m"
				default:
					return fmt.Sprintf("unknown.out_sum_%dm", win)
				}
			}
			switch win {
			case 10:
				return "f.out_count_10m"
			case 15:
				return "f.out_count_15m"
			case 20:
				return "f.out_count_20m"
			case 25:
				return "f.out_count_25m"
			case 30:
				return "f.out_count_30m"
			case 60:
				return "f.out_cnt_60m"
			default:
				return fmt.Sprintf("unknown.out_count_%dm", win)
			}
		}

		// Card payments
		if strings.Contains(l, "card payment") || strings.Contains(l, "same card") {
			if strings.Contains(l, "largest") || strings.Contains(l, "biggest") || strings.Contains(l, "max") {
				switch win {
				case 30:
					return "f.card_max_30m"
				case 120:
					return "f.card_max_120m"
				default:
					return fmt.Sprintf("unknown.card_max_%dm", win)
				}
			}
			if strings.Contains(l, "100") || strings.Contains(l, "small") {
				if win == 10 {
					return "f.small_card_10m"
				}
				return fmt.Sprintf("unknown.small_card_%dm", win)
			}
			switch win {
			case 5:
				return "f.card_cnt_5m"
			case 10:
				return "f.card_count_10m"
			case 15:
				return "f.card_txn_15m"
			case 30:
				return "f.card_30m"
			default:
				return fmt.Sprintf("unknown.card_%dm", win)
			}
		}

		// Bill payments
		if strings.Contains(l, "bill payment") {
			if win == 20 {
				return "f.bills_20m"
			}
			return fmt.Sprintf("unknown.bills_%dm", win)
		}

		// MFS cash-outs & agents
		if strings.Contains(l, "agent") && (strings.Contains(l, "different") || strings.Contains(l, "distinct")) {
			if win == 90 {
				return "f.agents_90m"
			}
			return fmt.Sprintf("unknown.agents_%dm", win)
		}
		if strings.Contains(l, "cash-out") || strings.Contains(l, "cashout") {
			if strings.Contains(l, "same device") && strings.Contains(l, "10000") {
				if win == 60 {
					return "f.dev_big_60m"
				}
				return fmt.Sprintf("unknown.dev_big_%dm", win)
			}
			if strings.Contains(l, "largest") || strings.Contains(l, "biggest") || strings.Contains(l, "max") {
				if win == 45 {
					return "f.cash_max_45m"
				}
				return fmt.Sprintf("unknown.cash_max_%dm", win)
			}
			if win == 60 {
				return "f.cash_count_60m"
			}
			if win == 10 {
				return "f.cashouts_10m"
			}
			return fmt.Sprintf("unknown.cashouts_%dm", win)
		}

		// Distinct senders to same payee
		if (strings.Contains(l, "payee") || strings.Contains(l, "counterparty")) &&
			(strings.Contains(l, "different") || strings.Contains(l, "distinct")) {
			switch win {
			case 15:
				return "f.senders_15m"
			case 30:
				return "f.cp_senders_30m"
			case 60:
				if incCurrent {
					return "f.senders_to_cp_60m"
				}
				return "f.payers_60m"
			default:
				return fmt.Sprintf("unknown.senders_%dm", win)
			}
		}

		// Device features
		if strings.Contains(l, "same device") {
			if strings.Contains(l, "10000") {
				if win == 60 {
					return "f.dev_big_60m"
				}
			}
			if strings.Contains(l, "different") || strings.Contains(l, "distinct") {
				if win == 60 {
					return "f.dev_people_60m"
				}
			}
		}
		if (strings.Contains(l, "different device") || strings.Contains(l, "distinct device")) && win == 60 {
			return "f.devices_60m"
		}

		// Transfers to new payees sum
		if strings.Contains(l, "new payee") || strings.Contains(l, "never paid before") {
			if (strings.Contains(l, "sum") || strings.Contains(l, "total")) && win == 90 {
				return "f.out_new_sum_90m"
			}
		}

		// Customer amount over transfers or logins
		if strings.Contains(l, "customer") && (strings.Contains(l, "sum") || strings.Contains(l, "total")) && win == 60 {
			return "f.cust_amt_60m"
		}

		// Largest transfer
		if strings.Contains(l, "transfer") && (strings.Contains(l, "largest") || strings.Contains(l, "biggest") || strings.Contains(l, "max")) {
			if win == 60 {
				return "f.tr_max_60m"
			}
			return fmt.Sprintf("unknown.tr_max_%dm", win)
		}
	}

	// ---- 2. Built-in Facts ----
	if strings.Contains(l, "percentage") && strings.Contains(l, "monthly") {
		return "txn.amount_pct_of_monthly_avg"
	}
	if strings.Contains(l, "available balance") || strings.Contains(l, "account balance") || strings.Contains(l, "still spend") {
		return "account.balance"
	}
	if strings.Contains(l, "hour") && (strings.Contains(l, "dhaka") || strings.Contains(l, "day") || strings.Contains(l, "clock")) {
		return "txn.hour"
	}
	if strings.Contains(l, "first paid") && strings.Contains(l, "day") {
		return "counterparty.first_seen_days"
	}
	if strings.Contains(l, "confirmed") && strings.Contains(l, "fraud") {
		return "counterparty.confirmed_fraud"
	}
	if strings.Contains(l, "never paid before") || strings.Contains(l, "payee is new") || strings.Contains(l, "new payee") {
		return "counterparty.is_new"
	}
	if strings.Contains(l, "geo_is_home") || (strings.Contains(l, "usual city") && strings.Contains(l, "happened")) {
		return "txn.geo_is_home"
	}

	// ---- 3. Event Fields ----
	if strings.Contains(l, "average monthly") || strings.Contains(l, "monthly outgoing") {
		return "event.customer.avg_monthly_out"
	}
	if strings.Contains(l, "account") && strings.Contains(l, "opened") || strings.Contains(l, "account age") {
		return "event.customer.account_age_days"
	}
	if strings.Contains(l, "last active") || strings.Contains(l, "inactive") {
		return "event.customer.last_active_days"
	}
	if strings.Contains(l, "segment") {
		return "event.customer.segment"
	}
	if strings.Contains(l, "age band") {
		return "event.customer.age_band"
	}
	if strings.Contains(l, "home city") || strings.Contains(l, "usual city") || strings.Contains(l, "home district") {
		return "event.customer.home_geo"
	}
	if strings.Contains(l, "merchant") && strings.Contains(l, "country") {
		return "event.merchant.country"
	}
	if strings.Contains(l, "merchant") && (strings.Contains(l, "category") || strings.Contains(l, "sells")) {
		return "event.merchant.category"
	}
	if strings.Contains(l, "merchant") {
		return "event.merchant.id"
	}
	if strings.Contains(l, "entry mode") || strings.Contains(l, "how the card was used") {
		return "event.entry_mode"
	}
	if strings.Contains(l, "biller") || strings.Contains(l, "kind of bill") || strings.Contains(l, "bill category") {
		return "event.biller_category"
	}
	if strings.Contains(l, "memo") || strings.Contains(l, "note written") {
		return "event.memo"
	}
	if strings.Contains(l, "rail") {
		return "event.rail"
	}
	if strings.Contains(l, "payee") && strings.Contains(l, "bank") {
		return "event.counterparty.bank"
	}
	if strings.Contains(l, "payee") && strings.Contains(l, "name") {
		return "event.counterparty.name"
	}
	if strings.Contains(l, "payee") && strings.Contains(l, "account") {
		return "event.counterparty.account_id"
	}
	if strings.Contains(l, "first paid") && strings.Contains(l, "date") {
		return "event.counterparty.first_seen"
	}
	if strings.Contains(l, "agent") {
		return "event.agent_id"
	}
	if strings.Contains(l, "card") {
		return "event.card_id"
	}
	if strings.Contains(l, "source country") || strings.Contains(l, "remittance came from") {
		return "event.source_country"
	}
	if strings.Contains(l, "salary") && (strings.Contains(l, "source") || strings.Contains(l, "payer") || strings.Contains(l, "paid")) {
		return "event.source"
	}
	if strings.Contains(l, "reset method") || strings.Contains(l, "how the password was reset") {
		return "event.method"
	}
	if strings.Contains(l, "old device") || strings.Contains(l, "device before") {
		return "event.old_device_id"
	}
	if strings.Contains(l, "new device") || strings.Contains(l, "device after") {
		return "event.new_device_id"
	}
	if strings.Contains(l, "device") {
		return "event.device_id"
	}
	if strings.Contains(l, "city") || strings.Contains(l, "district") || strings.Contains(l, "place") || strings.Contains(l, "geo") {
		return "event.geo"
	}
	if strings.Contains(l, "event type") || strings.Contains(l, "type of this event") {
		return "event.type"
	}
	if strings.Contains(l, "amount") {
		return "event.amount"
	}
	if strings.Contains(l, "account id") || strings.Contains(l, "account_id") ||
		strings.Contains(l, "sending account") || strings.Contains(l, "own account") ||
		strings.Contains(l, "account used") || strings.Contains(l, "from account") {
		return "event.account_id"
	}
	if strings.Contains(l, "customer id") || strings.Contains(l, "customer's id") ||
		strings.Contains(l, "customer_id") || l == "the customer" || l == "customer" {
		return "event.customer.id"
	}

	// RL §1.6 #5: undefined concept -> unknown fact (reads as missing).
	slug := regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(l, "_")
	slug = strings.Trim(slug, "_")
	if len(slug) > 40 {
		slug = slug[:40]
	}
	return "unknown." + slug
}

func parseListValues(rhs string, stringsOnly bool) []domain.Value {
	lower := strings.ToLower(rhs)
	if strings.Contains(lower, "empty list") {
		return []domain.Value{}
	}
	// Extract all double-quoted strings first if present.
	matches := reQuotedString.FindAllStringSubmatch(rhs, -1)
	if len(matches) > 0 {
		out := make([]domain.Value, 0, len(matches))
		for _, m := range matches {
			out = append(out, domain.Str(unescapeQuotes(m[1])))
		}
		return out
	}
	if stringsOnly {
		return []domain.Value{}
	}
	// Otherwise split by comma / "or" / "and" and parse each item as literal/enum.
	items := regexp.MustCompile(`(?i)\s*(?:,\s*(?:or|and)\s+|,\s*|\s+or\s+|\s+and\s+)\s*`).Split(strings.TrimRight(rhs, ".; "), -1)
	var out []domain.Value
	for _, it := range items {
		it = strings.TrimSpace(it)
		if it == "" {
			continue
		}
		if v, ok := parseSingleLiteral(it, ""); ok {
			out = append(out, v)
		}
	}
	return out
}

func parseSingleLiteral(rhs, fact string) (domain.Value, bool) {
	rhs = strings.TrimSpace(strings.TrimRight(rhs, ".;, "))
	// Explicit type overrides (RL §1.7: "the number 1", "the string \"7000\"").
	if m := reTypedString.FindStringSubmatch(rhs); m != nil {
		return domain.Str(unescapeQuotes(m[1])), true
	}
	if m := reTypedNumber.FindStringSubmatch(rhs); m != nil {
		if n, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			return domain.Int(n), true
		}
	}
	if m := reQuotedString.FindStringSubmatch(rhs); m != nil {
		return domain.Str(unescapeQuotes(m[1])), true
	}
	lower := strings.ToLower(rhs)
	switch lower {
	case "true":
		return domain.Bool(true), true
	case "false":
		return domain.Bool(false), true
	case "null":
		return domain.Null(), true
	}
	if fields := strings.Fields(rhs); len(fields) > 0 {
		if n, err := strconv.ParseInt(fields[0], 10, 64); err == nil {
			return domain.Int(n), true
		}
	}
	if rail, ok := matchRail(lower); ok {
		return domain.Str(rail), true
	}
	if seg, ok := matchSegment(lower); ok {
		return domain.Str(seg), true
	}
	if age, ok := matchAgeBand(lower); ok {
		return domain.Str(age), true
	}
	if em, ok := matchEntryMode(lower); ok {
		return domain.Str(em), true
	}
	if et, ok := matchEventTypeShorthand(lower); ok {
		return domain.Str(string(et)), true
	}
	if strings.Contains(lower, "fraud") {
		return domain.Str("FRAUD"), true
	}
	if strings.Contains(lower, "legit") {
		return domain.Str("LEGIT"), true
	}
	return domain.Missing(), false
}

func unescapeQuotes(s string) string {
	s = strings.ReplaceAll(s, `\"`, `"`)
	s = strings.ReplaceAll(s, `\\`, `\`)
	return s
}

func matchRail(l string) (string, bool) {
	switch {
	case containsWord(l, "rtgs"):
		return "RTGS", true
	case containsWord(l, "npsb"):
		return "NPSB", true
	case containsWord(l, "beftn"):
		return "BEFTN", true
	case containsWord(l, "internal") && (strings.Contains(l, "rail") || strings.Contains(l, "transfer") || l == "internal"):
		return "INTERNAL", true
	}
	return "", false
}

func matchSegment(l string) (string, bool) {
	switch {
	case strings.Contains(l, "elderly"):
		return "ELDERLY", true
	case strings.Contains(l, "student"):
		return "STUDENT", true
	case strings.Contains(l, "salaried"):
		return "SALARIED", true
	case strings.Contains(l, "business"):
		return "BUSINESS", true
	case strings.Contains(l, "expat"):
		return "EXPAT_FAMILY", true
	case containsWord(l, "general") && (strings.Contains(l, "customer") || strings.Contains(l, "segment") || l == "general"):
		return "GENERAL", true
	}
	return "", false
}

func matchAgeBand(l string) (string, bool) {
	switch {
	case strings.Contains(l, "60+") || strings.Contains(l, "60 or more") || strings.Contains(l, "60 or older"):
		return "60+", true
	case strings.Contains(l, "18-25") || strings.Contains(l, "18 to 25"):
		return "18-25", true
	case strings.Contains(l, "26-35") || strings.Contains(l, "26 to 35"):
		return "26-35", true
	case strings.Contains(l, "36-45") || strings.Contains(l, "36 to 45"):
		return "36-45", true
	case strings.Contains(l, "46-59") || strings.Contains(l, "46 to 59"):
		return "46-59", true
	}
	return "", false
}

func matchEntryMode(l string) (string, bool) {
	switch {
	case containsWord(l, "online"):
		return "ONLINE", true
	case containsWord(l, "pos") || strings.Contains(l, "point of sale"):
		return "POS", true
	}
	return "", false
}

func matchEventTypeShorthand(l string) (domain.EventType, bool) {
	// Only match when phrasing clearly identifies event.type (not inside a feature like "transfers in the 60m").
	if strings.Contains(l, "minute") || strings.Contains(l, "memo") || strings.Contains(l, "rail") {
		return "", false
	}
	if strings.Contains(l, "it is a ") || strings.Contains(l, "it's a ") || strings.Contains(l, "event is a ") || strings.Contains(l, "this is a ") {
		switch {
		case strings.Contains(l, "mfs cash-out") || strings.Contains(l, "mfs cashout") || strings.Contains(l, "cash-out"):
			return domain.EvMFSCashout, true
		case strings.Contains(l, "card payment"):
			return domain.EvCardTxn, true
		case strings.Contains(l, "bill payment"):
			return domain.EvBillPay, true
		case strings.Contains(l, "transfer"):
			return domain.EvTransfer, true
		case strings.Contains(l, "salary credit"):
			return domain.EvSalaryCredit, true
		case strings.Contains(l, "remittance"):
			return domain.EvRemittanceIn, true
		}
	}
	return "", false
}
