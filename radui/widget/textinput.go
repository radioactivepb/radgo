package widget

import (
	"math"
	"net/url"
	"runtime"
	"strings"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// TextField is a one-line text input with selection, clipboard, undo
// and redo, word movement (Ctrl or Option), and IME composition. Make
// one with NewTextField or NewPasswordField; the zero TextField is not
// usable.
//
// In a right-to-left layout (Base.Direction) the field's start is its
// right edge: text and placeholder align right and an empty field has
// its caret at the right. Text takes its direction from its first
// letter (a strong character, Unicode bidi rules P2 and P3); text with
// none, such as "-5", "12 34" or a phone number, stays left to right,
// as HTML's dir=auto does, so a SpinBox value keeps its sign at the
// left.
//
// Validation: Validate checks the text, and SetError shows an error or
// a FieldWarning of the app's (a name already taken, say); either way
// the message appears under the field's box, in one line cut short
// with an ellipsis, the box's border takes its colour, and the field
// grows by the message's height while it shows (when a mouse press
// takes the focus away, only once the button is up, so that the click
// lands where it was aimed). In a Form the labels
// stay centred on the boxes. ValidateAll checks every field of a form.
//
// Options: SetMaxLength limits the length, Filter the characters the
// user may enter, and SetReadOnly makes a field whose text can be
// selected and copied but not edited (keys, tokens, paths to copy).
// SetLeadingIcon draws an icon at the start, SetClearButton adds a
// button that empties the field, and SetRevealButton gives a password
// field a button that shows the password. The icons and buttons lie
// within the box, beside the text.
type TextField struct {
	Base
	ed          editor
	Placeholder string // shown, muted, while the field is empty

	// accDesc, if set, is the field's accessible description (CommandPalette
	// uses it to announce the selected result).
	accDesc string
	// keyList is the list whose highlight the field's arrow keys move (a
	// CommandPalette's results).
	keyList *List
	// OnChange, if set, is called after every change to the text: the
	// user's edits, and SetText and Replace too; OnSubmit, if set, when
	// Enter is pressed. If the field was composing with an input method when it
	// lost the focus or left the tree, the composed text is committed
	// into it and OnChange is called when the event being handled
	// returns, not inside the handler; outside an event it is immediate
	// (see Root.Handle).
	OnChange func(string)
	OnSubmit func(string)
	// OnKey, if set, sees every key event before the field does;
	// returning true marks it handled and the field ignores it. Use it
	// to let Up and Down move through a list while focus stays in a
	// search box, or to bind keys of your own. It runs on the UI
	// goroutine, like every widget callback.
	OnKey func(*KeyEvent) bool
	// Validate, if set, checks the text: nil accepts it, a FieldWarning
	// accepts it with a warning, and any other error shows its text
	// under the field and makes it invalid (see SetError). It runs when
	// the field loses the focus after its text changed, after every
	// change while the field shows a message (so a value put right
	// clears it at once, before OnChange), and on Check and ValidateAll.
	// It is ignored in a SpinBox's field: set SpinBox.Validate.
	Validate func(string) error
	// Filter, if set, decides which characters the user can enter: the
	// runes it rejects are dropped from what is typed, pasted, dropped
	// or committed by an input method, and the rest goes in. A key whose
	// text is rejected whole leaves the text and selection alone. SetText
	// and Replace are not filtered, nor is text a screen reader or
	// other assistive technology sets. Filter: unicode.IsDigit takes
	// digits only.
	Filter func(rune) bool
	// Suggest, if set, offers completions in a list under the field as
	// the user types: after each edit of the user's it is called with
	// the text and the caret's byte offset, and the list shows what it
	// returns (none closes it; at most 500 are kept). The list shows
	// as many rows as fit below or above the field. Down or Alt+Down
	// asks for and opens the list without an edit. While it shows, Up
	// and Down move the highlight, Enter or a click puts the
	// highlighted suggestion in (Suggestion.Insert over its Start..End,
	// as a user edit: one undo step, OnChange called) and Escape closes
	// it; the keyboard stays in the field. A Suggestion's range lets it
	// complete the word at the caret (a mention, a tag, a path) rather
	// than the whole text. The list is drawn inside the window. To
	// screen readers the field is then a combo box whose highlighted
	// suggestion is its active descendant. It is ignored in a password
	// field. New in 0.3.
	Suggest func(text string, caret int) []Suggestion
	// OnSuggestion, if set, is called when the user picks a suggestion
	// of Suggest's list, by a click, Enter or a screen reader, with the
	// Suggestion as Suggest returned it, after the list has closed and
	// before the field changes. It reports whether the field takes the
	// text: true puts it in as without OnSuggestion (OnChange follows),
	// false leaves the text and caret alone and calls no OnChange, such
	// as for a search field whose results jump to a place. A field that
	// leaves its text alone has no use for Suggestion.Insert, which can
	// then carry a key that tells apart results with the same Text.
	// Typing and SetText do not call it.
	OnSuggestion func(s Suggestion) (insert bool)
	scrollX      float64
	vmsg         fieldMsg // the validation message (SetError)
	// lateCommit is set while commitHeld delivers a composition that
	// ended with a focus move, or a paste comes that was waited for, so
	// onChange validates it (a SpinBox takes it) if the focus has left.
	lateCommit bool

	leftPad    float64              // room kept free at the start, the left or, right to left, the right (search icon)
	rightPad   float64              // room kept free at the end (spin box arrows)
	changeHook func(string)         // told of every edit after OnChange (search field)
	bound      bindSlot[string]     // BindText, told of every edit before OnChange
	keyHook    func(*KeyEvent) bool // sees keys after OnKey, before the field (spin box, search field)
	focusHook  func(focused bool)   // told of focus changes (spin box)
	spin       *SpinBox             // the spin box the field belongs to, if any
	combo      *ComboBox            // the combo box the field belongs to, if any
	date       *DateField           // the date field it belongs to: its calendar button

	lead      Icon        // drawn at the start (SetLeadingIcon)
	leadHook  func() Icon // the start icon instead of lead (search field's glass)
	clearBtn  bool        // SetClearButton
	revealBtn bool        // SetRevealButton
	btnHover  fieldButton // the button under the pointer
	btnDown   fieldButton // the button pressed, until released

	sug suggestState // the suggestion list (Suggest)
}

// fieldButton names a button inside a TextField's box.
type fieldButton int

const (
	noButton fieldButton = iota
	clearButton
	revealButton
	calendarButton
)

// NewTextField returns an empty field.
func NewTextField(placeholder string) *TextField {
	f := &TextField{}
	f.init(placeholder)
	return f
}

func (f *TextField) init(placeholder string) {
	f.Placeholder = placeholder
	f.ed.owner = &f.Base
	f.ed.filter = &f.Filter
	f.ContextMenu = f.EditMenu
	f.sug.sel = -1
	f.ed.onChange = func(s string) {
		if f.lateCommit && !f.focused && f.spin == nil && f.Validate != nil && s != f.vmsg.seen {
			// A composition or paste that came once the focus had moved on:
			// validate as leaving after the edit would have.
			blurCheck(f, &f.vmsg, func() { f.Check() })
		} else {
			f.revalidate()
		}
		f.bound.report(s, f.Text, func(s string) {
			if f.OnChange != nil {
				f.OnChange(s)
			}
			if f.changeHook != nil {
				f.changeHook(s)
			}
		})
		if f.spin != nil && f.lateCommit && !f.focused {
			// Likewise a spin box, which took the number before this.
			blurCheck(f.spin, &f.spin.vmsg, f.spin.commit)
		}
		f.suggestEdited()
	}
	f.ed.late = func(paste func()) {
		f.lateCommit = true
		defer func() { f.lateCommit = false }()
		paste()
		f.reveal()
	}
	f.SetFocusable(true)
}

// NewPasswordField returns a field that shows dots and never copies.
func NewPasswordField(placeholder string) *TextField {
	f := NewTextField(placeholder)
	f.ed.password = true
	return f
}

// Text returns the text.
func (f *TextField) Text() string { return f.ed.text }

// SetText replaces the text, puts the caret at its end and clears the
// undo history. Line breaks (LF, CR, U+0085, U+2028, U+2029) become
// spaces. OnChange is called.
func (f *TextField) SetText(s string) {
	q := f.sug.quiet
	f.sug.quiet = true
	f.ed.setText(s)
	f.sug.quiet = q
	f.closeSuggest()
	f.reveal()
}

// BindText keeps the field's text and v in step until unbind: the
// field shows v's value now and whenever it changes (with SetText, so
// line breaks become spaces; v keeps what was set; a value equal to the
// text leaves the caret and undo history alone), and every edit sets v
// before OnChange is called. OnChange is then called once with the
// field's text after v's subscribers ran, and not when they put the old
// text back. An OnChange that normalizes with SetText makes an edit,
// also when it runs for a change of v. Binding again (or BindText(nil))
// ends the previous binding. A SearchField or password field binds the
// same way. See Bind.
func (f *TextField) BindText(v *Value[string]) (unbind func()) {
	return f.bound.bind(v, func(s string) {
		if f.Text() != s {
			f.SetText(s)
		}
	})
}

// Replace replaces bytes [start, end) of the text with s as one undo
// step, keeping the caret and selection where they were. Line breaks in
// s (LF, CR, U+0085, U+2028, U+2029) become spaces. OnChange is called.
// Like SetText it works on a read-only field. A Replace that would make
// the text longer than SetMaxLength allows is refused whole: the text,
// selection and undo history stay as they were and OnChange is not
// called (Text shows whether it went in).
func (f *TextField) Replace(start, end int, s string) {
	q := f.sug.quiet
	f.sug.quiet = true
	f.ed.replaceKeep(start, end, oneLine(s))
	f.sug.quiet = q
	f.closeSuggest()
	f.reveal()
}

// SetReadOnly stops edits but allows selecting and copying. SetText and
// Replace still change the text. A read-only field shows no caret and
// no clear button, and screen readers are told it is read-only.
func (f *TextField) SetReadOnly(ro bool) { f.ed.readOnly = ro; f.reveal(); f.Invalidate() }

// ReadOnly reports whether the field is read-only (see SetReadOnly).
func (f *TextField) ReadOnly() bool { return f.ed.readOnly }

// SetMaxLength limits the text to n characters (code points); 0 is no
// limit. Typing past the limit does nothing, and a paste is cut at the
// last whole character (grapheme cluster) that fits, so an emoji
// sequence or a flag goes in whole or not at all. SetText is not
// limited. InsertText and Replace are never cut: one that would pass
// the limit is refused whole, leaving the text as it was (a Replace that
// does not lengthen a text already over the limit goes in).
func (f *TextField) SetMaxLength(n int) { f.ed.maxLen = n }

// MaxLength returns the limit set by SetMaxLength, 0 for none.
func (f *TextField) MaxLength() int { return f.ed.maxLen }

// SetLeadingIcon draws ic, muted, at the start of the field's box (the
// left, or the right in a right-to-left layout), with the text after
// it, as a search glass, an at sign or a lock. Nil removes it. A
// SearchField draws its own (SearchField.Icon) and ignores this.
func (f *TextField) SetLeadingIcon(ic Icon) { f.lead = ic; f.reveal(); f.Invalidate() }

// SetClearButton shows a button with a cross at the end of the field
// while it holds text and can be edited (enabled, not read-only).
// Clicking it empties the field as one undo step, so Undo brings the
// text back (OnChange is called), and focuses it. Assistive technology
// sees it as a child button named Strings.Clear that it can press. A
// SearchField always has one.
func (f *TextField) SetClearButton(on bool) { f.clearBtn = on; f.reveal(); f.Invalidate() }

// SetRevealButton gives a password field (NewPasswordField) an eye
// button at its end: clicking it shows the password as typed, and
// clicking again shows bullets again. The text still never copies or
// reaches screen readers. The keyboard reaches it as a checked Show
// password item in the context menu (see EditMenu), and assistive
// technology as a child toggle button named Strings.ShowPassword,
// checked while the password shows. Turning the button off hides the
// password again. It does nothing on other fields.
func (f *TextField) SetRevealButton(on bool) {
	f.revealBtn = on
	if !on {
		f.setRevealed(false)
	}
	f.reveal()
	f.Invalidate()
}

// Revealed reports whether a password field shows its text (see
// SetRevealButton).
func (f *TextField) Revealed() bool { return f.ed.revealed }

func (f *TextField) setRevealed(on bool) {
	if f.ed.revealed == on {
		return
	}
	f.ed.revealed = on
	f.ed.layOK = false
	f.reveal()
	f.Invalidate()
}

func (f *TextField) accKeyList() *List { return f.keyList }

// Selection returns the selected byte range.
func (f *TextField) Selection() (start, end int) { return f.ed.selection() }

// Select sets the selection (anchor, caret), as byte offsets.
func (f *TextField) Select(anchor, caret int) {
	f.ed.anchor, f.ed.caret, f.ed.after = f.ed.snap(anchor), f.ed.snap(caret), 0
	f.Invalidate()
	f.reveal()
}

// SetPreedit shows uncommitted IME text at the caret, with the IME's
// cursor at byte cursor of it. An empty string ends composition.
func (f *TextField) SetPreedit(s string, cursor int) {
	f.ed.preedit, f.ed.preeditCursor = s, cursor
	f.ed.layOK = false
	f.Invalidate()
	f.reveal()
}

func (f *TextField) editState() editState { return f.ed.state() }

// CaretRect returns the caret in window coordinates, for placing an IME
// candidate window. It is empty while the field is not in a Root.
func (f *TextField) CaretRect() gfx.Rect {
	if f.Theme() == nil {
		return gfx.Rect{}
	}
	r := f.ed.caretRect()
	w := f.WindowRect()
	x, y := f.textOrigin()
	return gfx.Rect{X: w.X + x + r.X, Y: w.Y + y + r.Y, W: r.W, H: r.H}
}

// ThemeChanged drops the cached text layout.
func (f *TextField) ThemeChanged() { f.ed.layOK = false }

// Measure returns the size the TextField wants within c (Widget).
func (f *TextField) Measure(c Constraints) Size {
	t := f.Theme()
	h := max(t.ControlHeight, f.ed.face().Metrics().LineHeight()+8)
	if f.spin == nil {
		h += f.vmsg.height(t)
	}
	return c.Clamp(Size{max(c.MinW, 200), h})
}

// Arrange keeps the caret in view at the field's new size (Widget).
func (f *TextField) Arrange() { f.Base.Arrange(); f.reveal() }

// Cursor returns the pointer shape over the TextField (Cursorer).
func (f *TextField) Cursor() window.Cursor {
	if f.btnHover != noButton && f.shown(f.btnHover) {
		return window.CursorDefault
	}
	return window.CursorText
}

// Overflows reports that the TextField draws outside its rectangle (Overflower).
func (f *TextField) Overflows() bool { return true }

func (f *TextField) inner() gfx.Rect {
	t := f.Theme()
	start, end := f.startPad(), f.endPad()
	left := start
	if f.rtl() {
		left = end
	}
	return gfx.Rect{X: t.Padding*0.8 + left, Y: 0, W: max(0, f.rect.W-1.6*t.Padding-start-end), H: f.boxH()}
}

// iconSize is the size of the icons in the box.
func (f *TextField) iconSize() float64 { return min(16, f.boxH()-8) }

// leadIcon returns the icon drawn at the start, or nil.
func (f *TextField) leadIcon() Icon {
	if f.leadHook != nil {
		return f.leadHook()
	}
	return f.lead
}

// startPad is the room kept free at the start: a spin box's or search
// field's, and the leading icon's.
func (f *TextField) startPad() float64 {
	p := f.leftPad
	if f.leadIcon() != nil {
		p += f.iconSize() + 4
	}
	return p
}

// endPad is the room kept free at the end: a spin box's arrows and the
// buttons shown.
func (f *TextField) endPad() float64 {
	p := f.rightPad
	if _, n := f.buttons(); n > 0 {
		p += float64(n-1)*f.boxH() + f.iconSize() + f.Theme().Padding*0.4
	}
	return p
}

// buttons returns the buttons shown, the first at the end edge, the
// next one inward.
func (f *TextField) buttons() (b [3]fieldButton, n int) {
	if f.date != nil && !f.ed.readOnly {
		b[n] = calendarButton
		n++
	}
	if f.revealBtn && f.ed.password {
		b[n] = revealButton
		n++
	}
	if f.clearBtn && f.ed.text != "" && !f.ed.readOnly && !f.Disabled() {
		b[n] = clearButton
		n++
	}
	return b, n
}

// buttonRect is the hit area of the k-th button from the end, a
// square as tall as the box, in local coordinates.
func (f *TextField) buttonRect(k int) gfx.Rect {
	h := f.boxH()
	r := gfx.Rect{X: f.rect.W - f.rightPad - float64(k+1)*h, Y: 0, W: h, H: h}
	if f.rtl() {
		r = mirrorX(r, f.rect.W)
	}
	return r
}

// buttonAt returns the button at p, in local coordinates.
func (f *TextField) buttonAt(p gfx.Point) fieldButton {
	b, n := f.buttons()
	for k := range n {
		if contains(f.buttonRect(k), p) {
			return b[k]
		}
	}
	return noButton
}

// clearRect is the clear button's hit area, in local coordinates, or
// empty when it is not shown.
func (f *TextField) clearRect() gfx.Rect {
	b, n := f.buttons()
	for k := range n {
		if b[k] == clearButton {
			return f.buttonRect(k)
		}
	}
	return gfx.Rect{}
}

// shown reports whether button b is shown.
func (f *TextField) shown(b fieldButton) bool {
	bs, n := f.buttons()
	for k := range n {
		if bs[k] == b {
			return true
		}
	}
	return false
}

// settleHover forgets the button under the pointer once it is no
// longer shown (the text emptied, the field made read-only), so it does
// not light up or keep the arrow cursor when it comes back. A press on
// a button no longer shown is dropped too, so its release cannot run it
// when it comes back (#319).
func (f *TextField) settleHover() {
	if f.btnDown != noButton && !f.shown(f.btnDown) {
		f.btnDown = noButton
	}
	if f.btnHover == noButton || f.shown(f.btnHover) {
		return
	}
	f.btnHover = noButton
	f.Invalidate()
	if r := f.Root(); r != nil {
		r.CursorChanged()
	}
}

// paintIcons draws the leading icon and the buttons.
func (f *TextField) paintIcons(p *Painter) {
	t := p.Theme
	is := f.iconSize()
	y := (f.boxH() - is) / 2
	if ic := f.leadIcon(); ic != nil {
		ir := gfx.Rect{X: t.Padding*0.6 + f.leftPad, Y: y, W: is, H: is}
		if f.rtl() {
			ir = mirrorX(ir, f.rect.W) // at the start; the icon itself is not flipped
		}
		ic(p, ir, t.TextMuted)
	}
	b, n := f.buttons()
	for k := range n {
		cr := f.buttonRect(k)
		col := t.TextMuted
		if f.btnHover == b[k] {
			p.FillRound(gfx.Rect{X: cr.X + (cr.W-is-6)/2, Y: y - 3, W: is + 6, H: is + 6}, (is+6)/2, t.Hover)
			col = t.Text
		}
		ic := closeIcon
		switch b[k] {
		case revealButton:
			ic = eyeIcon
			if f.ed.revealed {
				col = t.Accent
			}
		case calendarButton:
			ic = CalendarIcon
			if f.Disabled() {
				col = t.TextDisabled
			}
		}
		ic(p, gfx.Rect{X: cr.X + (cr.W-is)/2, Y: y, W: is, H: is}, col)
	}
}

// buttonEvent handles the pointer over the buttons; it reports whether
// it used the event.
func (f *TextField) buttonEvent(e *PointerEvent) bool {
	at := f.buttonAt(e.Pos)
	switch e.Kind {
	case PointerMove, PointerEnter:
		if at != f.btnHover {
			f.btnHover = at
			f.Invalidate()
			f.Root().CursorChanged()
		}
		return f.btnDown != noButton
	case PointerLeave:
		if f.btnHover != noButton {
			f.btnHover = noButton
			f.Invalidate()
		}
	case PointerDown:
		if at != noButton && e.Button == window.ButtonLeft {
			f.btnDown = at
			return true
		}
	case PointerUp:
		if f.btnDown == noButton {
			return false
		}
		down := f.btnDown
		f.btnDown = noButton
		if at == down {
			f.pressButton(down)
			f.btnHover = f.buttonAt(e.Pos)
			f.Focus()
		}
		return true
	case PointerCancel:
		// The press ended without a release (a touch turned into a
		// pan, the field hidden or disabled, a drag started): forget
		// it, so later moves reach the editor and a later release
		// cannot run the button (#319). The editor sees the cancel too.
		f.btnDown = noButton
		if f.btnHover != noButton {
			f.btnHover = noButton
			f.Invalidate()
		}
	}
	return false
}

// pressButton does what button b does: the clear button empties the
// field (one undo step), the reveal button shows or hides the password.
// The pointer, the context menu and assistive technology all come here.
func (f *TextField) pressButton(b fieldButton) {
	switch b {
	case clearButton:
		f.ed.finishPreedit()
		f.ed.replace(0, len(f.ed.text), "", kindNone)
		f.reveal()
	case revealButton:
		f.setRevealed(!f.ed.revealed)
	case calendarButton:
		f.date.toggle()
	}
}

// textOrigin returns where the layout's top left goes. Right to left,
// text narrower than the field sits at its right edge, with room for
// the caret, so the start of the field is on the right.
func (f *TextField) textOrigin() (float64, float64) {
	in := f.inner()
	l := f.ed.layout(Inf)
	x := in.X - f.scrollX
	if f.rtl() {
		x += max(0, in.W-2-f.extent(l))
	}
	return x, (f.boxH() - l.Height) / 2
}

// extent is how far right the one-line layout l reaches: its ink, or a
// caret past trailing spaces.
func (f *TextField) extent(l *paraLayout) float64 {
	e := l.Width
	if n := len(l.Text); n > 0 {
		a, _, _ := l.Caret(0)
		b, _, _ := l.Caret(n)
		e = max(e, a, b)
	}
	return e
}

// reveal scrolls the text so the caret is visible.
func (f *TextField) reveal() {
	f.settleHover()
	if f.Theme() == nil || f.rect.W <= 0 {
		return // not laid out yet: Arrange reveals
	}
	in := f.inner()
	l := f.ed.layout(Inf)
	cx, _, _ := f.ed.cursorIn(l)
	switch {
	case cx-f.scrollX > in.W-2:
		f.scrollX = cx - in.W + 2
	case cx-f.scrollX < 0:
		f.scrollX = max(0, cx-in.W/3)
	}
	f.scrollX = clamp(f.scrollX, 0, max(0, f.extent(l)-in.W+2))
	f.Invalidate()
}

// Paint draws the TextField (Widget).
func (f *TextField) Paint(p *Painter) {
	t := p.Theme
	r := f.Bounds()
	r.H = f.boxH()
	focused := f.focused && f.Root().WindowFocused()
	bg, border, ring := t.Field, t.BorderStrong, t.Accent
	if f.Disabled() {
		bg = Mix(t.Field, t.Window, 0.6)
		border = t.Border
	} else if c, ok := f.fieldMessage().color(t); ok {
		// An error or warning keeps its colour with the focus too.
		border, ring = c, c
	} else if focused {
		border = t.Accent
	} else if f.hovered {
		border = Mix(t.BorderStrong, t.Text, 0.25)
	}
	p.FillRound(r, t.Radius, bg)
	p.StrokeRound(r, t.Radius, t.BorderWidth, border)
	if focused {
		p.StrokeRound(r, t.Radius, t.FocusWidth, ring.WithAlpha(110))
	}
	in := f.inner()
	p.Save()
	// A pixel past the text's box, and what a synthetic italic leans.
	over := 1 + slantReach(f.ed.face())
	p.Clip(gfx.Rect{X: in.X - over, Y: 1, W: in.W + 2*over, H: r.H - 2})
	x, y := f.textOrigin()
	f.ed.paint(p, x, y, f.Placeholder, math.Inf(-1), math.Inf(1))
	p.Restore()
	f.paintIcons(p)
	if f.spin == nil {
		f.vmsg.paint(p, &f.Base, r.H, t.Padding*0.8)
	}
}

// Event handles an input event for the TextField and reports whether it used it (Widget).
func (f *TextField) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		if f.buttonEvent(e) {
			return true
		}
		x, y := f.textOrigin()
		if f.ed.pointer(e, gfx.Point{X: e.Pos.X - x, Y: e.Pos.Y - y}) {
			f.reveal()
			return true
		}
	case *KeyEvent:
		if f.ed.preedit != "" && endsPreedit(e) {
			if f.ed.finishPreedit() {
				return true
			}
			f.reveal()
		}
		if f.OnKey != nil && f.OnKey(e) {
			return true
		}
		if f.suggestKeyEvent(e) {
			return true
		}
		if f.keyHook != nil && f.keyHook(e) {
			return true
		}
		if e.Pressed && (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) {
			if f.OnSubmit != nil {
				f.OnSubmit(f.ed.text)
				return true
			}
			return false
		}
		if f.ed.key(e, 0) {
			f.reveal()
			return true
		}
	case *TextEvent:
		if f.ed.typed(e.Text) {
			f.reveal()
			return true
		}
	case *FocusEvent:
		f.ed.resetBlink()
		if !e.Focused && f.ed.preedit != "" {
			f.SetPreedit("", 0)
		}
		if !e.Focused {
			f.closeSuggest()
		}
		if f.spin == nil {
			// Validate on leaving only after an edit: tabbing through an
			// empty required field shows nothing until the form is
			// checked, and an error the app set (SetError) stays until
			// the text changes.
			if e.Focused {
				f.vmsg.seen = f.ed.text
			} else if f.Validate != nil && f.ed.text != f.vmsg.seen {
				blurCheck(f, &f.vmsg, func() { f.Check() })
			}
		}
		if f.focusHook != nil {
			f.focusHook(e.Focused)
		}
	}
	return false
}

