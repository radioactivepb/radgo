//go:build darwin

package window

import (
	"bytes"
	"image/png"
	"unsafe"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Pointer lock and custom cursors on macOS (#279). Untested on a real
// Mac.
//
// The lock detaches the cursor from the mouse with
// CGAssociateMouseAndMouseCursorPosition(false), so the cursor stays put
// while the mouse keeps sending moves whose deltaX and deltaY (points,
// y down) are reported, and hides it with [NSCursor hide]. It ends when
// the window stops being the key window.
//
// Custom cursors are NSCursors made from a PNG of the image at the
// window's backing scale, sized in points to the image's logical size.

type cocoaLock struct {
	win    *cocoaWindow // the locked window
	custom map[cocoaCursorKey]darwin.ID
}

type cocoaCursorKey struct {
	c     Cursor
	scale float64
}

func cgAssociateMouse(on bool) {
	v := uintptr(0)
	if on {
		v = 1
	}
	ffi.Call(darwin.Func("CGAssociateMouseAndMouseCursorPosition"), v)
}

func (cw *cocoaWindow) lockPointer() bool {
	defer darwin.PoolPop(darwin.PoolPush())
	b := cw.b
	if cw.parent != nil || b.kbFocus != cw {
		return false
	}
	if b.plock.win == cw {
		return true
	}
	if o := b.plock.win; o != nil {
		o.unlockPointer()
	}
	b.plock.win = cw
	cgAssociateMouse(false)
	b.showCursor(false)
	b.app.push(PointerLockEvent{cw.w, true})
	return true
}

func (cw *cocoaWindow) unlockPointer() {
	defer darwin.PoolPop(darwin.PoolPush())
	if cw.b.plock.win != cw {
		return
	}
	cw.dropLock()
	if cw.inContent {
		cw.applyCursor()
	}
	cw.b.app.push(PointerLockEvent{cw.w, false})
}

// dropLock ends the lock with no event.
func (cw *cocoaWindow) dropLock() {
	b := cw.b
	if b.plock.win != cw {
		return
	}
	b.plock.win = nil
	cgAssociateMouse(true)
	b.showCursor(true)
}

func (cw *cocoaWindow) pointerLocked() bool { return cw.b.plock.win == cw }

// lockMotion reports a mouse move or drag as relative motion while a
// window is locked, and reports whether it took the event.
func (b *cocoaBackend) lockMotion(ev darwin.ID, typ uint64) bool {
	cw := b.plock.win
	if cw == nil {
		return false
	}
	if typ == evMouseEntered {
		return true // no deltas on crossing events (deltaX would raise)
	}
	dx, dy := ev.SendFloat("deltaX"), ev.SendFloat("deltaY")
	if dx != 0 || dy != 0 {
		b.app.push(RelativeMotionEvent{cw.w, dx, dy, b.mods})
	}
	return true
}

// customCursor returns the NSCursor for cw's custom cursor, making it the
// first time; 0 when it can't.
func (b *cocoaBackend) customCursor(cw *cocoaWindow) darwin.ID {
	ci, ok := b.app.customCursor(cw.cursor)
	if !ok {
		return 0
	}
	key := cocoaCursorKey{cw.cursor, cw.w.scale}
	if c, ok := b.plock.custom[key]; ok {
		return c
	}
	img, _ := scaledCursor(ci, cw.w.scale)
	var buf bytes.Buffer
	if png.Encode(&buf, img) != nil {
		return 0
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	bs := buf.Bytes()
	data := darwin.Class("NSData").Send("dataWithBytes:length:", unsafe.Pointer(&bs[0]), len(bs))
	nsimg := darwin.Class("NSImage").Send("alloc").Send("initWithData:", data)
	if nsimg == 0 {
		return 0
	}
	defer nsimg.Release()
	nsimg.Send("setSize:", darwin.Size{W: float64(ci.img.Rect.Dx()), H: float64(ci.img.Rect.Dy())})
	c := darwin.Class("NSCursor").Send("alloc").Send("initWithImage:hotSpot:", nsimg,
		darwin.Point{X: float64(ci.hot.X), Y: float64(ci.hot.Y)})
	if c == 0 {
		return 0
	}
	if b.plock.custom == nil {
		b.plock.custom = map[cocoaCursorKey]darwin.ID{}
	}
	b.plock.custom[key] = c
	return c
}

func (b *cocoaBackend) releaseCursor(c Cursor) {
	defer darwin.PoolPop(darwin.PoolPush())
	for k, id := range b.plock.custom {
		if k.c == c {
			id.Release()
			delete(b.plock.custom, k)
		}
	}
}

func (b *cocoaBackend) closePointerLock() {
	if cw := b.plock.win; cw != nil {
		cw.dropLock()
	}
	for k, id := range b.plock.custom {
		id.Release()
		delete(b.plock.custom, k)
	}
	b.releaseFileCursors()
}

var (
	_ pointerLocker  = (*cocoaWindow)(nil)
	_ cursorReleaser = (*cocoaBackend)(nil)
)
