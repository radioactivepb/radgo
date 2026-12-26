package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A Flex draws no border unless given a colour; the width is the
// theme's unless set (#630).
func TestFlexBorder(t *testing.T) {
	red, green := gfx.RGB(200, 0, 0), gfx.RGB(0, 160, 0)
	card := Column(box(20, 20))
	card.Background = green
	card.Padding = Insets{Left: 10, Top: 10, Right: 10, Bottom: 10}
	r, h := newTestRoot(t, 100, 80, card)
	th := r.theme
	// check looks at the pixels at depth d from the left edge.
	check := func(what string, d float64, want gfx.Color) {
		t.Helper()
		card.Invalidate()
		fb := frameOf(r, h)
		o := card.WindowRect()
		if c := pixelAt(fb, o.X+d, o.Y+o.H/2); colorDist(c, want) > 6 {
			t.Errorf("%s: pixel %v in from the edge is %v, want %v", what, d, c, want)
		}
	}
	check("no border colour", 0, green)
	card.BorderWidth = 4
	check("a width alone", 0, green)

	card.BorderColor = red
	check("4 wide", 0, red)
	check("4 wide", 3, red)
	check("4 wide", 5, green)

	card.BorderWidth = 0
	check("the theme's width", 0, red)
	check("the theme's width", th.BorderWidth+1, green)
}

// A border thicker than its container stays inside it.
func TestFlexBorderSqueezed(t *testing.T) {
	red := gfx.RGB(200, 0, 0)
	line := Row()
	line.BorderColor, line.BorderWidth = red, 10
	r, h := newTestRoot(t, 100, 80, Column(box(10, 20), WithSize(line, 50, 2), box(10, 20)))
	th := r.theme
	fb := frameOf(r, h)
	o := line.WindowRect()
	for _, y := range []float64{o.Y - 3, o.Y + o.H + 3} {
		if c := pixelAt(fb, o.X+20, y); colorDist(c, th.Window) > 6 {
			t.Errorf("pixel at %v, outside %v, is %v, want the window's %v", y, o, c, th.Window)
		}
	}
}

// A Banner, which paints itself, draws the border it gets through Flex.
func TestBannerBorder(t *testing.T) {
	red := gfx.RGB(200, 0, 0)
	b := NewBanner(BannerInfo, "Saved.")
	r, h := newTestRoot(t, 200, 80, Column(b))
	middleTop := func() gfx.Color {
		b.Invalidate()
		fb := frameOf(r, h)
		o := b.WindowRect()
		return pixelAt(fb, o.X+o.W/2, o.Y)
	}
	if c := middleTop(); colorDist(c, red) < 50 {
		t.Fatalf("top edge without a border is %v", c)
	}
	b.BorderColor, b.BorderWidth = red, 2
	if c := middleTop(); colorDist(c, red) > 6 {
		t.Errorf("top edge is %v, want the border's %v", c, red)
	}
}
