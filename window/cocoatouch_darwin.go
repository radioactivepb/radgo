//go:build darwin

package window

import (
	"math"

	"git.radon.win/radon/radui-go/v2/platform/darwin"
)

// Pens and trackpad gestures on macOS (#188). Macs have no touchscreen,
// so there are no TouchEvents.
//
// AppKit reports a pen as mouse events whose subtype is a tablet point
// (with pressure and tilt), and its coming into and leaving range as
// tablet proximity events. The backend reports PenEvents from them and
// keeps AppKit's mouse events as the pointer (they also drive drags and
// AppKit's tracking), rather than emulating the pointer in pushPen; with
// Options.NoTouchEmulation those mouse events are dropped instead.
//
// Trackpad magnify and rotate gestures are both reported as one pinch:
// it begins when the first of them begins and ends when both have
// ended. A swipe (three fingers, when the system is set to let apps have
// it) is one event in AppKit, reported as Begin, Update and End.

const (
	evRotate          = 18
	evTabletPoint     = 23
	evTabletProximity = 24
	evMagnify         = 30
	evSwipe           = 31

	subtypeTabletPoint = 1

	phaseBegan     = 1
	phaseEnded     = 8
	phaseCancelled = 16

	deviceEraser = 3 // NSPointingDeviceTypeEraser
)

// macPen is the pen's state.
type macPen struct {
	win    *cocoaWindow // the window it is in range over, nil none
	eraser bool
	down   bool
	// The trackpad pinch: which of magnify and rotate are going on.
	magnify, rotate bool
	pinchWin        *cocoaWindow
	scale, rotation float64
}

func (b *cocoaBackend) touchInput() error { return nil }

// sendFloat32 is SendFloat for a method that returns a float, not a
// CGFloat: the value is in the low half of the register.
func sendFloat32(id darwin.ID, sel string) float64 {
	return float64(math.Float32frombits(uint32(math.Float64bits(id.SendFloat(sel)))))
}

// tabletAndGestures handles pen and gesture events before the rest of
// handle, and reports whether handle should skip the event's usual
// processing (it is still passed to AppKit).
func (b *cocoaBackend) tabletAndGestures(cw *cocoaWindow, ev darwin.ID, typ uint64) bool {
	switch typ {
	case evMagnify, evRotate:
		b.pinchEvent(cw, ev, typ)
		return true
	case evSwipe:
		if cw != nil {
			if x, y, inside := cw.pos(ev); inside {
				dx, dy := -ev.SendFloat("deltaX"), -ev.SendFloat("deltaY")
				for _, k := range []GestureKind{GestureSwipeBegin, GestureSwipeUpdate, GestureSwipeEnd} {
					e := GestureEvent{Window: cw.w, Kind: k, X: x, Y: y, Scale: 1, Fingers: 3, Mods: b.mods}
					if k == GestureSwipeUpdate {
						e.DX, e.DY = dx, dy
					}
					b.app.push(e)
				}
			}
		}
		return true
	case evTabletProximity:
		b.pen.eraser = ev.SendUint("pointingDeviceType") == deviceEraser
		if !ev.SendBool("isEnteringProximity") {
			b.penLeave()
		}
		return true
	case evTabletPoint:
		// A tablet event alone (no mouse event): pressure or tilt
		// changed without motion.
		b.penEvent(cw, ev, PenMove)
		return true
	case evLeftDown, evLeftUp, evMouseMoved, evLeftDragged, evRightDown, evRightUp, evRightDragged,
		evOtherDown, evOtherUp, evOtherDragged:
		if int16(ev.SendUint("subtype")) != subtypeTabletPoint {
			return false
		}
		kind := PenMove
		switch typ {
		case evLeftDown:
			kind = PenDown
		case evLeftUp:
			kind = PenUp
		}
		b.penEvent(cw, ev, kind)
		if cw != nil && cw.w.noTouchEmu {
			if typ == evLeftDown || typ == evLeftDragged {
				b.setLastMouse(ev)
			}
			return true
		}
	}
	return false
}

