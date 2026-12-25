package dock

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/encoding/toml"
	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// mkHide is mk for a model that auto-hides.
func mkHide(t *testing.T, s string) *model {
	t.Helper()
	m := mk(t, s)
	m.autoHide = true
	return m
}

func TestAutoHideModel(t *testing.T) {
	// The strip each panel goes to: the side of the center it is on,
	// else the side the splits put it at.
	for _, tc := range []struct {
		layout, id string
		want       Side
	}{
		{"H([a] C [b])", "a", Start},
		{"H([a] C [b])", "b", End},
		{"V(H([a] C [b]) [c])", "c", Bottom},
		{"V([c] H([a] C))", "c", Start}, // above the center: there is no top strip
		{"H(C [a] [b])", "a", End},
		{"H([a] [b] C)", "b", Start},
		{"H([a] V(C [c]))", "c", Bottom},
		{"V(H([a] [b]) C)", "b", End},
		{"H(V([a] [b]) C)", "b", Start},
	} {
		m := mkHide(t, tc.layout)
		if !m.hide([]string{tc.id}) {
			t.Errorf("%s: hide %s failed", tc.layout, tc.id)
			continue
		}
		if got := m.group(tc.id).edge; got != tc.want {
			t.Errorf("%s: %s went to %v, want %v", tc.layout, tc.id, got, tc.want)
		}
		checkModel(t, m)
	}

	m := mkHide(t, "H([a b c] C [d])")
	m.group("a").sel = "b"
	if !m.hide([]string{"b"}) || m.hide([]string{"b"}) || m.hide([]string{"e"}) {
		t.Fatal("hide")
	}
	if got := str(m); got != "H([a ~b c*]@Start C [d])" {
		t.Errorf("after hiding the shown tab: %s", got)
	}
	// Closed and shown again, it is on the strip again.
	m.close("b")
	checkModel(t, m)
	m.show("b")
	if got := str(m); got != "H([a ~b c*]@Start C [d])" {
		t.Errorf("after close and show: %s", got)
	}
	// Also with the whole group gone.
	m.hide([]string{"d"})
	m.close("d")
	m.show("d")
	if got := str(m); got != "H([a ~b c*]@Start C [~d]@End)" {
		t.Errorf("after closing a hidden group: %s", got)
	}
	// Floated and docked again.
	m.float([]string{"b"}, "b", widget.SavedWindow{})
	checkModel(t, m)
	m.redock("b")
	if got := str(m); got != "H([a ~b c*]@Start C [~d]@End)" {
		t.Errorf("after float and redock: %s", got)
	}
	// A move pins, but one into a group on a strip joins it there.
	m.move("b", "", Bottom)
	if got := str(m); got != "V(H([a c*] C [~d]@End) [b])" {
		t.Errorf("after moving out: %s", got)
	}
	m.move("b", "d", Tab)
	if got := str(m); got != "H([a c*] C [~d ~b]@End)" {
		t.Errorf("after moving into a hidden group: %s", got)
	}
	// Pinned one at a time, each goes back where it was.
	if !m.pin([]string{"d"}) || m.pin([]string{"d"}) {
		t.Fatal("pin")
	}
	if got := str(m); got != "H([a c*] C [d ~b]@End)" {
		t.Errorf("after pin: %s", got)
	}
	m.pin([]string{"b"})
	if got := str(m); got != "H([a c*] C [d b*])" {
		t.Errorf("after the second pin: %s", got)
	}
	checkModel(t, m)

	// Without the option nothing hides; nor do floats or the center.
	off := mk(t, "H([a] C [b])")
	if off.hide([]string{"a"}) {
		t.Error("hid without autoHide")
	}
	m = mkHide(t, "H([a] C [b])")
	m.float([]string{"a"}, "a", widget.SavedWindow{})
	if m.hide([]string{"a"}) {
		t.Error("hid a floating panel")
	}
}

