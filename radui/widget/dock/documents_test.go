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

func docPanel(id string) *Panel {
	return &Panel{ID: id, Title: "Doc " + id, Document: true, Content: widget.NewTextField("text of " + id)}
}

// docDock makes a Dock with documents, tool panels f (at the left) and t
// (at the bottom) around an editor placeholder, in an 800 by 600
// harness, with docs opened in the center.
func docDock(t *testing.T, opt Options, docs ...string) (*Dock, *widgettest.Harness) {
	t.Helper()
	opt.Documents = true
	if opt.Center == nil {
		opt.Center = widget.NewTextField("")
	}
	d := New([]*Panel{
		{ID: "f", Title: "Files", Content: widget.NewLabel("files")},
		{ID: "t", Title: "Terminal", Content: widget.NewLabel("terminal")},
	}, Layout{Root: lay(t, "V(H([f] C) [t])")}, &opt)
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	for _, id := range docs {
		if err := d.AddPanel(docPanel(id)); err != nil {
			t.Fatal(err)
		}
	}
	h.Frame()
	return d, h
}

// groupRect returns the window rectangle of the group of panel id.
func groupRect(t *testing.T, d *Dock, h *widgettest.Harness, id string) gfx.Rect {
	t.Helper()
	h.Frame()
	g := d.groups[d.m.group(id)]
	if g == nil {
		t.Fatalf("no group for %s", id)
	}
	return g.WindowRect()
}

func checkLay(t *testing.T, d *Dock, want string) {
	t.Helper()
	if got := layStr(d); got != want {
		t.Errorf("layout %s, want %s", got, want)
	}
}

func TestDocumentsAddAndRemove(t *testing.T) {
	d, h := docDock(t, Options{})
	center := d.opt.Center
	checkLay(t, d, "V(H([f] C) [t])")
	if center.WidgetBase().Root() != h.Root() || d.ActiveDocument() != "" {
		t.Fatal("an empty center does not show Options.Center")
	}
	for _, id := range []string{"a", "b"} {
		if err := d.AddPanel(docPanel(id)); err != nil {
			t.Fatal(err)
		}
	}
	checkLay(t, d, "V(H([f] C[a b*]) [t])")
	if center.WidgetBase().Root() != nil || d.ActiveDocument() != "b" || !d.Shown("b") {
		t.Errorf("after AddPanel: active %q", d.ActiveDocument())
	}
	// A new document goes after the shown one.
	d.Show("a")
	d.AddPanel(docPanel("c"))
	checkLay(t, d, "V(H([f] C[a c* b]) [t])")

	for _, p := range []*Panel{nil, {ID: ""}, {ID: strings.Repeat("x", MaxIDLen+1)}, {ID: "a"}, {ID: "f"}} {
		if err := d.AddPanel(p); !errors.Is(err, ErrBadPanel) {
			t.Errorf("AddPanel(%v): %v", p, err)
		}
	}
	checkLay(t, d, "V(H([f] C[a c* b]) [t])")

	// Documents are removed by Close; the last leaves the placeholder.
	if !d.Close("c") || d.Panel("c") != nil || d.Close("c") || d.Show("c") {
		t.Error("Close did not remove a document")
	}
	if d.ActiveDocument() != "b" {
		t.Errorf("active after closing c: %q", d.ActiveDocument())
	}
	if !d.RemovePanel("a") || !d.RemovePanel("b") || d.RemovePanel("b") {
		t.Error("RemovePanel")
	}
	h.Frame()
	checkLay(t, d, "V(H([f] C) [t])")
	if center.WidgetBase().Root() != h.Root() || d.ActiveDocument() != "" {
		t.Error("the placeholder did not come back")
	}
	if l := d.Layout(); len(l.Closed) != 0 {
		t.Errorf("closed documents are listed: %v", l.Closed)
	}
	// A tool panel given to New can be removed too, and ResetLayout then
	// does without it.
	d.RemovePanel("t")
	d.ResetLayout()
	checkLay(t, d, "H([f] C)")
	// An ID can be used again.
	if err := d.AddPanel(docPanel("a")); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d, "H([f] C[a])")
}

