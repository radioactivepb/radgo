package widget

import (
	"fmt"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// varHeight is a deterministic spread of row heights, 12 to 131 px.
func varHeight(i int) float64 {
	k := int64(i) // i*i overflows an int on 386
	return float64(12 + (k*37+k*k*7)%120)
}

// newVarList returns a variable-height list of n rows of heights
// h (indexed by row, so tests can change them), laid out in a 300x200
// root, and a count of MeasureRow calls.
func newVarList(t testing.TB, n int, h *[]float64) (*List, *Root, *int) {
	t.Helper()
	*h = make([]float64, n)
	for i := range *h {
		(*h)[i] = varHeight(i)
	}
	calls := new(int)
	l := NewList(n, nil)
	l.EstimatedRowHeight = 40
	l.MeasureRow = func(i int, w float64) float64 {
		*calls++
		return (*h)[i]
	}
	l.PaintRow = func(p *Painter, i int, r gfx.Rect, st RowState) {}
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, l)
	return l, r, calls
}

// winY returns row i's top in the list's own (window) coordinates.
func winY(l *List, i int) float64 { return l.rowTop(i) - l.s.off.Y }

func TestVarListMeasuresOnlyVisibleRows(t *testing.T) {
	var h []float64
	l, r, calls := newVarList(t, 100_000, &h)
	first, last := l.visible()
	if first != 0 || last < 2 {
		t.Fatalf("visible %d..%d", first, last)
	}
	// The first pass measures the rows the estimate puts on screen.
	if *calls > 200/40+1 {
		t.Fatalf("%d MeasureRow calls for %d visible rows", *calls, last-first)
	}
	// The visible rows have their own heights, one after another.
	var y float64
	for i := first; i < last; i++ {
		if top, hh := l.rowSpan(i); top != y || hh != h[i] {
			t.Fatalf("row %d at %v height %v, want %v height %v", i, top, hh, y, h[i])
		}
		y += h[i]
	}
	// The rest are estimated.
	v := l.vh
	if v.measured != *calls {
		t.Fatalf("%d rows measured, %d calls", v.measured, *calls)
	}
	if got, want := l.contentH(), v.total+float64(100_000-v.measured)*40; got != want {
		t.Fatalf("content height %v, want %v", got, want)
	}
	// A frame does not measure again.
	before := *calls
	r.Layout()
	r.Frame()
	if *calls != before {
		t.Fatalf("relayout measured %d rows again", *calls-before)
	}
}

// Scrolling up into rows only estimated measures them, and what was on
// screen moves exactly by the scroll, however wrong the estimate was.
func TestVarListAnchorHoldsWhileScrollingUp(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 5000, &h)
	l.ScrollToRow(3000)
	r.Layout()
	first, last := l.visible()
	if first > 3000 || last <= 3000 {
		t.Fatalf("row 3000 not shown: %d..%d", first, last)
	}
	for step := 0; step < 60; step++ {
		probe, _ := l.visible()
		probe++ // a row on screen, measured
		y0 := winY(l, probe)
		off0 := l.s.off.Y
		r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: -3, Precise: true}) // 30 px up
		r.Layout()
		if l.s.off.Y == off0 && off0 == 0 {
			break
		}
		if got := winY(l, probe); got != y0+30 {
			t.Fatalf("step %d: row %d moved from %v to %v, want %v", step, probe, y0, got, y0+30)
		}
	}
}

// Rows above the view that change height leave the view still.
func TestVarListRemeasureAboveKeepsView(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 400, &h)
	for range 40 { // scroll down through the rows, measuring them
		r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 10, Precise: true})
	}
	r.Layout()
	first, _ := l.visible()
	if first < 10 {
		t.Fatalf("did not scroll: first %d", first)
	}
	probe := first + 1
	y0 := winY(l, probe)
	for i := 0; i < first-2; i++ {
		h[i] += 17
		l.RefreshRow(i)
	}
	r.Layout()
	if got := winY(l, probe); got != y0 {
		t.Fatalf("row %d moved from %v to %v", probe, y0, got)
	}
	// They are measured again once on screen.
	l.ScrollToRow(0)
	r.Layout()
	if got := l.rowTop(1); got != h[0] {
		t.Fatalf("row 1 at %v, want %v", got, h[0])
	}
}

