package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// SegmentedControl is a row of joined buttons of which exactly one is
// selected: a compact choice between two to five options, such as a
// settings page's "Light | Dark | System" or a view switch "List |
// Grid". It is the same choice as a RadioGroup with a different look;
// use radios for longer labels or more options, which a segmented
// control does not wrap or scroll.
//
// All segments are as wide as the widest, so the control's natural
// width is that times the number of segments. Given more room it
// stretches the segments evenly; given less it truncates their labels.
// Like a Button it keeps its natural height, centred, when its container
// stretches it.
//
// Mouse and touch: a press on a segment selects it. Keyboard: the
// control is one Tab stop; Left and Right (mirrored in a right-to-left
// layout) select the previous and next segment, without wrapping, and
// Home and End the first and last. Each change made by the user calls
// OnChange; Select does not. A disabled control does nothing.
//
// SetSegmentDisabled turns single segments off, for a choice that is
// not there at the moment: the user cannot select one, and the arrow,
// Home and End keys pass over it.
//
// Assistive technologies see a group (named by Base.Label, which a
// segmented control should have, such as "Theme") of radio buttons, one
// per segment, named by the segment's label. A disabled segment's button
// is there too, marked disabled.
//
// Make one with NewSegmentedControl; a SegmentedControl literal is not
// focusable and has no segments.
type SegmentedControl struct {
	Base
	// OnChange, if set, is called with the index of the segment the user
	// selects. It is not called for a press on the segment already
	// selected, nor by Select.
	OnChange func(index int)

	segs  []segItem
	sel   int
	hover int
	bound bindSlot[int] // BindSelected
}

type segItem struct {
	label string
	icon  Icon
	lay   *text.Layout
	off   bool // SetSegmentDisabled
}

// NewSegmentedControl returns a focusable control with one segment per
// label and the first segment selected (none if there are no labels).
func NewSegmentedControl(onChange func(index int), labels ...string) *SegmentedControl {
	s := &SegmentedControl{OnChange: onChange, hover: -1}
	for _, l := range labels {
		s.segs = append(s.segs, segItem{label: l})
	}
	if len(s.segs) == 0 {
		s.sel = -1
	}
	s.SetFocusable(true)
	return s
}

// Len returns the number of segments.
func (s *SegmentedControl) Len() int { return len(s.segs) }

// SegmentLabel returns the label of segment i. It panics if i is out of range.
func (s *SegmentedControl) SegmentLabel(i int) string { return s.segs[i].label }

// SetSegmentLabel changes the label of segment i. It panics if i is out of
// range.
func (s *SegmentedControl) SetSegmentLabel(i int, label string) {
	if s.segs[i].label != label {
		s.segs[i].label, s.segs[i].lay = label, nil
		s.changed()
	}
}

// SetSegmentIcon sets the icon drawn before the label of segment i, in the
// text colour; nil removes it. A segment with an icon and an empty label
// shows only the icon: give the control's segments labels anyway, or
// screen readers have no name for it. Icons are drawn as given, not
// flipped. It panics if i is out of range.
func (s *SegmentedControl) SetSegmentIcon(i int, ic Icon) {
	s.segs[i].icon = ic
	s.Relayout()
	s.Invalidate()
}

// SetSegmentDisabled says whether the user is kept from selecting
// segment i, which is then drawn muted. Select and a bound value can
// still select it, and disabling the selected segment leaves it
// selected. It panics if i is out of range.
func (s *SegmentedControl) SetSegmentDisabled(i int, disabled bool) {
	if s.segs[i].off != disabled {
		s.segs[i].off = disabled
		s.Invalidate()
		s.accessChanged()
	}
}

// SegmentDisabled reports whether SetSegmentDisabled has disabled
// segment i. It panics if i is out of range.
func (s *SegmentedControl) SegmentDisabled(i int) bool { return s.segs[i].off }

// next returns the first segment the user can select going from from
// towards step (1 or -1), or from when there is none that way.
func (s *SegmentedControl) next(from, step int) int {
	for i := from + step; i >= 0 && i < len(s.segs); i += step {
		if !s.segs[i].off {
			return i
		}
	}
	return from
}

// Selected returns the index of the selected segment, or -1 when there
// are no segments or Select(-1) cleared the selection.
func (s *SegmentedControl) Selected() int { return s.sel }

// Select selects segment i without calling OnChange; -1 clears the
// selection. Other out-of-range values are ignored.
func (s *SegmentedControl) Select(i int) {
	if i < -1 || i >= len(s.segs) || i == s.sel {
		return
	}
	s.sel = i
	s.Invalidate()
	s.accessChanged()
}

