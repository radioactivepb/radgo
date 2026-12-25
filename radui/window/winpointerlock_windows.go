//go:build windows

package window

import (
	"encoding/binary"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/win32"
)

// Pointer lock and custom cursors on Windows (#279). The lock was tested by
// script on a Windows 11 PC, not tried by hand; custom cursors have not run
// on one.
//
// The lock registers the window for raw mouse input (usage page 1,
// usage 2) and reports each WM_INPUT's lLastX and lLastY, mouse counts
// without the pointer's acceleration, divided by the window's scale. A
// device that reports absolute positions (MOUSE_MOVE_ABSOLUTE: pen
// tablets, remote desktop, some virtual machines) is skipped. The cursor
// is clipped to the pixel it is on and hidden (WM_SETCURSOR gives no
// cursor), so buttons keep coming at that spot. The lock ends on
// WM_KILLFOCUS, as the clip would anyway: Windows drops it when another
// window activates.
//
// Custom cursors are made with CreateIconIndirect at each scale a window
// shows them at, and kept until ReleaseCursor or the app closes.

var (
	procRegisterRawInputDevices = user32w.Proc("RegisterRawInputDevices")
	procGetRawInputData         = user32w.Proc("GetRawInputData")
	procClipCursor              = user32w.Proc("ClipCursor")
)

const (
	wmInput           = 0x00FF
	ridevRemove       = 0x00000001
	ridInput          = 0x10000003
	rimTypeMouse      = 0
	mouseMoveAbsolute = 1
	rawHeaderSize     = 8 + 2*ptrSize // RAWINPUTHEADER
)

// rawInputDevice is RAWINPUTDEVICE; Go lays it out as C does on 32 and
// 64 bits.
type rawInputDevice struct {
	usagePage, usage uint16
	flags            uint32
	target           win32.HWND
}

type winLock struct {
	on bool
}

type winCursorKey struct {
	c   Cursor
	dpi int // scale × 96
}

func registerRawMouse(target win32.HWND, flags uint32) bool {
	rid := rawInputDevice{usagePage: 1, usage: 2, flags: flags, target: target}
	r, _, _ := procRegisterRawInputDevices.Call(uintptr(unsafe.Pointer(&rid)), 1, unsafe.Sizeof(rid))
	return r != 0
}

func clipCursor(r *win32.Rect) { procClipCursor.Call(uintptr(unsafe.Pointer(r))) }

func (ww *winWindow) lockPointer() bool {
	b := ww.b
	if ww.popup != nil || b.focus != ww {
		return false
	}
	if ww.plock.on {
		return true
	}
	for _, o := range b.windows {
		if o.plock.on {
			o.unlockPointer() // raw input has one target per process
		}
	}
	p, err := win32.GetCursorPos()
	if err != nil || !registerRawMouse(ww.hwnd, 0) {
		return false
	}
	clipCursor(&win32.Rect{Left: p.X, Top: p.Y, Right: p.X + 1, Bottom: p.Y + 1})
	ww.plock.on = true
	win32.SetCursor(0)
	b.app.push(PointerLockEvent{ww.w, true})
	return true
}

func (ww *winWindow) unlockPointer() {
	if !ww.plock.on {
		return
	}
	ww.dropLock()
	if ww.inContent {
		ww.applyCursor()
	}
	ww.b.app.push(PointerLockEvent{ww.w, false})
}

// dropLock ends the lock with no event.
func (ww *winWindow) dropLock() {
	if !ww.plock.on {
		return
	}
	ww.plock.on = false
	registerRawMouse(0, ridevRemove)
	clipCursor(nil)
}

func (ww *winWindow) pointerLocked() bool { return ww.plock.on }

// lockInput handles the messages pointer lock changes, and reports
// whether the message is done with.
func (ww *winWindow) lockInput(msg uint32, lp uintptr) bool {
	if !ww.plock.on {
		return false
	}
	switch msg {
	case wmInput:
		ww.rawInput(lp)
		return false // DefWindowProc cleans up after WM_INPUT
	case win32.WM_MOUSEMOVE:
		return true // the clipped cursor's own motion
	case win32.WM_KILLFOCUS:
		ww.unlockPointer()
	}
	return false
}

// rawInput reports the motion of a WM_INPUT whose lParam is lp.
func (ww *winWindow) rawInput(lp uintptr) {
	var buf [64]byte
	n := uint32(len(buf))
	r, _, _ := procGetRawInputData.Call(lp, ridInput, uintptr(unsafe.Pointer(&buf[0])), uintptr(unsafe.Pointer(&n)), uintptr(rawHeaderSize))
	if int32(r) <= 0 { // (UINT)-1 on failure
		return
	}
	dx, dy, ok := parseRawMouse(buf[:min(int(int32(r)), len(buf))])
	if ok && (dx != 0 || dy != 0) {
		s := ww.w.scale
		ww.b.app.push(RelativeMotionEvent{ww.w, float64(dx) / s, float64(dy) / s, ww.b.mods()})
	}
}

// parseRawMouse reads the relative motion of a RAWINPUT for a mouse;
// ok is false for another device or absolute motion.
func parseRawMouse(b []byte) (dx, dy int32, ok bool) {
	le := binary.LittleEndian
	const m = rawHeaderSize // RAWMOUSE
	if len(b) < m+20 || le.Uint32(b) != rimTypeMouse || le.Uint16(b[m:])&mouseMoveAbsolute != 0 {
		return 0, 0, false
	}
	return int32(le.Uint32(b[m+12:])), int32(le.Uint32(b[m+16:])), true
}

// customCursor returns the cursor for ww's custom cursor at its scale,
// making it the first time; 0 when it can't.
func (b *winBackend) customCursor(ww *winWindow) win32.HCURSOR {
	ci, ok := b.app.customCursor(ww.cursor)
	if !ok {
		return 0
	}
	key := winCursorKey{ww.cursor, int(ww.w.scale*96 + 0.5)}
	if h, ok := b.custom[key]; ok {
		return h
	}
	img, hot := scaledCursor(ci, ww.w.scale)
	h, err := makeIconInfo(img, false, hot)
	if err != nil || h == 0 {
		return 0
	}
	if b.custom == nil {
		b.custom = map[winCursorKey]win32.HCURSOR{}
	}
	b.custom[key] = win32.HCURSOR(h)
	return win32.HCURSOR(h)
}

func (b *winBackend) releaseCursor(c Cursor) {
	for k, h := range b.custom {
		if k.c == c {
			procDestroyIcon.Call(uintptr(h))
			delete(b.custom, k)
		}
	}
}

func (b *winBackend) freeCustomCursors() {
	for k, h := range b.custom {
		procDestroyIcon.Call(uintptr(h))
		delete(b.custom, k)
	}
}

func (a winApp) releaseCursor(c Cursor) { a.b.ui.call(func() { a.b.releaseCursor(c) }) }

func (h winWin) lockPointer() (ok bool) {
	h.call(func() { ok = h.ww.lockPointer() })
	return ok
}
func (h winWin) unlockPointer() { h.call(h.ww.unlockPointer) }
func (h winWin) pointerLocked() (ok bool) {
	h.call(func() { ok = h.ww.pointerLocked() })
	return ok
}

var (
	_ pointerLocker  = winWin{}
	_ cursorReleaser = winApp{}
)
