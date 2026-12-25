package dock

import (
	"errors"
	"reflect"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// pickMenu picks item in the menu of panel id's group, opened with the
// keyboard in window h, and reports whether it is there.
func pickMenu(t *testing.T, d *Dock, h *widgettest.Harness, id, item string) bool {
	t.Helper()
	d.Show(id)
	h.Frame()
	h.Root().SetFocus(d.groups[d.m.group(id)].tabs)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	es := h.FindAll(a11y.RoleMenuItem, item)
	if len(es) == 0 {
		h.Press(window.KeyEscape, 0)
		h.Frame()
		return false
	}
	es[0].Click()
	h.Frame()
	return true
}

// Documents float, tabbed and split, in a window of their own: the one
// used there is the active one, and Move to Center brings it back.
func TestDocumentsInSplitFloat(t *testing.T) {
	hs, _ := fakeTools(t)
	d, h := docDock(t, Options{}, "a", "b", "c")
	d.Float("a")
	d.Move("b", "a", End)
	h.Frame()
	checkLay(t, d, "V(H([f] C[c]) [t]); H([a] [b])")
	fv := floatOf(t, d, "a")
	fh := hs[fv.box]
	if got := d.ActiveDocument(); got != "b" {
		t.Errorf("active after the move: %q", got)
	}
	fh.Frame()
	fh.Root().SetFocus(d.Panel("a").Content)
	fh.Frame()
	if got := d.ActiveDocument(); got != "a" {
		t.Errorf("active with the focus in the float: %q", got)
	}
	if err := d.AddPanel(docPanel("e")); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d, "V(H([f] C[c e*]) [t]); H([a] [b])") // not where the focus is
	restorable(t, d)                                    // in another window
	fh = hs[floatOf(t, d, "b").box]

	if pickMenu(t, d, fh, "b", "Auto-hide") || pickMenu(t, d, fh, "b", "Split to End") {
		t.Error("a command for docked groups in a floating window")
	}
	if !pickMenu(t, d, fh, "b", "Move to Center") {
		t.Fatal("no Move to Center in the float")
	}
	h.Frame()
	checkLay(t, d, "V(H([f] C[c e b*]) [t]); [a]")
	if got := d.ActiveDocument(); got != "b" {
		t.Errorf("active after Move to Center: %q", got)
	}
	// The last one leaves its window; closing a floating window closes,
	// so removes, its documents.
	d.Move("t", "a", Bottom)
	if !d.MoveToCenter("a") || d.Floating("a") {
		t.Fatal("MoveToCenter")
	}
	checkLay(t, d, "H([f] C[c e b a*]); [t]")
	d.Float("c")
	d.Move("e", "c", Tab)
	fv = floatOf(t, d, "c")
	d.closeFloat(fv)
	h.Frame()
	if d.Panel("c") != nil || d.Panel("e") != nil {
		t.Errorf("documents of the closed window: %s", layStr(d))
	}

	// A layout with documents split in a window, where nothing floats:
	// they go to the center, the tool with them to the end.
	d.Float("a")
	d.Move("b", "a", End)
	d.Move("t", "b", Bottom)
	l := d.Layout()
	n, _ := docDock(t, Options{Floating: FloatNone, NewPanel: docPanel})
	if err := n.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	checkLay(t, n, "H([f] C[a b] [t])")
	restorable(t, n)
}

