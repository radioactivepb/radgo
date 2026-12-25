package nsevent

import (
	"slices"
	"testing"
)

func TestPass(t *testing.T) {
	var got []string
	add := func(name string, mine uintptr) func() {
		return Add(func(e uintptr) bool {
			got = append(got, name)
			return e == mine
		})
	}
	a, b, c := add("a", 1), add("b", 2), add("c", 3)
	pass := func(e uintptr, want ...string) {
		t.Helper()
		got = nil
		Pass(e)
		if !slices.Equal(got, want) {
			t.Errorf("event %d went to %v, want %v", e, got, want)
		}
	}
	pass(1, "a")
	pass(3, "a", "b", "c")
	b()
	b() // a second time takes nothing else away
	pass(3, "a", "c")
	a()
	c()
	pass(1)
}