func TestAutoHideLayout(t *testing.T) {
	d, _, _ := autoDock(t, "H([a b] C [c d])", false)
	d.AutoHide("b")
	d.AutoHideGroup("d")
	l := d.Layout()
	want := Node{Panels: []string{"a", "b"}, Unpinned: []string{"b"}, Edge: Start, Selected: "a", Size: DefaultSize}
	if got := l.Root.Children[0]; !reflect.DeepEqual(got, want) {
		t.Errorf("first group %+v, want %+v", got, want)
	}
	b, err := toml.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	var back Layout
	if err := toml.Unmarshal(b, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(l, back) {
		t.Fatalf("round trip:\n%+v\n%+v\n%s", l, back, b)
	}
	// Restored into a new Dock, and pinned there, the panels are back.
	d2, _, _ := autoDock(t, "H([a b c d] C)", false)
	if err := d2.SetLayout(back); err != nil {
		t.Fatal(err)
	}
	if got := layStr(d2); got != "H([a ~b]@Start C [~c ~d]@End)" {
		t.Fatalf("restored: %s", got)
	}
	d2.Pin("b")
	d2.PinGroup("d")
	if got := layStr(d2); got != "H([a b*] C [c d*])" {
		t.Errorf("pinned: %s", got)
	}

	// A dock without the option pins them, where they were.
	plain, ph, _ := testDock(t, "H([a b c d] C)", false)
	if err := plain.SetLayout(back); err != nil {
		t.Fatal(err)
	}
	if got := layStr(plain); got != "H([a b] C [c d*])" && got != "H([a b] C [c d])" {
		t.Errorf("without AutoHide: %s", got)
	}
	ph.Frame()
	if ph.FindAll(a11y.RoleToolBar, "") != nil || plain.AutoHide("a") || plain.AutoHideGroup("a") || plain.AutoHidden("b") {
		t.Error("auto-hide without the option")
	}

	// An edge left to the dock is chosen; unknown IDs are dropped.
	if err := d2.SetLayout(Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{
		{Center: true}, {Panels: []string{"a", "b"}, Unpinned: []string{"zz", "a", "a"}},
	}}}); err != nil {
		t.Fatal(err)
	}
	n := d2.Layout().Root.Children[1]
	if n.Edge != End || !slices.Equal(n.Unpinned, []string{"a"}) {
		t.Errorf("edge %v, unpinned %v", n.Edge, n.Unpinned)
	}

	before := layStr(d2)
	for name, bad := range map[string]Layout{
		"a top edge":      {Root: Node{Panels: []string{"a"}, Unpinned: []string{"a"}, Edge: Top}},
		"an unknown edge": {Root: Node{Panels: []string{"a"}, Edge: 9}},
		"a hidden split":  {Root: Node{Unpinned: []string{"a"}, Children: []Node{{Panels: []string{"a"}}, {Center: true}}}},
		"a hidden float":  {Floating: []Float{{Group: Node{Panels: []string{"a"}, Unpinned: []string{"a"}}}}},
	} {
		if err := d2.SetLayout(bad); !errors.Is(err, ErrBadLayout) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if got := layStr(d2); got != before {
		t.Errorf("a refused layout changed the dock: %s", got)
	}

	// A panel the layout does not name is hidden as the default has it.
	d3 := New([]*Panel{{ID: "a"}, {ID: "b"}}, Layout{Root: Node{Panels: []string{"a", "b"}, Unpinned: []string{"b"}}},
		&Options{AutoHide: true})
	if !d3.AutoHidden("b") {
		t.Fatal("the default layout's unpinned panel is pinned")
	}
	if err := d3.SetLayout(Layout{Root: Node{Panels: []string{"a"}}}); err != nil {
		t.Fatal(err)
	}
	if !d3.AutoHidden("b") {
		t.Error("b was not auto-hidden as the default layout has it")
	}
	d3.Pin("b")
	d3.ResetLayout()
	if !d3.AutoHidden("b") {
		t.Error("ResetLayout")
	}
}

// autoDock is testDock with AutoHide, and a button in each panel's
// content beside a label.
func autoDock(t *testing.T, root string, rtl bool) (*Dock, *widgettest.Harness, map[string]*widget.TextField) {
	t.Helper()
	contents := map[string]*widget.TextField{}
	var ps []*Panel
	for _, id := range ids5 {
		f := widget.NewTextField("")
		f.SetLabel("field " + id)
		contents[id] = f
		ps = append(ps, &Panel{ID: id, Title: "Panel " + id, Content: widget.Column(f, widget.NewLabel("text "+id))})
	}
	center := widget.NewTextField("")
	center.SetLabel("editor")
	d := New(ps, Layout{Root: lay(t, root)}, &Options{Center: center, AutoHide: true})
	h := widgettest.New(t, d, &widgettest.Options{Width: 800, Height: 600})
	if rtl {
		h.Root().SetDirection(widget.DirRTL)
		h.Frame()
	}
	return d, h, contents
}

func tabOf(t *testing.T, d *Dock, id string) *stripTab {
	t.Helper()
	s := d.stripTab(id)
	if s == nil {
		t.Fatalf("no strip tab for %s", id)
	}
	return s
}

func clickOn(h *widgettest.Harness, w widget.Widget) {
	p := winCenter(w)
	h.Advance(time.Second) // not a double click
	h.Click(p.X, p.Y)
	h.Frame()
}

// out returns the ID of the panel that is out, "" for none.
func out(d *Dock) string {
	if d.fly == nil {
		return ""
	}
	return d.fly.id
}

