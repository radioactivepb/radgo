package window

import (
	"math"
	"testing"
)

func TestTextScale(t *testing.T) {
	for _, c := range []struct {
		v    any
		want float64
	}{
		{1.0, 1}, {1.25, 1.25}, {0.5, 0.5}, {3.0, 3},
		{0.49, 0}, {3.5, 0}, {0.0, 0}, {-1.0, 0}, {math.NaN(), 0}, {math.Inf(1), 0},
		{int32(1), 0}, {"1.5", 0}, {nil, 0},
	} {
		if got := textScale(c.v); got != c.want {
			t.Errorf("textScale(%v) = %v, want %v", c.v, got, c.want)
		}
	}
	for _, c := range []struct {
		v    uint32
		want float64
	}{
		{100, 1}, {125, 1.25}, {225, 2.25}, {99, 0}, {226, 0}, {0, 0},
	} {
		if got := textScalePercent(c.v); got != c.want {
			t.Errorf("textScalePercent(%d) = %v, want %v", c.v, got, c.want)
		}
	}
}
