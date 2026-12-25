package dock

import (
	"math"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// insideDock is testDock with FloatWindowsOrInside: its harness is no
// window.Window, so panels float inside it.
func insideDock(t *testing.T, root string, rtl bool) (*Dock, *widgettest.Harness, map[string]*widget.TextField) {
	t.Helper()
	contents := map[string]*widget.TextField{}
	var ps []*Panel
	for _, id := range ids5 {
		f := widget.NewTextField("content " + id)
		contents[id] = f
		ps = append(ps, &Panel{ID: id, Title: "Panel " + id, Content: f})
	}
	d := New(ps, Layout{Root: lay(t, root)}, &Options{Center: widget.NewTextField(""), Floating: FloatWindowsOrInside})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	if rtl {
		h.Root().SetDirection(widget.DirRTL)
	}
	h.Frame()
	return d, h, contents
}

// frame returns the frame that panel id floats in.
func frame(t *testing.T, d *Dock, id string) *floatFrame {
	t.Helper()
	f := d.m.floatOf(d.m.group(id))
	if f == nil || d.floats[f] == nil || d.floats[f].frame == nil {
		t.Fatalf("%s does not float inside the window: %s", id, layStr(d))
	}
	return d.floats[f].frame
}

// dragFrom presses at from, moves to to and lets go.
func dragFrom(h *widgettest.Harness, from, to gfx.Point) {
	h.Move(from.X, from.Y)
	h.MouseDown(window.ButtonLeft, from.X, from.Y)
	for k := 1; k <= 8; k++ {
		f := float64(k) / 8
		h.Move(from.X+(to.X-from.X)*f, from.Y+(to.Y-from.Y)*f)
	}
	h.MouseUp(window.ButtonLeft, to.X, to.Y)
	h.Frame()
}

func TestInsideFloatAndRedock(t *testing.T) {
	d, h, contents := insideDock(t, "H([a b] C [d])", false)
	changes := 0
	d.OnChange = func() { changes++ }
	if !d.Float("b") || !d.Floating("b") || d.Floating("a") {
		t.Fatalf("Float(b): %s", layStr(d))
	}
	h.Frame()
	fr := frame(t, d, "b")
	if fr.Parent() != widget.Widget(d) || contents["b"].Root() != h.Root() {
		t.Fatal("b is not shown in the window")
	}
	r := rectIn(fr, d)
	if r.X < 0 || r.Y < 0 || r.X+r.W > 800 || r.Y+r.H > 600 || r.W < insideMinW || r.H < insideMinH {
		t.Fatalf("frame at %v", r)
	}
	if cr := contents["b"].WindowRect(); !r.Contains(gfx.Point{X: cr.X + 1, Y: cr.Y + 1}) || cr.H <= 0 {
		t.Errorf("b's content at %v is not in its frame %v", cr, r)
	}
	l := d.Layout()
	if len(l.Floating) != 1 || l.Floating[0].Inside.Width != r.W || l.Floating[0].Inside.X != r.X {
		t.Errorf("Layout %+v, frame %v", l.Floating, r)
	}
	if h.Find(a11y.RoleGroup, "Panel b (floating)") == nil || h.Find(a11y.RoleButton, "Move Panel b") == nil ||
		h.Find(a11y.RoleButton, "Resize Panel b") == nil || h.Find(a11y.RoleButton, "Close window") == nil {
		t.Error("the frame's parts are not all described to screen readers")
	}
	if !d.Redock("b") || d.Floating("b") || len(d.floats) != 0 {
		t.Fatalf("Redock: %s", layStr(d))
	}
	h.Frame()
	if fr.Parent() != nil || contents["b"].Root() != h.Root() || len(d.Children()) != 2 {
		t.Errorf("the frame stayed: %d children", len(d.Children()))
	}
	// Floating again comes back where it was.
	d.Float("b")
	h.Frame()
	if got := rectIn(frame(t, d, "b"), d); got != r {
		t.Errorf("floated again at %v, was %v", got, r)
	}
	if changes != 0 {
		t.Errorf("Float and Redock called OnChange %d times", changes)
	}
}

// Without the option a host that cannot open windows has no floating
// panels, as before, and FloatNone floats none.
func TestInsideFloatOptIn(t *testing.T) {
	d, _, _ := testDock(t, "H([a b] C)", false)
	if d.Float("b") || d.Floating("b") {
		t.Fatal("floated with FloatWindows")
	}
	l := Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}}, Inside: FloatRect{X: 1, Y: 2, Width: 300, Height: 200}}}}
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if d.Floating("b") || !d.Shown("b") {
		t.Fatalf("got %s", layStr(d))
	}
	ps := []*Panel{{ID: "a"}, {ID: "b"}}
	d = New(ps, Layout{Root: lay(t, "H([a b] C)")}, &Options{Floating: FloatNone})
	widgettest.New(t, d, nil)
	if d.Float("b") || d.floatItem("a") != nil {
		t.Fatal("FloatNone: floated")
	}
}

