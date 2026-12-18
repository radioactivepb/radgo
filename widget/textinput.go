package widget

import (
	"math"
	"net/url"
	"runtime"
	"strings"

	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/window"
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
// grows by the message's height while it shows. In a Form the labels
// stay centred on the boxes. ValidateAll checks every field of a form.
type TextField struct {
	Base
	ed          editor
	Placeholder string // shown, muted, while the field is empty

	// accDesc, if set, is the field's accessible description (CommandPalette
	// uses it to announce the selected result).
	accDesc string
	// OnChange, if set, is called after every change to the text,
	// SetText and Replace included; OnSubmit, if set, when Enter is
	// pressed. If the field was composing with an input method when it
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
	scrollX  float64
	vmsg     fieldMsg // the validation message (SetError)
	// lateCommit is set while commitHeld delivers a composition that
	// ended with a focus move, so onChange validates it if the focus
	// has left.
	lateCommit bool

	leftPad    float64              // room kept free at the start, the left or, right to left, the right (search icon)
	rightPad   float64              // room kept free at the end (spin box arrows)
	changeHook func(string)         // told of every edit after OnChange (search field)
	keyHook    func(*KeyEvent) bool // sees keys after OnKey, before the field (spin box, search field)
	focusHook  func(focused bool)   // told of focus changes (spin box)
	spin       *SpinBox             // the spin box the field belongs to, if any
}

// NewTextField returns an empty field.
func NewTextField(placeholder string) *TextField {
	f := &TextField{}
	f.init(placeholder)
	return f
}

func (f *TextField) init(placeholder string) {
	f.Placeholder = placeholder
	f.ed.owner = &f.Base
	f.ContextMenu = f.EditMenu
	f.ed.onChange = func(s string) {
		if f.lateCommit && !f.focused && f.spin == nil && f.Validate != nil && s != f.vmsg.seen {
			// A composition committed once the focus had moved on:
			// validate as leaving after the edit would have.
			f.Check()
		} else {
			f.revalidate()
		}
		if f.OnChange != nil {
			f.OnChange(s)
		}
		if f.changeHook != nil {
			f.changeHook(s)
		}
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
func (f *TextField) SetText(s string) { f.ed.setText(s); f.reveal() }

// Replace replaces bytes [start, end) of the text with s as one undo
// step, keeping the caret and selection where they were. Line breaks in
// s (LF, CR, U+0085, U+2028, U+2029) become spaces. OnChange is called.
// Like SetText it works on a read-only field.
func (f *TextField) Replace(start, end int, s string) {
	f.ed.replaceKeep(start, end, oneLine(s))
	f.reveal()
}

// SetReadOnly stops edits but allows selecting and copying.
func (f *TextField) SetReadOnly(ro bool) { f.ed.readOnly = ro; f.Invalidate() }

// SetMaxLength limits the text to n characters (code points); 0 is no
// limit.
func (f *TextField) SetMaxLength(n int) { f.ed.maxLen = n }

// Selection returns the selected byte range.
func (f *TextField) Selection() (start, end int) { return f.ed.selection() }

// Select sets the selection (anchor, caret), as byte offsets.
func (f *TextField) Select(anchor, caret int) {
	f.ed.anchor, f.ed.caret = f.ed.snap(anchor), f.ed.snap(caret)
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

// CaretRect returns the caret in window coordinates, for placing an IME
// candidate window.
func (f *TextField) CaretRect() gfx.Rect {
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
func (f *TextField) Cursor() window.Cursor { return window.CursorText }

// Overflows reports that the TextField draws outside its rectangle (Overflower).
func (f *TextField) Overflows() bool { return true }

func (f *TextField) inner() gfx.Rect {
	t := f.Theme()
	left := f.leftPad
	if f.rtl() {
		left = f.rightPad
	}
	return gfx.Rect{X: t.Padding*0.8 + left, Y: 0, W: max(0, f.rect.W-1.6*t.Padding-f.leftPad-f.rightPad), H: f.boxH()}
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
	if f.Theme() == nil || f.rect.W <= 0 {
		return // not laid out yet: Arrange reveals
	}
	in := f.inner()
	l := f.ed.layout(Inf)
	cx := f.ed.caretRect().X
	if f.ed.preedit != "" {
		cx, _, _ = l.Caret(f.ed.toDisplay(f.ed.caret) + len(f.ed.preedit))
	}
	switch {
	case cx-f.scrollX > in.W-2:
		f.scrollX = cx - in.W + 2
	case cx-f.scrollX < 0:
		f.scrollX = max(0, cx-in.W/3)
	}
	f.scrollX = clamp(f.scrollX, 0, max(0, l.Width-in.W+2))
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
	p.Clip(gfx.Rect{X: in.X - 1, Y: 1, W: in.W + 2, H: r.H - 2})
	x, y := f.textOrigin()
	f.ed.paint(p, x, y, f.Placeholder, math.Inf(-1), math.Inf(1))
	p.Restore()
	if f.spin == nil {
		f.vmsg.paint(p, &f.Base, r.H, t.Padding*0.8)
	}
}

// Event handles an input event for the TextField and reports whether it used it (Widget).
func (f *TextField) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		x, y := f.textOrigin()
		if f.ed.pointer(e, gfx.Point{X: e.Pos.X - x, Y: e.Pos.Y - y}) {
			f.reveal()
			return true
		}
	case *KeyEvent:
		if f.OnKey != nil && f.OnKey(e) {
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
		if f.spin == nil {
			// Validate on leaving only after an edit: tabbing through an
			// empty required field shows nothing until the form is
			// checked, and an error the app set (SetError) stays until
			// the text changes.
			if e.Focused {
				f.vmsg.seen = f.ed.text
			} else if f.Validate != nil && f.ed.text != f.vmsg.seen {
				f.Check()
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
type TextArea struct {
	Base
	ed          editor
	s           scrollState
	Placeholder string // shown, muted, while the area is empty
	// OnChange, if set, is called after every change to the text. If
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
	// OnSelect, if set, is called when the caret or selection moves,
	// by the user or the program, with the selection's byte range (start
	// equals end for a bare caret). Status bars use it for "Ln, Col".
	OnSelect func(start, end int)

	noWrap  bool
	lastSel [2]int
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
	a.ed.multiline = true
	a.ed.indent = "\t"
	a.ContextMenu = a.EditMenu
	a.ed.onChange = func(s string) {
		if a.OnChange != nil {
			a.OnChange(s)
		}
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

// Replace replaces bytes [start, end) of the text with s as one undo
// step, as a program's edit: the caret and selection stay where they
// were, shifted by the change when they come after it. OnChange is
// called. Like SetText it works on a read-only area.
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

// Paste inserts the clipboard's text at the caret, as Ctrl+V does.
func (a *TextArea) Paste() {
	if r := a.root; r != nil && !a.ed.readOnly {
		a.ed.paste(r.Clipboard())
		a.sync(true)
	}
}

// SelectAll selects the whole text.
func (a *TextArea) SelectAll() {
	a.ed.anchor, a.ed.caret = 0, len(a.ed.text)
	a.ed.publishPrimary()
	a.Invalidate()
	a.selMoved()
}

// SetReadOnly stops edits but allows selecting and copying.
func (a *TextArea) SetReadOnly(ro bool) { a.ed.readOnly = ro; a.Invalidate() }

// Select sets the selection (anchor, caret), as byte offsets.
func (a *TextArea) Select(anchor, caret int) {
	a.ed.anchor, a.ed.caret = a.ed.snap(anchor), a.ed.snap(caret)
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

// CaretRect returns the caret in window coordinates.
func (a *TextArea) CaretRect() gfx.Rect {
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
}

func (a *TextArea) pad() float64 { return a.Theme().Padding * 0.8 }

// Measure returns the size the TextArea wants within c (Widget).
func (a *TextArea) Measure(c Constraints) Size {
	lh := a.ed.face().Metrics().LineHeight()
	n := a.Lines
	if n <= 0 {
		n = 6
	}
	return c.Clamp(Size{max(c.MinW, 300), float64(n)*lh + 2*a.pad()})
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
func (a *TextArea) textWidth() float64 {
	if a.noWrap {
		return Inf
	}
	return max(10, a.rect.W-2*a.pad()-barWide)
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
		return
	}
	l := a.ed.layout(a.textWidth())
	a.s.view = Size{a.rect.W, a.rect.H}
	a.s.content = Size{a.rect.W, l.Height + 2*a.pad()}
	if a.noWrap {
		a.s.content = Size{max(a.rect.W, l.Width+2*a.pad()+barWide), l.Height + 2*a.pad() + barWide}
	}
	a.s.clampNow()
	if reveal {
		cr := a.ed.caretRect()
		x, w := 0.0, 1.0
		if a.noWrap {
			x, w = cr.X, cr.W+2*a.pad()+barWide
		}
		a.s.reveal(gfx.Rect{X: x, Y: cr.Y, W: w, H: cr.H + 2*a.pad()})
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
	a.ed.paint(p, x, y, a.Placeholder, -y, r.H-y)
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
	return acceptText(mimes)
}

// Drop inserts dropped text where it was dropped. Dropped files insert
// their paths, one per line.
func (a *TextArea) Drop(mime string, data []byte, pos gfx.Point) {
	x, y := a.textOrigin()
	a.ed.move(a.ed.fromDisplay(a.ed.lay.Index(pos.X-x, pos.Y-y)), false)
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
// field, as its context menu shows by default. Set Base.ContextMenu to
// a function that adds items of its own to these.
func (f *TextField) EditMenu() []*MenuItem { return f.ed.editMenu(f.reveal) }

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
