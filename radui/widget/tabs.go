package widget

import (
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/text"
	"git.radon.win/radon/radgo/radui/window"
)

// Tabs shows one of several pages, chosen by a row of tabs. Ctrl+Tab and
// Ctrl+Shift+Tab, or Ctrl+Page Down and Ctrl+Page Up, switch to the next
// and previous page from anywhere inside (Control on every platform);
// Left and Right do while the tab row has focus. In a right-to-left
// subtree (Base.SetDirection) the first tab is at the right and Left
// moves to the next one. Make one with NewTabs.
//
// Side moves the tabs from above the pages to below them or to a side.
// At a side they are a column of titles, and Up and Down switch instead
// of Left and Right.
type Tabs struct {
	Base
	// Side is where the tabs are: TabsTop, the zero value, TabsBottom,
	// TabsStart or TabsEnd. Set it before the Tabs is shown, or call
	// Relayout after.
	//
	// Experimental: new in 1.5, may change in a minor release.
	Side   TabSide
	titles []string
	sel    int
	// OnChange, if set, is called with the page the user switches to
	// (a click on its tab, keys, assistive technology). Select does not
	// call it.
	OnChange func(index int)
	bound    bindSlot[int] // BindSelected
	lays     []*text.Layout
	tabX     []float64 // start edge of each tab, plus the end edge of the last, as laid out left to right
	hoverTab int
	wheel    scrollSteps
	fade     motion // the shown page fading in (Root.Transitions)
	fading   Widget // the page fade is on
}

// TabSide is where Tabs puts its tabs.
//
// Experimental: new in 1.5, may change in a minor release.
type TabSide uint8

// The sides: above the pages, below them, or beside them, at the side
// where lines start (left, or right in a right-to-left layout) or end.
//
// Experimental: new in 1.5, may change in a minor release.
const (
	TabsTop TabSide = iota
	TabsBottom
	TabsStart
	TabsEnd
)

// NewTabs returns an empty tab view.
func NewTabs() *Tabs {
	t := &Tabs{hoverTab: -1}
	t.SetFocusable(true)
	return t
}

// AddTab appends a page titled title and returns t, so calls chain. The
// Tabs takes the page as a child (a page that had another parent is
// removed from it); the first page added is the one shown.
func (t *Tabs) AddTab(title string, page Widget) *Tabs {
	t.titles = append(t.titles, title)
	page.WidgetBase().hidden = len(t.titles)-1 != t.sel
	t.Add(page)
	t.lays = nil
	return t
}

// Selected returns the index of the shown page.
func (t *Tabs) Selected() int { return t.sel }

// Len returns the number of pages added.
func (t *Tabs) Len() int { return len(t.titles) }

// Title returns page i's title. It panics if i is not in [0, Len).
func (t *Tabs) Title(i int) string { return t.titles[i] }

// Select shows page i without calling OnChange.
func (t *Tabs) Select(i int) {
	if i < 0 || i >= len(t.children) || i == t.sel {
		return
	}
	t.children[t.sel].WidgetBase().SetHidden(true)
	t.sel = i
	pg := t.children[i].WidgetBase()
	pg.SetHidden(false)
	t.Invalidate()
	// With Root.Transitions the page fades in.
	t.fade.cancel()
	if t.fading != nil {
		t.fading.WidgetBase().setFade(0)
	}
	t.fading = t.children[i]
	t.fade.run(&t.Base, transitionShort, EaseOut, func(v float64) {
		pg.setFade(1 - v)
		if v == 1 {
			t.fading = nil
		}
	})
}

// BindSelected keeps the shown page and v in step until unbind: the
// Tabs shows page v's value now and whenever it changes (as Select:
// values outside the pages are ignored), and the user's switches set v
// before OnChange is called. Binding again (or BindSelected(nil)) ends
// the previous binding. See Bind.
func (t *Tabs) BindSelected(v *Value[int]) (unbind func()) {
	return t.bound.bind(v, t.Select)
}

func (t *Tabs) change(i int) {
	if i != t.sel && i >= 0 && i < len(t.children) {
		t.Select(i)
		t.bound.report(i, t.Selected, func(i int) {
			if t.OnChange != nil {
				t.OnChange(i)
			}
		})
	}
}

func (t *Tabs) headerH() float64 { return t.Theme().ControlHeight + 4 }

// upright reports tabs at a side: a column, not a row.
func (t *Tabs) upright() bool { return t.Side == TabsStart || t.Side == TabsEnd }

