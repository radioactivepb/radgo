package widget

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestBadgeText(t *testing.T) {
	b := NewCountBadge(7)
	for _, c := range []struct {
		n, max int
		want   string
	}{
		{7, 0, "7"}, {99, 0, "99"}, {100, 0, "99+"}, {0, 0, ""}, {-3, 0, ""},
		{10, 9, "9+"}, {9, 9, "9"}, {1000, -1, "99+"},
	} {
		b.Max = c.max
		b.SetCount(c.n)
		if got := b.Text(); got != c.want {
			t.Errorf("count %d max %d: %q, want %q", c.n, c.max, got, c.want)
		}
	}
	b.SetText("New")
	if b.Text() != "New" || b.Count() != 0 {
		t.Errorf("after SetText: %q count %d", b.Text(), b.Count())
	}
	var zero Badge
	if zero.Text() != "" || zero.Count() != 0 {
		t.Errorf("zero badge: %q %d", zero.Text(), zero.Count())
	}
}

func TestBadgeLayout(t *testing.T) {
	count := NewCountBadge(3)
	word := NewBadge("Beta")
	dot := &Badge{Kind: BadgeDanger, Dot: true}
	row := Row(NewButton("Inbox", nil), count, word, dot)
	r, h := newTestRoot(t, 300, 60, Column(row))
	th := r.theme

	// Natural sizes: a count is a circle at least, a word wider.
	cs := MeasureChild(count, Constraints{MaxW: Inf, MaxH: Inf})
	ws := MeasureChild(word, Constraints{MaxW: Inf, MaxH: Inf})
	if cs.W < cs.H || cs.H < 10 || cs.H > th.ControlHeight {
		t.Errorf("count badge %+v", cs)
	}
	if ws.W <= cs.W || ws.H != cs.H {
		t.Errorf("word badge %+v next to count %+v", ws, cs)
	}
	if ds := MeasureChild(dot, Constraints{MaxW: Inf, MaxH: Inf}); ds != (Size{8, 8}) {
		t.Errorf("dot %+v", ds)
	}

	// Stretched by the row, the pill keeps its height, centred.
	r.Layout()
	if count.rect.H <= cs.H {
		t.Fatalf("row did not stretch the badge: %+v", count.rect)
	}
	pr := count.pillRect()
	if pr.H != cs.H || math.Abs(pr.Y-(count.rect.H-cs.H)/2) > 0.01 {
		t.Errorf("pill %+v in %+v", pr, count.rect)
	}
	fb := frameOf(r, h)
	wr := count.WindowRect()
	at := func(x, y float64) gfx.Color { return pixelAt(fb, x, y) }
	// The pill's left edge, mid height, is the accent colour; above the
	// pill is the window.
	if c := at(wr.X+2, wr.Y+wr.H/2); colorDist(c, th.Accent) > 40 {
		t.Errorf("pill edge %v, want accent %v", c, th.Accent)
	}
	if c := at(wr.X+wr.W/2, wr.Y+1); colorDist(c, th.Window) > 10 {
		t.Errorf("above the pill %v, want window %v", c, th.Window)
	}

	// A count of 0 shows nothing and measures 0 by 0.
	count.SetCount(0)
	if s := MeasureChild(count, Constraints{MaxW: Inf, MaxH: Inf}); s != (Size{}) {
		t.Errorf("zero count measures %+v", s)
	}
	r.Layout()
	fb = frameOf(r, h)
	wr = count.WindowRect()
	if lo, _ := inkX(fb, gfx.Rect{X: wr.X, Y: wr.Y, W: max(wr.W, 1), H: wr.H}, th.Window); lo >= 0 {
		t.Errorf("zero count badge painted at x %d", lo)
	}

	// Right to left, a wide badge sits at the right of its rectangle.
	wide := WithSize(NewBadge("x"), 80, 0)
	r2, _ := newTestRoot(t, 200, 40, Column(Row(wide)))
	r2.SetDirection(DirRTL)
	r2.Layout()
	if pr := wide.pillRect(); math.Abs(pr.X+pr.W-80) > 0.01 {
		t.Errorf("rtl pill %+v, want it at the right of 80", pr)
	}
}

