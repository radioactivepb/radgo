//go:build darwin

package window

import (
	"maps"
	"math"
	"runtime"
	"slices"
	"strings"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/ffi"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// Drags inside the app on macOS (#107, #123).
//
// AppKit's drag session holds up the app's loop until the button is
// released (dnd_darwin.go), so no window of the app could show or say
// where it takes a drag that AppKit runs. A drag from one of our windows
// therefore starts here: the backend follows the pointer itself, as the
// X11 backend does. AppKit keeps sending the drag's mouse events to the
// window that had the press, and the window under the pointer gets the
// DropEvents.
//
// A drag that another application could take is given to AppKit once the
// pointer rests over none of our windows, or the button goes up there
// (shareOwnDrag, giveToAppKit), and taken back when it returns (takeBack).
// The app stands still in between. A drag whose types no other application
// knows, such as package widget's drag of a dock panel, never leaves the
// app.
//
// The app answers a DropEnter or DropMove with AcceptDrop after wait has
// returned, so a release only marks the drag as over, and the drop is
// decided when the app has handled the last DropMove, usually at the
// next wait (finishOwnDrag).

// ownDrag is a drag inside the app.
type ownDrag struct {
	src      *cocoaWindow // nil when it was closed during AppKit's part
	data     map[string][]byte
	offer    map[string][]byte // data as our windows are offered it
	private  bool              // not for AppKit
	picture  dragPictureWindow
	over     *cocoaWindow // the window under the pointer, or nil
	x, y     float64      // where in over's content
	accepted string       // the type over takes, "" for none
	mods     Mods         // held at the pointer
	at       darwin.Point // the pointer, in AppKit's screen coordinates
	// restAt is when AppKit gets the drag unless the pointer moves on from
	// restPos, zero while it is not outside the app's windows.
	restAt  time.Time
	restPos darwin.Point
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

// ownOffer returns data as the app's windows are offered it: under the
// names a drag from another application has. Text comes as
// text/plain;charset=utf-8, whichever way StartDrag was given it.
func ownOffer(data map[string][]byte) map[string][]byte {
	offer := maps.Clone(data)
	for _, m := range byCanonicalName(data) {
		if name := pasteboardMime(mimePasteboardType(m)); name != "" {
			if _, ok := offer[name]; !ok {
				offer[name] = data[m]
			}
		}
	}
	return offer
}

// eventPoint is where mouse event ev was, in screen coordinates.
func eventPoint(ev darwin.ID) darwin.Point {
	sp := ev.SendPoint("locationInWindow")
	if win := ev.Send("window"); win != 0 {
		sp = win.SendPoint("convertPointToScreen:", sp)
	}
	return sp
}

// startOwnDrag starts a drag from cw, where the left button is held; as
// with AppKit's drags, no other button drags.
//
// A busy app gets a drag's move and its release together. When it answers
// the move with StartDrag the button is up, though the app does not know
// it: such a drag is dropped where the button went up, on a window of this
// app or on nothing (startLateDrag). AppKit cannot take it any more (#172).
func (b *cocoaBackend) startOwnDrag(cw *cocoaWindow, data map[string][]byte) bool {
	if b.dnd.out != nil {
		return false // AppKit has one of ours
	}
	if !slices.Contains(cw.held, ButtonLeft) && b.buttonsDown(0)&1 == 0 {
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
	o := &ownDrag{src: cw, data: data, offer: ownOffer(data), private: onlyOurs(data)}
	o.picture.open(data, sp)
	b.dnd.own = o
	b.moveOwnDrag(sp, b.mods)
	b.shareOwnDrag()
	return true
}

// startLateDrag starts a drag from cw and drops it where up is, a release
// the app has not been given yet (dnd_late.go).
func (b *cocoaBackend) startLateDrag(cw *cocoaWindow, data map[string][]byte, up *release[darwin.Point]) bool {
	if b.dnd.out != nil {
		return false // AppKit has one of ours
	}
	up.drag = false
	b.dropOwnDrag()
	if cocoaDebug {
		println("radui dnd: drag started after its release")
	}
	b.dnd.own = &ownDrag{src: cw, data: data, offer: ownOffer(data)}
	b.moveOwnDrag(up.at, b.mods)
	b.endOwnDrag(DragEndDropped)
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

// clearOwnDrag forgets the drag inside the app.
func (b *cocoaBackend) clearOwnDrag() {
	if o := b.dnd.own; o != nil {
		o.picture.close()
		b.dnd.own = nil
	}
}

// dragRest is how long the pointer has to stay where it is before AppKit
// gets the drag. AppKit loses mouse events that come while its session
// starts: it then drops at an earlier place, or misses the release and
// holds up the app until the next one (#226). A moving pointer sends an
// event at least every 17 ms or so. A variable for tests.
var dragRest = 30 * time.Millisecond

// shareOwnDrag has the drag given to AppKit, by shareAtRest or at the
// release, if the pointer is over none of the app's windows and other
// applications could take it. The app's title bars, popups and panels
// count as its windows: they take no drops, but the pointer is still in
// the app.
func (b *cocoaBackend) shareOwnDrag() {
	o := b.dnd.own
	switch {
	case !b.dragOutside():
		o.restAt = time.Time{}
		return
	case o.restAt.IsZero() || o.at != o.restPos: // not so for a change of pressure
		o.restAt, o.restPos = time.Now().Add(dragRest), o.at
	}
	b.shareAtRest()
}

// dragOutside reports whether the drag inside the app is where only
// another application could take it.
func (b *cocoaBackend) dragOutside() bool {
	o := b.dnd.own
	if o.private || o.over != nil {
		return false
	}
	n := windowNumberAt(o.at)
	return n <= 0 || b.nsapp.Send("windowWithWindowNumber:", n) == 0
}

// shareAtRest gives the drag to AppKit if the pointer has rested outside
// the app's windows. wait calls it when that is due.
func (b *cocoaBackend) shareAtRest() {
	o := b.dnd.own
	if o == nil || o.end != DragEndUnknown || o.restAt.IsZero() || time.Now().Before(o.restAt) {
		return
	}
	o.restAt = time.Time{} // the next move sets it again
	b.giveToAppKit()
}

// shareAtRelease gives the drag to AppKit if ev, the release, came outside
// the app's windows before the pointer had rested there. AppKit finds the
// release in the queue and drops at once.
func (b *cocoaBackend) shareAtRelease(ev darwin.ID) bool {
	if !b.dragOutside() {
		return false
	}
	b.dnd.own.restAt = time.Time{}
	b.nsapp.Send("postEvent:atStart:", ev, true)
	if b.giveToAppKit() {
		return true
	}
	b.nextLeftUp() // ev again
	return false
}

// watchNumber is the event number of the mouse-ups of watchRelease. The
// window server counts up from 0.
const watchNumber = -226

// watchRelease posts a left mouse-up when the button has been up for a
// moment and AppKit's session goes on: it missed the release (#226). A
// session that did not miss it leaves this one in the queue, where
// dropWatchedUps takes it out. stop ends the watch; nothing is posted
// after it returned.
func (b *cocoaBackend) watchRelease() (stop func()) {
	const (
		tick  = 20 * time.Millisecond
		wait  = 8  // ticks until the first one
		again = 50 // and until the next, should that be missed too
		most  = 4  // the end of the session may be known here only later
	)
	quit, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		t := time.NewTicker(tick)
		defer t.Stop()
		var at darwin.Point // of the release
		up := false
		for left, posts := wait, 0; posts < most; {
			select {
			case <-quit:
				return
			case <-t.C:
			}
			if leftDown() {
				left, up = wait, false
				continue
			}
			if !up {
				up, at = true, darwin.Class("NSEvent").SendPoint("mouseLocation")
			}
			if left--; left > 0 {
				continue
			}
			left = again
			posts++
			b.dnd.watched.Add(1)
			if cocoaDebug {
				println("radui dnd: AppKit missed the release")
			}
			pool := darwin.PoolPush()
			b.nsapp.Send("postEvent:atStart:", watchedUp(at), false)
			darwin.PoolPop(pool)
		}
	}()
	return func() {
		close(quit)
		<-done
	}
}

// dropWatchedUps takes the mouse-ups of watchRelease out of the queue: they
// would count as a release to come (buttonsDown).
func (b *cocoaBackend) dropWatchedUps() {
	for {
		up := b.peekLeftUp()
		if up == 0 || int(up.SendUint("eventNumber")) != watchNumber {
			return // ownDragEvent drops one behind a real one
		}
		b.nextLeftUp()
	}
}

// watchedUp returns a left mouse-up at screen point at.
func watchedUp(at darwin.Point) darwin.ID {
	return darwin.Class("NSEvent").Send("mouseEventWithType:location:modifierFlags:timestamp:windowNumber:context:eventNumber:clickCount:pressure:",
		uint64(evLeftUp), at, uint64(0),
		darwin.Class("NSProcessInfo").Send("processInfo").SendFloat("systemUptime"), 0, darwin.ID(0), watchNumber, 1, 0.0)
}

// leftDown reports whether the left button is down, for the hardware or
// for the session: a remote desktop may press it in the session only.
func leftDown() bool {
	fn := darwin.Func("CGEventSourceButtonState")
	if fn == 0 {
		return true // never known to be up
	}
	const (
		combinedSessionState = 0 // kCGEventSourceStateCombinedSessionState
		hidSystemState       = 1 // kCGEventSourceStateHIDSystemState
	)
	for _, state := range []uintptr{combinedSessionState, hidSystemState} {
		if f := new(ffi.Frame).Int(state).Int(0); f.Call(fn) == nil && f.R0&0xff != 0 {
			return true
		}
	}
	return false
}

const keyEscape = 0x35 // the key code of Escape

// ownDragEvent handles event ev of type typ for a drag inside the app
// and reports whether it was one of the drag's.
func (b *cocoaBackend) ownDragEvent(ev darwin.ID, typ uint64) bool {
	if typ == evKeyDown && isOurEscape(ev) {
		return true // too late for the session it was to end
	}
	if typ == evLeftUp && int(ev.SendUint("eventNumber")) == watchNumber {
		return true // the session saw the real one after all
	}
	if b.dnd.out != nil {
		switch typ {
		case evLeftDragged, evLeftUp:
			// Does the drag come back with this event?
			b.dnd.inEvent = typ == evLeftUp
			b.drainStub()
			b.dnd.inEvent = false
		case evMouseMoved, evMouseEntered, evMouseExited:
			b.drainStub() // is the drag over?
		case evLeftDown:
			b.drainStub()
			if b.dnd.out != nil {
				b.abandonSession() // a new press: the drag is over
			}
		}
	}
	if b.dnd.escHeld && (typ == evKeyDown || typ == evKeyUp) && ev.SendUint("keyCode") == keyEscape {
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
	if o == nil && b.dnd.out != nil {
		switch typ {
		case evLeftDragged, evMouseEntered, evMouseExited:
			// AppKit has the drag, and the pointer with it, though its
			// session has not begun or is over but not reported yet.
			b.nsapp.Send("sendEvent:", ev)
			return true
		}
	}
	if o == nil || o.end != DragEndUnknown {
		return false
	}
	switch typ {
	case evLeftDragged, evLeftUp:
		b.moveOwnDrag(eventPoint(ev), modsFromFlags(ev.SendUint("modifierFlags")))
		if typ == evLeftUp && b.shareAtRelease(ev) {
			return true
		}
		b.nsapp.Send("sendEvent:", ev) // AppKit saw the press
		if typ == evLeftUp {
			b.endOwnDrag(DragEndDropped)
		} else {
			b.setLastMouse(ev)
			b.shareOwnDrag()
		}
		return true
	case evFlagsChanged:
		b.moveOwnDrag(o.at, modsFromFlags(ev.SendUint("modifierFlags"))) // the key is the app's too
	case evMouseEntered, evMouseExited:
		// The drag has the pointer: it is not back in the window.
		b.nsapp.Send("sendEvent:", ev)
		return true
	case evMouseMoved, evLeftDown:
		if typ == evLeftDown || b.buttonsDown(0)&1 == 0 {
			b.endOwnDrag(DragEndCancelled) // the release went elsewhere
		}
	case evKeyDown:
		// A repeat is of a press the app saw before the drag.
		if ev.SendUint("keyCode") == keyEscape && !ev.SendBool("isARepeat") {
			b.endOwnDrag(DragEndCancelled)
			b.dnd.escHeld = true
			return true
		}
	case evRightDown, evRightDragged, evOtherDown, evOtherDragged:
		// Another button while dragging: not the app's. Its release goes
		// on, for a window that had the press before the drag.
		if b.buttonsDown(0)&1 != 0 {
			return true
		}
		b.endOwnDrag(DragEndCancelled)
	case evTabletPoint:
		return true // the pen's pressure, without motion
	}
	return false
}

// moveOwnDrag moves the drag to screen point sp, with mods held, and tells
// the windows it leaves, enters or moves over.
func (b *cocoaBackend) moveOwnDrag(sp darwin.Point, mods Mods) {
	o := b.dnd.own
	changed := mods != o.mods
	o.at, o.mods = sp, mods
	o.picture.move(sp)
	over, x, y := b.dropWindowAt(sp)
	switch {
	case over != o.over:
		o.leave()
		if over != nil {
			o.enter(over, x, y)
		}
	case over != nil && (x != o.x || y != o.y || changed):
		o.x, o.y = x, y
		b.app.push(DropEvent{Window: over.w, Kind: DropMove, X: x, Y: y, Mods: mods, ModsKnown: true})
	}
}

// windowNumberAt returns the number of the window, of any application, at
// screen point sp. It looks through windows that ignore the mouse, such
// as the drag's picture.
func windowNumberAt(sp darwin.Point) int {
	return int(darwin.Class("NSWindow").SendUint("windowNumberAtPoint:belowWindowWithWindowNumber:", sp, 0))
}

// dropWindowAt returns the app's window whose content is at screen point
// sp with no other window over it, and the point in it; nil for none.
// Popups take no drops, as they do not from AppKit.
func (b *cocoaBackend) dropWindowAt(sp darwin.Point) (cw *cocoaWindow, x, y float64) {
	n := windowNumberAt(sp)
	for _, cw := range b.windows {
		if cw.parent == nil && int(cw.win.SendUint("windowNumber")) == n {
			if x, y, inside := cw.screenPos(sp); inside {
				return cw, x, y
			}
		}
	}
	return nil, 0, 0
}

// enter tells window cw that the drag is over it.
func (o *ownDrag) enter(cw *cocoaWindow, x, y float64) {
	if cocoaDebug {
		println("radui dnd: over window", cw.win.Send("title").GoString())
	}
	o.over, o.x, o.y = cw, x, y
	cw.b.app.push(DropEvent{Window: cw.w, Kind: DropEnter, X: x, Y: y, Mimes: slices.Sorted(maps.Keys(o.offer)), Mods: o.mods, ModsKnown: true})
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
	if _, offered := o.offer[mime]; !offered {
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
	pool := darwin.PoolPush()
	defer darwin.PoolPop(pool)
	b.clearOwnDrag()
	end := DragEndEvent{Kind: o.end}
	if o.end == DragEndDropped && o.over != nil && o.accepted != "" {
		end.Action = DragCopy
		b.app.push(DropEvent{Window: o.over.w, Kind: DropDrop, X: o.x, Y: o.y, Mime: o.accepted, Data: slices.Clone(o.offer[o.accepted]), Action: DragCopy, Mods: o.mods, ModsKnown: true})
	} else {
		o.leave()
	}
	if ph, ok := primaryScreenHeight(); ok {
		end.ScreenX, end.ScreenY = int(math.Round(o.at.X)), int(math.Round(ph-o.at.Y))
		end.ScreenKnown = true
	}
	if cocoaDebug {
		println("radui dnd: ended,", end.Kind.String()+", taken", end.Action != DragNone)
	}
	if o.src != nil {
		end.Window = o.src.w
		b.app.push(end)
	}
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
		b.clearOwnDrag()
	}
}

// dragPictureWindow shows the picture of a drag inside the app at the
// pointer, as AppKit does for its own: a window of its own that the mouse
// goes through. The zero value shows nothing.
type dragPictureWindow struct {
	win  darwin.ID
	w, h float64
}

// open shows the picture of data's first item, if it has one, at screen
// point sp.
func (p *dragPictureWindow) open(data map[string][]byte, sp darwin.Point) {
	items := dragItems(data)
	if len(items) == 0 {
		return
	}
	img, w, h := itemPicture(items[0])
	if img == 0 {
		return
	}
	const (
		buffered     = 2   // NSBackingStoreBuffered
		popUpMenu    = 101 // NSPopUpMenuWindowLevel
		scaleUpDown  = 3   // NSImageScaleProportionallyUpOrDown
		pictureAlpha = 0.8
	)
	size := darwin.Rect{Size: darwin.Size{W: w, H: h}}
	win := darwin.Class("NSWindow").Send("alloc").Send("initWithContentRect:styleMask:backing:defer:",
		size, uint64(0), uint64(buffered), false)
	if win == 0 {
		return
	}
	win.Send("setReleasedWhenClosed:", false)
	win.Send("setIgnoresMouseEvents:", true)
	win.Send("setOpaque:", false)
	win.Send("setBackgroundColor:", darwin.Class("NSColor").Send("clearColor"))
	win.Send("setHasShadow:", false)
	win.Send("setAlphaValue:", pictureAlpha)
	win.Send("setLevel:", int64(popUpMenu))
	view := darwin.Class("NSImageView").Send("alloc").Send("initWithFrame:", size).Send("autorelease")
	view.Send("setImageScaling:", uint64(scaleUpDown))
	view.Send("setImage:", img)
	win.Send("setContentView:", view)
	p.win, p.w, p.h = win, w, h
	p.move(sp)
	win.Send("orderFrontRegardless")
}

func (p *dragPictureWindow) move(sp darwin.Point) {
	if p.win != 0 {
		p.win.Send("setFrameOrigin:", darwin.Point{X: sp.X - p.w/2, Y: sp.Y - p.h/2})
	}
}

func (p *dragPictureWindow) close() {
	if p.win != 0 {
		p.win.Send("close")
		p.win.Release()
		p.win = 0
	}
}
