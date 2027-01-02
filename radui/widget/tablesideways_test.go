package widget

import (
	"bytes"
	"fmt"
	"math"
	"slices"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// newSideTable returns a table with six columns of 100, 602 in all.
func newSideTable() *Table {
	cols := make([]TableColumn, 6)
	for i := range cols {
		cols[i] = TableColumn{Title: fmt.Sprint("C", i), Width: 100}
	}
	tb := NewTable(cols, 1000, func(i, j int) string { return fmt.Sprintf("%d/%d", i, j) })
	tb.ScrollSideways = true
	return tb
}

// sideTable shows one; settle runs its animations to their end.
func sideTable(t testing.TB, rtl bool) (tb *Table, r *Root, settle func()) {
	t.Helper()
	tb = newSideTable()
	r, _ = newTestRoot(t, 240, 200, tb)
	now := animTestClock(r)
	if rtl {
		r.SetDirection(DirRTL)
	}
	r.Frame()
	return tb, r, func() {
		for range 200 {
			*now = now.Add(16 * time.Millisecond)
			r.Frame()
		}
	}
}

func bothWays(t *testing.T, f func(t *testing.T, rtl bool)) {
	t.Run("ltr", func(t *testing.T) { f(t, false) })
	t.Run("rtl", func(t *testing.T) { f(t, true) })
}

// at turns an x from the start edge into a window x.
func sideAt(rtl bool, x float64) float64 {
	if rtl {
		return 240 - x
	}
	return x
}

func sideShown(tb *Table, col int) bool {
	c := tb.colRect(col, 1)
	return c.X >= 0 && c.X+c.W <= tb.rect.W
}

// Without the option a table is as it was: the same pixels, no range to
// scroll sideways, and keys and wheel left to the widgets around it. With
// it, a table whose columns fit looks the same too.
func TestTableSidewaysOff(t *testing.T) {
	paint := func(on bool, last float64) []byte {
		tb := NewTable([]TableColumn{{Title: "A", Width: 90}, {Title: "B", Width: last}}, 50, func(i, j int) string { return fmt.Sprint(i, j) })
		tb.ScrollSideways = on
		r, h := newTestRoot(t, 240, 200, tb)
		r.Frame()
		return bytes.Clone(h.fb.Pix)
	}
	if !bytes.Equal(paint(false, 0), paint(true, 0)) || !bytes.Equal(paint(false, 100), paint(true, 100)) {
		t.Error("columns that fit are drawn in another way with ScrollSideways")
	}
	tb, r, _ := sideTable(t, false)
	tb.ScrollSideways = false
	tb.Relayout()
	r.Frame()
	tb.ScrollToColumn(5)
	tb.List().Focus()
	press(r, window.KeyRight, 0)
	r.Handle(window.ScrollEvent{X: 50, Y: 100, DX: 50, Precise: true})
	r.Frame()
	if s := tb.list.s; s.off.X != 0 || s.content.W != 240 || tb.colX(1) != 101 {
		t.Errorf("offset %v, content %v, second column at %v", s.off, s.content, tb.colX(1))
	}
}

// The header and the cells move together, and a press hits the column drawn
// under it.
func TestTableSidewaysHitAndDraw(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		tb, r, _ := sideTable(t, rtl)
		tb.Columns[3].Clickable = true
		sorted, clicked := -1, -1
		tb.OnSort = func(c int, _ bool) { sorted = c }
		tb.OnCellClick = func(_, c int) { clicked = c }
		drawn := map[int]gfx.Rect{}
		tb.PaintCell = func(_ *Painter, c TableCell) bool { drawn[c.Col] = c.Rect; return true }
		tb.ScrollToColumn(3)
		r.Frame()
		if got := tb.sideways(); got != 162 { // the end of column 3, and its border
			t.Fatalf("offset %v, want 162", got)
		}
		clear(drawn)
		tb.Invalidate()
		r.Frame()
		if len(drawn) != 4 || drawn[1].W == 0 || drawn[4].W == 0 {
			t.Errorf("drew columns %v, want 1 to 4, which show at least a pixel", drawn)
		}
		x := drawn[3].X + 5
		click(r, x, 10)
		click(r, x, 100)
		if sorted != 3 || clicked != 3 {
			t.Errorf("a click where column 3 is drawn sorts %d and clicks %d", sorted, clicked)
		}
		tb.List().ScrollToRow(900)
		tb.List().Select(700)
		tb.List().ScrollToEnd()
		if got := tb.sideways(); got != 162 {
			t.Errorf("scrolling the rows moved the columns to %v", got)
		}
		if y, h := tb.list.rowSpan(999); y+h-tb.list.s.off.Y > tb.list.rect.H-barWide {
			t.Error("the scroll bar covers the last row at the end")
		}
	})
}