// The same inside the window, with frames.
func TestDocumentsInsideFloat(t *testing.T) {
	d, h := docDock(t, Options{Floating: FloatWindowsOrInside, AutoHide: true}, "a", "b", "c")
	if !pickMenu(t, d, h, "a", "Float") {
		t.Fatal("no Float")
	}
	d.Move("b", "a", End)
	h.Frame()
	checkLay(t, d, "V(H([f] C[c]) [t]); H([a] [b])")
	h.Root().SetFocus(d.Panel("a").Content)
	h.Frame()
	if got := d.ActiveDocument(); got != "a" {
		t.Errorf("active with the focus in the frame: %q", got)
	}
	h.Root().SetFocus(d.Panel("c").Content)
	h.Frame()
	if got := d.ActiveDocument(); got != "c" {
		t.Errorf("active with the focus in the center: %q", got)
	}
	restorable(t, d)
	if pickMenu(t, d, h, "a", "Auto-hide") {
		t.Error("Auto-hide in a frame")
	}
	if !pickMenu(t, d, h, "a", "Move to Center") {
		t.Fatal("no Move to Center in the frame")
	}
	checkLay(t, d, "V(H([f] C[c a*]) [t]); [b]")
	if got := d.ActiveDocument(); got != "a" {
		t.Errorf("active after Move to Center: %q", got)
	}
	// A document dragged from the center into the frame and back.
	fr := frame(t, d, "b")
	d.userPlace(fr.fv.f, FloatRect{X: 300, Y: 100, Width: 300, Height: 240}, "")
	h.Frame()
	tabDrag(t, d, h, "a", winCenter(d.groups[d.m.group("b")]))
	checkLay(t, d, "V(H([f] C[c]) [t]); [b a*]")
	r := groupRect(t, d, h, "c")
	tabDrag(t, d, h, "a", gfx.Point{X: r.X + 40, Y: r.Y + r.H/2})
	if d.Floating("a") || !d.m.inCenter(d.m.group("a")) {
		t.Errorf("dragged back: %s", layStr(d))
	}
	// Closing the frame removes its documents.
	d.closeFloat(fr.fv)
	h.Frame()
	if d.Panel("b") != nil || len(d.m.floats) != 0 {
		t.Errorf("after the frame closed: %s", layStr(d))
	}
}

// Documents and the center's groups stay pinned; tools beside them hide.
func TestAutoHideDocuments(t *testing.T) {
	d, h := docDock(t, Options{AutoHide: true}, "a", "b")
	if d.AutoHide("a") || d.AutoHideGroup("a") || pickMenu(t, d, h, "a", "Auto-hide") {
		t.Fatalf("a document hides: %s", layStr(d))
	}
	// A document in a tool group stays when the group hides.
	d.Move("b", "f", Tab)
	d.Show("f")
	if !pickMenu(t, d, h, "f", "Auto-hide") {
		t.Fatal("no Auto-hide beside a document")
	}
	checkLay(t, d, "V(H([~f b]@Start C[a]) [t])")
	if pickMenu(t, d, h, "b", "Auto-hide group") {
		t.Error("Auto-hide for a document")
	}
	restorable(t, d)
	// A tool in the center cannot hide; a hidden one moved there is pinned
	// and one beside a document hides again.
	if !d.MoveToCenter("f") || d.AutoHidden("f") || d.AutoHide("f") {
		t.Errorf("f in the center: %s", layStr(d))
	}
	checkLay(t, d, "V(H([b] C[a f*]) [t])")
	d.Move("f", "b", Tab)
	d.AutoHide("f")
	d.Move("b", "", End)
	checkLay(t, d, "H(V(H([~f]@Start C[a]) [t]) [b])")
	// The empty center takes a document while everything else is hidden.
	d.AutoHide("t")
	d.Close("a")
	d.Close("b")
	if err := d.AddPanel(docPanel("e")); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d, "V(H([~f]@Start C[e]) [~t]@Bottom)")
	if got := d.ActiveDocument(); got != "e" {
		t.Errorf("active %q", got)
	}
	// Showing a hidden tool does not make it the active document.
	d.Show("f")
	h.Frame()
	if got := d.ActiveDocument(); got != "e" || out(d) != "f" {
		t.Errorf("active %q with %q out", got, out(d))
	}
	// A layout that unpins a document shows it pinned.
	l := d.Layout()
	l.Root = Node{Children: []Node{{Panels: []string{"e", "f"}, Unpinned: []string{"e", "f"}, Edge: Start}, {Center: true, Fill: true}, {Panels: []string{"t"}}}}
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d, "H([e ~f]@Start C [t])")
}

