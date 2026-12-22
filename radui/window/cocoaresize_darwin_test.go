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
		// Room for the path below the menu bar, on a small screen too.
		v := cw.win.Send("screen").SendRect("visibleFrame")
		start.Origin = darwin.Point{X: v.Origin.X + 400, Y: v.Origin.Y + v.Size.H - start.Size.H - 60}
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

// TestCocoaLiveResizeEndsE2E: a resize by the border ends also when its
// mouse-up never comes, or the window goes away meanwhile.
func TestCocoaLiveResizeEndsE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		for _, c := range []struct {
			name string
			end  func(w *Window, num int)
		}{
			{"a move without the button", func(w *Window, num int) { postMouse(num, evMouseMoved, 200, 150) }},
			{"a press in the content", func(w *Window, num int) {
				postMouse(num, evLeftDown, 200, 150)
				postMouse(num, evLeftUp, 200, 150)
			}},
			{"no more resizing", func(w *Window, num int) {
				size := w.be.(*cocoaWindow).win.Send("contentView").SendRect("bounds").Size
				w.be.(*cocoaWindow).win.Send("setContentMinSize:", size)
				w.be.(*cocoaWindow).win.Send("setContentMaxSize:", size)
				postMouse(num, evLeftDragged, 300, 150)
			}},
			{"Close", func(w *Window, num int) { w.Close() }},
		} {
			w, err := a.NewWindow(Options{Title: "radui e2e resize ends", Width: 400, Height: 300})
			if err != nil {
				t.Error(err)
				return
			}
			cw := w.be.(*cocoaWindow)
			b, num := cw.b, int(cw.win.SendUint("windowNumber"))
			pump(a, 200*time.Millisecond+time.Duration(darwin.Class("NSEvent").SendFloat("doubleClickInterval")*float64(time.Second)))
			postMouse(num, evLeftDown, 399, 150)
			postMouse(num, evLeftDragged, 380, 150)
			postMouse(num, evLeftDragged, 360, 150)
			pump(a, 100*time.Millisecond)
			if b.sizing.win != cw {
				t.Errorf("%s: the drag started no resize", c.name)
			}
			c.end(w, num)
			pump(a, 200*time.Millisecond)
			if b.sizing.win != nil || b.hold.win != nil || b.sizeTx || len(cw.held) != 0 {
				t.Errorf("%s: resizing %v, waiting %v, not committed %v, %v held", c.name, b.sizing.win != nil, b.hold.win != nil, b.sizeTx, cw.held)
			}
			w.Close()
			pump(a, 50*time.Millisecond)
		}
	})
}

// TestCocoaLiveResizeBusyE2E: the frame follows the pointer also when the
// app paints all the time, as a terminal does while a program prints.
func TestCocoaLiveResizeBusyE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e busy resize", Width: 400, Height: 300})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		num := int(cw.win.SendUint("windowNumber"))
		busy := func(d time.Duration) { // paints and asks for the next frame each time
			for end := time.Now().Add(d); time.Now().Before(end); {
				w.Framebuffer()
				if err := w.Present(); err != nil {
					t.Error(err)
					return
				}
				for range a.PollTimeout(20 * time.Millisecond) {
				}
				// The app paints next, and must know the size it paints for.
				f := cw.view.SendRect("frame").Size
				if width, height := w.Size(); math.Abs(f.W-float64(width)) > 1 || math.Abs(f.H-float64(height)) > 1 {
					t.Errorf("the window is %v and the app was told %dx%d", f, width, height)
				}
			}
		}
		busy(200 * time.Millisecond)
		left := cw.win.SendRect("frame").Origin.X
		postMouse(num, evLeftDown, 399, 150)
		postMouse(num, evLeftDragged, 389, 150)
		busy(100 * time.Millisecond)
		for _, x := range []float64{380, 350, 420, 460} {
			postMouse(num, evLeftDragged, x, 150)
			busy(100 * time.Millisecond)
			if f := cw.win.SendRect("frame"); math.Abs(f.Size.W-x-1) > 1 || f.Origin.X != left {
				t.Errorf("pointer at %v: the frame is %v", x, f)
			}
		}
		postMouse(num, evLeftUp, 460, 150)
		busy(50 * time.Millisecond)
		if cw.b.sizing.win != nil {
			t.Error("still resizing")
		}
		w.Close()
		pump(a, 50*time.Millisecond)
	})
}

