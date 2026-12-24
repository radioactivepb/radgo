//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// TestIssue375OutsideChangesE2E: a change to a window that comes with no
// input event, as from another program through Accessibility, ends a Poll
// that is waiting. Here a timer of the run loop makes the change, which
// AppKit reports in no event either.
func TestIssue375OutsideChangesE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "issue 375", Width: 400, Height: 300, Positioned: true, ScreenX: 80, ScreenY: 120})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		pool := darwin.PoolPush()
		defer darwin.PoolPop(pool)
		win := w.be.(*cocoaWindow).win
		// The frame of a larger window, as a string.
		w.SetSize(500, 350)
		larger := win.Send("stringWithSavedFrame")
		w.SetSize(400, 300)
		pump(a, 500*time.Millisecond)

		// until polls with a long timeout until done says so of an event,
		// and returns how long that took.
		until := func(done func(Event) bool) time.Duration {
			start := time.Now()
			for time.Since(start) < 6*time.Second {
				for ev := range a.PollTimeout(6 * time.Second) {
					if done(ev) {
						return time.Since(start)
					}
				}
			}
			return time.Since(start)
		}
		const late = 4 * time.Second // room for a slow machine, well under the timeout
		win.Send("performSelector:withObject:afterDelay:", darwin.Sel("setFrameFromString:"), larger, 0.3)
		if d := until(func(ev Event) bool {
			r, ok := ev.(ResizeEvent)
			return ok && r.Width == 500 && r.Height == 350
		}); d > late {
			t.Errorf("the new size came after %v", d)
		}
		pump(a, 300*time.Millisecond)
		win.Send("performSelector:withObject:afterDelay:", darwin.Sel("miniaturize:"), darwin.ID(0), 0.3)
		if d := until(func(ev Event) bool {
			s, ok := ev.(StateEvent)
			return ok && s.State.Minimized
		}); d > late {
			t.Errorf("minimizing was told after %v", d)
		}
	})
}