// Shift and the wheel, a touchpad and a finger scroll sideways, over the
// header too; what turns up and down there goes to the page.
func TestTableSidewaysWheelAndFinger(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		dir := 1.0
		if rtl {
			dir = -1
		}
		for _, y := range []float64{10, 100} { // header, rows
			tb, r, settle := sideTable(t, rtl)
			r.Handle(window.ScrollEvent{X: 50, Y: y, DX: dir * 30, Precise: true})
			if got := tb.sideways(); got <= 0 {
				t.Errorf("y %v: a touchpad scrolled to %v", y, got)
			}
			tb, r, settle = sideTable(t, rtl)
			r.Handle(window.ScrollEvent{X: 50, Y: y, DY: 1, Mods: window.ModShift})
			settle()
			if got := tb.sideways(); got != 48 || tb.list.s.off.Y != 0 {
				t.Errorf("y %v: Shift and a wheel notch scrolled to %v, rows to %v", y, got, tb.list.s.off.Y)
			}
			tb, r, _ = sideTable(t, rtl)
			f := &fingers{r: r}
			f.down_(1, 120, y)
			for i := range 8 {
				f.move(1, 120-dir*float64(i)*10, y)
			}
			if got := tb.sideways(); got <= 0 {
				t.Errorf("y %v: a finger scrolled to %v", y, got)
			}
		}
		tb, _, _ := sideTable(t, rtl)
		if tb.Event(&PointerEvent{Kind: PointerScroll, Pos: gfx.Point{X: 50, Y: 10}, Scroll: gfx.Point{Y: 3}}) {
			t.Error("the header kept a wheel turned up and down")
		}
	})
}

// Right and Left go through the columns, a wide one in steps, and with the
// primary modifier by the view.
func TestTableSidewaysKeys(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		fwd, back := window.KeyRight, window.KeyLeft
		if rtl {
			fwd, back = back, fwd
		}
		tb, r, settle := sideTable(t, rtl)
		tb.List().Focus()
		for c := 2; c < 6; c++ {
			press(r, fwd, 0)
			settle()
			if !sideShown(tb, c) || c < 5 && sideShown(tb, c+1) {
				t.Fatalf("Right did not show column %d: offset %v", c, tb.sideways())
			}
		}
		end := tb.sideways()
		press(r, fwd, 0)
		settle()
		if end != 362 || tb.sideways() != end {
			t.Errorf("the end is at %v, past it %v", end, tb.sideways())
		}
		for c := 3; c >= 0; c-- {
			press(r, back, 0)
			settle()
			if !sideShown(tb, c) {
				t.Fatalf("Left did not show column %d: offset %v", c, tb.sideways())
			}
		}
		press(r, fwd, 0) // presses faster than the glide add up
		press(r, fwd, 0)
		settle()
		if !sideShown(tb, 3) {
			t.Errorf("two quick presses went to %v", tb.sideways())
		}
		tb.ScrollToColumn(0)
		press(r, fwd, window.ModPrimary)
		settle()
		if got := tb.sideways(); got != 216 {
			t.Errorf("a view on is %v, want 216", got)
		}
		tb.Columns[0].Width = 700 // wider than the view
		tb.Relayout()
		tb.ScrollToColumn(0)
		r.Frame()
		for i, want := range []float64{216, 432, 462} {
			press(r, fwd, 0)
			settle()
			if got := math.Round(tb.sideways()); got != want {
				t.Errorf("step %d through a wide column: %v, want %v", i, got, want)
			}
		}
		press(r, back, 0)
		settle()
		if got := math.Round(tb.sideways()); got != 246 {
			t.Errorf("back in a wide column: %v, want 246", got)
		}
		if tb.List().SelectedIndex() != -1 {
			t.Error("the keys changed the selection")
		}
	})
}

