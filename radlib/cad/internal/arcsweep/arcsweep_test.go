package arcsweep

import (
	"math"
	"testing"
)

func TestSweep(t *testing.T) {
	for _, c := range []struct{ start, end, want float64 }{
		{0, 359.999, 359.999},
		{0, 360, 360},
		{360, 0, 360},
		{0, -360, 360},
		{0, 720.5, 360},
		{152.2, 512.2, 360},
		{0, -1e-15, 360},         // wrap rounds to a full turn
		{-10, -10 - 1e-14, 360},  // reduced on their own, these round to equal
		{0, -0.001, 360 - 0.001}, // negative direction wraps through 0
		{0, -359.999, 360 - 359.999},
		{0, 1e-9, 1e-9},
		{-1e-15, 0, 1e-15},
		{10, 10, 0},
		{350, 10, -340 + 360},
	} {
		got := Sweep(c.start, c.end)
		if exact := c.want == 0 || c.want == 360; got != c.want && (exact || math.Abs(got-c.want) > 1e-12) {
			t.Errorf("Sweep(%v, %v) = %v, want %v", c.start, c.end, got, c.want)
		}
	}
	if got := Sweep(math.NaN(), 0); !math.IsNaN(got) {
		t.Errorf("Sweep(NaN, 0) = %v", got)
	}
}

func TestReduce(t *testing.T) {
	for _, c := range []struct{ a, turn, want float64 }{
		{-1e-15, 360, 0}, {360, 360, 0}, {-90, 360, 270}, {725, 360, 5},
		{-1e-17, 2 * math.Pi, 0}, {2 * math.Pi, 2 * math.Pi, 0},
	} {
		if got := Reduce(c.a, c.turn); got != c.want {
			t.Errorf("Reduce(%v, %v) = %v, want %v", c.a, c.turn, got, c.want)
		}
	}
}

func TestClassify(t *testing.T) {
	for _, c := range []struct {
		sweep, a, b, turn float64
		want              Kind
	}{
		{360, 10, 10, 360, Circle},
		{0, 10, 10, 360, Empty},
		{math.NaN(), 0, 0, 360, Empty},
		{20, 350, 10, 360, Arc},
		{360 - 1e-14, 350, 350, 360, Circle}, // near-full turn, stored angles equal
		{1e-15, 0, 0, 360, Empty},            // sliver, stored angles equal
		{1e-15, 1e-13, 0, 360, Empty},        // sliver stored as a near-full turn
		{360 - 1e-15, 0, 1e-13, 360, Circle}, // near-full turn stored as a sliver
		{359.999, 0, 359.999, 360, Arc},
		{180, 0, math.Pi, 2 * math.Pi, Arc},
		{360 - 1e-13, 1, 1, 2 * math.Pi, Circle}, // radians
	} {
		if got := Classify(c.sweep, c.a, c.b, c.turn); got != c.want {
			t.Errorf("Classify(%v, %v, %v, %v) = %v, want %v", c.sweep, c.a, c.b, c.turn, got, c.want)
		}
	}
}