// TextArea is a multi-line, wrapping text editor with a vertical scroll
// bar. Make one with NewTextArea; the zero TextArea is not usable.
//
// In a right-to-left layout (Base.Direction) the scroll bar is at the
// left, each wrapped paragraph aligns to the side its own text starts
// on (as it does left to right), and paragraphs with no letters to take
// a direction from (empty lines, numbers) are laid out right to left,
// so the caret on an empty line and the placeholder are at the right.
// Such a paragraph shows space-separated groups in right-to-left order:
// "12 34" reads "34 12", as in Qt's QTextEdit and an HTML textarea
// with dir=rtl. Unlike TextField, which keeps them left to right.
// Without wrapping (SetWrap(false)) lines still start at the left and
// scroll from there, as code does, clear of the scroll bar.
//
// When a resize, the UI scale or a font change wraps the text anew, the
// area keeps the reader's place: the line at the top of the view, and
// the caret if it was in view. A RichEditor does the same.
//
// For the files it edits, see [DocumentController], which opens and saves
// them, titles the window and asks about unsaved changes, and follows the
// editor's MarkSaved and Modified (DocumentController.SetEditor). Put a
// [FindBar] around it to find and replace.
type TextArea struct {
	Base
	ed          editor
	s           scrollState
	Placeholder string // shown, muted, while the area is empty
	// OnChange, if set, is called after every change to the text: the
	// user's edits, and SetText and Replace too. If
	// the area was composing with an input method when it lost the
	// focus or left the tree, the composed text is committed into it
	// and OnChange is called when the event being handled returns, not
	// inside the handler; outside an event it is immediate (see
	// Root.Handle).
	OnChange func(string)
	// OnScroll, if set, is called with the new offset whenever the text
	// scrolls, for keeping another view (a preview) in step.
	OnScroll func(offset gfx.Point)
	// Lines is the preferred height in lines (default 6).
	Lines int
	// MaxLines, if more than Lines, makes the area grow with its text:
	// it is Lines lines tall (at least one) while the text fits, grows
	// a line at a time as wrapped lines are added, and scrolls once the
	// text needs more than MaxLines, as a chat composer does. Zero
	// keeps the height fixed at Lines.
	MaxLines int
	// Filter, if set, decides which characters the user can enter, as
	// TextField.Filter does; a line break is the rune '\n' and a tab
	// '\t' (SetIndent's text is not filtered).
	Filter func(rune) bool
	// OnSelect, if set, is called when the caret or selection moves,
	// by the user or the program, with the selection's byte range (start
	// equals end for a bare caret). Status bars use it for "Ln, Col".
	OnSelect func(start, end int)
	// ContinueLists makes Enter on a Markdown list item or block quote
	// line ("- ", "1. ", "- [ ] ", "> ") start the next item, numbered
	// one more and with its task box unticked; Enter on an empty item
	// ends the list, taking its marker off. It is off with a Filter that
	// refuses '\n' or a MaxLength. It looks at the caret's line only, so
	// a list-like line inside a fenced code block continues too.
	ContinueLists bool

	noWrap  bool
	lastSel [2]int
	// revealDue is a scroll to the caret asked for before there was a
	// layout to do it in.
	revealDue bool
	bound     bindSlot[string] // BindText
	// growText and growW are the displayed text and wrap width the
	// last Measure sized a growing area (MaxLines) for, growN the lines
	// it gave; sync asks for a new layout when either differs and the
	// line count changes with it.
	growText string
	growW    float64
	growN    int

	hooks *areaHooks // set by a RichEditor, nil otherwise

	place textPlace // the reader's place, kept across a rewrap
}