func TestVarListInsertAndRemoveKeepView(t *testing.T) {
	for _, variable := range []bool{false, true} {
		var h []float64
		l, r, _ := newVarList(t, 300, &h)
		if !variable {
			l.SetVariableHeight(false)
			r.Layout()
		}
		l.ScrollToRow(150)
		l.Select(150)
		r.Layout()
		first, _ := l.visible()
		probe := first + 1
		y0 := winY(l, probe)
		// Rows come in above the view and at its top row.
		ins := make([]float64, 25)
		for i := range ins {
			ins[i] = 33
		}
		h = append(h[:10], append(ins[:5], h[10:]...)...)
		l.InsertRows(10, 5)
		h = append(h[:first+5], append(ins[:20], h[first+5:]...)...)
		l.InsertRows(first+5, 20)
		r.Layout()
		probe += 25
		if got := winY(l, probe); got != y0 {
			t.Fatalf("variable %v: after insert row %d at %v, want %v", variable, probe, got, y0)
		}
		if got := l.Selected(); len(got) != 1 || got[0] != 175 || l.cursor != 175 {
			t.Fatalf("variable %v: selection %v cursor %d, want 175", variable, got, l.cursor)
		}
		// Rows below the view: nothing moves.
		l.InsertRows(290, 3)
		h = append(h[:290], append(ins[:3], h[290:]...)...)
		r.Layout()
		if got := winY(l, probe); got != y0 {
			t.Fatalf("variable %v: insert below moved row %d to %v", variable, probe, got)
		}
		// Removing rows above: the view stays.
		l.RemoveRows(0, 12)
		h = h[12:]
		probe -= 12
		r.Layout()
		if got := winY(l, probe); got != y0 {
			t.Fatalf("variable %v: after remove row %d at %v, want %v", variable, probe, got, y0)
		}
		if got := l.Selected(); len(got) != 1 || got[0] != 163 {
			t.Fatalf("variable %v: selection %v, want 163", variable, got)
		}
		// Removing the selected row drops it; the cursor goes to the
		// row after it.
		l.RemoveRows(160, 5)
		if got := l.Selected(); len(got) != 0 || l.cursor != 160 {
			t.Fatalf("variable %v: selection %v cursor %d", variable, got, l.cursor)
		}
		if l.Count() != 300+28-12-5 {
			t.Fatalf("count %d", l.Count())
		}
		// Out of range does nothing; a negative at counts from 0.
		l.RemoveRows(l.Count(), 4)
		l.InsertRows(5, 0)
		l.RemoveRows(-3, 4)
		if l.Count() != 300+28-12-5-1 {
			t.Fatalf("count %d after edge cases", l.Count())
		}
	}
}

// At the top, rows inserted at the top go above the view (a chat that
// loads older messages).
func TestVarListInsertAtTopKeepsFirstRow(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 20, &h)
	h = append(make([]float64, 10), h...)
	for i := 0; i < 10; i++ {
		h[i] = 25
	}
	l.InsertRows(0, 10)
	r.Layout()
	if got := winY(l, 10); got != 0 {
		t.Fatalf("old first row at %v, want 0", got)
	}
	if l.s.off.Y != 400 { // the new rows are estimated until shown
		t.Fatalf("offset %v, want 400", l.s.off.Y)
	}
	// An empty list shows rows inserted into it from the top.
	e := NewList(0, func(int) string { return "x" })
	e.SetVariableHeight(true)
	r2, _ := newTestRoot(t, 300, 200, e)
	e.InsertRows(0, 50)
	r2.Layout()
	if e.s.off.Y != 0 {
		t.Fatalf("empty list then insert: offset %v", e.s.off.Y)
	}
}

