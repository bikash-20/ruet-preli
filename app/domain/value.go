// Package domain holds the pure logic of Night Watch: the value model, the
// operators, the fact resolution, the rule conditions and the decision algebra.
//
// Nothing in this package mutates state. The session layer owns every mutation;
// this layer answers questions about a given event and a given history.
package domain

import (
	"encoding/json"
	"math"
	"strconv"
	"strings"
)

// Kind enumerates the JSON types a fact or a rule value can have.
// RL §1.4 is emphatic that types are strict and booleans are not numbers.
type Kind uint8

const (
	KindMissing Kind = iota
	KindNull
	KindBool
	KindInt
	KindFloat
	KindString
	KindArray
)

// Value is a strictly typed JSON-ish value. It is the currency of the whole
// rule engine: facts are Values, rule literals are Values, and every comparison
// happens between two Values of known kinds.
//
// The alternative — using interface{} and reflect — is exactly the shape that
// produces the classic bug this spec punishes: `true == 1` being true in Go.
type Value struct {
	kind Kind
	b    bool
	i    int64
	f    float64
	s    string
	arr  []Value
}

// Constructors.

func Missing() Value            { return Value{kind: KindMissing} }
func Null() Value               { return Value{kind: KindNull} }
func Bool(b bool) Value         { return Value{kind: KindBool, b: b} }
func Int(i int64) Value         { return Value{kind: KindInt, i: i} }
func Str(s string) Value        { return Value{kind: KindString, s: s} }
func Arr(vs ...Value) Value     { return Value{kind: KindArray, arr: vs} }
func (v Value) IsMissing() bool { return v.kind == KindMissing }

// Kind reports the value's type.
func (v Value) Kind() Kind { return v.kind }

// Bool returns the boolean payload; only meaningful when Kind() == KindBool.
func (v Value) Bool() bool { return v.b }

// Int returns the integer payload; only meaningful when Kind() == KindInt.
func (v Value) Int() int64 { return v.i }

// Str returns the string payload; only meaningful when Kind() == KindString.
func (v Value) Str() string { return v.s }

// Arr returns the array payload; only meaningful when Kind() == KindArray.
func (v Value) Arr() []Value { return v.arr }

// IsNull reports whether the value is JSON null. A missing value is not null:
// missing means "no value here", null means "a value that is null". RL §1.4
// treats both as false for every operator except is_missing, but is_missing
// also covers absent fields, so the distinction is only needed for
// event.counterparty.first_seen ("missing or null" are treated alike there).
func (v Value) IsNull() bool { return v.kind == KindNull }

// IsPresent reports whether the value carries data of any kind (not missing,
// not null).
func (v Value) IsPresent() bool { return v.kind != KindMissing && v.kind != KindNull }

// FromJSON converts a decoded JSON value into a Value. Numbers are converted to
// int64 when they are whole; RL §1.4 guarantees every number in a ruleset and
// every numeric fact is a whole number, but a non-whole number arriving from a
// fact is preserved as a float so it can be rejected by a numeric operator
// rather than silently truncated.
func FromJSON(raw json.RawMessage) Value {
	if len(raw) == 0 {
		return Missing()
	}
	var v any
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	dec.UseNumber()
	if err := dec.Decode(&v); err != nil {
		return Missing()
	}
	return fromAny(v)
}

func fromAny(v any) Value {
	switch t := v.(type) {
	case nil:
		return Null()
	case bool:
		return Bool(t)
	case string:
		return Str(t)
	case json.Number:
		if i, err := t.Int64(); err == nil {
			return Int(i)
		}
		// A non-whole number. Keep as KindFloat so it never matches strings or ints.
		if f, err := t.Float64(); err == nil {
			return Value{kind: KindFloat, f: f, s: t.String()}
		}
		return Value{kind: KindFloat, s: t.String()}
	case []any:
		out := make([]Value, 0, len(t))
		for _, e := range t {
			out = append(out, fromAny(e))
		}
		return Value{kind: KindArray, arr: out}
	default:
		return Missing()
	}
}

// String renders the value for logs and explanations. It is not used for
// comparisons: RL §1.4 compares strings exactly, case-sensitively, without
// trimming.
func (v Value) String() string {
	switch v.kind {
	case KindNull:
		return "null"
	case KindBool:
		return strconv.FormatBool(v.b)
	case KindInt:
		return strconv.FormatInt(v.i, 10)
	case KindString:
		return v.s
	case KindArray:
		parts := make([]string, 0, len(v.arr))
		for _, e := range v.arr {
			parts = append(parts, e.String())
		}
		return "[" + strings.Join(parts, ",") + "]"
	case KindMissing:
		return "<missing>"
	default:
		return "null"
	}
}

// JSON renders the value as JSON, for the facts map in a response.
func (v Value) JSON() json.RawMessage {
	switch v.kind {
	case KindBool:
		return json.RawMessage(strconv.FormatBool(v.b))
	case KindInt:
		return json.RawMessage(strconv.FormatInt(v.i, 10))
	case KindString:
		b, _ := json.Marshal(v.s)
		return b
	case KindArray:
		parts := make([]string, 0, len(v.arr))
		for _, e := range v.arr {
			parts = append(parts, string(e.JSON()))
		}
		return json.RawMessage("[" + strings.Join(parts, ",") + "]")
	default:
		return json.RawMessage("null")
	}
}

// Equal reports strict equality: same kind, same payload. Booleans never equal
// numbers and numbers never equal strings.
func (v Value) Equal(o Value) bool {
	if v.kind != o.kind {
		return false
	}
	switch v.kind {
	case KindBool:
		return v.b == o.b
	case KindInt:
		return v.i == o.i
	case KindFloat:
		return v.s == o.s
	case KindString:
		return v.s == o.s
	case KindArray:
		if len(v.arr) != len(o.arr) {
			return false
		}
		for i := range v.arr {
			if !v.arr[i].Equal(o.arr[i]) {
				return false
			}
		}
		return true
	default:
		return true // missing == missing, null == null
	}
}

// DistinctKey returns a canonical map key encoding both JSON type and value,
// so distinct-value features distinguish e.g. string "1" from integer 1.
func (v Value) DistinctKey() string {
	switch v.kind {
	case KindBool:
		if v.b {
			return "B:true"
		}
		return "B:false"
	case KindInt:
		return "I:" + strconv.FormatInt(v.i, 10)
	case KindFloat:
		return "F:" + v.s
	case KindString:
		return "S:" + v.s
	case KindArray:
		return "A:" + string(v.JSON())
	case KindNull:
		return "N:null"
	default:
		return "M:"
	}
}

// MaxInt guards additions. Amounts may exceed 32 bits but not int64.
const MaxInt = int64(math.MaxInt64)

// safeAdd adds two int64s, saturating at the extremes rather than wrapping.
func safeAdd(a, b int64) int64 {
	if b > 0 && a > MaxInt-b {
		return MaxInt
	}
	if b < 0 && a < -MaxInt-b {
		return -MaxInt
	}
	return a + b
}
