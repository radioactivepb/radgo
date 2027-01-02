package video

import (
	"errors"
	"image"
	"math"
	"math/rand/v2"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/gfx"
	"git.radon.win/radon/radgo/radlib/media"
)

// set puts a sample in plane i, counted in samples of the plane.
func set(f *Frame, i, x, y, v int) {
	k := y*f.Stride[i] + x*f.Format.SampleBytes()
	v <<= formatInfo[f.Format].shift
	f.Planes[i][k] = byte(v)
	if f.Format.SampleBytes() == 2 {
		f.Planes[i][k+1] = byte(v >> 8)
	}
}

// flat returns a frame of one colour. y, cb and cr have 8 bits.
func flat(t *testing.T, format Format, w, h, y, cb, cr int) *Frame {
	t.Helper()
	f, err := NewFrame(format, w, h)
	if err != nil {
		t.Fatal(err)
	}
	up := format.Bits() - 8
	for i := range format.Planes() {
		row, rows := format.PlaneSize(i, w, h)
		for r := range rows {
			for x := range row / format.SampleBytes() {
				v := y
				if i == 1 {
					v = cb
				}
				if i == 2 || format.Planes() == 2 && i == 1 && x&1 == 1 {
					v = cr
				}
				set(f, i, x, r, v<<up)
			}
		}
	}
	return f
}

func near(a, b uint8, by int) bool { return max(int(a)-int(b), int(b)-int(a)) <= by }

func TestColours(t *testing.T) {
	for _, c := range []struct {
		name      string
		color     media.ColorInfo
		w         int
		y, cb, cr int
		want      gfx.Color
	}{
		{"white", media.ColorInfo{}, 16, 235, 128, 128, gfx.RGB(255, 255, 255)},
		{"black", media.ColorInfo{}, 16, 16, 128, 128, gfx.RGB(0, 0, 0)},
		{"grey", media.ColorInfo{Matrix: 1}, 16, 126, 128, 128, gfx.RGB(128, 128, 128)},
		{"blacker than black", media.ColorInfo{}, 16, 1, 128, 128, gfx.RGB(0, 0, 0)},
		{"red 601", media.ColorInfo{}, 16, 81, 90, 240, gfx.RGB(254, 0, 0)},
		{"red 709", media.ColorInfo{Matrix: 1}, 16, 63, 102, 240, gfx.RGB(255, 1, 0)},
		{"red 709 by size", media.ColorInfo{}, 1280, 63, 102, 240, gfx.RGB(255, 1, 0)},
		{"full range", media.ColorInfo{Matrix: 6, FullRange: true}, 16, 76, 85, 255, gfx.RGB(254, 0, 0)},
		{"YCgCo green", media.ColorInfo{Matrix: 8, FullRange: true}, 16, 128, 255, 128, gfx.RGB(1, 255, 1)},
		// White of paper is 58 % in PQ and 75 % in HLG, and is made darker
		// so that highlights have room.
		{"PQ black", media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}, 16, 16, 128, 128, gfx.RGB(0, 0, 0)},
		{"PQ highlight", media.ColorInfo{Primaries: 9, Transfer: 16, Matrix: 9}, 16, 235, 128, 128, gfx.RGB(255, 255, 255)},
		{"HLG highlight", media.ColorInfo{Primaries: 9, Transfer: 18, Matrix: 9}, 16, 235, 128, 128, gfx.RGB(255, 255, 255)},
		{"BT.2020 grey", media.ColorInfo{Primaries: 9, Transfer: 14, Matrix: 9}, 16, 126, 128, 128, gfx.RGB(128, 128, 128)},
	} {
		for format := NV12; format <= lastFormat; format++ {
			if format >= GBR {
				continue // has a test of its own
			}
			if format.Planes() == 1 && (c.cb != 128 || c.cr != 128) {
				continue
			}
			f := flat(t, format, c.w, 10, c.y, c.cb, c.cr)
			f.Color = c.color
			for _, size := range []image.Point{{c.w, 10}, {7, 23}, {2, 2}, {40, 3}} {
				s := gfx.NewSurface(size.X, size.Y)
				f.DrawTo(s)
				for i := 0; i < len(s.Pix); i += 4 {
					if p := s.Pix[i:]; !near(p[2], c.want.R, 2) || !near(p[1], c.want.G, 2) || !near(p[0], c.want.B, 2) || p[3] != 255 {
						t.Fatalf("%s, %v at %v: pixel %d is %v, want %v", c.name, format, size, i/4, p[:4], c.want)
					}
				}
			}
		}
	}
}

