package paint

import (
	"bytes"
	"errors"
	"hash/maphash"
	"image"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radui/gfx/gpu/internal/hangtest"
)

// noise is a picture without two pixels alike.
func noise(w, h int, seed uint64) *gfx.Surface {
	s := gfx.NewSurface(w, h)
	r := rand.New(rand.NewPCG(seed, 11))
	for i := 0; i < len(s.Pix); i += 4 {
		v := r.Uint32()
		s.Pix[i], s.Pix[i+1], s.Pix[i+2], s.Pix[i+3] = uint8(v), uint8(v>>8), uint8(v>>16), 255
	}
	return s
}

// randomTransform is one of the kinds that an app has: moved, scaled,
// mirrored or turned.
func randomTransform(r *rand.Rand) gfx.Affine {
	m := gfx.Translate(float64(r.IntN(900)-500), float64(r.IntN(700)-400))
	switch r.IntN(6) {
	case 0, 1:
		return m
	case 2:
		return gfx.Scale(1.5, 1.5).Then(m)
	case 3:
		return gfx.Scale(0.05+r.Float64()*3, 0.05+r.Float64()*3).Then(gfx.Translate(r.Float64(), r.Float64())).Then(m)
	case 4:
		return gfx.Scale(-1, 1).Then(gfx.Translate(300, 0)).Then(m)
	}
	return gfx.Rotate(r.Float64() * 7).Then(gfx.Scale(0.2+r.Float64()*2, 0.2+r.Float64()*2)).Then(m)
}

// No pixel outside of sampledPart shows.
func TestSampledPart(t *testing.T) {
	const w, h = 60, 40
	r := rand.New(rand.NewPCG(3, 1))
	small := 0
	for i := range 4000 {
		size := image.Pt(1+r.IntN(90), 1+r.IntN(90))
		g := gfx.Pattern{Image: noise(size.X, size.Y, uint64(i)), RepeatX: r.IntN(3) == 0, RepeatY: r.IntN(3) == 0, Nearest: r.IntN(2) == 0}
		g.Transform = randomTransform(r)
		g.Transform.E, g.Transform.F = g.Transform.E/8, g.Transform.F/8
		m, ok := g.Transform.Invert()
		if !ok {
			continue
		}
		box := image.Rect(r.IntN(w), r.IntN(h), 1+r.IntN(w), 1+r.IntN(h))
		if box.Empty() {
			continue
		}
		kind := uint32(0)
		if g.RepeatX {
			kind |= tileX
		}
		if g.RepeatY {
			kind |= tileY
		}
		whole := i%3 == 0 // DrawImage, which has the edge's pixels outside
		if whole {
			kind = clampEdges
		}
		part := sampledPart(m, kind, box, size)
		if part.Empty() || !part.In(image.Rectangle{Max: size}) {
			t.Fatalf("part %v of %v", part, size)
		}
		if part.Dx()*part.Dy() < size.X*size.Y/2 {
			small++
		}
		other := gfx.NewSurface(size.X, size.Y)
		copy(other.Pix, g.Image.Pix)
		for y := range size.Y {
			for x := range size.X {
				if !image.Pt(x, y).In(part) {
					other.Set(x, y, gfx.RGB(255, 0, 255))
				}
			}
		}
		var got [2]*gfx.Surface
		for k, img := range []*gfx.Surface{g.Image, other} {
			s := gfx.NewSurface(w, h)
			s.ClipRect(gfx.Rect{X: float64(box.Min.X), Y: float64(box.Min.Y), W: float64(box.Dx()), H: float64(box.Dy())})
			if whole {
				s.SetTransform(g.Transform)
				s.DrawImage(img, gfx.Rect{W: float64(size.X), H: float64(size.Y)})
			} else {
				p := g
				p.Image = img
				s.FillRect(gfx.Rect{W: w, H: h}, p)
			}
			got[k] = s
		}
		if !bytes.Equal(got[0].Pix, got[1].Pix) {
			t.Fatalf("%d: pixels outside of %v show: box %v, transform %v, kind %d, size %v", i, part, box, g.Transform, kind, size)
		}
	}
	if small < 500 {
		t.Errorf("only %d parts were small", small)
	}
	for _, m := range []gfx.Affine{{A: math.NaN(), D: 1}, {A: math.Inf(1), D: 1}, {A: 1e300, D: 1e300}} {
		if p := sampledPart(m, clampEdges, image.Rect(0, 0, 9, 9), image.Pt(5, 5)); p.Empty() || !p.In(image.Rect(0, 0, 5, 5)) {
			t.Errorf("%v: %v", m, p)
		}
	}
}

