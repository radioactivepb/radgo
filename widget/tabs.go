package widget

import (
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

// Tabs shows one of several pages, chosen by a row of tabs. Ctrl+Tab and
// Ctrl+Shift+Tab, or Ctrl+Page Down and Ctrl+Page Up, switch to the next
// and previous page from anywhere inside (Control on every platform);
// Left and Right do while the tab row has focus. In a right-to-left
// subtree (Base.SetDirection) the first tab is at the right and Left
// moves to the next one. Make one with NewTabs.
type Tabs struct {
	Base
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
	fade     motion // the shown page fading in (Root.Transitions)
	fading   Widget // the page fade is on
}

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
//
// Experimental: see Value.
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
	h := t.headerH()
	for _, ch := range t.children {
		ch.WidgetBase().SetRect(gfx.Rect{Y: h, W: t.rect.W, H: max(0, t.rect.H-h)})
	}
	th := t.Theme()
	t.tabX = t.tabX[:0]
	x := 4.0
	for _, l := range t.layouts() {
		t.tabX = append(t.tabX, x)
		x += l.Width + 2*th.Padding + 4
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
// right, or to its left when mirrored in a right-to-left subtree). Hit
// testing and the tab's accessibility node both use it.
func (t *Tabs) tabHitRect(i int) gfx.Rect {
	r := gfx.Rect{X: t.tabX[i], W: t.tabX[i+1] - t.tabX[i], H: t.headerH()}
	if t.rtl() {
		r = mirrorX(r, t.rect.W)
	}
	return r
}

// tabRect returns tab i's header rectangle, mirrored in a right-to-left
// subtree. The 4 pixel gap before the next tab is not part of it.
func (t *Tabs) tabRect(i int) gfx.Rect {
	r := gfx.Rect{X: t.tabX[i], Y: 2, W: t.tabX[i+1] - t.tabX[i] - 4, H: t.headerH() - 3}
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
	h := t.headerH()
	p.Fill(gfx.Rect{Y: h - 1, W: t.rect.W, H: 1}, th.Border)
	lays := t.layouts()
	for i := 0; i < len(lays) && i+1 < len(t.tabX); i++ {
		r := t.tabRect(i)
		col := th.TextMuted
		switch {
		case i == t.sel:
			col = th.Text
			p.Fill(gfx.Rect{X: r.X + 4, Y: h - 3, W: r.W - 8, H: 3}, th.Accent)
		case i == t.hoverTab:
			p.FillRound(r.Inset(2), th.Radius, th.Hover)
			col = th.Text
		}
		if t.Disabled() {
			col = th.TextDisabled
		}
		p.DrawLayout(lays[i], r.X+(r.W-lays[i].Width)/2, r.Y+(r.H-lays[i].Height)/2, col)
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
				if e.Scroll.Y > 0 {
					t.change(t.sel + 1)
				} else if e.Scroll.Y < 0 {
					t.change(t.sel - 1)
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
		case key == window.KeyRight && m == 0 && t.focused:
			t.change(min(t.sel+1, n-1))
		case key == window.KeyLeft && m == 0 && t.focused:
			t.change(max(t.sel-1, 0))
		default:
			return false
		}
		return true
	}
	return false
}
