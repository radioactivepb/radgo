//go:build linux

package window

import (
	"math"
	"testing"

	"git.radon.win/radon/radui-go/v2/gfx"
)

// TestAnchorRect checks the xdg_positioner anchor rectangle: always at
// least 1x1 and inside the parent's geometry (issue #55), and for an
// empty anchor the edge the popup attaches to on the point, so the
// popup lands where PlacePopup puts it (issue #70).
func TestAnchorRect(t *testing.T) {
	for _, c := range []struct {
		name           string
		a              gfx.Rect
		side           PopupSide
		ox, oy, gw, gh int
		want           [4]int32
	}{
		{"rect", gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, PopupBelow, 0, 0, 400, 300, [4]int32{20, 30, 60, 20}},
		{"rect right", gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, PopupRight, 0, 0, 400, 300, [4]int32{20, 30, 60, 20}},
		{"fractional", gfx.Rect{X: 20.5, Y: 30.25, W: 10, H: 5}, PopupBelow, 0, 0, 400, 300, [4]int32{20, 30, 11, 6}},
		{"point below", gfx.Rect{X: 120, Y: 80}, PopupBelow, 0, 0, 400, 300, [4]int32{120, 79, 1, 1}},
		{"point above", gfx.Rect{X: 120, Y: 80}, PopupAbove, 0, 0, 400, 300, [4]int32{120, 80, 1, 1}},
		{"point right", gfx.Rect{X: 120, Y: 80}, PopupRight, 0, 0, 400, 300, [4]int32{119, 80, 1, 1}},
		{"point left", gfx.Rect{X: 120, Y: 80}, PopupLeft, 0, 0, 400, 300, [4]int32{120, 80, 1, 1}},
		{"fractional point below", gfx.Rect{X: 120.5, Y: 80.5}, PopupBelow, 0, 0, 400, 300, [4]int32{121, 80, 1, 1}},
		{"fractional point rounds down", gfx.Rect{X: 120.4, Y: 80.4}, PopupBelow, 0, 0, 400, 300, [4]int32{120, 79, 1, 1}},
		{"point with title bar", gfx.Rect{X: 120, Y: 80}, PopupBelow, 0, -30, 400, 330, [4]int32{120, 109, 1, 1}},
		{"popup parent offset", gfx.Rect{X: 50, Y: 60}, PopupBelow, 40, 50, 100, 80, [4]int32{10, 9, 1, 1}},
		{"point at right bottom edge", gfx.Rect{X: 400, Y: 300}, PopupBelow, 0, 0, 400, 300, [4]int32{399, 299, 1, 1}},
		{"point at right edge, right", gfx.Rect{X: 400, Y: 300}, PopupRight, 0, 0, 400, 300, [4]int32{399, 299, 1, 1}},
		{"point at top left, below", gfx.Rect{}, PopupBelow, 0, 0, 400, 300, [4]int32{0, 0, 1, 1}},
		{"point at top left, right", gfx.Rect{}, PopupRight, 0, 0, 400, 300, [4]int32{0, 0, 1, 1}},
		{"point past edge", gfx.Rect{X: 900, Y: -50}, PopupBelow, 0, 0, 400, 300, [4]int32{399, 0, 1, 1}},
		{"point at bottom edge, above", gfx.Rect{X: 120, Y: 300}, PopupAbove, 0, 0, 400, 300, [4]int32{120, 299, 1, 1}},
		{"point at right edge, left", gfx.Rect{X: 400, Y: 80}, PopupLeft, 0, 0, 400, 300, [4]int32{399, 80, 1, 1}},
		{"fractional point right", gfx.Rect{X: 120.5, Y: 80.5}, PopupRight, 0, 0, 400, 300, [4]int32{120, 81, 1, 1}},
		{"zero width", gfx.Rect{X: 10, Y: 10, W: 0, H: 20}, PopupBelow, 0, 0, 400, 300, [4]int32{10, 10, 1, 20}},
		{"zero width, right", gfx.Rect{X: 10, Y: 10, W: 0, H: 20}, PopupRight, 0, 0, 400, 300, [4]int32{9, 10, 1, 20}},
		{"zero height", gfx.Rect{X: 10, Y: 10, W: 20}, PopupBelow, 0, 0, 400, 300, [4]int32{10, 9, 20, 1}},
		{"zero height, above", gfx.Rect{X: 10, Y: 10, W: 20}, PopupAbove, 0, 0, 400, 300, [4]int32{10, 10, 20, 1}},
		{"clipped to nothing", gfx.Rect{X: 390, Y: 10, W: 50, H: 20}, PopupBelow, 0, 0, 380, 300, [4]int32{379, 10, 1, 20}},
		{"negative size", gfx.Rect{X: 10, Y: 10, W: -5, H: -5}, PopupBelow, 0, 0, 400, 300, [4]int32{10, 9, 1, 1}},
		{"empty parent", gfx.Rect{X: 10, Y: 10}, PopupBelow, 0, 0, 0, 0, [4]int32{0, 0, 1, 1}},
	} {
		x, y, w, h := anchorRect(c.a, c.side, c.ox, c.oy, c.gw, c.gh)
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

// TestX11PopupOriginMatchesWayland checks that the X11 popup position
// (popupOrigin plus the margin) is the point the Wayland anchor
// rectangle puts the popup on, for fractional and near-far-edge points on
// every side, and a small table covers negative ones (issue #72). Points
// that round to 0 or to gw or gh are left out: the Wayland clamp moves
// those by one unit (issue #70).
func TestX11PopupOriginMatchesWayland(t *testing.T) {
	const gw, gh = 400, 500
	for _, m := range []float64{0, 4, 12} {
		for _, p := range []float64{0, 0.4, 0.5, 0.6, 1.5, 2.5, 3.5, 120, 120.5, 398.5, 399, 399.4} {
			// Below: x is the anchor's left edge, y the bottom of the 1-high anchor.
			x, _, _, _ := anchorRect(gfx.Rect{X: p, Y: 10}, PopupBelow, 0, 0, gw, gh)
			if got := popupOrigin(p, m) + m; got != float64(x) {
				t.Errorf("x p=%v m=%v: X11 %v, Wayland %v", p, m, got, x)
			}
			if math.Round(p) < 1 {
				continue // Below at y=0 is shifted by the Wayland clamp (issue #70)
			}
			_, y, _, h := anchorRect(gfx.Rect{X: 10, Y: p}, PopupBelow, 0, 0, gw, gh)
			if got := popupOrigin(p, m) + m; got != float64(y+h) {
				t.Errorf("y p=%v m=%v: X11 %v, Wayland %v", p, m, got, y+h)
			}
		}
	}
	// Above and Left subtract the popup size, which can go negative: the
	// full X11 placement must still match Wayland. The screen starts at
	// -300 so nothing flips or slides.
	screen := gfx.Rect{X: -300, Y: -300, W: 1000, H: 1000}
	for _, m := range []float64{0, 4} {
		for _, p := range []float64{0.5, 1.5, 99.5, 100.5, 120, 120.5, 250.5} {
			const size = 100
			if math.Round(p) < 1 {
				continue
			}
			x, y, _, _ := anchorRect(gfx.Rect{X: p, Y: 10}, PopupLeft, 0, 0, gw, gh)
			gx, _ := x11PopupPos(gfx.Rect{X: p, Y: 10}, PopupLeft, size, size, screen, m)
			if gx+m != float64(x)-size {
				t.Errorf("left x p=%v m=%v: X11 %v, Wayland %v", p, m, gx+m, float64(x)-size)
			}
			_, y, _, _ = anchorRect(gfx.Rect{X: 10, Y: p}, PopupAbove, 0, 0, gw, gh)
			_, gy := x11PopupPos(gfx.Rect{X: 10, Y: p}, PopupAbove, size, size, screen, m)
			if gy+m != float64(y)-size {
				t.Errorf("above y p=%v m=%v: X11 %v, Wayland %v", p, m, gy+m, float64(y)-size)
			}
		}
	}
	// Negative points: X11 rounds the point itself, half away from zero.
	for _, c := range []struct{ p, m, want float64 }{{-0.5, 4, -5}, {-3.5, 4, -8}, {0.5, 4, -3}, {-10.5, 0, -11}} {
		if got := popupOrigin(c.p, c.m); got != c.want {
			t.Errorf("popupOrigin(%v, %v) = %v, want %v", c.p, c.m, got, c.want)
		}
	}
}

// TestX11PopupRectAnchorMatchesWayland checks rect anchors with
// fractional edges on all four sides: X11 widens the anchor outward
// (floor, ceil) as anchorRect does, so the popup lands on the same unit
// (issue #74). The screen is large and starts below zero so nothing
// flips or slides, and the anchors stay clear of the Wayland clamp edges.
func TestX11PopupRectAnchorMatchesWayland(t *testing.T) {
	const gw, gh, size = 400, 500, 50
	screen := gfx.Rect{X: -300, Y: -300, W: 1000, H: 1000}
	anchors := []gfx.Rect{
		{X: 10.3, Y: 10.3, W: 20, H: 20},
		{X: 100.6, Y: 120.7, W: 30.2, H: 15.5},
		{X: 100.5, Y: 200.5, W: 0.2, H: 0.2},
		{X: 150.9, Y: 150.1, W: 40, H: 8.9},
		// Whole-number edges pass through unchanged.
		{X: 100, Y: 120, W: 30, H: 15},
		// One span axis and one point axis, and the other way round.
		{X: 100.6, Y: 120, W: 30.2},
		{X: 100, Y: 120.5, W: 0, H: 15.5},
	}
	for _, m := range []float64{0, 4} {
		for _, a := range anchors {
			for _, side := range []PopupSide{PopupBelow, PopupAbove, PopupRight, PopupLeft, PopupBelowAlignRight, PopupAboveAlignRight} {
				wx, wy, ww, wh := anchorRect(a, side, 0, 0, gw, gh)
				gx, gy := x11PopupPos(a, side, size, size, screen, m)
				gx, gy = gx+m, gy+m
				var wantX, wantY float64
				switch side {
				case PopupBelow:
					wantX, wantY = float64(wx), float64(wy+wh)
				case PopupAbove:
					wantX, wantY = float64(wx), float64(wy)-size
				case PopupRight:
					wantX, wantY = float64(wx+ww), float64(wy)
				case PopupLeft:
					wantX, wantY = float64(wx)-size, float64(wy)
				case PopupBelowAlignRight:
					wantX, wantY = float64(wx+ww)-size, float64(wy+wh)
				case PopupAboveAlignRight:
					wantX, wantY = float64(wx+ww)-size, float64(wy)-size
				}
				if gx != wantX || gy != wantY {
					t.Errorf("anchor %v side %v m=%v: X11 (%v,%v), Wayland (%v,%v)", a, side, m, gx, gy, wantX, wantY)
				}
			}
		}
	}
}
