//go:build darwin

package window

import (
	"maps"
	"math"
	"slices"
	"strings"

	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Drags inside the app on macOS (#107).
//
// A drag whose types no other application knows, such as package
// widget's drag of a dock panel, can only end on a window of this app or
// nowhere. It is not given to AppKit, whose drag session would hold up
// the app's loop until the button is released (dnd_darwin.go), so that
// no window could show or say where it takes the drag. Instead the
// backend follows the pointer itself, as the X11 backend does: AppKit
// keeps sending the drag's mouse events to the window that had the
// press, and the window under the pointer gets the DropEvents.
//
// The app answers a DropEnter or DropMove with AcceptDrop after wait has
// returned, so a release only marks the drag as over, and the drop is
// decided when the app has handled the last DropMove, usually at the
// next wait (finishOwnDrag).

// ownDrag is a drag inside the app.
type ownDrag struct {
	src      *cocoaWindow
	data     map[string][]byte
	over     *cocoaWindow // the window under the pointer, or nil
	x, y     float64      // where in over's content
	accepted string       // the type over takes, "" for none
	at       darwin.Point // the pointer, in AppKit's screen coordinates
	// end is set once the button was released or the drag cancelled:
	// the drag ends when the app has handled the events up to seq.
	end DragEndKind
	seq uint64
}

// onlyOurs reports whether data has only types that no application on
// this Mac declares: AppKit makes up a "dyn." identifier for those.
func onlyOurs(data map[string][]byte) bool {
	for m := range data {
		if t := mimePasteboardType(m); t != "" && !strings.HasPrefix(t, "dyn.") {
			return false
		}
	}
	return true
}

// startOwnDrag starts a drag inside the app from cw, where the left
// button is held; as with AppKit's drags, no other button drags.
func (b *cocoaBackend) startOwnDrag(cw *cocoaWindow, data map[string][]byte) bool {
	if !slices.Contains(cw.held, ButtonLeft) && !leftButtonDown() {
		return false // released already
	}
	b.dropOwnDrag()
	if cocoaDebug {
		println("radui dnd: drag inside the app started,", strings.Join(slices.Sorted(maps.Keys(data)), " "))
	}
	// The drag takes the pointer: what the app thought was held is
	// released, and the pointer leaves, as on X11.
	sp := darwin.Class("NSEvent").SendPoint("mouseLocation")
	x, y, _ := cw.screenPos(sp)
	for _, h := range slices.Backward(cw.held) {
		b.app.push(ButtonEvent{cw.w, h, false, x, y, b.mods})
	}
	cw.held = cw.held[:0]
	if p := &b.pen; p.down && p.win == cw {
		p.down = false
		b.app.push(PenEvent{Window: cw.w, Kind: PenUp, X: x, Y: y, Eraser: p.eraser, Mods: b.mods})
	}
	b.penLeave()
	cw.leave()
	b.dnd.own = &ownDrag{src: cw, data: data}
	b.moveOwnDrag(sp)
	return true
}

// dropOwnDrag ends the drag inside the app, if any, as another begins:
// its release never came, or was not handled yet.
func (b *cocoaBackend) dropOwnDrag() {
	if o := b.dnd.own; o != nil {
		if o.end == DragEndUnknown {
			o.end = DragEndCancelled
		}
		o.seq = 0
		b.finishOwnDrag()
	}
}

func leftButtonDown() bool {
	return darwin.Class("NSEvent").SendUint("pressedMouseButtons")&1 != 0
}

// ownDragEvent handles event ev of type typ for a drag inside the app
// and reports whether it was one of the drag's.
func (b *cocoaBackend) ownDragEvent(ev darwin.ID, typ uint64) bool {
	const escape = 0x35 // its key code
	if b.dnd.escHeld && (typ == evKeyDown || typ == evKeyUp) && ev.SendUint("keyCode") == escape {
		// The press that cancelled a drag is not the app's, nor are its
		// repeats and its release.
		if typ == evKeyUp || !ev.SendBool("isARepeat") {
			b.dnd.escHeld = false
		}
		if typ == evKeyUp || b.dnd.escHeld {
			return true
		}
	}
	o := b.dnd.own
	if o == nil || o.end != DragEndUnknown {
		return false
	}
	switch typ {
	case evLeftDragged, evLeftUp:
		sp := ev.SendPoint("locationInWindow")
		if win := ev.Send("window"); win != 0 {
			sp = win.SendPoint("convertPointToScreen:", sp)
		}
		b.moveOwnDrag(sp)
		if typ == evLeftUp {
			b.endOwnDrag(DragEndDropped)
		}
		b.nsapp.Send("sendEvent:", ev) // AppKit saw the press
		return true
	case evMouseMoved, evLeftDown:
		if !leftButtonDown() || typ == evLeftDown {
			b.endOwnDrag(DragEndCancelled) // the release went elsewhere
		}
	case evKeyDown:
		// A repeat is of a press the app saw before the drag.
		if ev.SendUint("keyCode") == escape && !ev.SendBool("isARepeat") {
			b.endOwnDrag(DragEndCancelled)
			b.dnd.escHeld = true
			return true
		}
	case evRightDown, evRightDragged, evOtherDown, evOtherDragged:
		// Another button while dragging: not the app's. Its release goes
		// on, for a window that had the press before the drag.
		if leftButtonDown() {
			return true
		}
		b.endOwnDrag(DragEndCancelled)
	case evTabletPoint:
		return true // the pen's pressure, without motion
	}
	return false
}

// moveOwnDrag moves the drag to screen point sp and tells the windows it
// leaves, enters or moves over.
func (b *cocoaBackend) moveOwnDrag(sp darwin.Point) {
	o := b.dnd.own
	o.at = sp
	over, x, y := b.dropWindowAt(sp)
	switch {
	case over != o.over:
		o.leave()
		o.over, o.x, o.y = over, x, y
		if over != nil {
			if cocoaDebug {
				println("radui dnd: over window", over.win.Send("title").GoString())
			}
			b.app.push(DropEvent{Window: over.w, Kind: DropEnter, X: x, Y: y, Mimes: slices.Sorted(maps.Keys(o.data))})
		}
	case over != nil && (x != o.x || y != o.y):
		o.x, o.y = x, y
		b.app.push(DropEvent{Window: over.w, Kind: DropMove, X: x, Y: y})
	}
}

// dropWindowAt returns the app's window whose content is at screen point
// sp with no other window over it, and the point in it; nil for none.
// Popups take no drops, as they do not from AppKit.
func (b *cocoaBackend) dropWindowAt(sp darwin.Point) (cw *cocoaWindow, x, y float64) {
	n := darwin.Class("NSWindow").SendUint("windowNumberAtPoint:belowWindowWithWindowNumber:", sp, 0)
	for _, cw := range b.windows {
		if cw.parent == nil && cw.win.SendUint("windowNumber") == n {
			if x, y, inside := cw.screenPos(sp); inside {
				return cw, x, y
			}
		}
	}
	return nil, 0, 0
}

// leave tells the window under the drag that it left.
func (o *ownDrag) leave() {
	if o.over != nil {
		o.over.b.app.push(DropEvent{Window: o.over.w, Kind: DropLeave, X: o.x, Y: o.y})
	}
	o.over, o.accepted = nil, ""
}

// accept sets the type window cw takes, as Window.AcceptDrop says.
func (o *ownDrag) accept(cw *cocoaWindow, mime string) {
	if o.over != cw {
		return
	}
	if _, offered := o.data[mime]; !offered {
		mime = ""
	}
	if cocoaDebug && mime != o.accepted {
		println("radui dnd: the window takes", mime)
	}
	o.accepted = mime
}

// endOwnDrag marks the drag as over, for finishOwnDrag.
func (b *cocoaBackend) endOwnDrag(kind DragEndKind) {
	o := b.dnd.own
	o.end, o.seq = kind, b.app.pushed
}

// finishOwnDrag ends a drag that is over once the app has handled its
// last move: the window under it gets the drop, if it accepted one, and
// the source the DragEndEvent. It reports whether it queued events.
func (b *cocoaBackend) finishOwnDrag() bool {
	o := b.dnd.own
	if o == nil || o.end == DragEndUnknown || b.app.handled < o.seq {
		return false
	}
	b.dnd.own = nil
	end := DragEndEvent{Window: o.src.w, Kind: o.end}
	if o.end == DragEndDropped && o.over != nil && o.accepted != "" {
		end.Action = DragCopy
		b.app.push(DropEvent{Window: o.over.w, Kind: DropDrop, X: o.x, Y: o.y, Mime: o.accepted, Data: slices.Clone(o.data[o.accepted])})
	} else {
		o.leave()
	}
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	if ph, ok := primaryScreenHeight(); ok {
		end.ScreenX, end.ScreenY = int(math.Round(o.at.X)), int(math.Round(ph-o.at.Y))
		end.ScreenKnown = true
	}
	if cocoaDebug {
		println("radui dnd: ended,", end.Kind.String()+", taken", end.Action != DragNone)
	}
	b.app.push(end)
	return true
}

// ownDragClosed forgets cw's part in a drag inside the app when it
// closes: the drag is dropped with no DragEndEvent when it came from cw.
func (b *cocoaBackend) ownDragClosed(cw *cocoaWindow) {
	o := b.dnd.own
	if o == nil {
		return
	}
	if o.over == cw {
		o.over, o.accepted = nil, ""
	}
	if o.src == cw {
		o.leave()
		b.dnd.own = nil
	}
}
