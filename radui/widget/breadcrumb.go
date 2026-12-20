package widget

import (
	"strings"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/widget/internal/icons"
	"git.radon.win/radon/radgo/radui/window"
)

// crumbMoreIcon is the three dots of a Breadcrumb's more button.
var crumbMoreIcon = fromIcons(icons.More)

// Breadcrumb is a path bar: the segments of a location ("Home",
// "Documents", "Taxes") side by side with arrows between them, the last
// one, the current location, in bold. Clicking a segment calls OnSelect
// with its index; the application navigates and calls SetSegments with
// the new path. A file manager, a settings page or a document outline
// uses one above its content.
//
// When the segments do not fit, the first ones are folded into a "more"
// button at the start that lists them in a menu, nearest first; the
// last segment always shows, truncated if need be.
//
// With Editable set the bar is also a location field: a click in the
// empty part after the segments, Primary+L while the bar has the focus,
// or Edit, replaces the segments with a text field holding EditText.
// Enter calls OnSubmit with the text; Escape, or moving the focus away,
// goes back to the segments without calling it. Bind the app's own
// location shortcut (Primary+L) to Edit to reach it from anywhere.
//
// Keyboard: the bar is one Tab stop. Left and Right move between the
// segments (and the more button), Home and End go to the first and the
// last; Space or Enter picks the one under the keyboard cursor, or
// opens the more menu.
//
// In a right-to-left layout (Base.Direction) the bar is the mirror
// image: the first segment is at the right, the arrows point left, and
// Left and Right follow what is on screen.
//
// Assistive technologies see a group holding a link per visible segment
// and the more button; while editing, the text field.
//
// Make one with NewBreadcrumb; the zero Breadcrumb is not usable.
type Breadcrumb struct {
	Base
	// OnSelect is called with the index of the segment the user picked,
	// by a click, the keyboard or the more menu; the last segment
	// included, so the app may reload the current location.
	OnSelect func(i int)
	// Editable lets the user switch the bar to a text field; see the
	// type's doc.
	Editable bool
	// EditText returns the text the field starts with, selected; nil
	// joins the segments with "/". A file manager returns the folder's
	// real path.
	EditText func() string
	// OnSubmit is called with the field's text when the user presses
	// Enter in it, after the bar has gone back to its segments.
	OnSubmit func(text string)
	// MoreLabel names the more button for assistive technologies; ""
	// means "More".
	MoreLabel string
	// EditLabel names the text field (Edit) for assistive
	// technologies; "" takes the bar's own name (Label, or the label a
	// Form gave it), else Strings.Location ("Location").
	EditLabel string

	segs    []crumb
	cursor  int // keyboard cursor: a segment, or crumbMore
	hover   int // the item under the pointer, crumbNone or crumbEmpty
	press   int // the item pressed
	first   int // the first segment shown; those before are in the more menu
	xs      []gfx.Rect
	moreR   gfx.Rect // left to right, like xs
	field   *TextField
	menuOn  bool
	closeMn func()
}

type crumb struct {
	text string
	icon Icon
	lay  *text.Layout // natural width, in the segment's font
}

// Breadcrumb items other than segments.
const (
	crumbNone  = -3 // nothing
	crumbEmpty = -2 // the empty part after the segments
	crumbMore  = -1 // the more button
)

// Breadcrumb metrics, in logical pixels.
const (
	crumbSep  = 16  // the arrow between two segments
	crumbIcon = 16  // a segment's icon
	crumbMaxW = 240 // the widest a segment other than the last is laid out
)

// NewBreadcrumb returns a bar showing segments, the last one current.
func NewBreadcrumb(segments ...string) *Breadcrumb {
	b := &Breadcrumb{hover: crumbNone, press: crumbNone}
	b.SetFocusable(true)
	b.SetSegments(segments...)
	return b
}

// Segments returns a copy of the segments.
func (b *Breadcrumb) Segments() []string {
	out := make([]string, len(b.segs))
	for i, s := range b.segs {
		out[i] = s.text
	}
	return out
}

// SetSegments replaces the segments, the last one current, and moves the
// keyboard cursor to it. Icons set with SetIcon are dropped. A bar that
// is editing stays in its field.
func (b *Breadcrumb) SetSegments(segments ...string) {
	b.segs = b.segs[:0]
	for _, s := range segments {
		b.segs = append(b.segs, crumb{text: s})
	}
	b.cursor = len(b.segs) - 1
	b.hover, b.press = crumbNone, crumbNone
	if b.closeMn != nil {
		b.closeMn() // its items name the old segments
	}
	b.changed()
}

