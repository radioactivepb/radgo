package paint

import (
	"encoding/binary"
	"fmt"
	"image"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/internal/vidframe"
	"git.radon.win/radon/radgo/internal/yuv"
	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/media"
	"git.radon.win/radon/radgo/radlib/video"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/device"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// newFrame returns a frame with waves of all colours, and noise.
func newFrame(t testing.TB, f video.Format, w, h int, seed uint64) *video.Frame {
	t.Helper()
	v, err := video.NewFrame(f, w, h)
	if err != nil {
		t.Fatal(err)
	}
	r := rand.New(rand.NewPCG(seed, 1))
	for i := range f.Planes() {
		_, rows := f.PlaneSize(i, w, h)
		n, size := v.Stride[i]/f.SampleBytes(), f.SampleBytes()
		for y := range rows {
			for x := range n {
				s := 0.5 + 0.4*math.Sin(float64(x*(i+1)+y*3+int(seed)*40)/17)*math.Cos(float64(y*(i+2))/23) + 0.1*(r.Float64()-0.5)
				k := v.Planes[i][y*v.Stride[i]+x*size:]
				if size == 1 {
					k[0] = byte(s * 255)
					continue
				}
				q := uint16(s * float64(int(1)<<f.Bits()-1))
				if f == video.P010 {
					q <<= 6
				}
				binary.LittleEndian.PutUint16(k, q)
			}
		}
	}
	return v
}

// sample returns a sample of plane i of the three that the conversion has.
func sample(f *video.Frame, i, x, y int) float64 {
	k, step, size := i, 1, f.Format.SampleBytes()
	switch f.Format.Planes() {
	case 1:
		k = 0
	case 2:
		if i > 0 {
			k, step = 1, 2
		}
	}
	n, rows := f.Format.PlaneSize(k, f.Width, f.Height)
	n /= step * size
	x, y = min(max(x, 0), n-1), min(max(y, 0), rows-1)
	x *= step
	if i == 2 && step == 2 {
		x++
	}
	b := f.Planes[k][y*f.Stride[k]+x*size:]
	if size == 1 {
		return float64(b[0])
	}
	return float64(binary.LittleEndian.Uint16(b))
}

// shownSample is sample for a frame of which maybe only every other row is shown.
func shownSample(f *video.Frame, i, x, y int) float64 {
	rows := vidframe.Rows(f)
	_, h := f.Format.PlaneSize(min(i, f.Format.Planes()-1), f.Width, f.Height)
	if y = min(max(y, 0), h-1); rows == 0 || y&1 == rows-1 {
		return sample(f, i, x, y)
	}
	at := func(d int) float64 {
		if y+d < 0 || y+d >= h {
			d = -d
		}
		return sample(f, i, x, y+d)
	}
	most := 255.
	if f.Format.SampleBytes() == 2 {
		most = 65535
	}
	return min(max((9*(at(-1)+at(1))-at(-3)-at(3)+4*at(0)-2*(at(-2)+at(2)))/16, 0), most)
}

// samples are those of shownSample for a whole frame.
type samples [3]struct {
	w, h int
	v    []float64
}

func allSamples(f *video.Frame) *samples {
	s := &samples{}
	for i := range s {
		p := &s[i]
		k := min(i, f.Format.Planes()-1)
		n, rows := f.Format.PlaneSize(k, f.Width, f.Height)
		p.w, p.h = n/f.Format.SampleBytes(), rows
		if f.Format.Planes() == 2 && i > 0 {
			p.w /= 2
		}
		for y := range p.h {
			for x := range p.w {
				p.v = append(p.v, shownSample(f, i, x, y))
			}
		}
	}
	return s
}

func (s *samples) at(i, x, y int) float64 {
	p := &s[i]
	return p.v[min(max(y, 0), p.h-1)*p.w+min(max(x, 0), p.w-1)]
}

// slowly draws f, with its samples, on s in the plainest way: what a card should
// come to.
func slowly(s *gfx.Surface, f *video.Frame, all *samples, m gfx.Affine, box image.Rectangle) {
	p, ok := yuv.NewPlace(m, vidframe.Chroma(f), image.Rect(0, 0, s.W, s.H))
	if !ok {
		panic("no place")
	}
	conv := vidframe.Conversion(f)
	for y := box.Min.Y; y < box.Max.Y; y++ {
		for x := box.Min.X; x < box.Max.X; x++ {
			var v [3]float64
			for i := range v {
				u, w := p.X, p.Y
				if i > 0 {
					u, w = p.CX, p.CY
				}
				for j := range p.Taps * p.Taps {
					qx, qy := p.Taps*x+j%p.Taps, p.Taps*y+j/p.Taps
					a, wa := yuv.Split(u.At(qx, qy))
					b, wb := yuv.Split(w.At(qx, qy))
					fa, fb := float64(wa)/256, float64(wb)/256
					v[i] += (1-fb)*((1-fa)*all.at(i, a, b)+fa*all.at(i, a+1, b)) + fb*((1-fa)*all.at(i, a, b+1)+fa*all.at(i, a+1, b+1))
				}
				v[i] /= float64(p.Taps * p.Taps)
			}
			var rgb [3]float64
			for i, r := range conv.M {
				rgb[i] = r[0]*v[0] + r[1]*v[1] + r[2]*v[2] + r[3]
			}
			d := s.Pix[y*s.Stride+4*x:][:4]
			if conv.Tables != nil {
				d[2], d[1], d[0] = conv.Tables.Show(float32(rgb[0]), float32(rgb[1]), float32(rgb[2]))
			} else {
				for i := range rgb {
					d[2-i] = byte(min(max(rgb[i], 0), 255) + 0.5)
				}
			}
			d[3] = 255
		}
	}
}

var hdr = media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}

