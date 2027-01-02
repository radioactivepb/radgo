package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// DefaultDialogWidth is the content width cap, in logical pixels, of a
// Dialog whose MaxWidth is zero.
const DefaultDialogWidth = 560

// dialogPad is the space inside a dialog's panel and dialogGap the space
// between its title, body and buttons, in logical pixels.
const (
	dialogPad = 20
	dialogGap = 16
)

// Dialog is a modal panel above the window's content: a title, a body
// and a row of buttons. Make one with NewDialog (the zero Dialog has no
// content), add its buttons with AddButton and AddCancelButton, which
// close it themselves, and show it with Root.ShowDialog. Root.Alert,
// Confirm and Prompt build and show common dialogs.
//
// A dialog taller than its window keeps the title and the buttons in
// view and scrolls the body: with the wheel, the arrow keys, Page Up and
// Page Down, and by moving the focus to a widget in it. A body that
// scrolls by itself (a ScrollView, a List, a Column with one that has Grow
// or Shrink) is made lower instead, until it is only a few lines high, and
// so is an Image with Grow or Shrink.
type Dialog struct {
	Base
	layer *Layer
	// child is the Root of the dialog's own window while it shows in one
	// (dialogwindow.go); inWindow is set while it does, or is measured
	// for one.
	child    *Root
	inWindow bool
	// OnCancel runs when the dialog is dismissed with Escape. Nil makes
	// Escape do nothing.
	OnCancel func()
	// Default is clicked by Enter when focus is not on another button.
	// AddButton sets it to the first ButtonPrimary button added.
	Default *Button
	// MaxWidth is the widest the dialog's content may be, in
	// logical pixels. Zero or negative means DefaultDialogWidth. The dialog
	// still shrinks to fit a smaller window.
	MaxWidth float64
	title    string
	row      *Flex       // the button row
	body     *ScrollView // around the body (dialogbody.go)
	bodyMode bodyMode
	defaults []dialogDefault // buttons labelled from the Root's Strings
}

// dialogDefault is a dialog button labelled from the Root's Strings, so
// SetStrings relabels it unless the app changed the label since.
type dialogDefault struct {
	b    *Button
	pick func(*Strings) string
	text string // the label last given
}

// addDefault adds a button labelled pick(table) as AddButton does, and
// remembers it for stringsChanged.
func (d *Dialog) addDefault(pick func(*Strings) string, kind ButtonKind, fn func() bool) *Button {
	str := stringsOf(d)
	t := pick(&str)
	b := d.AddButton(t, kind, fn)
	d.defaults = append(d.defaults, dialogDefault{b, pick, t})
	return b
}

// NewDialog builds a dialog with a title and a body and no buttons.
// Add them with AddButton and AddCancelButton, which place them
// right-aligned in the order added and close the dialog when clicked.
//
//	d := widget.NewDialog("Delete note?", widget.NewParagraph("This cannot be undone."))
//	d.AddCancelButton("", nil)
//	d.AddButton("Delete", widget.ButtonPrimary, func() bool { del(); return true })
//	root.ShowDialog(d)
func NewDialog(title string, body Widget) *Dialog {
	d := &Dialog{title: title}
	h := NewHeading(title)
	d.row = Row(NewSpacer())
	d.body = newDialogBody(body)
	col := Column(h, d.body, d.row).WithPadding(Pad(dialogPad)).WithGap(dialogGap)
	d.SetChildren(col)
	return d
}

// AddButton adds a button of the given kind and label after the
// dialog's other buttons and returns it. A click calls fn and then
// closes the dialog when fn returns true; a nil fn just closes it, so
// fn can return false to keep the dialog open (say, while a field is
// invalid: return ValidateAll(d) == nil). fn runs while the dialog is
// still showing; it may show another dialog and return true, and this
// one closes beneath it. When kind is ButtonPrimary and the dialog has
// no Default yet, the button becomes the Default that Enter clicks. It
// may be called before or after ShowDialog. d must come from NewDialog:
// on the zero Dialog, which has no button row, the button is returned
// but not added.
func (d *Dialog) AddButton(label string, kind ButtonKind, fn func() bool) *Button {
	b := NewButton(label, func() {
		if fn == nil || fn() {
			d.Close()
		}
	})
	b.Kind = kind
	if d.row == nil {
		return b // the zero Dialog: nowhere to put it
	}
	if kind == ButtonPrimary && d.Default == nil {
		d.Default = b
	}
	d.row.Add(b)
	return b
}

