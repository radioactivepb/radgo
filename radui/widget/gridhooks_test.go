package widget

import (
	"reflect"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestGridViewClickActivates(t *testing.T) {
	g, r := gridTestView(t, 10, false)
	g.ClickActivates = true
	var act, cur []int
	g.OnActivate = func(i int) { act = append(act, i) }
	g.OnCursor = func(i int) { cur = append(cur, i) }
	selects := 0
	g.OnSelect = func() { selects++ }
	g.Select(0)

	x, y := gridTileCenter(5)
	gridClick(r, x, y, window.ButtonLeft, 0)
	if !reflect.DeepEqual(act, []int{5}) || !reflect.DeepEqual(cur, []int{5}) {
		t.Fatalf("click: activated %v, cursor calls %v", act, cur)
	}
	if g.CursorTile() != 5 {
		t.Fatalf("CursorTile = %d", g.CursorTile())
	}
	gridWantSel(t, g, 0) // the selection stays
	if selects != 0 {
		t.Fatal("OnSelect called")
	}

	// A press on one tile let go over another activates nothing.
	act = nil
	x2, y2 := gridTileCenter(6)
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	move(r, x2, y2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x2, Y: y2})
	if act != nil {
		t.Fatalf("release elsewhere activated %v", act)
	}

	// A cancelled press (a touch that became a pan) activates nothing.
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	g.Event(&PointerEvent{Kind: PointerCancel})
	g.Event(&PointerEvent{Kind: PointerUp, Pos: gfx.Point{X: x, Y: y}, Button: window.ButtonLeft})
	if act != nil {
		t.Fatalf("cancelled press activated %v", act)
	}

	// Each click of a double click activates once.
	act = nil
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y})
	gridClick(r, x, y, window.ButtonLeft, 0)
	gridClick(r, x, y, window.ButtonLeft, 0)
	if !reflect.DeepEqual(act, []int{5, 5}) {
		t.Fatalf("double click activated %v", act)
	}

	// Keys work as without it.
	act = nil
	r.SetFocus(g)
	press(r, window.KeyRight, 0)
	press(r, window.KeyEnter, 0)
	if !reflect.DeepEqual(act, []int{6}) {
		t.Fatalf("Enter activated %v", act)
	}
}

func TestGridViewClickActivatesOff(t *testing.T) {
	g, r := gridTestView(t, 10, false)
	var act []int
	g.OnActivate = func(i int) { act = append(act, i) }
	x, y := gridTileCenter(3)
	gridClick(r, x, y, window.ButtonLeft, 0)
	if act != nil {
		t.Fatalf("single click activated %v without ClickActivates", act)
	}
	gridWantSel(t, g, 3)
}

func TestGridViewOnHover(t *testing.T) {
	g, r := gridTestView(t, 10, false)
	var got []int
	g.OnHover = func(i int) { got = append(got, i) }
	x, y := gridTileCenter(1)
	move(r, x, y)
	move(r, x+1, y) // same tile: no call
	x, y = gridTileCenter(2)
	move(r, x, y)
	move(r, 4+60*2+55, y) // the gap between tiles 2 and 3
	g.Event(&PointerEvent{Kind: PointerLeave})
	if want := []int{1, 2, -1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OnHover calls %v, want %v", got, want)
	}
	// SetCount dropping the hovered tile reports -1.
	move(r, x, y)
	got = nil
	g.SetCount(2)
	if want := []int{-1}; !reflect.DeepEqual(got, want) {
		t.Fatalf("after SetCount: %v, want %v", got, want)
	}
}

func TestGridViewOnCursor(t *testing.T) {
	g, r := gridTestView(t, 10, true)
	var got []int
	g.OnCursor = func(i int) { got = append(got, i) }
	g.Select(1) // the program: no call
	r.SetFocus(g)
	press(r, window.KeyRight, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)
	press(r, window.KeyDown, 0)                 // no move: no call
	press(r, window.KeyLeft, window.ModPrimary) // cursor only
	x, y := gridTileCenter(0)
	gridClick(r, x, y, window.ButtonLeft, 0)
	if want := []int{2, 6, 9, 8, 0}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OnCursor calls %v, want %v", got, want)
	}
}

func TestGridViewOnCursorRTL(t *testing.T) {
	g, r := gridTestView(t, 10, false)
	r.SetDirection(DirRTL)
	r.Layout()
	var got []int
	g.OnCursor = func(i int) { got = append(got, i) }
	g.Select(1)
	r.SetFocus(g)
	press(r, window.KeyLeft, 0) // forward in right to left
	if want := []int{2}; !reflect.DeepEqual(got, want) {
		t.Fatalf("OnCursor calls %v, want %v", got, want)
	}
}

func TestGridViewOnScrollAndTopSection(t *testing.T) {
	g, r := sectionsGrid(t)
	var offs []gfx.Point
	g.OnScroll = func(p gfx.Point) { offs = append(offs, p) }
	if s := g.TopSection(); s != 0 {
		t.Fatalf("TopSection at the top = %d", s)
	}
	g.ScrollToSection(1)
	if len(offs) != 1 || offs[0].Y != 210 {
		t.Fatalf("OnScroll after ScrollToSection(1): %v", offs)
	}
	if s := g.TopSection(); s != 1 {
		t.Fatalf("TopSection = %d, want 1", s)
	}
	// Partway into section 1's tiles: still 1 (its header is pinned).
	g.s.setOffset(gfx.Point{Y: 300})
	if s := g.TopSection(); s != 1 {
		t.Fatalf("TopSection in section 1's tiles = %d", s)
	}
	if offs[len(offs)-1].Y != 300 {
		t.Fatalf("last OnScroll %v", offs[len(offs)-1])
	}
	// The wheel scrolls too.
	n := len(offs)
	g.s.setOffset(gfx.Point{})
	r.Handle(window.ScrollEvent{X: 100, Y: 100, DY: 3})
	r.Frame()
	if len(offs) == n {
		t.Fatal("no OnScroll for the wheel")
	}
	// No sections: -1.
	g.SetSections(nil)
	if s := g.TopSection(); s != -1 {
		t.Fatalf("TopSection without sections = %d", s)
	}
}

func TestGridViewTopSectionBeforeFirst(t *testing.T) {
	g, r := gridTestView(t, 30, false)
	g.SectionHeight = 20
	g.SetSections([]int{10, 20})
	r.Layout()
	if s := g.TopSection(); s != -1 {
		t.Fatalf("TopSection over tiles before the first section = %d", s)
	}
	g.ScrollToSection(0)
	if s := g.TopSection(); s != 0 {
		t.Fatalf("TopSection = %d, want 0", s)
	}
}

func TestGridViewCursorTileEmpty(t *testing.T) {
	g := NewGridView(0, nil)
	if c := g.CursorTile(); c != -1 {
		t.Fatalf("CursorTile of an empty grid = %d", c)
	}
	g.SetCount(3)
	if c := g.CursorTile(); c != 0 {
		t.Fatalf("CursorTile = %d", c)
	}
}

// A click on a tile only partly in view activates it: the press does
// not scroll the tile away from under the pointer.
func TestGridViewClickActivatesPartlyVisible(t *testing.T) {
	g, r := gridTestView(t, 20, false)
	g.ClickActivates = true
	var act []int
	g.OnActivate = func(i int) { act = append(act, i) }
	// Row 3 starts at y 184 in a 200-high view.
	gridClick(r, 29, 190, window.ButtonLeft, 0)
	if !reflect.DeepEqual(act, []int{12}) {
		t.Fatalf("activated %v, want [12]", act)
	}
}
