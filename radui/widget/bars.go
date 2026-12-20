package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// NewIconButton returns a flat, square button that shows only an icon,
// as toolbars use. label names it for screen readers and shows as its
// tooltip.
func NewIconButton(ic Icon, label string, onClick func()) *Button {
	b := NewButton("", onClick)
	b.Kind = ButtonFlat
	b.Icon = ic
	b.Label = label
	b.Tooltip = label
	return b
}

// Toolbar is a row of controls, mostly icon buttons, along the top of a
// window or panel. It is a Flex, so Add, SetChildren, Gap, Padding,
// Justify and Background all work, and a NewSpacer pushes later items
// to the far end. Left and Right move focus between its items.
//
// NewToolbar sets the row up (divider, padding, centred items); a zero
// Toolbar is a plain row.
type Toolbar struct {
	Flex
	// Divider draws a line along the bottom edge (the top edge for a
	// StatusBar). NewToolbar turns it on.
	Divider bool
	top     bool // divider on top (status bars)
}

// NewToolbar returns a toolbar holding items.
func NewToolbar(items ...Widget) *Toolbar {
	t := &Toolbar{Divider: true}
	t.Axis, t.Gap, t.Align = Horizontal, 2, AlignCenter
	t.Padding = Insets{Top: 4, Right: 6, Bottom: 4, Left: 6}
	t.SetChildren(items...)
	return t
}

// SetChildren replaces the items. Separators among them are turned
// upright to divide groups of buttons.
func (t *Toolbar) SetChildren(items ...Widget) {
	t.upright(items)
	t.Flex.SetChildren(items...)
}

// Add appends items, turning separators upright like SetChildren.
func (t *Toolbar) Add(items ...Widget) {
	t.upright(items)
	t.Flex.Add(items...)
}

func (t *Toolbar) upright(items []Widget) {
	if t.Axis != Horizontal {
		return
	}
	for _, w := range items {
		if s, ok := w.(*Separator); ok && s.Axis == Horizontal {
			s.Axis = Vertical
			s.AlignSelf = AlignStretch
			s.Margin = Insets{Top: 4, Bottom: 4}
		}
	}
}

// Paint fills the background, if any, and draws the divider.
func (t *Toolbar) Paint(p *Painter) {
	t.Flex.Paint(p)
	if t.Divider {
		r := t.Bounds()
		y := r.H - 1
		if t.top {
			y = 0
		}
		p.Fill(gfx.Rect{Y: y, W: r.W, H: 1}, p.Theme.Border)
	}
}

// Event moves focus between the toolbar's focusable items with Left and
// Right, wrapping at the ends. In a right-to-left toolbar Left moves to
// the next item, which is the one on the left.
func (t *Toolbar) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	if !ok || !k.Pressed || k.Mods&^(window.ModCapsLock|window.ModNumLock) != 0 ||
		(k.Key != window.KeyLeft && k.Key != window.KeyRight) {
		return false
	}
	r := t.Root()
	if r == nil {
		return false
	}
	var items []Widget
	cur := -1
	Walk(t, func(w Widget) bool {
		b := w.WidgetBase()
		if b.Hidden() || b.Disabled() {
			return false
		}
		if b.Focusable() && w != Widget(t) {
			if w == r.Focus() {
				cur = len(items)
			}
			items = append(items, w)
		}
		return true
	})
	if cur < 0 || len(items) < 2 {
		return false
	}
	if t.visualKey(k.Key) == window.KeyRight {
		cur = (cur + 1) % len(items)
	} else {
		cur = (cur - 1 + len(items)) % len(items)
	}
	r.SetFocus(items[cur])
	return true
}

// Access describes the toolbar.
func (t *Toolbar) Access(c *AccessContext) { c.Node.Role = a11y.RoleToolBar }

// StatusBar is a row of short status texts and small controls along the
// bottom of a window, with a divider on top and the theme's text at a
// smaller size. Like Toolbar it is a Flex; SetText keeps a leading
// label for the common one-message case.
//
// Make one with NewStatusBar; the zero StatusBar is not usable.
type StatusBar struct {
	Toolbar
	msg *Label
}

// NewStatusBar returns a status bar holding items, after a message
// label that SetText fills.
func NewStatusBar(items ...Widget) *StatusBar {
	s := &StatusBar{msg: NewLabel("")}
	s.Toolbar = Toolbar{Divider: true, top: true}
	s.Axis, s.Gap, s.Align = Horizontal, 12, AlignCenter
	s.Padding = Insets{Top: 2, Right: 10, Bottom: 2, Left: 10}
	s.msg.Muted = true
	s.msg.Grow = 1
	s.SetChildren(append([]Widget{s.msg}, items...)...)
	s.SetThemeFunc(func(t *Theme) *Theme {
		c := *t
		c.FontSize = t.TypeSize(TypeCaption)
		c.ControlHeight = t.ControlHeight - 6
		return &c
	})
	return s
}

// SetText sets the status message.
func (s *StatusBar) SetText(text string) { s.msg.SetText(text) }

// Text returns the status message.
func (s *StatusBar) Text() string { return s.msg.Text() }

// Message returns the message label, to restyle it or move it.
func (s *StatusBar) Message() *Label { return s.msg }

// Access describes the status bar, named by its message.
func (s *StatusBar) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleStatusBar
	c.Node.Name = s.msg.Text()
}

// IconView shows an Icon at a fixed size: in empty-state messages,
// list rows and headers.
//
// The zero IconView is usable and shows nothing until Icon is set.
type IconView struct {
	Base
	// Icon is what it shows; nil shows nothing.
	Icon Icon
	// Size is the icon's side; 0 means the theme's font size plus 2.
	Size float64
	// Color, when not transparent, replaces the theme's text colour.
	Color gfx.Color
	// Muted draws in the theme's secondary text colour.
	Muted bool
}

// NewIconView returns a view of ic at size (0 for the default).
func NewIconView(ic Icon, size float64) *IconView { return &IconView{Icon: ic, Size: size} }

func (v *IconView) side() float64 {
	if v.Size > 0 {
		return v.Size
	}
	if t := v.Theme(); t != nil {
		return t.FontSize + 2
	}
	return 16
}

// Measure returns the icon's square.
func (v *IconView) Measure(c Constraints) Size {
	s := v.side()
	return c.Clamp(Size{s, s})
}

// Paint draws the icon centred.
func (v *IconView) Paint(p *Painter) {
	if v.Icon == nil {
		return
	}
	col := p.Theme.Text
	if v.Muted {
		col = p.Theme.TextMuted
	}
	if v.Color.A > 0 {
		col = v.Color
	}
	s := min(v.side(), v.rect.W, v.rect.H)
	v.Icon(p, gfx.Rect{X: (v.rect.W - s) / 2, Y: (v.rect.H - s) / 2, W: s, H: s}, col)
}

// Access describes the view as an image named by Base.Label; without a
// label it is decoration and screen readers skip it.
func (v *IconView) Access(c *AccessContext) {
	if v.Label != "" {
		c.Node.Role = a11y.RoleImage
	}
}
