package widget

import (
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// gridTestView returns a grid of n 50x50 tiles 10 apart in a 300x200
// window: 4 columns (4 + 4*50 + 3*10 = 234, plus the scroll bar's
// strip), tile i at x 4+60*(i%4), y 4+60*(i/4).
func gridTestView(t *testing.T, n int, multi bool) (*GridView, *Root) {
	t.Helper()
	g := NewGridView(n, func(i int) string { return fmt.Sprint("tile ", i) })
	g.TileWidth, g.TileHeight, g.Spacing = 50, 50, 10
	g.Multi = multi
	r, _ := newTestRoot(t, 300, 200, g)
	return g, r
}

// gridTileCenter is the window point at the middle of tile i (LTR, no
// scroll).
func gridTileCenter(i int) (x, y float64) {
	return 4 + 60*float64(i%4) + 25, 4 + 60*float64(i/4) + 25
}

func gridClick(r *Root, x, y float64, btn window.Button, mods window.Mods) {
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: btn, Pressed: true, X: x, Y: y, Mods: mods})
	r.Handle(window.ButtonEvent{Button: btn, Pressed: false, X: x, Y: y, Mods: mods})
}

func gridWantSel(t *testing.T, g *GridView, want ...int) {
	t.Helper()
	if want == nil {
		want = []int{}
	}
	if got := g.Selected(); !reflect.DeepEqual(got, want) {
		t.Fatalf("Selected = %v, want %v", got, want)
	}
}

func TestGridViewGeometry(t *testing.T) {
	g, r := gridTestView(t, 10, false)
	if c := g.cols(); c != 4 {
		t.Fatalf("cols = %d, want 4", c)
	}
	if got, want := g.tileRect(5), (gfx.Rect{X: 64, Y: 64, W: 50, H: 50}); got != want {
		t.Fatalf("tileRect(5) = %v, want %v", got, want)
	}
	cases := []struct {
		p    gfx.Point
		want int
	}{
		{gfx.Point{X: 10, Y: 10}, 0},
		{gfx.Point{X: 89, Y: 89}, 5},
		{gfx.Point{X: 59, Y: 10}, -1}, // gap between columns
		{gfx.Point{X: 10, Y: 59}, -1}, // gap between rows
		{gfx.Point{X: 2, Y: 10}, -1},  // padding
		{gfx.Point{X: 89, Y: 149}, 9}, // last tile
		{gfx.Point{X: 149, Y: 149}, -1},
	}
	for _, c := range cases {
		if got := g.TileAt(c.p); got != c.want {
			t.Errorf("TileAt(%v) = %d, want %d", c.p, got, c.want)
		}
	}
	// 3 rows of 50 + 2 gaps + padding.
	if h := g.contentH(); h != 8+150+20 {
		t.Fatalf("contentH = %v", h)
	}
	// Right to left: tile 0 is at the top right.
	r.SetDirection(DirRTL)
	r.Layout()
	if got, want := g.tileRect(0), (gfx.Rect{X: 300 - 4 - 50, Y: 4, W: 50, H: 50}); got != want {
		t.Fatalf("RTL tileRect(0) = %v, want %v", got, want)
	}
	if got := g.TileAt(gfx.Point{X: 300 - 4 - 25, Y: 30}); got != 0 {
		t.Fatalf("RTL TileAt = %d, want 0", got)
	}
	if got := g.TileAt(gfx.Point{X: 300 - 64 - 25, Y: 89}); got != 5 {
		t.Fatalf("RTL TileAt = %d, want 5", got)
	}
}

// Only the visible tiles are built; scrolling recycles them.
func TestGridViewVirtualized(t *testing.T) {
	g := NewGridView(1_000_000, nil)
	g.TileWidth, g.TileHeight, g.Spacing = 50, 50, 10
	built := 0
	g.Tile = func(i int, reuse Widget) Widget {
		if reuse == nil {
			built++
			return NewLabel("")
		}
		reuse.(*Label).SetText(fmt.Sprint(i))
		return reuse
	}
	r, _ := newTestRoot(t, 300, 200, g)
	if n := len(g.children); n != 16 || built != 16 {
		t.Fatalf("children %d, built %d; want 16 (4 rows of 4)", n, built)
	}
	g.ScrollToTile(999_999)
	r.Layout()
	first, last := g.visible()
	if last != 1_000_000 || first < 999_980 {
		t.Fatalf("visible = %d..%d", first, last)
	}
	if built > 20 {
		t.Fatalf("built %d widgets; recycling should keep it near 16", built)
	}
	r.Paint(r.host.(*testHost).Framebuffer())
}

