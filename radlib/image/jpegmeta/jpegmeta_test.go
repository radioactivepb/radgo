package jpegmeta

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"image"
	"os"
	"testing"
)

func read(t *testing.T, name string) []byte {
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// Fixtures were written by Pillow 13.0.0.
func TestFixtures(t *testing.T) {
	img, info, err := Decode(bytes.NewReader(read(t, "prog.jpg")))
	if err != nil {
		t.Fatal(err)
	}
	if img.Bounds() != image.Rect(0, 0, 16, 8) || info.Width != 16 || info.Height != 8 {
		t.Errorf("size %v %dx%d", img.Bounds(), info.Width, info.Height)
	}
	if !info.Progressive || info.Arithmetic || info.SOF != 2 || info.Components != 3 || info.Precision != 8 {
		t.Errorf("frame %+v", info)
	}
	sum := sha256.Sum256(info.ICC)
	if hex.EncodeToString(sum[:]) != "00476c4ab52c4110a438dbb9e58a3bf9cae1af61758ff82d4351748be4eff27a" {
		t.Errorf("ICC (%d bytes) differs", len(info.ICC))
	}
	if info.Orientation != 6 || info.EXIF == nil {
		t.Errorf("orientation %d", info.Orientation)
	}
	if !bytes.HasPrefix(info.XMP, []byte("<x:xmpmeta")) {
		t.Errorf("XMP %q", info.XMP)
	}

	info, err = Parse(bytes.NewReader(read(t, "base.jpg")))
	if err != nil {
		t.Fatal(err)
	}
	if info.Progressive || !info.JFIF || info.DensityUnit != 1 || info.XDensity != 300 || info.YDensity != 300 || info.ICC != nil || info.Orientation != 1 {
		t.Errorf("base %+v", info)
	}

	_, info, err = Decode(bytes.NewReader(read(t, "cmyk.jpg")))
	if err != nil {
		t.Fatal(err)
	}
	if !info.Adobe || info.AdobeTransform != 0 || info.Components != 4 {
		t.Errorf("cmyk %+v", info)
	}
}

func app2(seq, cnt int, data []byte) []byte {
	n := 2 + 14 + len(data)
	s := []byte{0xFF, 0xE2, byte(n >> 8), byte(n)}
	s = append(s, "ICC_PROFILE\x00"...)
	s = append(s, byte(seq), byte(cnt))
	return append(s, data...)
}

func TestICCChunks(t *testing.T) {
	base := read(t, "base.jpg")
	prof := make([]byte, 150000)
	for i := range prof {
		prof[i] = byte(i * 7 >> 3)
	}
	chunks := [][]byte{prof[:65000], prof[65000:130000], prof[130000:]}
	splice := func(segs ...[]byte) []byte {
		out := append([]byte{}, base[:2]...)
		for _, s := range segs {
			out = append(out, s...)
		}
		return append(out, base[2:]...)
	}
	// chunks in order
	info, err := Parse(bytes.NewReader(splice(app2(1, 3, chunks[0]), app2(2, 3, chunks[1]), app2(3, 3, chunks[2]))))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.ICC, prof) {
		t.Errorf("in-order ICC has %d bytes", len(info.ICC))
	}
	// out of order chunks are reassembled by sequence number
	info, err = Parse(bytes.NewReader(splice(app2(2, 3, chunks[1]), app2(1, 3, chunks[0]), app2(3, 3, chunks[2]))))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(info.ICC, prof) {
		t.Errorf("reassembled ICC has %d bytes", len(info.ICC))
	}
	bad := [][][]byte{
		{app2(1, 3, chunks[0]), app2(3, 3, chunks[2])},                        // missing chunk
		{app2(1, 3, chunks[0]), app2(1, 3, chunks[0]), app2(2, 3, chunks[1])}, // duplicate
		{app2(1, 2, chunks[0]), app2(2, 3, chunks[1])},                        // count changes
		{app2(0, 1, chunks[0])},                                               // sequence 0
	}
	for i, segs := range bad {
		info, err := Parse(bytes.NewReader(splice(segs...)))
		if err != nil {
			t.Fatal(err)
		}
		if info.ICC != nil {
			t.Errorf("case %d: inconsistent ICC accepted", i)
		}
	}
}

func TestErrors(t *testing.T) {
	base := read(t, "base.jpg")
	for _, in := range [][]byte{nil, {0xFF}, {0xFF, 0xD8}, {0xFF, 0xD8, 0xFF, 0xD9}, {0x89, 'P', 'N', 'G'}, {0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x01}} {
		if _, err := Parse(bytes.NewReader(in)); err == nil {
			t.Errorf("Parse(% x) accepted", in)
		}
	}
	// any cut before the first scan fails; after it, parsing succeeds
	sos := bytes.Index(base, []byte{0xFF, 0xDA})
	for n := 0; n < len(base); n++ {
		_, err := Parse(bytes.NewReader(base[:n]))
		if (err == nil) != (n >= sos+4) {
			t.Errorf("cut %d: err %v", n, err)
		}
	}
}

// The frame header alone decides how much image/jpeg allocates: this 40-byte
// file asks for 6 GB (and panics on 32-bit systems).
func TestDecodeTooLarge(t *testing.T) {
	sof := []byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 17, 8, 0xFF, 0xFF, 0xFF, 0xFF, 3, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0,
		0xFF, 0xDA, 0, 12, 3, 1, 0, 2, 0, 3, 0, 0, 63, 0}
	img, info, err := Decode(bytes.NewReader(sof))
	if err != ErrTooLarge || img != nil || info == nil || info.Width != 65535 || info.Height != 65535 {
		t.Errorf("Decode = %v, %+v, %v", img, info, err)
	}
	// The limit is a parameter, and exact.
	base := read(t, "base.jpg") // 16x8 or similar
	_, info, err = (&Decoder{MaxPixels: 1}).Decode(bytes.NewReader(base))
	if err != ErrTooLarge {
		t.Errorf("limit 1: %v", err)
	}
	if _, _, err = (&Decoder{MaxPixels: info.Width * info.Height}).Decode(bytes.NewReader(base)); err != nil {
		t.Errorf("at the exact size: %v", err)
	}
	if _, _, err = (&Decoder{MaxPixels: info.Width*info.Height - 1}).Decode(bytes.NewReader(base)); err != ErrTooLarge {
		t.Errorf("one below the size: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	for _, n := range []string{"prog.jpg", "base.jpg", "cmyk.jpg"} {
		b, _ := os.ReadFile("testdata/" + n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		img, info, err := (&Decoder{MaxPixels: 1 << 16}).Decode(bytes.NewReader(b))
		if err == nil && (img == nil || info == nil || info.Orientation < 1 || info.Orientation > 8) {
			t.Fatalf("Decode returned %v, %+v", img, info)
		}
	})
}

func FuzzParse(f *testing.F) {
	for _, n := range []string{"prog.jpg", "base.jpg", "cmyk.jpg"} {
		b, _ := os.ReadFile("testdata/" + n)
		f.Add(b)
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		Parse(bytes.NewReader(b))
	})
}
