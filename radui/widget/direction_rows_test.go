package widget

import (
	"fmt"
	"math"
	"testing"

	"git.radon.win/radon/radui-go/v2/a11y"
	"git.radon.win/radon/radui-go/v2/gfx"
	"git.radon.win/radon/radui-go/v2/text"
	"git.radon.win/radon/radui-go/v2/window"
)

// Tests for the third right-to-left slice (#27): List, Table and Tree
// rows, Slider, Calendar and DatePicker, toasts and directional icons.

// inkX returns the leftmost and rightmost columns in r (window
// coordinates, device pixels at scale 1) holding a pixel that differs
// from bg by more than a little, or -1, -1.
func inkX(fb *gfx.Surface, r gfx.Rect, bg gfx.Color) (lo, hi int) {
	lo, hi = -1, -1
	for y := int(r.Y); y < int(r.Y+r.H); y++ {
		for x := int(r.X); x < int(r.X+r.W); x++ {
			i := y*fb.Stride + x*4
			d := 0
			for k, v := range []uint8{bg.R, bg.G, bg.B} {
				d = max(d, absInt(int(fb.Pix[i+k])-int(v)))
			}
			if d > 60 {
				if lo < 0 || x < lo {
					lo = x
				}
				hi = max(hi, x)
			}
		}
	}
	return lo, hi
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// mirrorDiff counts the pixels of a, flipped left to right, that differ
// from b by more than tol in any channel.
func mirrorDiff(a, b *gfx.Surface, tol int) (n int, first string) {
	for y := 0; y < a.H; y++ {
		for x := 0; x < a.W; x++ {
			i, j := y*a.Stride+x*4, y*b.Stride+(b.W-1-x)*4
			for k := 0; k < 4; k++ {
				if absInt(int(a.Pix[i+k])-int(b.Pix[j+k])) > tol {
					if n == 0 {
						first = fmt.Sprintf("(%d,%d)", x, y)
					}
					n++
					break
				}
			}
		}
	}
	return
}

func frameOf(r *Root, h *testHost) *gfx.Surface {
	r.Layout()
	fb := h.Framebuffer()
	r.Paint(fb)
	out := gfx.NewSurface(fb.W, fb.H)
	copy(out.Pix, fb.Pix)
	return out
}

func TestListRTL(t *testing.T) {
	l := NewList(20, func(i int) string { return fmt.Sprint("row ", i) })
	l.Grow = 1
	r, h := newTestRoot(t, 300, 200, Column(l))
	// The row less the scroll bar strips at both sides.
	row := func() gfx.Rect {
		wr := l.WindowRect()
		return gfx.Rect{X: wr.X + 12, Y: wr.Y + 2, W: wr.W - 24, H: l.rowH() - 4}
	}
	bg := r.theme.Field
	lo, hi := inkX(frameOf(r, h), row(), bg)
	if lo < 0 || hi > 150 {
		t.Fatalf("ltr row text at x %d..%d, want it at the left", lo, hi)
	}
	r.SetDirection(DirRTL)
	rlo, rhi := inkX(frameOf(r, h), row(), bg)
	pad := r.theme.Padding
	if rlo < 150 || math.Abs(float64(rhi+1)-(l.WindowRect().X+l.rect.W-pad)) > 2 {
		t.Errorf("rtl row text at x %d..%d, want it to end at %v", rlo, rhi, l.WindowRect().X+l.rect.W-pad)
	}
	// The cached layouts follow the direction back.
	r.SetDirection(DirLTR)
	if lo2, hi2 := inkX(frameOf(r, h), row(), bg); lo2 != lo || hi2 != hi {
		t.Errorf("back to ltr: row text at x %d..%d, want %d..%d", lo2, hi2, lo, hi)
	}

	// Row widgets mirror themselves.
	var a, b *Spacer
	wl := NewList(5, nil)
	wl.Row = func(i int, reuse Widget) Widget {
		a, b = box(20, 10), box(30, 10)
		return Row(a, b)
	}
	wl.Grow = 1
	r2, _ := newTestRoot(t, 300, 200, Column(wl))
	r2.SetDirection(DirRTL)
	r2.Layout()
	if wr := b.WindowRect(); wr.X > a.WindowRect().X {
		t.Errorf("rtl row widget: second child at %v, first at %v; want the first at the right", wr.X, a.WindowRect().X)
	}
}

func newRTLTable(t *testing.T) (*Root, *testHost, *Table) {
	cols := []TableColumn{{Title: "Name", Width: 120}, {Title: "Size", Width: 80}, {Title: "Kind"}}
	tb := NewTable(cols, 30, func(row, col int) string { return fmt.Sprint("c", row, col) })
	tb.Grow = 1
	r, h := newTestRoot(t, 400, 300, Column(tb))
	return r, h, tb
}

func TestTableRTL(t *testing.T) {
	r, h, tb := newRTLTable(t)
	hh := tb.headerH()
	var ltr []gfx.Rect
	for i := range tb.Columns {
		ltr = append(ltr, tb.colRect(i, hh))
	}
	bg := r.theme.Field
	org := tb.WindowRect()
	cell0 := gfx.Rect{X: org.X + ltr[0].X + 1, Y: org.Y + hh + 4, W: ltr[0].W - 2, H: tb.list.rowH() - 8}
	llo, _ := inkX(frameOf(r, h), cell0, bg)

	r.SetDirection(DirRTL)
	r.Layout()
	W := tb.rect.W
	for i := range tb.Columns {
		if got, want := tb.colRect(i, hh), mirrorX(ltr[i], W); got != want {
			t.Errorf("rtl column %d = %+v, want %+v", i, got, want)
		}
		c := tb.colRect(i, hh)
		if got := tb.colAt(c.X + c.W/2); got != i {
			t.Errorf("rtl colAt(column %d centre) = %d", i, got)
		}
		if got := tb.edgeAt(c.X); got != i && i < len(tb.Columns)-1 {
			t.Errorf("rtl edgeAt(column %d left edge) = %d", i, got)
		}
	}
	// The first column's cell text starts at its right.
	c0 := tb.colRect(0, hh)
	cell0 = gfx.Rect{X: org.X + c0.X + 1, Y: org.Y + hh + 4, W: c0.W - 2, H: tb.list.rowH() - 8}
	_, rhi := inkX(frameOf(r, h), cell0, bg)
	if want := org.X + c0.X + c0.W - r.theme.Padding; math.Abs(float64(rhi+1)-want) > 2 || llo < 0 {
		t.Errorf("rtl first cell ends at %d, want %v (ltr started at %d)", rhi+1, want, llo)
	}

	// The header's accessibility nodes follow the columns.
	tree := r.AccessTree("rtl")
	tn := find(tree, a11y.RoleTable, "")
	if tn == nil || len(tn.Children) < len(tb.Columns) {
		t.Fatalf("table node %+v\n%s", tn, dump(tree))
	}
	for i := range tb.Columns {
		want := tb.colRect(i, hh)
		want.X += org.X
		want.Y += org.Y
		if got := tree.Nodes[tn.Children[i]].Bounds; got != want {
			t.Errorf("rtl header %d a11y bounds %+v, want %+v", i, got, want)
		}
	}

	// Dragging the first column's end edge (its left one) to the left
	// widens it.
	x := org.X + c0.X
	y := org.Y + hh/2
	move(r, x, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: x, Y: y})
	move(r, x-30, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: x - 30, Y: y})
	if got := tb.Columns[0].Width; got != 150 {
		t.Errorf("rtl drag of the first column's edge 30 px left: width %v, want 150", got)
	}
}

