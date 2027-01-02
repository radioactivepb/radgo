package widget

import (
	"math"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// scrollState is the scrolling machinery shared by ScrollView, List and
// TextArea: offsets, overlay scroll bars that grow on hover, wheel and
// touchpad input with a short glide for wheel notches, and dragging the
// bar's thumb.
type scrollState struct {
	owner   *Base
	off     gfx.Point // current offset, >= 0
	target  gfx.Point // where a wheel glide is heading
	content Size
	view    Size
	h, v    bool // which axes scroll

	hoverBar int // 0 none, 1 vertical, 2 horizontal
	dragBar  int
	dragFrom float64 // pointer position along the bar at grab
	dragOff  float64
	stopAnim func()
	animOn   *Root  // where stopAnim's glide runs
	onScroll func() // called after the offset changes
	// area, if set, is the part of the owner (its coordinates) whose
	// pixels move rigidly with the offset, so scrolling can copy them.
	area func() gfx.Rect
	// pinned, if set, returns the part of the owner that something is
	// drawn in which stays while the rest moves, such as the header of
	// the section at the top, or an empty rectangle.
	pinned func() gfx.Rect
	// repaint, if set, is called instead of invalidating the owner when
	// the offset or the look of a bar changed: the owner works out
	// itself which part to repaint (the terminal, through termhook).
	repaint func()
	// startX makes off.X count from the start edge: from the right in
	// a right-to-left owner (ScrollView). Otherwise off.X is always
	// from the left.
	startX bool
}

// rtl reports whether the owner lays out right to left: its vertical
// bar is then at the left edge.
func (s *scrollState) rtl() bool { return s.owner.rtl() }

// fromRight reports whether off.X counts from the right edge.
func (s *scrollState) fromRight() bool { return s.startX && s.h && s.rtl() }

// physX returns how far the content is moved left: off.X, or, when the
// offset counts from the right, the range less off.X.
func (s *scrollState) physX() float64 {
	if s.fromRight() {
		return s.max().X - s.off.X
	}
	return s.off.X
}

// vbarStrip returns the strip of the owner (its coordinates) the
// vertical bar is drawn in: the right edge, the left right to left.
func (s *scrollState) vbarStrip(b gfx.Rect) gfx.Rect {
	r := gfx.Rect{X: b.X + b.W - barWide - barGap, Y: b.Y, W: barWide + barGap, H: b.H}
	if s.rtl() {
		r.X = b.X
	}
	return r
}

// barStrips returns the strips of the owner's rectangle b the scroll
// bars that show are drawn in.
func (s *scrollState) barStrips(b gfx.Rect) (strips []gfx.Rect) {
	if _, _, ok := s.thumb(1); ok {
		strips = append(strips, s.vbarStrip(b))
	}
	if _, _, ok := s.thumb(2); ok {
		strips = append(strips, gfx.Rect{X: b.X, Y: b.Y + b.H - barWide - barGap, W: b.W, H: barWide + barGap})
	}
	return strips
}

// invalidate asks for the owner to be repainted.
func (s *scrollState) invalidate() {
	if s.repaint != nil {
		s.repaint()
		return
	}
	s.owner.Invalidate()
}

const barThin, barWide, barGap = 4.0, 8.0, 2.0

// scale is the device pixels per logical pixel offsets are aligned to:
// the root's (its host's scale times the UI scale), or 1 before the
// owner is in a tree.
func (s *scrollState) scale() float64 {
	if r := s.owner.root; r != nil {
		if v := r.scale(); v > 0 {
			return v
		}
	}
	return 1
}

// max is the largest offset: the content's size less the view's,
// rounded down to a whole device pixel so that an offset at the end is
// whole device pixels like every other. At a fractional scale this can
// leave less than one device pixel of the content's far edge unshown.
func (s *scrollState) max() gfx.Point {
	sc := s.scale()
	// The small slack keeps a size that is whole device pixels up to
	// rounding error from losing a pixel.
	down := func(v float64) float64 { return max(0, math.Floor(v*sc+1e-6)/sc) }
	return gfx.Point{X: down(s.content.W - s.view.W), Y: down(s.content.H - s.view.H)}
}

// snap returns p with the axes that do not scroll zeroed, rounded to
// whole device pixels and clamped to the scrollable range: the offset
// setOffset(p) would move to.
func (s *scrollState) snap(p gfx.Point) gfx.Point {
	m, sc := s.max(), s.scale()
	if !s.h {
		p.X = 0
	}
	if !s.v {
		p.Y = 0
	}
	return gfx.Point{X: clamp(math.Round(p.X*sc)/sc, 0, m.X), Y: clamp(math.Round(p.Y*sc)/sc, 0, m.Y)}
}

// setOffset moves to p (clamped, and rounded to whole device pixels so
// that every move can be copied) and reports whether it moved.
func (s *scrollState) setOffset(p gfx.Point) bool {
	p = s.snap(p)
	if p == s.off {
		return false
	}
	d := gfx.Point{X: p.X - s.off.X, Y: p.Y - s.off.Y}
	if s.fromRight() {
		d.X = -d.X // the pixels move the other way
	}
	var pinned gfx.Rect
	if s.pinned != nil {
		pinned = s.pinned()
	}
	s.off = p
	s.owner.accessChanged() // the children's bounds moved
	if r := s.owner.root; r != nil {
		r.hoverMoved = true
	}
	if r := s.owner.root; s.area != nil && r != nil && r.scrolled(s.owner, s.copyArea(), d) {
		// The pixels move; the bars drawn over them do not.
		wr := s.owner.WindowRect()
		r.damage(s.vbarStrip(wr))
		r.damage(gfx.Rect{X: wr.X, Y: wr.Y + wr.H - barWide - barGap, W: wr.W, H: barWide + barGap})
		if s.pinned != nil {
			// The copy takes along what was pinned.
			for _, x := range [2]gfx.Rect{{X: pinned.X - d.X, Y: pinned.Y - d.Y, W: pinned.W, H: pinned.H}, s.pinned()} {
				if x.Empty() {
					continue
				}
				if x = x.Inset(-overflowMargin).Intersect(s.owner.Bounds()); !x.Empty() {
					r.damage(gfx.Rect{X: wr.X + x.X, Y: wr.Y + x.Y, W: x.W, H: x.H})
				}
			}
		}
	} else {
		s.invalidate()
	}
	if s.onScroll != nil {
		s.onScroll()
	}
	return true
}

// copyArea returns the part of the owner whose pixels can be copied
// for a scroll: area less the strip of every scroll bar that shows.
// The bars stay put and their strips are repainted (setOffset damages
// both), but a bar copied up or sideways out of its strip would leave a
// stripe in the content (#113). The area does not depend on the move's
// axis, so a vertical and a sideways scroll in one frame still merge
// into one copy.
func (s *scrollState) copyArea() gfx.Rect {
	a := s.area()
	b := s.owner.Bounds()
	if _, _, ok := s.thumb(2); ok {
		a.H = max(0, min(a.Y+a.H, b.H-barWide-barGap)-a.Y)
	}
	if _, _, ok := s.thumb(1); ok {
		v := s.vbarStrip(b)
		if s.rtl() {
			x1 := a.X + a.W
			a.X = max(a.X, v.X+v.W)
			a.W = max(0, x1-a.X)
		} else {
			a.W = max(0, min(a.X+a.W, v.X)-a.X)
		}
	}
	return a
}

// clampNow re-clamps after the content or view changed.
func (s *scrollState) clampNow() {
	s.setOffset(s.off)
	s.target = s.snap(s.target)
}

// scrollBy scrolls by d pixels, gliding when smooth.
func (s *scrollState) scrollBy(d gfx.Point, smooth bool) bool {
	r := s.owner.root
	if s.stopAnim != nil && s.animOn != r {
		// Moved to another window mid-glide: the old one's frames may
		// never come, and they would not draw this one (#480).
		s.stopAnim()
		s.stopAnim = nil
	}
	if s.stopAnim == nil {
		s.target = s.off
	}
	// The target is where the offset will settle, so a glide toward it
	// ends (the offset is always whole device pixels).
	t := s.snap(gfx.Point{X: s.target.X + d.X, Y: s.target.Y + d.Y})
	if t == s.target && s.stopAnim == nil && t == s.off {
		return false
	}
	s.target = t
	if !smooth || r == nil || r.ReducedMotion() {
		if s.stopAnim != nil {
			s.stopAnim()
			s.stopAnim = nil
		}
		return s.setOffset(t)
	}
	if s.stopAnim == nil {
		last := r.now()
		s.animOn = r
		s.stopAnim = r.Animate(func(now time.Time) bool {
			dt := now.Sub(last).Seconds()
			last = now
			k := 1 - math.Exp(-dt*18) // close most of the gap in ~0.15 s
			sc := s.scale()
			// Each step moves at least one device pixel, as the offset
			// rounds to whole ones and a smaller step would round back.
			step := func(off, t float64) float64 {
				if math.Abs(t-off)*sc < 1.5 {
					return t
				}
				p := off + (t-off)*k
				if math.Abs(p-off)*sc < 1 {
					p = off + math.Copysign(1/sc, t-off)
				}
				return p
			}
			moved := s.setOffset(gfx.Point{X: step(s.off.X, s.target.X), Y: step(s.off.Y, s.target.Y)})
			// Not moving means the target cannot be reached (the scale
			// changed under it); stop rather than spin.
			if !moved || s.off == s.target || s.owner.root != r {
				s.stopAnim = nil
				return false
			}
			return true
		})
	}
	return true
}

// thumb returns the scroll bar track and thumb for an axis (1 vertical,
// 2 horizontal) in the owner's coordinates, and whether it shows.
func (s *scrollState) thumb(axis int) (track, thumb gfx.Rect, ok bool) {
	b := s.owner.Bounds()
	wide := barThin
	if s.hoverBar == axis || s.dragBar == axis {
		wide = barWide
	}
	if axis == 1 {
		if !s.v || s.content.H <= s.view.H+0.5 {
			return
		}
		track = gfx.Rect{X: b.W - wide - barGap, Y: barGap, W: wide, H: b.H - 2*barGap}
		if s.rtl() {
			track.X = barGap
		}
		frac := s.view.H / s.content.H
		th := thumbLen(track.H, frac)
		y := track.Y + (track.H-th)*(s.off.Y/max(1, s.content.H-s.view.H))
		return track, gfx.Rect{X: track.X, Y: y, W: wide, H: th}, true
	}
	if !s.h || s.content.W <= s.view.W+0.5 {
		return
	}
	track = gfx.Rect{X: barGap, Y: b.H - wide - barGap, W: b.W - 2*barGap, H: wide}
	frac := s.view.W / s.content.W
	tw := thumbLen(track.W, frac)
	x := track.X + (track.W-tw)*(s.physX()/max(1, s.content.W-s.view.W))
	return track, gfx.Rect{X: x, Y: track.Y, W: tw, H: wide}, true
}

// thumbLen is how long the thumb of a track n long is that shows frac of
// the content: at least 24, but never longer than the track, so that it
// stays inside a view that is lower than that.
func thumbLen(n, frac float64) float64 { return max(0, min(max(24, n*frac), n)) }

// paintBars draws the scroll bars over the content.
func (s *scrollState) paintBars(p *Painter) {
	t := p.Theme
	for axis := 1; axis <= 2; axis++ {
		track, th, ok := s.thumb(axis)
		if !ok {
			continue
		}
		col := t.Text.WithAlpha(70)
		if s.hoverBar == axis || s.dragBar == axis {
			p.FillRound(track, barWide/2, t.Text.WithAlpha(18))
			col = t.Text.WithAlpha(120)
		}
		p.FillRound(th, th.W/2, col)
		if axis == 2 {
			p.FillRound(th, th.H/2, col)
		}
	}
}

// barAt returns the bar under p, with a few pixels of slack.
func (s *scrollState) barAt(p gfx.Point) int {
	for axis := 1; axis <= 2; axis++ {
		track, _, ok := s.thumb(axis)
		if !ok {
			continue
		}
		hit := gfx.Rect{X: track.X - 4, Y: track.Y, W: track.W + 6, H: track.H}
		if axis == 2 {
			hit = gfx.Rect{X: track.X, Y: track.Y - 4, W: track.W, H: track.H + 6}
		}
		if contains(hit, p) {
			return axis
		}
	}
	return 0
}

// event handles scrolling input. Pos is in the owner's coordinates.
func (s *scrollState) event(e *PointerEvent) bool {
	switch e.Kind {
	case PointerScroll:
		d := e.Scroll
		if s.fromRight() {
			d.X = -d.X // sideways input is physical; the offset runs from the right
		}
		if e.Mods.Has(window.ModShift) && d.X == 0 {
			d.X, d.Y = d.Y, 0 // Shift turns the wheel sideways, toward the end
		}
		if !s.v && d.X == 0 {
			d.X = d.Y
		}
		step := 48.0
		if e.Precise {
			step = 10 // the window reports touchpad pixels / 10
		}
		return s.scrollBy(gfx.Point{X: d.X * step, Y: d.Y * step}, !e.Precise)
	case PointerMove:
		if s.dragBar != 0 {
			track, th, _ := s.thumb(s.dragBar)
			if s.dragBar == 1 {
				span := track.H - th.H
				if span > 0 {
					s.setOffset(gfx.Point{X: s.off.X, Y: s.dragOff + (e.Pos.Y-s.dragFrom)/span*(s.content.H-s.view.H)})
				}
			} else {
				span := track.W - th.W
				if span > 0 {
					dx := (e.Pos.X - s.dragFrom) / span * (s.content.W - s.view.W)
					if s.fromRight() {
						dx = -dx
					}
					s.setOffset(gfx.Point{X: s.dragOff + dx, Y: s.off.Y})
				}
			}
			return true
		}
		if h := s.barAt(e.Pos); h != s.hoverBar {
			s.hoverBar = h
			s.invalidate()
		}
	case PointerLeave:
		if s.hoverBar != 0 {
			s.hoverBar = 0
			s.invalidate()
		}
	case PointerDown:
		if e.Button != window.ButtonLeft {
			return false
		}
		axis := s.barAt(e.Pos)
		if axis == 0 {
			return false
		}
		_, th, _ := s.thumb(axis)
		pos, lo, hi := e.Pos.Y, th.Y, th.Y+th.H
		if axis == 2 {
			pos, lo, hi = e.Pos.X, th.X, th.X+th.W
		}
		if pos < lo || pos >= hi {
			// A click on the track pages toward it.
			page := s.view.H * 0.9
			d := gfx.Point{Y: page}
			if axis == 2 {
				page = s.view.W * 0.9
				d = gfx.Point{X: page}
			}
			if pos < lo {
				d = gfx.Point{X: -d.X, Y: -d.Y}
			}
			if s.fromRight() {
				d.X = -d.X
			}
			s.scrollBy(d, true)
			return true
		}
		s.dragBar, s.dragFrom = axis, pos
		s.dragOff = s.off.Y
		if axis == 2 {
			s.dragOff = s.off.X
		}
		s.invalidate()
		return true
	case PointerUp, PointerCancel:
		if s.dragBar != 0 {
			s.dragBar = 0
			s.hoverBar = s.barAt(e.Pos)
			s.invalidate()
			return true
		}
	}
	return false
}

// reveal scrolls so that r (in content coordinates) is visible.
func (s *scrollState) reveal(r gfx.Rect) {
	p := s.off
	if s.v {
		if r.Y < p.Y {
			p.Y = r.Y
		} else if r.Y+r.H > p.Y+s.view.H {
			p.Y = min(r.Y, r.Y+r.H-s.view.H)
		}
	}
	if s.h {
		x := s.physX()
		if r.X < x {
			x = r.X
		} else if r.X+r.W > x+s.view.W {
			x = min(r.X, r.X+r.W-s.view.W)
		}
		p.X = x
		if s.fromRight() {
			p.X = s.max().X - x
		}
	}
	if s.stopAnim != nil {
		s.stopAnim()
		s.stopAnim = nil
	}
	s.setOffset(p)
	s.target = s.off
}

// jump moves to p at once, ending a glide.
func (s *scrollState) jump(p gfx.Point) {
	if s.stopAnim != nil {
		s.stopAnim()
		s.stopAnim = nil
	}
	s.setOffset(p)
	s.target = s.off
}

// keyScroll handles Page Up/Down, Home and End, and arrows when allowed.
func (s *scrollState) keyScroll(e *KeyEvent, arrows bool) bool {
	if !e.Pressed {
		return false
	}
	// Leave Ctrl+Page Down (next tab), Alt+arrows and the like to the
	// application; Ctrl+Home and Ctrl+End still go to the ends.
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock | window.ModShift)
	if m != 0 && !(m == window.ModCtrl && (e.Key == window.KeyHome || e.Key == window.KeyEnd)) {
		return false
	}
	var d gfx.Point
	key := e.Key
	if s.fromRight() {
		key = s.owner.visualKey(key) // Right moves toward the left end's start
	}
	switch key {
	case window.KeyPageDown:
		d.Y = s.view.H * 0.9
	case window.KeyPageUp:
		d.Y = -s.view.H * 0.9
	case window.KeyHome:
		d.Y = -s.content.H
	case window.KeyEnd:
		d.Y = s.content.H
	case window.KeyDown:
		d.Y = 40
	case window.KeyUp:
		d.Y = -40
	case window.KeyRight:
		d.X = 40
	case window.KeyLeft:
		d.X = -40
	default:
		return false
	}
	if !arrows && (e.Key == window.KeyDown || e.Key == window.KeyUp || e.Key == window.KeyLeft || e.Key == window.KeyRight) {
		return false
	}
	return s.scrollBy(d, true)
}

