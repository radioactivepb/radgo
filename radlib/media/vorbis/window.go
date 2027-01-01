package vorbis

import "math"

// slope is the rising half of the window of a block of n values
// (section 4.3.1). The falling half is the same backwards.
func slope(n int) []float32 {
	w := make([]float32, n/2)
	for i := range w {
		s := math.Sin((float64(i) + .5) / float64(n) * math.Pi)
		w[i] = float32(math.Sin(math.Pi / 2 * s * s))
	}
	return w
}
