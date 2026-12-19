package bmp

import (
	"bytes"
	"encoding/binary"
	"errors"
	"io"
	"math"
	"testing"
)

// #560: Decode refuses pixel data that starts more than maxOffsetGap
// into the stream, having read only the headers.
func TestDecodeOffsetGap(t *testing.T) {
	data := file(dib{hs: 40, w: 4, h: 4, bpp: 24, pixels: make([]byte, 48)})
	binary.LittleEndian.PutUint32(data[10:], maxOffsetGap+1)
	r := &countReader{r: io.MultiReader(bytes.NewReader(data), zeros{})}
	if _, err := Decode(r); !errors.Is(err, ErrTooLarge) || r.n > 1<<10 {
		t.Errorf("Decode: %v after %d bytes", err, r.n)
	}
	// At the gap it is read.
	binary.LittleEndian.PutUint32(data[10:], maxOffsetGap)
	r = &countReader{r: io.MultiReader(bytes.NewReader(data), zeros{})}
	if _, err := Decode(r); err != nil {
		t.Errorf("Decode at the gap: %v", err)
	}
}

// #559: zero is the default, a negative MaxPixels is no limit, and a very
// large one does not wrap the bounds derived from it.
func TestMaxPixelsNoLimit(t *testing.T) {
	big := file(dib{hs: 40, w: 1 << 14, h: 1<<12 + 1, bpp: 1, palette: [][3]byte{{0, 0, 0}, {255, 255, 255}}})
	if _, _, err := new(Decoder).DecodeImage(big); !errors.Is(err, ErrTooLarge) {
		t.Errorf("zero MaxPixels: %v, want the default limit", err)
	}
	if _, err := (&Decoder{MaxPixels: -1}).parse(big, 0); err != nil {
		t.Errorf("negative MaxPixels: %v", err)
	}
	small := file(dib{hs: 40, w: 10, h: 10, bpp: 24, pixels: make([]byte, 320)})
	for _, mp := range []int{math.MaxInt / 4, math.MaxInt / 2, math.MaxInt, -1, math.MinInt} {
		if _, _, err := DecodeMax(bytes.NewReader(small), mp); err != nil {
			t.Errorf("DecodeMax %d: %v", mp, err)
		}
		d := Decoder{MaxPixels: mp}
		h := header{}
		h.Compression = CompressionPNG
		h.DataOffset = math.MaxInt64 - 8
		if end := h.dataEnd(d.maxPixels()); end < h.DataOffset {
			t.Errorf("MaxPixels %d: dataEnd %d wraps", mp, end)
		}
	}
}
