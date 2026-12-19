package widget

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// sectionsGrid returns 30 tiles (50x50, 10 apart, 4 columns) in three
// sections of 10 with 20-pixel headers, in a 300x200 window:
//
//	section 0: header at y 4, tiles from y 34 (3 rows), ends at 214
//	section 1: header at 214, tiles from 244, ends at 424
//	section 2: header at 424, tiles from 454, ends at 634
//
// so the content is 634 - 10 + 4 = 628 high.
func sectionsGrid(t *testing.T) (*GridView, *Root) {
	t.Helper()
	g, r := gridTestView(t, 30, true)
	g.SectionHeight = 20
	g.SectionTitle = func(s int) string { return fmt.Sprint("Month ", s) }
	g.SetSections([]int{20, 0, 10, 10, 99})
	r.Layout()
	return g, r
}

func TestSectionsGridGeometry(t *testing.T) {
	g, r := sectionsGrid(t)
	if got := g.Sections(); !reflect.DeepEqual(got, []int{0, 10, 20}) {
		t.Fatalf("Sections = %v", got)
	}
	if h := g.contentH(); h != 628 {
		t.Fatalf("contentH = %v, want 628", h)
	}
	for _, c := range []struct {
		i    int
		want gfx.Rect
	}{
		{0, gfx.Rect{X: 4, Y: 34, W: 50, H: 50}},
		{9, gfx.Rect{X: 64, Y: 154, W: 50, H: 50}},
		{10, gfx.Rect{X: 4, Y: 244, W: 50, H: 50}},
		{21, gfx.Rect{X: 64, Y: 454, W: 50, H: 50}},
	} {
		if got := g.tileRect(c.i); got != c.want {
			t.Fatalf("tileRect(%d) = %v, want %v", c.i, got, c.want)
		}
		ce := gfx.Point{X: c.want.X + 25, Y: c.want.Y + 25}
		if got := g.tileAtContent(ce); got != c.i {
			t.Fatalf("tileAtContent(%v) = %d, want %d", ce, got, c.i)
		}
	}
	// A header is not a tile.
	if got := g.tileAtContent(gfx.Point{X: 30, Y: 220}); got != -1 {
		t.Fatalf("tile at a header = %d", got)
	}
	if s := g.SectionOf(15); s != 1 {
		t.Fatalf("SectionOf(15) = %d", s)
	}
	host := r.host.(*testHost)
	r.Paint(host.Framebuffer())
	snapshot(t, r, "grid-sections")
}

func TestSectionsGridSticky(t *testing.T) {
	g, r := sectionsGrid(t)
	for _, c := range []struct {
		off   float64
		sec   int
		pinnY float64
	}{
		{0, -1, 0},
		{100, 0, 4},  // section 0's header pinned at the top
		{190, 0, -6}, // pushed up by section 1's header (214-190-34)
		{210, -1, 0}, // section 1's header is at its own place
		{220, 1, 4},
	} {
		g.s.setOffset(gfx.Point{Y: c.off})
		s, pr := g.stickyHeader()
		if s != c.sec || (s >= 0 && pr.Y != c.pinnY) {
			t.Fatalf("offset %v: pinned %d at %v, want %d at %v", c.off, s, pr.Y, c.sec, c.pinnY)
		}
	}
	// Under the pinned header there are no tiles for the pointer.
	g.s.setOffset(gfx.Point{Y: 100})
	if s := g.headerAt(gfx.Point{X: 30, Y: 10}); s != 0 {
		t.Fatalf("headerAt pinned = %d", s)
	}
	if i := g.TileAt(gfx.Point{X: 30, Y: 10}); i != -1 {
		t.Fatalf("TileAt under the pinned header = %d", i)
	}
	host := r.host.(*testHost)
	r.Paint(host.Framebuffer())
	snapshot(t, r, "grid-sections-pinned")
	// Jump to a section: its header at the top.
	g.ScrollToSection(1)
	if g.s.off.Y != 210 {
		t.Fatalf("ScrollToSection(1): offset %v, want 210", g.s.off.Y)
	}
	g.ScrollToSection(2)
	if g.s.off.Y != 420 {
		t.Fatalf("ScrollToSection(2): offset %v", g.s.off.Y)
	}
	// Scrolling a tile into view keeps it clear of the pinned header.
	g.ScrollToTile(10)
	if s, pr := g.stickyHeader(); s >= 0 && g.tileRect(10).Y-g.s.off.Y < pr.Y+pr.H {
		t.Fatalf("tile 10 under the pinned header (offset %v)", g.s.off.Y)
	}
}

