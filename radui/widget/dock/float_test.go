package dock

import (
	"errors"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// fakeTools makes the Dock open each floating window as a harness of
// its own, and returns the harnesses by content and the options each
// window was opened with.
func fakeTools(t *testing.T) (map[widget.Widget]*widgettest.Harness, map[widget.Widget]widget.ToolWindowOptions) {
	t.Helper()
	hs := map[widget.Widget]*widgettest.Harness{}
	opts := map[widget.Widget]widget.ToolWindowOptions{}
	old := openTool
	openTool = func(r *widget.Root, content widget.Widget, o *widget.ToolWindowOptions) (*widget.Root, error) {
		h := widgettest.New(t, content, &widgettest.Options{Width: 300, Height: 200})
		hs[content] = h
		opts[content] = *o
		return h.Root(), nil
	}
	t.Cleanup(func() { openTool = old })
	return hs, opts
}

// floatOf returns the view of the float that holds panel id.
func floatOf(t *testing.T, d *Dock, id string) *floatView {
	t.Helper()
	f := d.m.floatOf(d.m.group(id))
	if f == nil {
		t.Fatalf("%s does not float", id)
	}
	fv := d.floats[f]
	if fv == nil || fv.root == nil {
		t.Fatalf("%s: no window", id)
	}
	return fv
}

func TestFloatAndRedock(t *testing.T) {
	hs, _ := fakeTools(t)
	d, h, contents := testDock(t, "H([a b] C [d])", false)
	changes := 0
	d.OnChange = func() { changes++ }
	if !d.Float("b") || !d.Floating("b") || d.Floating("a") {
		t.Fatal("Float(b) did not float it alone")
	}
	if got := layStr(d); got != "H([a] C [d]); [b]" {
		t.Fatalf("after Float: %s", got)
	}
	fv := floatOf(t, d, "b")
	fh := hs[fv.box]
	if fh == nil || fh.Root().Content() != fv.box {
		t.Fatal("float box is not the window's content")
	}
	fh.Frame()
	if contents["b"].Root() != fh.Root() {
		t.Fatal("b's content is not in the float's window")
	}
	if !d.Float("b") {
		t.Fatal("Float of a panel floating alone should report true")
	}
	if l := d.Layout(); len(l.Floating) != 1 || l.Floating[0].Group.Panels[0] != "b" {
		t.Fatalf("Layout floats: %+v", l.Floating)
	}
	if !d.Redock("b") || d.Floating("b") || d.Redock("b") {
		t.Fatal("Redock(b)")
	}
	if got := layStr(d); got != "H([a b*] C [d])" {
		t.Fatalf("after Redock: %s", got)
	}
	h.Frame()
	if contents["b"].Root() != h.Root() || fh.Root().Content() != nil {
		t.Fatal("b's content did not come back, or the float window stayed")
	}
	if changes != 0 {
		t.Fatalf("Float and Redock called OnChange %d times", changes)
	}
	if d.Float("nope") || d.Floating("nope") || d.Redock("nope") {
		t.Fatal("unknown panel")
	}
	d.Close("c")
	if d.Float("c") {
		t.Fatal("a closed panel floated")
	}
}

func TestFloatRefused(t *testing.T) {
	// No fake: the harness's host is not a window.Window, so the tool
	// window cannot open and the panel stays where it was.
	d, _, _ := testDock(t, "H([a b] C [d])", false)
	if d.Float("b") || d.Floating("b") {
		t.Fatal("floated without a window host")
	}
	if got := layStr(d); got != "H([a b] C [d])" {
		t.Fatalf("layout changed: %s", got)
	}
	// A layout with a float docks it there.
	l := Layout{Root: lay(t, "H([a] C [d])"), Floating: []Float{{Group: Node{Panels: []string{"b"}}}}}
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if d.Floating("b") || !d.Shown("b") {
		t.Fatalf("b: %s", layStr(d))
	}

	fakeTools(t)
	d.panels["a"].NoFloat = true
	if d.Float("a") || d.floatItem("a") != nil {
		t.Fatal("NoFloat panel floats")
	}
	ps := []*Panel{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}
	d2 := New(ps, Layout{Root: lay(t, "H([a b] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}}}}}, &Options{Floating: FloatNone})
	widgettest.New(t, d2, nil)
	if d2.Floating("b") || d2.Float("a") || d2.floatItem("a") != nil {
		t.Fatal("FloatNone: panels float")
	}
	// Not in a Root.
	d3 := New(ps, Layout{Root: lay(t, "H([a b] C)")}, nil)
	if d3.Float("a") {
		t.Fatal("floated in no Root")
	}
}

func TestFloatPendingUntilShown(t *testing.T) {
	hs, opts := fakeTools(t)
	ps := []*Panel{{ID: "a", Title: "A"}, {ID: "b", Title: "B"}}
	win := widget.SavedWindow{Width: 320, Height: 240, Positioned: true, X: 100, Y: 50}
	d := New(ps, Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}}, Window: win}}}, nil)
	if !d.pending || len(hs) != 0 {
		t.Fatal("a float opened in no Root")
	}
	h := widgettest.New(t, d, nil)
	h.Frame()
	fv := floatOf(t, d, "b")
	o := opts[fv.box]
	if o.Width != 320 || o.Height != 240 || !o.Positioned || o.ScreenX != 100 || o.ScreenY != 50 || o.Title != "B" {
		t.Fatalf("window options %+v", o)
	}
	if d.pending {
		t.Fatal("still pending")
	}
	// Out of range values are not passed on.
	win = widget.SavedWindow{Width: 1 << 20, Height: 5, Positioned: true, X: 1 << 20}
	if err := d.SetLayout(Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}}, Window: win}}}); err != nil {
		t.Fatal(err)
	}
	fv = floatOf(t, d, "b")
	if o := opts[fv.box]; o.Width != 0 || o.Height != 0 || o.Positioned {
		t.Fatalf("bad window passed on: %+v", o)
	}
}

