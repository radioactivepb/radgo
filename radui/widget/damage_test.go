package widget

import (
	"bytes"
	"fmt"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
	"git.radon.win/radon/radgo/radui/window"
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
		// Rows are nearly always equal, and comparing pixels one by one is
		// slow with -race.
		if bytes.Equal(a.Pix[y*a.Stride:][:a.W*4], b.Pix[y*b.Stride:][:a.W*4]) {
			continue
		}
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
				// The checkbox is still focused from the click above, so
				// losing focus repaints its ring's region, which is grown
				// by overflowMargin and starts partway across button B
				// (once a seam at fractional scales, issue #3).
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
		d := NewDialog("Dialog", field)
		d.AddButton("OK", ButtonNormal, nil)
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

// What a widget draws outside its rectangle goes with it when a parent
// that is no larger moves, hides or loses it (#137): the focus ring of a
// button, the shadow of a toast in the stack of toasts.
func TestDamageOverflowOfChildren(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(r *Root, above *Label, box *Flex, b *Button)
	}{
		{"parent moves", func(_ *Root, above *Label, _ *Flex, _ *Button) { above.SetText("a\nb\nc") }},
		{"child removed", func(_ *Root, _ *Label, box *Flex, _ *Button) { box.SetChildren() }},
		{"parent removed", func(r *Root, _ *Label, box *Flex, _ *Button) { r.content.WidgetBase().Remove(box) }},
		{"parent hidden", func(_ *Root, _ *Label, box *Flex, _ *Button) { box.SetHidden(true) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			host := newAgedHost(300, 200, 1)
			r := NewRoot(host, testTheme(t, Light))
			above, b := NewLabel("a"), NewButton("Button", nil)
			box := Column(b)
			r.SetContent(Column(above, box).WithPadding(Pad(20)))
			b.Focus()
			checkFullRepaint(t, r, host, "before")
			tc.do(r, above, box, b)
			checkFullRepaint(t, r, host, "after")
		})
	}
	t.Run("toast closed", func(t *testing.T) {
		host := newAgedHost(400, 300, 1)
		r := NewRoot(host, testTheme(t, Light))
		r.SetContent(NewLabel(""))
		r.ShowToast(Toast{Text: "first"})
		checkFullRepaint(t, r, host, "first")
		done := r.ShowToast(Toast{Text: "second"})
		checkFullRepaint(t, r, host, "second")
		done()
		checkFullRepaint(t, r, host, "second closed")
	})
}

// The focus ring of a button at the edge of a page or of an expander's
// content goes along while a transition fades or moves that (#147).
func TestDamageOverflowInTransitions(t *testing.T) {
	step := func(t *testing.T, r *Root, host *agedHost, now *time.Time, do func()) {
		r.Transitions = true
		checkFullRepaint(t, r, host, "before")
		do()
		for i := range 40 {
			*now = now.Add(16 * time.Millisecond)
			checkFullRepaint(t, r, host, fmt.Sprintf("frame %d", i))
			if t.Failed() {
				return
			}
		}
	}
	t.Run("tabs", func(t *testing.T) {
		host := newAgedHost(300, 200, 1)
		r := NewRoot(host, testTheme(t, Light))
		now := animTestClock(r)
		b := NewButton("Button", nil)
		tabs := NewTabs().AddTab("A", NewLabel("a")).AddTab("B", Column(b))
		r.SetContent(Column(tabs).WithPadding(Pad(20)))
		step(t, r, host, now, func() { tabs.Select(1); b.Focus() })
	})
	t.Run("expander", func(t *testing.T) {
		host := newAgedHost(300, 200, 1)
		r := NewRoot(host, testTheme(t, Light))
		now := animTestClock(r)
		b := NewButton("Button", nil)
		x := NewExpander("Section", Column(b))
		r.SetContent(Column(x, NewLabel("below")).WithPadding(Pad(20)))
		step(t, r, host, now, func() { x.SetExpanded(true); b.Focus() })
	})
}

// checkFullRepaint shows a frame and compares it with a full repaint.
func checkFullRepaint(t *testing.T, r *Root, host *agedHost, what string) {
	t.Helper()
	if err := r.Frame(); err != nil {
		t.Fatal(err)
	}
	full := gfx.NewSurface(host.w, host.h)
	r.Paint(full)
	if n, at := diffPixels(full, host.shown); n > 0 {
		t.Errorf("%s: %d pixels differ from a full repaint, first at %s", what, n, at)
	}
}

// Letters can reach a little past their advance, and a label is as wide as
// its advances: repainting a label also repaints what it painted there.
func TestDamageLetterEdges(t *testing.T) {
	for _, scale := range []float64{1, 1.25, 1.5, 2} {
		for _, style := range []FontStyle{Regular, Bold} {
			for _, s := range []string{"W", "f", "VAT", "gjpqy", "Offf", "/", "EEE", "TTT", "|", "100%"} {
				for _, size := range []float64{11, 13, 15, 22} {
					for i, at := range []float64{0, 0.3, 0.5, 0, 0.3, 0.5} {
						h := newAgedHost(100, 50, 1)
						h.scale = scale
						scheme, fg := Light, uint8(0)
						if i >= 3 {
							scheme, fg = Dark, 255
						}
						r := NewRoot(h, testTheme(t, scheme))
						l := NewLabel(s)
						l.FontSize, l.Style = size, style
						r.SetContent(Row(l).WithPadding(Pad(10 + at)))
						for _, c := range []gfx.Color{gfx.RGB(fg, fg, fg), gfx.RGBA(fg, fg, fg, 1)} {
							l.Color = c
							l.Invalidate()
							if err := r.Frame(); err != nil {
								t.Fatal(err)
							}
						}
						want := gfx.NewSurface(h.shown.W, h.shown.H)
						r.Paint(want)
						if n, first := diffPixels(want, h.shown); n > 0 {
							t.Errorf("%q style %v, %v px in grey %d at %v, scale %v: %d stale pixels, first %s", s, style, size, fg, 10+at, scale, n, first)
						}
					}
				}
			}
		}
	}
}
