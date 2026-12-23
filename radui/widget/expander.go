package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Expander is a titled section whose content can be shown or hidden by
// clicking the title, as in settings pages and sidebars ("Tags",
// "Recent"). The header takes focus; Space or Enter toggles it, Right
// opens and Left closes it (the other way round in a right-to-left
// layout, where the chevron is at the right and points left). It is a
// vertical Flex of the header and the content.
//
// Make one with NewExpander; the zero Expander is not usable.
type Expander struct {
	Flex
	// OnToggle is called after the user opens or closes the section,
	// and by Toggle. SetExpanded does not call it.
	OnToggle func(expanded bool)

	header  *expanderHeader
	content Widget
	// reveal is how much of the content the Expander shows, 0 to 1:
	// 1 when open and 0 when closed, in between while it slides
	// (Root.Transitions).
	reveal   float64
	slide    motion
	ownClip  bool // the clip setting from before a slide
	clipping bool // the slide set the clip
}

// NewExpander returns a closed section titled title showing content
// when open.
func NewExpander(title string, content Widget) *Expander {
	x := &Expander{content: content}
	x.Axis, x.Gap = Vertical, 0
	x.header = &expanderHeader{x: x, title: NewLabel(title), row: Row()}
	x.header.title.Style = Bold
	x.header.title.Grow, x.header.title.Shrink = 1, 1
	x.header.row.SetChildren(x.header.title)
	x.header.row.Gap = 6
	x.header.SetChildren(x.header.row)
	x.header.SetFocusable(true)
	if content != nil {
		content.WidgetBase().SetHidden(true)
		x.SetChildren(x.header, content)
	} else {
		x.SetChildren(x.header)
	}
	return x
}

// Title returns the header text.
func (x *Expander) Title() string { return x.header.title.Text() }

// SetTitle changes the header text.
func (x *Expander) SetTitle(s string) { x.header.title.SetText(s) }

// TitleLabel returns the header's label, to restyle it.
func (x *Expander) TitleLabel() *Label { return x.header.title }

// SetTrailing puts w at the right end of the header, such as a count or
// an add button; nil removes it. Clicks on a focusable w go to w, not
// the header.
func (x *Expander) SetTrailing(w Widget) {
	kids := []Widget{x.header.title}
	if w != nil {
		kids = append(kids, w)
	}
	x.header.row.SetChildren(kids...)
}

// Content returns the section's content.
func (x *Expander) Content() Widget { return x.content }

// SetContent replaces the content, keeping the open or closed state.
func (x *Expander) SetContent(w Widget) {
	open := x.Expanded()
	x.slide.cancel()
	if x.clipping {
		x.clip, x.clipping = x.ownClip, false
	}
	if x.content != nil && x.content != w && !open {
		x.content.WidgetBase().SetHidden(true) // was sliding closed
	}
	x.content = w
	if w == nil {
		x.SetChildren(x.header)
		return
	}
	w.WidgetBase().SetHidden(!open)
	x.SetChildren(x.header, w)
}

// Expanded reports whether the content is shown.
func (x *Expander) Expanded() bool { return x.header.open }

// SetExpanded shows or hides the content. It does not call OnToggle.
func (x *Expander) SetExpanded(open bool) {
	if open == x.header.open {
		return
	}
	x.header.open = open
	x.header.Invalidate()
	x.header.accessChanged()
	x.Relayout()
	if x.content == nil {
		x.reveal = 0
		if open {
			x.reveal = 1
		}
		return
	}
	// The content shows at once when opening; when closing it stays
	// until the slide ends. With Root.Transitions the height slides
	// between the two, clipping the content.
	content := x.content
	if open {
		content.WidgetBase().SetHidden(false)
	}
	from, to := x.reveal, 0.0
	if open {
		to = 1
	}
	if !x.slide.running() {
		x.ownClip = x.clip
	}
	x.slide.run(&x.Base, transitionLong, EaseInOut, func(v float64) {
		x.reveal = Lerp(from, to, v)
		if v < 1 {
			x.clip, x.clipping = true, true
		} else {
			if x.clipping {
				x.clip, x.clipping = x.ownClip, false
			}
			if !open && x.content == content {
				content.WidgetBase().SetHidden(true)
			}
		}
		x.Relayout()
	})
}

