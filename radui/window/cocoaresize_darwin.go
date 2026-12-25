//go:build darwin

package window

import (
	"math"
	"slices"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// edgeDrag is a press on the resize border and the resize that may follow
// from it; win is nil when there is none.
//
// AppKit resizes a window in a loop of its own that ends with the
// mouse-up, inside -sendEvent:. The app is inside App.Poll all that time:
// it can't lay out, paint or run posted functions, and shows the new size
// only when the button is let go (radgo #105). AppKit's callbacks can't
// help, since no Go code runs in them (platform/darwin). So AppKit only
// decides whether a press resizes the window: its loop gets a mouse-up
// right behind the event it starts with, and returns. From then on every
// drag sets the frame here, and the app runs in between.
//
// Up to macOS 26 the loop starts at the press, on macOS 27 at the first
// drag after it, at a corner once the pointer is a few points away.
type edgeDrag struct {
	win    *cocoaWindow
	at     darwin.Point // the pointer at the press, on the screen, y up
	frame  darwin.Rect  // the window's frame then
	dx, dy int          // the edge that follows: -1 left or bottom, 1 right or top, 0 none
	real   bool         // the press came from the mouse, not from a program
}

// holdEdge returns the resize that may follow press, a left press; its
// win is nil if the press is not on the border, inside or outside the
// content.
func (cw *cocoaWindow) holdEdge(press darwin.ID) edgeDrag {
	p, frame := press.SendPoint("locationInWindow"), cw.win.SendRect("frame")
	if !cw.resizable() || !inResizeBorder(p.X, frame.Size.H-p.Y, frame.Size.W, frame.Size.H, true) || cw.onSystemButton(press) {
		return edgeDrag{}
	}
	d := edgeDrag{win: cw, at: eventOnScreen(press), frame: frame, real: realLeftDown()}
	d.dx, d.dy = heldEdges(p.X, p.Y, frame.Size.W, frame.Size.H)
	return d
}

// heldEdges returns the edges that follow a press at x, y (y up) on the
// resize border of a frame of w by h: one, or two at a corner.
func heldEdges(x, y, w, h float64) (dx, dy int) {
	side, end := min(x, w-x), min(y, h-y)
	corner := side <= resizeCorner && end <= resizeCorner
	if corner || side <= resizeSide {
		if dx = -1; x > w/2 {
			dx = 1
		}
	}
	if corner || end <= resizeSide {
		if dy = -1; y > h/2 {
			dy = 1
		}
	}
	return dx, dy
}

// edgeSlop is how far the pointer may go from a press on the border
// before the press is the app's because AppKit has not taken it. At a
// corner macOS 27 waits for about 5 points.
const edgeSlop = 8

// madeUpNumber is the event number of the mouse-ups of mouseUpLike. The
// window server counts up from 0.
const madeUpNumber = -105

// startEdgeDrag hands AppKit ev, the press of b.hold or a drag after it.
// started is whether AppKit takes it for a resize, wait whether a later
// drag may still tell.
//
// AppKit's loop has taken the mouse-up put behind ev if that is gone from
// the queue afterwards. -currentEvent does not tell: with a trackpad it
// is another event by then.
func (b *cocoaBackend) startEdgeDrag(ev darwin.ID) (started, wait bool) {
	d := b.hold
	b.nsapp.Send("postEvent:atStart:", mouseUpLike(ev), true)
	b.nsapp.Send("sendEvent:", ev)
	up := b.nextLeftUp()
	if up != 0 {
		if int(up.SendUint("eventNumber")) == madeUpNumber {
			p := eventOnScreen(ev)
			return false, math.Hypot(p.X-d.at.X, p.Y-d.at.Y) <= edgeSlop
		}
		b.nsapp.Send("postEvent:atStart:", up, true) // the real one, which ends the resize
	}
	if b.pen.down {
		b.penLeave() // its PenDown is reported already
	}
	b.edge, b.hold, b.sizing = edgePress{}, edgeDrag{}, d
	b.dropLeft() // reported when another button went down before the drag
	b.dragEdge(eventOnScreen(ev), ev.SendUint("modifierFlags"))
	b.dismissGrabs() // the app closes its menus on presses it sees
	// AppKit's loop may have thrown away what came after ev: the pointer
	// can be further on, and the button up.
	if d.real && b.sizing.win != nil { // else the first dragEdge ended it
		b.dragEdge(darwin.Class("NSEvent").SendPoint("mouseLocation"), ev.SendUint("modifierFlags"))
		if up == 0 && !realLeftDown() && b.peekLeftUp() == 0 {
			b.endEdgeDrag()
		}
	}
	return true, false
}

// nextLeftUp takes the first left mouse-up out of the queue, or returns 0.
func (b *cocoaBackend) nextLeftUp() darwin.ID {
	return b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
		uint64(1)<<evLeftUp, darwin.Class("NSDate").Send("distantPast"), b.mode, true)
}

