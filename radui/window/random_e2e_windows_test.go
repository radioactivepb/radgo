//go:build windows

package window

import (
	"os"
	"slices"

	"git.radon.win/radon/radgo/radlib/sys/win32"
	"git.radon.win/radon/radgo/radui/internal/testutil"
)

// The parts of TestRandomE2E (random_e2e_test.go) for Windows.

const randomSettle = 1500 // ms until all is quiet

// randomClipboard reports whether the test may use the clipboard: it is the
// user's own.
func randomClipboard() bool { return os.Getenv("RADUI_E2E_CLIPBOARD") != "" }

func randomGrabAll() bool { return false }

func onAppThread(f func()) { f() }

var procKeybdEvent = win32.NewDLL("user32.dll").Proc("keybd_event")

// winUser uses the real mouse and keyboard, on the app's windows only.
type winUser struct {
	m    *monkey
	x, y float64
	home [2]float64 // where the button went down
	down bool
	keys map[uint32]bool
}

func newRandomUser(m *monkey) (e2eUser, error) {
	testutil.PostMouse(testutil.MouseUp, 640, 400)
	return &winUser{m: m, x: 640, y: 400, keys: map[uint32]bool{}}, nil
}

// ours reports whether the pointer is over a window of the app.
func (u *winUser) ours() (ok bool) {
	b := u.m.a.be.(winApp).b
	b.ui.call(func() {
		p, err := win32.GetCursorPos()
		ok = err == nil && b.windowAt(p) != nil
	})
	return ok
}

func (u *winUser) MoveTo(x, y uint32) error {
	u.x, u.y = float64(x), float64(y)
	testutil.PostMouse(testutil.MouseMove, u.x, u.y)
	return nil
}

func (u *winUser) Button(b uint32, pressed bool) error {
	switch {
	case pressed == u.down || pressed && !u.ours():
		return nil
	case !pressed && !u.ours():
		// A drag is let go where the press was, or, when that window has
		// gone, cancelled first.
		u.MoveTo(uint32(u.home[0]), uint32(u.home[1]))
		if !u.ours() {
			procKeybdEvent.Call(0x1B, 1, 0, 0)
			procKeybdEvent.Call(0x1B, 1, 2, 0)
		}
	}
	if u.down = pressed; pressed {
		u.home = [2]float64{u.x, u.y}
		testutil.PostMouse(testutil.MouseDown, u.x, u.y)
	} else {
		testutil.PostMouse(testutil.MouseUp, u.x, u.y)
	}
	return nil
}

func (u *winUser) Key(code uint32, pressed bool) error {
	if pressed == u.keys[code] || code == 1 { // Ctrl+Escape opens the Start menu
		return nil
	}
	b := u.m.a.be.(winApp).b
	front := false
	b.ui.call(func() {
		front = slices.ContainsFunc(b.windows, func(ww *winWindow) bool { return ww.hwnd == win32.GetForegroundWindow() })
	})
	if pressed && !front {
		return nil
	}
	u.keys[code] = pressed
	const scanCode, keyUp = 8, 2
	flags := uintptr(scanCode)
	if !pressed {
		flags |= keyUp
	}
	procKeybdEvent.Call(0, uintptr(code), flags, 0) // evdev's codes are the scan codes here
	return nil
}

func (u *winUser) Close() {}

func (m *monkey) traceClose(*Window) string { return "" }

// settledWindow compares what Windows, the backend and the app know of w.
func (m *monkey) settledWindow(w *Window) {
	h := w.be.(winWin)
	ww := h.ww
	h.call(func() {
		if len(ww.held) > 0 || win32.GetCapture() == ww.hwnd {
			m.fail("%s: held %v, capture %v with no button down", m.id(w), ww.held, win32.GetCapture() == ww.hwnd)
		}
		if focus := win32.GetFocus() == ww.hwnd; focus != w.focused {
			m.fail("%s focused %v, Windows says %v", m.id(w), w.focused, focus)
		}
		if ww.sizeMove || ww.b.modal != 0 || ww.b.dragging || ww.b.drag != nil {
			m.fail("%s: size/move %v, modal %d, dragging %v", m.id(w), ww.sizeMove, ww.b.modal, ww.b.dragging)
		}
		if ww.popup != nil {
			return
		}
		iconic, zoomed := win32.IsIconic(ww.hwnd), win32.IsZoomed(ww.hwnd)
		if want := (WindowState{Maximized: zoomed && !ww.fullscreen, Fullscreen: ww.fullscreen, Minimized: iconic}); w.state != want {
			m.fail("%s state %+v, Windows says %+v", m.id(w), w.state, want)
		}
		if vis := win32.IsWindowVisible(ww.hwnd); vis == w.hidden && !ww.ownerDown {
			m.fail("%s hidden %v, visible %v", m.id(w), w.hidden, vis)
		}
		if ww.custom != w.customTitle || ww.bare != w.undecorated {
			m.fail("%s custom %v %v, bare %v %v", m.id(w), ww.custom, w.customTitle, ww.bare, w.undecorated)
		}
		if iconic {
			return
		}
		rc, err := win32.GetClientRect(ww.hwnd)
		if fw, fh := w.FramebufferSize(); err != nil || logicalSize(int(rc.Width()), w.scale) != w.width || logicalSize(int(rc.Height()), w.scale) != w.height {
			m.fail("%s is %dx%d (%dx%d pixels), Windows has %+v", m.id(w), w.width, w.height, fw, fh, rc)
		}
	})
	if !w.hidden && !w.suspended && w.NeedsFrame() && !w.FramePending() {
		m.fail("%s still needs a frame", m.id(w))
	}
}

func (m *monkey) settledDesktop() {}
