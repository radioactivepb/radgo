package widget

import (
	"math"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
)

// Easing shapes an animation's progress: it maps the share of the
// duration gone, t in [0, 1], to how far the animated value has got,
// with Easing(0) = 0 and Easing(1) = 1. Values in between may leave
// [0, 1] (an overshoot). Linear, EaseIn, EaseOut and EaseInOut are
// Easings; CubicBezier makes others.
//
// Experimental (2.1): may change in a minor release.
type Easing func(t float64) float64

// Linear is the Easing that moves at an even pace.
func Linear(t float64) float64 { return unit01(t) }

// EaseIn is the Easing that starts slowly and speeds up (a cubic), for
// things that leave.
func EaseIn(t float64) float64 {
	t = unit01(t)
	return t * t * t
}

// EaseOut is the Easing that starts fast and slows down to rest (a
// cubic), for things that arrive: the usual choice in a UI.
func EaseOut(t float64) float64 {
	u := 1 - unit01(t)
	return 1 - u*u*u
}

// EaseInOut is the Easing that speeds up, then slows down (a cubic),
// for things that move from one place to another. Root.Tween uses it
// when given nil.
func EaseInOut(t float64) float64 {
	t = unit01(t)
	if t < 0.5 {
		return 4 * t * t * t
	}
	u := -2*t + 2
	return 1 - u*u*u/2
}

// CubicBezier returns the Easing of the CSS cubic-bezier(x1, y1, x2,
// y2) timing function: the curve from (0, 0) to (1, 1) with control
// points (x1, y1) and (x2, y2). x1 and x2 are clamped to [0, 1], as
// CSS requires, so the curve is a function of t; y1 and y2 may leave
// [0, 1] for an overshoot. CubicBezier(0.25, 0.1, 0.25, 1) is CSS's
// "ease".
func CubicBezier(x1, y1, x2, y2 float64) Easing {
	x1, x2 = clamp(x1, 0, 1), clamp(x2, 0, 1)
	if math.IsNaN(y1) || math.IsInf(y1, 0) {
		y1 = 0
	}
	if math.IsNaN(y2) || math.IsInf(y2, 0) {
		y2 = 1
	}
	// Each coordinate is B(s) = 3(1-s)²s·p1 + 3(1-s)s²·p2 + s³.
	bez := func(s, p1, p2 float64) float64 {
		u := 1 - s
		return 3*u*u*s*p1 + 3*u*s*s*p2 + s*s*s
	}
	dbez := func(s, p1, p2 float64) float64 {
		u := 1 - s
		return 3*u*u*p1 + 6*u*s*(p2-p1) + 3*s*s*(1-p2)
	}
	return func(t float64) float64 {
		if !(t > 0) {
			return 0
		}
		if t >= 1 {
			return 1
		}
		// Solve x(s) = t: Newton's method, then bisection if it
		// strays (x is monotonic in s since x1, x2 are in [0, 1]).
		s := t
		for range 8 {
			d := dbez(s, x1, x2)
			if math.Abs(d) < 1e-9 {
				break
			}
			s -= (bez(s, x1, x2) - t) / d
		}
		if !(s >= 0 && s <= 1) || math.Abs(bez(s, x1, x2)-t) > 1e-7 {
			lo, hi := 0.0, 1.0
			s = t
			for range 60 {
				if bez(s, x1, x2) < t {
					lo = s
				} else {
					hi = s
				}
				s = (lo + hi) / 2
			}
		}
		return bez(s, y1, y2)
	}
}

// unit01 clamps t to [0, 1], NaN to 0.
func unit01(t float64) float64 {
	if !(t > 0) {
		return 0
	}
	return min(t, 1)
}

// Lerp returns the value t of the way from a to b: a at 0, b at 1. t
// is not clamped, so an overshooting Easing carries past b.
//
// Experimental (2.1): may change in a minor release.
func Lerp(a, b, t float64) float64 { return a + (b-a)*t }

// LerpRect returns the rectangle t of the way from a to b, each edge
// moved with Lerp. A size that would go below zero is zero. Mix does
// the same for colours.
//
// Experimental (2.1): may change in a minor release.
func LerpRect(a, b gfx.Rect, t float64) gfx.Rect {
	return gfx.Rect{
		X: Lerp(a.X, b.X, t), Y: Lerp(a.Y, b.Y, t),
		W: max(0, Lerp(a.W, b.W, t)), H: max(0, Lerp(a.H, b.H, t)),
	}
}

