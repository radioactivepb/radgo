package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radui-go/v2/window"
)

// #308: InsertRows and RemoveRows move an open rename and a running
// drag of the list's own rows with their rows.

func TestInsertRowsDuringRename(t *testing.T) {
	names := []string{"apple", "banana", "cherry", "date"}
	l := NewList(len(names), func(i int) string { return names[i] })
	var got []string
	l.OnRename = func(i int, s string) { got = append(got, fmt.Sprintf("%s->%s", names[i], s)) }
	r, _ := newTestRoot(t, 300, 300, l)
	r.Layout()
	l.Focus()
	l.Select(2)
	if !l.BeginEdit(2) { // rename "cherry"
		t.Fatal("BeginEdit")
	}
	names = slices.Insert(names, 0, "NEW") // the model gets a new first item
	l.InsertRows(0, 1)
	r.Layout()
	if e := l.EditingRow(); e != 3 {
		t.Errorf("EditingRow = %d after InsertRows(0, 1): cherry is row 3 now (selection %v)", e, l.Selected())
	}
	if want := l.editRect(3); l.rename.field.Rect() != want {
		t.Errorf("editor at %v, row 3 at %v", l.rename.field.Rect(), want)
	}
	typeText(r, "kiwi")
	press(r, window.KeyEnter, 0)
	if !slices.Equal(got, []string{"cherry->kiwi"}) {
		t.Errorf("renamed %v, want cherry->kiwi", got)
	}
}

func TestRemoveRowsDuringRename(t *testing.T) {
	names := []string{"apple", "banana", "cherry", "date"}
	l := NewList(len(names), func(i int) string { return names[i] })
	var got []string
	l.OnRename = func(i int, s string) { got = append(got, fmt.Sprintf("%s->%s", names[i], s)) }
	r, _ := newTestRoot(t, 300, 300, l)
	r.Layout()
	l.Focus()
	l.Select(1)
	if !l.BeginEdit(1) { // rename "banana"
		t.Fatal("BeginEdit")
	}
	names = slices.Delete(names, 1, 2) // banana is deleted elsewhere
	l.RemoveRows(1, 1)
	r.Layout()
	if e := l.EditingRow(); e != -1 {
		t.Errorf("EditingRow = %d after its row was removed", e)
	}
	typeText(r, "kiwi")
	press(r, window.KeyEnter, 0)
	if len(got) != 0 {
		t.Errorf("the renamed row was removed, yet OnRename ran: %v", got)
	}

	// A rename below a removed block moves up with its row.
	l.Select(2)
	if !l.BeginEdit(2) { // "date"
		t.Fatal("BeginEdit")
	}
	names = slices.Delete(names, 0, 1)
	l.RemoveRows(0, 1)
	r.Layout()
	press(r, window.KeyEnd, 0)
	typeText(r, "2")
	press(r, window.KeyEnter, 0)
	if !slices.Equal(got, []string{"date->date2"}) {
		t.Errorf("renamed %v, want date->date2", got)
	}
}

func TestInsertRowsDuringDragOut(t *testing.T) {
	items := []string{"a", "b", "c", "d", "e", "f"}
	l := NewList(len(items), func(i int) string { return items[i] })
	l.Reorderable = true
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	var moves []string
	l.OnMove = func(rows []int, to int) {
		for _, i := range rows {
			moves = append(moves, items[i])
		}
	}
	r, _ := dnd235Root(t, 300, 400, Column(l).WithPadding(Pad(10)))
	from, to := dnd235Row(l, 1, 0.5), dnd235Row(l, 4, 0.9)
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: from.X, Y: from.Y})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: from.X, Y: from.Y})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: from.X, Y: from.Y + 10})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: to.X, Y: to.Y})
	if l.dnd.outRows == nil {
		t.Fatal("no drag")
	}
	items = slices.Insert(items, 0, "NEW") // "b" is row 2 now
	l.InsertRows(0, 1)
	if !slices.Equal(l.dnd.outRows, []int{2}) {
		t.Errorf("drag rows %v after InsertRows(0, 1), want [2]", l.dnd.outRows)
	}
	r.Layout()
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: to.X, Y: to.Y + 1})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: to.X, Y: to.Y + 1})
	if !slices.Equal(moves, []string{"b"}) {
		t.Errorf("the user dragged b; OnMove moved %v", moves)
	}
}

