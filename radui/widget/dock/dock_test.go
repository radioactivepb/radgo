package dock

import (
	"errors"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// testDock makes a Dock of panels a to e around an editor, laid out as
// root (the compact form of model_test.go), in an 800 by 600 harness.
func testDock(t *testing.T, root string, rtl bool) (*Dock, *widgettest.Harness, map[string]*widget.Label) {
	t.Helper()
	contents := map[string]*widget.Label{}
	var ps []*Panel
	for _, id := range ids5 {
		l := widget.NewLabel("content " + id)
		contents[id] = l
		ps = append(ps, &Panel{ID: id, Title: "Panel " + id, Content: l})
	}
	center := widget.NewTextField("")
	d := New(ps, Layout{Root: lay(t, root)}, &Options{Center: center})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	if rtl {
		h.Root().SetDirection(widget.DirRTL)
		h.Frame()
	}
	return d, h, contents
}

// layStr returns the dock's docked layout in the compact form.
func layStr(d *Dock) string {
	d.syncSizes()
	return str(d.m)
}

// winCenter returns the middle of w in window coordinates.
func winCenter(w widget.Widget) gfx.Point {
	r := w.WidgetBase().WindowRect()
	return gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H/2}
}

// tabDrag drags tab id out of its group and drops it at to (window
// coordinates).
func tabDrag(t *testing.T, d *Dock, h *widgettest.Harness, id string, to gfx.Point) {
	t.Helper()
	h.Frame() // lays out what a move rebuilt
	g := d.groups[d.m.group(id)]
	if g == nil {
		t.Fatalf("no group for %s", id)
	}
	tr := g.tabs.TabRect(indexOf(g.n.panels, id))
	wr := g.tabs.WindowRect()
	x, y := wr.X+tr.X+tr.W/2, wr.Y+tr.Y+tr.H/2
	h.Move(x, y)
	h.MouseDown(window.ButtonLeft, x, y)
	// Straight down, out of the bar, so the tab leaves it.
	dy := 150.0
	if y+dy > 590 {
		dy = -150
	}
	for k := 1; k <= 6; k++ {
		h.Move(x, y+dy*float64(k)/6)
	}
	if h.Root().Dragging() == nil {
		t.Fatalf("dragging %s: no drag started", id)
	}
	for k := 1; k <= 6; k++ {
		f := float64(k) / 6
		h.Move(x+(to.X-x)*f, y+dy+(to.Y-y-dy)*f)
	}
	h.MouseUp(window.ButtonLeft, to.X, to.Y)
	h.Frame()
}

func TestDockNew(t *testing.T) {
	d, _, contents := testDock(t, "H(V([a b] [c]) C [d])", false)
	if got := layStr(d); got != "H(V([a b] [c]) C [d])" {
		t.Errorf("layout %s", got)
	}
	if !d.Shown("a") || d.Shown("e") || d.Panel("e") == nil || d.Panel("zz") != nil {
		t.Error("Shown or Panel wrong")
	}
	if contents["a"].Root() == nil || contents["b"].Root() != nil {
		t.Error("the selected panel's content is not the one shown")
	}
	for _, bad := range []func(){
		func() { New([]*Panel{nil}, Layout{}, nil) },
		func() { New([]*Panel{{ID: ""}}, Layout{}, nil) },
		func() { New([]*Panel{{ID: "a"}, {ID: "a"}}, Layout{}, nil) },
		func() { New([]*Panel{{ID: "a"}}, Layout{Version: 9}, nil) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("New did not panic on a programmer error")
				}
			}()
			bad()
		}()
	}
}