// A cell editor, a rename in a TreeTable and Space bring their column into
// view, and the editor stays on its cell as the table scrolls.
func TestTableSidewaysReveal(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		tb, r, _ := sideTable(t, rtl)
		tb.OnEdit = func(int, int, string) bool { return true }
		tb.Columns[4].Clickable = true
		clicks := 0
		tb.OnCellClick = func(int, int) { clicks++ }
		tb.List().Focus()
		tb.List().Select(0)
		press(r, window.KeySpace, 0)
		if clicks != 1 || !sideShown(tb, 4) {
			t.Errorf("Space: %d clicks, offset %v", clicks, tb.sideways())
		}
		press(r, window.KeyF2, 0)
		for c := range 6 {
			r.Frame()
			if _, col := tb.EditingCell(); col != c || !sideShown(tb, c) {
				t.Fatalf("Tab went to column %d, offset %v, want %d", col, tb.sideways(), c)
			}
			press(r, window.KeyTab, 0)
		}
		tb.EditCell(3, 2)
		r.Handle(window.ScrollEvent{X: 50, Y: 100, DX: 2, Precise: true})
		if got, want := tb.list.rename.field.Rect().X, tb.colRect(2, 1).X; got != want {
			t.Errorf("the editor is at %v, its column at %v", got, want)
		}
	})
	tt := NewTreeTable([]TableColumn{{Title: "A", Width: 200}, {Title: "B", Width: 200}, {Title: "Name", Width: 150}}, []int{1}, func(int) []int { return nil }, func(n, c int) string { return fmt.Sprint(n, c) })
	tt.TreeColumn, tt.ScrollSideways = 2, true
	tt.Tree().OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 240, 200, tt)
	r.Frame()
	tt.Tree().Focus()
	tt.Tree().Select(0)
	press(r, window.KeyRight, 0)
	if tt.sideways() != 0 {
		t.Error("plain Right in a TreeTable scrolled")
	}
	press(r, window.KeyF2, 0)
	if f := tt.list.rename.field; f == nil || f.Rect().X < 0 || f.Rect().X+f.Rect().W > 240 {
		t.Errorf("the rename is not in view: offset %v", tt.sideways())
	}
	press(r, window.KeyEscape, 0)
	tt.ScrollToColumn(0)
	r.ReduceMotion = true // no glide
	press(r, window.KeyRight, window.ModPrimary)
	if tt.sideways() == 0 {
		t.Error("Ctrl+Right in a TreeTable did not scroll")
	}
}

// ScrollToColumn before the first layout, and for a column just shown.
func TestTableScrollToColumn(t *testing.T) {
	tb := NewTable([]TableColumn{{Width: 200}, {Width: 200}, {Width: 200, Hidden: true}}, 3, func(int, int) string { return "" })
	tb.ScrollSideways = true
	tb.ScrollToColumn(1)
	r, _ := newTestRoot(t, 240, 200, tb)
	r.Frame()
	if !sideShown(tb, 1) {
		t.Errorf("asked before the layout: offset %v", tb.sideways())
	}
	tb.ScrollToColumn(2)
	tb.ScrollToColumn(-1)
	tb.ScrollToColumn(9)
	if got := tb.sideways(); got != 162 {
		t.Errorf("a hidden or missing column scrolled to %v", got)
	}
	tb.ShowColumn(2, true)
	tb.ScrollToColumn(2)
	if r.Frame(); !sideShown(tb, 2) {
		t.Errorf("a column just shown: offset %v", tb.sideways())
	}
	tb.ShowColumn(0, false)
	tb.ShowColumn(1, false)
	if r.Frame(); tb.sideways() != 0 || tb.list.s.content.W != 240 {
		t.Errorf("with one column left: offset %v, content %v", tb.sideways(), tb.list.s.content)
	}
}

