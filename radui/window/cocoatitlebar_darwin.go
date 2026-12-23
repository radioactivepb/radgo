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

// customTitleStyle sets up win for a custom title bar.
func customTitleStyle(win darwin.ID) {
	win.Send("setStyleMask:", win.SendUint("styleMask")|styleFullSizeContentView)
	win.Send("setTitlebarAppearsTransparent:", true)
	win.Send("setTitleVisibility:", uint64(1)) // NSWindowTitleHidden
	win.Send("setMovable:", false)             // only the app's drag areas move it
}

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
