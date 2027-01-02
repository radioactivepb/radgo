package mjpeg

import (
	"bytes"
	"crypto/md5"
	"encoding/hex"
	"fmt"
	"image"
	"image/jpeg"
	"os"
	"slices"
	"testing"
)

func TestGolden(t *testing.T) {
	sums := goldenSums(t)
	if len(sums) < 12 {
		t.Fatalf("%d clips", len(sums))
	}
	for name, want := range sums {
		if name == "411" {
			continue
		}
		packets := clip(t, name)
		for _, threads := range []int{1, 3} {
			if got := decodeAll(t, &Decoder{Threads: threads}, packets); !slices.Equal(got, want) {
				t.Errorf("%s with %d threads: wrong frames", name, threads)
			}
		}
	}
}

// 4:1:1 becomes 4:2:2: without every second sample of chroma it is what ffmpeg
// has.
func TestWide(t *testing.T) {
	want := goldenSums(t)["411"]
	for i, p := range clip(t, "411") {
		f := one(t, new(Decoder), p)
		if f.SubsamplingX != 1 || f.SubsamplingY != 0 {
			t.Fatalf("subsampling %d, %d", f.SubsamplingX, f.SubsamplingY)
		}
		h := md5.New()
		h.Write(samples(f)[0])
		for plane := 1; plane < 3; plane++ {
			w, rows := sizeOf(f, plane)
			for y := range rows {
				line := f.Planes[plane][y*f.Strides[plane]:][:w]
				for x := range line {
					if x%2 == 0 {
						h.Write(line[x : x+1])
					} else if line[x] != line[x-1] {
						t.Fatalf("plane %d at %d,%d: samples that aren't twice there", plane, x, y)
					}
				}
			}
		}
		if got := hex.EncodeToString(h.Sum(nil)); got != want[i] {
			t.Errorf("frame %d is wrong", i)
		}
	}
}

func TestFrame(t *testing.T) {
	for _, c := range []struct {
		name       string
		w, h       int
		subX, subY int
		gray, rgb  bool
	}{
		{"420", 160, 96, 1, 1, false, false},
		{"422", 128, 80, 1, 0, false, false},
		{"444", 70, 50, 0, 0, false, false},
		{"440", 75, 59, 0, 1, false, false},
		{"gray", 75, 59, 0, 0, true, false},
		{"rgb", 75, 59, 0, 0, false, true},
	} {
		f := one(t, new(Decoder), clip(t, c.name)[0])
		if f.Width != c.w || f.Height != c.h || f.RenderWidth != c.w || f.RenderHeight != c.h || f.SubsamplingX != c.subX ||
			f.SubsamplingY != c.subY || f.Gray != c.gray || f.RGB != c.rgb || f.Damaged || f.Interlaced || !f.Color.FullRange || f.Color.BitDepth != 8 {
			f.Planes = [3][]byte{}
			t.Errorf("%s: %+v", c.name, *f)
		}
		if want := 5; !c.rgb && f.Color.Matrix != want {
			t.Errorf("%s: matrix %d", c.name, f.Color.Matrix)
		}
	}
}

// Images that the standard library decodes are close to its.
func TestStandardLibrary(t *testing.T) {
	for _, name := range []string{"420", "422", "444", "gray", "scans", "restart"} {
		p := clip(t, name)[0]
		want, err := jpeg.Decode(bytes.NewReader(p))
		if err != nil {
			t.Fatal(err)
		}
		pix, stride := []byte(nil), 0
		switch m := want.(type) {
		case *image.YCbCr:
			pix, stride = m.Y, m.YStride
		case *image.Gray:
			pix, stride = m.Pix, m.Stride
		}
		f := one(t, new(Decoder), p)
		for y := range f.Height {
			for x := range f.Width {
				if d := int(pix[y*stride+x]) - int(f.Planes[0][y*f.Strides[0]+x]); d < -1 || d > 1 {
					t.Fatalf("%s: %+d at %d,%d", name, d, x, y)
				}
			}
		}
	}
}

func BenchmarkPush(b *testing.B) {
	packets := clip(b, "420")
	if path := os.Getenv("RADLIB_MJPEG_BENCH"); path != "" {
		packets = clipAt(b, path)
	}
	for _, threads := range []int{1, 0} {
		b.Run(fmt.Sprintf("threads=%d", threads), func(b *testing.B) {
			b.ReportAllocs()
			d := &Decoder{Threads: threads}
			for i := range b.N {
				frames, err := d.Push(packets[i%len(packets)], 0)
				if err != nil {
					b.Fatal(err)
				}
				for _, f := range frames {
					f.Release()
				}
			}
			d.Drain()
			b.ReportMetric(float64(b.N)/b.Elapsed().Seconds(), "frames/s")
		})
	}
}