// SetIcon sets the icon drawn before segment i's text, such as a home
// or drive icon on the first one; nil removes it. An i outside the
// segments does nothing.
func (b *Breadcrumb) SetIcon(i int, ic Icon) {
	if i >= 0 && i < len(b.segs) {
		b.segs[i].icon = ic
		b.changed()
	}
}

func (b *Breadcrumb) changed() {
	b.Relayout()
	b.Invalidate()
	b.accessChanged()
}

// Editing reports whether the bar shows its text field.
func (b *Breadcrumb) Editing() bool { return b.field != nil }

// Edit switches an Editable bar to its text field, holding EditText
// with all of it selected, and gives the field the focus. It does
// nothing when the bar is not Editable, is disabled or is editing
// already. Called before the bar is in a window, it starts the bar in
// its field; the field takes the focus when the user tabs to it or the
// bar is given the focus.
func (b *Breadcrumb) Edit() {
	if !b.Editable || b.field != nil || b.Disabled() {
		return
	}
	s := strings.Join(b.Segments(), "/")
	if b.EditText != nil {
		s = b.EditText()
	}
	f := NewTextField("")
	f.Label = b.editName()
	f.SetText(s)
	f.Select(0, len(s))
	f.OnSubmit = func(s string) {
		if b.field != f {
			return
		}
		b.stopEdit(true)
		if b.OnSubmit != nil {
			b.OnSubmit(s)
		}
	}
	f.keyHook = func(e *KeyEvent) bool {
		if e.Key == window.KeyEscape && b.field == f {
			if e.Pressed {
				b.stopEdit(true)
			}
			return true
		}
		return false
	}
	f.focusHook = func(focused bool) {
		// The focus went elsewhere: back to the segments, leaving the
		// focus where the user put it. A menu the field opened (its
		// context menu) is part of editing; the focus comes back.
		if !focused && b.field == f && !b.opened(f) {
			b.stopEdit(false)
		}
	}
	if b.closeMn != nil {
		b.closeMn()
	}
	b.field = f
	b.Add(f)
	// While editing the field is the Tab stop, not the bar, and focus
	// given to the bar goes on to the field (Event). So the field can
	// take the keyboard even when Edit ran before the bar was in a
	// window, or the bar was moved to another tree while editing.
	b.SetFocusable(false)
	b.accessChanged()
	b.Invalidate()
	f.Focus()
}

// opened reports whether a layer opened by w, or a widget inside it, is
// showing. Root.Push adds the layer before the focus moves into it.
func (b *Breadcrumb) opened(w Widget) bool {
	r := b.root
	if r == nil {
		return false
	}
	for _, l := range r.layers {
		for o := l.Owner; o != nil; o = o.WidgetBase().parent {
			if o == w {
				return true
			}
		}
	}
	return false
}

// CancelEdit goes back from the text field to the segments without
// calling OnSubmit. The bar keeps the focus if its field had it.
func (b *Breadcrumb) CancelEdit() {
	if b.field != nil {
		b.stopEdit(b.root != nil && b.root.focus == b.field)
	}
}

// stopEdit drops the field; refocus gives the focus to the bar first,
// so the field does not leave the tree holding it.
func (b *Breadcrumb) stopEdit(refocus bool) {
	f := b.field
	if f == nil {
		return
	}
	b.field = nil
	b.SetFocusable(true)
	if refocus {
		b.Focus()
	}
	b.Remove(f)
	b.accessChanged()
	b.Invalidate()
}

// ThemeChanged drops the cached segment layouts.
func (b *Breadcrumb) ThemeChanged() {
	for i := range b.segs {
		b.segs[i].lay = nil
	}
}

func (b *Breadcrumb) face(i int) *text.Face {
	t := b.Theme()
	if i == len(b.segs)-1 {
		return t.Face(Bold, 0)
	}
	return t.Body()
}

func (b *Breadcrumb) layout(i int) *text.Layout {
	if b.segs[i].lay == nil {
		b.segs[i].lay = b.face(i).Layout(b.segs[i].text, text.Options{})
	}
	return b.segs[i].lay
}

func (b *Breadcrumb) segPad() float64 { return max(4, b.Theme().Padding*0.6) }

// natural is segment i's width before truncation.
func (b *Breadcrumb) natural(i int) float64 {
	w := b.layout(i).Width + 2*b.segPad()
	if b.segs[i].icon != nil {
		w += crumbIcon
		if b.segs[i].text != "" {
			w += 6
		}
	}
	if i < len(b.segs)-1 {
		w = min(w, crumbMaxW)
	}
	return w
}