// Only docked groups hide, whatever floats beside them.
func TestAutoHideAndFloats(t *testing.T) {
	d, h := docDock(t, Options{AutoHide: true, Floating: FloatWindowsOrInside}, "a")
	d.Move("t", "f", Tab)
	d.AutoHideGroup("f")
	checkLay(t, d, "H([~f ~t]@Start C[a])")
	// From the strip into a frame, split there, and back to the strip.
	if !d.Float("f") || d.AutoHidden("f") {
		t.Fatalf("Float of a hidden panel: %s", layStr(d))
	}
	d.Move("t", "f", Bottom)
	h.Frame()
	checkLay(t, d, "C[a]; V([f] [t])")
	if d.AutoHide("t") || d.AutoHideGroup("f") {
		t.Errorf("a floating panel hides: %s", layStr(d))
	}
	d.Redock("t")
	d.Redock("f")
	if !d.AutoHidden("f") || !d.AutoHidden("t") {
		t.Errorf("docked again: %s", layStr(d))
	}
	// Unpinned in Floating is refused at any depth.
	l := d.Layout()
	l.Floating = []Float{{Group: Node{Children: []Node{{Panels: []string{"f"}}, {Panels: []string{"t"}, Unpinned: []string{"t"}, Edge: Start}}}}}
	l.Root = Node{Center: true, Panels: []string{"a"}}
	if err := d.SetLayout(l); !errors.Is(err, ErrBadLayout) {
		t.Errorf("unpinned in a float: %v", err)
	}
	// A frame lies above the strips' flyout, clear of the strips.
	d.Float("t")
	h.Frame()
	fr := frame(t, d, "t")
	d.userPlace(fr.fv.f, FloatRect{X: -50, Y: 0, Width: 300, Height: 200}, "")
	h.Frame()
	if s, f := rectIn(d.strips[0], d), rectIn(fr, d); f.X < s.X+s.W {
		t.Errorf("the frame %+v covers the strip %+v", f, s)
	}
}

// Tab positions count the auto-hidden panels between the tabs.
func TestAutoHideTabIndexes(t *testing.T) {
	fakeWindows(t)
	g := &Link{}
	one := docWin(t, g, "One", "H([a b c] C)", allOn, []string{"a", "b", "c"})
	two := newLinked(t, g, "H(C [x y z])", "x", "y", "z").show(t, "Two")
	one.d.AutoHide("b")
	one.frame(t)
	wantLayout(t, one, "H([a ~b c]@Start C)")

	// Onto the gap before c, the second of the two tabs.
	tabs := one.d.groups[one.d.m.group("a")].tabs
	r, tr := rectIn(tabs, one.d), tabs.TabRect(1)
	at := gfx.Point{X: r.X + tr.X + 2, Y: r.Y + r.H/2}
	dr := two.d.newDrag([]string{"x"}, "x")
	if one.d.DragOver(dr, at) != window.DragMove {
		t.Fatal("refused")
	}
	one.d.DragDrop(dr, at, window.DragMove)
	one.frame(t)
	wantLayout(t, one, "H([a ~b x* c]@Start C)")
	if got := one.d.groups[one.d.m.group("x")]; !slices.Equal(got.ids, []string{"a", "x", "c"}) || got.tabs.Selected() != 1 {
		t.Errorf("tabs %v, %d selected", got.ids, got.tabs.Selected())
	}
	// Next to the hidden one from code: on its strip, as in one Dock.
	one.d.Move("y", "b", Tab)
	wantLayout(t, one, "H([a ~b ~y x* c]@Start C)")
	// A mark set on a panel after hidden ones goes to its tab.
	one.d.SetModified("c", true)
	one.d.SetModified("b", true)
	view := one.d.groups[one.d.m.group("x")]
	if view.tabs.Modified(0) || view.tabs.Modified(1) || !view.tabs.Modified(2) {
		t.Error("the modified mark is on another tab")
	}
	if st := one.d.stripTab("b"); !st.modified() || st.dotRoom() == 0 || one.d.stripTab("y").dotRoom() != 0 {
		t.Error("the modified mark is not on the strip")
	}
	one.frame(t)
	// Pinned, each is where it was.
	one.d.PinGroup("b")
	wantLayout(t, one, "H([a b* y x c] C)")
	// AddPanel opens a closed-at-home place in a group with hidden tabs.
	one.d.AutoHide("a")
	one.d.RemovePanel("c")
	c, _ := linkedPanels("c")
	if err := one.d.AddPanel(c[0]); err != nil {
		t.Fatal(err)
	}
	if one.d.AutoHidden("c") || one.d.m.group("c") != one.d.m.group("a") {
		t.Errorf("added: %s", layStr(one.d))
	}
	restorable(t, one.d)
}