// ScrollView shows part of a larger child and scrolls it.
//
// In a right-to-left layout (Base.Direction) the vertical scroll bar is
// at the left edge, and a view that scrolls sideways starts at the
// content's right edge: Offset().X then counts from the right.
//
// A document (a DocView or MarkdownView) in the view keeps its reader's
// place when a resize, the UI scale or a font change wraps it anew: the
// block at the top stays at the top. Other content keeps its offset.
//
// Make one with NewScrollView; the zero ScrollView is not usable.
type ScrollView struct {
	Base
	// OnScroll, if set, is called with the new offset whenever the view
	// scrolls, by the user or by ScrollTo.
	OnScroll func(offset gfx.Point)
	s        scrollState
	// plain makes the view stand aside for its child, which gets the
	// view's own constraints and bounds. pad is space kept around the
	// content, scrolled with it. Both are a Dialog's (dialogbody.go).
	plain bool
	pad   Insets
	place viewPlace // a document reader's place, kept across a rewrap
}

// NewScrollView returns a vertically scrolling view of w.
func NewScrollView(w Widget) *ScrollView {
	sv := &ScrollView{}
	sv.s.owner = &sv.Base
	sv.s.startX = true
	sv.s.area = sv.Bounds
	sv.s.v = true
	sv.s.onScroll = func() {
		if sv.OnScroll != nil {
			sv.OnScroll(sv.s.off)
		}
	}
	sv.SetClip(true)
	sv.SetChildren(w)
	return sv
}