// Parts of large pictures whose pixels change without a word look as if
// they were new each time.
func TestLargePicture(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLargePicture(t) })()
	const w, h = 320, 240
	d := open(t)
	p, forgetful := New(d, 16<<20), New(d, 16<<20)
	defer p.Close()
	defer forgetful.Close()
	c, fresh := newCanvas(t, p, w, h), newCanvas(t, forgetful, w, h)
	defer c.Close()
	defer fresh.Close()
	want := gfx.NewSurface(w, h)
	seeds := 60
	if testing.Short() {
		seeds = 15
	}
	for seed := range uint64(seeds) {
		r := rand.New(rand.NewPCG(seed, 12))
		// One with a stride, and two in the same memory.
		all := noise(700, 500, seed)
		pics := []*gfx.Surface{all, noise(257, 256, seed+100), {Pix: all.Pix[:400*all.Stride], Stride: all.Stride, W: 600, H: 400}}
		for range 4 {
			for range r.IntN(3) {
				s := pics[r.IntN(len(pics))]
				s.Set(r.IntN(s.W), r.IntN(s.H), gfx.RGB(uint8(r.IntN(256)), 0, 0))
			}
			scene := r.Uint64N(2) // often the same as before
			draw := func(x gfx.Canvas) {
				q := rand.New(rand.NewPCG(seed, scene))
				for range 6 {
					clear(forgetful.places)
					x.Save()
					x.ClipRect(gfx.Rect{X: float64(q.IntN(w)), Y: float64(q.IntN(h)), W: float64(1 + q.IntN(90)), H: float64(1 + q.IntN(60))})
					s := pics[q.IntN(len(pics))]
					if m := randomTransform(q); q.IntN(2) == 0 {
						x.SetTransform(m)
						x.DrawImage(s, gfx.Rect{W: float64(s.W), H: float64(s.H)})
					} else {
						x.FillRect(gfx.Rect{W: w, H: h}, gfx.Pattern{Image: s, Transform: m, RepeatX: true, RepeatY: q.IntN(2) == 0, Nearest: q.IntN(2) == 0})
					}
					x.Restore()
				}
			}
			twice(t, c, want, draw)
			begin(t, fresh)
			draw(fresh)
			end(t, fresh)
			got := read(t, c)
			if !bytes.Equal(got.Pix, read(t, fresh).Pix) {
				t.Fatalf("seed %d: old pixels", seed)
			}
			// A few turned samples are on the edge between two pixels.
			if n, worst := difference(got, want, 1); n > 10 {
				t.Fatalf("seed %d: %d pixels, %s", seed, n, worst)
			}
		}
	}
	if len(p.places) == 0 {
		t.Error("no place is known")
	}
}

// A frozen picture isn't read again, whatever its size, and drawn as it was
// when it was frozen last.
func TestFrozenPicture(t *testing.T) {
	defer hangtest.Scene(t, func() { TestFrozenPicture(t) })()
	d := open(t)
	p := New(d, 16<<20)
	defer p.Close()
	c := newCanvas(t, p, 320, 300)
	defer c.Close()
	for _, size := range []int{12, 300} {
		s := noise(size, size, 1)
		all := gfx.Rect{W: float64(size), H: float64(size)}
		// drawn draws a part of the picture, and reports whether the canvas
		// shows it as it is now.
		drawn := func(clip gfx.Rect) bool {
			begin(t, c)
			c.Clear(gfx.RGB(0, 0, 0))
			c.ClipRect(clip)
			c.DrawImage(s, all)
			end(t, c)
			at := image.Pt(int(clip.X), int(clip.Y))
			return read(t, c).At(at.X, at.Y) == s.At(at.X, at.Y)
		}
		change := func() {
			for i := range s.Pix {
				if i%4 != 3 {
					s.Pix[i] ^= 0x40
				}
			}
		}
		corner := gfx.Rect{X: 5, Y: 5, W: 3, H: 3}
		drawn(all)
		change()
		if !drawn(all) {
			t.Fatalf("%d: not frozen, but not read", size)
		}
		for range 2 {
			s.Freeze()
			for range 4 { // a small one isn't kept at once
				if !drawn(corner) {
					t.Fatalf("%d: wrong when it was frozen", size)
				}
			}
			change()
			for _, clip := range []gfx.Rect{all, corner} {
				if drawn(clip) {
					t.Errorf("%d: it was read though it is frozen", size)
				}
			}
		}
		s.Freeze()
		if !drawn(all) {
			t.Errorf("%d: not read after it was frozen again", size)
		}
		s.Clear(gfx.RGB(10, 20, 30))
		if !drawn(all) {
			t.Errorf("%d: drawn on since it was frozen, but not read", size)
		}
		// Another one in the same memory.
		s = &gfx.Surface{Pix: s.Pix, Stride: s.Stride, W: size, H: size}
		change()
		if !drawn(all) {
			t.Errorf("%d: another picture at the same place isn't read", size)
		}
	}
}

