package widget

import (
	"math"
	"slices"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget/internal/termhook"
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
//   - holds the press back over what scrolls: a list, a slider or a tab
//     acts as the pointer goes down, so there the press waits until the
//     finger is known not to scroll: until it lifts (a tap) or drags.
//     Widgets that act only on the release (releaseActs) get it at once
//     and show it; those not known to act on the press (pressActs), an
//     app's own too, get it once the finger rests for touchPressDelay.

const (
	touchSlop     = 10                     // logical pixels a finger moves before it pans
	touchHold     = 500 * time.Millisecond // a still finger this long is a right click
	touchFriction = 3.0                    // glide decay, per second
	touchMinGlide = 30.0                   // logical pixels per second below which a glide stops

	touchPressDelay = 150 * time.Millisecond // a finger resting this long presses (holdsPress)
	touchClickSlop  = 16                     // how far apart the two taps of a double tap may land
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
	press   *heldPress // the primary's press, not yet delivered
	drop    bool       // the primary's release is to be dropped: its press was
	halt    bool       // the primary stopped a glide: it presses nothing
	tapping bool       // a held press is being delivered, maybe after the lift
	// The ways the primary drags what it went down on (touchDrags).
	dragX, dragY bool
}

// heldPress is a finger's press held back until it is known not to
// scroll.
type heldPress struct {
	at     gfx.Point
	win    *window.Window
	mods   window.Mods
	target Widget // what was under it when the finger went down
	cancel func() // the touchPressDelay timer, nil for none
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
		if e.Button != window.ButtonLeft {
			return false
		}
		return r.touchEmulated(p) || r.touchButton(e, p)
	}
	return false
}

// touchButton handles the left button event the window emulates for a
// finger that has neither panned nor pinched, and reports whether it
// keeps it from the widgets for now, or for good.
func (r *Root) touchButton(e window.ButtonEvent, p gfx.Point) bool {
	t := &r.touch
	if e.Pressed {
		r.dropPress()
		t.drop = false
		i := t.find(t.primary)
		if !t.emu || i < 0 || t.pts[i].pos != p {
			return false // the mouse
		}
		h := &heldPress{at: p, win: t.pts[i].win, mods: e.Mods, target: r.hitTest(p)}
		if t.halt && r.inLayerOf(h.target) {
			t.drop = true
			return true
		}
		// Nothing scrolls under the finger, or the press closes a menu,
		// which it does at once as anywhere.
		if !holdsPress(t.target) || t.dragX && t.dragY || !r.inLayerOf(h.target) {
			return false
		}
		t.press = h
		// As the press would: no tooltip comes up under the finger.
		r.muteTip(chain(h.target))
		r.hideTooltip()
		if !actsAtOnce(t.target) {
			h.cancel = r.After(touchPressDelay, r.flushPress)
		}
		return true
	}
	if t.emu || t.upPos != p {
		r.dropPress() // the mouse took over
		return false
	}
	r.flushPress() // a tap: the press, then this release
	drop := t.drop
	t.drop = false
	return drop
}

// releaseActs is implemented by the widgets that do nothing until the
// release: a finger's press reaches them at once, so they show it.
type releaseActs interface{ actsOnRelease() }

func (*Button) actsOnRelease()         {}
func (*toggle) actsOnRelease()         {}
func (*Chip) actsOnRelease()           {}
func (*Breadcrumb) actsOnRelease()     {}
func (*Calendar) actsOnRelease()       {}
func (*expanderHeader) actsOnRelease() {}

// holdsPress reports whether a finger's press on w is held back: it is
// on or in something that scrolls, and on nothing that waits for the
// release anyway.
func holdsPress(w Widget) bool {
	for ; w != nil; w = w.WidgetBase().parent {
		if _, ok := w.(releaseActs); ok {
			return false
		}
		if x, y := panAxes(w); x || y {
			return true
		}
	}
	return false
}

// pressActs is implemented by radui's widgets that select or change
// something as the press arrives: a finger resting on one before it
// swipes must not.
type pressActs interface{ actsOnPress() } // and Tabs: see actsAtOnce

func (*List) actsOnPress()             {}
func (*GridView) actsOnPress()         {}
func (*Table) actsOnPress()            {}
func (*TabBar) actsOnPress()           {}
func (*SegmentedControl) actsOnPress() {}
func (*Slider) actsOnPress()           {}
func (*SeekBar) actsOnPress()          {}
func (*colorSlider) actsOnPress()      {}
func (*DiffView) actsOnPress()         {}
func (*TextArea) actsOnPress()         {}
func (*CodeEditor) actsOnPress()       {}
func (*TextField) actsOnPress()        {}
func (*RichText) actsOnPress()         {}
func (*ComboBox) actsOnPress()         {}
func (*menu) actsOnPress()             {}
func (*navRow) actsOnPress()           {}
func (*TimePicker) actsOnPress()       {}
func (*suggestPopup) actsOnPress()     {}