// The dot of an auto-hidden panel is painted and told to screen readers.
func TestAutoHideModifiedMark(t *testing.T) {
	for _, rtl := range []bool{false, true} {
		d, h, _ := autoDock(t, "V(H([a b] C) [c])", rtl)
		d.AutoHide("a")
		d.AutoHide("c")
		h.Frame()
		for _, id := range []string{"a", "c"} {
			before := tabOf(t, d, id).full()
			d.SetModified(id, true)
			d.Show(id)
			h.Frame()
			if got := tabOf(t, d, id); got.full() != before+stripIconGp+stripDot {
				t.Errorf("rtl %v: %s is %v long, was %v", rtl, id, got.full(), before)
			}
			if e := h.Find(a11y.RoleButton, "Panel "+id); e.Node().Description != h.Root().Strings().Modified {
				t.Errorf("%s described as %q", id, e.Node().Description)
			}
			d.SetModified(id, false)
			h.Frame()
			if tabOf(t, d, id).full() != before {
				t.Errorf("%s keeps the dot", id)
			}
		}
	}
}

// docWin is a linked window with every option on and docs open.
func docWin(t *testing.T, g *Link, title, root string, opt Options, tools []string, docs ...string) *linkedWin {
	t.Helper()
	ps, fields := linkedPanels(tools...)
	opt.Link = g
	if opt.Center == nil {
		opt.Center = widget.NewTextField("")
	}
	w := &linkedWin{field: fields, d: New(ps, Layout{Root: lay(t, root)}, &opt)}
	w.d.OnChange = func() { w.changes++ }
	for _, id := range docs {
		if err := w.d.AddPanel(docPanel(id)); err != nil {
			t.Fatal(err)
		}
	}
	return w.show(t, title)
}

var allOn = Options{Documents: true, AutoHide: true, Floating: FloatWindowsOrInside}