// A frozen picture is drawn as it is, also after its page of the atlas was
// emptied for others or freed.
func TestFrozenPictureMoves(t *testing.T) {
	for _, z := range []struct {
		name        string
		cache       int
		size        int // of the frozen one
		n, w, h, of int // others are drawn n times, of a frame
	}{{"emptied", 64 << 20, 128, 700, 128, 128, 50}, {"freed", 40 << 20, 32, 8, 1500, 1400, 1}} {
		var scene func(t *testing.T)
		scene = func(t *testing.T) {
			defer hangtest.Scene(t, func() { scene(t) })()
			p := New(open(t), z.cache)
			defer p.Close()
			c := newCanvas(t, p, 128, 128)
			defer c.Close()
			s := noise(z.size, z.size, 1)
			s.Freeze()
			draw := func(ss ...*gfx.Surface) {
				t.Helper()
				begin(t, c)
				for _, s := range ss {
					c.DrawImage(s, gfx.Rect{W: float64(s.W), H: float64(s.H)})
				}
				end(t, c)
			}
			for range 4 {
				draw(s)
			}
			for i := 0; i < z.n; i += z.of {
				var ss []*gfx.Surface
				for j := range z.of {
					ss = append(ss, noise(z.w, z.h, uint64(i+j+2)))
				}
				draw(ss...)
				draw(ss...)
			}
			draw(s)
			got, wrong := read(t, c), 0
			for y := range s.H {
				for x := range s.W {
					if got.At(x, y) != s.At(x, y) {
						wrong++
					}
				}
			}
			if wrong > 0 {
				t.Errorf("%d of %d pixels are wrong", wrong, s.W*s.H)
			}
		}
		t.Run(z.name, scene)
	}
}

// Only what is drawn of a large picture is read, and one that changes in
// the same frame is drawn each time as it is then.
func TestLargePictureTiles(t *testing.T) {
	defer hangtest.Scene(t, func() { TestLargePictureTiles(t) })()
	p := New(open(t), 64<<20)
	defer p.Close()
	c := newCanvas(t, p, 64, 64)
	defer c.Close()
	s := noise(1000, 700, 1)
	draw := func(x, y int) (sent int) {
		n := c.f.Texels.Len()
		c.Save()
		c.ClipRect(gfx.Rect{X: 8, Y: 8, W: 10, H: 20})
		c.DrawImage(s, gfx.Rect{X: float64(-x), Y: float64(-y), W: 1000, H: 700})
		c.Restore()
		return c.f.Texels.Len() - n
	}
	frame := func(what string, uploads bool, f func() int) {
		t.Helper()
		begin(t, c)
		if n := f(); n > 0 != uploads {
			t.Errorf("%s: %d bytes are sent", what, n)
		}
		end(t, c)
	}
	frame("new", true, func() int { return draw(0, 0) })
	frame("again", false, func() int { return draw(300, 300) })
	s.Set(900, 600, gfx.RGB(1, 2, 3))
	frame("changed elsewhere", false, func() int { return draw(300, 300) })
	frame("where it changed", true, func() int { return draw(885, 585) })
	at(t, read(t, c), 15, 15, gfx.RGB(1, 2, 3))
	frame("there again", false, func() int { return draw(885, 585) })
	frame("while it changes", true, func() int {
		n := draw(885, 585)
		s.Set(900, 600, gfx.RGB(3, 2, 1))
		c.Translate(20, 0)
		return n + draw(885, 585)
	})
	got := read(t, c)
	at(t, got, 15, 15, gfx.RGB(1, 2, 3))

	// What isn't kept any more leaves nothing behind.
	p.mu.Lock()
	p.evict(false, 0, time.Time{})
	p.mu.Unlock()
	if len(p.places) != 0 || p.size != 0 {
		t.Errorf("%d places, %d bytes", len(p.places), p.size)
	}
	frame("forgotten", true, func() int { return draw(0, 0) })
	p.mu.Lock()
	for i := range 3 * mostPlaces {
		p.places[place{stride: i}] = placed{}
	}
	p.mu.Unlock()
	s.Set(0, 0, gfx.RGB(9, 9, 9))
	frame("full", true, func() int { return draw(0, 0) })
	if len(p.places) != 1 {
		t.Errorf("%d places", len(p.places))
	}
}

