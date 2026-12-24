package widget

import (
	"slices"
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

// A move that gives a node a new value, as one that holds its path gets
// in another folder, still selects the moved row (#323).
func TestTreeMoveRenamesNode(t *testing.T) {
	in := []string{"/d/x"}
	root := []string{"/d", "/f", "/g"}
	tr := NewTree(root, func(n string) []string {
		if n == "/d" {
			return in
		}
		return nil
	}, func(n string) string { return n })
	tr.Reorderable = true
	r := dragRoot(t, tr)
	tr.SetExpanded("/d", true)
	tr.OnMove = func([]int, int) { // /f goes into /d, before x
		in = []string{"/d/f", "/d/x"}
		tr.SetRoots([]string{"/d", "/g"})
	}
	p := rowPoint(&tr.List, 2, 0.5)
	click(r, p.X, p.Y)
	press(r, window.KeyUp, window.ModAlt)
	if got := tr.SelectedNodes(); !slices.Equal(got, []string{"/d/f"}) || tr.cursor != 1 {
		t.Errorf("selected %q, cursor %d; want /d/f on row 1", got, tr.cursor)
	}
}