// Without Options.Center the center is still there for documents, and a
// panel added with no default place goes to the End.
func TestDocumentsNoPlaceholder(t *testing.T) {
	d := New([]*Panel{{ID: "f", Title: "Files"}}, Layout{Root: lay(t, "[f]")}, &Options{Documents: true})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	checkLay(t, d, "H([f] C)")
	c := d.blank.WidgetBase().WindowRect()
	if c.W < 100 || d.blank.WidgetBase().Root() != h.Root() {
		t.Fatalf("no empty center area: %v", c)
	}
	tabDrag(t, d, h, "f", gfx.Point{X: c.X + c.W/2, Y: c.Y + c.H/2})
	checkLay(t, d, "C[f]")
	d.AddPanel(&Panel{ID: "x", Title: "X"})
	checkLay(t, d, "H(C[f] [x])")
}

// A document given to New and not in the default layout starts in the
// center; a default layout may place documents and tools in the center.
func TestDocumentsInDefault(t *testing.T) {
	ps := []*Panel{docPanel("a"), docPanel("b"), {ID: "f"}}
	d := New(ps, Layout{Root: lay(t, "H([f] C)")}, &Options{Documents: true})
	checkLay(t, d, "H([f] C[a b])")
	d = New(ps, Layout{Root: lay(t, "H([a] C[b f])")}, &Options{Documents: true})
	checkLay(t, d, "H([a] C[b f])")
}

func TestDocumentsDragging(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b", "c")
	checkLay(t, d, "V(H([f] C[a b c*]) [t])")

	// To the right part of the documents' group: the area splits.
	r := groupRect(t, d, h, "c")
	tabDrag(t, d, h, "c", gfx.Point{X: r.X + r.W - 30, Y: r.Y + r.H/2})
	checkLay(t, d, "V(H([f] CH([a b*] [c])) [t])")
	// Below that group: the area gets a split inside its split.
	r = groupRect(t, d, h, "c")
	tabDrag(t, d, h, "b", gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H - 30})
	checkLay(t, d, "V(H([f] CH([a] V([c] [b]))) [t])")
	// The groups share the room.
	ra, rc := groupRect(t, d, h, "a"), groupRect(t, d, h, "c")
	if diff := ra.W - rc.W; diff < -8 || diff > 8 {
		t.Errorf("the split is uneven: %v and %v", ra.W, rc.W)
	}
	// Into another document group, as a tab.
	tabDrag(t, d, h, "b", winCenter(d.groups[d.m.group("a")]))
	checkLay(t, d, "V(H([f] CH([a b*] [c])) [t])")
	// The last document of a group leaves: the split collapses.
	tabDrag(t, d, h, "c", winCenter(d.groups[d.m.group("a")]))
	checkLay(t, d, "V(H([f] C[a b c*]) [t])")

	// Out of the center into a tool group, and onto the dock's edge.
	tabDrag(t, d, h, "c", winCenter(d.groups[d.m.group("f")]))
	checkLay(t, d, "V(H([f c*] C[a b*]) [t])")
	tabDrag(t, d, h, "c", gfx.Point{X: 795, Y: 300})
	checkLay(t, d, "H(V(H([f] C[a b*]) [t]) [c])")
	// And a tool panel into the documents.
	tabDrag(t, d, h, "f", winCenter(d.groups[d.m.group("a")]))
	checkLay(t, d, "H(V(C[a b f*] [t]) [c])")

	// Just inside the area's bottom edge: beside the whole area, not a
	// split within it.
	h.Frame()
	r = groupRect(t, d, h, "a")
	tabDrag(t, d, h, "f", gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H - 5})
	checkLay(t, d, "H(V(C[a b*] [f] [t]) [c])")
}

// The 16 pixels inside a split center area's edge go beside the whole
// area, on every side but the one under the tab strips.
func TestDocumentsAreaEdge(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b")
	d.Move("b", "a", End)
	checkLay(t, d, "V(H([f] CH([a] [b])) [t])")
	r := groupRect(t, d, h, "a")
	tabDrag(t, d, h, "t", gfx.Point{X: r.X + 5, Y: r.Y + r.H/2})
	checkLay(t, d, "H([f] [t] CH([a] [b]))")
	r = groupRect(t, d, h, "b")
	tabDrag(t, d, h, "t", gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H - 5})
	// The dock's own edge is under the pointer there.
	checkLay(t, d, "V(H([f] CH([a] [b])) [t])")
}

