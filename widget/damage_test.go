package widget

import (
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radui-go/gfx"
	"git.radon.win/radon/radui-go/window"
)

// agedHost rotates n framebuffers like a compositor does, reports their
// age, and records the damage of each present.
type agedHost struct {
	*testHost
	bufs    []*gfx.Surface
	frame   []uint64 // present count when each buffer was last shown
	cur     int
	n       uint64
	damages []gfx.Rect
	shown   *gfx.Surface
}

func newAgedHost(w, h, buffers int) *agedHost {
	return &agedHost{testHost: newTestHost(w, h), bufs: make([]*gfx.Surface, buffers), frame: make([]uint64, buffers), cur: -1}
}

func (h *agedHost) Framebuffer() *gfx.Surface {
	fw, fh := int(float64(h.w)*h.scale+0.5), int(float64(h.h)*h.scale+0.5)
	h.cur = int(h.n) % len(h.bufs)
	if b := h.bufs[h.cur]; b == nil || b.W != fw || b.H != fh {
		h.bufs[h.cur] = gfx.NewSurface(fw, fh)
		h.frame[h.cur] = 0
		// Garbage, so anything not repainted shows.
		h.bufs[h.cur].Clear(gfx.RGB(255, 0, 255))
	}
	h.bufs[h.cur].ResetState()
	return h.bufs[h.cur]
}

func (h *agedHost) FramebufferAge() int {
	if h.frame[h.cur] == 0 {
		return 0
	}
	return int(h.n + 1 - h.frame[h.cur])
}

func (h *agedHost) present() {
	h.n++
	h.frame[h.cur] = h.n
	h.shown = h.bufs[h.cur]
	h.presents++
}

func (h *agedHost) Present() error {
	h.damages = append(h.damages, gfx.Rect{W: float64(h.w), H: float64(h.h)})
	h.present()
	return nil
}

func (h *agedHost) PresentDamage(rs ...gfx.Rect) error {
	h.damages = append(h.damages, region(rs).bounds())
	h.present()
	return nil
}

func diffPixels(a, b *gfx.Surface) (n int, first string) {
	for y := 0; y < a.H; y++ {
		for x := 0; x < a.W; x++ {
			i := y*a.Stride + x*4
			j := y*b.Stride + x*4
			if a.Pix[i] != b.Pix[j] || a.Pix[i+1] != b.Pix[j+1] || a.Pix[i+2] != b.Pix[j+2] || a.Pix[i+3] != b.Pix[j+3] {
				if n == 0 {
					first = fmt.Sprintf("(%d,%d)", x, y)
				}
				n++
			}
		}
	}
	return
}

