package window

import (
	"errors"
	"image"
	"image/draw"
	"math"
)

// Pointer lock and custom cursors (#279).
//
// Lock state lives in the backends, behind the optional pointerLocker
// interface, so a backend (or a test fake) without it simply cannot
// lock. Custom cursors are ordinary Cursor values from
// cursorCustomFirst on, so they pass through package widget's Cursorer
// and Host.SetCursor unchanged; their images are kept by the App and
// each backend turns one into a platform cursor the first time it is
// shown, through App.customCursor.

// RelativeMotionEvent reports pointer motion while the window holds a
// pointer lock (Window.LockPointer). DX and DY are how far the pointer
// moved, in logical pixels; they keep coming when the hidden pointer
// would have hit the edge of the window or the screen.
type RelativeMotionEvent struct {
	// Window is the locked window, DX and DY the motion (logical
	// pixels, right and down positive) and Mods the modifiers held.
	Window *Window
	DX, DY float64
	Mods   Mods
}

// PointerLockEvent reports that a pointer lock took effect (Locked true)
// or ended (Locked false), whether the app ended it with UnlockPointer
// or the platform did, as when the window loses the keyboard focus.
type PointerLockEvent struct {
	// Window is the window the event concerns; Locked whether its
	// pointer is now locked.
	Window *Window
	Locked bool
}

// Target returns the window the event concerns.
func (e RelativeMotionEvent) Target() *Window { return e.Window }

// Target returns the window the event concerns.
func (e PointerLockEvent) Target() *Window { return e.Window }

// pointerLocker is implemented by window backends that can lock the
// pointer. lockPointer asks for the lock and reports whether the request
// could be made; the backend pushes PointerLockEvent{Locked: true} when
// it takes effect (perhaps later, on Wayland) and keeps the cursor
// hidden while it holds. unlockPointer ends the lock or the pending
// request, pushing PointerLockEvent{Locked: false} if it had taken
// effect. pointerLocked reports whether the lock holds now.
type pointerLocker interface {
	lockPointer() bool
	unlockPointer()
	pointerLocked() bool
}

// LockPointer asks to lock the pointer to the window: the cursor is
// hidden and stays where it is, and motion comes as RelativeMotionEvents
// instead of PointerEvents, without the edges of the window or screen
// stopping it. This is for endless drags: orbiting and panning a 3D or
// CAD view, dragging a value up or down without limit, mouse look.
// Buttons and the wheel are reported as usual, at the position where
// the lock began.
//
// A PointerLockEvent with Locked true says when the lock holds, which
// may be later: Wayland compositors lock only while the pointer is over
// the window and the window is focused. The lock ends with
// UnlockPointer, when the window loses the keyboard focus, is hidden or
// closes, or when the platform ends it; a PointerLockEvent with Locked
// false says so, and the app must call LockPointer again to lock anew.
// The cursor then shows again where it was hidden. The lock begins
// wherever the pointer is, which on X11 and Windows may be outside the
// window (it has the keyboard focus, not the pointer): buttons are then
// reported at that point outside the content, and the cursor shows
// there again afterwards. Apps lock on a press in the window, where
// this does not arise. Apps should end a
// drag lock on the button release and leave the user a way out, such as
// Escape.
//
// It returns false when the request could not be made: a closed,
// hidden or popup window, a window without the keyboard focus (X11,
// Windows and macOS), a Wayland compositor without
// pointer-constraints-unstable-v1 and relative-pointer-unstable-v1, or a
// popup grab (an open menu) on X11. Calling it while the lock holds or
// is pending returns true and changes nothing.
//
// Per platform: Wayland locks with zwp_locked_pointer_v1 (lifetime
// oneshot) and reports zwp_relative_pointer_v1's motion (accelerated, as
// the cursor would have moved); X11 grabs the pointer (XI2 when the
// server has it), hides the cursor and warps the pointer back to the
// middle of the window when it strays, reporting the motion of the
// pointer between warps; Windows registers for raw mouse input
// (WM_INPUT, unaccelerated counts, divided by the window's scale),
// clips the cursor to where it is and hides it, and skips devices that
// report absolute positions (pen tablets, remote desktop); macOS
// detaches the cursor from the mouse
// (CGAssociateMouseAndMouseCursorPosition) and reports NSEvent's
// deltaX and deltaY. On X11, motion that carries the pointer past the
// screen's edge before the app has warped it back is lost (a flick from
// a small window near the edge). Devices that report absolute positions, such as
// the virtual tablet of many virtual machines, give unusable motion on
// X11 and are not locked by most Wayland compositors.
//
// Experimental: new in 2.1; checked on Wayland against a fake
// compositor and headless sway 1.9 with a virtual pointer, and on X11
// against Xvfb with XTEST (no window manager); Windows, macOS, other
// compositors, window managers and real mice are untested.
func (w *Window) LockPointer() bool {
	if w.closed || w.parent != nil || w.hidden || w.be == nil {
		return false
	}
	pl, ok := w.be.(pointerLocker)
	return ok && pl.lockPointer()
}