func TestGridViewMouseSelection(t *testing.T) {
	g, r := gridTestView(t, 10, true)
	sel := 0
	g.OnSelect = func() { sel++ }
	activated := -1
	g.OnActivate = func(i int) { activated = i }

	gridClick(r, 89, 89, window.ButtonLeft, 0)
	gridWantSel(t, g, 5)
	gridClick(r, 10, 10, window.ButtonLeft, window.ModShift)
	gridWantSel(t, g, 0, 1, 2, 3, 4, 5)
	x, y := gridTileCenter(2)
	gridClick(r, x, y, window.ButtonLeft, window.ModPrimary)
	gridWantSel(t, g, 0, 1, 3, 4, 5)
	// A click on empty space clears the selection.
	gridClick(r, 280, 190, window.ButtonLeft, 0)
	gridWantSel(t, g)
	if sel != 4 {
		t.Fatalf("OnSelect called %d times, want 4", sel)
	}
	// A double click activates.
	x, y = gridTileCenter(7)
	gridClick(r, x, y, window.ButtonLeft, 0)
	gridClick(r, x, y, window.ButtonLeft, 0)
	if activated != 7 {
		t.Fatalf("activated %d, want 7", activated)
	}
}

func TestGridViewSingleSelect(t *testing.T) {
	g, r := gridTestView(t, 10, false)
	gridClick(r, 89, 89, window.ButtonLeft, 0)
	x, y := gridTileCenter(1)
	gridClick(r, x, y, window.ButtonLeft, window.ModShift)
	gridWantSel(t, g, 1)
	press(r, window.KeyA, window.ModPrimary)
	gridWantSel(t, g, 1)
	// No band without Multi: a drag on empty space just clears.
	gridBandDrag(r, 280, 190, 10, 10, 0)
	gridWantSel(t, g)
	if g.band || g.bandPress {
		t.Fatal("a band in a single-select grid")
	}
}

func TestGridViewKeyboard(t *testing.T) {
	g, r := gridTestView(t, 10, true) // rows: 0-3, 4-7, 8-9
	g.Select(1)
	r.SetFocus(g)
	steps := []struct {
		k    window.Key
		mods window.Mods
		cur  int
		sel  []int
	}{
		{window.KeyRight, 0, 2, []int{2}},
		{window.KeyDown, 0, 6, []int{6}},
		{window.KeyDown, 0, 9, []int{9}}, // into the short last row
		{window.KeyDown, 0, 9, []int{9}},
		{window.KeyLeft, 0, 8, []int{8}},
		{window.KeyDown, 0, 8, []int{8}}, // the last row stays, not sideways
		{window.KeyRight, 0, 9, []int{9}},
		{window.KeyUp, 0, 5, []int{5}},
		{window.KeyUp, 0, 1, []int{1}},
		{window.KeyUp, 0, 1, []int{1}}, // top row stays
		{window.KeyLeft, 0, 0, []int{0}},
		{window.KeyLeft, 0, 0, []int{0}},
		{window.KeyRight, window.ModShift, 1, []int{0, 1}},
		{window.KeyDown, window.ModShift, 5, []int{0, 1, 2, 3, 4, 5}},
		{window.KeyRight, window.ModPrimary, 6, []int{0, 1, 2, 3, 4, 5}}, // cursor only
		{window.KeySpace, window.ModPrimary, 6, []int{0, 1, 2, 3, 4, 5, 6}},
		{window.KeyEnd, 0, 9, []int{9}},
		{window.KeyHome, 0, 0, []int{0}},
		{window.KeyPageDown, 0, 8, []int{8}}, // 200 px: 3 rows a page less one
		{window.KeyPageUp, 0, 0, []int{0}},
		{window.KeyA, window.ModPrimary, 0, []int{0, 1, 2, 3, 4, 5, 6, 7, 8, 9}},
	}
	for k, s := range steps {
		press(r, s.k, s.mods)
		if g.cursor != s.cur || !reflect.DeepEqual(g.Selected(), s.sel) {
			t.Fatalf("step %d (%v): cursor %d sel %v, want %d %v", k, s.k, g.cursor, g.Selected(), s.cur, s.sel)
		}
	}
	act := -1
	g.OnActivate = func(i int) { act = i }
	press(r, window.KeyEnter, 0)
	if act != 0 {
		t.Fatalf("Enter activated %d", act)
	}
	// Right to left: Right goes back, Left forward.
	r.SetDirection(DirRTL)
	r.Layout()
	g.Select(5)
	press(r, window.KeyLeft, 0)
	press(r, window.KeyLeft, 0)
	press(r, window.KeyRight, 0)
	if g.cursor != 6 {
		t.Fatalf("RTL cursor %d, want 6", g.cursor)
	}
}

