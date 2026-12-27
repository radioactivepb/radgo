package vectorize

import (
	"errors"
	"image"
	"math"
	"testing"
)

func TestStrokeWidth(t *testing.T) {
	for _, width := range []int{1, 3, 7} {
		g := blank(200, 120)
		for y := 30; y < 30+width; y++ {
			for x := 20; x < 180; x++ {
				g.Pix[y*g.Stride+x] = 0
			}
		}
		res, err := Trace(g, nil)
		if err != nil {
			t.Fatal(err)
		}
		got := StrokeWidth(g)
		if got != res.StrokeWidth || got < float64(width)-0.5 || got > float64(width)+0.5 {
			t.Errorf("width %d: StrokeWidth %v, Trace %v", width, got, res.StrokeWidth)
		}
		// A part of an image is measured by itself.
		part := g.SubImage(image.Rect(20, 0, 180, 60)).(*image.Gray)
		if sub := StrokeWidth(part); sub < float64(width)-0.5 || sub > float64(width)+0.5 {
			t.Errorf("width %d: StrokeWidth of a part %v", width, sub)
		}
		// Where Trace gives up, the width is still to be had.
		if _, err := Trace(g, &Options{MaxPixels: 100}); !errors.Is(err, ErrTooLarge) {
			t.Fatal(err)
		}
	}
}

func TestStrokeWidthNothingToMeasure(t *testing.T) {
	white := blank(10, 10)
	if got := StrokeWidth(white); got != 1 {
		t.Errorf("no ink: %v", got)
	}
	for name, g := range map[string]*image.Gray{
		"nil":           nil,
		"empty":         {},
		"short Pix":     {Pix: make([]uint8, 5), Stride: 10, Rect: image.Rect(0, 0, 10, 10)},
		"short Stride":  {Pix: make([]uint8, 100), Stride: 2, Rect: image.Rect(0, 0, 10, 10)},
		"wrapping size": {Pix: make([]uint8, 100), Stride: 10, Rect: image.Rectangle{Min: image.Pt(math.MinInt/2-10, 0), Max: image.Pt(math.MaxInt/2+10, 10)}},
	} {
		if got := StrokeWidth(g); got != 0 {
			t.Errorf("%s: %v", name, got)
		}
	}
}
