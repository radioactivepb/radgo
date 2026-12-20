package widget

import (
	"image"
	"image/color"
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// Tests for the second right-to-left slice (#27): menus and popups,
// TabBar, scroll bars and ScrollView, text fields and pictures.

// layerOf returns the open layer showing w.
func layerOf(r *Root, w Widget) *Layer {
	for _, l := range r.layers {
		if l.Widget == w {
			return l
		}
	}
	return nil
}

func TestMenuBarRTL(t *testing.T) {
	sub := []*MenuItem{{Label: "Deep"}}
	bar := NewMenuBar().
		AddMenu("File", &MenuItem{Label: "Open", Shortcut: "Ctrl+O"}, &MenuItem{Label: "More", Submenu: sub}).
		AddMenu("Edit", &MenuItem{Label: "Copy"}).
		AddMenu("Help", &MenuItem{Label: "About"})
	r, _ := newTestRoot(t, 400, 300, Column(bar, box(10, 10)))
	var ltr []gfx.Rect
	for i := range 3 {
		ltr = append(ltr, bar.titleRect(i))
	}
	r.SetDirection(DirRTL)
	r.Layout()
	for i := range 3 {
		if got, want := bar.titleRect(i), mirrorX(ltr[i], 400); got != want {
			t.Errorf("rtl title %d = %+v, want %+v", i, got, want)
		}
	}
	if first := bar.titleRect(0); first.X+first.W != 396 {
		t.Errorf("first rtl title ends at %v, want 396", first.X+first.W)
	}

	// The titles' accessibility nodes follow them.
	tree := r.AccessTree("rtl")
	mb := find(tree, a11y.RoleMenuBar, "")
	if mb == nil || len(mb.Children) != 3 {
		t.Fatalf("menu bar node %+v\n%s", mb, dump(tree))
	}
	org := bar.WindowRect()
	for i := range 3 {
		want := bar.titleRect(i)
		want.X += org.X
		want.Y += org.Y
		if got := tree.Nodes[mb.Children[i]].Bounds; got != want {
			t.Errorf("rtl title %d a11y bounds %+v, want %+v", i, got, want)
		}
	}

	// A click opens the menu under the title, right edges lined up.
	tr := bar.titleRect(0)
	click(r, org.X+tr.X+tr.W/2, org.Y+tr.H/2)
	r.Layout()
	m, ok := r.Focus().(*menu)
	if !ok || bar.open != 0 {
		t.Fatalf("menu not open: focus %T, open %d", r.Focus(), bar.open)
	}
	mr := m.WindowRect()
	if math.Abs((mr.X+mr.W)-(org.X+tr.X+tr.W)) > 0.5 || mr.Y < org.Y+tr.H-1 {
		t.Errorf("rtl menu at %+v, want its right edge at %v under the title", mr, org.X+tr.X+tr.W)
	}

	// Left opens the submenu (it opens to the left); Right closes it.
	m.hoverTo(1)
	press(r, window.KeyLeft, 0)
	r.Layout()
	if m.child == nil {
		t.Fatal("rtl Left did not open the submenu")
	}
	cr := m.child.WindowRect()
	if cr.X+cr.W > mr.X+4.5 { // overlapping by the menu's padding, as left to right
		t.Errorf("rtl submenu at %+v, want it left of the menu at %+v", cr, mr)
	}
	press(r, window.KeyRight, 0)
	if m.child != nil {
		t.Error("rtl Right did not close the submenu")
	}
	// On the top menu, Left goes to the next title (visually left).
	m.hoverTo(0)
	press(r, window.KeyLeft, 0)
	if bar.open != 1 {
		t.Errorf("rtl Left in the menu opened title %d, want 1", bar.open)
	}
	press(r, window.KeyRight, 0)
	if bar.open != 0 {
		t.Errorf("rtl Right in the menu opened title %d, want 0", bar.open)
	}
	press(r, window.KeyEscape, 0)
}

// TestLayerSideRTL checks that a layer's side is mirrored in a
// right-to-left layer and kept left to right.
func TestLayerSideRTL(t *testing.T) {
	opener := box(10, 10)
	r, _ := newTestRoot(t, 400, 300, Column(opener))
	anchor := gfx.Rect{X: 200, Y: 100, W: 40, H: 20}
	place := func(side window.PopupSide) gfx.Rect {
		pop := box(50, 30)
		l := &Layer{Widget: pop, Owner: opener, Anchor: anchor, Side: side}
		r.Push(l)
		r.Layout()
		defer r.Pop(l)
		return pop.WindowRect()
	}
	for _, c := range []struct {
		dir  Direction
		side window.PopupSide
		want gfx.Rect
	}{
		{DirLTR, window.PopupBelow, gfx.Rect{X: 200, Y: 120, W: 50, H: 30}},
		{DirLTR, window.PopupRight, gfx.Rect{X: 240, Y: 100, W: 50, H: 30}},
		{DirRTL, window.PopupBelow, gfx.Rect{X: 190, Y: 120, W: 50, H: 30}},
		{DirRTL, window.PopupAbove, gfx.Rect{X: 190, Y: 70, W: 50, H: 30}},
		{DirRTL, window.PopupRight, gfx.Rect{X: 150, Y: 100, W: 50, H: 30}},
		{DirRTL, window.PopupLeft, gfx.Rect{X: 240, Y: 100, W: 50, H: 30}},
	} {
		r.SetDirection(c.dir)
		if got := place(c.side); got != c.want {
			t.Errorf("%v side %v: %+v, want %+v", c.dir, c.side, got, c.want)
		}
	}
}

func TestTabBarRTL(t *testing.T) {
	tb := NewTabBar()
	for _, s := range []string{"One", "Two", "Three"} {
		tb.Add(s)
	}
	closed := -1
	tb.OnClose = func(i int) { closed = i }
	r, _ := newTestRoot(t, 500, 100, Column(tb))
	var ltr, ltrClose []gfx.Rect
	for i := range 3 {
		ltr = append(ltr, tb.tabRect(i))
		ltrClose = append(ltrClose, tb.closeRect(i))
	}
	r.SetDirection(DirRTL)
	r.Layout()
	for i := range 3 {
		if got, want := tb.tabRect(i), mirrorX(ltr[i], 500); got != want {
			t.Errorf("rtl tab %d = %+v, want %+v", i, got, want)
		}
		if got, want := tb.closeRect(i), mirrorX(ltrClose[i], 500); got != want {
			t.Errorf("rtl close button %d = %+v, want %+v", i, got, want)
		}
		if tr, cr := tb.tabRect(i), tb.closeRect(i); cr.X-tr.X > tr.W/2 {
			t.Errorf("rtl close button %d at %+v is not at the left of its tab %+v", i, cr, tr)
		}
	}
	org := tb.WindowRect()
	tr := tb.tabRect(2)
	click(r, org.X+tr.X+tr.W/2, org.Y+tr.H/2)
	if tb.Selected() != 2 {
		t.Errorf("click on rtl tab 2 selected %d", tb.Selected())
	}
	cr := tb.closeRect(1)
	click(r, org.X+cr.X+cr.W/2, org.Y+cr.Y+cr.H/2)
	if closed != 1 {
		t.Errorf("click on rtl close button 1 closed %d", closed)
	}
	tb.Focus()
	press(r, window.KeyRight, 0)
	if tb.Selected() != 1 {
		t.Errorf("rtl Right from 2 selected %d, want 1", tb.Selected())
	}
	press(r, window.KeyLeft, 0)
	if tb.Selected() != 2 {
		t.Errorf("rtl Left from 1 selected %d, want 2", tb.Selected())
	}
	tree := r.AccessTree("rtl")
	tl := find(tree, a11y.RoleTabList, "")
	if tl == nil || len(tl.Children) != 3 {
		t.Fatalf("tab list %+v", tl)
	}
	for i := range 3 {
		want := tb.tabRect(i)
		want.X += org.X
		want.Y += org.Y
		if got := tree.Nodes[tl.Children[i]].Bounds; got != want {
			t.Errorf("rtl tab %d a11y bounds %+v, want %+v", i, got, want)
		}
	}
}

func TestScrollViewRTL(t *testing.T) {
	content := box(1000, 1000)
	left := box(10, 10) // at the content's far (left) end
	sv := NewScrollView(NewStack(content, left))
	sv.SetAxes(true, true)
	r, _ := newTestRoot(t, 300, 200, sv)
	if got := content.WindowRect().X; got != 0 {
		t.Fatalf("ltr content at x %v, want 0", got)
	}
	if track, _, ok := sv.s.thumb(1); !ok || track.X != 300-barThin-barGap {
		t.Errorf("ltr vertical bar track %+v", track)
	}

	r.SetDirection(DirRTL)
	r.Layout()
	if off := sv.Offset(); off != (gfx.Point{}) {
		t.Errorf("rtl offset %v, want 0", off)
	}
	// Offset 0 shows the content's right edge.
	if got := content.WindowRect().X; got != 300-1000 {
		t.Errorf("rtl content at x %v, want %v", got, 300-1000)
	}
	if track, _, ok := sv.s.thumb(1); !ok || track.X != barGap {
		t.Errorf("rtl vertical bar track %+v, want it at the left", track)
	}
	_, th, ok := sv.s.thumb(2)
	if track, _, _ := sv.s.thumb(2); !ok || math.Abs(th.X+th.W-(track.X+track.W)) > 1e-9 {
		t.Errorf("rtl horizontal thumb %+v, want it at the right end of %+v", th, track)
	}
	sv.ScrollTo(gfx.Point{X: 100})
	if got := content.WindowRect().X; got != 300-1000+100 {
		t.Errorf("rtl offset 100: content at x %v, want %v", got, 300-1000+100)
	}
	// Right moves toward the right edge, the start.
	sv.s.keyScroll(&KeyEvent{Key: window.KeyRight, Pressed: true}, true)
	if sv.s.target.X != 60 {
		t.Errorf("rtl Right from 100: target %v, want 60", sv.s.target.X)
	}
	sv.ScrollIntoView(left)
	if off := sv.Offset(); off.X != 700 {
		t.Errorf("rtl ScrollIntoView of the left end: offset %v, want 700", off)
	}
	if got := left.WindowRect().X; got < 0 || got > 300 {
		t.Errorf("left end not in view: x %v", got)
	}
	// Dragging the thumb to the left scrolls toward the end.
	sv.ScrollTo(gfx.Point{})
	_, th, _ = sv.s.thumb(2)
	sv.s.event(&PointerEvent{Kind: PointerDown, Button: window.ButtonLeft, Pos: gfx.Point{X: th.X + 5, Y: th.Y + 1}})
	sv.s.event(&PointerEvent{Kind: PointerMove, Pos: gfx.Point{X: th.X - 50, Y: th.Y + 1}})
	sv.s.event(&PointerEvent{Kind: PointerUp, Button: window.ButtonLeft, Pos: gfx.Point{X: th.X - 50, Y: th.Y + 1}})
	if off := sv.Offset(); off.X <= 0 {
		t.Errorf("rtl thumb dragged left: offset %v, want > 0", off)
	}
}

// fieldOrigin returns the TextField's text origin and inner rectangle.
func fieldOrigin(f *TextField) (float64, gfx.Rect) {
	x, _ := f.textOrigin()
	return x, f.inner()
}

func TestTextFieldRTL(t *testing.T) {
	empty := NewTextField("Name")
	latin := NewTextField("")
	latin.SetText("abc")
	num := NewTextField("")
	num.SetText("123")
	long := NewTextField("")
	long.SetText("the quick brown fox jumps over the lazy dog again and again")
	r, _ := newTestRoot(t, 300, 200, Column(empty, latin, num, long))
	// Left to right everything starts at the inner left.
	for _, f := range []*TextField{empty, latin, num} {
		if x, in := fieldOrigin(f); x != in.X {
			t.Errorf("ltr origin %v, want %v", x, in.X)
		}
	}
	if num.ed.layout(Inf).Lines()[0].RTL {
		t.Error("ltr numbers laid out right to left")
	}

	r.SetDirection(DirRTL)
	r.Layout()
	for _, f := range []*TextField{empty, latin, num} {
		x, in := fieldOrigin(f)
		l := f.ed.layout(Inf)
		if end := x + l.Width; math.Abs(end-(in.X+in.W-2)) > 1e-9 {
			t.Errorf("rtl %q ends at %v, want %v (right aligned)", f.Text(), end, in.X+in.W-2)
		}
	}
	// The caret of an empty field is at its right.
	empty.Focus()
	if c, wr := empty.CaretRect(), empty.WindowRect(); c.X < wr.X+wr.W/2 {
		t.Errorf("rtl empty caret at %v, want it in the right half of %+v", c.X, wr)
	}
	if !empty.ed.layout(Inf).Lines()[0].RTL {
		t.Error("rtl empty text not laid out right to left")
	}
	// Numbers keep their order: a field holds values (HTML dir=auto).
	if num.ed.layout(Inf).Lines()[0].RTL {
		t.Error("rtl numbers laid out right to left")
	}
	if latin.ed.layout(Inf).Lines()[0].RTL {
		t.Error("rtl latin text laid out right to left")
	}
	// Text wider than the field scrolls as it does left to right.
	if x, in := fieldOrigin(long); x > in.X {
		t.Errorf("rtl long text origin %v past the inner left %v", x, in.X)
	}
	// Clicking right of right-aligned latin text puts the caret after it.
	wr := latin.WindowRect()
	click(r, wr.X+wr.W-3, wr.Y+wr.H/2)
	if a, b := latin.Selection(); a != 3 || b != 3 {
		t.Errorf("rtl click right of latin text: selection %d,%d, want 3,3", a, b)
	}
}

func TestTextAreaRTL(t *testing.T) {
	a := NewTextArea()
	a.SetText("hello\n\nשלום")
	r, _ := newTestRoot(t, 300, 200, a)
	r.SetDirection(DirRTL)
	r.Layout()
	l := a.ed.layout(a.textWidth())
	lines := l.Lines()
	if len(lines) != 3 {
		t.Fatalf("%d lines", len(lines))
	}
	if lines[0].RTL || lines[0].X != 0 {
		t.Errorf("latin paragraph: rtl %v x %v, want ltr at the left", lines[0].RTL, lines[0].X)
	}
	for i := 1; i < 3; i++ {
		if !lines[i].RTL || math.Abs(lines[i].X+lines[i].Width-a.textWidth()) > 1e-9 {
			t.Errorf("line %d: rtl %v, x %v + %v, want right to left at the right of %v", i, lines[i].RTL, lines[i].X, lines[i].Width, a.textWidth())
		}
	}
	x, _ := a.textOrigin()
	if x != a.pad()+barWide {
		t.Errorf("rtl text origin %v, want %v (room for the bar on the left)", x, a.pad()+barWide)
	}
	a.SetText(stringsRepeat("line\n", 40))
	if track, _, ok := a.s.thumb(1); !ok || track.X != barGap {
		t.Errorf("rtl text area bar %+v (shown %v), want it at the left", track, ok)
	}
}

func stringsRepeat(s string, n int) string {
	out := ""
	for range n {
		out += s
	}
	return out
}

func TestSearchSpinRTL(t *testing.T) {
	s := NewSearchField("Find", nil)
	s.SetText("x")
	sp := NewSpinBox(0, 10, 1, 1, nil)
	r, _ := newTestRoot(t, 300, 200, Column(s, sp))
	ltrClear, ltrIn := s.clearRect(), s.inner()
	r.SetDirection(DirRTL)
	r.Layout()
	if got, want := s.clearRect(), mirrorX(ltrClear, s.rect.W); got != want {
		t.Errorf("rtl clear button %+v, want %+v", got, want)
	}
	if got, want := s.inner(), mirrorX(ltrIn, s.rect.W); math.Abs(got.X-want.X) > 1e-9 || got.W != want.W {
		t.Errorf("rtl search text area %+v, want %+v", got, want)
	}
	if up, down := sp.arrows(); up.X != 0 || down.X != 0 {
		t.Errorf("rtl spin arrows %+v %+v, want them at the left", up, down)
	}
}

// TestImageNotMirrored checks that a picture moves with a mirrored row
// but is drawn as it is, not flipped.
func TestImageNotMirrored(t *testing.T) {
	src := image.NewRGBA(image.Rect(0, 0, 40, 20))
	for y := range 20 {
		for x := range 40 {
			c := color.RGBA{255, 0, 0, 255} // red at the left
			if x >= 20 {
				c = color.RGBA{0, 0, 255, 255} // blue at the right
			}
			src.SetRGBA(x, y, c)
		}
	}
	im := NewImage(src)
	r, h := newTestRoot(t, 200, 40, Row(im))
	r.SetDirection(DirRTL)
	r.Layout()
	wr := im.WindowRect()
	if wr.X+wr.W != 200 {
		t.Fatalf("rtl image at %+v, want it at the right", wr)
	}
	fb := h.Framebuffer()
	r.Paint(fb)
	y := int(wr.Y + wr.H/2)
	lc := color.RGBAModel.Convert(fb.At(int(wr.X)+5, y)).(color.RGBA)
	rc := color.RGBAModel.Convert(fb.At(int(wr.X+wr.W)-5, y)).(color.RGBA)
	if lc.R < 200 || lc.B > 50 || rc.B < 200 || rc.R > 50 {
		t.Errorf("rtl image pixels left %v right %v, want red then blue (not flipped)", lc, rc)
	}
}

func TestToggleRTL(t *testing.T) {
	c := NewCheckbox("Remember me", nil)
	sw := NewSwitch("Wi-Fi", nil)
	r, _ := newTestRoot(t, 300, 200, Column(c, sw))
	ltr := []gfx.Rect{c.boxRect(), sw.boxRect()}
	r.SetDirection(DirRTL)
	r.Layout()
	for i, tg := range []*toggle{&c.toggle, &sw.toggle} {
		if got, want := tg.boxRect(), mirrorX(ltr[i], tg.rect.W); got != want {
			t.Errorf("rtl indicator %d = %+v, want %+v", i, got, want)
		}
	}
}

func TestSplitViewRTL(t *testing.T) {
	a, b := box(10, 10), box(10, 10)
	s := NewSplitView(Horizontal, a, b)
	s.SetRatio(0.25)
	r, _ := newTestRoot(t, 407, 100, s)
	la, lb, lh := a.Rect(), b.Rect(), s.handle.Rect()
	r.SetDirection(DirRTL)
	r.Layout()
	for _, c := range []struct {
		name     string
		got, ltr gfx.Rect
	}{{"first", a.Rect(), la}, {"second", b.Rect(), lb}, {"divider", s.handle.Rect(), lh}} {
		if want := mirrorX(c.ltr, 407); c.got != want {
			t.Errorf("rtl %s = %+v, want %+v", c.name, c.got, want)
		}
	}
	// Left moves the divider left on screen: the first pane grows.
	s.handle.Focus()
	before := s.handle.Rect().X
	press(r, window.KeyLeft, 0)
	r.Layout()
	if got := s.handle.Rect().X; got >= before || s.Ratio <= 0.25 {
		t.Errorf("rtl Left: divider %v -> %v, ratio %v", before, got, s.Ratio)
	}
	// Dragging follows the pointer.
	hr := s.handle.WindowRect()
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: hr.X + 3, Y: 50})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: hr.X + 3, Y: 50})
	r.Handle(window.PointerEvent{Kind: window.PointerMove, X: hr.X - 37, Y: 50})
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: hr.X - 37, Y: 50})
	r.Layout()
	if got := s.handle.WindowRect().X; math.Abs(got-(hr.X-40)) > 0.5 {
		t.Errorf("rtl drag: divider at %v, want %v", got, hr.X-40)
	}
}