func (b *Breadcrumb) moreW() float64 { return b.Theme().ControlHeight }

// Measure is one control height tall and as wide as every segment.
func (b *Breadcrumb) Measure(c Constraints) Size {
	w := 0.0
	for i := range b.segs {
		w += b.natural(i)
		if i > 0 {
			w += crumbSep
		}
	}
	return c.Clamp(Size{w, b.Theme().ControlHeight})
}

// Arrange folds the first segments into the more button until the rest
// fit, and places the field when editing.
func (b *Breadcrumb) Arrange() {
	if b.field != nil {
		b.field.SetRect(b.Bounds())
	}
	n := len(b.segs)
	W := b.rect.W
	ws := make([]float64, n)
	total := 0.0
	for i := range b.segs {
		ws[i] = b.natural(i)
		total += ws[i]
	}
	total += float64(max(0, n-1)) * crumbSep
	b.first = 0
	if total > W && n > 1 {
		// Fold segments 0..k-1: the rest plus the more button and its
		// arrow must fit. At worst only the last segment shows.
		b.first = n - 1
		rest := total
		for k := 1; k < n; k++ {
			rest -= ws[k-1] + crumbSep
			if b.moreW()+crumbSep+rest <= W {
				b.first = k
				break
			}
		}
	}
	b.xs = b.xs[:0]
	x := 0.0
	b.moreR = gfx.Rect{}
	if b.first > 0 {
		b.moreR = gfx.Rect{W: b.moreW(), H: b.rect.H}
		x = b.moreR.W + crumbSep
	}
	for i := 0; i < n; i++ {
		if i < b.first {
			b.xs = append(b.xs, gfx.Rect{})
			continue
		}
		w := ws[i]
		if i == n-1 {
			w = max(0, min(w, W-x))
		}
		b.xs = append(b.xs, gfx.Rect{X: x, W: w, H: b.rect.H})
		x += w + crumbSep
	}
}

func (b *Breadcrumb) mirror(r gfx.Rect) gfx.Rect {
	if b.rtl() {
		return mirrorX(r, b.rect.W)
	}
	return r
}

// itemRect is item i's rectangle in local coordinates: a segment, or
// the more button.
func (b *Breadcrumb) itemRect(i int) gfx.Rect {
	switch {
	case i == crumbMore:
		return b.mirror(b.moreR)
	case i >= b.first && i < len(b.xs):
		return b.mirror(b.xs[i])
	}
	return gfx.Rect{}
}

// itemAt returns the item at p.
func (b *Breadcrumb) itemAt(p gfx.Point) int {
	if p.Y < 0 || p.Y >= b.rect.H || p.X < 0 || p.X >= b.rect.W {
		return crumbNone
	}
	if b.first > 0 && contains(b.itemRect(crumbMore), p) {
		return crumbMore
	}
	for i := b.first; i < len(b.xs); i++ {
		if contains(b.itemRect(i), p) {
			return i
		}
	}
	if n := len(b.xs); n > 0 {
		end := b.xs[n-1].X + b.xs[n-1].W
		lx := p.X
		if b.rtl() {
			lx = b.rect.W - p.X
		}
		if lx >= end+4 {
			return crumbEmpty
		}
	} else {
		return crumbEmpty
	}
	return crumbNone
}

// items returns what the keyboard cursor moves over, in order.
func (b *Breadcrumb) items() []int {
	var out []int
	if b.first > 0 {
		out = append(out, crumbMore)
	}
	for i := b.first; i < len(b.segs); i++ {
		out = append(out, i)
	}
	return out
}

// cursorItem is the cursor as an item: a folded segment is under the
// more button.
func (b *Breadcrumb) cursorItem() int {
	switch {
	case len(b.segs) == 0:
		return crumbNone
	case b.cursor == crumbMore && b.first == 0:
		return 0
	case b.cursor >= 0 && b.cursor < b.first:
		return crumbMore
	}
	return b.cursor
}

// Cursor is a text cursor over the empty part of an Editable bar, where
// a click starts editing (Cursorer).
func (b *Breadcrumb) Cursor() window.Cursor {
	if b.Editable && b.field == nil && b.hover == crumbEmpty {
		return window.CursorText
	}
	return window.CursorDefault
}

// PaintsHover reports that the bar paints its hover state.
func (b *Breadcrumb) PaintsHover() bool { return true }

// Overflows is true: the focus ring is drawn just outside a segment at
// either end.
func (b *Breadcrumb) Overflows() bool { return true }