// areaHooks is how a RichEditor rides on its TextArea: event sees each
// event first and takes it by returning true; paint draws under the
// text (after false) and over it (after true), with the text's origin
// at (x, y) and [top, bottom) the band of layout coordinates in view;
// accept and drop handle drops, drop with the offset of the drop point.
type areaHooks struct {
	event  func(e Event) bool
	paint  func(p *Painter, x, y, top, bottom float64, after bool)
	accept func(mimes []string) string
	drop   func(mime string, data []byte, i int)
}

// selMoved calls OnSelect if the selection changed since the last call.
func (a *TextArea) selMoved() {
	if a.OnSelect == nil {
		return
	}
	s, e := a.ed.selection()
	if [2]int{s, e} != a.lastSel {
		a.lastSel = [2]int{s, e}
		a.OnSelect(s, e)
	}
}

// SetWrap turns soft wrapping on (the default) or off. Without
// wrapping, long lines run on to the right and a horizontal scroll bar
// appears, as in a code or plain-text editor.
func (a *TextArea) SetWrap(wrap bool) {
	if a.noWrap == !wrap {
		return
	}
	a.noWrap = !wrap
	a.s.h = a.noWrap
	if !a.noWrap {
		a.s.off.X, a.s.target.X = 0, 0
	}
	a.sync(true)
}

