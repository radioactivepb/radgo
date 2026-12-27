package widget

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

func TestGridViewSetSelected(t *testing.T) {
	g := NewGridView(100, func(int) string { return "item" })
	g.Multi = true
	calls := 0
	g.OnSelect = func() { calls++ }
	g.OnCursor = func(int) { calls++ }
	r, _ := newTestRoot(t, 300, 200, g)

	g.SetSelected([]int{-1, 60, 62, 100, 3})
	if got := g.Selected(); !slices.Equal(got, []int{3, 60, 62}) {
		t.Errorf("selected %v", got)
	}
	if g.CursorTile() != 60 {
		t.Errorf("cursor on %d, want the first listed, 60", g.CursorTile())
	}
	if g.s.off.Y == 0 {
		t.Error("tile 60 was not scrolled into view")
	}
	if calls != 0 {
		t.Errorf("%d callbacks, want none", calls)
	}

	// The anchor moved too: a Shift range starts at the first tile.
	r.SetFocus(g)
	press(r, window.KeyRight, window.ModShift)
	if got := g.Selected(); !slices.Equal(got, []int{60, 61}) {
		t.Errorf("after Shift+Right: %v", got)
	}

	g.SetSelected(nil)
	if got := g.Selected(); len(got) != 0 {
		t.Errorf("after nil: %v", got)
	}

	g.Multi = false
	g.SetSelected([]int{200, 7, 8})
	if got := g.Selected(); !slices.Equal(got, []int{7}) {
		t.Errorf("without Multi: %v", got)
	}
}
