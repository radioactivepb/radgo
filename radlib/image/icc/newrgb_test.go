package icc

import (
	"math"
	"testing"
)

// NewRGB with sRGB's primaries and white and a 2.2 gamma has sRGB's
// matrix, and converts white to white and mid grey by the power law.
func TestNewRGB(t *testing.T) {
	p, err := NewRGB([2]float64{0.3127, 0.3290}, [2]float64{0.64, 0.33}, [2]float64{0.30, 0.60}, [2]float64{0.15, 0.06}, [3]float64{2.2, 2.2, 2.2})
	if err != nil {
		t.Fatal(err)
	}
	if !p.IsMatrixShaper() {
		t.Fatal("not a matrix/TRC profile")
	}
	tr, err := NewTransform(p, SRGB(), Perceptual, 0)
	if err != nil {
		t.Fatal(err)
	}
	src := []float64{1, 1, 1, 0.5, 0.5, 0.5}
	dst := make([]float64, 6)
	tr.Float(dst, src)
	for i := 0; i < 3; i++ {
		if math.Abs(dst[i]-1) > 0.002 {
			t.Errorf("white channel %d = %v", i, dst[i])
		}
	}
	// 0.5^2.2 = 0.2176 linear, which sRGB encodes as about 0.5029.
	for i := 3; i < 6; i++ {
		if math.Abs(dst[i]-0.5029) > 0.003 {
			t.Errorf("grey channel %d = %v, want about 0.5029", i, dst[i])
		}
	}
}

func TestNewRGBInvalid(t *testing.T) {
	w := [2]float64{0.3127, 0.3290}
	r, g, b := [2]float64{0.64, 0.33}, [2]float64{0.30, 0.60}, [2]float64{0.15, 0.06}
	gm := [3]float64{2.2, 2.2, 2.2}
	for name, f := range map[string]func() error{
		"zero y":    func() error { _, err := NewRGB([2]float64{0.3, 0}, r, g, b, gm); return err },
		"NaN":       func() error { _, err := NewRGB(w, [2]float64{math.NaN(), 0.3}, g, b, gm); return err },
		"gamma 0":   func() error { _, err := NewRGB(w, r, g, b, [3]float64{2.2, 0, 2.2}); return err },
		"collinear": func() error { _, err := NewRGB(w, r, r, b, gm); return err },
	} {
		if f() == nil {
			t.Errorf("%s: no error", name)
		}
	}
}
