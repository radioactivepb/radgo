package codec

// The prediction of blocks from the samples next to them. All of it writes
// w x h samples with rows of stride. The edges above and left have a sample
// for each column or row, and some read a few more, which needn't be set:
// EdgeSlack tells how many.

// EdgeSlack is how many samples after the last one that it needs the edge of a
// block must have.
const EdgeSlack = 16

// whole reports whether vectors do w samples in a row at once.
func whole(w int) bool { return samplesAtOnce(w) == w && w >= 4 }

// Fill sets all samples to v.
func Fill(dst []uint16, stride, w, h int, v uint16) {
	if h > 0 && whole(w) {
		_ = dst[(h-1)*stride+w-1]
		fillBlock(&dst[0], 2*stride, w, h, int(v))
		return
	}
	for y := range h {
		d := dst[y*stride:][:w]
		for x := range d {
			d[x] = v
		}
	}
}

// SpreadLeft sets each row to the sample left of it.
func SpreadLeft(dst []uint16, stride int, left []uint16, w, h int) {
	if h > 0 && whole(w) {
		_, _ = dst[(h-1)*stride+w-1], left[h-1]
		spreadLeft(&dst[0], 2*stride, &left[0], w, h)
		return
	}
	for y, v := range left[:h] {
		Fill(dst[y*stride:], stride, w, 1, v)
	}
}

// TrueMotion adds to the sample above how much the one on the left differs
// from that in the corner, and limits it to 0 to hi.
func TrueMotion(dst []uint16, stride int, above, left []uint16, corner uint16, w, h int, hi int32) {
	if h > 0 && whole(w) {
		_, _, _ = dst[(h-1)*stride+w-1], above[w-1], left[h-1]
		trueMotion(&dst[0], 2*stride, &above[0], &left[0], w, h, int(corner), int(hi))
		return
	}
	for y, l := range left[:h] {
		d := dst[y*stride:][:w]
		more := int32(l) - int32(corner)
		for x, a := range above[:len(d)] {
			d[x] = uint16(max(0, min(hi, int32(a)+more)))
		}
	}
}

// Paeth takes that of the samples on the left, above and in the corner which is
// the nearest to left + above - corner, the first of them if several are.
func Paeth(dst []uint16, stride int, above, left []uint16, corner uint16, w, h int) {
	if h > 0 && whole(w) {
		_, _, _ = dst[(h-1)*stride+w-1], above[w-1], left[h-1]
		paeth(&dst[0], 2*stride, &above[0], &left[0], w, h, int(corner))
		return
	}
	for y, l := range left[:h] {
		d := dst[y*stride:][:w]
		up := int32(l) - int32(corner)
		for x, a := range above[:len(d)] {
			across := int32(a) - int32(corner)
			toLeft, toAbove, toCorner := abs32(across), abs32(up), abs32(across+up)
			switch {
			case toLeft <= toAbove && toLeft <= toCorner:
				d[x] = l
			case toAbove <= toCorner:
				d[x] = a
			default:
				d[x] = corner
			}
		}
	}
}

// Smooth goes over from the edge above to below and from that on the left to
// right, with a weight out of 256, and below it, for each column and row, and
// takes the mean.
func Smooth(dst []uint16, stride int, above, left, across, down []uint16, below, right uint16, w, h int) {
	both := 256*(int(below)+int(right)) + 256
	if h > 0 && whole(w) {
		_, _, _, _, _ = dst[(h-1)*stride+w-1], above[w-1], left[h-1], across[w-1], down[h-1]
		smooth(&dst[0], 2*stride, &above[0], &left[0], &across[0], &down[0], w, h, int(below), int(right), both)
		return
	}
	for y, l := range left[:h] {
		d := dst[y*stride:][:w]
		a, across := above[:len(d)], across[:len(d)]
		k, l := int32(down[y]), int32(l)-int32(right)
		for x := range d {
			d[x] = uint16(((int32(a[x])-int32(below))*k + l*int32(across[x]) + int32(both)) >> 9)
		}
	}
}

