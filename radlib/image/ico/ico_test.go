package ico

import (
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"
)

func compare(t *testing.T, got, want image.Image) {
	t.Helper()
	if got.Bounds().Size() != want.Bounds().Size() {
		t.Fatalf("size %v, want %v", got.Bounds().Size(), want.Bounds().Size())
	}
	gb, wb := got.Bounds(), want.Bounds()
	for y := 0; y < gb.Dy(); y++ {
		for x := 0; x < gb.Dx(); x++ {
			g := color.NRGBAModel.Convert(got.At(gb.Min.X+x, gb.Min.Y+y)).(color.NRGBA)
			w := color.NRGBAModel.Convert(want.At(wb.Min.X+x, wb.Min.Y+y)).(color.NRGBA)
			if g.A == 0 && w.A == 0 {
				continue
			}
			if g != w {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, g, w)
			}
		}
	}
}

// TestFiles decodes every entry of the files testdata/gen.py writes with
// Pillow and ImageMagick and compares them with Pillow's decode.
func TestFiles(t *testing.T) {
	names, _ := filepath.Glob("testdata/*.ico")
	if len(names) == 0 {
		t.Fatal("no test files")
	}
	for _, name := range names {
		t.Run(filepath.Base(name), func(t *testing.T) {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			var d Decoder
			info, err := d.Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			for i := range info.Entries {
				got, err := d.DecodeEntry(data, i)
				if err != nil {
					t.Fatalf("entry %d: %v", i, err)
				}
				f, err := os.Open(fmt.Sprintf("%s.%d.png", name, i))
				if err != nil {
					t.Fatal(err)
				}
				want, err := png.Decode(f)
				f.Close()
				if err != nil {
					t.Fatal(err)
				}
				compare(t, got, want)
			}
			m, format, err := image.Decode(bytes.NewReader(data))
			if err != nil || format != "ico" {
				t.Fatalf("image.Decode: %v %q", err, format)
			}
			want, _ := d.DecodeEntry(data, Largest(info.Entries))
			compare(t, m, want)
		})
	}
}

func TestParse(t *testing.T) {
	data, _ := os.ReadFile("testdata/im-multi.ico")
	info, err := new(Decoder).Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if info.Kind != KindIcon || len(info.Entries) != 3 {
		t.Fatalf("%+v", info)
	}
	e := info.Entries[0]
	if e.Width != 256 || e.Height != 256 || e.Encoding != EncodingPNG || info.Entries[1].Encoding != EncodingBMP {
		t.Errorf("entries %+v", info.Entries)
	}
	if Largest(info.Entries) != 0 {
		t.Errorf("Largest = %d", Largest(info.Entries))
	}
	// A prefix that ends after the directory parses; the cut entries
	// report io.ErrUnexpectedEOF.
	cut := data[:100]
	info, err = new(Decoder).Parse(cut)
	if err != nil {
		t.Fatal(err)
	}
	if info.Entries[2].Encoding != EncodingUnknown {
		t.Errorf("entry past the data: %v", info.Entries[2].Encoding)
	}
	if _, err := new(Decoder).DecodeEntry(cut, 0); err != io.ErrUnexpectedEOF {
		t.Errorf("cut entry: %v", err)
	}
	if _, err := new(Decoder).DecodeEntry(data, 3); err != ErrRange {
		t.Errorf("index 3: %v", err)
	}
}

func TestBadDirectories(t *testing.T) {
	dir := func(kind, n uint16, entries ...[16]byte) []byte {
		b := binary.LittleEndian.AppendUint16(nil, 0)
		b = binary.LittleEndian.AppendUint16(b, kind)
		b = binary.LittleEndian.AppendUint16(b, n)
		for _, e := range entries {
			b = append(b, e[:]...)
		}
		return b
	}
	var inside [16]byte
	binary.LittleEndian.PutUint32(inside[12:], 6) // offset inside the directory
	for name, tc := range map[string]struct {
		b   []byte
		err error
	}{
		"type 3":      {dir(3, 1), ErrFormat},
		"no entries":  {dir(1, 0), ErrFormat},
		"short":       {dir(1, 2, [16]byte{}), ErrFormat},
		"inside":      {dir(1, 1, inside), ErrFormat},
		"too many":    {dir(1, 5000), ErrTooLarge},
		"short magic": {[]byte{0, 0, 1}, ErrFormat},
	} {
		if _, err := new(Decoder).Parse(tc.b); !errors.Is(err, tc.err) {
			t.Errorf("%s: %v, want %v", name, err, tc.err)
		}
	}
}

