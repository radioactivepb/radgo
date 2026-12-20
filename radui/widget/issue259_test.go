package widget

import (
	"slices"
	"testing"
	"time"
)

// Refresh (SetExpanded, SetRoots) keeps a large selection in time
// linear in the rows, not rows x selected rows (#259).
func TestIssue259TreeRefreshLinear(t *testing.T) {
	// The fastest of a few timings of reps collapse-and-expand cycles of
	// one node with all n rows selected. The small tree is timed over as
	// many cycles as the large one has times its rows, so both timings
	// cover the same number of rows and are long enough for a coarse
	// clock (on the Windows runner one expand of the small tree read 0s).
	cycles := func(n, reps int) time.Duration {
		roots := make([]int, n)
		for i := range roots {
			roots[i] = i
		}
		tr := NewTree(roots, func(i int) []int {
			if i == 0 {
				return []int{-1}
			}
			return nil
		}, func(int) string { return "x" })
		tr.Multi = true
		tr.Attached()
		for i := 0; i < n; i++ {
			tr.selected[i] = true
		}
		best := time.Duration(1 << 62)
		for run := 0; run < 5; run++ {
			start := time.Now()
			for range reps {
				tr.SetExpanded(0, false)
				tr.SetExpanded(0, true)
			}
			best = min(best, time.Since(start))
		}
		if got := len(tr.Selected()); got != n {
			t.Fatalf("%d of %d rows are selected after the expands", got, n)
		}
		return best
	}
	// 32 times the rows: the same time as 32 cycles of the small tree if
	// it is linear (1 to 2 times that is measured, as the larger maps
	// miss the cache), 32 times that if it is quadratic. The limit is far
	// from both.
	const small, factor = 1250, 32
	a, b := cycles(small, factor), cycles(small*factor, 1)
	t.Logf("%d cycles with %d rows: %v, 1 cycle with %d rows: %v", factor, small, a, small*factor, b)
	if b > 8*max(a, 2*time.Millisecond) {
		t.Errorf("%d cycles with %d rows selected took %v, and 1 with %d: %v; more than linear", factor, small, a, small*factor, b)
	}
}

// The selection follows its nodes through a Refresh: rows move, nodes
// that are gone drop out, and a node shown twice stays selected twice.
func TestIssue259TreeRefreshKeepsSelection(t *testing.T) {
	kids := map[string][]string{"a": {"a1", "a2"}, "b": {"b1", "shared"}, "c": {"shared"}}
	tr := NewTree([]string{"a", "b", "c"}, func(n string) []string { return kids[n] }, func(n string) string { return n })
	tr.Multi = true
	tr.Attached()
	tr.SetExpanded("b", true)
	tr.SetExpanded("c", true)
	// Rows: a b b1 shared c shared.
	for _, i := range []int{1, 2, 3, 4} {
		tr.selected[i] = true
	}
	tr.SetExpanded("a", true) // a a1 a2 b b1 shared c shared
	if got, want := tr.Selected(), []int{3, 4, 5, 6, 7}; !slices.Equal(got, want) {
		t.Errorf("after expanding a: rows %v selected, want %v", got, want)
	}
	if got, want := tr.SelectedNodes(), []string{"b", "b1", "shared", "c", "shared"}; !slices.Equal(got, want) {
		t.Errorf("after expanding a: nodes %v selected, want %v", got, want)
	}
	tr.SetExpanded("b", false) // a a1 a2 b c shared
	if got, want := tr.Selected(), []int{3, 4, 5}; !slices.Equal(got, want) {
		t.Errorf("after collapsing b: rows %v selected, want %v", got, want)
	}
	tr.SetRoots([]string{"c", "a"}) // c shared a a1 a2
	if got, want := tr.SelectedNodes(), []string{"c", "shared"}; !slices.Equal(got, want) {
		t.Errorf("after SetRoots: nodes %v selected, want %v", got, want)
	}
	tr.Select(-1)
	tr.Refresh()
	if got := tr.Selected(); len(got) != 0 {
		t.Errorf("an empty selection became %v", got)
	}
}
