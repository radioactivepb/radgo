package video

import (
	"errors"
	"math"
	"math/rand/v2"
	"testing"
	"time"

	"git.radon.win/radon/radgo/radlib/image/gfx"
)

// scene returns a picture of 8 bits at a time: fine waves that stand still on
// the left, and the same ones moving on the right.
func scene(x, y int, t float64) float64 {
	u := float64(x)
	if x >= 64 {
		u -= 5 * t
	}
	v := float64(y)
	// What a camera for interlaced video takes has no detail of a single row.
	return 128 + 50*math.Sin(u/3+v/4) + 50*math.Sin(u/7-v/1.9)
}

// filmed returns an interlaced frame of the scene at two times, and what it
// should look like at them.
func filmed(t *testing.T, topFirst bool) (f *Frame, want [2]*Frame) {
	const w, h = 128, 64
	f = flat(t, Gray, w, h, 0, 0, 0)
	want = [2]*Frame{flat(t, Gray, w, h, 0, 0, 0), flat(t, Gray, w, h, 0, 0, 0)}
	for y := range h {
		n := y & 1
		if !topFirst {
			n ^= 1
		}
		for x := range w {
			set(f, 0, x, y, int(scene(x, y, float64(n))))
			for i := range want {
				set(want[i], 0, x, y, int(scene(x, y, float64(i))))
			}
		}
	}
	f.Interlaced, f.TopFirst = true, topFirst
	return f, want
}

func drawn(f *Frame) *gfx.Surface {
	s := gfx.NewSurface(f.Width, f.Height)
	f.DrawTo(s)
	return s
}

// quality returns the PSNR of a to b in dB for the columns from x0 to x1.
func quality(a, b *gfx.Surface, x0, x1 int) float64 {
	sum, n := 0., 0.
	for y := range a.H {
		for x := x0; x < x1; x++ {
			d := float64(a.Pix[y*a.Stride+4*x]) - float64(b.Pix[y*b.Stride+4*x])
			sum, n = sum+d*d, n+1
		}
	}
	return 10 * math.Log10(255*255*n/(sum+1e-9))
}

func TestDeinterlaceQuality(t *testing.T) {
	for _, topFirst := range []bool{true, false} {
		f, want := filmed(t, topFirst)
		later := f.Split()
		for i, g := range []*Frame{f, later} {
			got, truth := drawn(g), drawn(want[i])
			still, moving := quality(got, truth, 0, 60), quality(got, truth, 68, 128)
			g.Interlaced = false
			woven := quality(drawn(g), truth, 68, 128)
			t.Logf("top first %v, picture %d: %.1f dB still, %.1f moving, %.1f woven", topFirst, i, still, moving, woven)
			if still < 34 || moving < 30 || moving < woven+8 {
				t.Errorf("top first %v, picture %d: %.1f dB still, %.1f moving, %.1f woven", topFirst, i, still, moving, woven)
			}
		}
	}
}

// Two pictures of one colour each leave nothing of each other.
func TestNoCombs(t *testing.T) {
	for format := NV12; format <= lastFormat; format++ {
		a, b := flat(t, format, 16, 24, 60, 100, 150), flat(t, format, 16, 24, 180, 150, 90)
		f := flat(t, format, 16, 24, 0, 0, 0)
		for i := range format.Planes() {
			for k := range f.Planes[i] {
				from := a
				if k/f.Stride[i]&1 == 1 {
					from = b
				}
				f.Planes[i][k] = from.Planes[i][k]
			}
		}
		f.Interlaced = true
		for _, c := range []struct {
			topFirst, later bool
			want            *Frame
		}{{true, false, a}, {true, true, b}, {false, false, b}, {false, true, a}} {
			f.TopFirst, f.Later = c.topFirst, c.later
			got, want := drawn(f), drawn(c.want)
			for i := range got.Pix {
				if !near(got.Pix[i], want.Pix[i], 1) {
					t.Fatalf("%v, top first %v, later %v: byte %d is %d, want %d", format, c.topFirst, c.later, i, got.Pix[i], want.Pix[i])
				}
			}
		}
	}
}