// SetIndent sets the text the Tab key inserts, "\t" by default, for
// example "    " for four spaces. Tab on a selection of several lines
// indents each line, and Shift+Tab removes one indent from the lines.
// An empty indent gives Tab back to focus traversal. Either way, Escape
// followed by Tab moves the focus on, so keyboard users are never
// trapped in the editor.
func (a *TextArea) SetIndent(s string) { a.ed.indent = s }

// Indent returns the text the Tab key inserts (see SetIndent).
func (a *TextArea) Indent() string { return a.ed.indent }

// Wrap reports whether long lines wrap (see SetWrap).
func (a *TextArea) Wrap() bool { return !a.noWrap }

// SetMono switches to the theme's monospace font, for code.
func (a *TextArea) SetMono(m bool) {
	a.ed.mono = m
	a.ed.layOK = false
	a.sync(false)
}

// NewTextArea returns an empty text area.
func NewTextArea() *TextArea {
	a := &TextArea{Lines: 6}
	a.ed.owner = &a.Base
	a.ed.filter = &a.Filter
	a.ed.releasing = a.holdPlace
	a.ed.multiline = true
	a.ed.indent = "\t"
	a.ContextMenu = a.EditMenu
	a.ed.onChange = func(s string) {
		a.bound.report(s, a.Text, func(s string) {
			if a.OnChange != nil {
				a.OnChange(s)
			}
		})
	}
	a.ed.late = func(paste func()) {
		paste()
		a.sync(true)
		a.selMoved()
	}
	a.s.owner = &a.Base
	a.s.area = func() gfx.Rect { return fieldScrollArea(&a.Base) }
	a.s.v = true
	a.s.onScroll = func() {
		if a.OnScroll != nil {
			a.OnScroll(a.s.off)
		}
	}
	a.SetFocusable(true)
	return a
}

