package widget

import (
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

// wrapBox returns an empty widget of a fixed size.
func wrapBox(w, h float64) *Spacer {
	s := &Spacer{}
	s.MinW, s.MinH = w, h
	return s
}

func wrapRow(n int) (*Flex, []*Spacer) {
	boxes := make([]*Spacer, n)
	ws := make([]Widget, n)
	for i := range boxes {
		boxes[i] = wrapBox(60, 20)
		ws[i] = boxes[i]
	}
	f := Row(ws...).WithGap(10).WithAlign(AlignStart).WithWrap(true)
	return f, boxes
}

func wrapRects(boxes []*Spacer) []gfx.Rect {
	out := make([]gfx.Rect, len(boxes))
	for i, b := range boxes {
		out[i] = b.Rect()
	}
	return out
}

func TestFlexWrapLines(t *testing.T) {
	f, boxes := wrapRow(5)
	if got := MeasureChild(f, Loose(Size{200, Inf})); got != (Size{200, 50}) {
		t.Errorf("measure %v, want {200 50}", got)
	}
	r, _ := newTestRoot(t, 200, 200, f)
	r.Layout()
	want := []gfx.Rect{
		{X: 0, Y: 0, W: 60, H: 20}, {X: 70, Y: 0, W: 60, H: 20}, {X: 140, Y: 0, W: 60, H: 20},
		{X: 0, Y: 30, W: 60, H: 20}, {X: 70, Y: 30, W: 60, H: 20},
	}
	for i, g := range wrapRects(boxes) {
		if g != want[i] {
			t.Errorf("box %d at %v, want %v", i, g, want[i])
		}
	}

	// Right to left: each line runs from the right edge.
	f.SetDirection(DirRTL)
	r.Layout()
	for i, g := range wrapRects(boxes) {
		w := want[i]
		w.X = 200 - w.X - w.W
		if g != w {
			t.Errorf("rtl box %d at %v, want %v", i, g, w)
		}
	}
}

func TestFlexWrapOneLineUnchanged(t *testing.T) {
	// Everything fits: Wrap must not change anything, stretching to the
	// full height included.
	for _, j := range []Justify{JustifyStart, JustifyCenter, JustifySpaceBetween} {
		var got [2][]gfx.Rect
		for k, wrap := range []bool{false, true} {
			f, boxes := wrapRow(3)
			f.Align = AlignAuto
			f.Justify = j
			f.Wrap = wrap
			r, _ := newTestRoot(t, 300, 80, f)
			r.Layout()
			got[k] = wrapRects(boxes)
		}
		for i := range got[0] {
			if got[0][i] != got[1][i] {
				t.Errorf("justify %d box %d: wrap %v, no wrap %v", j, i, got[1][i], got[0][i])
			}
		}
		if got[1][0].H != 80 {
			t.Errorf("single line did not stretch: %v", got[1][0])
		}
	}
}

func TestFlexWrapWideChildAndColumn(t *testing.T) {
	a, wide, b := wrapBox(40, 10), wrapBox(300, 10), wrapBox(40, 10)
	f := Row(a, wide, b).WithGap(5).WithAlign(AlignStart).WithWrap(true)
	r, _ := newTestRoot(t, 200, 100, f)
	r.Layout()
	if wide.Rect().Y != 15 || b.Rect().Y != 30 {
		t.Errorf("wide child should get a line of its own: %v %v %v", a.Rect(), wide.Rect(), b.Rect())
	}

	// A vertical Flex wraps into columns, left to right.
	c1, c2, c3 := wrapBox(30, 40), wrapBox(50, 40), wrapBox(30, 40)
	col := Column(c1, c2, c3).WithGap(10).WithAlign(AlignStart).WithWrap(true)
	r2, _ := newTestRoot(t, 200, 100, col)
	r2.Layout()
	if c2.Rect() != (gfx.Rect{X: 0, Y: 50, W: 50, H: 40}) || c3.Rect() != (gfx.Rect{X: 60, Y: 0, W: 30, H: 40}) {
		t.Errorf("column wrap: %v %v %v", c1.Rect(), c2.Rect(), c3.Rect())
	}
}

func overflowToolbar(t *testing.T, width int) (*Toolbar, []*Button, *Root, *[]string) {
	t.Helper()
	clicks := &[]string{}
	var bs []*Button
	var ws []Widget
	for i, name := range []string{"Cut", "Copy", "Paste", "|", "Bold", "Italic"} {
		if name == "|" {
			ws = append(ws, NewSeparator())
			continue
		}
		b := NewIconButton(searchIcon, name, func() { *clicks = append(*clicks, name) })
		if i == 4 {
			b.SetDisabled(true)
		}
		bs = append(bs, b)
		ws = append(ws, b)
	}
	tb := NewToolbar(ws...)
	tb.SetOverflow(true)
	r, _ := newTestRoot(t, width, 60, Column(tb, NewSpacer()))
	r.Layout()
	return tb, bs, r, clicks
}

func TestToolbarOverflowFits(t *testing.T) {
	tb, bs, r, _ := overflowToolbar(t, 600)
	if len(tb.Overflowed()) != 0 || !tb.more.Rect().Empty() {
		t.Errorf("wide toolbar: overflowed %d, more %v", len(tb.Overflowed()), tb.more.Rect())
	}
	for _, b := range bs {
		if b.Rect().Empty() {
			t.Errorf("%s not placed", b.Label)
		}
	}
	// Natural width leaves the More button out.
	w := MeasureChild(tb, Loose(Size{Inf, Inf})).W
	tb.SetOverflow(false)
	if got := MeasureChild(tb, Loose(Size{Inf, Inf})).W; got != w {
		t.Errorf("natural width %v with overflow on, %v off", w, got)
	}
	if len(tb.Children()) != 6 {
		t.Errorf("SetOverflow(false) left %d children", len(tb.Children()))
	}
	r.Layout()
}

func TestToolbarOverflowMenu(t *testing.T) {
	// Room for the More button and about three items.
	tb0, bs0, _, _ := overflowToolbar(t, 600)
	step := bs0[1].Rect().X - bs0[0].Rect().X
	width := int(tb0.Padding.H() + 3.5*step + bs0[0].Rect().W)
	tb, bs, r, clicks := overflowToolbar(t, width)

	over := tb.Overflowed()
	if len(over) == 0 || tb.more.Rect().Empty() {
		t.Fatalf("narrow toolbar (%d px): overflowed %d, more %v", width, len(over), tb.more.Rect())
	}
	for _, w := range over {
		if !w.WidgetBase().Rect().Empty() {
			t.Errorf("overflowed %T still placed at %v", w, w.WidgetBase().Rect())
		}
	}
	if m := tb.more.Rect(); m.X+m.W > float64(width)-tb.Padding.Right+0.01 {
		t.Errorf("More button past the edge: %v", m)
	}
	// The kept items and the More button do not overlap.
	for _, b := range bs {
		if !b.Rect().Empty() && b.Rect().X+b.Rect().W > tb.more.Rect().X {
			t.Errorf("%s overlaps More: %v %v", b.Label, b.Rect(), tb.more.Rect())
		}
	}

	// Right to left: the More button is at the left end, the kept
	// items to its right.
	tb.SetDirection(DirRTL)
	r.Layout()
	for _, b := range bs {
		if !b.Rect().Empty() && b.Rect().X < tb.more.Rect().X+tb.more.Rect().W {
			t.Errorf("rtl: %s at %v, More at %v", b.Label, b.Rect(), tb.more.Rect())
		}
	}
	tb.SetDirection(DirInherit)
	r.Layout()

	tb.more.Click()
	r.Layout()
	if len(r.layers) == 0 {
		t.Fatal("More opened no menu")
	}
	m, ok := r.layers[len(r.layers)-1].Widget.(*menu)
	if !ok {
		t.Fatalf("layer is %T", r.layers[len(r.layers)-1].Widget)
	}
	var labels []string
	for _, it := range m.items {
		if it.Separator {
			labels = append(labels, "|")
			continue
		}
		labels = append(labels, it.Label)
	}
	// Cut, Copy and Paste fit; the separator after them would end the
	// row, so it goes too, and is dropped from the menu's top.
	if got := strings.Join(labels, ","); got != "Bold,Italic" || len(over) != 3 {
		t.Errorf("menu %q, %d overflowed", got, len(over))
	}
	for i, it := range m.items {
		switch it.Label {
		case "Bold":
			if !it.Disabled {
				t.Errorf("disabled Bold enabled in the menu")
			}
		case "Italic":
			m.activate(i)
		}
	}
	if strings.Join(*clicks, ",") != "Italic" {
		t.Errorf("clicks %v", *clicks)
	}
}

func TestToolbarOverflowCustomItemAndChildren(t *testing.T) {
	lbl := NewLabel("Zoom 100%")
	tb := NewToolbar(NewIconButton(searchIcon, "Find", nil), lbl)
	tb.SetOverflow(true)
	tb.OverflowItem = func(w Widget) *MenuItem {
		if w == Widget(lbl) {
			return &MenuItem{Label: "Zoom"}
		}
		return nil
	}
	extra := NewIconButton(searchIcon, "Extra", nil)
	tb.Add(extra)
	tb.Insert(99, NewSeparator())
	kids := tb.Children()
	if kids[len(kids)-1] != Widget(tb.more) || kids[2] != Widget(extra) {
		t.Errorf("More button not kept last: %d children", len(kids))
	}
	tb.over = []Widget{kids[0], lbl, extra, kids[3]}
	var labels []string
	for _, it := range tb.overflowMenu() {
		labels = append(labels, it.Label)
	}
	if strings.Join(labels, ",") != "Find,Zoom,Extra" {
		t.Errorf("menu %v", labels)
	}
}

// narrowOverflowWidth returns a toolbar width with room for the More
// button and about three of overflowToolbar's items.
func narrowOverflowWidth(t *testing.T) int {
	tb, bs, _, _ := overflowToolbar(t, 600)
	step := bs[1].Rect().X - bs[0].Rect().X
	return int(tb.Padding.H() + 3.5*step + bs[0].Rect().W)
}

func TestToolbarOverflowTakesFocus(t *testing.T) {
	narrow := narrowOverflowWidth(t)
	tb, bs, r, _ := overflowToolbar(t, 600)
	italic := bs[4]
	italic.Focus()
	if r.Focus() != Widget(italic) {
		t.Fatalf("focus %T before the resize", r.Focus())
	}
	host := r.host.(*testHost)
	host.w = narrow
	r.Handle(window.ResizeEvent{Width: host.w, Height: host.h})
	r.Layout()
	if !italic.Rect().Empty() {
		t.Fatalf("Italic still placed at %v in %d px", italic.Rect(), narrow)
	}
	if r.Focus() != Widget(tb.more) {
		t.Errorf("focus on %T after its item overflowed, want the More button", r.Focus())
	}
	// A kept item keeps the focus.
	bs[0].Focus()
	r.Layout()
	if r.Focus() != Widget(bs[0]) {
		t.Errorf("focus left a kept item: %T", r.Focus())
	}
}

func TestToolbarOverflowArrowsSkipHidden(t *testing.T) {
	tb, bs, r, _ := overflowToolbar(t, narrowOverflowWidth(t))
	cut, paste, italic := bs[0], bs[2], bs[4]
	if !italic.Rect().Empty() || paste.Rect().Empty() {
		t.Fatalf("Italic %v, Paste %v", italic.Rect(), paste.Rect())
	}
	paste.Focus()
	press(r, window.KeyRight, 0)
	if r.Focus() != Widget(tb.more) {
		t.Fatalf("Right from Paste: focus %T, want the More button past the overflowed items", r.Focus())
	}
	press(r, window.KeyRight, 0)
	if r.Focus() != Widget(cut) {
		t.Errorf("Right from More: focus %T, want Cut", r.Focus())
	}
	press(r, window.KeyLeft, 0)
	if r.Focus() != Widget(tb.more) {
		t.Errorf("Left from Cut: focus %T, want More", r.Focus())
	}
}