// UnlockPointer ends the window's pointer lock, or a request for one
// that has not taken effect yet. A PointerLockEvent follows if the lock
// held. It does nothing when there is no lock.
//
// Experimental: as for LockPointer.
func (w *Window) UnlockPointer() {
	if w.closed || w.be == nil {
		return
	}
	if pl, ok := w.be.(pointerLocker); ok {
		pl.unlockPointer()
	}
}

// PointerLocked reports whether the window's pointer lock holds now
// (between the PointerLockEvents that say it began and ended).
//
// Experimental: as for LockPointer.
func (w *Window) PointerLocked() bool {
	if w.closed || w.be == nil {
		return false
	}
	pl, ok := w.be.(pointerLocker)
	return ok && pl.pointerLocked()
}

// Custom cursors take the Cursor values from cursorCustomFirst to
// cursorCustomLast. 255 is left out: package widget uses it to mean "no
// cursor set yet".
const (
	cursorCustomFirst Cursor = 128
	cursorCustomLast  Cursor = 254
	// maxCursorSide is the largest cursor image NewCursor takes, in
	// logical pixels on a side.
	maxCursorSide = 256
)

// cursorImage is a custom cursor's picture: logical pixels, hot spot in
// them.
type cursorImage struct {
	img *image.NRGBA
	hot image.Point
}

// cursorReleaser is implemented by backends that keep platform cursors
// made from custom images, to free one when the app releases it.
type cursorReleaser interface {
	releaseCursor(c Cursor)
}

var (
	errCursorSize  = errors.New("window: cursor image must be 1 to 256 pixels on a side")
	errCursorHot   = errors.New("window: cursor hot spot is outside the image")
	errCursorCount = errors.New("window: too many custom cursors")
)