// gridBandDrag presses at (x0, y0), moves to (x1, y1) in steps and
// releases.
func gridBandDrag(r *Root, x0, y0, x1, y1 float64, mods window.Mods) {
	move(r, x0, y0)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x0, Y: y0, Mods: mods})
	for k := 1; k <= 4; k++ {
		f := float64(k) / 4
		move(r, x0+(x1-x0)*f, y0+(y1-y0)*f)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x1, Y: y1, Mods: mods})
}

func TestGridViewRubberBand(t *testing.T) {
	g, r := gridTestView(t, 10, true)
	sel := 0
	g.OnSelect = func() { sel++ }
	// From the gap left of tile 5 to inside tile 2: tiles 1, 2, 5, 6
	// are touched (columns 1-2, rows 0-1).
	gridBandDrag(r, 60, 100, 130, 30, 0)
	gridWantSel(t, g, 1, 2, 5, 6)
	if sel == 0 || g.band {
		t.Fatalf("OnSelect %d, band %v", sel, g.band)
	}
	// With Ctrl the band toggles against the selection.
	gridBandDrag(r, 60, 100, 130, 115, window.ModPrimary) // rows 1: tiles 5, 6
	gridWantSel(t, g, 1, 2)
	// Escape cancels a band and puts the selection back.
	r.SetFocus(g)
	move(r, 238, 190)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 238, Y: 190, Mods: window.ModShift})
	move(r, 200, 100)
	move(r, 10, 10)
	if len(g.Selected()) < 8 {
		t.Fatalf("band selected %v", g.Selected())
	}
	press(r, window.KeyEscape, 0)
	gridWantSel(t, g, 1, 2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 10, Y: 10})
	gridWantSel(t, g, 1, 2)
	// A plain press clears the selection, but Escape on its band puts
	// back the selection from before the press.
	move(r, 238, 190)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 238, Y: 190})
	gridWantSel(t, g)
	move(r, 200, 100)
	gridWantSel(t, g, 7)
	press(r, window.KeyEscape, 0)
	gridWantSel(t, g, 1, 2)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 200, Y: 100})
	// So does a cancelled press that drew no band.
	move(r, 238, 190)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 238, Y: 190})
	gridWantSel(t, g)
	g.Event(&PointerEvent{Kind: PointerCancel})
	gridWantSel(t, g, 1, 2)
	r.Paint(r.host.(*testHost).Framebuffer())
}

// A band move costs the band's size, not the selection's: with a
// million tiles selected, many moves stay fast. Rebuilding the
// selection each move took about 190 ms a move.
func TestGridViewBandLargeSelection(t *testing.T) {
	const n = 1_000_000
	g, r := gridTestView(t, n, true)
	r.SetFocus(g)
	press(r, window.KeyA, window.ModPrimary)
	notes := 0
	g.OnSelect = func() { notes++ }
	start := time.Now()
	move(r, 238, 190)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 238, Y: 190, Mods: window.ModPrimary})
	const moves = 200
	for k := range moves {
		y := 10 + float64(k%2)*100 // in and out of row 0
		move(r, 200, y)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 200, Y: 110})
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("%d band moves over %d selected tiles took %v", moves, n, d)
	}
	if got := len(g.Selected()); got != n-3 || notes == 0 {
		t.Fatalf("selected %d, OnSelect %d", got, notes)
	}
}

