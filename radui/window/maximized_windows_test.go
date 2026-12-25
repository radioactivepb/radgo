//go:build windows

package window

import (
	"testing"
	"time"
)

// TestWindowsOpenMaximized opens windows maximized (#280), with the
// system's title bar and with a custom one, at the desktop's place and at
// one of the app's: NewWindow returns with the maximized size and state,
// and the window goes back to Options.Width and Height.
func TestWindowsOpenMaximized(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	for _, o := range []Options{
		{Title: "maximized"},
		{Title: "custom", CustomTitleBar: true},
		{Title: "placed", Positioned: true, ScreenX: 60, ScreenY: 50},
	} {
		o.Width, o.Height, o.Maximized = 420, 310, true
		w, err := a.NewWindow(o)
		if err != nil {
			t.Fatal(err)
		}
		if ww, wh := w.Size(); !w.State().Maximized || ww <= 420 || wh <= 310 {
			t.Errorf("%s: opened at %dx%d, state %+v", o.Title, ww, wh, w.State())
		}
		w.SetMaximized(false)
		for range a.PollTimeout(100 * time.Millisecond) {
		}
		if ww, wh := w.Size(); w.State().Maximized || ww != 420 || wh != 310 {
			t.Errorf("%s: went back to %dx%d, state %+v", o.Title, ww, wh, w.State())
		}
		w.Close()
	}
}