func TestVarListStickToBottom(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 3, &h)
	l.StickToBottom = true
	grow := func(k int) {
		for range k {
			h = append(h, varHeight(len(h)))
		}
		l.SetCount(len(h))
		r.Layout()
	}
	grow(100)
	if !l.AtEnd() || l.s.off.Y == 0 {
		t.Fatalf("not at the end: off %v max %v", l.s.off.Y, l.s.max().Y)
	}
	// The last rows are measured, so the end is the true end.
	if _, last := l.visible(); last != len(h) {
		t.Fatalf("last visible %d of %d", last, len(h))
	}
	// The last row grows: still at the end.
	h[len(h)-1] += 50
	l.RefreshRow(len(h) - 1)
	r.Layout()
	if !l.AtEnd() {
		t.Fatal("not at the end after the last row grew")
	}
	// Scrolled away, growing does not move the view.
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: -10, Precise: true})
	r.Layout()
	if l.AtEnd() {
		t.Fatal("still at the end after scrolling up")
	}
	first, _ := l.visible()
	y0 := winY(l, first+1)
	grow(20)
	if got := winY(l, first+1); got != y0 || l.AtEnd() {
		t.Fatalf("view moved to %v (was %v), at end %v", got, y0, l.AtEnd())
	}
	// ScrollToEnd sticks again.
	l.ScrollToEnd()
	grow(5)
	if !l.AtEnd() {
		t.Fatal("not at the end after ScrollToEnd and growth")
	}
	// Without StickToBottom the view stays where it is.
	l.StickToBottom = false
	off := l.s.off.Y
	grow(5)
	if l.s.off.Y != off {
		t.Fatalf("offset %v, want %v", l.s.off.Y, off)
	}
}

// ScrollToEnd shows the bottom of a last row taller than the view.
func TestVarListScrollToEndTallRow(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 50, &h)
	h[49] = 900
	l.ScrollToEnd()
	r.Layout()
	if !l.AtEnd() || l.s.off.Y != l.contentH()-200 {
		t.Fatalf("off %v, content %v", l.s.off.Y, l.contentH())
	}
	// For an equal-height list too.
	l.SetVariableHeight(false)
	l.ScrollToRow(0)
	l.ScrollToEnd()
	r.Layout()
	if !l.AtEnd() {
		t.Fatal("equal-height list not at the end")
	}
}

func TestVarListScrollToRowLandsExactly(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 100_000, &h)
	for _, i := range []int{70_000, 12, 99_999, 50_000, 0, 50_001} {
		l.ScrollToRow(i)
		r.Layout()
		top, hh := l.rowSpan(i)
		if hh != h[i] {
			t.Fatalf("row %d not measured: %v, want %v", i, hh, h[i])
		}
		if top < l.s.off.Y || top+hh > l.s.off.Y+200 {
			t.Fatalf("row %d at %v..%v, view %v..%v", i, top, top+hh, l.s.off.Y, l.s.off.Y+200)
		}
	}
	// A row taller than the view shows its top.
	h[40_000] = 700
	l.ScrollToRow(40_000)
	r.Layout()
	if top := l.rowTop(40_000); top != l.s.off.Y {
		t.Fatalf("tall row at %v, view at %v", top, l.s.off.Y)
	}
	// Out of the tree, the row is shown once laid out.
	var h2 []float64
	l2, _, _ := newVarList(t, 1000, &h2)
	r2 := l2.Root()
	r2.SetContent(NewLabel("x"))
	l2.ScrollToRow(500)
	r2.SetContent(l2)
	r2.Layout()
	if top, hh := l2.rowSpan(500); top < l2.s.off.Y || top+hh > l2.s.off.Y+200 || hh != h2[500] {
		t.Fatalf("row 500 at %v height %v, view at %v", top, hh, l2.s.off.Y)
	}
}