func TestExpanderRTL(t *testing.T) {
	x := NewExpander("More", box(50, 50))
	r, _ := newTestRoot(t, 300, 200, Column(x))
	h := x.header
	ltr := h.row.WidgetBase().Rect()
	r.SetDirection(DirRTL)
	r.Layout()
	if got, want := h.row.WidgetBase().Rect(), mirrorX(ltr, h.rect.W); got != want {
		t.Errorf("rtl expander title %+v, want %+v", got, want)
	}
	h.Focus()
	press(r, window.KeyLeft, 0)
	if !x.Expanded() {
		t.Error("rtl Left did not open the expander")
	}
	press(r, window.KeyRight, 0)
	if x.Expanded() {
		t.Error("rtl Right did not close the expander")
	}
}

// TestNeutralTextRTL checks that a field's text with no letters, such
// as a SpinBox value or space-separated digit groups, keeps its order
// in a right-to-left layout, while a TextArea's number line takes the
// document's direction.
func TestNeutralTextRTL(t *testing.T) {
	sp := NewSpinBox(-10, 10, -5, 1, nil)
	groups := NewTextField("")
	groups.SetText("12 34")
	area := NewTextArea()
	area.SetText("12 34")
	r, _ := newTestRoot(t, 300, 300, Column(sp, groups, area))
	r.SetDirection(DirRTL)
	r.Layout()
	if got := sp.field.Text(); got != "-5" {
		t.Fatalf("spin text %q", got)
	}
	// In visual order left to right: every caret stop is right of the
	// one before, so '-' is drawn left of '5' and "12" left of "34".
	for _, f := range []*TextField{sp.field, groups} {
		l := f.ed.layout(Inf)
		if l.Lines()[0].RTL {
			t.Errorf("rtl %q laid out right to left", f.Text())
		}
		prev := math.Inf(-1)
		for i := 0; i <= len(f.Text()); i++ {
			x, _, _ := l.Caret(i)
			if x <= prev {
				t.Errorf("rtl %q: caret %d at %v, not right of %v (reordered)", f.Text(), i, x, prev)
			}
			prev = x
		}
		// Still aligned at the field's right edge.
		x, in := fieldOrigin(f)
		if end := x + l.Width; math.Abs(end-(in.X+in.W-2)) > 1e-9 {
			t.Errorf("rtl %q ends at %v, want %v", f.Text(), end, in.X+in.W-2)
		}
	}
	if !area.ed.layout(area.textWidth()).Lines()[0].RTL {
		t.Error("rtl text area number line not laid out right to left")
	}
}

func TestHasStrongIsolates(t *testing.T) {
	for _, c := range []struct {
		s    string
		want bool
	}{
		{"", false},
		{"12 34", false},
		{"-5", false},
		{"a", true},
		{"\u05e9", true},
		{"\u2066abc\u2069", false},             // LRI abc PDI: skipped (P2)
		{"\u2067\u2066a\u2069\u2069 1", false}, // nested
		{"\u2068abc\u2069 x", true},            // strong after the isolate
		{"\u2069a", true},                      // unmatched PDI
		{"\u2066abc", false},                   // unclosed isolate runs to the end
	} {
		if got := hasStrong(c.s); got != c.want {
			t.Errorf("hasStrong(%q) = %v, want %v", c.s, got, c.want)
		}
	}
}
