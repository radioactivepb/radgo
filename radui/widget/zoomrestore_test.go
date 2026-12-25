package widget

import (
	"testing"

	"git.radon.win/radon/radgo/radui/gfx"
)

// A zoom under 100% restored before the first layout is kept.
func TestZoomViewSetZoomBeforeLayout(t *testing.T) {
	for _, c := range []struct{ set, want float64 }{
		{0.25, 0.25},
		{0.01, 0.1}, // below the fit: the layout clamps it
	} {
		v := NewZoomView()
		v.SetImage(gfx.NewSurface(4000, 3000))
		v.SetZoom(c.set)
		r, h := newTestRoot(t, 400, 300, v)
		r.Paint(h.Framebuffer())
		if v.Zoom() != c.want {
			t.Errorf("SetZoom(%v) before the first layout: zoom %v, want %v", c.set, v.Zoom(), c.want)
		}
		if got := v.Center(); got != (gfx.Point{X: 2000, Y: 1500}) {
			t.Errorf("SetZoom(%v): centre %v", c.set, got)
		}
	}
}

// So is one restored while the picture is still loading, in a view that
// is already laid out.
func TestZoomViewSetZoomBeforeImage(t *testing.T) {
	v := NewZoomView()
	r, h := newTestRoot(t, 400, 300, v)
	r.Paint(h.Framebuffer())
	v.SetZoom(0.25)
	r.Paint(h.Framebuffer())
	v.SetImage(gfx.NewSurface(4000, 3000))
	r.Layout()
	if v.Zoom() != 0.25 {
		t.Errorf("zoom %v, want 0.25", v.Zoom())
	}
}