func TestAutoHideFlyout(t *testing.T) {
	d, h, fields := autoDock(t, "H([a] C [b c])", false)
	r := h.Root()
	d.AutoHide("a")
	d.AutoHideGroup("b")
	h.Frame()
	center := d.opt.Center.WidgetBase()
	before := center.WindowRect()
	th := d.stripSize()
	if before.X != th || before.W != 800-2*th {
		t.Errorf("center %v with strips %v thick", before, th)
	}
	if out(d) != "" || fields["a"].Root() != nil {
		t.Fatal("hidden content shows with nothing out")
	}

	clickOn(h, tabOf(t, d, "a"))
	if out(d) != "a" || r.Focus() != fields["a"] {
		t.Fatalf("after a click on the tab: %q out, focus %T", out(d), r.Focus())
	}
	if got := center.WindowRect(); got != before {
		t.Errorf("the flyout resized the layout: %v, was %v", got, before)
	}
	if got := d.fly.WindowRect(); got.X != th || got.W != DefaultSize || got.H != 600 {
		t.Errorf("flyout at %v", got)
	}
	// Typing goes to the panel; a press on its bare label keeps it out.
	h.Type("hi")
	if fields["a"].Text() != "hi" {
		t.Errorf("typed %q", fields["a"].Text())
	}
	h.Advance(time.Second)
	h.Click(th+20, 400)
	h.Frame()
	if out(d) != "a" {
		t.Fatal("a click on the flyout itself closed it")
	}
	// The same tab puts it away again.
	clickOn(h, tabOf(t, d, "a"))
	if out(d) != "" {
		t.Error("the tab did not put its panel away")
	}
	if fields["a"].Root() != nil {
		t.Error("content still in the tree")
	}
	// Another tab changes the panel; the end strip's is at the right.
	clickOn(h, tabOf(t, d, "a"))
	clickOn(h, tabOf(t, d, "c"))
	if out(d) != "c" || d.fly.WindowRect().X+d.fly.WindowRect().W != 800-th {
		t.Fatalf("%q out at %v", out(d), d.flyRect(d.contentRect()))
	}
	// A click elsewhere closes it, and does what it did: the editor
	// gets the focus.
	h.Advance(time.Second)
	h.Click(100, 100)
	h.Frame()
	if out(d) != "" || r.Focus() != d.opt.Center {
		t.Errorf("after a click in the editor: %q out, focus %T", out(d), r.Focus())
	}
	// The focus moved by the app closes it too.
	d.Show("a")
	h.Frame()
	if out(d) != "a" {
		t.Fatal("Show did not slide the panel out")
	}
	r.SetFocus(d.opt.Center)
	h.Frame()
	if out(d) != "" {
		t.Error("focus leaving did not close it")
	}
	// Even before it was ever drawn.
	d.Show("a")
	r.SetFocus(d.opt.Center)
	h.Frame()
	if out(d) != "" {
		t.Error("focus leaving at once did not close it")
	}
	// Escape closes it and leaves the focus on its tab.
	d.Show("b")
	h.Frame()
	h.Press(window.KeyEscape, 0)
	if out(d) != "" || r.Focus() != tabOf(t, d, "b") {
		t.Errorf("after Escape: %q out, focus %T", out(d), r.Focus())
	}
	// Enter and Space on the tab open it; Tab past its last widget
	// leaves and closes it.
	for _, k := range []window.Key{window.KeyEnter, window.KeySpace} {
		r.SetFocus(tabOf(t, d, "b"))
		h.Press(k, 0)
		h.Frame()
		if out(d) != "b" || r.Focus() != fields["b"] {
			t.Fatalf("key %v: %q out, focus %T", k, out(d), r.Focus())
		}
		for range 10 {
			if out(d) != "" {
				h.Press(window.KeyTab, 0)
				h.Frame()
			}
		}
		if out(d) != "" {
			t.Errorf("Tab never left the flyout")
		}
	}
}

func TestAutoHideEscapeUsedByContent(t *testing.T) {
	used := false
	eater := &keyEater{used: &used}
	eater.SetFocusable(true)
	d := New([]*Panel{{ID: "a", Title: "A", Content: eater}}, Layout{Root: Node{Panels: []string{"a"}}}, &Options{AutoHide: true})
	h := widgettest.New(t, d, &widgettest.Options{Width: 400, Height: 300})
	d.AutoHide("a")
	d.Show("a")
	h.Frame()
	h.Press(window.KeyEscape, 0)
	if !used || out(d) != "a" {
		t.Errorf("content used Escape: %v, out %q", used, out(d))
	}
}

// keyEater takes every key, as a terminal does.
type keyEater struct {
	widget.Base
	used *bool
}

func (k *keyEater) Measure(c widget.Constraints) widget.Size {
	return c.Clamp(widget.Size{W: 50, H: 50})
}
func (k *keyEater) Paint(*widget.Painter) {}
func (k *keyEater) Event(e widget.Event) bool {
	_, ok := e.(*widget.KeyEvent)
	*k.used = *k.used || ok
	return ok
}