func allFormats() (fs []video.Format) {
	for f := video.Format(1); f.Valid(); f++ {
		fs = append(fs, f)
	}
	return fs
}

// noWide is a card without textures of 16 bits.
type noWide struct{ *noRead }

func (d noWide) Info() device.Info {
	i := d.noRead.Info()
	i.Missing |= 1<<device.R16 | 1<<device.RG16
	return i
}

func (d noWide) NewTexture(f device.Format, w, h int, target bool) (device.Texture, error) {
	if !d.Info().Has(f) {
		return nil, fmt.Errorf("a texture of format %d", f)
	}
	return d.noRead.NewTexture(f, w, h, target)
}

// Each format in each kind of place has the colours that it should have.
func TestVideo(t *testing.T) {
	defer hangtest.Scene(t, func() { TestVideo(t) })()
	const w, h = 128, 96
	d := open(t)
	wide := newCanvas(t, New(d, 1<<20), w, h)
	narrow := newCanvas(t, New(noWide{d.(*noRead)}, 1<<20), w, h)
	for _, c := range []*Canvas{wide, narrow} {
		defer c.p.Close()
		defer c.Close()
	}
	formats := allFormats()
	sizes := []image.Point{{w, h}, {51, 37}, {200, 150}, {701, 33}, {1, 1}}
	colors := []media.ColorInfo{{}, {FullRange: true, Matrix: 1}, hdr, {}, {}}
	look := func(v *video.Frame, size, j int) {
		v.Color = colors[j]
		v.Interlaced, v.TopFirst = j > 2, j == 3
		v.Chroma = video.ChromaSite(size % 4)
	}
	type picture struct {
		v     *video.Frame
		wants []*gfx.Surface // one for each of colors
	}
	for at, x := range ahead(len(formats)*len(sizes), func(at int) picture {
		i := at % len(sizes)
		size := sizes[i]
		x := picture{v: newFrame(t, formats[at/len(sizes)], size.X, size.Y, uint64(i))}
		m := gfx.Translate(-9, -5).Then(gfx.Scale(float64(size.X)/100, float64(size.Y)/80))
		var all *samples
		for j := range colors {
			if look(x.v, i, j); j == 0 || x.v.Interlaced {
				all = allSamples(x.v)
			}
			want := gfx.NewSurface(w, h)
			slowly(want, x.v, all, m, image.Rect(9, 5, 9+100, 5+80))
			x.wants = append(x.wants, want)
		}
		return x
	}) {
		for _, c := range []*Canvas{wide, narrow} {
			if c == narrow && x.v.Format.SampleBytes() == 1 {
				continue
			}
			for j, want := range x.wants {
				look(x.v, at%len(sizes), j)
				begin(t, c)
				c.Clear(gfx.Color{})
				x.v.Draw(c, gfx.Rect{X: 9, Y: 5, W: 100, H: 80})
				end(t, c)
				got := gfx.NewSurface(w, h)
				if err := d.(*noRead).Device.Read(c.Texture(), image.Rect(0, 0, w, h), got.Pix, got.Stride); err != nil {
					t.Fatal(err)
				}
				limit, some := 1, 0
				if c == narrow {
					limit = 2
				}
				if c == narrow && x.v.Color == hdr {
					limit, some = 12, 100 // the curve is steep in the dark, and 8 bits are few
				}
				if n, worst := difference(got, want, limit); n > some {
					t.Errorf("%v of %v, %+v, narrow %v: %d pixels, %s", x.v.Format, sizes[at%len(sizes)], x.v.Color, c == narrow, n, worst)
				}
			}
		}
	}
}