// AddCancelButton adds a button labelled label after the dialog's other
// buttons and returns it; "" labels it with the Root's Strings.Cancel
// ("Cancel" in English) when shown. A click closes the dialog
// and then calls fn, if set. When OnCancel is nil, it becomes the
// button's click, so Escape cancels the same way. d must come from
// NewDialog; on the zero Dialog the button is returned but not added,
// and OnCancel is left alone.
func (d *Dialog) AddCancelButton(label string, fn func()) *Button {
	click := func() bool {
		d.Close()
		if fn != nil {
			fn()
		}
		return false // closed already, before fn, so fn may show another dialog
	}
	var b *Button
	if label == "" {
		b = d.addDefault(func(s *Strings) string { return s.Cancel }, ButtonNormal, click)
	} else {
		b = d.AddButton(label, ButtonNormal, click)
	}
	if d.OnCancel == nil && d.row != nil {
		d.OnCancel = b.Click
	}
	return b
}

// Close removes the dialog and gives the keyboard focus back to the
// widget that had it before ShowDialog, if that is still shown. It does
// not call OnCancel, and does nothing if the dialog is not showing.
func (d *Dialog) Close() {
	if d.child != nil {
		d.closeWindow(true)
		return
	}
	r := d.Root()
	if d.layer == nil || r == nil {
		return
	}
	// Pop gives the keyboard back to where it was (Root.Pop).
	r.Pop(d.layer)
	d.layer = nil
}

// Measure returns the size the Dialog wants within c (Widget).
func (d *Dialog) Measure(c Constraints) Size {
	if d.body != nil {
		// The natural size, as if it fits; Arrange chooses.
		defer d.layBody(d.bodyMode)
		d.layBody(bodyFits)
	}
	w := d.MaxWidth
	if w <= 0 {
		w = DefaultDialogWidth
	}
	if d.inWindow { // the window is the panel: no margin around it
		s := MeasureChild(d.children[0], Constraints{MaxW: min(c.MaxW, w), MaxH: c.MaxH})
		return c.Clamp(Size{max(s.W, 320), s.H})
	}
	s := MeasureChild(d.children[0], Constraints{MaxW: min(c.MaxW-40, w), MaxH: c.MaxH - 40})
	return c.Clamp(Size{max(s.W, 320), s.H})
}

// Overflows reports that the Dialog draws outside its rectangle (Overflower).
func (d *Dialog) Overflows() bool { return true }

// Paint draws the Dialog (Widget).
func (d *Dialog) Paint(p *Painter) {
	t := p.Theme
	r := d.Bounds()
	if d.inWindow { // a plain surface: the window has the frame and shadow
		p.Fill(r, t.Surface)
		return
	}
	p.Shadow(r, 10, 18, t.Shadow)
	p.FillRound(r, 10, t.Surface)
	p.StrokeRound(r, 10, 1, t.Border)
}

// Event handles an input event for the Dialog and reports whether it used it (Widget).
func (d *Dialog) Event(e Event) bool {
	switch e := e.(type) {
	case *KeyEvent:
		if !e.Pressed {
			return false
		}
		if (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) && d.Default != nil {
			if !e.Repeat { // a held key answers one dialog, not the next
				d.Default.Click()
			}
			return true
		}
		return d.scrollBody(e)
	case *PointerEvent:
		d.scrollBody(e)
		return true // clicks on the panel itself go nowhere else
	}
	return false
}

