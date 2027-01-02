package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// Loop restoration (7.17), a stripe of 64 luma rows at a time.

// filterScratch holds the buffers of one goroutine of the in-loop filters.
type filterScratch struct {
	edges []codec.Edge // see edgePass
	row   [32]codec.Edge
	above [2][32]uint8

	cdef cdefScratch

	out    [3][]uint16 // see Decoder.fill
	rows   []uint16    // the samples of a block with its borders
	left   [64][lrBorder]uint16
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

// restoreBand filters a plane of a band in place.
func (t *frameState) restoreBand(pb *planeBuf, lines *savedLines, p, n int, s *filterScratch) {
	h := t.fh
	subX, subY := t.planeSub(p)
	planeW := round2(h.upscaledWidth, uint(subX))
	planeH := round2(h.frameHeight, uint(subY))
	start := (n*64 - 8) >> subY
	end := start + 64>>subY // exclusive
	y0, y1 := max(0, start), min(planeH, end)
	if y0 >= y1 {
		return
	}
	unitSize := h.loopRestorationSize[p]
	unitCols := t.lrUnitCols[p]
	unitRow := min(t.lrUnitRows[p]-1, (y0+8>>subY)/unitSize)
	hh := y1 - y0
	for uc, typ := range t.lrType[p][unitRow*unitCols:][:unitCols] {
		if typ == restoreNone {
			continue
		}
		u := unitRow*unitCols + uc
		x0 := uc * unitSize
		x1 := x0 + unitSize
		if uc == unitCols-1 {
			x1 = planeW
		}
		// The block with its borders. Above and below the band they are two
		// rows from before CDEF, the outer one twice. Those to the left may be
		// filtered already, so that they are kept from before.
		w := x1 - x0
		rs := w + 2*lrBorder + 2
		s.rows = grow(s.rows, rs*lrRows+codec.ReadMargin)
		from, to := max(0, x0-lrBorder), min(planeW, x1+lrBorder)
		for i := range hh + 2*lrBorder {
			y := clip3(0, planeH-1, y0+i-lrBorder)
			var row []uint16
			switch {
			case y < start:
				row = lines.row(p, n-1, max(0, y-start+2))
			case y >= end:
				row = lines.row(p, n, 2+min(1, y-end))
			default:
				row = pb.pix[y*pb.stride:]
			}
			d := s.rows[i*rs:][:w+2*lrBorder]
			copy(d[from-x0+lrBorder:], row[from:to])
			if x0 == 0 {
				for k := range lrBorder {
					d[k] = row[0]
				}
			} else if y >= y0 && y < y1 && t.lrType[p][u-1] != restoreNone {
				copy(d, s.left[y-y0][:])
			}
			for k := to - x0 + lrBorder; k < len(d); k++ {
				d[k] = row[planeW-1]
			}
		}
		for i := range hh {
			copy(s.left[i][:], s.rows[(i+lrBorder)*rs+w:])
		}
		d := pb.pix[y0*pb.stride+x0:]
		if typ == restoreWiener {
			t.wiener(d, pb.stride, s.rows, rs, w, hh, &t.lrWiener[p][u], s)
		} else {
			t.selfGuided(d, pb.stride, s.rows, rs, w, hh, int(t.lrSgrSet[p][u]), t.lrSgrXqd[p][u], s)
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
