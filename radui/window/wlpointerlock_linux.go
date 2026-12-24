//go:build linux

package window

import (
	"image"
	"math"

	"git.radon.win/radon/radgo/radui/platform/wayland"
)

// Pointer lock and custom cursors on Wayland (#279).
//
// The lock is a zwp_locked_pointer_v1 with lifetime oneshot: the
// compositor activates it when it sees fit (usually while the pointer is
// over the surface and the surface has the keyboard focus) and ends it
// for good when it deactivates, so a new lock needs a new LockPointer.
// While it is active the compositor sends no wl_pointer motion, and the
// motion comes from the seat's zwp_relative_pointer_v1, which the backend
// makes once per wl_pointer. Its dx and dy (accelerated, surface-local)
// are reported; they are logical pixels, as surface coordinates are.
//
// Custom cursors are wayland.ShmImages, one per Cursor value, made at
// the window's scale rounded up to a whole number (the buffer scale)
// and shown on a cursor surface of their own.

// wlLockState is the backend's share: the globals, the relative pointer
// and the custom cursors' images.
type wlLockState struct {
	relMgr      *wayland.RelativePointerManager
	constraints *wayland.PointerConstraints
	rel         *wayland.RelativePointer
	surf        *wayland.Surface // shows the custom cursors
	custom      map[Cursor]*wlCustomCursor
}

// wlCustomCursor is a custom cursor's image at one buffer scale.
type wlCustomCursor struct {
	img   *wayland.ShmImage
	scale int
	hot   image.Point
}

// wlWinLock is a window's lock: the lock object while it is requested
// or active, and whether it is active.
type wlWinLock struct {
	lp     *wayland.LockedPointer
	locked bool
}

// bindPointerLock binds the two globals pointer lock needs; without
// both, LockPointer returns false.
func (b *wlBackend) bindPointerLock(bind func(string, uint32, *wayland.Proxy, wayland.Object) bool) {
	rm, pc := &wayland.RelativePointerManager{}, &wayland.PointerConstraints{}
	if !bind("zwp_relative_pointer_manager_v1", 1, &rm.Proxy, rm) {
		return
	}
	if !bind("zwp_pointer_constraints_v1", 1, &pc.Proxy, pc) {
		rm.Destroy()
		return
	}
	b.plock.relMgr, b.plock.constraints = rm, pc
}

// pointerAdded makes the relative pointer for a new wl_pointer.
func (b *wlBackend) pointerAdded(p *wayland.Pointer) {
	if b.plock.relMgr == nil {
		return
	}
	rel, err := b.plock.relMgr.GetRelativePointer(p)
	if err != nil {
		return
	}
	b.plock.rel = rel
	rel.OnRelativeMotion = func(_ uint64, dx, dy, _, _ wayland.Fixed) {
		ww := b.ptrFocus
		if ww == nil || !ww.plock.locked {
			return
		}
		if x, y := dx.Float(), dy.Float(); x != 0 || y != 0 {
			b.app.push(RelativeMotionEvent{ww.w, x, y, b.mods})
		}
	}
}

// pointerRemoved ends every lock and drops the relative pointer, for a
// seat that lost its pointer.
func (b *wlBackend) pointerRemoved() {
	for _, ww := range b.windows {
		ww.unlockPointer()
	}
	if b.plock.rel != nil {
		b.plock.rel.Destroy()
		b.plock.rel = nil
	}
}

func (b *wlBackend) closePointerLock() {
	for _, ww := range b.windows {
		ww.dropLock()
	}
	for _, cc := range b.plock.custom {
		cc.img.Destroy()
	}
	b.plock.custom = nil
	if b.plock.surf != nil {
		b.plock.surf.Destroy()
	}
	if b.plock.rel != nil {
		b.plock.rel.Destroy()
	}
	if b.plock.constraints != nil {
		b.plock.constraints.Destroy()
	}
	if b.plock.relMgr != nil {
		b.plock.relMgr.Destroy()
	}
}

func (ww *wlWindow) lockPointer() bool {
	b := ww.b
	if b.plock.constraints == nil || b.plock.rel == nil || b.pointer == nil || ww.hidden || ww.parent != nil {
		return false
	}
	if ww.plock.lp != nil {
		return true // requested or active already
	}
	lp, err := b.plock.constraints.LockPointer(ww.surface, b.pointer, wayland.LifetimeOneshot)
	if err != nil {
		return false
	}
	ww.plock.lp = lp
	lp.OnLocked = func() {
		if ww.plock.lp != lp || ww.plock.locked {
			return
		}
		ww.plock.locked = true
		b.app.push(PointerLockEvent{ww.w, true})
		if b.ptrFocus == ww {
			b.applyCursor()
		}
	}
	lp.OnUnlocked = func() {
		if ww.plock.lp == lp {
			ww.unlockPointer() // oneshot: the lock is dead
		}
	}
	return true
}

func (ww *wlWindow) unlockPointer() {
	was := ww.plock.locked
	ww.dropLock()
	if was {
		ww.b.app.push(PointerLockEvent{ww.w, false})
		if ww.b.ptrFocus == ww {
			ww.b.applyCursor()
		}
	}
}

// dropLock destroys the lock object, with no event.
func (ww *wlWindow) dropLock() {
	if lp := ww.plock.lp; lp != nil {
		ww.plock = wlWinLock{}
		lp.Destroy()
	}
}

func (ww *wlWindow) pointerLocked() bool { return ww.plock.locked }

// customCursor shows custom cursor c over ww, and reports whether it
// could.
func (b *wlBackend) customCursor(ww *wlWindow, c Cursor) bool {
	ci, ok := b.app.customCursor(c)
	if !ok {
		return false
	}
	scale := max(1, int(math.Ceil(ww.w.scale)))
	if b.plock.surf == nil {
		s, err := b.comp.CreateSurface()
		if err != nil {
			return false
		}
		b.plock.surf = s
	}
	cc := b.plock.custom[c]
	var old *wayland.ShmImage // the image at another scale, freed once replaced
	if cc == nil || cc.scale != scale {
		img, hot := scaledCursor(ci, float64(scale))
		si, err := wayland.NewShmImage(b.shm, premultiplied(img))
		if err != nil {
			return false
		}
		if cc != nil {
			old = cc.img
		}
		cc = &wlCustomCursor{si, scale, hot}
		if b.plock.custom == nil {
			b.plock.custom = map[Cursor]*wlCustomCursor{}
		}
		b.plock.custom[c] = cc
	}
	err := b.pointer.SetCursorImage(b.enterSerial, b.plock.surf, cc.img, int32(cc.scale), cc.hot)
	if old != nil {
		old.Destroy()
	}
	return err == nil
}

func (b *wlBackend) releaseCursor(c Cursor) {
	if cc := b.plock.custom[c]; cc != nil {
		cc.img.Destroy()
		delete(b.plock.custom, c)
	}
}

var (
	_ pointerLocker  = (*wlWindow)(nil)
	_ cursorReleaser = (*wlBackend)(nil)
)