func TestSectionsGridCollapse(t *testing.T) {
	g, r := sectionsGrid(t)
	g.Collapsible = true
	var toggled []string
	g.OnSectionToggle = func(s int, c bool) { toggled = append(toggled, fmt.Sprint(s, c)) }
	// A click on section 1's header (content y 214..234).
	g.s.setOffset(gfx.Point{Y: 100})
	gridClick(r, 100, sectionsHeaderY(g, 1), window.ButtonLeft, 0)
	if !g.SectionCollapsed(1) || !reflect.DeepEqual(toggled, []string{"1 true"}) {
		t.Fatalf("collapsed %v, toggled %v", g.SectionCollapsed(1), toggled)
	}
	if len(g.Selected()) != 0 {
		t.Fatal("a header click selected tiles")
	}
	// Section 2 moves up by the 3 hidden rows: header at 244.
	if got := g.tileRect(20).Y; got != 244+30 {
		t.Fatalf("tile 20 at %v", got)
	}
	if h := g.contentH(); h != 628-180 {
		t.Fatalf("contentH %v", h)
	}
	for _, i := range g.shownTiles() {
		if i >= 10 && i < 20 {
			t.Fatalf("hidden tile %d shown", i)
		}
	}
	// The keyboard passes over the collapsed section.
	r.SetFocus(g)
	g.Select(9)
	press(r, window.KeyRight, 0)
	if g.cursor != 20 {
		t.Fatalf("Right from 9: %d", g.cursor)
	}
	press(r, window.KeyUp, 0)
	if g.cursor != 8 { // row 2 of section 0 holds 8 and 9; column 0
		t.Fatalf("Up from 20: %d", g.cursor)
	}
	press(r, window.KeyDown, 0)
	if g.cursor != 20 {
		t.Fatalf("Down from 8: %d", g.cursor)
	}
	// Shift ranges skip the hidden tiles.
	press(r, window.KeyLeft, window.ModShift)
	if got := g.Selected(); !reflect.DeepEqual(got, []int{9, 20}) {
		t.Fatalf("Shift+Left: %v", got)
	}
	// The program's calls do not report; a second click expands.
	g.SetSectionCollapsed(0, true)
	if len(toggled) != 1 || g.cursor == 9 {
		t.Fatalf("SetSectionCollapsed: toggled %v cursor %d", toggled, g.cursor)
	}
	g.SetSectionCollapsed(0, false)
	g.ScrollToSection(1)
	gridClick(r, 100, sectionsHeaderY(g, 1), window.ButtonLeft, 0)
	if g.SectionCollapsed(1) || len(toggled) != 2 {
		t.Fatalf("expand: collapsed %v toggled %v", g.SectionCollapsed(1), toggled)
	}
	// Without Collapsible a click does nothing.
	g.Collapsible = false
	gridClick(r, 100, sectionsHeaderY(g, 1), window.ButtonLeft, 0)
	if g.SectionCollapsed(1) {
		t.Fatal("collapsed without Collapsible")
	}
}

// sectionsHeaderY is a window y inside section s's header, as scrolled.
func sectionsHeaderY(g *GridView, s int) float64 {
	for _, gr := range g.groups() {
		if gr.sec == s {
			return gr.top - g.s.off.Y + 5
		}
	}
	return -1
}