func TestAutoHideMenus(t *testing.T) {
	d, h, fields := autoDock(t, "H([a b] C [c])", false)
	r := h.Root()
	changes := 0
	d.OnChange = func() { changes++ }
	pick := func(label string) {
		t.Helper()
		h.Frame()
		h.Find(a11y.RoleMenuItem, label).Click()
		h.Frame()
	}
	groupMenu := func(id string) {
		t.Helper()
		h.Frame()
		r.SetFocus(d.groups[d.m.group(id)].tabs)
		h.Press(window.KeyF10, window.ModShift)
		h.Frame()
	}
	// From the keyboard: Auto-hide the shown tab, then the group.
	groupMenu("a")
	pick("Auto-hide")
	if got := layStr(d); got != "H([~a b]@Start C [c])" || changes != 1 || r.Focus() != tabOf(t, d, "a") {
		t.Fatalf("Auto-hide: %s, %d changes, focus %T", got, changes, r.Focus())
	}
	groupMenu("c")
	if h.FindAll(a11y.RoleMenuItem, "Auto-hide group") != nil {
		t.Error("Auto-hide group for a group of one")
	}
	h.Press(window.KeyEscape, 0)
	d.Pin("a")
	groupMenu("a")
	pick("Auto-hide group")
	if got := layStr(d); got != "H([~a ~b]@Start C [c])" || changes != 2 {
		t.Fatalf("Auto-hide group: %s", got)
	}
	// The menu key on a strip tab.
	h.Frame()
	r.SetFocus(tabOf(t, d, "a"))
	h.Press(window.KeyMenu, 0)
	pick("Pin")
	if got := layStr(d); got != "H([a ~b]@Start C [c])" || r.Focus() != d.groups[d.m.group("a")].tabs {
		t.Fatalf("Pin: %s, focus %T", got, r.Focus())
	}
	d.AutoHide("a")
	h.Frame()
	r.SetFocus(tabOf(t, d, "b"))
	h.Press(window.KeyF10, window.ModShift)
	pick("Pin group")
	if got := layStr(d); got != "H([a b*] C [c])" {
		t.Fatalf("Pin group: %s", got)
	}

	// The flyout's own menu button does not close it, nor does its
	// context menu; Pin there keeps the focus on the group.
	d.AutoHide("a")
	d.Show("a")
	h.Frame()
	clickOn(h, d.fly.menu)
	if out(d) != "a" {
		t.Fatal("opening the flyout's menu closed it")
	}
	h.Press(window.KeyEscape, 0)
	h.Frame()
	if out(d) != "a" {
		t.Fatal("closing the flyout's menu closed it")
	}
	// (The text field has a context menu of its own.)
	r.SetFocus(d.fly.pin)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	if h.FindAll(a11y.RoleMenuItem, "Pin") == nil {
		t.Error("no context menu with Shift+F10 in the flyout")
	}
	h.Press(window.KeyEscape, 0)
	// The pin button, with the focus in the content: it stays there.
	r.SetFocus(fields["a"])
	h.Find(a11y.RoleButton, "Pin").Do(a11y.Click)
	h.Frame()
	if out(d) != "" || layStr(d) != "H([a b] C [c])" || r.Focus() != fields["a"] {
		t.Errorf("Pin button: %q out, %s, focus %T", out(d), layStr(d), r.Focus())
	}
	// Clicked, the focus goes to the group's tabs.
	d.AutoHide("a")
	d.Show("a")
	h.Frame()
	clickOn(h, d.fly.pin)
	if out(d) != "" || r.Focus() != d.groups[d.m.group("a")].tabs {
		t.Errorf("Pin click: %q out, focus %T", out(d), r.Focus())
	}
	// Close: OnClose may refuse; the focus goes to the strip.
	d.AutoHideGroup("a")
	d.Show("a")
	h.Frame()
	keep := true
	d.Panel("a").OnClose = func() bool { return !keep }
	clickOn(h, d.fly.close)
	if !d.Shown("a") {
		t.Fatal("OnClose did not keep it")
	}
	keep = false
	d.Show("a")
	h.Frame()
	clickOn(h, d.fly.close)
	if d.Shown("a") || out(d) != "" || r.Focus() != tabOf(t, d, "b") {
		t.Errorf("close: shown %v, out %q, focus %T", d.Shown("a"), out(d), r.Focus())
	}
	// Show brings a closed one back to the strip, out.
	d.Show("a")
	h.Frame()
	if !d.AutoHidden("a") || out(d) != "a" {
		t.Errorf("Show of a closed hidden panel: %s", layStr(d))
	}
	// Move pins it, with the flyout gone.
	d.Move("a", "c", Tab)
	h.Frame()
	if out(d) != "" || d.AutoHidden("a") {
		t.Errorf("after Move: %s, %q out", layStr(d), out(d))
	}
}