// NewCursor makes a cursor from a picture, for Window.SetCursor and
// package widget's Cursorer: a brush outline sized to the brush, a
// colour picker's eyedropper, a tool's icon. One pixel of img is one
// logical pixel, so on a scaled screen the platform shows it larger,
// scaled up from img with nearest-neighbour sampling (pixel art stays
// sharp at whole scales; soft edges look blocky). hot is the hot spot,
// the pixel of img that points, relative to img.Bounds().Min.
//
// img must be 1 to 256 pixels on a side and hot inside it. An app can
// hold up to 127 custom cursors at a time; release the ones it no
// longer needs with ReleaseCursor (an app that makes one per brush size
// releases the previous one). NewCursor also fails with the app's
// error (App.Err), ErrUnsupported where there is no backend, or after
// Close.
//
// Per platform: Wayland shows it on a cursor surface (wl_pointer
// set_cursor, at the next whole scale); X11 makes an ARGB cursor with
// RENDER (without RENDER it shows CursorDefault); Windows makes a cursor with
// CreateIconIndirect at the window's scale; macOS makes an NSCursor
// whose NSImage is img's size in points.
//
// Experimental: new in 2.1; checked on Wayland against a fake
// compositor and headless sway (no protocol error; nothing looked at
// the pixels) and on X11 against Xvfb; Windows and macOS are untested.
func (a *App) NewCursor(img image.Image, hot image.Point) (Cursor, error) {
	if a.err != nil {
		return 0, a.err
	}
	if a.be == nil {
		return 0, ErrUnsupported
	}
	if a.closed {
		return 0, errAppClosed
	}
	if img == nil {
		return 0, errCursorSize
	}
	r := img.Bounds()
	if r.Dx() < 1 || r.Dy() < 1 || r.Dx() > maxCursorSide || r.Dy() > maxCursorSide {
		return 0, errCursorSize
	}
	if hot.X < 0 || hot.Y < 0 || hot.X >= r.Dx() || hot.Y >= r.Dy() {
		return 0, errCursorHot
	}
	cp := image.NewNRGBA(image.Rect(0, 0, r.Dx(), r.Dy()))
	draw.Draw(cp, cp.Rect, img, r.Min, draw.Src)
	a.cmu.Lock()
	defer a.cmu.Unlock()
	// Values are handed out round-robin from the last one, not lowest
	// first, so a cursor made right after another was released gets a
	// new value: holders that cache the cursor they last set (package
	// widget's Root) would otherwise take the new cursor for the old
	// one and not set it.
	const n = int(cursorCustomLast-cursorCustomFirst) + 1
	start := int(max(a.nextCursor, cursorCustomFirst) - cursorCustomFirst)
	for i := range n {
		c := cursorCustomFirst + Cursor((start+i)%n)
		if _, used := a.cursors[c]; used {
			continue
		}
		if a.cursors == nil {
			a.cursors = map[Cursor]*cursorImage{}
		}
		a.cursors[c] = &cursorImage{cp, hot}
		a.nextCursor = c + 1
		if a.nextCursor > cursorCustomLast {
			a.nextCursor = cursorCustomFirst
		}
		return c, nil
	}
	return 0, errCursorCount
}

// ReleaseCursor frees a cursor made by NewCursor. Windows showing it go
// back to CursorDefault, and its value may be handed out again by a
// later NewCursor (after the other free values have been), so drop
// every copy of it. Standard cursors and
// values NewCursor did not return are ignored.
//
// Experimental: as for NewCursor.
func (a *App) ReleaseCursor(c Cursor) {
	if _, ok := a.customCursor(c); !ok {
		return
	}
	for _, w := range a.windows {
		if w.cursor == c {
			w.SetCursor(CursorDefault)
		}
	}
	a.cmu.Lock()
	delete(a.cursors, c)
	a.cmu.Unlock()
	if cr, ok := a.be.(cursorReleaser); ok && !a.closed {
		cr.releaseCursor(c)
	}
}

// customCursor returns the picture of custom cursor c; ok is false for
// a standard cursor or one released. Backends may call it from any
// thread; the picture is never changed once made.
func (a *App) customCursor(c Cursor) (ci *cursorImage, ok bool) {
	a.cmu.Lock()
	defer a.cmu.Unlock()
	ci, ok = a.cursors[c]
	return ci, ok
}

// isCustom reports whether c is in the custom cursors' range.
func (c Cursor) isCustom() bool { return c >= cursorCustomFirst && c <= cursorCustomLast }

// scaledCursor returns ci's image and hot spot at scale s, scaled with
// nearest-neighbour sampling (unscaled for s <= 1 or close to 1).
func scaledCursor(ci *cursorImage, s float64) (*image.NRGBA, image.Point) {
	if s <= 1.01 || math.IsNaN(s) || math.IsInf(s, 0) {
		return ci.img, ci.hot
	}
	s = min(s, 8)
	sw, sh := ci.img.Rect.Dx(), ci.img.Rect.Dy()
	dw, dh := max(1, int(float64(sw)*s+0.5)), max(1, int(float64(sh)*s+0.5))
	out := image.NewNRGBA(image.Rect(0, 0, dw, dh))
	for y := 0; y < dh; y++ {
		sy := min(sh-1, int(float64(y)*float64(sh)/float64(dh)))
		for x := 0; x < dw; x++ {
			sx := min(sw-1, int(float64(x)*float64(sw)/float64(dw)))
			copy(out.Pix[y*out.Stride+4*x:y*out.Stride+4*x+4], ci.img.Pix[sy*ci.img.Stride+4*sx:])
		}
	}
	hot := image.Pt(min(dw-1, int(float64(ci.hot.X)*s)), min(dh-1, int(float64(ci.hot.Y)*s)))
	return out, hot
}
