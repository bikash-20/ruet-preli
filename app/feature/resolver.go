package feature

import (
	"strings"

	"nightwatch/domain"
)

// Resolver provides memoized fact lookup for a single event evaluation
// across event.<path>, built-in facts, and historical f.<name> features.
type Resolver struct {
	history []*domain.Event
	cur     *domain.Event
	state   BuiltinState
	cache   map[string]domain.Value
}

// NewResolver creates a fact resolver bound to the current event and history.
func NewResolver(history []*domain.Event, cur *domain.Event, state BuiltinState) *Resolver {
	return &Resolver{
		history: history,
		cur:     cur,
		state:   state,
		cache:   make(map[string]domain.Value, 16),
	}
}

// Lookup resolves any keyword (event.*, built-in, f.*, or unknown -> Missing).
func (r *Resolver) Lookup(name string) domain.Value {
	if v, ok := r.cache[name]; ok {
		return v
	}
	var v domain.Value
	switch {
	case strings.HasPrefix(name, "event."):
		v = r.cur.Path(name)
	case domain.IsBuiltinFact(name):
		v = ComputeBuiltin(name, r.history, r.cur, r.state)
	case domain.IsFeature(name):
		v = ComputeFeature(name, r.history, r.cur)
	default:
		v = domain.Missing()
	}
	r.cache[name] = v
	return v
}
