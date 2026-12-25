//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// An app that draws all the time gets a frame for each refresh of the
// screen, also if drawing takes a part of that, and the clock stops when it
// doesn't draw any more (#450).
func TestCocoaFrameClockE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "frame clock", Width: 300, Height: 200})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		if !cw.view.SendBool("respondsToSelector:", darwin.Sel("displayLinkWithTarget:selector:")) {
			t.Log("no display links before macOS 14")
			return
		}
		frames := func(d time.Duration) (n int) {
			for end := time.Now().Add(d); time.Now().Before(end); {
				if w.FramePending() {
					for range a.PollTimeout(100 * time.Millisecond) {
					}
					continue
				}
				w.Framebuffer().Clear(gfx.RGB(uint8(n), 100, 100))
				time.Sleep(cw.pace.interval / 3) // the drawing
				if err := w.Present(); err != nil {
					t.Error(err)
					return
				}
				n++
			}
			return n
		}
		frames(500 * time.Millisecond) // the window comes up
		ticks := cw.clock.ticks
		const long = 2 * time.Second
		n := frames(long)
		ticks = cw.clock.ticks - ticks
		want := int(long / cw.pace.interval)
		t.Logf("%d frames and %d refreshes in %v, %d fit", n, ticks, long, want)
		if n < want*9/10 || n > want+2 {
			t.Errorf("%d frames in %v, want about %d", n, long, want)
		}
		for end := time.Now().Add(2 * time.Second); cw.clock.running; {
			if time.Now().After(end) {
				t.Error("the clock goes on without frames")
				return
			}
			for range a.PollTimeout(20 * time.Millisecond) {
			}
		}
		if !cw.clock.link.SendBool("isPaused") {
			t.Error("the display link isn't paused")
		}
		// And it goes on.
		if n := frames(time.Second); n < want/2*8/10 {
			t.Errorf("%d frames in a second after a rest", n)
		}
		// Also once the blur has moved the view into another one.
		w.SetTranslucent(true)
		w.SetBlur(true)
		frames(500 * time.Millisecond)
		if cw.fx.effect == 0 {
			t.Error("no effect view")
		}
		ticks = cw.clock.ticks
		n = frames(time.Second)
		if ticks = cw.clock.ticks - ticks; n < want/2*8/10 || int(ticks) < want/2*8/10 {
			t.Errorf("%d frames and %d refreshes in a second in a blurred window", n, ticks)
		}
	})
}

// The clock stops some refreshes after the last one that somebody asked for.
func TestCocoaClockIdle(t *testing.T) {
	if err := darwin.Load(); err != nil {
		t.Skip(err)
	}
	var c cocoaClock
	c.running = true // without a link
	c.ask()
	for range 1 + idleRefreshes {
		if _, running := c.now(); !running {
			t.Fatal("it stopped too soon")
		}
		c.tick()
	}
	if ticks, running := c.now(); running || ticks != 1+idleRefreshes {
		t.Errorf("runs %v after %d refreshes", running, ticks)
	}
}

// Without a display link a resize goes on at the screen's rate although
// painting takes a part of each frame; other frames wait from when they were
// shown.
func TestCocoaResizeWithoutLink(t *testing.T) {
	const interval = 50 * time.Millisecond
	for _, sizing := range []bool{true, false} {
		b := &cocoaBackend{}
		cw := &cocoaWindow{b: b, w: &Window{}, pace: framePace{interval: interval}}
		cw.clock.tried = true // and found none
		if sizing {
			b.sizing.win = cw
		}
		now := refreshTime()
		cw.pace.shown, cw.pace.begun = now-interval-interval/5, now-interval/5 // painting took a fifth
		cw.wait()
		left := cw.pace.left(&cw.clock, refreshTime())
		if sizing && left > interval*4/5 || !sizing && left < interval*9/10 {
			t.Errorf("resizing %v: %v left of %v", sizing, left, interval)
		}
	}
}
