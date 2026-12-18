//go:build windows

package window

import "testing"

// TestPopupParent guards the unwrapping of a parent's backend: Window.be
// holds a winWin handle since the backend moved onto its own UI thread,
// and asserting *winWindow there made every NewPopup return ErrNoPopups.
func TestPopupParent(t *testing.T) {
	ww := &winWindow{}
	if got, ok := popupParent(&Window{be: winWin{ww}}); !ok || got != ww {
		t.Errorf("popupParent(winWin) = %p, %v; want %p, true", got, ok, ww)
	}
	if _, ok := popupParent(&Window{be: winWin{}}); ok {
		t.Error("popupParent(winWin{nil}) ok")
	}
	if _, ok := popupParent(nil); ok {
		t.Error("popupParent(nil) ok")
	}
}
