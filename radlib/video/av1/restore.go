package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// Loop restoration (7.17), a stripe of 64 luma rows at a time.

// filterScratch holds the buffers of one goroutine of the in-loop filters.
type filterScratch struct {
	cdef  [16 * 12]uint16
	cdefP codec.CdefParams

	out   [3][]uint16 // see Decoder.fill
	rows  []uint16    // the samples of a stripe with its borders
	tmp   []uint16
	sqSum []uint32
	sum   []uint32
	a, b  []int32
	flt   [2][]int32
}

func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	return s[:n]
}

const (
	lrBorder = 3 // samples a restoration filter reaches
	lrRows   = 64 + 2*lrBorder + 1
)

// restoreStripe filters stripe n of the plane: luma rows n*64-8 up to but
// not including n*64+56. cur is the frame before CDEF, cdef after, both
// after upscaling; lr takes the result.
func (t *frameState) restoreStripe(lr, cur, cdef *picture, plane, n int, s *filterScratch) {
	h := t.fh
	subX, subY := t.planeSub(plane)
	planeW := round2(h.upscaledWidth, uint(subX))
	planeH := round2(h.frameHeight, uint(subY))
	start := (n*64 - 8) >> subY
	end := start + 64>>subY // exclusive
	y0, y1 := max(0, start), min(planeH, end)
	if y0 >= y1 {
		return
	}
	src, dst := &cdef.planes[plane], &lr.planes[plane]
	for y := y0; y < y1; y++ {
		copy(dst.pix[y*dst.stride:][:planeW], src.pix[y*src.stride:])
	}
	unitSize := h.loopRestorationSize[plane]
	unitCols := t.lrUnitCols[plane]
	unitRow := min(t.lrUnitRows[plane]-1, (y0+8>>subY)/unitSize)
	types := t.lrType[plane][unitRow*unitCols:][:unitCols]
	any := false
	for _, typ := range types {
		any = any || typ != restoreNone
	}
	if !any {
		return
	}

	// The stripe with borders: above and below it come two rows from
	// before CDEF, the outer one twice.
	rs := planeW + 2*lrBorder + 2
	s.rows = grow(s.rows, rs*lrRows)
	hh := y1 - y0
	for i := 0; i < hh+2*lrBorder; i++ {
		y := clip3(0, planeH-1, y0+i-lrBorder)
		pb := src
		if y < start {
			y = max(start-2, y)
			pb = &cur.planes[plane]
		} else if y >= end {
			y = min(end+1, y)
			pb = &cur.planes[plane]
		}
		row := pb.pix[y*pb.stride:][:planeW]
		d := s.rows[i*rs:][:planeW+2*lrBorder]
		copy(d[lrBorder:], row)
		for k := 0; k < lrBorder; k++ {
			d[k] = row[0]
			d[lrBorder+planeW+k] = row[planeW-1]
		}
	}
	for uc, typ := range types {
		if typ == restoreNone {
			continue
		}
		x0 := uc * unitSize
		x1 := x0 + unitSize
		if uc == unitCols-1 {
			x1 = planeW
		}
		u := unitRow*unitCols + uc
		d := dst.pix[y0*dst.stride+x0:]
		if typ == restoreWiener {
			t.wiener(d, dst.stride, s.rows[x0:], rs, x1-x0, hh, &t.lrWiener[plane][u], s)
		} else {
			t.selfGuided(d, dst.stride, s.rows[x0:], rs, x1-x0, hh, int(t.lrSgrSet[plane][u]), t.lrSgrXqd[plane][u], s)
		}
	}
}

// wiener is the Wiener filter process (7.17.4). src starts lrBorder samples
// above and to the left of the block.
func (t *frameState) wiener(dst []uint16, ds int, src []uint16, ss, w, h int, coeff *[2][3]int8, s *filterScratch) {
	round0, round1 := uint(3), uint(11)
	if t.bitDepth == 12 {
		round0, round1 = 5, 9
	}
	var vf, hf [8]int16
	wienerCoeff(coeff[0], &vf)
	wienerCoeff(coeff[1], &hf)
	bd := uint(t.bitDepth)
	offset := int32(1) << (bd + filterBits - round0 - 1)
	limit := int32(1)<<(bd+1+filterBits-round0) - 1
	s.tmp = grow(s.tmp, w*(h+7)+codec.ReadMargin)
	codec.FilterH(s.tmp, w, src, ss, w, h+6, &hf, 1<<(round0-1), round0, -offset, limit-offset)
	codec.FilterV(dst, ds, s.tmp, w, w, h, &vf, 1<<(round1-1), round1, 0, 1<<bd-1)
}

