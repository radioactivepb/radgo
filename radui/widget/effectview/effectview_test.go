package effectview

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/a11y"
	"git.radon.win/radon/radgo/radui/gfx/effect"
	"git.radon.win/radon/radgo/radui/widget"
	"git.radon.win/radon/radgo/radui/widget/widgettest"
	"git.radon.win/radon/radgo/radui/window"
)

// counter shows its frame in red, its tenths of a second in green, and where
// the mouse was pressed in blue.
const counter = `void mainImage(out vec4 c, in vec2 p) {
	c = vec4(float(iFrame) / 255.0, iTime * 10.0 / 255.0, iMouse.z > 0.0 ? iMouse.x / iResolution.x : 0.0, 1.0);
}`

func newEffect(t *testing.T) *effect.Effect {
	t.Helper()
	e, err := effect.New(effect.Layer{Source: counter})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func open(t *testing.T) (*widgettest.Harness, *View, *int) {
	v := New(newEffect(t))
	asked := new(int)
	v.OnFrame = func(time.Time) { *asked++ }
	h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 60})
	return h, v, asked
}

func red(h *widgettest.Harness) int { return int(h.Pixel(40, 30).R) }

func TestMoves(t *testing.T) {
	h, v, asked := open(t)
	before, n := red(h), *asked
	h.Advance(time.Second)
	frames := red(h) - before
	if frames < 50 || frames > 61 || *asked-n != frames {
		t.Errorf("%d frames in a second, %d asked for", frames, *asked-n)
	}
	if g := int(h.Pixel(40, 30).G); g < 9 || g > 11 {
		t.Errorf("%d tenths of a second have gone by", g)
	}
	v.MaxRate = 10
	h.Advance(200 * time.Millisecond)
	before = red(h)
	h.Advance(time.Second)
	if frames := red(h) - before; frames < 9 || frames > 11 {
		t.Errorf("%d frames in a second, want 10", frames)
	}
}

// Nothing runs while nobody can see the effect move.
func TestRests(t *testing.T) {
	for name, stop := range map[string]func(h *widgettest.Harness, v *View, on bool){
		"paused": func(_ *widgettest.Harness, v *View, on bool) { v.SetPaused(on) },
		"hidden": func(_ *widgettest.Harness, v *View, on bool) { v.SetHidden(on) },
		"reduced motion": func(h *widgettest.Harness, v *View, on bool) {
			h.Root().ReduceMotion = on
			v.Invalidate()
		},
	} {
		t.Run(name, func(t *testing.T) {
			h, v, asked := open(t)
			h.Advance(time.Second / 10)
			stop(h, v, true)
			h.Advance(time.Second / 10)
			n := *asked
			h.Advance(time.Second)
			if *asked != n {
				t.Errorf("%d frames all the same", *asked-n)
			}
			if d := h.Root().Deadline(); d >= 0 {
				t.Errorf("the window wakes up in %v", d)
			}
			stop(h, v, false)
			h.Advance(time.Second / 2)
			if *asked < n+20 {
				t.Errorf("it doesn't go on: %d frames", *asked-n)
			}
		})
	}
}

// With less motion there is a picture, though it stands still, unless the
// program says otherwise.
func TestReducedMotion(t *testing.T) {
	for _, m := range []Motion{Still, Move} {
		v := New(newEffect(t))
		v.ReducedMotion = m
		asked := 0
		v.OnFrame = func(time.Time) { asked++ }
		h := widgettest.New(t, v, &widgettest.Options{Width: 80, Height: 60})
		h.Root().ReduceMotion = true
		h.Advance(time.Second)
		if h.Pixel(40, 30).A != 255 || (m == Still) != (asked == 1) {
			t.Errorf("%v: %d frames, %v", m, asked, h.Pixel(40, 30))
		}
	}
}

func TestMouse(t *testing.T) {
	h, v, _ := open(t)
	h.MouseDown(window.ButtonLeft, 60, 30)
	h.Advance(50 * time.Millisecond)
	if b := h.Pixel(40, 30).B; b != 0 {
		t.Errorf("the effect has the mouse: %d", b)
	}
	h.MouseUp(window.ButtonLeft, 60, 30)
	v.Mouse = true
	h.MouseDown(window.ButtonLeft, 60, 30)
	h.Advance(50 * time.Millisecond)
	if b := h.Pixel(40, 30).B; b < 185 || b > 195 {
		t.Errorf("pressed at 191 of 255: %d", b)
	}
	took := false
	v.OnPointer = func(e *widget.PointerEvent) bool {
		took = took || e.Kind == widget.PointerUp && e.Button == window.ButtonLeft
		return true
	}
	h.MouseUp(window.ButtonLeft, 60, 30)
	if !took {
		t.Error("OnPointer isn't asked")
	}
}

// A press that is called off doesn't go on for the effect.
func TestMouseCancel(t *testing.T) {
	h, v, _ := open(t)
	v.Mouse = true
	h.MouseDown(window.ButtonLeft, 60, 30)
	v.Event(&widget.PointerEvent{Kind: widget.PointerCancel})
	h.Move(40, 30)
	h.Advance(50 * time.Millisecond)
	if b := h.Pixel(40, 30).B; b != 0 {
		t.Errorf("still pressed at %d", b)
	}
}

func TestSetEffect(t *testing.T) {
	h, v, asked := open(t)
	h.Advance(time.Second / 2)
	if red(h) < 20 {
		t.Fatal("it doesn't move")
	}
	old := v.Effect()
	v.SetEffect(newEffect(t))
	h.Advance(50 * time.Millisecond)
	if n := red(h); n > 5 {
		t.Errorf("the new one is at frame %d", n)
	}
	n := *asked
	h.Advance(time.Second)
	if n = *asked - n; n > 61 {
		t.Errorf("%d frames in a second", n)
	}
	v.SetEffect(nil)
	n = *asked
	h.Advance(time.Second)
	if *asked != n {
		t.Error("none moves")
	}
	v.SetEffect(old)
	h.Advance(50 * time.Millisecond)
	if n := red(h); n > 5 {
		t.Errorf("the old one goes on at frame %d, and its pictures were given back", n)
	}
	h.Root().SetContent(widget.NewLabel("gone"))
	n = *asked
	h.Advance(time.Second)
	if *asked != n {
		t.Error("it moves outside of a window")
	}
}

func TestAccess(t *testing.T) {
	for _, label := range []string{"Spectrum", ""} {
		v := New(nil)
		v.Label = label
		h := widgettest.New(t, v, &widgettest.Options{Width: 100, Height: 80})
		got := h.FindAll(a11y.RoleImage, label)
		if want := min(len(label), 1); len(got) != want {
			t.Errorf("label %q: %d pictures, want %d", label, len(got), want)
		}
	}
}
