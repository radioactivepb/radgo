package widget

import (
	"math"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// The suggestion list of a TextField (TextField.Suggest), which
// ComboBox also uses (#193).

// Suggestion is one entry of a TextField's suggestion list
// (TextField.Suggest).
type Suggestion struct {
	// Text is what the row shows and screen readers read.
	Text string
	// Detail, if set, is shown muted at the end of the row (a path's
	// folder, an emoji's name, a person's address).
	Detail string
	// Insert is what picking the suggestion puts in the field; empty
	// means Text. See TextField.OnSuggestion for a field that takes
	// nothing.
	Insert string
	// Start and End are the byte range of the field's text that Insert
	// replaces, such as the word at the caret for a mention or a tag.
	// When both are 0 it replaces the whole text. The range is clamped
	// to the text.
	Start, End int
}

const (
	// maxSuggestions bounds the suggestions a list keeps from Suggest
	// (more are dropped; a ComboBox's list of every item is whole) and
	// the rows of a longer list that screen readers get at a time.
	maxSuggestions = 500
	// suggestRows is how many rows the list shows before it scrolls.
	suggestRows = 8
	// suggestKey is the accessible key of suggestion 0; the field's
	// buttons use the small keys below it.
	suggestKey = 1 << 16
)

// suggestState is a TextField's suggestion list.
type suggestState struct {
	items []Suggestion
	sel   int // the highlighted row, or -1
	top   int // the first row shown
	shown int // the rows the list had room for at its last Arrange
	// scroll is the touchpad movement in pixels that is not yet a
	// whole row.
	scroll float64
	pop    *suggestPopup
	layer  *Layer
	root   *Root // the Root the layer is pushed on
	// rest is where the pointer was when the list was last shown: a
	// row is highlighted only once the pointer moves away from it, so
	// a list that opens under a resting pointer highlights nothing.
	rest    gfx.Point
	resting bool // the pointer has not moved since the list was shown
	// quiet is set while the field changes its own text (SetText,
	// Replace, a pick), which asks for no suggestions.
	quiet bool
}

// suggestOpen reports whether the field's suggestion list shows.
func (f *TextField) suggestOpen() bool { return f.sug.layer != nil }

// suggestEdited asks Suggest again after the user changed the text
// of the focused field, and shows the answer (or closes the list on
// none).
func (f *TextField) suggestEdited() {
	if f.sug.quiet || f.Suggest == nil || !f.focused || f.ed.readOnly {
		return
	}
	f.querySuggest()
}

// querySuggest calls Suggest for the text and caret and shows the
// result, closing the list when it is empty.
func (f *TextField) querySuggest() {
	if f.Suggest == nil || f.ed.password {
		f.closeSuggest()
		return
	}
	items := f.Suggest(f.ed.text, f.ed.caret)
	if f.combo == nil && len(items) > maxSuggestions {
		items = items[:maxSuggestions]
	}
	f.showSuggest(items, -1)
}

// showSuggest shows items with row sel highlighted (-1 for none), or
// closes the list for none. Only a focused field in a Root shows one.
func (f *TextField) showSuggest(items []Suggestion, sel int) {
	r := f.root
	if len(items) == 0 || r == nil || !f.focused || f.ed.readOnly || f.ed.password {
		f.closeSuggest()
		return
	}
	s := &f.sug
	s.items = items
	s.top, s.scroll, s.shown = 0, 0, 0
	s.setSel(max(-1, min(sel, len(items)-1)))
	s.rest, s.resting = r.Pointer(), true
	if s.layer == nil {
		s.pop = &suggestPopup{f: f}
		// An overlay inside the window: it never takes the keyboard,
		// so typing stays in the field, even where popups are windows
		// of their own that grab it (Wayland).
		s.layer = &Layer{Widget: s.pop, Anchor: f.boxRect(), Side: window.PopupBelow, Owner: f, Overlay: true,
			follow: f.boxRect} // the field may scroll or move with the list open
		s.root = r
		r.Push(s.layer)
	} else {
		s.layer.Anchor = f.boxRect()
		s.pop.Relayout()
		s.pop.Invalidate()
	}
	f.accessChanged()
}

// boxRect is the field's box in window coordinates: what the list
// hangs from.
func (f *TextField) boxRect() gfx.Rect {
	w := f.WindowRect()
	if f.root != nil && f.Theme() != nil {
		w.H = f.boxH()
	}
	return w
}

// closeSuggest hides the suggestion list, if it shows.
func (f *TextField) closeSuggest() {
	s := &f.sug
	if s.layer == nil {
		return
	}
	l, r := s.layer, s.root
	s.layer, s.pop, s.items, s.sel, s.root = nil, nil, nil, -1, nil
	r.Pop(l)
	f.accessChanged()
}

// detachHook closes the suggestion list of a field leaving the tree.
func (f *TextField) detachHook() { f.closeSuggest() }

// setSel highlights row i (-1 for none) and scrolls it into view.
func (s *suggestState) setSel(i int) {
	s.sel = i
	if i < 0 {
		return
	}
	n := suggestRows
	if s.shown > 0 { // else not laid out yet: Arrange looks again
		n = s.pop.rows()
	}
	if i < s.top {
		s.top = i
	} else if i >= s.top+n {
		s.top = i - n + 1
	}
	if s.pop != nil {
		s.pop.Invalidate()
	}
}

// pickSuggest closes the list and puts suggestion i into the field, as
// a user edit (one undo step, OnChange called), with the caret after
// it, unless OnSuggestion keeps the text as it is.
func (f *TextField) pickSuggest(i int) {
	s := &f.sug
	if i < 0 || i >= len(s.items) {
		return
	}
	it := s.items[i]
	f.closeSuggest()
	if f.OnSuggestion != nil {
		if !f.OnSuggestion(it) || f.ed.readOnly {
			return
		}
		// A list OnSuggestion opened holds ranges of the text as it
		// was before the insertion.
		f.closeSuggest()
	}
	ins := it.Insert
	if ins == "" {
		ins = it.Text
	}
	ins = oneLine(ins)
	n := len(f.ed.text)
	a, b := max(0, min(it.Start, n)), max(0, min(it.End, n))
	if it.Start == 0 && it.End == 0 {
		b = n
	}
	a, b = f.ed.snap(min(a, b)), f.ed.snap(max(a, b))
	s.quiet = true
	f.ed.replace(a, b, ins, kindNone)
	s.quiet = false
	// MaxLength may have cut what went in: the caret goes after what
	// did.
	end := min(a+len(ins), len(f.ed.text))
	if len(f.ed.text) != n-(b-a)+len(ins) {
		end = max(a, len(f.ed.text)-(n-b))
	}
	f.ed.caret, f.ed.anchor = f.ed.snap(end), f.ed.snap(end)
	f.ed.resetBlink()
	f.reveal()
	f.Invalidate()
	f.accessChanged()
}

// suggestKey handles the list's keys before the field's own, and
// reports whether it used e: Down or Alt+Down opens the list; while it
// shows, Up and Down (Page Up and Page Down by a page) move the
// highlight, Enter puts the highlighted suggestion in, and Escape
// closes the list.
func (f *TextField) suggestKeyEvent(e *KeyEvent) bool {
	if f.Suggest == nil || !e.Pressed || f.ed.readOnly || f.ed.password {
		return false
	}
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	s := &f.sug
	if !f.suggestOpen() {
		if e.Key == window.KeyDown && (m == 0 || m == window.ModAlt) {
			if c := f.combo; c != nil {
				c.Open() // every item, not only those that match
			} else {
				f.querySuggest()
			}
			if f.suggestOpen() && m == 0 && s.sel < 0 {
				s.setSel(0)
				f.accessChanged()
			}
			return f.suggestOpen()
		}
		return false
	}
	n := len(s.items)
	switch {
	case e.Key == window.KeyEscape && m == 0:
		f.closeSuggest()
	case e.Key == window.KeyUp && m == window.ModAlt:
		f.closeSuggest()
	case e.Key == window.KeyDown && m == 0:
		s.setSel(min(s.sel+1, n-1))
	case e.Key == window.KeyUp && m == 0:
		s.setSel(max(s.sel-1, -1))
	case e.Key == window.KeyPageDown && m == 0:
		s.setSel(min(max(s.sel, 0)+max(1, s.pop.rows()-1), n-1))
	case e.Key == window.KeyPageUp && m == 0:
		s.setSel(max(s.sel-max(1, s.pop.rows()-1), 0))
	case (e.Key == window.KeyEnter || e.Key == window.KeyKPEnter) && m == 0 && s.sel >= 0:
		f.pickSuggest(s.sel)
	default:
		return false
	}
	f.accessChanged()
	return true
}

// accessSuggest adds the suggestions to the field's node: the field
// is a combo box, expanded while the list shows, whose rows are list
// items, and the highlighted row is the active descendant, which
// adapters see as the focus moving to it while the keyboard stays in
// the field.
func (f *TextField) accessSuggest(c *AccessContext) {
	if f.Suggest == nil || f.ed.revealed || f.ed.password {
		return
	}
	c.Node.Role = a11y.RoleComboBox
	c.Node.States |= a11y.Expandable | a11y.HasPopup
	s := &f.sug
	if !f.suggestOpen() {
		return
	}
	c.Node.States |= a11y.Expanded
	var pr gfx.Rect
	if p := s.pop; p != nil && p.root != nil {
		pr = p.WindowRect()
	}
	fr := f.WindowRect()
	rows := suggestRows
	if s.pop != nil {
		rows = s.pop.rows()
	}
	// A long list is described in a window around what shows: a node
	// each for thousands of items, rebuilt at every move, is too slow.
	lo := max(0, min(max(s.top, s.sel)-maxSuggestions/2, len(s.items)-maxSuggestions))
	for i := lo; i < min(len(s.items), lo+maxSuggestions); i++ {
		it := s.items[i]
		var b gfx.Rect
		if k := i - s.top; k >= 0 && k < rows && !pr.Empty() {
			rh := s.pop.rowH()
			b = gfx.Rect{X: pr.X - fr.X, Y: pr.Y - fr.Y + suggestPad + float64(k)*rh, W: pr.W, H: rh}
		}
		v := c.Virtual(suggestKey+i, b)
		v.Role = a11y.RoleListItem
		v.Name = it.Text
		v.Description = it.Detail
		v.States |= a11y.Selectable
		v.Actions = []a11y.Action{a11y.Click}
		if i == s.sel {
			v.States |= a11y.Selected
		}
	}
	if s.sel >= 0 {
		c.FocusVirtual(suggestKey + s.sel)
	}
}

// accessSuggestRequest picks suggestion key-suggestKey on a click.
func (f *TextField) accessSuggestRequest(key int, r a11y.Request) bool {
	i := key - suggestKey
	if i < 0 || i >= len(f.sug.items) || r.Kind != a11y.DoAction || (r.Action != a11y.Click && r.Action != a11y.Focus) {
		return false
	}
	if r.Action == a11y.Focus {
		f.sug.setSel(i)
	} else {
		f.pickSuggest(i)
	}
	f.accessChanged()
	return true
}

// suggestPad is the list's inner padding, above and below the rows.
const suggestPad = 4.0

// suggestPopup draws a TextField's suggestions under it. It takes no
// focus: the keyboard stays in the field.
type suggestPopup struct {
	Base
	f *TextField
}

// keepsFocus says a click on the list leaves the focus in the field.
func (p *suggestPopup) keepsFocus() bool { return true }

func (p *suggestPopup) rowH() float64 {
	if t := p.Theme(); t != nil {
		return t.ControlHeight
	}
	return 30
}

// rows is how many rows show: suggestRows, or what the list had room
// for at its last layout.
func (p *suggestPopup) rows() int {
	if p.rect.H <= 0 {
		return suggestRows
	}
	return max(1, min(suggestRows, int((p.rect.H-2*suggestPad)/p.rowH()+1e-6)))
}

// Measure returns the size the list wants within c (Widget): as wide
// as the field's box (at least 160), and as tall as its rows, up to
// suggestRows and to what fits below or above the field, so that it
// lies over neither the field nor the window's edge.
func (p *suggestPopup) Measure(c Constraints) Size {
	n := min(len(p.f.sug.items), suggestRows)
	if r := p.f.sug.root; r != nil {
		a, win := p.f.boxRect(), r.windowRect()
		room := max(win.H-(a.Y+a.H), a.Y)
		n = min(n, max(1, int((room-2*suggestPad)/p.rowH()+1e-6)))
	}
	w := max(160, p.f.rect.W)
	return c.Clamp(Size{w, float64(n)*p.rowH() + 2*suggestPad})
}

// Arrange keeps the highlighted row in view when the room for rows
// changes (Widget).
func (p *suggestPopup) Arrange() {
	s := &p.f.sug
	n := p.rows()
	if n != s.shown {
		s.shown = n
		s.top = max(0, min(s.top, len(s.items)-n))
		s.setSel(s.sel)
	}
}

// Overflows reports that the list's shadow is outside it (Overflower).
func (p *suggestPopup) Overflows() bool { return true }

// Access leaves the list out of the tree: the field's node holds its
// rows (TextField.accessSuggest).
func (p *suggestPopup) Access(c *AccessContext) { c.Node.Role = a11y.RoleNone }

// rowAt returns the row at p (the list's coordinates), or -1.
func (p *suggestPopup) rowAt(pt gfx.Point) int {
	s := &p.f.sug
	if pt.X < 0 || pt.X >= p.rect.W || pt.Y < suggestPad {
		return -1
	}
	i := s.top + int((pt.Y-suggestPad)/p.rowH())
	if i >= len(s.items) || i >= s.top+p.rows() {
		return -1
	}
	return i
}

// Paint draws the list (Widget).
func (p *suggestPopup) Paint(pt *Painter) {
	t := pt.Theme
	s := &p.f.sug
	r := p.Bounds()
	pt.Shadow(r, 6, 12, t.Shadow)
	pt.FillRound(r, t.Radius, t.Surface)
	pt.StrokeRound(r, t.Radius, 1, t.Border)
	face := t.Body()
	rh := p.rowH()
	rtl := pt.Direction() == DirRTL
	pt.Save()
	pt.Clip(r.Inset(1))
	defer pt.Restore()
	for k := 0; k < p.rows() && s.top+k < len(s.items); k++ {
		i := s.top + k
		it := s.items[i]
		row := gfx.Rect{X: 2, Y: suggestPad + float64(k)*rh, W: r.W - 4, H: rh}
		col := t.Text
		if i == s.sel {
			pt.FillRound(row, t.Radius, t.Selection)
			col = t.SelectionText
		}
		pad := t.Padding
		avail := row.W - 2*pad
		if it.Detail != "" {
			lay := face.Layout(it.Detail, text.Options{MaxWidth: max(1, avail/2), Truncate: true, Align: text.AlignLeft})
			dc := t.TextMuted
			if i == s.sel {
				dc = col
			}
			x := row.X + row.W - pad - lay.Width
			if rtl {
				x = row.X + pad
			}
			pt.DrawLayout(lay, x, row.Y+(rh-lay.Height)/2, dc)
			avail -= lay.Width + pad
		}
		al := text.AlignLeft
		x := row.X + pad
		if rtl {
			al = text.AlignRight
			x = row.X + row.W - pad - max(1, avail)
		}
		lay := face.Layout(it.Text, text.Options{MaxWidth: max(1, avail), Truncate: true, Align: al})
		pt.DrawLayout(lay, x, row.Y+(rh-lay.Height)/2, col)
	}
}

// Event highlights the row under the pointer once the pointer moves,
// picks one on a left click and scrolls with the wheel (Widget). A list
// that opens under a pointer that does not move highlights nothing, so
// Enter still takes the typed text.
func (p *suggestPopup) Event(e Event) bool {
	pe, ok := e.(*PointerEvent)
	if !ok {
		return false
	}
	s := &p.f.sug
	switch pe.Kind {
	case PointerMove:
		if r := s.root; s.resting && r != nil && r.Pointer() == s.rest {
			return true // the list opened under a resting pointer
		}
		s.resting = false
		if i := p.rowAt(pe.Pos); i >= 0 && i != s.sel {
			s.setSel(i)
			p.f.accessChanged()
		}
	case PointerDown:
		if i := p.rowAt(pe.Pos); i >= 0 && pe.Button == window.ButtonLeft {
			p.f.pickSuggest(i)
		}
	case PointerScroll:
		p.scroll(pe)
	}
	return true
}

// scroll moves the list by the vertical part of a scroll, as in a List:
// a row for each step of a wheel, while the small steps of a touchpad
// add up until they make a row.
func (p *suggestPopup) scroll(pe *PointerEvent) {
	s := &p.f.sug
	last := len(s.items) - p.rows() // the highest first row
	if last <= 0 || pe.Scroll.Y == 0 {
		return
	}
	d := 1
	if pe.Scroll.Y < 0 {
		d = -1
	}
	if pe.Precise {
		rh := p.rowH()
		s.scroll += pe.Scroll.Y * 10 // the window reports touchpad pixels / 10
		rows := math.Trunc(s.scroll / rh)
		s.scroll -= rows * rh
		d = int(max(-float64(last), min(rows, float64(last))))
	}
	top := max(0, min(s.top+d, last))
	if top == 0 && s.scroll < 0 || top == last && s.scroll > 0 {
		s.scroll = 0 // at an end: a turn back counts at once
	}
	if top != s.top {
		s.top = top
		p.Invalidate()
	}
}