func TestAutoHideF6AndArrows(t *testing.T) {
	d, h, fields := autoDock(t, "V(H([a b] C [c] [e]) [d])", false)
	r := h.Root()
	d.AutoHideGroup("a")
	d.AutoHide("e")
	d.AutoHide("d")
	h.Frame()
	name := func() string {
		switch f := r.Focus().(type) {
		case *stripTab:
			return "tab " + f.id
		case *widget.TabBar:
			return "group " + d.focusedGroup(d.Root()).n.sel
		}
		if r.Focus() == d.opt.Center {
			return "center"
		}
		return "?"
	}
	r.SetFocus(d.opt.Center)
	var got []string
	for range 5 {
		h.Press(window.KeyF6, 0)
		got = append(got, name())
	}
	want := []string{"group c", "tab e", "tab d", "tab a", "center"}
	if !slices.Equal(got, want) {
		t.Errorf("F6 stops %q, want %q", got, want)
	}
	// From the flyout F6 goes on from its strip, and closes it.
	d.Show("e")
	h.Frame()
	if r.Focus() != fields["e"] {
		t.Fatal("focus not in the flyout")
	}
	h.Press(window.KeyF6, 0)
	h.Frame()
	if name() != "tab d" || out(d) != "" {
		t.Errorf("F6 from the flyout: %s, %q out", name(), out(d))
	}
	// Arrows along a strip.
	r.SetFocus(tabOf(t, d, "a"))
	for _, step := range []struct {
		k    window.Key
		want string
	}{{window.KeyDown, "tab b"}, {window.KeyDown, "tab b"}, {window.KeyUp, "tab a"}, {window.KeyEnd, "tab b"}, {window.KeyHome, "tab a"}} {
		h.Press(step.k, 0)
		if name() != step.want {
			t.Errorf("%v: %s, want %s", step.k, name(), step.want)
		}
	}
}

func TestAutoHideRTL(t *testing.T) {
	d, h, _ := autoDock(t, "V(H([a] C [b]) [c d])", true)
	d.AutoHide("a")
	d.AutoHide("b")
	d.AutoHideGroup("c")
	h.Frame()
	// Start is at the right.
	a, b := tabOf(t, d, "a").WindowRect(), tabOf(t, d, "b").WindowRect()
	if a.X < 700 || b.X > 100 {
		t.Errorf("start tab at %v, end tab at %v", a, b)
	}
	c, dd := tabOf(t, d, "c").WindowRect(), tabOf(t, d, "d").WindowRect()
	if c.X <= dd.X {
		t.Errorf("bottom tabs run left to right: %v %v", c, dd)
	}
	d.Show("a")
	h.Frame()
	if got := d.fly.WindowRect(); got.X+got.W != 800-d.stripSize() {
		t.Errorf("start flyout at %v", got)
	}
	h.Press(window.KeyEscape, 0)
	r := h.Root()
	r.SetFocus(tabOf(t, d, "c"))
	h.Press(window.KeyLeft, 0)
	if r.Focus() != tabOf(t, d, "d") {
		t.Error("Left is not the next tab")
	}
}

func TestAutoHideAccess(t *testing.T) {
	d, h, _ := autoDock(t, "V(H([a] C [b]) [c])", false)
	for _, id := range []string{"a", "b", "c"} {
		d.AutoHide(id)
	}
	h.Frame()
	for _, n := range []string{"Auto-hidden panels on the left", "Auto-hidden panels on the right", "Auto-hidden panels at the bottom"} {
		h.Find(a11y.RoleToolBar, n)
	}
	btn := h.Find(a11y.RoleButton, "Panel a")
	if !btn.Has(a11y.Expandable) || btn.Has(a11y.Expanded) || !btn.Has(a11y.Focusable) {
		t.Errorf("tab states %v", btn.Node().States)
	}
	btn.Do(a11y.Click)
	h.Frame()
	if out(d) != "a" || !btn.Has(a11y.Expanded) {
		t.Fatalf("access click: %q out", out(d))
	}
	if g := h.Find(a11y.RoleGroup, "Panel a"); g.Node().Description != "Auto-hidden panel" {
		t.Errorf("flyout node %+v", g.Node())
	}
	btn.Do(a11y.Click)
	h.Frame()
	if out(d) != "" {
		t.Error("access click did not put it away")
	}
}

func TestAutoHideMotion(t *testing.T) {
	d, h, _ := autoDock(t, "H([a] C [b])", false)
	r := h.Root()
	d.AutoHide("a")
	h.Frame()
	width := func() float64 { return d.fly.WindowRect().W }
	d.Show("a")
	h.Frame()
	if width() != DefaultSize {
		t.Errorf("without Transitions: %v wide at once", width())
	}
	d.conceal(true)
	r.Transitions = true
	d.Show("a")
	h.Advance(slideTime / 3)
	if w := width(); w <= 0 || w >= DefaultSize {
		t.Errorf("sliding: %v wide", w)
	}
	// The content slides with it, at its full width all the way.
	body, fly := d.fly.body.WidgetBase().WindowRect(), d.fly.WindowRect()
	if body.W != DefaultSize-1 || body.X+body.W != fly.X+fly.W-1 {
		t.Errorf("sliding content %v in %v", body, fly)
	}
	h.Advance(slideTime)
	if width() != DefaultSize {
		t.Errorf("slid out: %v wide", width())
	}
	d.conceal(true)
	r.ReduceMotion = true
	d.Show("a")
	h.Frame()
	if width() != DefaultSize {
		t.Errorf("with reduced motion: %v wide at once", width())
	}
}

