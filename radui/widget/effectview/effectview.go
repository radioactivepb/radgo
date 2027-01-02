// Package effectview shows an effect of package gfx/effect in a radui window:
// a music visualizer, or a background that moves.
//
//	e, err := effect.New(effect.Layer{Source: source})
//	if err != nil { ... }
//	view := effectview.New(e)
//	view.OnFrame = func(time.Time) {
//		e.SetData("spectrum", bands) // what the next frame is drawn with
//	}
//
// A View draws a frame at the pace of the display, up to 60 a second. In a
// window with a gpu renderer the graphics card draws them. Without one the
// processor does, in fewer pixels if they would take it too long.
//
// Nothing runs while the View can't be seen or is paused. If the user has asked
// the desktop for less motion, the View shows a single frame that stands still:
// see ReducedMotion.
//
// # Status
//
// Experimental: new in 1.4.
package effectview

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/gfx/effect"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/window"
)

// View shows an effect. It fills the space that it is given; its natural size
// is zero.
//
// Its accessible name is Base.Label. Set it to say what the effect shows, and
// screen readers find a picture with that name; leave it empty for a mere
// decoration, which they pass over.
type View struct {
	widget.Base

	// OnFrame, if not nil, is called on the UI goroutine before each new
	// frame is drawn, with the time of it: to give the effect its numbers with
	// Set and SetData.
	OnFrame func(now time.Time)
	// MaxRate is how many frames are drawn in a second at most. 0 is the same
	// as 60. More than the display shows are never drawn.
	MaxRate float64
	// ReducedMotion says what to do when the user has asked for less motion
	// (widget.Root.ReducedMotion).
	ReducedMotion Motion
	// Mouse gives the effect the pointer's place over the View, as iMouse.
	// The View then takes the left button.
	Mouse bool
	// OnPointer, if not nil, gets the pointer's events over the View first and
	// reports whether it has handled them.
	OnPointer func(*widget.PointerEvent) bool

	effect  *effect.Effect
	paused  bool
	begun   bool   // a frame was asked for, with OnFrame
	painted bool   // since the last frame was asked for
	stop    func() // of Animate, while that runs, or nil
	down    bool   // the left button, for Mouse
	last    time.Time
	next    time.Time // not before this is another frame due
}

// Motion is what a View does when the user has asked for less motion.
type Motion uint8

const (
	// Still shows one frame that stands still.
	Still Motion = iota
	// Move goes on as usual: for an effect that the user has switched on for
	// its own sake, in full knowledge, such as a visualizer's own window.
	Move
)

// New returns a View of e, which may be nil. An effect is for one View at a
// time.
func New(e *effect.Effect) *View { return &View{effect: e} }

// Effect returns what the View shows, or nil.
func (v *View) Effect() *effect.Effect { return v.effect }

// SetEffect shows another effect, or none for nil. The memory of the old one's
// pictures is given back (effect.Effect.Release).
func (v *View) SetEffect(e *effect.Effect) {
	if e == v.effect {
		return
	}
	if v.effect != nil {
		v.effect.Release()
	}
	v.effect, v.begun = e, false
	v.rest()
	v.Invalidate()
}

// Paused reports whether SetPaused has stopped the effect.
func (v *View) Paused() bool { return v.paused }

// SetPaused stops the effect at its present frame, or has it go on from there.
func (v *View) SetPaused(on bool) {
	if on == v.paused {
		return
	}
	v.paused = on
	v.Invalidate() // Paint starts it
}

// Detached implements widget.Detacher. It gives back the memory of the
// effect's pictures, so the effect begins anew if the View is shown again.
func (v *View) Detached() {
	v.rest()
	if v.begun = false; v.effect != nil {
		v.effect.Release()
	}
}

// rest stops asking for frames.
func (v *View) rest() {
	if v.stop != nil {
		v.stop()
		v.stop = nil
	}
	v.last = time.Time{}
}

