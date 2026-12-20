package btree_test

import (
	"fmt"
	"strings"

	"git.radon.win/radon/radgo/radlib/internal/sketch/container/btree"
)

// The examples have no Output lines while the package is unimplemented;
// they compile but do not run.

func Example() {
	m := btree.NewOrdered[string, int](nil)
	m.Set("carol", 3)
	m.Set("alice", 1)
	m.Set("bob", 2)

	if old, replaced := m.Set("bob", 20); replaced {
		fmt.Println("bob was", old)
	}
	for k, v := range m.All() {
		fmt.Println(k, v)
	}
	// Would print:
	// bob was 2
	// alice 1
	// bob 20
	// carol 3
}

func ExampleMap_Range() {
	m := btree.NewOrdered[int, string](nil)
	for i := range 10 {
		m.Set(i*10, fmt.Sprint("v", i))
	}
	// Keys in [20, 50).
	for k, v := range m.Range(btree.Inclusive(20), btree.Exclusive(50)) {
		fmt.Println(k, v)
	}
	// Keys above 70, largest first.
	for k := range m.RangeBackward(btree.Exclusive(70), btree.Unbounded[int]()) {
		fmt.Println(k)
	}
	// Would print 20 v2, 30 v3, 40 v4, then 90, 80.
}

func ExampleMap_Floor() {
	// Time-ordered events: find the one in effect at t=25.
	m := btree.NewOrdered[int, string](nil)
	m.Set(0, "boot")
	m.Set(10, "login")
	m.Set(30, "logout")
	if t, ev, ok := m.Floor(25); ok {
		fmt.Println(t, ev)
	}
	// Would print: 10 login
}

func ExampleMap_Select() {
	// Median and percentile by rank.
	m := btree.NewOrdered[float64, struct{}](nil)
	for _, x := range []float64{7, 1, 9, 3, 5} {
		m.Set(x, struct{}{})
	}
	median, _ := m.Select(m.Len() / 2)
	fmt.Println(median, m.Rank(6))
	// Would print: 5 3
}

func ExampleMap_Clone() {
	m := btree.NewOrdered[string, int](nil)
	m.Set("a", 1)

	snap := m.Clone() // O(1); hand to readers on other goroutines
	m.Set("b", 2)     // copies only the nodes it changes

	fmt.Println(m.Len(), snap.Len())
	// Would print: 2 1
}

func ExampleMap_All_deleteWhileIterating() {
	m := btree.NewOrdered[int, int](nil)
	for i := range 10 {
		m.Set(i, i*i)
	}
	// The loop sees the map as it was when it started, so deleting
	// (or adding) keys inside it is allowed.
	for k := range m.All() {
		if k%2 == 1 {
			m.Delete(k)
		}
	}
	fmt.Println(m.Len())
	// Would print: 5
}

func ExampleNewSet() {
	// Case-insensitive set of names with a custom comparator.
	s := btree.NewSet(func(a, b string) int {
		return strings.Compare(strings.ToLower(a), strings.ToLower(b))
	}, &btree.Options{Degree: 16})
	s.Add("Bob")
	fmt.Println(s.Add("bob"), s.Has("BOB"), s.Len())
	for k := range s.Ascend("a") {
		fmt.Println(k)
	}
	// Would print: false true 1, then Bob.
}
