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

// A click on a cell lands on the row clicked, or nowhere, when
// OnSelect takes rows away or adds some, as a list of unread mail may
// (#324).
func TestTableCellClickRowsChanged(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(tb *Table, items *[]string)
		want   []string
	}{
		{"removed", func(tb *Table, s *[]string) { *s = (*s)[1:]; tb.List().RemoveRows(0, 1) }, nil},
		{"count", func(tb *Table, s *[]string) { *s = (*s)[1:]; tb.SetCount(len(*s)) }, nil},
		{"above", func(tb *Table, s *[]string) { *s = append([]string{"new"}, *s...); tb.List().InsertRows(0, 1) }, []string{"a"}},
	} {
		items := []string{"a", "b", "c"}
		var got []string
		tb := NewTable([]TableColumn{{Title: "n", Width: 200, Clickable: true}}, 3, func(r, c int) string { return items[r] })
		tb.OnCellClick = func(row, col int) { got = append(got, items[row]) }
		r := dragRoot(t, tb)
		tb.List().OnSelect = func() { tc.change(tb, &items) }
		p := rowPoint(tb.List(), 0, 0.5)
		click(r, p.X, p.Y)
		if !slices.Equal(got, tc.want) {
			t.Errorf("%s: clicked %q, want %q", tc.name, got, tc.want)
		}
	}
}

// A TreeTable's cell click follows its node when OnSelect refreshes.
func TestTreeTableCellClickRowsMoved(t *testing.T) {
	roots := []string{"a", "b", "c"}
	tt := NewTreeTable([]TableColumn{{Title: "n", Width: 100}, {Title: "c", Width: 100, Clickable: true}}, roots,
		func(string) []string { return nil }, func(n string, _ int) string { return n })
	var got []string
	tt.OnCellClick = func(row, _ int) { got = append(got, tt.Tree().Node(row)) }
	r := dragRoot(t, tt)
	tt.Tree().OnSelect = func() { tt.Tree().SetRoots([]string{"c", "a", "b"}) }
	p := rowPoint(&tt.Tree().List, 0, 0.5)
	click(r, p.X, p.Y) // rowPoint is in the second column
	if !slices.Equal(got, []string{"a"}) {
		t.Errorf("clicked %q, want a", got)
	}
}
