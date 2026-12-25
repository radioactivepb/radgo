package tiff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/internal/ccitt"
)

type manifestEntry struct {
	Pages int `json:"pages"`
	Tol   int `json:"tol"`
}

func readManifest(t testing.TB) map[string]manifestEntry {
	b, err := os.ReadFile("testdata/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]manifestEntry
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func openFile(t testing.TB, name string) *File {
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	f, err := new(Decoder).Open(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	return f
}

// TestFiles decodes every page of the files testdata/gen.py writes with
// Pillow and ImageMagick (libtiff) and compares with Pillow's decode.
func TestFiles(t *testing.T) {
	for name, me := range readManifest(t) {
		t.Run(name, func(t *testing.T) {
			f := openFile(t, name)
			if len(f.Pages) != me.Pages {
				t.Fatalf("%d pages, want %d", len(f.Pages), me.Pages)
			}
			for i := range f.Pages {
				got, err := f.Decode(i)
				if err != nil {
					t.Fatalf("page %d: %v", i, err)
				}
				base := filepath.Join("testdata", fmt.Sprintf("%s.%d", name, i))
				if raw, err := os.ReadFile(base + ".cmyk"); err == nil {
					c, ok := got.(*image.CMYK)
					if !ok {
						t.Fatalf("page %d: %T, want *image.CMYK", i, got)
					}
					for y := range c.Rect.Dy() {
						row := c.Pix[y*c.Stride : y*c.Stride+4*c.Rect.Dx()]
						for x, v := range raw[len(row)*y : len(row)*(y+1)] {
							if d := int(row[x]) - int(v); d > me.Tol || -d > me.Tol {
								t.Fatalf("page %d row %d byte %d = %d, want %d (tolerance %d)", i, y, x, row[x], v, me.Tol)
							}
						}
					}
					continue
				}
				pf, err := os.Open(base + ".png")
				if err != nil {
					t.Fatal(err)
				}
				want, err := png.Decode(pf)
				pf.Close()
				if err != nil {
					t.Fatal(err)
				}
				compare(t, got, want, me.Tol)
			}
		})
	}
}

func compare(t *testing.T, got, want image.Image, tol int) {
	t.Helper()
	if got.Bounds() != want.Bounds() {
		t.Fatalf("bounds %v, want %v", got.Bounds(), want.Bounds())
	}
	b := got.Bounds()
	worst := 0
	for y := b.Min.Y; y < b.Max.Y; y++ {
		for x := b.Min.X; x < b.Max.X; x++ {
			g := color.NRGBAModel.Convert(got.At(x, y)).(color.NRGBA)
			w := color.NRGBAModel.Convert(want.At(x, y)).(color.NRGBA)
			if g.A == 0 && w.A == 0 {
				continue
			}
			for _, d := range []int{int(g.R) - int(w.R), int(g.G) - int(w.G), int(g.B) - int(w.B), int(g.A) - int(w.A)} {
				worst = max(worst, d, -d)
			}
			if worst > tol {
				t.Fatalf("pixel (%d,%d) = %v, want %v (tolerance %d)", x, y, g, w, tol)
			}
		}
	}
}

func TestPageInfo(t *testing.T) {
	f := openFile(t, "im-tiles-zip-pred.tif")
	p := f.Pages[0]
	if !p.Tiled || p.TileWidth != 16 || p.Compression != CompressionDeflate || p.Predictor != 2 || p.Photometric != PhotometricRGB {
		t.Errorf("page %+v", p)
	}
	f = openFile(t, "im-rgba-assoc.tif")
	if f.Pages[0].Alpha != AlphaAssociated {
		t.Errorf("alpha %v", f.Pages[0].Alpha)
	}
	m, _ := f.Decode(0)
	if _, ok := m.(*image.RGBA); !ok {
		t.Errorf("associated alpha gives %T", m)
	}
	f = openFile(t, "pil-rgba-lzw.tif")
	m, _ = f.Decode(0)
	if _, ok := m.(*image.NRGBA); !ok {
		t.Errorf("unassociated alpha gives %T", m)
	}
	f = openFile(t, "im-gray16-lzw.tif")
	m, _ = f.Decode(0)
	if _, ok := m.(*image.Gray16); !ok {
		t.Errorf("16-bit grey gives %T", m)
	}
}

func TestImageDecode(t *testing.T) {
	for _, name := range []string{"pil-rgb-tiff_lzw.tif", "im-msb.tif"} {
		data, _ := os.ReadFile(filepath.Join("testdata", name))
		// A plain reader is read into memory; a bytes.Reader is used in place.
		for _, r := range []io.Reader{bytes.NewBuffer(data), bytes.NewReader(data)} {
			m, format, err := image.Decode(r)
			if err != nil || format != "tiff" || m.Bounds().Dx() != 23 {
				t.Errorf("%s: %v %q", name, err, format)
			}
		}
		cfg, err := DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width != 23 || cfg.Height != 17 {
			t.Errorf("DecodeConfig %s: %+v %v", name, cfg, err)
		}
	}
}

func TestEncodeRoundTrip(t *testing.T) {
	r := image.Rect(0, 0, 37, 300) // several strips
	gray := image.NewGray(r)
	gray16 := image.NewGray16(r)
	rgba := image.NewRGBA(r)
	nrgba := image.NewNRGBA(r)
	nrgba64 := image.NewNRGBA64(r)
	cmyk := image.NewCMYK(r)
	pal := image.NewPaletted(r, color.Palette{color.Black, color.White, color.RGBA{200, 10, 30, 255}})
	for y := range r.Dy() {
		for x := range r.Dx() {
			v := uint8(x*7 + y*3)
			gray.SetGray(x, y, color.Gray{v})
			gray16.SetGray16(x, y, color.Gray16{uint16(x*1000 + y)})
			rgba.SetRGBA(x, y, color.RGBA{v / 2, v / 3, v / 4, v | 0x80})
			nrgba.SetNRGBA(x, y, color.NRGBA{v, 255 - v, uint8(y), uint8(x * 5)})
			nrgba64.SetNRGBA64(x, y, color.NRGBA64{uint16(x * 999), uint16(y * 77), 5, uint16(x*1000 + 1)})
			cmyk.SetCMYK(x, y, color.CMYK{v, 1, 2, uint8(y)})
			pal.SetColorIndex(x, y, uint8((x+y)%3))
		}
	}
	for _, m := range []image.Image{gray, gray16, rgba, nrgba, nrgba64, cmyk, pal} {
		for _, o := range []*Options{nil, {Compression: CompressionLZW}, {Compression: CompressionDeflate, Predictor: true}, {Compression: CompressionLZW, Predictor: true}} {
			var buf bytes.Buffer
			if err := Encode(&buf, m, o); err != nil {
				t.Fatal(err)
			}
			got, err := Decode(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("%T %+v: %v", m, o, err)
			}
			if fmt.Sprintf("%T", got) != fmt.Sprintf("%T", m) {
				t.Fatalf("%T %+v: decoded as %T", m, o, got)
			}
			if !samePixels(got, m) {
				t.Fatalf("%T %+v: pixels differ", m, o)
			}
		}
	}
	if os.Getenv("RADLIB_TIFF_WRITE") != "" {
		// For testdata/gen.py check: Pillow must read what Encode writes.
		dir := os.Getenv("RADLIB_TIFF_WRITE")
		for i, m := range []image.Image{gray, gray16, rgba, nrgba, nrgba64, cmyk, pal} {
			var buf bytes.Buffer
			Encode(&buf, m, &Options{Compression: CompressionLZW, Predictor: true})
			os.WriteFile(filepath.Join(dir, fmt.Sprintf("enc%d.tif", i)), buf.Bytes(), 0o644)
		}
	}
}

func samePixels(a, b image.Image) bool {
	r := a.Bounds()
	for y := r.Min.Y; y < r.Max.Y; y++ {
		for x := r.Min.X; x < r.Max.X; x++ {
			r1, g1, b1, a1 := a.At(x, y).RGBA()
			r2, g2, b2, a2 := b.At(x, y).RGBA()
			if r1 != r2 || g1 != g2 || b1 != b2 || a1 != a2 {
				return false
			}
		}
	}
	return true
}

func TestLZW(t *testing.T) {
	// Round trips across the code-width changes and a table reset.
	for _, n := range []int{0, 1, 2, 511, 512, 513, 5000, 100000} {
		src := make([]byte, n)
		s := uint32(1)
		for i := range src {
			s = s*1103515245 + 12345
			src[i] = byte(s>>16) & 0x1f
		}
		enc := lzwEncode(src)
		dst := make([]byte, n)
		got, err := lzwDecode(dst, enc)
		if err != nil || got != n || !bytes.Equal(dst, src) {
			t.Fatalf("n=%d: %d bytes, %v", n, got, err)
		}
	}
	// A bomb: a tiny stream cannot write past the expected size.
	zeros := lzwEncode(make([]byte, 1<<20))
	dst := make([]byte, 100)
	if n, _ := lzwDecode(dst, zeros); n != 100 {
		t.Errorf("bomb wrote %d", n)
	}
	if _, err := lzwDecode(dst, []byte{0, 1, 2}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("old-style: %v", err)
	}
}

func TestPackBits(t *testing.T) {
	// The example from TIFF 6.0 section 9.
	src := []byte{0xFE, 0xAA, 0x02, 0x80, 0x00, 0x2A, 0xFD, 0xAA, 0x03, 0x80, 0x00, 0x2A, 0x22, 0xF7, 0xAA}
	want := []byte{0xAA, 0xAA, 0xAA, 0x80, 0x00, 0x2A, 0xAA, 0xAA, 0xAA, 0xAA, 0x80, 0x00, 0x2A, 0x22, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA, 0xAA}
	dst := make([]byte, len(want))
	unpackBits(dst, src)
	if !bytes.Equal(dst, want) {
		t.Errorf("got % x", dst)
	}
}

// tiny builds a little-endian TIFF with the given IFD entries
// (tag, type, count, value) and data appended at offset 8.
func tiny(data []byte, entries ...[4]uint32) []byte {
	b := []byte{'I', 'I', 42, 0}
	ifd := 8 + len(data) + len(data)&1
	b = binary.LittleEndian.AppendUint32(b, uint32(ifd))
	b = append(b, data...)
	if len(data)&1 == 1 {
		b = append(b, 0)
	}
	b = binary.LittleEndian.AppendUint16(b, uint16(len(entries)))
	for _, e := range entries {
		b = binary.LittleEndian.AppendUint16(b, uint16(e[0]))
		b = binary.LittleEndian.AppendUint16(b, uint16(e[1]))
		b = binary.LittleEndian.AppendUint32(b, e[2])
		b = binary.LittleEndian.AppendUint32(b, e[3])
	}
	return binary.LittleEndian.AppendUint32(b, 0)
}

func TestHostile(t *testing.T) {
	open := func(b []byte) (*File, error) {
		return new(Decoder).Open(bytes.NewReader(b), int64(len(b)))
	}
	gray := func(w, h, comp, count uint32, data []byte) []byte {
		return tiny(data,
			[4]uint32{256, 4, 1, w}, [4]uint32{257, 4, 1, h}, [4]uint32{258, 3, 1, 8},
			[4]uint32{259, 3, 1, comp}, [4]uint32{262, 3, 1, 1},
			[4]uint32{273, 4, 1, 8}, [4]uint32{279, 4, 1, count})
	}
	// A huge page is refused before allocation.
	f, err := open(gray(1<<20, 1<<20, 1, 1, []byte{0}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Decode(0); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge page: %v", err)
	}
	// A byte count past the end of the file.
	f, _ = open(gray(4, 4, 1, 1<<30, []byte{0}))
	if _, err := f.Decode(0); !errors.Is(err, ErrFormat) {
		t.Errorf("count past end: %v", err)
	}
	// A Deflate bomb decodes only to the expected size.
	var z bytes.Buffer
	zw := zlib.NewWriter(&z)
	zw.Write(make([]byte, 64<<20))
	zw.Close()
	f, _ = open(gray(16, 16, 8, uint32(z.Len()), z.Bytes()))
	if m, err := f.Decode(0); err != nil || m.Bounds().Dx() != 16 {
		t.Errorf("deflate bomb: %v", err)
	}
	// An IFD that points to itself.
	b := gray(1, 1, 1, 1, []byte{0})
	binary.LittleEndian.PutUint32(b[len(b)-4:], binary.LittleEndian.Uint32(b[4:]))
	if _, err := open(b); !errors.Is(err, ErrFormat) {
		t.Errorf("IFD loop: %v", err)
	}
	// BigTIFF and junk.
	if _, err := open([]byte("II+\x00\x08\x00\x00\x00")); !errors.Is(err, ErrUnsupported) {
		t.Errorf("BigTIFF: %v", err)
	}
	if _, err := open([]byte("GIF89a..")); !errors.Is(err, ErrFormat) {
		t.Errorf("junk: %v", err)
	}
	// Decode from a plain reader stops at its bound.
	d := Decoder{MaxPixels: 16}
	if _, err := d.open(io.MultiReader(bytes.NewReader(b), zeroReader{})); !errors.Is(err, ErrTooLarge) {
		t.Errorf("endless stream: %v", err)
	}
	// MaxPages.
	if _, err := (&Decoder{MaxPages: 1}).Open(bytes.NewReader(mustRead(t, "im-pages.tif")), int64(len(mustRead(t, "im-pages.tif")))); !errors.Is(err, ErrTooLarge) {
		t.Errorf("MaxPages: %v", err)
	}
}

func mustRead(t testing.TB, name string) []byte {
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

type zeroReader struct{}

func (zeroReader) Read(p []byte) (int, error) { clear(p); return len(p), nil }

func FuzzDecode(f *testing.F) {
	for name := range readManifest(f) {
		f.Add(mustRead(f, name))
	}
	for _, name := range []string{"prog420_restart", "seq420_restart"} {
		data := recodeFile(f, name)
		f.Add(jpegTiles(data, nil, 37, 29, 1))
		stream, tables := splitTables(data)
		f.Add(jpegTiles(stream, tables, 37, 29, 2))
	}
	f.Fuzz(func(t *testing.T, data []byte) {
		d := Decoder{MaxPixels: 1 << 16, MaxPages: 8}
		file, err := d.Open(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return
		}
		for i := range file.Pages {
			m, err := file.Decode(i)
			if err == nil && m == nil {
				t.Fatal("nil image without error")
			}
		}
	})
}

// fax builds a WhiteIsZero CCITT page of one strip.
func fax(w, h, comp uint32, data []byte) []byte {
	return tiny(data,
		[4]uint32{256, 4, 1, w}, [4]uint32{257, 4, 1, h},
		[4]uint32{259, 3, 1, comp}, [4]uint32{262, 3, 1, 0},
		[4]uint32{273, 4, 1, 8}, [4]uint32{279, 4, 1, uint32(len(data))})
}

// bitBytes packs a string of 0 and 1 into bytes; spaces are skipped.
func bitBytes(s string) []byte {
	var b []byte
	n := 0
	for _, c := range s {
		if c == ' ' {
			continue
		}
		if n%8 == 0 {
			b = append(b, 0)
		}
		b[n/8] |= byte(c-'0') << (7 - n%8)
		n++
	}
	return b
}

func TestCCITT(t *testing.T) {
	decode := func(file []byte) (*image.Gray, error) {
		m, err := Decode(bytes.NewReader(file))
		if err != nil {
			return nil, err
		}
		return m.(*image.Gray), nil
	}
	// The longest code a row can have: horizontal mode for runs of one
	// pixel, 6 bits a pixel.
	const wide = 100000
	m, err := decode(fax(wide, 1, 4, bitBytes(strings.Repeat("001 000111 010", wide/2))))
	if err != nil {
		t.Fatal(err)
	}
	for x, v := range m.Pix {
		if want := uint8(255 * (1 - x%2)); v != want {
			t.Fatalf("pixel %d is %d, want %d", x, v, want)
		}
	}
	// Rows the data does not have are white: 8 black pixels, then the end.
	m, err = decode(fax(8, 3, 4, bitBytes("001 00110101 000101")))
	if err != nil || !bytes.Equal(m.Pix, append(make([]byte, 8), bytes.Repeat([]byte{255}, 16)...)) {
		t.Errorf("short strip: %v %v", m, err)
	}
	// Group 3: a damaged row (an impossible code) repeats the one above.
	eol := "000000000001"
	m, err = decode(fax(8, 3, 3, bitBytes(eol+"00110101 000101"+eol+"000000001 1"+eol+"10011")))
	if err != nil || !bytes.Equal(m.Pix, append(make([]byte, 16), bytes.Repeat([]byte{255}, 8)...)) {
		t.Errorf("damaged row: %v %v", m, err)
	}
	for _, c := range []struct {
		name string
		file []byte
		want error
	}{
		{"uncompressed mode", fax(8, 1, 4, bitBytes("0000001111 1")), ErrUnsupported},
		{"bad code", fax(8, 1, 4, bitBytes("0000000011111111")), ErrFormat},
		{"too wide", fax(ccitt.MaxColumns+1, 1, 4, []byte{0x80}), ErrTooLarge},
		{"8-bit samples", tiny([]byte{0x80}, [4]uint32{256, 4, 1, 8}, [4]uint32{257, 4, 1, 1}, [4]uint32{258, 3, 1, 8},
			[4]uint32{259, 3, 1, 4}, [4]uint32{273, 4, 1, 8}, [4]uint32{279, 4, 1, 1}), ErrUnsupported},
	} {
		if _, err := decode(c.file); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	// T4Options: uncompressed mode is an error only where bit 1 allows it,
	// and the tag means nothing for another compression.
	noise := bitBytes(eol + "10011" + eol + "000000001111" + eol + "10011")
	t4 := func(comp, typ, val uint32) []byte {
		return tiny(noise, [4]uint32{256, 4, 1, 8}, [4]uint32{257, 4, 1, 3},
			[4]uint32{259, 3, 1, comp}, [4]uint32{262, 3, 1, 0}, [4]uint32{273, 4, 1, 8},
			[4]uint32{279, 4, 1, uint32(len(noise))}, [4]uint32{292, typ, 1, val})
	}
	if _, err := decode(t4(3, 4, 0)); err != nil {
		t.Errorf("noise: %v", err)
	}
	if _, err := decode(t4(3, 4, 2)); !errors.Is(err, ErrUnsupported) {
		t.Errorf("uncompressed mode allowed: %v", err)
	}
	if _, err := decode(t4(1, 2, 0)); err != nil {
		t.Errorf("T4Options of the wrong type without CCITT: %v", err)
	}
	// Tiles that overhang the page are bounded by their pixels, not by
	// their packed bytes.
	tiles := func(n uint32) []byte {
		arr := make([]byte, 4*n) // offsets and counts, all 8 and 8
		for i := range n {
			arr[4*i] = 8
		}
		return tiny(arr, [4]uint32{256, 4, 1, 1}, [4]uint32{257, 4, 1, 1024 * n}, [4]uint32{259, 3, 1, 3}, [4]uint32{262, 3, 1, 0},
			[4]uint32{322, 4, 1, 65536}, [4]uint32{323, 4, 1, 1024}, [4]uint32{324, 4, n, 8}, [4]uint32{325, 4, n, 8})
	}
	if _, err := decode(tiles(4)); err != nil {
		t.Errorf("4 tiles: %v", err)
	}
	if _, err := decode(tiles(5)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("5 overhanging tiles: %v, want ErrTooLarge", err)
	}
	// Bytes after the last row are not read as another row.
	if m, err := decode(fax(8, 1, 2, bitBytes("10011 000 1111111111111111"))); err != nil || m.Pix[0] != 255 {
		t.Errorf("bytes after the last row: %v %v", m, err)
	}
	if err := Encode(io.Discard, m, &Options{Compression: CompressionCCITTGroup4}); !errors.Is(err, ErrUnsupported) {
		t.Errorf("Encode: %v", err)
	}
}