// SetAxes chooses which directions scroll.
func (sv *ScrollView) SetAxes(horizontal, vertical bool) {
	sv.s.h, sv.s.v = horizontal, vertical
	sv.Relayout()
}

// Offset returns the scroll position: how far the content is moved up
// and left (right, in a right-to-left layout, where X counts from the
// content's right edge), in logical pixels, never negative. An axis that does not
// scroll (see SetAxes) is 0. It runs from 0 up to the content's size
// less the view's, rounded down to a whole device pixel, and is always a
// whole number of device pixels, so at a fractional scale it may be
// fractional (at 1.5, a multiple of 2/3); at the end, less than one
// device pixel of the content's far edge can be left unshown.
func (sv *ScrollView) Offset() gfx.Point { return sv.s.off }

// ScrollTo scrolls to p, in logical pixels, immediately, without
// animation. p is rounded to the nearest device pixel and clamped to the
// scrollable range (an axis that does not scroll stays 0); Offset
// returns the result.
func (sv *ScrollView) ScrollTo(p gfx.Point) {
	sv.s.target = p
	sv.s.setOffset(p)
}

// ChildOffset moves the content by the scroll position.
func (sv *ScrollView) ChildOffset() gfx.Point { return gfx.Point{X: -sv.s.physX(), Y: -sv.s.off.Y} }

