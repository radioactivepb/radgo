package btree

import "testing"

// TestStubsFailLoudly checks that every unimplemented method panics, so
// that no stub can silently drop or invent an entry. Remove a case when
// its method is written.
func TestStubsFailLoudly(t *testing.T) {
	m := NewOrdered[int, string](nil)
	s := NewOrderedSet[int](nil)
	lo, hi := Inclusive(1), Exclusive(9)
	panics := map[string]func(){
		"Map.Set":           func() { m.Set(1, "a") },
		"Map.Get":           func() { m.Get(1) },
		"Map.Has":           func() { m.Has(1) },
		"Map.Delete":        func() { m.Delete(1) },
		"Map.Clear":         func() { m.Clear() },
		"Map.Clone":         func() { m.Clone() },
		"Map.Min":           func() { m.Min() },
		"Map.Max":           func() { m.Max() },
		"Map.DeleteMin":     func() { m.DeleteMin() },
		"Map.DeleteMax":     func() { m.DeleteMax() },
		"Map.Floor":         func() { m.Floor(1) },
		"Map.Ceiling":       func() { m.Ceiling(1) },
		"Map.Lower":         func() { m.Lower(1) },
		"Map.Higher":        func() { m.Higher(1) },
		"Map.Select":        func() { m.Select(0) },
		"Map.Rank":          func() { m.Rank(1) },
		"Map.Count":         func() { m.Count(lo, hi) },
		"Map.All":           func() { m.All() },
		"Map.Keys":          func() { m.Keys() },
		"Map.Values":        func() { m.Values() },
		"Map.Backward":      func() { m.Backward() },
		"Map.Range":         func() { m.Range(lo, hi) },
		"Map.RangeBackward": func() { m.RangeBackward(lo, hi) },
		"Map.Ascend":        func() { m.Ascend(1) },
		"Map.Descend":       func() { m.Descend(1) },
		"Set.Add":           func() { s.Add(1) },
		"Set.Has":           func() { s.Has(1) },
		"Set.Delete":        func() { s.Delete(1) },
		"Set.Clear":         func() { s.Clear() },
		"Set.Clone":         func() { s.Clone() },
		"Set.Min":           func() { s.Min() },
		"Set.Max":           func() { s.Max() },
		"Set.DeleteMin":     func() { s.DeleteMin() },
		"Set.DeleteMax":     func() { s.DeleteMax() },
		"Set.Floor":         func() { s.Floor(1) },
		"Set.Ceiling":       func() { s.Ceiling(1) },
		"Set.Lower":         func() { s.Lower(1) },
		"Set.Higher":        func() { s.Higher(1) },
		"Set.Select":        func() { s.Select(0) },
		"Set.Rank":          func() { s.Rank(1) },
		"Set.Count":         func() { s.Count(lo, hi) },
		"Set.All":           func() { s.All() },
		"Set.Backward":      func() { s.Backward() },
		"Set.Range":         func() { s.Range(lo, hi) },
		"Set.RangeBackward": func() { s.RangeBackward(lo, hi) },
		"Set.Ascend":        func() { s.Ascend(1) },
		"Set.Descend":       func() { s.Descend(1) },
	}
	for name, f := range panics {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if r := recover(); r != unimplemented {
					t.Fatalf("panic = %v, want %q", r, unimplemented)
				}
			}()
			f()
		})
	}
}
