package window

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

func TestClipAnchor(t *testing.T) {
	parent := gfx.Rect{X: 0, Y: 0, W: 400, H: 300}
	for _, c := range []struct{ in, want gfx.Rect }{
		{gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, gfx.Rect{X: 20, Y: 30, W: 60, H: 20}},
		{gfx.Rect{X: 380, Y: 290, W: 60, H: 20}, gfx.Rect{X: 380, Y: 290, W: 20, H: 10}},
		{gfx.Rect{X: -10, Y: -5, W: 30, H: 10}, gfx.Rect{X: 0, Y: 0, W: 20, H: 5}},
		{gfx.Rect{X: 500, Y: 400}, gfx.Rect{X: 400, Y: 300}},
	} {
		if got := clipAnchor(c.in, parent); got != c.want {
			t.Errorf("clipAnchor(%v) = %v, want %v", c.in, got, c.want)
		}
	}
	// A submenu's parent is a popup that lies outside the window.
	sub := gfx.Rect{X: 15 + 5, Y: 45 + 5, W: 100, H: 80}
	if got := clipAnchor(gfx.Rect{X: 20, Y: 60, W: 100, H: 20}, sub); got != (gfx.Rect{X: 20, Y: 60, W: 100, H: 20}) {
		t.Errorf("submenu anchor clipped to %v", got)
	}
}

