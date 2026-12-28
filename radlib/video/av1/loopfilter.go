package av1

// The deblocking loop filter (7.14).

// edgeFilter holds what the loop filter needs to know about the frame.
type edgeFilter struct {
	t *frameState
	// levels is the filter level by segment, reference frame, mode type
	// and level index, when no delta_lf is coded.
	levels [maxSegments][totalRefsPerFrame][2][4]uint8
}

func (d *Decoder) newEdgeFilter() *edgeFilter {
	f := &edgeFilter{t: d.cur}
	for seg := range f.levels {
		for ref := range f.levels[seg] {
			for m := range f.levels[seg][ref] {
				for idx := range f.levels[seg][ref][m] {
					f.levels[seg][ref][m][idx] = uint8(f.level(seg, ref, m, idx, 0))
				}
			}
		}
	}
	return f
}

// level is the filter level of the adaptive filter strength process
// (7.14.4).
func (f *edgeFilter) level(segment, ref, modeType, idx, deltaLF int) int {
	h := f.t.fh
	lvlSeg := clip3(0, maxLoopFilter, deltaLF+h.loopFilterLevel[idx])
	feature := segLvlAltLfYV + idx
	if h.segmentationEnabled && h.featureEnabled[segment][feature] {
		lvlSeg = clip3(0, maxLoopFilter, h.featureData[segment][feature]+lvlSeg)
	}
	if h.loopFilterDeltaEnabled {
		nShift := uint(lvlSeg >> 5)
		if ref == intraFrame {
			lvlSeg += h.loopFilterRefDeltas[intraFrame] << nShift
		} else {
			lvlSeg += h.loopFilterRefDeltas[ref]<<nShift + h.loopFilterModeDeltas[modeType]<<nShift
		}
		lvlSeg = clip3(0, maxLoopFilter, lvlSeg)
	}
	return lvlSeg
}

func (f *edgeFilter) blockLevel(i, idx int) int {
	t := f.t
	ref := max(0, int(t.refFrames[i][0]))
	mode := int(t.yModes[i])
	modeType := 0
	if mode >= nearestmv && mode != globalmv && mode != globalGlobalmv {
		modeType = 1
	}
	if t.fh.deltaLfPresent {
		delta := t.deltaLFs[i][0]
		if t.fh.deltaLfMulti {
			delta = t.deltaLFs[i][idx]
		}
		return f.level(int(t.segmentIDs[i]), ref, modeType, idx, int(delta))
	}
	return int(f.levels[t.segmentIDs[i]&7][ref&7][modeType][idx&3])
}

// enabled reports whether a plane is filtered at all.
func (f *edgeFilter) enabled(plane int) bool {
	return plane == 0 || f.t.fh.loopFilterLevel[1+plane] != 0
}

