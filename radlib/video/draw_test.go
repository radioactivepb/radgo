package video

import (
	"bytes"
	"math/rand/v2"
	"runtime"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/media"
)

// randomFrame returns a frame of any format and size, with samples of all
// values that the format has, and now and then of more.
func randomFrame(t *testing.T, r *rand.Rand) *Frame {
	t.Helper()
	format := Format(1 + r.IntN(int(lastFormat)))
	f, err := NewFrame(format, 1+r.IntN(130), 1+r.IntN(70))
	if err != nil {
		t.Fatal(err)
	}
	f.Chroma = ChromaSite(r.IntN(4))
	f.Color = media.ColorInfo{Matrix: []int{0, 1, 6, 8, 9}[r.IntN(5)], FullRange: r.IntN(2) == 0}
	if r.IntN(8) == 0 {
		f.Color.Transfer, f.Color.Primaries = 16, 9
	}
	f.Interlaced, f.TopFirst, f.Later = r.IntN(3) == 0, r.IntN(2) == 0, r.IntN(2) == 0
	high := byte(255)
	if format.SampleBytes() == 2 && format != P010 && r.IntN(6) > 0 {
		high = 1<<(format.Bits()-8) - 1
	}
	for i := range format.Planes() {
		for k := range f.Planes[i] {
			v := byte(r.Uint32())
			if r.IntN(4) == 0 {
				v = byte(255 * r.IntN(2))
			}
			if format.SampleBytes() == 2 && k&1 == 1 {
				v &= high
			}
			f.Planes[i][k] = v
		}
	}
	return f
}

// randomSize returns a size to draw f at, often its own or half or twice that.
func randomSize(r *rand.Rand, f *Frame) (w, h int) {
	switch r.IntN(5) {
	case 0:
		return f.Width, f.Height
	case 1:
		return (f.Width + 1) / 2, (f.Height + 1) / 2
	case 2:
		return 2 * f.Width, 2 * f.Height
	}
	return 1 + r.IntN(300), 1 + r.IntN(200)
}

// TestVectors has the vector code draw what the Go code does, to the last bit.
func TestVectors(t *testing.T) {
	if !vectors {
		t.Skip("no vector code for this processor")
	}
	defer func() { vectors = true }()
	r := rand.New(rand.NewPCG(5, 6))
	for n := range 1500 {
		f := randomFrame(t, r)
		w, h := randomSize(r, f)
		var s [2]*gfx.Surface
		for i := range s {
			vectors = i == 0
			s[i] = gfx.NewSurface(w, h)
			f.DrawTo(s[i])
		}
		if !bytes.Equal(s[0].Pix, s[1].Pix) {
			t.Fatalf("frame %d, %v of %d x %d on %d x %d, %+v, interlaced %v: the pictures differ", n, f.Format, f.Width, f.Height, w, h, f.Color, f.Interlaced)
		}
	}
}

// TestDrawStraight has Draw on a Surface paint what a picture from DrawTo does
// there, whatever is set on it.
func TestDrawStraight(t *testing.T) {
	r := rand.New(rand.NewPCG(7, 8))
	for n := range 600 {
		f := randomFrame(t, r)
		w, h := randomSize(r, f)
		picture := gfx.NewSurface(w, h)
		f.DrawTo(picture)
		scale := []float64{1, 1, 1.25, 1.5, 2}[r.IntN(5)]
		x, y := float64(r.IntN(60)-20), float64(r.IntN(60)-20)
		if r.IntN(6) == 0 {
			x += 0.5
		}
		dst := gfx.Rect{X: x / scale, Y: y / scale, W: float64(w) / scale, H: float64(h) / scale}
		clip := gfx.Rect{X: float64(r.IntN(50)), Y: float64(r.IntN(50)), W: float64(r.IntN(300)), H: float64(r.IntN(200))}
		kind := r.IntN(8)
		var s [2]*gfx.Surface
		for i := range s {
			c := gfx.NewSurface(w+40, h+40)
			c.Clear(gfx.RGB(10, 200, 30))
			s[i] = c
			c.ClipRect(clip)
			switch kind {
			case 0:
				c.SaveLayer(0.5, gfx.SrcOver)
			case 1:
				c.SetAlpha(0.3)
			case 2:
				c.SetBlendMode(gfx.Multiply)
			case 3:
				var p gfx.Path
				c.ClipPath(p.Circle(50, 50, 40.5))
			}
			c.Scale(scale, scale)
			if i == 0 {
				f.Draw(c, dst)
			} else {
				c.DrawImage(picture, dst)
			}
			if kind == 0 {
				c.Restore()
			}
		}
		if !bytes.Equal(s[0].Pix, s[1].Pix) {
			t.Fatalf("frame %d, %v of %d x %d at %v, scale %v, clip %v, kind %d: the pictures differ", n, f.Format, f.Width, f.Height, dst, scale, clip, kind)
		}
	}
}

// A frame in a window is drawn without a picture in between, and on one core
// where that is enough.
func TestDrawCost(t *testing.T) {
	f, err := NewFrame(NV12, 1920, 1080)
	if err != nil {
		t.Fatal(err)
	}
	s := gfx.NewSurface(1920, 1080)
	f.Draw(s, gfx.Rect{W: 1920, H: 1080})
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	const frames = 10
	for range frames {
		f.Draw(s, gfx.Rect{W: 1920, H: 1080})
	}
	runtime.ReadMemStats(&after)
	if n := (after.TotalAlloc - before.TotalAlloc) / frames; n > 1<<20 {
		t.Errorf("a frame takes %d bytes of memory each time", n)
	}
	d := new(drawing)
	d.vis = s.Bounds()
	d.p.Taps, d.vector = 1, true
	if n := d.cores(); n != 1 {
		t.Errorf("1080p is drawn on %d cores", n)
	}
	d.vector = false
	if n := d.cores(); n < 4 {
		t.Errorf("1080p is drawn on %d cores without vector code", n)
	}
}

func TestMean(t *testing.T) {
	r := rand.New(rand.NewPCG(9, 10))
	for n := 2; n <= 8; n++ {
		for _, each := range []int{1, n} {
			src := make([]uint32, 4096*each)
			for i := range src {
				src[i] = r.Uint32() >> 1 / uint32(each)
			}
			for i := range min(len(src), 64) {
				src[i] = uint32(i)
			}
			for i := 64; i < 128; i++ {
				src[i] = (1<<31 - 1) / uint32(each)
			}
			dst := make([]uint32, 4096)
			mean(dst, src, n, each)
			for x, got := range dst {
				t64 := uint64(n / 2)
				for _, v := range src[x*each:][:each] {
					t64 += uint64(v)
				}
				if want := uint32(t64 / uint64(n)); got != want {
					t.Fatalf("n %d, each %d, element %d: %d, want %d", n, each, x, got, want)
				}
			}
		}
	}
}