func TestPlaceDevice(t *testing.T) {
	work := gfx.Rect{X: 0, Y: 0, W: 1920, H: 1040} // a task bar 40 px high at the bottom
	for _, c := range []struct {
		name            string
		anchor          gfx.Rect // logical, top-level content
		o               PopupOptions
		origin          gfx.Point
		topScale, scale float64
		work            gfx.Rect
		// via is the parent popup's frame for a submenu; nil maps the
		// anchor through the top-level window.
		via  *popupFrame
		want devicePopup
	}{
		{
			// The e2e test's first popup, at scale 1: the same Position
			// as on Wayland.
			name:   "fits below",
			anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, o: PopupOptions{Width: 100, Height: 80, Margin: 5},
			origin: gfx.Point{X: 100, Y: 200}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: 115, Y: 245, W: 110, H: 90, LX: 15, LY: 45},
		},
		{
			name:   "submenu right",
			anchor: gfx.Rect{X: 20, Y: 60, W: 100, H: 20}, o: PopupOptions{Side: PopupRight, Width: 50, Height: 40},
			origin: gfx.Point{X: 100, Y: 200}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: 220, Y: 260, W: 50, H: 40, LX: 120, LY: 60},
		},
		{
			// A menu past the bottom of the window but not the screen
			// stays below: the reason for native popups.
			name:   "extends past the window",
			anchor: gfx.Rect{X: 10, Y: 280, W: 60, H: 20}, o: PopupOptions{Width: 200, Height: 300, Margin: 20},
			origin: gfx.Point{X: 100, Y: 100}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: 90, Y: 380, W: 240, H: 340, LX: -10, LY: 280},
		},
		{
			name:   "flips above at the task bar",
			anchor: gfx.Rect{X: 50, Y: 900, W: 40, H: 20}, o: PopupOptions{Width: 80, Height: 200, Margin: 10},
			origin: gfx.Point{X: 0, Y: 30}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: 40, Y: 720, W: 100, H: 220, LX: 40, LY: 690},
		},
		{
			name:   "slides left at the screen edge",
			anchor: gfx.Rect{X: 1850, Y: 10, W: 40, H: 20}, o: PopupOptions{Width: 200, Height: 100},
			origin: gfx.Point{X: 0, Y: 0}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: 1720, Y: 30, W: 200, H: 100, LX: 1720, LY: 30},
		},
		{
			name:   "submenu flips left",
			anchor: gfx.Rect{X: 1800, Y: 100, W: 100, H: 20}, o: PopupOptions{Side: PopupRight, Width: 150, Height: 100, Margin: 4},
			origin: gfx.Point{X: 0, Y: 0}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: 1646, Y: 96, W: 158, H: 108, LX: 1646, LY: 96},
		},
		{
			// 150 %: logical sizes and positions scale; a margin of 5 is
			// 8 px (7.5 rounded up).
			name:   "scale 1.5",
			anchor: gfx.Rect{X: 20, Y: 30, W: 60, H: 20}, o: PopupOptions{Width: 100, Height: 80, Margin: 5},
			origin: gfx.Point{X: 100, Y: 200}, topScale: 1.5, scale: 1.5, work: work,
			want: devicePopup{X: 122, Y: 267, W: 165, H: 135, LX: 15, LY: 45},
		},
		{
			// 125 %: a margin of 5 is 6 px (6.25 rounded), so the inner
			// rectangle is 150-12 = 138 px wide.
			name:   "scale 1.25",
			anchor: gfx.Rect{X: 10, Y: 10, W: 30, H: 10}, o: PopupOptions{Width: 110, Height: 40, Margin: 5},
			origin: gfx.Point{X: 0, Y: 0}, topScale: 1.25, scale: 1.25, work: work,
			want: devicePopup{X: 7, Y: 19, W: 150, H: 63, LX: 5, LY: 15},
		},
		{
			// The popup goes on a 200 % monitor left of a 100 % primary
			// (negative screen coordinates): its size follows that
			// monitor, its position the top-level's scale.
			name:   "second monitor, other scale",
			anchor: gfx.Rect{X: 100, Y: 100, W: 50, H: 20}, o: PopupOptions{Width: 100, Height: 50},
			origin: gfx.Point{X: -1500, Y: 0}, topScale: 1, scale: 2, work: gfx.Rect{X: -2560, Y: 0, W: 2560, H: 1400},
			want: devicePopup{X: -1400, Y: 120, W: 200, H: 100, LX: 100, LY: 120},
		},
		{
			// A top-level window at 100 % straddles into a 200 % monitor
			// at x 1920. Its menu (anchor x 1000 = 2000 px) went on that
			// monitor at 2000,40 with Position 1000,40, so it draws at
			// 2x. A submenu for the item 100 units down that menu is
			// 200 px down on the screen, not 100: the anchor goes
			// through the parent popup's frame, not the top-level's.
			name:   "submenu on a 2x monitor under a 1x top-level",
			anchor: gfx.Rect{X: 1000, Y: 140, W: 100, H: 20}, o: PopupOptions{Side: PopupRight, Width: 50, Height: 40},
			origin: gfx.Point{X: 1000, Y: 0}, topScale: 1, scale: 2, work: gfx.Rect{X: 1920, Y: 0, W: 2560, H: 1400},
			via:  &popupFrame{pos: gfx.Point{X: 1000, Y: 40}, dev: gfx.Point{X: 2000, Y: 40}, scale: 2},
			want: devicePopup{X: 2200, Y: 240, W: 100, H: 80, LX: 1200, LY: 240},
		},
		{
			// A task bar on the left: the work area starts at x 60.
			name:   "task bar left",
			anchor: gfx.Rect{X: -40, Y: 10, W: 20, H: 20}, o: PopupOptions{Width: 100, Height: 50},
			origin: gfx.Point{X: 40, Y: 0}, topScale: 1, scale: 1, work: gfx.Rect{X: 60, Y: 0, W: 1860, H: 1080},
			want: devicePopup{X: 60, Y: 30, W: 100, H: 50, LX: 20, LY: 30},
		},
		{
			// Taller than the work area: the top stays on screen.
			name:   "taller than the screen",
			anchor: gfx.Rect{X: 0, Y: 500, W: 10, H: 10}, o: PopupOptions{Width: 100, Height: 2000, Margin: 10},
			origin: gfx.Point{X: 0, Y: 0}, topScale: 1, scale: 1, work: work,
			want: devicePopup{X: -10, Y: -10, W: 120, H: 2020, LX: -10, LY: -10},
		},
	} {
		t.Run(c.name, func(t *testing.T) {
			a := anchorToDevice(c.anchor, c.origin, c.topScale)
			if c.via != nil {
				a = anchorThroughPopup(c.anchor, c.via.pos, c.via.dev, c.via.scale)
			}
			got := placeDevice(a, c.o, c.scale, c.work, c.origin, c.topScale)
			if got != c.want {
				t.Errorf("got %+v\nwant %+v", got, c.want)
			}
			// The inner rectangle stays in the work area when it fits.
			m := scaled(c.o.Margin, c.scale)
			ix, iy, iw, ih := got.X+m, got.Y+m, got.W-2*m, got.H-2*m
			wk := c.work
			if float64(iw) <= wk.W && (float64(ix) < wk.X || float64(ix+iw) > wk.X+wk.W) {
				t.Errorf("inner x %d..%d outside the work area %v", ix, ix+iw, wk)
			}
			if float64(ih) <= wk.H && (float64(iy) < wk.Y || float64(iy+ih) > wk.Y+wk.H) {
				t.Errorf("inner y %d..%d outside the work area %v", iy, iy+ih, wk)
			}
		})
	}
}

// popupFrame is a parent popup's place: its Position, the screen pixel
// of its top left and its scale.
type popupFrame struct {
	pos, dev gfx.Point
	scale    float64
}

func TestPopupDismissal(t *testing.T) {
	for _, c := range []struct {
		name      string
		msg       uint32
		wp        uintptr
		all, grab bool
	}{
		{"move", msgMove, 0, true, true},
		{"size", msgSize, 0, true, true},
		{"enter size/move", msgEnterSizeMove, 0, true, true},
		{"title bar click", msgNCLButtonDown, 2, true, true},
		{"frame right click", msgNCRButtonDown, 2, true, true},
		{"frame middle click", msgNCMButtonDown, 2, true, true},
		{"deactivated", msgActivate, waInactive, false, true},
		{"deactivated, minimized", msgActivate, waInactive | 1<<16, false, true},
		{"activated", msgActivate, 1, false, false},
		{"click-activated", msgActivate, 2, false, false},
		{"paint", 0x000F, 0, false, false},
	} {
		if all, grab := popupDismissal(c.msg, c.wp); all != c.all || grab != c.grab {
			t.Errorf("%s: popupDismissal = %v, %v; want %v, %v", c.name, all, grab, c.all, c.grab)
		}
	}
}