// Columns without a Width share what is left, none below its MinWidth, and
// do not run over while they need not.
func TestTableSidewaysShare(t *testing.T) {
	for _, tc := range []struct {
		cols []TableColumn
		want []float64
	}{
		{[]TableColumn{{Width: 38}, {}, {}}, []float64{40, 99, 99}},
		{[]TableColumn{{MinWidth: 150}, {}, {}}, []float64{150, 44, 44}},
		{[]TableColumn{{MinWidth: 150}, {MinWidth: 150}, {}}, []float64{150, 150, 40}},
		{[]TableColumn{{Width: 400}, {MinWidth: 90}, {Hidden: true}}, []float64{400, 90, 0}},
	} {
		tb := NewTable(tc.cols, 1, func(int, int) string { return "" })
		tb.ScrollSideways = true
		r, _ := newTestRoot(t, 240, 100, tb)
		r.Frame()
		if !slices.Equal(tb.widths, tc.want) {
			t.Errorf("%+v: widths %v, want %v", tc.cols, tb.widths, tc.want)
		}
	}
}

// A column edge dragged past the table widens the column and scrolls along,
// and dragged back in the view it stays under the pointer.
func TestTableSidewaysResize(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		tb, r, settle := sideTable(t, rtl)
		button := func(x float64, down bool) {
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: down, X: sideAt(rtl, x), Y: 10})
		}
		move(r, sideAt(rtl, 101), 10)
		button(101, true)
		move(r, sideAt(rtl, 300), 10)
		if w := tb.Columns[0].Width; w != 239 {
			t.Errorf("the edge went to the table's: width %v, want 239", w)
		}
		settle()
		w := tb.Columns[0].Width
		if w < 1000 || math.Abs(tb.fromStart(tb.endX(0))-240) > 1.5 {
			t.Errorf("held past the edge: width %v, edge at %v", w, tb.fromStart(tb.endX(0)))
		}
		move(r, sideAt(rtl, 150), 10)
		settle()
		if got := tb.fromStart(tb.endX(0)); math.Abs(got-150) > 1.5 {
			t.Errorf("back in the view the edge is at %v, want 150", got)
		}
		button(150, false)
		// The last column's edge, at the end: the view must not run away
		// as the content gets narrower, until the release.
		tb.Columns[0].Width = 100
		tb.Relayout()
		r.Frame()
		tb.ScrollToColumn(5)
		r.Frame()
		off := tb.sideways()
		move(r, sideAt(rtl, 238), 10)
		button(238, true)
		for x := 237.0; x >= 200; x-- {
			move(r, sideAt(rtl, x), 10)
			r.Frame()
		}
		if w := tb.Columns[5].Width; w != 62 || tb.sideways() != off {
			t.Errorf("narrowing the last column: width %v, want 62; offset %v, was %v", w, tb.sideways(), off)
		}
		button(200, false)
		r.Frame()
		if got := tb.sideways(); got != off-38 || tb.side.stop != nil {
			t.Errorf("after the release: offset %v, want %v", got, off-38)
		}
	})
}

// A press at the very edge of the view does not scroll by itself.
func TestTableSidewaysPressAtEdge(t *testing.T) {
	tb, r, settle := sideTable(t, false)
	tb.Columns[1].Width = 138 // ends at 239
	tb.Relayout()
	r.Frame()
	move(r, 238, 10)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 238, Y: 10})
	move(r, 238, 11)
	settle()
	if tb.sideways() != 0 || tb.Columns[1].Width != 138 {
		t.Errorf("offset %v, width %v", tb.sideways(), tb.Columns[1].Width)
	}
}

// A header dragged to the edge scrolls, so a column can go anywhere.
func TestTableSidewaysReorder(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		tb, r, settle := sideTable(t, rtl)
		tb.ReorderColumns = true
		move(r, sideAt(rtl, 50), 10)
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: sideAt(rtl, 50), Y: 10})
		move(r, sideAt(rtl, 236), 10)
		settle()
		if got := tb.sideways(); got != 362 {
			t.Errorf("scrolled to %v, want the end at 362", got)
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: sideAt(rtl, 236), Y: 10})
		if got := tb.ColumnOrder(); !slices.Equal(got, []int{1, 2, 3, 4, 5, 0}) {
			t.Errorf("order %v", got)
		}
	})
}

