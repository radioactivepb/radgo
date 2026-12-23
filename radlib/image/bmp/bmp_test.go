package bmp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestFiles decodes the files testdata/gen.py writes with Pillow and
// ImageMagick and compares them with those tools' decodes.
func TestFiles(t *testing.T) {
	names, _ := filepath.Glob("testdata/*.bmp")
	if len(names) == 0 {
		t.Fatal("no test files")
	}
	for _, name := range names {
		t.Run(filepath.Base(name), func(t *testing.T) {
			data, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			got, _, err := new(Decoder).DecodeImage(data)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Open(strings.TrimSuffix(name, ".bmp") + ".png")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			want, err := png.Decode(f)
			if err != nil {
				t.Fatal(err)
			}
			compare(t, got, want)

			// image.Decode finds the format, and reads the same.
			m, format, err := image.Decode(bytes.NewReader(data))
			if err != nil || format != "bmp" {
				t.Fatalf("image.Decode: %v, %q", err, format)
			}
			compare(t, m, want)
		})
	}
}

func compare(t *testing.T, got, want image.Image) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	b := got.Bounds()
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
			w := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
			if g.A == 0 && w.A == 0 {
				continue
			}
			if g != w {
				t.Fatalf("pixel (%d,%d) = %v, want %v", x, y, g, w)
			}
		}
	}
}

// dib builds a headerless DIB: a header of size hs (40 or more), then
// extra (masks), then the colour table, then pixels.
type dib struct {
	hs        int
	w, h      int32
	bpp       uint16
	comp      uint32
	clrUsed   uint32
	hdrMasks  [4]uint32 // in the header for hs >= 52
	csType    uint32
	extra     []uint32 // after the header
	palette   [][3]byte
	pixels    []byte
	sizeImage uint32
}

func (d dib) bytes() []byte {
	b := make([]byte, d.hs)
	binary.LittleEndian.PutUint32(b, uint32(d.hs))
	binary.LittleEndian.PutUint32(b[4:], uint32(d.w))
	binary.LittleEndian.PutUint32(b[8:], uint32(d.h))
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], d.bpp)
	binary.LittleEndian.PutUint32(b[16:], d.comp)
	binary.LittleEndian.PutUint32(b[20:], d.sizeImage)
	binary.LittleEndian.PutUint32(b[32:], d.clrUsed)
	if d.hs >= 56 {
		for i, m := range d.hdrMasks {
			binary.LittleEndian.PutUint32(b[40+4*i:], m)
		}
	}
	if d.hs >= 108 {
		binary.LittleEndian.PutUint32(b[56:], d.csType)
	}
	for _, m := range d.extra {
		b = binary.LittleEndian.AppendUint32(b, m)
	}
	for _, c := range d.palette {
		b = append(b, c[2], c[1], c[0], 0)
	}
	return append(b, d.pixels...)
}

// file wraps a DIB in a 14-byte file header.
func file(d dib) []byte {
	body := d.bytes()
	off := 14 + len(body) - len(d.pixels)
	h := []byte{'B', 'M'}
	h = binary.LittleEndian.AppendUint32(h, uint32(14+len(body)))
	h = binary.LittleEndian.AppendUint32(h, 0)
	h = binary.LittleEndian.AppendUint32(h, uint32(off))
	return append(h, body...)
}

func px(m *image.NRGBA, x, y int) color.NRGBA { return m.NRGBAAt(x, y) }

func TestPaletteIndexPastTable(t *testing.T) {
	// 2x1, 8 bpp, two palette entries; index 5 is past the table.
	d := dib{hs: 40, w: 2, h: 1, bpp: 8, clrUsed: 2,
		palette: [][3]byte{{10, 20, 30}, {40, 50, 60}},
		pixels:  []byte{1, 5, 0, 0}}
	m, info, err := new(Decoder).DecodeImage(file(d))
	if err != nil {
		t.Fatal(err)
	}
	if info.PaletteSize != 2 {
		t.Errorf("PaletteSize = %d", info.PaletteSize)
	}
	if got := px(m, 0, 0); got != (color.NRGBA{40, 50, 60, 255}) {
		t.Errorf("pixel 0 = %v", got)
	}
	if got := px(m, 1, 0); got != (color.NRGBA{0, 0, 0, 255}) {
		t.Errorf("index past palette = %v, want opaque black", got)
	}
}

