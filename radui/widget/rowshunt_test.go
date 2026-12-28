package widget

import (
	"path"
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
	}, path.Base)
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

// moveNode is a node that the application builds again on every reload,
// so that none is equal to an old one.
type moveNode struct {
	name string
	kids []*moveNode
}

func moveNodes(names ...string) (out []*moveNode) {
	for _, n := range names {
		out = append(out, &moveNode{name: n})
	}
	return out
}

// When a move gave the nodes new values, the selection goes to the
// nodes that were moved or to none, never to another one that has
// their row: Delete would act on it (#323).
func TestTreeMoveNewNodes(t *testing.T) {
	nodes := func(name string, before, after []*moveNode, open func() *moveNode, sel []int, gap int, want ...*moveNode) {
		t.Helper()
		tr := NewTree(before, func(n *moveNode) []*moveNode { return n.kids }, func(n *moveNode) string { return n.name })
		tr.Reorderable, tr.Multi = true, true
		dragRoot(t, tr)
		for _, n := range before {
			tr.SetExpanded(n, true)
		}
		for _, i := range sel {
			tr.selected[i] = true
		}
		tr.OnMove = func([]int, int) {
			tr.SetRoots(after)
			if open != nil {
				tr.SetExpanded(open(), true)
			}
		}
		tr.move(sel, gap)
		got := tr.SelectedNodes()
		if !slices.Equal(got, want) || len(want) > 0 && tr.Node(tr.cursor) != want[0] {
			names := []string{}
			for _, n := range got {
				names = append(names, n.name)
			}
			t.Errorf("%s: selected rows %v %q, cursor %d", name, tr.Selected(), names, tr.cursor)
		}
	}
	folder := func(name string, kids ...string) *moveNode { return &moveNode{name, moveNodes(kids...)} }

	a := moveNodes("b", "a", "c")
	nodes("moved", moveNodes("a", "b", "c"), a, nil, []int{0}, 2, a[1])
	a = moveNodes("a", "b", "c")
	nodes("turned down", moveNodes("a", "b", "c"), a, nil, []int{0}, 3, a[0])
	a = moveNodes("a", "b", "c", "d")
	nodes("sorted by the app", moveNodes("a", "b", "c", "d"), a, nil, []int{1, 3}, 0, a[1], a[3])
	a = []*moveNode{folder("b"), folder("a", "a1", "a2")}
	nodes("open folder", []*moveNode{folder("a", "a1", "a2"), folder("b")}, a, func() *moveNode { return a[1] }, []int{0}, 4, a[1])
	a = moveNodes("a", "x", "x")
	nodes("equal labels", moveNodes("x", "a", "x"), a, nil, []int{0}, 2, a[1])
	nodes("equal labels, turned down", moveNodes("x", "a", "x"), moveNodes("x", "a", "x"), nil, []int{0}, 2)
	sub := func(kids ...*moveNode) *moveNode { return &moveNode{"d", kids} }
	d, e := folder("d", "x"), folder("e", "x")
	hidden := func(before []*moveNode, gap int, open *moveNode, want ...*moveNode) {
		t.Helper()
		tr := NewTree(before, func(n *moveNode) []*moveNode { return n.kids }, func(n *moveNode) string { return n.name })
		tr.Reorderable = true
		dragRoot(t, tr)
		tr.selected[0] = true
		tr.OnMove = func([]int, int) {
			tr.SetRoots(before[1:])
			tr.SetExpanded(open, true)
		}
		tr.move([]int{0}, gap)
		if got := tr.SelectedNodes(); !slices.Equal(got, want) {
			t.Errorf("hidden, gap %d: selected rows %v, want %d", gap, tr.Selected(), len(want))
		}
	}
	hidden([]*moveNode{{name: "x"}, d, e}, 2, e)            // it went into d, the x of e only shows
	hidden([]*moveNode{{name: "x"}, d, e}, 2, d, d.kids[0]) // opened for it
	hidden([]*moveNode{{name: "x"}, sub(e), folder("f")}, 3, e)
	nodes("into a closed folder", moveNodes("x", "a", "x"), moveNodes("new", "a", "x"), nil, []int{0}, 2)
}

// A file tree sorts what is dropped into a folder: the moved file is
// selected where it went, not the one on the row of the drop, and a
// node that OnMove selects itself stays selected (#323).
func TestTreeMovePathsSorted(t *testing.T) {
	for _, tc := range []struct {
		name string
		pick string // what OnMove selects
		sel  []int
		want []string
	}{
		{"one", "", []int{3}, []string{"/d/z"}},
		{"one of two stays", "", []int{1, 3}, []string{"/d/a", "/d/z"}},
		{"OnMove selects", "/q", []int{3}, []string{"/q"}},
	} {
		in := []string{"/d/a", "/d/b"}
		tr := NewTree([]string{"/d", "/z", "/y"}, func(n string) []string {
			if n == "/d" {
				return in
			}
			return nil
		}, path.Base)
		tr.Reorderable, tr.Multi = true, true
		dragRoot(t, tr)
		tr.SetExpanded("/d", true)
		for _, i := range tc.sel {
			tr.selected[i] = true
		}
		tr.OnMove = func([]int, int) {
			in = []string{"/d/a", "/d/b", "/d/z"}
			tr.SetRoots([]string{"/d", "/q"})
			if tc.pick != "" {
				tr.SelectNode(tc.pick)
			}
		}
		tr.move(tc.sel, 1)
		if got := tr.SelectedNodes(); !slices.Equal(got, tc.want) || tr.Node(tr.cursor) != tc.want[0] {
			t.Errorf("%s: selected %q, cursor %d; want %q", tc.name, got, tr.cursor, tc.want)
		}
	}
}

// Nor are items compared with an OnMove on the embedded List (#323).
func TestListOfMoveNonComparableOnMove(t *testing.T) {
	l := NewListOf([]any{[]int{1}, []int{2}}, func(any) string { return "x" })
	moved := 0
	l.List.OnMove = func([]int, int) { moved++ }
	l.Select(0)
	l.List.move([]int{0}, 2)
	if got := l.Selected(); moved != 1 || !slices.Equal(got, []int{1}) {
		t.Errorf("%d moves, selected %v, want row 1", moved, got)
	}
}

// An OnSelect that empties a table and fills it again, to have it
// redrawn, does not take the click away; the count is what it was (#324).
func TestTableCellClickCountReset(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "n", Width: 200, Clickable: true}}, 3, func(r, c int) string { return "x" })
	var got []int
	tb.OnCellClick = func(row, _ int) { got = append(got, row) }
	r := dragRoot(t, tb)
	tb.List().OnSelect = func() { tb.SetCount(0); tb.SetCount(3) }
	p := rowPoint(tb.List(), 1, 0.5)
	click(r, p.X, p.Y)
	tb.List().OnSelect = func() { tb.SetCount(0); tb.List().InsertRows(0, 2) }
	click(r, p.X, p.Y) // other rows, for all the table knows
	if !slices.Equal(got, []int{1}) {
		t.Errorf("clicked rows %v, want 1", got)
	}
}