func TestInsideMoveByTitle(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	changes := 0
	d.OnChange = func() { changes++ }
	fr := frame(t, d, "b")
	was := rectIn(fr, d)
	from := winCenter(fr.bar)
	dragFrom(h, from, gfx.Point{X: from.X + 120, Y: from.Y + 70})
	got := rectIn(fr, d)
	if got.X != was.X+120 || got.Y != was.Y+70 || got.W != was.W || got.H != was.H || changes != 1 {
		t.Fatalf("moved from %v to %v, %d changes", was, got, changes)
	}
	// It stays inside the window.
	dragFrom(h, winCenter(fr.bar), gfx.Point{X: 799, Y: 599})
	got = rectIn(fr, d)
	if got.X+got.W != 800 || got.Y+got.H != 600 {
		t.Errorf("past the bottom right: %v", got)
	}
	dragFrom(h, winCenter(fr.bar), gfx.Point{X: 1, Y: 1})
	if got = rectIn(fr, d); got.X != 0 || got.Y != 0 {
		t.Errorf("past the top left: %v", got)
	}
	// A press without a move is no change.
	changes = 0
	p := winCenter(fr.bar)
	h.Click(p.X, p.Y)
	if changes != 0 {
		t.Errorf("a click called OnChange %d times", changes)
	}
}

func TestInsideResize(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	fr := frame(t, d, "b")
	dragFrom(h, winCenter(fr.bar), gfx.Point{X: winCenter(fr.bar).X - 200, Y: 60})
	was := rectIn(fr, d)
	changes := 0
	d.OnChange = func() { changes++ }
	from := winCenter(fr.grip)
	dragFrom(h, from, gfx.Point{X: from.X + 60, Y: from.Y + 40})
	got := rectIn(fr, d)
	if got.X != was.X || got.Y != was.Y || got.W != was.W+60 || got.H != was.H+40 || changes != 1 {
		t.Fatalf("resized from %v to %v, %d changes", was, got, changes)
	}
	dragFrom(h, winCenter(fr.grip), gfx.Point{X: 0, Y: 0})
	if got = rectIn(fr, d); got.W != insideMinW || got.H != insideMinH || got.X != was.X {
		t.Errorf("smallest %v", got)
	}
	dragFrom(h, winCenter(fr.grip), gfx.Point{X: 799, Y: 599})
	if got = rectIn(fr, d); got.X != was.X || got.Y != was.Y || got.X+got.W > 800 || got.Y+got.H > 600 {
		t.Errorf("largest %v", got)
	}
}

func TestInsideKeyboard(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	fr := frame(t, d, "b")
	// Tab reaches the title bar and the corner.
	seen := map[widget.Widget]bool{}
	for range 40 {
		h.Press(window.KeyTab, 0)
		seen[h.Root().Focus()] = true
	}
	if !seen[fr.bar] || !seen[fr.grip] || !seen[fr.shut] {
		t.Fatal("Tab does not reach the title bar, the corner and the close button")
	}
	h.Root().SetFocus(fr.bar)
	was := rectIn(fr, d)
	changes := 0
	d.OnChange = func() { changes++ }
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyDown, window.ModShift)
	h.Frame()
	if got := rectIn(fr, d); got.X != was.X+insideStep || got.Y != was.Y+insideBigStep || changes != 2 {
		t.Fatalf("arrows: from %v to %v, %d changes", was, got, changes)
	}
	for range 40 {
		h.Press(window.KeyLeft, window.ModShift)
	}
	h.Frame()
	if got := rectIn(fr, d); got.X != 0 {
		t.Errorf("left to the edge: %v", got)
	}
	h.Root().SetFocus(fr.grip)
	was = rectIn(fr, d)
	h.Press(window.KeyRight, 0)
	h.Press(window.KeyUp, 0)
	h.Frame()
	if got := rectIn(fr, d); got.W != was.W+insideStep || got.H != was.H-insideStep || got.X != was.X {
		t.Errorf("arrows on the corner: from %v to %v", was, got)
	}
	// Enter on the title bar opens its menu; Dock docks.
	h.Root().SetFocus(fr.bar)
	h.Press(window.KeyEnter, 0)
	h.Frame()
	if h.Find(a11y.RoleMenuItem, "Move Window") == nil || h.Find(a11y.RoleMenuItem, "Close") == nil {
		t.Fatal("no title bar menu")
	}
	h.Find(a11y.RoleMenuItem, "Dock").Click()
	h.Frame()
	if d.Floating("b") || !d.Shown("b") {
		t.Fatalf("Dock: %s", layStr(d))
	}
}

