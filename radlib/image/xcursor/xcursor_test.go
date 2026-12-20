package xcursor

import (
	"bytes"
	"encoding/binary"
	"errors"
	"image"
	"strings"
	"testing"
	"time"
)

// testImage describes one image chunk for build.
type testImage struct {
	size, w, h, xhot, yhot, delay uint32
	argb                          uint32 // every pixel
}

// build writes an XCursor file: a comment chunk first, then the images,
// in TOC order. It is written here from the format description, not with
// the decoder's code.
func build(imgs ...testImage) []byte {
	w32 := func(b []byte, v ...uint32) []byte {
		for _, x := range v {
			b = binary.LittleEndian.AppendUint32(b, x)
		}
		return b
	}
	ntoc := uint32(len(imgs) + 1)
	pos := uint32(16) + ntoc*12
	var toc, body []byte
	comment := "made by a test"
	toc = w32(toc, 0xfffe0001, 1, pos)
	body = w32(body, 20, 0xfffe0001, 1, 1, uint32(len(comment)))
	body = append(body, comment...)
	for _, im := range imgs {
		at := pos + uint32(len(body))
		toc = w32(toc, imageType, im.size, at)
		body = w32(body, 36, imageType, im.size, 1, im.w, im.h, im.xhot, im.yhot, im.delay)
		for range im.w * im.h {
			body = w32(body, im.argb)
		}
	}
	out := append([]byte("Xcur"), w32(nil, 16, 0x10000, ntoc)...)
	out = append(out, toc...)
	return append(out, body...)
}

func decodeBytes(b []byte, o *Options) (*File, error) { return Decode(bytes.NewReader(b), o) }

