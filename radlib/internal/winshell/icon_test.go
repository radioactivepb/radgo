package winshell

import (
	"image"
	"image/color"
	"testing"
)

func TestIconPixels(t *testing.T) {
	if IconPixels(nil, 0) != nil {
		t.Fatal("size 0")
	}
	if p := IconPixels(nil, 2); len(p) != 16 {
		t.Fatal(len(p))
	}
	// 4x2 image, left half opaque red, right half half-transparent blue,
	// into a 2x2 icon: one row, centred vertically? 4x2 -> 2x1, at y 0.
	img := image.NewNRGBA(image.Rect(10, 10, 14, 12))
	for y := 10; y < 12; y++ {
		for x := 10; x < 14; x++ {
			c := color.NRGBA{255, 0, 0, 255}
			if x >= 12 {
				c = color.NRGBA{0, 0, 255, 128}
			}
			img.SetNRGBA(x, y, c)
		}
	}
	p := IconPixels(img, 2)
	want := []byte{0, 0, 255, 255, 255, 0, 0, 128, 0, 0, 0, 0, 0, 0, 0, 0}
	for i := range want {
		if d := int(p[i]) - int(want[i]); d < -1 || d > 1 {
			t.Fatalf("pixels %v, want %v", p, want)
		}
	}
	// Tall image is centred horizontally: 1x4 white into 4x4 -> column 1.
	tall := image.NewNRGBA(image.Rect(0, 0, 1, 4))
	for y := 0; y < 4; y++ {
		tall.SetNRGBA(0, y, color.NRGBA{255, 255, 255, 255})
	}
	p = IconPixels(tall, 4)
	for y := 0; y < 4; y++ {
		for x := 0; x < 4; x++ {
			a := p[(y*4+x)*4+3]
			if (x == 1) != (a == 255) {
				t.Fatalf("alpha at %d,%d = %d", x, y, a)
			}
		}
	}
	// A large image is sampled, not read in full, and stays correct for
	// a flat colour.
	flat := image.NewNRGBA(image.Rect(0, 0, 1000, 1000))
	for i := 0; i < len(flat.Pix); i += 4 {
		flat.Pix[i], flat.Pix[i+1], flat.Pix[i+2], flat.Pix[i+3] = 10, 20, 30, 255
	}
	p = IconPixels(flat, 16)
	if p[0] != 30 || p[1] != 20 || p[2] != 10 || p[3] != 255 {
		t.Fatal(p[:4])
	}
}