func TestInsideMenuMoves(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	f := d.m.floatOf(d.m.group("b"))
	// The group's menu has the window's commands, and Dock.
	h.Root().SetFocus(d.groups[d.m.group("b")].tabs)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	for _, name := range []string{"Dock", "Move Window", "Resize Window", "Move to Bottom"} {
		if h.Find(a11y.RoleMenuItem, name) == nil {
			t.Errorf("no %q in the group menu", name)
		}
	}
	h.Press(window.KeyEscape, 0)
	h.Frame()
	items := d.frameItems(f)
	place, size := items[0].Submenu, items[1].Submenu
	changes := 0
	d.OnChange = func() { changes++ }
	w, ht := d.shownInside(f).Width, d.shownInside(f).Height
	for i, want := range []gfx.Point{{}, {X: 800 - w}, {Y: 600 - ht}, {X: 800 - w, Y: 600 - ht}, {X: (800 - w) / 2, Y: (600 - ht) / 2}} {
		place[i].Action()
		h.Frame()
		if got := rectIn(d.floats[f].frame, d); got.X != want.X || got.Y != want.Y {
			t.Errorf("%s: at %v, want %v", place[i].Label, got, want)
		}
	}
	if changes != 5 {
		t.Errorf("%d changes, want 5", changes)
	}
	for i, want := range [][2]float64{{w + 40, ht}, {w, ht}, {w, ht + 40}, {w, ht}} {
		size[i].Action()
		h.Frame()
		if got := rectIn(d.floats[f].frame, d); got.W != want[0] || got.H != want[1] {
			t.Errorf("%s: %v, want %v", size[i].Label, got, want)
		}
	}
}

// In a right-to-left layout places count from the right, and keys and
// drags move as they look.
func TestInsideRTL(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", true)
	d.Float("b")
	h.Frame()
	fr := frame(t, d, "b")
	was := rectIn(fr, d)
	f := fr.fv.f
	if got := 800 - was.X - was.W; got != d.shownInside(f).X {
		t.Errorf("X %v counts from the left: frame %v", d.shownInside(f).X, was)
	}
	from := winCenter(fr.bar)
	dragFrom(h, from, gfx.Point{X: from.X - 50, Y: from.Y + 20})
	if got := rectIn(fr, d); got.X != was.X-50 || got.Y != was.Y+20 {
		t.Fatalf("drag: from %v to %v", was, got)
	}
	was = rectIn(fr, d)
	h.Root().SetFocus(fr.bar)
	h.Press(window.KeyLeft, 0)
	h.Frame()
	if got := rectIn(fr, d); got.X != was.X-insideStep {
		t.Errorf("Left: from %v to %v", was, got)
	}
	// The corner is at the bottom left and grows leftwards.
	was = rectIn(fr, d)
	g := winCenter(fr.grip)
	if g.X > was.X+was.W/2 {
		t.Fatalf("corner at %v of %v", g, was)
	}
	dragFrom(h, g, gfx.Point{X: g.X - 30, Y: g.Y + 10})
	if got := rectIn(fr, d); got.X != was.X-30 || got.W != was.W+30 || got.H != was.H+10 {
		t.Errorf("resize: from %v to %v", was, got)
	}
}

