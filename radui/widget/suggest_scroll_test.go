package widget

import (
	"fmt"
	"testing"

	"git.radon.win/radon/radgo/radui/window"
)

// TestSuggestScroll: only the vertical part of a scroll moves the
// suggestion list, and a touchpad's small steps add up to rows (#394).
func TestSuggestScroll(t *testing.T) {
	items := make([]Suggestion, suggestRows+20)
	for i := range items {
		items[i] = Suggestion{Text: fmt.Sprintf("item %d", i)}
	}
	f := NewTextField("")
	f.Suggest = func(string, int) []Suggestion { return items }
	r, _ := newTestRoot(t, 400, 600, Column(f))
	f.Focus()
	typeText(r, "i")
	r.Frame()
	if !f.suggestOpen() {
		t.Fatal("no suggestions")
	}
	pr := f.sug.pop.WindowRect()
	// A third of a row, in ScrollEvent's units (pixels / 10).
	third := f.sug.pop.rowH() / 30
	last := len(items) - suggestRows
	scroll := func(dx, dy float64, precise bool, want int) {
		t.Helper()
		r.Handle(window.ScrollEvent{X: pr.X + 20, Y: pr.Y + 20, DX: dx, DY: dy, Precise: precise})
		if f.sug.top != want {
			t.Errorf("scroll %g,%g precise %v: top %d, want %d", dx, dy, precise, f.sug.top, want)
		}
	}

	// A wheel: a row a step, sideways nothing, both by the vertical.
	scroll(1, 0, false, 0)
	scroll(-1, 0, false, 0)
	scroll(0, 1, false, 1)
	scroll(1, 0, false, 1)
	scroll(-1, 0, false, 1)
	scroll(3, -1, false, 0)
	scroll(-3, 1, false, 1)
	scroll(0, -1, false, 0)

	// A touchpad: three thirds of a row make one, with sideways
	// movement between them ignored.
	scroll(0, third*1.01, true, 0)
	scroll(2, 0, true, 0)
	scroll(2, third*1.01, true, 0)
	scroll(0, third*1.01, true, 1)
	// A long swipe moves several rows.
	scroll(0, third*9, true, 4)
	// Back again: the rest of the way down is not owed first.
	scroll(0, -third*3.1, true, 3)

	// Past either end nothing is stored up, and huge steps stay in
	// range.
	scroll(0, -1e18, true, 0)
	scroll(0, -third*2, true, 0)
	scroll(0, third*3.01, true, 1)
	scroll(0, 1e18, true, last)
	scroll(0, third*2, true, last)
	scroll(0, -third*3.01, true, last-1)

	// A new list starts at the top with nothing stored.
	scroll(0, third*2, true, last-1)
	typeText(r, "t")
	r.Frame()
	pr = f.sug.pop.WindowRect()
	scroll(0, third*2, true, 0)
}
