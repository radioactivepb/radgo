package widget

import (
	"fmt"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// #328: dropping a row onto a List's pinned section header: rowAt gives
// the header, and dropAt must measure against where it is drawn, not
// its own place scrolled away above, so the drop lands by the rows the
// user sees.
func TestDropOnPinnedHeader328List(t *testing.T) {
	l := NewList(100, func(i int) string { return fmt.Sprint("r", i) })
	l.Reorderable = true
	l.OnDragStart = func([]int) *Drag { return &Drag{} }
	var moves [][]int
	l.OnMove = func(rows []int, to int) { moves = append(moves, append(slices.Clone(rows), to)) }
	l.SetSectionHeaders([]int{0, 50})
	r, _ := dnd235Root(t, 300, 400, Column(l).WithPadding(Pad(10)))
	l.ScrollToRow(40)
	r.Layout()
	h, pr := l.stickyRow()
	if h != 0 {
		t.Fatalf("pinned header %d, want 0 (off %v)", h, l.s.off.Y)
	}
	first := l.rowAtContent(l.s.off.Y + pr.H + 1)
	wr := l.WindowRect()
	to := gfx.Point{X: wr.X + 40, Y: wr.Y + pr.Y + pr.H*0.9}
	from := dnd235Row(l, first+5, 0.5)
	dnd235Drag(r, from, to, 0, true)
	if len(moves) != 1 || moves[0][1] < first-1 || moves[0][1] > first+1 {
		t.Fatalf("drop on the pinned header moved %v; want a place near row %d, which the user sees", moves, first)
	}

	// The upper part of the pinned header too: never the gap before the
	// header's own place.
	l.ScrollToRow(40)
	r.Layout()
	h, pr = l.stickyRow()
	first = l.rowAtContent(l.s.off.Y + pr.H + 1)
	l.OnDragOver = func(d *Drag, a DropAt) window.DragAction {
		if a.On {
			return window.DragNone
		}
		return window.DragCopy
	}
	at, act, _ := l.dropAt(&Drag{}, gfx.Point{X: 40, Y: pr.Y + pr.H*0.1})
	if h != 0 || act == window.DragNone || at.On || at.Index < first-1 || at.Index > first+1 {
		t.Fatalf("top of the pinned header: at %+v act %v, want the gap near %d", at, act, first)
	}
}

// A GridView's pinned header: the gap before the first tile shown under
// it, not one among the tiles hidden under it.
func TestDropOnPinnedHeader328Grid(t *testing.T) {
	g, r := sectionsGrid(t)
	var got []DropAt
	g.OnDragOver = func(d *Drag, at DropAt) window.DragAction {
		got = append(got, at)
		return window.DragCopy
	}
	r.Layout()
	cols := g.cols()
	// Offset 130: section 0's header is pinned at view 4..24 (content
	// 134..154); tile row 1 (content 94..144) is hidden under it, row 2
	// (154..204) is the first shown.
	g.s.setOffset(gfx.Point{Y: 130})
	if s, _ := g.stickyHeader(); s != 0 {
		t.Fatalf("pinned header %d", s)
	}
	for _, x := range []float64{20, 150, 280} {
		at, act := g.dropAt(&Drag{}, gfx.Point{X: x, Y: 6})
		if act == window.DragNone || at.On || at.Index != 2*cols {
			t.Fatalf("x %v on the pinned header: at %+v, want gap %d (first shown tile)", x, at, 2*cols)
		}
	}
}
