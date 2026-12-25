//go:build linux

package window

import "git.radon.win/radon/radgo/internal/x11"

// Pointer lock and custom cursors on X11 (#279).
//
// The lock is an active pointer grab on the window (an XI2 grab of the
// master pointer when the server has XI2, as popups grab, else a core
// grab) with the window's cursor hidden. The pointer itself still moves,
// so the backend warps it back to the middle of the window whenever it
// strays more than a quarter of the window from there, and reports the
// motion between events. Events the server made before a warp carry an
// older sequence number than the WarpPointer request (an event carries
// the number of the last request the server had processed), so the
// motion of each event is measured from the previous event's position,
// or from the warp target for the first event made after the warp. No
// motion is lost or counted twice, whatever the timing. When the lock
// ends the pointer is warped back to where it began.
//
// XInput2 raw motion (XI_RawMotion) was not used: it reports device
// units, absolute positions for tablets and the virtual pointers of
// virtual machines and of XTEST, and needs a root-window selection that
// sees every client's input; the warp measures the motion the user saw
// the cursor make, as Wayland's relative pointer and macOS do.
//
// Custom cursors are RENDER ARGB cursors made at the backend's scale;
// without RENDER they show as CursorDefault.

type x11LockState struct {
	ww       *x11Window
	dev      uint16 // the XI2 master grabbed; unused with a core grab
	home     [2]int // where the lock began, window pixels
	last     [2]int // the pointer at the latest motion event
	warpSeq  uint64 // the latest WarpPointer request
	warpTo   [2]int // where it put the pointer (the middle then; a resize may move the middle since)
	warping  bool   // no event made after it has come yet
	seq      uint64 // sequence number of the event being dispatched
	render   *x11.Render
	noRender bool // NewRender failed: don't ask again
	custom   map[Cursor]x11CustomCursor
}

type x11CustomCursor struct {
	id    uint32
	scale float64
}

func (ww *x11Window) lockPointer() bool {
	b := ww.b
	if ww.pop != nil || ww.withdrawn || b.grabber != nil || b.kbFocus != ww {
		return false
	}
	if b.plock.ww == ww {
		return true
	}
	if b.plock.ww != nil {
		b.plock.ww.unlockPointer()
	}
	x, y, same, err := b.c.QueryPointerIn(ww.id)
	if err != nil || !same {
		return false
	}
	var dev uint16
	if b.xi != nil {
		dev = b.xiPtr
		if b.xiPress != 0 {
			dev = b.xiPress
		}
		st, err := b.xi.GrabDevice(ww.id, dev, x11.XIMask(x11.XIButtonPress, x11.XIButtonRelease, x11.XIMotion))
		if err != nil || st != x11.GrabSuccess {
			return false
		}
	} else {
		const mask = x11.ButtonPressMask | x11.ButtonReleaseMask | x11.PointerMotionMask
		st, err := b.c.GrabPointer(ww.id, mask)
		if err != nil || st != x11.GrabSuccess {
			return false
		}
	}
	b.heldGrab = nil          // the lock's grab took its place
	b.dnd.pressGrabbed = true // a held button's implicit grab is over
	home := [2]int{int(x), int(y)}
	b.plock.ww, b.plock.dev, b.plock.home, b.plock.last = ww, dev, home, home
	b.applyCursor(ww)
	b.lockWarp(ww)
	b.app.push(PointerLockEvent{ww.w, true})
	return true
}

func (ww *x11Window) unlockPointer() {
	b := ww.b
	if b.plock.ww != ww {
		return
	}
	b.dropLock(ww)
	b.c.WarpPointer(ww.id, int16(b.plock.home[0]), int16(b.plock.home[1]))
	b.applyCursor(ww)
	b.c.Flush()
	b.app.push(PointerLockEvent{ww.w, false})
}

func (ww *x11Window) pointerLocked() bool { return ww.b.plock.ww == ww }

// dropLock releases ww's lock grab, with no event and no warp.
func (b *x11Backend) dropLock(ww *x11Window) {
	if b.plock.ww != ww {
		return
	}
	b.plock.ww, b.plock.warping = nil, false
	if b.xi != nil {
		b.xi.UngrabDevice(b.plock.dev)
	} else {
		b.c.UngrabPointer()
	}
}

