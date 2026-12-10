package domain

import (
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"
)

// Operator is one of RL §1.4's ten comparison operators.
type Operator string

const (
	OpEq          Operator = "eq"
	OpNeq         Operator = "neq"
	OpGt          Operator = "gt"
	OpGte         Operator = "gte"
	OpLt          Operator = "lt"
	OpLte         Operator = "lte"
	OpIn          Operator = "in"
	OpNotIn       Operator = "not_in"
	OpContainsAny Operator = "contains_any"
	OpIsMissing   Operator = "is_missing"
)

// Evaluate applies an operator to a fact and a rule literal.
//
// The single most important property of this function, stated in RL §1.4:
//
//	For every operator except is_missing, the leaf is false if the fact is
//	missing, null, or of a type the operator or value does not accept. This
//	includes neq and not_in.
//
// That asymmetry is deliberate and the spec calls it out twice. A surrounding
// "not" turns the false into true, and the spec says that is intended.
func Evaluate(op Operator, fact Value, value Value) bool {
	if op == OpIsMissing {
		return fact.kind == KindMissing || fact.kind == KindNull
	}

	// The fact must exist and not be null for every other operator.
	if fact.kind == KindMissing || fact.kind == KindNull {
		return false
	}

	switch op {
	case OpEq:
		if value.kind == KindMissing || value.kind == KindNull {
			return false
		}
		return fact.Equal(value)

	case OpNeq:
		// neq is false when the fact is missing (handled above) or when the
		// value is of a type the fact cannot equal. But neq is NOT false
		// merely because the types differ: "the segment is not equal to
		// STUDENT" is true for a SALARIED customer, and true for any
		// segment that is not literally STUDENT.
		//
		// RL §1.4 says: "Wrong type or impossible value" makes the leaf
		// false, and the value's type must be "same JSON type as the fact".
		// So when the two types differ, the comparison cannot be made and
		// the leaf is false -- including for neq.
		if value.kind != fact.kind {
			return false
		}
		return !fact.Equal(value)

	case OpGt, OpGte, OpLt, OpLte:
		if fact.kind != KindInt || value.kind != KindInt {
			return false
		}
		switch op {
		case OpGt:
			return fact.i > value.i
		case OpGte:
			return fact.i >= value.i
		case OpLt:
			return fact.i < value.i
		default:
			return fact.i <= value.i
		}

	case OpIn, OpNotIn:
		if value.kind != KindArray {
			return false
		}
		found := false
		for _, e := range value.arr {
			// "In in and not_in, an element of a different type never
			// equals the fact."
			if e.Equal(fact) {
				found = true
				break
			}
		}
		if op == OpIn {
			return found
		}
		return !found

	case OpContainsAny:
		if value.kind != KindArray {
			return false
		}
		// "contains_any on a fact that is not a string is false"
		if fact.kind != KindString {
			return false
		}
		needle := normalizeForContains(fact.s)
		for _, e := range value.arr {
			if e.kind != KindString {
				// A non-string element can never be a substring.
				continue
			}
			// "an empty-string element matches any present string"
			if e.s == "" {
				return true
			}
			if strings.Contains(needle, normalizeForContains(e.s)) {
				return true
			}
		}
		return false
	}

	return false
}

// normalizeForContains applies full Unicode NFC normalization and lower-casing
// as required by RL §1.4 (critical for Bangla, Banglish, and Latin memos).
func normalizeForContains(s string) string {
	return strings.ToLower(norm.NFC.String(s))
}

// FoldCase lower-cases a string for the case-insensitive comparisons the
// compiler needs when it has to recognise a keyword phrase.
func FoldCase(s string) string {
	return strings.Map(func(r rune) rune {
		return unicode.ToLower(r)
	}, s)
}