// Paint draws the segments, the arrows between them, the more button
// and the hover, press and focus marks. An editing bar draws nothing:
// its field covers it.
func (b *Breadcrumb) Paint(p *Painter) {
	if b.field != nil {
		return
	}
	t := p.Theme
	h := b.rect.H
	dis := b.Disabled()
	ring := b.focused && b.Root().WindowFocused()
	cur := b.cursorItem()
	face := func(i int) {
		r := b.itemRect(i).Inset(2)
		r.X -= 2
		r.W += 4
		switch {
		case dis:
		case b.press == i && b.hovered && b.hover == i, i == crumbMore && b.menuOn:
			p.FillRound(r, t.Radius, t.ControlPress)
		case b.hover == i:
			p.FillRound(r, t.Radius, t.Hover)
		}
		if ring && i == cur {
			p.FocusRing(r, t.Radius)
		}
	}
	dir := 0 // arrows point along the reading direction
	if b.rtl() {
		dir = 2
	}
	sepCol := t.TextMuted
	if dis {
		sepCol = t.TextDisabled
	}
	if b.first > 0 {
		face(crumbMore)
		mr := b.itemRect(crumbMore)
		col := t.TextMuted
		if dis {
			col = t.TextDisabled
		}
		crumbMoreIcon(p, gfx.Rect{X: mr.X + (mr.W-16)/2, Y: (h - 16) / 2, W: 16, H: 16}, col)
		sx := b.mirror(gfx.Rect{X: b.moreR.X + b.moreR.W, W: crumbSep}).X
		p.Chevron(sx+crumbSep/2, h/2, 8, dir, 1.4, sepCol)
	}
	last := len(b.segs) - 1
	for i := b.first; i <= last && i < len(b.xs); i++ {
		lr := b.xs[i]
		if lr.W <= 0 {
			continue
		}
		face(i)
		col := t.TextMuted
		switch {
		case dis:
			col = t.TextDisabled
		case i == last || b.hover == i:
			col = t.Text
		}
		x := lr.X + b.segPad()
		if ic := b.segs[i].icon; ic != nil {
			ic(p, b.mirror(gfx.Rect{X: x, Y: (h - crumbIcon) / 2, W: crumbIcon, H: crumbIcon}), col)
			x += crumbIcon + 6
		}
		l := b.layout(i)
		if avail := lr.X + lr.W - b.segPad() - x; l.Width > avail+0.5 {
			l = b.face(i).Layout(b.segs[i].text, text.Options{MaxWidth: max(1, avail), Truncate: true})
		}
		p.Save()
		p.Clip(b.mirror(lr))
		p.DrawLayout(l, b.mirror(gfx.Rect{X: x, W: l.Width}).X, (h-l.Height)/2, col)
		p.Restore()
		if i < last {
			sx := b.mirror(gfx.Rect{X: lr.X + lr.W, W: crumbSep}).X
			p.Chevron(sx+crumbSep/2, h/2, 8, dir, 1.4, sepCol)
		}
	}
}

// Event handles hover, clicks and the keyboard.
func (b *Breadcrumb) Event(e Event) bool {
	if fe, ok := e.(*FocusEvent); ok && fe.Focused && b.field != nil {
		b.field.Focus() // editing: the field takes the keyboard
		return true
	}
	if b.field != nil {
		return false // the field's events, and whatever it leaves
	}
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter, PointerLeave:
			i := crumbNone
			if e.Kind != PointerLeave {
				i = b.itemAt(e.Pos)
			}
			if i != b.hover {
				b.hover = i
				b.Invalidate()
				if r := b.Root(); r != nil && b.Editable {
					r.CursorChanged() // a text cursor over the empty part
				}
			}
		case PointerDown:
			if e.Button != window.ButtonLeft {
				return false
			}
			b.press = b.itemAt(e.Pos)
			b.Invalidate()
			return b.press != crumbNone
		case PointerCancel:
			b.press = crumbNone
			b.Invalidate()
		case PointerUp:
			if e.Button != window.ButtonLeft || b.press == crumbNone {
				return false
			}
			i := b.press
			b.press = crumbNone
			b.Invalidate()
			if b.itemAt(e.Pos) == i {
				b.activate(i)
			}
			return true
		}
	case *KeyEvent:
		if !e.Pressed || !b.focused {
			return false
		}
		if e.Shortcut(window.ModPrimary, window.KeyL) && b.Editable {
			b.Edit()
			return true
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		if m != 0 {
			return false
		}
		items := b.items()
		if len(items) == 0 {
			return false
		}
		at := 0
		for k, it := range items {
			if it == b.cursorItem() {
				at = k
			}
		}
		switch k := b.visualKey(e.Key); {
		case k == window.KeyRight:
			b.setCursor(items[min(at+1, len(items)-1)])
		case k == window.KeyLeft:
			b.setCursor(items[max(at-1, 0)])
		case e.Key == window.KeyHome:
			b.setCursor(items[0])
		case e.Key == window.KeyEnd:
			b.setCursor(items[len(items)-1])
		case e.Key == window.KeySpace, e.Key == window.KeyEnter, e.Key == window.KeyKPEnter:
			if !e.Repeat {
				b.activate(b.cursorItem())
			}
		default:
			return false
		}
		return true
	case *FocusEvent:
		b.Invalidate()
	}
	return false
}

