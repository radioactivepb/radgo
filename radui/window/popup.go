package window

import (
	"errors"

	"git.radon.win/radon/radgo/radui/gfx"
)

// PopupSide says where a popup goes next to its anchor, and so which
// way it flips when there is no room on the screen.
type PopupSide uint8

const (
	// PopupBelow puts the popup under the anchor with their left edges
	// lined up (dropdowns, menus from a menu bar, context menus at a
	// point). It flips above when the screen ends.
	PopupBelow PopupSide = iota
	// PopupAbove puts it over the anchor, left edges lined up.
	PopupAbove
	// PopupRight puts it right of the anchor with their top edges lined
	// up (submenus). It flips to the left.
	PopupRight
	// PopupLeft puts it left of the anchor, top edges lined up.
	PopupLeft
	// PopupBelowAlignRight puts it under the anchor with their right
	// edges lined up: PopupBelow for a right-to-left layout, such as a
	// menu bar's menu in an Arabic or Hebrew window. It flips above.
	PopupBelowAlignRight
	// PopupAboveAlignRight puts it over the anchor, right edges lined
	// up. It flips below.
	PopupAboveAlignRight
)

// Mirror returns the side a popup takes in a right-to-left layout:
// Right and Left swap, and Below and Above line up right edges instead
// of left ones (and back).
func (s PopupSide) Mirror() PopupSide {
	switch s {
	case PopupBelow:
		return PopupBelowAlignRight
	case PopupAbove:
		return PopupAboveAlignRight
	case PopupRight:
		return PopupLeft
	case PopupLeft:
		return PopupRight
	case PopupBelowAlignRight:
		return PopupBelow
	case PopupAboveAlignRight:
		return PopupAbove
	}
	return s
}

// vertical reports whether the popup opens below or above its anchor.
func (s PopupSide) vertical() bool {
	return s == PopupBelow || s == PopupAbove || s == PopupBelowAlignRight || s == PopupAboveAlignRight
}

// below reports whether the popup opens below its anchor.
func (s PopupSide) below() bool { return s == PopupBelow || s == PopupBelowAlignRight }

// alignRight reports whether the popup lines up with the anchor's right
// edge (or, for PopupLeft, attaches to its left edge from the right).
func (s PopupSide) alignRight() bool { return s == PopupBelowAlignRight || s == PopupAboveAlignRight }

// PopupOptions place a popup window. All coordinates are logical units
// in the content area of the popup's top-level window, also for popups
// of popups.
type PopupOptions struct {
	// Anchor is the rectangle the popup attaches to, such as the button
	// that opened it. It may be empty (a point) and is clipped to the
	// parent.
	Anchor gfx.Rect
	Side   PopupSide
	// Width and Height are the popup's size, without Margin. Both
	// default to 1.
	Width, Height int
	// Margin is a transparent border around the popup for its shadow.
	// The desktop places and constrains only the inner rectangle, but
	// the framebuffer, Size and Position include the margin.
	Margin int
	// Grab makes the popup take the pointer and keyboard (menus): a
	// click outside the app's windows then dismisses it with a
	// CloseEvent. It needs a recent button press or key press.
	//
	// GNOME ends an app whose menu it closes under a popup without Grab.
	// There such a popup gets a grab too (the menu keeps the keyboard), so
	// a click outside the app closes both, and it goes when another popup
	// is opened over the same menu (#577).
	Grab bool
	// Passive popups (tooltips) let pointer input fall through to
	// what is below them.
	Passive bool
}

// ErrNoPopups is returned by NewPopup where the platform has no popup
// windows.
var ErrNoPopups = errors.New("window: popups not supported")