// Text returns the text.
func (a *TextArea) Text() string { return a.ed.text }

// SetText replaces the text, puts the caret at the start and clears
// the undo history. OnChange is called.
func (a *TextArea) SetText(s string) {
	a.ed.setText(s)
	a.ed.caret, a.ed.anchor = 0, 0
	a.sync(true)
}

// BindText keeps the area's text and v in step until unbind: the area
// shows v's value now and whenever it changes (with SetText; a value
// equal to the text leaves the caret and undo history alone), and every
// edit sets v before OnChange is called. OnChange is then called once
// with the area's text after v's subscribers ran, and not when they put
// the old text back. An OnChange that normalizes with SetText or Replace
// makes an edit, also when it runs for a change of v. Binding again (or
// BindText(nil)) ends the previous binding. See Bind.
func (a *TextArea) BindText(v *Value[string]) (unbind func()) {
	return a.bound.bind(v, func(s string) {
		if a.Text() != s {
			a.SetText(s)
		}
	})
}

// Replace replaces bytes [start, end) of the text with s as one undo
// step, as a program's edit: the caret and selection stay where they
// were, shifted by the change when they come after it. OnChange is
// called. Like SetText it works on a read-only area. A Replace that
// would make the text longer than SetMaxLength allows is refused whole:
// the text, selection and undo history stay as they were and OnChange is
// not called (Text shows whether it went in).
func (a *TextArea) Replace(start, end int, s string) {
	a.ed.replaceKeep(start, end, s)
	a.sync(false)
}