func TestFloatCloseButton(t *testing.T) {
	fakeTools(t)
	d, _, _ := testDock(t, "H([a] C [d])", false)
	ask := true
	d.panels["b"].OnClose = func() bool { return ask }
	d.panels["c"].NoClose = true
	d.Show("b")
	d.Show("c")
	if !d.Float("b") {
		t.Fatal("Float(b)")
	}
	fv := floatOf(t, d, "b")
	// c joins b's float as a tab.
	dr := d.newDrag([]string{"c"}, "c")
	if fv.box.DragOver(dr, gfx.Point{X: 150, Y: 150}) == 0 {
		t.Fatal("float refused c")
	}
	fv.box.DragDrop(dr, gfx.Point{X: 150, Y: 150}, 0)
	if d.m.floatOf(d.m.group("c")) != fv.f {
		t.Fatalf("c not in b's float: %s", layStr(d))
	}
	ask = false
	d.m.group("b").sel = "b"
	d.closeFloat(fv)
	if !d.Floating("b") || d.Floating("c") || !d.Shown("c") {
		t.Fatalf("refused close: %s", layStr(d))
	}
	ask = true
	d.closeFloat(floatOf(t, d, "b"))
	if d.Shown("b") || len(d.m.floats) != 0 || len(d.floats) != 0 {
		t.Fatalf("closed: %s", layStr(d))
	}
	// Show brings b back in a floating window.
	d.Show("b")
	if !d.Floating("b") {
		t.Fatalf("b reopened docked: %s", layStr(d))
	}
}

func TestFloatDropTarget(t *testing.T) {
	fakeTools(t)
	d, _, _ := testDock(t, "H([a b] C [d])", false)
	d.panels["d"].NoFloat = true
	d.Float("b")
	fv := floatOf(t, d, "b")
	fh := fv.root
	_ = fh
	// Another Dock's drag and a NoFloat panel are refused.
	other, _, _ := testDock(t, "H([a] C)", false)
	if fv.box.DragOver(other.newDrag([]string{"a"}, "a"), gfx.Point{X: 10, Y: 150}) != 0 {
		t.Fatal("took another dock's panel")
	}
	if fv.box.DragOver(d.newDrag([]string{"d"}, "d"), gfx.Point{X: 10, Y: 150}) != 0 {
		t.Fatal("took a NoFloat panel")
	}
	// A drop on the tab strip, before b.
	fv.box.tree.WidgetBase().Arrange()
	dr := d.newDrag([]string{"a"}, "a")
	if fv.box.DragOver(dr, gfx.Point{X: 15, Y: 5}) == 0 {
		t.Fatal("refused a on the strip")
	}
	fv.box.DragDrop(dr, gfx.Point{X: 15, Y: 5}, 0)
	if got := layStr(d); got != "H(C [d]); [a b]" {
		t.Fatalf("after drop: %s", got)
	}
	// Dragging the float's only group back onto the dock docks it; the
	// window closes.
	if !d.Redock("a") || !d.Redock("b") || len(d.floats) != 0 {
		t.Fatalf("redock: %s", layStr(d))
	}
	if got := layStr(d); got != "H([a b*] C [d])" {
		t.Fatalf("after redock: %s", got)
	}
}

