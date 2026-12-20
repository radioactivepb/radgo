package widget

import (
	"math"
	"testing"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
)

// Radui-go issue #177: an a11y SetValue of NaN was stored in
// SplitView.Ratio (clamp passes NaN through).
func TestSplitViewSetValueNaN(t *testing.T) {
	sv := NewSplitView(Horizontal, NewLabel("a"), NewLabel("b"))
	newTestRoot(t, 400, 200, sv)
	before := sv.Ratio
	sv.handle.AccessRequest(-1, a11y.Request{Kind: a11y.SetValue, Number: math.NaN()})
	if math.IsNaN(sv.Ratio) || sv.Ratio != before {
		t.Fatalf("Ratio = %v after SetValue NaN, want %v", sv.Ratio, before)
	}
}

// Radui-go issue #177: an a11y SetValue of NaN on the colour plane, hue
// or opacity strip was stored in the ColorPicker's HSV.
func TestColorPickerSetValueNaN(t *testing.T) {
	p := NewColorPicker(gfx.Color{R: 1, A: 1}, nil)
	newTestRoot(t, 400, 400, p)
	want := p.hsv
	nan := a11y.Request{Kind: a11y.SetValue, Number: math.NaN()}
	p.plane.AccessRequest(-1, nan)
	p.hue.AccessRequest(-1, nan)
	p.alpha.AccessRequest(-1, nan)
	if p.hsv != want {
		t.Fatalf("hsv = %+v after SetValue NaN, want %+v", p.hsv, want)
	}
	// A NaN component reaching setHSV another way keeps the current one.
	h := want
	h.S, h.V, h.Alpha = math.NaN(), math.NaN(), math.NaN()
	p.setHSV(h, true)
	if p.hsv != want {
		t.Fatalf("hsv = %+v after setHSV with NaN, want %+v", p.hsv, want)
	}
}
