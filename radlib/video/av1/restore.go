package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// Loop restoration (7.17), a stripe of 64 luma rows at a time.

// filterScratch holds the buffers of one goroutine of the in-loop filters.
type filterScratch struct {
	cdef  [16 * 12]uint16
	cdefP codec.CdefParams

	out    [3][]uint16 // see Decoder.fill
	rows   []uint16    // the samples of a stripe with its borders
	tmp    []uint16
	guided codec.SelfGuided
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
	s.rows = grow(s.rows, rs*lrRows+codec.ReadMargin)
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

// selfGuided is the self guided filter process (7.17.3). src starts
// lrBorder samples above and to the left of the block.
func (t *frameState) selfGuided(dst []uint16, ds int, src []uint16, ss, w, h, set int, xqd [2]int8, s *filterScratch) {
	k := &sgrParams[set]
	s.guided.Filter(dst, ds, src, ss, w, h, &codec.SelfGuidedParams{
		Radius:  [2]int{int(k[0]), int(k[2])},
		Epsilon: [2]int{int(k[1]), int(k[3])},
		W0:      int(xqd[0]), W1: int(xqd[1]),
		BitDepth: t.bitDepth,
	})
}
