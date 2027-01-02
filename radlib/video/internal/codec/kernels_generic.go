//go:build (!amd64 && !arm64) || purego

package codec

func FilterH(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	filterHGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
}

func FilterV(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	filterVGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
}

func Weigh(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	weighGo(dst, ds, a, as, b, bs, w, h, w0, w1, rnd, shift, hi)
}

func Blend(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	blendGo(dst, ds, a, as, b, bs, m, ms, w, h, rnd, shift, hi)
}

func Cdef(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *CdefParams) {
	cdefGo(dst, ds, src, pos, ss, w, h, p)
}

// Warp filters the 8x8 block at dst as p says, from 15 rows of 15 samples of
// src.
func Warp(dst []uint16, ds int, src []uint16, ss int, p *WarpParams) {
	warpGo(dst, ds, src, ss, p)
}

func PackBytes(dst []byte, src []uint16) { packBytesGo(dst, src) }

// DeblockH filters the 8 samples from pix[pos] and those above them, across a
// horizontal edge. size is one that deblockGo knows.
func DeblockH(pix []uint16, pos, stride, size int, l *DeblockLimits) {
	deblockGo(pix, pos, stride, 1, size, l)
}

// DeblockV filters the 8 samples down from pix[pos] and those left of them,
// across a vertical edge.
func DeblockV(pix []uint16, pos, stride, size int, l *DeblockLimits) {
	deblockGo(pix, pos, 1, stride, size, l)
}

const wordLanes = 8

const hasVectors = HaveTransforms

func transposeWords(dst *int16, ds int, src *int16, ss int) { panic("no vectors") }
