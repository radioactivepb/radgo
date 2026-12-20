package widget

import (
	"testing"

	"git.radon.win/radon/radlib-go/v2/intl/locale"
	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

// checkRects compares each widget's rect with its golden value.
func checkRects(t *testing.T, name string, want map[Widget]gfx.Rect, names map[Widget]string) {
	t.Helper()
	for w, rect := range want {
		if got := w.WidgetBase().Rect(); got != rect {
			t.Errorf("%s: %s rect = %+v, want %+v", name, names[w], got, rect)
		}
	}
}

func box(w, h float64) *Spacer { return WithSize(&Spacer{}, w, h) }

func TestDirectionResolve(t *testing.T) {
	inner := box(10, 10)
	pinned := Row(inner)
	outer := Column(pinned)
	if d := outer.Direction(); d != DirLTR {
		t.Fatalf("detached Direction = %v, want ltr", d)
	}
	r, _ := newTestRoot(t, 100, 100, outer)
	if r.Direction() != DirLTR || inner.Direction() != DirLTR {
		t.Fatalf("default: root %v, inner %v; want ltr", r.Direction(), inner.Direction())
	}
	r.SetDirection(DirRTL)
	if inner.Direction() != DirRTL {
		t.Errorf("inherited from root: %v, want rtl", inner.Direction())
	}
	pinned.SetDirection(DirLTR)
	if inner.Direction() != DirLTR || outer.Direction() != DirRTL {
		t.Errorf("pinned: inner %v outer %v, want ltr rtl", inner.Direction(), outer.Direction())
	}
	pinned.SetDirection(DirInherit)
	if inner.Direction() != DirRTL {
		t.Errorf("unpinned: inner %v, want rtl", inner.Direction())
	}
	r.SetDirection(DirInherit)
	if r.Direction() != DirLTR || inner.Direction() != DirLTR {
		t.Errorf("root DirInherit: %v %v, want ltr", r.Direction(), inner.Direction())
	}

	// A layer inherits its opener's direction, as it does its theme.
	pinned.SetDirection(DirRTL)
	pop := box(20, 20)
	r.Push(&Layer{Widget: pop, Owner: inner})
	if pop.Direction() != DirRTL {
		t.Errorf("layer opened by an rtl widget: %v, want rtl", pop.Direction())
	}
}

func TestLocaleDirection(t *testing.T) {
	for tag, want := range map[string]Direction{
		"en-US": DirLTR, "fr": DirLTR, "ja": DirLTR,
		"ar": DirRTL, "ar-EG": DirRTL, "he": DirRTL, "fa": DirRTL, "ur": DirRTL,
	} {
		lt, err := locale.Parse(tag)
		if err != nil {
			t.Fatal(err)
		}
		if got := LocaleDirection(lt); got != want {
			t.Errorf("LocaleDirection(%s) = %v, want %v", tag, got, want)
		}
	}
	// SetLocale alone does not mirror: the app opts in.
	r, _ := newTestRoot(t, 10, 10, box(1, 1))
	ar, _ := locale.Parse("ar")
	r.SetLocale(ar)
	if r.Direction() != DirLTR {
		t.Errorf("SetLocale(ar) changed the direction to %v", r.Direction())
	}
}

// TestRowRTLGolden checks a row's rectangles in both directions: order,
// grow, gap, asymmetric padding and margins, and Justify.
func TestRowRTLGolden(t *testing.T) {
	a, b, c := box(50, 20), Grow(box(0, 20), 1), box(30, 40)
	c.Margin = Insets{Left: 3}
	row := Row(a, b, c).WithGap(10).WithPadding(Insets{Top: 5, Right: 5, Bottom: 5, Left: 15})
	names := map[Widget]string{a: "a", b: "b", c: "c"}
	r, _ := newTestRoot(t, 300, 100, row)
	// Inner box x 15..295: a 50 + gap + b + gap + 3 + c 30.
	checkRects(t, "ltr", map[Widget]gfx.Rect{
		a: {X: 15, Y: 5, W: 50, H: 90},
		b: {X: 75, Y: 5, W: 177, H: 90},
		c: {X: 265, Y: 5, W: 30, H: 90},
	}, names)
	r.SetDirection(DirRTL)
	r.Layout()
	checkRects(t, "rtl", map[Widget]gfx.Rect{
		a: {X: 235, Y: 5, W: 50, H: 90},
		b: {X: 48, Y: 5, W: 177, H: 90},
		c: {X: 5, Y: 5, W: 30, H: 90},
	}, names)

	b.Grow = 0
	b.Relayout()
	row.WithJustify(JustifyStart).WithAlign(AlignStart)
	r.Layout()
	// No grow: a 50, b 0, c 3+30, gaps 20 = 103 from the start (right).
	checkRects(t, "rtl justify start", map[Widget]gfx.Rect{
		a: {X: 235, Y: 5, W: 50, H: 20},
		b: {X: 225, Y: 5, W: 0, H: 20},
		c: {X: 182, Y: 5, W: 30, H: 40},
	}, names)
	row.WithJustify(JustifyEnd)
	r.Layout()
	checkRects(t, "rtl justify end", map[Widget]gfx.Rect{
		// The mirrored inner box is x 5..285 (Padding.Left on the right).
		a: {X: 58, Y: 5, W: 50, H: 20},
		c: {X: 5, Y: 5, W: 30, H: 40},
	}, names)
}

// TestColumnRTLAlign checks that a column's cross-axis start and end
// swap sides in a right-to-left subtree, and stretch does not move.
func TestColumnRTLAlign(t *testing.T) {
	s, m, e, st := box(40, 10), box(40, 10), box(40, 10), box(40, 10)
	s.AlignSelf, m.AlignSelf, e.AlignSelf, st.AlignSelf = AlignStart, AlignCenter, AlignEnd, AlignStretch
	col := Column(s, m, e, st).WithGap(0)
	names := map[Widget]string{s: "start", m: "center", e: "end", st: "stretch"}
	r, _ := newTestRoot(t, 200, 100, col)
	checkRects(t, "ltr", map[Widget]gfx.Rect{
		s: {X: 0, Y: 0, W: 40, H: 10}, m: {X: 80, Y: 10, W: 40, H: 10},
		e: {X: 160, Y: 20, W: 40, H: 10}, st: {X: 0, Y: 30, W: 200, H: 10},
	}, names)
	r.SetDirection(DirRTL)
	r.Layout()
	checkRects(t, "rtl", map[Widget]gfx.Rect{
		s: {X: 160, Y: 0, W: 40, H: 10}, m: {X: 80, Y: 10, W: 40, H: 10},
		e: {X: 0, Y: 20, W: 40, H: 10}, st: {X: 0, Y: 30, W: 200, H: 10},
	}, names)
}

// TestGridRTLGolden is the form shape with fixed-size cells: labels in
// column 0, fields in the growing column 1.
func TestGridRTLGolden(t *testing.T) {
	l1, f1, l2, f2 := box(40, 10), box(30, 10), box(60, 10), box(20, 10)
	g := NewGrid(2, l1, f1, l2, f2)
	g.ColGap, g.RowGap, g.ColGrow = 10, 4, []float64{0, 1}
	names := map[Widget]string{l1: "l1", f1: "f1", l2: "l2", f2: "f2"}
	r, _ := newTestRoot(t, 200, 100, g)
	checkRects(t, "ltr", map[Widget]gfx.Rect{
		l1: {X: 0, Y: 0, W: 60, H: 10}, f1: {X: 70, Y: 0, W: 130, H: 10},
		l2: {X: 0, Y: 14, W: 60, H: 10}, f2: {X: 70, Y: 14, W: 130, H: 10},
	}, names)
	r.SetDirection(DirRTL)
	r.Layout()
	checkRects(t, "rtl", map[Widget]gfx.Rect{
		l1: {X: 140, Y: 0, W: 60, H: 10}, f1: {X: 0, Y: 0, W: 130, H: 10},
		l2: {X: 140, Y: 14, W: 60, H: 10}, f2: {X: 0, Y: 14, W: 130, H: 10},
	}, names)
}

// TestFormRTL checks a real Form: labels move to the right of their
// fields and align to the right edge of their column.
func TestFormRTL(t *testing.T) {
	name, mail := NewTextField(""), NewTextField("")
	form := Form("Name", name, "E-mail address", mail)
	r, _ := newTestRoot(t, 400, 200, form)
	short := form.Children()[0].(*Label)
	ltrName, ltrLabel := name.Rect(), short.Rect()
	if !(ltrLabel.X < ltrName.X) {
		t.Fatalf("ltr: label %+v not left of field %+v", ltrLabel, ltrName)
	}
	if short.align() != text.AlignStart {
		t.Errorf("ltr label align = %v, want unchanged AlignStart", short.align())
	}
	r.SetDirection(DirRTL)
	r.Layout()
	if got, want := name.Rect(), mirrorX(ltrName, 400); got != want {
		t.Errorf("rtl field = %+v, want %+v", got, want)
	}
	if got, want := short.Rect(), mirrorX(ltrLabel, 400); got != want {
		t.Errorf("rtl label = %+v, want %+v", got, want)
	}
	if short.align() != text.AlignRight {
		t.Errorf("rtl label align = %v, want AlignRight", short.align())
	}
	// The short label's text sits at the right of its (wider) cell.
	lay := short.layoutFor(short.Rect().W)
	if len(lay.Lines) != 1 || lay.Lines[0].X+lay.Lines[0].Width < short.Rect().W-0.5 {
		t.Errorf("rtl label text not right-aligned: line x %v width %v in %v",
			lay.Lines[0].X, lay.Lines[0].Width, short.Rect().W)
	}
}

// TestTabsRTL checks the tab row mirrors, hit testing follows it, and
// Left and Right follow the visual order.
func TestTabsRTL(t *testing.T) {
	tabs := NewTabs().AddTab("One", box(10, 10)).AddTab("Two", box(10, 10)).AddTab("Three", box(10, 10))
	r, _ := newTestRoot(t, 400, 200, tabs)
	var ltr []gfx.Rect
	for i := range 3 {
		ltr = append(ltr, tabs.tabRect(i))
	}
	r.SetDirection(DirRTL)
	r.Layout()
	for i := range 3 {
		if got, want := tabs.tabRect(i), mirrorX(ltr[i], 400); got != want {
			t.Errorf("rtl tab %d = %+v, want %+v", i, got, want)
		}
	}
	first := tabs.tabRect(0)
	if first.X+first.W != 396 {
		t.Errorf("first rtl tab ends at %v, want 396 (4 from the right)", first.X+first.W)
	}
	// Pages are not mirrored (they fill the width), so they stay put.
	if got := tabs.Children()[0].WidgetBase().Rect(); got.X != 0 || got.W != 400 {
		t.Errorf("page rect = %+v", got)
	}
	for i := range 3 {
		tr := tabs.tabRect(i)
		click(r, tr.X+tr.W/2, tr.Y+tr.H/2)
		if tabs.Selected() != i {
			t.Errorf("click on rtl tab %d selected %d", i, tabs.Selected())
		}
	}
	// The gap to the left of a mirrored tab belongs to it.
	tr := tabs.tabRect(1)
	click(r, tr.X-2, tr.Y+tr.H/2)
	if tabs.Selected() != 1 {
		t.Errorf("click in the gap left of tab 1 selected %d", tabs.Selected())
	}

	// Each tab's accessibility node covers its painted rectangle and is
	// the area that hit testing gives to the tab.
	tr2 := r.AccessTree("rtl")
	tl := find(tr2, a11y.RoleTabList, "")
	if tl == nil || len(tl.Children) < 3 {
		t.Fatalf("tab list %+v\n%s", tl, dump(tr2))
	}
	org := tabs.WindowRect()
	for i := range 3 {
		n := tr2.Nodes[tl.Children[i]]
		paint := tabs.tabRect(i)
		paint.X += org.X
		paint.Y += org.Y
		if n.Role != a11y.RoleTab || !rectContains(n.Bounds, paint) {
			t.Errorf("rtl tab %d a11y bounds %+v do not contain painted %+v", i, n.Bounds, paint)
		}
		want := tabs.tabHitRect(i)
		want.X += org.X
		want.Y += org.Y
		if n.Bounds != want {
			t.Errorf("rtl tab %d a11y bounds %+v, want hit rect %+v", i, n.Bounds, want)
		}
		c := n.Bounds
		if got := tabs.tabAt(gfx.Point{X: c.X + c.W/2 - org.X, Y: c.Y + c.H/2 - org.Y}); got != i {
			t.Errorf("rtl tab %d a11y centre hits tab %d", i, got)
		}
	}

	tabs.Select(0)
	tabs.Focus()
	press(r, window.KeyLeft, 0)
	if tabs.Selected() != 1 {
		t.Errorf("rtl Left from 0: selected %d, want 1", tabs.Selected())
	}
	press(r, window.KeyRight, 0)
	if tabs.Selected() != 0 {
		t.Errorf("rtl Right from 1: selected %d, want 0", tabs.Selected())
	}
	r.SetDirection(DirLTR)
	r.Layout()
	press(r, window.KeyRight, 0)
	if tabs.Selected() != 1 {
		t.Errorf("ltr Right from 0: selected %d, want 1", tabs.Selected())
	}
}

// TestNestedRTL checks that an inner container pinned left to right
// keeps its own order while its box is placed by the mirrored parent,
// and that a nested right-to-left row mirrors within its own box.
func TestNestedRTL(t *testing.T) {
	d1, d2, d3 := box(20, 10), box(20, 10), box(20, 10)
	digits := Row(d1, d2, d3).WithGap(0) // a phone number: stays LTR
	digits.SetDirection(DirLTR)
	x, y := box(30, 10), box(40, 10)
	inner := Row(x, y).WithGap(5).WithPadding(Insets{Left: 2})
	outer := Row(digits, inner).WithGap(10)
	names := map[Widget]string{digits: "digits", d1: "d1", d2: "d2", d3: "d3", inner: "inner", x: "x", y: "y"}
	r, _ := newTestRoot(t, 300, 50, outer)
	r.SetDirection(DirRTL)
	r.Layout()
	checkRects(t, "rtl", map[Widget]gfx.Rect{
		digits: {X: 240, Y: 0, W: 60, H: 50},
		d1:     {X: 0, Y: 0, W: 20, H: 50}, // unmirrored inside its box
		d2:     {X: 20, Y: 0, W: 20, H: 50},
		d3:     {X: 40, Y: 0, W: 20, H: 50},
		inner:  {X: 153, Y: 0, W: 77, H: 50},
		x:      {X: 45, Y: 0, W: 30, H: 50}, // 2 padding on the right
		y:      {X: 0, Y: 0, W: 40, H: 50},
	}, names)
	// Window positions: the digits still read left to right.
	if a, b := d1.WindowRect().X, d3.WindowRect().X; !(a < b) {
		t.Errorf("pinned digits reversed: d1 at %v, d3 at %v", a, b)
	}
}

// TestMixedRTLMirror builds a tree of every mirroring container, with a
// pinned left-to-right block, and checks the right-to-left layout is the
// exact mirror of the left-to-right one at every level, except inside
// the pinned block.
func TestMixedRTLMirror(t *testing.T) {
	stackKid := box(30, 20)
	stackKid.AlignSelf = AlignStart
	player := Row(NewButton("<<", nil), NewButton(">", nil), NewButton(">>", nil)) // media controls
	player.SetDirection(DirLTR)
	tabs := NewTabs().AddTab("General", Form("Name", NewTextField(""), "Notes", NewCheckbox("Pinned", nil)))
	tabs.AddTab("Other", box(10, 10))
	tb := NewToolbar(NewButton("A", nil), NewSeparator(), NewButton("B", nil), NewSpacer(), NewButton("C", nil))
	tree := Column(
		tb,
		Row(NewLabel("Title"), NewSpacer(), Padded(Insets{Left: 12, Top: 2}, NewButton("OK", nil))),
		Grow(tabs, 1),
		player,
		NewStack(box(0, 40), stackKid),
	).WithPadding(Insets{Left: 20, Right: 4, Top: 3})
	r, _ := newTestRoot(t, 500, 400, tree)

	inPinned := func(w Widget) bool {
		for p := w.WidgetBase().Parent(); p != nil; p = p.WidgetBase().Parent() {
			if p == Widget(player) {
				return true
			}
		}
		return false
	}
	ltr := map[Widget]gfx.Rect{}
	Walk(tree, func(w Widget) bool { ltr[w] = w.WidgetBase().Rect(); return true })
	snapshot(t, r, "mixed-ltr")
	r.SetDirection(DirRTL)
	r.Layout()
	snapshot(t, r, "mixed-rtl")
	n := 0
	Walk(tree, func(w Widget) bool {
		if w == Widget(tree) {
			return true
		}
		got := w.WidgetBase().Rect()
		want := mirrorX(ltr[w], w.WidgetBase().Parent().WidgetBase().Rect().W)
		if inPinned(w) {
			want = ltr[w]
		}
		if got != want {
			t.Errorf("%T rect = %+v, want %+v", w, got, want)
		}
		n++
		return true
	})
	if n < 20 {
		t.Errorf("walked only %d widgets", n)
	}
	// Spot checks in window coordinates.
	if got := stackKid.WindowRect(); got.X+got.W != 480 {
		t.Errorf("stack AlignStart child ends at %v, want 480 (Padding.Left 20 kept on the right)", got.X+got.W)
	}
	btns := player.Children()
	if !(btns[0].WidgetBase().WindowRect().X < btns[2].WidgetBase().WindowRect().X) {
		t.Errorf("media controls were mirrored")
	}
}

// TestRTLKeyboard checks Tab order (reading order, so right to left
// along a mirrored row), Toolbar arrows and radio arrows.
func TestRTLKeyboard(t *testing.T) {
	a, b, c := NewButton("A", nil), NewButton("B", nil), NewButton("C", nil)
	tb := NewToolbar(a, b, c)
	g := NewRadioGroup(nil)
	r1, r2, r3 := g.NewRadio("1"), g.NewRadio("2"), g.NewRadio("3")
	root, _ := newTestRoot(t, 400, 200, Column(tb, Row(r1, r2, r3)))
	root.SetDirection(DirRTL)
	root.Layout()
	if !(a.WindowRect().X > b.WindowRect().X && b.WindowRect().X > c.WindowRect().X) {
		t.Fatalf("toolbar not mirrored: %v %v %v", a.WindowRect(), b.WindowRect(), c.WindowRect())
	}
	// Tab: A, B, C (right to left on screen), then the radio group.
	a.Focus()
	press(root, window.KeyTab, 0)
	if root.Focus() != Widget(b) {
		t.Errorf("Tab from A focused %v, want B", root.Focus())
	}
	// Toolbar: Left is next (visually left), Right is previous.
	press(root, window.KeyLeft, 0)
	if root.Focus() != Widget(c) {
		t.Errorf("rtl toolbar Left from B focused %v, want C", root.Focus())
	}
	press(root, window.KeyRight, 0)
	press(root, window.KeyRight, 0)
	if root.Focus() != Widget(a) {
		t.Errorf("rtl toolbar Right twice from C focused %v, want A", root.Focus())
	}
	// Radios: Left selects the next one (on its left), Right the previous.
	g.Select(0)
	r1.Focus()
	press(root, window.KeyLeft, 0)
	if g.Selected() != 1 {
		t.Errorf("rtl radio Left from 0: %d, want 1", g.Selected())
	}
	press(root, window.KeyRight, 0)
	if g.Selected() != 0 {
		t.Errorf("rtl radio Right from 1: %d, want 0", g.Selected())
	}
	press(root, window.KeyDown, 0) // Up and Down do not mirror
	if g.Selected() != 1 {
		t.Errorf("rtl radio Down from 0: %d, want 1", g.Selected())
	}
	root.SetDirection(DirLTR)
	root.Layout()
	r1.Focus()
	g.Select(0)
	press(root, window.KeyRight, 0)
	if g.Selected() != 1 {
		t.Errorf("ltr radio Right from 0: %d, want 1", g.Selected())
	}
}

// rectContains reports whether inner lies inside outer.
func rectContains(outer, inner gfx.Rect) bool {
	return inner.X >= outer.X && inner.Y >= outer.Y &&
		inner.X+inner.W <= outer.X+outer.W && inner.Y+inner.H <= outer.Y+outer.H
}

// TestRTLAccessBounds checks that the accessibility nodes of mirrored
// widgets (Toolbar items, radios, Form labels and fields, Labels) carry
// their mirrored window rectangles, not the left-to-right ones.
func TestRTLAccessBounds(t *testing.T) {
	a, b := NewButton("A", nil), NewButton("B", nil)
	g := NewRadioGroup(nil)
	r1, r2 := g.NewRadio("r1"), g.NewRadio("r2")
	field := NewTextField("")
	form := Form("Name", field)
	title := NewLabel("Title")
	tree := Column(NewToolbar(a, b), Row(r1, r2), form, title).WithPadding(Insets{Left: 20})
	root, _ := newTestRoot(t, 400, 300, tree)
	type item struct {
		role a11y.Role
		name string
		w    Widget
	}
	items := []item{
		{a11y.RoleButton, "A", a},
		{a11y.RoleButton, "B", b},
		{a11y.RoleRadioButton, "r1", r1},
		{a11y.RoleRadioButton, "r2", r2},
		{a11y.RoleLabel, "Name", form.Children()[0]},
		{a11y.RoleTextField, "Name", field},
		{a11y.RoleLabel, "Title", title},
	}
	bounds := func(dir string) []gfx.Rect {
		tr := root.AccessTree(dir)
		var out []gfx.Rect
		for _, it := range items {
			n := find(tr, it.role, it.name)
			if n == nil {
				t.Fatalf("%s: no %v %q\n%s", dir, it.role, it.name, dump(tr))
			}
			if want := it.w.WidgetBase().WindowRect(); n.Bounds != want {
				t.Errorf("%s: %q a11y bounds %+v, want window rect %+v", dir, it.name, n.Bounds, want)
			}
			out = append(out, n.Bounds)
		}
		return out
	}
	ltr := bounds("ltr")
	root.SetDirection(DirRTL)
	root.Layout()
	rtl := bounds("rtl")
	for i, it := range items {
		if want := mirrorX(ltr[i], 400); !nearRect(rtl[i], want) {
			t.Errorf("%q rtl a11y bounds %+v, want mirror %+v", it.name, rtl[i], want)
		}
	}
}

// themeCount counts ThemeChanged calls.
type themeCount struct {
	Spacer
	n int
}

func (w *themeCount) ThemeChanged() { w.n++ }

// TestSetDirectionNoChange checks that a SetDirection which leaves the
// resolved direction as it was does not lay anything out again.
func TestSetDirectionNoChange(t *testing.T) {
	leaf := &themeCount{}
	WithSize(leaf, 10, 10)
	sub := Row(leaf)
	r, _ := newTestRoot(t, 100, 50, Column(sub))
	r.Layout()
	r.Frame()
	n := leaf.n
	r.SetDirection(DirLTR) // DirInherit to DirLTR: still left to right
	sub.SetDirection(DirLTR)
	sub.SetDirection(DirInherit)
	if leaf.n != n || r.needLayout || r.dirty {
		t.Errorf("unchanged direction: ThemeChanged %d times, needLayout %v, dirty %v", leaf.n-n, r.needLayout, r.dirty)
	}
	r.SetDirection(DirInherit)
	if leaf.n != n || r.needLayout {
		t.Errorf("root DirLTR to DirInherit relaid out")
	}
	sub.SetDirection(DirRTL)
	if leaf.n != n+1 || !r.needLayout {
		t.Errorf("rtl subtree: ThemeChanged %d times, needLayout %v", leaf.n-n, r.needLayout)
	}
	r.Layout()
	r.Frame()
	r.SetDirection(DirRTL) // the subtree was already right to left
	if leaf.n != n+2 {
		t.Errorf("root rtl: ThemeChanged %d times, want 2", leaf.n-n)
	}
}

// TestSetDirectionOwnedLayer checks that Base.SetDirection repaints and
// refreshes an open layer owned by a widget in the subtree, and a layer
// opened from that layer, but not a layer pinned to a direction.
func TestSetDirectionOwnedLayer(t *testing.T) {
	opener := box(10, 10)
	sub := Row(opener)
	other := box(10, 10)
	r, _ := newTestRoot(t, 300, 200, Column(sub, other))
	pop, sub2, pinned, unrelated := &themeCount{}, &themeCount{}, &themeCount{}, &themeCount{}
	for _, w := range []*themeCount{pop, sub2, pinned, unrelated} {
		WithSize(w, 40, 20)
	}
	pinned.SetDirection(DirLTR)
	r.Push(&Layer{Widget: pop, Owner: opener, Pos: gfx.Point{X: 100, Y: 100}})
	r.Push(&Layer{Widget: sub2, Owner: pop, Pos: gfx.Point{X: 200, Y: 100}})
	r.Push(&Layer{Widget: pinned, Owner: opener, Pos: gfx.Point{X: 10, Y: 150}})
	r.Push(&Layer{Widget: unrelated, Owner: other, Pos: gfx.Point{X: 100, Y: 150}})
	r.Layout()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	counts := func() [4]int { return [4]int{pop.n, sub2.n, pinned.n, unrelated.n} }
	before := counts()
	sub.SetDirection(DirRTL)
	got := counts()
	if want := [4]int{before[0] + 1, before[1] + 1, before[2], before[3]}; got != want {
		t.Errorf("ThemeChanged counts %v, want %v", got, want)
	}
	if pop.Direction() != DirRTL || sub2.Direction() != DirRTL || pinned.Direction() != DirLTR {
		t.Errorf("directions %v %v %v", pop.Direction(), sub2.Direction(), pinned.Direction())
	}
	damaged := func(wr gfx.Rect) bool {
		for _, d := range r.damaged {
			if rectContains(d, wr) {
				return true
			}
		}
		return false
	}
	for _, w := range []*themeCount{pop, sub2} {
		if wr := w.WindowRect(); !damaged(wr) {
			t.Errorf("layer at %+v not damaged: %+v", wr, r.damaged)
		}
	}
	if wr := unrelated.WindowRect(); !r.damaged.clip(wr).bounds().Empty() {
		t.Errorf("unrelated layer at %+v damaged: %+v", wr, r.damaged)
	}
}