func TestTreeRTL(t *testing.T) {
	kids := map[string][]string{"a": {"a1", "a2"}, "b": {"b1"}}
	tr := NewTree([]string{"a", "b"}, func(n string) []string { return kids[n] }, func(n string) string { return "" })
	tr.Grow = 1
	r, h := newTestRoot(t, 300, 200, Column(tr))
	ltr := frameOf(r, h)
	r.SetDirection(DirRTL)
	rtl := frameOf(r, h)
	// Blank labels: the rows are the mirror image (the arrows point
	// toward the end, and the scroll bar is off).
	if n, at := mirrorDiff(ltr, rtl, 8); n > 0 {
		t.Errorf("rtl tree is not the mirror image: %d pixels differ, first at %s", n, at)
	}

	// A click on the mirrored arrow expands; Left expands, Right
	// collapses and then goes to the parent.
	org := tr.WindowRect()
	x0 := r.theme.Padding*0.5 + 9
	click(r, org.X+tr.rect.W-x0, org.Y+tr.rowH()/2)
	if !tr.Expanded("a") {
		t.Fatal("click on the rtl arrow did not expand")
	}
	tr.Focus()
	tr.cursor = 1 // a1
	press(r, window.KeyRight, 0)
	if tr.cursor != 0 {
		t.Errorf("rtl Right from a child: cursor %d, want the parent", tr.cursor)
	}
	press(r, window.KeyRight, 0)
	if tr.Expanded("a") {
		t.Error("rtl Right did not collapse")
	}
	press(r, window.KeyLeft, 0)
	if !tr.Expanded("a") {
		t.Error("rtl Left did not expand")
	}

	// Labels sit at the right.
	tl := NewTree([]string{"node"}, func(string) []string { return nil }, func(n string) string { return n })
	tl.Grow = 1
	r2, h2 := newTestRoot(t, 300, 200, Column(tl))
	r2.SetDirection(DirRTL)
	wr := tl.WindowRect()
	_, hi := inkX(frameOf(r2, h2), gfx.Rect{X: wr.X + 2, Y: wr.Y + 3, W: wr.W - 4, H: tl.rowH() - 6}, r2.theme.Field)
	if want := wr.X + wr.W - r2.theme.Padding*0.5 - 18; math.Abs(float64(hi+1)-want) > 2 {
		t.Errorf("rtl tree label ends at %d, want %v", hi+1, want)
	}
}

