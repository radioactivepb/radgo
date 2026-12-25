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
//
// SetOverflow(true) keeps the toolbar usable in a narrow window: the
// items that do not fit move, from the end, into a menu opened by a
// "More" button (see SetOverflow).
type Toolbar struct {
	Flex
	// Divider draws a line along the bottom edge (the top edge for a
	// StatusBar). NewToolbar turns it on.
	Divider bool
	// OverflowItem, if set, describes an item that moved into the
	// overflow menu. A nil result, or a nil OverflowItem, uses the
	// default: a Button made by Action.Button or Action.ToolButton
	// becomes the action's MenuItem (shortcut and check mark included,
	// following the action while the menu is open), any other Button an
	// entry with its text (or Label), icon and OnClick, a Separator a
	// menu separator, and any other widget is left out of the menu.
	// Other than an action's check mark the default keeps no checked
	// state, so a CheckBox or Switch is left out too: map it here with a
	// MenuItem whose Checked points at its state.
	OverflowItem func(w Widget) *MenuItem
	top          bool    // divider on top (status bars)
	more         *Button // the overflow button, while overflow is on
	over         []Widget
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
	if t.more != nil {
		items = append(items[:len(items):len(items)], t.more)
	}
	t.Flex.SetChildren(items...)
}

// Add appends items, turning separators upright like SetChildren.
func (t *Toolbar) Add(items ...Widget) {
	t.upright(items)
	if t.more == nil {
		t.Flex.Add(items...)
		return
	}
	for _, w := range items {
		t.Flex.Insert(len(t.children)-1, w)
	}
}

// Insert puts w among the children at index i (see Base.Insert). While
// overflow is on, an i past the last item puts w before the More button.
func (t *Toolbar) Insert(i int, w Widget) {
	if t.more != nil {
		i = min(i, len(t.children)-1)
	}
	t.Flex.Insert(i, w)
}

// SetOverflow turns the overflow menu on or off. While it is on, the
// toolbar's last child is a "More" icon button that is shown only when
// the items do not all fit: the items that do not fit, counted from
// the end, then get an empty rectangle (so they are neither painted nor
// clicked) and the More button opens a menu of them, described by
// OverflowItem. Separators and spacers next to the cut stay out of
// sight. Overflow takes precedence over Wrap. If the focus is on an
// item that moves into the menu, the More button takes it.
//
// Children includes the More button, as the last child, while overflow
// is on.
func (t *Toolbar) SetOverflow(on bool) {
	switch {
	case on && t.more == nil:
		t.more = NewIconButton(moreIcon, stringsOf(t).More, t.openOverflow)
		t.Flex.Add(t.more)
	case !on && t.more != nil:
		more := t.more
		t.more, t.over = nil, nil
		t.Flex.Remove(more)
	}
}

// Overflowed returns the items that did not fit at the last layout and
// are in the overflow menu, in order; none while overflow is off.
func (t *Toolbar) Overflowed() []Widget { return append([]Widget(nil), t.over...) }

// items returns the visible children other than the More button.
func (t *Toolbar) items() []Widget {
	vis := t.visible()
	if t.more != nil {
		for i, w := range vis {
			if w == Widget(t.more) {
				vis = append(vis[:i], vis[i+1:]...)
				break
			}
		}
	}
	return vis
}

// Measure returns the size the toolbar wants within c (Widget): with
// overflow on, its items' natural size, without the More button.
func (t *Toolbar) Measure(c Constraints) Size {
	if t.more == nil {
		return t.Flex.Measure(c)
	}
	return t.measure(c, t.items(), false)
}