// The bar for the rows stays at the table's edge wherever the columns are,
// and can be dragged there (PR 811).
func TestTableSidewaysRowBar(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		for _, c := range []int{0, 3, 5} {
			tb, r, _ := sideTable(t, rtl)
			tb.ScrollToColumn(c)
			r.Frame()
			off, x, y := tb.sideways(), sideAt(rtl, 236), tb.headerH()+10
			move(r, x, y)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
			move(r, x, y+45)
			r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: x, Y: y + 45})
			if tb.list.s.off.Y <= 0 || tb.sideways() != off || tb.list.s.dragBar != 0 {
				t.Errorf("column %d: offset %v, was %v sideways", c, tb.list.s.off, off)
			}
		}
	})
}

// A frame scrolled either way, or both ways at once, is the picture a full
// repaint gives on a host that keeps its last frame, and scrolling the rows
// still copies most of it.
func TestTableSidewaysPixels(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		for _, scale := range []float64{1, 1.5} {
			tb := newSideTable()
			ah := newAgedHost(300, 260, 2)
			ah.scale = scale
			r := NewRoot(copyHost{ah}, testTheme(t, Light))
			if rtl {
				r.SetDirection(DirRTL)
			}
			r.SetContent(Column(NewLabel("above"), Grow(tb, 1)).WithPadding(Pad(8)))
			tb.List().Select(1)
			tb.OnSort = func(int, bool) {}
			tb.ScrollToColumn(1)
			move(r, 60, 45) // on the header
			for range 3 {
				r.Frame()
			}
			copied := 0
			for i, d := range []gfx.Point{{X: 30}, {Y: 7}, {Y: 50}, {X: 50, Y: 20}, {X: -20}, {Y: 9}, {X: 2, Y: -9}, {Y: 3}} {
				s := &tb.list.s
				s.scrollBy(gfx.Point{Y: d.Y}, false)
				s.scrollBy(gfx.Point{X: d.X}, false)
				if i == 3 {
					s.scrollBy(gfx.Point{Y: 5}, false)
				}
				r.Frame()
				want := gfx.NewSurface(ah.shown.W, ah.shown.H)
				r.Paint(want)
				if n, at := diffPixels(ah.shown, want); n > 0 {
					t.Errorf("scale %v, step %d: %d pixels differ from a full repaint, first at %s", scale, i, n, at)
				}
				if wr := tb.WindowRect(); r.lastRects.area() < wr.W*wr.H/2 {
					copied++
				}
			}
			if copied != 4 {
				t.Errorf("scale %v: %d of 4 scrolls of the rows alone copied pixels", scale, copied)
			}
		}
	})
}

// Screen readers get what shows of a header and a cell as its bounds, the
// range to scroll, and can bring a column into view.
func TestTableSidewaysAccess(t *testing.T) {
	bothWays(t, func(t *testing.T, rtl bool) {
		tb, r, _ := sideTable(t, rtl)
		// A neighbour: what is cut off is still inside the window.
		r.SetContent(Row(WithSize(tb, 240, 200), Grow(NewLabel("x"), 1)).WithGap(0))
		r.host.(*testHost).w = 700
		r.accCells, r.accTree = true, nil
		r.Frame()
		find := func(role a11y.Role, name string) *a11y.Node {
			t.Helper()
			for _, n := range r.AccessTree("w").Nodes {
				if n.Role == role && n.Name == name {
					return n
				}
			}
			t.Fatalf("no %q", name)
			return nil
		}
		table := tb.WindowRect()
		check := func(col int, w float64, off bool) {
			t.Helper()
			for _, n := range []*a11y.Node{find(a11y.RoleColumnHeader, fmt.Sprint("C", col)), find(a11y.RoleTableCell, fmt.Sprintf("1/%d", col))} {
				in := n.Bounds.X >= table.X && n.Bounds.X+n.Bounds.W <= table.X+table.W
				if n.Bounds.W != w || in == off || (n.States&a11y.Offscreen != 0) != off {
					t.Errorf("%q: bounds %v, states %v in a table at %v", n.Name, n.Bounds, n.States, table)
				}
			}
		}
		check(0, 100, false)
		check(2, 39, false) // from 201 to 240
		check(3, 100, true)
		s := find(a11y.RoleTable, "").Scroll
		if s.ContentW != 602 || s.ViewW != 240 || s.RightToLeft != rtl {
			t.Errorf("Scroll %+v", s)
		}
		r.HandleAccess(a11y.Request{Node: find(a11y.RoleTableCell, "1/3").ID, Kind: a11y.ScrollIntoView})
		if r.Frame(); !sideShown(tb, 3) {
			t.Errorf("a cell scrolled into view: offset %v", tb.sideways())
		}
		check(3, 100, false)
		check(0, 100, true)
		r.HandleAccess(a11y.Request{Node: find(a11y.RoleColumnHeader, "C5").ID, Kind: a11y.ScrollIntoView})
		if r.Frame(); !sideShown(tb, 5) {
			t.Errorf("a header scrolled into view: offset %v", tb.sideways())
		}
	})
}