// Each format in several sizes, compared with a frame whose rows were made up
// slowly.
func TestDeinterlaceFormats(t *testing.T) {
	r := rand.New(rand.NewPCG(5, 6))
	for format := NV12; format <= lastFormat; format++ {
		for range 6 {
			w, h := 1+r.IntN(40), 1+r.IntN(40)
			f, g := flat(t, format, w, h, 0, 0, 0), flat(t, format, w, h, 0, 0, 0)
			f.Interlaced, f.TopFirst, f.Later = true, r.IntN(2) == 0, r.IntN(2) == 0
			keep := 1
			if f.TopFirst != f.Later {
				keep = 0
			}
			_, fewest := format.PlaneSize(format.Planes()-1, w, h)
			most := 1<<format.Bits() - 1
			for i := range format.Planes() {
				row, rows := format.PlaneSize(i, w, h)
				n := row / format.SampleBytes()
				v := make([][]int, rows)
				for y := range v {
					v[y] = make([]int, n)
					for x := range v[y] {
						v[y][x] = r.IntN(most + 1)
						if format.Bits() > 8 {
							// Nothing comes to more than white, which has no
							// limit in 16 bits.
							v[y][x] = most/4 + v[y][x]/2
						}
						set(f, i, x, y, v[y][x])
					}
				}
				for y := range v {
					for x := range n {
						c := v[y][x]
						if y&1 != keep && fewest >= 6 {
							at := func(d int) float64 {
								if y+d < 0 || y+d >= rows {
									d = -d
								}
								return float64(v[y+d][x])
							}
							s := (9*(at(-1)+at(1)) - at(-3) - at(3) + 4*at(0) - 2*(at(-2)+at(2))) / 16
							c = int(math.Round(min(max(s, 0), float64(most))))
						}
						set(g, i, x, y, c)
					}
				}
			}
			for _, k := range []float64{1, 1.7, 0.3} {
				a := gfx.NewSurface(max(int(float64(w)*k), 1), max(int(float64(h)*k), 1))
				b := gfx.NewSurface(a.W, a.H)
				f.DrawTo(a)
				g.DrawTo(b)
				for i := range a.Pix {
					if !near(a.Pix[i], b.Pix[i], 2) {
						t.Fatalf("%v of %d x %d at %v: byte %d is %d, want %d", format, w, h, k, i, a.Pix[i], b.Pix[i])
					}
				}
			}
		}
	}
}

func TestSplit(t *testing.T) {
	f := flat(t, I420, 32, 32, 1, 2, 3)
	f.Time, f.Duration = time.Second, 40*time.Millisecond
	f.RenderWidth, f.RenderHeight = 40, 30
	if f.Split() != nil {
		t.Error("a whole frame was split")
	}
	f.Interlaced, f.TopFirst = true, true
	g := f.Split()
	if g.Split() != nil {
		t.Error("the later frame was split")
	}
	if f.Time != time.Second || f.Duration != 20*time.Millisecond || f.Later {
		t.Errorf("%v, %v, later %v", f.Time, f.Duration, f.Later)
	}
	if g.Time != 1020*time.Millisecond || g.Duration != 20*time.Millisecond || !g.Later || !g.TopFirst || g.RenderWidth != 40 || g.id() != f.id() {
		t.Errorf("%v, %v, later %v", g.Time, g.Duration, g.Later)
	}
}

func TestSplitRelease(t *testing.T) {
	for _, first := range []bool{true, false} {
		f := flat(t, I420, 32, 32, 1, 2, 3)
		f.Interlaced = true
		n, loads := 0, 0
		planes := f.Planes
		f.Planes = [3][]byte{}
		f.OnRelease = func(*Frame) { n++ }
		f.OnLoad = func(f *Frame) error { loads++; f.Planes = planes; return nil }
		g := f.Split()
		if g.Check() == nil {
			t.Error("it has planes too early")
		}
		if err := errors.Join(g.Load(), f.Load(), g.Check(), f.Check()); err != nil || loads != 1 {
			t.Errorf("%v after %d loads", err, loads)
		}
		a, b := f, g
		if !first {
			a, b = g, f
		}
		if a.Release(); n != 0 {
			t.Error("given back too early")
		}
		if b.Release(); n != 1 {
			t.Error("not given back")
		}
	}
}

func BenchmarkDeinterlace(b *testing.B) {
	f, err := NewFrame(NV12, 1920, 1080)
	if err != nil {
		b.Fatal(err)
	}
	s := gfx.NewSurface(1920, 1080)
	for _, on := range []bool{false, true} {
		b.Run(map[bool]string{false: "woven", true: "one field"}[on], func(b *testing.B) {
			f.Interlaced = on
			for b.Loop() {
				f.DrawTo(s)
			}
		})
	}
}

// A made-up row can come out far above white. It stays white then.
func TestDeinterlaceAboveWhite(t *testing.T) {
	for _, format := range []Format{Gray, P010, GrayP10, GrayP12} {
		f := flat(t, format, 8, 16, 0, 0, 0)
		if format == P010 {
			f = flat(t, format, 8, 16, 0, 128, 128)
		}
		f.Interlaced, f.TopFirst = true, true
		for _, y := range []int{6, 7, 8} {
			for x := range 8 {
				set(f, 0, x, y, 1<<format.Bits()-1)
			}
		}
		if got := drawn(f).Pix[7*4*8]; got != 255 {
			t.Errorf("%v: %d", format, got)
		}
	}
}