func TestSectionsGridKeysAndAccess(t *testing.T) {
	g, r := sectionsGrid(t)
	r.SetFocus(g)
	g.Select(9) // section 0, last row (8, 9)
	press(r, window.KeyDown, 0)
	if g.cursor != 11 {
		t.Fatalf("Down from 9: %d, want 11", g.cursor)
	}
	press(r, window.KeyUp, 0)
	if g.cursor != 9 {
		t.Fatalf("Up from 11: %d, want 9", g.cursor)
	}
	press(r, window.KeyEnd, 0)
	press(r, window.KeyDown, 0)
	if g.cursor != 29 {
		t.Fatalf("End, Down: %d", g.cursor)
	}
	g.Collapsible = true
	tr := r.AccessTree("Grid")
	var heads []*a11y.Node
	for _, n := range tr.Nodes {
		if n.Role == a11y.RoleHeading {
			heads = append(heads, n)
		}
	}
	if len(heads) == 0 || !strings.HasPrefix(heads[0].Name, "Month ") || heads[0].States&a11y.Expandable == 0 {
		t.Fatalf("headings %+v", heads)
	}
	if !g.AccessRequest(g.count+2, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || !g.SectionCollapsed(2) {
		t.Fatal("an assistive click did not collapse")
	}
	// Fewer tiles drop the sections past the end.
	g.SetCount(15)
	if got := g.Sections(); !reflect.DeepEqual(got, []int{0, 10}) || g.SectionCollapsed(2) {
		t.Fatalf("after SetCount: %v", got)
	}
	g.SetSections(nil)
	if g.Sections() != nil || g.tileRect(4).Y != 64 {
		t.Fatalf("without sections: %v", g.tileRect(4))
	}
}

// sectionsList returns 50 rows of 20 pixels in a 300x200 window with
// headers at rows 0, 10 and 25.
func sectionsList(t *testing.T, rowWidgets bool) (*List, *Root) {
	t.Helper()
	l := NewList(50, func(i int) string { return fmt.Sprint("row ", i) })
	l.RowHeight = 20
	l.Multi = true
	if rowWidgets {
		l.Row = func(i int, reuse Widget) Widget {
			if reuse == nil {
				return NewLabel(fmt.Sprint("row ", i))
			}
			reuse.(*Label).SetText(fmt.Sprint("row ", i))
			return reuse
		}
	}
	l.SetSectionHeaders([]int{25, 10, 0, 10, -3, 70})
	r, _ := newTestRoot(t, 300, 200, l)
	return l, r
}

func TestSectionsListSticky(t *testing.T) {
	l, r := sectionsList(t, false)
	if got := l.SectionHeaders(); !reflect.DeepEqual(got, []int{0, 10, 25}) {
		t.Fatalf("SectionHeaders = %v", got)
	}
	for _, c := range []struct {
		off float64
		row int
		y   float64
	}{
		{0, -1, 0},
		{30, 0, 0},
		{190, 0, -10}, // pushed up by row 10's header at 200
		{200, -1, 0},
		{210, 10, 0},
	} {
		l.s.setOffset(gfx.Point{Y: c.off})
		h, rr := l.stickyRow()
		if h != c.row || (h >= 0 && rr.Y != c.y) {
			t.Fatalf("offset %v: pinned %d at %v, want %d at %v", c.off, h, rr.Y, c.row, c.y)
		}
	}
	// The pinned header takes the pointer; a click there selects nothing.
	l.s.setOffset(gfx.Point{Y: 30})
	if i := l.rowAt(gfx.Point{X: 10, Y: 5}); i != 0 {
		t.Fatalf("rowAt under the pinned header = %d", i)
	}
	sel := 0
	l.OnSelect = func() { sel++ }
	click(r, 50, 5)
	if len(l.Selected()) != 0 || sel != 0 {
		t.Fatalf("header click selected %v", l.Selected())
	}
	host := r.host.(*testHost)
	r.Paint(host.Framebuffer())
	snapshot(t, r, "list-sections")
	l.ScrollToSection(1)
	if l.s.off.Y != 200 {
		t.Fatalf("ScrollToSection(1): %v", l.s.off.Y)
	}
}

func TestSectionsListKeys(t *testing.T) {
	l, r := sectionsList(t, false)
	r.SetFocus(l)
	press(r, window.KeyHome, 0)
	if l.cursor != 1 {
		t.Fatalf("Home: %d", l.cursor)
	}
	l.Select(9)
	press(r, window.KeyDown, 0)
	if l.cursor != 11 {
		t.Fatalf("Down from 9: %d", l.cursor)
	}
	press(r, window.KeyUp, 0)
	if l.cursor != 9 {
		t.Fatalf("Up from 11: %d", l.cursor)
	}
	press(r, window.KeyDown, window.ModShift)
	if got := l.Selected(); !reflect.DeepEqual(got, []int{9, 11}) {
		t.Fatalf("Shift+Down: %v", got)
	}
	press(r, window.KeyA, window.ModPrimary)
	if n := len(l.Selected()); n != 47 || l.IsSelected(10) {
		t.Fatalf("select all: %d", n)
	}
	// Type-ahead passes over headers: every label starts with "row".
	l.Select(9)
	typeText(r, "r")
	if l.cursor != 11 {
		t.Fatalf("type-ahead from 9: %d", l.cursor)
	}
	// Headers move with inserted and removed rows.
	l.InsertRows(5, 2)
	if got := l.SectionHeaders(); !reflect.DeepEqual(got, []int{0, 12, 27}) {
		t.Fatalf("after InsertRows: %v", got)
	}
	l.RemoveRows(12, 1)
	if got := l.SectionHeaders(); !reflect.DeepEqual(got, []int{0, 26}) {
		t.Fatalf("after RemoveRows: %v", got)
	}
	l.SetCount(20)
	if got := l.SectionHeaders(); !reflect.DeepEqual(got, []int{0}) {
		t.Fatalf("after SetCount: %v", got)
	}
	tr := r.AccessTree("List")
	heads := 0
	for _, n := range tr.Nodes {
		if n.Role == a11y.RoleHeading && n.Name == "row 0" {
			heads++
		}
	}
	if heads != 1 {
		t.Fatalf("heading nodes %d", heads)
	}
	if l.AccessRequest(0, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
		t.Fatal("an assistive click on a header was handled")
	}
}

func TestSectionsListRowWidgets(t *testing.T) {
	l, r := sectionsList(t, true)
	l.s.setOffset(gfx.Point{Y: 250}) // rows 12.. in view; header 10 pinned
	r.Layout()
	h, pr := l.stickyRow()
	if h != 10 {
		t.Fatalf("pinned %d", h)
	}
	w := l.rows[10]
	if w == nil || l.children[len(l.children)-1] != w {
		t.Fatal("the pinned header's widget is not the last child")
	}
	if got := w.WidgetBase().rect; got.Y != 250+pr.Y || got.H != 20 {
		t.Fatalf("pinned widget at %v", got)
	}
	// Scrolled away from its section, the header is a plain row again.
	l.s.setOffset(gfx.Point{Y: 0})
	r.Layout()
	if got := l.rows[10]; got != nil && got.WidgetBase().rect.Y != 200 {
		t.Fatalf("header 10 at %v", got.WidgetBase().rect)
	}
	host := r.host.(*testHost)
	r.Paint(host.Framebuffer())
}

func TestSectionsListVariableHeight(t *testing.T) {
	l := NewList(200, func(i int) string { return fmt.Sprint("row ", i) })
	l.MeasureRow = func(i int, w float64) float64 {
		if i%20 == 0 {
			return 30
		}
		return float64(20 + i%3*10)
	}
	l.SetVariableHeight(true)
	l.SetSectionHeaders([]int{0, 20, 40, 60})
	r, host := newTestRoot(t, 300, 200, l)
	l.ScrollToSection(2)
	r.Layout()
	if top := l.rowTop(40); l.s.off.Y != top {
		t.Fatalf("ScrollToSection(2): offset %v, header at %v", l.s.off.Y, top)
	}
	l.s.setOffset(gfx.Point{Y: l.s.off.Y + 45})
	r.Layout()
	if h, pr := l.stickyRow(); h != 40 || pr.H != 30 {
		t.Fatalf("pinned %d %v", h, pr)
	}
	r.Paint(host.Framebuffer())
}

func TestSectionsGridTileWidgets(t *testing.T) {
	g, r := gridTestView(t, 30, false)
	g.Tile = func(i int, reuse Widget) Widget {
		if reuse == nil {
			return NewButton(fmt.Sprint(i), nil)
		}
		reuse.(*Button).SetText(fmt.Sprint(i))
		return reuse
	}
	g.SectionHeight = 20
	g.Collapsible = true
	g.SetSections([]int{0, 10, 20})
	r.Layout()
	g.s.setOffset(gfx.Point{Y: 100}) // section 0 pinned, over tiles 4..7
	r.Layout()
	if n := len(g.children); n == 0 {
		t.Fatal("no tile widgets")
	}
	gridClick(r, 30, 10, window.ButtonLeft, 0)
	if !g.SectionCollapsed(0) {
		t.Fatal("a click on the pinned header over a tile widget did not collapse")
	}
	for _, c := range g.children {
		if b, ok := c.(*Button); ok && (b.Text() == "3" || b.Text() == "5") {
			t.Fatalf("tile widget %s of a collapsed section kept", b.Text())
		}
	}
	r.Paint(r.host.(*testHost).Framebuffer())
}

// While its row is out of view, the pinned header keeps its Row widget
// from layout to layout: syncRows does not recycle it.
func TestSectionsListPinnedWidgetKept(t *testing.T) {
	l, r := sectionsList(t, true)
	built := 0
	row := l.Row
	l.Row = func(i int, reuse Widget) Widget {
		if i == 10 {
			built++
		}
		return row(i, reuse)
	}
	l.s.setOffset(gfx.Point{Y: 250})
	r.Layout()
	w := l.rows[10]
	if w == nil || built != 1 {
		t.Fatalf("pinned header built %d times", built)
	}
	for _, off := range []float64{260, 290, 330} {
		l.s.setOffset(gfx.Point{Y: off})
		r.Layout()
		if h, _ := l.stickyRow(); h != 10 {
			t.Fatalf("offset %v: pinned %d", off, h)
		}
		if l.rows[10] != w || built != 1 {
			t.Fatalf("offset %v: the pinned header's widget was rebuilt (%d builds)", off, built)
		}
		if l.children[len(l.children)-1] != w {
			t.Fatalf("offset %v: the pinned header's widget is not the last child", off)
		}
	}
}

// Headers are not activated, dragged or moved, and SetSectionHeaders
// moves a cursor off a new header.
func TestSectionsListHeadersInert(t *testing.T) {
	l, r := sectionsList(t, false)
	l.Reorderable = true
	acts := []int{}
	l.OnActivate = func(i int) { acts = append(acts, i) }
	moves := 0
	l.OnMove = func([]int, int) { moves++ }
	r.SetFocus(l)
	// A double click on a header.
	y := l.rowTop(10) + 10
	x := 50.0
	l.Event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Clicks: 2, Pos: gfx.Point{X: x, Y: y}})
	l.Event(&PointerEvent{Kind: PointerUp, Button: window.ButtonLeft, Clicks: 2, Pos: gfx.Point{X: x, Y: y}})
	// A drag from a header.
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	for _, dy := range []float64{10, 30, 60} {
		move(r, x, y+dy)
	}
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x, Y: y + 60})
	if len(acts) != 0 || moves != 0 || l.dragging {
		t.Fatalf("header: activated %v, moved %d, dragging %v", acts, moves, l.dragging)
	}
	// The cursor on a header (only the app can put it there): Enter
	// and Alt+Down do nothing.
	l.cursor = 10
	press(r, window.KeyEnter, 0)
	press(r, window.KeyDown, window.ModAlt)
	if len(acts) != 0 || moves != 0 {
		t.Fatalf("keys on a header: activated %v, moved %d", acts, moves)
	}
	// A cursor on a row that becomes a header moves to the next row.
	l.Select(12)
	l.SetSectionHeaders([]int{0, 10, 12, 25})
	if l.cursor != 13 {
		t.Fatalf("cursor after SetSectionHeaders = %d, want 13", l.cursor)
	}
	press(r, window.KeyEnter, 0)
	if !reflect.DeepEqual(acts, []int{13}) {
		t.Fatalf("Enter on 13 activated %v", acts)
	}
}

