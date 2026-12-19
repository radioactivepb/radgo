//go:build windows

package window

import (
	"encoding/binary"
	"math"
	"sync"
	"syscall"
	"unsafe"

	"git.radon.win/radon/radlib-go/v2/sys/win32"
)

// Touch, pen and touchpad pinch on Windows (#188).
//
// Touch and pen input arrive as WM_POINTER* messages (Windows 8 and
// later). Handling them (not passing them to DefWindowProc) stops
// Windows from also sending mouse messages for them; App.pushTouch and
// pushPen emulate the pointer instead, the same way on every backend.
// Mouse and touchpad pointers are left alone, so they still come as
// mouse messages. A precision touchpad's pinch comes as WM_MOUSEWHEEL
// with Control (Windows' own emulation): a Control wheel message whose
// delta is not whole notches is reported as a pinch GestureEvent, ended
// after winPinchIdle with no more of them, but only when
// GetCurrentInputMessageSource says it came from a touchpad.
// High-resolution and free-spinning mouse wheels also send deltas that
// are not whole notches, and Control with them stays a ScrollEvent.
// Where Windows does not name the device (before Windows 10 1709, or
// IMDT_UNAVAILABLE), the delta alone decides.

var (
	user32p               = syscall.NewLazyDLL("user32.dll")
	procGetPointerType    = user32p.NewProc("GetPointerType")
	procGetPointerInfo    = user32p.NewProc("GetPointerInfo")
	procGetPointerPenInfo = user32p.NewProc("GetPointerPenInfo")

	procGetCurrentInputMessageSource = user32p.NewProc("GetCurrentInputMessageSource")
)

const (
	wmPointerUpdate         = 0x0245
	wmPointerDown           = 0x0246
	wmPointerUp             = 0x0247
	wmPointerEnter          = 0x0249
	wmPointerLeave          = 0x024A
	wmPointerCaptureChanged = 0x024C

	ptTouch = 2
	ptPen   = 3

	pointerFlagInContact = 0x4
	pointerFlagCanceled  = 0x8000

	penFlagBarrel   = 1
	penFlagInverted = 2
	penFlagEraser   = 4
	penMaskPressure = 1
	penMaskTiltX    = 4
	penMaskTiltY    = 8

	imdtUnavailable = 0    // INPUT_MESSAGE_DEVICE_TYPE (winuser.h)
	imdtTouchpad    = 0x10 // IMDT_TOUCHPAD; 8 is IMDT_PEN (#301)

	pinchTimer   = 0x188 // a WM_TIMER id beside modalTimer
	winPinchIdle = 150   // milliseconds
)

// ptrSize is the size of a pointer (HANDLE, HWND) in the Win32 structs.
const ptrSize = int(unsafe.Sizeof(uintptr(0)))

// Offsets in POINTER_INFO, which is laid out as by MSVC: the UINT64
// PerformanceCount is 8-aligned on 32-bit Windows too, where Go would
// align it to 4, so the struct is read from bytes rather than declared.
const (
	piType     = 0
	piFlags    = 12
	piPixel    = 16 + 2*ptrSize // ptPixelLocation, screen pixels
	piSize     = (16 + 2*ptrSize + 48 + 8 + 4 + 7) / 8 * 8
	penFlags   = piSize
	penMask    = piSize + 4
	penPress   = piSize + 8
	penTiltX   = piSize + 16
	penTiltY   = piSize + 20
	penInfoLen = piSize + 24
)

// pointerInfo is the part of POINTER_INFO the backend reads.
type pointerInfo struct {
	typ, flags uint32
	x, y       int32 // screen pixels
}

func decodePointerInfo(b []byte) pointerInfo {
	le := binary.LittleEndian
	return pointerInfo{
		typ: le.Uint32(b[piType:]), flags: le.Uint32(b[piFlags:]),
		x: int32(le.Uint32(b[piPixel:])), y: int32(le.Uint32(b[piPixel+4:])),
	}
}

// penInfo is the part of POINTER_PEN_INFO the backend reads.
type penInfo struct {
	pointerInfo
	pressure     float64 // 0 to 1, or -1 when not reported
	tiltX, tiltY float64
	eraser       bool
	barrel       bool
}

