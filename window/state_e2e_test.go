//go:build linux

package window

import (
	"os"
	"testing"
	"time"
)

// TestStateE2E asks a real compositor for fullscreen and maximized and
// checks the state and size it reports back. It runs under headless
// Weston or sway with RADUI_E2E=1.
func TestStateE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" || os.Getenv("WAYLAND_DISPLAY") == "" {
		t.Skip("set RADUI_E2E=1 and WAYLAND_DISPLAY")
	}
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

	w.SetFullscreen(true)
	wait("fullscreen", func(s WindowState) bool {
		fw, fh := w.Size()
		return s.Fullscreen && (fw > normalW || fh > normalH)
	})
	fw, fh := w.Size()
	if fw <= normalW && fh <= normalH {
		t.Errorf("fullscreen size %dx%d, was %dx%d", fw, fh, normalW, normalH)
	}
	w.SetFullscreen(false)
	wait("leaving fullscreen", func(s WindowState) bool { return !s.Fullscreen })

	if os.Getenv("WAYLAND_DISPLAY") != "wayland-1" { // sway tiles; it ignores maximize
		w.SetMaximized(true)
		wait("maximized", func(s WindowState) bool { return s.Maximized })
		w.SetMaximized(false)
		wait("restored", func(s WindowState) bool { return !s.Maximized })
	}
}