// CanUndo reports whether there is an edit to undo.
func (a *TextArea) CanUndo() bool { return !a.ed.readOnly && len(a.ed.undo) > 0 }

// CanRedo reports whether there is an undone edit to redo.
func (a *TextArea) CanRedo() bool { return !a.ed.readOnly && len(a.ed.redo) > 0 }

// Undo undoes the last edit, as Ctrl+Z does. OnChange is called.
func (a *TextArea) Undo() {
	if a.CanUndo() {
		a.ed.doUndo(false)
		a.sync(true)
	}
}

// Redo redoes the last undone edit, as Ctrl+Shift+Z does.
func (a *TextArea) Redo() {
	if a.CanRedo() {
		a.ed.doUndo(true)
		a.sync(true)
	}
}

// MarkSaved marks the text as saved: call it after saving or loading the
// document, or let a DocumentController do so (DocumentController.SetEditor).
// Modified then reports false until the text changes, and again when undo
// or redo brings this state back. Typing that follows is an undo step of
// its own. OnChange is not called.
//
// Experimental: new in 1.4.
func (a *TextArea) MarkSaved() { a.ed.markSaved() }

// Modified reports whether the text is in another state than MarkSaved
// marked last; a new, empty area is not modified. It follows the undo
// history rather than comparing the text, so it is quick for a long text,
// and text that is typed again by hand counts as modified.
//
// Experimental: new in 1.4.
func (a *TextArea) Modified() bool { return a.ed.modified() }

// WatchModified calls f with Modified's new value whenever it changes, by
// an edit, undo or redo, SetText or MarkSaved, until cancel is called. f
// runs before OnChange and must not change the text.
//
// Experimental: new in 1.4.
func (a *TextArea) WatchModified(f func(modified bool)) (cancel func()) { return a.ed.saved.watch(f) }

// Cut moves the selection to the clipboard, as Ctrl+X does. It needs the
// TextArea to be in a Root.
func (a *TextArea) Cut() {
	r := a.root
	if r == nil || a.ed.readOnly || !a.ed.hasSelection() {
		return
	}
	r.SetClipboard(a.ed.selectedText())
	a.ed.insert("", kindNone)
	a.sync(true)
}

// Copy puts the selection on the clipboard, as Ctrl+C does.
func (a *TextArea) Copy() {
	if r := a.root; r != nil && a.ed.hasSelection() {
		r.SetClipboard(a.ed.selectedText())
	}
}

// Paste inserts the clipboard's text at the caret, as Ctrl+V does. On
// Linux, text that another program copied goes in after Paste returned,
// when that program has sent it.
func (a *TextArea) Paste() {
	if a.root != nil && !a.ed.readOnly {
		a.ed.askPaste(false)
		a.sync(true)
	}
}

// SelectAll selects the whole text.
func (a *TextArea) SelectAll() {
	a.ed.anchor, a.ed.caret = 0, len(a.ed.text)
	a.ed.hasPrefer = false
	a.ed.publishPrimary()
	a.Invalidate()
	a.selMoved()
}

// SetReadOnly stops edits but allows selecting and copying. SetText and
// Replace still change the text.
func (a *TextArea) SetReadOnly(ro bool) { a.ed.readOnly = ro; a.Invalidate() }

// ReadOnly reports whether the area is read-only (see SetReadOnly).
func (a *TextArea) ReadOnly() bool { return a.ed.readOnly }

// SetMaxLength limits the text to n characters (code points), line
// breaks included; 0 is no limit. Typing past the limit does nothing,
// and a paste is cut at the last whole character (grapheme cluster)
// that fits, so an emoji sequence or a flag goes in whole or not at
// all. SetText is not limited. InsertText and Replace are never cut:
// one that would pass the limit is refused whole, leaving the text as
// it was (a Replace that does not lengthen a text already over the
// limit goes in). So are the edits built on it: FindBar's Replace All (which
// then reports 0), IndentLines, OutdentLines, ToggleLinePrefix,
// WrapSelection and InsertLink.
func (a *TextArea) SetMaxLength(n int) { a.ed.maxLen = n }

// MaxLength returns the limit set by SetMaxLength, 0 for none.
func (a *TextArea) MaxLength() int { return a.ed.maxLen }

// Select sets the selection (anchor, caret), as byte offsets.
func (a *TextArea) Select(anchor, caret int) {
	a.ed.anchor, a.ed.caret, a.ed.after = a.ed.snap(anchor), a.ed.snap(caret), 0
	a.ed.hasPrefer = false // Up and Down go from here
	a.sync(true)
	a.selMoved()
}

// Selection returns the selected byte range.
func (a *TextArea) Selection() (start, end int) { return a.ed.selection() }

// SetPreedit shows uncommitted IME text at the caret.
func (a *TextArea) SetPreedit(s string, cursor int) {
	a.ed.preedit, a.ed.preeditCursor = s, cursor
	a.ed.layOK = false
	a.sync(true)
}

func (a *TextArea) editState() editState { return a.ed.state() }

// CaretRect returns the caret in window coordinates. It is empty while
// the area is not in a Root.
func (a *TextArea) CaretRect() gfx.Rect {
	if a.Theme() == nil {
		return gfx.Rect{}
	}
	r := a.ed.caretRect()
	w := a.WindowRect()
	x, y := a.textOrigin()
	return gfx.Rect{X: w.X + x + r.X, Y: w.Y + y + r.Y, W: r.W, H: r.H}
}

// Offset returns how far the text is scrolled, in logical pixels. Like
// ScrollView.Offset it is always a whole number of device pixels; the
// largest offset is the text's size less the view's, rounded down to a
// whole device pixel.
func (a *TextArea) Offset() gfx.Point { return a.s.off }

// ScrollTo scrolls the text to p, in logical pixels, immediately
// (clamped to the text and rounded to the nearest device pixel).
func (a *TextArea) ScrollTo(p gfx.Point) {
	a.sync(false)
	a.revealDue = false // the later scroll wins
	a.s.target = p
	a.s.setOffset(p)
}

// TextRect returns the caret rectangle before byte offset i of the
// text, in the text area's coordinates as currently scrolled: where
// that part of the text shows. With TextAt it lines the text up with
// another view, such as a Markdown preview scrolled to match.
func (a *TextArea) TextRect(i int) gfx.Rect {
	if a.Theme() == nil {
		return gfx.Rect{}
	}
	l := a.ed.layout(a.textWidth())
	i = max(0, min(i, len(a.ed.text)))
	cx, top, bot := l.Caret(a.ed.toDisplay(i))
	x, y := a.textOrigin()
	return gfx.Rect{X: x + cx, Y: y + top, W: 1, H: bot - top}
}

// TextAt returns the byte offset of the text nearest the point p, given
// in the text area's coordinates.
func (a *TextArea) TextAt(p gfx.Point) int {
	if a.Theme() == nil {
		return 0
	}
	l := a.ed.layout(a.textWidth())
	x, y := a.textOrigin()
	return a.ed.fromDisplay(l.Index(p.X-x, p.Y-y))
}

