package widget

import (
	"slices"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func pointerDown(r *Root, p gfx.Point, mods window.Mods) {
	move(r, p.X, p.Y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: p.X, Y: p.Y, Mods: mods})
}

func dragRoot(t *testing.T, w Widget) *Root {
	r := NewRoot(&dragHost{testHost: newTestHost(300, 300)}, testTheme(t, Light))
	r.SetContent(w)
	r.Frame()
	return r
}

// An OnSelect that changes the rows as a drag starts ends the gesture:
// OnDragStart was given row -1 (#324).
func TestListDragStartRowsChanged(t *testing.T) {
	for _, out := range []bool{true, false} {
		l := NewListOf([]string{"a", "b", "c"}, nil)
		l.Multi, l.Reorderable = true, !out
		var got [][]int
		if out {
			l.OnDragStart = func(rows []int) *Drag { got = append(got, rows); return &Drag{} }
		}
		r := dragRoot(t, l)
		p, q := rowPoint(l.List, 1, 0.5), rowPoint(l.List, 2, 0.5)
		click(r, p.X, p.Y)
		n := 0
		l.OnSelect = func() {
			if n++; n == 2 {
				l.InsertItems(0, "new")
			}
		}
		pointerDown(r, p, window.ModPrimary) // deselects b
		move(r, q.X, q.Y)                    // picks b again
		if got != nil || l.dragging || l.pressRow != -1 || r.Dragging() != nil {
			t.Errorf("out %v: a drag after the rows changed: OnDragStart %v, dragging %v, pressRow %d", out, got, l.dragging, l.pressRow)
		}
	}
}

// A drag takes the items of the rows OnDragStart was given, also when
// it changes the rows, and its rows are followed (#324).
func TestListDragStartChangesRows(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c"}, nil)
	l.Reorderable = true
	l.OnDragStart = func([]int) *Drag {
		l.InsertItems(0, "new")
		return &Drag{}
	}
	r := dragRoot(t, l)
	p, q := rowPoint(l.List, 1, 0.5), rowPoint(l.List, 2, 0.5)
	pointerDown(r, p, 0)
	move(r, q.X, q.Y)
	d := r.Dragging()
	if d == nil {
		t.Fatal("no drag")
	}
	if items, _ := d.Items.([]string); !slices.Equal(items, []string{"b"}) || d.Label != "b" || !slices.Equal(l.dnd.outRows, []int{2}) {
		t.Errorf("items %v, label %q, rows %v; want b on row 2", d.Items, d.Label, l.dnd.outRows)
	}
}

// A press whose OnSelect removes the pressed row clicks no cell and
// activates nothing there (#324).
func TestTablePressRowsGone(t *testing.T) {
	n := 3
	tb := NewTable([]TableColumn{{Title: "a", Width: 200, Clickable: true}}, n, func(r, c int) string { return strconv.Itoa(r) })
	var got []int
	tb.OnCellClick = func(row, col int) { got = append(got, row) }
	tb.List().OnActivate = func(i int) { got = append(got, i) }
	dragRoot(t, tb)
	tb.List().OnSelect = func() { tb.SetCount(1) }
	p := rowPoint(tb.List(), 2, 0.5)
	for _, clicks := range []int{1, 2} {
		tb.SetCount(3)
		tb.List().Event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Clicks: clicks, Pos: tb.List().ToLocal(p)})
	}
	if got != nil {
		t.Errorf("callbacks for rows %v of 1", got)
	}
}

// A click on a tree's check box checks the node clicked, also when
// selecting it changed the rows above (#324).
func TestTreeCheckRowsChanged(t *testing.T) {
	tr := NewTree([]string{"a", "b"}, func(string) []string { return nil }, func(n string) string { return n })
	tr.Checkable = true
	r := dragRoot(t, tr)
	roots := []string{"new", "a", "b"}
	tr.OnSelect = func() { tr.SetRoots(roots) }
	click := func(i int) {
		p := rowPoint(&tr.List, i, 0.5)
		_, x := tr.checkBox(i, gfx.Rect{H: 28}, tr.Theme().Padding*0.5+18)
		p.X = tr.WindowRect().X + x - 12
		click(r, p.X, p.Y)
	}
	click(1)
	if got := tr.CheckedNodes(); !slices.Equal(got, []string{"b"}) {
		t.Errorf("checked %q, want b", got)
	}
	roots = []string{"a"} // and nothing when it took the node away
	click(2)
	if got := tr.CheckedNodes(); len(got) != 0 && !slices.Equal(got, []string{"b"}) {
		t.Errorf("checked %q", got)
	}
}

