package widget

import (
	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/text"
	"git.radon.win/radon/radui-go/window"
)

// Tabs shows one of several pages, chosen by a row of tabs. Ctrl+Tab and
// Ctrl+Shift+Tab, or Ctrl+Page Down and Ctrl+Page Up, switch to the next
// and previous page from anywhere inside (Control on every platform);
// Left and Right do while the tab row has focus. Make one with NewTabs.
type Tabs struct {
	Base
	titles   []string
	sel      int
	OnChange func(index int) // the user switched to page index, if set
	lays     []*text.Layout
	tabX     []float64 // left edge of each tab, plus the right edge of the last
	hoverTab int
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
	t.children[i].WidgetBase().SetHidden(false)
	t.Invalidate()
}

func (t *Tabs) change(i int) {
	if i != t.sel && i >= 0 && i < len(t.children) {
		t.Select(i)
		if t.OnChange != nil {
			t.OnChange(i)
		}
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
	if p.Y < 0 || p.Y >= t.headerH() {
		return -1
	}
	for i := 0; i+1 < len(t.tabX); i++ {
		if p.X >= t.tabX[i] && p.X < t.tabX[i+1] {
			return i
		}
	}
	return -1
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
		r := gfx.Rect{X: t.tabX[i], Y: 2, W: t.tabX[i+1] - t.tabX[i] - 4, H: h - 3}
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
		switch {
		case e.Key == window.KeyTab && m == window.ModCtrl, e.Key == window.KeyPageDown && m == window.ModCtrl:
			t.change((t.sel + 1) % n)
		case e.Key == window.KeyTab && m == window.ModCtrl|window.ModShift, e.Key == window.KeyPageUp && m == window.ModCtrl:
			t.change((t.sel - 1 + n) % n)
		case e.Key == window.KeyRight && m == 0 && t.focused:
			t.change(min(t.sel+1, n-1))
		case e.Key == window.KeyLeft && m == 0 && t.focused:
			t.change(max(t.sel-1, 0))
		default:
			return false
		}
		return true
	}
	return false
}