// Partial repaints, with double and triple buffering and at fractional
// scale, give the same pixels as painting everything.
func TestDamageRepaint(t *testing.T) {
	for _, tc := range []struct {
		buffers int
		scale   float64
	}{{2, 1}, {3, 1}, {2, 1.25}, {2, 1.5}, {3, 1.75}, {3, 2}, {2, 2.25}} {
		t.Run(fmt.Sprintf("%d buffers at %v", tc.buffers, tc.scale), func(t *testing.T) {
			host := newAgedHost(420, 300, tc.buffers)
			host.scale = tc.scale
			r := NewRoot(host, testTheme(t, Light))
			// Frames come at 60 Hz of test time, not wall time: smooth
			// scrolling closes its gap by how much time passed, so with
			// the wall clock a slow run (-race) took fewer, larger
			// animation steps and the share of partial frames fell.
			now := time.Unix(1e9, 0)
			r.clock = func() time.Time { return now }
			field := NewTextField("Name")
			check := NewCheckbox("Check", nil)
			slider := NewSlider(0, 100, 30, nil)
			list := NewList(50, func(i int) string { return fmt.Sprint("row ", i) })
			list.Grow = 1
			bar := NewMenuBar().AddMenu("File", &MenuItem{Label: "Open"}, &MenuItem{Label: "Close"})
			r.SetContent(Column(bar, Row(NewButton("A", nil), NewButton("B", nil), check), field, slider, list).WithPadding(Pad(10)))
			steps := []func(){
				func() {},
				func() { move(r, 30, 50) },
				func() { move(r, 200, 50) },
				func() { field.Focus() },
				func() { typeText(r, "hello") },
				func() { typeText(r, " world") },
				func() { press(r, window.KeyLeft, window.ModShift) },
				func() { click(r, check.WindowRect().X+5, check.WindowRect().Y+5) },
				func() { slider.SetValue(70) },
				func() { r.Handle(window.ScrollEvent{X: 100, Y: 250, DY: 3}) },
				func() { list.Select(4) },
				func() { click(r, 20, 12) }, // open the menu
				func() { move(r, 30, 45) },
				func() { press(r, window.KeyEscape, 0) },
				// The checkbox is still focused from the click above. The
				// field takes focus before the window loses it, because
				// losing it with the checkbox focused repaints the ring's
				// region, which is grown by overflowMargin and so starts
				// partway across button B; at fractional scales that
				// partial repaint can differ from a full one by one colour
				// level along B's top and bottom edges. That is a known issue with its
				// own test (TestPartialRepaintEdgeInsideButton), kept apart
				// so this test still checks everything else.
				func() { field.Focus() },
				func() { r.Handle(window.FocusEvent{Focused: false}) },
				func() { r.Handle(window.FocusEvent{Focused: true}) },
				func() { host.w = 400; r.Handle(window.ResizeEvent{Width: 400, Height: 300}) },
				func() { typeText(r, "!") },
			}
			partial, frames := 0, 0
			for i, step := range steps {
				step()
				// Run until idle, animations (smooth scrolling) included.
				for k := 0; k < 500 && (k == 0 || r.Deadline() == 0); k++ {
					now = now.Add(time.Second / 60)
					before := host.presents
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
					if host.presents == before {
						continue
					}
					frames++
					want := gfx.NewSurface(host.shown.W, host.shown.H)
					r.Paint(want)
					if n, at := diffPixels(host.shown, want); n > 0 {
						t.Fatalf("step %d frame %d: %d pixels differ from a full repaint, first at %s (repainted %v, damage %v)",
							i, k, n, at, r.lastRects, host.damages[len(host.damages)-1])
					}
					if r.lastRects.area() < float64(host.w*host.h)*0.9 {
						partial++
					}
				}
			}
			// Only the first frame, the resize and a few frames whose
			// history spans the window may be full.
			t.Logf("%d of %d frames partial", partial, frames)
			if partial < frames*2/3 {
				t.Errorf("only %d of %d frames were partial", partial, frames)
			}
		})
	}
}

// A blurred scrim caches the blurred window behind a dialog: typing in
// the dialog keeps it, a change behind it redoes it, and every frame
// matches a full repaint.
func TestScrimBlur(t *testing.T) {
	for _, scale := range []float64{1, 1.5} {
		host := newAgedHost(360, 260, 2)
		host.scale = scale
		th := testTheme(t, Light)
		th.ScrimBlur = 6
		r := NewRoot(host, th)
		label := NewLabel("Behind the dialog")
		r.SetContent(Column(NewHeading("Title"), label, NewButton("Button", nil)).WithPadding(Pad(10)))
		field := NewTextField("Name")
		d := NewDialog("Dialog", field, NewButton("OK", nil))
		frame := func(what string) {
			t.Helper()
			before := host.presents
			if err := r.Frame(); err != nil {
				t.Fatal(err)
			}
			if host.presents == before {
				t.Fatalf("%s: no frame", what)
			}
			want := gfx.NewSurface(host.shown.W, host.shown.H)
			ok := r.backdropOK
			r.backdropOK = false // paint the backdrop afresh
			r.Paint(want)
			r.backdropOK = ok
			if n, at := diffPixels(host.shown, want); n > 0 {
				t.Fatalf("scale %v, %s: %d pixels differ from a full repaint, first at %s", scale, what, n, at)
			}
		}
		frame("content")
		sharp := gfx.NewSurface(host.shown.W, host.shown.H)
		copy(sharp.Pix, host.shown.Pix)
		r.ShowDialog(d)
		frame("dialog shown")
		// The window behind is blurred: the heading's edges spread.
		hr := label.WindowRect()
		var changed int
		for y := int(hr.Y * scale); y < int((hr.Y+hr.H)*scale); y++ {
			for x := int(hr.X * scale); x < int((hr.X+40)*scale); x++ {
				i := y*sharp.Stride + x*4
				if host.shown.Pix[i] > sharp.Pix[i] && host.shown.Pix[i] < 200 {
					changed++
				}
			}
		}
		if changed == 0 {
			t.Errorf("scale %v: no blurred pixels behind the dialog", scale)
		}
		typeText(r, "abc")
		if !r.backdropOK {
			t.Errorf("scale %v: typing in the dialog dropped the cached backdrop", scale)
		}
		frame("typing")
		label.SetText("Changed behind the dialog")
		if r.backdropOK {
			t.Errorf("scale %v: a change behind the dialog kept the old backdrop", scale)
		}
		frame("change behind")
		d.Close()
		frame("dialog closed")
	}
}
