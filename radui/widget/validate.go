package widget

import (
	"errors"
	"slices"
	"strings"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
)

// FieldWarning is an error that shows as a warning: returned by a
// Validate func, or passed to SetError, its text appears under the field
// in the theme's Warning colour and the field stays valid (Valid reports
// true, Check returns nil and ValidateAll lets it pass). Use it for a
// value that is allowed but probably a mistake, such as a short
// password or a dimension far outside the usual range. An error that
// wraps a FieldWarning (fmt.Errorf with %w) counts as one.
type FieldWarning string

// Error returns the warning's text.
func (w FieldWarning) Error() string { return string(w) }

// Checker is a widget that checks its own value. TextField, SpinBox and
// Dropdown (and so DropdownOf) are Checkers; a widget of the app's can
// be one too. ValidateAll calls Check on each Checker in a tree.
type Checker interface {
	Widget
	// Check validates the widget's value, shows the result and returns
	// the error that makes the value invalid, or nil when it is valid
	// (a FieldWarning is valid).
	Check() error
}

// ValidateAll checks every Checker in the tree under w, w included, in
// tree order (the order Tab moves the focus in), so each shows its
// message. It gives the keyboard focus to the first one whose value is
// invalid (its first focusable widget, scrolled into view) and returns
// that one's error, or nil when every value is valid. Hidden and
// disabled widgets, and everything inside them, are skipped, as a form
// would not submit them; so are the children of a Checker (the field of
// a SpinBox). A nil w is valid.
//
// Call it on the UI goroutine, typically from a dialog's confirm button,
// which keeps the dialog open while a value is invalid:
//
//	d.AddButton("Create", widget.ButtonPrimary, func() bool {
//		return widget.ValidateAll(d) == nil && create()
//	})
func ValidateAll(w Widget) error {
	if w == nil {
		return nil
	}
	if b := w.WidgetBase(); b.hidden || b.Disabled() {
		return nil
	}
	var first error
	var bad Widget
	var walk func(Widget)
	walk = func(w Widget) {
		b := w.WidgetBase()
		if b.hidden || b.disabled {
			return
		}
		if c, ok := w.(Checker); ok {
			if err := c.Check(); err != nil && first == nil {
				first, bad = err, w
			}
			return
		}
		// A copy: a Validate func that changes the tree cannot make
		// the walk skip or repeat a child.
		for _, ch := range slices.Clone(b.children) {
			walk(ch)
		}
	}
	walk(w)
	if bad != nil {
		if r := bad.WidgetBase().Root(); r != nil {
			if f := firstFocusable(bad); f != nil {
				r.SetFocus(f)
			}
		}
	}
	return first
}

// firstFocusable returns w, or the first widget inside it in tree
// order, that can take the focus, or nil.
func firstFocusable(w Widget) Widget {
	b := w.WidgetBase()
	if b.hidden {
		return nil
	}
	if b.Focusable() {
		return w
	}
	for _, ch := range b.children {
		if f := firstFocusable(ch); f != nil {
			return f
		}
	}
	return nil
}

// fieldMsgGap is the space between a field's box and its message, in
// logical pixels.
const fieldMsgGap = 3

// fieldMsg is the validation message a field shows under its box.
type fieldMsg struct {
	err  error
	text string // err's text on one line; "" shows no line
	warn bool   // err is a FieldWarning
	seen string // a TextField's text when it took the focus
	// held keeps the room at heldH until the buttons are up (blurCheck).
	held  bool
	heldH float64
}

// valid reports whether the field is free of an error (a warning is
// valid).
func (m *fieldMsg) valid() bool { return m.err == nil || m.warn }

// invalidErr returns the error that makes the field invalid, or nil.
func (m *fieldMsg) invalidErr() error {
	if m.valid() {
		return nil
	}
	return m.err
}

// set shows err (nil clears) and reports whether what is shown changed:
// the caller then lays out, repaints and updates the accessibility tree.
func (m *fieldMsg) set(err error) bool {
	txt, warn := "", false
	if err != nil {
		txt = strings.TrimSpace(oneLine(err.Error()))
		if !utf8.ValidString(txt) {
			txt = strings.ToValidUTF8(txt, "\uFFFD")
		}
		var w FieldWarning
		warn = errors.As(err, &w)
	}
	same := (err == nil) == (m.err == nil) && txt == m.text && warn == m.warn
	m.err, m.text, m.warn = err, txt, warn
	return !same
}

// face is the message's face: the type scale's small text.
func (m *fieldMsg) face(t *Theme) *text.Face { return t.Font(TypeSmall) }

// height returns the room the message takes under the box, in logical
// pixels: 0 without a message (or a theme), or what it was before while
// a press is held.
func (m *fieldMsg) height(t *Theme) float64 {
	if m.held {
		return m.heldH
	}
	if m.text == "" || t == nil {
		return 0
	}
	return fieldMsgGap + m.face(t).Metrics().LineHeight()
}