// A smaller window shows the panel inside it and keeps its place.
func TestInsideClamped(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	place := FloatRect{X: 450, Y: 300, Width: 320, Height: 240}
	if err := d.SetLayout(Layout{Root: lay(t, "H([a] C [d])"), Floating: []Float{{Group: Node{Panels: []string{"b"}}, Inside: place}}}); err != nil {
		t.Fatal(err)
	}
	h.Frame()
	if got := rectIn(frame(t, d, "b"), d); got != (gfx.Rect{X: 450, Y: 300, W: 320, H: 240}) {
		t.Fatalf("restored at %v", got)
	}
	h.Resize(400, 200)
	h.Frame()
	if got := rectIn(frame(t, d, "b"), d); got.X != 80 || got.Y != 0 || got.W != 320 || got.H != 200 {
		t.Errorf("small window: %v", got)
	}
	if got := d.Layout().Floating[0].Inside; got != place {
		t.Errorf("small window changed the place to %+v", got)
	}
	h.Resize(800, 600)
	h.Frame()
	if got := rectIn(frame(t, d, "b"), d); got != (gfx.Rect{X: 450, Y: 300, W: 320, H: 240}) {
		t.Errorf("grown again: %v", got)
	}
}

func TestInsideLayout(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b c] C [d])", false)
	d.Float("b")
	d.Float("c")
	d.Move("a", "b", Bottom)
	h.Frame()
	f := d.m.floatOf(d.m.group("b"))
	d.place(f, FloatRect{X: 10, Y: 20, Width: 300, Height: 260})
	l := d.Layout()
	data, err := toml.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var back Layout
	if err := toml.Unmarshal(data, &back); err != nil {
		t.Fatal(err)
	}
	d.ResetLayout()
	h.Frame()
	if len(d.floats) != 0 {
		t.Fatal("ResetLayout left a float")
	}
	if err := d.SetLayout(back); err != nil {
		t.Fatal(err)
	}
	h.Frame()
	if got := layStr(d); got != "H(C [d]); [c]; V([b] [a])" && got != "H(C [d]); V([b] [a]); [c]" {
		t.Fatalf("restored %s from\n%s", got, data)
	}
	if got := rectIn(frame(t, d, "b"), d); got != (gfx.Rect{X: 10, Y: 20, W: 300, H: 260}) {
		t.Errorf("restored at %v from\n%s", got, data)
	}
	// Nonsense in a settings file is dropped, and the panel placed anew.
	for _, bad := range []FloatRect{
		{X: math.NaN(), Y: -1, Width: math.Inf(1), Height: 200},
		{X: -5, Width: -1, Height: -1},
		{X: 1e18, Y: 1e18, Width: 1e18, Height: 1e18},
		{},
	} {
		err := d.SetLayout(Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}}, Inside: bad}}})
		if err != nil {
			t.Fatal(err)
		}
		h.Frame()
		if got := rectIn(frame(t, d, "b"), d); got.W != insideW || got.H != insideH || got.X != insideCascade || got.Y != insideCascade {
			t.Errorf("%+v: shown at %v", bad, got)
		}
	}
	// A layout from a host with windows: its size is used.
	err = d.SetLayout(Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}},
		Window: widget.SavedWindow{Width: 410, Height: 230, Positioned: true, X: 3000, Y: 2000}}}})
	if err != nil {
		t.Fatal(err)
	}
	h.Frame()
	if got := rectIn(frame(t, d, "b"), d); got.W != 410 || got.H != 230 {
		t.Errorf("from a window's size: %v", got)
	}
	if w := d.Layout().Floating[0].Window; w.X != 3000 {
		t.Errorf("the window placement was lost: %+v", w)
	}
}

// A layout given to New shows its floating panels at the first frame.
func TestInsideFromDefault(t *testing.T) {
	ps := []*Panel{{ID: "a", Title: "A"}, {ID: "b", Title: "B", Content: widget.NewLabel("bee")}}
	d := New(ps, Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}}}}}, &Options{Floating: FloatWindowsOrInside})
	h := widgettest.New(t, d, nil)
	h.Frame()
	h.Frame()
	if fr := frame(t, d, "b"); fr.Root() != h.Root() || fr.Bounds().Empty() {
		t.Fatal("no frame")
	}
}