func TestDockDragZones(t *testing.T) {
	for _, tc := range []struct {
		name, start, id string
		to              func(d *Dock) gfx.Point
		want            string
	}{
		{"right of the center", "H([a] C [b] [c])", "a", func(d *Dock) gfx.Point {
			r := d.opt.Center.WidgetBase().WindowRect()
			return gfx.Point{X: r.X + r.W - 10, Y: r.Y + r.H/2}
		}, "H(C [a] [b] [c])"},
		{"into a group's body", "H([a] C [b])", "a", func(d *Dock) gfx.Point {
			return winCenter(d.groups[d.m.group("b")])
		}, "H(C [b a*])"},
		{"below a group", "H([a] C [b])", "a", func(d *Dock) gfx.Point {
			r := d.groups[d.m.group("b")].WindowRect()
			return gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H - 20}
		}, "H(C V([b] [a]))"},
		{"the dock's bottom edge", "H([a] C [b])", "a", func(d *Dock) gfx.Point {
			return gfx.Point{X: 400, Y: 595}
		}, "V(H(C [b]) [a])"},
		{"onto a tab strip, before the first tab", "H([a] C [b c])", "a", func(d *Dock) gfx.Point {
			g := d.groups[d.m.group("b")]
			wr, tr := g.tabs.WindowRect(), g.tabs.TabRect(0)
			return gfx.Point{X: wr.X + tr.X + 3, Y: wr.Y + tr.H/2}
		}, "H(C [a b c])"},
	} {
		d, h, _ := testDock(t, tc.start, false)
		changes := 0
		d.OnChange = func() { changes++ }
		tabDrag(t, d, h, tc.id, tc.to(d))
		if got := layStr(d); got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
		if changes == 0 {
			t.Errorf("%s: OnChange not called", tc.name)
		}
		if !d.ind.r.Empty() {
			t.Errorf("%s: indicator left showing", tc.name)
		}
	}
}

func TestDockDragRTL(t *testing.T) {
	// In a right-to-left layout the left edge is the End.
	d, h, _ := testDock(t, "H([a] C [b])", true)
	tabDrag(t, d, h, "b", gfx.Point{X: 5, Y: 300})
	if got := layStr(d); got != "H([a] C [b])" {
		// a is at the right (Start); b goes to the left edge, the End:
		// the layout's order is unchanged.
		t.Errorf("got %s", got)
	}
	tabDrag(t, d, h, "a", gfx.Point{X: 5, Y: 300})
	if got := layStr(d); got != "H(C [b] [a])" {
		t.Errorf("got %s", got)
	}
}

func TestDockGripDragsGroup(t *testing.T) {
	d, h, _ := testDock(t, "H([a b*] C [c])", false)
	g := d.groups[d.m.group("a")]
	p := winCenter(g.grip)
	to := winCenter(d.groups[d.m.group("c")])
	h.Move(p.X, p.Y)
	h.MouseDown(window.ButtonLeft, p.X, p.Y)
	for k := 1; k <= 8; k++ {
		f := float64(k) / 8
		h.Move(p.X+(to.X-p.X)*f, p.Y+(to.Y-p.Y)*f)
	}
	h.MouseUp(window.ButtonLeft, to.X, to.Y)
	h.Frame()
	if got := layStr(d); got != "H(C [c a b*])" {
		t.Errorf("got %s", got)
	}
}