func TestDecode(t *testing.T) {
	data := build(
		testImage{size: 24, w: 24, h: 24, xhot: 3, yhot: 4, argb: 0x80402010},
		testImage{size: 32, w: 32, h: 30, xhot: 5, yhot: 6, delay: 50, argb: 0xff0000ff},
		testImage{size: 32, w: 32, h: 30, xhot: 5, yhot: 6, delay: 70, argb: 0xff00ff00},
		testImage{size: 48, w: 48, h: 48, xhot: 48, yhot: 0, argb: 0},
	)
	f, err := decodeBytes(data, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(f.Images) != 4 {
		t.Fatalf("%d images", len(f.Images))
	}
	im := f.Images[0]
	if im.Size != 24 || im.Hotspot != image.Pt(3, 4) || im.Delay != 0 || im.RGBA.Bounds() != image.Rect(0, 0, 24, 24) {
		t.Errorf("image 0: %+v %v", im, im.RGBA.Bounds())
	}
	if got := im.RGBA.Pix[:4]; !bytes.Equal(got, []byte{0x40, 0x20, 0x10, 0x80}) {
		t.Errorf("pixel = %x, want R G B A 40 20 10 80", got)
	}
	if f.Images[2].Delay != 70*time.Millisecond || f.Images[2].RGBA.Bounds().Dy() != 30 {
		t.Errorf("frame 2: %+v", f.Images[2])
	}
	if got := f.Sizes(); len(got) != 3 || got[0] != 24 || got[1] != 32 || got[2] != 48 {
		t.Errorf("Sizes = %v", got)
	}
	for _, c := range []struct{ want, size, frames int }{
		{1, 24, 1}, {24, 24, 1}, {27, 24, 1}, {28, 24, 1}, {29, 32, 2}, {32, 32, 2}, {40, 32, 2}, {41, 48, 1}, {1000, 48, 1},
	} {
		got := f.Best(c.want)
		if len(got) != c.frames || got[0].Size != c.size {
			t.Errorf("Best(%d): %d images of size %d, want %d of %d", c.want, len(got), got[0].Size, c.frames, c.size)
		}
	}
	if got := f.Best(32); got[0].Delay != 50*time.Millisecond || got[1].Delay != 70*time.Millisecond {
		t.Errorf("frames out of order: %v %v", got[0].Delay, got[1].Delay)
	}
	if (&File{}).Best(24) != nil {
		t.Error("Best on an empty file is not nil")
	}
}

func TestDecodeClampsPremultiplied(t *testing.T) {
	f, err := decodeBytes(build(testImage{size: 1, w: 1, h: 1, argb: 0x10ff8008}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.Images[0].RGBA.Pix; !bytes.Equal(got, []byte{0x10, 0x10, 0x08, 0x10}) {
		t.Errorf("pixel = %x, want 10 10 08 10", got)
	}
}

func TestDecodeNoImages(t *testing.T) {
	f, err := decodeBytes(build(), nil)
	if err != nil || len(f.Images) != 0 {
		t.Fatalf("%v, %d images", err, len(f.Images))
	}
}

func TestDecodeErrors(t *testing.T) {
	good := build(testImage{size: 4, w: 4, h: 4, xhot: 1, yhot: 1, argb: 0xffffffff})
	mod := func(off int, v uint32) []byte {
		b := bytes.Clone(good)
		binary.LittleEndian.PutUint32(b[off:], v)
		return b
	}
	// good: header 16, TOC 2 entries (24 bytes) at 16, comment chunk at
	// 40 (34 bytes), image chunk at 74.
	img := 74
	cases := []struct {
		name string
		data []byte
		opts *Options
		want error
	}{
		{"empty", nil, nil, ErrFormat},
		{"magic", append([]byte("Xcux"), good[4:]...), nil, ErrFormat},
		{"short header", good[:12], nil, ErrFormat},
		{"header size small", mod(4, 8), nil, ErrFormat},
		{"header size huge", mod(4, 1<<31), nil, ErrFormat},
		{"toc past end", mod(12, 1<<30), nil, ErrFormat},
		{"position past end", mod(16+12+8, uint32(len(good))), nil, ErrFormat},
		{"position wraps", mod(16+12+8, 0xffffffff), nil, ErrFormat},
		{"chunk type", mod(img+4, 0xfffe0001), nil, ErrFormat},
		{"chunk subtype", mod(img+8, 5), nil, ErrFormat},
		{"chunk header small", mod(img, 20), nil, ErrFormat},
		{"zero width", mod(img+16, 0), nil, ErrFormat},
		{"zero height", mod(img+20, 0), nil, ErrFormat},
		{"hotspot x", mod(img+24, 5), nil, ErrFormat},
		{"hotspot y", mod(img+28, 0xffffffff), nil, ErrFormat},
		{"pixels past end", good[:len(good)-1], nil, ErrFormat},
		{"wide", mod(img+16, 1<<20), nil, ErrTooLarge},
		{"huge side", mod(img+20, 0xffffffff), nil, ErrTooLarge},
		{"side limit", good, &Options{MaxSide: 3}, ErrTooLarge},
		{"pixel limit", good, &Options{MaxImages: -1, MaxPixels: 15}, ErrTooLarge},
		{"count limit", build(testImage{size: 1, w: 1, h: 1}, testImage{size: 1, w: 1, h: 1}), &Options{MaxImages: 1}, ErrTooLarge},
		{"file size", good, &Options{MaxFileSize: len(good) - 1}, ErrTooLarge},
	}
	for _, c := range cases {
		_, err := decodeBytes(c.data, c.opts)
		if !errors.Is(err, c.want) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.want)
		}
		if err != nil && !strings.HasPrefix(err.Error(), "xcursor: ") {
			t.Errorf("%s: error %q lacks the package prefix", c.name, err)
		}
	}
	if _, err := decodeBytes(good, &Options{MaxFileSize: len(good), MaxSide: 4, MaxPixels: 16, MaxImages: 1}); err != nil {
		t.Errorf("at the limits: %v", err)
	}
	if _, err := decodeBytes(good, &Options{MaxFileSize: -1, MaxSide: -1, MaxPixels: -1, MaxImages: -1}); err != nil {
		t.Errorf("no limits: %v", err)
	}
}

// TestDecodeSharedChunk checks that many TOC entries pointing at one
// large image are charged for every copy, so a small file cannot make
// Decode allocate far more than its size.
func TestDecodeSharedChunk(t *testing.T) {
	one := build(testImage{size: 256, w: 256, h: 256})
	// Rebuild with 1000 entries all pointing at the image chunk.
	const n = 1000
	pos := binary.LittleEndian.Uint32(one[16+12+8:])
	chunk := one[pos:]
	var b []byte
	b = append(b, "Xcur"...)
	b = binary.LittleEndian.AppendUint32(b, 16)
	b = binary.LittleEndian.AppendUint32(b, 0x10000)
	b = binary.LittleEndian.AppendUint32(b, n)
	at := uint32(16 + n*12)
	for range n {
		b = binary.LittleEndian.AppendUint32(b, imageType)
		b = binary.LittleEndian.AppendUint32(b, 256)
		b = binary.LittleEndian.AppendUint32(b, at)
	}
	b = append(b, chunk...)
	if _, err := decodeBytes(b, nil); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrTooLarge", err)
	}
	if f, err := decodeBytes(b, &Options{MaxPixels: n * 256 * 256}); err != nil || len(f.Images) != n {
		t.Fatalf("with a raised limit: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add(build(testImage{size: 4, w: 4, h: 4, xhot: 1, yhot: 2, argb: 0x80808080}))
	f.Add(build(
		testImage{size: 8, w: 8, h: 8, delay: 10, argb: 0xff000000},
		testImage{size: 8, w: 8, h: 8, delay: 20, argb: 0xffffffff},
		testImage{size: 16, w: 16, h: 16, xhot: 16, yhot: 16},
	))
	f.Add(build())
	f.Add([]byte("Xcur"))
	opts := &Options{MaxSide: 64, MaxImages: 64, MaxPixels: 1 << 16, MaxFileSize: 1 << 20}
	f.Fuzz(func(t *testing.T, data []byte) {
		file, err := decodeBytes(data, opts)
		if err != nil {
			if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) {
				t.Fatalf("unexpected error %v", err)
			}
			return
		}
		if len(file.Images) > opts.MaxImages {
			t.Fatalf("%d images", len(file.Images))
		}
		px := 0
		for _, im := range file.Images {
			b := im.RGBA.Bounds()
			if b.Min != (image.Point{}) || b.Dx() < 1 || b.Dy() < 1 || b.Dx() > opts.MaxSide || b.Dy() > opts.MaxSide {
				t.Fatalf("bounds %v", b)
			}
			if im.Hotspot.X < 0 || im.Hotspot.Y < 0 || im.Hotspot.X > b.Dx() || im.Hotspot.Y > b.Dy() {
				t.Fatalf("hotspot %v outside %v", im.Hotspot, b)
			}
			for p := 0; p < len(im.RGBA.Pix); p += 4 {
				a := im.RGBA.Pix[p+3]
				if im.RGBA.Pix[p] > a || im.RGBA.Pix[p+1] > a || im.RGBA.Pix[p+2] > a {
					t.Fatal("pixel not premultiplied")
				}
			}
			px += b.Dx() * b.Dy()
		}
		if px > opts.MaxPixels {
			t.Fatalf("%d pixels", px)
		}
		if len(file.Images) > 0 && len(file.Best(24)) == 0 {
			t.Fatal("Best found nothing")
		}
	})
}

// TestDecodeHugeImageNoLimits is issue #179 W5: with MaxSide and
// MaxPixels negative, a file of a few bytes claiming a 2^31 x 2^31 image
// made the pixel byte count (n*4) wrap to 0, passed the bounds check
// and panicked in image.NewRGBA.
func TestDecodeHugeImageNoLimits(t *testing.T) {
	w32 := func(b []byte, v ...uint32) []byte {
		for _, x := range v {
			b = binary.LittleEndian.AppendUint32(b, x)
		}
		return b
	}
	data := w32([]byte("Xcur"), 16, 0x10000, 1)
	data = w32(data, imageType, 1, 28)
	data = w32(data, 36, imageType, 1, 1, 1<<31, 1<<31, 0, 0, 0)
	_, err := decodeBytes(data, &Options{MaxSide: -1, MaxPixels: -1})
	// On 32-bit systems "no limit" is MaxInt32 a side, so the file is
	// refused as too large before the pixel check.
	if !errors.Is(err, ErrFormat) && !errors.Is(err, ErrTooLarge) {
		t.Fatalf("err = %v, want ErrFormat", err)
	}
}
