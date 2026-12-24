//go:build darwin

package window

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Custom title bars on macOS (#282). Only a press on a title bar button
// is tested, on GitHub's runners; not tried by hand.
//
// The window gets NSWindowStyleMaskFullSizeContentView with a
// transparent title bar and a hidden title, so the content view (and
// the app's drawing) reaches the top of the window while AppKit keeps
// the traffic-light buttons over it. A left press on a TitleBarDrag area
// moves the window with performWindowDragWithEvent: (macOS 10.11), and
// a double click there zooms it, or minimizes it when the user chose
// that in System Settings (AppleActionOnDoubleClick); neither reaches
// the app, nor AppKit's own -sendEvent: (which would zoom a second
// time). macOS has no window menu, so a right click there does
// nothing. The window is made not movable (setMovable:NO), so AppKit
// does not move it from its own title strip under the app's controls:
// only the app's drag areas move it, through
// performWindowDragWithEvent:, which works on a window that is not
// movable. That last point is from Apple's and other toolkits' usage
// and still has to be checked on a Mac.

const styleFullSizeContentView = 1 << 15

// titleStyle is who draws a window's title bar.
type titleStyle uint8

const (
	titleSystem titleStyle = iota
	titleCustom            // the app, around the traffic lights
	// titleNone is a custom one without the traffic lights. A window
	// without NSWindowStyleMaskTitled would not take the keyboard, unless
	// it is of a class that says it can, and has square corners.
	titleNone
)

func (w *Window) titleStyle() titleStyle {
	switch {
	case w.undecorated:
		return titleNone
	case w.customTitle:
		return titleCustom
	}
	return titleSystem
}

// setTitleStyle sets up win for st.
func setTitleStyle(win darwin.ID, st titleStyle) {
	mask, hidden := win.SendUint("styleMask")&^styleFullSizeContentView, uint64(0)
	if st != titleSystem {
		mask, hidden = mask|styleFullSizeContentView, 1 // NSWindowTitleHidden
	}
	win.Send("setStyleMask:", mask)
	win.Send("setTitlebarAppearsTransparent:", st != titleSystem)
	win.Send("setTitleVisibility:", hidden)
	win.Send("setMovable:", st == titleSystem) // else only the app's drag areas move it
	for i := uint64(0); i < 3; i++ {           // close, minimize, zoom
		win.Send("standardWindowButton:", i).Send("setHidden:", st == titleNone)
	}
}

func (cw *cocoaWindow) decorationsChanged() {
	cw.w.setSystemTitleBar(true)
	cw.sync()
	cw.w.wantFrame()
}

var _ decorationsBackend = (*cocoaWindow)(nil)

// syncTitleStyle gives the window the frame it is to have. In fullscreen,
// where it has none, that waits until it is back.
func (cw *cocoaWindow) syncTitleStyle() {
	st := cw.w.titleStyle()
	if st == cw.title || cw.parent != nil || cw.asSheet || cw.win.SendUint("styleMask")&styleFullScreen != 0 {
		return
	}
	cw.title = st
	zoomed := cw.win.SendBool("isZoomed")
	content, frame := cw.view.SendRect("frame").Size, cw.win.SendRect("frame")
	setTitleStyle(cw.win, st)
	if !zoomed {
		// The content keeps its size, and the window its top edge.
		f := cw.win.SendRect("frameRectForContentRect:", darwin.Rect{Origin: frame.Origin, Size: content})
		f.Origin = darwin.Point{X: frame.Origin.X, Y: frame.Origin.Y + frame.Size.H - f.Size.H}
		cw.win.Send("setFrame:display:", f, true)
	}
}

const styleFullScreen = 1 << 14 // NSWindowStyleMaskFullScreen

// titleBarPress handles a press on a TitleBarDrag area and reports
// whether it did; such a press must not also go to -sendEvent:.
func (cw *cocoaWindow) titleBarPress(ev darwin.ID, typ uint64, x, y float64) bool {
	if !cw.w.customTitle || cw.parent != nil || cw.w.titleBarPart(x, y) != TitleBarDrag {
		return false
	}
	if typ != evLeftDown {
		return typ == evRightDown // no window menu; nothing for the app either
	}
	if ev.SendUint("clickCount") == 2 {
		action := darwin.Class("NSUserDefaults").Send("standardUserDefaults").
			Send("stringForKey:", darwin.String("AppleActionOnDoubleClick")).GoString()
		switch action {
		case "Minimize":
			cw.win.Send("performMiniaturize:", darwin.ID(0))
		case "None":
		default:
			cw.win.Send("performZoom:", darwin.ID(0))
		}
		return true
	}
	if cw.win.SendBool("respondsToSelector:", darwin.Sel("performWindowDragWithEvent:")) {
		cw.win.Send("performWindowDragWithEvent:", ev)
	}
	return true
}

// systemButtons is the area of the traffic lights, content coordinates:
// from the window's left edge to past the zoom button, and the title
// bar's height.
func (cw *cocoaWindow) systemButtons() gfx.Rect {
	if !cw.w.customTitle || cw.parent != nil {
		return gfx.Rect{}
	}
	zoom := cw.win.Send("standardWindowButton:", uint64(2))
	if zoom == 0 {
		return gfx.Rect{}
	}
	// The button's frame in window coordinates (origin bottom left).
	f := zoom.SendRect("convertRect:toView:", zoom.SendRect("bounds"), darwin.ID(0))
	h := cw.win.SendRect("frame").Size.H - cw.win.SendRect("contentLayoutRect").Size.H
	if h <= 0 {
		h = 28
	}
	return gfx.Rect{W: f.Origin.X + f.Size.W + 8, H: h}
}

var _ systemButtonser = (*cocoaWindow)(nil)
