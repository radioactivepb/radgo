//go:build windows || darwin

package window

import (
	"context"
	"image"
	"image/draw"
	"image/png"
	"os"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/screenshot"
	"git.radon.win/radon/radgo/radui/gfx"
)

// The effects test opens a window with red and blue stripes and one over it,
// and looks at the screen through the upper one: opaque, see-through,
// blurred, opaque again. It needs RADUI_E2E=1 and about 10 seconds, on macOS
// also the Screen Recording permission; without that only the window's
// settings are checked. RADUI_EFFECTS_PNG=FILE saves what it saw. Where
// TestedRenderer is set it runs with that too.

// TestedRenderer draws with the graphics card (effects_gpu_test.go).
var TestedRenderer Renderer

const (
	fxStripe       = 16 // logical; far less than the blur reaches
	fxW, fxH       = 360, 220
	fxPanel        = 120 // the opaque part at the left
	fxMargin       = 60
	fxBackX, fxTop = 140, 140
)

func fxDrawBack(w *Window) {
	s := w.Framebuffer()
	k := int(fxStripe * w.Scale())
	for x := 0; x < s.W; x += k {
		c := gfx.RGB(255, 0, 0)
		if x/k%2 == 1 {
			c = gfx.RGB(0, 0, 255)
		}
		s.FillRect(gfx.Rect{X: float64(x), W: float64(k), H: float64(s.H)}, c)
	}
	w.Present()
}

// fxDrawFront fills the panel, and the rest with black of the given alpha.
func fxDrawFront(w *Window, alpha uint8) {
	var s gfx.Canvas = w.BeginFrame()
	if s == nil {
		s = w.Framebuffer()
	}
	_, h := w.FramebufferSize()
	s.Clear(gfx.RGBA(0, 0, 0, alpha))
	s.FillRect(gfx.Rect{W: fxPanel * w.Scale(), H: float64(h)}, gfx.RGB(60, 120, 60))
	w.Present()
}

// fxLook is what a part of the screen looks like: its mean colour, and how
// much red minus blue differs between its columns.
type fxLook struct{ r, g, b, contrast int }

func fxMeasure(m *image.RGBA, r image.Rectangle) fxLook {
	r = r.Intersect(m.Rect)
	var l fxLook
	lo, hi := 1<<30, -1<<30
	for x := r.Min.X; x < r.Max.X; x++ {
		var sr, sg, sb int
		for y := r.Min.Y; y < r.Max.Y; y++ {
			c := m.RGBAAt(x, y)
			sr, sg, sb = sr+int(c.R), sg+int(c.G), sb+int(c.B)
		}
		n := max(r.Dy(), 1)
		l.r, l.g, l.b = l.r+sr/n, l.g+sg/n, l.b+sb/n
		lo, hi = min(lo, (sr-sb)/n), max(hi, (sr-sb)/n)
	}
	n := max(r.Dx(), 1)
	l.r, l.g, l.b, l.contrast = l.r/n, l.g/n, l.b/n, hi-lo
	return l
}

func TestEffectsE2E(t *testing.T) {
	if os.Getenv("RADUI_E2E") == "" {
		t.Skip("set RADUI_E2E=1 to open real windows")
	}
	var saved [][]*image.RGBA
	for _, custom := range []bool{false, true} {
		name := "system title bar"
		if custom {
			name = "custom title bar"
		}
		t.Run(name, func(t *testing.T) { onMain(func() { saved = append(saved, effectsE2E(t, custom, nil)) }) })
		if TestedRenderer != nil {
			t.Run(name+", card", func(t *testing.T) {
				onMain(func() { saved = append(saved, effectsE2E(t, custom, TestedRenderer)) })
			})
		}
	}
	if out := os.Getenv("RADUI_EFFECTS_PNG"); out != "" && len(saved) > 0 && len(saved[0]) > 0 {
		saveFxPicture(t, out, saved)
	}
}

