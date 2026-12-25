package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// SplitView shows two widgets side by side (Horizontal) or one above the
// other (Vertical) with a divider between them that can be dragged, or
// moved with the arrow keys once focused. In a right-to-left layout
// (Base.Direction) a Horizontal split is the mirror image: the first
// pane is at the right, Ratio is measured from the right edge, and Left
// and Right move the divider on screen as they do left to right.
//
// Make one with NewSplitView; the zero SplitView has no panes.
type SplitView struct {
	Base
	// Axis is Horizontal for panes side by side, Vertical for one
	// above the other.
	Axis Axis
	// Ratio is the first pane's share of the room, from 0 to 1.
	Ratio float64
	// MinFirst and MinSecond are the smallest sizes the panes may be
	// given, in logical pixels.
	MinFirst, MinSecond float64
	// OnChange, if set, is called when the user moves the divider (drag,
	// keys, assistive technology). SetRatio does not call it.
	OnChange func(ratio float64)

	first, second Widget
	handle        *splitHandle
	dragging      bool
	dragOff       float64
	hot           bool
}

// splitHandle is the divider: a child of its own, so that clicks in the
// panes do not focus the split view.
type splitHandle struct {
	Base
	s     *SplitView
	ratio float64 // Ratio at the last layout
}

// splitBar is the divider's thickness, including its grab margin.
const splitBar = 7

// NewSplitView returns a split view of a and b with the divider in the
// middle.
func NewSplitView(axis Axis, a, b Widget) *SplitView {
	s := &SplitView{Axis: axis, Ratio: 0.5, MinFirst: 60, MinSecond: 60, first: a, second: b}
	s.handle = &splitHandle{s: s}
	s.handle.SetFocusable(true)
	s.Add(a, b, s.handle)
	return s
}

// SetRatio moves the divider, clamped to 0 to 1, without calling
// OnChange.
func (s *SplitView) SetRatio(r float64) {
	r = clamp(r, 0, 1)
	if r != s.Ratio {
		s.Ratio = r
		s.Relayout()
	}
}

func (s *SplitView) length() float64 {
	if s.Axis == Horizontal {
		return s.rect.W
	}
	return s.rect.H
}

// barPos returns where the divider starts along the axis.
func (s *SplitView) barPos() float64 {
	room := s.length() - splitBar
	if room <= 0 {
		return 0
	}
	p := s.Ratio * room
	lo, hi := s.MinFirst, room-s.MinSecond
	if lo > hi {
		return clamp(p, 0, room)
	}
	return clamp(p, lo, hi)
}

func (s *SplitView) barRect() gfx.Rect {
	p := s.barPos()
	if s.Axis == Horizontal {
		return s.mirror(gfx.Rect{X: p, W: splitBar, H: s.rect.H})
	}
	return gfx.Rect{Y: p, W: s.rect.W, H: splitBar}
}

// Measure returns the size the SplitView wants within c (Widget).
func (s *SplitView) Measure(c Constraints) Size {
	a := MeasureChild(s.first, c.Loosen())
	b := MeasureChild(s.second, c.Loosen())
	if s.Axis == Horizontal {
		return c.Clamp(Size{max(a.W, s.MinFirst) + splitBar + max(b.W, s.MinSecond), max(a.H, b.H)})
	}
	return c.Clamp(Size{max(a.W, b.W), max(a.H, s.MinFirst) + splitBar + max(b.H, s.MinSecond)})
}

// Arrange places the SplitView's children in its bounds (Widget).
func (s *SplitView) Arrange() {
	p := s.barPos()
	if s.Axis == Horizontal {
		s.first.WidgetBase().SetRect(s.mirror(gfx.Rect{W: p, H: s.rect.H}))
		s.second.WidgetBase().SetRect(s.mirror(gfx.Rect{X: p + splitBar, W: max(0, s.rect.W-p-splitBar), H: s.rect.H}))
	} else {
		s.first.WidgetBase().SetRect(gfx.Rect{W: s.rect.W, H: p})
		s.second.WidgetBase().SetRect(gfx.Rect{Y: p + splitBar, W: s.rect.W, H: max(0, s.rect.H-p-splitBar)})
	}
	s.handle.SetRect(s.barRect())
	// The divider's value can change while it stays where it is, against
	// MinFirst or MinSecond.
	if s.Ratio != s.handle.ratio {
		s.handle.ratio = s.Ratio
		s.handle.accessChanged()
	}
}