// NewPopup opens a popup window over w: a borderless surface that may
// extend past w's edges, such as a menu or a tooltip. The desktop picks
// the final place, moving or flipping it to stay on screen; a MoveEvent
// reports it, and ResizeEvent the size. A CloseEvent means the desktop
// dismissed it. Popups close with their parent, and must be closed
// topmost first.
//
// On Wayland a popup over a window that has shown no frame yet (a new one,
// or one just shown again) comes up after that frame. Until then its
// FramePending is true, Position is a guess, and frames drawn for it are
// dropped; a ResizeEvent then asks for the first one.
//
// Sizes in o are logical units. NewPopup returns ErrNoPopups where the
// platform has no popups, an error if w is closed or hidden (Hide), the app's
// error if it has one, or the backend's. Call it on the goroutine that called NewApp.
func (w *Window) NewPopup(o PopupOptions) (*Window, error) {
	if w.closed {
		return nil, errors.New("window: parent is closed")
	}
	a := w.app
	if a.err != nil {
		return nil, a.err
	}
	if w.Toplevel().hidden {
		// Wayland ends the connection over a popup of a hidden window.
		return nil, errors.New("window: parent is hidden")
	}
	o.Width, o.Height, o.Margin = max(o.Width, 1), max(o.Height, 1), max(o.Margin, 0)
	p := &Window{
		app: a, parent: w, margin: o.Margin, scale: w.scale,
		width: o.Width + 2*o.Margin, height: o.Height + 2*o.Margin,
		noTouchEmu: w.noTouchEmu, renderer: w.renderer, translucent: true,
	}
	pb, err := a.be.newPopup(p, w, o)
	if err != nil {
		return nil, err
	}
	p.be = pb
	w.children = append(w.children, p)
	a.windows = append(a.windows, p)
	return p, nil
}

// Parent returns the window a popup belongs to, or nil for a top-level
// window.
func (w *Window) Parent() *Window { return w.parent }

// Toplevel returns the top-level window above a popup, or w itself.
func (w *Window) Toplevel() *Window {
	for w.parent != nil {
		w = w.parent
	}
	return w
}

// Position returns the top left of a popup, margin included, in the
// content coordinates of its top-level window. It is 0, 0 for a
// top-level window; ScreenPosition is a top-level window's place on the
// desktop.
func (w *Window) Position() (x, y int) { return w.x, w.y }

// Margin returns a popup's shadow margin.
func (w *Window) Margin() int { return w.margin }

// Reposition places a popup again against a new anchor, with a new size
// (without the margin). MoveEvent and ResizeEvent report the result.
// Where the desktop can't move popups (xdg-shell before version 3) it
// does nothing and returns false; close and reopen the popup instead.
func (w *Window) Reposition(anchor gfx.Rect, side PopupSide, width, height int) bool {
	if w.closed || w.parent == nil {
		return false
	}
	return w.be.reposition(PopupOptions{Anchor: anchor, Side: side, Width: max(width, 1), Height: max(height, 1), Margin: w.margin})
}

// setPosition records where the desktop put a popup.
func (w *Window) setPosition(x, y int) {
	if x != w.x || y != w.y {
		w.x, w.y = x, y
		w.app.push(MoveEvent{w, x, y})
	}
}

// MoveEvent reports where a popup was placed: its top left, margin
// included, in its top-level window's content coordinates.
type MoveEvent struct {
	// Window is the popup; X and Y are in logical pixels.
	Window *Window
	X, Y   int
}

// Target returns the window the event is for (Event).
func (e MoveEvent) Target() *Window { return e.Window }

// PlacePopup does what a Wayland compositor does with a positioner, for
// platforms that place popups themselves and for popups drawn inside a
// window: it puts a w×h rectangle next to anchor on side, flips it to
// the other side if it does not fit but would there, then slides it
// into screen. All values are in the same coordinates
// (y down); the result is the rectangle's top left.
func PlacePopup(anchor gfx.Rect, side PopupSide, w, h float64, screen gfx.Rect) (x, y float64) {
	sx0, sy0, sx1, sy1 := screen.X, screen.Y, screen.X+screen.W, screen.Y+screen.H
	switch side {
	case PopupBelow, PopupAbove, PopupBelowAlignRight, PopupAboveAlignRight:
		x = anchor.X
		if side.alignRight() {
			x = anchor.X + anchor.W - w
		}
		below, above := anchor.Y+anchor.H, anchor.Y-h
		y = below
		if !side.below() {
			y = above
		}
		if y < sy0 || y+h > sy1 { // flip if the other side fits
			if alt := below + above - y; alt >= sy0 && alt+h <= sy1 {
				y = alt
			}
		}
	case PopupRight, PopupLeft:
		y = anchor.Y
		right, left := anchor.X+anchor.W, anchor.X-w
		x = right
		if side == PopupLeft {
			x = left
		}
		if x < sx0 || x+w > sx1 {
			if alt := right + left - x; alt >= sx0 && alt+w <= sx1 {
				x = alt
			}
		}
	}
	// Slide: keep the far edge on screen, then the near one.
	x = max(min(x, sx1-w), sx0)
	y = max(min(y, sy1-h), sy0)
	return x, y
}
