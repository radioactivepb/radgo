package widget

import (
	"image/color"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/v2/gfx"
)

func TestAnimEasings(t *testing.T) {
	ease := CubicBezier(0.25, 0.1, 0.25, 1)
	for name, e := range map[string]Easing{
		"Linear": Linear, "EaseIn": EaseIn, "EaseOut": EaseOut, "EaseInOut": EaseInOut,
		"ease": ease, "linear bezier": CubicBezier(0, 0, 1, 1),
	} {
		if e(0) != 0 || e(1) != 1 {
			t.Errorf("%s: ends %v, %v, want 0, 1", name, e(0), e(1))
		}
		if e(-1) != 0 || e(2) != 1 || e(math.NaN()) != 0 {
			t.Errorf("%s: out of range gives %v, %v, %v", name, e(-1), e(2), e(math.NaN()))
		}
		prev := 0.0
		for i := 1; i <= 100; i++ {
			v := e(float64(i) / 100)
			if v < prev-1e-9 {
				t.Errorf("%s: not monotonic at %d: %v < %v", name, i, v, prev)
				break
			}
			prev = v
		}
	}
	if v := EaseInOut(0.5); math.Abs(v-0.5) > 1e-12 {
		t.Errorf("EaseInOut(0.5) = %v", v)
	}
	if EaseIn(0.25) >= 0.25 || EaseOut(0.25) <= 0.25 {
		t.Errorf("EaseIn(0.25) = %v, EaseOut(0.25) = %v", EaseIn(0.25), EaseOut(0.25))
	}
	// CSS "ease" at x = 0.5 is about 0.8024 (solved independently).
	if v := ease(0.5); math.Abs(v-0.8024) > 0.001 {
		t.Errorf("ease(0.5) = %v, want about 0.8024", v)
	}
	if v := CubicBezier(0, 0, 1, 1)(0.3); math.Abs(v-0.3) > 1e-6 {
		t.Errorf("linear bezier(0.3) = %v", v)
	}
	// An overshooting curve leaves [0, 1] in the middle.
	back := CubicBezier(0.3, 1.6, 0.6, 1)
	over := false
	for i := 1; i < 100; i++ {
		over = over || back(float64(i)/100) > 1
	}
	if !over {
		t.Error("overshooting bezier never passed 1")
	}
	// Degenerate input does not panic or give NaN.
	if v := CubicBezier(math.NaN(), math.Inf(1), -5, math.NaN())(0.5); math.IsNaN(v) {
		t.Error("NaN from degenerate control points")
	}
}

func TestAnimLerp(t *testing.T) {
	if Lerp(10, 20, 0.25) != 12.5 || Lerp(10, 20, 1.5) != 25 {
		t.Error("Lerp")
	}
	a, b := gfx.Rect{X: 0, Y: 0, W: 10, H: 10}, gfx.Rect{X: 10, Y: 20, W: 30, H: 0}
	if r := LerpRect(a, b, 0.5); r != (gfx.Rect{X: 5, Y: 10, W: 20, H: 5}) {
		t.Errorf("LerpRect = %+v", r)
	}
	if r := LerpRect(a, b, 2); r.H != 0 {
		t.Errorf("negative height %v", r.H)
	}
}

// animTestClock gives r a clock the test steps.
func animTestClock(r *Root) *time.Time {
	now := time.Unix(1000, 0)
	r.clock = func() time.Time { return now }
	return &now
}

func TestAnimTween(t *testing.T) {
	r, _ := newTestRoot(t, 100, 100, NewLabel("x"))
	now := animTestClock(r)
	var got []float64
	r.Tween(100*time.Millisecond, Linear, func(v float64) { got = append(got, v) })
	for range 8 {
		*now = now.Add(30 * time.Millisecond)
		r.Frame()
	}
	want := []float64{0.3, 0.6, 0.9, 1}
	if len(got) != len(want) {
		t.Fatalf("calls %v, want %v", got, want)
	}
	for i := range want {
		if math.Abs(got[i]-want[i]) > 1e-9 {
			t.Fatalf("calls %v, want %v", got, want)
		}
	}
	if len(r.anims) != 0 {
		t.Errorf("%d animations left", len(r.anims))
	}

	// Zero duration ends at once; stop ends without the last call.
	var at []float64
	r.Tween(0, nil, func(v float64) { at = append(at, v) })
	if len(at) != 1 || at[0] != 1 {
		t.Errorf("zero duration: %v", at)
	}
	at = nil
	stop := r.Tween(time.Second, nil, func(v float64) { at = append(at, v) })
	*now = now.Add(100 * time.Millisecond)
	r.Frame()
	stop()
	*now = now.Add(2 * time.Second)
	r.Frame()
	if len(at) != 1 || at[0] >= 1 {
		t.Errorf("stopped tween: %v", at)
	}
	stop() // twice is fine
}

// animSwatch is a widget that fills itself with one colour.
type animSwatch struct {
	Base
	c gfx.Color
}

func (s *animSwatch) Measure(c Constraints) Size { return c.Clamp(Size{40, 40}) }
func (s *animSwatch) Paint(p *Painter)           { p.Fill(s.Bounds(), s.c) }

func animPixel(r *Root, x, y int) color.RGBA {
	fb := r.host.(*testHost).Framebuffer()
	r.Paint(fb)
	return color.RGBAModel.Convert(fb.At(x, y)).(color.RGBA)
}

