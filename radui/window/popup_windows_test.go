//go:build windows

package window

import (
	"slices"
	"sync"
	"testing"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/internal/winhook"
)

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

// TestWindowsPopupHook checks that a popup's WM_GETOBJECT reaches the
// UI Automation hook marked winhook.Popup, and a top-level window's
// unmarked (radgo #36): popups are registered as their popupProc.
func TestWindowsPopupHook(t *testing.T) {
	a := NewApp()
	if err := a.Err(); err != nil {
		t.Skip(err)
	}
	defer a.Close()
	w, err := a.NewWindow(Options{Title: "hook", Width: 200, Height: 100})
	if err != nil {
		t.Fatal(err)
	}
	p, err := w.NewPopup(PopupOptions{Anchor: gfx.Rect{X: 10, Y: 10, W: 20, H: 20}, Width: 50, Height: 30})
	if err != nil {
		t.Skipf("no popups: %v", err)
	}
	defer p.Close()
	type seen struct {
		hwnd uintptr
		msg  uint32
	}
	var mu sync.Mutex
	var got []seen
	remove := winhook.Set(func(hwnd uintptr, msg uint32, wp, lp uintptr) (uintptr, bool) {
		if msg&^winhook.Popup == winhook.WM_GETOBJECT {
			mu.Lock()
			got = append(got, seen{hwnd, msg})
			mu.Unlock()
		}
		return 0, false
	})
	defer remove()
	w.be.(winWin).call(func() {
		win32.SendMessage(win32.HWND(w.Native()), winhook.WM_GETOBJECT, 0, 1)
		win32.SendMessage(win32.HWND(p.Native()), winhook.WM_GETOBJECT, 0, 1)
	})
	mu.Lock()
	defer mu.Unlock()
	want := []seen{{w.Native(), winhook.WM_GETOBJECT}, {p.Native(), winhook.WM_GETOBJECT | winhook.Popup}}
	if !slices.Equal(got, want) {
		t.Errorf("hook saw %+v, want %+v", got, want)
	}
}