func TestRemoveRowsDuringDragOut(t *testing.T) {
	l := NewList(6, func(i int) string { return fmt.Sprint(i) })
	l.dnd.outRows = []int{1, 3, 4}
	l.RemoveRows(2, 2) // rows 2 and 3
	if !slices.Equal(l.dnd.outRows, []int{1, 2}) {
		t.Errorf("drag rows %v, want [1 2]", l.dnd.outRows)
	}
	l.RemoveRows(0, 3)
	if l.dnd.outRows != nil {
		t.Errorf("drag rows %v after all of them were removed, want nil", l.dnd.outRows)
	}
}

// #309: a variable-height Tree scrolls.
func TestVarTreeScrolls(t *testing.T) {
	roots := make([]int, 200)
	for i := range roots {
		roots[i] = i
	}
	tr := NewTree(roots, func(int) []int { return nil }, func(n int) string { return fmt.Sprint("node ", n) })
	tr.MeasureRow = func(i int, w float64) float64 { return 30 + float64(i%3)*10 }
	tr.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, tr)
	r.Layout()
	tr.ScrollToRow(0)
	r.Layout()
	y0 := tr.s.off.Y
	for range 10 {
		r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 10, Precise: true})
	}
	r.Layout()
	if tr.s.off.Y == y0 {
		t.Errorf("10 wheel steps did not scroll a variable-height tree (offset %v, max %v)", tr.s.off.Y, tr.s.max().Y)
	}
}

func TestVarTreeExpandCollapse(t *testing.T) {
	kids := func(n int) []int {
		if n < 100 {
			return []int{n*1000 + 1000, n*1000 + 1001, n*1000 + 1002}
		}
		return nil
	}
	roots := make([]int, 50)
	for i := range roots {
		roots[i] = i
	}
	tr := NewTree(roots, kids, func(n int) string { return fmt.Sprint("node ", n) })
	tr.MeasureRow = func(i int, w float64) float64 { return 20 + float64(i%2)*15 }
	tr.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, tr)
	r.Layout()
	h0 := tr.s.content.H
	tr.SetExpanded(2, true)
	r.Layout()
	if tr.Count() != 53 || tr.Node(3) != 3000 || tr.Node(6) != 3 {
		t.Fatalf("expanded: count %d, rows 3, 6 = %v, %v", tr.Count(), tr.Node(3), tr.Node(6))
	}
	if tr.s.content.H <= h0 {
		t.Errorf("content height %v after expanding, was %v", tr.s.content.H, h0)
	}
	for range 10 {
		r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 10, Precise: true})
	}
	r.Layout()
	if tr.s.off.Y == 0 {
		t.Error("the expanded variable-height tree did not scroll")
	}
	tr.SetExpanded(2, false)
	r.Layout()
	if tr.Count() != 50 || tr.s.content.H != h0 {
		t.Errorf("collapsed: count %d, content height %v, want 50, %v", tr.Count(), tr.s.content.H, h0)
	}
}

// #310: a Table redraws the cells List().InsertRows, RemoveRows and
// RefreshRow change.
func TestTableInsertRowsStaleCells(t *testing.T) {
	rows := []string{"alpha", "beta", "gamma"}
	tb := NewTable([]TableColumn{{Title: "Name"}}, len(rows), func(row, col int) string { return rows[row] })
	r, _ := newTestRoot(t, 300, 200, tb)
	r.Layout()
	if err := r.Frame(); err != nil { // paints, filling the cell cache
		t.Fatal(err)
	}
	before := tb.cells[[2]int{0, 0}]
	if before == nil {
		t.Fatal("paint did not cache row 0")
	}
	rows = slices.Insert(rows, 0, "NEW")
	tb.List().InsertRows(0, 1)
	tb.List().ScrollToRow(0)
	r.Layout()
	r.Frame()
	if tb.cells[[2]int{0, 0}] == before {
		t.Errorf("row 0 is %q now, but the table still draws the cached layout of %q", rows[0], "alpha")
	}
	before = tb.cells[[2]int{1, 0}]
	rows = slices.Delete(rows, 1, 2)
	tb.List().RemoveRows(1, 1)
	r.Layout()
	r.Frame()
	if before != nil && tb.cells[[2]int{1, 0}] == before {
		t.Errorf("after RemoveRows row 1 is %q, the cached layout is the removed row's", rows[1])
	}
	before = tb.cells[[2]int{0, 0}]
	keep := tb.cells[[2]int{1, 0}]
	rows[0] = "renamed"
	tb.List().RefreshRow(0)
	r.Layout()
	r.Frame()
	if before != nil && tb.cells[[2]int{0, 0}] == before {
		t.Errorf("after RefreshRow(0) row 0 is %q, the table draws the old cached layout", rows[0])
	}
	if keep != nil && tb.cells[[2]int{1, 0}] != keep {
		t.Error("RefreshRow(0) dropped row 1's cached layout too")
	}
}
