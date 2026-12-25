package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/viewhook"
)

// The hook for the lines in view is called for what brings others into
// view, and not by every frame or keystroke (#483).
func TestCodeEditorViewHook(t *testing.T) {
	c, r, h := newTestCode(t, strings.Repeat("ab\n", 500))
	calls, last := 0, 0
	old := viewhook.Swap(c, func() { calls, last = calls+1, c.lineAtY(c.rect.H) })
	if old != nil {
		t.Fatal("a hook was set already")
	}
	step := func(what string, want int, f func()) {
		t.Helper()
		calls = 0
		f()
		if err := r.Frame(); err != nil {
			t.Fatal(err)
		}
		if calls != want {
			t.Errorf("%s: %d calls, want %d", what, calls, want)
		}
	}
	step("the first frame", 1, c.Invalidate)
	step("another", 0, c.Invalidate)
	step("typing in a line", 0, func() { typeText(r, "x") })
	step("a scroll", 1, func() { c.ScrollTo(gfx.Point{Y: 100 * c.LineHeight()}) })
	before := last
	step("a taller window", 1, func() {
		h.w, h.h = 600, 900
		r.Invalidate()
	})
	if last <= before {
		t.Errorf("last line %d in the taller window, %d before", last, before)
	}
	// Painting finds what Arrange and a scroll do not: a larger font.
	step("a larger font", 1, func() {
		th := *r.Theme()
		th.FontSize *= 2
		r.SetTheme(&th)
	})
	viewhook.Swap(c, nil)
	step("no hook", 0, func() { c.ScrollTo(gfx.Point{}) })
}