// Dropping into the empty center opens the panel there in its middle and
// beside it at its sides.
func TestDocumentsEmptyCenterDrop(t *testing.T) {
	d, h := docDock(t, Options{})
	c := d.opt.Center.WidgetBase().WindowRect()
	tabDrag(t, d, h, "t", gfx.Point{X: c.X + c.W - 30, Y: c.Y + c.H/2})
	checkLay(t, d, "H([f] C [t])")
	c = d.opt.Center.WidgetBase().WindowRect()
	tabDrag(t, d, h, "t", gfx.Point{X: c.X + c.W/2, Y: c.Y + c.H/2})
	checkLay(t, d, "H([f] C[t])")
}

// Without Options.Documents nothing changes: the center takes no tabs,
// Document means nothing and a layout with panels in the center is
// refused.
func TestDocumentsOff(t *testing.T) {
	d, h, _ := testDock(t, "H([a] C [b])", false)
	c := d.opt.Center.WidgetBase().WindowRect()
	tabDrag(t, d, h, "a", gfx.Point{X: c.X + c.W/2 + 40, Y: c.Y + c.H/2})
	checkLay(t, d, "H(C [a] [b])")
	for _, root := range []string{"H([a] C[b])", "H([a] CH([b] [c]))"} {
		if err := d.SetLayout(Layout{Root: lay(t, root)}); !errors.Is(err, ErrBadLayout) {
			t.Errorf("%s: %v", root, err)
		}
	}
	if d.MoveToCenter("a") || d.ActiveDocument() != "" || d.centerItems("a") != nil {
		t.Error("documents work without Options.Documents")
	}
	if err := d.AddPanel(&Panel{ID: "z", Title: "Z", Document: true}); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d, "H(C [a] [b] [z])")
	if !d.Close("z") || d.Panel("z") == nil || !d.Show("z") {
		t.Error("Close removed a panel without Options.Documents")
	}
}

func TestDocumentsSaveRestore(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b", "c", "d")
	d.Move("c", "a", End)
	d.Move("d", "c", Bottom)
	d.Show("a")
	h.Frame()
	checkLay(t, d, "V(H([f] CH([a b] V([c] [d]))) [t])")
	b, err := toml.Marshal(d.Layout())
	if err != nil {
		t.Fatal(err)
	}
	var saved Layout
	if err := toml.Unmarshal(b, &saved); err != nil {
		t.Fatal(err)
	}

	var made []string
	d2, _ := docDock(t, Options{NewPanel: func(id string) *Panel {
		made = append(made, id)
		if id == "d" {
			return nil // the file is gone
		}
		return docPanel(id)
	}})
	if err := d2.SetLayout(saved); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d2, "V(H([f] CH([a b] [c])) [t])")
	if !reflect.DeepEqual(made, []string{"a", "b", "c", "d"}) {
		t.Errorf("NewPanel called for %v", made)
	}
	if d2.Panel("d") != nil || !d2.Panel("a").Document {
		t.Error("wrong panels")
	}
	// Restoring again makes nothing for panels the Dock has.
	made = nil
	if err := d2.SetLayout(saved); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(made, []string{"d"}) {
		t.Errorf("second restore made %v", made)
	}

	// Without a factory the IDs are dropped.
	d3, _ := docDock(t, Options{})
	if err := d3.SetLayout(saved); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d3, "V(H([f] C) [t])")

	// Open documents a layout does not name stay, in the center, and
	// keep their place in the group they are added to.
	d4, _ := docDock(t, Options{}, "x", "y")
	if err := d4.SetLayout(Layout{Root: lay(t, "H(C [f])")}); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d4, "H(C[x y] [f] [t])") // t goes where the default puts it
	d4.Move("y", "x", End)
	d4.ResetLayout()
	checkLay(t, d4, "V(H([f] C[x y]) [t])")
}

