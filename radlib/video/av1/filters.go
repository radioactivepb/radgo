package av1

import "slices"

// The in-loop filters of a decoded frame: deblocking, CDEF, superres
// upscaling and loop restoration (steps 1 to 5 of the decode frame wrapup
// process, 7.4).

// loopFilterFrame is the loop filter process (7.14) over CurrFrame.
func (d *Decoder) loopFilterFrame() {
	t := d.cur
	f := d.newEdgeFilter()
	const n = 16 // luma 4x4 blocks in a piece of work
	rows, cols := (t.miRows+n-1)/n, (t.miCols+2*n-1)/(2*n)
	d.parallel(rows, func(i int, _ *filterScratch) {
		for plane := 0; plane < t.numPlanes; plane++ {
			if f.enabled(plane) {
				f.filter(plane, 0, i*n, (i+1)*n, 0, t.miCols)
			}
		}
	})
	d.parallel(cols, func(i int, _ *filterScratch) {
		for plane := 0; plane < t.numPlanes; plane++ {
			if f.enabled(plane) {
				f.filter(plane, 1, 0, t.miRows, i*2*n, (i+1)*2*n)
			}
		}
	})
}

// postFilter runs CDEF, superres upscaling and loop restoration (steps 2-5
// of the decode frame wrapup process) and returns LrFrame.
func (d *Decoder) postFilter() *picture {
	t := d.cur
	h := &d.fh
	cur := t.frame
	cdefFrame := cur
	if d.seq.enableCdef && !h.codedLossless && !h.allowIntrabc && t.cdefUsed() {
		cdefFrame = d.newPictureLike(cur)
		d.parallel((t.miRows+15)/16, func(i int, s *filterScratch) {
			t.cdefRows(cdefFrame, i, s)
		})
	}
	upCdef, upCur := cdefFrame, cur
	if h.useSuperres {
		upCdef = d.upscale(cdefFrame)
		if cdefFrame == cur {
			upCur = upCdef
		} else {
			upCur = d.upscale(cur)
		}
	}
	result := upCdef
	if h.usesLr {
		result = d.restoreFrame(upCur, upCdef)
	}
	used := [4]*picture{cur, cdefFrame, upCur, upCdef}
	for i, p := range used {
		if p != result && !slices.Contains(used[:i], p) {
			d.recycle(p)
		}
	}
	return result
}

// restoreFrame is the loop restoration process (7.17).
func (d *Decoder) restoreFrame(upCur, upCdef *picture) *picture {
	t := d.cur
	h := &d.fh
	lr := d.newPictureLike(upCdef)
	stripes := (h.frameHeight+8+63)/64 + 1
	for plane := 0; plane < t.numPlanes; plane++ {
		if h.frameRestorationType[plane] == restoreNone {
			// Taken over as it is.
			lr.planes[plane], upCdef.planes[plane] = upCdef.planes[plane], lr.planes[plane]
		}
	}
	d.parallel(stripes, func(i int, s *filterScratch) {
		for plane := 0; plane < t.numPlanes; plane++ {
			if h.frameRestorationType[plane] != restoreNone {
				t.restoreStripe(lr, upCur, upCdef, plane, i, s)
			}
		}
	})
	return lr
}

// cdefUsed reports whether CDEF can change the frame.
func (t *frameState) cdefUsed() bool {
	h := t.fh
	for i := 0; i < 1<<h.cdefBits; i++ {
		if h.cdefYPri[i]|h.cdefYSec[i]|h.cdefUVPri[i]|h.cdefUVSec[i] != 0 {
			return true
		}
	}
	return false
}