func (sv *ScrollView) contentConstraints(c Constraints) Constraints {
	cc := Constraints{MaxW: c.MaxW, MaxH: c.MaxH}
	if sv.s.v {
		cc.MaxH = Inf
	}
	if sv.s.h {
		cc.MaxW = Inf
	}
	return cc
}

// Measure asks for the content size, within c.
func (sv *ScrollView) Measure(c Constraints) Size {
	if len(sv.children) == 0 {
		return c.Clamp(Size{})
	}
	if sv.plain {
		return MeasureChild(sv.children[0], c)
	}
	s := MeasureChild(sv.children[0], sv.contentConstraints(c.Deflate(sv.pad)))
	return c.Clamp(Size{s.W + sv.pad.H(), s.H + sv.pad.V()})
}

// Arrange sizes the content: at least the view, and its natural size
// along the scrolling axes.
func (sv *ScrollView) Arrange() {
	if len(sv.children) == 0 {
		return
	}
	view := sv.Size()
	if sv.plain {
		sv.children[0].WidgetBase().SetRect(sv.Bounds())
		sv.s.content, sv.s.view = view, view
		sv.s.clampNow()
		return
	}
	in := Size{max(0, view.W-sv.pad.H()), max(0, view.H-sv.pad.V())}
	cs := MeasureChild(sv.children[0], sv.contentConstraints(Tight(in)).withMin(in, sv.s))
	cs.W, cs.H = cs.W+sv.pad.H(), cs.H+sv.pad.V()
	cs.W, cs.H = max(cs.W, view.W), max(cs.H, view.H)
	if !sv.s.h {
		cs.W = view.W
	}
	if !sv.s.v {
		cs.H = view.H
	}
	r := sv.pad.Shrink(gfx.Rect{W: cs.W, H: cs.H})
	if w := sv.children[0].WidgetBase().rect.W; w > 0 && w != r.W {
		sv.holdPlace() // it wraps at another width now
	}
	sv.children[0].WidgetBase().SetRect(r)
	if sv.place.pending && sv.s.off.Y != sv.place.off {
		sv.place.pending, sv.place.ok = false, false // scrolled since: that wins
	}
	sv.s.content, sv.s.view = cs, view
	sv.s.clampNow()
	sv.place.clamped = sv.s.off.Y
}

