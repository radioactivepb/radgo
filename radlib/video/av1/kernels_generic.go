//go:build (!amd64 && !arm64) || purego

package av1

func filterH(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	filterHGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
}

func filterV(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	filterVGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
}

func weigh(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	weighGo(dst, ds, a, as, b, bs, w, h, w0, w1, rnd, shift, hi)
}

func blend(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	blendGo(dst, ds, a, as, b, bs, m, ms, w, h, rnd, shift, hi)
}

func cdefKernel(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *cdefParams) {
	cdefKernelGo(dst, ds, src, pos, ss, w, h, p)
}

func packBytes(dst []byte, src []uint16) { packBytesGo(dst, src) }
