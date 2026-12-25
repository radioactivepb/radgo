package widget

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Touch input (#188). The window reports the first finger as the
// pointer too (window.TouchEvent), so a tap is a click everywhere. On
// top of that the Root:
//
//   - pans: a finger that moves more than touchSlop scrolls what is
//     under it, as precise scroll events (so every scrolling widget
//     follows the finger), and keeps gliding after it is lifted. The
//     press the finger started is cancelled (PointerCancel), and the
//     window's emulated pointer events for that finger are dropped.
//     When nothing under the finger scrolls that way, the finger stays
//     a pointer drag (a slider, a text selection).
//   - pinches: two fingers send GestureEvents to the widget under
//     them, as a touchpad pinch does.
//   - long-presses: a finger held still for touchHold is a right click
//     (a context menu).

const (
	touchSlop     = 10                     // logical pixels a finger moves before it pans
	touchHold     = 500 * time.Millisecond // a still finger this long is a right click
	touchFriction = 3.0                    // glide decay, per second
	touchMinGlide = 30.0                   // logical pixels per second below which a glide stops
)

// GestureEvent is a pinch over a widget: from a touchpad
// (window.GestureEvent) or two fingers on a touchscreen. The
// GesturePinchBegin goes to the widget under the pinch's centre and its
// ancestors until one handles it; that widget then gets the rest of the
// pinch, ending with GesturePinchEnd. A pinch no widget takes reaches
// Root.OnEvent as the window's event (only touchpad pinches; a
// two-finger touch pinch no widget takes pans instead).
type GestureEvent struct {
	// Kind is GesturePinchBegin, GesturePinchUpdate or GesturePinchEnd.
	Kind window.GestureKind
	// Pos is the pinch's centre in the receiving widget's coordinates.
	Pos gfx.Point
	// Scale is the size relative to the start (2: fingers twice as far
	// apart), Rotation the turn since the start in degrees clockwise,
	// and Delta how far the centre moved since the previous event.
	Scale    float64
	Rotation float64
	Delta    gfx.Point
	Mods     window.Mods
	// Cancelled is set on a GesturePinchEnd the system cancelled.
	Cancelled bool
}

func (*GestureEvent) isEvent() {}

// rootTouch is the Root's touch state.
type rootTouch struct {
	pts     []touchPt // fingers down, in the order they went down
	primary int       // the finger the window reports as the pointer
	emu     bool      // primary is set
	claimed bool      // primary pans or pinches: its pointer events are dropped
	panning bool
	target  Widget // what the touch went down on
	panner  Widget // the widget that scrolls
	vel     gfx.Point
	lastAt  time.Time
	glide   func() // stops the glide
	hold    func() // cancels the long-press timer
	held    bool   // the long press fired
	afterUp int    // emulated events still to drop after the primary's release
	upPos   gfx.Point
	pinchW  Widget // the widget taking the pinch (touch or touchpad)
	pinchTP bool   // the pinch is the touchpad's
	pinch0  float64
	angle0  float64
	centre  gfx.Point
	// fresh is a finger that went down beside others: if the window
	// emulates it as the pointer (its PointerMove follows at once), the
	// window has no other finger down, so the others on that window
	// lost their TouchUp (#302).
	fresh   touchPt
	freshOn bool
}

type touchPt struct {
	id    int
	pos   gfx.Point // window coordinates
	start gfx.Point
	// win is the window the TouchDown named: the Root's own or a popup
	// layer's; nil from a host that names none (not a *window.Window).
	win *window.Window
}

func (t *rootTouch) find(id int) int {
	for i, p := range t.pts {
		if p.id == id {
			return i
		}
	}
	return -1
}

// touchFilter handles TouchEvents and GestureEvents, and drops the
// window's emulated pointer events for a finger that pans or pinches.
// off moves popup coordinates into the window's; positions are turned
// into the Root's pixels with fromHost, as Handle does for the pointer,
// so the touch state and the emulated pointer events it is compared
// with agree under UI zoom (#318). It reports whether Handle is done
// with ev.
func (r *Root) touchFilter(ev window.Event, off gfx.Point) bool {
	t := &r.touch
	fresh, freshOn := t.fresh, t.freshOn
	t.freshOn = false // the emulated events come right after the TouchDown
	switch e := ev.(type) {
	case window.TouchEvent:
		r.touchEvent(e, r.fromHost(e.X, e.Y, off))
		if r.OnEvent != nil {
			r.OnEvent(ev)
		}
		return true
	case window.GestureEvent:
		used := r.touchpadGesture(e, r.fromHost(e.X, e.Y, off))
		if !used && r.OnEvent != nil {
			r.OnEvent(ev)
		}
		return true
	case window.PointerEvent:
		p := r.fromHost(e.X, e.Y, off)
		if freshOn && e.Kind == window.PointerMove && e.Window == fresh.win && p == fresh.pos {
			r.touchRestart(fresh)
			return false
		}
		if t.afterUp > 0 && e.Kind == window.PointerLeave && t.upPos == p {
			// The leave goes through: the press is cancelled already,
			// and hover must not stay where the finger was (#306).
			t.afterUp = 0
			return false
		}
		t.afterUp = 0
		return e.Kind == window.PointerMove && r.touchEmulated(p)
	case window.ButtonEvent:
		p := r.fromHost(e.X, e.Y, off)
		if t.afterUp == 2 && !e.Pressed && e.Button == window.ButtonLeft && t.upPos == p {
			t.afterUp = 1
			return true
		}
		t.afterUp = 0
		return e.Button == window.ButtonLeft && r.touchEmulated(p)
	}
	return false
}

// touchEmulated reports whether a pointer move or left button event at
// p is the window's emulation of a claimed primary finger, to be
// dropped: the finger is where the event is. Events elsewhere (the
// mouse) always go through, so touch state the window never ended
// cannot take the mouse away (#302).
func (r *Root) touchEmulated(p gfx.Point) bool {
	t := &r.touch
	if !t.claimed || !t.emu {
		return false
	}
	i := t.find(t.primary)
	return i >= 0 && t.pts[i].pos == p
}

// touchHeld reports whether a finger that pans or pinches has the
// pointer: its pointer moves are dropped, so r.pointer is where it went
// down, and what scrolls there is not under it. The hover stays as it is
// until the finger's PointerLeave.
func (r *Root) touchHeld() bool { return r.touch.emu && r.touch.claimed }

// touchRestart starts the touch again from finger f alone: the window
// emulates f as the pointer, so it has no other finger down, and the
// fingers the Root still holds on f's window lost their TouchUp (their
// window closed under them, say). They are dropped as cancelled (#302).
func (r *Root) touchRestart(f touchPt) {
	t := &r.touch
	wasPinch := len(t.pts) >= 2
	keep := t.pts[:0]
	for _, p := range t.pts {
		if p.id == f.id || p.win != f.win {
			keep = append(keep, p)
		}
	}
	t.pts = keep
	if wasPinch && len(t.pts) < 2 {
		r.touchPinchEnd(true)
	}
	if len(t.pts) != 1 {
		return // fingers on other windows are still down
	}
	r.claimTouch() // cancels the lost finger's press, if any
	r.cancelHold()
	r.stopGlide()
	t.primary, t.emu, t.claimed, t.panning, t.held = f.id, true, false, false, false
	t.target, t.panner, t.vel, t.lastAt = r.hitTest(f.pos), nil, gfx.Point{}, r.now()
	t.afterUp = 0
	id := f.id
	t.hold = r.After(touchHold, func() { r.longPress(id) })
}

// touchPrune drops fingers on popup windows that are gone: such a
// window reports nothing more about them (#302).
func (r *Root) touchPrune() {
	t := &r.touch
	h, ok := r.host.(*window.Window)
	if !ok {
		return // no popup windows: every finger is on the Root's own
	}
	for i := len(t.pts) - 1; i >= 0; i-- {
		w := t.pts[i].win
		if w == nil || w == h || r.layerOfWindow(w) != nil {
			continue
		}
		r.touchEvent(window.TouchEvent{Kind: window.TouchCancel, ID: t.pts[i].id, Window: w}, t.pts[i].pos)
	}
}

func (r *Root) touchEvent(e window.TouchEvent, p gfx.Point) {
	t := &r.touch
	i := t.find(e.ID)
	switch e.Kind {
	case window.TouchDown:
		r.touchPrune()
		if i = t.find(e.ID); i >= 0 {
			return
		}
		r.stopGlide()
		t.pts = append(t.pts, touchPt{id: e.ID, pos: p, start: p, win: e.Window})
		switch len(t.pts) {
		case 1:
			t.primary, t.emu, t.claimed, t.panning, t.held = e.ID, true, false, false, false
			t.target, t.panner, t.vel, t.lastAt = r.hitTest(p), nil, gfx.Point{}, r.now()
			t.afterUp = 0
			id := e.ID
			t.hold = r.After(touchHold, func() { r.longPress(id) })
		case 2:
			r.cancelHold()
			r.claimTouch()
			r.touchPinchBegin()
		}
		if len(t.pts) > 1 {
			t.fresh, t.freshOn = t.pts[len(t.pts)-1], true
		}
	case window.TouchMove:
		if i < 0 {
			return
		}
		prev := t.pts[i].pos
		t.pts[i].pos = p
		if len(t.pts) >= 2 {
			r.touchPinchUpdate()
			return
		}
		if e.ID != t.primary || t.held {
			return
		}
		if !t.panning {
			d := gfx.Point{X: p.X - t.pts[i].start.X, Y: p.Y - t.pts[i].start.Y}
			if math.Hypot(d.X, d.Y) < touchSlop {
				return
			}
			r.cancelHold()
			if t.claimed { // a pinch's finger left behind: no pan
				return
			}
			// Scroll the whole way from where the finger went down, so
			// the content point under it stays under it.
			if w := r.panStart(t.target, p, d); w != nil {
				t.panning, t.panner = true, w
				r.claimTouch()
			} else if w := panEnd(t.target, d); w != nil {
				t.panning, t.panner = true, w // it pans if the finger turns back
				r.claimTouch()
			} else {
				t.held = true // nothing scrolls: the finger stays a pointer drag
			}
			t.lastAt = r.now()
			return
		}
		d := gfx.Point{X: p.X - prev.X, Y: p.Y - prev.Y}
		r.panBy(d)
		now := r.now()
		if dt := now.Sub(t.lastAt).Seconds(); dt > 0 {
			k := math.Min(1, dt/0.05) // follow the last ~50 ms
			t.vel = gfx.Point{X: t.vel.X + (d.X/dt-t.vel.X)*k, Y: t.vel.Y + (d.Y/dt-t.vel.Y)*k}
		}
		t.lastAt = now
	case window.TouchUp, window.TouchCancel:
		if i < 0 {
			return
		}
		wasPinch := len(t.pts) >= 2
		t.pts = append(t.pts[:i], t.pts[i+1:]...)
		if wasPinch && len(t.pts) == 1 {
			r.touchPinchEnd(e.Kind == window.TouchCancel)
		}
		if e.ID == t.primary && t.emu {
			r.cancelHold()
			if e.Kind == window.TouchCancel {
				// The system took the finger over: cancel its press
				// rather than let the emulated release click.
				r.claimTouch()
			}
			if t.claimed {
				t.afterUp, t.upPos = 2, p // drop the window's release and leave
			}
			if t.panning && e.Kind == window.TouchUp && r.now().Sub(t.lastAt) < 100*time.Millisecond {
				r.startGlide()
			}
			t.emu, t.panning = false, false
		}
		if len(t.pts) == 0 {
			t.claimed, t.target = false, nil
		}
	}
}

// claimTouch takes the primary finger away from the pointer: the press
// it started is cancelled, as is a drag it started (BeginDrag), and its
// emulated pointer events are dropped from now on.
func (r *Root) claimTouch() {
	t := &r.touch
	if t.claimed {
		return
	}
	t.claimed = true
	if !t.emu {
		return
	}
	r.buttons = 0
	if c := r.capture; c != nil {
		r.capture = nil
		c.Event(&PointerEvent{Kind: PointerCancel})
		c.WidgetBase().pressed = false
		c.WidgetBase().Invalidate()
	}
	r.cancelDrag() // its release would be dropped with the rest
}

// slop is how far the pointer moves with the button held before a press
// becomes a drag. A finger gets as far as it does before it pans, so that
// a swipe starts no drag.
func (r *Root) slop() float64 {
	if r != nil && r.touch.emu {
		return touchSlop
	}
	return dragSlop
}

// touchPanner is implemented by the widgets a finger pans: those that
// scroll their content (not a slider or spin box, whose wheel input
// changes a value).
type touchPanner interface{ pansByTouch() }

func (*ScrollView) pansByTouch() {}
func (*List) pansByTouch()       {}
func (*TextArea) pansByTouch()   {}
func (*CodeEditor) pansByTouch() {}

// panStart scrolls the innermost panning widget at or above w that can
// scroll by a finger's motion d, and returns it, or nil.
func (r *Root) panStart(w Widget, p, d gfx.Point) Widget {
	e := PointerEvent{Kind: PointerScroll, Pos: p, Scroll: gfx.Point{X: -d.X / 10, Y: -d.Y / 10}, Precise: true}
	for ; w != nil; w = w.WidgetBase().parent {
		if _, ok := w.(touchPanner); !ok || w.WidgetBase().Disabled() {
			continue
		}
		if r.pointerEvent(w, e) {
			return w
		}
	}
	return nil
}

// panEnd returns the view that a finger's motion d, up or down on rows or
// tiles that drag, would scroll if it were not at its end already; nil if
// there is none. Such a swipe must not drag the rows: the user pulls at
// the end of a list without looking where it is. Where nothing scrolls up
// or down, and sideways, a finger does drag them; and one on the scroll
// bar drags that.
func panEnd(w Widget, d gfx.Point) Widget {
	if math.Abs(d.Y) < math.Abs(d.X) {
		return nil
	}
	drags := false
	for ; w != nil; w = w.WidgetBase().parent {
		var s *scrollState
		switch v := w.(type) {
		case *List:
			s, drags = &v.s, drags || v.usesDrag() && v.pressRow >= 0
		case *GridView:
			s, drags = &v.s, drags || v.OnDragStart != nil && v.dnd.press >= 0
		case *ScrollView:
			s = &v.s
		}
		if s != nil && drags && s.v && s.content.H > s.view.H && !w.WidgetBase().Disabled() {
			return w
		}
	}
	return nil
}

// panBy scrolls the panning widget with a finger that moved by d.
func (r *Root) panBy(d gfx.Point) bool {
	t := &r.touch
	if t.panner == nil || (d.X == 0 && d.Y == 0) {
		return false
	}
	return r.pointerEvent(t.panner, PointerEvent{Kind: PointerScroll, Pos: r.pointer,
		Scroll: gfx.Point{X: -d.X / 10, Y: -d.Y / 10}, Precise: true})
}

// startGlide keeps a lifted finger's pan going, slowing down.
func (r *Root) startGlide() {
	t := &r.touch
	if math.Hypot(t.vel.X, t.vel.Y) < touchMinGlide*3 {
		return
	}
	last := r.now()
	t.glide = r.Animate(func(now time.Time) bool {
		dt := now.Sub(last).Seconds()
		last = now
		if dt <= 0 {
			return true
		}
		d := gfx.Point{X: t.vel.X * dt, Y: t.vel.Y * dt}
		k := math.Exp(-touchFriction * dt)
		t.vel = gfx.Point{X: t.vel.X * k, Y: t.vel.Y * k}
		if !r.panBy(d) || math.Hypot(t.vel.X, t.vel.Y) < touchMinGlide {
			t.glide, t.panner = nil, nil
			return false
		}
		return true
	})
}

func (r *Root) stopGlide() {
	if t := &r.touch; t.glide != nil {
		t.glide()
		t.glide = nil
	}
}

func (r *Root) cancelHold() {
	if t := &r.touch; t.hold != nil {
		t.hold()
		t.hold = nil
	}
}

// longPress is a finger held still: a right click where it is.
func (r *Root) longPress(id int) {
	t := &r.touch
	t.hold = nil
	i := t.find(id)
	if i < 0 || len(t.pts) != 1 || t.panning || t.claimed || !t.emu || t.primary != id {
		return
	}
	r.claimTouch()
	t.held = true
	p := t.pts[i].pos
	r.button(p, window.ButtonRight, true)
	r.button(p, window.ButtonRight, false)
}

// touchForget drops references to w, which is leaving the tree.
func (r *Root) touchForget(w Widget) {
	t := &r.touch
	if t.target == w {
		t.target = nil
	}
	if t.panner == w {
		r.stopGlide()
		t.panner = nil
	}
	if t.pinchW == w {
		t.pinchW = nil
	}
}

// --- pinches ---

func (r *Root) twoFingers() (centre gfx.Point, dist, angle float64) {
	a, b := r.touch.pts[0].pos, r.touch.pts[1].pos
	centre = gfx.Point{X: (a.X + b.X) / 2, Y: (a.Y + b.Y) / 2}
	return centre, math.Hypot(b.X-a.X, b.Y-a.Y), math.Atan2(b.Y-a.Y, b.X-a.X) * 180 / math.Pi
}

func (r *Root) touchPinchBegin() {
	t := &r.touch
	if t.pinchW != nil && t.pinchTP {
		return // a touchpad pinch is going on
	}
	t.panning = false
	c, d, a := r.twoFingers()
	t.pinch0, t.angle0, t.centre = max(d, 1), a, c
	t.pinchW, t.pinchTP = r.gestureBubble(r.hitTest(c), GestureEvent{Kind: window.GesturePinchBegin, Pos: c, Scale: 1}), false
	if t.pinchW == nil {
		// Nothing zooms: the two fingers pan what is under them.
		t.target, t.panner = r.hitTest(c), nil
	}
}

func (r *Root) touchPinchUpdate() {
	t := &r.touch
	c, d, a := r.twoFingers()
	delta := gfx.Point{X: c.X - t.centre.X, Y: c.Y - t.centre.Y}
	t.centre = c
	if t.pinchTP {
		return
	}
	if t.pinchW == nil {
		if t.panner == nil {
			if w := r.panStart(t.target, c, delta); w != nil {
				t.panner = w
			}
			return
		}
		r.panBy(delta)
		return
	}
	rot := math.Remainder(a-t.angle0, 360)
	r.gestureTo(t.pinchW, GestureEvent{Kind: window.GesturePinchUpdate, Pos: c, Scale: d / t.pinch0, Rotation: rot, Delta: delta})
}

func (r *Root) touchPinchEnd(cancelled bool) {
	t := &r.touch
	if t.pinchTP {
		return
	}
	if w := t.pinchW; w != nil {
		t.pinchW = nil
		r.gestureTo(w, GestureEvent{Kind: window.GesturePinchEnd, Pos: t.centre, Scale: 1, Cancelled: cancelled})
	}
	t.panner = nil
}

// touchpadGesture handles a window.GestureEvent, and reports whether a
// widget used it.
func (r *Root) touchpadGesture(e window.GestureEvent, p gfx.Point) bool {
	t := &r.touch
	r.mods = e.Mods
	// The fingers' movement is in the host's pixels: divided by the
	// zoom the content follows them 1:1, as for precise scrolling.
	z := r.zoom()
	ge := GestureEvent{Kind: e.Kind, Pos: p, Scale: e.Scale, Rotation: e.Rotation,
		Delta: gfx.Point{X: e.DX / z, Y: e.DY / z}, Mods: e.Mods, Cancelled: e.Cancelled}
	switch e.Kind {
	case window.GesturePinchBegin:
		r.stopGlide()
		if t.pinchW != nil && !t.pinchTP {
			return false // two fingers on the screen are pinching
		}
		t.pinchW = r.gestureBubble(r.hitTest(p), ge)
		t.pinchTP = t.pinchW != nil
		return t.pinchTP
	case window.GesturePinchUpdate:
		if t.pinchTP && t.pinchW != nil {
			r.gestureTo(t.pinchW, ge)
			return true
		}
	case window.GesturePinchEnd:
		if t.pinchTP {
			w := t.pinchW
			t.pinchW, t.pinchTP = nil, false
			if w != nil {
				r.gestureTo(w, ge)
			}
			return true
		}
	case window.GestureHoldBegin:
		r.stopGlide() // fingers resting on the touchpad stop a glide
	}
	return false
}

// gestureTo sends e (Pos in window coordinates) to w.
func (r *Root) gestureTo(w Widget, e GestureEvent) bool {
	e.Pos = w.WidgetBase().ToLocal(e.Pos)
	if e.Mods == 0 {
		e.Mods = r.mods
	}
	return w.Event(&e)
}

// gestureBubble sends e to w and its ancestors until one handles it, and
// returns that widget.
func (r *Root) gestureBubble(w Widget, e GestureEvent) Widget {
	for ; w != nil; w = w.WidgetBase().parent {
		if w.WidgetBase().Disabled() {
			continue
		}
		if r.gestureTo(w, e) {
			return w
		}
	}
	return nil
}