// columnW is the width of the column of tabs at a side.
func (t *Tabs) columnW() float64 {
	w := 0.0
	for _, l := range t.layouts() {
		w = max(w, l.Width)
	}
	return w + 2*t.Theme().Padding + 8
}

// header is where the tabs are: the row or column and its separator.
func (t *Tabs) header() gfx.Rect {
	W, H := t.rect.W, t.rect.H
	switch {
	case t.upright():
		cw := t.columnW()
		if (t.Side == TabsStart) != t.rtl() {
			return gfx.Rect{W: cw, H: H}
		}
		return gfx.Rect{X: W - cw, W: cw, H: H}
	case t.Side == TabsBottom:
		return gfx.Rect{Y: H - t.headerH(), W: W, H: t.headerH()}
	}
	return gfx.Rect{W: W, H: t.headerH()}
}

// line is a strip along the header's edge next to the pages, thick
// pixels wide.
func (t *Tabs) line(thick float64) gfx.Rect {
	r := t.header()
	switch {
	case t.upright() && r.X == 0:
		return gfx.Rect{X: r.W - thick, W: thick, H: r.H}
	case t.upright():
		return gfx.Rect{X: r.X, W: thick, H: r.H}
	case t.Side == TabsBottom:
		return gfx.Rect{Y: r.Y, W: r.W, H: thick}
	}
	return gfx.Rect{Y: r.H - thick, W: r.W, H: thick}
}

func (t *Tabs) layouts() []*text.Layout {
	if len(t.lays) != len(t.titles) {
		t.lays = t.lays[:0]
		for _, s := range t.titles {
			t.lays = append(t.lays, t.Theme().Body().Layout(s, text.Options{}))
		}
	}
	return t.lays
}

// ThemeChanged drops the cached tab title layouts.
func (t *Tabs) ThemeChanged() { t.lays = nil }

// Measure returns the size the Tabs wants within c (Widget).
func (t *Tabs) Measure(c Constraints) Size {
	h := t.headerH()
	var s Size
	if t.upright() {
		cw := t.columnW()
		for _, ch := range t.children {
			cs := MeasureChild(ch, Constraints{MaxW: max(0, c.MaxW-cw), MaxH: c.MaxH})
			s.W, s.H = max(s.W, cs.W), max(s.H, cs.H)
		}
		rows := float64(len(t.titles))*h + 4
		return c.Clamp(Size{s.W + cw, max(s.H, rows)})
	}
	for _, ch := range t.children {
		cs := MeasureChild(ch, Constraints{MaxW: c.MaxW, MaxH: max(0, c.MaxH-h)})
		s.W, s.H = max(s.W, cs.W), max(s.H, cs.H)
	}
	w := 0.0
	for _, l := range t.layouts() {
		w += l.Width + 2*t.Theme().Padding + 4
	}
	return c.Clamp(Size{max(s.W, w), s.H + h})
}

// Arrange places the Tabs's children in its bounds (Widget).
func (t *Tabs) Arrange() {
	h, hdr := t.headerH(), t.header()
	page := gfx.Rect{Y: h, W: t.rect.W, H: max(0, t.rect.H-h)}
	switch {
	case t.upright() && hdr.X == 0:
		page = gfx.Rect{X: hdr.W, W: max(0, t.rect.W-hdr.W), H: t.rect.H}
	case t.upright():
		page = gfx.Rect{W: max(0, hdr.X), H: t.rect.H}
	case t.Side == TabsBottom:
		page.Y = 0
	}
	for _, ch := range t.children {
		ch.WidgetBase().SetRect(page)
	}
	th := t.Theme()
	t.tabX = t.tabX[:0]
	x := 4.0
	for _, l := range t.layouts() {
		t.tabX = append(t.tabX, x)
		if t.upright() {
			x += h
		} else {
			x += l.Width + 2*th.Padding + 4
		}
	}
	t.tabX = append(t.tabX, x)
}

func (t *Tabs) tabAt(p gfx.Point) int {
	for i := 0; i+1 < len(t.tabX); i++ {
		r := t.tabHitRect(i)
		if p.Y >= r.Y && p.Y < r.Y+r.H && p.X >= r.X && p.X < r.X+r.W {
			return i
		}
	}
	return -1
}

