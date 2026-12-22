//go:build darwin

package window

import (
	"testing"
	"time"
)

// TestHeldRelease: a release ends the press of the same button first; a
// left mouse-up ends a held right press (a Control-click) only when no
// left press is held (#194).
func TestHeldRelease(t *testing.T) {
	for _, c := range []struct {
		held   []Button
		btn    Button
		leftUp bool
		want   int
	}{
		{[]Button{ButtonLeft, ButtonRight}, ButtonLeft, true, 0}, // #194: not the right press
		{[]Button{ButtonLeft, ButtonRight}, ButtonRight, false, 1},
		{[]Button{ButtonRight}, ButtonLeft, true, 0}, // Control-click
		{[]Button{ButtonRight, ButtonLeft}, ButtonLeft, true, 1},
		{[]Button{ButtonMiddle}, ButtonLeft, true, -1},
		{nil, ButtonRight, false, -1},
		{[]Button{ButtonRight}, ButtonLeft, false, -1},
	} {
		if got := heldRelease(c.held, c.btn, c.leftUp); got != c.want {
			t.Errorf("heldRelease(%v, %v, %v) = %d, want %d", c.held, c.btn, c.leftUp, got, c.want)
		}
	}
}

// TestCocoaPostWakesE2E: App.Post from another goroutine ends a Poll
// that is waiting with no timeout (#195).
func TestCocoaPostWakesE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		if _, err := a.NewWindow(Options{Title: "radui e2e post", Width: 200, Height: 100}); err != nil {
			t.Error(err)
			return
		}
		pump(a, 300*time.Millisecond)
		go func() {
			time.Sleep(50 * time.Millisecond)
			a.Post(postedEvent{1})
		}()
		start := time.Now()
		for time.Since(start) < 5*time.Second {
			for ev := range a.PollTimeout(5 * time.Second) {
				if _, ok := ev.(postedEvent); ok {
					// Well under PollTimeout's 5 s, with room for a slow runner.
					if d := time.Since(start); d > 4*time.Second {
						t.Errorf("the posted event came after %v", d)
					}
					return
				}
			}
		}
		t.Errorf("no posted event after %v", time.Since(start))
	})
}
