//go:build darwin

package window

import (
	"testing"
	"time"
)

// TestCocoaSystemButtonsFullscreenE2E: SystemButtons is empty in fullscreen,
// where macOS hides the traffic lights, and comes back with the window.
func TestCocoaSystemButtonsFullscreenE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		a.SetKeepRunning(true)
		w, err := a.NewWindow(Options{Title: "radui e2e full screen buttons", Width: 400, Height: 300, CustomTitleBar: true})
		if err != nil {
			t.Error(err)
			return
		}
		defer w.Close()
		const animation = 2500 * time.Millisecond
		pump(a, 500*time.Millisecond)
		before := w.SystemButtons()
		if before.W <= 0 {
			t.Fatalf("SystemButtons before fullscreen = %+v, want room for the traffic lights", before)
		}
		w.SetFullscreen(true)
		pump(a, animation)
		if !w.State().Fullscreen {
			t.Fatal("the window did not enter fullscreen")
		}
		if got := w.SystemButtons(); got.W != 0 || got.H != 0 {
			t.Errorf("SystemButtons in fullscreen = %+v, want empty", got)
		}
		w.SetFullscreen(false)
		pump(a, animation)
		if got := w.SystemButtons(); got != before {
			t.Errorf("SystemButtons after fullscreen = %+v, want %+v", got, before)
		}
	})
}
