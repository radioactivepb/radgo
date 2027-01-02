//go:build darwin

package window

import (
	"context"
	"encoding/binary"
	"image"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/sys/screenshot"
	"git.radon.win/radon/radgo/radui/platform/darwin"
)

// half returns a number of 16 bits with a fraction, rounded; 0 if it is tiny.
func half(v float64) uint16 {
	b := math.Float32bits(float32(v)) + 0x1000
	if e := int(b>>23&0xff) - 127 + 15; e > 0 {
		return uint16(e<<10) | uint16(b>>13&0x3ff)
	}
	return 0
}

// The window server shows a surface of floats as it does one of bytes with the
// same numbers, see-through or not: when HDR video starts or ends, the rest of
// the window stays as it is. It needs RADUI_E2E=1 and the permission to look at
// the screen.
func TestWideSurfaceE2E(t *testing.T) {
	cocoaRenderOnMain(t, func(f *cocoaRenderFixture) {
		if !screenshot.HasPermission() {
			t.Log("NOT CHECKED: no permission to look at the screen")
			return
		}
		w := f.open(Options{Title: "wide", Width: 320, Height: 200, Translucent: true, Renderer: f.r})
		w.SetKeepAbove(true)
		f.settleOn(w)
		if w.BeginFrame() == nil {
			f.fatalf("no frame")
		}
		w.Present()
		f.settleOn(w)
		l := f.window().layer
		fw, fh := w.FramebufferSize()
		// colour returns what the numbers at a pixel are: blue, green, red and
		// alpha, each premultiplied.
		colour := func(x, y int) (c [4]byte) {
			a := [4]int{255, 255, 160, 60}[y*4/fh]
			n := x * 32 / fw
			rgb := [3]int{n * 8, n * 8, n * 8}
			if y*4/fh > 0 {
				rgb = [3]int{n & 3 * 85, n >> 2 & 3 * 85, n >> 4 * 200}
			}
			for i, v := range rgb {
				c[i] = byte((v*a + 127) / 255)
			}
			c[3] = byte(a)
			return c
		}
		show := func(wide bool) {
			create, n := darwin.NewSurface, 4
			if wide {
				create, n = darwin.NewWideSurface, 8
			}
			s, err := create(fw, fh)
			if err != nil {
				f.fatalf("%v", err)
			}
			defer s.Release()
			pix, err := s.Lock()
			if err != nil {
				f.fatalf("%v", err)
			}
			for y := range fh {
				for x := range fw {
					at, c := pix[y*s.Stride+x*n:], colour(x, y)
					if !wide {
						copy(at, c[:])
						continue
					}
					for i, v := range []byte{c[2], c[1], c[0], c[3]} {
						binary.LittleEndian.PutUint16(at[2*i:], half(float64(v)/255))
					}
				}
			}
			s.Unlock()
			l.SetBright(wide)
			l.Show(s.Ref)
		}
		look := func() *image.RGBA {
			for until := time.Now().Add(700 * time.Millisecond); time.Now().Before(until); {
				for range f.a.PollTimeout(10 * time.Millisecond) {
				}
			}
			shot, err := screenshot.Area(context.Background(), fxContentOnScreen(w), nil)
			if err != nil {
				f.fatalf("%v", err)
			}
			return shot.Image
		}
		show(false)
		first := look()
		show(true)
		wide := look()
		show(false)
		again := look()
		// differ returns the largest difference of a colour, and where.
		differ := func(a, b *image.RGBA) (most int, at image.Point) {
			r := a.Rect.Intersect(b.Rect).Inset(24) // round corners, the pointer's edge
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					p, q := a.RGBAAt(x, y), b.RGBAAt(x, y)
					for _, d := range []int{int(p.R) - int(q.R), int(p.G) - int(q.G), int(p.B) - int(q.B)} {
						if d = max(d, -d); d > most {
							most, at = d, image.Pt(x, y)
						}
					}
				}
			}
			return most, at
		}
		if d, at := differ(first, again); d > 0 {
			t.Logf("the screen itself changed by %d at %v", d, at)
		}
		d, at := differ(first, wide)
		t.Logf("%v: off by %d", first.Rect, d)
		if d > 1 {
			t.Errorf("%v: %v is shown with bytes, %v with floats", at, first.RGBAAt(at.X, at.Y), wide.RGBAAt(at.X, at.Y))
		}
	})
}