// Arrange places the items (Widget), moving those that do not fit into
// the overflow menu while overflow is on.
func (t *Toolbar) Arrange() {
	if t.more == nil {
		t.Flex.Arrange()
		return
	}
	inner := t.Padding.Shrink(t.Bounds())
	innerMain := t.main(Size{inner.W, inner.H})
	innerCross := t.cross(Size{inner.W, inner.H})
	items := t.items()
	sizes, total := t.layout(items, Inf, innerCross)
	t.over = t.over[:0]
	if total <= innerMain+wrapSlack {
		t.more.SetRect(gfx.Rect{})
		t.arrangeLine(items, inner)
		return
	}
	mb := t.more.WidgetBase()
	avail := innerMain - t.main(MeasureChild(t.more, t.childConstraints(mb, Inf, innerCross, false))) -
		marginMain(&t.Flex, mb) - t.gap()
	k, used := 0, 0.0
	for i, w := range items {
		m := t.main(sizes[i]) + marginMain(&t.Flex, w.WidgetBase())
		if i > 0 {
			m += t.gap()
		}
		if used+m > avail+wrapSlack {
			break
		}
		used += m
		k++
	}
	for k > 0 && overflowFiller(items[k-1]) {
		k--
	}
	t.over = append(t.over, items[k:]...)
	for _, w := range t.over {
		w.WidgetBase().SetRect(gfx.Rect{})
	}
	t.arrangeLine(append(items[:k:k], t.more), inner)
	// The focus was on an item that just moved into the menu: the More
	// button takes it, so the keyboard user stays in the toolbar. No
	// ancestor scrolls; the window, not the user, changed.
	if r := t.Root(); r != nil && canFocus(t.more, r) {
		for _, w := range t.over {
			if r.focusWithin(w) {
				r.setFocusReveal(t.more, false)
				break
			}
		}
	}
}

// overflowFiller reports whether w only separates or spaces items, so
// it is not worth keeping at the end of a cut toolbar.
func overflowFiller(w Widget) bool {
	switch w.(type) {
	case *Separator, *Spacer:
		return true
	}
	return false
}

// overflowMenu describes the overflowed items as menu items, without
// separators at the ends or two in a row.
func (t *Toolbar) overflowMenu() []*MenuItem {
	var out []*MenuItem
	for _, w := range t.over {
		var it *MenuItem
		if t.OverflowItem != nil {
			it = t.OverflowItem(w)
		}
		if it == nil {
			it = defaultOverflowItem(w)
		}
		if it == nil || it.Separator && (len(out) == 0 || out[len(out)-1].Separator) {
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Separator {
		out = out[:len(out)-1]
	}
	return out
}

func defaultOverflowItem(w Widget) *MenuItem {
	switch w := w.(type) {
	case *Button:
		if w.act != nil {
			// An Action's button (Action.Button, Action.ToolButton): the
			// action's own item, so the label, shortcut, enabled and
			// checked state follow it while the menu is open (#329).
			return w.act.MenuItem()
		}
		label := w.Text()
		if label == "" {
			label = w.Label
		}
		if label == "" {
			label = w.Tooltip
		}
		return &MenuItem{Label: label, Icon: w.Icon, Action: w.Click, Disabled: w.Disabled()}
	case *Separator:
		return Sep()
	}
	return nil
}

// openOverflow shows the overflow menu beside the More button.
// stringsChanged names the More button from the Root's Strings.
func (t *Toolbar) stringsChanged() {
	if t.more != nil {
		t.more.Label = stringsOf(t).More
		t.more.Tooltip = t.more.Label
	}
}

func (t *Toolbar) openOverflow() {
	r := t.Root()
	items := t.overflowMenu()
	if r == nil || t.more == nil || len(items) == 0 {
		return
	}
	side := window.PopupBelow
	switch {
	case t.Axis == Vertical && t.rtl():
		side = window.PopupLeft
	case t.Axis == Vertical:
		side = window.PopupRight
	case t.top:
		side = window.PopupAbove
	}
	m := r.pushMenu(t.more, items, t.more.WindowRect(), side, nil)
	r.reanchor(m.layer, t.more, t.more.WindowRect)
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
		if b.Hidden() || b.Disabled() || t.more != nil && w != Widget(t) && b.rect.Empty() {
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
