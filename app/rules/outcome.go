package rules

import (
	"fmt"
	"regexp"
	"strings"

	"nightwatch/domain"
)

// RL §1.7 guarantees the outcome is always said completely, once, with fixed
// outcome words ("approve", "hold", "decline"; the exact reason phrase;
// optional "freeze the account"; and mandatory stop/continue phrase).
//
// Extracting the outcome deterministically serves two purposes:
//  1. Powers the deterministic parser (isolating the condition text cleanly).
//  2. Cross-checks LLM-compiled outcomes so a hallucinated stop/freeze flag
//     can never slip through.

type parsedOutcome struct {
	Outcome       domain.Outcome
	Stop          bool
	ConditionText string
}

var (
	reStopTrue  = regexp.MustCompile(`(?i)(?:,\s*|\.\s*|\band\s+)?(?:once\s+that\s+matches\s*,\s*)?(?:do\s*n['’]t|do\s+not)\s+check\s+any\s+(?:further|more|other)\s+rules\.?`)
	reStopFalse = regexp.MustCompile(`(?i)(?:,\s*|\.\s*|\band\s+)?(?:once\s+that\s+matches\s*,\s*)?keep\s+checking\s+(?:the\s+rest|further\s+rules|other\s+rules|later\s+rules)\.?`)

	reFreeze = regexp.MustCompile(`(?i)(?:,?\s*\band\s+|,\s*)?freeze\s+the\s+account`)

	reOutcomeLeading = regexp.MustCompile(`(?i)^\s*(?:then\s+)?(?:approve|hold|decline)\b.*?\b(?:when|if)\b`)
	reOutcomeTrail   = regexp.MustCompile(`(?i)(?:,\s*then\s+|,\s*|\.\s+|\bthen\s+)(?:approve|hold|decline)\s+(?:it|the\s+(?:event|transaction|payment|transfer))\b.*$`)
)

// extractOutcome deterministically parses decision, reason, freeze, and stop
// from a full rule text and returns the isolated condition substring.
func extractOutcome(text string) (parsedOutcome, error) {
	// 1. Parse mandatory stop flag (RL §1.2 & §1.7: "Always said").
	var stop bool
	hasStopTrue := reStopTrue.MatchString(text)
	hasStopFalse := reStopFalse.MatchString(text)
	switch {
	case hasStopTrue && !hasStopFalse:
		stop = true
	case hasStopFalse && !hasStopTrue:
		stop = false
	default:
		return parsedOutcome{}, fmt.Errorf("missing or ambiguous stop clause")
	}

	// Remove the stop clause from working copy so it never interferes with condition parsing.
	work := text
	if hasStopTrue {
		work = reStopTrue.ReplaceAllString(work, " ")
	} else {
		work = reStopFalse.ReplaceAllString(work, " ")
	}
	work = strings.TrimSpace(work)

	// 2. Locate outcome phrase vs condition phrase.
	// Outcome can appear EITHER at the end ("If <cond>, then decline it ...")
	// OR at the beginning ("Decline it as ... when <cond>.").
	var outcomePart, condPart string
	if loc := reOutcomeTrail.FindStringIndex(work); loc != nil {
		condPart = strings.TrimSpace(work[:loc[0]])
		outcomePart = strings.TrimSpace(work[loc[0]:])
	} else if loc := reOutcomeLeading.FindStringIndex(work); loc != nil {
		// Split right before the introducing "when" / "if".
		matched := work[loc[0]:loc[1]]
		lowerMatched := strings.ToLower(matched)
		splitIdx := strings.LastIndex(lowerMatched, "when")
		if idxIf := strings.LastIndex(lowerMatched, "if"); idxIf > splitIdx {
			splitIdx = idxIf
		}
		outcomePart = strings.TrimSpace(work[:splitIdx])
		condPart = strings.TrimSpace(work[splitIdx:])
	} else {
		// Fallback: scan sentences for the one containing decision + reason.
		outcomePart, condPart = splitOutcomeFallback(work)
	}

	if outcomePart == "" {
		return parsedOutcome{}, fmt.Errorf("could not locate outcome clause")
	}

	// 3. Parse decision word (RL §1.7: approve / hold / decline).
	outLower := strings.ToLower(outcomePart)
	var dec domain.Decision
	switch {
	case containsWord(outLower, "decline"):
		dec = domain.DecDecline
	case containsWord(outLower, "hold"):
		dec = domain.DecHold
	case containsWord(outLower, "approve"):
		dec = domain.DecApprove
	default:
		return parsedOutcome{}, fmt.Errorf("could not determine decision in %q", outcomePart)
	}

	// 4. Parse reason phrase (RL §1.7 exact outcome words).
	reason, ok := parseReasonPhrase(outLower)
	if !ok {
		return parsedOutcome{}, fmt.Errorf("could not determine reason in %q", outcomePart)
	}

	// 5. Parse freeze (only on DECLINE rules).
	freeze := reFreeze.MatchString(outLower) && dec == domain.DecDecline

	// 6. Clean leading "If" / "When" and trailing punctuation from condition text.
	condPart = cleanConditionShell(condPart)
	if condPart == "" {
		return parsedOutcome{}, fmt.Errorf("empty condition text")
	}

	return parsedOutcome{
		Outcome: domain.Outcome{
			Decision: dec,
			Reason:   reason,
			Freeze:   freeze,
		},
		Stop:          stop,
		ConditionText: condPart,
	}, nil
}