// penEvent reports a pen event of kind kind over cw.
func (b *cocoaBackend) penEvent(cw *cocoaWindow, ev darwin.ID, kind PenKind) {
	p := &b.pen
	if cw == nil {
		return
	}
	x, y, inside := cw.pos(ev)
	if p.win != cw {
		if !inside && !p.down {
			return
		}
		b.penLeave()
		p.win = cw
		b.app.push(PenEvent{Window: cw.w, Kind: PenEnter, X: x, Y: y, Eraser: p.eraser, Mods: b.mods})
	}
	switch kind {
	case PenDown:
		if p.down {
			kind = PenMove
		}
		p.down = true
	case PenUp:
		if !p.down {
			return
		}
		p.down = false
	}
	e := PenEvent{Window: cw.w, Kind: kind, X: x, Y: y, Eraser: p.eraser, Mods: b.mods}
	if p.down {
		e.Pressure = max(0, min(1, sendFloat32(ev, "pressure")))
	}
	t := ev.SendPoint("tilt") // -1 to 1 each way; y up
	e.TiltX, e.TiltY = max(-90, min(90, t.X*90)), max(-90, min(90, -t.Y*90))
	e.BarrelButton = ev.SendUint("buttonMask")&6 != 0 // either side button
	b.app.push(e)
}

// penLeave reports that the pen left its window.
func (b *cocoaBackend) penLeave() {
	p := &b.pen
	if p.win == nil {
		return
	}
	if !p.win.w.closed {
		if p.down {
			b.app.push(PenEvent{Window: p.win.w, Kind: PenUp, Eraser: p.eraser, Mods: b.mods})
		}
		b.app.push(PenEvent{Window: p.win.w, Kind: PenLeave, Eraser: p.eraser, Mods: b.mods})
	}
	p.win, p.down = nil, false
}

// pinchEvent handles magnify and rotate events.
func (b *cocoaBackend) pinchEvent(cw *cocoaWindow, ev darwin.ID, typ uint64) {
	p := &b.pen
	phase := ev.SendUint("phase")
	active := &p.magnify
	if typ == evRotate {
		active = &p.rotate
	}
	if phase&phaseBegan != 0 {
		if cw == nil {
			return
		}
		x, y, inside := cw.pos(ev)
		if !inside {
			return
		}
		if !p.magnify && !p.rotate {
			p.pinchWin, p.scale, p.rotation = cw, 1, 0
			b.app.push(GestureEvent{Window: cw.w, Kind: GesturePinchBegin, X: x, Y: y, Scale: 1, Fingers: 2, Mods: b.mods})
		}
		*active = true
	}
	if !*active || p.pinchWin == nil || p.pinchWin.w.closed {
		return
	}
	x, y, _ := p.pinchWin.pos(ev)
	if typ == evMagnify {
		p.scale *= max(0.01, 1+ev.SendFloat("magnification"))
	} else {
		p.rotation -= sendFloat32(ev, "rotation") // AppKit's is counterclockwise
	}
	e := GestureEvent{Window: p.pinchWin.w, Kind: GesturePinchUpdate, X: x, Y: y,
		Scale: p.scale, Rotation: p.rotation, Fingers: 2, Mods: b.mods}
	if phase&(phaseEnded|phaseCancelled) != 0 {
		*active = false
		if p.magnify || p.rotate {
			return
		}
		e.Kind, e.Cancelled = GesturePinchEnd, phase&phaseCancelled != 0
		p.pinchWin = nil
	}
	b.app.push(e)
}

// touchWindowClosed forgets the pen and a pinch on a closing window.
func (b *cocoaBackend) touchWindowClosed(cw *cocoaWindow) {
	if b.pen.win == cw {
		b.pen.win, b.pen.down = nil, false
	}
	if b.pen.pinchWin == cw {
		b.pen.pinchWin, b.pen.magnify, b.pen.rotate = nil, false, false
	}
}