func tilePoint(g *GridView, i int) gfx.Point {
	b, wr := g.tileRect(i), g.WindowRect()
	return gfx.Point{X: wr.X + b.X + b.W/2, Y: wr.Y + b.Y - g.s.off.Y + b.H/2}
}

// A GridView whose OnSelect changes the tiles starts no drag of the
// tile pressed (#324).
func TestGridDragStartTilesChanged(t *testing.T) {
	for _, atPress := range []bool{true, false} {
		g := NewGridView(4, func(i int) string { return strconv.Itoa(i) })
		g.Multi = true
		var got [][]int
		g.OnDragStart = func(tiles []int) *Drag { got = append(got, tiles); return &Drag{} }
		r := dragRoot(t, g)
		p := tilePoint(g, 2)
		mods := window.Mods(0)
		if !atPress {
			click(r, p.X, p.Y)
			mods = window.ModPrimary // the press deselects, the drag picks again
		}
		n := 0
		g.OnSelect = func() {
			if n++; n == 2 || atPress {
				g.SetCount(3)
			}
		}
		pointerDown(r, p, mods)
		move(r, p.X+20, p.Y)
		if got != nil || r.Dragging() != nil {
			t.Errorf("at press %v: OnDragStart %v, %d tiles", atPress, got, g.Count())
		}
	}
}

// OnDragStart may remove the tiles it drags.
func TestGridDragStartRemovesTiles(t *testing.T) {
	names := []string{"a", "b", "c"}
	g := NewGridView(3, func(i int) string { return names[i] })
	g.OnDragStart = func([]int) *Drag {
		names = names[:1]
		g.SetCount(1)
		return &Drag{}
	}
	r := dragRoot(t, g)
	p := tilePoint(g, 2)
	pointerDown(r, p, 0)
	move(r, p.X+20, p.Y)
	if d := r.Dragging(); d == nil || d.Label != "c" {
		t.Errorf("drag %+v, want one of c", d)
	}
}

// A cancelled band puts back only tiles that are still there, when
// clearing the selection removed some (#324).
func TestGridBandCancelTilesGone(t *testing.T) {
	g := NewGridView(3, nil)
	g.Multi = true
	r := dragRoot(t, g)
	g.Select(2)
	g.OnSelect = func() {
		if g.Count() == 3 {
			g.SetCount(1)
		}
	}
	wr := g.WindowRect()
	pointerDown(r, gfx.Point{X: wr.X + 20, Y: wr.Y + wr.H - 20}, 0)
	g.Event(&PointerEvent{Kind: PointerCancel})
	if got := g.Selected(); slices.ContainsFunc(got, func(i int) bool { return i >= g.Count() }) {
		t.Errorf("selected %v of %d tiles", got, g.Count())
	}
}

// A drop after OnDragOver removed rows moves to a gap that exists.
func TestListDropRowsRemoved(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c", "d"}, nil)
	l.Reorderable = true
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	to := -1
	l.List.OnMove = func(_ []int, gap int) { to = gap }
	r := dragRoot(t, l)
	p := rowPoint(l.List, 0, 0.5)
	pointerDown(r, p, 0)
	move(r, p.X, p.Y+10)
	l.OnDragOver = func(*Drag, DropAt) window.DragAction {
		l.RemoveItems(1, 2)
		return window.DragNone
	}
	l.DragDrop(r.Dragging(), l.ToLocal(rowPoint(l.List, 3, 0.9)), window.DragMove)
	if to > l.Count() {
		t.Errorf("moved to gap %d of %d rows", to, l.Count())
	}
}

// A drag still running (handed to the desktop) does not keep row numbers
// that a later OnDragStart made stale, when that one is refused (#324).
func TestListDragStartRefusedOldDrag(t *testing.T) {
	l := NewListOf([]string{"a", "b", "c"}, nil)
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	r := dragRoot(t, l)
	p := rowPoint(l.List, 2, 0.5)
	pointerDown(r, p, 0)
	move(r, p.X+20, p.Y)
	l.OnDragStart = func([]int) *Drag {
		l.RemoveItems(0, 2)
		return nil
	}
	// The next press, before the first drag has ended.
	l.List.Event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Clicks: 1, Pos: l.ToLocal(p)})
	l.pressed = true
	l.List.Event(&PointerEvent{Kind: PointerMove, Pos: l.ToLocal(gfx.Point{X: p.X + 20, Y: p.Y})})
	for _, i := range l.dnd.outRows {
		if i >= l.Count() {
			t.Errorf("drag rows %v of %d", l.dnd.outRows, l.Count())
		}
	}
}
