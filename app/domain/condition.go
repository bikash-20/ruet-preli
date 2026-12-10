package domain

// Condition is a node of the RL §1.3 condition tree.
//
// The four forms are mutually exclusive, so a single struct with a discriminator
// keeps the tree small and makes the evaluator a single switch.
type Condition struct {
	// Kind is one of CondLeaf, CondAll, CondAny, CondNot.
	Kind ConditionKind

	// Leaf fields (CondLeaf only).
	Fact  string
	Op    Operator
	Value Value

	// Children (CondAll, CondAny, CondNot).
	Children []Condition
}

// ConditionKind discriminates the four condition forms.
type ConditionKind uint8

const (
	CondLeaf ConditionKind = iota
	CondAll
	CondAny
	CondNot
)

// AlwaysFalse is the leaf used for a keyword the table does not define.
//
// RL §1.6 #5: "A rule that mentions something the table does not define reads a
// missing fact." RL §1.4: every operator except is_missing is false for a
// missing fact. So the condition compiles to a leaf that is false by
// construction -- and crucially, the ruleset still COMPILES. It is only
// unparseable structure that produces a 422.
func AlwaysFalse() Condition {
	return Condition{Kind: CondLeaf, Fact: "", Op: OpEq, Value: Missing()}
}

// Eval evaluates a condition against a fact lookup.
//
// The lookup returns a missing Value for a fact that does not exist, which is
// how RL §1.4's missing semantics apply to built-in facts and features that
// do not apply to the current event.
//
// Every condition is exactly true or false. There is no third value and
// nothing ever raises an error.
func (c Condition) Eval(lookup func(string) Value) bool {
	switch c.Kind {
	case CondLeaf:
		return Evaluate(c.Op, lookup(c.Fact), c.Value)
	case CondAll:
		// "An empty all is true."
		for _, ch := range c.Children {
			if !ch.Eval(lookup) {
				return false
			}
		}
		return true
	case CondAny:
		// "An empty any is false."
		for _, ch := range c.Children {
			if ch.Eval(lookup) {
				return true
			}
		}
		return false
	case CondNot:
		return !c.Children[0].Eval(lookup)
	}
	return false
}

// Facts returns every fact name the condition reads.
//
// This is how the response's facts map is built: the union of the facts read
// by ALL ENABLED rules of the live ruleset, restricted to features and
// built-in facts. event.* fields are excluded as a category -- see
// specs/open_questions.md #2 and docs/decisions.md.
func (c Condition) Facts() []string {
	var out []string
	c.collectFacts(&out)
	return out
}

func (c Condition) collectFacts(out *[]string) {
	switch c.Kind {
	case CondLeaf:
		if c.Fact != "" {
			*out = append(*out, c.Fact)
		}
	case CondAll, CondAny:
		for _, ch := range c.Children {
			ch.collectFacts(out)
		}
	case CondNot:
		if len(c.Children) > 0 {
			c.Children[0].collectFacts(out)
		}
	}
}
