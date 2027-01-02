package jxl

import (
	"bytes"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func load(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func names(t testing.TB, pattern string) []string {
	t.Helper()
	list, err := filepath.Glob(filepath.Join("testdata", pattern))
	if err != nil || len(list) == 0 {
		t.Fatalf("no files for %s: %v", pattern, err)
	}
	for i := range list {
		list[i], _ = filepath.Rel("testdata", list[i])
	}
	return list
}

// difference returns the largest and the average distance of the numbers of two
// images, in steps of 1/255. They have to be of the same kind.
func difference(t *testing.T, got, want image.Image) (largest, average float64) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	if got.ColorModel() != want.ColorModel() {
		t.Fatalf("image is %T, want %T", got, want)
	}
	a, c := numbers(got), numbers(want)
	for i, v := range a {
		v = math.Abs(v - c[i])
		largest = max(largest, v)
		average += v
	}
	return largest, average / float64(len(a))
}

func numbers(m image.Image) (list []float64) {
	var pix []byte
	switch m := m.(type) {
	case *image.NRGBA:
		pix = m.Pix
	case *image.Gray:
		pix = m.Pix
	case *image.NRGBA64:
		for i := 0; i < len(m.Pix); i += 2 {
			list = append(list, float64(int(m.Pix[i])<<8+int(m.Pix[i+1]))/257)
		}
	case *image.Gray16:
		for i := 0; i < len(m.Pix); i += 2 {
			list = append(list, float64(int(m.Pix[i])<<8+int(m.Pix[i+1]))/257)
		}
	}
	for _, v := range pix {
		list = append(list, float64(v))
	}
	return list
}

// alike makes an image that PNG has without alpha into what the decoder gives.
func alike(m image.Image) image.Image {
	var to draw.Image
	switch m := m.(type) {
	case *image.RGBA:
		to = image.NewNRGBA(m.Rect)
	case *image.RGBA64:
		to = image.NewNRGBA64(m.Rect)
	case *image.Paletted:
		to = image.NewNRGBA(m.Rect)
	default:
		return m
	}
	draw.Draw(to, m.Bounds(), m, m.Bounds().Min, draw.Src)
	return to
}

func TestLossless(t *testing.T) {
	for _, name := range names(t, "lossless/*.jxl") {
		t.Run(name, func(t *testing.T) {
			kind, _, _ := strings.Cut(filepath.Base(name), "-")
			got, info, err := (*Decoder)(nil).DecodeImage(load(t, name))
			if err != nil {
				t.Fatal(err)
			}
			if most, _ := difference(t, got, pictures[kind](info.Width, info.Height)); most != 0 {
				t.Errorf("differs by up to %v", most)
			}
		})
	}
}

// TestLossy compares with what djxl makes of the files. It adds a pattern to
// pictures of 8 bits, so that those differ by up to 1.
func TestLossy(t *testing.T) {
	for _, name := range names(t, "lossy/*.jxl") {
		t.Run(name, func(t *testing.T) {
			got, _, err := (*Decoder)(nil).DecodeImage(load(t, name))
			if err != nil {
				t.Fatal(err)
			}
			name := strings.TrimSuffix(name, ".jxl")
			maxMost, maxAverage := 0.2, 0.002
			var want image.Image
			if data, err := os.ReadFile(filepath.Join("testdata", name+".png")); err == nil {
				maxMost, maxAverage = 1, 0.26
				if want, err = png.Decode(bytes.NewReader(data)); err != nil {
					t.Fatal(err)
				}
			} else if want, _, err = (*Decoder)(nil).DecodeImage(load(t, "lossy/want/"+filepath.Base(name)+".jxl")); err != nil {
				t.Fatal(err)
			}
			most, average := difference(t, got, alike(want))
			t.Logf("differs by up to %.3f, %.4f on average", most, average)
			if most > maxMost || average > maxAverage {
				t.Errorf("differs by up to %.3f, %.4f on average", most, average)
			}
		})
	}
}

func TestJPEG(t *testing.T) {
	for _, name := range names(t, "jpeg/*.jxl") {
		t.Run(name, func(t *testing.T) {
			data := load(t, name)
			info, err := (*Decoder)(nil).Parse(data)
			if err != nil || !info.HasJPEG {
				t.Fatalf("HasJPEG = %v, %v", info, err)
			}
			got, err := (*Decoder)(nil).JPEG(data)
			if err != nil {
				t.Fatal(err)
			}
			if want := load(t, strings.TrimSuffix(name, ".jxl")+".jpg"); !bytes.Equal(got, want) {
				t.Errorf("JPEG of %d bytes is not the original of %d", len(got), len(want))
			}
		})
	}
	if _, err := (*Decoder)(nil).JPEG(load(t, "lossy/usual.jxl")); !errors.Is(err, ErrNoJPEG) {
		t.Errorf("JPEG of a file without one: %v", err)
	}
}

func TestFrames(t *testing.T) {
	a, info, err := (*Decoder)(nil).DecodeAll(load(t, "frames.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if !info.Animated || a.LoopCount != 0 || len(a.Frames) != 3 {
		t.Fatalf("animated %v, %d loops, %d frames", info.Animated, a.LoopCount, len(a.Frames))
	}
	for i, f := range a.Frames {
		if most, _ := difference(t, f.Image, narrow(drawn(40, 30, 5*i), true, 1)); most != 0 {
			t.Errorf("frame %d differs by up to %v", i, most)
		}
		if f.Duration != 100*time.Millisecond {
			t.Errorf("frame %d lasts %v", i, f.Duration)
		}
	}
}

func TestInfo(t *testing.T) {
	info, err := (*Decoder)(nil).Parse(load(t, "jpeg/turned.jxl"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Width != 30 || info.Height != 50 || info.Orientation != 6 {
		t.Errorf("%d x %d, orientation %d", info.Width, info.Height, info.Orientation)
	}
	if !bytes.HasPrefix(info.EXIF, []byte("II*\x00")) {
		t.Errorf("EXIF %q", info.EXIF)
	}
	if !bytes.HasPrefix(info.XMP, []byte("<x:xmpmeta")) {
		t.Errorf("XMP %q", info.XMP)
	}
	for _, test := range []struct {
		name                string
		primaries, transfer int
		nits                float32
	}{
		{"usual", 1, 13, 255}, {"p3", 12, 13, 255}, {"pq", 9, 16, 10000}, {"hlg", 9, 18, 1000}, {"linear", 1, 8, 255}, {"adobe", 2, 2, 255},
	} {
		info, err := (*Decoder)(nil).Parse(load(t, "lossy/"+test.name+".jxl"))
		if err != nil {
			t.Fatal(err)
		}
		if info.ColorPrimaries != test.primaries || info.TransferCharacteristics != test.transfer || info.PeakNits != test.nits {
			t.Errorf("%s: primaries %d, transfer %d, %v nits", test.name, info.ColorPrimaries, info.TransferCharacteristics, info.PeakNits)
		}
	}
}

// TestRegistered decodes through package image.
func TestRegistered(t *testing.T) {
	for name, want := range map[string]color.Model{
		"lossless/rgba-fast.jxl": color.NRGBAModel, "lossless/gray-usual.jxl": color.GrayModel,
		"lossless/gray16-usual.jxl": color.Gray16Model, "lossless/rgb16-container.jxl": color.NRGBA64Model,
	} {
		data := load(t, name)
		c, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || format != "jxl" || c.ColorModel != want {
			t.Errorf("%s: %q, %v", name, format, err)
		}
		m, _, err := image.Decode(bytes.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		if b := m.Bounds(); b.Dx() != c.Width || b.Dy() != c.Height || m.ColorModel() != want {
			t.Errorf("%s: image %v does not fit its config", name, b)
		}
	}
}

func TestLimits(t *testing.T) {
	still, moving := load(t, "lossy/usual.jxl"), load(t, "frames.jxl")
	if _, _, err := (&Decoder{MaxPixels: 83 * 61}).DecodeImage(still); err != nil {
		t.Errorf("picture of just the allowed size: %v", err)
	}
	if _, _, err := (&Decoder{MaxPixels: 83*61 - 1}).DecodeImage(still); !errors.Is(err, ErrTooLarge) {
		t.Errorf("picture over the limit: %v", err)
	}
	if _, _, err := (&Decoder{MaxPixels: 1200, MaxTotalPixels: 3600}).DecodeAll(moving); err != nil {
		t.Errorf("frames of just the allowed size: %v", err)
	}
	if _, _, err := (&Decoder{MaxPixels: 1200, MaxTotalPixels: 3599}).DecodeAll(moving); !errors.Is(err, ErrTooLarge) {
		t.Errorf("frames over the limit: %v", err)
	}
}

// TestDamaged cuts files and changes their bytes. Nothing but an error or a
// picture may come of it.
func TestDamaged(t *testing.T) {
	d := &Decoder{MaxPixels: 1 << 16, MaxTotalPixels: 1 << 18}
	for _, name := range []string{"lossless/rgba-usual.jxl", "lossy/blocks.jxl", "lossy/passes.jxl", "lossy/alpha.jxl", "jpeg/turned.jxl", "frames.jxl"} {
		data := load(t, name)
		for i := 0; i < len(data); i += 1 + len(data)/40 {
			_, _, err := d.DecodeAll(data[:i])
			if internal(t, err); err == nil {
				t.Errorf("%s: no error with %d of %d bytes", name, i, len(data))
			}
			bad := bytes.Clone(data)
			bad[i] ^= 0x15
			_, _, err = d.DecodeAll(bad)
			internal(t, err)
			_, err = d.JPEG(bad)
			internal(t, err)
		}
	}
}

// internal fails for an error that stands for an index out of range or such.
func internal(t *testing.T, err error) {
	t.Helper()
	if err != nil && strings.Contains(err.Error(), "internal error") {
		t.Error(err)
	}
}

func FuzzDecode(f *testing.F) {
	for _, pattern := range []string{"lossless/*.jxl", "lossy/*.jxl", "jpeg/*.jxl", "*.jxl"} {
		for _, name := range names(f, pattern) {
			f.Add(load(f, name))
		}
	}
	d := &Decoder{MaxPixels: 1 << 16, MaxTotalPixels: 1 << 18}
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := d.Parse(data)
		if err != nil {
			internal(t, err)
			return
		}
		a, _, err := d.DecodeAll(data)
		internal(t, err)
		if err == nil && (a.Frames[0].Image.Rect.Dx() != info.Width || a.Frames[0].Image.Rect.Dy() != info.Height) {
			t.Errorf("image %v, info says %d x %d", a.Frames[0].Image.Rect, info.Width, info.Height)
		}
		if info.HasJPEG {
			_, err := d.JPEG(data)
			internal(t, err)
		}
	})
}

func BenchmarkDecode(b *testing.B) {
	for _, name := range []string{"lossy/usual.jxl", "lossless/rgb-usual.jxl"} {
		data := load(b, name)
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, _, err := (*Decoder)(nil).DecodeImage(data); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
