package widget

import (
	"strconv"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// BadgeKind selects a Badge's colours from the theme. Text on a coloured
// badge is white (or the theme's AccentText), on a shade of the colour
// deep enough for it to read well; a Dot badge has the colour itself.
type BadgeKind uint8

const (
	BadgeNeutral BadgeKind = iota // a grey pill: counts and labels that need no attention
	BadgeAccent                   // the accent colour: unread counts, "New"
	BadgeDanger                   // the Danger colour: errors, mentions
	BadgeWarning                  // the Warning colour
	BadgeSuccess                  // the Success colour
)

// DefaultBadgeMax is the largest count a count Badge shows in full when
// its Max is 0: larger counts read "99+".
const DefaultBadgeMax = 99

// Badge is a small pill with a short text or a count: the number of
// unread messages beside a chat, a status word ("New", "Beta"). With
// Dot set it is a small dot of the same colour without text, for
// "something new here". A badge takes no input and no focus.
//
// A count badge (NewCountBadge, SetCount) shows nothing while its count
// is 0 or less: it measures 0 by 0 and paints nothing, so it can stay in
// its row. A Flex still keeps its gap around it; call SetHidden as well
// to drop that.
//
// The pill keeps its natural height when its container stretches it,
// centred vertically, and sits at the start of a wider rectangle (the
// right in a right-to-left layout). To put a badge on the corner of
// another widget (an avatar, an icon), lay them in a Stack and give the
// badge a Margin.
//
// Assistive technologies read it as static text with what it shows
// ("3", "99+", or the text); set Base.Label for a fuller name such as
// "3 unread messages". A Dot badge has no text of its own, so give it a
// Label.
//
// The zero Badge is usable: an empty neutral text badge, which shows
// nothing until SetText gives it a text.
type Badge struct {
	Base
	// Kind picks the colours; the zero value is BadgeNeutral.
	Kind BadgeKind
	// Max is the largest count shown in full; a larger count reads Max
	// followed by "+". 0 or less means DefaultBadgeMax. Text badges
	// ignore it.
	Max int
	// Dot draws a small dot instead of the text or count. A count badge
	// whose count is 0 or less shows no dot either.
	Dot bool

	text    string
	count   int
	isCount bool
	lay     *text.Layout
	layText string
}

// NewBadge returns a neutral badge showing s.
func NewBadge(s string) *Badge { return &Badge{text: s} }

// NewCountBadge returns an accent-coloured badge showing the count n
// (nothing while n is 0 or less).
func NewCountBadge(n int) *Badge {
	return &Badge{Kind: BadgeAccent, count: n, isCount: true}
}

// Text returns what the badge shows: its text, or its count as text
// ("7", "99+"; "" for a count of 0 or less). A Dot badge returns the
// same, though it draws only the dot.
func (b *Badge) Text() string {
	if !b.isCount {
		return b.text
	}
	if b.count <= 0 {
		return ""
	}
	m := b.Max
	if m <= 0 {
		m = DefaultBadgeMax
	}
	if b.count > m {
		return strconv.Itoa(m) + "+"
	}
	return strconv.Itoa(b.count)
}

// SetText makes b a text badge showing s.
func (b *Badge) SetText(s string) {
	if b.isCount || s != b.text {
		b.text, b.isCount = s, false
		b.changed()
	}
}

// Count returns the count of a count badge, or 0 for a text badge.
func (b *Badge) Count() int {
	if !b.isCount {
		return 0
	}
	return b.count
}

// SetCount makes b a count badge showing n (nothing while n is 0 or
// less). Its Kind is left as it is.
func (b *Badge) SetCount(n int) {
	if !b.isCount || n != b.count {
		b.count, b.isCount = n, true
		b.changed()
	}
}

func (b *Badge) changed() {
	b.Relayout()
	b.Invalidate()
	b.accessChanged()
}

// shows reports whether the badge draws anything.
func (b *Badge) shows() bool {
	if b.isCount && b.count <= 0 {
		return false
	}
	return b.Dot || b.Text() != ""
}

func (b *Badge) layout() *text.Layout {
	s := b.Text()
	if b.lay == nil || b.layText != s {
		t := b.Theme()
		b.lay = t.Face(Bold, t.TypeSize(TypeSmall)).Layout(s, text.Options{})
		b.layText = s
	}
	return b.lay
}

// ThemeChanged drops the cached text layout.
func (b *Badge) ThemeChanged() { b.lay = nil }

// pill is the badge's natural size.
func (b *Badge) pill() Size {
	if !b.shows() {
		return Size{}
	}
	if b.Dot {
		return Size{8, 8}
	}
	l := b.layout()
	h := l.Height + 4
	return Size{max(h, l.Width+h*0.7), h}
}

// Measure returns the pill's size: as tall as the theme's small text
// plus a little, at least as wide as tall. A badge that shows nothing
// measures 0 by 0.
func (b *Badge) Measure(c Constraints) Size {
	if b.Theme() == nil {
		return c.Clamp(Size{})
	}
	return c.Clamp(b.pill())
}

// pillRect is where the pill is drawn: its natural size, centred
// vertically, at the start edge.
func (b *Badge) pillRect() gfx.Rect {
	s := b.pill()
	w, h := min(s.W, b.rect.W), min(s.H, b.rect.H)
	r := gfx.Rect{Y: (b.rect.H - h) / 2, W: w, H: h}
	if b.rtl() {
		r = mirrorX(r, b.rect.W)
	}
	return r
}

// dotColor returns the colour of a dot badge of kind k. It carries no
// text, so it is the theme's own colour, brighter than the pill.
func dotColor(t *Theme, k BadgeKind) gfx.Color {
	switch k {
	case BadgeAccent:
		return t.Accent
	case BadgeDanger:
		return t.Danger
	case BadgeWarning:
		return t.Warning
	case BadgeSuccess:
		return t.Success
	}
	return Mix(t.Text, t.Window, 0.86)
}

// badgeColors returns the face and text colours of a badge of kind k.
func badgeColors(t *Theme, k BadgeKind) (face, fg gfx.Color) {
	switch k {
	case BadgeAccent:
		return accentLabel(t)
	case BadgeDanger:
		return statusLabel(t.Danger)
	case BadgeWarning:
		return statusLabel(t.Warning)
	case BadgeSuccess:
		return statusLabel(t.Success)
	}
	return Mix(t.Text, t.Window, 0.86), t.Text
}

// Paint draws the pill and its text, or the dot.
func (b *Badge) Paint(p *Painter) {
	if !b.shows() {
		return
	}
	t := p.Theme
	face, fg := badgeColors(t, b.Kind)
	if b.Dot {
		face = dotColor(t, b.Kind)
	}
	if b.Disabled() {
		face = Mix(face, t.Window, 0.55)
		fg = Mix(fg, face, 0.4)
	}
	r := b.pillRect()
	p.FillRound(r, r.H/2, face)
	if b.Dot {
		return
	}
	l := b.layout()
	p.DrawLayout(l, r.X+(r.W-l.Width)/2, r.Y+(r.H-l.Height)/2, fg)
}

// Access describes the badge as static text (Accessible).
func (b *Badge) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleLabel
	c.Node.Name = b.Text()
}

