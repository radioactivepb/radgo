package sixel

import (
	"bytes"
	"math"
	"testing"
)

// #332: a huge MaxSide must not overflow maxSide*maxSide or the column
// arithmetic: a valid image still decodes, and nothing panics.
func TestHugeMaxSide(t *testing.T) {
	data := []byte("#1~~~~-~~~~") // 4x12
	for _, o := range []Options{
		{MaxSide: math.MaxInt, MaxPixels: -1},
		{MaxSide: math.MaxInt32, MaxPixels: -1},
		{MaxSide: math.MaxInt},
		{MaxSide: math.MaxInt, MaxPixels: math.MaxInt},
	} {
		img := DecodeOptions(data, &o)
		if img == nil || img.Bounds().Dx() != 4 || img.Bounds().Dy() != 12 {
			t.Errorf("%+v: got %v, want 4x12", o, img)
		}
	}
	for _, side := range []int{math.MaxInt, math.MaxInt32, 1 << 30} {
		if img := Decode(data, side); img == nil || img.Bounds().Dx() != 4 || img.Bounds().Dy() != 12 {
			t.Errorf("Decode(data, %d): got %v, want 4x12", side, img)
		}
	}
	// Repeats past the clamped side are dropped, not wrapped.
	if img := Decode([]byte("#1!1048576~!1048576~~"), math.MaxInt); img == nil || img.Bounds().Dx() != 1<<20 {
		t.Errorf("repeat to the clamped side: got %v", img)
	}
}

// #333: a repeat plus a graphics carriage return redraws the same band;
// the decode stops painting after its work budget.
func TestPaintBudget(t *testing.T) {
	var b bytes.Buffer
	b.WriteString("#1;2;100;0;0#1")
	for b.Len() < 64<<10 {
		b.WriteString("!9999~$")
	}
	data := b.Bytes()
	img, paint := decode(data, nil)
	if img == nil || img.Bounds().Dx() != 9999 || img.Bounds().Dy() != 6 {
		t.Fatalf("got %v, want 9999x6", img)
	}
	if limit := int64(paintPerPixel*9999*6 + paintPerByte*len(data)); paint > limit {
		t.Errorf("painted %d pixels, budget %d", paint, limit)
	}
	if paint >= int64(len(data))/7*9999*6/2 {
		t.Errorf("painted %d pixels: no budget applied", paint)
	}
	if c := img.RGBAAt(9998, 5); c.R != 255 || c.A != 255 {
		t.Errorf("last pixel %v, want red", c)
	}

	// A real image paints each pixel about once and is drawn whole:
	// a 1000x600 image in four colour layers, one run each per band.
	b.Reset()
	b.WriteString(`"1;1;1000;600#1;2;100;0;0#2;2;0;100;0#3;2;0;0;100#4;2;100;100;100`)
	for band := 0; band < 100; band++ {
		b.WriteString("#1!250~#2$!250?!250~#3$!500?!250~#4$!750?!250~-")
	}
	img, paint = decode(b.Bytes(), nil)
	if img == nil || img.Bounds().Dx() != 1000 || img.Bounds().Dy() != 600 {
		t.Fatalf("layers: got %v, want 1000x600", img)
	}
	if paint != 1000*600 {
		t.Errorf("layers: painted %d, want %d", paint, 1000*600)
	}
	if c := img.RGBAAt(999, 599); c.B != 255 || c.R != 255 || c.A != 255 {
		t.Errorf("layers: last pixel %v, want white", c)
	}
}
