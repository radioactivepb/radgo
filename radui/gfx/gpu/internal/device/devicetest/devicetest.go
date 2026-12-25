// Package devicetest has the tests that every [device.Device] has to pass.
package devicetest

import (
	"bytes"
	"image"
	"math"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
)

// maxStream is the most bytes that the instances of a frame can have.
const maxStream = 128 << 20

// Run runs the tests. Open opens a new device, and closes it when the test is
// over.
func Run(t *testing.T, open func(testing.TB) device.Device) {
	for _, x := range []struct {
		name string
		run  func(*testing.T, func(testing.TB) device.Device)
	}{
		{"Fill", testFill}, {"Order", testOrder}, {"Blends", testBlends}, {"ManyFrames", testManyFrames}, {"Mistakes", testMistakes},
	} {
		t.Run(x.name, func(t *testing.T) { x.run(t, open) })
	}
}

// Texture makes a texture.
func Texture(t testing.TB, d device.Device, f device.Format, w, h int, target bool) device.Texture {
	t.Helper()
	x, err := d.NewTexture(f, w, h, target)
	if err != nil {
		t.Fatal(err)
	}
	return x
}

// Frame returns an empty frame.
func Frame(t testing.TB, d device.Device) *device.Frame {
	t.Helper()
	f, err := d.NewFrame()
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// Submit sends a frame off.
func Submit(t testing.TB, d device.Device, f *device.Frame) device.Ticket {
	t.Helper()
	k, err := d.Submit(f)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

// Read returns all pixels of a texture.
func Read(t testing.TB, d device.Device, x device.Texture) *gfx.Surface {
	t.Helper()
	s := gfx.NewSurface(x.Size().X, x.Size().Y)
	if err := d.Read(x, image.Rectangle{Max: x.Size()}, s.Pix, s.Stride); err != nil {
		t.Fatal(err)
	}
	return s
}

// Same fails the test if a pixel is off by more than limit.
func Same(t testing.TB, got, want *gfx.Surface, limit int) {
	t.Helper()
	worst, at := 0, 0
	for i := range want.Pix {
		if d := int(got.Pix[i]) - int(want.Pix[i]); max(d, -d) > worst {
			worst, at = max(d, -d), i
		}
	}
	if worst > limit {
		t.Errorf("off by %d at (%d,%d): %v, want %v", worst, at%want.Stride/4, at/want.Stride,
			got.Pix[at&^3:at&^3+4], want.Pix[at&^3:at&^3+4])
	}
}

// Whole returns all of a texture's area.
func Whole(x device.Texture) image.Rectangle { return image.Rectangle{Max: x.Size()} }

func color(c gfx.Color) uint32 {
	m := func(v uint8) uint32 { return (uint32(v)*uint32(c.A) + 127) / 255 }
	return m(c.B) | m(c.G)<<8 | m(c.R)<<16 | uint32(c.A)<<24
}

// Random rectangles over each other, some with coverage, look as the CPU
// draws them.
func testFill(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	t.Logf("%+v", d.Info())
	const w, h = 300, 200
	target := Texture(t, d, device.BGRA8, w, h, true)
	atlas := Texture(t, d, device.R8, 128, 128, false)
	rnd := rand.New(rand.NewPCG(1, 2))
	mask := &gfx.Mask{Pix: make([]uint8, 128*128), Stride: 128, W: 128, H: 128}
	for i := range mask.Pix {
		mask.Pix[i] = uint8(rnd.Uint32())
	}
	f := Frame(t, d)
	up := f.Upload(atlas, Whole(atlas), true)
	for y := range 128 {
		copy(up[y*128:], mask.Pix[y*mask.Stride:][:128])
	}
	want := gfx.NewSurface(w, h)
	want.Clear(gfx.RGB(200, 210, 220))
	p := f.Pass(target, device.Clear, [4]float32{200. / 255, 210. / 255, 220. / 255, 1})
	var list []device.Instance
	for range 40 {
		x, y, dx, dy := rnd.IntN(w+40)-20, rnd.IntN(h+40)-20, 1+rnd.IntN(100), 1+rnd.IntN(100)
		c := gfx.RGBA(uint8(rnd.Uint32()), uint8(rnd.Uint32()), uint8(rnd.Uint32()), uint8(rnd.Uint32()))
		q := device.Instance{X0: int16(x), Y0: int16(y), X1: int16(x + dx), Y1: int16(y + dy), Paint: color(c)}
		if rnd.IntN(2) == 0 {
			u, v := rnd.IntN(28), rnd.IntN(28)
			q.Coverage, q.Flags = device.At(u, v), device.AtlasCoverage
			m := &gfx.Mask{Pix: make([]uint8, dx*dy), Stride: dx, W: dx, H: dy}
			for r := range dy {
				copy(m.Pix[r*m.Stride:][:dx], mask.Pix[(v+r)*mask.Stride+u:])
			}
			want.DrawMask(m, x, y, c)
		} else {
			want.FillRect(gfx.Rect{X: float64(x), Y: float64(y), W: float64(dx), H: float64(dy)}, c)
		}
		list = append(list, q)
	}
	first := device.Add(&f.Instances, list...)
	p.Draws = append(p.Draws, device.Draw{
		Shader: device.Paint, Blend: device.Over, Textures: [device.Slots]device.Texture{atlas},
		Clip: Whole(target), First: first, Count: len(list),
	})
	Submit(t, d, f)
	Same(t, Read(t, d, target), want, 2)
}

// Fill adds a rectangle of one colour to a pass.
func Fill(f *device.Frame, p *device.Pass, r, clip image.Rectangle, c gfx.Color, b device.Blend) {
	i := device.Add(&f.Instances, device.Instance{
		X0: int16(r.Min.X), Y0: int16(r.Min.Y), X1: int16(r.Max.X), Y1: int16(r.Max.Y), Paint: color(c),
	})
	p.Draws = append(p.Draws, device.Draw{Shader: device.Paint, Blend: b, Clip: clip, First: i, Count: 1})
}

func fillCPU(s *gfx.Surface, r image.Rectangle, c gfx.Color) {
	s.FillRect(gfx.Rect{X: float64(r.Min.X), Y: float64(r.Min.Y), W: float64(r.Dx()), H: float64(r.Dy())}, c)
}

// Operations happen in order, over several passes and frames, clips hold,
// and copies reach the right pixels, also inside one texture.
func testOrder(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	a, b := Texture(t, d, device.BGRA8, 64, 64, true), Texture(t, d, device.BGRA8, 64, 64, true)
	red, green, blue := gfx.RGB(255, 0, 0), gfx.RGB(0, 255, 0), gfx.RGBA(0, 0, 255, 128)
	wa, wb := gfx.NewSurface(64, 64), gfx.NewSurface(64, 64)

	f := Frame(t, d)
	p := f.Pass(a, device.Clear, [4]float32{0, 0, 0, 1})
	Fill(f, p, image.Rect(0, 0, 40, 40), image.Rect(10, 10, 64, 64), red, device.Over)
	f.Copy(b, image.Pt(0, 0), a, Whole(a))
	p = f.Pass(a, device.Keep, [4]float32{})
	Fill(f, p, image.Rect(20, 20, 60, 60), Whole(a), blue, device.Over)
	Fill(f, p, image.Rect(50, 0, 64, 10), Whole(a), green, device.Replace)
	Submit(t, d, f)

	f = Frame(t, d)
	f.Copy(b, image.Pt(5, 40), a, image.Rect(15, 15, 35, 30))
	f.Copy(b, image.Pt(40, 0), b, image.Rect(10, 10, 30, 30))
	up := f.Upload(b, image.Rect(0, 0, 4, 3), false)
	for i := range up {
		up[i] = uint8(255 - i)
	}
	p = f.Pass(b, device.Keep, [4]float32{})
	Fill(f, p, image.Rect(1, 1, 3, 2), Whole(b), green, device.Over)
	Submit(t, d, f)

	wa.Clear(gfx.RGB(0, 0, 0))
	fillCPU(wa, image.Rect(10, 10, 40, 40), red)
	wb.CopyFrom(wa, 0, 0, 64, 64, 0, 0)
	fillCPU(wa, image.Rect(20, 20, 60, 60), blue)
	fillCPU(wa, image.Rect(50, 0, 64, 10), green)
	wb.CopyFrom(wa, 15, 15, 20, 15, 5, 40)
	wb.CopyFrom(wb, 10, 10, 20, 20, 40, 0)
	for i := range 48 {
		wb.Pix[i/16*wb.Stride+i%16] = uint8(255 - i)
	}
	fillCPU(wb, image.Rect(1, 1, 3, 2), green)
	Same(t, Read(t, d, a), wa, 1)
	Same(t, Read(t, d, b), wb, 1)

	part := make([]byte, 5*100)
	if err := d.Read(b, image.Rect(40, 5, 60, 10), part, 100); err != nil {
		t.Fatal(err)
	}
	for y := range 5 {
		if !bytes.Equal(part[y*100:][:80], wb.Pix[(5+y)*wb.Stride+160:][:80]) {
			t.Errorf("row %d of the part differs", y)
		}
	}
}

// Every blend makes a pipeline and does what its factors say.
func testBlends(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	x := Texture(t, d, device.BGRA8, 8, 8, true)
	s, dst := [4]float64{0.2, 0.3, 0.4, 0.5}, [4]float64{0.5, 0.25, 0.1, 0.8} // b g r a, premultiplied
	factor := func(k device.Factor) float64 {
		return [...]float64{0, 1, s[3], 1 - s[3], dst[3], 1 - dst[3]}[k]
	}
	// The last one needs a shader with a second output, which package paint
	// tests.
	for i := range device.OneMinusSrc1Color {
		for j := range device.OneMinusSrc1Color {
			f := Frame(t, d)
			p := f.Pass(x, device.Clear, [4]float32{float32(dst[2]), float32(dst[1]), float32(dst[0]), float32(dst[3])})
			var c uint32
			for k, v := range s {
				c |= uint32(v*255+0.5) << (8 * k)
			}
			n := device.Add(&f.Instances, device.Instance{X1: 8, Y1: 8, Paint: c})
			p.Draws = append(p.Draws, device.Draw{Blend: device.Blend{Src: i, Dst: j}, Clip: Whole(x), First: n, Count: 1})
			Submit(t, d, f)
			got := Read(t, d, x).Pix[:4]
			for k := range 4 {
				want := min(1, s[k]*factor(i)+dst[k]*factor(j)) * 255
				if e := float64(got[k]) - want; e > 2 || e < -2 {
					t.Errorf("blend %d %d, channel %d: %d, want %.1f", i, j, k, got[k], want)
				}
			}
		}
	}
}

// Frames and textures come and go while the card is still busy with
// others, from several goroutines, and nothing piles up.
func testManyFrames(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	n := 60
	if testing.Short() {
		n = 15
	}
	var wg sync.WaitGroup
	for g := range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			target, err := d.NewTexture(device.BGRA8, 200, 100, true)
			if err != nil {
				t.Error(err)
				return
			}
			c := gfx.RGB(uint8(40*g), 100, 50)
			for i := range n {
				img, err := d.NewTexture(device.BGRA8, 50, 50, false)
				if err != nil {
					t.Error(err)
					return
				}
				f, err := d.NewFrame()
				if err != nil {
					t.Error(err)
					return
				}
				up := f.Upload(img, Whole(img), true)
				for k := range up {
					up[k] = uint8(i)
				}
				p := f.Pass(target, device.Clear, [4]float32{0, 0, 0, 1})
				// Many draws, but not one for each rectangle: Microsoft's
				// program for Direct3D 12 takes a third of a millisecond for
				// a draw.
				list := make([]device.Instance, 25)
				for x := range 80 + 2*i {
					for k := range list {
						at := int16((x*len(list) + k) % 200)
						list[k] = device.Instance{X0: at, X1: at + 1, Y1: 100, Paint: color(c)}
					}
					first := device.Add(&f.Instances, list...)
					p.Draws = append(p.Draws, device.Draw{Shader: device.Paint, Blend: device.Over, Clip: Whole(target), First: first, Count: len(list)})
				}
				f.Copy(target, image.Pt(10, 10), img, Whole(img))
				if i%7 == 3 && i != n-1 {
					d.Drop(f)
				} else if k, err := d.Submit(f); err != nil {
					t.Error(err)
					return
				} else if i%5 == 0 && !k.Wait(20*time.Second) {
					t.Error("a frame took too long")
				}
				img.Free()
				img.Free()
			}
			s := gfx.NewSurface(200, 100)
			if err := d.Read(target, Whole(target), s.Pix, s.Stride); err != nil {
				t.Error(err)
				return
			}
			if got := s.Pixel(5, 5); got != c {
				t.Errorf("%v, want %v", got, c)
			}
			if got := s.Pix[20*s.Stride+4*20]; int(got) != n-1 {
				t.Errorf("the copied picture has %d, want %d", got, n-1)
			}
		}()
	}
	wg.Wait()
}

