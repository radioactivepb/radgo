package widget

import "testing"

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