// Chip is a compact element for a tag, an attachment, a contact or a
// filter: a short text in a pill, with an optional icon at the start and
// an optional remove button (a cross) at the end. Set the fields for
// what the chip does, before it is shown or followed by Relayout:
//
//   - OnClick makes it a button (open the attachment).
//   - Selectable makes it a toggle, a filter chip; OnSelect tells of
//     changes, and a selected chip is filled with the accent colour.
//   - OnRemove shows the remove button (a tag in a tag field).
//
// A row of chips goes in a Row (or a wrapping container). The chip never
// removes itself: OnRemove asks, and the application removes the chip
// (Base.Remove on its parent) and what it stands for.
//
// Keyboard: Space or Enter (on the key's release) clicks or toggles the
// focused chip; Delete or Backspace runs OnRemove. NewChip makes the
// chip focusable; call SetFocusable(false) on a chip that only shows a
// text, so it is not a Tab stop. A disabled chip does nothing.
//
// In a right-to-left layout (Base.Direction) the chip is the mirror
// image: the icon at the right, the remove button at the left. Icons are
// drawn as given, not flipped.
//
// Assistive technologies see a button (OnClick), a toggle button
// (Selectable) or static text, named by the text, with the remove button
// as a child button named by RemoveLabel.
//
// Like a Button, the pill keeps its natural height, centred, when its
// container stretches it.
//
// Make one with NewChip; a Chip literal is not focusable.
type Chip struct {
	Base
	// Icon, if set, is drawn before the text in the text colour.
	Icon Icon
	// OnClick, if set, runs when the chip is clicked, or Space or Enter
	// is released while it has the focus. A Selectable chip toggles
	// (and calls OnSelect) first.
	OnClick func()
	// Selectable makes a click, Space or Enter select or deselect the
	// chip; see OnSelect.
	Selectable bool
	// OnSelect is called with the new state after the user selects or
	// deselects a Selectable chip. SetSelected does not call it.
	OnSelect func(selected bool)
	// OnRemove, if set, shows the remove button at the end of the chip.
	// It runs when the button is clicked, or Delete or Backspace is
	// pressed while the chip has the focus. When it removes a focused
	// chip, move the focus to a neighbour chip first (the next, or the
	// previous for the last), so a keyboard user can go on removing;
	// otherwise nothing has the focus once the chip is gone.
	OnRemove func()
	// RemoveLabel names the remove button for assistive technologies;
	// "" means "Remove".
	RemoveLabel string

	text        string
	selected    bool
	lay         *text.Layout
	keyDown     bool
	hoverRemove bool
	pressRemove bool
	bound       bindSlot[bool] // BindSelected
}

