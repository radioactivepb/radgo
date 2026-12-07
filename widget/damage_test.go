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
	}{{2, 1}, {3, 1}, {2, 1.5}, {3, 2}} {
		t.Run(fmt.Sprintf("%d buffers at %v", tc.buffers, tc.scale), func(t *testing.T) {
			host := newAgedHost(420, 300, tc.buffers)
			host.scale = tc.scale
			r := NewRoot(host, testTheme(t, Light))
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
					before := host.presents
					if err := r.Frame(); err != nil {
						t.Fatal(err)
					}
					if host.presents == before {
						time.Sleep(time.Millisecond)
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
