//go:build darwin

package window

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaLiveResizeE2E is the macOS half of radgo #105: while the user
// drags the border of a window, the app gets each new size at once and
// not only when the button is let go. The border follows the pointer
// without drifting, on every side, also past a size limit and back.
func TestCocoaLiveResizeE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e live resize", Width: 400, Height: 300, MinWidth: 200, MinHeight: 150})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		pump(a, 200*time.Millisecond)
		start := cw.win.SendRect("frame")
		start.Origin = darwin.Point{X: 500, Y: 400}
		post := func(typ, flags uint64, p darwin.Point) { // p on the screen, y up
			f := cw.win.SendRect("frame")
			post(darwin.Class("NSEvent").Send("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
				typ, darwin.Point{X: p.X - f.Origin.X, Y: p.Y - f.Origin.Y}, flags, 0.0, num, darwin.ID(0), 0, 1, 1.0))
		}
		type edges struct{ l, r, b, t float64 }
		of := func(f darwin.Rect) edges {
			return edges{f.Origin.X, f.Origin.X + f.Size.W, f.Origin.Y, f.Origin.Y + f.Size.H}
		}
		s := of(start)
		// The pointer goes out and back, and far past the smallest size.
		path := []darwin.Point{{X: 20, Y: 15}, {X: 60, Y: 40}, {X: -30, Y: -25}, {X: 45, Y: -10}, {X: 10, Y: 30}, {X: 25, Y: 25}}
		for _, c := range []struct {
			name   string
			at     darwin.Point // on the screen
			dx, dy int          // the edge each axis moves: -1 left or bottom, 1 right or top
			option bool
		}{
			{"bottom right corner", darwin.Point{X: s.r - 2, Y: s.b + 2}, 1, -1, false},
			{"bottom left corner", darwin.Point{X: s.l + 2, Y: s.b + 2}, -1, -1, false},
			{"right side", darwin.Point{X: s.r - 1, Y: s.b + 150}, 1, 0, false},
			{"left side", darwin.Point{X: s.l + 1, Y: s.b + 150}, -1, 0, false},
			{"bottom side", darwin.Point{X: s.l + 200, Y: s.b + 1}, 0, -1, false},
			{"top side", darwin.Point{X: s.l + 200, Y: s.t - 1}, 0, 1, false},
			{"top right corner", darwin.Point{X: s.r - 1, Y: s.t - 1}, 1, 1, false},
			{"outside the right side", darwin.Point{X: s.r + 1, Y: s.b + 150}, 1, 0, false},
			{"right side with Option", darwin.Point{X: s.r - 1, Y: s.b + 150}, 1, 0, true},
		} {
			cw.win.Send("setFrame:display:", start, true)
			pump(a, 100*time.Millisecond)
			var flags uint64
			if c.option {
				flags = darwin.FlagOption
			}
			post(evLeftDown, flags, c.at)
			pump(a, 20*time.Millisecond)
			check := func(when string, m darwin.Point) {
				t.Helper()
				post(evLeftDragged, flags, darwin.Point{X: c.at.X + m.X, Y: c.at.Y + m.Y})
				before := of(cw.win.SendRect("frame"))
				evs := pump(a, 20*time.Millisecond)
				got, want := of(cw.win.SendRect("frame")), s
				if c.dx > 0 {
					want.r += m.X
				} else if c.dx < 0 {
					want.l += m.X
				}
				if c.option {
					want.l -= m.X
				}
				if c.dy > 0 {
					want.t += m.Y
				} else if c.dy < 0 {
					want.b += m.Y
				}
				off := max(math.Abs(got.l-want.l), math.Abs(got.r-want.r), math.Abs(got.b-want.b), math.Abs(got.t-want.t))
				if off > 1 {
					t.Errorf("%s, %s: the frame is %v, want %v", c.name, when, got, want)
				}
				if _, sized := find[ResizeEvent](evs); !sized && before != got {
					t.Errorf("%s, %s: no ResizeEvent before the button is let go", c.name, when)
				}
				if got := buttonLog(evs); len(got) != 0 {
					t.Errorf("%s, %s: the app saw %v", c.name, when, got)
				}
			}
			for _, m := range path {
				check("dragged", m)
			}
			// Past the smallest size, where the frame stops, and back.
			far := darwin.Point{X: -float64(c.dx) * 700, Y: -float64(c.dy) * 700}
			post(evLeftDragged, flags, darwin.Point{X: c.at.X + far.X, Y: c.at.Y + far.Y})
			pump(a, 20*time.Millisecond)
			if width, height := w.Size(); c.dx != 0 && width != 200 || c.dy != 0 && height != 150 {
				t.Errorf("%s, far inside: %dx%d, want the smallest size", c.name, width, height)
			}
			check("back from the smallest size", darwin.Point{X: 30, Y: 20})
			post(evLeftUp, flags, darwin.Point{X: c.at.X + 30, Y: c.at.Y + 20})
			evs := pump(a, 50*time.Millisecond)
			if got := buttonLog(evs); len(got) != 0 || len(cw.held) != 0 || cw.b.sizing.win != nil {
				t.Errorf("%s, let go: the app saw %v, %v held, still resizing: %v", c.name, got, cw.held, cw.b.sizing.win != nil)
			}
		}
		w.Close()
		pump(a, 50*time.Millisecond)
	})
}