// ShowDialog shows d centered over the content and focuses its first
// focusable widget (the default button if none comes first). Showing
// a dialog that is already showing in r does nothing; one showing in
// another window is closed there first. With DialogWindows on, it
// shows d in a window of its own (ShowDialogWindow) where it can. A
// Root without a window (NewDialogRoot) always does, and posts
// d.OnCancel when the window cannot open.
func (r *Root) ShowDialog(d *Dialog) {
	if d.child != nil {
		if d.child.dlg.owner == r {
			return
		}
		d.Close() // its window belongs to another Root
	}
	if r.windowless() {
		if r.ShowDialogWindow(d) != nil {
			r.cancelUnshown(d)
		}
		return
	}
	if r.wantsDialogWindow() && r.ShowDialogWindow(d) == nil {
		return
	}
	if d.layer != nil {
		// A second layer would orphan the first, modal and impossible
		// to close (#204).
		if o := d.Root(); o != nil && o.hasLayer(d.layer) {
			if o == r {
				return
			}
			d.Close()
		}
	}
	d.layer = &Layer{Widget: d, Center: true, Modal: true}
	d.layer.Dismiss = func() {
		if d.OnCancel != nil {
			d.OnCancel()
		}
	}
	r.Push(d.layer)
	r.setFocus(nil)
	r.moveFocus(false)
	if r.focus == nil && d.Default != nil {
		r.SetFocus(d.Default)
	}
}

// stringsChanged relabels the buttons labelled from the table.
func (d *Dialog) stringsChanged() {
	str := stringsOf(d)
	for i := range d.defaults {
		f := &d.defaults[i]
		if f.b.Text() == f.text {
			f.text = f.pick(&str)
			f.b.SetText(f.text)
		}
	}
}

func pickOK(s *Strings) string { return s.OK }

// addButtonOr adds a ButtonPrimary labelled label, or pick(table) when
// label is "".
func (d *Dialog) addButtonOr(label string, pick func(*Strings) string, fn func() bool) *Button {
	if label == "" {
		return d.addDefault(pick, ButtonPrimary, fn)
	}
	return d.AddButton(label, ButtonPrimary, fn)
}

// Prompt asks for a line of text, such as a new name: message (may be
// empty) above a field holding initial, all selected. onResult gets
// the text and true for the confirm button or Enter, or false when
// cancelled. confirm labels the confirm button ("" for the Root's
// Strings.OK). The dialog closes itself. A program with no window of
// its own uses the Root of NewDialogRoot.
func (r *Root) Prompt(title, message, initial, confirm string, onResult func(text string, ok bool)) *Dialog {
	field := NewTextField("")
	field.SetText(initial)
	field.Select(0, len(initial))
	var d *Dialog
	// done runs after the dialog closed (AddCancelButton closes first;
	// the confirm button closes here), so onResult may show another
	// dialog.
	done := func(v bool) {
		d.Close()
		if onResult != nil {
			onResult(field.Text(), v)
		}
	}
	body := Widget(field)
	if message != "" {
		body = Column(NewParagraph(message), field)
	}
	field.Label = title
	d = NewDialog(title, body)
	d.AddCancelButton("", func() { done(false) })
	d.addButtonOr(confirm, pickOK, func() bool { done(true); return false })
	r.ShowDialog(d)
	r.SetFocus(field)
	return d
}

// Alert shows a message with an OK button (the Root's Strings.OK). OK
// and Escape close it and call onOK, if set. A program with no window
// of its own uses the Root of NewDialogRoot.
func (r *Root) Alert(title, message string, onOK func()) *Dialog {
	d := NewDialog(title, NewParagraph(message))
	ok := d.addDefault(pickOK, ButtonPrimary, func() bool {
		d.Close() // before onOK, so onOK may show another dialog
		if onOK != nil {
			onOK()
		}
		return false
	})
	d.OnCancel = ok.Click
	r.ShowDialog(d)
	return d
}

// Confirm asks a yes/no question; onResult, if set, gets true for the
// confirm button and false for the cancel button or Escape. confirm and
// cancel label the buttons ("" for the Root's Strings.OK and
// Strings.Cancel). The dialog closes itself. The keyboard focus starts
// on the cancel button, so that an Enter meant for something else
// confirms nothing; Tab moves it to the confirm button. A program with
// no window of its own uses the Root of NewDialogRoot.
func (r *Root) Confirm(title, message, confirm, cancel string, onResult func(bool)) *Dialog {
	d := NewDialog(title, NewParagraph(message))
	done := func(v bool) {
		d.Close()
		if onResult != nil {
			onResult(v)
		}
	}
	d.AddCancelButton(cancel, func() { done(false) })
	d.addButtonOr(confirm, pickOK, func() bool { done(true); return false })
	r.ShowDialog(d)
	return d
}