// TestHeldEdges: a side press holds one edge, a press near a corner two.
func TestHeldEdges(t *testing.T) {
	for _, c := range []struct {
		x, y   float64
		dx, dy int
	}{
		{1, 150, -1, 0}, {399, 150, 1, 0}, {401, 150, 1, 0}, {200, 1, 0, -1}, {200, 299, 0, 1},
		{2, 2, -1, -1}, {390, 8, 1, -1}, {399, 299, 1, 1}, {8, 292, -1, 1}, {399, 20, 1, 0},
	} {
		if dx, dy := heldEdges(c.x, c.y, 400, 300); dx != c.dx || dy != c.dy {
			t.Errorf("heldEdges(%v, %v) = %d, %d, want %d, %d", c.x, c.y, dx, dy, c.dx, c.dy)
		}
	}
}

// TestFrameAt is the arithmetic of a resize by the border: the held edges
// follow the pointer, the others stay, within the limits.
func TestFrameAt(t *testing.T) {
	rect := func(x, y, w, h float64) darwin.Rect {
		return darwin.Rect{Origin: darwin.Point{X: x, Y: y}, Size: darwin.Size{W: w, H: h}}
	}
	for _, c := range []struct {
		name          string
		dx, dy        int
		x, y          float64 // how far the pointer went, y up
		center, ratio bool
		want          darwin.Rect
	}{
		{"right", 1, 0, 30, 99, false, false, rect(100, 200, 430, 300)},
		{"left", -1, 0, 30, 99, false, false, rect(130, 200, 370, 300)},
		{"bottom", 0, -1, 99, 30, false, false, rect(100, 230, 400, 270)},
		{"top", 0, 1, 99, 30, false, false, rect(100, 200, 400, 330)},
		{"bottom right", 1, -1, 30, -20, false, false, rect(100, 180, 430, 320)},
		{"top left", -1, 1, -30, 20, false, false, rect(70, 200, 430, 320)},
		{"left at the smallest size", -1, 0, 900, 0, false, false, rect(300, 200, 200, 300)},
		{"top at the smallest size", 0, 1, 0, -900, false, false, rect(100, 200, 400, 150)},
		{"right at the largest size", 1, 0, 900, 0, false, false, rect(100, 200, 800, 300)},
		{"top at the menu bar", 0, 1, 0, 90, false, false, rect(100, 200, 400, 350)},
		{"right with Option", 1, 0, 30, 0, true, false, rect(70, 200, 460, 300)},
		{"bottom with Option at the menu bar", 0, -1, 0, -90, true, false, rect(100, 150, 400, 400)},
		{"left with Option at the smallest size", -1, 0, 900, 0, true, false, rect(200, 200, 200, 300)},
		{"right with Shift", 1, 0, 40, 0, false, true, rect(100, 170, 440, 330)},
		{"bottom right with Shift", 1, -1, 40, 0, false, true, rect(100, 170, 440, 330)},
		{"top right with Shift at the menu bar", 1, 1, 200, 10, false, true, rect(100, 200, 467, 350)},
		{"right with Shift and Option at the menu bar", 1, 0, 200, 0, true, true, rect(33, 150, 533, 400)},
		{"right with Shift at the smallest size", 1, 0, -900, 0, false, true, rect(100, 350, 200, 150)},
	} {
		d := edgeDrag{at: darwin.Point{X: 7, Y: 9}, frame: rect(100, 200, 400, 300), dx: c.dx, dy: c.dy}
		got := d.frameAt(darwin.Point{X: 7 + c.x, Y: 9 + c.y}, c.center, c.ratio,
			darwin.Size{W: 200, H: 150}, darwin.Size{W: 800, H: 600}, 550)
		if got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
