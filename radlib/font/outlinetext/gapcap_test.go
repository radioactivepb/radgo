package outlinetext

import (
	"errors"
	"math"
	"strings"
	"testing"

	"git.radon.win/radon/radgo/radlib/cad/drawing"
)

// TestGapSpaces checks that the spaces one gap adds are capped at
// maxGapSpaces whatever its width (issue #60).
func TestGapSpaces(t *testing.T) {
	for _, c := range []struct {
		sp   float64
		want int
	}{
		{0.6, 1}, {1.4, 1}, {1.6, 2}, {5, 5}, {maxGapSpaces, maxGapSpaces},
		{maxGapSpaces + 1, maxGapSpaces}, {1e9, maxGapSpaces}, {1e300, maxGapSpaces},
		{math.Inf(1), maxGapSpaces}, {math.NaN(), 1},
	} {
		if got := gapSpaces(c.sp); got != c.want {
			t.Errorf("gapSpaces(%v) = %d, want %d", c.sp, got, c.want)
		}
	}
}

// TestHugeMaxGapEm only checks that a huge or infinite MaxGapEm leaves a
// line readable with bounded spaces (issue #60). It never reaches the
// 32-space cap, because line grouping splits first; TestGapSpaces tests
// the cap.
func TestHugeMaxGapEm(t *testing.T) {
	for _, gapEm := range []float64{1e300, math.Inf(1)} {
		rz, err := New(&Options{NoSystemFonts: true, MaxCapH: 40, MinCapH: 1, TouchEps: 0.03, MaxGapEm: gapEm})
		if err != nil {
			t.Fatal(err)
		}
		runs, err := rz.Recognize(outline(t, "TB6-L1 F1-2", 5, 0, drawing.Point{X: 100, Y: 50}))
		if err != nil {
			t.Fatal(err)
		}
		if len(runs) != 1 || runs[0].Text() != "TB6-L1 F1-2" {
			t.Errorf("MaxGapEm %v: %d runs", gapEm, len(runs))
		}
	}
}

// TestOptionsNaN checks that New refuses a NaN option (issue #60).
func TestOptionsNaN(t *testing.T) {
	nan := math.NaN()
	for name, o := range map[string]Options{
		"MinScore":        {MinScore: nan},
		"MaxCapH":         {MaxCapH: nan},
		"MinCapH":         {MinCapH: nan},
		"TouchEps":        {TouchEps: nan},
		"MaxGapEm":        {MaxGapEm: nan},
		"SpaceRatio":      {SpaceRatio: nan},
		"ShapeTol":        {ShapeTol: nan},
		"MaxPairSolidity": {MaxPairSolidity: nan},
	} {
		o.NoSystemFonts = true
		if _, err := New(&o); !errors.Is(err, ErrBadOption) || !strings.Contains(err.Error(), name) {
			t.Errorf("%s NaN: err %v, want ErrBadOption naming it", name, err)
		}
	}
	if _, err := New(&Options{NoSystemFonts: true, MaxGapEm: math.Inf(1), MaxCapH: math.Inf(1)}); err != nil {
		t.Errorf("infinite limits: %v", err)
	}
}
