//go:build windows

package window

import (
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// WM_SETTINGCHANGE goes to top-level windows only, so a window's own
// handler must read the settings again. It needs a desktop session.
func TestWindowsSettingChange(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Width: 120, Height: 80})
	if err != nil {
		t.Skip(err)
	}
	h := w.be.(winWin)
	const stale = 99
	var desk, ready bool
	h.call(func() {
		h.ww.subpix.Store(stale)
		if d := h.ww.b.desk; d != nil {
			desk = true
			d.look.TextScale = stale
		}
		a.queue = nil
		w.frameReady = false
		win32.SendMessage(h.ww.hwnd, win32.WM_SETTINGCHANGE, 0, 0)
		ready = w.frameReady
	})
	if s := w.Subpixel(); s == stale || s == SubpixelUnknown || !ready {
		t.Errorf("subpixel order %d, redraw %v: font smoothing was not read again", s, ready)
	}
	if !desk {
		t.Fatal("the app has no desktop settings")
	}
	for _, e := range a.queue {
		if e, ok := e.(AppearanceEvent); ok && e.TextScale != stale {
			return
		}
	}
	t.Error("no AppearanceEvent: the desktop's settings were not read again")
}