// withMin makes the content at least fill the view along fixed axes.
func (c Constraints) withMin(view Size, s scrollState) Constraints {
	if !s.h {
		c.MinW, c.MaxW = view.W, view.W
	}
	if !s.v {
		c.MinH, c.MaxH = view.H, view.H
	}
	return c
}

// PaintOver draws the scroll bars on top of the content.
func (sv *ScrollView) PaintOver(p *Painter) { sv.s.paintBars(p) }

// Intercepts lets the scroll bars take the pointer before the content.
func (sv *ScrollView) Intercepts(p gfx.Point) bool { return sv.s.barAt(p) != 0 || sv.s.dragBar != 0 }

// Event scrolls on wheel, bar drags and Page Up/Down, Home and End.
func (sv *ScrollView) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		return sv.s.event(e)
	case *KeyEvent:
		return sv.s.keyScroll(e, false)
	}
	return false
}

// ScrollIntoView scrolls so that w, a descendant, is visible.
func (sv *ScrollView) ScrollIntoView(w Widget) {
	if len(sv.children) == 0 {
		return
	}
	sv.showRect(w.WidgetBase().WindowRect())
}

// contentOrigin returns where the content's top left is, in window
// coordinates.
func (sv *ScrollView) contentOrigin() gfx.Point {
	r, off := sv.WindowRect(), sv.ChildOffset()
	return gfx.Point{X: r.X + off.X, Y: r.Y + off.Y}
}

// showRect scrolls so that wr, in window coordinates, is visible with a
// little space around it.
func (sv *ScrollView) showRect(wr gfx.Rect) {
	o := sv.contentOrigin()
	sv.s.reveal(gfx.Rect{X: wr.X - o.X - 8, Y: wr.Y - o.Y - 8, W: wr.W + 16, H: wr.H + 16})
}
