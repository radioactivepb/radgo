//go:build darwin

package window

import (
	"context"
	"encoding/binary"
	"image"
	"image/color"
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

// alike reports whether two colours have the same light to a hundredth of
// white's. The screen of a Mac has other primaries than sRGB, and the window
// server isn't exact when it changes one into the other: in a full green it
// leaves as little red as 3 or 20 of 255 stand for.
func alike(p, q color.RGBA) bool {
	light := func(v uint8) float64 {
		if v <= 10 {
			return float64(v) / 255 / 12.92
		}
		return math.Pow((float64(v)/255+0.055)/1.055, 2.4)
	}
	return max(math.Abs(light(p.R)-light(q.R)), math.Abs(light(p.G)-light(q.G)), math.Abs(light(p.B)-light(q.B))) < 0.01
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
		// differ returns the largest difference of a colour between two rows of
		// patches, where, and the mean one.
		differ := func(b *image.RGBA, from, to int) (most int, at image.Point, mean float64) {
			r := first.Rect.Intersect(b.Rect)
			r.Min.Y, r.Max.Y = r.Max.Y*from/4, r.Max.Y*to/4
			r = r.Inset(24) // round corners, and the edges between the patches
			n := 0
			for y := r.Min.Y; y < r.Max.Y; y++ {
				for x := r.Min.X; x < r.Max.X; x++ {
					p, q := first.RGBAAt(x, y), b.RGBAAt(x, y)
					for _, d := range []int{int(q.R) - int(p.R), int(q.G) - int(p.G), int(q.B) - int(p.B)} {
						mean += float64(d)
						n++
						if d = max(d, -d); d > 1 && (p.R != p.G || p.G != p.B) && alike(p, q) {
							d = 1
						}
						if d > most {
							most, at = d, image.Pt(x, y)
						}
					}
				}
			}
			return most, at, mean / float64(max(n, 1))
		}
		for _, c := range []struct {
			what           string
			from, to, most int
		}{
			// On a screen that has become brighter than white a grey of 48 was
			// seen as {46 49 47}: the window server puts the steps together anew.
			{"opaque", 0, 2, 2},
			// A colour that is multiplied by its alpha and then rounded to a byte
			// is off by more than one of a byte.
			{"see-through", 2, 4, 2},
		} {
			itself, _, _ := differ(again, c.from, c.to)
			d, at, mean := differ(wide, c.from, c.to)
			t.Logf("%s: off by %d at most, %.2f in the mean; without a change by %d", c.what, d, mean, itself)
			if d > c.most+itself || math.Abs(mean) > 0.5 {
				t.Errorf("%s, %v: %v is shown with bytes, %v with floats", c.what, at, first.RGBAAt(at.X, at.Y), wide.RGBAAt(at.X, at.Y))
			}
		}
	})
}