// BindSelected keeps the selected segment and v in step until unbind:
// the control selects v's value now and whenever it changes (as Select:
// -1 clears, other values outside the segments are ignored), and the
// user's choices set v before OnChange is called. Binding again (or
// BindSelected(nil)) ends the previous binding. See Bind.
func (s *SegmentedControl) BindSelected(v *Value[int]) (unbind func()) {
	return s.bound.bind(v, s.Select)
}

func (s *SegmentedControl) changed() {
	s.Relayout()
	s.Invalidate()
	s.accessChanged()
}

// pick selects segment i for the user, calling OnChange.
func (s *SegmentedControl) pick(i int) {
	if i < 0 || i >= len(s.segs) || i == s.sel || s.segs[i].off || s.Disabled() {
		return
	}
	s.Select(i)
	s.bound.report(i, s.Selected, func(i int) {
		if s.OnChange != nil {
			s.OnChange(i)
		}
	})
}

// ThemeChanged drops the cached text layouts.
func (s *SegmentedControl) ThemeChanged() {
	for i := range s.segs {
		s.segs[i].lay = nil
	}
}

func (s *SegmentedControl) layout(i int) *text.Layout {
	g := &s.segs[i]
	if g.lay == nil {
		g.lay = s.Theme().Body().Layout(g.label, text.Options{})
	}
	return g.lay
}

// Segmented control metrics, in logical pixels.
const (
	segInset = 2  // between the track and the selected segment
	segPad   = 12 // between a segment's edge and its content
	segIcon  = 16 // icon square
	segGap   = 6  // between an icon and its label
)

// content is the width of segment i's icon and label.
func (s *SegmentedControl) content(i int) float64 {
	w := 0.0
	if s.segs[i].label != "" {
		w = s.layout(i).Width
	}
	if s.segs[i].icon != nil {
		w += segIcon
		if s.segs[i].label != "" {
			w += segGap
		}
	}
	return w
}

// height is the track's height.
func (s *SegmentedControl) height() float64 {
	t := s.Theme()
	return max(t.ControlHeight, t.Body().Metrics().LineHeight()+2*segInset+4)
}

// Measure returns the natural size: every segment as wide as the
// widest, and the theme's control height.
func (s *SegmentedControl) Measure(c Constraints) Size {
	if s.Theme() == nil || len(s.segs) == 0 {
		return c.Clamp(Size{})
	}
	w := 0.0
	for i := range s.segs {
		w = max(w, s.content(i))
	}
	w += 2 * segPad
	return c.Clamp(Size{w*float64(len(s.segs)) + 2*segInset, s.height()})
}

// Overflows is true: the focus ring is drawn outside.
func (s *SegmentedControl) Overflows() bool { return true }

// track is the control's outline: its natural height, centred.
func (s *SegmentedControl) track() gfx.Rect {
	h := min(s.height(), s.rect.H)
	return gfx.Rect{Y: (s.rect.H - h) / 2, W: s.rect.W, H: h}
}

// segRect is segment i's rectangle inside the track, mirrored in a
// right-to-left layout.
func (s *SegmentedControl) segRect(i int) gfx.Rect {
	tr := s.track().Inset(segInset)
	w := tr.W / float64(len(s.segs))
	r := gfx.Rect{X: tr.X + float64(i)*w, Y: tr.Y, W: w, H: tr.H}
	if s.rtl() {
		r = mirrorX(r, s.rect.W)
	}
	return r
}

// segAt returns the segment under p, or -1. The inset at the ends of
// the track belongs to the end segments.
func (s *SegmentedControl) segAt(p gfx.Point) int {
	n := len(s.segs)
	if n == 0 || !contains(s.track(), p) {
		return -1
	}
	tr := s.track().Inset(segInset)
	x := p.X
	if s.rtl() {
		x = s.rect.W - x
	}
	if tr.W <= 0 {
		return 0
	}
	i := int(math.Floor((x - tr.X) / (tr.W / float64(n))))
	return min(max(i, 0), n-1)
}

// HitTest takes presses on the track only.
func (s *SegmentedControl) HitTest(p gfx.Point) bool { return contains(s.track(), p) }

// PaintsHover reports that the control paints its hover state.
func (s *SegmentedControl) PaintsHover() bool { return true }