func (b *Breadcrumb) setCursor(i int) {
	if i != b.cursor {
		b.cursor = i
		b.Invalidate()
		b.accessChanged()
	}
}

// activate picks item i: a segment, the more menu or the field.
func (b *Breadcrumb) activate(i int) {
	if b.Disabled() {
		return
	}
	switch {
	case i == crumbEmpty:
		b.Edit()
	case i == crumbMore:
		b.cursor = crumbMore
		b.openMore()
	case i >= 0 && i < len(b.segs):
		b.setCursor(i)
		if b.OnSelect != nil {
			b.OnSelect(i)
		}
	}
}

// openMore shows the folded segments in a menu under the more button,
// the nearest first.
func (b *Breadcrumb) openMore() {
	if b.first == 0 || b.Root() == nil || b.menuOn {
		return
	}
	var items []*MenuItem
	for i := b.first - 1; i >= 0; i-- {
		items = append(items, &MenuItem{Label: b.segs[i].text, Icon: b.segs[i].icon, Action: func() {
			if i < len(b.segs) && b.OnSelect != nil {
				b.OnSelect(i)
			}
		}})
	}
	wr := b.WindowRect()
	mr := b.itemRect(crumbMore)
	b.menuOn = true
	b.Invalidate()
	b.accessChanged()
	b.closeMn = b.Root().popupMenu(b, items, gfx.Rect{X: wr.X + mr.X, Y: wr.Y + mr.Y - 2, W: mr.W, H: mr.H + 4}, window.PopupBelow, func() {
		b.menuOn, b.closeMn = false, nil
		b.Invalidate()
		b.accessChanged()
	})
}

// editName is the accessible name of the text field: EditLabel, else
// the bar's own name, else Strings.Location.
func (b *Breadcrumb) editName() string {
	switch {
	case b.EditLabel != "":
		return b.EditLabel
	case b.Label != "":
		return b.Label
	case b.formLabel != "":
		return b.formLabel
	}
	return stringsOf(b).Location
}

// Access describes the bar as a group of links, one per visible
// segment, after the more button when segments are folded (Accessible).
// Keys: 0 is the more button, i+1 segment i.
func (b *Breadcrumb) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	if b.field != nil {
		b.field.Label = b.editName() // follows EditLabel, Label and Strings
		return
	}
	if b.first > 0 {
		n := c.Virtual(0, b.itemRect(crumbMore))
		n.Role = a11y.RoleButton
		n.Name = b.MoreLabel
		if n.Name == "" {
			n.Name = stringsOf(b).More
		}
		n.States |= a11y.HasPopup
		if b.menuOn {
			n.States |= a11y.Expanded
		}
		n.Actions = []a11y.Action{a11y.Click}
	}
	for i := b.first; i < len(b.segs) && i < len(b.xs); i++ {
		n := c.Virtual(i+1, b.itemRect(i))
		n.Role = a11y.RoleLink
		n.Name = b.segs[i].text
		n.Actions = []a11y.Action{a11y.Click}
	}
	if cur := b.cursorItem(); cur == crumbMore || cur >= 0 {
		c.FocusVirtual(cur + 1)
	}
}

// AccessRequest clicks the more button (key 0) or segment key-1, or
// moves the keyboard cursor there on a focus request (AccessActor).
func (b *Breadcrumb) AccessRequest(key int, r a11y.Request) bool {
	if key < 0 || b.field != nil || r.Kind != a11y.DoAction || b.Disabled() {
		return false
	}
	i := key - 1
	if i == crumbMore && b.first == 0 || i >= len(b.segs) || i >= 0 && i < b.first {
		return false
	}
	switch r.Action {
	case a11y.Click:
		b.activate(i)
		return true
	case a11y.Focus:
		b.setCursor(i)
		b.Focus()
		return true
	}
	return false
}