func TestVarListKeyboardAndPointer(t *testing.T) {
	var h []float64
	l, r, _ := newVarList(t, 1000, &h)
	l.Multi = true
	r.SetFocus(l)
	// A click picks the row under the pointer, whatever its height.
	y := l.rowTop(2) + h[2] - 1
	click(r, 50, y)
	if got := l.Selected(); len(got) != 1 || got[0] != 2 {
		t.Fatalf("click at %v selected %v, want [2]", y, got)
	}
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, window.ModShift)
	if got := l.Selected(); len(got) != 2 || got[0] != 3 || got[1] != 4 {
		t.Fatalf("selection %v, want [3 4]", got)
	}
	press(r, window.KeyEnd, 0)
	r.Layout()
	if l.cursor != 999 || !l.AtEnd() {
		t.Fatalf("End: cursor %d at end %v", l.cursor, l.AtEnd())
	}
	press(r, window.KeyPageUp, 0)
	r.Layout()
	c := l.cursor
	if c >= 999 || c < 990 {
		t.Fatalf("Page Up went to %d", c)
	}
	top, hh := l.rowSpan(c)
	if top < l.s.off.Y || top+hh > l.s.off.Y+200 {
		t.Fatalf("cursor row %d not shown", c)
	}
	press(r, window.KeyPageDown, 0)
	if l.cursor <= c {
		t.Fatalf("Page Down from %d went to %d", c, l.cursor)
	}
	press(r, window.KeyHome, 0)
	r.Layout()
	if l.cursor != 0 || l.s.off.Y != 0 {
		t.Fatalf("Home: cursor %d off %v", l.cursor, l.s.off.Y)
	}
	// Past the last row picks nothing.
	short := NewList(2, func(int) string { return "a" })
	short.SetVariableHeight(true)
	r2, _ := newTestRoot(t, 300, 200, short)
	click(r2, 50, 190)
	if len(short.Selected()) != 0 {
		t.Fatalf("click below the rows selected %v", short.Selected())
	}
}

func TestVarListReorderGap(t *testing.T) {
	var h []float64
	l, _, _ := newVarList(t, 50, &h)
	for _, c := range []struct {
		y    float64
		want int
	}{{-5, 0}, {0, 0}, {h[0]/2 - 1, 0}, {h[0] / 2, 1}, {h[0] + 1, 1}, {h[0] + h[1] - 1, 2}, {1e9, 50}} {
		if got := l.gapAt(c.y); got != c.want {
			t.Errorf("gapAt(%v) = %d, want %d", c.y, got, c.want)
		}
	}
	// A drag moves rows by their real heights.
	moved := []int{}
	l.Reorderable = true
	l.OnMove = func(rows []int, to int) { moved = append(append(moved, rows...), to) }
	r := l.Root()
	y0 := l.rowTop(0) + 3
	move(r, 50, y0)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 50, Y: y0})
	to := l.rowTop(3) + 1
	move(r, 50, to)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 50, Y: to})
	if len(moved) != 2 || moved[0] != 0 || moved[1] != 3 {
		t.Fatalf("moved %v, want row 0 to gap 3", moved)
	}
}

func TestVarListAccess(t *testing.T) {
	l := NewList(500, func(i int) string { return strings.Repeat("word ", 1+i%9) })
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 120, 300, l)
	tr := r.AccessTree("w")
	ln := find(tr, a11y.RoleList, "")
	if ln == nil || len(ln.Children) < 2 {
		t.Fatal("no list node or rows")
	}
	y := tr.Nodes[ln.Children[0]].Bounds.Y
	seen := map[float64]bool{}
	for k, id := range ln.Children {
		n := tr.Nodes[id]
		if n.Role != a11y.RoleListItem {
			t.Fatalf("row %d role %v", k, n.Role)
		}
		if n.Bounds.Y != y {
			t.Fatalf("row %d at %v, want %v (rows touch)", k, n.Bounds.Y, y)
		}
		_, h := l.rowSpan(k)
		if n.Bounds.H != h {
			t.Fatalf("row %d height %v, want %v", k, n.Bounds.H, h)
		}
		seen[h] = true
		y += n.Bounds.H
	}
	if len(seen) < 2 {
		t.Fatal("all rows the same height: text did not wrap")
	}
}

