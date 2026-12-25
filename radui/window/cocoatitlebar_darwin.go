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
	defer darwin.PoolPop(darwin.PoolPush())
	cw.w.setSystemTitleBar(true)
	cw.sync()
	cw.w.wantFrame()
}

// neverDecorated is true for a sheet: AppKit gives it no title bar.
func (cw *cocoaWindow) neverDecorated() bool { return cw.asSheet }

var (
	_ decorationsBackend = (*cocoaWindow)(nil)
	_ bareBackend        = (*cocoaWindow)(nil)
)

// syncTitleStyle gives the window the frame it is to have. In fullscreen,
// where it has none, that waits until it is back.
func (cw *cocoaWindow) syncTitleStyle() {
	st := cw.w.titleStyle()
	if st == cw.title || cw.parent != nil || cw.asSheet || cw.win.SendUint("styleMask")&styleFullScreen != 0 {
		return
	}
	cw.title = st
	was := cw.placeNow()
	// AppKit may call a window of a fixed size zoomed too.
	zoomed := cw.win.SendBool("isZoomed") && cw.floating.content.W > 0 && cw.floating.frame.Size != was.frame.Size
	setTitleStyle(cw.win, st)
	if zoomed {
		// AppKit kept the content's size and changed the window's, which
		// then isn't zoomed any more.
		cw.win.Send("setFrame:display:", was.frame, true)
		cw.restyled = true
		// A title bar that comes back lies over the content: the window
		// has the size it had, so AppKit doesn't lay it out again.
		size := cw.win.SendRect("contentRectForFrameRect:", was.frame).Size
		if v := cw.win.Send("contentView"); v.SendRect("frame").Size != size {
			v.Send("setFrameSize:", size)
		}
	} else {
		cw.win.Send("setFrame:display:", cw.frameFor(was), true)
	}
}

// cocoaPlace is where a window is and the size of its content.
type cocoaPlace struct {
	frame   darwin.Rect
	content darwin.Size
}

func (cw *cocoaWindow) placeNow() cocoaPlace {
	return cocoaPlace{cw.win.SendRect("frame"), cw.view.SendRect("frame").Size}
}

// frameFor is the window's frame for a content as large as at p, with the
// title bar it has now and the top edge where it was.
func (cw *cocoaWindow) frameFor(p cocoaPlace) darwin.Rect {
	f := cw.win.SendRect("frameRectForContentRect:", darwin.Rect{Origin: p.frame.Origin, Size: p.content})
	f.Origin = darwin.Point{X: p.frame.Origin.X, Y: p.frame.Origin.Y + p.frame.Size.H - f.Size.H}
	return f
}

// syncFloating keeps in floating the place of the window from before it is
// zoomed. AppKit goes back to the frame it had then, which is of the wrong
// size for the content when the title bar has come or gone since (restyled).
func (cw *cocoaWindow) syncFloating() {
	if cw.parent != nil || cw.win.SendUint("styleMask")&styleFullScreen != 0 ||
		cw.win.SendBool("isMiniaturized") || cw.win.SendBool("isZoomed") {
		return
	}
	if cw.restyled {
		cw.restyled = false
		if cw.win.SendRect("frame").Size == cw.floating.frame.Size { // by its zoom button
			cw.win.Send("setFrame:display:", cw.frameFor(cw.floating), true)
		}
	}
	cw.floating = cw.placeNow()
}

// zoom maximizes the window, or gives it its floating size back.
func (cw *cocoaWindow) zoom() {
	cw.syncFloating()
	if !cw.restyled || cw.floating.content.W <= 0 {
		cw.win.Send("zoom:", darwin.ID(0))
		return
	}
	cw.restyled = false
	cw.win.Send("setFrame:display:animate:", cw.frameFor(cw.floating), true, true)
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
// from the window's edge to past the buttons (close and zoom are the
// outer two), and the title bar's height. In fullscreen it is empty: the
// buttons keep their frames, but macOS shows them only in a bar of its own
// over the content, while the pointer is at the top of the screen.
func (cw *cocoaWindow) systemButtons() gfx.Rect {
	defer darwin.PoolPop(darwin.PoolPush())
	if !cw.w.customTitle || cw.parent != nil || cw.win.SendUint("styleMask")&styleFullScreen != 0 {
		return gfx.Rect{}
	}
	closeBtn := cw.win.Send("standardWindowButton:", uint64(0))
	zoom := cw.win.Send("standardWindowButton:", uint64(2))
	if closeBtn == 0 || zoom == 0 {
		return gfx.Rect{}
	}
	// A button's frame in window coordinates (origin bottom left).
	span := func(b darwin.ID) (float64, float64) {
		f := b.SendRect("convertRect:toView:", b.SendRect("bounds"), darwin.ID(0))
		return f.Origin.X, f.Origin.X + f.Size.W
	}
	cl, cr := span(closeBtn)
	zl, zr := span(zoom)
	frame := cw.win.SendRect("frame")
	h := frame.Size.H - cw.win.SendRect("contentLayoutRect").Size.H
	if h <= 0 {
		h = 28
	}
	return systemButtonsRect(min(cl, zl), max(cr, zr), frame.Size.W, h)
}

var _ systemButtonser = (*cocoaWindow)(nil)