func TestTopDown(t *testing.T) {
	// 1x2 24 bpp: first stored row is the top with a negative height.
	pix := []byte{0, 0, 255, 0, 0, 255, 0, 0} // red, then green
	for _, h := range []int32{2, -2} {
		m, info, err := new(Decoder).DecodeImage(file(dib{hs: 40, w: 1, h: h, bpp: 24, pixels: pix}))
		if err != nil {
			t.Fatal(err)
		}
		top := px(m, 0, 0)
		want := color.NRGBA{0, 255, 0, 255} // bottom-up: second stored row on top
		if h < 0 {
			want = color.NRGBA{255, 0, 0, 255}
		}
		if top != want || info.TopDown != (h < 0) || info.Height != 2 {
			t.Errorf("height %d: top = %v, info %+v", h, top, info)
		}
	}
}

func TestRLE8SkipsTransparent(t *testing.T) {
	// 4x2 RLE8: row 0: run of 2 of index 1, then end of line; row 1:
	// delta (1,0), absolute 3 pixels? only one fits: absolute 1 not allowed
	// (n >= 3), so use a run of 1 then end of bitmap.
	pix := []byte{
		2, 1, 0, 0, // row 0: 2 x idx1, EOL
		0, 2, 1, 0, // delta x+1
		1, 1, // 1 x idx1
		0, 1, // EOB
	}
	d := dib{hs: 40, w: 4, h: 2, bpp: 8, comp: 1, clrUsed: 2,
		palette: [][3]byte{{0, 0, 0}, {200, 100, 50}}, pixels: pix}
	m, info, err := new(Decoder).DecodeImage(file(d))
	if err != nil {
		t.Fatal(err)
	}
	c := color.NRGBA{200, 100, 50, 255}
	// Bottom-up: file row 0 is image row 1.
	want := map[image.Point]color.NRGBA{{0, 1}: c, {1, 1}: c, {1, 0}: c}
	for y := range 2 {
		for x := range 4 {
			w := want[image.Pt(x, y)]
			if got := px(m, x, y); got != w {
				t.Errorf("(%d,%d) = %v, want %v", x, y, got, w)
			}
		}
	}
	if !info.HasAlpha {
		t.Error("HasAlpha false with skipped pixels")
	}
}

func TestRLERunPastRowCut(t *testing.T) {
	// A run of 200 in a 3-wide row is cut at the row's end.
	pix := []byte{200, 1, 0, 1}
	d := dib{hs: 40, w: 3, h: 1, bpp: 8, comp: 1, clrUsed: 2,
		palette: [][3]byte{{0, 0, 0}, {9, 9, 9}}, pixels: pix}
	m, _, err := new(Decoder).DecodeImage(file(d))
	if err != nil {
		t.Fatal(err)
	}
	for x := range 3 {
		if got := px(m, x, 0); got != (color.NRGBA{9, 9, 9, 255}) {
			t.Errorf("x=%d: %v", x, got)
		}
	}
}

func TestZeroAlphaMeansOpaque(t *testing.T) {
	// V3 (56-byte) header, 32 bpp BI_RGB with an alpha mask: all alpha
	// zero is opaque; one non-zero alpha makes the zeros transparent.
	masks := [4]uint32{0xff0000, 0xff00, 0xff, 0xff000000}
	zero := []byte{1, 2, 3, 0, 4, 5, 6, 0}
	m, info, err := new(Decoder).DecodeImage(file(dib{hs: 56, w: 2, h: 1, bpp: 32, hdrMasks: masks, pixels: zero}))
	if err != nil {
		t.Fatal(err)
	}
	if px(m, 0, 0) != (color.NRGBA{3, 2, 1, 255}) || info.HasAlpha {
		t.Errorf("all-zero alpha: %v, HasAlpha %v", px(m, 0, 0), info.HasAlpha)
	}
	some := []byte{1, 2, 3, 0, 4, 5, 6, 128}
	m, info, err = new(Decoder).DecodeImage(file(dib{hs: 56, w: 2, h: 1, bpp: 32, hdrMasks: masks, pixels: some}))
	if err != nil {
		t.Fatal(err)
	}
	if px(m, 0, 0).A != 0 || px(m, 1, 0) != (color.NRGBA{6, 5, 4, 128}) || !info.HasAlpha {
		t.Errorf("real alpha: %v %v", px(m, 0, 0), px(m, 1, 0))
	}
	// A 40-byte header ignores the alpha byte outside icons.
	m, _, err = new(Decoder).DecodeImage(file(dib{hs: 40, w: 2, h: 1, bpp: 32, pixels: some}))
	if err != nil {
		t.Fatal(err)
	}
	if px(m, 1, 0).A != 255 {
		t.Errorf("BITMAPINFOHEADER alpha used: %v", px(m, 1, 0))
	}
}