// The band scrolls the grid when held past the bottom edge.
func TestGridViewBandAutoScroll(t *testing.T) {
	g, r := gridTestView(t, 200, true)
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	move(r, 238, 10)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: 238, Y: 10})
	move(r, 238, 100)
	move(r, 238, 199)
	if g.stopAuto == nil {
		t.Fatal("no auto-scroll past the bottom edge")
	}
	before := g.s.off.Y
	for k := 0; k < 3; k++ {
		now = now.Add(50 * time.Millisecond)
		r.Frame()
	}
	if g.s.off.Y <= before {
		t.Fatalf("offset %v did not grow from %v", g.s.off.Y, before)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: 238, Y: 199})
	if g.stopAuto != nil {
		t.Fatal("auto-scroll still running after release")
	}
}

func TestGridViewContextMenu(t *testing.T) {
	g, r := gridTestView(t, 10, true)
	opened := 0
	g.ContextMenu = func() []*MenuItem { opened++; return nil }
	g.Select(1)
	x, y := gridTileCenter(5)
	gridClick(r, x, y, window.ButtonRight, 0)
	gridWantSel(t, g, 5)
	if opened != 1 {
		t.Fatalf("context menu opened %d times", opened)
	}
	// A right click on a selected tile keeps the selection.
	press(r, window.KeyA, window.ModPrimary)
	gridClick(r, x, y, window.ButtonRight, 0)
	if len(g.Selected()) != 10 || opened != 2 {
		t.Fatalf("sel %v, opened %d", g.Selected(), opened)
	}
	// On empty space it clears the selection.
	gridClick(r, 280, 190, window.ButtonRight, 0)
	gridWantSel(t, g)
	if opened != 3 {
		t.Fatalf("opened %d", opened)
	}
}

func TestGridViewAccess(t *testing.T) {
	g, r := gridTestView(t, 10, true)
	g.Select(3)
	r.SetFocus(g)
	tr := r.AccessTree("w")
	n := find(tr, a11y.RoleListItem, "tile 3")
	if n == nil || n.States&a11y.Selected == 0 {
		t.Fatalf("tile 3 node %+v", n)
	}
	if n.Bounds.W != 50 || n.Bounds.H != 50 {
		t.Fatalf("bounds %v", n.Bounds)
	}
	if find(tr, a11y.RoleList, "") == nil {
		t.Fatal("no list node")
	}
	if !g.AccessRequest(7, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
		t.Fatal("click refused")
	}
	gridWantSel(t, g, 7)
	if g.AccessRequest(10, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
		t.Fatal("click on a tile past the end")
	}
}

func TestGridViewSetCountAndPlaceholder(t *testing.T) {
	g, r := gridTestView(t, 10, true)
	r.SetFocus(g)
	press(r, window.KeyA, window.ModPrimary)
	ph := NewLabel("Nothing here")
	g.SetPlaceholder(ph)
	g.SetCount(6)
	r.Layout()
	gridWantSel(t, g, 0, 1, 2, 3, 4, 5)
	if containsWidget(g.children, ph) {
		t.Fatal("placeholder shown with tiles")
	}
	g.SetCount(0)
	r.Layout()
	gridWantSel(t, g)
	if !containsWidget(g.children, ph) || g.Placeholder() != ph {
		t.Fatal("placeholder not shown")
	}
	g.SetCount(3)
	r.Layout()
	if containsWidget(g.children, ph) {
		t.Fatal("placeholder still shown")
	}
}

// A tile widget that holds the focus and scrolls out of view gives the
// focus to the grid, whose cursor goes to that tile.
func TestGridViewFocusedTileScrolledOut(t *testing.T) {
	g := NewGridView(400, nil)
	g.TileWidth, g.TileHeight, g.Spacing = 50, 50, 10
	g.Tile = func(i int, reuse Widget) Widget {
		if reuse != nil {
			return reuse
		}
		return NewTextField("")
	}
	r, _ := newTestRoot(t, 300, 200, g)
	f := g.tiles[2]
	r.SetFocus(f)
	g.ScrollToTile(300)
	r.Layout()
	if r.Focus() != Widget(g) || g.cursor != 2 {
		t.Fatalf("focus %T, cursor %d", r.Focus(), g.cursor)
	}
	for i, w := range g.tiles {
		if w == f {
			t.Fatalf("focused field rebound to tile %d", i)
		}
	}
}