// Turned, cut, faded and in layers a video looks as on a Surface.
func TestVideoPlaces(t *testing.T) {
	defer hangtest.Scene(t, func() { TestVideoPlaces(t) })()
	const w, h = 160, 120
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	v := newFrame(t, video.NV12, 80, 60, 1)
	round := new(gfx.Path).RoundRect(gfx.Rect{X: 20, Y: 20, W: 100, H: 80}, 20)
	for name, x := range map[string]struct {
		draw  func(x gfx.Canvas)
		limit int
	}{
		"twice":    {func(x gfx.Canvas) { v.Draw(x, gfx.Rect{W: w, H: h}) }, 1},
		"turned":   {func(x gfx.Canvas) { x.Translate(120, 0); x.Rotate(math.Pi / 2); v.Draw(x, gfx.Rect{W: 80, H: 60}) }, 1},
		"upside":   {func(x gfx.Canvas) { x.Translate(100, 90); x.Rotate(math.Pi); v.Draw(x, gfx.Rect{W: 80, H: 60}) }, 1},
		"mirrored": {func(x gfx.Canvas) { x.Translate(100, 0); x.Scale(-1, 1); v.Draw(x, gfx.Rect{W: 80, H: 60}) }, 1},
		"clipped": {func(x gfx.Canvas) {
			x.ClipRect(gfx.Rect{X: 13, Y: 7, W: 71, H: 50})
			v.Draw(x, gfx.Rect{X: -8, Y: 3, W: w, H: h})
		}, 1},
		"rounded": {func(x gfx.Canvas) { x.ClipPath(round); v.Draw(x, gfx.Rect{W: w, H: h}) }, 2},
		"faded":   {func(x gfx.Canvas) { x.SetAlpha(0.4); v.Draw(x, gfx.Rect{W: w, H: h}) }, 2},
		"modes": {func(x gfx.Canvas) {
			x.FillRect(gfx.Rect{X: 10, Y: 10, W: 90, H: 90}, gfx.RGB(200, 40, 90))
			x.SetBlendMode(gfx.Multiply)
			v.Draw(x, gfx.Rect{W: 80, H: 60})
			x.SetBlendMode(gfx.Plus)
			v.Draw(x, gfx.Rect{X: 80, W: 80, H: 60})
			x.SetBlendMode(gfx.Src)
			x.ClipRect(gfx.Rect{X: 5, Y: 60, W: 150, H: 60})
			v.Draw(x, gfx.Rect{Y: 60, W: 80, H: 60})
		}, 2},
		"layer": {func(x gfx.Canvas) {
			x.ClipRect(gfx.Rect{X: 31, Y: 17, W: 90, H: 90})
			x.SaveLayer(0.7, gfx.SrcOver)
			v.Draw(x, gfx.Rect{W: w, H: h})
			x.Restore()
		}, 2},
		"with others": {func(x gfx.Canvas) {
			x.FillRect(gfx.Rect{W: 50, H: 50}, gfx.RGB(1, 2, 3))
			v.Draw(x, gfx.Rect{X: 20, Y: 20, W: 80, H: 60})
			x.Fill(round, gfx.LinearGradient{End: gfx.Pt(100, 0), Stops: []gfx.Stop{{Color: gfx.RGBA(255, 0, 0, 90)}, {Offset: 1, Color: gfx.RGBA(0, 0, 255, 90)}}})
			v.Draw(x, gfx.Rect{X: 60, Y: 50, W: 80, H: 60})
		}, 2},
		"no size": {func(x gfx.Canvas) {
			v.Draw(x, gfx.Rect{})
			x.Scale(0, 1)
			v.Draw(x, gfx.Rect{W: w, H: h})
		}, 0},
		"huge": {func(x gfx.Canvas) { v.Draw(x, gfx.Rect{X: -1e7, Y: -1e7, W: 2e7, H: 2e7}) }, 3},
	} {
		got, want := both(t, c, x.draw)
		if n, worst := difference(got, want, x.limit); n > 0 {
			t.Errorf("%s: %d pixels, %s", name, n, worst)
		}
	}
}