// SmoothDown goes over from the edge above to below. Weights are below 256.
func SmoothDown(dst []uint16, stride int, above, down []uint16, below uint16, w, h int) {
	if h > 0 && whole(w) {
		_, _, _ = dst[(h-1)*stride+w-1], above[w-1], down[h-1]
		smoothDown(&dst[0], 2*stride, &above[0], &down[0], w, h, int(below))
		return
	}
	for y, k := range down[:h] {
		d := dst[y*stride:][:w]
		for x, a := range above[:len(d)] {
			d[x] = uint16(int32(below) + ((int32(a)-int32(below))*int32(k)+128)>>8)
		}
	}
}

// SmoothAcross goes over from the edge on the left to right. Weights are below
// 256.
func SmoothAcross(dst []uint16, stride int, left, across []uint16, right uint16, w, h int) {
	if h > 0 && whole(w) {
		_, _, _ = dst[(h-1)*stride+w-1], left[h-1], across[w-1]
		smoothAcross(&dst[0], 2*stride, &left[0], &across[0], w, h, int(right))
		return
	}
	for y, l := range left[:h] {
		d := dst[y*stride:][:w]
		for x, k := range across[:len(d)] {
			d[x] = uint16(int32(right) + ((int32(l)-int32(right))*int32(k)+128)>>8)
		}
	}
}

// RunLength is how many samples Between writes if n are needed.
func RunLength(n int) int {
	if n <= 8 {
		return (n + 3) &^ 3
	}
	return (n + 15) &^ 15
}

// Between writes the n samples that are weight/32 of the way from those of a to
// those of b. n is a RunLength.
func Between(dst, a, b []uint16, n, weight int) {
	if whole(n) {
		_, _, _ = dst[n-1], a[n-1], b[n-1]
		between(&dst[0], &a[0], &b[0], n, weight<<10)
		return
	}
	d := dst[:n]
	a, b = a[:len(d)], b[:len(d)]
	for i := range d {
		d[i] = uint16(int32(a[i]) + ((int32(b[i])-int32(a[i]))*int32(weight)+16)>>5)
	}
}

// Transpose writes the columns of w x h samples of src as rows of dst, where
// each has h samples. Both are multiples of 4.
func Transpose(dst []uint16, ds int, src []uint16, ss, w, h int) {
	if w <= 0 || h <= 0 {
		return
	}
	_, _ = dst[(w-1)*ds+h-1], src[(h-1)*ss+w-1]
	if hasVectors && w&7 == 0 && h&7 == 0 {
		transposeBlock(&dst[0], 2*ds, &src[0], 2*ss, h, w)
		return
	}
	for y := range h {
		for x, v := range src[y*ss:][:w] {
			dst[x*ds+y] = v
		}
	}
}

// Soften computes dst[i] = (outer*(src[i]+src[i+4]) + next*(src[i+1]+src[i+3]) +
// middle*src[i+2] + 8) >> 4 for n samples. The sum of the weights is 16. It may
// write EdgeSlack samples more, and read as many.
func Soften(dst, src []uint16, n, outer, next, middle int) {
	if n <= 0 {
		return
	}
	if hasVectors && len(dst) >= n+EdgeSlack-1 && len(src) >= n+EdgeSlack+3 {
		soften(&dst[0], &src[0], n, outer, next, middle)
		return
	}
	src = src[:n+4]
	for i := range dst[:n] {
		s := src[i : i+5 : i+5]
		dst[i] = uint16((outer*(int(s[0])+int(s[4])) + next*(int(s[1])+int(s[3])) + middle*int(s[2]) + 8) >> 4)
	}
}

// RecursiveTaps are the filters of AV1's recursive intra prediction, for the
// kernels: how much each of 7 samples adds to each of 8.
type RecursiveTaps struct {
	pairs   [4][16]int16 // by pair of samples and result
	columns [7][8]int16  // by sample and result
}