func TestDocumentsFactoryLimits(t *testing.T) {
	calls := 0
	f := func(id string) *Panel { calls++; return docPanel(id) }
	d, _ := docDock(t, Options{NewPanel: f, MaxPanels: 3})
	l := Layout{Root: lay(t, "H([f] C[a b c d])")}
	if err := d.SetLayout(l); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("4 new panels with MaxPanels 3: %v", err)
	}
	if calls != 0 || d.Panel("a") != nil {
		t.Fatal("NewPanel ran for a refused layout")
	}
	// A refused layout makes nothing either.
	if err := d.SetLayout(Layout{Version: 9, Root: lay(t, "C[a]")}); !errors.Is(err, ErrBadLayout) || calls != 0 {
		t.Fatalf("bad version: %v, %d calls", err, calls)
	}
	// Known and repeated IDs do not count; bad ones are not asked for.
	l = Layout{Root: Node{Center: true, Panels: []string{"a", "a", "f", "b", "", strings.Repeat("x", MaxIDLen+1), "c"}}}
	if err := d.SetLayout(l); err != nil || calls != 3 {
		t.Fatalf("%v, %d calls", err, calls)
	}
	defer func() {
		if recover() == nil {
			t.Error("a Panel with another ID did not panic")
		}
	}()
	d.opt.NewPanel = func(string) *Panel { return docPanel("other") }
	d.SetLayout(Layout{Root: lay(t, "C[q]")})
}

func TestDocumentsCloseByUser(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b")
	ask := false
	d.Panel("b").OnClose = func() bool { return ask }
	changes := 0
	d.OnChange = func() { changes++ }
	tabs := func(id string) *widget.TabBar { return d.groups[d.m.group(id)].tabs }
	h.Root().SetFocus(tabs("b"))
	h.Press(window.KeyDelete, 0)
	h.Frame()
	if !d.Shown("b") || changes != 0 {
		t.Fatal("OnClose returning false did not keep the document")
	}
	ask = true
	h.Press(window.KeyDelete, 0)
	h.Frame()
	if d.Panel("b") != nil || changes != 1 {
		t.Fatalf("Delete did not remove b (%d changes)", changes)
	}
	if h.Root().Focus() != tabs("a") {
		t.Errorf("focus after closing a document: %T", h.Root().Focus())
	}
	h.Press(window.KeyDelete, 0)
	h.Frame()
	if h.Root().Focus() != d.opt.Center {
		t.Errorf("focus after the last document: %T", h.Root().Focus())
	}
	// The last one of a split: the focus goes to another document group.
	d.AddPanel(docPanel("c"))
	d.AddPanel(docPanel("e"))
	d.Move("e", "c", End)
	h.Frame()
	h.Root().SetFocus(tabs("e"))
	h.Press(window.KeyDelete, 0)
	h.Frame()
	if h.Root().Focus() != tabs("c") {
		t.Errorf("focus after closing a group: %T", h.Root().Focus())
	}
	// OnClose may remove the panel itself, as an asynchronous question
	// does later.
	d.Panel("c").OnClose = func() bool { d.RemovePanel("c"); return true }
	changes = 0
	d.closeByUser("c")
	if d.Panel("c") != nil || changes != 0 {
		t.Error("removing in OnClose")
	}
}

func TestDocumentsModified(t *testing.T) {
	d, h := docDock(t, Options{})
	p := docPanel("a")
	p.Modified = true
	d.AddPanel(p)
	d.AddPanel(docPanel("b"))
	tabs := func() *widget.TabBar { h.Frame(); return d.groups[d.m.group("a")].tabs }
	if !tabs().Modified(0) || tabs().Modified(1) {
		t.Fatal("Panel.Modified is not shown")
	}
	d.SetModified("b", true)
	d.SetModified("a", false)
	d.SetModified("zz", true)
	if tabs().Modified(0) || !tabs().Modified(1) {
		t.Fatal("SetModified")
	}
	d.Move("b", "a", End) // rebuilt groups keep the dots
	h.Frame()
	if !d.groups[d.m.group("b")].tabs.Modified(0) {
		t.Fatal("the dot was lost in a move")
	}
}