// uploads counts the bytes that are uploaded and the textures.
type uploads struct {
	device.Device
	bytes int
	fail  bool
}

func (u *uploads) Submit(f *device.Frame) (device.Ticket, error) {
	u.bytes = f.Texels.Len()
	if u.fail {
		u.fail = false
		u.Device.Drop(f)
		return nil, device.ErrBusy
	}
	return u.Device.Submit(f)
}

// A frame is uploaded once, and the textures of old frames are used again and
// given back in the end.
func TestVideoFilms(t *testing.T) {
	defer hangtest.Scene(t, func() { TestVideoFilms(t) })()
	const w, h = 64, 48
	d := &uploads{Device: open(t)}
	p := New(d, 1<<20)
	p.restIn = time.Hour // a slow computer isn't at rest
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	show := func(f *video.Frame) int {
		begin(t, c)
		if f != nil {
			f.Draw(c, gfx.Rect{W: w, H: h})
		}
		c.End(nil)
		return d.bytes
	}
	films := func() int { p.mu.Lock(); defer p.mu.Unlock(); return len(p.films) }
	seen := map[device.Texture]bool{}
	for i := range 10 {
		f := newFrame(t, video.I420, w, h, uint64(i))
		if n := show(f); n != w*h*3/2 {
			t.Errorf("frame %d: %d bytes for the first time", i, n)
		}
		if n := show(f); n != 0 {
			t.Errorf("frame %d: %d bytes for the second time", i, n)
		}
		p.mu.Lock()
		for _, x := range p.films {
			seen[x.luma] = true
		}
		p.mu.Unlock()
		f.Release()
	}
	tv := newFrame(t, video.I420, w, h, 11)
	tv.Interlaced = true
	if later, a := tv.Split(), show(tv); a != w*h*3/2 || show(later) != 0 {
		t.Errorf("%d bytes for the first picture of a frame, or some for the second", a)
	}
	if len(seen) != 2 || films() != 2 {
		t.Errorf("%d textures for ten frames, %d are kept", len(seen), films())
	}
	// A frame that is lost is uploaded again.
	f := newFrame(t, video.NV12, w, h, 1)
	d.fail = true
	show(f)
	if n := show(f); n != w*h*3/2 {
		t.Errorf("%d bytes after a lost frame", n)
	}
	// Two canvases at a time: either may be submitted first, or not at all.
	e := newCanvas(t, p, w, h)
	defer e.Close()
	g := newFrame(t, video.NV12, w, h, 2)
	begin(t, c)
	begin(t, e)
	g.Draw(c, gfx.Rect{W: w, H: h})
	g.Draw(e, gfx.Rect{W: w, H: h})
	end(t, e)
	if d.bytes != w*h*3/2 {
		t.Errorf("%d bytes for the second canvas", d.bytes)
	}
	end(t, c)
	if n := show(g); n != 0 {
		t.Errorf("%d bytes for a frame that two canvases had", n)
	}
	// At rest one stays, and none when others were drawn for long.
	p.mu.Lock()
	p.restIn = 50 * time.Millisecond
	if p.resting != nil {
		p.resting.Stop()
		p.resting = nil
	}
	p.mu.Unlock()
	show(g)
	for end := time.Now().Add(5 * time.Second); films() > 1 && time.Now().Before(end); {
		time.Sleep(10 * time.Millisecond)
	}
	if n := films(); n != 1 {
		t.Errorf("%d frames at rest", n)
	}
	for range 70 {
		show(nil)
	}
	if n := films(); n != 0 {
		t.Errorf("%d frames after 70 without a video", n)
	}
}

