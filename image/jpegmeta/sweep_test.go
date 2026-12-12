package jpegmeta

import (
	"bytes"
	"errors"
	"io"
	"testing"
)

// A stream cut before the first scan matches both ErrFormat and
// io.ErrUnexpectedEOF.
func TestTruncatedIsErrFormat(t *testing.T) {
	base := read(t, "base.jpg")
	sos := bytes.Index(base, []byte{0xFF, 0xDA})
	truncated := 0
	for n := 2; n < sos+4; n++ {
		_, err := Parse(bytes.NewReader(base[:n]))
		if !errors.Is(err, ErrFormat) {
			t.Errorf("cut %d: %v does not match ErrFormat", n, err)
		}
		if errors.Is(err, io.ErrUnexpectedEOF) {
			truncated++
		}
	}
	if truncated == 0 {
		t.Error("no cut matched io.ErrUnexpectedEOF")
	}
}

func TestDecoder(t *testing.T) {
	base := read(t, "base.jpg")
	info, err := Parse(bytes.NewReader(base))
	if err != nil {
		t.Fatal(err)
	}
	px := info.Width * info.Height
	for _, c := range []struct {
		max int
		ok  bool
	}{{0, true}, {-1, true}, {px, true}, {px - 1, false}, {1, false}} {
		img, got, err := (&Decoder{MaxPixels: c.max}).Decode(bytes.NewReader(base))
		if c.ok != (err == nil) || (err != nil && !errors.Is(err, ErrTooLarge)) || got == nil || (c.ok && img == nil) {
			t.Errorf("MaxPixels %d: %v, %v, %v", c.max, img != nil, got, err)
		}
	}
	// The zero Decoder applies DefaultMaxPixels.
	sof := []byte{0xFF, 0xD8, 0xFF, 0xC0, 0, 17, 8, 0xFF, 0xFF, 0xFF, 0xFF, 3, 1, 0x22, 0, 2, 0x11, 0, 3, 0x11, 0,
		0xFF, 0xDA, 0, 12, 3, 1, 0, 2, 0, 3, 0, 0, 63, 0}
	if _, _, err := new(Decoder).Decode(bytes.NewReader(sof)); err != ErrTooLarge {
		t.Errorf("zero Decoder on a 65535x65535 header: %v", err)
	}
}
