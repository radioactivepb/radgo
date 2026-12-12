//go:build linux

package window

import (
	"testing"

	"git.radon.win/radon/radui-go/gfx"
)

// TestAnchorRect checks the xdg_positioner anchor rectangle: always at
// least 1x1 and inside the parent's geometry (issue #55).
func TestAnchorRect(t *testing.T) {
	for _, c := range []struct {
		name           string
		a              gfx.Rect
		ox, oy, gw, gh int
		want           [4]int32
	}{
		{"rect", gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, 0, 0, 400, 300, [4]int32{20, 30, 60, 20}},
		{"fractional", gfx.Rect{X: 20.5, Y: 30.25, W: 10, H: 5}, 0, 0, 400, 300, [4]int32{20, 30, 11, 6}},
		{"point", gfx.Rect{X: 120, Y: 80}, 0, 0, 400, 300, [4]int32{120, 80, 1, 1}},
		{"point with title bar", gfx.Rect{X: 120, Y: 80}, 0, -30, 400, 330, [4]int32{120, 110, 1, 1}},
		{"popup parent offset", gfx.Rect{X: 50, Y: 60}, 40, 50, 100, 80, [4]int32{10, 10, 1, 1}},
		{"point at right bottom edge", gfx.Rect{X: 400, Y: 300}, 0, 0, 400, 300, [4]int32{399, 299, 1, 1}},
		{"point past edge", gfx.Rect{X: 900, Y: -50}, 0, 0, 400, 300, [4]int32{399, 0, 1, 1}},
		{"zero width", gfx.Rect{X: 10, Y: 10, W: 0, H: 20}, 0, 0, 400, 300, [4]int32{10, 10, 1, 20}},
		{"zero height", gfx.Rect{X: 10, Y: 10, W: 20}, 0, 0, 400, 300, [4]int32{10, 10, 20, 1}},
		{"clipped to nothing", gfx.Rect{X: 390, Y: 10, W: 50, H: 20}, 0, 0, 380, 300, [4]int32{379, 10, 1, 20}},
		{"negative size", gfx.Rect{X: 10, Y: 10, W: -5, H: -5}, 0, 0, 400, 300, [4]int32{10, 10, 1, 1}},
		{"empty parent", gfx.Rect{X: 10, Y: 10}, 0, 0, 0, 0, [4]int32{0, 0, 1, 1}},
	} {
		x, y, w, h := anchorRect(c.a, c.ox, c.oy, c.gw, c.gh)
		if got := [4]int32{x, y, w, h}; got != c.want {
			t.Errorf("%s: anchorRect = %v, want %v", c.name, got, c.want)
		}
		if w < 1 || h < 1 {
			t.Errorf("%s: anchor %dx%d is empty", c.name, w, h)
		}
		if gw, gh := max(c.gw, 1), max(c.gh, 1); x < 0 || y < 0 || int(x+w) > gw || int(y+h) > gh {
			t.Errorf("%s: anchor %v outside %dx%d", c.name, [4]int32{x, y, w, h}, gw, gh)
		}
	}
}
