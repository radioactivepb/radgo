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
	plane, idx, subX, subY int
	rows, cols             int                              // of 4x4 blocks in the plane
	edges                  [3][maxLoopFilter + 1]codec.Edge // by width and level
	depth                  codec.EdgeDepth
	filter                 codec.EdgeFilter
}

// pass prepares pass 0 (vertical edges) or 1 (horizontal edges) of a plane.
func (f *edgeFilter) pass(plane, pass int) *edgePass {
	h := f.t.fh
	subX, subY := f.t.planeSub(plane)
	e := &edgePass{edgeFilter: f, plane: plane, idx: pass, subX: subX, subY: subY, filter: codec.AV1Luma}
	if plane > 0 {
		e.idx = plane + 1
		e.filter = codec.AV1Chroma
	}
	e.rows = ((h.frameHeight+3)>>2 + subY) >> subY
	e.cols = ((h.frameWidth+3)>>2 + subX) >> subX
	e.depth = codec.NewEdgeDepth(f.t.bitDepth)
	up := f.t.bitDepth - 8
	sharpness := h.loopFilterSharpness
	for lvl := 1; lvl <= maxLoopFilter; lvl++ {
		limit := lvl
		if sharpness > 0 {
			limit = min(lvl>>((sharpness+3)>>2), 9-sharpness)
		}
		limit = max(1, limit)
		for i := range e.edges {
			width := i + 1
			if plane > 0 {
				width = min(width, 2)
			}
			e.edges[i][lvl] = codec.NewEdge(width, limit<<up, (2*(lvl+2)+limit)<<up, lvl>>4<<up)
		}
	}
	return e
}

// edge is the edge between two transform blocks of these filter levels and
// sizes across the edge, in units of 4 samples.
func (e *edgePass) edge(lvl, before, size, sizeBefore uint8) codec.Edge {
	if lvl == 0 {
		lvl = before
	}
	return e.edges[min(size, sizeBefore, 4)>>1][lvl&maxLoopFilter]
}

// inner reports whether the block at i of the mode info has no edges inside,
// because nothing was added to what was predicted.
func (t *frameState) inner(i int) bool { return t.skips[i] && t.refFrames[i][0] > intraFrame }

// left filters the vertical edges in rows r0 to r1, which are in units of 4
// samples of the plane. Sets of rows can be filtered at once.
func (e *edgePass) left(r0, r1 int, s *filterScratch) {
	const group = codec.EdgeGroup
	t := e.t
	pb := &t.frame.planes[e.plane]
	r1 = min(r1, e.rows)
	s.edges = grow(s.edges, group*e.cols)
	for r := r0; r < r1; r += group {
		clear(s.edges)
		for k := range min(group, r1-r) {
			txs := t.lfTxSizes[e.plane][(r+k)*t.miCols:][:e.cols]
			mi := ((r+k)<<e.subY | e.subY) * t.miCols
			before, sizeBefore := uint8(0), uint8(0)
			for c := 0; c < len(txs); {
				size := uint8(txWidth[txs[c]] >> 2)
				i := mi + c<<e.subX | e.subX
				lvl := uint8(e.blockLevel(i, e.idx))
				if c > 0 && lvl|before != 0 && !(t.inner(i) &&
					c&(int(num4x4BlocksWide[t.planeResidualSize(int(t.miSizes[i]), e.plane)])-1) != 0) {
					s.edges[c*group+k] = e.edge(lvl, before, size, sizeBefore)
				}
				before, sizeBefore = lvl, size
				c += int(size)
			}
		}
		at := r * 4 * pb.stride
		for c := 1; c < e.cols; c++ {
			e.filter.Left(pb.pix, at+4*c, pb.stride, s.edges[c*group:][:group], &e.depth)
		}
	}
}

// above filters the horizontal edges in columns c0 to c1, from the top down.
// Sets of columns that start at a multiple of a group of edges can be filtered
// at once, once the vertical edges around them are.
func (e *edgePass) above(r0, r1, c0, c1 int, s *filterScratch) {
	t := e.t
	pb := &t.frame.planes[e.plane]
	r1, c1 = min(r1, e.rows), min(c1, e.cols)
	if c0 >= c1 {
		return
	}
	// What is above each column: the filter level and the height.
	before, sizeBefore := s.above[0][:c1-c0], s.above[1][:c1-c0]
	edges := s.row[:(c1-c0+codec.EdgeGroup-1)&^(codec.EdgeGroup-1)]
	for r := max(0, r0-1); r < r1; r++ {
		clear(edges)
		any := false
		txs := t.lfTxSizes[e.plane][r*t.miCols:][:c1]
		mi := (r<<e.subY | e.subY) * t.miCols
		for c := c0; c < c1; {
			tx := txs[c]
			size := uint8(txHeight[tx] >> 2)
			end := min(c1, (c|(int(txWidth[tx]>>2)-1))+1)
			first, last := r&(int(size)-1) == 0, r+1 == r1 || (r+1)&(int(size)-1) == 0 || r < r0
			if !first && !last {
				c = end
				continue
			}
			i := mi + c<<e.subX | e.subX
			lvl := uint8(e.blockLevel(i, e.idx))
			if first && r > 0 && r >= r0 && !(t.inner(i) &&
				r&(int(num4x4BlocksHigh[t.planeResidualSize(int(t.miSizes[i]), e.plane)])-1) != 0) {
				for k := c; k < end; k++ {
					if lvl|before[k-c0] != 0 {
						edges[k-c0] = e.edge(lvl, before[k-c0], size, sizeBefore[k-c0])
						any = true
					}
				}
			}
			for k := c; k < end; k++ {
				before[k-c0], sizeBefore[k-c0] = lvl, size
			}
			c = end
		}
		if any {
			e.filter.Above(pb.pix, r*4*pb.stride+4*c0, pb.stride, edges, &e.depth)
		}
	}
}
