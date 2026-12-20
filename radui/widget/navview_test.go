package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// navViewSample is a NavView with a section and three destinations.
func navViewSample() (*NavView, [3]*Spacer) {
	ps := [3]*Spacer{box(10, 10), box(10, 10), box(10, 10)}
	dot := func(p *Painter, r gfx.Rect, c gfx.Color) { p.FillCircle(r.X+r.W/2, r.Y+r.H/2, r.W/3, c) }
	n := NewNavView().
		AddItem(dot, "Inbox", ps[0]).
		AddSection("Library").
		AddItem(dot, "Podcasts", ps[1]).
		AddItem(nil, "Settings", ps[2])
	return n, ps
}

// navViewClickItem clicks destination i's row.
func navViewClickItem(r *Root, n *NavView, i int) {
	rc := n.dests[i].WindowRect()
	click(r, rc.X+rc.W/2, rc.Y+rc.H/2)
	r.Layout()
}

func navViewResize(r *Root, h *testHost, w int) {
	h.w = w
	r.Handle(window.ResizeEvent{Width: w, Height: h.h})
	r.Layout()
}

func TestNavViewSelect(t *testing.T) {
	n, ps := navViewSample()
	var got []int
	n.OnChange = func(i int) { got = append(got, i) }
	r, _ := newTestRoot(t, 900, 400, n)
	if n.Len() != 3 || n.Selected() != 0 || ps[0].Hidden() || !ps[1].Hidden() || n.Mode() != NavExpanded {
		t.Fatalf("start: sel %d mode %v", n.Selected(), n.Mode())
	}
	if pr := ps[0].Rect(); pr.X != DefaultNavSidebarWidth+1 || pr.W != 900-DefaultNavSidebarWidth-1 {
		t.Errorf("page at %v", pr)
	}
	navViewClickItem(r, n, 1)
	if n.Selected() != 1 || !ps[0].Hidden() || ps[1].Hidden() || len(got) != 1 || got[0] != 1 {
		t.Fatalf("click: sel %d got %v", n.Selected(), got)
	}
	navViewClickItem(r, n, 1) // already shown
	n.Select(2)
	if len(got) != 1 || n.Selected() != 2 {
		t.Errorf("Select or a second click called OnChange: %v", got)
	}
	// Keyboard: arrows move the mark, Enter chooses.
	r.SetFocus(n.list)
	press(r, window.KeyUp, 0)
	press(r, window.KeyUp, 0)
	if n.Selected() != 2 || n.list.mark() != 0 {
		t.Fatalf("arrows: sel %d mark %d", n.Selected(), n.list.mark())
	}
	press(r, window.KeyEnter, 0)
	if n.Selected() != 0 || got[len(got)-1] != 0 {
		t.Errorf("Enter: sel %d", n.Selected())
	}
	press(r, window.KeyEnd, 0)
	press(r, window.KeySpace, 0)
	if n.Selected() != 2 {
		t.Errorf("End, Space: sel %d", n.Selected())
	}
	press(r, window.KeyPageDown, window.ModCtrl)
	if n.Selected() != 0 {
		t.Errorf("Ctrl+Page Down: sel %d", n.Selected())
	}
	v := NewValue(0)
	n.BindSelected(v)
	v.Set(1)
	if n.Selected() != 1 {
		t.Error("binding did not select")
	}
	press(r, window.KeyPageUp, window.ModCtrl)
	if v.Get() != 0 {
		t.Errorf("user choice did not set the value: %d", v.Get())
	}
}