// A variable-height table keeps the columns where they are as its rows are
// measured and scrolled, and shows its last row whole.
func TestTableSidewaysVariableHeight(t *testing.T) {
	tb, r, _ := sideTable(t, false)
	l := tb.List()
	l.SetVariableHeight(true)
	l.MeasureRow = func(i int, _ float64) float64 { return 20 + float64(i%3)*15 }
	r.Frame()
	tb.ScrollToColumn(5)
	l.ScrollToRow(999)
	r.Frame()
	y, h := l.rowSpan(999)
	if tb.sideways() != 362 || y+h-l.s.off.Y > l.rect.H-barWide {
		t.Errorf("offset %v, last row from %v to %v of %v", tb.sideways(), y-l.s.off.Y, y+h-l.s.off.Y, l.rect.H)
	}
}

func BenchmarkTableSidewaysPaint(b *testing.B) {
	cols := make([]TableColumn, 500)
	for i := range cols {
		cols[i] = TableColumn{Title: "C", Width: 100}
	}
	tb := NewTable(cols, 1000, func(i, j int) string { return "cell" })
	tb.ScrollSideways = true
	r, _ := newTestRoot(b, 800, 600, tb)
	for i := range b.N {
		tb.ScrollToColumn(i % 500)
		r.Frame()
	}
}

// A key for the rows does not stop the columns half way, and a column
// shown while they move stays shown.
func TestTableSidewaysGlide(t *testing.T) {
	for _, vary := range []bool{false, true} {
		tb, r, settle := sideTable(t, false)
		l := tb.List()
		l.SetVariableHeight(vary)
		r.Frame()
		l.Focus()
		press(r, window.KeyRight, 0)
		r.Frame()
		press(r, window.KeyDown, 0)
		press(r, window.KeyPageDown, 0)
		settle()
		if !sideShown(tb, 2) || l.SelectedIndex() <= 0 {
			t.Errorf("variable height %v: offset %v, row %d", vary, tb.sideways(), l.SelectedIndex())
		}
		tb.ScrollToColumn(0)
		press(r, window.KeyRight, window.ModPrimary)
		tb.ScrollToColumn(0)
		settle()
		if !sideShown(tb, 0) {
			t.Errorf("variable height %v: a glide took column 0 away, to %v", vary, tb.sideways())
		}
	}
}

// A finger drags the thumb of the bar under a TreeTable and a Table alike.
func TestTableSidewaysThumbByFinger(t *testing.T) {
	cols := newSideTable().Columns
	tt := NewTreeTable(cols, []int{1, 2, 3}, func(int) []int { return nil }, func(n, _ int) string { return fmt.Sprint(n) })
	tt.ScrollSideways = true
	for _, w := range []Widget{newSideTable(), tt} {
		r, _ := newTestRoot(t, 240, 200, w)
		r.Frame()
		f := &fingers{r: r}
		f.down_(1, 30, 194)
		for x := 30.0; x <= 90; x += 10 {
			f.move(1, x, 194)
		}
		tb := w.(interface{ accTable() *Table }).accTable()
		if got := tb.sideways(); got < 100 {
			t.Errorf("%T: dragging the thumb by 60 scrolled to %v", w, got)
		}
	}
}
