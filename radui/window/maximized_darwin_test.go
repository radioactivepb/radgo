//go:build darwin

package window

import (
	"testing"
	"time"
)

// TestCocoaOpenMaximizedE2E opens a window maximized (#280): NewWindow
// returns with the zoomed size and state, and the window goes back to
// Options.Width and Height.
func TestCocoaOpenMaximizedE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "maximized", Width: 420, Height: 310, Maximized: true})
		if err != nil {
			t.Error(err)
			return
		}
		if ww, wh := w.Size(); !w.State().Maximized || ww <= 420 || wh <= 310 {
			t.Errorf("opened at %dx%d, state %+v", ww, wh, w.State())
		}
		pump(a, 300*time.Millisecond)
		if !w.State().Maximized {
			t.Error("not maximized any more")
		}
		w.SetMaximized(false)
		pump(a, 700*time.Millisecond)
		if ww, wh := w.Size(); w.State().Maximized || ww != 420 || wh != 310 {
			t.Errorf("went back to %dx%d, state %+v", ww, wh, w.State())
		}
	})
}