func TestBitfields(t *testing.T) {
	// 40-byte header with BI_BITFIELDS masks after it: 5-6-5.
	pix := []byte{0xff, 0xff, 0x00, 0xf8} // white, pure red
	m, info, err := new(Decoder).DecodeImage(file(dib{hs: 40, w: 2, h: 1, bpp: 16, comp: 3,
		extra: []uint32{0xf800, 0x07e0, 0x001f}, pixels: pix}))
	if err != nil {
		t.Fatal(err)
	}
	if px(m, 0, 0) != (color.NRGBA{255, 255, 255, 255}) || px(m, 1, 0) != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("pixels %v %v", px(m, 0, 0), px(m, 1, 0))
	}
	if info.Masks != [4]uint32{0xf800, 0x07e0, 0x001f, 0} {
		t.Errorf("masks %x", info.Masks)
	}
	// Overlapping masks are refused.
	_, _, err = new(Decoder).DecodeImage(file(dib{hs: 40, w: 2, h: 1, bpp: 16, comp: 3,
		extra: []uint32{0xf800, 0x0fe0, 0x001f}, pixels: pix}))
	if !errors.Is(err, ErrFormat) {
		t.Errorf("overlap: %v", err)
	}
}

func TestBadHeaders(t *testing.T) {
	ok := dib{hs: 40, w: 1, h: 1, bpp: 24, pixels: []byte{0, 0, 0, 0}}
	for name, tc := range map[string]struct {
		d   dib
		err error
	}{
		"header 41":     {dib{hs: 41, w: 1, h: 1, bpp: 24}, ErrFormat},
		"zero width":    {dib{hs: 40, w: 0, h: 1, bpp: 24}, ErrFormat},
		"zero height":   {dib{hs: 40, w: 1, h: 0, bpp: 24}, ErrFormat},
		"min height":    {dib{hs: 40, w: 1, h: -1 << 31, bpp: 24}, ErrFormat},
		"bpp 7":         {dib{hs: 40, w: 1, h: 1, bpp: 7}, ErrFormat},
		"rle8 at 4":     {dib{hs: 40, w: 1, h: 1, bpp: 4, comp: 1}, ErrFormat},
		"top-down rle":  {dib{hs: 40, w: 1, h: -1, bpp: 8, comp: 1}, ErrFormat},
		"compression 9": {dib{hs: 40, w: 1, h: 1, bpp: 24, comp: 9}, ErrFormat},
		"jpeg":          {dib{hs: 40, w: 1, h: 1, bpp: 0, comp: 4}, ErrUnsupported},
		"width 65536":   {dib{hs: 40, w: 65536, h: 1, bpp: 24}, ErrTooLarge},
	} {
		_, _, err := new(Decoder).DecodeImage(file(tc.d))
		if !errors.Is(err, tc.err) {
			t.Errorf("%s: err = %v, want %v", name, err, tc.err)
		}
	}
	if _, _, err := new(Decoder).DecodeImage(file(ok)); err != nil {
		t.Errorf("good file: %v", err)
	}
	if _, _, err := new(Decoder).DecodeImage([]byte("BM\x00")); !errors.Is(err, io.ErrUnexpectedEOF) || !errors.Is(err, ErrFormat) {
		t.Errorf("short: %v", err)
	}
	if _, _, err := new(Decoder).DecodeImage([]byte("GIF89a")); !errors.Is(err, ErrFormat) {
		t.Errorf("not BMP: %v", err)
	}
}

func TestTooLargeBeforeAllocating(t *testing.T) {
	d := dib{hs: 40, w: 60000, h: 60000, bpp: 24}
	_, info, err := new(Decoder).DecodeImage(file(d))
	if !errors.Is(err, ErrTooLarge) || info == nil || info.Width != 60000 {
		t.Fatalf("err %v, info %+v", err, info)
	}
	// MaxPixels lowers the limit.
	small := file(dib{hs: 40, w: 10, h: 10, bpp: 24, pixels: make([]byte, 320)})
	if _, _, err := (&Decoder{MaxPixels: 99}).DecodeImage(small); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPixels 99: %v", err)
	}
	if _, _, err := DecodeMax(bytes.NewReader(small), 100); err != nil {
		t.Errorf("DecodeMax 100: %v", err)
	}
	// Decode reads only the headers for an image over the limit.
	r := &countReader{r: io.MultiReader(bytes.NewReader(file(d)), zeros{})}
	if _, err := Decode(r); !errors.Is(err, ErrTooLarge) || r.n > 1<<10 {
		t.Errorf("Decode: %v after %d bytes", err, r.n)
	}
}

