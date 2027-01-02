//go:build !purego

package codec

import "unsafe"

// The kernels in AVX2. They work on blocks 4 or 8 samples wide, or a multiple
// of 16. Those of 4 samples may read as many samples as those of 8, which is
// what ReadMargin is for.

func cpuid(eax, ecx uint32) (a, b, c, d uint32)
func xgetbv() uint32

var hasAVX2 = func() bool {
	max, _, _, _ := cpuid(0, 0)
	if max < 7 {
		return false
	}
	const osxsave, avx = 1 << 27, 1 << 28
	_, _, c, _ := cpuid(1, 0)
	if c&(osxsave|avx) != osxsave|avx || xgetbv()&6 != 6 {
		return false
	}
	_, b, _, _ := cpuid(7, 0)
	return b&(1<<5) != 0
}()

// vectorWidth is the number of samples to do next of w that are left in each
// row, 0 if they are too few for vectors.
func vectorWidth(w int) int {
	switch {
	case !hasAVX2 || w < 4:
		return 0
	case w >= 16:
		return w &^ 15
	case w >= 8:
		return 8
	}
	return 4
}

//go:noescape
func filterHAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, rnd, shift, lo, hi int32)

//go:noescape
func filterVAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, f *[8]int16, rnd, shift, lo, hi int32)

//go:noescape
func weighAVX2(dst *uint16, ds int, a *uint16, as int, b *uint16, bs, w, h int, w01 uint32, rnd, shift, hi int32)

//go:noescape
func blendAVX2(dst *uint16, ds int, a *uint16, as int, b *uint16, bs int, m *uint16, ms, w, h int, rnd, shift, hi int32)

//go:noescape
func cdefAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, p *CdefParams)

// Where the samples of src end too soon after the last one that is needed for
// vectors to read, the filters and Cdef are done in Go.

func FilterH(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	for {
		n := vectorWidth(w)
		if n == 0 || h <= 0 || cap(src) < (h-1)*ss+max(n, 8)+7 {
			filterHGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
			return
		}
		_, _ = dst[(h-1)*ds+n-1], src[(h-1)*ss+n+6]
		filterHAVX2(&dst[0], 2*ds, &src[0], 2*ss, n, h, f, rnd, int32(shift), lo, hi)
		if w -= n; w == 0 {
			return
		}
		dst, src = dst[n:], src[n:]
	}
}

func FilterV(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	for {
		n := vectorWidth(w)
		if n == 0 || h <= 0 || cap(src) < (h+6)*ss+max(n, 8) {
			filterVGo(dst, ds, src, ss, w, h, f, rnd, shift, lo, hi)
			return
		}
		_, _ = dst[(h-1)*ds+n-1], src[(h+6)*ss+n-1]
		filterVAVX2(&dst[0], 2*ds, &src[0], 2*ss, n, h, f, rnd, int32(shift), lo, hi)
		if w -= n; w == 0 {
			return
		}
		dst, src = dst[n:], src[n:]
	}
}

// wholeVectors reports whether blendAVX2 can do blocks of this size
// without writing past their rows.
func wholeVectors(w, h int) bool {
	return h > 0 && (w == 4 || w == 8 || w >= 16 && w&15 == 0)
}

func Weigh(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	for { // VP9 cuts blocks at the edge of the frame to any multiple of 4
		n := vectorWidth(w)
		if n == 0 || h <= 0 {
			weighGo(dst, ds, a, as, b, bs, w, h, w0, w1, rnd, shift, hi)
			return
		}
		_, _, _ = dst[(h-1)*ds+n-1], a[(h-1)*as+n-1], b[(h-1)*bs+n-1]
		weighAVX2(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, n, h, uint32(w1)<<16|uint32(w0), rnd, int32(shift), hi)
		if w -= n; w == 0 {
			return
		}
		dst, a, b = dst[n:], a[n:], b[n:]
	}
}

func Blend(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	if !hasAVX2 || !wholeVectors(w, h) {
		blendGo(dst, ds, a, as, b, bs, m, ms, w, h, rnd, shift, hi)
		return
	}
	_, _, _, _ = dst[(h-1)*ds+w-1], a[(h-1)*as+w-1], b[(h-1)*bs+w-1], m[(h-1)*ms+w-1]
	blendAVX2(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, &m[0], 2*ms, w, h, rnd, int32(shift), hi)
}