func TestDockCommands(t *testing.T) {
	d, h, contents := testDock(t, "H([a b] C [c])", false)
	if !d.Move("c", "", Bottom) || layStr(d) != "V(H([a b] C) [c])" {
		t.Errorf("Move to bottom: %s", layStr(d))
	}
	if !d.Move("a", "c", Tab) || layStr(d) != "V(H([b] C) [c a*])" {
		t.Errorf("Move into c's group: %s", layStr(d))
	}
	if d.Move("zz", "", Top) || d.Move("a", "zz", Tab) {
		t.Error("a move of an unknown panel worked")
	}
	if !d.Close("b") || d.Shown("b") || d.Close("b") {
		t.Error("Close")
	}
	if !d.Show("b") || !d.Shown("b") || layStr(d) != "V(H([b] C) [c a*])" {
		t.Errorf("Show: %s", layStr(d))
	}
	d.Show("c") // selects its tab
	if got := layStr(d); got != "V(H([b] C) [c a])" || contents["c"].Root() == nil {
		t.Errorf("Show of an open panel: %s", got)
	}
	d.SetTitle("a", "Renamed")
	g := d.groups[d.m.group("a")]
	if g.tabs.Title(1) != "Renamed" || d.Panel("a").Title != "Renamed" {
		t.Error("SetTitle")
	}
	d.ResetLayout()
	if got := layStr(d); got != "H([a b] C [c])" {
		t.Errorf("ResetLayout: %s", got)
	}
	// From the menu: Move to Top, announced, with OnChange.
	changes := 0
	d.OnChange = func() { changes++ }
	d.moveToEdge("c", Top)
	if got := layStr(d); got != "V([c] H([a b] C))" || changes != 1 {
		t.Errorf("menu Move to Top: %s, %d changes", got, changes)
	}
	h.Frame()
}

func TestDockCloseButton(t *testing.T) {
	d, h, _ := testDock(t, "H([a b] C)", false)
	refuse := true
	d.Panel("a").OnClose = func() bool { return !refuse }
	d.closeByUser("a")
	if !d.Shown("a") {
		t.Error("OnClose returning false did not keep the panel")
	}
	refuse = false
	d.closeByUser("a")
	if d.Shown("a") {
		t.Error("the panel stayed open")
	}
	d.Panel("b").NoClose = true
	d.closeByUser("b")
	if !d.Shown("b") {
		t.Error("a NoClose panel closed")
	}
	h.Frame()
}

func TestDockSetLayout(t *testing.T) {
	d, _, _ := testDock(t, "H([a] C [b])", false)
	before := layStr(d)
	if err := d.SetLayout(Layout{Version: LayoutVersion + 1}); !errors.Is(err, ErrBadLayout) {
		t.Errorf("SetLayout of a newer version: %v", err)
	}
	if layStr(d) != before {
		t.Error("a refused layout changed the dock")
	}
	l := d.Layout()
	l.Root = lay(t, "V(H([b] C) [a])")
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if got := layStr(d); got != "V(H([b] C) [a])" {
		t.Errorf("got %s", got)
	}
	// Sizes the user gives the panes are in Layout.
	p := d.splits[d.m.root].p
	sz := p.Sizes()
	sz[1] = 177
	p.SetSizes(sz)
	if got := d.Layout().Root.Children[1].Size; got != 177 {
		t.Errorf("size in Layout %v, want 177", got)
	}
}

func TestDockF6(t *testing.T) {
	d, h, _ := testDock(t, "H([a] C [b])", false)
	r := h.Root()
	r.SetFocus(d.opt.Center) // F6 goes where the focus is: start in the editor
	var stops []widget.Widget
	for range 4 {
		h.Press(window.KeyF6, 0)
		stops = append(stops, r.Focus())
	}
	ga, gb := d.groups[d.m.group("a")].tabs, d.groups[d.m.group("b")].tabs
	want := []widget.Widget{gb, ga, d.opt.Center, gb}
	for i := range want {
		if stops[i] != want[i] {
			t.Errorf("F6 stop %d: %T %p, want %T %p", i, stops[i], stops[i], want[i], want[i])
		}
	}
	h.Press(window.KeyF6, window.ModShift)
	if r.Focus() != d.opt.Center {
		t.Error("Shift+F6 did not go back")
	}
}

func TestDockMenuAndAccess(t *testing.T) {
	d, h, _ := testDock(t, "H([a] C [b])", false)
	if e := h.Find(a11y.RoleGroup, "Panel a"); e == nil {
		t.Error("no group node named after its panel")
	}
	h.Root().SetFocus(d.groups[d.m.group("a")].tabs)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	item := h.Find(a11y.RoleMenuItem, "Move to Bottom")
	if item == nil {
		t.Fatal("no Move to Bottom in the group menu")
	}
	item.Click()
	h.Frame()
	if got := layStr(d); got != "V(H(C [b]) [a])" {
		t.Errorf("after Move to Bottom: %s", got)
	}
}