func TestAutoHideSizes(t *testing.T) {
	// The flyout is as wide as its column, a member of a split across
	// the strip too; the bottom one as high as its row.
	d, h, _ := autoDock(t, "V(H(V([a] [b]):300 C) [c]:150)", false)
	d.AutoHide("b")
	d.AutoHide("c")
	h.Frame()
	d.Show("b")
	h.Frame()
	if got := d.fly.WindowRect().W; got != 300 {
		t.Errorf("column member %v wide, want 300", got)
	}
	d.Show("c")
	h.Frame()
	if got := d.fly.WindowRect().H; got != 150 {
		t.Errorf("bottom panel %v high, want 150", got)
	}
	// Pinning puts back the sizes.
	d.Pin("b")
	d.Pin("c")
	h.Frame()
	if got := layStr(d); got != "V(H(V([a] [b]):300 C) [c]:150)" {
		t.Errorf("after pins: %s", got)
	}
	// With the only Fill area of a split hidden, the others still take
	// the room, and their own sizes are kept.
	d2 := New([]*Panel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{
		{Panels: []string{"a"}, Size: 100}, {Panels: []string{"b"}, Fill: true}, {Panels: []string{"c"}, Size: 120},
	}}}, &Options{AutoHide: true})
	h2 := widgettest.New(t, d2, &widgettest.Options{Width: 800, Height: 300})
	d2.AutoHide("b")
	h2.Frame()
	ga, gc := d2.groups[d2.m.group("a")], d2.groups[d2.m.group("c")]
	if sum := ga.Size().W + gc.Size().W; sum < 700 {
		t.Errorf("the room is not used: %v", sum)
	}
	l := d2.Layout()
	if a, c := l.Root.Children[0], l.Root.Children[2]; a.Size != 100 || c.Size != 120 || c.Fill {
		t.Errorf("sizes changed: %+v %+v", a, c)
	}
	// With one of two Fill areas hidden, moving a divider leaves the
	// hidden one its part: pinned again, the two are as wide as each
	// other.
	d3 := New([]*Panel{{ID: "a"}, {ID: "b"}, {ID: "c"}}, Layout{Root: Node{Axis: widget.Horizontal, Children: []Node{
		{Panels: []string{"a"}, Fill: true}, {Panels: []string{"b"}, Fill: true}, {Panels: []string{"c"}, Size: 200},
	}}}, &Options{AutoHide: true})
	h3 := widgettest.New(t, d3, &widgettest.Options{Width: 900, Height: 300})
	d3.AutoHide("a")
	h3.Frame()
	gc3 := d3.groups[d3.m.group("c")]
	before := gc3.Size().W
	x := gc3.WindowRect().X - 3 // the divider beside c
	h3.Drag(x, 150, x-100, 150, 4)
	h3.Frame()
	if after := d3.groups[d3.m.group("c")].Size().W; after == before {
		t.Fatalf("the divider did not move: %v", after)
	}
	d3.Pin("a")
	h3.Frame()
	a, b := d3.groups[d3.m.group("a")].Size().W, d3.groups[d3.m.group("b")].Size().W
	if a < b-1 || a > b+1 {
		t.Errorf("after pinning, the Fill areas are %v and %v wide", a, b)
	}
}

func TestAutoHideDrops(t *testing.T) {
	d, h, _ := autoDock(t, "H([a b c] C [d] [e])", false)
	d.AutoHide("e")
	d.AutoHide("b")
	h.Frame()
	th := d.stripSize()
	// The strips take no drops; the dock's edges are inside them.
	if _, ok := d.zoneAt(gfx.Point{X: th / 2, Y: 300}, []string{"d"}); ok {
		t.Error("a drop on a strip")
	}
	if z, ok := d.zoneAt(gfx.Point{X: th + 4, Y: 300}, []string{"d"}); !ok || z.t.group != nil || z.t.side != Start || z.rect.X != th {
		t.Errorf("the left edge: %+v %v", z, ok)
	}
	// A panel that is out covers what is under it.
	d.Show("b")
	h.Frame()
	if _, ok := d.zoneAt(gfx.Point{X: th + 100, Y: 300}, []string{"d"}); ok {
		t.Error("a drop under the flyout")
	}
	d.conceal(false)
	h.Frame()
	// A drop between the tabs lands there, the hidden b staying put.
	g := d.groups[d.m.group("a")]
	wr, tr := g.tabs.WindowRect(), g.tabs.TabRect(1)
	tabDrag(t, d, h, "d", gfx.Point{X: wr.X + tr.X + 3, Y: wr.Y + tr.H/2})
	if got := layStr(d); got != "H([a ~b d* c]@Start C [~e]@End)" {
		t.Errorf("drop on the tab strip: %s", got)
	}
	// So does a reorder by Ctrl+Shift+Page Down.
	h.Frame()
	g = d.groups[d.m.group("a")]
	h.Root().SetFocus(g.tabs)
	h.Press(window.KeyPageDown, window.ModCtrl|window.ModShift)
	if got := layStr(d); got != "H([a ~b c d*]@Start C [~e]@End)" {
		t.Errorf("reorder: %s", got)
	}
	// The grip drags the pinned panels only.
	h.Frame()
	g = d.groups[d.m.group("a")]
	p := winCenter(g.grip)
	to := gfx.Point{X: 400, Y: 595}
	h.Advance(time.Second)
	h.Drag(p.X, p.Y, to.X, to.Y, 8)
	h.Frame()
	if got := layStr(d); got != "V(H([~b]@Start C [~e]@End) [a c d*])" {
		t.Errorf("grip drag: %s", got)
	}
}

