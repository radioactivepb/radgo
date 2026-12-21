package screenshot

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

func TestCheckSize(t *testing.T) {
	for _, tc := range []struct {
		w, h, max int
		err       error
	}{
		{10, 10, 100, nil},
		{10, 11, 100, ErrTooLarge},
		{math.MaxInt32, math.MaxInt32, math.MaxInt, ErrTooLarge}, // past an int's worth of bytes
	} {
		if err := checkSize(tc.w, tc.h, tc.max); !errors.Is(err, tc.err) || (tc.err == nil) != (err == nil) {
			t.Errorf("checkSize(%d, %d, %d) = %v", tc.w, tc.h, tc.max, err)
		}
	}
	for _, wh := range [][2]int{{0, 5}, {5, 0}, {-1, 5}} {
		if err := checkSize(wh[0], wh[1], 100); err == nil {
			t.Errorf("checkSize(%v) accepted", wh)
		}
	}
	def := DefaultMaxPixels
	if strconv.IntSize == 32 {
		def = defaultMax32
	}
	if (*Options)(nil).maxPixels() != def || (&Options{MaxPixels: -1}).maxPixels() != def {
		t.Error("default MaxPixels")
	}
}

func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, img); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// withSize rewrites a PNG's IHDR to claim w by h pixels.
func withSize(p []byte, w, h uint32) []byte {
	p = bytes.Clone(p)
	// Signature (8), length (4), "IHDR" (4), then width and height.
	binary.BigEndian.PutUint32(p[16:], w)
	binary.BigEndian.PutUint32(p[20:], h)
	binary.BigEndian.PutUint32(p[29:], crc32.ChecksumIEEE(p[12:29]))
	return p
}

func TestDecodeBytes(t *testing.T) {
	src := image.NewNRGBA(image.Rect(0, 0, 3, 2))
	src.Set(0, 0, color.NRGBA{255, 0, 0, 255})
	src.Set(1, 0, color.NRGBA{0, 255, 0, 128}) // half transparent
	p := pngBytes(t, src)

	img, err := decodeBytes(p, 100)
	if err != nil {
		t.Fatal(err)
	}
	if img.Rect != image.Rect(0, 0, 3, 2) {
		t.Fatalf("Rect = %v", img.Rect)
	}
	if c := img.RGBAAt(0, 0); c != (color.RGBA{255, 0, 0, 255}) {
		t.Errorf("0,0 = %v", c)
	}
	if c := img.RGBAAt(1, 0); c.A != 255 || c.G < 126 || c.G > 130 {
		t.Errorf("1,0 = %v, want half green over black", c)
	}
	if c := img.RGBAAt(2, 1); c != (color.RGBA{0, 0, 0, 255}) {
		t.Errorf("2,1 = %v", c)
	}

	if _, err := decodeBytes(p, 5); !errors.Is(err, ErrTooLarge) {
		t.Errorf("max 5: %v", err)
	}
	// A header that claims a huge image is refused before decoding.
	if _, err := decodeBytes(withSize(p, 12000, 12000), DefaultMaxPixels); !errors.Is(err, ErrTooLarge) {
		t.Errorf("huge header: %v", err)
	}
	// 16 bits a channel: each pixel counts three times.
	p16 := pngBytes(t, image.NewRGBA64(image.Rect(0, 0, 5, 5)))
	if _, err := decodeBytes(p16, 74); !errors.Is(err, ErrTooLarge) {
		t.Errorf("16-bit, max 74: %v", err)
	}
	if _, err := decodeBytes(p16, 75); err != nil {
		t.Errorf("16-bit, max 75: %v", err)
	}
	// 8 bits a channel: twice.
	if _, err := decodeBytes(p, 11); !errors.Is(err, ErrTooLarge) {
		t.Errorf("8-bit 3x2, max 11: %v", err)
	}
	if _, err := decodeBytes(p, 12); err != nil {
		t.Errorf("8-bit 3x2, max 12: %v", err)
	}
	// A header that claims another size than the data holds.
	if _, err := decodeBytes(withSize(p, 3, 3), 100); err == nil {
		t.Error("short data accepted")
	}
	for _, bad := range [][]byte{nil, []byte("GIF89a......"), []byte("not an image at all")} {
		if _, err := decodeBytes(bad, 100); err == nil {
			t.Errorf("decodeBytes(%q) accepted", bad)
		}
	}
}

func TestOpaqueOffset(t *testing.T) {
	src := image.NewRGBA(image.Rect(5, 5, 7, 6))
	src.SetRGBA(6, 5, color.RGBA{1, 2, 3, 4})
	dst := opaque(src)
	if dst.Rect != image.Rect(0, 0, 2, 1) || dst.RGBAAt(1, 0) != (color.RGBA{1, 2, 3, 255}) {
		t.Errorf("opaque = %v %v", dst.Rect, dst.RGBAAt(1, 0))
	}
}

