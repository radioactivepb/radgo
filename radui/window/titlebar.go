package window

import "git.radon.win/radon/radgo/radui/gfx"

// Custom title bars (#282): Options.CustomTitleBar drops the system
// title bar, and the app tells the window which parts of its content
// act as one with SetTitleBarAreas. Backends ask titleBarPart when the
// user presses (Wayland, X11, macOS) or when the system hit-tests
// (Windows, WM_NCHITTEST), so nothing is sent to the platform when the
// areas change. Wayland also keeps track of whether the pointer is over
// the content or the title bar, so SetTitleBarAreas tells it
// (titleAreasWatcher).

// TitleBarPart says what a part of a custom title bar does.
type TitleBarPart uint8

// TitleBarPart values.
const (
	// TitleBarClient is the app's own control, such as a tab or a search
	// field inside the title bar: presses reach the app as usual. Use it
	// to cut controls out of a TitleBarDrag area.
	TitleBarClient TitleBarPart = iota
	// TitleBarDrag is empty title bar space: dragging it moves the
	// window, a double click maximizes or restores it, and a right
	// click opens the window menu where the platform has one. Presses
	// on it do not reach the app.
	TitleBarDrag
	// TitleBarMaximize is the app's own maximize button. It acts as
	// TitleBarClient (the app gets the click and calls SetMaximized),
	// and on Windows 11 resting the pointer on it shows Snap Layouts.
	TitleBarMaximize
)

// TitleBarArea is a rectangle of a custom title bar, in logical content
// coordinates, and what it does.
type TitleBarArea struct {
	Rect gfx.Rect
	Part TitleBarPart
}

// maxTitleBarAreas bounds SetTitleBarAreas, as every press looks at all
// of them.
const maxTitleBarAreas = 256

// SetTitleBarAreas says which parts of the content of a window opened
// with Options.CustomTitleBar act as its title bar. A point takes the
// part of the last area that holds it, so list the drag area first and
// the controls on it after; points in no area are TitleBarClient. Call
// it again when the layout changes (package widget's TitleBar does).
// While CustomTitleBar is false, because the desktop draws the title bar
// (Options.PreferSystemTitleBar) or the window has no decorations, the areas
// are kept and have no effect. It does nothing for other windows; areas
// past the 256th are ignored.
//
// The new areas hold from the next press, also when the pointer has not
// moved since. On Wayland, where the pointer over a TitleBarDrag area is
// not over the content, new areas that change which of the two a still
// pointer is on send the PointerEnter or PointerLeave at once.
func (w *Window) SetTitleBarAreas(areas ...TitleBarArea) {
	if !w.customOption || w.closed {
		return
	}
	w.titleMu.Lock()
	w.titleAreas = append(w.titleAreas[:0], areas[:min(len(areas), maxTitleBarAreas)]...)
	w.titleMu.Unlock()
	if tw, ok := w.be.(titleAreasWatcher); ok {
		tw.titleAreasChanged()
	}
}

// titleAreasWatcher is implemented by backends that remember what is
// under the pointer between its motions.
type titleAreasWatcher interface {
	titleAreasChanged()
}

// TitleBarAreas returns a copy of the areas SetTitleBarAreas last set.
func (w *Window) TitleBarAreas() []TitleBarArea {
	w.titleMu.Lock()
	defer w.titleMu.Unlock()
	return append([]TitleBarArea(nil), w.titleAreas...)
}

// CustomTitleBar reports whether the app draws the window's title bar: it was
// opened with Options.CustomTitleBar, and neither has the desktop a title bar
// for it that Options.PreferSystemTitleBar prefers, nor is it without
// decorations (SetDecorated). A TitleBarEvent reports a change.
func (w *Window) CustomTitleBar() bool { return w.customTitle }

// SystemButtons returns the part of a custom title bar that the
// platform's own window buttons cover, in logical content coordinates,
// so the app leaves it empty: macOS keeps its close, minimize and zoom
// buttons at the top left, or at the top right where the system lays the
// window out right to left, and the rectangle reaches from the window's
// edge on that side. It is empty elsewhere, where the app draws its own
// buttons, for other windows, and in fullscreen, where macOS hides its
// buttons; a StateEvent reports the change.
func (w *Window) SystemButtons() gfx.Rect {
	if !w.customTitle || w.closed || w.be == nil {
		return gfx.Rect{}
	}
	if sb, ok := w.be.(systemButtonser); ok {
		return sb.systemButtons()
	}
	return gfx.Rect{}
}

// systemButtonsRect is the area to leave empty for window buttons that
// span left to right in a title bar h tall, in a window width wide: from
// the window's nearer edge to 8 past them.
func systemButtonsRect(left, right, width, h float64) gfx.Rect {
	const past = 8
	if left+right > width { // on the right
		x := max(left-past, 0)
		return gfx.Rect{X: x, W: width - x, H: h}
	}
	return gfx.Rect{W: right + past, H: h}
}

// systemButtonser is implemented by backends whose custom title bars
// keep the platform's window buttons.
type systemButtonser interface {
	systemButtons() gfx.Rect
}

// titleBarPart returns the part of the custom title bar at content point
// (x, y), logical; TitleBarClient for windows without one.
func (w *Window) titleBarPart(x, y float64) TitleBarPart {
	// The Windows backend asks from its UI thread (WM_NCHITTEST) while
	// SetTitleBarAreas runs on the app's goroutine.
	w.titleMu.Lock()
	defer w.titleMu.Unlock()
	if !w.customTitle {
		return TitleBarClient
	}
	for i := len(w.titleAreas) - 1; i >= 0; i-- {
		a := w.titleAreas[i]
		if x >= a.Rect.X && y >= a.Rect.Y && x < a.Rect.X+a.Rect.W && y < a.Rect.Y+a.Rect.H {
			return a.Part
		}
	}
	return TitleBarClient
}

// doubleClick reports whether a press at time t (milliseconds) and
// position (x, y) is the second click of a double click after one at
// pt, px, py: within 400 ms and 4 logical pixels.
func doubleClick(pt, t uint32, px, py, x, y float64) bool {
	return pt != 0 && t-pt <= 400 && abs64(x-px) <= 4 && abs64(y-py) <= 4
}

func abs64(v float64) float64 {
	if v < 0 {
		return -v
	}
	return v
}