func TestDockFocusSurvivesMoves(t *testing.T) {
	d, h, _ := testDock(t, "H([a] C [b] [c])", false)
	r := h.Root()
	r.SetFocus(d.groups[d.m.group("a")].tabs)
	d.moveToEdge("a", Bottom)
	if g := d.groups[d.m.group("a")]; r.Focus() != g.tabs {
		t.Errorf("focus after Move to Bottom: %T, want a's new tab bar", r.Focus())
	}
	// A dragged tab takes the focus; it follows the panel.
	tabDrag(t, d, h, "c", gfx.Point{X: 400, Y: 5})
	if g := d.groups[d.m.group("c")]; r.Focus() != g.tabs {
		t.Errorf("focus after a drag: %T, want c's new tab bar", r.Focus())
	}
	r.SetFocus(d.opt.Center)
	d.Move("b", "", Top)
	if r.Focus() != d.opt.Center {
		t.Errorf("focus after another panel moved: %T, want the center", r.Focus())
	}
}

func TestDockF6FromContent(t *testing.T) {
	var ps []*Panel
	fields := map[string]*widget.TextField{}
	for _, id := range []string{"a", "b", "c"} {
		f := widget.NewTextField("")
		fields[id] = f
		ps = append(ps, &Panel{ID: id, Title: id, Content: f})
	}
	d := New(ps, Layout{Root: lay(t, "H([a] [b] [c])")}, nil)
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	h.Root().SetFocus(fields["b"])
	h.Press(window.KeyF6, 0)
	if h.Root().Focus() != d.groups[d.m.group("c")].tabs {
		t.Errorf("F6 from b's content went to %T, want c's tabs", h.Root().Focus())
	}
}

// A tab moved to the first or last place with a sideways overshoot is
// reordered in its group, not moved to the area beside it (#159).
func TestDockReorderOvershoot(t *testing.T) {
	for _, tc := range []struct {
		id   string
		past float64 // beyond the bar's end (> 0) or start
		want string
	}{
		{"a", 60, "H([b a*] [c d] C)"},
		{"d", -60, "H([a b] [d c] C)"},
	} {
		d, h, _ := testDock(t, "H([a b] [c d] C)", false)
		g := d.groups[d.m.group(tc.id)]
		wr, tr := g.tabs.WindowRect(), g.tabs.TabRect(indexOf(g.n.panels, tc.id))
		x, y := wr.X+tr.X+tr.W/2, wr.Y+wr.H/2
		to := wr.X + tc.past
		if tc.past > 0 {
			to += wr.W
		}
		h.Move(x, y)
		h.MouseDown(window.ButtonLeft, x, y)
		for k := 1; k <= 8; k++ {
			h.Move(x+(to-x)*float64(k)/8, y)
		}
		h.MouseUp(window.ButtonLeft, to, y)
		if got := layStr(d); got != tc.want {
			t.Errorf("%s dragged %v past the end: %s, want %s", tc.id, tc.past, got, tc.want)
		}
	}
}

func TestDockTopTabStrip(t *testing.T) {
	d, h, _ := testDock(t, "V([a b] H([c] C))", false)
	g := d.groups[d.m.group("a")]
	wr := g.tabs.WindowRect()
	if wr.Y > 2 {
		t.Fatalf("group a is not at the top: %v", wr)
	}
	end := g.tabs.TabRect(1)
	tabDrag(t, d, h, "c", gfx.Point{X: wr.X + end.X + end.W + 5, Y: wr.Y + 5})
	if got := layStr(d); got != "V([a b c*] C)" {
		t.Errorf("drop on the top tab strip: %s", got)
	}
}
