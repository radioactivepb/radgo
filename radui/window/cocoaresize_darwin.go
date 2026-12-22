//go:build darwin

package window

import "git.radon.win/radon/radgo/radui/platform/darwin"

// edgeDrag is a resize of a window by its border, one step per mouse
// drag; win is nil when there is none.
//
// AppKit resizes a window in a loop of its own that ends with the
// mouse-up, inside -sendEvent:. The app is inside App.Poll all that time:
// it can't lay out, paint or run posted functions, and shows the new size
// only when the button is let go (radgo #105). So the loop gets one drag
// at a time, with a mouse-up behind it: it makes that step and returns.
// The next drag starts it again with a press on the border, where the
// pointer took hold of it. AppKit still decides what the border resizes
// and applies size limits and the Option key.
type edgeDrag struct {
	win         *cocoaWindow
	x, y        float64 // where the pointer holds the frame, y up
	right, top  bool    // x, y count from the right, the top edge
	appWasFront bool
}

// holdEdge returns the resize that may follow press, a left press; its
// win is nil if the press is not on the border, inside or outside the
// content.
func (cw *cocoaWindow) holdEdge(press darwin.ID) edgeDrag {
	p, size := press.SendPoint("locationInWindow"), cw.win.SendRect("frame").Size
	if !cw.resizable() || !inResizeBorder(p.X, size.H-p.Y, size.W, size.H, true) {
		return edgeDrag{}
	}
	d := edgeDrag{win: cw, x: p.X, y: p.Y, right: p.X > size.W/2, top: p.Y > size.H/2}
	if d.right {
		d.x -= size.W
	}
	if d.top {
		d.y -= size.H
	}
	return d
}

// startEdgeDrag hands AppKit ev, the first drag after the press of
// b.hold, and reports whether AppKit resizes the window with it.
func (b *cocoaBackend) startEdgeDrag(ev darwin.ID) bool {
	d := b.hold
	b.hold = edgeDrag{}
	if !b.resizeStep(&d, ev, d.at()) {
		return false
	}
	if b.pen.down {
		b.penLeave() // its PenDown is reported already
	}
	d.appWasFront = b.nsapp.SendBool("isActive")
	b.sizing = d
	b.dismissGrabs() // the app closes its menus on presses it sees
	return true
}

// at returns the place in the window where the pointer holds the frame.
func (d *edgeDrag) at() darwin.Point {
	p, size := darwin.Point{X: d.x, Y: d.y}, d.win.win.SendRect("frame").Size
	if d.right {
		p.X += size.W
	}
	if d.top {
		p.Y += size.H
	}
	return p
}

// letGo returns where in the window the mouse-up belongs that follows a
// drag from from to to. AppKit reads its place after the drag has changed
// the frame, from the frame's top left corner, and moves the border once
// more if the pointer is not where the drag left it. A held left or top
// edge takes that corner along; with Option the opposite edge goes the
// other way. At a size limit the border went less far than that; the
// place is then still past the limit, and the border stays.
func (d *edgeDrag) letGo(from, to darwin.Point, option bool) darwin.Point {
	axis := func(from, to float64, far bool) float64 {
		switch {
		case !far:
			return from
		case option:
			return to + (to - from)
		}
		return to
	}
	return darwin.Point{X: axis(from.X, to.X, d.right), Y: axis(from.Y, to.Y, !d.top)}
}

// resizeStep has AppKit's resize loop take drag, which follows a press at
// from, and a mouse-up behind it. It reports whether the loop ran; if
// not, AppKit has seen the drag but no mouse-up.
func (b *cocoaBackend) resizeStep(d *edgeDrag, drag darwin.ID, from darwin.Point) bool {
	to := d.letGo(from, drag.SendPoint("locationInWindow"), drag.SendUint("modifierFlags")&darwin.FlagOption != 0)
	b.nsapp.Send("postEvent:atStart:", mouseEventAt(evLeftUp, drag, to), true)
	b.nsapp.Send("sendEvent:", drag)
	last := b.nsapp.Send("currentEvent")
	if last != 0 && last != drag && last.SendUint("type") == evLeftUp {
		return true
	}
	// No loop: the mouse-up is still first in the queue.
	b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
		uint64(1)<<evLeftUp, darwin.Class("NSDate").Send("distantPast"), b.mode, true)
	return false
}

// mouseEventAt returns a left button event at p in the coordinates of
// like's window, with like's modifiers.
func mouseEventAt(typ uint64, like darwin.ID, p darwin.Point) darwin.ID {
	return darwin.Class("NSEvent").Send("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
		typ, p, like.SendUint("modifierFlags"), like.SendFloat("timestamp"), int(like.SendUint("windowNumber")),
		darwin.ID(0), 0, 1, 1.0)
}

// edgeDragEvent handles ev during a resize by the border and reports
// whether that was all there is to do with it.
func (b *cocoaBackend) edgeDragEvent(ev darwin.ID, typ uint64) bool {
	d := &b.sizing
	if d.win == nil {
		return false
	}
	switch typ {
	case evLeftDragged, evLeftUp:
		if d.appWasFront && !b.nsapp.SendBool("isActive") {
			// Another app came to the front (Command-Tab). A press now
			// would bring the window back; the rest of the drag is void.
			if typ == evLeftUp {
				b.sizing = edgeDrag{}
			}
			return true
		}
		if typ == evLeftDragged && b.nsapp.Send("nextEventMatchingMask:untilDate:inMode:dequeue:",
			uint64(1)<<evLeftDragged|uint64(1)<<evLeftUp, darwin.Class("NSDate").Send("distantPast"), b.mode, false) != 0 {
			return true // the app is behind the pointer: only the latest place counts
		}
		b.dragEdge(ev)
		if typ == evLeftUp {
			b.sizing = edgeDrag{}
		}
		return true
	case evLeftDown:
		b.sizing = edgeDrag{} // its mouse-up got lost
	case evMouseMoved: // not a drag: no button is down
		if b.buttonsDown(0)&1 == 0 {
			b.sizing = edgeDrag{}
		}
	}
	return false
}

// dragEdge moves the held part of the frame to the pointer.
func (b *cocoaBackend) dragEdge(ev darwin.ID) {
	d := &b.sizing
	from, to := d.at(), ev.SendPoint("locationInWindow")
	if to == from {
		return
	}
	b.nsapp.Send("sendEvent:", mouseEventAt(evLeftDown, ev, from))
	if !b.resizeStep(d, mouseEventAt(evLeftDragged, ev, to), from) {
		// AppKit must see the end of every press: a second one without
		// it waits for a mouse-up in a loop of its own.
		b.nsapp.Send("sendEvent:", mouseEventAt(evLeftUp, ev, from))
	}
}
