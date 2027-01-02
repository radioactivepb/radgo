package widget_test

import (
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// An upright slider has Min at the bottom, in either direction of text,
// follows the pointer up and down, and takes the same keys.
func TestSliderVertical(t *testing.T) {
	for _, dir := range []widget.Direction{widget.DirLTR, widget.DirRTL} {
		var told float64
		s := widget.NewSlider(0, 100, 50, func(v float64) { told = v })
		s.Axis = widget.Vertical
		s.Label = "Bass"
		row := widget.Row(s)
		h := widgettest.New(t, row, &widgettest.Options{Width: 100, Height: 216})
		h.Root().SetDirection(dir)
		h.Frame()
		e := h.Find(a11y.RoleSlider, "Bass")
		if !e.Has(a11y.Vertical) || e.Has(a11y.Horizontal) {
			t.Errorf("states %v: want vertical", e.Node().States)
		}
		b := e.Bounds()
		if b.H < 200 || b.W > 40 {
			t.Fatalf("bounds %v: want narrow and as tall as the row", b)
		}
		x := b.X + b.W/2
		h.Click(x, b.Y+2)
		if s.Value() != 100 || told != 100 {
			t.Errorf("dir %v: click at the top: %v (told %v), want 100", dir, s.Value(), told)
		}
		h.Click(x, b.Y+b.H-2)
		if s.Value() != 0 {
			t.Errorf("dir %v: click at the bottom: %v, want 0", dir, s.Value())
		}
		// Drag from the knob, at the bottom, to a quarter from the top.
		h.Drag(x, b.Y+b.H-8, x, b.Y+8+(b.H-16)/4, 8)
		if v := s.Value(); v < 74 || v > 76 {
			t.Errorf("dir %v: dragged to %v, want 75", dir, v)
		}
		e.Focus()
		for _, k := range []struct {
			key  window.Key
			want float64
		}{{window.KeyHome, 0}, {window.KeyUp, 1}, {window.KeyPageUp, 11}, {window.KeyDown, 10}, {window.KeyEnd, 100}, {window.KeyPageDown, 90}} {
			h.Press(k.key, 0)
			if s.Value() != k.want {
				t.Errorf("dir %v: after %v: %v, want %v", dir, k.key, s.Value(), k.want)
			}
		}
		e.Do(a11y.Increment)
		if s.Value() != 91 {
			t.Errorf("Increment: %v", s.Value())
		}
	}
}

// The knob and the filled part are drawn from the bottom up.
func TestSliderVerticalPaint(t *testing.T) {
	s := widget.NewSlider(0, 1, 0.25, nil)
	s.Axis = widget.Vertical
	h := widgettest.New(t, widget.Row(s), &widgettest.Options{Width: 60, Height: 200})
	th := s.Theme()
	x := s.Rect().X + s.Rect().W/2
	accent := func(y float64) bool {
		c := h.Pixel(x, y)
		return c.R == th.Accent.R && c.G == th.Accent.G && c.B == th.Accent.B
	}
	if !accent(180) || accent(60) {
		t.Errorf("at 0.25 the track is filled at the bottom only: low %v, high %v", accent(180), accent(60))
	}
}
