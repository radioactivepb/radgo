package dsp

func init() {
	kernels["sse2"] = dotSSE
	if hasFMA {
		kernels["fma"] = dotFMA
	}
}