func TestGridViewPaintDefault(t *testing.T) {
	for _, dir := range []Direction{DirLTR, DirRTL} {
		g, r := gridTestView(t, 30, true)
		g.Icon = func(i int) Icon {
			if i%2 == 0 {
				return searchIcon
			}
			return nil
		}
		r.SetDirection(dir)
		r.SetFocus(g)
		g.Select(4)
		r.Layout()
		fb := r.host.(*testHost).Framebuffer()
		r.Paint(fb)
		snapshot(t, r, fmt.Sprint("gridview-", dir))
		// The selected tile's middle is drawn in the selection colour
		// somewhere (its icon is in the theme's text colour).
		tr := g.tileRect(4)
		c := fb.At(int(tr.X+3), int(tr.Y+3))
		if fmt.Sprint(c) == fmt.Sprint(fb.At(int(tr.X-4), int(tr.Y+3))) {
			t.Fatalf("%v: selected tile not painted (%v)", dir, c)
		}
		painted := 0
		g.PaintTile = func(p *Painter, i int, r gfx.Rect, st TileState) {
			painted++
			if st.Selected != (i == 4) || r != g.tileRect(i) {
				t.Errorf("tile %d: state %+v rect %v", i, st, r)
			}
		}
		r.Paint(fb)
		if painted != 16 {
			t.Fatalf("PaintTile called %d times, want 16", painted)
		}
	}
}

// Page Down keeps the column and stops at the last row, rather than
// jumping to the last tile (End's job).
func TestGridViewPageDownKeepsColumn(t *testing.T) {
	g, r := gridTestView(t, 20, true) // rows of 4: 0-3 ... 16-19
	r.SetFocus(g)
	g.Select(13) // row 3, column 1
	press(r, window.KeyPageDown, 0)
	if g.cursor != 17 {
		t.Fatalf("Page Down from 13: cursor %d, want 17 (last row, same column)", g.cursor)
	}
	press(r, window.KeyPageDown, 0)
	if g.cursor != 17 {
		t.Fatalf("Page Down on the last row: cursor %d, want 17", g.cursor)
	}
	press(r, window.KeyPageUp, 0)
	if g.cursor != 9 {
		t.Fatalf("Page Up from 17: cursor %d, want 9", g.cursor)
	}
}

// A grid's tiles say where in the whole set they are, as only those in
// view are in the tree. Not to macOS, whose adapter would make a table of
// the grid.
func TestGridViewAccessPosition(t *testing.T) {
	g := NewGridView(1000, func(i int) string { return fmt.Sprint("photo ", i) })
	r, _ := newTestRoot(t, 400, 300, g)
	g.Select(500)
	for _, mac := range []bool{false, true} {
		r.accMore, r.accTree = mac, nil
		g.accessChanged()
		n := find(r.AccessTree("t"), a11y.RoleListItem, "photo 500")
		row, rows := 501, 1000
		if mac {
			row, rows = 0, 0
		}
		if n == nil || n.Pos != row || n.SetSize != rows {
			t.Fatalf("macOS %v: tile 500 is %+v, want Row %d of %d", mac, n, row, rows)
		}
	}
}

// A tile whose widget says nothing is named by its number, on macOS too,
// where it has no Row.
func TestGridViewAccessSilentTile(t *testing.T) {
	g := NewGridView(5, nil)
	g.Tile = func(int, Widget) Widget { return NewSpacer() }
	r, _ := newTestRoot(t, 400, 300, g)
	for _, mac := range []bool{false, true} {
		r.accMore, r.accTree = mac, nil
		g.accessChanged()
		var names []string
		tr := r.AccessTree("t")
		for _, id := range tr.Nodes[tr.Nodes[tr.Root].Children[0]].Children {
			names = append(names, tr.Nodes[id].Name)
		}
		if got := strings.Join(names, " "); got != "1 2 3 4 5" {
			t.Errorf("macOS %v: tiles named %q", mac, got)
		}
	}
}