func TestSectionsGridGapAt(t *testing.T) {
	g, _ := sectionsGrid(t)
	at := func(x, y float64) int { return g.gapAt(gfx.Point{X: x, Y: y}) }
	for _, c := range []struct {
		name string
		x, y float64
		want int
	}{
		{"section 0 header", 30, 10, 0},
		{"left of the first tile's middle", 10, 40, 0},
		{"between tiles 0 and 1", 60, 40, 1},
		{"past the last column", 290, 40, 4},
		{"second row, before tile 5", 70, 100, 5},
		{"partial last row, between 8 and 9", 70, 160, 9},
		{"partial last row, right of the last tile", 290, 160, 10}, // clamped to the section's end
		{"section 1 header", 30, 220, 10},
		{"section 1 first row", 10, 250, 10},
		{"section 1 second row", 10, 310, 14},
		{"section 2 header", 30, 430, 20},
		{"section 2 partial row, right", 290, 580, 30},
	} {
		if got := at(c.x, c.y); got != c.want {
			t.Errorf("%s: gapAt(%v, %v) = %d, want %d", c.name, c.x, c.y, got, c.want)
		}
	}
	// A collapsed section has no rows: its header and the space where
	// they were gap before its first tile; the next section moves up.
	g.SetSectionCollapsed(1, true)
	gs := g.groups()
	if gs[1].rows != 0 {
		t.Fatalf("section 1 rows = %d after collapsing", gs[1].rows)
	}
	if got := at(30, gs[1].top+5); got != 10 {
		t.Errorf("collapsed header: gapAt = %d, want 10", got)
	}
	if got := at(10, gs[2].tilesTop+5); got != 20 {
		t.Errorf("section 2 after a collapsed one: gapAt = %d, want 20", got)
	}
	if got := at(290, gs[2].tilesTop+5); got != 24 {
		t.Errorf("section 2 right end of row 0: gapAt = %d, want 24", got)
	}
}