// ThemeChanged drops the cached text layout.
func (a *TextArea) ThemeChanged() {
	a.ed.layOK = false
	a.ed.releaseFonts() // it may have come from another Root (keepText)
}

func (a *TextArea) pad() float64 { return a.Theme().Padding * 0.8 }

// Measure returns the size the TextArea wants within c (Widget).
func (a *TextArea) Measure(c Constraints) Size {
	lh := a.ed.face().Metrics().LineHeight()
	n := a.Lines
	if n <= 0 {
		n = 6
	}
	if a.growing() {
		// Wrap at the width the area was last given, which a stretching
		// parent may have made wider than it asks for; before the first
		// Arrange, at the width it asks for.
		w := a.rect.W
		if w <= 0 {
			w = max(c.MinW, 300)
		}
		tw := a.wrapWidth(c.Clamp(Size{w, 0}).W)
		n = a.growLines(tw)
		a.growText, a.growW, a.growN = a.ed.displayText(), tw, n
	}
	return c.Clamp(Size{max(c.MinW, 300), float64(n)*lh + 2*a.pad()})
}

// growing reports whether the area grows with its text (MaxLines).
func (a *TextArea) growing() bool { return a.MaxLines > max(1, a.Lines) }

// growLines is how many lines tall a growing area is with its text laid
// out tw wide: the lines the text needs, from Lines to MaxLines.
func (a *TextArea) growLines(tw float64) int {
	lh := a.ed.face().Metrics().LineHeight()
	h := a.ed.layout(tw).Height
	if a.noWrap {
		h += barWide
	}
	k := int(math.Ceil(h/lh - 0.01))
	return min(max(1, a.Lines, k), a.MaxLines)
}

// Arrange places the TextArea's children in its bounds (Widget).
func (a *TextArea) Arrange() { a.sync(false) }

// Cursor returns the pointer shape over the TextArea (Cursorer).
func (a *TextArea) Cursor() window.Cursor {
	if a.s.hoverBar != 0 || a.s.dragBar != 0 {
		return window.CursorDefault
	}
	return window.CursorText
}

// Overflows reports that the TextArea draws outside its rectangle (Overflower).
func (a *TextArea) Overflows() bool { return true }

// textWidth is the wrapping width: the inside less room for the bar,
// or Inf when wrapping is off.
func (a *TextArea) textWidth() float64 { return a.wrapWidth(a.rect.W) }

// wrapWidth is the width the text wraps at in an area w wide.
func (a *TextArea) wrapWidth(w float64) float64 {
	if a.noWrap {
		return Inf
	}
	return max(10, w-2*a.pad()-barWide)
}

func (a *TextArea) textOrigin() (float64, float64) {
	x := a.pad() - a.s.off.X
	if a.rtl() {
		x += barWide // the scroll bar is at the left
	}
	return x, a.pad() - a.s.off.Y
}

// sync lays the text out at the current width, updates the scroll range
// and, if reveal is set, scrolls the caret into view.
func (a *TextArea) sync(reveal bool) {
	if a.Theme() == nil || a.rect.Empty() {
		a.revealDue = a.revealDue || reveal // at the first layout
		return
	}
	reveal, a.revealDue = reveal || a.revealDue, false
	if a.growing() && (a.ed.displayText() != a.growText || a.textWidth() != a.growW) &&
		a.growLines(a.textWidth()) != a.growN {
		a.Relayout() // the text needs another height: measure again
	}
	l := a.ed.layout(a.textWidth())
	a.leavePlace()
	a.s.view = Size{a.rect.W, a.rect.H}
	a.s.content = Size{a.rect.W, l.Height + 2*a.pad()}
	cx, top, bot := a.ed.cursorIn(l)
	if a.noWrap {
		// Width leaves out the spaces that end a line; the caret may be
		// past them.
		a.s.content = Size{max(a.rect.W, max(l.Width, cx)+2*a.pad()+barWide), l.Height + 2*a.pad() + barWide}
	}
	if p, ok := a.restorePlace(l); ok {
		a.s.jump(p)
		a.place.held.off = a.s.off
	} else {
		a.s.clampNow()
	}
	if reveal && a.root != nil { // OnScroll may have removed it
		x, w := 0.0, 1.0
		if a.noWrap {
			x, w = cx, 1+2*a.pad()+barWide
		}
		a.s.reveal(gfx.Rect{X: x, Y: top, W: w, H: bot - top + 2*a.pad()})
	}
	a.Invalidate()
	a.selMoved()
}

// Paint draws the TextArea (Widget).
func (a *TextArea) Paint(p *Painter) {
	t := p.Theme
	r := a.Bounds()
	a.ed.layout(a.textWidth())
	bg, border := t.Field, t.BorderStrong
	focused := a.focused && a.Root().WindowFocused()
	if a.Disabled() {
		bg, border = Mix(t.Field, t.Window, 0.6), t.Border
	} else if focused {
		border = t.Accent
	}
	p.FillRound(r, t.Radius, bg)
	p.StrokeRound(r, t.Radius, t.BorderWidth, border)
	if focused {
		p.StrokeRound(r, t.Radius, t.FocusWidth, t.Accent.WithAlpha(110))
	}
	p.Save()
	p.Clip(r.Inset(1))
	x, y := a.textOrigin()
	if a.hooks != nil {
		a.hooks.paint(p, x, y, -y, r.H-y, false)
	}
	a.ed.paint(p, x, y, a.Placeholder, -y, r.H-y)
	if a.hooks != nil {
		a.hooks.paint(p, x, y, -y, r.H-y, true)
	}
	p.Restore()
	a.s.paintBars(p)
}

// Event handles an input event for the TextArea and reports whether it used it (Widget).
func (a *TextArea) Event(e Event) bool {
	used := a.event(e)
	a.selMoved()
	return used
}

func (a *TextArea) event(e Event) bool {
	if k, ok := e.(*KeyEvent); ok && a.ed.preedit != "" && endsPreedit(k) {
		if a.ed.finishPreedit() {
			return true
		}
		a.sync(true)
	}
	if a.hooks != nil && a.hooks.event(e) {
		a.sync(true)
		return true
	}
	switch e := e.(type) {
	case *PointerEvent:
		if a.s.event(e) {
			return true
		}
		if e.Kind == PointerScroll {
			return false
		}
		x, y := a.textOrigin()
		if a.ed.pointer(e, gfx.Point{X: e.Pos.X - x, Y: e.Pos.Y - y}) {
			if e.Kind != PointerUp {
				a.sync(true)
			}
			return true
		}
	case *KeyEvent:
		if a.listEnter(e) {
			return true
		}
		if a.ed.key(e, a.rect.H) {
			a.sync(true)
			return true
		}
	case *TextEvent:
		if a.ed.typed(e.Text) {
			a.sync(true)
			return true
		}
	case *FocusEvent:
		a.ed.resetBlink()
	}
	return false
}