// Tween runs a timed animation on the Root's frames: it calls fn once
// per displayed frame with the eased progress, ease(elapsed/d), until d
// has passed, and then a last time with exactly 1, so fn always ends
// at the final value. nil ease means EaseInOut. fn should apply the
// value (with Lerp, LerpRect or Mix) and Invalidate or Relayout what it
// changes.
//
// When d is 0 or less, or motion is reduced (ReducedMotion), fn(1) is
// called before Tween returns; when motion becomes reduced while a
// Tween runs, its next frame calls fn(1) and ends it. stop ends
// the animation where it is, without the last call; it does nothing
// after the end. As with Animate, an animation ends without its last
// call when the Root's window closes.
//
// Experimental (2.1): may change in a minor release.
func (r *Root) Tween(d time.Duration, ease Easing, fn func(t float64)) (stop func()) {
	if ease == nil {
		ease = EaseInOut
	}
	if d <= 0 || r.ReducedMotion() {
		fn(1)
		return func() {}
	}
	start := r.now()
	return r.Animate(func(now time.Time) bool {
		gone := now.Sub(start)
		if gone >= d || r.ReducedMotion() {
			fn(1)
			return false
		}
		fn(ease(float64(max(gone, 0)) / float64(d)))
		return true
	})
}

// ReducedMotion reports whether the Root keeps animation to a minimum:
// when ReduceMotion is set or the desktop asks for it
// (window.AppearanceEvent.ReduceMotion: the latest the Root was
// handed, else what the window's App knows). Then Tween, and with it
// the built-in transitions (Transitions), jump to their end, scroll
// views jump instead of gliding (wheel, keys and ScrollTo), and
// animated Images (SetAnimation) stay on their current frame until
// motion is no longer reduced. Spinners and indeterminate progress
// bars go on moving, as they show that the app is working, and so do
// touch flings, which follow the user's finger. Apps check it for
// their own Animate calls.
//
// Experimental (2.1): may change in a minor release.
func (r *Root) ReducedMotion() bool {
	if r.ReduceMotion {
		return true
	}
	if r.hasLook {
		return r.look.ReduceMotion
	}
	if w, ok := r.host.(*window.Window); ok && w.App() != nil {
		return w.App().Appearance().ReduceMotion
	}
	return false
}

// Durations of the built-in transitions (Root.Transitions).
const (
	transitionShort = 150 * time.Millisecond // a fade between pages
	transitionLong  = 220 * time.Millisecond // a section opening, a toast arriving
)

// transitions reports whether the widget's Root plays the built-in
// transitions.
func (b *Base) transitions() bool {
	return b.root != nil && b.root.Transitions
}

// motion is one built-in transition of a widget: starting another
// stops the one running, which stays at its last value (the next one
// carries on from there).
type motion struct {
	stop func()
	tok  *byte // tells the running Tween from one stopped since
}

// run plays fn over d on b's Root, ending with fn(1). Without
// transitions (Root.Transitions), fn(1) is called at once.
func (m *motion) run(b *Base, d time.Duration, ease Easing, fn func(t float64)) {
	m.cancel()
	if !b.transitions() {
		fn(1)
		return
	}
	tok := new(byte)
	m.tok = tok
	stop := b.root.Tween(d, ease, func(t float64) {
		if t == 1 && m.tok == tok {
			m.stop, m.tok = nil, nil
		}
		fn(t)
	})
	if m.tok == tok {
		m.stop = stop
	}
}

// cancel stops the running transition, leaving its value where it is.
func (m *motion) cancel() {
	if m.stop != nil {
		m.stop()
	}
	m.stop, m.tok = nil, nil
}

// running reports whether a transition is playing.
func (m *motion) running() bool { return m.stop != nil }

// setFade sets the transition's fade of the widget's subtree (0 is
// opaque, 1 is not painted) and repaints it.
func (b *Base) setFade(f float64) {
	if f != b.fade {
		b.fade = f
		b.Invalidate()
	}
}

// setShift moves where the widget's subtree is painted, repainting
// where it was and where it goes.
func (b *Base) setShift(s gfx.Point) {
	if s != b.shift {
		b.Invalidate()
		b.shift = s
		b.Invalidate()
	}
}
