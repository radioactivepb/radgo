package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radlib/text/fuzzy"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// comboButton is the width of a ComboBox's arrow button.
const comboButton = 26.0

// ComboBox is a text field with a list of items to choose from: typing
// filters the list (fuzzy matching by radlib's text/fuzzy, best match
// first, as CommandPalette does), and any text is accepted, chosen
// from the list or not. Use a Dropdown when only the listed choices
// are allowed. Make one with NewComboBox; the zero ComboBox is not
// usable.
//
// The list is the TextField's suggestion list (TextField.Suggest), with
// its keys: Down, Alt+Down or a click on the arrow button opens it with
// every item, Up and Down move the highlight, Enter or a click picks
// an item and Escape closes it. Configure the field (Placeholder,
// Validate, SetMaxLength) through Field. In a right-to-left layout
// (Base.Direction) the arrow is at the left.
//
// To screen readers it is a combo box, named by its Label or form
// label, expanded while the list shows, whose highlighted item is its
// active descendant.
//
// New in 0.3.
type ComboBox struct {
	Base
	// OnChange, if set, is called when the user changes the text:
	// typing, or picking an item. SetText does not call it.
	OnChange func(text string)

	field   *TextField
	items   []string
	m       *fuzzy.Matcher
	setting bool // SetText is changing the field
	hot     bool // the pointer is over the arrow
	bound   bindSlot[string]
}

// NewComboBox returns a combo box offering items, with no text.
func NewComboBox(items []string, onChange func(text string)) *ComboBox {
	c := &ComboBox{OnChange: onChange, items: slices.Clone(items)}
	c.field = NewTextField("")
	c.field.combo = c
	c.field.rightPad = comboButton
	c.field.Suggest = c.suggest
	c.field.changeHook = func(s string) {
		if c.setting {
			return
		}
		c.bound.report(s, c.Text, func(s string) {
			if c.OnChange != nil {
				c.OnChange(s)
			}
		})
	}
	c.Add(c.field)
	return c
}

// Field returns the text field inside, for its placeholder, validation
// or length limit. Leave its Suggest and OnChange alone: use the combo
// box's OnChange. Set the text with ComboBox.SetText, not
// Field().SetText, which calls OnChange as a user edit would.
func (c *ComboBox) Field() *TextField { return c.field }

// Items returns a copy of the items offered.
func (c *ComboBox) Items() []string { return slices.Clone(c.items) }

// SetItems replaces the items offered; a list that shows is filtered
// again.
func (c *ComboBox) SetItems(items []string) {
	c.items = slices.Clone(items)
	if c.field.suggestOpen() {
		c.field.querySuggest()
	}
}

// Text returns the text.
func (c *ComboBox) Text() string { return c.field.Text() }

// SetText sets the text without calling OnChange.
func (c *ComboBox) SetText(s string) {
	c.setting = true
	defer func() { c.setting = false }()
	c.field.SetText(s)
}

// BindText keeps the text and v in step until unbind: the combo box
// shows v's text now and whenever it changes, and the user's edits
// set v before OnChange is called. Binding again (or BindText(nil))
// ends the previous binding. See Bind.
//
// Experimental: see Value.
func (c *ComboBox) BindText(v *Value[string]) (unbind func()) {
	return c.bound.bind(v, func(s string) {
		if s != c.field.Text() {
			c.SetText(s)
		}
	})
}

// Open shows the list with every item, the one equal to the text
// highlighted, and puts the keyboard focus in the field. It does
// nothing while the combo box is disabled or not in a window.
func (c *ComboBox) Open() {
	if c.Disabled() || c.root == nil {
		return
	}
	if !c.field.Focused() {
		c.root.pressFocus(c.field) // a press on the arrow must not scroll
	}
	sel := slices.Index(c.items, c.field.Text())
	c.field.showSuggest(c.all(), sel)
}

// IsOpen reports whether the list shows.
func (c *ComboBox) IsOpen() bool { return c.field.suggestOpen() }