// NewChip returns a focusable chip showing s.
func NewChip(s string) *Chip {
	c := &Chip{text: s}
	c.SetFocusable(true)
	return c
}

// Text returns the chip's text.
func (c *Chip) Text() string { return c.text }

// SetText changes the chip's text.
func (c *Chip) SetText(s string) {
	if s != c.text {
		c.text, c.lay = s, nil
		c.Relayout()
		c.Invalidate()
		c.accessChanged()
	}
}

// Selected reports whether a Selectable chip is selected.
func (c *Chip) Selected() bool { return c.selected }

// BindSelected keeps a Selectable chip's state and v in step until
// unbind: the chip shows v's state now and whenever it changes (as
// SetSelected), and the user's toggles set v before OnSelect is called.
// Binding again (or BindSelected(nil)) ends the previous binding. See
// Bind.
//
// Experimental: see Value.
func (c *Chip) BindSelected(v *Value[bool]) (unbind func()) {
	return c.bound.bind(v, c.SetSelected)
}

// SetSelected selects or deselects the chip without calling OnSelect.
func (c *Chip) SetSelected(on bool) {
	if on != c.selected {
		c.selected = on
		c.Invalidate()
		c.accessChanged()
	}
}

func (c *Chip) layout() *text.Layout {
	if c.lay == nil {
		c.lay = c.Theme().Body().Layout(c.text, text.Options{})
	}
	return c.lay
}

// ThemeChanged drops the cached text layout.
func (c *Chip) ThemeChanged() { c.lay = nil }

// Chip metrics, in logical pixels.
const (
	chipIcon   = 16 // icon square
	chipGap    = 6  // between the icon, the text and the remove button
	chipRemove = 18 // remove button circle
)

// chipH is the pill's height.
func (c *Chip) chipH() float64 { return max(c.Theme().ControlHeight-6, c.layout().Height+4) }

// pad is the room between the pill's ends and its content.
func (c *Chip) pad() float64 { return max(4, c.chipH()/2-2) }

// natural is the chip's natural width.
func (c *Chip) natural() float64 {
	h := c.chipH()
	w := 2*c.pad() + c.layout().Width
	if c.Icon != nil {
		w += chipIcon + chipGap
	}
	if c.OnRemove != nil {
		// The cross sits closer to the end than the text does.
		w += chipGap + chipRemove - (c.pad() - (h-chipRemove)/2)
	}
	return max(w, h)
}