// The largest frames, those of the largest numbers, and planes with room
// between the rows.
func TestVideoStrides(t *testing.T) {
	defer hangtest.Scene(t, func() { TestVideoStrides(t) })()
	const w, h = 100, 60
	d := open(t)
	p := New(d, 1<<20)
	defer p.Close()
	c := newCanvas(t, p, w, h)
	defer c.Close()
	for _, f := range allFormats() {
		v := newFrame(t, f, 33, 21, 5)
		u := &video.Frame{Width: v.Width, Height: v.Height, Format: f}
		for i := range f.Planes() {
			n, rows := f.PlaneSize(i, v.Width, v.Height)
			u.Stride[i] = n + 6*(i+1)
			u.Planes[i] = make([]byte, u.Stride[i]*(rows-1)+n)
			for y := range rows {
				copy(u.Planes[i][y*u.Stride[i]:][:n], v.Planes[i][y*v.Stride[i]:])
			}
		}
		draw := func(v *video.Frame) *gfx.Surface {
			begin(t, c)
			v.Draw(c, gfx.Rect{W: w, H: h})
			end(t, c)
			return read(t, c)
		}
		if n, worst := difference(draw(u), draw(v), 0); n > 0 {
			t.Errorf("%v: %d pixels, %s", f, n, worst)
		}
	}
}

func BenchmarkVideo(b *testing.B) {
	d := open(b)
	p := New(d, 64<<20)
	defer p.Close()
	c := newCanvas(b, p, 1920, 1080)
	defer c.Close()
	for _, f := range []video.Format{video.NV12, video.I420, video.P010} {
		v := newFrame(b, f, 1920, 1080, 1)
		b.Run(fmt.Sprintf("%v/new", f), func(b *testing.B) {
			for b.Loop() {
				v.Release()
				begin(b, c)
				v.Draw(c, gfx.Rect{W: 1920, H: 1080})
				end(b, c)
			}
		})
	}
	v := newFrame(b, video.I420, 1920, 1080, 1)
	x := &film{luma: fakeTexture{image.Pt(1920, 1080), device.R8}, chroma: fakeTexture{image.Pt(960, 540), device.RG8}}
	b.Run("copy", func(b *testing.B) {
		f := new(device.Frame)
		for b.Loop() {
			f.Reset()
			x.upload(f, v)
		}
	})
}

type fakeTexture struct {
	size   image.Point
	format device.Format
}

func (t fakeTexture) Size() image.Point     { return t.size }
func (t fakeTexture) Format() device.Format { return t.format }
func (t fakeTexture) Free()                 {}
