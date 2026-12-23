package widget

import (
	"fmt"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestEmptyStateLayout(t *testing.T) {
	ran := 0
	e := NewEmptyState(searchIcon, "No results", "Nothing matches your search. Try fewer words, or check the spelling of the ones you typed.")
	e.SetAction("Clear search", func() { ran++ })
	r, h := newTestRoot(t, 600, 400, Grow(e, 1))
	r.Layout()
	th := r.theme
	if e.rect.W != 600 || e.rect.H != 400 {
		t.Fatalf("empty state %+v", e.rect)
	}
	// Everything is centred on the middle line and stacked in order.
	mid := 300.0
	if c := e.iconR.X + e.iconR.W/2; math.Abs(c-mid) > 0.5 || e.iconR.W != emptyIcon {
		t.Errorf("icon %+v", e.iconR)
	}
	parts := []Widget{e.title, e.text, e.action}
	y := e.iconR.Y + e.iconR.H
	for i, w := range parts {
		wr := w.WidgetBase().rect
		if c := wr.X + wr.W/2; math.Abs(c-mid) > 0.5 {
			t.Errorf("part %d centred at %v: %+v", i, c, wr)
		}
		if wr.Y < y+th.Spacing-0.01 {
			t.Errorf("part %d at y %v overlaps the one above (ends %v)", i, wr.Y, y)
		}
		y = wr.Y + wr.H
	}
	// The block is centred vertically, and the text wraps at 26 em.
	top, bottom := e.iconR.Y, y
	if math.Abs((top+bottom)/2-200) > 1 {
		t.Errorf("block %v..%v not centred in 400", top, bottom)
	}
	if e.text.rect.W > 26*th.FontSize+0.01 || e.text.rect.H < 2*th.FontSize {
		t.Errorf("text %+v did not wrap at %v", e.text.rect, 26*th.FontSize)
	}
	// The icon is drawn muted in its square.
	fb := frameOf(r, h)
	if lo, hi := inkX(fb, gfx.Rect{X: 0, Y: e.iconR.Y, W: 600, H: e.iconR.H}, th.Window); lo < int(e.iconR.X) || hi > int(e.iconR.X+e.iconR.W) || lo < 0 {
		t.Errorf("icon ink %d..%d outside %+v", lo, hi, e.iconR)
	}
	clickIn(r, e.action, e.action.Bounds())
	if ran != 1 {
		t.Errorf("action ran %d times", ran)
	}

	// Parts can go: no icon, no text, no button.
	e.Icon = nil
	e.SetText("")
	e.SetAction("", nil)
	r.Layout()
	if e.Action() != nil || len(e.Children()) != 2 || !e.text.Hidden() {
		t.Errorf("after removing: action %v children %d", e.Action(), len(e.Children()))
	}
	if c := e.title.rect.Y + e.title.rect.H/2; math.Abs(c-200) > 1 {
		t.Errorf("title alone centred at %v", c)
	}
	// SetAction twice reuses the button.
	e.SetAction("One", nil)
	b := e.Action()
	e.SetAction("Two", func() { ran += 10 })
	if e.Action() != b || b.Text() != "Two" || b.Kind != ButtonPrimary {
		t.Errorf("second SetAction: %v %q", e.Action() == b, b.Text())
	}

	// Too small: the block starts at the top instead of above it.
	small := NewEmptyState(searchIcon, "No results", "Some text")
	r2, _ := newTestRoot(t, 120, 60, Grow(small, 1))
	r2.Layout()
	if small.iconR.Y < 0 {
		t.Errorf("icon at %v in a 60 px view", small.iconR.Y)
	}
	m := MeasureChild(small, Constraints{MaxW: 120, MaxH: Inf})
	if m.W > 120 || m.H < emptyIcon+20 {
		t.Errorf("measure in 120: %+v", m)
	}
}

func TestEmptyStateAccess(t *testing.T) {
	e := NewEmptyState(searchIcon, "No notes", "Notes you write appear here.")
	e.SetAction("New note", nil)
	r, _ := newTestRoot(t, 400, 300, Grow(e, 1))
	tree := r.AccessTree("w")
	if find(tree, a11y.RoleHeading, "No notes") == nil || find(tree, a11y.RoleLabel, "Notes you write appear here.") == nil ||
		find(tree, a11y.RoleButton, "New note") == nil {
		t.Errorf("tree\n%s", dump(tree))
	}
	press(r, window.KeyTab, 0)
	if r.Focus() != e.Action() {
		t.Errorf("tab: focus %T", r.Focus())
	}
}

func TestListPlaceholder(t *testing.T) {
	items := []string{}
	l := NewList(0, func(i int) string { return items[i] })
	l.Grow = 1
	ran := 0
	ph := NewEmptyState(nil, "No notes", "")
	ph.SetAction("New note", func() { ran++ })
	l.SetPlaceholder(ph)
	if l.Placeholder() != ph {
		t.Fatal("Placeholder")
	}
	r, h := newTestRoot(t, 300, 300, Column(l))
	r.Layout()
	if len(l.Children()) != 1 || ph.rect != (gfx.Rect{W: l.rect.W, H: l.rect.H}) {
		t.Fatalf("placeholder not shown: children %d rect %+v in %+v", len(l.Children()), ph.rect, l.rect)
	}
	frameOf(r, h)
	clickIn(r, ph.Action(), ph.Action().Bounds())
	if ran != 1 {
		t.Errorf("placeholder button ran %d", ran)
	}
	tree := r.AccessTree("w")
	list := find(tree, a11y.RoleList, "")
	if list == nil || find(tree, a11y.RoleButton, "New note") == nil {
		t.Fatalf("tree\n%s", dump(tree))
	}

	// Rows come: the placeholder goes, the focus on its button moves to
	// the list.
	ph.Action().Focus()
	items = []string{"a", "b"}
	l.SetCount(2)
	r.Layout()
	if len(l.Children()) != 0 || ph.Parent() != nil {
		t.Errorf("placeholder still attached: %d children", len(l.Children()))
	}
	if r.Focus() != l {
		t.Errorf("focus %T, want the list", r.Focus())
	}
	tree = r.AccessTree("w")
	if find(tree, a11y.RoleButton, "New note") != nil {
		t.Errorf("placeholder in the tree with rows\n%s", dump(tree))
	}
	// And back.
	items = nil
	l.SetCount(0)
	r.Layout()
	if len(l.Children()) != 1 {
		t.Errorf("placeholder not back")
	}
	// Removing it.
	l.SetPlaceholder(nil)
	r.Layout()
	if len(l.Children()) != 0 || ph.Parent() != nil {
		t.Errorf("SetPlaceholder(nil) left %d children", len(l.Children()))
	}
	frameOf(r, h)
}

func TestListPlaceholderRows(t *testing.T) {
	// Row widgets and the placeholder share the list's children.
	n := 3
	l := NewList(n, nil)
	l.Row = func(i int, reuse Widget) Widget {
		if lb, ok := reuse.(*Label); ok {
			lb.SetText(fmt.Sprint("row ", i))
			return lb
		}
		return NewLabel(fmt.Sprint("row ", i))
	}
	l.Grow = 1
	ph := NewEmptyState(nil, "Empty", "")
	l.SetPlaceholder(ph)
	r, h := newTestRoot(t, 300, 300, Column(l))
	r.Layout()
	if len(l.Children()) != 3 || ph.Parent() != nil {
		t.Fatalf("with rows: %d children", len(l.Children()))
	}
	l.SetCount(0)
	r.Layout()
	if len(l.Children()) != 1 || l.Children()[0] != ph {
		t.Fatalf("no rows: children %v", l.Children())
	}
	l.SetCount(5)
	r.Layout()
	if len(l.Children()) != 5 || ph.Parent() != nil {
		t.Errorf("rows again: %d children", len(l.Children()))
	}
	frameOf(r, h)
}

// A list whose Row is taken away drops the row widgets it shows: with
// no Row and no placeholder, syncRows still runs while it has children.
func TestListRowCleared(t *testing.T) {
	l := NewList(3, nil)
	l.Row = func(i int, reuse Widget) Widget { return NewLabel(fmt.Sprint("row ", i)) }
	l.Grow = 1
	r, h := newTestRoot(t, 300, 300, Column(l))
	r.Layout()
	if len(l.Children()) != 3 {
		t.Fatalf("with rows: %d children", len(l.Children()))
	}
	l.Row = nil
	l.Relayout()
	r.Layout()
	if len(l.Children()) != 0 {
		t.Errorf("Row cleared: %d children left", len(l.Children()))
	}
	// Nothing to do on later passes.
	l.Relayout()
	r.Layout()
	if len(l.Children()) != 0 {
		t.Errorf("second pass: %d children", len(l.Children()))
	}
	frameOf(r, h)
}

func TestTablePlaceholder(t *testing.T) {
	tb := NewTable([]TableColumn{{Title: "Name"}, {Title: "Size"}}, 0, func(row, col int) string { return "" })
	tb.Grow = 1
	ph := NewEmptyState(nil, "No files", "This folder is empty.")
	tb.SetPlaceholder(ph)
	r, h := newTestRoot(t, 400, 300, Column(tb))
	r.Layout()
	if ph.Parent() == nil {
		t.Fatal("table placeholder not shown")
	}
	// Under the header.
	if pr, tr := ph.WindowRect(), tb.WindowRect(); pr.Y < tr.Y+tb.headerH()-0.01 || pr.Y+pr.H > tr.Y+tr.H+0.01 {
		t.Errorf("placeholder %+v, table %+v header %v", pr, tr, tb.headerH())
	}
	tree := r.AccessTree("w")
	if find(tree, a11y.RoleTable, "") == nil || find(tree, a11y.RoleHeading, "No files") == nil {
		t.Errorf("tree\n%s", dump(tree))
	}
	frameOf(r, h)
	tb.SetCount(3)
	r.Layout()
	if ph.Parent() != nil {
		t.Error("placeholder shown with rows")
	}
}

func TestTreePlaceholder(t *testing.T) {
	var roots []string
	tr := NewTree(roots, func(string) []string { return nil }, func(s string) string { return s })
	tr.Grow = 1
	ph := NewEmptyState(nil, "No bookmarks", "")
	tr.SetPlaceholder(ph)
	r, _ := newTestRoot(t, 300, 300, Column(tr))
	r.Layout()
	if ph.Parent() == nil {
		t.Fatal("tree placeholder not shown")
	}
	tr.SetRoots([]string{"a"})
	r.Layout()
	if ph.Parent() != nil {
		t.Error("tree placeholder shown with a root")
	}
}

// A variable-height list (#224) shows the placeholder too: syncVar and
// syncRows share setRowKids, which adds it while there are no rows.
func TestListPlaceholderVariableHeight(t *testing.T) {
	n := 0
	l := NewList(n, nil)
	l.SetVariableHeight(true)
	l.Row = func(i int, reuse Widget) Widget {
		if lb, ok := reuse.(*Label); ok {
			lb.SetText(fmt.Sprint("row ", i))
			return lb
		}
		return NewLabel(fmt.Sprint("row ", i))
	}
	l.Grow = 1
	ph := NewEmptyState(nil, "Empty", "")
	l.SetPlaceholder(ph)
	r, h := newTestRoot(t, 300, 300, Column(l))
	r.Layout()
	if len(l.Children()) != 1 || l.Children()[0] != ph || ph.rect != (gfx.Rect{W: l.rect.W, H: l.rect.H}) {
		t.Fatalf("no rows: children %v, placeholder %+v in %+v", l.Children(), ph.rect, l.rect)
	}
	l.SetCount(4)
	r.Layout()
	if len(l.Children()) != 4 || ph.Parent() != nil {
		t.Errorf("with rows: %d children, placeholder parent %v", len(l.Children()), ph.Parent())
	}
	l.SetCount(0)
	r.Layout()
	if len(l.Children()) != 1 || l.Children()[0] != ph {
		t.Errorf("no rows again: children %v", l.Children())
	}
	// A PaintRow list (no Row) keeps its placeholder logic as well.
	l.Row = nil
	l.SetCount(2)
	r.Layout()
	if len(l.Children()) != 0 {
		t.Errorf("PaintRow list with rows: %d children", len(l.Children()))
	}
	frameOf(r, h)
}
