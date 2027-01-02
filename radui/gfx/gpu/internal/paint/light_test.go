package paint

import (
	"encoding/binary"
	"image"
	"math"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// openWide opens a device that can have wide canvases.
func openWide(t *testing.T) device.Device {
	t.Helper()
	d := open(t)
	if !d.Info().Has(device.RGBA16F) {
		t.Skip("the device can't draw on floats")
	}
	return d
}

func wideCanvas(t *testing.T, p *Painter, w, h int, l Light) *Canvas {
	t.Helper()
	c := newCanvas(t, p, w, h)
	if err := c.SetLight(&l); err != nil {
		t.Fatal(err)
	}
	return c
}

// lights returns the numbers of a texture of RGBA16F, four for each pixel.
func lights(t *testing.T, d device.Device, x device.Texture, size image.Point) []float64 {
	t.Helper()
	b := make([]byte, size.X*size.Y*8)
	if err := d.(*noRead).Device.Read(x, image.Rectangle{Max: size}, b, size.X*8); err != nil {
		t.Fatal(err)
	}
	v := make([]float64, len(b)/2)
	for i := range v {
		v[i] = half(binary.LittleEndian.Uint16(b[2*i:]))
	}
	return v
}

func half(h uint16) float64 {
	e, m := int(h>>10&31), float64(h&1023)
	v := math.Ldexp(m, -24)
	if e > 0 {
		v = math.Ldexp(1024+m, e-25)
	}
	if h>>15 != 0 {
		v = -v
	}
	return v
}

// bytes returns the numbers as a Surface has them.
func toBytes(v []float64, size image.Point) *gfx.Surface {
	s := gfx.NewSurface(size.X, size.Y)
	for i := range v {
		k := i
		if i&3 == 0 || i&3 == 2 {
			k ^= 2 // blue comes first there
		}
		s.Pix[k] = byte(min(max(v[i], 0), 1)*255 + 0.5)
	}
	return s
}

// encoded returns what Encode makes of the canvas.
func encoded(t *testing.T, c *Canvas, e device.Encoding) []float64 {
	t.Helper()
	x, err := c.p.dev.NewTexture(device.RGBA16F, c.size.X, c.size.Y, true)
	if err != nil {
		t.Fatal(err)
	}
	defer x.Free()
	begin(t, c)
	all := image.Rectangle{Max: c.size}
	tk, err := c.End(func(f *device.Frame) {
		Encode(f, x, []image.Rectangle{all}, true, e, device.Part{Texture: c.Texture(), From: all})
	})
	if err != nil {
		t.Fatal(err)
	}
	if !tk.Wait(time.Minute) {
		t.Fatal("the card doesn't get done")
	}
	return lights(t, c.p.dev, x, c.size)
}

// The same scene looks the same on a wide canvas: nothing but HDR video may
// change when a window gets one.
func TestLightScenes(t *testing.T) {
	const w, h = 200, 150
	d := openWide(t)
	t.Parallel()
	p := New(d, 1<<22)
	defer p.Close()
	a, b := newCanvas(t, p, w, h), wideCanvas(t, p, w, h, Light{Headroom: 4})
	defer a.Close()
	defer b.Close()
	seeds := uint64(120)
	if testing.Short() {
		seeds = 30
	}
	bad := 0
	for seed := range seeds {
		want, _, _ := draw(t, a, seed, 1000, seed%2 == 1)
		draw1 := func() *gfx.Surface { // as draw, which reads bytes
			if err := b.Resize(w, h); err != nil {
				t.Fatal(err)
			}
			g := newGen(seed, w, h)
			g.effects = seed%2 == 1
			for range 2 {
				list := g.scene(4 + g.IntN(20))
				begin(t, b)
				for _, q := range list {
					q.do(b)
				}
				for range list {
					b.Restore()
				}
				end(t, b)
			}
			return toBytes(lights(t, d, b.Texture(), b.size), b.size)
		}
		n, worst := difference(draw1(), want, 2)
		if bad += n; n > w*h/100 {
			t.Errorf("seed %d: %d pixels, %s", seed, n, worst)
		}
	}
	t.Logf("%d of %d pixels are off by more than 2", bad, int(seeds)*w*h)
	if bad > int(seeds)*w*h/10000 {
		t.Error("too many")
	}
}

// fromPQ returns the light that a screen shows for one of PQ's numbers, in
// cd/m².
func fromPQ(v float64) float64 {
	const m1, m2, c1, c2, c3 = 2610. / 16384, 2523. / 4096 * 128, 3424. / 4096, 2413. / 4096 * 32, 2392. / 4096 * 32
	p := math.Pow(v, 1/m2)
	return 10000 * math.Pow(max(p-c1, 0)/(c2-c3*p), 1/m1)
}

// shownAs returns the bytes in which a compositor shows encoded numbers on a
// screen without HDR, whose light is the 2.2nd power.
func shownAs(e device.Encoding, v []float64) [3]float64 {
	var rgb [3]float64
	switch e.Output {
	case device.PQ2020:
		r, g, b := fromPQ(v[0])/203, fromPQ(v[1])/203, fromPQ(v[2])/203
		rgb = [3]float64{
			1.6604910*r - 0.5876411*g - 0.0728499*b,
			-0.1245505*r + 1.1328999*g - 0.0083494*b,
			-0.0181508*r - 0.1005789*g + 1.1187297*b,
		}
	case device.LinearSRGB:
		for i := range rgb {
			rgb[i] = v[i] / float64(e.White)
		}
	}
	for i, x := range rgb {
		if x = max(x, 0); e.Curve == device.SRGB {
			if x <= 0.0031308 {
				x *= 12.92
			} else {
				x = 1.055*math.Pow(x, 1/2.4) - 0.055
			}
		} else {
			x = math.Pow(x, 1/2.2)
		}
		rgb[i] = 255 * x
	}
	return rgb
}

// What the screen is told of a wide canvas comes to the same colours that it
// shows for the bytes of a usual one.
func TestEncodeKeepsColours(t *testing.T) {
	const w, h = 256, 40
	d := openWide(t)
	t.Parallel()
	p := New(d, 1<<20)
	defer p.Close()
	for _, e := range []device.Encoding{
		{Output: device.PQ2020, Curve: device.Gamma22, White: 203. / 10000},
		{Output: device.LinearSRGB, Curve: device.SRGB, White: 2.5},
		{},
	} {
		c := wideCanvas(t, p, w, h, Light{Headroom: 4, Curve: e.Curve})
		defer c.Close()
		s := gfx.NewSurface(w, h)
		for y := range h {
			for x := range w {
				r, g, b := x, x, x
				if y > 0 {
					r, g, b = x*(y&7)/7, x*(y>>3)/4, (x*7+y*29)&255
				}
				copy(s.Pix[y*s.Stride+4*x:], []byte{byte(b), byte(g), byte(r), 255})
			}
		}
		begin(t, c)
		c.DrawImage(s, gfx.Rect{W: w, H: h})
		end(t, c)
		v, worst := encoded(t, c, e), 0.
		for i := 0; i < len(v); i += 4 {
			at := s.Pix[i/4/w*s.Stride+i/4%w*4:]
			got := [3]float64{v[i] * 255, v[i+1] * 255, v[i+2] * 255}
			if e.Output != device.AsIs {
				got = shownAs(e, v[i:])
			}
			for k, x := range got {
				limit := 0.8 // colours that lack a primary have it back as a trace
				if at[0] == at[1] && at[1] == at[2] {
					limit = 0.4 // half a step of 10 bits is as much
				}
				if off := math.Abs(x - float64(at[2-k])); off > worst {
					if worst = off; off > limit {
						t.Errorf("%+v: %v is shown as %.2f, red first", e, at[:3], got)
					}
				}
			}
			if t.Failed() {
				break
			}
		}
		t.Logf("%+v: off by %.3f at most", e, worst)
	}
}

// light returns what conv makes of samples from 0 to 1 that are the same all
// over a frame.
func light(f *video.Frame, headroom float64) [3]float64 {
	conv, _ := vidframe.Bright(f, headroom)
	t := conv.Tables
	look := func(table *[1024]float32, v float64) float64 {
		v = min(max(v, 0), 1023)
		i := int(v)
		a, b := float64(table[i]), float64(table[min(i+1, 1023)])
		return a + (b-a)*(v-float64(i))
	}
	var rgb, out [3]float64
	most := 0.
	for i, r := range conv.M {
		rgb[i] = r[0]*sample(f, 0, 0, 0) + r[1]*sample(f, 1, 0, 0) + r[2]*sample(f, 2, 0, 0) + r[3]
		most = max(most, rgb[i])
	}
	gain := look(&t.Gain, most)
	for i, r := range t.Gamut {
		for k := range r {
			out[i] += float64(r[k]) * look(&t.Light, rgb[k]) * gain
		}
	}
	return out
}

// evenFrame returns a frame of HDR10 that has one colour all over.
func evenFrame(t *testing.T, w, h int, luma, cb, cr uint16) *video.Frame {
	t.Helper()
	f, err := video.NewFrame(video.P010, w, h)
	if err != nil {
		t.Fatal(err)
	}
	f.Color = hdr
	for i, plane := range f.Planes {
		for k := 0; k+2 <= len(plane); k += 2 {
			v := luma
			if i == 1 {
				if v = cb; k%4 == 2 {
					v = cr
				}
			}
			binary.LittleEndian.PutUint16(plane[k:], v<<6)
		}
	}
	return f
}

// HDR video keeps its light on a wide canvas, and only there. What is drawn
// over it doesn't darken what it leaves.
func TestLightFilm(t *testing.T) {
	const w, h = 64, 48
	d := openWide(t)
	p := New(d, 1<<20)
	defer p.Close()
	for _, l := range []Light{{Headroom: 4}, {Headroom: 2, Curve: device.Gamma22}} {
		for _, q := range [][3]uint16{{800, 512, 512}, {720, 470, 600}, {500, 560, 420}, {300, 512, 512}, {64, 512, 512}} {
			f := evenFrame(t, w, h, q[0], q[1], q[2])
			c := wideCanvas(t, p, w, h, l)
			begin(t, c)
			f.Draw(c, gfx.Rect{W: w, H: h})
			if !c.HasHDR() {
				t.Error("the canvas doesn't know of the film")
			}
			end(t, c)
			want := light(f, l.Headroom)
			v := lights(t, d, c.Texture(), c.size)
			for i, x := range want {
				y := math.Abs(x)
				if l.Curve == device.Gamma22 {
					y = math.Pow(y, 1/2.2)
				} else if y <= 0.0031308 {
					y *= 12.92
				} else {
					y = 1.055*math.Pow(y, 1/2.4) - 0.055
				}
				if y = math.Copysign(y, x); math.Abs(v[i]-y) > 0.004 {
					t.Errorf("%v with %+v: channel %d is %.4f, want %.4f", q, l, i, v[i], y)
				}
			}
			if q[0] == 800 && v[0] < 1.2 {
				t.Errorf("a highlight is %.3f", v[0])
			}

			// It stays with what is above it, and where it is copied to.
			begin(t, c)
			if !c.SaveBackdrop() {
				t.Fatal("no backdrop")
			}
			c.FillRect(gfx.Rect{W: 32, H: 48}, gfx.RGB(10, 20, 30))
			c.DrawBackdrop(image.Rect(0, 0, 16, 48))
			c.CopyArea(image.Rect(0, 0, 16, 16), image.Pt(4, 8))
			c.SaveLayer(1, gfx.Multiply)
			c.FillRect(gfx.Rect{X: 20, Y: 20, W: 4, H: 4}, gfx.RGB(255, 255, 255))
			c.Restore()
			if c.HasHDR() {
				t.Error("a frame without the film has one")
			}
			end(t, c)
			u := lights(t, d, c.Texture(), c.size)
			for _, at := range []image.Point{{2, 2}, {6, 12}, {18, 12}, {36, 30}, {60, 40}} {
				k := 4 * (at.Y*w + at.X)
				for i := range 3 {
					if math.Abs(u[k+i]-v[i]) > 0.002 {
						t.Errorf("%v with %+v: %v became %v at %v", q, l, v[:3], u[k:k+3], at)
						break
					}
				}
			}
			c.Close()
		}
	}

	// In a layer it looks as on a screen without HDR.
	f := evenFrame(t, w, h, 800, 512, 512)
	a, b := newCanvas(t, p, w, h), wideCanvas(t, p, w, h, Light{Headroom: 4})
	defer a.Close()
	defer b.Close()
	for _, c := range []*Canvas{a, b} {
		begin(t, c)
		c.SaveLayer(1, gfx.Screen)
		f.Draw(c, gfx.Rect{W: w, H: h})
		c.Restore()
		if c.HasHDR() {
			t.Error("a film in a layer counts")
		}
		end(t, c)
	}
	if n, worst := difference(toBytes(lights(t, d, b.Texture(), b.size), b.size), read(t, a), 1); n > 0 {
		t.Errorf("in a layer: %s", worst)
	}

	// A usual canvas says that it could have been brighter.
	begin(t, a)
	f.Draw(a, gfx.Rect{W: w, H: h})
	if !a.HasHDR() {
		t.Error("a usual canvas doesn't know of the film")
	}
	end(t, a)
}
