package gifanim

import (
	"bytes"
	"image"
	"image/color"
	"image/gif"
	"testing"
)

// Decoder.Decode is Decode with the Decoder's limits.
func TestDecoderDecode(t *testing.T) {
	p := image.NewPaletted(image.Rect(0, 0, 16, 8), color.Palette{color.Black, color.White})
	p.SetColorIndex(3, 2, 1)
	var buf bytes.Buffer
	if err := gif.Encode(&buf, p, nil); err != nil {
		t.Fatal(err)
	}
	img, info, err := (&Decoder{}).Decode(buf.Bytes())
	if err != nil || img.Bounds().Dx() != 16 || info == nil {
		t.Fatalf("zero Decoder: %v, %v", info, err)
	}
	if img.NRGBAAt(3, 2) != (color.NRGBA{255, 255, 255, 255}) {
		t.Errorf("pixel (3,2) = %v", img.NRGBAAt(3, 2))
	}
	if _, _, err := (&Decoder{MaxPixels: 16*8 - 1}).Decode(buf.Bytes()); err != ErrTooLarge {
		t.Errorf("MaxPixels one below the canvas: %v, want ErrTooLarge", err)
	}
}