func TestSliderRTL(t *testing.T) {
	s := NewSlider(0, 100, 30, nil)
	s.Grow = 1
	r, h := newTestRoot(t, 300, 60, Row(s).WithPadding(Pad(10)))
	ltr := frameOf(r, h)
	lx := s.knobX()
	r.SetDirection(DirRTL)
	rtl := frameOf(r, h)
	if got, want := s.knobX(), s.rect.W-lx; math.Abs(got-want) > 1e-9 {
		t.Errorf("rtl knob at %v, want %v", got, want)
	}
	if n, at := mirrorDiff(ltr, rtl, 8); n > 0 {
		t.Errorf("rtl slider is not the mirror image: %d pixels differ, first at %s", n, at)
	}
	// A click near the right end picks near Min; Left raises.
	org := s.WindowRect()
	click(r, org.X+org.W-knobR, org.Y+org.H/2)
	if s.Value() > 1 {
		t.Errorf("rtl click at the right end: value %v, want about Min", s.Value())
	}
	s.SetValue(50)
	s.Focus()
	press(r, window.KeyLeft, 0)
	if s.Value() != 51 {
		t.Errorf("rtl Left: value %v, want 51", s.Value())
	}
	press(r, window.KeyUp, 0)
	if s.Value() != 52 {
		t.Errorf("rtl Up: value %v, want 52", s.Value())
	}
	// A slider pinned left to right (a media position) is not mirrored.
	s.SetDirection(DirLTR)
	r.Layout()
	s.SetValue(30)
	if got := s.knobX(); got != lx {
		t.Errorf("pinned ltr knob at %v, want %v", got, lx)
	}
}

func TestDatePickerRTL(t *testing.T) {
	dp := NewDatePicker(date(2026, 12, 8), nil)
	r, h := newTestRoot(t, 400, 400, Column(dp).WithAlign(AlignStart).WithPadding(Pad(10)))
	dp.Open()
	r.Layout()
	ltrGap := dp.Calendar().WindowRect().X - dp.WindowRect().X
	dp.close()
	r.SetDirection(DirRTL)
	fb := frameOf(r, h)
	wr := dp.WindowRect()
	// The icon is at the left, the date at the right.
	th := r.theme
	icon := gfx.Rect{X: wr.X + th.Padding, Y: wr.Y + 4, W: 14, H: wr.H - 8}
	if lo, _ := inkX(fb, icon, th.Control); lo < 0 {
		t.Error("rtl date picker: no icon at the left")
	}
	// Between the icon and the date (laid out from the right) is blank;
	// left to right the date would be drawn there.
	if lo, _ := inkX(fb, gfx.Rect{X: wr.X + th.Padding + 17, Y: wr.Y + 4, W: 6, H: wr.H - 8}, th.Control); lo >= 0 {
		t.Errorf("rtl date picker: ink at x %d right of the icon, want the date at the right", lo)
	}
	_, hi := inkX(fb, gfx.Rect{X: wr.X + wr.W/2, Y: wr.Y + 4, W: wr.W/2 - 2, H: wr.H - 8}, th.Control)
	if want := wr.X + wr.W - th.Padding; math.Abs(float64(hi+1)-want) > 2 {
		t.Errorf("rtl date ends at %d, want %v", hi+1, want)
	}
	// The calendar hangs from the right edge, mirrored.
	dp.Open()
	r.Layout()
	cal := dp.Calendar()
	cr := cal.WindowRect()
	if !cal.rtl() || cal.cellRect(0).X <= cal.cellRect(6).X {
		t.Errorf("rtl date picker's calendar not mirrored (rtl %v)", cal.rtl())
	}
	if want := wr.X + wr.W - ltrGap; math.Abs((cr.X+cr.W)-want) > 1 {
		t.Errorf("rtl calendar at %+v, want its right edge at %v", cr, want)
	}
}