func TestDroppedOutsideFloats(t *testing.T) {
	_, opts := fakeTools(t)
	d, _, _ := testDock(t, "H([a b] C [d])", false)
	changes := 0
	d.OnChange = func() { changes++ }
	d.droppedOutside([]string{"b"}, "b", 500, 400, true)
	fv := floatOf(t, d, "b")
	if o := opts[fv.box]; !o.Positioned || o.ScreenX != 500-floatGrab || o.ScreenY != 400-floatGrab/2 {
		t.Fatalf("window options %+v", o)
	}
	if changes != 1 {
		t.Fatalf("OnChange %d times", changes)
	}
	// A float dropped outside again stays.
	d.droppedOutside([]string{"b"}, "b", 0, 0, false)
	if changes != 1 || floatOf(t, d, "b") != fv {
		t.Fatal("a float dropped outside changed")
	}
	// A whole group without a point.
	d.droppedOutside([]string{"a"}, "a", 0, 0, false)
	if got := layStr(d); got != "H(C [d]); [b]; [a]" {
		t.Fatalf("after: %s", got)
	}
	// The menu docks it, and floats it again at the same window.
	items := d.floatItem("a")
	if len(items) != 1 || items[0].Label != "Dock" {
		t.Fatalf("float item %+v", items)
	}
	floatOf(t, d, "a").f.win = widget.SavedWindow{Width: 222, Height: 111}
	items[0].Action()
	if d.Floating("a") {
		t.Fatal("Dock item did not dock")
	}
	items = d.floatItem("a")
	if len(items) != 1 || items[0].Label != "Float" {
		t.Fatalf("float item %+v", items)
	}
	items[0].Action()
	if o := opts[floatOf(t, d, "a").box]; o.Width != 222 || o.Height != 111 {
		t.Fatalf("refloated at %+v", o)
	}
}

func TestFloatFocusSurvivesRebuild(t *testing.T) {
	hs, _ := fakeTools(t)
	d, _, _ := testDock(t, "H([a] C [d])", false)
	d.Show("b")
	d.Float("b")
	fv := floatOf(t, d, "b")
	fr := fv.root
	fr.SetFocus(d.groups[d.m.group("b")].tabs)
	d.Move("d", "", Top) // rebuilds everything
	if fr.Focus() != d.groups[d.m.group("b")].tabs {
		t.Fatal("the float's tab bar lost the focus")
	}
	if len(hs) != 1 {
		t.Fatalf("%d windows opened", len(hs))
	}
}

func TestFloatFailKeepsPlace(t *testing.T) {
	fakeTools(t)
	d, _, _ := testDock(t, "H([a] C [d])", false)
	d.Show("b")
	d.Float("b")
	fv := floatOf(t, d, "b")
	dr := d.newDrag([]string{"a"}, "a")
	fv.box.DragDrop(dr, gfx.Point{X: 150, Y: 150}, 0)
	if got := layStr(d); got != "H(C [d]); [b a*]" {
		t.Fatalf("setup: %s", got)
	}
	old := openTool
	openTool = func(*widget.Root, widget.Widget, *widget.ToolWindowOptions) (*widget.Root, error) {
		return nil, errors.New("no window")
	}
	defer func() { openTool = old }()
	if d.Float("b") {
		t.Fatal("floated with a failing window")
	}
	if got := layStr(d); got != "H(C [d]); [b a*]" {
		t.Fatalf("tearing b out of its float failed into %s", got)
	}
}

func TestNoFloatPanelInLayout(t *testing.T) {
	fakeTools(t)
	d, _, _ := testDock(t, "H([a] C [d])", false)
	d.panels["b"].NoFloat = true
	l := Layout{Root: lay(t, "H([a] C [d])"), Floating: []Float{{Group: Node{Panels: []string{"b", "c"}}}}}
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if d.Floating("b") || !d.Shown("b") || !d.Floating("c") {
		t.Fatalf("NoFloat b: %s", layStr(d))
	}
}

// A Dock taken out of its window closes its floating windows, keeping
// them in Layout, and opens them again when it is shown again; moving
// within the tree keeps them.
func TestFloatsFollowTheDock(t *testing.T) {
	hs, _ := fakeTools(t)
	d, h, _ := testDock(t, "H([a b] C [d])", false)
	d.Float("b")
	fv := floatOf(t, d, "b")
	first := hs[fv.box]
	h.Root().SetContent(widget.Column(d)) // moved within the tree
	h.Frame()
	if floatOf(t, d, "b").root != first.Root() {
		t.Fatal("a move within the tree reopened the float")
	}
	h.Root().SetContent(widget.NewLabel("elsewhere"))
	h.Frame()
	if first.Root().Content() != nil || fv.root != nil {
		t.Fatal("the float stayed open after the Dock left its window")
	}
	if len(d.Layout().Floating) != 1 {
		t.Fatal("Layout lost the float")
	}
	h.Root().SetContent(d)
	h.Frame()
	if fv := floatOf(t, d, "b"); fv.root == first.Root() || hs[fv.box].Root() != fv.root {
		t.Fatal("the float did not open again")
	}
}

func TestFloatWindowCleaned(t *testing.T) {
	m := mk(t, "H([a] C)")
	l := Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}},
		Window: widget.SavedWindow{Width: -5, Height: 10, Positioned: true, X: math.MinInt, Y: 0, Monitor: "x"}}}}
	if err := m.apply(&l, (*Options)(nil).limits()); err != nil {
		t.Fatal(err)
	}
	w := m.layout().Floating[0].Window
	if w != (widget.SavedWindow{}) {
		t.Fatalf("kept %+v", w)
	}
}