// Measure returns the pill's natural size.
func (c *Chip) Measure(cs Constraints) Size {
	return cs.Clamp(Size{c.natural(), c.chipH()})
}

// Overflows is true: the focus ring is drawn outside.
func (c *Chip) Overflows() bool { return true }

// ltrPill is the pill laid out left to right: its natural height,
// centred, as wide as the chip.
func (c *Chip) ltrPill() gfx.Rect {
	h := min(c.chipH(), c.rect.H)
	return gfx.Rect{Y: (c.rect.H - h) / 2, W: c.rect.W, H: h}
}

func (c *Chip) mirror(r gfx.Rect) gfx.Rect {
	if c.rtl() {
		return mirrorX(r, c.rect.W)
	}
	return r
}

// removeRect is the remove button's circle, or empty without OnRemove.
func (c *Chip) removeRect() gfx.Rect { return c.mirror(c.ltrRemoveRect()) }

// ltrRemoveRect is removeRect in a left-to-right chip.
func (c *Chip) ltrRemoveRect() gfx.Rect {
	if c.OnRemove == nil {
		return gfx.Rect{}
	}
	pr := c.ltrPill()
	inset := (pr.H - chipRemove) / 2
	return gfx.Rect{X: pr.X + pr.W - inset - chipRemove, Y: pr.Y + inset, W: chipRemove, H: chipRemove}
}

func (c *Chip) onRemove(p gfx.Point) bool {
	return c.OnRemove != nil && contains(c.removeRect().Inset(-2), p)
}

// Paint draws the pill, icon, text, remove button and focus ring.
func (c *Chip) Paint(p *Painter) {
	t := p.Theme
	lr := c.ltrPill()
	pr := c.mirror(lr)
	rad := pr.H / 2
	down := (c.pressed && c.hovered && !c.pressRemove) || c.keyDown
	active := c.OnClick != nil || c.Selectable
	face, fg, border := t.Control, t.Text, t.Border
	switch {
	case c.selected:
		face, fg = accentLabel(t)
		border = gfx.Color{}
		if down {
			face = Mix(face, gfx.RGB(0, 0, 0), 0.18)
		} else if c.hovered && !c.hoverRemove {
			face = Mix(face, gfx.RGB(255, 255, 255), 0.1)
		}
	case active && down:
		face = t.ControlPress
	case active && c.hovered && !c.hoverRemove:
		face = t.ControlHover
	}
	if c.Disabled() {
		face = Mix(face, t.Window, 0.55)
		fg = t.TextDisabled
		if c.selected {
			fg = Mix(t.AccentText, face, 0.3)
		}
	}
	p.FillRound(pr, rad, face)
	if border.A > 0 {
		p.StrokeRound(pr, rad, t.BorderWidth, border)
	}
	x := lr.X + c.pad()
	if c.Icon != nil {
		c.Icon(p, c.mirror(gfx.Rect{X: x, Y: pr.Y + (pr.H-chipIcon)/2, W: chipIcon, H: chipIcon}), fg)
		x += chipIcon + chipGap
	}
	l := c.layout()
	end := lr.X + lr.W - c.pad()
	if c.OnRemove != nil {
		end = c.ltrRemoveRect().X - chipGap
	}
	if avail := end - x; l.Width > avail {
		l = t.Body().Layout(c.text, text.Options{MaxWidth: max(1, avail), Truncate: true})
	}
	p.DrawLayout(l, c.mirror(gfx.Rect{X: x, W: l.Width}).X, pr.Y+(pr.H-l.Height)/2, fg)
	if c.OnRemove != nil {
		rr := c.removeRect()
		if c.hoverRemove && !c.Disabled() {
			hov := t.Hover
			if c.pressRemove {
				hov = Mix(hov, fg, 0.2)
			}
			if c.selected {
				hov = Mix(face, gfx.RGB(255, 255, 255), 0.25)
			}
			p.FillRound(rr, rr.W/2, hov)
		}
		closeIcon(p, rr.Inset(4), fg)
	}
	if c.focused && c.Root().WindowFocused() {
		p.FocusRing(pr, rad)
	}
}