func TestNavViewModes(t *testing.T) {
	n, ps := navViewSample()
	collapses := []bool{}
	n.OnCollapse = func(c bool) { collapses = append(collapses, c) }
	r, h := newTestRoot(t, 900, 400, n)
	tb := n.toggle.WindowRect()
	click(r, tb.X+tb.W/2, tb.Y+tb.H/2)
	r.Layout()
	if !n.Collapsed() || n.Mode() != NavRail || len(collapses) != 1 || !collapses[0] {
		t.Fatalf("toggle: collapsed %v mode %v", n.Collapsed(), n.Mode())
	}
	if !n.list.rail() || n.dests[0].Tooltip != "Inbox" {
		t.Error("rail rows have no tooltips")
	}
	if pr := ps[0].Rect(); pr.X != n.railW()+1 {
		t.Errorf("page at %v beside a rail", pr)
	}
	r.Frame()
	n.SetCollapsed(false)
	r.Layout()
	if n.Mode() != NavExpanded || len(collapses) != 1 {
		t.Error("SetCollapsed")
	}
	navViewResize(r, h, 600)
	if n.Mode() != NavRail {
		t.Errorf("at 600: %v", n.Mode())
	}
	navViewResize(r, h, 400)
	if n.Mode() != NavDrawer || !n.panel.Hidden() || ps[0].Rect().X != 0 || ps[0].Rect().Y != n.topH() {
		t.Fatalf("at 400: %v, page %v", n.Mode(), ps[0].Rect())
	}
	tb = n.toggle.WindowRect()
	click(r, tb.X+tb.W/2, tb.Y+tb.H/2)
	r.Layout()
	if !n.DrawerOpen() || n.panel.Hidden() || r.Focus() != n.list || len(collapses) != 1 {
		t.Fatalf("drawer: open %v focus %T", n.DrawerOpen(), r.Focus())
	}
	r.Frame()
	navViewClickItem(r, n, 2)
	if n.DrawerOpen() || n.Selected() != 2 {
		t.Errorf("choosing did not close the drawer: open %v sel %d", n.DrawerOpen(), n.Selected())
	}
	n.SetDrawerOpen(true)
	r.Layout()
	press(r, window.KeyEscape, 0)
	if n.DrawerOpen() || r.Focus() != n.toggle {
		t.Errorf("Escape: open %v focus %T", n.DrawerOpen(), r.Focus())
	}
	n.SetDrawerOpen(true)
	r.Layout()
	click(r, 390, 300) // on the scrim
	r.Layout()
	if n.DrawerOpen() {
		t.Error("a click beside the drawer did not close it")
	}
	// Widening closes the drawer mode; focus in it moves out first.
	n.SetDrawerOpen(true)
	r.Layout()
	navViewResize(r, h, 900)
	if n.Mode() != NavExpanded || n.DrawerOpen() || n.panel.Hidden() {
		t.Errorf("wide again: %v open %v", n.Mode(), n.DrawerOpen())
	}
	n.SetDrawerOpen(true) // not in drawer mode: nothing
	if n.DrawerOpen() {
		t.Error("drawer opened while wide")
	}
	r.SetFocus(n.list)
	navViewResize(r, h, 400)
	if r.Focus() != n.toggle {
		t.Errorf("focus %T after the sidebar became a drawer", r.Focus())
	}
	n.NoAdapt = true
	r.Layout()
	navViewResize(r, h, 401)
	if n.Mode() != NavExpanded {
		t.Errorf("NoAdapt: %v", n.Mode())
	}
}

func TestNavViewA11yBadgeRTL(t *testing.T) {
	n, _ := navViewSample()
	n.SetDirection(DirRTL)
	r, _ := newTestRoot(t, 900, 400, n)
	n.SetBadge(1, "3")
	if n.Badge(1) != "3" || n.ItemLabel(1) != "Podcasts" || n.Page(1) == nil {
		t.Error("accessors")
	}
	r.Frame()
	tree := r.AccessTree("w")
	if findNode(tree, a11y.RoleList, "Navigation") == nil {
		t.Fatal("no Navigation list")
	}
	it := findNode(tree, a11y.RoleListItem, "Podcasts")
	if it == nil || it.Description != "3" {
		t.Fatalf("Podcasts item %+v", it)
	}
	if in := findNode(tree, a11y.RoleListItem, "Inbox"); in == nil || in.States&a11y.Selected == 0 {
		t.Error("Inbox not selected")
	}
	if findNode(tree, a11y.RoleListItem, "Library") != nil {
		t.Error("a section title is a destination")
	}
	if !n.list.AccessRequest(2, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) || n.Selected() != 2 {
		t.Error("AccessRequest click")
	}
	// Right to left: the sidebar is at the right.
	if sr := n.panel.WindowRect(); sr.X < 600 {
		t.Errorf("sidebar at %v", sr)
	}
	r.SetStrings(Strings{Navigation: "Navigation DE", ToggleNavigation: "Umschalten"})
	if findNode(r.AccessTree("w"), a11y.RoleList, "Navigation DE") == nil || n.toggle.Label != "Umschalten" {
		t.Error("strings")
	}
	n.SetCollapsed(true)
	r.Frame()
}