// mirror places a rectangle of a Horizontal split laid out left to
// right in the split's direction.
func (s *SplitView) mirror(r gfx.Rect) gfx.Rect {
	if s.Axis == Horizontal && s.rtl() {
		return mirrorX(r, s.rect.W)
	}
	return r
}

// Paint draws the divider, highlighted while hovered or dragged.
func (h *splitHandle) Paint(p *Painter) {
	focused := h.focused && h.Root().WindowFocused()
	paintDivider(p, h.Bounds(), h.s.Axis, h.s.hot || h.s.dragging, focused)
}

// paintDivider draws a SplitView or Panes divider in r: a line across
// the axis, and a grip while it is hot (hovered or dragged) or focused.
func paintDivider(p *Painter, r gfx.Rect, axis Axis, hot, focused bool) {
	t := p.Theme
	c := t.Border
	if hot {
		c = t.BorderStrong
	}
	if focused {
		c = t.Accent
	}
	if axis == Horizontal {
		p.Fill(gfx.Rect{X: r.X + splitBar/2 - 0.5, Y: r.Y, W: 1, H: r.H}, c)
		if hot || focused {
			p.FillRound(gfx.Rect{X: r.X + 2, Y: r.H/2 - 12, W: 3, H: 24}, 1.5, c)
		}
	} else {
		p.Fill(gfx.Rect{X: r.X, Y: r.Y + splitBar/2 - 0.5, W: r.W, H: 1}, c)
		if hot || focused {
			p.FillRound(gfx.Rect{X: r.W/2 - 12, Y: r.Y + 2, W: 24, H: 3}, 1.5, c)
		}
	}
}

// Cursor shows the resize arrows over the divider.
func (h *splitHandle) Cursor() window.Cursor {
	if h.s.Axis == Horizontal {
		return window.CursorResizeEW
	}
	return window.CursorResizeNS
}

// along returns p's position along the axis, from the first pane's
// side: from the right in a right-to-left Horizontal split.
func (s *SplitView) along(p gfx.Point) float64 {
	if s.Axis == Horizontal {
		if s.rtl() {
			return s.rect.W - p.X
		}
		return p.X
	}
	return p.Y
}

func (s *SplitView) moveTo(pos float64) {
	room := s.length() - splitBar
	if room <= 0 || math.IsNaN(pos) {
		return // a NaN position leaves the divider (radui-go issue #177)
	}
	lo, hi := s.MinFirst, room-s.MinSecond
	if lo <= hi {
		pos = clamp(pos, lo, hi)
	}
	r := clamp(pos/room, 0, 1)
	if r != s.Ratio {
		s.Ratio = r
		s.Relayout()
		if s.OnChange != nil {
			s.OnChange(r)
		}
	}
}

// Event drags the divider with the pointer and tracks hover.
func (h *splitHandle) Event(e Event) bool {
	s := h.s
	switch e := e.(type) {
	case *PointerEvent:
		// In the split view's coordinates.
		pos := gfx.Point{X: e.Pos.X + h.rect.X, Y: e.Pos.Y + h.rect.Y}
		switch e.Kind {
		case PointerMove, PointerEnter:
			if s.dragging {
				s.moveTo(s.along(pos) - s.dragOff)
			} else if !s.hot {
				s.hot = true
				h.Invalidate()
			}
			return true
		case PointerLeave:
			if s.hot {
				s.hot = false
				h.Invalidate()
			}
		case PointerDown:
			if e.Button == window.ButtonLeft {
				s.dragging = true
				s.dragOff = s.along(pos) - s.barPos()
				h.Invalidate()
				return true
			}
		case PointerUp, PointerCancel:
			if s.dragging {
				s.dragging = false
				h.Invalidate()
				return true
			}
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) {
			return false
		}
		step := 10.0
		if e.Mods.Has(window.ModShift) {
			step = 50
		}
		back, fwd := window.KeyLeft, window.KeyRight
		if s.Axis == Vertical {
			back, fwd = window.KeyUp, window.KeyDown
		}
		k := e.Key
		if s.Axis == Horizontal {
			k = h.visualKey(k) // Left moves the divider left on screen
		}
		switch k {
		case back:
			s.moveTo(s.barPos() - step)
		case fwd:
			s.moveTo(s.barPos() + step)
		case window.KeyHome:
			s.moveTo(0)
		case window.KeyEnd:
			s.moveTo(s.length())
		default:
			return false
		}
		return true
	case *FocusEvent:
		h.Invalidate()
	}
	return false
}