func TestDocumentsActive(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b")
	d.Move("b", "a", End)
	h.Frame()
	if d.ActiveDocument() != "b" {
		t.Fatalf("after the move: %q", d.ActiveDocument())
	}
	// Focus in a document's content makes it the active one, and it
	// stays so while the focus is in a tool panel.
	h.Root().SetFocus(d.Panel("a").Content)
	h.Frame()
	h.Root().SetFocus(d.groups[d.m.group("f")].tabs)
	h.Frame()
	if d.ActiveDocument() != "a" {
		t.Errorf("after focusing a: %q", d.ActiveDocument())
	}
	// A new document opens in the group used last.
	d.AddPanel(docPanel("c"))
	checkLay(t, d, "V(H([f] CH([a c*] [b])) [t])")
	// The focus counts even before a frame is painted.
	h.Root().SetFocus(d.Panel("b").Content)
	if d.ActiveDocument() != "b" {
		t.Errorf("with the focus in b: %q", d.ActiveDocument())
	}
	// Selecting a tab.
	h.Root().SetFocus(nil)
	h.Frame()
	tr, wr := d.groups[d.m.group("a")].tabs.TabRect(0), d.groups[d.m.group("a")].tabs.WindowRect()
	h.Click(wr.X+tr.X+tr.W/2, wr.Y+tr.H/2)
	h.Root().SetFocus(nil)
	if d.ActiveDocument() != "a" {
		t.Errorf("after clicking a's tab: %q", d.ActiveDocument())
	}
}

func TestDocumentsMenu(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b")
	menu := func(id, item string) bool {
		t.Helper()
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
	changes := 0
	d.OnChange = func() { changes++ }
	if menu("b", "Move to Center") || menu("b", "Move to Next Group") {
		t.Error("a command for one group of the center shows")
	}
	if !menu("b", "Split to Bottom") {
		t.Fatal("no Split to Bottom")
	}
	checkLay(t, d, "V(H([f] CV([a] [b])) [t])")
	if menu("b", "Split to End") {
		t.Error("Split shows for a group of one")
	}
	if !menu("b", "Move to Next Group") {
		t.Fatal("no Move to Next Group")
	}
	checkLay(t, d, "V(H([f] C[a b*]) [t])")
	if !menu("t", "Move to Center") {
		t.Fatal("no Move to Center")
	}
	checkLay(t, d, "H([f] C[a b t*])")
	if changes != 3 {
		t.Errorf("OnChange %d times", changes)
	}
	if !d.MoveToCenter("f") || d.MoveToCenter("f") || d.MoveToCenter("zz") {
		t.Error("MoveToCenter")
	}
	checkLay(t, d, "C[a b t f*]")
}

// A tool panel that was in the center goes back there, one beside the
// center goes back beside the whole area.
func TestDocumentsPlaces(t *testing.T) {
	d, _ := docDock(t, Options{}, "a", "b")
	d.MoveToCenter("t")
	d.Close("t")
	d.Show("t")
	checkLay(t, d, "H([f] C[a b t*])")

	// f is beside the area; the area splits, then f comes back beside
	// all of it.
	d.Close("f")
	d.Move("b", "a", Bottom)
	d.Show("f")
	checkLay(t, d, "H([f] CV([a t*] [b]))")
	// Also when the document it was beside is gone and others came.
	d.Close("f")
	d.RemovePanel("a")
	d.RemovePanel("b")
	d.RemovePanel("t")
	d.AddPanel(docPanel("c"))
	d.Show("f")
	checkLay(t, d, "H([f] C[c])")

	// A tool in a split of the area goes back into that split.
	d.AddPanel(&Panel{ID: "o", Title: "Outline"})
	d.Move("o", "c", End)
	d.Close("o")
	d.Show("o")
	checkLay(t, d, "H([f] CH([c] [o]))")
}

func TestDocumentsFloat(t *testing.T) {
	fakeTools(t)
	d, h := docDock(t, Options{}, "a", "b")
	if !d.Float("b") {
		t.Fatal("Float(b)")
	}
	checkLay(t, d, "V(H([f] C[a]) [t]); [b]")
	if d.ActiveDocument() == "" {
		t.Error("no active document")
	}
	d.Redock("b")
	checkLay(t, d, "V(H([f] C[a b*]) [t])")
	// Its place was in the center, though the group it shared is gone.
	d.Float("b")
	d.RemovePanel("a")
	d.Redock("b")
	checkLay(t, d, "V(H([f] C[b]) [t])")
	// RemovePanel closes a floating document's window.
	d.AddPanel(docPanel("c"))
	d.Float("c")
	fv := floatOf(t, d, "c")
	dr := d.newDrag([]string{"c"}, "c")
	d.RemovePanel("c")
	h.Frame()
	if len(d.floats) != 0 || fv.root != nil {
		t.Fatal("the float stayed")
	}
	// A drag of a removed panel does nothing.
	if d.DragOver(dr, gfx.Point{X: 400, Y: 300}) != window.DragNone {
		t.Error("a removed panel can still be dropped")
	}
	d.DragDrop(dr, gfx.Point{X: 400, Y: 300}, window.DragMove)
	d.droppedOutside([]string{"c"}, "c", 10, 10, true)
	checkLay(t, d, "V(H([f] C[b]) [t])")
	// A floating document's close button removes it.
	d.Float("b")
	d.closeFloat(floatOf(t, d, "b"))
	if d.Panel("b") != nil || len(d.floats) != 0 {
		t.Error("closing the float did not remove b")
	}
	// FloatNone layouts put documents in the center, tools at the End.
	d2, _ := docDock(t, Options{Floating: FloatNone}, "a")
	l := Layout{Root: lay(t, "H(C [f])"), Floating: []Float{{Group: Node{Panels: []string{"a", "t"}}}}}
	if err := d2.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d2, "H(C[a] [f] [t])")
}