// TestDecodeReadsBounded: Decode stops at the end the headers give, even
// on an endless reader.
func TestDecodeReadsBounded(t *testing.T) {
	data := file(dib{hs: 40, w: 4, h: 4, bpp: 8, comp: 1, clrUsed: 1, palette: [][3]byte{{1, 2, 3}}})
	r := &countReader{r: io.MultiReader(bytes.NewReader(data), zeros{})}
	if _, err := Decode(r); err != nil {
		t.Fatal(err)
	}
	if max := int64(len(data)) + 2*16 + 4*4 + 4; r.n > max {
		t.Errorf("read %d bytes, bound %d", r.n, max)
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

type countReader struct {
	r io.Reader
	n int64
}

func (c *countReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.n += int64(n)
	return n, err
}

func TestDecodePrefix(t *testing.T) {
	data, err := os.ReadFile("testdata/pil-rgb24.bmp")
	if err != nil {
		t.Fatal(err)
	}
	full, _, err := new(Decoder).DecodeImage(data)
	if err != nil {
		t.Fatal(err)
	}
	var d Decoder
	for n := 0; n <= len(data); n++ {
		m, valid, _, err := d.DecodePrefix(data[:n])
		if err == nil {
			// Complete once every row is present (padding may follow).
			if valid != full.Rect {
				t.Fatalf("complete at %d: %v", n, valid)
			}
		} else if n == len(data) || err != io.ErrUnexpectedEOF {
			t.Fatalf("prefix %d: err %v", n, err)
		}
		if m == nil {
			continue
		}
		for y := valid.Min.Y; y < valid.Max.Y; y++ {
			for x := valid.Min.X; x < valid.Max.X; x++ {
				if m.NRGBAAt(x, y) != full.NRGBAAt(x, y) {
					t.Fatalf("prefix %d: (%d,%d) differs", n, x, y)
				}
			}
		}
	}
}

func TestIconDIB(t *testing.T) {
	// 2x2 24 bpp icon: stored height 4, XOR rows then an AND mask with
	// the top-left pixel masked.
	xor := []byte{
		1, 1, 1, 2, 2, 2, 0, 0, // bottom row
		3, 3, 3, 4, 4, 4, 0, 0, // top row
	}
	and := []byte{
		0, 0, 0, 0, // bottom row
		0x80, 0, 0, 0, // top row: x=0 masked
	}
	d := dib{hs: 40, w: 2, h: 4, bpp: 24, pixels: append(xor, and...)}
	m, info, err := new(Decoder).DecodeDIB(d.bytes(), DIBIcon)
	if err != nil {
		t.Fatal(err)
	}
	if info.Height != 2 || px(m, 0, 0).A != 0 || px(m, 1, 0) != (color.NRGBA{4, 4, 4, 255}) || px(m, 0, 1) != (color.NRGBA{1, 1, 1, 255}) {
		t.Errorf("icon: %+v %v %v %v", info, px(m, 0, 0), px(m, 1, 0), px(m, 0, 1))
	}
	// 32 bpp BI_RGB in an icon uses its alpha byte, and then ignores the
	// AND mask.
	xor32 := []byte{1, 1, 1, 128, 2, 2, 2, 255, 3, 3, 3, 255, 4, 4, 4, 255}
	d = dib{hs: 40, w: 2, h: 4, bpp: 32, pixels: append(xor32, 0xff, 0, 0, 0, 0xff, 0, 0, 0)}
	m, _, err = new(Decoder).DecodeDIB(d.bytes(), DIBIcon)
	if err != nil {
		t.Fatal(err)
	}
	if px(m, 0, 1) != (color.NRGBA{1, 1, 1, 128}) || px(m, 1, 0).A != 255 {
		t.Errorf("icon 32: %v %v", px(m, 0, 1), px(m, 1, 0))
	}
	if _, _, err := new(Decoder).DecodeDIB(d.bytes(), 0); !errors.Is(err, ErrUnsupported) {
		t.Errorf("kind 0: %v", err)
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	opaque := image.NewNRGBA(image.Rect(0, 0, 5, 3))
	alpha := image.NewNRGBA(image.Rect(0, 0, 5, 3))
	for y := range 3 {
		for x := range 5 {
			opaque.SetNRGBA(x, y, color.NRGBA{uint8(x * 50), uint8(y * 80), 7, 255})
			alpha.SetNRGBA(x, y, color.NRGBA{uint8(x * 50), uint8(y * 80), 7, uint8(x*60 + y)})
		}
	}
	for _, src := range []*image.NRGBA{opaque, alpha} {
		var buf bytes.Buffer
		if err := Encode(&buf, src); err != nil {
			t.Fatal(err)
		}
		m, info, err := new(Decoder).DecodeImage(buf.Bytes())
		if err != nil {
			t.Fatal(err)
		}
		compare(t, m, src)
		wantBpp := 24
		if src == alpha {
			wantBpp = 32
		}
		if info.BitCount != wantBpp {
			t.Errorf("BitCount %d, want %d", info.BitCount, wantBpp)
		}
		buf.Reset()
		if err := EncodeDIB(&buf, src); err != nil {
			t.Fatal(err)
		}
		m, _, err = new(Decoder).DecodeDIB(buf.Bytes(), DIBClipboard)
		if err != nil {
			t.Fatal(err)
		}
		compare(t, m, src)
	}
	if err := Encode(io.Discard, image.NewNRGBA(image.Rect(0, 0, 65536, 1))); !errors.Is(err, ErrTooLarge) {
		t.Errorf("wide: %v", err)
	}
}

func TestCalibratedProfile(t *testing.T) {
	// V4 header with LCS_CALIBRATED_RGB endpoints of sRGB and gamma 2.2.
	b := make([]byte, 108)
	binary.LittleEndian.PutUint32(b, 108)
	binary.LittleEndian.PutUint32(b[4:], 1)
	binary.LittleEndian.PutUint32(b[8:], 1)
	binary.LittleEndian.PutUint16(b[12:], 1)
	binary.LittleEndian.PutUint16(b[14:], 24)
	fx := func(v float64) uint32 { return uint32(v * (1 << 30)) }
	for i, xy := range [][2]float64{{0.64, 0.33}, {0.30, 0.60}, {0.15, 0.06}} {
		binary.LittleEndian.PutUint32(b[60+12*i:], fx(xy[0]))
		binary.LittleEndian.PutUint32(b[64+12*i:], fx(xy[1]))
	}
	for i := range 3 {
		binary.LittleEndian.PutUint32(b[96+4*i:], 2*65536+13107) // 2.2
	}
	b = append(b, 0, 0, 0, 0)
	_, info, err := new(Decoder).DecodeDIB(b, DIBClipboard)
	if err != nil {
		t.Fatal(err)
	}
	if info.ColorSpace != ColorSpaceCalibratedRGB || info.Calibrated.Gamma[0] < 2.19 || info.Calibrated.Gamma[0] > 2.21 {
		t.Fatalf("info %+v", info)
	}
	p, err := info.Profile()
	if err != nil || p == nil {
		t.Fatalf("Profile: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	names, _ := filepath.Glob("testdata/*.bmp")
	for _, n := range names {
		b, _ := os.ReadFile(n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{MaxPixels: 1 << 16}
		m, _, err := d.DecodeImage(data)
		if err == nil && m == nil {
			t.Fatal("nil image without error")
		}
		for _, k := range []DIBKind{DIBIcon, DIBClipboard} {
			d.DecodeDIB(data, k)
		}
		d.DecodePrefix(data[:len(data)/2])
		r := &countReader{r: bytes.NewReader(data)}
		DecodeMax(r, 1<<16)
		DecodeConfig(bytes.NewReader(data))
		if m != nil && hasAlphaNonZero(m) {
			var buf bytes.Buffer
			if err := Encode(&buf, m); err != nil {
				t.Fatal(err)
			}
			m2, _, err := d.DecodeImage(buf.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			compare(t, m2, m)
		}
	})
}

// hasAlphaNonZero reports whether some pixel has non-zero alpha; an image
// with none does not round-trip (zero alpha everywhere reads as opaque).
func hasAlphaNonZero(m *image.NRGBA) bool {
	for i := 3; i < len(m.Pix); i += 4 {
		if m.Pix[i] != 0 {
			return true
		}
	}
	return false
}
