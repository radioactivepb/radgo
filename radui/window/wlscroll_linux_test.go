//go:build linux

package window

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// TestWaylandFakeScrollEnd: wl_pointer.axis_stop becomes a ScrollEvent
// with End, once, and ScrollEvent.Time goes on across the stamps' wrap
// (#282).
func TestWaylandFakeScrollEnd(t *testing.T) {
	s, f, a, w := pointerLockWlSetup(t, false)
	ww := w.be.(*wlWindow)
	ptr := f.get(&f.pointer)
	pointerLockWlEnter(s, f, w, 7, 40, 30)
	wlPump(t, a, "enter", func() bool { return ww.b.ptrFocus == ww })

	const start = uint32(math.MaxUint32 - 19) // the stamps wrap soon
	frame := func() { s.send(ptr, 5) }
	source := func(src uint32) { s.send(ptr, 6, src) }
	axis := func(at, axis uint32, v float64) { s.send(ptr, 4, start+at, axis, fx(v)) }
	stop := func(at, axis uint32) { s.send(ptr, 7, start+at, axis) }
	move := func(x, y float64) {
		s.send(ptr, 2, uint32(0), fx(x+float64(ww.marginW())), fx(y+float64(ww.marginW()+ww.titleH())))
		frame()
	}
	finger := func(at uint32, v float64) { source(wayland.AxisSourceFinger); axis(at, 0, v); frame() }
	// scrolls returns the ScrollEvents sent up to a wheel notch of 7
	// lines, which it sends after them.
	scrolls := func() []ScrollEvent {
		t.Helper()
		move(40, 30)
		source(wayland.AxisSourceWheel)
		s.send(ptr, 9, uint32(0), int32(7*120))
		axis(1, 0, 70)
		frame()
		var got []ScrollEvent
		done := false
		for end := time.Now().Add(2 * time.Second); !done; {
			for e := range a.PollTimeout(10 * time.Millisecond) {
				if se, ok := e.(ScrollEvent); ok {
					if se.DY == 7 && !se.Precise {
						done = true
					} else if !done {
						got = append(got, se)
					}
				}
			}
			if time.Now().After(end) {
				t.Fatalf("no marker; got %+v", got)
			}
		}
		return got
	}

	// Two axes: the end comes when both have stopped. The frames with
	// only stops have no source.
	finger(0, 10)
	source(wayland.AxisSourceFinger)
	axis(16, 0, 20)
	axis(16, 1, 5)
	frame()
	stop(30, 0)
	frame()
	finger(40, 0) // nothing moves
	stop(50, 1)
	frame()
	stop(60, 0)
	stop(60, 1)
	frame() // a second stop says nothing
	got := scrolls()
	if len(got) != 3 {
		t.Fatalf("two axes: %+v", got)
	}
	if e := got[0]; e.DY != 1 || !e.Precise || e.End || e.X != 40 || e.Y != 30 {
		t.Errorf("first: %+v", e)
	}
	if d := got[1].Time - got[0].Time; d != 16*time.Millisecond {
		t.Errorf("16 ms apart, got %v", d)
	}
	if e := got[2]; !e.End || e.Momentum || !e.Precise || e.DX != 0 || e.DY != 0 || e.Time-got[0].Time != 50*time.Millisecond {
		t.Errorf("end: %+v, %v after the start", e, e.Time-got[0].Time)
	}

	// A wheel has no End, though a compositor may send stops.
	source(wayland.AxisSourceWheel)
	s.send(ptr, 9, uint32(0), int32(120))
	axis(65, 0, 10)
	frame()
	source(wayland.AxisSourceWheel)
	stop(70, 0)
	frame()
	if got := scrolls(); len(got) != 1 || got[0].End {
		t.Errorf("wheel: %+v", got)
	}

	// The last movement and the stop in one frame: one event.
	source(wayland.AxisSourceFinger)
	axis(80, 0, 10)
	stop(80, 0)
	frame()
	if got := scrolls(); len(got) != 1 || !got[0].End || got[0].DY != 1 {
		t.Errorf("one frame: %+v", got)
	}

	// A scroll over the title bar is not the app's, and neither is its end.
	move(40, -float64(ww.titleH())/2)
	wlPump(t, a, "title bar", func() bool { return !ww.inContent })
	finger(90, 10)
	stop(91, 0)
	frame()
	if got := scrolls(); len(got) != 0 {
		t.Errorf("over the title bar: %+v", got)
	}

	// The app's scroll ends though the pointer is on the title bar then.
	finger(100, 10)
	move(40, -float64(ww.titleH())/2)
	stop(110, 0)
	frame()
	if got := scrolls(); len(got) != 2 || !got[1].End {
		t.Errorf("end over the title bar: %+v", got)
	}

	// The pointer leaves the window: the end comes then, and not again.
	finger(120, 10)
	s.send(ptr, 1, uint32(8), ww.surface.ID())
	frame()
	s.send(ptr, 0, uint32(9), ww.surface.ID(), fx(float64(ww.marginW())+1), fx(float64(ww.marginW()+ww.titleH())+1))
	frame()
	stop(130, 0)
	frame()
	got = scrolls()
	if len(got) != 2 || !got[1].End || got[1].Time < got[0].Time || got[1].Time > got[0].Time+2*time.Second {
		t.Errorf("leave: %+v", got)
	}
}