// The user's moves stay within the limits, so the layout can be
// restored.
func TestDocumentsMoveLimits(t *testing.T) {
	d, h := docDock(t, Options{MaxDepth: 4, MaxFloats: 1}, "a", "b", "c")
	// V > H > the area > group is depth 3.
	if !d.Move("b", "a", Bottom) { // depth 4
		t.Fatal("Move to depth 4")
	}
	checkLay(t, d, "V(H([f] CV([a c*] [b])) [t])")
	if d.Move("c", "a", End) { // depth 5
		t.Fatal("moved past MaxDepth")
	}
	r := groupRect(t, d, h, "a")
	dr := d.newDrag([]string{"c"}, "c")
	at := gfx.Point{X: r.X + r.W - 30, Y: r.Y + r.H/2}
	if d.DragOver(dr, at) != window.DragNone || !d.ind.r.Empty() {
		t.Error("a split past MaxDepth is offered")
	}
	// The menu leaves out what cannot be done.
	for _, it := range d.centerItems("c") {
		if it.Label == "Split to End" {
			t.Error("menu offers a split past MaxDepth")
		}
	}
	// Another of the same axis adds no depth.
	if !d.Move("c", "a", Bottom) {
		t.Fatal("Move along the axis")
	}
	if err := d.SetLayout(d.Layout()); err != nil {
		t.Fatalf("own layout refused: %v", err)
	}

	fakeTools(t)
	if !d.Float("a") || d.Float("b") {
		t.Error("floated past MaxFloats")
	}
	// A Dock without documents keeps to the limits too, before and after
	// a panel is added.
	tools := New([]*Panel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, Layout{Root: lay(t, "H([a] C [b c])")},
		&Options{Center: widget.NewSpacer(), MaxDepth: 2})
	if tools.Move("b", "c", Bottom) {
		t.Fatal("moved past MaxDepth")
	}
	tools.AddPanel(&Panel{ID: "z"})
	tools.Close("z")
	if tools.Move("b", "c", Bottom) {
		t.Fatal("moved past MaxDepth with an added panel")
	}
}

// A whole group of documents moves by its grip; beside its own area,
// with no other document in it, it does not move.
func TestDocumentsGroupDrag(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b")
	grip := func(to func() gfx.Point) {
		t.Helper()
		h.Frame()
		p, q := winCenter(d.groups[d.m.group("a")].grip), to()
		h.Move(p.X, p.Y)
		h.MouseDown(window.ButtonLeft, p.X, p.Y)
		for k := 1; k <= 8; k++ {
			f := float64(k) / 8
			h.Move(p.X+(q.X-p.X)*f, p.Y+(q.Y-p.Y)*f)
		}
		h.MouseUp(window.ButtonLeft, q.X, q.Y)
		h.Frame()
	}
	grip(func() gfx.Point {
		r := groupRect(t, d, h, "a")
		return gfx.Point{X: r.X + 5, Y: r.Y + r.H/2}
	})
	checkLay(t, d, "V(H([f] C[a b*]) [t])")
	grip(func() gfx.Point { return winCenter(d.groups[d.m.group("f")]) })
	checkLay(t, d, "V(H([f a b*] C) [t])")
	grip(func() gfx.Point { return winCenter(d.opt.Center) })
	checkLay(t, d, "V(C[f a b*] [t])")
}