// filter runs pass 0 (vertical edges) or 1 (horizontal edges) of a plane
// over the 4x4 blocks in luma rows r0 to r1 and columns c0 to c1. Pass 0 may
// run on several sets of rows at once and pass 1 on several sets of
// columns, but pass 1 has to follow pass 0 of the whole neighbourhood.
func (f *edgeFilter) filter(plane, pass, r0, r1, c0, c1 int) {
	t := f.t
	h := t.fh
	subX, subY := t.planeSub(plane)
	idx := pass
	if plane > 0 {
		idx = plane + 1
	}
	r1 = min(r1, (h.frameHeight+3)>>2)
	c1 = min(c1, (h.frameWidth+3)>>2)
	pb := &t.frame.planes[plane]
	back := 1 << subX // to the block before the edge, in the arrays
	step, along := 1, pb.stride
	txSize := &txWidth
	bSize := &num4x4BlocksWide
	if pass == 1 {
		back = t.miCols << subY
		step, along = pb.stride, 1
		txSize = &txHeight
		bSize = &num4x4BlocksHigh
		r0 = max(r0, 1<<subY)
	} else {
		c0 = max(c0, 1<<subX)
	}
	backTx := 1
	if pass == 1 {
		backTx = t.miCols
	}
	sharpShift := uint(0)
	if h.loopFilterSharpness > 4 {
		sharpShift = 2
	} else if h.loopFilterSharpness > 0 {
		sharpShift = 1
	}
	maxSize := 16
	if plane > 0 {
		maxSize = 8
	}
	e := edgeParams{bd: t.bitDepth, luma: plane == 0}
	txs := t.lfTxSizes[plane]
	for row := r0; row < r1; row += 1 << subY {
		mr := (row | subY) * t.miCols
		tr := (row >> subY) * t.miCols
		y := row * miSize >> subY
		for col := c0; col < c1; col += 1 << subX {
			ti := tr + col>>subX
			tx := int(txSize[txs[ti]])
			pos := col * miSize >> subX
			if pass == 1 {
				pos = y
			}
			if pos&(tx-1) != 0 {
				continue
			}
			i := mr + (col | subX)
			if t.skips[i] && t.refFrames[i][0] > intraFrame {
				planeSize := t.planeResidualSize(int(t.miSizes[i]), plane)
				if pos&(int(bSize[planeSize])*4-1) != 0 {
					continue
				}
			}
			lvl := f.blockLevel(i, idx)
			if lvl == 0 {
				lvl = f.blockLevel(i-back, idx)
				if lvl == 0 {
					continue
				}
			}
			limit := lvl >> sharpShift
			if h.loopFilterSharpness > 0 {
				limit = min(limit, 9-h.loopFilterSharpness)
			}
			limit = max(1, limit)
			e.limit = int32(limit) << uint(e.bd-8)
			e.blimit = int32(2*(lvl+2)+limit) << uint(e.bd-8)
			e.thresh = int32(lvl>>4) << uint(e.bd-8)
			size := min(maxSize, tx, int(txSize[txs[ti-backTx]]))
			filterEdge(pb.pix, y*pb.stride+col*miSize>>subX, step, along, size, &e)
		}
	}
}

type edgeParams struct {
	bd                    int
	luma                  bool
	limit, blimit, thresh int32 // scaled to the bit depth
}

func abs32(x int32) int32 {
	m := x >> 31
	return (x ^ m) - m
}