// pixelAt returns the opaque colour of fb (premultiplied B, G, R, A) at
// device pixel (x, y).
func pixelAt(fb *gfx.Surface, x, y float64) gfx.Color {
	i := int(y)*fb.Stride + int(x)*4
	return gfx.Color{R: fb.Pix[i+2], G: fb.Pix[i+1], B: fb.Pix[i], A: 255}
}

func colorDist(a, b gfx.Color) int {
	return max(absInt(int(a.R)-int(b.R)), absInt(int(a.G)-int(b.G)), absInt(int(a.B)-int(b.B)))
}

func TestBadgeAccess(t *testing.T) {
	b := NewCountBadge(120)
	unread := NewCountBadge(2)
	unread.SetLabel("2 unread messages")
	r, _ := newTestRoot(t, 300, 60, Row(b, unread))
	tree := r.AccessTree("w")
	if find(tree, a11y.RoleLabel, "99+") == nil || find(tree, a11y.RoleLabel, "2 unread messages") == nil {
		t.Errorf("badge nodes missing:\n%s", dump(tree))
	}
	if r.Focus() != nil {
		press(r, window.KeyTab, 0)
	}
	if r.Focus() != nil {
		t.Errorf("a badge took the focus: %T", r.Focus())
	}
}

// chipRoot shows chips in a row, each at its natural size.
func chipRoot(t *testing.T, chips ...Widget) *Root {
	r, _ := newTestRoot(t, 400, 80, Column(Row(chips...).WithAlign(AlignStart)))
	return r
}

// clickIn clicks the centre of r, a rectangle in w's coordinates.
func clickIn(root *Root, w Widget, r gfx.Rect) {
	x, y := centre(w, r)
	click(root, x, y)
}

// centre returns the window coordinates of the centre of r, a rectangle
// in w's coordinates.
func centre(w Widget, r gfx.Rect) (float64, float64) {
	o := w.WidgetBase().WindowRect()
	return o.X + r.X + r.W/2, o.Y + r.Y + r.H/2
}

func TestChipClickAndRemove(t *testing.T) {
	var clicks, removes int
	var sel []bool
	tag := NewChip("urgent")
	tag.OnRemove = func() { removes++ }
	file := NewChip("report.pdf")
	file.OnClick = func() { clicks++ }
	file.OnRemove = func() { removes += 10 }
	filter := NewChip("Images")
	filter.Selectable = true
	filter.OnSelect = func(on bool) { sel = append(sel, on) }
	r := chipRoot(t, tag, file, filter)

	// Remove button and body are told apart.
	clickIn(r, tag, tag.removeRect())
	if removes != 1 {
		t.Fatalf("remove click: removes %d", removes)
	}
	x, y := centre(file, file.Bounds())
	click(r, file.WindowRect().X+12, y)
	if clicks != 1 || removes != 1 {
		t.Errorf("body click: clicks %d removes %d", clicks, removes)
	}
	// A press on the cross released on the body does nothing, and the
	// other way round.
	rx, ry := centre(file, file.removeRect())
	move(r, rx, ry)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: rx, Y: ry})
	move(r, file.WindowRect().X+12, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: file.WindowRect().X + 12, Y: y})
	if clicks != 1 || removes != 1 {
		t.Errorf("drag off the cross: clicks %d removes %d", clicks, removes)
	}
	_ = x

	// Filter chips toggle.
	clickIn(r, filter, filter.Bounds())
	clickIn(r, filter, filter.Bounds())
	if len(sel) != 2 || !sel[0] || sel[1] || filter.Selected() {
		t.Errorf("toggles %v selected %v", sel, filter.Selected())
	}
	filter.SetSelected(true)
	if len(sel) != 2 || !filter.Selected() {
		t.Errorf("SetSelected called OnSelect or did not select: %v", sel)
	}

	// Keyboard: Space and Enter act on release; Delete and Backspace
	// remove.
	file.Focus()
	r.Handle(window.KeyEvent{Key: window.KeySpace, Pressed: true})
	if clicks != 1 || !file.keyDown {
		t.Errorf("space press: clicks %d keyDown %v", clicks, file.keyDown)
	}
	r.Handle(window.KeyEvent{Key: window.KeySpace})
	press(r, window.KeyEnter, 0)
	press(r, window.KeyDelete, 0)
	press(r, window.KeyBackspace, 0)
	if clicks != 3 || removes != 21 {
		t.Errorf("keys: clicks %d removes %d", clicks, removes)
	}
	// Ctrl+Backspace is not the chip's.
	press(r, window.KeyBackspace, window.ModCtrl)
	if removes != 21 {
		t.Errorf("ctrl+backspace removed: %d", removes)
	}

	// Disabled chips do nothing.
	file.SetDisabled(true)
	click(r, file.WindowRect().X+12, y)
	click(r, rx, ry)
	if clicks != 3 || removes != 21 {
		t.Errorf("disabled: clicks %d removes %d", clicks, removes)
	}
}

