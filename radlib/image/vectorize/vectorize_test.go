package vectorize

import (
	"errors"
	"image"
	"math"
	"testing"
)

func blank(w, h int) *image.Gray {
	g := image.NewGray(image.Rect(0, 0, w, h))
	for i := range g.Pix {
		g.Pix[i] = 255
	}
	return g
}

func TestTraceLine(t *testing.T) {
	g := blank(200, 100)
	for y := 49; y < 52; y++ {
		for x := 20; x < 180; x++ {
			g.Pix[y*g.Stride+x] = 0
		}
	}
	res, err := Trace(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range res.Shapes {
		if s.Kind == Line && s.Length() > 140 && math.Abs(s.P0.Y-s.P1.Y) < 1 {
			found = true
		}
	}
	if !found {
		t.Errorf("no long horizontal line in %+v", res.Shapes)
	}
}

func TestTraceCircle(t *testing.T) {
	g := blank(200, 200)
	for y := 0; y < 200; y++ {
		for x := 0; x < 200; x++ {
			if d := math.Hypot(float64(x)+0.5-100, float64(y)+0.5-100); d > 38.5 && d < 41.5 {
				g.Pix[y*g.Stride+x] = 0
			}
		}
	}
	res, err := Trace(g, nil)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, s := range res.Shapes {
		if s.Kind == Circle && math.Abs(s.Radius-40) < 2 && math.Hypot(s.Center.X-100, s.Center.Y-100) < 2 {
			found = true
		}
	}
	if !found {
		t.Errorf("no circle r=40 at (100,100) in %+v", res.Shapes)
	}
}

func TestTraceTooLarge(t *testing.T) {
	_, err := Trace(blank(50, 50), &Options{MaxPixels: 100})
	if !errors.Is(err, ErrTooLarge) {
		t.Errorf("err = %v, want ErrTooLarge", err)
	}
}
