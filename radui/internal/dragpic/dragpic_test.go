package dragpic

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"os"
	"slices"
	"testing"

	"git.radon.win/radon/radgo/radlib/image/meta"
)

func testJPEG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			c := color.RGBA{B: 255, A: 255}
			if x < w/2 {
				c = color.RGBA{R: 255, A: 255}
			}
			img.Set(x, y, c)
		}
	}
	var b bytes.Buffer
	if err := jpeg.Encode(&b, img, nil); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestDecode(t *testing.T) {
	var g bytes.Buffer
	if err := gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 5, 4), color.Palette{color.Black, color.White}), nil); err != nil {
		t.Fatal(err)
	}
	still, err := os.ReadFile("../../../radlib/image/webp/testdata/alpha_filter_1.webp")
	if err != nil {
		t.Fatal(err)
	}
	anim, err := os.ReadFile("../../../radlib/image/webp/testdata/anim_ll.webp")
	if err != nil {
		t.Fatal(err)
	}
	cmyk, err := os.ReadFile("../../../radlib/image/jpegmeta/testdata/cmyk.jpg")
	if err != nil {
		t.Fatal(err)
	}
	for name, b := range map[string][]byte{"jpeg": testJPEG(t, 32, 16), "cmyk jpeg": cmyk, "gif": g.Bytes(), "webp": still, "animated webp": anim} {
		c, _, err := image.DecodeConfig(bytes.NewReader(b))
		if err != nil {
			t.Fatal(name, err)
		}
		img, ok := Decode(b)
		if !ok {
			t.Errorf("%s: not decoded", name)
			continue
		}
		if s := img.Bounds().Size(); s.X != c.Width || s.Y != c.Height {
			t.Errorf("%s: %v, want %dx%d", name, s, c.Width, c.Height)
		}
		// The small JPEG is nearly all tables, so a quarter of it may
		// still end in its picture, which a JPEG shows as far as it goes.
		if _, ok := Decode(b[:len(b)/4]); ok && name != "jpeg" {
			t.Errorf("%s: a quarter of the file decoded", name)
		}
	}
	for _, b := range []string{"", "\xff\xd8", "GIF89a", "RIFF\x04\x00\x00\x00WEBP", "RIFF\x04\x00\x00\x00WAVE", "\x89PNG\r\n\x1a\n", "<svg/>"} {
		if _, ok := Decode([]byte(b)); ok {
			t.Errorf("%q decoded", b)
		}
	}
}

// TestDecodeUpright turns a photo as its EXIF orientation says: 6 is a
// quarter turn clockwise, so the red left half comes out on top.
func TestDecodeUpright(t *testing.T) {
	var b bytes.Buffer
	if err := meta.Rewrite(&b, bytes.NewReader(testJPEG(t, 32, 16)), meta.Edit{EXIF: meta.OrientationEXIF(6)}); err != nil {
		t.Fatal(err)
	}
	img, ok := Decode(b.Bytes())
	if !ok {
		t.Fatal("not decoded")
	}
	if s := img.Bounds().Size(); s != (image.Point{X: 16, Y: 32}) {
		t.Fatalf("size %v, want 16x32", s)
	}
	at := img.Bounds().Min
	if r, _, bl, _ := img.At(at.X+8, at.Y+4).RGBA(); r < 0xc000 || bl > 0x4000 {
		t.Errorf("the top is not red: %v", img.At(at.X+8, at.Y+4))
	}
}

// TestDecodeTooLarge refuses, before decoding, small files that say they
// hold a picture over the limit.
func TestDecodeTooLarge(t *testing.T) {
	j := slices.Clone(testJPEG(t, 8, 8))
	i := bytes.Index(j, []byte{0xff, 0xc0})
	if i < 0 {
		t.Fatal("no frame header")
	}
	binary.BigEndian.PutUint16(j[i+5:], 60000)
	binary.BigEndian.PutUint16(j[i+7:], 60000)
	var g bytes.Buffer
	if err := gif.Encode(&g, image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.Black}), nil); err != nil {
		t.Fatal(err)
	}
	gb := g.Bytes()
	binary.LittleEndian.PutUint16(gb[6:], 65535)
	binary.LittleEndian.PutUint16(gb[8:], 65535)
	// A lossless WebP: a 1-byte signature, then 14 bits each of the width
	// and the height less one.
	w := []byte("RIFF\x12\x00\x00\x00WEBPVP8L\x05\x00\x00\x00\x2f\xff\xff\xff\x0f\x00")
	for name, b := range map[string][]byte{"jpeg": j, "gif": gb, "webp": w} {
		if _, ok := Decode(b); ok {
			t.Errorf("%s over the limit decoded", name)
		}
	}
}

// progressive makes a black progressive JPEG with a DC scan and n more
// scans, each a run over the whole picture in a few bytes.
func progressive(w, h, n int) []byte {
	b := []byte{0xff, 0xd8}
	seg := func(marker byte, p ...byte) {
		b = append(b, 0xff, marker)
		b = binary.BigEndian.AppendUint16(b, uint16(len(p)+2))
		b = append(b, p...)
	}
	q := bytes.Repeat([]byte{1}, 65)
	q[0] = 0
	seg(0xdb, q...)
	seg(0xc2, 8, byte(h>>8), byte(h), byte(w>>8), byte(w), 1, 1, 0x11, 0)
	table := func(class, sym byte) {
		p := make([]byte, 18)
		p[0], p[1], p[17] = class, 1, sym // one code, of one bit
		seg(0xc4, p...)
	}
	table(0x00, 0)
	table(0x10, 0xe0) // the end of 2^14 blocks, and 14 more bits
	blocks := ((w + 7) / 8) * ((h + 7) / 8)
	seg(0xda, 1, 1, 0, 0, 0, 0)
	b = append(b, make([]byte, blocks/4+1)...)
	for range n {
		seg(0xda, 1, 1, 0, 1, 63, 0)
		b = append(b, make([]byte, (blocks/16384+2)*2)...)
	}
	return append(b, 0xff, 0xd9)
}

// TestDecodeScans refuses a JPEG that draws its picture over and over,
// which takes minutes in a file of a few hundred kilobytes.
func TestDecodeScans(t *testing.T) {
	if _, ok := Decode(progressive(64, 64, 10)); !ok {
		t.Error("a JPEG of 11 scans was refused")
	}
	if _, ok := Decode(progressive(64, 64, 1000)); ok {
		t.Error("a JPEG of 1001 scans was decoded")
	}
}