func TestToastRTL(t *testing.T) {
	r, _ := newTestRoot(t, 500, 300, Column(box(10, 10)))
	r.ShowToast(Toast{Text: "Saved", Action: "Undo", Duration: -1})
	r.Layout()
	card := r.toasts.Children()[0].(*toastCard)
	kids := card.Children()
	var ltr []gfx.Rect
	for _, k := range kids {
		ltr = append(ltr, k.WidgetBase().Rect())
	}
	r.SetDirection(DirRTL)
	r.Layout()
	for i, k := range kids {
		if got, want := k.WidgetBase().Rect(), mirrorX(ltr[i], card.rect.W); math.Abs(got.X-want.X) > 1e-9 || got.W != want.W {
			t.Errorf("rtl toast child %d at %+v, want %+v", i, got, want)
		}
	}
	if cr := card.WindowRect(); math.Abs(cr.X+cr.W/2-250) > 0.5 {
		t.Errorf("rtl toast at %+v, want it centred", cr)
	}
}

// DirectionalIcon picks the variant for the direction of the widget it
// is painted in, also inside a subtree pinned to the other direction.
func TestDirectionalIcon(t *testing.T) {
	var got []string
	mk := func(name string) Icon {
		return func(p *Painter, r gfx.Rect, c gfx.Color) { got = append(got, name) }
	}
	ic := DirectionalIcon(mk("ltr"), mk("rtl"))
	a := NewIconButton(ic, "Back", nil)
	b := NewIconButton(ic, "Back", nil)
	pinned := Row(b)
	r, h := newTestRoot(t, 300, 100, Row(a, pinned))
	frameOf(r, h)
	if fmt.Sprint(got) != "[ltr ltr]" {
		t.Errorf("ltr: drew %v", got)
	}
	got = nil
	r.SetDirection(DirRTL)
	pinned.SetDirection(DirLTR)
	frameOf(r, h)
	if fmt.Sprint(got) != "[rtl ltr]" {
		t.Errorf("rtl with a pinned ltr row: drew %v", got)
	}
	// A popup takes its opener's direction.
	got = nil
	r.PopupMenu([]*MenuItem{{Label: "Back", Icon: ic}}, gfx.Point{X: 50, Y: 20}, nil)
	frameOf(r, h)
	if len(got) < 2 || got[len(got)-1] != "rtl" {
		t.Errorf("rtl menu: drew %v", got)
	}
	// A Painter made by hand reports left to right.
	if d := (&Painter{}).Direction(); d != DirLTR {
		t.Errorf("zero Painter direction %v", d)
	}
}

// Table cells and titles keep an explicit alignment: AlignEnd means the
// left edge in a right-to-left table, AlignRight stays right.
func TestTableAlignRTL(t *testing.T) {
	r, _, tb := newRTLTable(t)
	r.SetDirection(DirRTL)
	r.Layout()
	if got := tb.visualAlign(text.AlignEnd); got != text.AlignLeft {
		t.Errorf("rtl AlignEnd -> %v", got)
	}
	if got := tb.visualAlign(text.AlignRight); got != text.AlignRight {
		t.Errorf("rtl AlignRight -> %v", got)
	}
}

// A DirectionalIcon with one side nil draws the other in both
// directions, and with both nil draws nothing, instead of panicking.
func TestDirectionalIconNil(t *testing.T) {
	var got []string
	one := DirectionalIcon(nil, func(p *Painter, r gfx.Rect, c gfx.Color) { got = append(got, "rtl") })
	none := DirectionalIcon(nil, nil)
	r, h := newTestRoot(t, 300, 100, Row(NewIconButton(one, "a", nil), NewIconButton(none, "b", nil)))
	frameOf(r, h)
	r.SetDirection(DirRTL)
	frameOf(r, h)
	if fmt.Sprint(got) != "[rtl rtl]" {
		t.Errorf("drew %v", got)
	}
}
