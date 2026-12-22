//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// edgePress is a left press on the resize border that the app was not
// told of yet; win is nil when there is none.
//
// The outer points of the content are also the window's resize border.
// Up to macOS 26 AppKit's resize loop starts in -sendEvent: of the press,
// so sendTracked tells at once. macOS 27 starts it at the first drag: at
// the press nobody can know yet whether it is a click or a resize. The
// press waits for the event that decides: a mouse-up or a drag AppKit
// leaves alone reports it, one AppKit resizes the window with forgets it
// (radgo #104).
type edgePress struct {
	win  *cocoaWindow
	btn  Button
	x, y float64
	mods Mods
}

// The resize border inside the content, measured on macOS 27.3: 3 points
// at a side, and at a corner up to 13 along either side.
const (
	resizeSide   = 3
	resizeCorner = 14
)

// inResizeBorder reports whether x, y, in a content of w by h points,
// lies in the resize border. top is whether the content reaches the
// window's top edge.
func inResizeBorder(x, y, w, h float64, top bool) bool {
	left, right, bottom, up := x, w-x, h-y, y
	if !top {
		up = h // the title bar is between
	}
	side, end := min(left, right), min(bottom, up)
	return side <= resizeSide || end <= resizeSide || side <= resizeCorner && end <= resizeCorner
}

// resizable reports whether the window has a resize border now.
func (cw *cocoaWindow) resizable() bool {
	const (
		resizable  = 1 << 3  // NSWindowStyleMaskResizable
		fullScreen = 1 << 14 // NSWindowStyleMaskFullScreen
	)
	mask := cw.win.SendUint("styleMask")
	return mask&resizable != 0 && mask&fullScreen == 0 && cw.b.plock.win == nil &&
		cw.win.SendSize("contentMinSize") != cw.win.SendSize("contentMaxSize")
}

// onResizeBorder reports whether a press at x, y may be the start of a
// resize.
func (cw *cocoaWindow) onResizeBorder(x, y float64) bool {
	const fullContent = 1 << 15 // NSWindowStyleMaskFullSizeContentView
	return cw.resizable() && inResizeBorder(x, y, float64(cw.w.width), float64(cw.w.height),
		cw.win.SendUint("styleMask")&fullContent != 0)
}

// reportEdge tells the app of the press that waited, if any.
func (b *cocoaBackend) reportEdge() {
	e := b.edge
	b.edge = edgePress{}
	if e.win != nil {
		e.win.held = append(e.win.held, e.btn)
		b.app.push(ButtonEvent{e.win.w, e.btn, true, e.x, e.y, e.mods})
	}
}

// edgeUp hands the mouse-up of the press that waits to AppKit and
// reports the press, unless AppKit used the click: the second click of a
// double click on the border makes the window as large as the screen
// allows on that side.
func (b *cocoaBackend) edgeUp(ev darwin.ID) (taken bool) {
	win := b.edge.win.win
	was := win.SendRect("frame")
	b.nsapp.Send("sendEvent:", ev)
	if win.SendRect("frame") != was {
		b.edge = edgePress{}
		b.dismissGrabs()
		return true
	}
	b.reportEdge()
	return false
}

// onSystemButton reports whether ev is over one of the traffic lights,
// which lie in the content with a custom title bar.
func (cw *cocoaWindow) onSystemButton(ev darwin.ID) bool {
	if !cw.w.customTitle || cw.parent != nil {
		return false
	}
	frame := cw.win.Send("contentView").Send("superview")
	if frame == 0 {
		return false
	}
	hit := frame.Send("hitTest:", ev.SendPoint("locationInWindow"))
	if hit == 0 {
		return false
	}
	for i := uint64(0); i < 3; i++ { // close, minimize, zoom
		if btn := cw.win.Send("standardWindowButton:", i); btn != 0 && hit.SendBool("isDescendantOf:", btn) {
			return true
		}
	}
	return false
}