// lockCenter is the middle of the locked window, in its pixels.
func lockCenter(ww *x11Window) [2]int { return [2]int{ww.pxW / 2, ww.pxH / 2} }

func (b *x11Backend) lockWarp(ww *x11Window) {
	c := lockCenter(ww)
	seq, err := b.c.WarpPointer(ww.id, int16(c[0]), int16(c[1]))
	if err == nil {
		b.plock.warpSeq, b.plock.warpTo, b.plock.warping = seq, c, true
		b.c.Flush()
	}
}

// lockMotion turns a motion event into a RelativeMotionEvent while a
// window is locked, and reports whether it took the event.
func (b *x11Backend) lockMotion(ww *x11Window, ie x11.InputEvent) bool {
	l := &b.plock
	if l.ww == nil {
		return false
	}
	if l.ww != ww {
		return true
	}
	ref := l.last
	if l.warping && l.seq >= l.warpSeq {
		ref, l.warping = l.warpTo, false
	}
	p := [2]int{int(ie.X), int(ie.Y)}
	l.last = p
	if dx, dy := p[0]-ref[0], p[1]-ref[1]; dx != 0 || dy != 0 {
		s := ww.w.scale
		b.app.push(RelativeMotionEvent{ww.w, float64(dx) / s, float64(dy) / s, b.keys.mods(ie.State)})
	}
	c := lockCenter(ww)
	if !l.warping && (abs(p[0]-c[0]) > ww.pxW/4 || abs(p[1]-c[1]) > ww.pxH/4) {
		b.lockWarp(ww)
	}
	return true
}

// lockPos is where buttons and the wheel are reported while ww is
// locked: where the lock began.
func (b *x11Backend) lockPos(ww *x11Window) (x, y int, ok bool) {
	if b.plock.ww != ww {
		return 0, 0, false
	}
	return b.plock.home[0], b.plock.home[1], true
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// customCursor returns the X cursor for custom cursor c at the backend's
// scale, making it the first time; 0 when it can't.
func (b *x11Backend) customCursor(c Cursor) uint32 {
	ci, ok := b.app.customCursor(c)
	if !ok {
		return 0
	}
	if cc, ok := b.plock.custom[c]; ok && cc.scale == b.scale {
		return cc.id
	}
	if b.plock.render == nil && !b.plock.noRender {
		rd, err := b.c.NewRender()
		if err != nil {
			b.plock.noRender = true
			return 0
		}
		b.plock.render = rd
	}
	if b.plock.render == nil {
		return 0
	}
	img, hot := scaledCursor(ci, b.scale)
	w, h := img.Rect.Dx(), img.Rect.Dy()
	pix := make([]byte, 4*w*h)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			s := img.Pix[y*img.Stride+4*x:]
			a := uint32(s[3])
			d := pix[4*(y*w+x):]
			d[0], d[1], d[2], d[3] = byte(uint32(s[2])*a/255), byte(uint32(s[1])*a/255), byte(uint32(s[0])*a/255), s[3]
		}
	}
	id, err := b.c.NewID()
	if err != nil {
		return 0
	}
	if b.plock.render.CreateARGBCursor(id, w, h, pix, hot.X, hot.Y) != nil {
		return 0
	}
	if old, ok := b.plock.custom[c]; ok {
		b.c.FreeCursor(old.id) // made at another scale; windows showing it get the new one
	}
	if b.plock.custom == nil {
		b.plock.custom = map[Cursor]x11CustomCursor{}
	}
	b.plock.custom[c] = x11CustomCursor{id, b.scale}
	return id
}

func (b *x11Backend) releaseCursor(c Cursor) {
	if cc, ok := b.plock.custom[c]; ok {
		b.c.FreeCursor(cc.id)
		delete(b.plock.custom, c)
	}
}

func (b *x11Backend) closePointerLock() {
	for _, cc := range b.plock.custom {
		b.c.FreeCursor(cc.id)
	}
	b.plock.custom = nil
}

var (
	_ pointerLocker  = (*x11Window)(nil)
	_ cursorReleaser = (*x11Backend)(nil)
)
