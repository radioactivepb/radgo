//go:build windows

package window

import (
	"math/rand/v2"
	"os"
	"slices"
	"testing"
	"time"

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

// evdev's codes of the keys the test uses, which are the scan codes here.
const (
	keyEscape = 1
	keyEnter  = 28
	keyCtrl   = 29
	keyA      = 30
	keyShift  = 42
)

// randomKeys holds the keys of winUser. It never sends what belongs to Windows:
// Ctrl+Shift+Escape opens Task Manager, Ctrl+Escape the Start menu, Ctrl+Shift
// changes the keyboard layout, and Shift five times asks about Sticky Keys.
type randomKeys struct {
	send   func(code uint32, pressed bool)
	held   map[uint32]bool
	shifts int // presses of Shift since another key
}

func (k *randomKeys) set(code uint32, pressed bool) {
	switch {
	case pressed == k.held[code] || code == keyEscape:
		return
	case !pressed:
	case code == keyShift && k.shifts == 3:
		return
	case code == keyShift:
		k.shifts++
		k.set(keyCtrl, false)
	default:
		k.shifts = 0
		if code == keyCtrl {
			k.set(keyShift, false)
		}
	}
	k.held[code] = pressed
	k.send(code, pressed)
}

func (k *randomKeys) letGo() {
	for _, code := range []uint32{keyEnter, keyA, keyCtrl, keyShift} {
		k.set(code, false)
	}
}

// escape presses Escape alone.
func (k *randomKeys) escape() {
	k.letGo()
	k.shifts = 0
	k.send(keyEscape, true)
	k.send(keyEscape, false)
}

func sendKey(code uint32, pressed bool) {
	const scanCode, keyUp = 8, 2
	vk, flags := uintptr(0), uintptr(scanCode)
	if code == keyEscape {
		vk, flags = 0x1B, 0
	}
	if !pressed {
		flags |= keyUp
	}
	procKeybdEvent.Call(vk, uintptr(code), flags, 0)
}

// modifierDown reports whether Shift, Ctrl, Alt or a Windows key is down, held
// by anyone, once the keys sent so far have arrived.
func modifierDown() bool {
	time.Sleep(20 * time.Millisecond)
	return slices.ContainsFunc([]int32{win32.VK_SHIFT, win32.VK_CONTROL, win32.VK_MENU, win32.VK_LWIN, win32.VK_RWIN},
		func(vk int32) bool { return win32.GetAsyncKeyState(vk) < 0 })
}

// winUser uses the real mouse and keyboard, on the app's windows only.
type winUser struct {
	m    *monkey
	x, y float64
	home [2]float64 // where the button went down
	down bool
	keys randomKeys
}

func newRandomUser(m *monkey) (e2eUser, error) {
	testutil.PostMouse(testutil.MouseUp, 640, 400)
	return &winUser{m: m, x: 640, y: 400, keys: randomKeys{send: sendKey, held: map[uint32]bool{}}}, nil
}

// dragging reports whether a drag of the app is under way.
func (u *winUser) dragging() (ok bool) {
	b := u.m.a.be.(winApp).b
	b.ui.call(func() { ok = b.dragging || b.drag != nil })
	return ok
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
		if !u.ours() && u.dragging() {
			u.keys.letGo()
			if !modifierDown() {
				u.keys.escape()
			}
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
	if !pressed {
		u.keys.set(code, false)
		return nil
	}
	b := u.m.a.be.(winApp).b
	front := false
	b.ui.call(func() {
		front = slices.ContainsFunc(b.windows, func(ww *winWindow) bool { return ww.hwnd == win32.GetForegroundWindow() })
	})
	if !front || win32.GetAsyncKeyState(win32.VK_MENU) < 0 || win32.GetAsyncKeyState(win32.VK_LWIN) < 0 || win32.GetAsyncKeyState(win32.VK_RWIN) < 0 {
		return nil
	}
	u.keys.set(code, true)
	time.Sleep(10 * time.Millisecond) // it arrives before the test goes on and closes the window in front
	return nil
}

func (u *winUser) Close() { u.letGo() }

// letGo leaves no key and no button down on the user's machine. It asks for
// nothing that another goroutine changes, since the test may hang.
func (u *winUser) letGo() {
	for _, code := range []uint32{keyEnter, keyA, keyCtrl, keyShift} {
		sendKey(code, false)
	}
	if p, err := win32.GetCursorPos(); err == nil && win32.GetAsyncKeyState(win32.VK_LBUTTON) < 0 {
		testutil.PostMouse(testutil.MouseUp, float64(p.X), float64(p.Y))
	}
}

// Whatever the order of the keys, none of Windows' own combinations comes out.
func TestRandomKeysStayInTheApp(t *testing.T) {
	down := map[uint32]bool{}
	shifts, escapes := 0, 0
	k := &randomKeys{held: map[uint32]bool{}, send: func(code uint32, pressed bool) {
		if down[code] == pressed {
			t.Fatalf("key %d: pressed %v twice", code, pressed)
		}
		down[code] = pressed
		if !pressed {
			return
		}
		if code == keyShift {
			shifts++
		} else {
			shifts = 0
		}
		if code == keyEscape {
			escapes++
		}
		if down[keyEscape] && (down[keyCtrl] || down[keyShift] || down[keyEnter] || down[keyA]) {
			t.Fatalf("Escape with %v", down)
		}
		if down[keyCtrl] && down[keyShift] {
			t.Fatal("Ctrl and Shift together")
		}
		if shifts > 4 {
			t.Fatal("Shift five times")
		}
	}}
	r := rand.New(rand.NewPCG(1, 1))
	codes := []uint32{keyEnter, keyA, keyEscape, keyShift, keyShift, keyShift, keyCtrl}
	for range 100000 {
		if r.IntN(20) == 0 {
			k.escape()
		} else {
			k.set(codes[r.IntN(len(codes))], r.IntN(2) == 0)
		}
	}
	k.letGo()
	for code, on := range down {
		if on {
			t.Errorf("key %d is still down", code)
		}
	}
	if escapes == 0 {
		t.Error("no Escape at all")
	}
}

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