// A document moves between windows with its mark, and its home's methods
// follow it.
func TestLinkedDocuments(t *testing.T) {
	fakeWindows(t)
	g := &Link{}
	one := docWin(t, g, "One", "H([a] C)", allOn, []string{"a"}, "d1", "d2")
	two := docWin(t, g, "Two", "H(C [x])", allOn, []string{"x"}, "e1")
	one.d.SetModified("d1", true)
	item := menuItem(one, "d1", "Move to Two")
	if item == nil {
		t.Fatal("no Move to Two")
	}
	item.Action()
	one.frame(t)
	two.frame(t)
	wantLayout(t, one, "H([a] C[d2])")
	wantLayout(t, two, "H(C[e1 d1*] [x])")
	if two.d.ActiveDocument() != "d1" || one.d.ActiveDocument() != "d2" {
		t.Errorf("active %q and %q", one.d.ActiveDocument(), two.d.ActiveDocument())
	}
	marked := func(w *linkedWin, id string) bool {
		v := w.d.groups[w.d.m.group(id)]
		return v.tabs.Modified(indexOf(v.ids, id))
	}
	if !marked(two, "d1") {
		t.Error("the mark did not come along")
	}
	one.d.SetModified("d1", false)
	if marked(two, "d1") || one.d.Panel("d1").Modified {
		t.Error("SetModified of the home does not follow")
	}
	// It is still One's: AddPanel refuses another of its ID there, and the
	// same one anywhere.
	p := one.d.Panel("d1")
	for _, d := range []*Dock{one.d, two.d} {
		if err := d.AddPanel(docPanel("d1")); !errors.Is(err, ErrBadPanel) {
			t.Errorf("AddPanel of a repeated ID: %v", err)
		}
		if err := d.AddPanel(p); !errors.Is(err, ErrBadPanel) {
			t.Errorf("AddPanel of a panel in use: %v", err)
		}
	}
	// Back into One's center from code, and out again beside e1.
	if !one.d.MoveToCenter("d1") || one.d.m.group("d1") == nil {
		t.Fatal("MoveToCenter of a lent document")
	}
	wantLayout(t, one, "H([a] C[d2 d1*])")
	if !two.d.Move("d1", "e1", End) {
		t.Fatal("Move")
	}
	wantLayout(t, two, "H(CH([e1] [d1]) [x])")
	// A tool in the other's center, by MoveToCenter alone.
	if !two.d.MoveToCenter("a") || two.d.MoveToCenter("nobody") {
		t.Error("MoveToCenter of a linked dock's panel")
	}
	wantLayout(t, one, "C[d2]")
	two.d.Move("a", "", Start)

	// Closing the lent document removes it from both.
	one.changes, two.changes = 0, 0
	if !one.d.Close("d1") || one.d.Panel("d1") != nil || two.d.Panel("d1") != nil {
		t.Fatal("Close of a lent document")
	}
	if one.changes != 0 || two.changes != 1 {
		t.Errorf("OnChange %d, %d", one.changes, two.changes)
	}
	if err := two.d.AddPanel(p); err != nil {
		t.Errorf("AddPanel of the removed one: %v", err)
	}
	if two.d.own["d1"] != p || p.home != two.d {
		t.Error("the Dock it was added to is not its home")
	}
	// RemovePanel of a loan, by the borrower and by the home.
	one.d.Move("d1", "", End)
	if !one.d.RemovePanel("d1") || two.d.Panel("d1") != nil || two.d.RemovePanel("d1") {
		t.Error("RemovePanel by the borrower")
	}
	two.d.Move("d2", "e1", Tab)
	if !one.d.RemovePanel("d2") || two.d.Panel("d2") != nil {
		t.Error("RemovePanel by the home")
	}
	wantLayout(t, one, "C")
	one.d.ResetLayout()
	wantLayout(t, one, "H([a] C)")
	wantLayout(t, two, "H(C[e1] [x])")
}

// A Dock without documents takes none, in any way, but takes the tools.
func TestLinkedDocumentsRefused(t *testing.T) {
	fakeWindows(t)
	g := &Link{}
	one := docWin(t, g, "One", "H([a b] C)", allOn, []string{"a", "b"}, "d1")
	two := newLinked(t, g, "H(C [x])", "x").show(t, "Two")
	if two.d.Move("d1", "", End) || two.d.Move("d1", "x", Tab) || two.d.MoveToCenter("d1") || two.d.MoveToCenter("a") {
		t.Fatal("a document moved in")
	}
	if menuItem(one, "d1", "Move to Two") != nil {
		t.Error("offered in the menu")
	}
	at := gfx.Point{X: 5, Y: 300}
	if two.d.DragOver(one.d.newDrag([]string{"d1"}, "d1"), at) != window.DragNone {
		t.Error("offered for a drag")
	}
	// With a tool in one group: all or none.
	one.d.Move("d1", "a", Tab)
	if dr := one.d.newDrag([]string{"a", "d1", "b"}, "a"); two.d.DragOver(dr, at) != window.DragNone {
		t.Error("offered for a group with a document")
	}
	if menuItem(one, "a", "Move to Two") == nil || !two.d.Move("a", "x", Tab) {
		t.Error("a tool is refused")
	}
	// A layout that names it leaves it, too.
	l := two.d.Layout()
	l.Root.Children[1].Panels = append(l.Root.Children[1].Panels, "d1")
	if err := two.d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	if one.d.m.group("d1") == nil || two.d.panels["d1"] != nil {
		t.Error("SetLayout took it")
	}
	// Neither has documents: a Document is a panel like another.
	three := newLinked(t, g, "H(C [m])", "m").show(t, "Three")
	p, _ := linkedPanels("q")
	p[0].Document = true
	if err := three.d.AddPanel(p[0]); err != nil {
		t.Fatal(err)
	}
	if !two.d.Move("q", "x", Tab) {
		t.Error("refused between docks without documents")
	}
	two.d.Close("q")
	if three.d.Panel("q") == nil || !three.d.Show("q") {
		t.Error("closing it there removed it")
	}
}

