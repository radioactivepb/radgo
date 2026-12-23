package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Inline rename and type-ahead in GridView (#270).

// gridRenameView returns a focused 3-column grid of renameNames whose
// OnRename records the renames in got.
func gridRenameView(t *testing.T, got *[]string) (*GridView, *Root) {
	t.Helper()
	g := NewGridView(len(renameNames), func(i int) string { return renameNames[i] })
	g.OnRename = func(i int, s string) { *got = append(*got, fmt.Sprintf("%d=%s", i, s)) }
	r, _ := newTestRoot(t, 340, 300, g)
	r.Layout()
	g.Focus()
	return g, r
}

// gridRenameMid returns the middle of tile i in the grid's view
// coordinates (the grid is the root's content, at the origin).
func gridRenameMid(g *GridView, i int) (x, y float64) {
	r := g.tileRect(i)
	return r.X + r.W/2, r.Y + r.H/2 - g.s.off.Y
}

func TestGridViewTypeAhead(t *testing.T) {
	g, r := gridRenameView(t, new([]string))
	now := time.Now()
	r.clock = func() time.Time { return now }
	sel := 0
	g.OnSelect = func() { sel++ }
	step := func(s string, want int) {
		t.Helper()
		typeText(r, s)
		if got := g.SelectedIndex(); got != want {
			t.Fatalf("after %q: selected %d, want %d", s, got, want)
		}
	}
	step("b", 1) // Banana: case is ignored
	step("b", 2) // berry
	step("b", 4) // blueberry
	step("b", 1) // wraps
	step("e", 2) // "be"
	step("z", 2) // no match
	if sel != 5 {
		t.Fatalf("OnSelect called %d times, want 5", sel)
	}
	now = now.Add(2 * time.Second)
	step("d", 5)
	if g.cursor != 5 {
		t.Fatalf("cursor %d, want 5", g.cursor)
	}
	g.NoTypeAhead = true
	now = now.Add(2 * time.Second)
	step("a", 5)
}

func TestGridViewRenameF2EnterCommits(t *testing.T) {
	var got []string
	g, r := gridRenameView(t, &got)
	g.Select(4)
	press(r, window.KeyF2, 0)
	if g.EditingTile() != 4 {
		t.Fatalf("EditingTile = %d, want 4", g.EditingTile())
	}
	f := g.rename.field
	if r.Focus() != Widget(f) || f.Text() != "blueberry" || f.Label != "Rename" {
		t.Fatalf("focus %T, text %q, label %q", r.Focus(), f.Text(), f.Label)
	}
	// No icon: the field sits across the middle of the tile, within it.
	tr, fr := g.tileRect(4), f.rect
	if fr.X != tr.X || fr.W != tr.W || fr.H > tr.H || fr.Y < tr.Y || fr.Y+fr.H > tr.Y+tr.H ||
		fr.Y+fr.H/2 != tr.Y+tr.H/2 {
		t.Fatalf("field %v in tile %v", fr, tr)
	}
	typeText(r, "plum")
	for _, k := range []window.Key{window.KeyDown, window.KeyUp, window.KeyPageDown, window.KeyHome} {
		press(r, k, 0)
	}
	if g.SelectedIndex() != 4 || g.cursor != 4 {
		t.Fatalf("keys in the editor moved the grid: selected %d, cursor %d", g.SelectedIndex(), g.cursor)
	}
	press(r, window.KeyEnter, 0)
	if len(got) != 1 || got[0] != "4=plum" {
		t.Fatalf("OnRename calls %v", got)
	}
	if g.EditingTile() != -1 || r.Focus() != Widget(g) || len(g.Children()) != 0 {
		t.Fatalf("after commit: editing %d, focus %T, %d children", g.EditingTile(), r.Focus(), len(g.Children()))
	}
	// Without OnRename, F2 does nothing.
	g.OnRename = nil
	if press(r, window.KeyF2, 0); g.EditingTile() != -1 {
		t.Fatal("F2 renamed without OnRename")
	}
}

func TestGridViewRenameIconFoot(t *testing.T) {
	g, _ := gridRenameView(t, new([]string))
	g.Icon = func(int) Icon { return func(*Painter, gfx.Rect, gfx.Color) {} }
	if !g.BeginEdit(0) {
		t.Fatal("BeginEdit failed")
	}
	tr, fr := g.tileRect(0), g.rename.field.rect
	if fr.Y+fr.H != tr.Y+tr.H || fr.H >= tr.H {
		t.Fatalf("field %v not at the foot of tile %v", fr, tr)
	}
}

func TestGridViewRenameEscapeClickAwayShrink(t *testing.T) {
	var got []string
	g, r := gridRenameView(t, &got)
	g.BeginEdit(1)
	typeText(r, "x")
	press(r, window.KeyEscape, 0)
	g.BeginEdit(1)
	press(r, window.KeyEnter, 0) // unchanged
	if len(got) != 0 || g.EditingTile() != -1 {
		t.Fatalf("OnRename calls %v, editing %d", got, g.EditingTile())
	}
	if g.BeginEdit(99) || g.BeginEdit(-1) {
		t.Fatal("BeginEdit took a tile that is not there")
	}

	other := NewButton("x", nil)
	g.TileHeight = 50 // room for the button below the grid
	r.SetContent(Column(g, other))
	r.Layout()
	g.BeginEdit(0)
	typeText(r, "pear")
	p := other.WidgetBase().rect
	click(r, p.X+p.W/2, p.Y+p.H/2)
	if len(got) != 1 || got[0] != "0=pear" || g.EditingTile() != -1 {
		t.Fatalf("OnRename calls %v, editing %d", got, g.EditingTile())
	}

	g.Focus()
	g.BeginEdit(5)
	g.SetCount(3)
	if g.EditingTile() != -1 || len(got) != 1 {
		t.Fatalf("after shrink: editing %d, OnRename %v", g.EditingTile(), got)
	}
}

func TestGridViewRenameSlowClick(t *testing.T) {
	g, r := gridRenameView(t, new([]string))
	now := time.Now()
	r.clock = func() time.Time { return now }
	x, y := gridRenameMid(g, 3)
	click(r, x, y) // selects tile 3
	r.lastClick.at = time.Time{}
	click(r, x+5, y) // a second, separate click on the selected tile
	if g.EditingTile() != -1 {
		t.Fatal("rename started before the delay")
	}
	now = now.Add(slowClickDelay + time.Millisecond)
	r.runTimers(now)
	if g.EditingTile() != 3 {
		t.Fatalf("EditingTile = %d after a slow click, want 3", g.EditingTile())
	}
	press(r, window.KeyEscape, 0)

	// A double click activates and renames nothing.
	act := -1
	g.OnActivate = func(i int) { act = i }
	r.lastClick.at = time.Time{}
	click(r, x, y)
	click(r, x, y)
	now = now.Add(time.Second)
	r.runTimers(now)
	if g.EditingTile() != -1 || act != 3 {
		t.Fatalf("double click: editing %d, activated %d", g.EditingTile(), act)
	}

	// A click on another tile renames nothing.
	x2, y2 := gridRenameMid(g, 1)
	r.lastClick.at = time.Time{}
	click(r, x2, y2)
	now = now.Add(time.Second)
	r.runTimers(now)
	if g.EditingTile() != -1 || g.SelectedIndex() != 1 {
		t.Fatalf("click on another tile: editing %d, selected %d", g.EditingTile(), g.SelectedIndex())
	}
}

// The editor stays a child while tile widgets are recycled by a
// scroll, and BeginEdit scrolls its tile into view.
func TestGridViewRenameTileWidgetsKeepEditor(t *testing.T) {
	g := NewGridView(300, func(i int) string { return fmt.Sprint("tile ", i) })
	g.Tile = func(i int, reuse Widget) Widget { return NewLabel(fmt.Sprint(i)) }
	g.OnRename = func(int, string) {}
	r, _ := newTestRoot(t, 340, 240, g)
	r.Layout()
	g.Focus()
	if !g.BeginEdit(200) {
		t.Fatal("BeginEdit failed")
	}
	if first, last := g.visible(); 200 < first || 200 >= last {
		t.Fatalf("tile 200 not scrolled into view (%d..%d)", first, last)
	}
	f := g.rename.field
	g.s.setOffset(gfx.Point{Y: g.s.off.Y - 50})
	g.syncTiles()
	r.Layout()
	if g.EditingTile() != 200 || !containsWidget(g.Children(), f) || r.Focus() != Widget(f) {
		t.Fatalf("editing %d, editor child %v, focus %T", g.EditingTile(), containsWidget(g.Children(), f), r.Focus())
	}
	if tr := g.tileRect(200); f.rect.Y < tr.Y || f.rect.Y+f.rect.H > tr.Y+tr.H {
		t.Fatalf("field %v outside tile %v", f.rect, tr)
	}
}

func TestGridViewRenameNeedsFocus(t *testing.T) {
	g := NewGridView(3, func(i int) string { return renameNames[i] })
	if g.BeginEdit(0) || g.EditingTile() != -1 {
		t.Fatal("BeginEdit outside a window left an edit open")
	}
}