func decodePenInfo(b []byte) penInfo {
	le := binary.LittleEndian
	p := penInfo{pointerInfo: decodePointerInfo(b), pressure: -1}
	fl, mask := le.Uint32(b[penFlags:]), le.Uint32(b[penMask:])
	if mask&penMaskPressure != 0 {
		p.pressure = min(float64(le.Uint32(b[penPress:]))/1024, 1)
	}
	if mask&penMaskTiltX != 0 {
		p.tiltX = max(-90, min(90, float64(int32(le.Uint32(b[penTiltX:])))))
	}
	if mask&penMaskTiltY != 0 {
		p.tiltY = max(-90, min(90, float64(int32(le.Uint32(b[penTiltY:])))))
	}
	p.eraser = fl&(penFlagEraser|penFlagInverted) != 0
	p.barrel = fl&penFlagBarrel != 0
	return p
}

// winPointerState is a window's touch points and pen.
type winPointerState struct {
	touches  map[uint32][2]float64 // by pointer id: the last position
	penIn    bool
	penDown  bool
	pinching bool
	pinch    float64 // the pinch's scale so far
	px, py   float64 // where the pinch is
}

// winPointers holds each window's state. Windows of one App live on its
// UI thread, but each App has its own, hence the lock.
var (
	winPointersMu sync.Mutex
	winPointers   = map[*winWindow]*winPointerState{}
)

func (winApp) touchInput() error { return nil }

func pointerState(ww *winWindow) *winPointerState {
	winPointersMu.Lock()
	defer winPointersMu.Unlock()
	s := winPointers[ww]
	if s == nil {
		s = &winPointerState{touches: map[uint32][2]float64{}}
		winPointers[ww] = s
	}
	return s
}

// pointerInput handles the touch, pen and pinch messages, before the
// window's other messages; ok is false for those it leaves alone.
func (ww *winWindow) pointerInput(msg uint32, wp, lp uintptr) (r uintptr, ok bool) {
	switch msg {
	case win32.WM_DESTROY:
		winPointersMu.Lock()
		delete(winPointers, ww)
		winPointersMu.Unlock()
		return 0, false
	case win32.WM_TIMER:
		if wp == pinchTimer {
			ww.endPinch()
			return 0, true
		}
		return 0, false
	case win32.WM_MOUSEWHEEL:
		return 0, ww.wheelPinch(wp, lp)
	case wmPointerUpdate, wmPointerDown, wmPointerUp, wmPointerEnter, wmPointerLeave, wmPointerCaptureChanged:
	default:
		return 0, false
	}
	if procGetPointerType.Find() != nil {
		return 0, false // before Windows 8
	}
	id := uint32(win32.LOWORD(wp))
	var typ uint32
	if r, _, _ := procGetPointerType.Call(uintptr(id), uintptr(unsafe.Pointer(&typ))); r == 0 {
		return 0, false
	}
	switch typ {
	case ptTouch:
		var buf [penInfoLen]byte
		if r, _, _ := procGetPointerInfo.Call(uintptr(id), uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
			return 0, false
		}
		ww.touchMessage(msg, id, decodePointerInfo(buf[:]))
		return 0, true
	case ptPen:
		var buf [penInfoLen]byte
		if r, _, _ := procGetPointerPenInfo.Call(uintptr(id), uintptr(unsafe.Pointer(&buf[0]))); r == 0 {
			return 0, false
		}
		ww.penMessage(msg, decodePenInfo(buf[:]))
		return 0, true
	}
	return 0, false
}

// clientPos converts screen pixels to logical content coordinates.
func (ww *winWindow) clientPos(x, y int32) (float64, float64) {
	p := win32.ScreenToClient(ww.hwnd, win32.Point{X: x, Y: y})
	return ww.pos(p.X, p.Y)
}

func (ww *winWindow) touchMessage(msg uint32, id uint32, pi pointerInfo) {
	s := pointerState(ww)
	b, w := ww.b, ww.w
	x, y := ww.clientPos(pi.x, pi.y)
	_, known := s.touches[id]
	switch {
	case msg == wmPointerDown && !known:
		s.touches[id] = [2]float64{x, y}
		b.app.pushTouch(TouchEvent{w, TouchDown, int(id), x, y, b.mods()})
	case msg == wmPointerUpdate && known && pi.flags&pointerFlagInContact != 0:
		if p := s.touches[id]; p != [2]float64{x, y} {
			s.touches[id] = [2]float64{x, y}
			b.app.pushTouch(TouchEvent{w, TouchMove, int(id), x, y, b.mods()})
		}
	case (msg == wmPointerUp || msg == wmPointerCaptureChanged || msg == wmPointerLeave) && known:
		kind := TouchUp
		if msg != wmPointerUp || pi.flags&pointerFlagCanceled != 0 {
			kind = TouchCancel
		}
		p := s.touches[id]
		if msg == wmPointerUp {
			p = [2]float64{x, y}
		}
		delete(s.touches, id)
		b.app.pushTouch(TouchEvent{w, kind, int(id), p[0], p[1], b.mods()})
	}
}

