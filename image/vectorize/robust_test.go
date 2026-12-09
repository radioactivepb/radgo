package vectorize

import (
	"errors"
	"image"
	"math"
	"strconv"
	"strings"
	"testing"
)

func TestTraceSubImage(t *testing.T) {
	// A horizontal line drawn in a parent image; trace a SubImage that
	// has a non-zero origin and Stride > width, and one at the origin.
	parent := blank(300, 200)
	for y := 99; y < 102; y++ {
		for x := 60; x < 220; x++ {
			parent.Pix[y*parent.Stride+x] = 0
		}
	}
	for _, r := range []image.Rectangle{image.Rect(40, 50, 240, 150), image.Rect(0, 0, 250, 160)} {
		sub := parent.SubImage(r).(*image.Gray)
		res, err := Trace(sub, nil)
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, s := range res.Shapes {
			if s.Kind == Line && s.Length() > 140 && math.Abs(s.P0.Y-100.5) < 1 && math.Abs(s.P1.Y-100.5) < 1 &&
				math.Min(s.P0.X, s.P1.X) > 55 && math.Max(s.P0.X, s.P1.X) < 225 {
				found = true
			}
		}
		if !found {
			t.Errorf("%v: no line y=100.5, x 60..220 (parent coordinates) in %+v", r, res.Shapes)
		}
	}
}

func TestTraceHugeBounds(t *testing.T) {
	n := 1 << (strconv.IntSize / 2) // n*n wraps int64 to 0 on 64-bit
	for _, r := range []image.Rectangle{
		image.Rect(0, 0, n, n),
		image.Rect(-n, -n, n, n),
		image.Rect(0, 0, 1, math.MaxInt),
		image.Rect(0, 0, math.MaxInt, 1),
	} {
		// No pixels behind the bounds: the size check must come first.
		if _, err := Trace(&image.Gray{Rect: r, Stride: r.Dx()}, nil); !errors.Is(err, ErrTooLarge) {
			t.Errorf("%v: err = %v, want ErrTooLarge", r, err)
		}
	}
}

func TestTraceMalformedAndNil(t *testing.T) {
	g := &image.Gray{Rect: image.Rect(0, 0, 10, 10), Stride: 10, Pix: make([]uint8, 50)}
	if _, err := Trace(g, nil); err == nil || errors.Is(err, ErrTooLarge) {
		t.Errorf("short Pix: err = %v", err)
	}
	if _, err := Trace(nil, nil); err == nil || !strings.HasPrefix(err.Error(), "vectorize: ") {
		t.Errorf("Trace(nil) = %v, want a vectorize: error", err)
	}
	res, err := Trace(&image.Gray{}, nil)
	if err != nil || len(res.Shapes) != 0 {
		t.Errorf("empty image: %v, %v", res, err)
	}
}

func TestTraceNaNOptions(t *testing.T) {
	g := blank(100, 60)
	for y := 29; y < 32; y++ {
		for x := 10; x < 90; x++ {
			g.Pix[y*g.Stride+x] = 0
		}
	}
	nan := math.NaN()
	res, err := Trace(g, &Options{StrokeWidth: nan, Tolerance: math.Inf(1), SnapAngle: nan, MinLength: nan})
	if err != nil || len(res.Shapes) == 0 || math.IsNaN(res.StrokeWidth) {
		t.Errorf("NaN options: %+v, %v", res, err)
	}
}

func TestTraceHugeFiniteOptions(t *testing.T) {
	// A huge finite StrokeWidth once overflowed findDots' int32 limit and
	// panicked; lengths are now clamped to the image's larger side.
	g := blank(100, 60)
	for y := 20; y < 40; y++ {
		for x := 10; x < 90; x++ {
			g.Pix[y*g.Stride+x] = 0
		}
	}
	for _, v := range []float64{6e8, 1e300, math.MaxFloat64, 1e-300} {
		res, err := Trace(g, &Options{StrokeWidth: v, Tolerance: v, MinLength: v})
		if err != nil {
			t.Fatalf("%g: %v", v, err)
		}
		if res.StrokeWidth < 1 || res.StrokeWidth > 100 {
			t.Errorf("%g: StrokeWidth = %g, want clamped to [1, 100]", v, res.StrokeWidth)
		}
	}
}