func TestInsideDragAndDrop(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [c d])", false)
	d.Float("b")
	h.Frame()
	d.place(d.m.floatOf(d.m.group("b")), FloatRect{X: 250, Y: 150, Width: 320, Height: 260})
	h.Frame()
	// A docked tab dropped on the floating group's right side splits it.
	fr := frame(t, d, "b")
	gr := rectIn(d.groups[d.m.group("b")], d)
	tabDrag(t, d, h, "a", gfx.Point{X: gr.X + gr.W*0.85, Y: gr.Y + gr.H*0.6})
	if got := layStr(d); got != "H(C [c d]); H([b] [a])" {
		t.Fatalf("into the float: %s", got)
	}
	// The dock takes no drop through the frame.
	dr := d.newDrag([]string{"c"}, "c")
	over := winCenter(fr.bar)
	if d.DragOver(dr, over) != window.DragNone || !d.ind.r.Empty() {
		t.Error("the dock took a drop on a floating panel's title bar")
	}
	if _, ok := d.zoneAt(over, []string{"c"}); ok {
		t.Error("a zone under a floating panel")
	}
	// The float's tab dragged to the dock's bottom edge docks there.
	tabDrag(t, d, h, "a", gfx.Point{X: 100, Y: 595})
	if got := layStr(d); got != "V(H(C [c d]) [a]); [b]" {
		t.Fatalf("out of the float: %s", got)
	}
	tabDrag(t, d, h, "b", gfx.Point{X: 5, Y: 300})
	if got := layStr(d); got != "H([b] V(H(C [c d]) [a]))" {
		t.Fatalf("the last one out: %s", got)
	}
	if len(d.floats) != 0 || fr.Parent() != nil {
		t.Error("the empty frame stayed")
	}
}

func TestInsideStacking(t *testing.T) {
	d, h, contents := insideDock(t, "H([a b c] C [d])", false)
	d.Float("b")
	d.Float("c")
	h.Frame()
	fb, fc := d.m.floatOf(d.m.group("b")), d.m.floatOf(d.m.group("c"))
	d.place(fb, FloatRect{X: 100, Y: 100, Width: 300, Height: 200})
	d.place(fc, FloatRect{X: 200, Y: 150, Width: 300, Height: 200})
	h.Frame()
	top := func() *floatWin { return d.m.floats[len(d.m.floats)-1] }
	if top() != fc || !d.covered(fb) || d.covered(fc) {
		t.Fatal("the newer panel is not on top")
	}
	// Where they overlap, the top one gets the press.
	if fr := d.frameAt(gfx.Point{X: 300, Y: 200}); fr == nil || fr.fv.f != fc {
		t.Fatal("frameAt")
	}
	// A press on the covered panel's title raises it.
	h.Click(120, 110)
	h.Frame()
	if top() != fb || d.frameAt(gfx.Point{X: 300, Y: 200}).fv.f != fb {
		t.Fatal("a press did not raise it")
	}
	if got := d.Layout().Floating; got[len(got)-1].Group.Panels[0] != "b" {
		t.Errorf("Layout does not keep the stacking: %+v", got)
	}
	// The focus moving into a covered panel raises it.
	h.Root().SetFocus(contents["c"])
	h.Frame()
	h.Frame()
	if top() != fc || h.Root().Focus() != widget.Widget(contents["c"]) {
		t.Errorf("focus did not raise it (focus %T)", h.Root().Focus())
	}
	// Show raises too.
	d.Show("b")
	if top() != fb {
		t.Error("Show did not raise it")
	}
	h.Frame()
	h.Frame()
	if top() != fb {
		t.Error("the focus, unmoved, lowered it again")
	}
}

func TestInsideF6(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	r := h.Root()
	r.SetFocus(d.groups[d.m.group("a")].tabs)
	var stops []widget.Widget
	for range 4 {
		h.Press(window.KeyF6, 0)
		h.Frame()
		stops = append(stops, r.Focus())
	}
	want := []widget.Widget{d.opt.Center, d.groups[d.m.group("d")].tabs, d.groups[d.m.group("b")].tabs, d.groups[d.m.group("a")].tabs}
	for i := range want {
		if stops[i] != want[i] {
			t.Errorf("F6 stop %d: %T %p, want %T %p", i, stops[i], stops[i], want[i], want[i])
		}
	}
}

func TestInsideClose(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b c] C [d])", false)
	d.Float("b")
	d.Move("c", "b", End)
	h.Frame()
	refuse := true
	d.panels["b"].OnClose = func() bool { return !refuse }
	d.panels["c"].NoClose = true
	fr := frame(t, d, "b")
	p := winCenter(fr.shut)
	h.Click(p.X, p.Y)
	h.Frame()
	if !d.Floating("b") || d.Floating("c") || !d.Shown("c") {
		t.Fatalf("after a refused close: %s", layStr(d))
	}
	refuse = false
	p = winCenter(frame(t, d, "b").shut)
	h.Click(p.X, p.Y)
	h.Frame()
	if d.Shown("b") || len(d.floats) != 0 || len(d.Children()) != 2 {
		t.Fatalf("after close: %s, %d children", layStr(d), len(d.Children()))
	}
}