func TestChipLayoutRTL(t *testing.T) {
	c := NewChip("label")
	c.Icon = closeIcon // any icon
	c.OnRemove = func() {}
	plain := NewChip("label")
	r, h := newTestRoot(t, 400, 80, Column(Row(c, plain).WithAlign(AlignStart)))
	th := r.theme
	// The remove button and icon add to the width.
	if c.rect.W <= plain.rect.W+chipIcon+chipRemove {
		t.Errorf("chip with icon and remove %v wide, plain %v", c.rect.W, plain.rect.W)
	}
	if c.rect.H != th.ControlHeight-6 {
		t.Errorf("chip height %v, want %v", c.rect.H, th.ControlHeight-6)
	}
	ltrRemove := c.removeRect()
	if ltrRemove.X+ltrRemove.W > c.rect.W || ltrRemove.X < c.rect.W/2 {
		t.Errorf("ltr remove %+v in a chip %v wide", ltrRemove, c.rect.W)
	}
	fb := frameOf(r, h)
	wr := c.WindowRect()
	// The icon's ink is near the start.
	iconBand := gfx.Rect{X: wr.X, Y: wr.Y + 4, W: c.pad() + chipIcon, H: wr.H - 8}
	lo, _ := inkX(fb, iconBand, th.Control)
	if lo < 0 || float64(lo) > wr.X+c.pad()+4 {
		t.Errorf("ltr icon ink at %d, chip at %v", lo, wr.X)
	}

	r.SetDirection(DirRTL)
	r.Layout()
	if got, want := c.removeRect(), mirrorX(ltrRemove, c.rect.W); got != want {
		t.Errorf("rtl remove %+v, want %+v", got, want)
	}
	// The chip itself starts at the right.
	if wr := c.WindowRect(); wr.X+wr.W < 390 {
		t.Errorf("rtl chip at %+v, want at the right", wr)
	}
	fb = frameOf(r, h)
	wr = c.WindowRect()
	iconBand = gfx.Rect{X: wr.X + wr.W - c.pad() - chipIcon, Y: wr.Y + 4, W: c.pad() + chipIcon, H: wr.H - 8}
	if _, hi := inkX(fb, iconBand, th.Control); hi < 0 || float64(hi) < wr.X+wr.W-c.pad()-4 {
		t.Errorf("rtl icon ink ends at %d, chip ends at %v", hi, wr.X+wr.W)
	}
	// Clicks follow the mirrored cross.
	removed := false
	c.OnRemove = func() { removed = true }
	clickIn(r, c, c.removeRect())
	if !removed {
		t.Error("rtl click on the cross did not remove")
	}
}