// Dropdown shows the chosen option and opens a menu of all options when
// clicked (or with Space, Enter, or Alt+Down). Make one with
// NewDropdown. In a right-to-left layout (Base.Direction) the choice is
// at the right and the arrow at the left. A choice too wide for the box
// is cut with an ellipsis. Typing goes to the next option that starts
// with what was typed, as type-ahead in a List does: it picks the option
// while the menu is closed and highlights it while the menu shows.
// Validate and SetError show an error or warning under the box, as on a
// TextField.
type Dropdown struct {
	Button
	options []string
	sel     int
	// OnChange, if set, is called when the user picks another option,
	// from the menu or by typing. Select does not call it.
	OnChange func(index int)
	// Validate, if set, checks the chosen index (-1 or another index
	// outside the options when none is chosen), as TextField.Validate
	// checks text: nil accepts it, a FieldWarning accepts it with a
	// warning, and any other error shows under the box and makes it
	// invalid. It runs when the user picks another option (before
	// OnChange), when Select changes the choice while a message shows,
	// and on Check and ValidateAll.
	Validate func(index int) error
	// Placeholder is shown, muted, while no option is chosen, such as
	// "Choose a country"; screen readers get it as the description.
	//
	// Experimental: new in 1.5, may change in a minor release.
	Placeholder string
	menuOpen    bool       // its menu is showing
	typed       typeSearch // type-ahead while the menu is closed
	vmsg        fieldMsg   // the validation message (SetError)
	// changeHook is told of a pick before OnChange (DropdownOf).
	changeHook func(index int)
	bound      bindSlot[int] // BindSelected
}

// NewDropdown returns a dropdown with option sel chosen; a sel outside
// options shows no text, or the Placeholder, until the user picks one.
func NewDropdown(options []string, sel int, onChange func(int)) *Dropdown {
	d := &Dropdown{options: options, sel: sel, OnChange: onChange}
	d.text = d.label()
	d.SetFocusable(true)
	d.OnClick = d.open
	return d
}

func (d *Dropdown) label() string {
	if d.sel >= 0 && d.sel < len(d.options) {
		return d.options[d.sel]
	}
	return ""
}

// Selected returns the chosen index: the sel given to NewDropdown or
// Select, or the user's pick. It is not checked against the options, so
// it may be outside them (shown as no text).
func (d *Dropdown) Selected() int { return d.sel }

// Select chooses option i without calling OnChange; an i outside the
// options shows no text. While the dropdown shows a message, Validate
// (if set) runs again on the new choice.
func (d *Dropdown) Select(i int) {
	old := d.sel
	d.choose(i)
	if d.Validate != nil && d.vmsg.err != nil && i != old {
		d.SetError(d.Validate(i))
	}
}

// BindSelected keeps the chosen index and v in step until unbind: the
// dropdown chooses v's value now and whenever it changes (as Select),
// and the user's picks set v before OnChange is called. Binding again
// (or BindSelected(nil)) ends the previous binding. See Bind.
func (d *Dropdown) BindSelected(v *Value[int]) (unbind func()) {
	return d.bound.bind(v, func(i int) {
		if i != d.sel {
			d.Select(i)
		}
	})
}

// unchosen reports whether no option is chosen.
func (d *Dropdown) unchosen() bool { return d.sel < 0 || d.sel >= len(d.options) }

// choose is Select without validating.
func (d *Dropdown) choose(i int) {
	d.sel = i
	d.SetText(d.label())
}