func TestDecodeFile(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "a.png")
	if err := os.WriteFile(good, pngBytes(t, image.NewGray(image.Rect(0, 0, 4, 4))), 0o600); err != nil {
		t.Fatal(err)
	}
	img, err := decodeFile(context.Background(), good, 100)
	if err != nil || img.Rect.Dx() != 4 {
		t.Fatalf("decodeFile = %v, %v", img, err)
	}
	if _, err := decodeFile(context.Background(), dir, 100); err == nil {
		t.Error("a folder accepted")
	}
	if _, err := decodeFile(context.Background(), filepath.Join(dir, "none.png"), 100); err == nil {
		t.Error("a missing file accepted")
	}
	// A file past maxFile is refused by its size (a sparse file: no
	// disk space used).
	big := filepath.Join(dir, "big.png")
	f, err := os.Create(big)
	if err != nil {
		t.Fatal(err)
	}
	err = f.Truncate(maxFile + 1)
	f.Close()
	if err != nil {
		t.Skip(err)
	}
	if _, err := decodeFile(context.Background(), big, 100); !errors.Is(err, ErrTooLarge) {
		t.Errorf("big file: %v", err)
	}
}

func TestZFormat(t *testing.T) {
	for _, tc := range []struct {
		name    string
		bpp     int
		msb     bool
		r, g, b uint32
		pixel   []byte
		want    color.RGBA
	}{
		{"32 LSB", 32, false, 0xff0000, 0xff00, 0xff, []byte{0x30, 0x20, 0x10, 0xee}, color.RGBA{0x10, 0x20, 0x30, 255}},
		{"32 MSB", 32, true, 0xff0000, 0xff00, 0xff, []byte{0xee, 0x10, 0x20, 0x30}, color.RGBA{0x10, 0x20, 0x30, 255}},
		{"24 LSB", 24, false, 0xff0000, 0xff00, 0xff, []byte{0x30, 0x20, 0x10}, color.RGBA{0x10, 0x20, 0x30, 255}},
		{"24 MSB", 24, true, 0xff0000, 0xff00, 0xff, []byte{0x10, 0x20, 0x30}, color.RGBA{0x10, 0x20, 0x30, 255}},
		{"BGR", 32, false, 0xff, 0xff00, 0xff0000, []byte{0x30, 0x20, 0x10, 0}, color.RGBA{0x30, 0x20, 0x10, 255}},
		// 10 bits a channel (depth 30): the top 8 bits are kept.
		{"30 bit", 32, false, 0x3ff00000, 0xffc00, 0x3ff, le32(0x3ff<<20 | 0x200<<10 | 0x004), color.RGBA{0xff, 0x80, 0x01, 255}},
		// 5-6-5 packed into 24 bits: short channels are stretched.
		{"565", 24, false, 0xf800, 0x7e0, 0x1f, []byte{0x1f, 0x00, 0}, color.RGBA{0, 0, 255, 255}},
	} {
		f, err := newZFormat(tc.bpp, tc.msb, tc.r, tc.g, tc.b)
		if err != nil {
			t.Errorf("%s: %v", tc.name, err)
			continue
		}
		// Two rows of two pixels, with a padded stride.
		n := tc.bpp / 8
		stride := 2*n + 3
		data := make([]byte, 2*stride)
		copy(data[stride+n:], tc.pixel)
		img := image.NewRGBA(image.Rect(0, 0, 3, 3))
		f.decode(img, 1, 1, data, stride, 2, 2)
		if c := img.RGBAAt(2, 2); c != tc.want {
			t.Errorf("%s: pixel = %v, want %v", tc.name, c, tc.want)
		}
		if c := img.RGBAAt(1, 1); c != (color.RGBA{0, 0, 0, 255}) {
			t.Errorf("%s: zero pixel = %v", tc.name, c)
		}
		if c := img.RGBAAt(0, 0); c != (color.RGBA{}) {
			t.Errorf("%s: wrote outside: %v", tc.name, c)
		}
	}
	for _, bad := range []struct {
		bpp     int
		r, g, b uint32
	}{
		{16, 0xf800, 0x7e0, 0x1f},      // 16 bpp
		{32, 0, 0xff00, 0xff},          // no red
		{32, 0xf0f000, 0xff00, 0xff},   // not contiguous
		{24, 0xff000000, 0xff00, 0xff}, // past 24 bits
	} {
		if _, err := newZFormat(bad.bpp, false, bad.r, bad.g, bad.b); err == nil {
			t.Errorf("newZFormat(%+v) accepted", bad)
		}
	}
}

func le32(v uint32) []byte { return binary.LittleEndian.AppendUint32(nil, v) }

func TestBGRX(t *testing.T) {
	img := image.NewRGBA(image.Rect(0, 0, 2, 3))
	bgrx(img, 1, []byte{1, 2, 3, 0, 4, 5, 6, 9, 7, 8, 9, 0, 10, 11, 12, 0}, 2, 2)
	if c := img.RGBAAt(1, 1); c != (color.RGBA{6, 5, 4, 255}) {
		t.Errorf("1,1 = %v", c)
	}
	if c := img.RGBAAt(0, 2); c != (color.RGBA{9, 8, 7, 255}) {
		t.Errorf("0,2 = %v", c)
	}
	if c := img.RGBAAt(0, 0); c != (color.RGBA{}) {
		t.Errorf("0,0 written: %v", c)
	}
}
