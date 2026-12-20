package widget

import (
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// PageStack shows the top page of a stack of pages, under a header
// with a back button and the page's title: drill-down navigation such
// as a settings category opening a sub-page, or a folder opening an
// item. Push shows a new page; going back removes the top page and
// shows the one under it again, as it was left (its scroll position
// and field contents are kept, since its widgets are only hidden).
//
// The user goes back with the header's back button (shown while there
// is a page to go back to), the back key, or the mouse's back button
// over the stack; each calls OnBack. The back key is Command+[ on
// macOS (as in Safari and Finder; Option+Left moves a text field's
// caret by a word there) and Alt+Left on Linux and Windows. Pop and
// PopTo go back without calling it. In a right-to-left subtree the
// back arrow points right and Alt+Right is the back key; Command+[ is
// not mirrored.
//
// When the keyboard focus is inside the stack, Push moves it to the
// new page's first focusable widget, and going back returns it to the
// widget that had it when the page under was left (or that page's
// first focusable widget). With nothing focusable on the page it goes
// to the back button.
//
// Assistive technologies see a group named by the top page's title;
// the back button is named by the Root's Strings.Back.
//
// Make one with NewPageStack; the zero PageStack is not usable.
type PageStack struct {
	Base
	// OnBack, if set, is called after the user goes back, with the page
	// that was removed (now detached; the app may push it again). Pop
	// and PopTo do not call it.
	OnBack func(page Widget)

	header *Flex
	back   *Button
	title  *Label
	pages  []pageEntry
	// noHeader hides the header (SetHeaderHidden).
	noHeader bool
	// fallback, if set, gives the widget to focus when the top page
	// has nothing focusable (Wizard's Next button); nil means the back
	// button.
	fallback func() Widget
	// goBack, if set, replaces userBack for the keys and the mouse's
	// back button (Wizard keeps its path in step).
	goBack func() bool
}

type pageEntry struct {
	w     Widget
	title string
	focus Widget // the focus when the page was covered, if inside it
}

// pageHeaderPad is the header's inner padding, in logical pixels.
const pageHeaderPad = 6

// NewPageStack returns a stack showing first, titled title. The stack
// takes first as a child (a page that had another parent is removed
// from it). A nil first gives an empty stack: Push its first page.
func NewPageStack(title string, first Widget) *PageStack {
	s := &PageStack{}
	s.back = NewIconButton(DirectionalIcon(backArrow(2), backArrow(0)), englishStrings.Back, func() { s.userBack() })
	s.back.SetHidden(true)
	s.title = NewHeading("")
	s.title.Grow = 1
	s.header = Row(s.back, s.title).WithAlign(AlignCenter).WithGap(pageHeaderPad).WithPadding(Pad(pageHeaderPad))
	s.Add(s.header)
	if first != nil {
		s.Push(title, first)
	}
	return s
}

// backArrow draws a chevron pointing in dir (as Painter.Chevron).
func backArrow(dir int) Icon {
	return func(p *Painter, r gfx.Rect, c gfx.Color) {
		p.Chevron(r.X+r.W/2, r.Y+r.H/2, r.H*0.75, dir, 1.6, c)
	}
}

// Len returns the number of pages on the stack.
func (s *PageStack) Len() int { return len(s.pages) }

// Page returns page i, counted from the bottom (0 is the first page).
// It panics if i is not in [0, Len).
func (s *PageStack) Page(i int) Widget { return s.pages[i].w }

// Top returns the page shown, or nil when the stack is empty.
func (s *PageStack) Top() Widget {
	if len(s.pages) == 0 {
		return nil
	}
	return s.pages[len(s.pages)-1].w
}

// Title returns page i's title. It panics if i is not in [0, Len).
func (s *PageStack) Title(i int) string { return s.pages[i].title }

// SetTitle changes page i's title. It panics if i is not in [0, Len).
func (s *PageStack) SetTitle(i int, title string) {
	s.pages[i].title = title
	if i == len(s.pages)-1 {
		s.syncHeader()
	}
}

// HeaderHidden reports whether SetHeaderHidden hid the header.
func (s *PageStack) HeaderHidden() bool { return s.noHeader }

// SetHeaderHidden hides or shows the header (the back button and the
// title), for an app that shows its own, such as a Wizard. The back
// key (Command+[ on macOS, Alt+Left elsewhere) and the mouse's back
// button still go back.
func (s *PageStack) SetHeaderHidden(hidden bool) {
	s.noHeader = hidden
	s.header.SetHidden(hidden)
	s.Relayout()
}

// Push shows page on top of the stack, titled title, and keeps the
// page it covers hidden under it. The stack takes page as a child (a
// page that had another parent is removed from it). Pushing a page
// already on the stack, or nil, does nothing.
func (s *PageStack) Push(title string, page Widget) {
	if page == nil || s.index(page) >= 0 {
		return
	}
	r := s.Root()
	moveFocus := r != nil && r.focusWithin(s)
	if n := len(s.pages); n > 0 {
		top := &s.pages[n-1]
		top.focus = nil
		if moveFocus && r.focusWithin(top.w) {
			top.focus = r.focus
		}
		top.w.WidgetBase().SetHidden(true)
	}
	page.WidgetBase().hidden = false
	s.pages = append(s.pages, pageEntry{w: page, title: title})
	s.Add(page)
	s.syncHeader()
	if moveFocus {
		s.focusTop(nil)
	}
}

// Pop removes the top page and shows the one under it, without calling
// OnBack, and returns the removed page (detached from the stack). It
// does nothing and returns nil when one page or none is left.
func (s *PageStack) Pop() Widget {
	if len(s.pages) < 2 {
		return nil
	}
	return s.popTo(len(s.pages) - 1)[0]
}

// PopTo removes pages until n are left (at least one), showing page
// n-1, without calling OnBack. It returns the removed pages, the
// bottom-most first, or nil when there were n or fewer.
func (s *PageStack) PopTo(n int) []Widget {
	if n < 1 || n >= len(s.pages) {
		return nil
	}
	return s.popTo(n)
}

func (s *PageStack) popTo(n int) []Widget {
	r := s.Root()
	moveFocus := r != nil && r.focusWithin(s)
	var gone []Widget
	for _, e := range s.pages[n:] {
		gone = append(gone, e.w)
	}
	s.pages = s.pages[:n]
	// Show the new top first, so the focus leaving the removed pages
	// has a page to land in.
	top := &s.pages[n-1]
	top.w.WidgetBase().SetHidden(false)
	for _, w := range gone {
		s.Remove(w)
	}
	s.syncHeader()
	if moveFocus {
		s.focusTop(top.focus)
	}
	top.focus = nil
	return gone
}

// userBack goes back for the user, calling OnBack.
func (s *PageStack) userBack() bool {
	if len(s.pages) < 2 || s.Disabled() {
		return false
	}
	w := s.Pop()
	if s.OnBack != nil {
		s.OnBack(w)
	}
	return true
}

func (s *PageStack) keyBack() bool {
	if s.goBack != nil {
		return s.goBack()
	}
	return s.userBack()
}

func (s *PageStack) index(w Widget) int {
	for i, e := range s.pages {
		if e.w == w {
			return i
		}
	}
	return -1
}

// focusTop focuses want if it is still on the top page, else the top
// page's first focusable widget, else the fallback.
func (s *PageStack) focusTop(want Widget) {
	r := s.Root()
	top := s.Top()
	if r == nil || top == nil {
		return
	}
	if want != nil && want.WidgetBase().root == r && canFocus(want, r) && isWithin(want, top) {
		r.SetFocus(want)
		return
	}
	if f := firstFocusable(top); f != nil {
		r.SetFocus(f)
		return
	}
	var fb Widget
	if s.fallback != nil {
		fb = s.fallback()
	} else if !s.back.Hidden() && !s.noHeader {
		fb = s.back
	}
	if fb != nil && canFocus(fb, r) {
		r.SetFocus(fb)
	}
}

// isWithin reports whether w is anc or inside it.
func isWithin(w, anc Widget) bool {
	for x := w; x != nil; x = x.WidgetBase().parent {
		if x == anc {
			return true
		}
	}
	return false
}

func (s *PageStack) syncHeader() {
	t := ""
	if top := len(s.pages) - 1; top >= 0 {
		t = s.pages[top].title
	}
	s.title.SetText(t)
	s.back.SetHidden(len(s.pages) < 2)
	s.Relayout()
	s.Invalidate()
	s.accessChanged()
}

// stringsChanged names the back button from the Root's table.
func (s *PageStack) stringsChanged() {
	str := stringsOf(s)
	s.back.Label, s.back.Tooltip = str.Back, str.Back
}

func (s *PageStack) headerH(c Constraints) float64 {
	if s.noHeader {
		return 0
	}
	return MeasureChild(s.header, Constraints{MaxW: c.MaxW, MaxH: c.MaxH}).H
}

// Measure returns the header's height above the largest page
// (Widget).
func (s *PageStack) Measure(c Constraints) Size {
	h := s.headerH(c)
	var sz Size
	if !s.noHeader {
		sz.W = MeasureChild(s.header, c).W
	}
	for _, e := range s.pages {
		ps := MeasureChild(e.w, Constraints{MaxW: c.MaxW, MaxH: max(0, c.MaxH-h)})
		sz.W, sz.H = max(sz.W, ps.W), max(sz.H, ps.H)
	}
	return c.Clamp(Size{sz.W, sz.H + h})
}

// Arrange puts the header at the top and every page below it (Widget).
func (s *PageStack) Arrange() {
	h := 0.0
	if !s.noHeader {
		h = min(s.rect.H, MeasureChild(s.header, Constraints{MaxW: s.rect.W, MaxH: s.rect.H}).H)
		s.header.SetRect(gfx.Rect{W: s.rect.W, H: h})
	}
	for _, e := range s.pages {
		e.w.WidgetBase().SetRect(gfx.Rect{Y: h, W: s.rect.W, H: max(0, s.rect.H-h)})
	}
}

// Event goes back on the back key (Command+[ on macOS, Alt+Left
// elsewhere) and the mouse's back button (Widget).
func (s *PageStack) Event(e Event) bool {
	switch e := e.(type) {
	case *KeyEvent:
		if e.Pressed && s.isBackKey(e, macKeys) {
			return s.keyBack()
		}
	case *PointerEvent:
		if e.Kind == PointerDown && e.Button == window.ButtonBack {
			return s.keyBack()
		}
	}
	return false
}

// isBackKey reports whether e is the back key: Command+[ when mac is
// set, else Alt+Left (Alt+Right in a right-to-left subtree). On macOS
// a focused text field takes Option+Left to move by a word, so
// Alt+Left never reached the stack there (#57).
func (s *PageStack) isBackKey(e *KeyEvent, mac bool) bool {
	m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
	if mac {
		return m == window.ModSuper && e.Key == window.KeyLeftBracket
	}
	return m == window.ModAlt && s.visualKey(e.Key) == window.KeyLeft
}

// Access describes the stack as a group named by the top page's title
// (Accessible).
func (s *PageStack) Access(c *AccessContext) {
	c.Node.Role = a11y.RoleGroup
	if c.Node.Name == "" && len(s.pages) > 0 {
		c.Node.Name = s.pages[len(s.pages)-1].title
	}
}