func TestGBR(t *testing.T) {
	for _, format := range []Format{GBR, GBRP10, GBRP12} {
		f := flat(t, format, 9, 5, 200, 100, 50)
		f.Color = media.ColorInfo{Primaries: 1, Transfer: 13, FullRange: true}
		s := gfx.NewSurface(12, 5)
		f.DrawTo(s)
		if p := s.Pix; !near(p[2], 50, 1) || !near(p[1], 200, 1) || !near(p[0], 100, 1) {
			t.Errorf("%v: %v", format, p[:4])
		}
	}
}

// TestScale compares with a slow scaler that works with float64.
func TestScale(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for n := range 60 {
		format := Format(1 + r.IntN(int(lastFormat)))
		w, h := 1+r.IntN(90), 1+r.IntN(60)
		f := flat(t, format, w, h, 0, 0, 0)
		f.Chroma = ChromaSite(r.IntN(4))
		smooth := func(i, x, y int) int {
			return 128 + int(90*math.Sin(float64(x)/5+float64(i))*math.Cos(float64(y)/6+float64(i)))
		}
		for i := range format.Planes() {
			row, rows := format.PlaneSize(i, w, h)
			for y := range rows {
				for x := range row / format.SampleBytes() {
					v := smooth(i, x, y)
					if i == 1 && format.Planes() == 2 {
						v = smooth(1+x&1, x/2, y)
					}
					set(f, i, x, y, v<<(format.Bits()-8))
				}
			}
		}
		size := image.Pt(1+r.IntN(200), 1+r.IntN(150))
		s := gfx.NewSurface(size.X, size.Y)
		f.DrawTo(s)
		sub := f.chroma()
		sample := func(i int, x, y float64) float64 {
			row, rows := format.PlaneSize(i, w, h)
			cols := row / format.SampleBytes()
			if format.Planes() == 2 && i == 1 {
				cols /= 2
			}
			x0, y0 := math.Floor(x), math.Floor(y)
			at := func(dx, dy float64) float64 {
				return float64(smooth(i, int(min(max(x0+dx, 0), float64(cols-1))), int(min(max(y0+dy, 0), float64(rows-1)))))
			}
			u, v := x-x0, y-y0
			return (at(0, 0)*(1-u)+at(1, 0)*u)*(1-v) + (at(0, 1)*(1-u)+at(1, 1)*u)*v
		}
		kx, ky := float64(w)/float64(size.X), float64(h)/float64(size.Y)
		taps := max(1, int(math.Ceil(max(kx, ky)/2-1e-6)))
		if taps > 8 {
			continue
		}
		for y := range size.Y {
			for x := range size.X {
				var sum [3]float64
				for j := range taps {
					for i := range taps {
						u := (float64(x)+(float64(i)+0.5)/float64(taps))*kx - 0.5
						v := (float64(y)+(float64(j)+0.5)/float64(taps))*ky - 0.5
						sum[0] += sample(0, u, v)
						if format.Planes() == 3 {
							u, v := (u-sub.AtX)/float64(int(1)<<sub.SubX), (v-sub.AtY)/float64(int(1)<<sub.SubY)
							sum[1] += sample(1, u, v)
							sum[2] += sample(2, u, v)
						}
					}
				}
				if format.Planes() == 2 {
					continue // the tests of the graphics card compare it with I420
				}
				for i := range sum {
					sum[i] /= float64(taps * taps)
				}
				m := f.conversion().M
				up := float64(int(1) << (format.Bits() - 8))
				for i, k := range []int{2, 1, 0} {
					v := m[i][3] + m[i][0]*sum[0]*up
					if format.Planes() == 3 {
						v += m[i][1]*sum[1]*up + m[i][2]*sum[2]*up
					}
					want := uint8(min(max(v, 0), 255) + 0.5)
					if got := s.Pix[y*s.Stride+4*x+k]; !near(got, want, 2) {
						t.Fatalf("frame %d, %v of %d x %d on %v: channel %d of (%d, %d) is %d, want %d", n, format, w, h, size, i, x, y, got, want)
					}
				}
			}
		}
	}
}

// TestPairs has NV12 and P010 come out as the planar formats do.
func TestPairs(t *testing.T) {
	for _, two := range [][2]Format{{NV12, I420}, {P010, I420P10}} {
		const w, h = 33, 21
		a, b := flat(t, two[0], w, h, 0, 0, 0), flat(t, two[1], w, h, 0, 0, 0)
		r := rand.New(rand.NewPCG(3, 4))
		most := 1 << two[0].Bits()
		for y := range h {
			for x := range w {
				v := r.IntN(most)
				set(a, 0, x, y, v)
				set(b, 0, x, y, v)
			}
		}
		for y := range (h + 1) / 2 {
			for x := range (w + 1) / 2 {
				for i := range 2 {
					v := r.IntN(most)
					set(a, 1, 2*x+i, y, v)
					set(b, 1+i, x, y, v)
				}
			}
		}
		for _, size := range []image.Point{{w, h}, {50, 70}, {5, 4}} {
			s, u := gfx.NewSurface(size.X, size.Y), gfx.NewSurface(size.X, size.Y)
			a.DrawTo(s)
			b.DrawTo(u)
			for i := range s.Pix {
				if !near(s.Pix[i], u.Pix[i], 1) {
					t.Fatalf("%v and %v at %v: byte %d is %d and %d", two[0], two[1], size, i, s.Pix[i], u.Pix[i])
				}
			}
		}
	}
}