// acceptText picks the type a text field takes from a drop: text, or
// failing that a list of files, which drops as their paths.
func acceptText(mimes []string) string {
	for _, want := range []string{"text/plain;charset=utf-8", "text/plain", "UTF8_STRING", "text/uri-list"} {
		for _, m := range mimes {
			if m == want {
				return m
			}
		}
	}
	return ""
}

// dropText is what a drop of data in type mime inserts. A text/uri-list
// (RFC 2483) inserts its local files as paths and other URIs as they
// are, separated by sep.
func dropText(mime string, data []byte, sep string) string {
	if mime != "text/uri-list" {
		return string(data)
	}
	var out []string
	for line := range strings.SplitSeq(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || line[0] == '#' {
			continue
		}
		out = append(out, fileURLPath(line, runtime.GOOS == "windows"))
	}
	return strings.Join(out, sep)
}

// listEnter handles Enter for ContinueLists.
func (a *TextArea) listEnter(e *KeyEvent) bool {
	if !a.ContinueLists || !e.Pressed || (e.Key != window.KeyEnter && e.Key != window.KeyKPEnter) ||
		e.Mods&^(window.ModCapsLock|window.ModNumLock) != 0 || a.ed.preedit != "" || a.ed.maxLen > 0 ||
		(a.Filter != nil && !a.Filter('\n')) {
		return false
	}
	return continueList(a)
}

// AcceptDrop takes dropped text, or files as their paths.
func (f *TextField) AcceptDrop(mimes []string, _ gfx.Point) string {
	if f.ed.readOnly {
		return ""
	}
	return acceptText(mimes)
}

// Drop inserts dropped text where it was dropped. Dropped files insert
// their paths, separated by spaces.
func (f *TextField) Drop(mime string, data []byte, pos gfx.Point) {
	x, y := f.textOrigin()
	f.ed.move(f.ed.fromDisplay(f.ed.lay.Index(pos.X-x, pos.Y-y)), false)
	f.ed.paste(dropText(mime, data, " "))
	f.Focus()
	f.reveal()
}

// AcceptDrop takes dropped text, or files as their paths.
func (a *TextArea) AcceptDrop(mimes []string, _ gfx.Point) string {
	if a.ed.readOnly {
		return ""
	}
	if a.hooks != nil {
		return a.hooks.accept(mimes)
	}
	return acceptText(mimes)
}

// Drop inserts dropped text where it was dropped. Dropped files insert
// their paths, one per line.
func (a *TextArea) Drop(mime string, data []byte, pos gfx.Point) {
	x, y := a.textOrigin()
	i := a.ed.fromDisplay(a.ed.layout(a.textWidth()).Index(pos.X-x, pos.Y-y))
	if a.hooks != nil {
		a.hooks.drop(mime, data, i)
		a.Focus()
		a.sync(true)
		return
	}
	a.ed.move(i, false)
	a.ed.paste(dropText(mime, data, "\n"))
	a.Focus()
	a.sync(true)
}

// TextInputSpec describes the field to the input method.
func (f *TextField) TextInputSpec() window.TextInputSpec {
	w := f.WindowRect()
	x, y := f.textOrigin()
	return f.ed.spec(w.X+x, w.Y+y)
}

// holdPreedit and commitHeld are the two halves of Root.endComposition
// (preediter): the first returns the preedit the field shows, the second
// commits it unless the field's text was replaced in between.
func (f *TextField) holdPreedit() string { return f.ed.holdPreedit() }

func (f *TextField) commitHeld(pre string) {
	if f.ed.heldIs(pre) {
		f.lateCommit = true
		defer func() { f.lateCommit = false }()
		f.IME(window.IMEEvent{Commit: pre, CursorBegin: -1, CursorEnd: -1})
	}
}

// IME applies an input method update.
func (f *TextField) IME(e window.IMEEvent) {
	f.ed.ime(e)
	f.reveal()
}

// TextInputSpec describes the area to the input method.
func (a *TextArea) TextInputSpec() window.TextInputSpec {
	w := a.WindowRect()
	x, y := a.textOrigin()
	return a.ed.spec(w.X+x, w.Y+y)
}

// holdPreedit and commitHeld: see TextField.
func (a *TextArea) holdPreedit() string { return a.ed.holdPreedit() }

func (a *TextArea) commitHeld(pre string) {
	if a.ed.heldIs(pre) {
		a.IME(window.IMEEvent{Commit: pre, CursorBegin: -1, CursorEnd: -1})
	}
}

// IME applies an input method update.
func (a *TextArea) IME(e window.IMEEvent) {
	a.ed.ime(e)
	a.sync(true)
}

// PaintsHover reports that the widget paints its hover state.
func (f *TextField) PaintsHover() bool { return true }

// EditMenu returns Undo, Redo, Cut, Copy, Paste and Select All for the
// field, as its context menu shows by default. A password field with
// SetRevealButton on also gets a Show password item, checked while the
// password is shown, so the keyboard reaches the reveal button through
// the menu key or Shift+F10. Set Base.ContextMenu to a function that
// adds items of its own to these.
func (f *TextField) EditMenu() []*MenuItem {
	items := f.ed.editMenu(f.reveal)
	if f.revealBtn && f.ed.password {
		on := f.ed.revealed
		items = append(items, Sep(), &MenuItem{
			Label:   stringsOf(f).ShowPassword,
			Checked: &on,
			Action:  func() { f.pressButton(revealButton) },
		})
	}
	return items
}

// EditMenu returns Undo, Redo, Cut, Copy, Paste and Select All for the
// text, as its context menu shows by default. Set Base.ContextMenu to a
// function that adds items of its own (spelling suggestions, say) to
// these.
func (a *TextArea) EditMenu() []*MenuItem { return a.ed.editMenu(func() { a.sync(true) }) }

// fileURLPath returns the local path a file: URL (RFC 8089) names, or
// uri unchanged when it is not a file: URL or names no local file (that
// includes an empty path, as in file:, file:// and file:C:/x.txt). With
// windows set, file:///C:/x gives C:\x (dropping the slash before the
// drive letter, and accepting the old C| form) and file://server/share/x
// gives the UNC path \\server\share\x; elsewhere a file: URL on another
// host is kept as the URI.
func fileURLPath(uri string, windows bool) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Path == "" {
		return uri
	}
	local := u.Host == "" || strings.EqualFold(u.Host, "localhost")
	if !windows {
		if !local {
			return uri
		}
		return u.Path
	}
	p := u.Path
	if !local {
		return `\\` + u.Host + strings.ReplaceAll(p, "/", `\`)
	}
	if len(p) >= 3 && p[0] == '/' && isDriveLetter(p[1]) && (p[2] == ':' || p[2] == '|') {
		p = p[1:2] + ":" + p[3:]
	}
	return strings.ReplaceAll(p, "/", `\`)
}

func isDriveLetter(c byte) bool { return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z' }
