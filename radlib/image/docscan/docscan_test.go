package docscan

import (
	"errors"
	"image"
	"image/color"
	"testing"
)

// photo draws a light sheet with one dark horizontal line on a dark
// background.
func photo() *image.Gray {
	g := image.NewGray(image.Rect(0, 0, 600, 500))
	for i := range g.Pix {
		g.Pix[i] = 60
	}
	for y := 80; y < 420; y++ {
		for x := 100; x < 500; x++ {
			g.SetGray(x, y, color.Gray{230})
		}
	}
	for y := 248; y < 252; y++ {
		for x := 150; x < 450; x++ {
			g.SetGray(x, y, color.Gray{20})
		}
	}
	return g
}

func TestProcessSmoke(t *testing.T) {
	res, err := Process(photo(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Ink == nil || res.Gray == nil || res.Ink.Rect.Empty() {
		t.Fatalf("empty result: %+v", res)
	}
	var ink, paper int
	for _, v := range res.Ink.Pix {
		switch v {
		case 0:
			ink++
		case 255:
			paper++
		}
	}
	if ink == 0 || paper == 0 || ink > paper {
		t.Errorf("ink %d, paper %d pixels: want some ink on mostly paper", ink, paper)
	}
}

func TestProcessTooLarge(t *testing.T) {
	_, err := Process(photo(), &Options{MaxPixels: 100})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
}