// A panel the default layout puts in the center goes there when a
// layout leaves it out.
func TestDocumentsDefaultCenter(t *testing.T) {
	for _, def := range []string{"H([a] C[f])", "H([a] CH([b] [f]))"} {
		d := New([]*Panel{{ID: "a"}, {ID: "b"}, {ID: "f"}}, Layout{Root: lay(t, def)}, &Options{Documents: true})
		if err := d.SetLayout(Layout{Root: lay(t, "H([a] C)")}); err != nil {
			t.Fatal(err)
		}
		want := "H([a] C[f])"
		if def != "H([a] C[f])" {
			want = "H([a] C[b f*])"
		}
		checkLay(t, d, want)
	}
}

// The focus stays in the Dock, on the tabs, when an added or shown panel
// covers the content or placeholder that had it.
func TestDocumentsFocusCovered(t *testing.T) {
	d, h := docDock(t, Options{}, "a")
	want := func(what, id string) {
		t.Helper()
		h.Frame()
		if g := d.groups[d.m.group(id)]; g == nil || h.Root().Focus() != g.tabs {
			t.Errorf("%s: focus on %T, want the tabs of %s", what, h.Root().Focus(), id)
		}
	}
	h.Root().SetFocus(d.Panel("a").Content)
	d.AddPanel(docPanel("b"))
	want("AddPanel", "b")
	h.Root().SetFocus(d.Panel("b").Content)
	d.Show("a")
	want("Show", "a")
	h.Root().SetFocus(d.Panel("a").Content)
	d.MoveToCenter("t")
	want("MoveToCenter", "t")
	h.Root().SetFocus(d.groups[d.m.group("t")].tabs)
	d.Show("a")
	h.Root().SetFocus(d.Panel("a").Content)
	d.Move("b", "", Bottom) // a stays shown and keeps the focus
	h.Frame()
	if h.Root().Focus() != d.Panel("a").Content {
		t.Errorf("a move beside the focus took it: %T", h.Root().Focus())
	}

	d, h = docDock(t, Options{})
	h.Root().SetFocus(d.opt.Center)
	d.AddPanel(docPanel("a"))
	want("AddPanel over the placeholder", "a")

	hs, _ := fakeTools(t)
	d.AddPanel(docPanel("b"))
	d.Float("a")
	d.m.drop([]string{"b"}, "b", target{group: d.m.group("a"), side: Tab, index: 1})
	d.rebuild()
	fh := hs[floatOf(t, d, "b").box]
	fh.Root().SetFocus(d.Panel("b").Content)
	d.Show("a")
	if fh.Root().Focus() != d.groups[d.m.group("a")].tabs {
		t.Errorf("Show in a float: focus on %T", fh.Root().Focus())
	}
}

// Closing the last document with nothing to focus in the center moves
// the focus to another area, so F6 goes on working.
func TestDocumentsFocusAfterLast(t *testing.T) {
	d := New([]*Panel{{ID: "f", Title: "Files"}}, Layout{Root: lay(t, "H([f] C)")}, &Options{Documents: true, Center: widget.NewLabel("empty")})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	d.AddPanel(docPanel("a"))
	h.Frame()
	h.Root().SetFocus(d.Panel("a").Content)
	d.Close("a")
	h.Frame()
	if h.Root().Focus() != d.groups[d.m.group("f")].tabs {
		t.Errorf("focus on %T", h.Root().Focus())
	}
}

// Panels that a layout at a limit leaves out join a group instead of
// making a layout that the Dock would refuse at the next start.
func TestDocumentsLeftOutAtLimit(t *testing.T) {
	for _, tc := range []struct {
		opt        Options
		root, want string
	}{
		{Options{MaxDepth: 4}, "V(H([f] V([a] [b])) C)", "V(H([f] V([a] [b])) C[t])"},
		{Options{MaxNodes: 6}, "V(H([f] C[a]) [b])", "V(H([f] C[a]) [b t*])"},
	} {
		d, _ := docDock(t, tc.opt, "a", "b")
		if err := d.SetLayout(Layout{Root: lay(t, tc.root)}); err != nil {
			t.Fatal(err)
		}
		checkLay(t, d, tc.want)
		if err := d.SetLayout(d.Layout()); err != nil {
			t.Errorf("own layout refused: %v", err)
		}
	}
	// The same for floats that FloatNone docks.
	d, _ := docDock(t, Options{MaxDepth: 3, Floating: FloatNone}, "b")
	l := Layout{Root: Node{Axis: widget.Vertical, Children: []Node{lay(t, "H([f] C)"), {Panels: []string{"b"}}}}}
	l.Floating = []Float{{Group: Node{Panels: []string{"t"}}}}
	if err := d.SetLayout(l); err != nil {
		t.Fatal(err)
	}
	checkLay(t, d, "V(H([f] C) [b t*])")
	if err := d.SetLayout(d.Layout()); err != nil {
		t.Errorf("own layout refused after docking floats: %v", err)
	}
}

