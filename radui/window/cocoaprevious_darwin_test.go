//go:build darwin

package window

import (
	"testing"
	"time"

	"git.radon.win/radon/radgo/radui/gfx"
)

// TestCocoaPreviousFrameE2E: an app that draws only what is new and copies
// the rest from the frame before ends up with the same picture as one that
// draws everything (#524). PreviousFrame was always nil here.
func TestCocoaPreviousFrameE2E(t *testing.T) {
	needE2E(t)
	onMain(func() {
		a := NewApp()
		if a.Err() != nil {
			t.Error(a.Err())
			return
		}
		defer a.Close()
		w, err := a.NewWindow(Options{Title: "radui e2e previous frame", Width: 480, Height: 320, Renderer: CPURenderer()})
		if err != nil {
			t.Error(err)
			return
		}
		cw := w.be.(*cocoaWindow)
		pump(a, 300*time.Millisecond)
		if w.PreviousFrame() != nil {
			t.Error("a previous frame before the first")
		}
		color := func(i int) gfx.Color { return gfx.RGB(uint8(40+7*i), uint8(200-5*i), uint8(13*i)) }
		const row = 8
		first := 0 // the first frame since the window has its size
		var copying time.Duration
		for i := range 30 {
			if i == 20 {
				if err := w.SetSize(500, 330); err != nil {
					t.Error(err)
					return
				}
				pump(a, 200*time.Millisecond)
				first = i
			}
			fb := w.Framebuffer()
			prev := w.PreviousFrame()
			switch {
			case i == first && prev != nil:
				t.Errorf("frame %d: a previous frame of %dx%d, the window is %dx%d", i, prev.W, prev.H, fb.W, fb.H)
				return
			case i == first:
				fb.Clear(color(i))
			case prev == nil:
				t.Errorf("frame %d: no previous frame", i)
				return
			case prev == fb || prev != w.PreviousFrame():
				t.Errorf("frame %d: the previous frame is the framebuffer, or changes", i)
				return
			default: // scroll up, as a terminal does
				begin := time.Now()
				fb.CopyFrom(prev, 0, row, fb.W, fb.H-row, 0, 0)
				copying += time.Since(begin)
				fb.FillRect(gfx.Rect{Y: float64(fb.H - row), W: float64(fb.W), H: row}, color(i))
			}
			if err := w.Present(); err != nil {
				t.Error(err)
				return
			}
			if cw.last != nil {
				t.Errorf("frame %d: the previous frame is still locked after Present", i)
			}
			pump(a, 20*time.Millisecond)
		}
		// Rows from the bottom: the frames from the newest to the first.
		last := w.PreviousFrame()
		if last == nil {
			t.Error("no previous frame at the end")
			return
		}
		for back := range 10 {
			want := color(29 - back)
			y := last.H - row*back - row/2
			if got := last.Pixel(last.W/2, y); got != want {
				t.Errorf("%d frames back: %v at row %d, want %v", back, got, y, want)
			}
		}
		t.Logf("copying a frame of %dx%d takes %v", last.W, last.H, copying/28)
	})
}
