package widget

import (
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
)

// EmptyState fills a view that has nothing to show: a large muted icon,
// a title ("No results"), a line of explanation ("Try another search")
// and, optionally, a button for the obvious next step ("New note"). The
// block is centred in the widget's rectangle, its text centred and
// wrapped at about 26 times the body text size.
//
// Show one in place of the content, or give it to List.SetPlaceholder
// (or Table.SetPlaceholder) to have it fill the list while the list has
// no rows.
//
// Assistive technologies read the title (as a heading), the text and
// the button; the icon is decoration.
//
// Make one with NewEmptyState; the zero EmptyState is not usable.
type EmptyState struct {
	Base
	// Icon, if set, is drawn above the title, 48 logical pixels square,
	// in the muted text colour.
	Icon Icon

	title  *Label
	text   *Label
	action *Button
	iconR  gfx.Rect
}

// EmptyState metrics, in logical pixels.
const emptyIcon = 48

// NewEmptyState returns an empty state with an icon (nil for none), a
// title and an explanation; an empty title or text is left out.
func NewEmptyState(icon Icon, title, body string) *EmptyState {
	e := &EmptyState{Icon: icon}
	e.title = &Label{text: title, Role: TypeTitle, Wrap: true, Align: text.AlignCenter}
	e.text = &Label{text: body, Muted: true, Wrap: true, Align: text.AlignCenter}
	e.title.SetHidden(title == "")
	e.text.SetHidden(body == "")
	e.SetChildren(e.title, e.text)
	return e
}

// Title returns the title.
func (e *EmptyState) Title() string { return e.title.Text() }

// SetTitle changes the title; "" leaves it out.
func (e *EmptyState) SetTitle(s string) {
	e.title.SetText(s)
	e.title.SetHidden(s == "")
	e.Relayout()
}

// Text returns the explanation.
func (e *EmptyState) Text() string { return e.text.Text() }

// SetText changes the explanation; "" leaves it out.
func (e *EmptyState) SetText(s string) {
	e.text.SetText(s)
	e.text.SetHidden(s == "")
	e.Relayout()
}

// SetAction shows a primary button labelled label under the text that
// runs onClick, or changes the one shown. An empty label removes the
// button.
func (e *EmptyState) SetAction(label string, onClick func()) {
	switch {
	case label == "" && e.action != nil:
		e.Remove(e.action)
		e.action = nil
	case label == "":
	case e.action == nil:
		e.action = NewPrimaryButton(label, onClick)
		e.Add(e.action)
	default:
		e.action.SetText(label)
		e.action.OnClick = onClick
	}
	e.Relayout()
}

// Action returns the button SetAction made, or nil, so that its look
// (Kind, Icon) can be changed.
func (e *EmptyState) Action() *Button { return e.action }

// textW is the width the text wraps at inside a rectangle w wide.
func (e *EmptyState) textW(w float64) float64 {
	t := e.Theme()
	return max(0, min(w-2*t.Spacing, 26*t.FontSize))
}

// block measures the visible parts for a width of w: their sizes, in
// order (the icon first when set), and the block's size.
func (e *EmptyState) block(w float64) (sizes []Size, all Size) {
	t := e.Theme()
	tw := e.textW(w)
	if e.Icon != nil {
		sizes = append(sizes, Size{emptyIcon, emptyIcon})
	}
	for _, ch := range e.children {
		if ch.WidgetBase().hidden {
			continue
		}
		sizes = append(sizes, MeasureChild(ch, Constraints{MaxW: tw, MaxH: Inf}))
	}
	for i, s := range sizes {
		all.W = max(all.W, s.W)
		all.H += s.H
		if i > 0 {
			all.H += t.Spacing
			if i == len(sizes)-1 && e.action != nil && !e.action.hidden {
				all.H += t.Spacing // a little more room above the button
			}
		}
	}
	return sizes, all
}

// Measure returns the block's size plus a margin of the theme's
// spacing all round.
func (e *EmptyState) Measure(c Constraints) Size {
	t := e.Theme()
	_, s := e.block(c.MaxW)
	return c.Clamp(Size{s.W + 2*t.Spacing, s.H + 2*t.Spacing})
}

// Arrange centres the block, and each part in it, in the rectangle. A
// block taller than the rectangle starts at its top.
func (e *EmptyState) Arrange() {
	t := e.Theme()
	sizes, all := e.block(e.rect.W)
	y := max(t.Spacing, (e.rect.H-all.H)/2)
	k := 0
	e.iconR = gfx.Rect{}
	if e.Icon != nil {
		e.iconR = gfx.Rect{X: (e.rect.W - emptyIcon) / 2, Y: y, W: emptyIcon, H: emptyIcon}
		y += emptyIcon + t.Spacing
		k++
	}
	for _, ch := range e.children {
		if ch.WidgetBase().hidden {
			continue
		}
		s := sizes[k]
		if ch == Widget(e.action) && k > 0 {
			y += t.Spacing
		}
		ch.WidgetBase().SetRect(gfx.Rect{X: (e.rect.W - s.W) / 2, Y: y, W: s.W, H: s.H})
		y += s.H + t.Spacing
		k++
	}
}

// Paint draws the icon; the title, text and button paint themselves.
func (e *EmptyState) Paint(p *Painter) {
	if e.Icon != nil && e.iconR.W > 0 {
		col := p.Theme.TextMuted
		if e.Disabled() {
			col = p.Theme.TextDisabled
		}
		e.Icon(p, e.iconR, col)
	}
}

// SetPlaceholder makes w (an EmptyState, typically) fill the list while
// it has no rows: "No notes yet", or "No results" under a search that
// matched nothing. nil removes it. The list holds w as a child only
// while Count is 0, so only then is it painted, in the accessibility
// tree and able to take the focus (its button). A Tree and a ListOf
// show it when they have no rows; see also Table.SetPlaceholder.
func (l *List) SetPlaceholder(w Widget) {
	if w == l.placeholder {
		return
	}
	if old := l.placeholder; old != nil && containsWidget(l.children, old) {
		l.leavePlaceholder()
		l.Remove(old)
	}
	l.placeholder = w
	l.Relayout()
	l.Invalidate()
}

// Placeholder returns the widget SetPlaceholder set, or nil.
func (l *List) Placeholder() Widget { return l.placeholder }

// shownPlaceholder returns the placeholder when the list shows it.
func (l *List) shownPlaceholder() Widget {
	if l.count == 0 {
		return l.placeholder
	}
	return nil
}

// leavePlaceholder moves the focus from the placeholder to the list when
// rows replace it, as when a focused row scrolls away, instead of
// letting it drop with the placeholder.
func (l *List) leavePlaceholder() {
	ph, r, me := l.placeholder, l.root, l.self
	if ph != nil && r != nil && me != nil && containsWidget(l.children, ph) && r.focusWithin(ph) && canFocus(me, r) {
		r.setFocusReveal(me, false)
	}
}

// SetPlaceholder makes w fill the space under the header while the
// table has no rows; see List.SetPlaceholder.
func (t *Table) SetPlaceholder(w Widget) { t.list.SetPlaceholder(w) }