// The frames come along when the dock moves within the window or leaves
// it for a while.
func TestInsideDockMoves(t *testing.T) {
	d, h, contents := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	h.Root().SetContent(widget.NewLabel("elsewhere"))
	h.Frame()
	h.Root().SetContent(widget.Column(widget.Grow(d, 1)))
	h.Frame()
	h.Frame()
	if fr := frame(t, d, "b"); fr.Root() != h.Root() || contents["b"].Root() != h.Root() {
		t.Fatal("the frame did not come back")
	}
}

// Content inside a floating panel keeps its context menu and its focus,
// and the title follows SetTitle.
func TestInsideContent(t *testing.T) {
	d, h, contents := insideDock(t, "H([a b c] C [d])", false)
	label := widget.NewLabel("right-click me")
	label.ContextMenu = func() []*widget.MenuItem {
		return []*widget.MenuItem{{Label: "Mine"}}
	}
	d.panels["b"].Content = label
	d.Float("b")
	h.Frame()
	p := winCenter(label)
	h.RightClick(p.X, p.Y)
	h.Frame()
	if h.Find(a11y.RoleMenuItem, "Mine") == nil {
		t.Error("the content's context menu did not open")
	}
	h.Press(window.KeyEscape, 0)
	if !d.Float("c") {
		t.Fatal("Float(c)")
	}
	h.Frame()
	h.Root().SetFocus(contents["c"])
	d.Move("d", "", Top) // makes every area again
	h.Frame()
	if h.Root().Focus() != widget.Widget(contents["c"]) {
		t.Errorf("focus %T after a move elsewhere", h.Root().Focus())
	}
	d.SetTitle("b", "Renamed")
	h.Frame()
	if h.Find(a11y.RoleGroup, "Renamed (floating)") == nil || frame(t, d, "b").bar.label.Text() != "Renamed" {
		t.Error("the frame kept the old title")
	}
}

// A menu move changes only the frame's place: nothing is rebuilt.
func TestInsideMenuMoveKeepsWidgets(t *testing.T) {
	d, h, _ := insideDock(t, "H([a b] C [d])", false)
	d.Float("b")
	h.Frame()
	g := d.groups[d.m.group("b")]
	d.frameItems(d.m.floatOf(d.m.group("b")))[0].Submenu[3].Action()
	h.Frame()
	if d.groups[d.m.group("b")] != g || g.Root() != h.Root() {
		t.Error("the panel's widgets were made again")
	}
}

// Moving a floating panel, and scrolling under it, repaint what they
// uncover: the picture matches a whole repaint.
func TestInsideRepaint(t *testing.T) {
	var items []widget.Widget
	for range 60 {
		items = append(items, widget.NewLabel("a line of a docked panel that scrolls under the float"))
	}
	sv := widget.NewScrollView(widget.Column(items...))
	ps := []*Panel{{ID: "a", Title: "A", Content: sv}, {ID: "b", Title: "B", Content: widget.NewLabel("floating")}}
	d := New(ps, Layout{Root: lay(t, "H([a] C)"), Floating: []Float{{Group: Node{Panels: []string{"b"}},
		Inside: FloatRect{X: 20, Y: 100, Width: 200, Height: 150}}}}, &Options{Floating: FloatWindowsOrInside, Center: widget.NewLabel("")})
	h := widgettest.New(t, d, &widgettest.Options{Width: 600, Height: 400})
	h.Frame()
	h.Frame()
	same := func(what string) {
		t.Helper()
		got := slices.Clone(h.Image().Pix)
		h.Root().Invalidate()
		h.Frame()
		if !slices.Equal(got, h.Image().Pix) {
			t.Errorf("%s left stale pixels", what)
		}
	}
	h.Scroll(100, 60, 0, 3)
	h.Settle(100)
	if sv.Offset().Y == 0 {
		t.Fatal("the docked panel did not scroll")
	}
	same("scrolling under the panel")
	h.Root().SetFocus(frame(t, d, "b").bar)
	h.Frame()
	for range 3 {
		h.Press(window.KeyRight, window.ModShift)
		h.Press(window.KeyDown, window.ModShift)
		h.Frame()
	}
	same("moving the panel")
	d.Redock("b")
	h.Frame()
	same("docking it")
}