// moves reports whether frames follow each other.
func (v *View) moves() bool {
	r := v.Root()
	return r != nil && v.effect != nil && !v.paused && (v.ReducedMotion == Move || !r.ReducedMotion())
}

// start asks for the first frame, and for more as long as the View moves.
func (v *View) start() {
	if v.stop != nil || !v.moves() {
		return
	}
	v.stop = v.Root().Animate(func(now time.Time) bool {
		if !v.painted || !v.moves() {
			// It can't be seen, or stands still. Paint goes on when that
			// has changed.
			v.rest()
			return false
		}
		if !now.Before(v.next) {
			v.painted = false
			v.Invalidate()
			v.step(now)
		}
		return v.stop != nil // OnFrame can change everything
	})
}

// step has the effect draw another frame when it is painted.
func (v *View) step(now time.Time) {
	rate := v.MaxRate
	if !(rate > 0) {
		rate = 60
	}
	pause := time.Duration(float64(time.Second) / rate)
	// A display's frames don't come to the microsecond: one that is a little
	// early counts as in time.
	early := pause / 8
	if v.next = v.next.Add(pause); v.next.Before(now.Add(-early)) {
		v.next = now.Add(pause - early)
	}
	const long = 250 * time.Millisecond // nobody was looking
	since := now.Sub(v.last)
	if v.last.IsZero() || since > long {
		since = pause
	}
	v.last = now
	v.ask(now, since)
}

func (v *View) ask(now time.Time, since time.Duration) {
	v.begun = true
	if v.OnFrame != nil {
		v.OnFrame(now)
	}
	if v.effect != nil { // OnFrame can change it
		v.effect.Step(since)
	}
}

// Access implements widget.Accessible.
func (v *View) Access(c *widget.AccessContext) {
	if v.Label != "" {
		c.Node.Role = a11y.RoleImage
	}
}

// Measure implements widget.Widget.
func (v *View) Measure(c widget.Constraints) widget.Size { return c.Clamp(widget.Size{}) }

// Event implements widget.Widget.
func (v *View) Event(e widget.Event) bool {
	p, ok := e.(*widget.PointerEvent)
	if !ok {
		return false
	}
	if v.OnPointer != nil && v.OnPointer(p) {
		return true
	}
	b := v.Bounds()
	if !v.Mouse || v.effect == nil || b.Empty() {
		return false
	}
	took := false
	switch {
	case p.Kind == widget.PointerDown && p.Button == window.ButtonLeft:
		v.down, took = true, true
	case p.Kind == widget.PointerUp && p.Button == window.ButtonLeft:
		took, v.down = v.down, false
	case p.Kind == widget.PointerCancel:
		v.down = false
	}
	v.effect.SetMouse(p.Pos.X/b.W, p.Pos.Y/b.H, v.down)
	return took
}

// Paint implements widget.Widget.
func (v *View) Paint(p *widget.Painter) {
	if v.effect == nil || v.Bounds().Empty() {
		return
	}
	if !v.begun {
		if v.ask(v.Root().Now(), 0); v.effect == nil {
			return
		}
	}
	// On whole pixels it isn't scaled.
	to := v.Bounds()
	if m := p.Canvas.Transform(); m.B == 0 && m.C == 0 && m.A > 0 && m.D > 0 {
		x0, y0 := math.Round(m.A*to.X+m.E), math.Round(m.D*to.Y+m.F)
		x1, y1 := math.Round(m.A*(to.X+to.W)+m.E), math.Round(m.D*(to.Y+to.H)+m.F)
		to = gfx.Rect{X: (x0 - m.E) / m.A, Y: (y0 - m.F) / m.D, W: (x1 - x0) / m.A, H: (y1 - y0) / m.D}
	}
	v.effect.Draw(p.Canvas, to)
	v.painted = true
	v.start()
}

var _ interface {
	widget.Widget
	widget.Detacher
} = (*View)(nil)