func TestAutoHideFloat(t *testing.T) {
	hs, opts := fakeTools(t)
	d, h, _ := autoDock(t, "H([a] [b]:300 C [d])", false)
	d.AutoHide("b")
	d.Show("b")
	h.Frame()
	clickOn(h, d.fly.menu)
	h.Find(a11y.RoleMenuItem, "Float").Click()
	h.Frame()
	if !d.Floating("b") || d.AutoHidden("b") || out(d) != "" || d.stripTab("b") != nil {
		t.Fatalf("Float: %s, %q out", layStr(d), out(d))
	}
	fv := floatOf(t, d, "b")
	if o := opts[fv.box]; o.Width != 300 {
		t.Errorf("the window is %d wide, want the flyout's 300", o.Width)
	}
	fh := hs[fv.box]
	fh.Frame()
	fh.Root().SetFocus(d.groups[d.m.group("b")].tabs)
	fh.Press(window.KeyF10, window.ModShift)
	fh.Frame()
	if fh.FindAll(a11y.RoleMenuItem, "Auto-hide") != nil {
		t.Error("Auto-hide offered in a floating window")
	}
	fh.Press(window.KeyEscape, 0)
	d.Redock("b")
	h.Frame()
	if got := layStr(d); got != "H([a] [~b]@Start:300 C [d])" {
		t.Errorf("redock: %s", got)
	}
}

func TestAutoHideStripsFit(t *testing.T) {
	long := strings.Repeat("A very long panel title ", 8)
	var ps []*Panel
	var ids []string
	for _, id := range []string{"a", "b", "c", "d", "e", "f"} {
		ps = append(ps, &Panel{ID: id, Title: long})
		ids = append(ids, id)
	}
	d := New(ps, Layout{Root: Node{Panels: ids, Unpinned: ids}}, &Options{AutoHide: true})
	h := widgettest.New(t, d, &widgettest.Options{Width: 500, Height: 400})
	end := 0.0
	for _, id := range ids {
		r := tabOf(t, d, id).WindowRect()
		if r.Y < end || r.Y+r.H > 400 || r.H < 20 {
			t.Errorf("tab %s at %v", id, r)
		}
		end = r.Y + r.H
	}
	if tabOf(t, d, "a").Tooltip != long {
		t.Error("a cut title has no tooltip")
	}
	d.SetTitle("a", "A")
	h.Frame()
	if tab := tabOf(t, d, "a"); tab.Tooltip != "" || tab.Size().H > 60 {
		t.Errorf("after SetTitle: %v %q", tab.Size(), tab.Tooltip)
	}
	// Every panel hidden and no center: the strip is all there is.
	if d.tree != nil {
		t.Error("a tree with nothing pinned")
	}
}

func TestAutoHideSettlesAndCloses(t *testing.T) {
	d, h, fields := autoDock(t, "H([a b] C [c]:300)", false)
	r := h.Root()
	d.AutoHideGroup("a")
	d.AutoHide("c")
	d.Show("a")
	if !h.Settle(20) {
		t.Fatal("a panel that is out keeps the window drawing")
	}
	// A new layout puts the panel away, and so does a move to another
	// strip.
	if err := d.SetLayout(d.Layout()); err != nil || out(d) != "" {
		t.Errorf("SetLayout: %v, %q out", err, out(d))
	}
	d.Show("a")
	d.ResetLayout()
	if out(d) != "" || d.AutoHidden("a") {
		t.Errorf("ResetLayout: %q out", out(d))
	}
	d.AutoHideGroup("a")
	d.AutoHide("c")
	d.Show("a")
	d.Move("a", "c", Tab)
	h.Frame()
	if out(d) != "" || !d.AutoHidden("a") {
		t.Errorf("after a move to the other strip: %q out, %s", out(d), layStr(d))
	}
	// Pin from code leaves the focus on the group, from the strip tab
	// or from a button of the header.
	for _, from := range []func() widget.Widget{
		func() widget.Widget { return tabOf(t, d, "b") },
		func() widget.Widget { d.Show("b"); return d.fly.pin },
	} {
		h.Frame()
		r.SetFocus(from())
		d.Pin("b")
		h.Frame()
		if r.Focus() != d.groups[d.m.group("b")].tabs {
			t.Errorf("focus after Pin: %T", r.Focus())
		}
		d.AutoHide("b")
	}
	// A panel that cannot close has no close button or item.
	d.Panel("c").NoClose = true
	d.Show("c")
	h.Frame()
	if d.fly.close != nil {
		t.Error("a close button on a NoClose panel")
	}
	clickOn(h, d.fly.menu)
	if h.FindAll(a11y.RoleMenuItem, "Close") != nil {
		t.Error("Close offered for a NoClose panel")
	}
	h.Press(window.KeyEscape, 0)
	d.conceal(false)
	// Closed from its strip tab's menu, the focus stays on the strip,
	// and goes on to the first area once the strip is gone.
	closeFromStrip := func(id string) {
		t.Helper()
		h.Frame()
		r.SetFocus(tabOf(t, d, id))
		h.Press(window.KeyMenu, 0)
		h.Frame()
		h.Find(a11y.RoleMenuItem, "Close").Click()
		h.Frame()
		if d.Shown(id) {
			t.Fatalf("%s not closed", id)
		}
	}
	closeFromStrip("a")
	if r.Focus() != tabOf(t, d, "c") {
		t.Errorf("after Close from the strip: focus %T", r.Focus())
	}
	closeFromStrip("b")
	if r.Focus() != d.opt.Center {
		t.Errorf("after Close of a strip's last tab: focus %T", r.Focus())
	}
	// A dock taken out of the window keeps no panel out.
	d.Show("c")
	h.Frame()
	if fields["c"].Root() == nil {
		t.Fatal("c is not out")
	}
	r.SetContent(widget.NewLabel("gone"))
	h.Frame()
	r.SetContent(d)
	h.Frame()
	if out(d) != "" || fields["c"].Root() != nil {
		t.Errorf("back in the window with %q out", out(d))
	}
}