// Shares are pixels once a divider moved, and 1 each before: areas that
// join another split of the center keep their part of it.
func TestDocumentsShares(t *testing.T) {
	d, h := docDock(t, Options{}, "a", "b", "c", "e")
	d.Move("b", "a", End)
	d.Move("c", "b", Bottom)
	d.Move("e", "c", End)
	checkLay(t, d, "V(H([f] CH([a] V([b] H([c] [e])))) [t])")
	h.Frame()
	d.splits[d.m.centerNode()].p.SetSizes([]float64{300, 300})
	d.RemovePanel("b")
	checkLay(t, d, "V(H([f] CH([a] [c] [e])) [t])")
	a, c, e := groupRect(t, d, h, "a").W, groupRect(t, d, h, "c").W, groupRect(t, d, h, "e").W
	if diff := a - 2*c; diff < -16 || diff > 16 || c-e > 2 || e-c > 2 {
		t.Errorf("widths %v, %v, %v; want a half and two quarters", a, c, e)
	}

	// A new area beside a whole split of them, and beside a fixed one.
	m := newModel([]string{"a", "b", "o"}, true)
	m.tabbed = true
	for _, fixed := range []bool{false, true} {
		l := Layout{Root: lay(t, "CH([a] [b])")}
		l.Root.Children[0].Size, l.Root.Children[1].Size = 300, 500
		l.Root.Children[0].Fill, l.Root.Children[1].Fill = !fixed, true
		if err := m.apply(&l, limits{depth: 16, nodes: 256, floats: 32, documents: true}); err != nil {
			t.Fatal(err)
		}
		at, want := m.root, 400.0
		if fixed {
			at, want = m.root.kids[0], 500
		}
		if n := m.splitInside("o", at, Start); n.size != want {
			t.Errorf("fixed %v: the new area's share is %v, want %v", fixed, n.size, want)
		}
	}
}

// At a limit the group menu leaves out Float and the edges, which would
// do nothing.
func TestDocumentsMenuAtLimit(t *testing.T) {
	fakeTools(t)
	d, h := docDock(t, Options{MaxDepth: 3, MaxFloats: 1}, "a", "b")
	items := func() map[string]bool {
		h.Frame()
		h.Root().SetFocus(d.groups[d.m.group("a")].tabs)
		h.Press(window.KeyF10, window.ModShift)
		h.Frame()
		out := map[string]bool{}
		for _, e := range h.FindAll(a11y.RoleMenuItem, "") {
			out[e.Name()] = true
		}
		h.Press(window.KeyEscape, 0)
		h.Frame()
		return out
	}
	if got := items(); !got["Float"] || got["Move to End"] || !got["Move to Top"] {
		t.Errorf("menu at MaxDepth: %v", got)
	}
	d.Float("b")
	if got := items(); got["Float"] {
		t.Errorf("menu at MaxFloats: %v", got)
	}
}

// A group drag goes on with the panels that are left when one of them is
// removed meanwhile.
func TestDocumentsDragLosesPanel(t *testing.T) {
	fakeTools(t)
	d, _ := docDock(t, Options{}, "a", "b", "c")
	d.Show("a")
	if !d.Float("c") || d.ActiveDocument() != "c" {
		t.Errorf("active after Float: %q", d.ActiveDocument())
	}
	d.Show("a")
	if !d.Redock("c") || d.ActiveDocument() != "c" {
		t.Errorf("active after Redock: %q", d.ActiveDocument())
	}
	ids := []string{"b", "c"}
	d.RemovePanel("b")
	d.droppedOutside(ids, "c", 10, 10, true)
	if !d.Floating("c") {
		t.Error("the panel that is left did not float")
	}
}