func (ww *winWindow) penMessage(msg uint32, pi penInfo) {
	s := pointerState(ww)
	b, w := ww.b, ww.w
	x, y := ww.clientPos(pi.x, pi.y)
	e := PenEvent{Window: w, X: x, Y: y, TiltX: pi.tiltX, TiltY: pi.tiltY,
		Eraser: pi.eraser, BarrelButton: pi.barrel, Mods: b.mods()}
	contact := pi.flags&pointerFlagInContact != 0
	if contact {
		e.Pressure = pi.pressure
		if e.Pressure < 0 {
			e.Pressure = 1
		}
	}
	push := func(k PenKind) { e.Kind = k; b.app.pushPen(e) }
	if !s.penIn && msg != wmPointerLeave && msg != wmPointerCaptureChanged {
		s.penIn = true
		push(PenEnter)
	}
	switch msg {
	case wmPointerDown:
		if !s.penDown {
			s.penDown = true
			push(PenDown)
		}
	case wmPointerUp:
		if s.penDown {
			s.penDown = false
			push(PenUp)
		}
	case wmPointerUpdate:
		push(PenMove)
	case wmPointerLeave, wmPointerCaptureChanged:
		if s.penIn {
			if s.penDown {
				s.penDown = false
				push(PenUp)
			}
			s.penIn = false
			push(PenLeave)
		}
	}
}

// wheelPinch reports a Control wheel message that is not whole notches
// as a pinch, and reports whether it did.
func (ww *winWindow) wheelPinch(wp, lp uintptr) bool {
	s := pointerState(ww)
	d := int(win32.WheelDelta(wp))
	if wp&win32.MK_CONTROL == 0 || (!s.pinching && (d%win32.WHEEL_DELTA == 0 || !wheelFromTouchpad())) {
		ww.endPinch()
		return false
	}
	b, w := ww.b, ww.w
	p := win32.ScreenToClient(ww.hwnd, win32.Point{X: win32.XLParam(lp), Y: win32.YLParam(lp)})
	x, y := ww.pos(p.X, p.Y)
	mods := b.mods() &^ ModCtrl // Windows holds Control down for the pinch itself
	if !s.pinching {
		s.pinching, s.pinch, s.px, s.py = true, 1, x, y
		b.app.push(GestureEvent{Window: w, Kind: GesturePinchBegin, X: x, Y: y, Scale: 1, Mods: mods})
	}
	s.pinch *= wheelScale(d)
	dx, dy := x-s.px, y-s.py
	s.px, s.py = x, y
	b.app.push(GestureEvent{Window: w, Kind: GesturePinchUpdate, X: x, Y: y, Scale: s.pinch, DX: dx, DY: dy, Mods: mods})
	_ = win32.SetTimer(ww.hwnd, pinchTimer, winPinchIdle)
	return true
}

// wheelFromTouchpad reports whether the message being handled may come
// from a touchpad: false when Windows says it came from a mouse or
// anything else that is not a touchpad, true when it cannot tell.
func wheelFromTouchpad() bool {
	if procGetCurrentInputMessageSource.Find() != nil {
		return sourceMayBeTouchpad(false, false, 0) // before Windows 8
	}
	var src struct{ deviceType, originID uint32 } // INPUT_MESSAGE_SOURCE
	r, _, _ := procGetCurrentInputMessageSource.Call(uintptr(unsafe.Pointer(&src)))
	return sourceMayBeTouchpad(true, r != 0, src.deviceType)
}

// sourceMayBeTouchpad is wheelFromTouchpad's decision: found is whether
// GetCurrentInputMessageSource exists, ok whether it succeeded, and
// deviceType what it reported. Only a touchpad, or a source Windows
// cannot name, may be a pinch.
func sourceMayBeTouchpad(found, ok bool, deviceType uint32) bool {
	if !found || !ok {
		return true
	}
	return deviceType == imdtUnavailable || deviceType == imdtTouchpad
}

// wheelScale is the zoom for a wheel delta in 120ths of a notch: five
// notches up (600) double the size.
func wheelScale(d int) float64 { return math.Exp2(float64(d) / 600) }

// endPinch ends a wheel pinch, if one is going on.
func (ww *winWindow) endPinch() {
	s := pointerState(ww)
	if !s.pinching {
		return
	}
	s.pinching = false
	_ = win32.KillTimer(ww.hwnd, pinchTimer)
	ww.b.app.push(GestureEvent{Window: ww.w, Kind: GesturePinchEnd, X: s.px, Y: s.py, Scale: s.pinch,
		Mods: ww.b.mods() &^ ModCtrl})
}