// Measure returns the size the Expander wants within c (Widget): the
// header and the open content, or the part of it shown while it
// slides open or closed.
func (x *Expander) Measure(c Constraints) Size {
	s := x.Flex.Measure(c)
	if !x.slide.running() || x.content == nil {
		return s
	}
	hh := MeasureChild(x.header, Constraints{MaxW: c.MaxW, MaxH: c.MaxH}).H
	s.H = hh + max(0, s.H-hh)*clamp(x.reveal, 0, 1)
	return c.Clamp(s)
}

// Toggle flips the section as a click would, calling OnToggle.
func (x *Expander) Toggle() {
	x.SetExpanded(!x.header.open)
	if x.OnToggle != nil {
		x.OnToggle(x.header.open)
	}
}

// expanderHeader is the clickable title row.
type expanderHeader struct {
	Base
	x     *Expander
	row   *Flex
	title *Label
	open  bool
}

func (h *expanderHeader) chevronW() float64 { return h.Theme().FontSize + 4 }

// Measure sizes the header: chevron, then the title row, at least a control
// height tall.
func (h *expanderHeader) Measure(c Constraints) Size {
	t := h.Theme()
	cw := h.chevronW()
	in := c
	in.MaxW = max(0, c.MaxW-cw-t.Padding*0.6)
	in.MinW = 0
	s := MeasureChild(h.row, in)
	return c.Clamp(Size{s.W + cw + t.Padding*0.6, max(t.ControlHeight, s.H)})
}

// Arrange places the title row after the chevron: at its right, or
// right to left at its left.
func (h *expanderHeader) Arrange() {
	cw := h.chevronW()
	x := cw + h.Theme().Padding*0.2
	r := gfx.Rect{X: x, Y: 0, W: max(0, h.rect.W-x-h.Theme().Padding*0.4), H: h.rect.H}
	if h.rtl() {
		r = mirrorX(r, h.rect.W)
	}
	h.row.WidgetBase().SetRect(r)
}

// PaintsHover reports true: the header draws its own hover highlight.
func (h *expanderHeader) PaintsHover() bool { return true }

// Overflows reports true: the focus ring is drawn past the header's bounds.
func (h *expanderHeader) Overflows() bool { return true }

// Paint draws the hover highlight, the chevron and the focus ring.
func (h *expanderHeader) Paint(p *Painter) {
	t := p.Theme
	r := h.Bounds()
	if h.hovered {
		p.FillRound(r, t.Radius, t.Hover)
	}
	dir, cx := 0, h.chevronW()/2+2 // closed, pointing toward the end
	if h.rtl() {
		dir, cx = 2, r.W-cx
	}
	if h.open {
		dir = 1
	}
	p.Chevron(cx, r.H/2, 9, dir, 1.6, t.TextMuted)
	if h.focused && h.Root().WindowFocused() {
		p.FocusRing(r, t.Radius)
	}
}

// Event toggles the expander on a click or Space/Enter, and opens or closes it
// with Right/Left.
func (h *expanderHeader) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerDown:
			return e.Button == window.ButtonLeft
		case PointerUp:
			if e.Button == window.ButtonLeft && contains(h.Bounds(), e.Pos) {
				h.x.Toggle()
			}
			return true
		}
	case *KeyEvent:
		if !e.Pressed || commandMods(e) {
			return false
		}
		switch h.visualKey(e.Key) { // right to left, Left opens
		case window.KeySpace, window.KeyEnter, window.KeyKPEnter:
			if !e.Repeat { // holding the key toggles once
				h.x.Toggle()
			}
			return true
		case window.KeyRight:
			if !h.open {
				h.x.Toggle()
			}
			return true
		case window.KeyLeft:
			if h.open {
				h.x.Toggle()
			}
			return true
		}
	}
	return false
}

// Access describes the header as an expandable button (Accessible).
func (h *expanderHeader) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleButton
	c.Node.Name = h.title.Text()
	c.Node.States |= a11y.Expandable
	if h.open {
		c.Node.States |= a11y.Expanded
		c.Node.Actions = []a11y.Action{a11y.Click, a11y.Collapse}
	} else {
		c.Node.Actions = []a11y.Action{a11y.Click, a11y.Expand}
	}
}

// AccessRequest toggles, expands or collapses the expander (AccessActor).
func (h *expanderHeader) AccessRequest(key int, r a11y.Request) bool {
	if key != -1 || r.Kind != a11y.DoAction {
		return false
	}
	switch r.Action {
	case a11y.Click:
		h.x.Toggle()
	case a11y.Expand:
		if !h.open {
			h.x.Toggle()
		}
	case a11y.Collapse:
		if h.open {
			h.x.Toggle()
		}
	default:
		return false
	}
	return true
}
