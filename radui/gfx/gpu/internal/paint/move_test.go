package paint

import (
	"image"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// readable is a device that can be read from, which drawing never does.
type readable struct{ *noRead }

func (d readable) Read(t device.Texture, r image.Rectangle, pix []byte, stride int) error {
	return d.noRead.Device.Read(t, r, pix, stride)
}

func pixelsOf(t *testing.T, c *Canvas) *gfx.Surface {
	t.Helper()
	s := gfx.NewSurface(c.size.X, c.size.Y)
	if err := c.p.dev.Read(c.Texture(), image.Rectangle{Max: c.size}, s.Pix, s.Stride); err != nil {
		t.Fatal(err)
	}
	return s
}

// A canvas moves to another device with all pixels, and what it knows of
// them: text in colour goes on where it was allowed.
func TestMoveTo(t *testing.T) {
	defer hangtest.Scene(t, func() { TestMoveTo(t) })()
	a, b := open(t).(*noRead), open(t).(*noRead)
	p, q := New(readable{a}, 1<<20), New(readable{b}, 1<<20)
	defer p.Close()
	defer q.Close()
	r := rand.New(rand.NewPCG(6, 5))
	for _, size := range []image.Point{{1, 1}, {90, 70}, {2100, 2100}} { // the last goes in two parts
		c := newCanvas(t, p, size.X, size.Y)
		s := gfx.NewSurface(size.X, size.Y)
		c.Opaque = size.X == 90
		empty, err := c.MoveTo(q)
		if err != nil {
			t.Fatal(err)
		}
		begin(t, empty) // which begins with nothing
		end(t, empty)
		if n, worst := difference(pixelsOf(t, empty), s, 0); n > 0 {
			t.Errorf("%v, empty: %d pixels, %s", size, n, worst)
		}
		empty.Close()

		begin(t, c)
		draw := func(cs ...gfx.Canvas) {
			for range 20 {
				w := float64(size.X)
				x := gfx.Rect{X: r.Float64() * w, Y: r.Float64() * w, W: r.Float64() * w, H: r.Float64() * w}
				col := gfx.RGBA(uint8(r.IntN(256)), uint8(r.IntN(256)), 7, 255)
				for _, c := range cs {
					c.FillRect(x, col)
				}
			}
		}
		draw(c)
		end(t, c)
		want := pixelsOf(t, c)
		n, err := c.MoveTo(q)
		if err != nil {
			t.Fatal(err)
		}
		if n, worst := difference(pixelsOf(t, n), want, 0); n > 0 {
			t.Errorf("%v: %d pixels, %s", size, n, worst)
		}
		all := image.Rectangle{Max: size}
		a1, s1 := c.colourText(all)
		a2, s2 := n.colourText(all)
		if a1 != a2 || s1 != s2 || n.Opaque != c.Opaque {
			t.Errorf("%v: text in colour %v %v, before %v %v", size, a2, s2, a1, s1)
		}
		// Both go on in the same way.
		begin(t, c)
		begin(t, n)
		draw(c, n)
		end(t, c)
		end(t, n)
		if n, worst := difference(pixelsOf(t, n), pixelsOf(t, c), 0); n > 0 {
			t.Errorf("%v, later: %d pixels, %s", size, n, worst)
		}
		c.Close()
		n.Close()
	}
}
