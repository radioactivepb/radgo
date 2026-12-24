package dock

import (
	"errors"
	"fmt"
	"math/rand"
	"reflect"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// closeHost is a deskHost that can be closed, as a window can.
type closeHost struct{ deskHost }

func (h *closeHost) Close() {}

// linkedWin is a dock in a window of its own.
type linkedWin struct {
	d       *Dock
	r       *widget.Root
	h       *closeHost
	field   map[string]*widget.TextField
	changes int
}

// linkedPanels makes panels ids with a text field as content.
func linkedPanels(ids ...string) ([]*Panel, map[string]*widget.TextField) {
	fields := map[string]*widget.TextField{}
	var ps []*Panel
	for _, id := range ids {
		fields[id] = widget.NewTextField("content " + id)
		ps = append(ps, &Panel{ID: id, Title: "Panel " + id, Content: fields[id]})
	}
	return ps, fields
}

// newLinked makes a Dock of ids in group g laid out as root around an
// editor; it is in no window yet.
func newLinked(t *testing.T, g *Group, root string, ids ...string) *linkedWin {
	t.Helper()
	ps, fields := linkedPanels(ids...)
	w := &linkedWin{field: fields}
	w.d = New(ps, Layout{Root: lay(t, root)}, &Options{Center: widget.NewTextField(""), Group: g})
	w.d.OnChange = func() { w.changes++ }
	return w
}

// show puts w's dock in an 800 by 600 window titled title.
func (w *linkedWin) show(t *testing.T, title string) *linkedWin {
	t.Helper()
	th, err := widgettest.Theme(widget.Light)
	if err != nil {
		t.Fatal(err)
	}
	w.h = &closeHost{deskHost{w: 800, h: 600}}
	w.r = widget.NewRoot(w.h, th)
	w.r.FollowSystem = false
	w.r.SetContent(w.d)
	titles[w.r] = title
	w.frame(t)
	return w
}

func (w *linkedWin) frame(t *testing.T) {
	t.Helper()
	if err := w.r.Frame(); err != nil {
		t.Fatal(err)
	}
}

// titles are the fake window titles; shut the windows closed without a
// word to their dock yet.
var (
	titles = map[*widget.Root]string{}
	shut   = map[*widget.Root]bool{}
)

func fakeWindows(t *testing.T) {
	t.Helper()
	oldTitle, oldShut := windowTitle, windowShut
	windowTitle = func(r *widget.Root) (string, bool) { return titles[r], true }
	windowShut = func(r *widget.Root) bool { return shut[r] }
	t.Cleanup(func() {
		windowTitle, windowShut = oldTitle, oldShut
		clear(titles)
		clear(shut)
	})
}

// twoWindows links docks of a, b and of x, y, shown in windows "One" and
// "Two".
func twoWindows(t *testing.T) (one, two *linkedWin) {
	t.Helper()
	fakeWindows(t)
	g := &Group{}
	one = newLinked(t, g, "H([a b] C)", "a", "b").show(t, "One")
	two = newLinked(t, g, "H(C [x y])", "x", "y").show(t, "Two")
	return one, two
}

func wantLayout(t *testing.T, w *linkedWin, want string) {
	t.Helper()
	if got := layStr(w.d); got != want {
		t.Errorf("layout %s, want %s", got, want)
	}
}

// menuItem returns the item labelled label in w's menu for panel id, or
// nil.
func menuItem(w *linkedWin, id, label string) *widget.MenuItem {
	for _, it := range w.d.linkItems(id) {
		if it.Label == label {
			return it
		}
	}
	return nil
}

// A tab dragged out of one window and dropped on a linked dock in
// another moves the panel there, with its content and state.
func TestLinkedDragAcross(t *testing.T) {
	one, two := twoWindows(t)
	one.field["a"].SetText("typed")

	g := one.d.groups[one.d.m.group("a")]
	tr := g.tabs.TabRect(0)
	wr := g.tabs.WindowRect()
	x, y := wr.X+tr.X+tr.W/2, wr.Y+tr.Y+tr.H/2
	move := func(x, y float64) {
		one.r.Handle(window.PointerEvent{Kind: window.PointerMove, X: x, Y: y})
	}
	move(x, y)
	one.r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	for py := y; py <= y+150; py += 10 {
		move(x, py)
	}
	for px := x; px >= -30; px -= 10 {
		move(px, y+150)
	}
	if one.h.started == nil {
		t.Fatal("the drag did not leave the window")
	}
	var mimes []string
	for m := range one.h.started {
		mimes = append(mimes, m)
	}
	// Into the body of x's group.
	at := winCenter(two.d.groups[two.d.m.group("x")])
	two.r.Handle(window.DropEvent{Kind: window.DropEnter, X: 5, Y: 300, Mimes: mimes})
	two.r.Handle(window.DropEvent{Kind: window.DropMove, X: at.X, Y: at.Y})
	if two.h.accepted != mimes[0] || two.d.ind.r.Empty() {
		t.Fatalf("accepted %q, indicator %v", two.h.accepted, two.d.ind.r)
	}
	two.r.Handle(window.DropEvent{Kind: window.DropDrop, X: at.X, Y: at.Y, Mime: two.h.accepted,
		Data: slices.Clone(one.h.started[two.h.accepted])})
	one.r.Handle(window.DragEndEvent{Action: window.DragCopy, Kind: window.DragEndDropped})
	one.frame(t)
	two.frame(t)

	wantLayout(t, one, "H([b] C)")
	wantLayout(t, two, "H(C [x y a*])")
	if one.d.Floating("a") || len(one.d.m.floats) != 0 {
		t.Error("the drop also floated the panel")
	}
	if c := one.field["a"]; c.Root() != two.r || c.Text() != "typed" {
		t.Errorf("content in %p (want %p), text %q", c.Root(), two.r, c.Text())
	}
	if two.d.panels["a"] == nil || one.d.panels["a"] != nil || one.d.Panel("a") != two.d.panels["a"] {
		t.Error("the Panel was not handed over")
	}
	if one.changes != 1 || two.changes != 1 {
		t.Errorf("OnChange ran %d and %d times", one.changes, two.changes)
	}
	// Each layout names only the panels its dock holds.
	if l := one.d.Layout(); slices.Contains(layoutIDs(&l), "a") {
		t.Errorf("one's layout still names a: %v", layoutIDs(&l))
	}
}

// A group dragged by its grip moves whole; a dock left with nothing and
// no center takes a linked panel anywhere.
func TestLinkedDropGroupAndEmptyDock(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	one := newLinked(t, g, "H([a b*] C)", "a", "b").show(t, "One")
	ps, _ := linkedPanels("x")
	d2 := New(ps, Layout{Closed: []string{"x"}}, &Options{Group: g})
	two := (&linkedWin{d: d2}).show(t, "Two")
	if two.d.tree != nil {
		t.Fatal("two should show nothing")
	}
	dr := one.d.newDrag([]string{"a", "b"}, "b")
	mid := gfx.Point{X: 400, Y: 300}
	if two.d.DragOver(dr, mid) != window.DragMove {
		t.Fatal("the empty dock refused a linked group")
	}
	two.d.DragDrop(dr, mid, window.DragMove)
	wantLayout(t, two, "[a b*]")
	wantLayout(t, one, "C")
	// Back, onto the left of one's center.
	two.frame(t)
	one.frame(t)
	dr = two.d.newDrag([]string{"a"}, "a")
	cr, dock := one.d.opt.Center.WidgetBase().WindowRect(), one.d.WindowRect()
	p := gfx.Point{X: cr.X - dock.X + 20, Y: cr.Y - dock.Y + cr.H/2}
	if one.d.DragOver(dr, p) != window.DragMove {
		t.Fatal("refused")
	}
	one.d.DragDrop(dr, p, window.DragMove)
	wantLayout(t, one, "H([a] C)")
	wantLayout(t, two, "[b]")
}

func TestLinkedRefusals(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	one := newLinked(t, g, "H([a b] C)", "a", "b").show(t, "One")
	same := newLinked(t, g, "H([a] C)", "a").show(t, "Same IDs")
	other := newLinked(t, &Group{}, "H([x] C)", "x").show(t, "Other group")
	none := newLinked(t, nil, "H([z] C)", "z").show(t, "No group")
	mid := gfx.Point{X: 400, Y: 300}
	edge := gfx.Point{X: 3, Y: 300}
	for _, tc := range []struct {
		name     string
		from, to *linkedWin
		id       string
	}{
		{"same ID", one, same, "a"},
		{"another group", one, other, "a"},
		{"into no group", one, none, "a"},
		{"from no group", none, one, "z"},
	} {
		dr := tc.from.d.newDrag([]string{tc.id}, tc.id)
		for _, p := range []gfx.Point{mid, edge} {
			if tc.to.d.DragOver(dr, p) != window.DragNone {
				t.Errorf("%s: accepted at %v", tc.name, p)
			}
			tc.to.d.DragDrop(dr, p, window.DragMove)
		}
		if tc.from.d.panels[tc.id] == nil {
			t.Errorf("%s: the panel moved", tc.name)
		}
	}
	if menuItem(one, "a", "Move to Same IDs") != nil || menuItem(one, "a", "Move to Other group") != nil {
		t.Error("menu offers a dock that refuses the panel")
	}
	if menuItem(one, "b", "Move to Same IDs") == nil {
		t.Error("no menu item for b, which Same IDs has no panel like")
	}
	if len(none.d.linkItems("z")) != 0 {
		t.Error("an unlinked dock offers windows")
	}
	if none.d.Move("a", "", End) || same.d.Move("zz", "", End) {
		t.Error("Move took a panel it may not")
	}

	// A drag whose panel has left meanwhile is refused everywhere.
	stale := one.d.newDrag([]string{"b"}, "b")
	if !same.d.Move("b", "", End) {
		t.Fatal("Move")
	}
	if one.d.DragOver(stale, edge) != window.DragNone {
		t.Error("the source took a drag of a panel that is gone")
	}
	one.d.DragDrop(stale, edge, window.DragMove)
	one.frame(t)
	wantLayout(t, one, "H([a] C)")
}

// The group menu's "Move to <window>" item, reached with the keyboard,
// moves the panel, keeps the focus in the window and announces it.
func TestLinkedMenuMove(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	one := newLinked(t, g, "H([a b] C)", "a", "b").show(t, "One")
	two := newLinked(t, g, "H(C [x])", "x").show(t, "")
	three := newLinked(t, g, "H(C [y])", "y").show(t, "")
	var labels []string
	for _, it := range one.d.linkItems("b") {
		if !it.Separator {
			labels = append(labels, it.Label)
		}
	}
	want := []string{"Move to Another Window", "Move to Another Window (2)"}
	if !slices.Equal(labels, want) {
		t.Fatalf("items %q, want %q", labels, want)
	}
	titles[two.r], titles[three.r] = "Two", "Three"

	var said []string
	old := announceOn
	announceOn = func(r *widget.Root, msg string) {
		if r == one.r {
			said = append(said, msg)
		}
	}
	defer func() { announceOn = old }()
	one.d.Show("b")
	one.frame(t)
	bar := one.d.groups[one.d.m.group("b")].tabs
	one.r.SetFocus(bar)
	// Shift+F10, then down to the item and Enter.
	key := func(k window.Key, mods window.Mods) {
		one.r.Handle(window.KeyEvent{Key: k, Pressed: true, Mods: mods})
		one.frame(t)
	}
	items := append([]*widget.MenuItem(nil), one.d.linkItems("b")...)
	if len(items) != 3 {
		t.Fatalf("%d items", len(items))
	}
	key(window.KeyF10, window.ModShift)
	// Float, Start, End, Top, Bottom, then past the separator to "Move to
	// Two".
	for range 6 {
		key(window.KeyDown, 0)
	}
	key(window.KeyEnter, 0)
	two.frame(t)
	wantLayout(t, one, "H([a] C)")
	wantLayout(t, two, "H(C [x] [b])")
	if f := one.r.Focus(); f != one.d.groups[one.d.m.group("a")].tabs {
		t.Errorf("focus %T, want the tabs of a's group", f)
	}
	if one.changes != 1 || two.changes != 1 || three.changes != 0 {
		t.Errorf("OnChange %d %d %d", one.changes, two.changes, three.changes)
	}
	if !slices.Equal(said, []string{"Panel b moved to Two"}) {
		t.Errorf("announced %q", said)
	}
	// And back: to where it was.
	it := menuItem(two, "b", "Move to One")
	if it == nil {
		t.Fatal("no item back")
	}
	it.Action()
	wantLayout(t, one, "H([a b*] C)")
	wantLayout(t, two, "H(C [x])")
}

// Closing a window sends the panels on loan to it home, where they were;
// the panels it lent stay where they are.
func TestLinkedWindowClosed(t *testing.T) {
	one, two := twoWindows(t)
	if !one.d.Move("y", "", End) || !two.d.Move("a", "x", Tab) {
		t.Fatal("Move")
	}
	one.frame(t)
	two.frame(t)
	one.changes, two.changes = 0, 0
	two.r.Close()
	one.frame(t)
	wantLayout(t, one, "H([a b] C [y])")
	if two.d.panels["a"] != nil || one.d.panels["a"] == nil || one.field["a"].Root() != one.r {
		t.Error("a did not come back")
	}
	if two.d.panels["y"] != nil || one.d.panels["y"] == nil {
		t.Error("y, lent to One, moved")
	}
	if one.changes != 1 || two.changes != 1 {
		t.Errorf("OnChange %d %d", one.changes, two.changes)
	}
	if l := two.d.Layout(); slices.Contains(layoutIDs(&l), "a") {
		t.Errorf("two's layout names a: %v", layoutIDs(&l))
	}
	if len(one.d.linkItems("y")) != 0 {
		t.Error("the closed window is still offered")
	}
	// The same Dock in a new window joins again, without y.
	two.d.Detached()
	two.r.SetContent(nil)
	two.show(t, "Two again")
	if menuItem(one, "y", "Move to Two again") == nil {
		t.Fatal("not linked again")
	}
	menuItem(one, "y", "Move to Two again").Action()
	wantLayout(t, two, "H(C [x y*])")
}

// A panel closed where it was lent to stays closed when it goes home, and
// comes back where it was.
func TestLinkedClosedPanelGoesHome(t *testing.T) {
	one, two := twoWindows(t)
	two.d.Move("a", "", End)
	two.d.Close("a")
	two.frame(t)
	if one.d.Shown("a") {
		t.Error("a shown")
	}
	two.r.Close()
	if one.d.Shown("a") || one.d.panels["a"] == nil {
		t.Fatalf("a: %s", layStr(one.d))
	}
	one.d.Show("a")
	wantLayout(t, one, "H([a b] C)")
}

// Windows that close together, as at a quit, give each other nothing.
func TestLinkedCloseTogether(t *testing.T) {
	one, two := twoWindows(t)
	two.d.Move("a", "", End)
	one.frame(t)
	two.frame(t)
	shut[one.r], shut[two.r] = true, true
	two.r.Close()
	one.r.Close()
	if two.d.panels["a"] == nil || one.d.panels["a"] != nil {
		t.Error("a was given to a closed window")
	}
}

// A dock taken to another window is not closed by the old one.
func TestLinkedDockMovedToAnotherWindow(t *testing.T) {
	one, two := twoWindows(t)
	two.d.Move("a", "", End)
	old := two.r
	old.SetContent(nil)
	two.show(t, "Elsewhere")
	old.Close()
	if two.d.panels["a"] == nil || menuItem(one, "b", "Move to Elsewhere") == nil {
		t.Error("closing the old window unlinked the dock")
	}
}

// The layouts two windows save put every panel back, whichever is
// restored first, and none twice.
func TestLinkedRestore(t *testing.T) {
	one, two := twoWindows(t)
	two.d.Move("a", "x", Tab)
	one.d.Move("y", "b", Bottom)
	two.d.Move("x", "", Top)
	saved1, saved2 := one.d.Layout(), two.d.Layout()
	want1, want2 := layStr(one.d), layStr(two.d)
	if want1 != "H(V([b] [y]) C)" || want2 != "V([x] H(C [a]))" {
		t.Fatalf("set up %s, %s", want1, want2)
	}
	for _, order := range []string{"one first", "two first"} {
		t.Run(order, func(t *testing.T) {
			g := &Group{}
			n1 := newLinked(t, g, "H([a b] C)", "a", "b")
			n2 := newLinked(t, g, "H(C [x y])", "x", "y")
			restore := []struct {
				w *linkedWin
				l Layout
			}{{n1, saved1}, {n2, saved2}}
			if order == "two first" {
				slices.Reverse(restore)
			}
			for _, r := range restore {
				if err := r.w.d.SetLayout(r.l); err != nil {
					t.Fatal(err)
				}
			}
			wantLayout(t, n1, want1)
			wantLayout(t, n2, want2)
			if n1.changes+n2.changes != 0 {
				t.Error("SetLayout called OnChange")
			}
		})
	}
	// The second window made only after the first was restored.
	t.Run("made later", func(t *testing.T) {
		g := &Group{}
		n1 := newLinked(t, g, "H([a b] C)", "a", "b")
		if err := n1.d.SetLayout(saved1); err != nil {
			t.Fatal(err)
		}
		n2 := newLinked(t, g, "H(C [x y])", "x", "y")
		if n1.d.panels["y"] == nil {
			t.Fatal("the panel its layout names did not come")
		}
		if err := n2.d.SetLayout(saved2); err != nil {
			t.Fatal(err)
		}
		wantLayout(t, n1, want1)
		wantLayout(t, n2, want2)
	})
	// Once the user changed the first, it takes nothing by itself.
	t.Run("made after a change", func(t *testing.T) {
		g := &Group{}
		n1 := newLinked(t, g, "H([a b] C)", "a", "b")
		if err := n1.d.SetLayout(saved1); err != nil {
			t.Fatal(err)
		}
		n1.d.Close("b")
		n2 := newLinked(t, g, "H(C [x y])", "x", "y")
		if n2.d.panels["y"] == nil || n1.d.panels["y"] != nil || n1.d.Shown("b") {
			t.Error("the old layout was applied again")
		}
	})
}

// A layout that is refused moves nothing; one that does not name a panel
// on loan sends it back.
func TestLinkedSetLayout(t *testing.T) {
	one, two := twoWindows(t)
	bad := Layout{Root: Node{Panels: []string{"x"}}, Version: LayoutVersion + 1}
	if err := one.d.SetLayout(bad); !errors.Is(err, ErrBadLayout) {
		t.Fatalf("err %v", err)
	}
	if two.d.panels["x"] == nil || one.d.panels["x"] != nil {
		t.Fatal("a refused layout moved a panel")
	}
	if err := one.d.SetLayout(Layout{Root: lay(t, "H([a x] C [b])")}); err != nil {
		t.Fatal(err)
	}
	wantLayout(t, one, "H([a x] C [b])")
	wantLayout(t, two, "H(C [y])")
	// Its own panel, lent, stays lent when not named, and comes when named.
	if err := two.d.SetLayout(Layout{Root: lay(t, "H(C [y])")}); err != nil {
		t.Fatal(err)
	}
	if one.d.panels["x"] == nil || two.d.panels["x"] != nil {
		t.Error("a layout took back a panel it does not name")
	}
	if err := two.d.SetLayout(Layout{Root: lay(t, "H(C [y x])")}); err != nil {
		t.Fatal(err)
	}
	wantLayout(t, one, "H([a] C [b])")
	wantLayout(t, two, "H(C [y x])")
	if err := one.d.SetLayout(Layout{Root: lay(t, "H([a x] C [b])")}); err != nil {
		t.Fatal(err)
	}
	if err := one.d.SetLayout(Layout{Root: lay(t, "H([a b] C)")}); err != nil {
		t.Fatal(err)
	}
	if two.d.panels["x"] == nil || one.d.panels["x"] != nil {
		t.Errorf("x not sent back: %s / %s", layStr(one.d), layStr(two.d))
	}
}

func TestLinkedResetLayout(t *testing.T) {
	one, two := twoWindows(t)
	two.d.Move("a", "", End)
	one.d.Move("y", "", End)
	one.d.Move("b", "", End)
	one.changes, two.changes = 0, 0
	one.d.ResetLayout()
	wantLayout(t, one, "H([a b] C)")
	if one.d.panels["y"] != nil || two.d.panels["y"] == nil || two.d.panels["a"] != nil {
		t.Errorf("after reset: %s / %s", layStr(one.d), layStr(two.d))
	}
	wantLayout(t, two, "H(C [x y*])")
	if one.changes != 0 || two.changes != 1 {
		t.Errorf("OnChange %d %d", one.changes, two.changes)
	}
	// A panel whose window has closed stays, at the End.
	one.d.Move("x", "", End)
	two.r.Close()
	one.d.ResetLayout()
	if !one.d.Shown("x") {
		t.Errorf("x lost: %s", layStr(one.d))
	}
}

// The methods that name a panel follow it to the dock that holds it.
func TestLinkedMethodsFollow(t *testing.T) {
	fakeTools(t)
	one, two := twoWindows(t)
	two.d.Move("a", "", End)
	two.changes = 0
	if !one.d.Shown("a") || one.d.Panel("a") == nil {
		t.Fatal("Shown, Panel")
	}
	one.d.SetTitle("a", "New")
	g := two.d.groups[two.d.m.group("a")]
	if g.tabs.Title(0) != "New" {
		t.Errorf("tab title %q", g.tabs.Title(0))
	}
	if !one.d.Float("a") || !one.d.Floating("a") || !two.d.Floating("a") {
		t.Fatal("Float")
	}
	if !one.d.Redock("a") || two.d.Floating("a") {
		t.Fatal("Redock")
	}
	if !one.d.Close("a") || two.d.Shown("a") || one.d.Close("a") {
		t.Fatal("Close")
	}
	if !one.d.Show("a") || !two.d.Shown("a") {
		t.Fatal("Show")
	}
	if two.changes != 4 {
		t.Errorf("OnChange ran %d times on the holder", two.changes)
	}
	if !one.d.Move("a", "b", Tab) {
		t.Fatal("Move home")
	}
	wantLayout(t, one, "H([b a*] C)") // the tab after b
}

// A float of one dock takes a linked dock's panel as a tab, and closing
// the window gives it back.
func TestLinkedDropOnFloat(t *testing.T) {
	fakeTools(t)
	one, two := twoWindows(t)
	if !two.d.Float("x") {
		t.Fatal("Float")
	}
	fv := floatOf(t, two.d, "x")
	dr := one.d.newDrag([]string{"a"}, "a")
	at := gfx.Point{X: 150, Y: 150}
	if fv.box.DragOver(dr, at) != window.DragMove {
		t.Fatal("refused")
	}
	var said []string
	old := announceOn
	announceOn = func(_ *widget.Root, msg string) { said = append(said, msg) }
	fv.box.DragDrop(dr, at, window.DragMove)
	announceOn = old
	if !slices.Equal(said, []string{"Panel a moved"}) {
		t.Errorf("announced %q", said)
	}
	if g := two.d.m.group("a"); g == nil || two.d.m.floatOf(g) != fv.f {
		t.Fatalf("a not in the float: %s", layStr(two.d))
	}
	wantLayout(t, one, "H([b] C)")
	one.d.panels["b"].NoFloat = true
	if fv.box.DragOver(one.d.newDrag([]string{"b"}, "b"), at) != window.DragNone {
		t.Error("a NoFloat panel joins a float")
	}
	two.r.Close()
	wantLayout(t, one, "H([a b] C)")
}

// The same *Panel given to two linked docks is in the one made last,
// which is its home from then on.
func TestLinkedSharedPanel(t *testing.T) {
	g := &Group{}
	ps, _ := linkedPanels("a", "b", "c")
	d1 := New(ps, Layout{Root: lay(t, "[a b c]")}, &Options{Group: g})
	d2 := New(ps[:2], Layout{Root: lay(t, "[a b]")}, &Options{Group: g})
	if got := layStr(d1) + layStr(d2); got != "[c][a b]" {
		t.Errorf("docks %s", got)
	}
	if d1.Panel("a") != nil || d2.Panel("a") != ps[0] || g.homeOf(ps[0]) != d2 {
		t.Error("a is not d2's")
	}
	// Not one that a third dock has on loan: it stays there.
	d3 := New(nil, Layout{}, &Options{Group: g})
	d3.Move("a", "", End)
	d4 := New(ps[:2], Layout{Root: lay(t, "[a b]")}, &Options{Group: g})
	if got := layStr(d3) + layStr(d4); got != "[a][b]" || !d4.Shown("a") || d2.Panel("a") != nil {
		t.Errorf("docks %s", got)
	}
	d4.ResetLayout()
	if got := layStr(d4); got != "[a b]" {
		t.Errorf("after the reset %s", got)
	}
}

// An app that makes a window's dock again from the same Panels, in the
// same window, sees them in the new one.
func TestLinkedDockReplacedInWindow(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	ps, f := linkedPanels("a", "b")
	mk := func() *Dock { return New(ps, Layout{Root: lay(t, "[a b]")}, &Options{Group: g}) }
	one := (&linkedWin{d: mk()}).show(t, "One")
	d2 := mk()
	one.r.SetContent(d2)
	one.frame(t)
	if got := layStr(d2); got != "[a b]" || f["a"].Root() != one.r {
		t.Errorf("new dock %s, content in %p", got, f["a"].Root())
	}
}

// A panel on its way to another window does not take the selection of the
// group the default layout puts it in meanwhile.
func TestLinkedRestoreKeepsSelection(t *testing.T) {
	g := &Group{}
	n1 := newLinked(t, g, "[a b c]", "a", "b", "c")
	saved := Layout{Root: Node{Panels: []string{"a", "b"}, Selected: "a"}}
	if err := n1.d.SetLayout(saved); err != nil {
		t.Fatal(err)
	}
	n2 := newLinked(t, g, "H(C [x])", "x")
	if err := n2.d.SetLayout(Layout{Root: lay(t, "H(C [x c])")}); err != nil {
		t.Fatal(err)
	}
	if l := n1.d.Layout(); layStr(n1.d) != "H([a b] C)" && layStr(n1.d) != "H(C [a b])" || l.Root.Children == nil {
		t.Errorf("layout %s", layStr(n1.d))
	}
	if got := n1.d.m.group("a").sel; got != "a" {
		t.Errorf("selected %q, want a", got)
	}
}

// A dock that comes back after its Panels were given to a new one does
// not take them too.
func TestLinkedRejoinAfterRemade(t *testing.T) {
	fakeWindows(t)
	g := &Group{}
	ps, _ := linkedPanels("a", "b")
	d1 := New(ps, Layout{Root: lay(t, "[a b]")}, &Options{Group: g})
	one := (&linkedWin{d: d1}).show(t, "One")
	one.r.Close()
	d2 := New(ps, Layout{Root: lay(t, "[a b]")}, &Options{Group: g})
	d1.Detached()
	one.r.SetContent(nil)
	one.show(t, "Again")
	if d1.panels["a"] != nil || d1.panels["b"] != nil || d2.panels["a"] == nil {
		t.Errorf("d1 %s, d2 %s", layStr(d1), layStr(d2))
	}
}

// A panel that floated when it left goes home to a floating window.
func TestLinkedReturnsToFloat(t *testing.T) {
	fakeTools(t)
	one, two := twoWindows(t)
	if !one.d.Float("a") {
		t.Fatal("Float")
	}
	two.d.Move("a", "", End)
	if one.d.Floating("b") || two.d.Floating("a") || len(one.d.m.floats) != 0 {
		t.Fatalf("after the move: %s / %s", layStr(one.d), layStr(two.d))
	}
	two.r.Close()
	if g := one.d.m.group("a"); g == nil || one.d.floats[one.d.m.floatOf(g)] == nil {
		t.Errorf("a: %s", layStr(one.d))
	}
}

// Panels that left one group one at a time come home to one group, not to
// one each.
func TestLinkedComeHomeTogether(t *testing.T) {
	for _, order := range [][2]string{{"a", "b"}, {"b", "a"}} {
		// The first to leave comes back last, and is the one shown.
		want := map[string]string{"a": "H([a b] C)", "b": "H([a b*] C)"}[order[0]]
		one, two := twoWindows(t)
		two.d.Move(order[0], "", End)
		two.d.Move(order[1], "", Top)
		two.r.Close()
		wantLayout(t, one, want)
	}
}

// A panel left in a window that closed after its home did comes back when
// the home's dock is shown again.
func TestLinkedHomeShownAgain(t *testing.T) {
	one, two := twoWindows(t)
	two.d.Move("a", "", End)
	one.r.Close()
	two.r.Close()
	if two.d.panels["a"] == nil {
		t.Fatal("a went to a closed window")
	}
	one.show(t, "Again")
	if one.d.panels["a"] == nil || two.d.panels["a"] != nil || !one.d.Show("a") {
		t.Fatalf("a lost: %s", layStr(one.d))
	}
	one.frame(t)
	wantLayout(t, one, "H([a b] C)")
	if one.field["a"].Root() != one.r {
		t.Error("the content is not shown")
	}
}

// A drag of a dock's own panels over the middle of its empty area is
// refused as before without a Group.
func TestUnlinkedEmptyDockUnchanged(t *testing.T) {
	fakeTools(t)
	fakeWindows(t)
	ps, _ := linkedPanels("a")
	w := (&linkedWin{d: New(ps, Layout{Root: lay(t, "[a]")}, nil)}).show(t, "One")
	if !w.d.Float("a") || w.d.tree != nil {
		t.Fatal("Float")
	}
	dr := w.d.newDrag([]string{"a"}, "a")
	if w.d.DragOver(dr, gfx.Point{X: 400, Y: 300}) != window.DragNone {
		t.Error("accepted in the middle")
	}
	if w.d.DragOver(dr, gfx.Point{X: 3, Y: 300}) != window.DragMove {
		t.Error("refused at the edge")
	}
}

// A layout waiting for a panel nobody has yet does not take back one that
// another dock's layout has taken since.
func TestLinkedWaitingLayoutTakesNothingBack(t *testing.T) {
	g := &Group{}
	one := newLinked(t, g, "H([a b] C)", "a", "b")
	two := newLinked(t, g, "H(C [x])", "x")
	if err := one.d.SetLayout(Layout{Root: lay(t, "H([a b later] C)")}); err != nil {
		t.Fatal(err)
	}
	if err := two.d.SetLayout(Layout{Root: lay(t, "H(C [x a])")}); err != nil {
		t.Fatal(err)
	}
	newLinked(t, g, "H([later] C)", "later")
	wantLayout(t, two, "H(C [x a])")
}

// A closed window's dock opens no floating window while its panels go.
func TestLinkedClosedDockOpensNoFloat(t *testing.T) {
	fakeTools(t)
	_, two := twoWindows(t)
	two.d.Float("x")
	two.d.Move("a", "", End)
	floatOf(t, two.d, "x").root = nil // closed with its owner
	fake := openTool
	openTool = func(r *widget.Root, w widget.Widget, o *widget.ToolWindowOptions) (*widget.Root, error) {
		if r == two.r {
			t.Error("opened a float on the closed window")
		}
		return fake(r, w, o)
	}
	two.r.Close()
}

// randomLinked are the docks of the random tests below.
var randomLinked = []struct {
	root string
	ids  []string
}{
	{"H([a b] C [c])", []string{"a", "b", "c"}},
	{"H(C V([x y] [z]))", []string{"x", "y", "z"}},
	{"H([p] C)", []string{"p", "q"}}, // q starts closed
}

var randomIDs = []string{"a", "b", "c", "x", "y", "z", "p", "q"}

// Whatever moves, closes and window closes do, every panel is in one dock,
// open or closed there, and its home finds it while its window is open.
func TestLinkedRandomMoves(t *testing.T) {
	fakeTools(t)
	fakeWindows(t)
	for seed := range int64(60) {
		rnd := rand.New(rand.NewSource(seed))
		g := &Group{}
		var ws []*linkedWin
		var saved []Layout
		open := []bool{true, true, true}
		fields := map[string]*widget.TextField{}
		for _, s := range randomLinked {
			w := newLinked(t, g, s.root, s.ids...).show(t, "w")
			for id, f := range w.field {
				fields[id] = f
			}
			ws, saved = append(ws, w), append(saved, w.d.Layout())
		}
		var log []string
		for range 25 {
			i := rnd.Intn(len(ws))
			d := ws[i].d
			id, next := randomIDs[rnd.Intn(len(randomIDs))], randomIDs[rnd.Intn(len(randomIDs))]
			if rnd.Intn(3) == 0 {
				next = ""
			}
			op := rnd.Intn(12)
			log = append(log, fmt.Sprintf("%d:%d(%s,%s)", i, op, id, next))
			switch op {
			case 0, 1, 2:
				if open[i] {
					d.Move(id, next, Side(rnd.Intn(5)))
				}
			case 3:
				d.Close(id)
			case 4:
				d.Show(id)
			case 5:
				if open[i] {
					d.Float(id)
				}
			case 6:
				d.Redock(id)
			case 7:
				saved[i] = d.Layout()
			case 8:
				if err := d.SetLayout(saved[i]); err != nil {
					t.Fatal(err)
				}
			case 9:
				d.ResetLayout()
			case 10:
				if open[i] = !open[i]; open[i] {
					ws[i].show(t, "again")
				} else {
					ws[i].r.Close()
				}
			case 11:
				if items := d.linkItems(id); open[i] && len(items) > 1 {
					items[1+rnd.Intn(len(items)-1)].Action()
				}
			}
			for _, id := range randomIDs {
				holders := 0
				for j, w := range ws {
					d := w.d
					n := d.m.group(id)
					if d.panels[id] == nil {
						if n != nil || d.m.known[id] {
							t.Fatalf("seed %d: %s still in the model of %d after %v", seed, id, j, log)
						}
						if open[j] && d.own[id] != nil && d.lentTo(id) == nil {
							t.Fatalf("seed %d: %s lost to its home %d after %v", seed, id, j, log)
						}
						continue
					}
					holders++
					if (n == nil) != d.m.closed[id] {
						t.Fatalf("seed %d: %s in %d neither open nor closed after %v", seed, id, j, log)
					}
					if n != nil && d.m.floatOf(n) == nil && n.sel == id && open[j] && fields[id].Root() != w.r {
						t.Fatalf("seed %d: %s in %d not shown after %v", seed, id, j, log)
					}
				}
				if holders != 1 {
					t.Fatalf("seed %d: %s in %d docks after %v", seed, id, holders, log)
				}
			}
		}
	}
}

// Any arrangement of the linked docks comes back whole from their saved
// layouts, in any order, with the docks made first or one at a time.
func TestLinkedRandomRestore(t *testing.T) {
	for seed := range int64(300) {
		rnd := rand.New(rand.NewSource(seed))
		dock := func(g *Group, i int) *Dock {
			return newLinked(t, g, randomLinked[i].root, randomLinked[i].ids...).d
		}
		g := &Group{}
		docks := []*Dock{dock(g, 0), dock(g, 1), dock(g, 2)}
		for range 12 {
			d := docks[rnd.Intn(len(docks))]
			id, next := randomIDs[rnd.Intn(len(randomIDs))], randomIDs[rnd.Intn(len(randomIDs))]
			switch rnd.Intn(6) {
			case 0:
				d.Close(id)
			case 1:
				d.Show(id)
			case 2:
				d.Move(id, "", Start+Side(rnd.Intn(4)))
			default:
				d.Move(id, next, Side(rnd.Intn(5)))
			}
		}
		fresh := make([]*Dock, len(docks))
		g = &Group{}
		lazy := rnd.Intn(2) == 0
		for i := range fresh {
			if !lazy {
				fresh[i] = dock(g, i)
			}
		}
		order := rnd.Perm(len(docks))
		for _, i := range order {
			if lazy {
				fresh[i] = dock(g, i)
			}
			if err := fresh[i].SetLayout(docks[i].Layout()); err != nil {
				t.Fatal(err)
			}
		}
		for i := range fresh {
			got, want := fresh[i].Layout(), docks[i].Layout()
			slices.Sort(got.Closed)
			slices.Sort(want.Closed)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("seed %d, order %v, made one at a time %t: dock %d is %+v, want %+v", seed, order, lazy, i, got, want)
			}
		}
	}
}