// The hashes don't depend on how many goroutines read the picture, and each
// belongs to its own tile (#372).
func TestTiles(t *testing.T) {
	p := &Painter{seed: maphash.MakeSeed()}
	const w, h = 2100, 1301 // the last tiles are smaller
	s := noise(w, h, 5)
	all := tilesOf(image.Rect(0, 0, w, h))
	many := p.tiles(s, all)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	one := p.tiles(s, all)
	runtime.GOMAXPROCS(8) // also on a machine with one core
	if !slices.Equal(one, many) || !slices.Equal(one, p.tiles(s, all)) {
		t.Fatal("the hashes depend on the number of goroutines")
	}
	part := image.Rect(1, 3, all.Max.X, 35)
	got := p.tiles(s, part)
	for i, x := range got {
		if want := one[(part.Min.Y+i/part.Dx())*all.Dx()+part.Min.X+i%part.Dx()]; x != want {
			t.Fatalf("tile %d of a part is another one", i)
		}
	}
	for _, at := range []image.Point{{0, 0}, {tileW - 1, tileH}, {w - 1, h - 1}, {777, 1000}} {
		s.Pix[at.Y*s.Stride+4*at.X] ^= 1
		changed := p.tiles(s, all)
		for i := range changed {
			if is, want := changed[i] != one[i], i == at.Y/tileH*all.Dx()+at.X/tileW; is != want {
				t.Errorf("pixel %v: tile %d has changed: %v", at, i, is)
			}
		}
		s.Pix[at.Y*s.Stride+4*at.X] ^= 1
	}
	// What an app does wrong can be recovered from.
	defer func() {
		if recover() == nil {
			t.Error("no panic without the last row")
		}
	}()
	s.Pix = s.Pix[:len(s.Pix)-4]
	p.tiles(s, all)
}

// BenchmarkPicture draws an opaque picture that the card has: a text cursor
// on it, and all of it.
func BenchmarkPicture(b *testing.B) {
	p := New(open(b), 256<<20)
	defer p.Close()
	c := newCanvas(b, p, 3840, 2160)
	defer c.Close()
	for _, z := range []struct {
		name string
		w, h int
	}{{"640x400", 640, 400}, {"1920x1080", 1920, 1080}, {"3840x2160", 3840, 2160}, {"3840x2160 frozen", 3840, 2160}} {
		s := noise(z.w, z.h, 1)
		if strings.HasSuffix(z.name, "frozen") {
			s.Freeze()
		}
		all := gfx.Rect{W: float64(z.w), H: float64(z.h)}
		begin(b, c)
		c.DrawImage(s, all)
		if _, err := c.End(nil); err != nil { // the card has it from here on
			b.Fatal(err)
		}
		for name, clip := range map[string]gfx.Rect{"cursor": {X: 8, Y: 8, W: 10, H: 20}, "row": {Y: 40, W: 3840, H: 20}, "all": all} {
			b.Run(z.name+"/"+name, func(b *testing.B) {
				for left := b.N; left > 0; {
					b.StopTimer()
					begin(b, c)
					c.DrawImage(s, all)
					n := min(left, 1000) // or the frame gets too long, and is sent
					left -= n
					b.StartTimer()
					for range n {
						c.Save()
						c.ClipRect(clip)
						c.DrawImage(s, all)
						c.Restore()
					}
					b.StopTimer()
					c.fail(errors.New("it isn't to be sent"))
					c.End(nil)
				}
			})
		}
	}
}
