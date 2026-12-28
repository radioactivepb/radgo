package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// The deblocking loop filter (7.14).

// edgeFilter holds what the loop filter needs to know about the frame.
type edgeFilter struct {
	t *frameState
	// levels is the filter level by segment, reference frame, mode type
	// and level index, when no delta_lf is coded.
	levels [maxSegments][totalRefsPerFrame][2][4]uint8
}

func (t *frameState) newEdgeFilter() *edgeFilter {
	f := &edgeFilter{t: t}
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

// edgePass is what a pass of the loop filter over a plane needs.
type edgePass struct {
	*edgeFilter
	plane, idx   int
	subX, subY   int
	back, backTx int // to the block before the edge, in the arrays
	txSize       *[19]int32
	bSize        *[22]int32
	txs          []uint8
	limits       [maxLoopFilter + 1][3]int16 // limit, blimit and thresh of each level
}

// edge returns the filter's size and level for the edge before the 4x4 block
// at row and col, or no size if it isn't filtered.
func (e *edgePass) edge(row, col, pass, tx, ti int) (size, lvl int) {
	t := e.t
	pos := col * miSize >> e.subX
	if pass == 1 {
		pos = row * miSize >> e.subY
	}
	i := (row|e.subY)*t.miCols + (col | e.subX)
	if t.skips[i] && t.refFrames[i][0] > intraFrame {
		planeSize := t.planeResidualSize(int(t.miSizes[i]), e.plane)
		if pos&(int(e.bSize[planeSize])*4-1) != 0 {
			return 0, 0
		}
	}
	lvl = e.blockLevel(i, e.idx)
	if lvl == 0 {
		lvl = e.blockLevel(i-e.back, e.idx)
		if lvl == 0 {
			return 0, 0
		}
	}
	tx = min(tx, int(e.txSize[e.txs[ti-e.backTx]]))
	switch {
	case tx == 4:
		return 5, lvl
	case e.plane > 0:
		return 7, lvl
	case tx == 8:
		return 8, lvl
	}
	return 14, lvl
}

// filter runs pass 0 (vertical edges) or 1 (horizontal edges) of a plane
// over the 4x4 blocks in luma rows r0 to r1 and columns c0 to c1. Pass 0 may
// run on several sets of rows at once and pass 1 on several sets of
// columns, but pass 1 has to follow pass 0 of the whole neighbourhood.
func (f *edgeFilter) filter(plane, pass, r0, r1, c0, c1 int) {
	t := f.t
	h := t.fh
	subX, subY := t.planeSub(plane)
	e := edgePass{edgeFilter: f, plane: plane, subX: subX, subY: subY, txs: t.lfTxSizes[plane]}
	e.idx = pass
	if plane > 0 {
		e.idx = plane + 1
	}
	r1 = min(r1, (h.frameHeight+3)>>2)
	c1 = min(c1, (h.frameWidth+3)>>2)
	// The vector code filters 8 samples along an edge: two blocks, the second
	// one down or to the right of the first.
	downs, rights := 2, 1
	if pass == 0 {
		e.back, e.backTx = 1<<subX, 1
		e.txSize, e.bSize = &txWidth, &num4x4BlocksWide
		c0 = max(c0, 1<<subX)
	} else {
		downs, rights = 1, 2
		e.back, e.backTx = t.miCols<<subY, t.miCols
		e.txSize, e.bSize = &txHeight, &num4x4BlocksHigh
		r0 = max(r0, 1<<subY)
	}
	sharpness := h.loopFilterSharpness
	for lvl := range e.limits {
		limit := lvl
		if sharpness > 0 {
			limit = min(lvl>>((sharpness+3)>>2), 9-sharpness)
		}
		limit = max(1, limit)
		up := t.bitDepth - 8
		e.limits[lvl] = [3]int16{int16(limit << up), int16((2*(lvl+2) + limit) << up), int16(lvl >> 4 << up)}
	}
	limits := codec.NewDeblockLimits(0, 0, 0, t.bitDepth)
	pb := &t.frame.planes[plane]
	stepRow, stepCol := downs<<subY, rights<<subX
	for row := r0; row < r1; row += stepRow {
		tr := (row >> subY) * t.miCols
		y := row * miSize >> subY
		for col := c0; col < c1; col += stepCol {
			var sizes, levels [2]int
			for k := range 2 {
				r, c, ti := row, col, tr+col>>subX
				if pass == 0 {
					r += k << subY
					ti += k * t.miCols
				} else {
					c += k << subX
					ti += k
				}
				if r >= r1 || c >= c1 {
					break
				}
				tx := int(e.txSize[e.txs[ti]])
				pos := c >> subX
				if pass == 1 {
					pos = r >> subY
				}
				if pos*miSize&(tx-1) == 0 {
					sizes[k], levels[k] = e.edge(r, c, pass, tx, ti)
				}
			}
			at := y*pb.stride + col*miSize>>subX
			for k, size := range &sizes {
				if size == 0 {
					continue
				}
				l := &e.limits[levels[k]]
				limits.Set(k, l[0], l[1], l[2])
				if other := k ^ 1; sizes[other] != size {
					limits.Off(other)
				} else {
					l = &e.limits[levels[other]]
					limits.Set(other, l[0], l[1], l[2])
					sizes[other] = 0
				}
				if pass == 0 {
					codec.DeblockV(pb.pix, at, pb.stride, size, &limits)
				} else {
					codec.DeblockH(pb.pix, at, pb.stride, size, &limits)
				}
			}
		}
	}
}
