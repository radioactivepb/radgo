package vp9

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// rowFilter is what the loop filter process (8.8) of a frame needs.
//
// The rows of superblocks are filtered soon after they are rebuilt, as long as
// they are in the caches, but not before intra prediction has used the samples
// at their end for the next row. A superblock is filtered after the one to its
// left and the one above to its right, so rows can be filtered at once, each two
// superblocks behind the one above.
type rowFilter struct {
	steps    codec.RowSteps
	limits   *edgeLimits // nil without a filter
	depth    codec.EdgeDepth
	progress []codec.Progress // by row of superblocks
}

// prepareFilter sets f.filter for rows that are rebuilt by tiles columns.
func (f *frame) prepareFilter(columns int) {
	rows := (f.miRows + 7) >> 3
	l := &f.filter
	l.steps.Reset(rows, columns)
	l.limits, l.progress = nil, nil
	if f.hdr.LoopFilter.Level != 0 {
		l.limits, l.depth = f.filterLimits(), codec.NewEdgeDepth(f.bitDepth)
		l.progress = make([]codec.Progress, rows)
	}
}

// rebuilt is called when a tile's part of a row of superblocks is rebuilt. It
// filters the rows that can be filtered now.
func (f *frame) rebuilt(row int, edges *superblockEdges) {
	f.filter.steps.Finish(row)
	for {
		row, ok := f.filter.steps.Next(1)
		if !ok {
			return
		}
		if f.filter.limits != nil {
			f.filterRow(row, edges)
		}
		f.job.Count(&f.result.rows)
	}
}

func (f *frame) filterRow(r int, edges *superblockEdges) {
	l := &f.filter
	cols := (f.miCols + 7) >> 3
	for c := range cols {
		if r > 0 {
			f.job.Wait(&l.progress[r-1], min(c+2, cols))
		}
		for plane := range 3 {
			f.findEdges(edges, plane, 8*r, 8*c, l.limits)
			f.filterEdges(edges, plane, 8*r, 8*c, &l.depth)
		}
		f.job.Done(&l.progress[r], c+1)
	}
}

// waitRow waits until the samples of a plane are final down to row y, or to
// its end.
func (r *reference) waitRow(y, subY int) {
	// The filter of the next superblocks changes up to 8 rows above them.
	rows := min((y+8)<<subY>>6+1, (r.height+63)>>6)
	if !r.frame.job.Reached(&r.frame.rows, rows) {
		panic(decodeError{errReference})
	}
}

var errReference = invalid("a reference frame could not be decoded")

// edgeLimits are the edges by filter level and width: 1 for the filter of 4
// samples on each side that changes 2 of them, then those of 8 and 16.
type edgeLimits [64][4]codec.Edge

// filterLimits returns how strong edges are filtered (8.8.4).
func (f *frame) filterLimits() *edgeLimits {
	t := new(edgeLimits)
	sharpness := int(f.hdr.LoopFilter.Sharpness)
	shift := 0
	if sharpness > 4 {
		shift = 2
	} else if sharpness > 0 {
		shift = 1
	}
	more := f.bitDepth - 8
	for lvl := 1; lvl < len(t); lvl++ { // there is no filter at level 0
		limit := lvl >> shift
		if sharpness > 0 {
			limit = min(limit, 9-sharpness)
		}
		limit = max(1, limit)
		for width := 1; width < 4; width++ {
			t[lvl][width] = codec.NewEdge(width, limit<<more, (2*(lvl+2)+limit)<<more, lvl>>4<<more)
		}
	}
	return t
}

// level is the filter level of a block.
func (f *frame) level(m *modeInfo) uint8 {
	mode := 0
	if m.mode >= nearestMV && m.mode != zeroMV {
		mode = 1
	}
	return f.levels[m.seg&7][m.ref[0]&3][mode]
}

// superblockEdges are the edges of a plane of a superblock: first the vertical
// ones by column, then the horizontal ones by row. Both are 4 samples apart and
// in pieces of 4 samples.
type superblockEdges [2][16][16]codec.Edge