// actsAtOnce reports whether w, or what scrolls around it, is pressActs.
func actsAtOnce(w Widget) bool {
	if _, ok := w.(*Tabs); ok {
		return true // on the headers; what is on a page is not theirs
	}
	for ; w != nil; w = w.WidgetBase().parent {
		if _, ok := w.(*SpinBox); ok {
			return false // an arrow, which repeats while held, on a list's row too
		}
		if _, ok := w.(pressActs); ok {
			return true
		}
		if x, y := panAxes(w); x || y {
			break
		}
	}
	return false
}

// flushPress delivers the held press, unless what was under the finger
// is no longer there (a dialog or menu opened, the widget was removed):
// then the press and its release are dropped.
func (r *Root) flushPress() {
	t := &r.touch
	h := t.press
	if h == nil {
		return
	}
	r.dropPress()
	if r.hitTest(h.at) != h.target {
		t.drop = true
		return
	}
	r.hold()
	defer r.release()
	r.mods = h.mods
	var from *Layer
	if host, ok := r.host.(*window.Window); ok && h.win != nil && h.win != host {
		from = r.layerOfWindow(h.win)
	}
	t.tapping = true
	defer func() { t.tapping = false }()
	r.buttonOn(from, h.at, window.ButtonLeft, true)
}

// dropPress forgets a held press.
func (r *Root) dropPress() {
	if t := &r.touch; t.press != nil {
		if t.press.cancel != nil {
			t.press.cancel()
		}
		t.press = nil
	}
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

// touchHeld reports whether a finger that pans or pinches, or may yet
// (its press is held back), has the pointer: a panning finger's pointer
// moves are dropped, so r.pointer is where it went down, and what
// scrolls there is not under it. The hover stays as it is until the
// finger's PointerLeave.
func (r *Root) touchHeld() bool { return r.touch.emu && (r.touch.claimed || r.touch.press != nil) }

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
	t.halt = false
	t.dragX, t.dragY = touchDrags(t.target, f.pos)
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
		// A finger that lands on what still glides only stops it.
		halt := len(t.pts) == 0 && t.glide != nil && slices.Contains(chain(r.hitTest(p)), t.panner)
		r.stopGlide()
		t.pts = append(t.pts, touchPt{id: e.ID, pos: p, start: p, win: e.Window})
		switch len(t.pts) {
		case 1:
			r.dropPress()
			t.halt = halt
			t.primary, t.emu, t.claimed, t.panning, t.held = e.ID, true, false, false, false
			t.target, t.panner, t.vel, t.lastAt = r.hitTest(p), nil, gfx.Point{}, r.now()
			t.dragX, t.dragY = touchDrags(t.target, p)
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
			// the content point under it stays under it. A finger on
			// something it drags that way drags that instead.
			if side := math.Abs(d.Y) < math.Abs(d.X); side && t.dragX || !side && t.dragY {
				t.held = true
				r.flushPress()
			} else if w := r.panStart(t.target, p, d); w != nil {
				t.panning, t.panner = true, w
				r.claimTouch()
			} else if w := panEnd(t.target, d); w != nil {
				t.panning, t.panner = true, w // it pans if the finger turns back
				r.claimTouch()
			} else {
				t.held = true // nothing scrolls: the finger stays a pointer drag
				r.flushPress()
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
			t.upPos = p
			if e.Kind == window.TouchCancel {
				// The system took the finger over: cancel its press
				// rather than let the emulated release click.
				r.claimTouch()
			}
			if t.claimed {
				t.afterUp = 2 // drop the window's release and leave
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
	r.dropPress()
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
// changes a value). panAxes reports the ways they can scroll now.
type touchPanner interface{ panAxes() (x, y bool) }

// axes reports the ways the content reaches past the view.
func (s *scrollState) axes() (x, y bool) {
	return s.h && s.content.W > s.view.W+0.5, s.v && s.content.H > s.view.H+0.5
}

func (sv *ScrollView) panAxes() (x, y bool) { return sv.s.axes() }
func (l *List) panAxes() (x, y bool)        { return l.s.axes() }
func (a *TextArea) panAxes() (x, y bool)    { return a.s.axes() }
func (c *CodeEditor) panAxes() (x, y bool)  { return c.s.axes() }
func (g *GridView) panAxes() (x, y bool)    { return g.s.axes() }
func (d *DiffView) panAxes() (x, y bool)    { return d.s.axes() }
func (t *TabBar) panAxes() (x, y bool)      { return t.overflows(), false }
func (m *menu) panAxes() (x, y bool)        { return false, m.maxScroll() > 0 }
func (p *suggestPopup) panAxes() (x, y bool) {
	return false, len(p.f.sug.items) > p.rows()
}

// panAxes reports the ways a finger can scroll w now.
func panAxes(w Widget) (x, y bool) {
	if w.WidgetBase().Disabled() {
		return false, false
	}
	if p, ok := w.(touchPanner); ok {
		return p.panAxes()
	}
	if t, ok := hookTouch(w); ok {
		return false, t.Scrolls()
	}
	return false, false
}

// hookTouch returns how a finger treats a scrolling widget of another
// package, the terminal's.
func hookTouch(w Widget) (termhook.TouchTarget, bool) {
	for _, f := range termhook.Touch {
		if t, ok := f(w); ok {
			return t, true
		}
	}
	return nil, false
}

// fingerScroll is the scroll event that moves w by a finger's motion d.
// Only up and down moves what scrolls only sideways nowhere: a wheel
// would, turned sideways (scrollState.event).
func fingerScroll(w Widget, p, d gfx.Point) PointerEvent {
	if x, y := panAxes(w); x && !y {
		d.Y = 0
	}
	return PointerEvent{Kind: PointerScroll, Pos: p, Scroll: gfx.Point{X: -d.X / 10, Y: -d.Y / 10}, Precise: true}
}

// panStart scrolls the innermost panning widget at or above w that can
// scroll the way a finger's motion d mostly goes, else one that can
// scroll by it at all, and returns it, or nil.
func (r *Root) panStart(w Widget, p, d gfx.Point) Widget {
	side := math.Abs(d.Y) < math.Abs(d.X)
	for _, along := range [2]bool{true, false} {
		for q := w; q != nil; q = q.WidgetBase().parent {
			x, y := panAxes(q)
			if !x && !y || along && !(side && x || !side && y) {
				continue
			}
			if r.pointerEvent(q, fingerScroll(q, p, d)) {
				return q
			}
		}
	}
	return nil
}

// touchDragger is implemented by the widgets that have something a
// finger drags: a slider's knob, a divider. touchDrags reports the ways
// a finger that went down at p (widget coordinates) drags it; one that
// sets off another way scrolls what is around.
type touchDragger interface{ touchDrags(p gfx.Point) (x, y bool) }

func (s *Slider) touchDrags(gfx.Point) (x, y bool) {
	return s.Axis == Horizontal, s.Axis == Vertical
}
func (*colorSlider) touchDrags(gfx.Point) (x, y bool) { return true, false }
func (*colorPlane) touchDrags(gfx.Point) (x, y bool)  { return true, true }
func (*splitHandle) touchDrags(gfx.Point) (x, y bool) { return true, true }
func (*paneHandle) touchDrags(gfx.Point) (x, y bool)  { return true, true }

func (s *SeekBar) touchDrags(p gfx.Point) (x, y bool) { return s.dur > 0 && s.overTrack(p.X), false }

// A finger selects along the line in the field that has the focus.
func (f *TextField) touchDrags(gfx.Point) (x, y bool) { return f.focused, false }

// The header's column edges resize, and its titles move where they may.
func (t *Table) touchDrags(p gfx.Point) (x, y bool) {
	return p.Y < t.headerH() && (t.edgeAt(p.X) >= 0 || t.ReorderColumns && t.colAt(p.X) >= 0), false
}

// A tab is dragged to another place, in a bar that does not scroll, and
// out of any bar that lets it go.
func (t *TabBar) touchDrags(p gfx.Point) (x, y bool) {
	i, onClose := t.tabAt(p)
	drags := t.Reorderable && i >= 0 && !onClose
	return drags && !t.overflows(), drags && t.OnDragOut != nil
}

// touchDrags reports the ways a finger that went down at p (window
// coordinates) drags w or something around it, and both on the thumb of
// a scroll bar.
func touchDrags(w Widget, p gfx.Point) (x, y bool) {
	for ; w != nil; w = w.WidgetBase().parent {
		if onThumb(w, p) {
			return true, true
		}
		if d, ok := w.(touchDragger); ok && !w.WidgetBase().Disabled() {
			dx, dy := d.touchDrags(w.WidgetBase().ToLocal(p))
			x, y = x || dx, y || dy
		}
		if _, ok := hookTouch(w); ok {
			x = true // a finger selects along a terminal's line
		}
	}
	return x, y
}

// onThumb reports whether p (window coordinates) is on the thumb of a
// scroll bar of w.
func onThumb(w Widget, p gfx.Point) bool {
	var s *scrollState
	switch v := w.(type) {
	case *ScrollView:
		s = &v.s
	case *List:
		s = &v.s
	case *GridView:
		s = &v.s
	case *TextArea:
		s = &v.s
	case *CodeEditor:
		s = &v.s
	case *DiffView:
		s = &v.s
	case interface{ rowScroll() *scrollState }: // a Tree, a ListOf
		s = v.rowScroll()
	}
	if t, ok := hookTouch(w); ok {
		q := w.WidgetBase().ToLocal(p)
		return t.OnBar(q.X, q.Y)
	}
	return s != nil && s.onThumb(w.WidgetBase().ToLocal(p))
}

func (l *List) rowScroll() *scrollState { return &l.s }

func (s *scrollState) onThumb(p gfx.Point) bool {
	axis := s.barAt(p)
	if axis == 0 {
		return false
	}
	_, th, _ := s.thumb(axis)
	if axis == 2 {
		return p.X >= th.X && p.X < th.X+th.W
	}
	return p.Y >= th.Y && p.Y < th.Y+th.H
}

// panEnd returns the view that a finger's motion d would scroll if it
// were not at its end already; nil if there is none. Such a swipe must
// not turn into a pointer drag (of rows, or a text selection): the user
// pulls at the end of a list without looking where it is. Where nothing
// scrolls that way a finger does drag; and one on a scroll bar drags
// that.
func panEnd(w Widget, d gfx.Point) Widget {
	side := math.Abs(d.Y) < math.Abs(d.X)
	for ; w != nil; w = w.WidgetBase().parent {
		if x, y := panAxes(w); side && x || !side && y {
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
	return r.pointerEvent(t.panner, fingerScroll(t.panner, r.pointer, d))
}

// panEnder is implemented by the widgets that use a scroll event though
// they are at their end: a glide would go on there unseen, and the next
// tap would only stop it. panEnds reports whether a finger's motion d
// scrolls no further.
type panEnder interface{ panEnds(d gfx.Point) bool }

func (m *menu) panEnds(d gfx.Point) bool { return pastEnd(m.scroll, m.maxScroll(), -d.Y) }

func (p *suggestPopup) panEnds(d gfx.Point) bool {
	s := &p.f.sug
	return pastEnd(float64(s.top), float64(len(s.items)-p.rows()), -d.Y)
}

func (t *TabBar) panEnds(d gfx.Point) bool {
	if !t.overflows() {
		return true
	}
	if t.rtl() {
		d.X = -d.X
	}
	return pastEnd(t.scroll, t.tabX[len(t.tabX)-1]-t.viewW(), -d.X)
}

// pastEnd reports whether an offset at in [0, last] cannot move by d.
func pastEnd(at, last, d float64) bool { return d >= 0 && at >= last-0.5 || d <= 0 && at <= 0.5 }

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
		e, ok := t.panner.(panEnder)
		if !r.panBy(d) || ok && e.panEnds(d) || math.Hypot(t.vel.X, t.vel.Y) < touchMinGlide {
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
	if stillHolds(t.target, t.pts[i].start) {
		return // it stays a press: a drag, or a repeat, may follow
	}
	r.claimTouch()
	t.held = true
	p := t.pts[i].pos
	r.button(p, window.ButtonRight, true)
	r.button(p, window.ButtonRight, false)
}

// stillHolder is implemented by the widgets a finger rests on before it
// drags, or to repeat: holding still there is no right click.
type stillHolder interface{ holdsStill(p gfx.Point) bool }

func (*Slider) holdsStill(gfx.Point) bool      { return true }
func (*colorSlider) holdsStill(gfx.Point) bool { return true }
func (*colorPlane) holdsStill(gfx.Point) bool  { return true }
func (*splitHandle) holdsStill(gfx.Point) bool { return true }
func (*paneHandle) holdsStill(gfx.Point) bool  { return true }

func (s *SeekBar) holdsStill(p gfx.Point) bool { x, _ := s.touchDrags(p); return x }
func (s *SpinBox) holdsStill(p gfx.Point) bool { return s.arrowAt(p) != 0 }

// stillHolds reports whether a finger held still at p (window
// coordinates), on w, is left to be a press: on a scroll bar's thumb, or
// on such a control with no context menu of the application's.
func stillHolds(w Widget, p gfx.Point) bool {
	holds := false
	for ; w != nil; w = w.WidgetBase().parent {
		if onThumb(w, p) {
			return true
		}
		if h, ok := w.(stillHolder); ok && !w.WidgetBase().Disabled() {
			holds = holds || h.holdsStill(w.WidgetBase().ToLocal(p))
		}
		if w.WidgetBase().ContextMenu != nil {
			return false
		}
	}
	return holds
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
