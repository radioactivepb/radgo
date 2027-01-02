package widget

import (
	"slices"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// DocTabs is a TabBar that holds the pages too: each tab has its own
// widget, shown while the tab is selected. A tab closes with its button
// and, with OnNew set, "+" opens another. Use a TabBar when many tabs
// share one view, and Tabs for the fixed pages of a dialog.
//
// Ctrl+Tab and Ctrl+Shift+Tab, or Ctrl+Page Down and Ctrl+Page Up,
// switch tabs from inside a page.
//
// Make one with NewDocTabs; the zero DocTabs is not usable.
//
// Experimental: new in 1.5, may change in a minor release.
type DocTabs struct {
	Base
	// OnNew, if set, shows the "+" button and is called when it is
	// clicked: it returns the title and page of a new tab, which is
	// added, selected and given the keyboard focus. A nil page adds
	// nothing. Set it before the DocTabs is shown, or call Relayout
	// after.
	OnNew func() (title string, page Widget)
	// OnClose, if set, is asked before the user closes tab i: return
	// false to keep it open (to ask about unsaved changes first, then
	// call Remove).
	OnClose func(i int) bool
	// OnSelect is called when another tab is shown because of the user:
	// picked, added with "+", or left after closing the one shown.
	// Select, Add and Remove do not call it.
	OnSelect func(i int)
	// OnReorder is called after the user moved a tab, with
	// Bar().Reorderable set (see TabBar.OnReorder). The pages have
	// moved with their tabs.
	OnReorder func(from, to int)

	bar   *TabBar
	pages []Widget
}

// NewDocTabs returns a DocTabs with no tabs.
//
// Experimental: new in 1.5, may change in a minor release.
func NewDocTabs() *DocTabs {
	d := &DocTabs{bar: NewTabBar()}
	d.bar.onSelected = d.showSelected
	d.bar.OnSelect = func(i int) {
		if d.OnSelect != nil {
			d.OnSelect(i)
		}
	}
	d.bar.OnClose = d.userClose
	d.bar.OnReorder = func(from, to int) {
		p := d.pages[from]
		d.pages = slices.Insert(slices.Delete(d.pages, from, from+1), to, p)
		if d.OnReorder != nil {
			d.OnReorder(from, to)
		}
	}
	d.Base.Add(d.bar)
	return d
}

// Bar returns the tab bar, to set SetModified, SetIcon, SetTitle,
// NoClose or Reorderable. Its On... fields belong to the DocTabs, and
// tabs are added and removed through the DocTabs.
func (d *DocTabs) Bar() *TabBar { return d.bar }

// Add appends a tab titled title showing page, and returns its index.
// The first tab added is selected; Select shows a later one.
func (d *DocTabs) Add(title string, page Widget) int {
	page.WidgetBase().SetHidden(len(d.pages) > 0)
	d.pages = append(d.pages, page)
	d.Base.Add(page)
	i := d.bar.Add(title)
	d.showSelected()
	d.Relayout()
	return i
}

// Remove closes tab i without asking OnClose. The selection moves as
// TabBar.Remove moves it. An i outside [0, Len) does nothing.
func (d *DocTabs) Remove(i int) {
	if i < 0 || i >= len(d.pages) {
		return
	}
	p := d.pages[i]
	held := false // the keyboard focus is in the page that goes
	if r := d.Root(); r != nil {
		for w := r.Focus(); w != nil; w = w.WidgetBase().Parent() {
			held = held || w == p
		}
	}
	d.pages = slices.Delete(d.pages, i, i+1)
	d.bar.Remove(i)
	d.showSelected()
	d.Base.Remove(p)
	p.WidgetBase().SetHidden(false) // the app may show it elsewhere
	if held {
		d.focusPage()
	}
}

// focusPage puts the keyboard focus into the page shown, or on the bar
// when nothing in the page takes it, so that the keys go on working.
func (d *DocTabs) focusPage() {
	r, sel := d.Root(), d.bar.Selected()
	if r == nil || sel < 0 {
		return
	}
	if f := firstFocusable(d.pages[sel]); f != nil {
		r.SetFocus(f)
		return
	}
	r.SetFocus(d.bar)
}

// Len returns the number of tabs.
func (d *DocTabs) Len() int { return len(d.pages) }

// Page returns tab i's page. It panics if i is not in [0, Len).
func (d *DocTabs) Page(i int) Widget { return d.pages[i] }

// Selected returns the shown tab, or -1 when there are none.
func (d *DocTabs) Selected() int { return d.bar.Selected() }

// Select shows tab i without calling OnSelect.
func (d *DocTabs) Select(i int) { d.bar.Select(i) }

// showSelected shows the selected tab's page alone. The keyboard
// focus follows from a page that is hidden into the one shown.
func (d *DocTabs) showSelected() {
	sel := d.bar.Selected()
	move := false
	if r := d.Root(); r != nil {
		for w := r.Focus(); w != nil; w = w.WidgetBase().Parent() {
			if i := slices.Index(d.pages, w); i >= 0 {
				move = i != sel
				break
			}
		}
	}
	for i, p := range d.pages {
		p.WidgetBase().SetHidden(i != sel)
	}
	if move {
		d.focusPage()
	}
}

// userClose is the close button of tab i.
func (d *DocTabs) userClose(i int) {
	p, shown := d.pages[i], i == d.bar.Selected()
	if d.OnClose != nil && !d.OnClose(i) {
		return
	}
	i = slices.Index(d.pages, p) // OnClose may have changed the tabs
	if i < 0 {
		return
	}
	d.Remove(i)
	if sel := d.bar.Selected(); shown && sel >= 0 && d.OnSelect != nil {
		d.OnSelect(sel)
	}
}

// userNew is the "+" button.
func (d *DocTabs) userNew() {
	title, page := d.OnNew()
	if page == nil {
		return
	}
	if i := d.Add(title, page); i == d.bar.Selected() {
		// The first tab is shown as it is added.
		if d.OnSelect != nil {
			d.OnSelect(i)
		}
	} else {
		d.bar.pick(i)
	}
	if i := slices.Index(d.pages, page); i >= 0 && i == d.bar.Selected() {
		d.focusPage() // unless OnSelect has gone elsewhere
	}
}

// syncNew shows the "+" button while OnNew is set.
func (d *DocTabs) syncNew() {
	switch {
	case d.OnNew == nil:
		d.bar.OnNew = nil
	case d.bar.OnNew == nil:
		d.bar.OnNew = d.userNew
	}
}

// Event switches tabs for the keys a page did not use (Widget).
func (d *DocTabs) Event(e Event) bool {
	k, ok := e.(*KeyEvent)
	n := len(d.pages)
	if !ok || !k.Pressed || n == 0 {
		return false
	}
	m := k.Mods &^ (window.ModCapsLock | window.ModNumLock)
	step := 0
	switch {
	case k.Key == window.KeyTab && m == window.ModCtrl, k.Key == window.KeyPageDown && m == window.ModCtrl:
		step = 1
	case k.Key == window.KeyTab && m == window.ModCtrl|window.ModShift, k.Key == window.KeyPageUp && m == window.ModCtrl:
		step = n - 1
	default:
		return false
	}
	d.bar.pick((d.bar.Selected() + step) % n)
	return true
}

// Measure returns the size the DocTabs wants within c (Widget).
func (d *DocTabs) Measure(c Constraints) Size {
	d.syncNew()
	bar := MeasureChild(d.bar, Constraints{MaxW: c.MaxW, MaxH: c.MaxH})
	s := Size{bar.W, 0}
	for _, p := range d.pages {
		ps := MeasureChild(p, Constraints{MaxW: c.MaxW, MaxH: max(0, c.MaxH-bar.H)})
		s.W, s.H = max(s.W, ps.W), max(s.H, ps.H)
	}
	return c.Clamp(Size{s.W, s.H + bar.H})
}

// Arrange places the bar above the pages (Widget).
func (d *DocTabs) Arrange() {
	d.syncNew()
	h := min(MeasureChild(d.bar, Constraints{MaxW: d.rect.W, MaxH: d.rect.H}).H, d.rect.H)
	d.bar.SetRect(gfx.Rect{W: d.rect.W, H: h})
	for _, p := range d.pages {
		p.WidgetBase().SetRect(gfx.Rect{Y: h, W: d.rect.W, H: max(0, d.rect.H-h)})
	}
}
