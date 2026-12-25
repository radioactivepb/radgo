package widget

import (
	"slices"
	"strconv"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// A double click activates nothing when OnSelect changed the tiles: the
// tile number of the click may now name another one, or none (#353).
func TestGridViewDoubleClickAfterTilesChange(t *testing.T) {
	g, r := gridRenameView(t, new([]string))
	var got []int
	g.OnActivate = func(i int) { got = append(got, i) }
	x, y := gridRenameMid(g, 3)
	click(r, x, y)
	click(r, x, y) // a double click with the tiles as they were
	if len(got) != 1 || got[0] != 3 {
		t.Fatalf("activated %v, want tile 3", got)
	}

	got = nil
	r.lastClick.at = r.lastClick.at.AddDate(-1, 0, 0) // start a new click count
	click(r, x, y)
	g.OnSelect = func() { g.SetCount(g.Count() - 2) } // as when a tile opens a folder
	click(r, x, y)
	if len(got) != 0 {
		t.Errorf("activated %v after OnSelect changed the tiles", got)
	}
}

// An OnSelect that loads more tiles, or empties the grid and fills it
// again, does not take the double click away.
func TestGridViewDoubleClickTilesAdded(t *testing.T) {
	for name, change := range map[string]func(g *GridView){
		"added":    func(g *GridView) { g.SetCount(g.Count() + 5) },
		"refilled": func(g *GridView) { n := g.Count(); g.SetCount(0); g.SetCount(n) },
	} {
		g := NewGridView(4, strconv.Itoa)
		var got []int
		g.OnActivate = func(i int) { got = append(got, i) }
		g.OnSelect = func() { change(g) }
		r := dragRoot(t, g)
		p := tilePoint(g, 1)
		click(r, p.X, p.Y)
		click(r, p.X, p.Y)
		if !slices.Equal(got, []int{1}) {
			t.Errorf("tiles %s: activated %v, want tile 1", name, got)
		}
	}
}

// When a double click opens a folder, the press that is still down is on
// none of the folder's tiles: it drags none, and its release picks none.
func TestGridViewDoubleClickOpens(t *testing.T) {
	for _, multi := range []bool{false, true} {
		g := NewGridView(4, strconv.Itoa)
		g.Multi = multi
		var drags [][]int
		g.OnDragStart = func(tiles []int) *Drag { drags = append(drags, tiles); return nil }
		opened := false
		g.OnActivate = func(int) { opened = true; g.SetCount(9); g.Select(8) }
		r := dragRoot(t, g)
		p := tilePoint(g, 1)
		click(r, p.X, p.Y)
		if multi {
			press(r, window.KeyA, window.ModPrimary) // the press picks on release
		}
		pointerDown(r, p, 0)
		if !multi {
			move(r, p.X+20, p.Y)
		}
		r.Handle(window.ButtonEvent{Button: window.ButtonLeft, X: p.X, Y: p.Y})
		if !opened || drags != nil || !slices.Equal(g.Selected(), []int{8}) {
			t.Errorf("multi %v: opened %v, drags %v, selected %v; want no drag and tile 8", multi, opened, drags, g.Selected())
		}
	}
}