func TestAnimTabsFade(t *testing.T) {
	red := &animSwatch{c: gfx.RGB(255, 0, 0)}
	blue := &animSwatch{c: gfx.RGB(0, 0, 255)}
	tabs := NewTabs().AddTab("A", red).AddTab("B", blue)
	r, _ := newTestRoot(t, 200, 200, tabs)
	now := animTestClock(r)
	x, y := 100, 150

	// Off by default: the new page shows whole at once.
	tabs.Select(1)
	r.Frame()
	if c := animPixel(r, x, y); c.B != 255 || c.R != 0 {
		t.Fatalf("without transitions %+v", c)
	}
	if blue.fade != 0 || len(r.anims) != 0 {
		t.Fatal("transition ran while off")
	}

	r.Transitions = true
	tabs.Select(0)
	if tabs.Selected() != 0 || red.Hidden() || !blue.Hidden() {
		t.Fatal("state did not change at once")
	}
	*now = now.Add(transitionShort / 3)
	r.Frame()
	c := animPixel(r, x, y)
	if !(c.R > 240 && c.G > 20 && c.G < 235) { // red over white, partly
		t.Errorf("mid-fade pixel %+v, want partly red", c)
	}
	// Switching again mid-fade leaves no page half faded.
	tabs.Select(1)
	if red.fade != 0 {
		t.Errorf("old page left at fade %v", red.fade)
	}
	*now = now.Add(time.Second)
	r.Frame()
	if blue.fade != 0 || len(r.anims) != 0 || tabs.fading != nil {
		t.Errorf("after the fade: fade %v, %d anims", blue.fade, len(r.anims))
	}
	if c := animPixel(r, x, y); c.B != 255 || c.R != 0 {
		t.Errorf("after the fade %+v", c)
	}
}

func TestAnimExpanderSlide(t *testing.T) {
	body := &animSwatch{c: gfx.RGB(0, 128, 0)}
	x := NewExpander("Section", body)
	col := Column(x)
	r, _ := newTestRoot(t, 300, 300, col)
	now := animTestClock(r)
	closedH := x.Rect().H
	x.SetExpanded(true)
	r.Frame()
	openH := x.Rect().H
	if !(openH > closedH+30) {
		t.Fatalf("heights closed %v open %v", closedH, openH)
	}
	x.SetExpanded(false)
	r.Frame()

	r.Transitions = true
	x.SetExpanded(true)
	if !x.Expanded() || body.Hidden() {
		t.Fatal("not open at once")
	}
	*now = now.Add(transitionLong / 2)
	r.Frame()
	mid := x.Rect().H
	if !(mid > closedH+1 && mid < openH-1) {
		t.Errorf("mid-slide height %v, want between %v and %v", mid, closedH, openH)
	}
	if !x.clip {
		t.Error("content not clipped while sliding")
	}
	*now = now.Add(time.Second)
	r.Frame()
	if h := x.Rect().H; h != openH || x.clip {
		t.Errorf("open height %v (want %v), clip %v", h, openH, x.clip)
	}

	// Closing: the content stays until the slide ends; reversing
	// mid-way goes back from where it is.
	x.SetExpanded(false)
	if x.Expanded() || body.Hidden() {
		t.Fatal("closing: state or content wrong at the start")
	}
	*now = now.Add(transitionLong / 2)
	r.Frame()
	if h := x.Rect().H; !(h < openH && h > closedH) {
		t.Errorf("closing height %v", h)
	}
	x.SetExpanded(true)
	*now = now.Add(time.Millisecond)
	r.Frame()
	if h := x.Rect().H; !(h < openH && h > closedH) {
		t.Errorf("reversed: jumped to %v", h)
	}
	x.SetExpanded(false)
	*now = now.Add(time.Second)
	r.Frame()
	if !body.Hidden() || x.Rect().H != closedH || len(r.anims) != 0 {
		t.Errorf("closed: hidden %v, height %v (want %v), %d anims", body.Hidden(), x.Rect().H, closedH, len(r.anims))
	}
}

func TestAnimToastSlideIn(t *testing.T) {
	r, _ := newTestRoot(t, 400, 300, NewLabel("x"))
	now := animTestClock(r)
	r.Transitions = true
	r.ShowToast(Toast{Text: "Saved"})
	card := r.toasts.Children()[0].(*toastCard)
	if card.shift.Y != toastRise || card.fade != 1 {
		t.Fatalf("start shift %v fade %v", card.shift, card.fade)
	}
	*now = now.Add(transitionLong / 2)
	r.Frame()
	animPixel(r, 200, 280) // paints the shifted, faded card
	if !(card.shift.Y > 0 && card.shift.Y < toastRise && card.fade > 0 && card.fade < 1) {
		t.Errorf("mid-slide shift %v fade %v", card.shift, card.fade)
	}
	*now = now.Add(time.Second)
	r.Frame()
	if card.shift != (gfx.Point{}) || card.fade != 0 {
		t.Errorf("end shift %v fade %v", card.shift, card.fade)
	}

	// Without transitions a toast is in place at once.
	r.Transitions = false
	r.ShowToast(Toast{Text: "Again"})
	c2 := r.toasts.Children()[1].(*toastCard)
	if c2.shift != (gfx.Point{}) || c2.fade != 0 {
		t.Errorf("without transitions: shift %v fade %v", c2.shift, c2.fade)
	}
}