func Cdef(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *CdefParams) {
	if !hasAVX2 || w != 4 && w != 8 || h <= 0 || h&1 != 0 || cap(src) < pos+(h-1+CdefPad)*ss+CdefPad+8 {
		cdefGo(dst, ds, src, pos, ss, w, h, p)
		return
	}
	_, _, _ = dst[(h-1)*ds+w-1], src[pos-CdefPad*ss-CdefPad], src[pos+(h-1+CdefPad)*ss+w-1+CdefPad]
	cdefAVX2(&dst[0], 2*ds, &src[pos], 2*ss, w, h, p)
}

//go:noescape
func warpAVX2(dst *uint16, ds int, src *uint16, ss int, p *WarpParams, tmp *[8][16]int16)

// Warp filters the 8x8 block at dst as p says, from 15 rows of 15 samples of
// src. Neither more is read nor written.
func Warp(dst []uint16, ds int, src []uint16, ss int, p *WarpParams) {
	if !hasAVX2 || !p.inTable() {
		warpGo(dst, ds, src, ss, p)
		return
	}
	_, _ = dst[7*ds+7], src[14*ss+14]
	var tmp [8][16]int16
	warpAVX2(&dst[0], 2*ds, &src[0], 2*ss, p, &tmp)
}

//go:noescape
func packBytesAVX2(dst *byte, src *uint16, n int)

func PackBytes(dst []byte, src []uint16) {
	if hasAVX2 {
		if n := len(dst) &^ 31; n > 0 {
			_ = src[n-1]
			packBytesAVX2(&dst[0], &src[0], n)
			dst, src = dst[n:], src[n:]
		}
	}
	packBytesGo(dst, src)
}

// deblockAVX2 filters 8 samples along the edge above q0. It reports whether
// it may have changed any.
//
//go:noescape
func deblockAVX2(q0 *uint16, stride, size int, l *DeblockLimits) bool

// transposeAVX2 makes the rows of 8x8 samples columns.
//
//go:noescape
func transposeAVX2(dst *uint16, ds int, src *uint16, ss int)

// DeblockH filters the 8 samples from pix[pos] and those above them, across a
// horizontal edge. size is one that deblockGo knows.
func DeblockH(pix []uint16, pos, stride, size int, l *DeblockLimits) {
	if !hasAVX2 {
		deblockGo(pix, pos, stride, 1, size, l)
		return
	}
	reach := max(4, size/2)
	_, _ = pix[pos-reach*stride], pix[pos+(reach-1)*stride+7]
	deblockAVX2(&pix[pos], 2*stride, size, l)
}

// DeblockV filters the 8 samples down from pix[pos] and those left of them,
// across a vertical edge.
func DeblockV(pix []uint16, pos, stride, size int, l *DeblockLimits) {
	if !hasAVX2 {
		deblockGo(pix, pos, 1, stride, size, l)
		return
	}
	var turned [16 * 8]uint16
	if size < 14 {
		_, _ = pix[pos-4], pix[pos+7*stride+3]
		transposeAVX2(&turned[0], 16, &pix[pos-4], 2*stride)
		if deblockAVX2(&turned[4*8], 16, size, l) {
			transposeAVX2(&pix[pos-4], 2*stride, &turned[0], 16)
		}
		return
	}
	_, _ = pix[pos-8], pix[pos+7*stride+7]
	transposeAVX2(&turned[0], 16, &pix[pos-8], 2*stride)
	transposeAVX2(&turned[8*8], 16, &pix[pos], 2*stride)
	if deblockAVX2(&turned[8*8], 16, size, l) {
		transposeAVX2(&pix[pos-8], 2*stride, &turned[0], 16)
		transposeAVX2(&pix[pos], 2*stride, &turned[8*8], 16)
	}
}

const wordLanes = 16

var hasVectors = hasAVX2

func transposeWords(dst *int16, ds int, src *int16, ss int) {
	transposeAVX2((*uint16)(unsafe.Pointer(dst)), ds, (*uint16)(unsafe.Pointer(src)), ss)
}