func TestDraw(t *testing.T) {
	f := flat(t, I420, 32, 16, 235, 128, 128)
	s := gfx.NewSurface(40, 40)
	s.Translate(4, 4)
	f.Draw(s, gfx.Rect{W: 16, H: 8})
	for y := range 40 {
		for x := range 40 {
			want := uint8(0)
			if x >= 4 && x < 20 && y >= 4 && y < 12 {
				want = 255
			}
			if got := s.Pix[y*s.Stride+4*x]; got != want {
				t.Fatalf("(%d, %d) is %d, want %d", x, y, got, want)
			}
		}
	}
	f.Draw(s, gfx.Rect{})
	new(Frame).Draw(s, gfx.Rect{W: 1, H: 1})
	new(Frame).DrawTo(s)
}

func TestCheck(t *testing.T) {
	good := func() *Frame { return flat(t, NV12, 5, 5, 1, 2, 3) }
	if err := good().Check(); err != nil {
		t.Fatal(err)
	}
	for name, spoil := range map[string]func(f *Frame){
		"no size":     func(f *Frame) { f.Width = 0 },
		"too large":   func(f *Frame) { f.Width = 1 << 17 },
		"format":      func(f *Frame) { f.Format = 0 },
		"format 2":    func(f *Frame) { f.Format = 200 },
		"stride":      func(f *Frame) { f.Stride[0] = 4 },
		"no plane":    func(f *Frame) { f.Planes[1] = nil },
		"short plane": func(f *Frame) { f.Planes[1] = f.Planes[1][:len(f.Planes[1])-1] },
	} {
		f := good()
		spoil(f)
		if err := f.Check(); !errors.Is(err, ErrFrame) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if _, err := NewFrame(I420, 0, 5); !errors.Is(err, ErrFrame) {
		t.Error(err)
	}
}

func TestRelease(t *testing.T) {
	f := flat(t, Gray, 1, 1, 0, 0, 0)
	n := 0
	f.OnRelease = func(*Frame) { n++ }
	first := f.id()
	f.Retain()
	if f.Release(); n != 0 || f.id() != first {
		t.Fatal("it was given back too early")
	}
	if f.Release(); n != 1 || f.id() == first {
		t.Fatal("it wasn't given back")
	}
}

func BenchmarkDrawTo(b *testing.B) {
	for _, c := range []struct {
		name  string
		f     Format
		color media.ColorInfo
		size  image.Point
		lines bool
	}{
		{"1080p", I420, media.ColorInfo{}, image.Pt(1920, 1080), false},
		{"1080p NV12", NV12, media.ColorInfo{}, image.Pt(1920, 1080), false},
		{"1080p 10 bits", P010, media.ColorInfo{}, image.Pt(1920, 1080), false},
		{"1080p on 4K", I420, media.ColorInfo{}, image.Pt(3840, 2160), false},
		{"1080p on 720p", NV12, media.ColorInfo{}, image.Pt(1280, 720), false},
		{"1080p on 480p", NV12, media.ColorInfo{}, image.Pt(854, 480), false},
		{"1080p interlaced", NV12, media.ColorInfo{}, image.Pt(1920, 1080), true},
		{"1080p PQ", P010, media.ColorInfo{Transfer: 16, Primaries: 9}, image.Pt(1920, 1080), false},
	} {
		b.Run(c.name, func(b *testing.B) {
			f, err := NewFrame(c.f, 1920, 1080)
			if err != nil {
				b.Fatal(err)
			}
			for i := range f.Planes {
				for k := range f.Planes[i] {
					f.Planes[i][k] = byte(k * 7)
				}
			}
			f.Color, f.Interlaced = c.color, c.lines
			s := gfx.NewSurface(c.size.X, c.size.Y)
			b.ReportAllocs()
			for b.Loop() {
				f.DrawTo(s)
			}
		})
	}
}

func TestNewFrameSize32(t *testing.T) {
	if math.MaxInt > math.MaxInt32 {
		t.Skip("32-bit allocation limit")
	}
	for _, format := range []Format{Gray, GrayP10, I444} {
		if _, err := NewFrame(format, 1<<16, 1<<16); !errors.Is(err, ErrFrame) {
			t.Errorf("format %v: got %v, want ErrFrame", format, err)
		}
	}
}