// effectsE2E runs on macOS's main thread, so it must not call t.Fatal.
func effectsE2E(t *testing.T, custom bool, card Renderer) (saved []*image.RGBA) {
	a := NewApp()
	if a.Err() != nil {
		t.Error(a.Err())
		return
	}
	defer a.Close()
	back, err := a.NewWindow(Options{Title: "stripes", Width: fxW + 2*fxMargin, Height: fxH + 2*fxMargin + 40,
		Positioned: true, ScreenX: fxBackX, ScreenY: fxTop})
	if err != nil {
		t.Error(err)
		return
	}
	front, err := a.NewWindow(Options{Title: "effects", Width: fxW, Height: fxH, CustomTitleBar: custom, Renderer: card,
		Positioned: true, ScreenX: fxBackX + fxMargin, ScreenY: fxTop + fxMargin})
	if err != nil {
		t.Error(err)
		return
	}
	back.SetKeepAbove(true)
	front.SetKeepAbove(true)
	front.Activate("")

	alpha := uint8(255)
	run := func(d time.Duration) {
		for end := time.Now().Add(d); time.Now().Before(end); {
			for range a.PollTimeout(10 * time.Millisecond) {
			}
			if back.NeedsFrame() {
				fxDrawBack(back)
			}
			if front.NeedsFrame() {
				fxDrawFront(front, alpha)
			}
		}
	}
	if card != nil {
		for end := time.Now().Add(20 * time.Second); !front.RendererInfo().GPU && time.Now().Before(end); {
			front.wantFrame()
			run(100 * time.Millisecond)
		}
		if i := front.RendererInfo(); !i.GPU {
			t.Errorf("the card doesn't draw: %v", i.Err)
			return
		}
		defer func() {
			if i := front.RendererInfo(); !i.GPU {
				t.Errorf("the card stopped drawing: %v", i.Err)
			}
		}()
	}
	if fxBlurNeedsFocus && !fxActive(front) {
		run(300 * time.Millisecond) // it has to be on the screen for this
		fxClick(t, front)
		run(300 * time.Millisecond)
	}
	canSee := screenshot.HasPermission()
	if !canSee {
		t.Log("NOT CHECKED: no permission to look at the screen; only the settings are")
	}
	look := func(what string) (panel, rest fxLook) {
		t.Helper()
		run(700 * time.Millisecond) // the desktop fades some changes
		if !canSee {
			return
		}
		at := fxContentOnScreen(front)
		shot, err := screenshot.Area(context.Background(), at, nil)
		if err != nil {
			t.Errorf("%s: %v", what, err)
			return
		}
		saved = append(saved, shot.Image)
		s := float64(shot.Image.Rect.Dx()) / fxW
		part := func(x0, x1 float64) fxLook {
			return fxMeasure(shot.Image, image.Rect(int(x0*s), int(60*s), int(x1*s), int((fxH-30)*s)))
		}
		panel, rest = part(20, fxPanel-20), part(fxPanel+30, fxW-20)
		t.Logf("%s: panel %+v, rest %+v, focused %v, active %v", what, panel, rest, front.Focused(), fxActive(front))
		return panel, rest
	}
	check := func(ok bool, what string) {
		t.Helper()
		if canSee && !ok {
			t.Error(what)
		}
	}
	set := func(al uint8, f func()) {
		alpha = al
		f()
		if al == 255 {
			fxDrawFront(front, al)
		}
	}

	_, plain := look("opaque")
	check(plain.contrast < 20, "the stripes show through a plain window")
	fxCheckSettings(t, front, false, false)

	set(128, func() { front.SetTranslucent(true) })
	if !front.NeedsFrame() {
		t.Error("SetTranslucent asks for no frame")
	}
	panel, clear := look("see-through")
	check(clear.contrast > 120, "the stripes don't show through a translucent window")
	check(panel.contrast < 20 && panel.g > panel.r+20, "the opaque part of a translucent window is not opaque")
	fxCheckSettings(t, front, true, false)

	can := false
	set(128, func() { can = front.SetBlur(true) })
	panel, blurred := look("blurred")
	fxCheckSettings(t, front, true, can)
	switch {
	case !can:
		t.Log("NOT CHECKED: this desktop has no blur now (SetBlur returned false)")
	case fxBlurNeedsFocus && !fxActive(front):
		t.Log("NOT CHECKED: Windows draws the blur only behind the active window, and this one is not")
	default:
		check(blurred.contrast < clear.contrast/3, "the stripes are not blurred")
		check(blurred.r > blurred.g+5 && blurred.b > blurred.g+5, "nothing of the stripes shows through the blur")
	}
	check(panel.contrast < 20 && panel.g > panel.r+20, "the opaque part of a blurred window is not opaque")

	set(128, func() { front.SetBlur(false) })
	_, clear = look("see-through again")
	check(clear.contrast > 120, "the blur stays after SetBlur(false)")

	set(255, func() { front.SetTranslucent(false) })
	_, plain = look("opaque again")
	check(plain.contrast < 20, "the stripes show through after SetTranslucent(false)")
	fxCheckSettings(t, front, false, false)
	return saved
}

// saveFxPicture writes the pictures of each window as a row.
func saveFxPicture(t *testing.T, file string, rows [][]*image.RGBA) {
	const gap = 12
	var size image.Point
	for _, row := range rows {
		x, h := gap, 0
		for _, p := range row {
			x, h = x+p.Rect.Dx()+gap, max(h, p.Rect.Dy())
		}
		size = image.Pt(max(size.X, x), size.Y+h+gap)
	}
	out := image.NewRGBA(image.Rect(0, 0, size.X, size.Y+gap))
	draw.Draw(out, out.Rect, image.White, image.Point{}, draw.Src)
	at := image.Pt(gap, gap)
	for _, row := range rows {
		h := 0
		at.X = gap
		for _, p := range row {
			draw.Draw(out, p.Rect.Sub(p.Rect.Min).Add(at), p, p.Rect.Min, draw.Src)
			at.X, h = at.X+p.Rect.Dx()+gap, max(h, p.Rect.Dy())
		}
		at.Y += h + gap
	}
	f, err := os.Create(file)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, out); err != nil {
		t.Fatal(err)
	}
}
