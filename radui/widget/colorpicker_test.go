package widget

import (
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
)

func TestColorPicker(t *testing.T) {
	var got []gfx.Color
	cp := NewColorPicker(gfx.RGB(255, 0, 0), func(c gfx.Color) { got = append(got, c) })
	cp.SetSwatches([]gfx.Color{gfx.RGB(0, 0, 255), gfx.RGBA(0, 128, 0, 128)})
	r, _ := newTestRoot(t, 300, 400, Column(cp).WithAlign(AlignStart).WithPadding(Pad(10)))
	snapshot(t, r, "colorpicker")
	if cp.Color() != gfx.RGB(255, 0, 0) || cp.field.Text() != "#ff0000" {
		t.Fatalf("start: %v %q", cp.Color(), cp.field.Text())
	}
	pr := cp.plane.WindowRect()
	// Bottom left is black; the hue survives.
	click(r, pr.X+1, pr.Y+pr.H-0.5)
	if c := cp.Color(); c.R > 3 || c.G > 3 || c.B > 3 {
		t.Errorf("bottom left = %v", c)
	}
	// Top right is the pure hue again.
	click(r, pr.X+pr.W-1, pr.Y)
	if c := cp.Color(); c != gfx.RGB(255, 0, 0) {
		t.Errorf("top right = %v, want red (hue kept through black)", c)
	}
	// Middle of the hue strip is cyan.
	hr := cp.hue.WindowRect()
	click(r, hr.X+hr.W/2, hr.Y+hr.H/2)
	if h := cp.HSV().H; math.Abs(h-180) > 2 {
		t.Errorf("hue at the middle = %v", h)
	}
	// Opacity: Home makes it transparent, the field shows #rrggbbaa.
	cp.alpha.Focus()
	press(r, window.KeyHome, 0)
	if c := cp.Color(); c.A != 0 || len(cp.field.Text()) != 9 {
		t.Errorf("after Home on opacity: %v %q", c, cp.field.Text())
	}
	press(r, window.KeyEnd, 0)
	// Arrow keys on the square.
	cp.plane.Focus()
	s0 := cp.HSV().S
	press(r, window.KeyLeft, window.ModShift)
	if s := cp.HSV().S; math.Abs(s-(s0-0.1)) > 1e-9 {
		t.Errorf("shift+left: saturation %v, want %v", s, s0-0.1)
	}
	// Any CSS colour in the field.
	cp.field.Focus()
	cp.field.SetText("rebeccapurple")
	if c := cp.Color(); c != gfx.RGB(0x66, 0x33, 0x99) {
		t.Errorf("typed rebeccapurple: %v", c)
	}
	cp.field.SetText("oklch(70% 0.1 200 / 50%)")
	if c := cp.Color(); c.A != 128 {
		t.Errorf("typed oklch with alpha: %v", c)
	}
	// Swatches.
	sw := cp.swatches.WindowRect()
	click(r, sw.X+5, sw.Y+5)
	if c := cp.Color(); c != gfx.RGB(0, 0, 255) {
		t.Errorf("swatch: %v", c)
	}
	if len(got) < 6 || got[len(got)-1] != gfx.RGB(0, 0, 255) {
		t.Errorf("OnChange calls: %v", got)
	}
	// No alpha: opaque, slider hidden.
	cp.SetColor(gfx.RGBA(10, 20, 30, 40))
	cp.SetAlphaEnabled(false)
	r.Layout()
	if !cp.alpha.Hidden() || cp.Color().A != 255 {
		t.Errorf("alpha disabled: hidden %v colour %v", cp.alpha.Hidden(), cp.Color())
	}
	// Accessibility: the hue slider reports degrees.
	cp.SetColor(gfx.RGB(0, 255, 0))
	tr := r.AccessTree("cp")
	n := find(tr, a11y.RoleSlider, "Hue")
	if n == nil || n.Value == nil || n.Value.Now != 120 {
		t.Fatalf("hue slider node: %+v\n%s", n, dump(tr))
	}
	r.HandleAccess(a11y.Request{Node: n.ID, Kind: a11y.SetValue, Number: 240})
	if c := cp.Color(); c != gfx.RGB(0, 0, 255) {
		t.Errorf("hue set to 240 by a11y: %v", c)
	}
}