// A frame with a mistake is refused, and the device goes on.
func testMistakes(t *testing.T, open func(testing.TB) device.Device) {
	d := open(t)
	e := open(t)
	x, s := Texture(t, d, device.BGRA8, 10, 10, true), Texture(t, d, device.R8, 10, 10, false)
	other, freed := Texture(t, e, device.BGRA8, 10, 10, true), Texture(t, d, device.BGRA8, 10, 10, true)
	freed.Free()
	big := image.Rect(0, 0, 11, 10)
	quad := func(f *device.Frame, w device.Draw) {
		w.First, w.Count, w.Clip = device.Add(&f.Instances, device.Instance{X1: 9, Y1: 9}), 1, Whole(x)
		p := f.Pass(x, device.Keep, [4]float32{})
		p.Draws = append(p.Draws, w)
	}
	draw := func(f *device.Frame, first, count int) {
		quad(f, device.Draw{})
		w := &f.Ops[0].Pass.Draws[0]
		w.First, w.Count = first, count
	}
	const missing, area, count, unknown = "missing, freed or another", " to ", "a draw of", "unknown shader or blend"
	for _, c := range []struct {
		name, want string
		make       func(f *device.Frame)
	}{
		{"other device", missing, func(f *device.Frame) { f.Pass(other, device.Keep, [4]float32{}) }},
		{"freed", missing, func(f *device.Frame) { f.Pass(freed, device.Keep, [4]float32{}) }},
		{"freed picture", missing, func(f *device.Frame) { quad(f, device.Draw{Textures: [device.Slots]device.Texture{freed}}) }},
		{"nil target", missing, func(f *device.Frame) { f.Pass(nil, device.Keep, [4]float32{}) }},
		{"nil upload", missing, func(f *device.Frame) { f.Ops = append(f.Ops, device.Op{}) }},
		{"no target", "no target", func(f *device.Frame) { f.Pass(s, device.Keep, [4]float32{}) }},
		{"load", "wrong Load", func(f *device.Frame) { f.Pass(x, device.Discard+1, [4]float32{}) }},
		{"large upload", area, func(f *device.Frame) { f.Upload(x, big, false) }},
		{"early upload", area, func(f *device.Frame) { f.Upload(x, big, true) }},
		{"offset", area, func(f *device.Frame) { f.Upload(x, Whole(x), false); f.Ops[0].Upload.Offset = 4 }},
		{"odd offset", area, func(f *device.Frame) { f.Texels.Append(1000); f.Upload(x, Whole(x), false); f.Ops[0].Upload.Offset = 1 }},
		{"huge offset", area, func(f *device.Frame) { f.Upload(x, Whole(x), false); f.Ops[0].Upload.Offset = math.MaxInt &^ 3 }},
		{"large copy", area, func(f *device.Frame) { f.Copy(x, image.Pt(1, 0), x, Whole(x)) }},
		{"formats", area, func(f *device.Frame) { f.Copy(x, image.Pt(0, 0), s, Whole(s)) }},
		{"overlap", area, func(f *device.Frame) { f.Copy(x, image.Pt(1, 1), x, image.Rect(0, 0, 5, 5)) }},
		{"negative", count, func(f *device.Frame) { draw(f, -1, 1) }},
		{"too many", count, func(f *device.Frame) { draw(f, 0, 2) }},
		{"huge", count, func(f *device.Frame) { draw(f, math.MaxInt, 1) }},
		{"huge count", count, func(f *device.Frame) { draw(f, 1, math.MaxInt) }},
		{"shader", unknown, func(f *device.Frame) { quad(f, device.Draw{Shader: device.NumShaders}) }},
		{"blend", unknown, func(f *device.Frame) { quad(f, device.Draw{Blend: device.Blend{Src: device.NumFactors}}) }},
		{"reads itself", "its own target", func(f *device.Frame) { quad(f, device.Draw{Textures: [device.Slots]device.Texture{x}}) }},
	} {
		f := Frame(t, d)
		c.make(f)
		if _, err := d.Submit(f); err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("%s: %v", c.name, err)
		}
		if err := d.Err(); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
	f := Frame(t, d)
	f.Instances.Append(maxStream + 4)
	if _, err := d.Submit(f); err == nil || !strings.Contains(err.Error(), "the card takes") {
		t.Errorf("too many instances: %v", err)
	}
	foreign, twice := Frame(t, e), Frame(t, d)
	if _, err := d.Submit(foreign); err == nil {
		t.Error("submitted another device's frame")
	}
	d.Drop(foreign)
	Submit(t, d, twice)
	if _, err := d.Submit(twice); err == nil {
		t.Error("submitted a frame twice")
	}
	a := Frame(t, d)
	d.Drop(a)
	d.Drop(a)
	if a, b := Frame(t, d), Frame(t, d); a == b {
		t.Error("two callers have one frame")
	}
	for _, size := range []image.Point{{0, 1}, {1, -1}, {1 << 30, 1}} {
		if _, err := d.NewTexture(device.R8, size.X, size.Y, false); err == nil {
			t.Errorf("a texture of %v", size)
		}
	}
	if err := d.Read(x, big, make([]byte, 1000), 44); err == nil {
		t.Error("read too much")
	}
	if err := d.Read(x, Whole(x), make([]byte, 100), 40); err == nil {
		t.Error("read into too little")
	}
	f = Frame(t, d)
	Fill(f, f.Pass(x, device.Discard, [4]float32{}), Whole(x), Whole(x), gfx.RGB(1, 2, 3), device.Replace)
	Submit(t, d, f)
	if got := Read(t, d, x).Pixel(9, 9); got != gfx.RGB(1, 2, 3) {
		t.Errorf("after the mistakes: %v", got)
	}
}
