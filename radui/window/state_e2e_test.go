//go:build linux

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/internal/wltest"
)

// TestStateE2E asks a real compositor for fullscreen and maximized and
// checks the state and size it reports back. It runs under headless
// Weston or sway with RADUI_E2E=1.
func TestStateE2E(t *testing.T) {
	needWaylandE2E(t, "headless Weston or sway")
	a := NewApp()
	if a.Err() != nil {
		t.Fatal(a.Err())
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "state", Width: 300, Height: 200})
	if err != nil {
		t.Fatal(err)
	}
	present := func() {
		w.Framebuffer().Clear(gfxWhite)
		w.Present()
	}
	present()
	// wait collects events until ok says the state is reached.
	wait := func(what string, ok func(WindowState) bool) {
		t.Helper()
		end := time.Now().Add(3 * time.Second)
		for time.Now().Before(end) {
			// Commit after every batch: Weston applies a new state only
			// once the client has committed a buffer for the last one.
			for range a.PollTimeout(50 * time.Millisecond) {
			}
			present()
			if ok(w.State()) {
				return
			}
		}
		t.Fatalf("no %s: state %+v", what, w.State())
	}
	wait("first configure", func(WindowState) bool { return true })
	normalW, normalH := w.Size()

	// A tiling compositor may give the window the whole output before it
	// is asked for fullscreen, so a tiled window need not grow.
	grown := func(s WindowState) bool {
		fw, fh := w.Size()
		return fw > normalW || fh > normalH || s.Tiled && fw == normalW && fh == normalH
	}
	w.SetFullscreen(true)
	wait("fullscreen", func(s WindowState) bool { return s.Fullscreen && grown(s) })
	w.SetFullscreen(false)
	wait("leaving fullscreen", func(s WindowState) bool { return !s.Fullscreen })

	if !wltest.IsSway() { // sway tiles; it ignores maximize
		w.SetMaximized(true)
		wait("maximized", func(s WindowState) bool { return s.Maximized })
		w.SetMaximized(false)
		wait("restored", func(s WindowState) bool { return !s.Maximized })
	}
}