// findEdges is the part of the superblock loop filter process (8.8.2) that
// chooses the filters.
func (f *frame) findEdges(edges *superblockEdges, plane, miRow, miCol int, limits *edgeLimits) {
	sx, sy := f.planeSub(plane)
	// At the bottom and the right, squares of 8x8 samples may go on outside the
	// frame, into samples that nothing uses.
	rows, cols := min(miRow+8, f.miRows), min(miCol+8, f.miCols)
	for r := miRow; r < rows; r += 1 << sy {
		row := f.mis[r*f.miCols:][:f.miCols]
		w := 0
		for c := miCol; c < cols; c += w {
			// A block starts at a multiple of its size. Of those that are
			// smaller than 8x8 samples of the plane the first counts.
			m := &row[c]
			w = max(int(num8x8BlocksWide[m.size]), 1<<sx)
			h := max(int(num8x8BlocksHigh[m.size]), 1<<sy)
			if r&(h-1) != 0 {
				continue // it is done already
			}
			limit := &limits[f.level(m)&63]
			if limit[1] == 0 {
				continue
			}
			tx := int(m.tx)
			if plane > 0 {
				tx = int(f.uvTxSize(m.size, m.tx))
			}
			inside := m.ref[0] <= intraFrame || !m.skip
			right, bottom := min(c+w, cols), min(r+h, rows)
			vertical := blockEdges{edges: &edges[0], at: c, end: right, last: f.miCols - 1, sub: sx}
			vertical.add(limit, tx, inside, r, bottom, bottom, sy)
			// The specification leaves out the edges between the transform
			// blocks of 4 samples in the last column of chroma.
			inner := right
			if sx == 1 && right == f.miCols && f.miCols&1 != 0 {
				inner = f.miCols - 1
			}
			horizontal := blockEdges{edges: &edges[1], at: r, end: bottom, last: f.miRows - 1, sub: sy}
			horizontal.add(limit, tx, inside, c, right, inner, sx)
		}
	}
}

// blockEdges are the edges of one direction in a block, which goes from at to
// end across them, in units of 8 luma samples. last is where the frame ends.
type blockEdges struct {
	edges         *[16][16]codec.Edge
	at, end, last int
	sub           int // 1 if the plane has half the samples in that direction
}

// add sets the edges of a block with transform size tx, and inside of it too if
// there are any. Along the edges it goes from from to to, but for those
// between transform blocks of 4 samples to inner.
func (b *blockEdges) add(limit *[4]codec.Edge, tx int, inside bool, from, to, inner, sub int) {
	// In units of 4 samples of the plane, in the superblock.
	first := (from & 7) >> sub * 2
	n, short := (to-from+sub)>>sub*2, (inner-from+sub)>>sub*2
	edge := (b.at & 7) >> b.sub * 2
	end := edge + (b.end-b.at+b.sub)>>b.sub*2
	for start := edge; edge < end; edge += 1 << tx {
		at := b.at + (edge-start)>>1<<b.sub
		width, n := 1+min(tx, tx16x16), n
		switch {
		case edge&1 != 0:
			if b.sub == 1 && at == b.last {
				return
			}
			n = short
		case at == 0:
			width = 0
		case width == 1 && edge&7 == 0 || width == 3 && b.sub == 1 && at == b.last:
			width = 2
		}
		if width > 0 && n > 0 {
			e := b.edges[edge&15][first&15:][:n]
			for i := range e {
				e[i] = limit[width&3]
			}
		}
		if !inside {
			return
		}
	}
}

// filterEdges filters the edges that findEdges found, and forgets them.
func (f *frame) filterEdges(edges *superblockEdges, plane, miRow, miCol int, depth *codec.EdgeDepth) {
	sx, sy := f.planeSub(plane)
	p := &f.pic.planes[plane]
	pos := miRow*8>>sy*p.stride + miCol*8>>sx
	for i := range 16 >> sx {
		codec.VP9Edges.Left(p.pix, pos+4*i, p.stride, edges[0][i][:16>>sy], depth)
	}
	for i := range 16 >> sy {
		codec.VP9Edges.Above(p.pix, pos+4*i*p.stride, p.stride, edges[1][i][:16>>sx], depth)
	}
	*edges = superblockEdges{}
}
