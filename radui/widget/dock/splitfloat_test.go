package dock

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// floated returns a model of "H([a b c d] C)" with a floating, and b, c
// and d moved in by drop as fn says.
func floated(t *testing.T) *model {
	t.Helper()
	m := mk(t, "H([a b c d] C)")
	m.float([]string{"a"}, "a", widget.SavedWindow{})
	return m
}

func TestFloatSplits(t *testing.T) {
	for _, tc := range []struct {
		side Side
		want string
	}{
		{Start, "H([c d] C); H([b] [a])"},
		{End, "H([c d] C); H([a] [b])"},
		{Top, "H([c d] C); V([b] [a])"},
		{Bottom, "H([c d] C); V([a] [b])"},
	} {
		m := floated(t)
		if !m.drop([]string{"b"}, "b", target{group: m.group("a"), side: tc.side}) {
			t.Fatalf("%v: no change", tc.side)
		}
		checkModel(t, m)
		if got := strNoSize(m); got != tc.want {
			t.Errorf("%v: got %s, want %s", tc.side, got, tc.want)
		}
		// The two halves share the window.
		r := m.floats[0].root
		if a, b := r.kids[0], r.kids[1]; !a.fill || !b.fill || a.size != b.size {
			t.Errorf("%v: shares %v %v %v %v", tc.side, a.fill, a.size, b.fill, b.size)
		}
		// Along the window's edge too, and nested the other way.
		for _, edge := range []Side{Start, End, Top, Bottom} {
			if !m.drop([]string{"c"}, "c", target{float: m.floats[0], side: edge}) {
				t.Fatalf("%v then %v: no change", tc.side, edge)
			}
			checkModel(t, m)
			if got := len(panelsIn(m.floats[0].root)); got != 3 {
				t.Fatalf("%v then edge %v: %d panels in the float: %s", tc.side, edge, got, str(m))
			}
		}
	}
}