// sgrA maps z of the box filter process to a2.
var sgrA = func() (t [256]int32) {
	for z := range t {
		t[z] = int32(((z << sgrprojSgrBits) + z/2) / (z + 1))
	}
	t[0], t[255] = 1, 256
	return
}()

// selfGuided is the self guided filter process (7.17.3). src starts
// lrBorder samples above and to the left of the block.
func (t *frameState) selfGuided(dst []uint16, ds int, src []uint16, ss, w, h, set int, xqd [2]int8, s *filterScratch) {
	w0 := int32(xqd[0])
	w1 := int32(xqd[1])
	w2 := (1 << sgrprojPrjBits) - w0 - w1
	r0, r1 := sgrParams[set][0], sgrParams[set][2]
	if r0 != 0 {
		t.boxFilter(src, ss, w, h, set, 0, s)
	}
	if r1 != 0 {
		t.boxFilter(src, ss, w, h, set, 1, s)
	}
	mx := int32(1)<<t.bitDepth - 1
	const shift = sgrprojRstBits + sgrprojPrjBits
	for i := 0; i < h; i++ {
		d := dst[i*ds:][:w]
		c := src[(i+lrBorder)*ss+lrBorder:][:len(d)]
		// Without a filter its output is the sample itself.
		switch {
		case r0 == 0:
			f1 := s.flt[1][i*w:][:len(d)]
			for j := range d {
				v := (w0+w1)*(int32(c[j])<<sgrprojRstBits) + w2*f1[j]
				d[j] = uint16(max(0, min(mx, (v+1<<(shift-1))>>shift)))
			}
		case r1 == 0:
			f0 := s.flt[0][i*w:][:len(d)]
			for j := range d {
				v := (w1+w2)*(int32(c[j])<<sgrprojRstBits) + w0*f0[j]
				d[j] = uint16(max(0, min(mx, (v+1<<(shift-1))>>shift)))
			}
		default:
			f0 := s.flt[0][i*w:][:len(d)]
			f1 := s.flt[1][i*w:][:len(d)]
			for j := range d {
				v := w1*(int32(c[j])<<sgrprojRstBits) + w0*f0[j] + w2*f1[j]
				d[j] = uint16(max(0, min(mx, (v+1<<(shift-1))>>shift)))
			}
		}
	}
}