func TestSizeMismatch(t *testing.T) {
	var buf bytes.Buffer
	if err := Encode(&buf, []image.Image{image.NewNRGBA(image.Rect(0, 0, 16, 16))}); err != nil {
		t.Fatal(err)
	}
	b := buf.Bytes()
	b[6] = 17 // directory width no longer matches the DIB
	if _, err := new(Decoder).DecodeEntry(b, 0); !errors.Is(err, ErrFormat) {
		t.Errorf("mismatch: %v", err)
	}
	b[6] = 0 // a stored 0 accepts the entry's own size
	if _, err := new(Decoder).DecodeEntry(b, 0); err != nil {
		t.Errorf("size 0: %v", err)
	}
}

// Select scores, from Chromium's select_favicon_frames.cc rules.
func TestSelect(t *testing.T) {
	e := func(sizes ...int) []Entry {
		var es []Entry
		for _, s := range sizes {
			es = append(es, Entry{Width: s, Height: s, BitCount: 32})
		}
		return es
	}
	for _, tc := range []struct {
		entries []Entry
		px      int
		want    int
		score   float64
	}{
		{e(16, 32, 48), 32, 1, 1},
		{e(16, 48), 32, 1, 32.0/48*0.01 + 0.15}, // downscale beats upscale
		{e(16, 24), 32, 1, 24.0/32*0.01 + 0.1},  // closest upscale
		{e(16, 256), 16, 0, 1},                  // exact
		{e(256, 8), 16, 1, 8.0/16*0.01 + 0.1},   // upscale beats huge
		{e(64, 48), 16, 1, 16.0/48*0.01 + 0.15}, // closest downscale
		{nil, 16, -1, 0},
		{e(16, 48), 0, 1, 1}, // px <= 0: Largest
	} {
		i, s := Select(tc.entries, tc.px)
		if i != tc.want || math.Abs(s-tc.score) > 1e-12 {
			t.Errorf("Select(%v, %d) = %d, %v; want %d, %v", tc.entries, tc.px, i, s, tc.want, tc.score)
		}
	}
	if PixelSize(16, 1.5) != 24 || PixelSize(16, 0) != 16 {
		t.Error("PixelSize")
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	var imgs []image.Image
	for _, n := range []int{16, 32, 256} {
		m := image.NewNRGBA(image.Rect(0, 0, n, n))
		for y := range n {
			for x := range n {
				m.SetNRGBA(x, y, color.NRGBA{uint8(x), uint8(y), 9, uint8((x + y) % 256)})
			}
		}
		imgs = append(imgs, m)
	}
	var buf bytes.Buffer
	if err := Encode(&buf, imgs); err != nil {
		t.Fatal(err)
	}
	var d Decoder
	info, err := d.Parse(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range imgs {
		got, err := d.DecodeEntry(buf.Bytes(), i)
		if err != nil {
			t.Fatalf("entry %d: %v", i, err)
		}
		compare(t, got, m)
	}
	if info.Entries[2].Encoding != EncodingPNG || info.Entries[0].Encoding != EncodingBMP {
		t.Errorf("encodings %+v", info.Entries)
	}

	// A cursor keeps its hot spot.
	buf.Reset()
	if err := EncodeCursor(&buf, imgs[:1], []image.Point{{3, 5}}); err != nil {
		t.Fatal(err)
	}
	info, err = d.Parse(buf.Bytes())
	if err != nil || info.Kind != KindCursor || info.Entries[0].HotSpot != image.Pt(3, 5) {
		t.Fatalf("cursor: %+v %v", info, err)
	}
	if _, f, err := image.Decode(bytes.NewReader(buf.Bytes())); err != nil || f != "ico" {
		t.Errorf("image.Decode CUR: %v %q", err, f)
	}

	if err := Encode(io.Discard, []image.Image{image.NewNRGBA(image.Rect(0, 0, 257, 1))}); !errors.Is(err, ErrTooLarge) {
		t.Errorf("257 wide: %v", err)
	}
}

func TestDecodeBounded(t *testing.T) {
	// An entry claiming 1 GiB is refused before it is read.
	b := binary.LittleEndian.AppendUint16(nil, 0)
	b = binary.LittleEndian.AppendUint16(b, 1)
	b = binary.LittleEndian.AppendUint16(b, 1)
	e := make([]byte, 16)
	binary.LittleEndian.PutUint32(e[8:], 1<<30)
	binary.LittleEndian.PutUint32(e[12:], 22)
	b = append(b, e...)
	if _, err := Decode(io.MultiReader(bytes.NewReader(b), zeros{})); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge entry: %v", err)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func FuzzDecode(f *testing.F) {
	names, _ := filepath.Glob("testdata/*.ico")
	for _, n := range names {
		b, _ := os.ReadFile(n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{MaxPixels: 1 << 16, MaxEntries: 64}
		info, err := d.Parse(data)
		if err != nil {
			return
		}
		for i := range info.Entries {
			d.DecodeEntry(data, i)
		}
		Select(info.Entries, 16)
		DecodeMax(bytes.NewReader(data), 1<<16)
		DecodeConfig(bytes.NewReader(data))
	})
}
