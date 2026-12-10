package feature

import (
	"time"

	"nightwatch/domain"
)

// ComputeFeature computes any of the 49 RL §2 historical features for cur
// given the session's processed history (strictly earlier events in ascending
// seq/ts order).
func ComputeFeature(name string, history []*domain.Event, cur *domain.Event) domain.Value {
	spec, ok := domain.FeatureSpecFor(name)
	if !ok {
		return domain.Missing()
	}

	// RL §1.6 Rule 3: If the current event has no value at the grouping key,
	// the feature is missing.
	curKey := cur.Path(spec.GroupKey)
	if !curKey.IsPresent() {
		return domain.Missing()
	}

	switch spec.Agg {
	case domain.AggLatest:
		return computeLatest(spec, history, curKey)
	case domain.AggMinsSince:
		return computeMinsSince(spec, history, cur, curKey)
	case domain.AggCount:
		return computeCount(spec, history, cur, curKey)
	case domain.AggSum:
		return computeSum(spec, history, cur, curKey)
	case domain.AggMax:
		return computeMax(spec, history, cur, curKey)
	case domain.AggDistinct:
		return computeDistinct(spec, history, cur, curKey)
	default:
		return domain.Missing()
	}
}

func matchesType(ev *domain.Event, allowed []domain.EventType) bool {
	for _, t := range allowed {
		if ev.Type == t {
			return true
		}
	}
	return false
}

func matchesFilter(ev *domain.Event, filter domain.FeatureFilter) bool {
	switch filter {
	case domain.FilterNone:
		return true
	case domain.FilterAmountGte10000:
		amt, ok := ev.PathInt("event.amount")
		return ok && amt >= 10000
	case domain.FilterAmountLte100:
		amt, ok := ev.PathInt("event.amount")
		return ok && amt <= 100
	case domain.FilterSuccessFalse:
		s, ok := ev.PathBool("event.success")
		return ok && !s
	case domain.FilterSuccessTrue:
		s, ok := ev.PathBool("event.success")
		return ok && s
	case domain.FilterCounterpartyNew:
		return !ev.HasPath("event.counterparty.first_seen")
	default:
		return false
	}
}

func matchesEvent(ev *domain.Event, spec domain.FeatureSpec, curKey domain.Value) bool {
	if !matchesType(ev, spec.EventTypes) {
		return false
	}
	k := ev.Path(spec.GroupKey)
	if !k.IsPresent() || !k.Equal(curKey) {
		return false
	}
	return matchesFilter(ev, spec.Filter)
}

func inWindow(pastTS, curTS time.Time, windowMinutes int) bool {
	if windowMinutes <= 0 {
		return !pastTS.After(curTS)
	}
	start := curTS.Add(-time.Duration(windowMinutes) * time.Minute)
	return !pastTS.Before(start) && !pastTS.After(curTS)
}

func computeLatest(spec domain.FeatureSpec, history []*domain.Event, curKey domain.Value) domain.Value {
	for i := len(history) - 1; i >= 0; i-- {
		ev := history[i]
		if matchesEvent(ev, spec, curKey) {
			// RL §2: look at the single latest earlier event; if it lacks TargetField
			// or has it as null, return missing rather than searching further back.
			v := ev.Path(spec.TargetField)
			if !v.IsPresent() {
				return domain.Missing()
			}
			return v
		}
	}
	return domain.Missing()
}

func computeMinsSince(spec domain.FeatureSpec, history []*domain.Event, cur *domain.Event, curKey domain.Value) domain.Value {
	for i := len(history) - 1; i >= 0; i-- {
		ev := history[i]
		if matchesEvent(ev, spec, curKey) {
			return domain.Int(floorMinutes(cur.TS, ev.TS))
		}
	}
	return domain.Missing()
}

func computeCount(spec domain.FeatureSpec, history []*domain.Event, cur *domain.Event, curKey domain.Value) domain.Value {
	var count int64
	for i := len(history) - 1; i >= 0; i-- {
		ev := history[i]
		if !inWindow(ev.TS, cur.TS, spec.WindowMinutes) {
			continue
		}
		if matchesEvent(ev, spec, curKey) {
			count++
		}
	}
	if spec.IncludeCurrent && matchesEvent(cur, spec, curKey) {
		count++
	}
	return domain.Int(count)
}

func computeSum(spec domain.FeatureSpec, history []*domain.Event, cur *domain.Event, curKey domain.Value) domain.Value {
	var sum int64
	for i := len(history) - 1; i >= 0; i-- {
		ev := history[i]
		if !inWindow(ev.TS, cur.TS, spec.WindowMinutes) {
			continue
		}
		if matchesEvent(ev, spec, curKey) {
			if v, ok := ev.PathInt(spec.TargetField); ok {
				sum += v
			}
		}
	}
	if spec.IncludeCurrent && matchesEvent(cur, spec, curKey) {
		if v, ok := cur.PathInt(spec.TargetField); ok {
			sum += v
		}
	}
	return domain.Int(sum)
}

func computeMax(spec domain.FeatureSpec, history []*domain.Event, cur *domain.Event, curKey domain.Value) domain.Value {
	var maxVal int64
	found := false
	for i := len(history) - 1; i >= 0; i-- {
		ev := history[i]
		if !inWindow(ev.TS, cur.TS, spec.WindowMinutes) {
			continue
		}
		if matchesEvent(ev, spec, curKey) {
			if v, ok := ev.PathInt(spec.TargetField); ok {
				if !found || v > maxVal {
					maxVal = v
					found = true
				}
			}
		}
	}
	if spec.IncludeCurrent && matchesEvent(cur, spec, curKey) {
		if v, ok := cur.PathInt(spec.TargetField); ok {
			if !found || v > maxVal {
				maxVal = v
				found = true
			}
		}
	}
	if !found {
		return domain.Missing()
	}
	return domain.Int(maxVal)
}

func computeDistinct(spec domain.FeatureSpec, history []*domain.Event, cur *domain.Event, curKey domain.Value) domain.Value {
	seen := make(map[string]struct{})
	for i := len(history) - 1; i >= 0; i-- {
		ev := history[i]
		if !inWindow(ev.TS, cur.TS, spec.WindowMinutes) {
			continue
		}
		if matchesEvent(ev, spec, curKey) {
			v := ev.Path(spec.TargetField)
			if v.IsPresent() {
				seen[v.DistinctKey()] = struct{}{}
			}
		}
	}
	if spec.IncludeCurrent && matchesEvent(cur, spec, curKey) {
		v := cur.Path(spec.TargetField)
		if v.IsPresent() {
			seen[v.DistinctKey()] = struct{}{}
		}
	}
	return domain.Int(int64(len(seen)))
}
