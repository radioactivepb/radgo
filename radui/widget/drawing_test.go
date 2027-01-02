package widget_test

import (
	"image/color"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
)

// A Drawing has its natural size, is told what it got, cuts off what is
// drawn outside, and is drawn again after Invalidate.
func TestDrawing(t *testing.T) {
	red := gfx.RGB(200, 0, 0)
	var got gfx.Rect
	d := widget.NewDrawing(40, 30, func(p *widget.Painter, r gfx.Rect) {
		got = r
		p.Fill(gfx.Rect{X: -50, Y: -50, W: 500, H: 500}, red)
	})
	d.AlignSelf = widget.AlignStart
	h := widgettest.New(t, widget.Padded(widget.Pad(20), widget.Column(d)), &widgettest.Options{Width: 200, Height: 100})
	if got != (gfx.Rect{W: 40, H: 30}) {
		t.Errorf("Draw got %v, want 40 by 30 at the origin", got)
	}
	want := color.RGBA{200, 0, 0, 255}
	if c := h.Pixel(21, 21); c != want {
		t.Errorf("inside: %v", c)
	}
	for _, p := range [][2]float64{{19, 35}, {61, 35}, {40, 19}, {40, 51}} {
		if c := h.Pixel(p[0], p[1]); c == want {
			t.Errorf("drawn outside its bounds at %v", p)
		}
	}
	red, want = gfx.RGB(0, 100, 0), color.RGBA{0, 100, 0, 255}
	d.Invalidate()
	h.Frame()
	if c := h.Pixel(21, 21); c != want {
		t.Errorf("after Invalidate: %v", c)
	}
}

func TestDrawingAccess(t *testing.T) {
	plain := widget.NewDrawing(10, 10, nil)
	named := widget.NewDrawing(10, 10, nil)
	named.Label = "Battery at half"
	h := widgettest.New(t, widget.Column(plain, named), nil)
	if e := h.Find(a11y.RoleImage, "Battery at half"); !e.Exists() {
		t.Error("the named drawing is not in the tree")
	}
	if n := len(h.FindAll(a11y.RoleImage, "")); n != 1 {
		t.Errorf("%d images in the tree, want the named one alone", n)
	}
}

func TestDrawingZero(t *testing.T) {
	var d widget.Drawing
	widgettest.New(t, widget.Column(&d), nil)
}