func TestAutoHideFloatRefused(t *testing.T) {
	// The harness's host opens no tool windows: a panel that could not
	// float stays on its strip, alone in its group or not.
	d, h, _ := autoDock(t, "H([a b] C [c])", false)
	d.AutoHide("b")
	d.AutoHide("c")
	h.Frame()
	for _, id := range []string{"b", "c"} {
		if d.Float(id) {
			t.Fatalf("%s floated", id)
		}
	}
	if got := layStr(d); got != "H([a ~b]@Start C [~c]@End)" {
		t.Errorf("after the refused floats: %s", got)
	}
}

// With its only shown panel dragged, a group with others on a strip is
// not split beside itself.
func TestAutoHideDropOnOwnGroup(t *testing.T) {
	d, h, _ := autoDock(t, "H([a b] C)", false)
	d.AutoHide("b")
	h.Frame()
	r := d.groups[d.m.group("a")].WindowRect()
	if z, ok := d.zoneAt(gfx.Point{X: r.X + r.W/2, Y: r.Y + r.H - 20}, []string{"a"}); ok {
		t.Errorf("a panel dropped beside itself: %+v", z)
	}
}

func TestAutoHideRightClickAndFocus(t *testing.T) {
	d, h, fields := autoDock(t, "H([a b] C [c])", false)
	r := h.Root()
	// Unpinned from code with the focus in the panel, the focus goes to
	// its strip tab.
	r.SetFocus(fields["c"])
	d.AutoHide("c")
	if r.Focus() != tabOf(t, d, "c") {
		t.Errorf("focus after AutoHide: %T", r.Focus())
	}
	r.SetFocus(fields["a"])
	d.AutoHideGroup("b")
	if r.Focus() != tabOf(t, d, "a") {
		t.Errorf("focus after AutoHideGroup: %T", r.Focus())
	}
	// A right click on the header of the panel that is out, or on its
	// tab, opens its menu.
	d.Show("a")
	h.Frame()
	f := d.fly.WindowRect()
	h.Advance(time.Second)
	h.RightClick(f.X+20, f.Y+10)
	h.Frame()
	if h.FindAll(a11y.RoleMenuItem, "Pin") == nil || out(d) != "a" {
		t.Errorf("no menu on the header, %q out", out(d))
	}
	h.Press(window.KeyEscape, 0)
	p := winCenter(tabOf(t, d, "c"))
	h.Advance(time.Second)
	h.RightClick(p.X, p.Y)
	h.Frame()
	if h.FindAll(a11y.RoleMenuItem, "Pin") == nil || out(d) != "" {
		t.Errorf("no menu on the tab, %q out", out(d))
	}
}

// Without Options.AutoHide a dock is as it was: no item in its menus
// and no strips.
func TestAutoHideOptIn(t *testing.T) {
	d, h, _ := testDock(t, "H([a b] C [c])", false)
	h.Root().SetFocus(d.groups[d.m.group("a")].tabs)
	h.Press(window.KeyF10, window.ModShift)
	h.Frame()
	if h.FindAll(a11y.RoleMenuItem, "Move to Top") == nil {
		t.Fatal("no group menu")
	}
	if h.FindAll(a11y.RoleMenuItem, "Auto-hide") != nil || h.FindAll(a11y.RoleMenuItem, "Auto-hide group") != nil {
		t.Error("auto-hide items without the option")
	}
	if len(d.Children()) != 2 || d.contentRect() != d.Bounds() {
		t.Errorf("%d children", len(d.Children()))
	}
}
