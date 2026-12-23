package window

import (
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestShowHideFake checks the backend-independent part of Hide, Show,
// Activate and SetKeepAbove: state, idempotence, popups, FramePending
// and Running.
func TestShowHideFake(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	fw := w.be.(*fakeWindow)
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 1, Y: 1}, Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !w.Visible() || w.FramePending() {
		t.Fatal("new window not visible, or frame pending")
	}

	w.Hide()
	w.Hide() // no second call to the backend
	if w.Visible() || !w.FramePending() {
		t.Errorf("hidden: Visible %v, FramePending %v; want false, true", w.Visible(), w.FramePending())
	}
	if !p.Closed() {
		t.Error("Hide left the popup open")
	}
	if !a.Running() {
		t.Error("a hidden window stopped Running")
	}

	w.Show()
	w.Show()
	if !w.Visible() || w.FramePending() || !w.frameReady {
		t.Errorf("shown: Visible %v, FramePending %v, frameReady %v", w.Visible(), w.FramePending(), w.frameReady)
	}

	w.Hide()
	if !w.Activate("tok") { // shows, then activates
		t.Error("Activate = false")
	}
	if !w.Visible() {
		t.Error("Activate left the window hidden")
	}
	if want := []bool{false, true, false, true}; !slices.Equal(fw.shown, want) {
		t.Errorf("hide/show calls %v, want %v", fw.shown, want)
	}
	if !slices.Equal(fw.activated, []string{"tok"}) {
		t.Errorf("activate calls %q", fw.activated)
	}
	if !w.SetKeepAbove(true) || !fw.above {
		t.Error("SetKeepAbove(true) not passed on")
	}

	// Popups and closed windows refuse.
	p2, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 1, Y: 1}, Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	p2.Hide()
	if !p2.Visible() || p2.Activate("") || p2.SetKeepAbove(true) {
		t.Error("a popup took Hide, Activate or SetKeepAbove")
	}
	w.Close()
	w.Show()
	if w.Visible() || w.Activate("") || w.SetKeepAbove(false) || w.FramePending() {
		t.Error("a closed window took Show, Activate or SetKeepAbove, or has a frame pending")
	}
	if len(fw.activated) != 1 || len(fw.shown) != 4 {
		t.Errorf("backend called after close or for a popup: %v %q", fw.shown, fw.activated)
	}
}

// TestSetShortcutCapture: it reaches the backend of the window, or of a
// popup's window, and nothing after Close (#116).
func TestSetShortcutCapture(t *testing.T) {
	a, _ := newFakeApp()
	w, err := a.NewWindow(Options{})
	if err != nil {
		t.Fatal(err)
	}
	fw := w.be.(*fakeWindow)
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 1, Y: 1}, Width: 10, Height: 10})
	if err != nil {
		t.Fatal(err)
	}
	if !p.SetShortcutCapture(true) || !fw.capture {
		t.Error("a popup's SetShortcutCapture(true) did not reach its window")
	}
	if !w.SetShortcutCapture(false) || fw.capture {
		t.Error("SetShortcutCapture(false) not passed on")
	}
	w.Close()
	if w.SetShortcutCapture(true) || p.SetShortcutCapture(true) || fw.capture {
		t.Error("a closed window took SetShortcutCapture")
	}
}