// strNoSize is str without the sizes of fixed areas.
func strNoSize(m *model) string {
	s := str(m)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == ':' {
			for i+1 < len(s) && (s[i+1] >= '0' && s[i+1] <= '9' || s[i+1] == 'x') {
				i++
			}
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

// A third area beside two halves takes a third, not all or nothing.
func TestFloatEdgeShares(t *testing.T) {
	m := floated(t)
	m.drop([]string{"b"}, "b", target{group: m.group("a"), side: End})
	m.drop([]string{"c"}, "c", target{float: m.floats[0], side: End})
	r := m.floats[0].root
	if len(r.kids) != 3 || strNoSize(m) != "H([d] C); H([a] [b] [c])" {
		t.Fatalf("got %s", str(m))
	}
	// A Fill area's zero size counts as 1.
	share := func(i int) float64 {
		if s := r.kids[i].size; s != 0 {
			return s
		}
		return 1
	}
	if !r.kids[2].fill || share(2) != share(0) || share(2) != share(1) {
		t.Errorf("shares %v %v %v", share(0), share(1), share(2))
	}
	// Splitting one area of them halves that area only.
	m.drop([]string{"d"}, "d", target{group: m.group("b"), side: End})
	r = m.floats[0].root
	if len(r.kids) != 4 {
		t.Fatalf("after splitting b: %s", str(m))
	}
	if share(1) != share(2) || share(1)*2 != share(0) || share(3) != share(0) {
		t.Errorf("after splitting b: %v %v %v %v", share(0), share(1), share(2), share(3))
	}
}

func TestFloatSplitMoves(t *testing.T) {
	m := mk(t, "H([a b] C [c d])")
	m.float([]string{"a"}, "a", widget.SavedWindow{Width: 300, Height: 200})
	// Dock.Move's path: beside a floating panel.
	if !m.move("c", "a", Bottom) || strNoSize(m) != "H([b] C [d]); V([a] [c])" {
		t.Fatalf("move beside a float panel: %s", str(m))
	}
	// Nothing left to move beside: a window's only contents.
	if m.drop([]string{"a", "c"}, "a", target{float: m.floats[0], side: Top}) {
		t.Error("moved a window beside itself")
	}
	if m.drop([]string{"a"}, "a", target{float: &floatWin{}, side: Top}) {
		t.Error("moved into a window that is gone")
	}
	if m.drop([]string{"a"}, "a", target{float: m.floats[0], side: Tab}) {
		t.Error("a tab along a window's edge")
	}
	// Each redocks where it was; the split collapses, then the window goes.
	if !m.redock("c") || len(m.floats) != 1 || strNoSize(m) != "H([b] C [c d*]); [a]" && strNoSize(m) != "H([b] C [c d]); [a]" {
		t.Fatalf("redock c: %s", str(m))
	}
	if !m.redock("a") || len(m.floats) != 0 || strNoSize(m) != "H([a b] C [c d])" && strNoSize(m) != "H([a b*] C [c d])" {
		t.Fatalf("redock a: %s", str(m))
	}
}

// A panel closed out of a split floating window comes back to its side.
func TestFloatSplitCloseShow(t *testing.T) {
	for _, side := range []Side{Start, End, Top, Bottom} {
		m := floated(t)
		m.drop([]string{"b"}, "b", target{group: m.group("a"), side: side})
		want := str(m)
		for _, id := range []string{"a", "b"} {
			if !m.close(id) || len(m.floats) != 1 {
				t.Fatalf("close %s: %s", id, str(m))
			}
			if !m.show(id) {
				t.Fatalf("show %s", id)
			}
			checkModel(t, m)
			if got := str(m); got != want {
				t.Errorf("%v: closed and shown %s: got %s, want %s", side, id, got, want)
			}
		}
	}
	// Beside an area that is itself split.
	m := floated(t)
	m.drop([]string{"b"}, "b", target{group: m.group("a"), side: End})
	m.drop([]string{"c"}, "c", target{group: m.group("b"), side: Bottom})
	want := strNoSize(m)
	m.close("a")
	m.show("a")
	checkModel(t, m)
	if got := strNoSize(m); got != want {
		t.Errorf("got %s, want %s", got, want)
	}
}

func TestFloatSplitLayout(t *testing.T) {
	d, _, _ := testDock(t, "H([a b c] C [d])", false)
	fakeTools(t)
	d.Float("a")
	// A window without splits is written as radgo 0.5 reads it.
	l := d.Layout()
	if l.Version != 1 || len(l.Floating) != 1 || len(l.Floating[0].Group.Children) != 0 || l.Floating[0].Group.Panels[0] != "a" {
		t.Fatalf("plain float: %+v", l)
	}
	if !d.Move("b", "a", Bottom) || !d.Move("c", "b", Tab) {
		t.Fatal("Move into the float")
	}
	l = d.Layout()
	g := l.Floating[0].Group
	if g.Axis != widget.Vertical || len(g.Children) != 2 || len(g.Panels) != 0 ||
		g.Children[1].Selected != "c" || len(g.Children[1].Panels) != 2 {
		t.Fatalf("split float: %+v", g)
	}
	b, err := toml.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var back Layout
	if err := toml.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	d.ResetLayout()
	if d.Floating("a") {
		t.Fatal("ResetLayout")
	}
	if err := d.SetLayout(back); err != nil {
		t.Fatalf("SetLayout: %v\n%s", err, b)
	}
	if got := layStr(d); got != "H(C [d]); V([a] [b c*])" {
		t.Errorf("restored %s from\n%s", got, b)
	}
	fv := floatOf(t, d, "a")
	if d.m.floatOf(d.m.group("c")) != fv.f || d.groups[d.m.group("c")].Root() != fv.root || len(d.splits) != 2 {
		t.Errorf("the restored window does not show its areas: %d splits", len(d.splits))
	}
	// Over the limits the whole layout is refused.
	d2 := New([]*Panel{{ID: "a"}}, Layout{}, &Options{MaxDepth: 1})
	if err := d2.SetLayout(back); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxDepth 1: %v", err)
	}
}

// With floating off, a split floating window is docked at the End as it
// was.
func TestFloatSplitNoFloat(t *testing.T) {
	for _, tc := range []struct {
		name string
		axis widget.Axis
		root string
		want string
	}{
		{"side by side", widget.Horizontal, "H([c] C)", "H([c] C [a] [b])"},
		{"one above the other", widget.Vertical, "H([c] C)", "H([c] C V([a] [b]))"},
		{"into a column", widget.Horizontal, "V(C [c])", "H(V(C [c]) [a] [b])"},
	} {
		m := newModel(ids5, true)
		m.noFloat = true
		l := Layout{Root: lay(t, tc.root), Floating: []Float{{Group: Node{Axis: tc.axis, Children: []Node{
			{Panels: []string{"a"}, Fill: true}, {Panels: []string{"b"}, Fill: true},
		}}}}}
		if err := m.apply(&l, (*Options)(nil).limits()); err != nil {
			t.Fatal(err)
		}
		checkModel(t, m)
		if got := strNoSize(m); got != tc.want || len(m.floats) != 0 {
			t.Errorf("%s: got %s, want %s", tc.name, got, tc.want)
		}
		if tc.axis == widget.Horizontal {
			fills := 0
			for _, k := range m.root.kids {
				if k.fill {
					fills++
				}
			}
			if fills != 1 {
				t.Errorf("%s: %d areas fill the dock's row", tc.name, fills)
			}
		}
	}
	// A panel that may not float leaves its split window.
	fakeTools(t)
	d, _, _ := testDock(t, "H([c] C)", false)
	d.panels["b"].NoFloat = true
	l := Layout{Root: lay(t, "H([c] C)"), Floating: []Float{{Group: Node{Children: []Node{{Panels: []string{"a"}}, {Panels: []string{"b"}}}}}}}
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if !d.Floating("a") || d.Floating("b") || !d.Shown("b") {
		t.Fatalf("got %s", layStr(d))
	}
}

// splitFloat returns a dock with b above a in one floating window, and
// that window's harness.
func splitFloat(t *testing.T) (*Dock, *floatView, *widgettest.Harness) {
	t.Helper()
	hs, _ := fakeTools(t)
	d, _, _ := testDock(t, "H([a b] C [c d])", false)
	d.Float("a")
	if !d.Move("b", "a", Top) {
		t.Fatal("Move")
	}
	fv := floatOf(t, d, "a")
	h := hs[fv.box]
	h.Frame()
	return d, fv, h
}

func TestFloatDragSplits(t *testing.T) {
	hs, _ := fakeTools(t)
	d, _, _ := testDock(t, "H([a] C [b])", false)
	d.Show("c")
	d.Move("c", "a", Tab)
	d.Float("a")
	d.Move("c", "a", Tab)
	fv := floatOf(t, d, "a")
	h := hs[fv.box]
	h.Frame()
	// Drag c's tab to the right of the window's only group.
	tabDrag(t, d, h, "c", gfx.Point{X: 260, Y: 110})
	if got := layStr(d); got != "H(C [b]); H([a] [c])" {
		t.Fatalf("dragged to the right: %s", got)
	}
	// And a's tab to the bottom edge of the window.
	tabDrag(t, d, h, "a", gfx.Point{X: 150, Y: 195})
	if got := layStr(d); got != "H(C [b]); V([c] [a])" {
		t.Fatalf("dragged to the bottom edge: %s", got)
	}
	if !fv.box.ind.r.Empty() {
		t.Error("indicator left showing")
	}
}

func TestFloatDropZones(t *testing.T) {
	d, fv, h := splitFloat(t)
	h.Frame()
	dr := d.newDrag([]string{"c"}, "c")
	ga := d.groups[d.m.group("a")]
	r := rectIn(ga, fv.box)
	for _, tc := range []struct {
		name string
		pos  gfx.Point
		want gfx.Rect
	}{
		{"right half of a's group", gfx.Point{X: r.X + r.W*0.85, Y: r.Y + r.H*0.6}, gfx.Rect{X: r.X + r.W/2, Y: r.Y, W: r.W / 2, H: r.H}},
		{"a's middle: a tab", gfx.Point{X: r.X + r.W/2, Y: r.Y + ga.header() + (r.H-ga.header())/2}, r},
		// The window's column has two areas: its edge gives a third.
		{"the window's bottom edge", gfx.Point{X: 150, Y: 196}, gfx.Rect{Y: 200 - 200.0/3, W: 300, H: 200.0 / 3}},
		{"the window's left edge", gfx.Point{X: 4, Y: 150}, gfx.Rect{W: 150, H: 200}},
	} {
		if fv.box.DragOver(dr, tc.pos) != window.DragMove {
			t.Errorf("%s: refused", tc.name)
			continue
		}
		if got := fv.box.ind.r; abs(got.X-tc.want.X)+abs(got.Y-tc.want.Y)+abs(got.W-tc.want.W)+abs(got.H-tc.want.H) > 0.01 {
			t.Errorf("%s: indicator %v, want %v", tc.name, got, tc.want)
		}
		fv.box.DragLeave(dr)
		if !fv.box.ind.r.Empty() {
			t.Errorf("%s: indicator stayed", tc.name)
		}
	}
	// a is at the bottom edge already: moved there again, it takes half.
	own := d.newDrag([]string{"a"}, "a")
	if fv.box.DragOver(own, gfx.Point{X: 150, Y: 196}) != window.DragMove {
		t.Fatal("a refused at the bottom edge")
	}
	if got := fv.box.ind.r; got.H != 100 || got.Y != 100 {
		t.Errorf("a at its own edge: %v", got)
	}
	// The window holds only what is dragged: no edge to drop on.
	d.Redock("b")
	h.Frame()
	fv.box.tree.WidgetBase().Arrange()
	if z, _, _, ok := fv.box.drop(d.newDrag([]string{"a"}, "a"), gfx.Point{X: 4, Y: 150}); ok {
		t.Errorf("a window's edge took the whole window: %+v", z)
	}
}

func abs(f float64) float64 { return max(f, -f) }

func TestFloatSplitMenu(t *testing.T) {
	d, fv, h := splitFloat(t)
	// The window holds a too, so Move to End stays in the window.
	h.Root().SetFocus(d.groups[d.m.group("b")].tabs)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	item := h.Find(a11y.RoleMenuItem, "Move to End")
	if item == nil {
		t.Fatal("no Move to End in the float's group menu")
	}
	changes := 0
	d.OnChange = func() { changes++ }
	item.Click()
	h.Frame()
	if got := layStr(d); got != "H(C [c d]); H([a] [b])" || changes != 1 {
		t.Fatalf("Move to End: %s, %d changes", got, changes)
	}
	if h.Root().Focus() != d.groups[d.m.group("b")].tabs {
		t.Errorf("focus %T did not follow b", h.Root().Focus())
	}
	// Dock takes only that panel out; the split goes.
	d.redockByUser("b")
	if got := layStr(d); got != "H([b] C [c d]); [a]" {
		t.Fatalf("after Dock: %s", got)
	}
	// Alone in its window, Move to Bottom docks along the dock's edge.
	d.moveToEdge("a", Bottom)
	if d.Floating("a") || len(d.floats) != 0 || fv.open() {
		t.Fatalf("after Move to Bottom: %s", layStr(d))
	}
}

func TestMoveToWindow(t *testing.T) {
	fakeTools(t)
	d, h, _ := testDock(t, "H([a b] C [c d])", false)
	if d.windowItem("a") != nil {
		t.Fatal("Move to Window with no window")
	}
	d.Float("c")
	h.Frame()
	h.Root().SetFocus(d.groups[d.m.group("a")].tabs)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	sub := h.Find(a11y.RoleMenuItem, "Move to Window")
	if sub == nil {
		t.Fatal("no Move to Window in the menu")
	}
	items := d.windowItem("a")
	if len(items) != 1 || len(items[0].Submenu) != 1 || items[0].Submenu[0].Label != "Panel c" {
		t.Fatalf("items %+v", items)
	}
	changes := 0
	d.OnChange = func() { changes++ }
	items[0].Submenu[0].Action()
	if got := layStr(d); got != "H([b] C [d]); [c a*]" || changes != 1 {
		t.Fatalf("got %s, %d changes", got, changes)
	}
	if d.windowItem("a") != nil {
		t.Error("offered its own window")
	}
	d.panels["b"].NoFloat = true
	if d.windowItem("b") != nil {
		t.Error("offered to a NoFloat panel")
	}
}

func TestFloatF6(t *testing.T) {
	d, _, h := splitFloat(t)
	gb, ga := d.groups[d.m.group("b")].tabs, d.groups[d.m.group("a")].tabs
	h.Root().SetFocus(gb)
	h.Press(window.KeyF6, 0)
	if h.Root().Focus() != ga {
		t.Fatalf("F6 went to %T", h.Root().Focus())
	}
	h.Press(window.KeyF6, 0)
	if h.Root().Focus() != gb {
		t.Error("F6 did not wrap")
	}
	h.Press(window.KeyF6, window.ModShift)
	if h.Root().Focus() != ga {
		t.Error("Shift+F6 did not go back")
	}
}

func TestFloatSplitClose(t *testing.T) {
	d, fv, _ := splitFloat(t)
	d.Move("c", "a", End)
	d.panels["c"].NoClose = true
	refuse := true
	d.panels["b"].OnClose = func() bool { return !refuse }
	d.closeFloat(fv)
	// a closed, b refused and stays in the window, c cannot close and docks.
	if d.Shown("a") || !d.Floating("b") || d.Floating("c") || !d.Shown("c") {
		t.Fatalf("after close: %s", layStr(d))
	}
	refuse = false
	d.closeFloat(floatOf(t, d, "b"))
	if d.Shown("b") || len(d.floats) != 0 || len(d.m.floats) != 0 {
		t.Fatalf("after second close: %s", layStr(d))
	}
}

// The focus on a panel's content in a floating window survives a change
// elsewhere, which makes the window's widgets again.
func TestFloatContentFocusSurvives(t *testing.T) {
	hs, _ := fakeTools(t)
	var ps []*Panel
	fields := map[string]*widget.TextField{}
	for _, id := range []string{"a", "b", "c"} {
		f := widget.NewTextField("")
		fields[id] = f
		ps = append(ps, &Panel{ID: id, Title: id, Content: f})
	}
	d := New(ps, Layout{Root: lay(t, "H([a] [b] [c])")}, nil)
	widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	d.Float("a")
	d.Move("b", "a", End)
	fv := floatOf(t, d, "a")
	h := hs[fv.box]
	h.Frame()
	h.Root().SetFocus(fields["b"])
	d.Move("c", "", Top)
	h.Frame()
	if h.Root().Focus() != fields["b"] {
		t.Errorf("focus %T %p, want b's field", h.Root().Focus(), h.Root().Focus())
	}
}

// The window is named after the panel last put or selected in it.
func TestFloatTitle(t *testing.T) {
	d, fv, _ := splitFloat(t)
	if got := fv.f.title(); got != "b" {
		t.Errorf("title %q, want the panel moved in", got)
	}
	d.Move("c", "a", Tab)
	ga := d.groups[d.m.group("a")]
	ga.tabs.Select(0)
	ga.tabs.OnSelect(0)
	if got := fv.f.title(); got != "a" {
		t.Errorf("title %q after selecting a", got)
	}
	d.Close("a")
	if got := fv.f.title(); got != "b" {
		t.Errorf("title %q after a left, want the first group's", got)
	}
}

// A panel torn out of a split floating window whose new window cannot
// open goes back to its place in the split.
func TestFloatSplitTearFails(t *testing.T) {
	d, fv, _ := splitFloat(t)
	old := openTool
	openTool = func(*widget.Root, widget.Widget, *widget.ToolWindowOptions) (*widget.Root, error) {
		return nil, errors.New("no window")
	}
	defer func() { openTool = old }()
	// Uneven shares, which going back must not even out.
	fv.f.root.kids[0].size, fv.f.root.kids[1].size = 3, 1
	d.rebuild()
	want, before := strNoSize(d.m), d.Layout()
	if d.Float("b") {
		t.Fatal("floated with a failing window")
	}
	checkModel(t, d.m)
	if got := strNoSize(d.m); got != want || d.m.floatOf(d.m.group("b")) != fv.f {
		t.Errorf("got %s, want %s", got, want)
	}
	if got := d.Layout(); !reflect.DeepEqual(got, before) {
		t.Errorf("a failed Float changed the layout from\n%+v to\n%+v", before, got)
	}
}

// A screen reader hears a floating panel's new title on all its controls.
func TestFloatTitleAccess(t *testing.T) {
	a := &Panel{ID: "a", Title: "Untitled", Content: widget.NewTextField("")}
	d := New([]*Panel{a}, Layout{Root: lay(t, "H([a] C)")}, &Options{Center: widget.NewTextField("c"), Floating: FloatWindowsOrInside})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	if !d.Float("a") {
		t.Fatal("not floated")
	}
	h.Frame()
	h.Tree()
	d.SetTitle("a", "notes.txt")
	h.Frame()
	for _, n := range h.Tree().Nodes {
		if strings.Contains(n.Name, "Untitled") || strings.Contains(n.Description, "Untitled") {
			t.Errorf("stale %v: name %q description %q", n.Role, n.Name, n.Description)
		}
	}
}
