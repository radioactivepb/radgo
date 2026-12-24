package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// Moving rows compares no items: == on two slices in a ListOf[any]
// panics (#323).
func TestListOfMoveNonComparableItems(t *testing.T) {
	l := NewListOf([]any{[]int{1}, []int{2}}, func(any) string { return "x" })
	l.Reorderable = true
	r := dragRoot(t, l)
	p := rowPoint(l.List, 0, 0.5)
	click(r, p.X, p.Y)
	press(r, window.KeyDown, window.ModAlt)
	if got := l.Selected(); len(got) != 1 || got[0] != 1 {
		t.Errorf("selected %v, want row 1", got)
	}
}