func TestChipStretched(t *testing.T) {
	clicks := 0
	c := NewChip("tall")
	c.OnClick = func() { clicks++ }
	c.MinH = 80
	r, _ := newTestRoot(t, 300, 120, Column(Row(c)))
	r.Layout()
	if c.rect.H < 80 {
		t.Fatalf("chip not stretched: %+v", c.rect)
	}
	pr := c.ltrPill()
	if pr.H != r.theme.ControlHeight-6 {
		t.Errorf("pill %+v", pr)
	}
	wr := c.WindowRect()
	click(r, wr.X+wr.W/2, wr.Y+2) // above the pill
	if clicks != 0 {
		t.Error("a click above the pill clicked")
	}
	click(r, wr.X+wr.W/2, wr.Y+wr.H/2)
	if clicks != 1 {
		t.Errorf("a click on the pill: %d", clicks)
	}
}

func TestChipAccess(t *testing.T) {
	removed, clicked := 0, 0
	tag := NewChip("draft")
	tag.OnRemove = func() { removed++ }
	tag.RemoveLabel = "Remove draft"
	btn := NewChip("photo.jpg")
	btn.OnClick = func() { clicked++ }
	filter := NewChip("Images")
	filter.Selectable = true
	filter.SetSelected(true)
	r := chipRoot(t, tag, btn, filter)
	tree := r.AccessTree("w")
	tn := find(tree, a11y.RoleLabel, "draft")
	if tn == nil || len(tn.Children) != 1 {
		t.Fatalf("tag node %+v\n%s", tn, dump(tree))
	}
	rm := tree.Nodes[tn.Children[0]]
	if rm.Role != a11y.RoleButton || rm.Name != "Remove draft" {
		t.Errorf("remove node %+v", rm)
	}
	bn := find(tree, a11y.RoleButton, "photo.jpg")
	fn := find(tree, a11y.RoleToggleButton, "Images")
	if bn == nil || fn == nil || fn.States&a11y.Checked == 0 {
		t.Fatalf("button %+v filter %+v\n%s", bn, fn, dump(tree))
	}
	r.HandleAccess(a11y.Request{Node: rm.ID, Kind: a11y.DoAction, Action: a11y.Click})
	r.HandleAccess(a11y.Request{Node: bn.ID, Kind: a11y.DoAction, Action: a11y.Click})
	r.HandleAccess(a11y.Request{Node: fn.ID, Kind: a11y.DoAction, Action: a11y.Click})
	if removed != 1 || clicked != 1 || filter.Selected() {
		t.Errorf("requests: removed %d clicked %d selected %v", removed, clicked, filter.Selected())
	}
	// Clicking a plain tag (no OnClick) is refused; its default name.
	tag.RemoveLabel = ""
	tag.SetText("x")
	tree = r.AccessTree("w")
	if n := find(tree, a11y.RoleButton, "Remove"); n == nil {
		t.Errorf("default remove name missing\n%s", dump(tree))
	}
	if tag.AccessRequest(-1, a11y.Request{Kind: a11y.DoAction, Action: a11y.Click}) {
		t.Error("a plain chip took a click request")
	}
}

func TestChipThemes(t *testing.T) {
	// Every scheme draws a selected chip in its accent (deep enough for the text) and an unselected
	// one in its control colour.
	for _, s := range []Scheme{Light, Dark} {
		on := NewChip("on")
		on.Selectable = true
		on.SetSelected(true)
		off := NewChip("off")
		r, h := newTestRoot(t, 300, 60, Column(Row(on, off).WithAlign(AlignStart)))
		r.SetTheme(testTheme(t, s))
		fb := frameOf(r, h)
		th := r.theme
		px := func(w Widget) gfx.Color {
			wr := w.WidgetBase().WindowRect()
			return pixelAt(fb, wr.X+6, wr.Y+wr.H/2) // inside the round end, before the text
		}
		want, _ := accentLabel(th)
		if c := px(on); colorDist(c, want) > 20 {
			t.Errorf("scheme %d: selected chip %v, want %v", s, c, want)
		}
		if c := px(off); colorDist(c, th.Control) > 20 {
			t.Errorf("scheme %d: chip %v, want %v", s, c, th.Control)
		}
	}
}
