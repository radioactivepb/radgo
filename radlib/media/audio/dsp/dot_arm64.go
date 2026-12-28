package dsp

// dot returns the sum of a[i]*b[i]. The slices have the same length, a
// multiple of 4. Most of the time of a Resampler goes into it, so it is
// written for the vector unit that every arm64 processor has.
func dot(a, b []float32) float32 { return dotNEON(a, b[:len(a)]) }

//go:noescape
func dotNEON(a, b []float32) float32
