package pktdec

import (
	"math"
	"testing"
)

func TestTooLoud(t *testing.T) {
	nan, inf := float32(math.NaN()), float32(math.Inf(1))
	for _, v := range []float32{0, 1, -1, 64, -64, 1e-40} {
		if TooLoud([]float32{0, v, 0}) {
			t.Errorf("%v is too loud", v)
		}
	}
	for _, v := range []float32{64.01, -64.01, 9e11, inf, -inf, nan, -nan} {
		if !TooLoud([]float32{0, v, 0}) {
			t.Errorf("%v is not too loud", v)
		}
	}
}

func TestLongLength(t *testing.T) {
	var r Reader
	r.Rate = 48000
	r.track.Timescale = 48000
	for _, hours := range []int64{5, 100} {
		r.track.Duration = hours * 3600 * 48000
		if n := r.Length(); n != r.track.Duration {
			t.Errorf("%d hours: %d frames", hours, n)
		}
	}
}