// boxFilter is the box filter process (7.17.3); its output goes to
// s.flt[pass], in rows of w.
func (t *frameState) boxFilter(src []uint16, ss, w, h, set, pass int, s *filterScratch) {
	r := int(sgrParams[set][pass*2])
	eps := int(sgrParams[set][pass*2+1])
	size := 2*r + 1
	n := size * size
	n2e := n * n * eps
	scale := uint64(((1 << sgrprojMtableBits) + n2e/2) / n2e)
	oneOverN := uint32(((1 << sgrprojRecipBits) + n/2) / n)
	bw := w + 2 // A and B have a border of one

	// Sums over size samples of each row, for columns -1 to w.
	rows := h + 2 + 2*r
	s.sum = grow(s.sum, rows*bw)
	s.sqSum = grow(s.sqSum, rows*bw)
	for i := 0; i < rows; i++ {
		q := src[(i+lrBorder-1-r)*ss+lrBorder-1-r:][:bw+2*r]
		sums := s.sum[i*bw:][:bw]
		sqs := s.sqSum[i*bw:][:len(sums)]
		if r == 1 {
			for j := range sums {
				e := q[j : j+3 : j+3]
				a, b, c := uint32(e[0]), uint32(e[1]), uint32(e[2])
				sums[j] = a + b + c
				sqs[j] = a*a + b*b + c*c
			}
		} else {
			for j := range sums {
				e := q[j : j+5 : j+5]
				a, b, c, d, f := uint32(e[0]), uint32(e[1]), uint32(e[2]), uint32(e[3]), uint32(e[4])
				sums[j] = a + b + c + d + f
				sqs[j] = a*a + b*b + c*c + d*d + f*f
			}
		}
	}
	s.a = grow(s.a, (h+2)*bw)
	s.b = grow(s.b, (h+2)*bw)
	bd := uint(t.bitDepth-8) & 7
	rndA, rndB := uint32(0), uint32(0)
	if bd > 0 {
		rndA, rndB = 1<<(2*bd-1), 1<<(bd-1)
	}
	step := 1
	if pass == 0 {
		step = 2 // only rows -1, 1, 3 and so on have weight
	}
	un := uint32(n)
	for i := 0; i < h+2; i += step {
		A := s.a[i*bw:][:bw]
		B := s.b[i*bw:][:len(A)]
		s0, s1, s2 := s.sum[i*bw:][:len(A)], s.sum[(i+1)*bw:][:len(A)], s.sum[(i+2)*bw:][:len(A)]
		q0, q1, q2 := s.sqSum[i*bw:][:len(A)], s.sqSum[(i+1)*bw:][:len(A)], s.sqSum[(i+2)*bw:][:len(A)]
		s3, s4, q3, q4 := s0, s0, q0, q0
		if r == 2 {
			s3, s4 = s.sum[(i+3)*bw:][:len(A)], s.sum[(i+4)*bw:][:len(A)]
			q3, q4 = s.sqSum[(i+3)*bw:][:len(A)], s.sqSum[(i+4)*bw:][:len(A)]
		}
		for j := range A {
			b := s0[j] + s1[j] + s2[j]
			a := q0[j] + q1[j] + q2[j]
			if r == 2 {
				b += s3[j] + s4[j]
				a += q3[j] + q4[j]
			}
			a = (a + rndA) >> (2 * bd)
			d := (b + rndB) >> bd
			p := uint32(max(0, int32(a*un-d*d)))
			z := (uint64(p)*scale + 1<<(sgrprojMtableBits-1)) >> sgrprojMtableBits
			a2 := sgrA[min(z, 255)]
			A[j] = a2
			B[j] = int32((uint32((1<<sgrprojSgrBits)-a2)*b*oneOverN + 1<<(sgrprojRecipBits-1)) >> sgrprojRecipBits)
		}
	}
	s.flt[pass] = grow(s.flt[pass], h*w)
	for i := 0; i < h; i++ {
		F := s.flt[pass][i*w:][:w]
		c := src[(i+lrBorder)*ss+lrBorder:][:len(F)]
		if pass == 1 {
			a0, a1, a2 := s.a[i*bw:][:w+2], s.a[(i+1)*bw:][:w+2], s.a[(i+2)*bw:][:w+2]
			b0, b1, b2 := s.b[i*bw:][:w+2], s.b[(i+1)*bw:][:w+2], s.b[(i+2)*bw:][:w+2]
			for j := range F {
				a := 4*(a0[j+1]+a1[j]+a1[j+1]+a1[j+2]+a2[j+1]) + 3*(a0[j]+a0[j+2]+a2[j]+a2[j+2])
				b := 4*(b0[j+1]+b1[j]+b1[j+1]+b1[j+2]+b2[j+1]) + 3*(b0[j]+b0[j+2]+b2[j]+b2[j+2])
				F[j] = (a*int32(c[j]) + b + 1<<8) >> 9
			}
			continue
		}
		if i&1 != 0 {
			a1 := s.a[(i+1)*bw:][:w+2]
			b1 := s.b[(i+1)*bw:][:w+2]
			for j := range F {
				a := 6*a1[j+1] + 5*(a1[j]+a1[j+2])
				b := 6*b1[j+1] + 5*(b1[j]+b1[j+2])
				F[j] = (a*int32(c[j]) + b + 1<<7) >> 8
			}
			continue
		}
		a0, a2 := s.a[i*bw:][:w+2], s.a[(i+2)*bw:][:w+2]
		b0, b2 := s.b[i*bw:][:w+2], s.b[(i+2)*bw:][:w+2]
		for j := range F {
			a := 6*(a0[j+1]+a2[j+1]) + 5*(a0[j]+a0[j+2]+a2[j]+a2[j+2])
			b := 6*(b0[j+1]+b2[j+1]) + 5*(b0[j]+b0[j+2]+b2[j]+b2[j+2])
			F[j] = (a*int32(c[j]) + b + 1<<8) >> 9
		}
	}
}