func splitOutcomeFallback(work string) (outcomePart, condPart string) {
	// Look for the last occurrence of "decline it", "hold it", "approve it".
	lower := strings.ToLower(work)
	best := -1
	for _, marker := range []string{"decline it", "hold it", "approve it", "decline the", "hold the", "approve the"} {
		if idx := strings.LastIndex(lower, marker); idx > best {
			best = idx
		}
	}
	if best < 0 {
		return "", work
	}
	if best == 0 {
		// Outcome is first; look for " when " or " if ".
		for _, kw := range []string{" when ", " if "} {
			if idx := strings.Index(lower, kw); idx > 0 {
				return strings.TrimSpace(work[:idx]), strings.TrimSpace(work[idx:])
			}
		}
		return work, ""
	}
	return strings.TrimSpace(work[best:]), strings.TrimSpace(work[:best])
}

func parseReasonPhrase(lower string) (domain.Reason, bool) {
	switch {
	case strings.Contains(lower, "account takeover"):
		return domain.ReasonAccountTakeover, true
	case strings.Contains(lower, "mule activity"):
		return domain.ReasonMuleActivity, true
	case strings.Contains(lower, "social engineering scam"):
		return domain.ReasonSocialEngineeringScam, true
	case strings.Contains(lower, "card testing"):
		return domain.ReasonCardTesting, true
	case strings.Contains(lower, "dormant reactivation"):
		return domain.ReasonDormantReactivation, true
	case strings.Contains(lower, "no fraud reason"):
		return domain.ReasonNone, true
	default:
		return "", false
	}
}

func containsWord(s, w string) bool {
	re := regexp.MustCompile(`(?i)\b` + regexp.QuoteMeta(w) + `\b`)
	return re.FindStringIndex(s) != nil
}

func cleanConditionShell(s string) string {
	s = strings.TrimSpace(s)
	// Strip leading conjunction/introducer.
	for {
		lower := strings.ToLower(s)
		trimmed := false
		for _, pfx := range []string{"if ", "when ", "whenever ", "provided that ", "given that "} {
			if strings.HasPrefix(lower, pfx) {
				s = strings.TrimSpace(s[len(pfx):])
				trimmed = true
				break
			}
		}
		if !trimmed {
			break
		}
	}
	// Strip trailing commas, periods, "then".
	s = strings.TrimRight(s, " \t\r\n.,;:")
	lower := strings.ToLower(s)
	if strings.HasSuffix(lower, " then") {
		s = strings.TrimSpace(s[:len(s)-5])
		s = strings.TrimRight(s, " \t\r\n.,;:")
	}
	return strings.TrimSpace(s)
}