// peekLeftUp returns the first left mouse-up in the queue, or 0.
func (b *cocoaBackend) peekLeftUp() darwin.ID {
	return b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
		uint64(1)<<evLeftUp, darwin.Class("NSDate").Send("distantPast"), b.mode, false)
}

// mouseUpLike returns a left mouse-up at the place of ev.
func mouseUpLike(ev darwin.ID) darwin.ID {
	return darwin.Class("NSEvent").Send("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
		uint64(evLeftUp), ev.SendPoint("locationInWindow"), ev.SendUint("modifierFlags"), ev.SendFloat("timestamp"),
		int(ev.SendUint("windowNumber")), darwin.ID(0), madeUpNumber, 1, 1.0)
}

// edgeDragEvent handles ev during a resize by the border and reports
// whether that was all there is to do with it.
func (b *cocoaBackend) edgeDragEvent(ev darwin.ID, typ uint64) bool {
	if b.sizing.win == nil {
		return false
	}
	switch typ {
	case evLeftDragged:
		// Only the latest place counts when the app is behind.
		if b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:", uint64(1)<<evLeftDragged|uint64(1)<<evLeftUp,
			darwin.Class("NSDate").Send("distantPast"), b.mode, false) == 0 {
			b.dragEdge(eventOnScreen(ev), ev.SendUint("modifierFlags"))
		}
		return true
	case evLeftUp:
		if int(ev.SendUint("eventNumber")) == madeUpNumber {
			return true // AppKit put it back
		}
		b.dragEdge(eventOnScreen(ev), ev.SendUint("modifierFlags"))
		b.endEdgeDrag()
		return true
	case evLeftDown:
		b.endEdgeDrag() // its mouse-up got lost
	case evMouseMoved: // not a drag: the button should be up
		if b.buttonsDown(0)&1 == 0 && !realLeftDown() {
			b.endEdgeDrag()
		}
	}
	return false
}

// endEdgeDrag ends a resize by the border.
func (b *cocoaBackend) endEdgeDrag() {
	b.forgetEdgeDrag()
	at := darwin.Class("NSEvent").SendPoint("mouseLocation")
	for _, cw := range b.windows {
		if !cw.inContent || len(cw.held) != 0 {
			continue
		}
		if _, _, in := cw.screenPos(at); in {
			cw.applyCursor()
		} else {
			cw.leave() // its mouse-exited was not reported
		}
	}
}

// forgetEdgeDrag ends a resize by the border without a look at where the
// pointer is now.
func (b *cocoaBackend) forgetEdgeDrag() {
	b.sizing = edgeDrag{}
	// What eventMask left in the queue is long out of date.
	b.nsapp.Send("discardEventsMatchingMask:beforeEvent:", uint64(crossings), darwin.ID(0))
}

// dropLeft ends a left press the app was told of: AppKit has it now.
func (b *cocoaBackend) dropLeft() {
	for _, cw := range b.windows {
		if i := slices.Index(cw.held, ButtonLeft); i >= 0 {
			cw.held = slices.Delete(cw.held, i, i+1)
			b.app.push(ButtonEvent{cw.w, ButtonLeft, false, lostPos, lostPos, b.mods})
		}
	}
}

// realLeftDown reports whether the left mouse button is down, from the
// system and not from the events AppKit has seen.
func realLeftDown() bool {
	const hidSystemState = 1 // kCGEventSourceStateHIDSystemState
	fn := darwin.Func("CGEventSourceButtonState")
	if fn == 0 {
		return false
	}
	f := new(ffi.Frame).Int(hidSystemState).Int(0)
	return f.Call(fn) == nil && f.R0&0xff != 0
}

// dragEdge moves the held edges to p on the screen, y up, with the
// modifier keys in flags.
func (b *cocoaBackend) dragEdge(p darwin.Point, flags uint64) {
	d, win := &b.sizing, b.sizing.win.win
	if !d.win.resizable() || win.SendBool("isMiniaturized") {
		b.endEdgeDrag() // full screen, for example, by a key or the app
		return
	}
	// The limits are the content's, the frame is larger by the title bar.
	content := win.SendRect("contentRectForFrameRect:", d.frame).Size
	extra := darwin.Size{W: d.frame.Size.W - content.W, H: d.frame.Size.H - content.H}
	lo, hi := win.SendSize("contentMinSize"), win.SendSize("contentMaxSize")
	// AppKit keeps the buttons of the title bar in view, and some content.
	least := darwin.Class("NSWindow").SendFloat("minFrameWidthWithTitle:styleMask:", darwin.String(""), win.SendUint("styleMask"))
	lo = darwin.Size{W: max(lo.W, least-extra.W, 1), H: max(lo.H, 1)}
	top := math.Inf(1)
	if s := win.Send("screen"); s != 0 {
		v := s.SendRect("visibleFrame")
		top = v.Origin.Y + v.Size.H
		// AppKit moves a window higher than that to fit the screen, so
		// the edge that is not held would jump.
		hi.H = min(hi.H, max(v.Size.H, d.frame.Size.H)-extra.H)
	}
	f := d.frameAt(p, flags&darwin.FlagOption != 0, flags&darwin.FlagShift != 0,
		darwin.Size{W: lo.W + extra.W, H: lo.H + extra.H}, darwin.Size{W: hi.W + extra.W, H: hi.H + extra.H}, top)
	if f == win.SendRect("frame") {
		return
	}
	if !b.sizeTx {
		darwin.Class("CATransaction").Send("begin")
		b.sizeTx = true
	}
	// Shown when it is committed, so wait goes back to the app after each
	// new frame.
	win.Send("setFrame:display:", f, true)
}