func TestVarListTextWrapsAndWidthChange(t *testing.T) {
	long := strings.Repeat("wrap me ", 20)
	l := NewList(3, func(i int) string {
		if i == 1 {
			return long
		}
		return "short"
	})
	l.SetVariableHeight(true)
	r, host := newTestRoot(t, 400, 300, l)
	_, h0 := l.rowSpan(0)
	_, h1 := l.rowSpan(1)
	if h0 != l.rowH() {
		t.Fatalf("one-line row %v, want RowHeight %v", h0, l.rowH())
	}
	if h1 <= h0 {
		t.Fatalf("wrapped row %v not taller than %v", h1, h0)
	}
	host.w = 200
	r.Layout()
	_, h1n := l.rowSpan(1)
	if h1n <= h1 {
		t.Fatalf("narrower: wrapped row %v, was %v", h1n, h1)
	}
	r.Frame() // paints the wrapped rows
}

// rowBox is a Row widget of a given height that can change.
type rowBox struct {
	Base
	h float64
}

func (b *rowBox) Measure(c Constraints) Size { return c.Clamp(Size{c.MaxW, b.h}) }

func TestVarListRowWidgets(t *testing.T) {
	heights := make([]float64, 200)
	for i := range heights {
		heights[i] = varHeight(i)
	}
	built := 0
	l := NewList(len(heights), nil)
	l.Row = func(i int, reuse Widget) Widget {
		b, _ := reuse.(*rowBox)
		if b == nil {
			b = &rowBox{}
			built++
		}
		b.h = heights[i]
		b.Relayout()
		return b
	}
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, l)
	check := func(when string) {
		t.Helper()
		first, last := l.visible()
		if len(l.children) != last-first {
			t.Fatalf("%s: %d children for rows %d..%d", when, len(l.children), first, last)
		}
		for i := first; i < last; i++ {
			w := l.rows[i]
			if w == nil {
				t.Fatalf("%s: row %d has no widget", when, i)
			}
			rr := w.WidgetBase().rect
			if top, h := l.rowSpan(i); rr.Y != top || rr.H != heights[i] || h != heights[i] {
				t.Fatalf("%s: row %d rect %v, want y %v h %v", when, i, rr, top, heights[i])
			}
		}
	}
	check("start")
	// A row widget whose content grows is measured again on relayout.
	w := l.rows[1].(*rowBox)
	heights[1] += 40
	w.h = heights[1]
	w.Relayout()
	r.Layout()
	check("grown")
	for range 30 {
		r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 10, Precise: true})
	}
	r.Layout()
	check("scrolled")
	if built > 20 {
		t.Fatalf("built %d row widgets; spares were not reused", built)
	}
	// RefreshRow rebinds the row with its own widget.
	first, _ := l.visible()
	heights[first+1] = 77
	l.RefreshRow(first + 1)
	r.Layout()
	check("refreshed")
	r.Frame()
}

func TestListOfInsertRemoveItems(t *testing.T) {
	l := NewListOf([]string{"c", "d"}, nil)
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, l)
	l.SelectItem("d")
	l.InsertItems(0, "a", "b")
	l.InsertItems(99, "e")
	r.Layout()
	if got := strings.Join(l.Items(), ""); got != "abcde" {
		t.Fatalf("items %q", got)
	}
	if v, _ := l.SelectedItem(); v != "d" {
		t.Fatalf("selected %q, want d", v)
	}
	l.RemoveItems(-1, 3) // a, b
	l.RemoveItems(2, 9)  // e
	l.InsertItems(0)
	if got := strings.Join(l.Items(), ""); got != "cd" || l.Count() != 2 {
		t.Fatalf("items %q count %d", got, l.Count())
	}
	if v, _ := l.SelectedItem(); v != "d" {
		t.Fatalf("selected %q, want d", v)
	}
}