// box returns the height of the box of a field h tall: h less the
// message's room. When that would leave the box shorter than a line of
// body text (a parent gave the field less height than it asked for),
// the message is not shown and the box takes all of h.
func (m *fieldMsg) box(t *Theme, h float64) float64 {
	mh := m.height(t)
	if mh == 0 || h-mh < t.Body().Metrics().LineHeight() {
		return h
	}
	return h - mh
}

// color returns the colour of the message, and of the box's border and
// focus ring: the theme's Danger for an error, its Warning for a
// warning. ok is false without a message.
func (m *fieldMsg) color(t *Theme) (c gfx.Color, ok bool) {
	switch {
	case m.err == nil:
		return gfx.Color{}, false
	case m.warn:
		return t.Warning, true
	}
	return t.Danger, true
}

// paint draws the message under a box boxH tall in b, starting pad in
// from b's start edge (the right, right to left) and cut short with an
// ellipsis where it is wider than b.
func (m *fieldMsg) paint(p *Painter, b *Base, boxH, pad float64) {
	t := p.Theme
	c, ok := m.color(t)
	if !ok || m.text == "" || boxH >= b.rect.H {
		return
	}
	if m.warn {
		// Warning is a fill colour; text in it is darkened (light
		// themes) or lightened (dark) towards Text to read at a small
		// size.
		c = Mix(c, t.Text, 0.3)
	}
	if b.Disabled() {
		c = t.TextDisabled
	}
	w := max(1, b.rect.W-2*pad)
	l := m.face(t).Layout(m.text, text.Options{MaxWidth: w, Truncate: true, Align: b.visualAlign(text.AlignStart)})
	p.DrawLayout(l, pad, boxH+fieldMsgGap, c)
}

// access adds the message to n's description, ahead of what is there,
// so a screen reader reads it with the field.
func (m *fieldMsg) access(n *a11y.Node) {
	switch {
	case m.text == "" || n.Description == m.text:
	case n.Description == "":
		n.Description = m.text
	default:
		n.Description = joinTexts(m.text, n.Description)
	}
}

// joinTexts puts two texts a screen reader reads one after the other, a
// being a sentence.
func joinTexts(a, b string) string {
	sep := ". "
	if r, _ := utf8.DecodeLastRuneInString(a); strings.ContainsRune(".!?:;\u3002\uFF01\uFF1F", r) {
		sep = " "
	}
	return a + sep + b
}

// fieldMessager is a widget whose accessible node carries a field
// message (TextField, Dropdown, and DropdownOf by embedding).
type fieldMessager interface {
	fieldMessage() *fieldMsg
}

func (f *TextField) fieldMessage() *fieldMsg {
	if f.spin != nil {
		return &f.spin.vmsg
	}
	return &f.vmsg
}

func (d *Dropdown) fieldMessage() *fieldMsg { return &d.vmsg }

// boxHitter is a field that takes the pointer only on its box, not on
// the message line under it (hitWidget asks).
type boxHitter interface{ hitBox(p gfx.Point) bool }

func (f *TextField) hitBox(p gfx.Point) bool { return p.Y < f.boxH() }
func (d *Dropdown) hitBox(p gfx.Point) bool  { return p.Y < d.boxH() }

// heldMsg is a field whose message gets its room when the press that
// took the focus from it ends.
type heldMsg struct {
	w Widget
	m *fieldMsg
}

// blurCheck runs check, which validates the field w (showing m) as it
// loses the focus. With a button down, the field keeps its height until
// the release: growing at once would move what is under the pointer,
// such as the button being clicked, and the click would be lost.
func blurCheck(w Widget, m *fieldMsg, check func()) {
	if b := w.WidgetBase(); b.root != nil && b.root.buttons != 0 && !m.held {
		m.heldH, m.held = m.height(b.Theme()), true
		b.root.heldMsgs = append(b.root.heldMsgs, heldMsg{w, m})
	}
	check()
}

// releaseMessages gives the held messages their room once no button is
// down.
func (r *Root) releaseMessages() {
	if r.buttons != 0 {
		return
	}
	for _, h := range r.heldMsgs {
		h.m.held = false
		h.w.WidgetBase().Relayout()
	}
	r.heldMsgs = nil
}

// forgetMessage releases the message of w, which leaves the tree: r
// might not see the end of the press, or w be in another Root by then.
func (r *Root) forgetMessage(w Widget) {
	r.heldMsgs = slices.DeleteFunc(r.heldMsgs, func(h heldMsg) bool {
		if h.w == w {
			h.m.held = false
		}
		return h.w == w
	})
}