// all returns every item as a suggestion.
func (c *ComboBox) all() []Suggestion {
	out := make([]Suggestion, 0, min(len(c.items), maxSuggestions))
	for _, it := range c.items {
		if len(out) == maxSuggestions {
			break
		}
		out = append(out, Suggestion{Text: it})
	}
	return out
}

// suggest is the field's Suggest: the items that match the text, best
// first, or every item for no text.
func (c *ComboBox) suggest(text string, _ int) []Suggestion {
	pat, err := fuzzy.Compile(text, nil)
	if err != nil || pat.Empty() {
		return c.all()
	}
	if c.m == nil {
		c.m = pat.NewMatcher()
	} else {
		c.m.Reset(pat)
	}
	ranked, err := c.m.RankFunc(len(c.items), func(i int) string { return c.items[i] }, nil)
	if err != nil {
		return nil
	}
	out := make([]Suggestion, 0, min(len(ranked), maxSuggestions))
	for _, h := range ranked {
		if len(out) == maxSuggestions {
			break
		}
		out = append(out, Suggestion{Text: c.items[h.Index]})
	}
	// The text is already all there is to it: an exact, only match
	// would offer nothing new.
	if len(out) == 1 && out[0].Text == text {
		return nil
	}
	return out
}

// keepsFocus keeps a click on the arrow from taking the focus from the
// field, which would close the list it is about to toggle.
func (c *ComboBox) keepsFocus() bool { return c.field.Focused() }

// Access lets the field's node, a combo box, carry the ComboBox's
// Label, form label and Tooltip (see TextField.Access).
func (c *ComboBox) Access(ac *AccessContext) {
	ac.labelsChild = true
	c.field.accDirty = true
}

// Measure returns the size the ComboBox wants within c (Widget).
func (c *ComboBox) Measure(cs Constraints) Size {
	f := MeasureChild(c.field, cs.Loosen())
	return cs.Clamp(Size{max(f.W, 160), f.H})
}

// Arrange places the field over the whole ComboBox (Widget).
func (c *ComboBox) Arrange() { c.field.SetRect(c.Bounds()) }

// arrow returns the arrow button's rectangle, at the end of the box.
func (c *ComboBox) arrow() gfx.Rect {
	h := c.field.boxH()
	r := gfx.Rect{X: c.rect.W - comboButton, W: comboButton, H: h}
	if c.rtl() {
		r.X = 0
	}
	return r
}

// Intercepts takes pointer events over the arrow from the field.
func (c *ComboBox) Intercepts(p gfx.Point) bool { return contains(c.arrow(), p) }

// PaintOver draws the arrow button over the field (OverPainter).
func (c *ComboBox) PaintOver(p *Painter) {
	t := p.Theme
	r := c.arrow()
	if c.hot && !c.Disabled() {
		p.FillRound(r.Inset(3), 3, t.ControlHover)
	}
	col := t.TextMuted
	if c.Disabled() {
		col = t.TextDisabled
	}
	dir := 1 // down
	if c.IsOpen() {
		dir = 3
	}
	p.Chevron(r.X+r.W/2, r.Y+r.H/2, 8, dir, 1.5, col)
}

// Event opens or closes the list on a click on the arrow (Widget).
func (c *ComboBox) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok {
		return false
	}
	switch pe.Kind {
	case PointerMove, PointerEnter, PointerLeave:
		if hot := pe.Kind != PointerLeave && contains(c.arrow(), pe.Pos); hot != c.hot {
			c.hot = hot
			c.Invalidate()
		}
	case PointerDown:
		if pe.Button != window.ButtonLeft || !contains(c.arrow(), pe.Pos) {
			return false
		}
		if c.IsOpen() {
			c.field.closeSuggest()
		} else {
			c.Open()
		}
		c.Invalidate()
		return true
	case PointerUp:
		return contains(c.arrow(), pe.Pos)
	}
	return false
}