// Switching modes keeps the top row.
func TestListSetVariableHeightKeepsTopRow(t *testing.T) {
	l := NewList(1000, func(int) string { return "row" })
	r, _ := newTestRoot(t, 300, 200, l)
	l.ScrollToRow(500)
	r.Layout()
	top, _ := l.visible()
	l.SetVariableHeight(true)
	r.Layout()
	if !l.VariableHeight() {
		t.Fatal("not variable")
	}
	if got, _ := l.visible(); got != top {
		t.Fatalf("top row %d, want %d", got, top)
	}
	l.SetVariableHeight(true) // no change
	l.SetVariableHeight(false)
	r.Layout()
	if got, _ := l.visible(); got != top || l.VariableHeight() {
		t.Fatalf("back: top row %d, want %d", got, top)
	}
}

// Scrolling a variable-height list into rows only estimated (which
// moves the view back onto its anchor after the pixels were copied)
// still paints every frame like a full repaint.
func TestVarListScrollBlit(t *testing.T) {
	for _, scale := range []float64{1, 1.5} {
		ah := newAgedHost(320, 300, 1)
		ah.scale = scale
		r := NewRoot(copyHost{ah}, testTheme(t, Light))
		l := NewList(2000, func(i int) string { return strings.Repeat("word ", 1+(i*7)%23) })
		l.SetVariableHeight(true)
		l.StickToBottom = true
		r.SetContent(l)
		frame := func(what string) {
			t.Helper()
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			want := gfx.NewSurface(ah.shown.W, ah.shown.H)
			r.Paint(want)
			if n, at := diffPixels(ah.shown, want); n > 0 {
				t.Fatalf("scale %v, %s: %d pixels differ from a full repaint, first at %s", scale, what, n, at)
			}
		}
		frame("start")
		if !l.AtEnd() {
			t.Fatal("a StickToBottom list does not start at its end")
		}
		for i, dy := range []float64{-30, -200, -7, 45, -500, 12, -12} {
			l.s.scrollBy(gfx.Point{Y: dy}, false)
			frame(fmt.Sprint("scroll ", i))
		}
		l.ScrollToRow(1000)
		frame("jump")
		for i := 0; i < 10; i++ {
			l.s.scrollBy(gfx.Point{Y: -40}, false)
			frame(fmt.Sprint("up ", i))
		}
		l.InsertRows(990, 4)
		frame("insert")
	}
}

// A theme with a bigger font measures the rows again.
func TestVarListThemeChange(t *testing.T) {
	l := NewList(50, func(i int) string { return strings.Repeat("text ", 1+i%5) })
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 200, 300, l)
	_, h0 := l.rowSpan(4)
	big := testTheme(t, Light)
	big.FontSize *= 2
	r.SetTheme(big)
	r.Layout()
	if _, h1 := l.rowSpan(4); h1 <= h0 {
		t.Fatalf("row height %v after a bigger theme, was %v", h1, h0)
	}
}

// A Row widget that holds the focus and scrolls out of view gives the
// focus to the list, whose cursor goes to that row, as in an
// equal-height list.
func TestVarListFocusedRowScrollsOut(t *testing.T) {
	l := NewList(500, nil)
	l.Row = func(i int, reuse Widget) Widget {
		f, _ := reuse.(*TextField)
		if f == nil {
			f = NewTextField("")
		}
		f.SetText(fmt.Sprint("row ", i))
		return f
	}
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, l)
	f := l.rows[1]
	r.SetFocus(f)
	if r.Focus() != f {
		t.Fatal("field not focused")
	}
	for range 20 {
		r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 10, Precise: true})
	}
	r.Layout()
	if r.Focus() != Widget(l) || l.cursor != 1 {
		t.Fatalf("focus %T cursor %d, want the list on row 1", r.Focus(), l.cursor)
	}
}

// idxBox is a row widget whose handler holds the index it was bound to,
// as the ListOf docs suggest.
type idxBox struct {
	Base
	hit func() int
}

func (b *idxBox) Measure(c Constraints) Size { return c.Clamp(Size{c.MaxW, 20}) }

