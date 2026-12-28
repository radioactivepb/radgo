package gfx

import (
	"bytes"
	"encoding/binary"
	"image"
	"math/rand/v2"
	"runtime"
	"testing"
)

// slowDrawImage is DrawImage a pixel at a time, as it was before the faster
// ways: they are to paint the same.
func slowDrawImage(s, src *Surface, dst Rect) {
	srcFromUser := Translate(-dst.X, -dst.Y).Then(Scale(float64(src.W)/dst.W, float64(src.H)/dst.H))
	inv, ok := s.st.xf.Invert()
	if !ok {
		return
	}
	m := inv.Then(srcFromUser)
	if m.A == 1 && m.D == 1 && m.B == 0 && m.C == 0 && isInt(m.E) && isInt(m.F) && s.st.cm == nil && s.st.fade == 0 && s.st.mode == SrcOver {
		if r := src.Bounds().Add(image.Pt(-toInt(m.E), -toInt(m.F))).Intersect(s.st.clip); !r.Empty() {
			s.blitRows(src, -toInt(m.E), -toInt(m.F), r, false)
		}
		return
	}
	var p Path
	polys := p.Rect(dst).flatten(s.st.xf, s.tol())
	box, ok := polyBounds(polys)
	if !ok {
		return
	}
	s.compose(box, func() { s.fillPolys(polys, NonZero, &imagePainter{src: src, m: m}) })
}

// noise returns a picture of random pixels: whole rows and runs of opaque and
// of empty ones among others, a few of which have more colour than alpha.
func noise(r *rand.Rand, w, h int) *Surface {
	s := NewSurfaceFrom(make([]byte, h*(w*4+8)+8), w, h, w*4+8)
	kind, left := 0, 0
	for y := range h {
		for x := range w {
			if left == 0 {
				kind, left = r.IntN(4), 1+r.IntN(40)
			}
			left--
			p := s.Pix[y*s.Stride+x*4:][:4]
			a := uint8(255)
			switch kind {
			case 1:
				a = 0
			case 2:
				a = uint8(r.IntN(256))
			}
			for i := range 3 {
				p[i] = mul255(uint8(r.IntN(256)), a)
			}
			p[3] = a
			if kind == 3 && r.IntN(3) == 0 {
				p[r.IntN(4)] = uint8(r.IntN(256))
			}
		}
	}
	return s
}

func checkSame(t *testing.T, seed, n int, large bool) {
	t.Helper()
	r := rand.New(rand.NewPCG(uint64(seed), 1))
	size := func() int {
		if large {
			return 300 + r.IntN(500)
		}
		return 1 + r.IntN(60)
	}
	for i := range n {
		src := noise(r, size(), size())
		if large && i%2 == 0 {
			src = picture(size(), size(), true)
		}
		a := noise(r, size(), size())
		b := NewSurfaceFrom(bytes.Clone(a.Pix), a.W, a.H, a.Stride)
		pos := func(most int) float64 {
			v := float64(r.IntN(2*most+1) - most)
			if r.IntN(3) == 0 {
				v += r.Float64()
			}
			return v
		}
		dst := Rect{X: pos(a.W), Y: pos(a.H), W: float64(1 + r.IntN(2*a.W)), H: float64(1 + r.IntN(2*a.H))}
		switch r.IntN(4) {
		case 0: // a copy
			dst.W, dst.H = float64(src.W), float64(src.H)
		case 1:
			dst.W += r.Float64()
			dst.H += r.Float64()
		}
		var set []func(s *Surface)
		add := func(f func(s *Surface)) { set = append(set, f) }
		switch r.IntN(6) {
		case 0:
			sx, sy := 0.3+r.Float64()*2, 0.3+r.Float64()*2
			add(func(s *Surface) { s.Scale(sx, sy) })
		case 1: // mirrored
			add(func(s *Surface) { s.Translate(float64(a.W), float64(a.H)); s.Scale(-1, -1) })
		case 2:
			turn := r.Float64() * 7
			add(func(s *Surface) { s.Rotate(turn) })
		}
		if r.IntN(3) == 0 {
			c := Rect{X: pos(a.W / 2), Y: pos(a.H / 2), W: float64(r.IntN(a.W + 1)), H: float64(r.IntN(a.H + 1))}
			add(func(s *Surface) { s.ClipRect(c) })
		}
		if r.IntN(6) == 0 {
			add(func(s *Surface) {
				var p Path
				s.ClipPath(p.Circle(float64(a.W)/2, float64(a.H)/2, float64(a.W+a.H)/4))
			})
		}
		if r.IntN(6) == 0 {
			alpha := r.Float64()
			add(func(s *Surface) { s.SetAlpha(alpha) })
		}
		if r.IntN(8) == 0 {
			mode := BlendMode(r.IntN(int(Luminosity) + 1))
			add(func(s *Surface) { s.SetBlendMode(mode) })
		}
		if r.IntN(8) == 0 {
			add(func(s *Surface) { s.SaveLayer(0.7, SrcOver) })
		}
		if r.IntN(10) == 0 {
			add(func(s *Surface) { s.SetAntialias(false) })
		}
		for _, s := range []*Surface{a, b} {
			s.Save()
			for _, f := range set {
				f(s)
			}
		}
		a.DrawImage(src, dst)
		slowDrawImage(b, src, dst)
		a.ResetState()
		b.ResetState()
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("draw %d of seed %d: %dx%d into %+v on %dx%d differs from a pixel at a time", i, seed, src.W, src.H, dst, a.W, a.H)
		}
	}
}

func TestDrawImageSamePixels(t *testing.T) {
	checkSame(t, 1, 4000, false)
}

func TestDrawImageSamePixelsOnCores(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	checkSame(t, 2, 80, true)
}

// A picture drawn onto itself is read while it is written, in an order that
// shows.
func TestDrawImageOntoItself(t *testing.T) {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(4))
	r := rand.New(rand.NewPCG(3, 1))
	for _, dst := range []Rect{{X: 3, Y: 2, W: 700, H: 600}, {X: 3, Y: 2, W: 650.5, H: 520}} {
		a := noise(r, 700, 600)
		b := NewSurfaceFrom(bytes.Clone(a.Pix), a.W, a.H, a.Stride)
		a.DrawImage(a, dst)
		slowDrawImage(b, b, dst)
		if !bytes.Equal(a.Pix, b.Pix) {
			t.Fatalf("into %+v: differs from a pixel at a time", dst)
		}
	}
}

// mixRows has assembly, which is to give what mixDown gives.
func TestMixRows(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 1))
	lanes := func() uint64 {
		var v uint64
		for i := range 4 {
			n := uint64(r.IntN(255*256 + 1))
			switch r.IntN(8) {
			case 0:
				n = 0
			case 1:
				n = 255 * 256
			}
			v |= n << (16 * i)
		}
		return v
	}
	for range 2000 {
		n := 4 * r.IntN(12)
		a, b := make([]uint64, n), make([]uint64, n)
		for i := range a {
			a[i], b[i] = lanes(), lanes()
		}
		w1 := uint64(r.IntN(257))
		w0 := 256 - w1
		got := make([]byte, n*4+4)
		want := bytes.Clone(got)
		mixRows(got[:n*4], a, b, w0, w1)
		for i := range a {
			binary.LittleEndian.PutUint32(want[i*4:], mixDown(a[i], b[i], w0, w1))
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%d pixels, weight %d: %x, want %x", n, w1, got, want)
		}
	}
}