func TestColorButton(t *testing.T) {
	var got []gfx.Color
	b := NewColorButton(gfx.RGB(0, 128, 255), func(c gfx.Color) { got = append(got, c) })
	r, _ := newTestRoot(t, 300, 400, Column(b).WithAlign(AlignStart).WithPadding(Pad(10)))
	b.Focus()
	press(r, window.KeySpace, 0)
	r.Layout()
	r.runTimers(time.Now())
	if !b.IsOpen() || r.Focus() != b.Picker().plane {
		t.Fatalf("open %v, focus %T", b.IsOpen(), r.Focus())
	}
	press(r, window.KeyLeft, 0)
	if len(got) != 1 || b.Color() == gfx.RGB(0, 128, 255) {
		t.Errorf("change in the picker: %v", got)
	}
	press(r, window.KeyEscape, 0)
	r.Layout()
	if b.IsOpen() || r.Focus() != b {
		t.Errorf("after Escape: open %v focus %T", b.IsOpen(), r.Focus())
	}
}

func TestColorPickerSlidersRTL(t *testing.T) {
	cp := NewColorPicker(gfx.RGB(255, 0, 0), nil)
	r, _ := newTestRoot(t, 300, 400, Column(cp).WithAlign(AlignStart).WithPadding(Pad(10)))
	hr := cp.hue.WindowRect()
	rad := hr.H / 2
	// LTR: left end is Min, right end is Max, Right raises.
	click(r, hr.X+rad, hr.Y+hr.H/2)
	if h := cp.HSV().H; h > 2 {
		t.Errorf("ltr left end: hue %v, want about 0", h)
	}
	click(r, hr.X+hr.W-rad, hr.Y+hr.H/2)
	if h := cp.HSV().H; h < 358 {
		t.Errorf("ltr right end: hue %v, want about 360", h)
	}
	cp.hue.Focus()
	press(r, window.KeyHome, 0)
	press(r, window.KeyRight, 0)
	if h := cp.HSV().H; math.Abs(h-1) > 0.01 {
		t.Errorf("ltr Right: hue %v, want 1", h)
	}

	r.SetDirection(DirRTL)
	r.Layout()
	hr = cp.hue.WindowRect()
	y := hr.Y + hr.H/2
	click(r, hr.X+hr.W-rad, y)
	if h := cp.HSV().H; h > 2 {
		t.Errorf("rtl right end: hue %v, want about 0", h)
	}
	// A drag toward the left end raises the value.
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: true, X: hr.X + hr.W - rad, Y: y})
	move(r, hr.X+rad, y)
	r.Handle(window.ButtonEvent{Button: window.ButtonLeft, Pressed: false, X: hr.X + rad, Y: y})
	if h := cp.HSV().H; h < 358 {
		t.Errorf("rtl drag to the left end: hue %v, want about 360", h)
	}
	press(r, window.KeyHome, 0)
	press(r, window.KeyLeft, 0)
	if h := cp.HSV().H; math.Abs(h-1) > 0.01 {
		t.Errorf("rtl Left: hue %v, want 1", h)
	}
	press(r, window.KeyRight, 0)
	if h := cp.HSV().H; h > 0.01 {
		t.Errorf("rtl Right: hue %v, want 0", h)
	}
	// Opacity mirrors the same way.
	ar := cp.alpha.WindowRect()
	click(r, ar.X+rad, ar.Y+ar.H/2)
	if a := cp.HSV().Alpha; a < 0.98 {
		t.Errorf("rtl alpha at the left end: %v, want about 1", a)
	}
	click(r, ar.X+ar.W-rad, ar.Y+ar.H/2)
	if a := cp.HSV().Alpha; a > 0.02 {
		t.Errorf("rtl alpha at the right end: %v, want about 0", a)
	}
}
