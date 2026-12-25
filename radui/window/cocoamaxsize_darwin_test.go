//go:build darwin

package window

import (
	"testing"
	"time"
)

// A window at its largest size is not maximized, and the app can still make
// it smaller (#599).
func TestCocoaSizeAtMaxE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "limits", Width: 320, Height: 240, MinWidth: 200, MinHeight: 150, MaxWidth: 500, MaxHeight: 400})
		if err != nil {
			t.Error(err)
			return
		}
		pump(a, 500*time.Millisecond)
		size := func(what string, width, height int) {
			pump(a, 300*time.Millisecond)
			if gw, gh := w.Size(); gw != width || gh != height {
				t.Errorf("%s: window is %dx%d, want %dx%d", what, gw, gh, width, height)
			}
			if w.State().Maximized {
				t.Errorf("%s: the window says it is maximized", what)
			}
		}
		w.SetSize(1000, 1000)
		size("SetSize above the limit", 500, 400)
		t.Logf("AppKit calls the window zoomed at its largest size: %v", w.be.(*cocoaWindow).win.SendBool("isZoomed"))
		w.SetMaximized(true)
		w.SetSize(10, 10)
		size("SetSize below the limit", 200, 150)
	})
}