// PaintsHover reports that the chip paints its hover state.
func (c *Chip) PaintsHover() bool { return true }

// HitTest takes presses on the pill only, not on the rest of a
// stretched chip's rectangle.
func (c *Chip) HitTest(p gfx.Point) bool { return contains(c.ltrPill(), p) }

// Event handles clicks on the chip and its remove button, Space and
// Enter, Delete and Backspace.
func (c *Chip) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter, PointerLeave:
			on := e.Kind != PointerLeave && c.onRemove(e.Pos)
			if on != c.hoverRemove {
				c.hoverRemove = on
				c.Invalidate()
			}
			if c.pressed {
				c.Invalidate()
			}
		case PointerDown:
			if e.Button == window.ButtonLeft {
				c.pressRemove = c.onRemove(e.Pos)
				c.Invalidate()
				return true
			}
		case PointerCancel:
			c.pressRemove = false
		case PointerUp:
			if e.Button != window.ButtonLeft {
				return false
			}
			wasRemove := c.pressRemove
			c.pressRemove = false
			c.Invalidate()
			switch {
			case wasRemove && c.onRemove(e.Pos):
				c.remove()
			case !wasRemove && contains(c.ltrPill(), e.Pos) && !c.onRemove(e.Pos):
				c.activate()
			}
			return true
		}
	case *KeyEvent:
		switch e.Key {
		case window.KeySpace, window.KeyEnter, window.KeyKPEnter:
			if c.OnClick == nil && !c.Selectable {
				return false
			}
			if e.Pressed && !e.Repeat {
				c.keyDown = true
				c.Invalidate()
			} else if !e.Pressed && c.keyDown {
				c.keyDown = false
				c.Invalidate()
				if !c.keyLost() {
					c.activate()
				}
			}
			return true
		case window.KeyDelete, window.KeyBackspace:
			if c.OnRemove == nil || commandMods(e) {
				return false
			}
			if e.Pressed {
				c.remove()
			}
			return true
		}
	case *FocusEvent:
		if !e.Focused {
			c.keyDown = false
		}
	}
	return false
}

// activate toggles a Selectable chip and runs OnClick.
func (c *Chip) activate() {
	if c.Disabled() {
		return
	}
	if c.Selectable {
		c.SetSelected(!c.selected)
		c.bound.report(c.selected, c.Selected, func(on bool) {
			if c.OnSelect != nil {
				c.OnSelect(on)
			}
		})
	}
	if c.OnClick != nil {
		c.OnClick()
	}
}

func (c *Chip) remove() {
	if c.OnRemove != nil && !c.Disabled() {
		c.OnRemove()
	}
}

// Access describes the chip as a button, a toggle button or static
// text, with its remove button as a child (Accessible).
func (c *Chip) Access(ac *AccessContext) {
	n := ac.Node
	switch {
	case c.Selectable:
		n.Role = a11y.RoleToggleButton
		n.States |= a11y.Checkable
		if c.selected {
			n.States |= a11y.Checked | a11y.Pressed
		}
		n.Actions = []a11y.Action{a11y.Click}
	case c.OnClick != nil:
		n.Role = a11y.RoleButton
		n.Actions = []a11y.Action{a11y.Click}
	default:
		n.Role = a11y.RoleLabel
	}
	n.Name = c.text
	if c.OnRemove != nil {
		v := ac.Virtual(0, c.removeRect())
		v.Role = a11y.RoleButton
		v.Name = c.RemoveLabel
		if v.Name == "" {
			v.Name = stringsOf(c).Remove
		}
		v.Actions = []a11y.Action{a11y.Click}
	}
}

// AccessRequest clicks the chip (key -1) or its remove button (key 0)
// for an assistive technology (AccessActor).
func (c *Chip) AccessRequest(key int, r a11y.Request) bool {
	if r.Kind != a11y.DoAction || r.Action != a11y.Click || c.Disabled() {
		return false
	}
	switch {
	case key == -1 && (c.OnClick != nil || c.Selectable):
		c.activate()
		return true
	case key == 0 && c.OnRemove != nil:
		c.remove()
		return true
	}
	return false
}
