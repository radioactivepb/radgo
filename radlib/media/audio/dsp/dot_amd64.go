package dsp

// Most of the time of a Resampler goes into dot, so it is written for the
// vector units. All amd64 processors have SSE2; those of about 2013 and
// later also have AVX and FMA, which are twice as wide.

// hasFMA says whether the processor and the system can use AVX and FMA.
var hasFMA = detectFMA()

// dot returns the sum of a[i]*b[i]. The slices have the same length, a
// multiple of 4. The last bits of the result depend on the processor,
// since the order of the sum does.
func dot(a, b []float32) float32 {
	b = b[:len(a)]
	if hasFMA {
		return dotFMA(a, b)
	}
	return dotSSE(a, b)
}

//go:noescape
func dotFMA(a, b []float32) float32

//go:noescape
func dotSSE(a, b []float32) float32

func detectFMA() bool
