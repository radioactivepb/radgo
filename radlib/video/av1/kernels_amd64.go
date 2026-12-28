//go:build !purego

package av1

// The kernels in AVX2. They work on blocks 4 or 8 samples wide, or a multiple
// of 16. Those of 4 samples may read as many samples as those of 8, which is
// what readMargin is for.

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
func cdefAVX2(dst *uint16, ds int, src *uint16, ss, w, h int, p *cdefParams)

func filterH(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	for {
		n := vectorWidth(w)
		if n == 0 {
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

func filterV(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	for {
		n := vectorWidth(w)
		if n == 0 {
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

// The blocks of weigh and blend have a power of two as their width.

func weigh(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	if !hasAVX2 || w < 4 {
		weighGo(dst, ds, a, as, b, bs, w, h, w0, w1, rnd, shift, hi)
		return
	}
	_, _, _ = dst[(h-1)*ds+w-1], a[(h-1)*as+w-1], b[(h-1)*bs+w-1]
	weighAVX2(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, w, h, uint32(w1)<<16|uint32(w0), rnd, int32(shift), hi)
}

func blend(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	if !hasAVX2 || w < 4 {
		blendGo(dst, ds, a, as, b, bs, m, ms, w, h, rnd, shift, hi)
		return
	}
	_, _, _, _ = dst[(h-1)*ds+w-1], a[(h-1)*as+w-1], b[(h-1)*bs+w-1], m[(h-1)*ms+w-1]
	blendAVX2(&dst[0], 2*ds, &a[0], 2*as, &b[0], 2*bs, &m[0], 2*ms, w, h, rnd, int32(shift), hi)
}

func cdefKernel(dst []uint16, ds int, src []uint16, pos, ss, w, h int, p *cdefParams) {
	if !hasAVX2 {
		cdefKernelGo(dst, ds, src, pos, ss, w, h, p)
		return
	}
	_, _, _ = dst[(h-1)*ds+w-1], src[pos-cdefPad*ss-cdefPad], src[pos+(h-1+cdefPad)*ss+w-1+cdefPad]
	cdefAVX2(&dst[0], 2*ds, &src[pos], 2*ss, w, h, p)
}

//go:noescape
func packBytesAVX2(dst *byte, src *uint16, n int)

func packBytes(dst []byte, src []uint16) {
	if hasAVX2 {
		if n := len(dst) &^ 31; n > 0 {
			_ = src[n-1]
			packBytesAVX2(&dst[0], &src[0], n)
			dst, src = dst[n:], src[n:]
		}
	}
	packBytesGo(dst, src)
}