// tabHitRect returns the part of the header that belongs to tab i: the
// full header height, and the tab plus the 4 pixel gap after it (to its
// right, or to its left when mirrored in a right-to-left subtree), or,
// at a side, the column's width and the gap below. Hit testing and the
// tab's accessibility node both use it.
func (t *Tabs) tabHitRect(i int) gfx.Rect {
	hdr := t.header()
	if t.upright() {
		return gfx.Rect{X: hdr.X, Y: t.tabX[i], W: hdr.W, H: t.tabX[i+1] - t.tabX[i]}
	}
	r := gfx.Rect{X: t.tabX[i], Y: hdr.Y, W: t.tabX[i+1] - t.tabX[i], H: t.headerH()}
	if t.rtl() {
		r = mirrorX(r, t.rect.W)
	}
	return r
}

// tabRect returns tab i's header rectangle, mirrored in a right-to-left
// subtree. The 4 pixel gap before the next tab is not part of it.
func (t *Tabs) tabRect(i int) gfx.Rect {
	if t.upright() {
		hdr := t.header()
		return gfx.Rect{X: hdr.X + 4, Y: t.tabX[i], W: hdr.W - 8, H: t.tabX[i+1] - t.tabX[i] - 4}
	}
	y := 2.0
	if t.Side == TabsBottom {
		y = t.header().Y + 1
	}
	r := gfx.Rect{X: t.tabX[i], Y: y, W: t.tabX[i+1] - t.tabX[i] - 4, H: t.headerH() - 3}
	if t.rtl() {
		r = mirrorX(r, t.rect.W)
	}
	return r
}

// Overflows reports that the Tabs draws outside its rectangle (Overflower).
func (t *Tabs) Overflows() bool { return true }

// Paint draws the Tabs (Widget).
func (t *Tabs) Paint(p *Painter) {
	th := p.Theme
	p.Fill(t.line(1), th.Border)
	lays := t.layouts()
	for i := 0; i < len(lays) && i+1 < len(t.tabX); i++ {
		r := t.tabRect(i)
		col := th.TextMuted
		switch {
		case i == t.sel:
			col = th.Text
			mark := t.line(3)
			if t.upright() {
				mark.Y, mark.H = r.Y+4, r.H-8
			} else {
				mark.X, mark.W = r.X+4, r.W-8
			}
			p.Fill(mark, th.Accent)
		case i == t.hoverTab:
			p.FillRound(r.Inset(2), th.Radius, th.Hover)
			col = th.Text
		}
		if t.Disabled() {
			col = th.TextDisabled
		}
		x := r.X + (r.W-lays[i].Width)/2
		switch {
		case t.upright() && t.rtl():
			x = r.X + r.W - (th.Padding - 4) - lays[i].Width
		case t.upright():
			x = r.X + th.Padding - 4
		}
		p.DrawLayout(lays[i], x, r.Y+(r.H-lays[i].Height)/2, col)
		if i == t.sel && t.focused && t.Root().WindowFocused() {
			p.FocusRing(r.Inset(3), th.Radius)
		}
	}
}

// Event handles an input event for the Tabs and reports whether it used it (Widget).
func (t *Tabs) Event(e Event) bool {
	switch e := e.(type) {
	case *PointerEvent:
		switch e.Kind {
		case PointerMove, PointerEnter, PointerLeave:
			i := -1
			if e.Kind != PointerLeave {
				i = t.tabAt(e.Pos)
			}
			if i != t.hoverTab {
				t.hoverTab = i
				t.Invalidate()
			}
		case PointerDown:
			if i := t.tabAt(e.Pos); i >= 0 && e.Button == window.ButtonLeft {
				t.change(i)
				return true
			}
		case PointerScroll:
			if t.tabAt(e.Pos) >= 0 {
				for n := t.wheel.take(e); n != 0; n -= sign(n) {
					t.change(t.sel + sign(n))
				}
				return true
			}
		}
	case *KeyEvent:
		if !e.Pressed {
			return false
		}
		m := e.Mods &^ (window.ModCapsLock | window.ModNumLock)
		n := len(t.children)
		if n == 0 {
			return false
		}
		switch key := t.visualKey(e.Key); {
		case e.Key == window.KeyTab && m == window.ModCtrl, e.Key == window.KeyPageDown && m == window.ModCtrl:
			t.change((t.sel + 1) % n)
		case e.Key == window.KeyTab && m == window.ModCtrl|window.ModShift, e.Key == window.KeyPageUp && m == window.ModCtrl:
			t.change((t.sel - 1 + n) % n)
		case (key == window.KeyRight && !t.upright() || key == window.KeyDown && t.upright()) && m == 0 && t.focused:
			t.change(min(t.sel+1, n-1))
		case (key == window.KeyLeft && !t.upright() || key == window.KeyUp && t.upright()) && m == 0 && t.focused:
			t.change(max(t.sel-1, 0))
		default:
			return false
		}
		return true
	}
	return false
}