func (d *Dropdown) open() {
	if d.root == nil {
		return // removed, by what ran before this in its OnClick
	}
	// A screen reader can click again while the menu shows.
	for _, l := range d.root.layers {
		if _, ok := l.Widget.(*menu); ok && l.Owner == Widget(d) {
			return
		}
	}
	items := make([]*MenuItem, len(d.options))
	for i, o := range d.options {
		checked := i == d.sel
		items[i] = &MenuItem{Label: o, Checked: &checked, Action: func() { d.pick(i) }}
	}
	d.menuOpen = true
	d.Invalidate()
	// Below the box, over the message under it.
	below := func() gfx.Rect {
		wr := d.WindowRect()
		return gfx.Rect{X: wr.X, Y: wr.Y - 2, W: wr.W, H: d.boxH() + 4}
	}
	r := d.Root()
	m := r.pushMenu(d, items, below(), window.PopupBelow, func() {
		d.menuOpen = false
		d.Invalidate()
	})
	r.reanchor(m.layer, d, below)
	m.typed, m.from = &typeSearch{}, d.sel
	// Start at the choice, so that Down and Up go on from it.
	if d.sel >= 0 && d.sel < len(items) {
		m.hoverTo(d.sel)
	}
}

// pick is the user choosing option i.
func (d *Dropdown) pick(i int) {
	if i == d.sel {
		return
	}
	d.choose(i)
	if d.Validate != nil {
		d.SetError(d.Validate(i))
	}
	d.bound.report(i, d.Selected, func(i int) {
		if d.changeHook != nil {
			d.changeHook(i)
		}
		if d.OnChange != nil {
			d.OnChange(i)
		}
	})
}

// Measure returns the size the Dropdown wants within c (Widget).
func (d *Dropdown) Measure(c Constraints) Size {
	th := d.Theme()
	f := th.Body()
	w := 0.0
	for _, o := range d.options {
		w = max(w, f.Advance(o))
	}
	if d.Placeholder != "" {
		w = max(w, f.Advance(d.Placeholder))
	}
	return c.Clamp(Size{w + 2*th.Padding + 22, th.ControlHeight + d.vmsg.height(th)})
}

// Paint draws the Dropdown (Widget).
func (d *Dropdown) Paint(p *Painter) {
	th := p.Theme
	saved := d.lay
	d.lay = nil
	choice := d.text
	d.text = ""
	box := d.Bounds()
	box.H = d.boxH()
	d.Button.paintIn(p, box)
	d.text = choice
	d.lay = saved
	col := th.Text
	if d.Disabled() {
		col = th.TextDisabled
	} else if c, ok := d.vmsg.color(th); ok {
		p.StrokeRound(box, th.Radius, th.BorderWidth, c)
	}
	d.vmsg.paint(p, &d.Base, box.H, th.Padding)
	y := (box.H - th.Body().Metrics().LineHeight()) / 2
	shown := d.text
	if d.unchosen() {
		shown = d.Placeholder
		if !d.Disabled() {
			col = th.TextMuted
		}
	}
	// A choice too wide for the box ends in an ellipsis before the arrow.
	lay := th.Body().Layout(shown, text.Options{Align: text.AlignLeft, MaxWidth: max(1, d.rect.W-2*th.Padding-9), Truncate: true})
	tx, cx := th.Padding, d.rect.W-th.Padding-3
	if d.rtl() {
		// The choice at the right (the start), the arrow at the left.
		tx, cx = d.rect.W-th.Padding-th.Body().Advance(lay.Text), th.Padding+3
	}
	p.DrawLayout(lay, tx, y, col)
	p.Chevron(cx, box.H/2, 8, 1, 1.5, th.TextMuted)
}

// Event handles an input event for the Dropdown and reports whether it used it (Widget).
func (d *Dropdown) Event(e Event) bool {
	switch e := e.(type) {
	case *KeyEvent:
		if e.Pressed && e.Key == window.KeyDown && e.Mods.Has(window.ModAlt) {
			d.open()
			return true
		}
		if e.Pressed && e.Key == window.KeySpace && d.typed.typingAhead(d.Root()) {
			return true // part of the search: its TextEvent follows
		}
	case *TextEvent:
		if d.Disabled() {
			return false
		}
		i := d.typed.next(d.Root(), e.Text, len(d.options), d.sel,
			func(i int) string { return d.options[i] }, nil)
		if i < 0 {
			return false
		}
		d.pick(i)
		return true
	case *FocusEvent:
		if !e.Focused {
			d.typed = typeSearch{}
		}
	}
	return d.Button.Event(e)
}