// Panels leave split floats, in windows and in frames, for another
// window's dock and floats, and go back to them.
func TestLinkedFromFloats(t *testing.T) {
	for _, inside := range []bool{false, true} {
		fakeTools(t)
		fakeWindows(t)
		opt := allOn
		if inside {
			opt.Floating = FloatWindowsOrInside
		} else {
			opt.Floating = FloatWindows
		}
		g := &Link{}
		one := docWin(t, g, "One", "H([a b c] C)", opt, []string{"a", "b", "c"}, "d1")
		two := docWin(t, g, "Two", "H(C [x])", opt, []string{"x"})
		one.d.Float("a")
		one.d.Move("b", "a", End)
		one.d.Move("d1", "b", Tab)
		one.frame(t)
		wantLayout(t, one, "H([c] C); H([a] [b d1*])")
		// By menu, and by a drag of the group [b d1] onto a side.
		item := menuItem(one, "a", "Move to Two")
		if item == nil {
			t.Fatal("no Move to Two in a float")
		}
		item.Action()
		one.frame(t)
		two.frame(t)
		wantLayout(t, one, "H([c] C); [b d1*]")
		if two.d.m.group("a") == nil || two.field["a"] != nil || one.field["a"].Root() != two.r {
			t.Errorf("a: %s", layStr(two.d))
		}
		two.d.Float("x")
		two.frame(t)
		fv := two.d.floats[two.d.m.floatOf(two.d.m.group("x"))]
		b := fv.box.Bounds()
		at := gfx.Point{X: b.W / 2, Y: b.H - 8}
		dr := one.d.newDrag([]string{"b", "d1"}, "d1")
		if fv.box.DragOver(dr, at) != window.DragMove {
			t.Fatal("the float refuses")
		}
		fv.box.DragDrop(dr, at, window.DragMove)
		one.frame(t)
		two.frame(t)
		if f := two.d.m.floatOf(two.d.m.group("d1")); f == nil || f != fv.f || two.d.m.group("b") != two.d.m.group("d1") || len(one.d.m.floats) != 0 {
			t.Fatalf("after the drop: %s and %s", layStr(one.d), layStr(two.d))
		}
		if two.d.ActiveDocument() != "d1" {
			t.Errorf("active %q", two.d.ActiveDocument())
		}
		restorable(t, one.d)
		restorable(t, two.d)
		// The window closes: all go back, a to a float of its own.
		two.r.Close()
		one.frame(t)
		if two.d.m.known["d1"] || two.d.m.known["a"] || two.d.m.known["b"] {
			t.Errorf("still in the closed window: %s", layStr(two.d))
		}
		if !one.d.Floating("a") || !one.d.Floating("b") || !one.d.Floating("d1") || one.d.m.group("b") != one.d.m.group("d1") {
			t.Errorf("inside %v: back as %s", inside, layStr(one.d))
		}
		if len(one.d.m.closed) != 0 || one.d.panels["d1"] == nil {
			t.Error("something was closed or lost")
		}
	}
}