// commitSize shows a new frame set by dragEdge together with what the app
// has painted for it since.
func (b *cocoaBackend) commitSize() {
	if b.sizeTx {
		b.sizeTx = false
		darwin.Class("CATransaction").Send("commit")
	}
}

// frameAt returns the frame for the pointer at p, as AppKit's own resize
// does: with center (the Option key) the opposite edge goes the other
// way, with ratio (Shift) the frame keeps its proportions. lo and hi are
// the size limits. The top edge stops at top, below the menu bar.
func (d *edgeDrag) frameAt(p darwin.Point, center, ratio bool, lo, hi darwin.Size, top float64) darwin.Rect {
	f := d.frame
	by := 1.0
	if center {
		by = 2
	}
	w := f.Size.W + by*float64(d.dx)*(p.X-d.at.X)
	h := f.Size.H + by*float64(d.dy)*(p.Y-d.at.Y)
	if d.dy > 0 || center && (d.dy < 0 || ratio) { // the top edge moves
		room := top - (f.Origin.Y + f.Size.H)
		hi.H = min(hi.H, f.Size.H+by*max(room, 0))
	}
	if ratio && f.Size.W > 0 && f.Size.H > 0 {
		k := w / f.Size.W
		if d.dx == 0 || d.dy != 0 && h/f.Size.H > k {
			k = h / f.Size.H
		}
		// One factor for both, so that a limit holds both.
		k = min(max(k, lo.W/f.Size.W, lo.H/f.Size.H), hi.W/f.Size.W, hi.H/f.Size.H)
		w, h = f.Size.W*k, f.Size.H*k
	}
	w = math.Round(max(min(w, hi.W), lo.W, 1))
	h = math.Round(max(min(h, hi.H), lo.H, 1))
	out := darwin.Rect{Origin: f.Origin, Size: darwin.Size{W: w, H: h}}
	switch {
	case center && (d.dx != 0 || ratio):
		out.Origin.X += math.Round((f.Size.W - w) / 2)
	case d.dx < 0:
		out.Origin.X += f.Size.W - w
	}
	switch {
	case center && (d.dy != 0 || ratio):
		out.Origin.Y += math.Round((f.Size.H - h) / 2)
	case d.dy <= 0: // the top edge stays
		out.Origin.Y += f.Size.H - h
	}
	return out
}

// eventOnScreen returns the place of a mouse event on the screen, y up.
// -locationInWindow counts from the frame the window had when the pointer
// moved, which an earlier drag may have changed since.
func eventOnScreen(ev darwin.ID) darwin.Point {
	if h, ok := primaryScreenHeight(); ok {
		cg, get := ev.Send("CGEvent"), darwin.Func("CGEventGetLocation")
		if cg != 0 && get != 0 {
			if f := new(ffi.Frame).Int(uintptr(cg)); f.Call(get) == nil {
				return darwin.Point{X: f.F[0], Y: h - f.F[1]} // y down there
			}
		}
	}
	p := ev.SendPoint("locationInWindow")
	if win := ev.Send("window"); win != 0 {
		p = win.SendPoint("convertPointToScreen:", p)
	}
	return p
}

// crossings are the pointer's ways in and out of a window.
const crossings = 1<<evMouseEntered | 1<<evMouseExited

// eventMask is the events wait takes: all, but not the crossings during a
// resize. AppKit's own resize reports none, and here it would report more
// with every drag, as the frame and the pointer change by turns, until
// the window fell far behind the pointer.
//
// Until the next frame is due the app could not paint a new size, and the
// window would show it with the old content. So the drags wait for that,
// and what ends them waits behind them.
func (b *cocoaBackend) eventMask() uint64 {
	const left = 1<<evLeftDown | 1<<evLeftUp | 1<<evLeftDragged | 1<<evMouseMoved
	switch cw := b.sizing.win; {
	case cw == nil:
		return ^uint64(0)
	case cw.waitsForFrame():
		return ^uint64(crossings | left)
	}
	return ^uint64(crossings)
}
