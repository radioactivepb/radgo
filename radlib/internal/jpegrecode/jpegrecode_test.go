package jpegrecode

import (
	"bytes"
	"errors"
	"image"
	"image/jpeg"
	"os"
	"testing"
)

// pairs are two files of testdata with the same coefficients: one that
// image/jpeg decodes and one that it fails on (testdata/gen.py).
var pairs = [][2]string{
	{"prog420", "prog420_restart"},
	{"prog422", "prog422_restart"},
	{"seq420", "seq420_restart"},
	{"seq421", "seq421_scans"},
}

func read(t testing.TB, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".jpg")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// same compares the pixels inside the bounds. image/jpeg leaves the blocks
// outside them empty in a progressive JPEG and not in a sequential one.
func same(t *testing.T, name string, got, want image.Image) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("%s: %v, want %v", name, got.Bounds(), want.Bounds())
	}
	for y := range want.Bounds().Dy() {
		for x := range want.Bounds().Dx() {
			if got.At(x, y) != want.At(x, y) {
				t.Fatalf("%s: pixel %d, %d is %v, want %v", name, x, y, got.At(x, y), want.At(x, y))
			}
		}
	}
}

func TestRecode(t *testing.T) {
	for _, p := range pairs {
		want, err := jpeg.Decode(bytes.NewReader(read(t, p[0])))
		if err != nil {
			t.Fatal(p[0], err)
		}
		if _, err := jpeg.Decode(bytes.NewReader(read(t, p[1]))); err == nil {
			t.Logf("%s: image/jpeg decodes it now", p[1])
		}
		for _, name := range p {
			out, err := Recode(read(t, name), 1<<20)
			if err != nil {
				t.Fatal(name, err)
			}
			got, err := jpeg.Decode(bytes.NewReader(out))
			if err != nil {
				t.Fatal(name, err)
			}
			same(t, name, got, want)
			// The result has nothing left to rewrite.
			if again, err := Recode(out, 1<<20); err != nil || !bytes.Equal(again, out) {
				t.Errorf("%s: a second time: %v", name, err)
			}
		}
	}
}

// Cut off anywhere or with any byte changed, a file gives an error or a
// result, and never a panic.
func TestRecodeDamaged(t *testing.T) {
	for _, p := range pairs {
		data := read(t, p[1])
		for i := range data {
			Recode(data[:i], 1<<20)
			for _, c := range []byte{0, 1, 0x7f, 0xfe, 0xff, data[i] ^ 0x10} {
				d := bytes.Clone(data)
				d[i] = c
				Recode(d, 1<<20)
			}
		}
	}
}

func TestRecodeErrors(t *testing.T) {
	data := read(t, "seq420_restart")
	sof := bytes.Index(data, []byte{0xff, 0xc0})
	sos := bytes.Index(data, []byte{0xff, 0xda})
	rst := bytes.Index(data, []byte{0xff, 0xd0})
	change := func(i int, b ...byte) []byte {
		d := bytes.Clone(data)
		copy(d[i:], b)
		return d
	}
	var format jpeg.FormatError
	var unsupported jpeg.UnsupportedError
	for _, c := range []struct {
		name string
		data []byte
		max  int64
		want any
	}{
		{"empty", nil, 1 << 20, &format},
		{"no scan", data[:sos], 1 << 20, &format},
		{"cut in a scan", data[:rst-1], 1 << 20, &format},
		{"wrong restart marker", change(rst+1, 0xd5), 1 << 20, &format},
		{"over the pixel limit", data, 37*29 - 1, &unsupported},
		{"no pixels", change(sof+5, 0, 0), 1 << 20, &format},
		{"precision", change(sof+4, 12), 1 << 20, &unsupported},
		{"arithmetic", change(sof+1, 0xc9), 1 << 20, &unsupported},
		{"factor 3", change(sof+11, 0x31), 1 << 20, &unsupported},
		{"too many blocks", change(sof+11, 0x44), 1 << 20, &unsupported},
		{"unknown component", change(sos+5, 9), 1 << 20, &format},
	} {
		out, err := Recode(c.data, c.max)
		if !errors.As(err, c.want) || out != nil {
			t.Errorf("%s: %d bytes, %v", c.name, len(out), err)
		}
	}
}

func FuzzRecode(f *testing.F) {
	for _, p := range pairs {
		f.Add(read(f, p[0]))
		f.Add(read(f, p[1]))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		const max = 1 << 16
		// Each scan is a pass over the image.
		if bytes.Count(data, []byte{0xff, 0xda}) > 64 {
			return
		}
		out, err := Recode(data, max)
		if err != nil {
			return
		}
		cfg, err := jpeg.DecodeConfig(bytes.NewReader(out))
		if err != nil {
			// image/jpeg refuses more about the sampling factors.
			var u jpeg.UnsupportedError
			if !errors.As(err, &u) {
				t.Fatal(err)
			}
			return
		}
		if int64(cfg.Width)*int64(cfg.Height) > max {
			t.Fatalf("%d x %d over the limit", cfg.Width, cfg.Height)
		}
		if _, err := jpeg.Decode(bytes.NewReader(out)); err != nil {
			var u jpeg.UnsupportedError
			if !errors.As(err, &u) {
				t.Fatal(err)
			}
		}
		if again, err := Recode(out, max); err != nil || !bytes.Equal(again, out) {
			t.Fatalf("a second time: %v", err)
		}
	})
}