// Auto-hidden panels are found and move as open ones do, and go back to
// their strip.
func TestLinkedAutoHidden(t *testing.T) {
	fakeWindows(t)
	g := &Link{}
	one := docWin(t, g, "One", "H([a b c] C)", allOn, []string{"a", "b", "c"})
	two := docWin(t, g, "Two", "H(C [x y])", allOn, []string{"x", "y"})
	one.d.AutoHide("a")
	one.d.AutoHide("b")
	one.d.Show("a")
	one.frame(t)
	if out(one.d) != "a" {
		t.Fatal("a is not out")
	}
	// The strip menu offers the other window, while it is out.
	i := slices.IndexFunc(one.d.stripItems("a"), func(m *widget.MenuItem) bool { return m.Label == "Move to Two" })
	if i < 0 {
		t.Fatal("no Move to Two on the strip")
	}
	one.d.stripItems("a")[i].Action()
	one.frame(t)
	two.frame(t)
	wantLayout(t, one, "H([~b c]@Start C)")
	if out(one.d) != "" || one.d.panels["a"] != nil || two.d.m.group("a") == nil || two.d.AutoHidden("a") || one.d.AutoHidden("a") {
		t.Fatalf("a: %s and %s", layStr(one.d), layStr(two.d))
	}
	if one.field["a"].Root() != two.r {
		t.Error("a's content is not in Two")
	}
	// From code, onto Two's strip, and One's methods act on it there.
	two.d.AutoHide("x")
	if !two.d.Move("b", "x", Tab) || !two.d.AutoHidden("b") || !one.d.AutoHidden("b") {
		t.Errorf("b beside a hidden one: %s", layStr(two.d))
	}
	if !one.d.Pin("b") || two.d.AutoHidden("b") || !one.d.AutoHide("b") || !two.d.AutoHidden("b") || !one.d.PinGroup("b") || !one.d.AutoHideGroup("b") {
		t.Errorf("One's methods do not follow b: %s", layStr(two.d))
	}
	if !one.d.Show("b") || out(two.d) != "b" {
		t.Error("Show does not follow b")
	}
	restorable(t, one.d)
	restorable(t, two.d)
	// Two closes, with b out: both are on One's strip again.
	two.r.Close()
	one.frame(t)
	if !one.d.AutoHidden("a") || !one.d.AutoHidden("b") || one.d.AutoHidden("c") {
		t.Errorf("back as %s", layStr(one.d))
	}
	wantLayout(t, one, "H([~a ~b c]@Start C)")
}

// A move into a Dock at its limits is refused, and nothing is lost.
func TestLinkedLimits(t *testing.T) {
	fakeWindows(t)
	g := &Link{}
	one := docWin(t, g, "One", "H([a b] C)", allOn, []string{"a", "b"}, "d1")
	small := allOn
	small.MaxDepth, small.MaxNodes, small.MaxFloats = 2, 3, 1
	two := docWin(t, g, "Two", "H([x] C)", small, []string{"x"}, "e1")
	before := layStr(two.d)
	if two.d.Move("a", "", Bottom) || two.d.Move("d1", "e1", End) || two.d.m.known["a"] || one.d.panels["a"] == nil {
		t.Errorf("over the limits: %s", layStr(two.d))
	}
	wantLayout(t, two, before)
	wantLayout(t, one, "H([a b] C[d1])")
	dr := one.d.newDrag([]string{"a"}, "a")
	if at := (gfx.Point{X: 400, Y: 597}); two.d.DragOver(dr, at) != window.DragNone {
		t.Error("a drop past the limits is offered")
	}
	// From the menu it goes in as a tab.
	menuItem(one, "a", "Move to Two").Action()
	if one.d.panels["a"] != nil || two.d.m.group("a") == nil {
		t.Errorf("menu: %s", layStr(two.d))
	}
	two.d.Move("d1", "e1", Tab)
	restorable(t, two.d)
}

// The window of either dock closes with documents, floats and strips in
// it: loans go home, its own stay with it, and it opens again whole.
func TestLinkedCloseWithAll(t *testing.T) {
	fakeWindows(t)
	g := &Link{}
	one := docWin(t, g, "One", "H([a b] C)", allOn, []string{"a", "b"}, "d1", "d2")
	two := docWin(t, g, "Two", "H(C [x y])", allOn, []string{"x", "y"}, "e1")
	two.d.Move("a", "x", Tab)
	two.d.AutoHide("a")
	two.d.Float("x")
	two.d.Move("d1", "x", Bottom)
	two.d.Move("d2", "e1", End)
	one.d.Move("e1", "", End)
	two.frame(t)
	one.frame(t)
	two.r.Close()
	one.frame(t)
	wantLayout(t, one, "H([a b] C[d1 d2] [e1])")
	wantLayout(t, two, "H(C [y]); [x]")
	if two.d.Panel("e1") == nil || two.d.panels["e1"] != nil {
		t.Error("the document Two lent did not stay in One")
	}
	// One closes as well: what it holds stays with it; Two, shown again,
	// takes back its own document.
	one.r.Close()
	two.show(t, "Two again")
	if two.d.panels["e1"] == nil || one.d.m.known["e1"] {
		t.Errorf("Two again: %s", layStr(two.d))
	}
	checkModel(t, one.d.m)
	checkModel(t, two.d.m)
}

