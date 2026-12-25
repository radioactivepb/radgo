//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestCocoaHiddenWindowE2E: a window that is hidden or minimized lets go of
// the mouse, gets no pointer over the place where it was, and doesn't come
// into the Dock when it is minimized while hidden.
func TestCocoaHiddenWindowE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e hidden", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		b, cw := a.be.(*cocoaBackend), w.be.(*cocoaWindow)
		pump := func(d time.Duration) (evs []Event) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				for e := range a.PollTimeout(10 * time.Millisecond) {
					evs = append(evs, e)
				}
			}
			return evs
		}
		pump(300 * time.Millisecond)
		// The window comes under the pointer, wherever that is.
		p := darwin.Class("NSEvent").SendPoint("mouseLocation")
		cw.win.Send("setFrameOrigin:", darwin.Point{X: p.X - 150, Y: p.Y - 100})
		over := func() bool {
			sp := darwin.Class("NSEvent").SendPoint("mouseLocation")
			_, _, in := cw.screenPos(sp)
			return in
		}
		for _, away := range []struct {
			name     string
			do, back func()
		}{
			{"hide", w.Hide, w.Show},
			{"minimize", w.Minimize, func() { w.Activate("") }},
		} {
			pump(300 * time.Millisecond)
			if over() && b.moveTarget(nil, 0) != cw {
				t.Errorf("%s: the pointer is not over the window that shows", away.name)
			}
			cw.held, cw.inContent = append(cw.held[:0], ButtonLeft), true
			away.do()
			evs := pump(time.Second) // minimizing has an animation
			leaves := 0
			for _, e := range findAll[PointerEvent](evs) {
				if e.Kind == PointerLeave {
					leaves++
				}
			}
			if log := buttonLog(evs); len(log) != 1 || leaves == 0 || len(cw.held) != 0 {
				t.Errorf("%s: buttons %v, %d leaves, held %v; want one release and a leave", away.name, log, leaves, cw.held)
			}
			if over() && b.moveTarget(nil, 0) != nil {
				t.Errorf("%s: the pointer is still over the window", away.name)
			}
			away.back()
			pump(time.Second)
		}
		w.Hide()
		w.Minimize()
		pump(time.Second)
		if cw.win.SendBool("isMiniaturized") || cw.win.SendBool("isVisible") {
			t.Error("Minimize brought the hidden window back")
		}
	})
}