func TestNavViewEmptyAndMeasure(t *testing.T) {
	n := NewNavView()
	r, _ := newTestRoot(t, 300, 200, Column(n))
	r.Frame()
	if n.Selected() != -1 || n.Len() != 0 {
		t.Error("empty")
	}
	press(r, window.KeyPageDown, window.ModCtrl)
	n.AddItem(nil, "Only", nil)
	r.Frame()
	if n.Selected() != 0 {
		t.Error("first item not selected")
	}
}

func TestNavViewPageFocusAndTabOrder(t *testing.T) {
	f0, f1 := NewTextField(""), NewTextField("")
	n := NewNavView().
		AddItem(nil, "One", Column(f0)).
		AddItem(nil, "Two", Column(f1)).
		AddItem(nil, "Three", NewLabel("no field"))
	r, h := newTestRoot(t, 900, 400, n)
	// Tab order: the sidebar button, the sidebar, the page.
	r.SetFocus(nil)
	var order []Widget
	for i := 0; i < 3; i++ {
		press(r, window.KeyTab, 0)
		order = append(order, r.Focus())
	}
	if order[0] != Widget(n.toggle) || order[1] != Widget(n.list) || order[2] != Widget(f0) {
		t.Errorf("Tab order %T %T %T", order[0], order[1], order[2])
	}
	// Ctrl+Page Down from inside the page moves the focus to the new
	// page's field, then to the sidebar when the page has none.
	r.SetFocus(f0)
	press(r, window.KeyPageDown, window.ModCtrl)
	if n.Selected() != 1 || r.Focus() != Widget(f1) {
		t.Fatalf("from page: sel %d focus %T", n.Selected(), r.Focus())
	}
	press(r, window.KeyPageDown, window.ModCtrl)
	if n.Selected() != 2 || r.Focus() != Widget(n.list) {
		t.Fatalf("to a page with no field: sel %d focus %T", n.Selected(), r.Focus())
	}
	// From the sidebar, the focus stays there.
	press(r, window.KeyPageDown, window.ModCtrl)
	if n.Selected() != 0 || r.Focus() != Widget(n.list) {
		t.Errorf("from sidebar: sel %d focus %T", n.Selected(), r.Focus())
	}
	// In a drawer the page still comes after the button in Tab order
	// and the drawer, when open, covers the page.
	navViewResize(r, h, 400)
	if n.Mode() != NavDrawer || n.children[len(n.children)-1] != Widget(n.panel) {
		t.Fatalf("drawer: mode %v, panel not last", n.Mode())
	}
	r.SetFocus(f0)
	press(r, window.KeyPageDown, window.ModCtrl)
	if r.Focus() != Widget(f1) {
		t.Errorf("drawer, from page: focus %T", r.Focus())
	}
	press(r, window.KeyPageDown, window.ModCtrl)
	if r.Focus() != Widget(n.toggle) {
		t.Errorf("drawer, page with no field: focus %T, want the button", r.Focus())
	}
}

func TestNavViewToggleDisabledInForcedRail(t *testing.T) {
	n, _ := navViewSample()
	r, h := newTestRoot(t, 900, 400, n)
	if n.toggle.Disabled() {
		t.Fatal("toggle disabled when expanded")
	}
	navViewResize(r, h, 600)
	if n.Mode() != NavRail || !n.toggle.Disabled() {
		t.Errorf("width-forced rail: mode %v toggle disabled %v", n.Mode(), n.toggle.Disabled())
	}
	navViewResize(r, h, 400)
	if n.Mode() != NavDrawer || n.toggle.Disabled() {
		t.Errorf("drawer: mode %v toggle disabled %v", n.Mode(), n.toggle.Disabled())
	}
	n.NoAdapt = true
	n.SetCollapsed(true)
	navViewResize(r, h, 600)
	if n.Mode() != NavRail || n.toggle.Disabled() {
		t.Errorf("NoAdapt collapsed: mode %v toggle disabled %v", n.Mode(), n.toggle.Disabled())
	}
}