// With everything on, the layouts of two windows, saved and read back,
// restore both, documents and all, in either order.
func TestLinkedRestoreAll(t *testing.T) {
	fakeWindows(t)
	open := func(id string) *Panel { return docPanel(id) }
	windows := func() (one, two *linkedWin) {
		g := &Link{}
		opt := allOn
		opt.NewPanel = open
		one = docWin(t, g, "One", "V(H([a b] C) [c])", opt, []string{"a", "b", "c"})
		two = docWin(t, g, "Two", "H(C [x y])", opt, []string{"x", "y"})
		return one, two
	}
	one, two := windows()
	for _, id := range []string{"d1", "d2", "same"} {
		if err := one.d.AddPanel(docPanel(id)); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"e1", "e2", "same"} { // "same" is open in both
		if err := two.d.AddPanel(docPanel(id)); err != nil {
			t.Fatal(err)
		}
	}
	one.d.Move("d2", "d1", End)
	one.d.AutoHide("a")
	one.d.Close("c")
	one.d.Move("x", "b", Bottom)
	two.d.Move("d1", "e1", Bottom)
	two.d.Float("e2")
	two.d.Move("b", "e2", End)
	two.d.AutoHideGroup("y")
	one.frame(t)
	two.frame(t)
	wantLayout(t, one, "H(V([~a]@Start [x]) CH([same] [d2]))")
	l1, l2 := one.d.Layout(), two.d.Layout()
	restorable(t, one.d)
	restorable(t, two.d)
	reread := func(l Layout) Layout {
		b, err := toml.Marshal(l)
		if err != nil {
			t.Fatal(err)
		}
		var out Layout
		if err := toml.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	for _, first := range []int{0, 1} {
		one, two := windows()
		set := []func() error{
			func() error { return one.d.SetLayout(reread(l1)) },
			func() error { return two.d.SetLayout(reread(l2)) },
		}
		for _, i := range []int{first, 1 - first} {
			if err := set[i](); err != nil {
				t.Fatal(err)
			}
		}
		if got := one.d.Layout(); !reflect.DeepEqual(got, l1) {
			t.Errorf("%d first: One is %s\n%+v, want\n%+v", first, layStr(one.d), got, l1)
		}
		if got := two.d.Layout(); !reflect.DeepEqual(got, l2) {
			t.Errorf("%d first: Two is %s\n%+v, want\n%+v", first, layStr(two.d), got, l2)
		}
		if a, b := one.d.panels["same"], two.d.panels["same"]; a == nil || b == nil || a == b {
			t.Error("the document open in both windows is not")
		}
		one.frame(t)
		two.frame(t)
	}
}

// A group dropped on itself with another of its tabs shown shows it.
func TestDropOnSelfSelects(t *testing.T) {
	d, h, contents := insideDock(t, "H([a b] C [c d])", false)
	at := winCenter(d.groups[d.m.group("a")])
	dr := d.newDrag([]string{"a", "b"}, "b")
	if d.DragOver(dr, at) == window.DragNone {
		t.Skip("nothing to drop on") // no zone: nothing changes
	}
	d.DragDrop(dr, at, window.DragMove)
	h.Frame()
	checkLay(t, d, "H([a b*] C [c d])")
	if contents["b"].Root() != h.Root() {
		t.Error("b is selected, but not shown")
	}
}

// The panels beside the center go back to another window: the center, now
// the whole layout, keeps no size from its old split.
func TestLinkedLeavesCenterAlone(t *testing.T) {
	one, two := twoWindows(t)
	l := one.d.Layout()
	l.Closed = []string{"x", "y"}
	if err := two.d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	one.d.Move("x", "", End) // on loan the other way, so Two is read twice
	one.d.Close("x")
	wantLayout(t, two, "H([a b] C)")
	two.frame(t)
	one.d.ResetLayout()
	if l := two.d.Layout(); !reflect.DeepEqual(l.Root, Node{Center: true}) {
		t.Errorf("Two: %+v", l.Root)
	}
	restorable(t, two.d)
}