// Paint draws the track, the raised selected segment, the separators
// between the others, the labels and the focus ring.
func (s *SegmentedControl) Paint(p *Painter) {
	if len(s.segs) == 0 {
		return
	}
	t := p.Theme
	tr := s.track()
	rad := min(t.Radius, tr.H/2)
	dis := s.Disabled()
	p.FillRound(tr, rad, Mix(t.Text, t.Window, 0.9))
	inner := max(0, rad-segInset)
	for i := range s.segs {
		r := s.segRect(i)
		switch {
		case i == s.sel:
			face := t.Control
			if dis || s.segs[i].off {
				face = Mix(face, t.Window, 0.55)
			}
			p.FillRound(r, inner, face)
			p.StrokeRound(r, inner, t.BorderWidth, Mix(t.Border, face, 0.4))
		case i == s.hover && !dis && !s.segs[i].off:
			p.FillRound(r, inner, t.Hover)
		}
		// A separator between two neighbours that are both unselected.
		if i > 0 && i != s.sel && i-1 != s.sel {
			x := r.X
			if s.rtl() {
				x = r.X + r.W
			}
			p.Line(x, r.Y+r.H*0.25, x, r.Y+r.H*0.75, 1, Mix(t.Text, t.Window, 0.75))
		}
	}
	for i := range s.segs {
		s.paintContent(p, i, dis || s.segs[i].off)
	}
	if s.focused && s.Root().WindowFocused() {
		p.FocusRing(tr, rad)
	}
}

// paintContent draws segment i's icon and label, centred, truncating
// the label when the segment is too narrow.
func (s *SegmentedControl) paintContent(p *Painter, i int, dis bool) {
	t := p.Theme
	g := s.segs[i]
	fg := t.Text
	if dis {
		fg = t.TextDisabled
	}
	r := s.segRect(i)
	avail := max(1, r.W-2*segPad)
	var l *text.Layout
	lw := 0.0
	if g.label != "" {
		l = s.layout(i)
		room := avail
		if g.icon != nil {
			room -= segIcon + segGap
		}
		if l.Width > room {
			l = t.Body().Layout(g.label, text.Options{MaxWidth: max(1, room), Truncate: true})
		}
		lw = l.Width
	}
	w := lw
	if g.icon != nil {
		w += segIcon
		if l != nil {
			w += segGap
		}
	}
	// Lay out left to right from the content's start, then mirror
	// within the segment.
	x := r.X + (r.W-min(w, avail))/2
	put := func(at, width float64) float64 {
		if s.rtl() {
			return 2*r.X + r.W - at - width
		}
		return at
	}
	if g.icon != nil {
		g.icon(p, gfx.Rect{X: put(x, segIcon), Y: r.Y + (r.H-segIcon)/2, W: segIcon, H: segIcon}, fg)
		x += segIcon + segGap
	}
	if l != nil {
		p.DrawLayout(l, put(x, lw), r.Y+(r.H-l.Height)/2, fg)
	}
}

// Event selects segments on a press and with the arrow, Home and End
// keys.
func (s *SegmentedControl) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter, PointerLeave:
			i := -1
			if e.Kind != PointerLeave {
				i = s.segAt(e.Pos)
			}
			if i != s.hover {
				s.hover = i
				s.Invalidate()
			}
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			i := s.segAt(e.Pos)
			s.pick(i)
			return i >= 0
		case PointerUp:
			return e.Button == window.ButtonLeft
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) || len(s.segs) == 0 {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if m != 0 {
			return false
		}
		switch k := s.visualKey(e.Key); {
		case k == window.KeyRight:
			s.pick(s.next(s.sel, 1))
		case k == window.KeyLeft && s.sel >= 0:
			s.pick(s.next(s.sel, -1))
		case k == window.KeyLeft, e.Key == window.KeyHome:
			s.pick(s.next(-1, 1))
		case e.Key == window.KeyEnd:
			s.pick(s.next(len(s.segs), -1))
		default:
			return false
		}
		return true
	}
	return false
}

// Access describes the control as a group of radio buttons, one per
// segment (Accessible).
func (s *SegmentedControl) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	if len(s.segs) == 0 {
		return
	}
	for i, g := range s.segs {
		n := c.Virtual(i, s.segRect(i))
		n.Role = a11y.RoleRadioButton
		n.Name = g.label
		n.States |= a11y.Checkable
		if i == s.sel {
			n.States |= a11y.Checked
		}
		if g.off {
			n.States |= a11y.Disabled
		} else {
			n.Actions = []a11y.Action{a11y.Click}
		}
	}
	if s.sel >= 0 {
		c.FocusVirtual(s.sel)
	} else {
		c.FocusVirtual(max(0, s.next(-1, 1)))
	}
}

// AccessRequest selects segment key for an assistive technology
// (AccessActor).
func (s *SegmentedControl) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || key >= len(s.segs) || r.Kind != a11y.DoAction || s.segs[key].off || s.Disabled() {
		return false
	}
	if r.Action != a11y.Click && r.Action != a11y.Focus {
		return false
	}
	s.pick(key)
	return true
}