// NewRecursiveTaps prepares taps, which are by result and sample.
func NewRecursiveTaps(taps *[8][7]int8) *RecursiveTaps {
	t := new(RecursiveTaps)
	for i := range taps {
		for k, v := range taps[i] {
			t.columns[k][i] = int16(v)
			if k > 4 {
				k++ // the fifth is alone
			}
			t.pairs[k/2][2*i+k&1] = int16(v)
		}
	}
	return t
}

// Recursive predicts w x h samples in place, in pieces of 4x2 samples from the
// 5 above and the 2 on the left. pix has those of the edges too: the row above
// begins at 0, with the corner, and the first row at stride. 4 samples after
// the edge above are read as well.
func Recursive(pix []uint16, stride, w, h int, taps *RecursiveTaps, hi int32) {
	_ = pix[h*stride+w+4]
	for y := 1; y <= h; y += 2 {
		if hasVectors {
			recurse(&pix[y*stride+1], 2*stride, w, &taps.pairs[0][0], int(hi))
			continue
		}
		above, row, next := pix[(y-1)*stride:][:w+1], pix[y*stride:][:w+1], pix[(y+1)*stride:][:w+1]
		for x := 0; x < w; x += 4 {
			var sum [8]int32
			for k, v := range [7]uint16{above[x], above[x+1], above[x+2], above[x+3], above[x+4], row[x], next[x]} {
				for i, t := range taps.columns[k] {
					sum[i] += int32(t) * int32(v)
				}
			}
			for i := range 4 {
				row[x+1+i] = uint16(max(0, min(hi, (sum[i]+8)>>4)))
				next[x+1+i] = uint16(max(0, min(hi, (sum[i+4]+8)>>4)))
			}
		}
	}
}

// LumaStride is that of the rows of ChromaLuma.
const LumaStride = 32

// ChromaLuma computes the mean of the luma samples of each of w x h chroma
// samples, times 8. subX and subY are 1 where chroma has half as many, subY
// only if subX is. The rows of dst are of LumaStride samples, and up to 8 more than
// w are written. Of src, up to 16 more are read, where there are as many.
func ChromaLuma(dst, src []uint16, ss, w, h, subX, subY int) {
	if w <= 0 || h <= 0 {
		return
	}
	const half = wordLanes / 2
	n := (w + half - 1) &^ (half - 1)
	if hasVectors && subX == 1 && n <= LumaStride && len(dst) >= (h-1)*LumaStride+n && cap(src) >= (h<<subY-1)*ss+2*n {
		if subY == 1 {
			luma420(&dst[0], &src[0], 2*ss, w, h)
		} else {
			luma422(&dst[0], &src[0], 2*ss, w, h)
		}
		return
	}
	for y := range h {
		d := dst[y*LumaStride:][:w]
		at := y << subY * ss
		for x := range d {
			s := 0
			for dy := range 1 + subY {
				for dx := range 1 + subX {
					s += int(src[at+dy*ss+x<<subX+dx])
				}
			}
			d[x] = uint16(s << (3 - subX - subY))
		}
	}
}

// AddLuma adds to each sample alpha/8 of how much the luma, made with
// ChromaLuma, differs from its mean, and limits it to 0 to hi. alpha is -16 to
// 16.
func AddLuma(dst []uint16, stride int, luma []uint16, w, h, mean, alpha int, hi int32) {
	if h > 0 && whole(w) {
		_, _ = dst[(h-1)*stride+w-1], luma[(h-1)*LumaStride+w-1]
		addLuma(&dst[0], 2*stride, &luma[0], w, h, mean, max(alpha, -alpha)<<9, alpha>>31, int(hi))
		return
	}
	for y := range h {
		d := dst[y*stride:][:w]
		for x, l := range luma[y*LumaStride:][:len(d)] {
			v := int32(alpha) * (int32(l) - int32(mean))
			more := (abs32(v) + 32) >> 6
			if v < 0 {
				more = -more
			}
			d[x] = uint16(max(0, min(hi, int32(d[x])+more)))
		}
	}
}