// Row widgets that move with InsertRows and RemoveRows are rebound to
// their new indices, with themselves as reuse, so handlers that captured
// the index act on the right row.
func TestListRowsReboundAfterInsertRemove(t *testing.T) {
	bind := func(l *List) {
		l.Row = func(i int, reuse Widget) Widget {
			b, _ := reuse.(*idxBox)
			if b == nil {
				b = &idxBox{}
			}
			b.hit = func() int { return i }
			return b
		}
	}
	check := func(t *testing.T, l *List, r *Root, when string) {
		t.Helper()
		r.Layout()
		if len(l.rows) == 0 {
			t.Fatalf("%s: no row widgets", when)
		}
		for i, w := range l.rows {
			if got := w.(*idxBox).hit(); got != i {
				t.Fatalf("%s: row %d's handler acts on row %d", when, i, got)
			}
		}
	}
	run := func(t *testing.T, l *List, r *Root, insert func(at, n int), remove func(at, n int)) {
		check(t, l, r, "start")
		w3 := l.rows[3]
		insert(1, 2)
		if l.rows[5] != w3 {
			t.Fatal("row 3's widget was not kept (reuse) when it moved to 5")
		}
		check(t, l, r, "insert")
		remove(0, 3)
		if l.rows[2] != w3 {
			t.Fatal("row 5's widget was not kept (reuse) when it moved to 2")
		}
		check(t, l, r, "remove")
	}
	for _, variable := range []bool{false, true} {
		t.Run(fmt.Sprintf("List/variable=%v", variable), func(t *testing.T) {
			l := NewList(50, nil)
			bind(l)
			l.SetVariableHeight(variable)
			r, _ := newTestRoot(t, 300, 200, l)
			run(t, l, r, l.InsertRows, l.RemoveRows)
		})
		t.Run(fmt.Sprintf("ListOf/variable=%v", variable), func(t *testing.T) {
			items := make([]string, 50)
			for i := range items {
				items[i] = fmt.Sprint(i)
			}
			l := NewListOf(items, nil)
			bind(l.List)
			l.SetVariableHeight(variable)
			r, _ := newTestRoot(t, 300, 200, l)
			run(t, l.List, r, func(at, n int) { l.InsertItems(at, make([]string, n)...) }, l.RemoveItems)
		})
	}
}

// A variable-height list starts at its end (StickToBottom), whether
// SetVariableHeight comes before or after the rows are set.
func TestVarListStartsAtEndEitherOrder(t *testing.T) {
	text := func(i int) string { return fmt.Sprint("row ", i) }
	for _, first := range []bool{false, true} {
		l := NewList(0, text)
		l.StickToBottom = true
		if first {
			l.SetVariableHeight(true)
			l.SetCount(500)
		} else {
			l.SetCount(500)
			l.SetVariableHeight(true)
		}
		r, _ := newTestRoot(t, 300, 200, l)
		r.Layout()
		if !l.AtEnd() || l.s.off.Y == 0 {
			t.Fatalf("variable first %v: not at the end: off %v max %v", first, l.s.off.Y, l.s.max().Y)
		}
	}
}

// Estimates far above the real heights take more than one layout's
// passes to settle: the list asks for another layout, and every row on
// screen ends up measured.
func TestVarListSettlesFromHighEstimate(t *testing.T) {
	l := NewList(1000, nil)
	l.EstimatedRowHeight = 2000
	l.MeasureRow = func(int, float64) float64 { return 4 }
	l.PaintRow = func(*Painter, int, gfx.Rect, RowState) {}
	l.SetVariableHeight(true)
	r, _ := newTestRoot(t, 300, 200, l)
	for range 4 {
		r.Layout()
	}
	first, last := l.visible()
	if last-first < 50 {
		t.Fatalf("rows %d..%d on screen, want 50", first, last)
	}
	for i := first; i < last; i++ {
		if !l.vh.fresh(i) {
			t.Fatalf("row %d on screen is not measured (rows %d..%d)", i, first, last)
		}
	}
}