// filterEdge is the edge loop filter (7.14.2, 7.14.6) for four samples
// along an edge; pix[pos] is the first q0, pix[pos-step] its p0.
func filterEdge(pix []uint16, pos, step, along, size int, e *edgeParams) {
	reach := 4
	if size >= 16 {
		reach = 7
	}
	if size == 8 && !e.luma {
		reach = 3
	}
	if size == 4 {
		reach = 2
	}
	_ = pix[pos-reach*step]
	one := int32(1) << uint(e.bd-8)
	for k := 0; k < 4; k, pos = k+1, pos+along {
		q0, q1 := int32(pix[pos]), int32(pix[pos+step])
		p0, p1 := int32(pix[pos-step]), int32(pix[pos-2*step])
		dp, dq := abs32(p1-p0), abs32(q1-q0)
		if dp > e.limit || dq > e.limit || abs32(p0-q0)*2+abs32(p1-q1)>>1 > e.blimit {
			continue
		}
		hev := dp > e.thresh || dq > e.thresh
		if size == 4 {
			narrowFilter(pix, pos, step, e.bd, hev)
			continue
		}
		q2, p2 := int32(pix[pos+2*step]), int32(pix[pos-3*step])
		if abs32(p2-p1) > e.limit || abs32(q2-q1) > e.limit {
			continue
		}
		flat := dp <= one && dq <= one && abs32(p2-p0) <= one && abs32(q2-q0) <= one
		if !e.luma {
			if !flat {
				narrowFilter(pix, pos, step, e.bd, hev)
				continue
			}
			pix[pos-2*step] = uint16((p2*3 + p1*2 + p0*2 + q0 + 4) >> 3)
			pix[pos-step] = uint16((p2 + p1*2 + p0*2 + q0*2 + q1 + 4) >> 3)
			pix[pos] = uint16((p1 + p0*2 + q0*2 + q1*2 + q2 + 4) >> 3)
			pix[pos+step] = uint16((p0 + q0*2 + q1*2 + q2*3 + 4) >> 3)
			continue
		}
		q3, p3 := int32(pix[pos+3*step]), int32(pix[pos-4*step])
		if abs32(p3-p2) > e.limit || abs32(q3-q2) > e.limit {
			continue
		}
		if !flat || abs32(p3-p0) > one || abs32(q3-q0) > one {
			narrowFilter(pix, pos, step, e.bd, hev)
			continue
		}
		if size >= 16 {
			q4, q5, q6 := int32(pix[pos+4*step]), int32(pix[pos+5*step]), int32(pix[pos+6*step])
			p4, p5, p6 := int32(pix[pos-5*step]), int32(pix[pos-6*step]), int32(pix[pos-7*step])
			if abs32(p6-p0) <= one && abs32(q6-q0) <= one && abs32(p5-p0) <= one &&
				abs32(q5-q0) <= one && abs32(p4-p0) <= one && abs32(q4-q0) <= one {
				// Each step moves the window of the sum by one sample.
				s := p6*7 + p5*2 + p4*2 + p3 + p2 + p1 + p0 + q0 + 8
				pix[pos-6*step] = uint16(s >> 4)
				s += p3 + q1 - p6*2
				pix[pos-5*step] = uint16(s >> 4)
				s += p2 + q2 - p6 - p5
				pix[pos-4*step] = uint16(s >> 4)
				s += p1 + q3 - p6 - p4
				pix[pos-3*step] = uint16(s >> 4)
				s += p0 + q4 - p6 - p3
				pix[pos-2*step] = uint16(s >> 4)
				s += q0 + q5 - p6 - p2
				pix[pos-step] = uint16(s >> 4)
				s += q1 + q6 - p6 - p1
				pix[pos] = uint16(s >> 4)
				s += q2 + q6 - p5 - p0
				pix[pos+step] = uint16(s >> 4)
				s += q3 + q6 - p4 - q0
				pix[pos+2*step] = uint16(s >> 4)
				s += q4 + q6 - p3 - q1
				pix[pos+3*step] = uint16(s >> 4)
				s += q5 + q6 - p2 - q2
				pix[pos+4*step] = uint16(s >> 4)
				s += q6*2 - p1 - q3
				pix[pos+5*step] = uint16(s >> 4)
				continue
			}
		}
		s := p3*3 + p2*2 + p1 + p0 + q0 + 4
		pix[pos-3*step] = uint16(s >> 3)
		s += p1 + q1 - p3 - p2
		pix[pos-2*step] = uint16(s >> 3)
		s += p0 + q2 - p3 - p1
		pix[pos-step] = uint16(s >> 3)
		s += q0 + q3 - p3 - p0
		pix[pos] = uint16(s >> 3)
		s += q1 + q3 - p2 - q0
		pix[pos+step] = uint16(s >> 3)
		s += q2 + q3 - p1 - q1
		pix[pos+2*step] = uint16(s >> 3)
	}
}

func narrowFilter(pix []uint16, pos, step, bd int, hev bool) {
	hi := int32(1)<<uint(bd-1) - 1
	lo := -hi - 1
	off := -lo
	ps1 := int32(pix[pos-2*step]) - off
	ps0 := int32(pix[pos-step]) - off
	qs0 := int32(pix[pos]) - off
	qs1 := int32(pix[pos+step]) - off
	filter := int32(0)
	if hev {
		filter = max(lo, min(hi, ps1-qs1))
	}
	filter = max(lo, min(hi, filter+3*(qs0-ps0)))
	filter1 := min(hi, filter+4) >> 3
	filter2 := min(hi, filter+3) >> 3
	pix[pos] = uint16(max(lo, min(hi, qs0-filter1)) + off)
	pix[pos-step] = uint16(max(lo, min(hi, ps0+filter2)) + off)
	if !hev {
		f := (filter1 + 1) >> 1
		pix[pos+step] = uint16(max(lo, min(hi, qs1-f)) + off)
		pix[pos-2*step] = uint16(max(lo, min(hi, ps1+f)) + off)
	}
}
