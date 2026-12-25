package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// The room for macOS's buttons stays on the side they are on, in both
// layout directions, and no item is under them.
func TestTitleBarRoomForSystemButtons(t *testing.T) {
	const width, buttons = 600.0, 78.0
	for _, c := range []struct {
		name string
		dir  Direction
		x    float64 // of the buttons
	}{
		{"left to right, buttons left", DirLTR, 0},
		{"right to left, buttons left", DirRTL, 0},
		{"left to right, buttons right", DirLTR, width - buttons},
		{"right to left, buttons right", DirRTL, width - buttons},
	} {
		t.Run(c.name, func(t *testing.T) {
			title, item := NewButton("Notes", nil), NewButton("Account", nil)
			tb := NewTitleBar(title, NewSpacer(), item)
			tb.SetDirection(c.dir)
			newTestRoot(t, int(width), 100, Column(tb, NewSpacer()))
			check := func(sys gfx.Rect) {
				t.Helper()
				tb.setRoom(sys) // as syncWindow does, with a window
				tb.Flex.Measure(Constraints{MaxW: width, MaxH: titleBarHeight})
				tb.Flex.Arrange()
				lo, hi := width, 0.0
				for _, w := range []Widget{title, item} {
					rc := w.WidgetBase().Rect()
					lo, hi = min(lo, rc.X), max(hi, rc.X+rc.W)
					if sys.W > 0 && rc.X < sys.X+sys.W && sys.X < rc.X+rc.W {
						t.Errorf("item at %v is under the buttons at %v", rc, sys)
					}
				}
				// The other end keeps its usual place.
				if sys.X == 0 && sys.W > 0 && hi < width-12 || sys.X > 0 && lo > 12 {
					t.Errorf("items at %v..%v leave a gap at the far end from the buttons at %v", lo, hi, sys)
				}
			}
			check(gfx.Rect{X: c.x, W: buttons, H: 28})
			check(gfx.Rect{}) // fullscreen: no buttons, no room
			if tb.lead.MinW != 0 || !tb.trail.Hidden() {
				t.Errorf("room left without buttons: lead %v, trail %v", tb.lead.MinW, tb.trail.MinW)
			}
		})
	}
}