// measuredUnder is the room w kept for a message at its last Measure.
func measuredUnder(w Widget) float64 {
	var m *fieldMsg
	switch w := w.(type) {
	case *TextField:
		if w.spin == nil {
			m = &w.vmsg
		}
	case *SpinBox:
		m = &w.vmsg
	case *DateField: // the field inside shows it
		m = &w.field.vmsg
	case *ComboBox:
		m = &w.field.vmsg
	case fieldMessager:
		m = w.fieldMessage()
	}
	if m == nil {
		return 0
	}
	return m.height(w.WidgetBase().Theme())
}

// TextField

// SetError shows err's text under the field and marks the field: red
// (the theme's Danger) for an error, the Warning colour for a
// FieldWarning. nil clears it. The text is read by screen readers as
// part of the field's description. An error with empty text marks the
// field without a line of text under it. Showing or clearing a message
// changes the field's height (see Validate). For a SpinBox's field it
// sets the SpinBox's message.
func (f *TextField) SetError(err error) {
	if s := f.spin; s != nil {
		s.SetError(err)
		return
	}
	if f.vmsg.set(err) {
		f.Relayout()
		f.accessChanged()
	}
}

// Err returns the error or warning the field shows, or nil.
func (f *TextField) Err() error { return f.fieldMessage().err }

// Valid reports whether the field shows no error (a FieldWarning
// counts as valid). It reports what is shown and does not run Validate:
// Check does.
func (f *TextField) Valid() bool { return f.fieldMessage().valid() }

// Check runs Validate on the text, shows its result (SetError) and
// returns the error unless it is nil or a FieldWarning. Without
// Validate it changes nothing and returns the error SetError showed, if
// that makes the field invalid. In a SpinBox's field it is the
// SpinBox's Check.
func (f *TextField) Check() error {
	if s := f.spin; s != nil {
		return s.Check()
	}
	if f.Validate != nil {
		f.SetError(f.Validate(f.ed.text))
	}
	return f.vmsg.invalidErr()
}

// boxH returns the height of the field's box: its height less the room
// for a message under it.
func (f *TextField) boxH() float64 {
	if f.spin != nil {
		return f.rect.H // the spin box keeps the room
	}
	t := f.Theme()
	if t == nil {
		return f.rect.H
	}
	return f.vmsg.box(t, f.rect.H)
}

// revalidate runs Validate again after a change to the text while the
// field shows a message, so a value put right clears it.
func (f *TextField) revalidate() {
	if f.spin == nil && f.Validate != nil && f.vmsg.err != nil {
		f.SetError(f.Validate(f.ed.text))
	}
}

// SpinBox

// SetError shows err's text under the spin box and marks its box, as
// TextField.SetError does; nil clears it.
func (s *SpinBox) SetError(err error) {
	if s.vmsg.set(err) {
		s.Relayout()
		if s.field != nil {
			s.field.Invalidate()
			s.field.accessChanged() // the field's node is the spin button
		}
	}
}

// Err returns the error or warning the spin box shows, or nil.
func (s *SpinBox) Err() error { return s.vmsg.err }

// Valid reports whether the spin box shows no error (a FieldWarning
// counts as valid), without running Validate.
func (s *SpinBox) Valid() bool { return s.vmsg.valid() }

// Check runs Validate on the value, shows its result (SetError) and
// returns the error unless it is nil or a FieldWarning. Without
// Validate it changes nothing and returns the error SetError showed, if
// that makes the spin box invalid.
func (s *SpinBox) Check() error {
	if s.Validate != nil {
		s.SetError(s.Validate(s.value))
	}
	return s.vmsg.invalidErr()
}

// boxH returns the height of the spin box's box (its field).
func (s *SpinBox) boxH() float64 {
	t := s.Theme()
	if t == nil {
		return s.rect.H
	}
	return s.vmsg.box(t, s.rect.H)
}

// Dropdown

// SetError shows err's text under the dropdown and marks its border, as
// TextField.SetError does; nil clears it.
func (d *Dropdown) SetError(err error) {
	if d.vmsg.set(err) {
		d.Relayout()
		d.accessChanged()
	}
}

// Err returns the error or warning the dropdown shows, or nil.
func (d *Dropdown) Err() error { return d.vmsg.err }

// Valid reports whether the dropdown shows no error (a FieldWarning
// counts as valid), without running Validate.
func (d *Dropdown) Valid() bool { return d.vmsg.valid() }

// Check runs Validate on the chosen index, shows its result (SetError)
// and returns the error unless it is nil or a FieldWarning. Without
// Validate it changes nothing and returns the error SetError showed, if
// that makes the dropdown invalid.
func (d *Dropdown) Check() error {
	if d.Validate != nil {
		d.SetError(d.Validate(d.sel))
	}
	return d.vmsg.invalidErr()
}

// boxH returns the height of the dropdown's box.
func (d *Dropdown) boxH() float64 {
	t := d.Theme()
	if t == nil {
		return d.rect.H
	}
	return d.vmsg.box(t, d.rect.H)
}
