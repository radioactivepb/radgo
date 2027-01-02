package paint

import (
	"image"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
	"git.radon.win/radon/radgo/radui/internal/render"
)

// What End's function copies has the corners cut, and the canvas goes on with
// all of its pixels.
func TestCutCorners(t *testing.T) {
	defer hangtest.Scene(t, func() { TestCutCorners(t) })()
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, 64, 48)
	defer c.Close()
	const n = 8
	cut, under := &gfx.Mask{Pix: make([]uint8, n*n), Stride: n, W: n, H: n}, gfx.NewSurface(n, n)
	for i := range cut.Pix {
		cut.Pix[i] = uint8(i * 4)
	}
	under.Clear(gfx.RGBA(0, 0, 0, 30))
	corners := []render.Corner{{At: image.Pt(0, 0), Cut: cut, Under: under}, {At: image.Pt(56, 40), Cut: cut, Under: under}}
	shown, err := d.NewTexture(device.BGRA8, 64, 48, false)
	if err != nil {
		t.Fatal(err)
	}
	defer shown.Free()
	red := gfx.RGB(200, 30, 20)
	for i := range 3 {
		begin(t, c)
		if i == 0 {
			c.Clear(red)
		} else {
			c.FillRect(gfx.Rect{X: 20, Y: 20, W: 2, H: 2}, red)
			c.ClipRect(gfx.Rect{X: 20, Y: 20, W: 2, H: 2}) // which Cut ignores
			c.Translate(3, 3)
		}
		c.Cut(corners)
		if _, err := c.End(func(f *device.Frame) {
			f.Copy(shown, image.Point{}, c.Texture(), image.Rect(0, 0, 64, 48))
		}); err != nil {
			t.Fatal(err)
		}
		got := gfx.NewSurface(64, 48)
		if err := d.(*noRead).Device.Read(shown, image.Rect(0, 0, 64, 48), got.Pix, got.Stride); err != nil {
			t.Fatal(err)
		}
		own := read(t, c)
		for y := range 48 {
			for x := range 64 {
				if q := own.Pixel(x, y); q != red {
					t.Fatalf("frame %d: the canvas has %v at %d,%d", i, q, x, y)
				}
				want := 255
				for _, k := range corners {
					if q := image.Pt(x, y).Sub(k.At); q.In(image.Rect(0, 0, n, n)) {
						want = 255 - int(cut.Pix[q.Y*n+q.X]) + 30
					}
				}
				if a := int(got.Pixel(x, y).A); a < min(want, 255)-1 || a > min(want, 255)+1 {
					t.Fatalf("frame %d: alpha %d at %d,%d, want %d", i, a, x, y, want)
				}
			}
		}
	}
}
