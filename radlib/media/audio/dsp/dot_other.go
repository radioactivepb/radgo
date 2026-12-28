//go:build !amd64 && !arm64

package dsp

// dot returns the sum of a[i]*b[i]. The slices have the same length, a
// multiple of 4.
func dot(a, b []float32) float32 { return dotGo(a, b) }
