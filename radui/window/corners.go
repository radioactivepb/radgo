package window

// Round window corners (#701). The desktop rounds the windows that it draws
// the frame of. Where the app or this package draws it, or nobody does, this
// follows what the desktop's own windows look like, unless the app wants
// something else.

// Corners says what the corners of a window look like (Options.Corners,
// Window.SetCorners).
//
// Experimental: new in 1.3.
type Corners uint8

const (
	// CornersAuto is what the desktop does with its own windows, and the
	// default: round on macOS, on Windows 11, and on Wayland under KDE
	// Plasma with its Breeze window decoration and under GNOME; square
	// elsewhere. An undecorated window that is translucent has the shape
	// that the app draws, so its corners are left alone on Wayland and
	// Windows.
	CornersAuto Corners = iota
	// CornersSquare is square corners.
	CornersSquare
	// CornersRound is round corners also where the desktop has square ones.
	// Where it has round ones, theirs is the radius.
	CornersRound
)

// cornersBackend is implemented by backends that can give a window other
// corners. cornersChanged is called when Window.corners has changed, and at
// each SetCorners. It reports whether the desktop can do what is asked for.
type cornersBackend interface {
	cornersChanged() bool
}

// SetCorners changes the window's corners while it is open; Options.Corners
// opens it with them.
//
// Round corners are cut out of what the app draws, its title bar included, so
// keep what must be seen a few units away from them. A maximized, fullscreen
// or tiled window has square ones for as long as it is that.
//
// It reports whether the system can do it. On Wayland it can, but a title bar
// that the desktop draws comes with the desktop's corners, whatever is asked
// for here. Windows can from Windows 11 on, macOS has only round corners, and
// X11 only what the window manager does: there only CornersAuto is true. It
// does nothing and returns false for a popup, a layer surface and a closed
// window.
//
// Experimental: new in 1.3.
func (w *Window) SetCorners(c Corners) bool {
	if w.closed || w.parent != nil || w.layer != nil || c > CornersRound {
		return false
	}
	w.corners = c
	if b, ok := w.be.(cornersBackend); ok {
		return b.cornersChanged()
	}
	return c == CornersAuto
}

// Corners returns what Options.Corners or the last SetCorners asked for.
//
// Experimental: new in 1.3.
func (w *Window) Corners() Corners { return w.corners }
