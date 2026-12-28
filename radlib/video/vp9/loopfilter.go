package vp9

import (
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// loopFilter is the loop filter process (8.8) for the whole frame.
//
// A superblock is filtered after the one to its left and the one above to its
// right, so rows can be filtered at once, each two superblocks behind the one
// above.
func (f *frame) loopFilter() {
	rows, cols := (f.miRows+7)>>3, (f.miCols+7)>>3
	limits := f.filterLimits()
	progress := make([]codec.Progress, rows)
	job := codec.NewJob()
	var next atomic.Int32
	none := func() struct{} { return struct{}{} }
	codec.Parallel(f.threads, min(f.threads, rows), none, func(struct{}) {}, func(int, struct{}) {
		job.Run(func() {
			for {
				r := int(next.Add(1)) - 1
				if r >= rows {
					return
				}
				for c := range cols {
					if r > 0 {
						job.Wait(&progress[r-1], min(c+2, cols))
					}
					for plane := range 3 {
						f.filterSuperblock(plane, 8*r, 8*c, limits)
					}
					job.Done(&progress[r], c+1)
				}
			}
		})
	})
	if failure := job.Failure(); failure != nil {
		panic(failure)
	}
}

// filterLimits returns how strong edges are filtered by filter level (8.8.4).
func (f *frame) filterLimits() *[64]codec.DeblockLimits {
	t := new([64]codec.DeblockLimits)
	sharpness := int(f.hdr.LoopFilter.Sharpness)
	shift := 0
	if sharpness > 4 {
		shift = 2
	} else if sharpness > 0 {
		shift = 1
	}
	for lvl := range t {
		limit := lvl >> shift
		if sharpness > 0 {
			limit = min(limit, 9-sharpness)
		}
		limit = max(1, limit)
		t[lvl] = codec.NewDeblockLimits(limit, 2*(lvl+2)+limit, lvl>>4, f.bitDepth)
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

// filterSuperblock is the superblock loop filter process (8.8.2) for both
// passes of a plane.
func (f *frame) filterSuperblock(plane, miRow, miCol int, limits *[64]codec.DeblockLimits) {
	sx, sy := f.planeSub(plane)
	p := &f.pic.planes[plane]
	// Squares of 8x8 samples are at a time; each belongs to the block at its
	// top left. At the bottom and the right they may go on outside the frame,
	// into samples that nothing uses.
	rows, cols := min(miRow+8, f.miRows), min(miCol+8, f.miCols)
	for pass := range 2 {
		sub, last, wide := sx, f.miCols-1, &num8x8BlocksWide
		filter, inner := codec.DeblockV, 4
		if pass == 1 {
			sub, last, wide = sy, f.miRows-1, &num8x8BlocksHigh
			filter, inner = codec.DeblockH, 4*p.stride
		}
		for r := miRow; r < rows; r += 1 << sy {
			row := f.mis[r*f.miCols:][:f.miCols]
			for c := miCol; c < cols; c += 1 << sx {
				m := &row[c]
				lvl := f.level(m)
				if lvl == 0 {
					continue
				}
				size, tx := m.size, m.tx
				if plane > 0 {
					tx = f.uvTxSize(size, tx)
				}
				if sub != 0 {
					size = max(size, block16x16)
				}
				at := c
				if pass == 1 {
					at = r
				}
				inside := m.ref[0] <= intraFrame || !m.skip
				edge := (at & 7) >> sub * 2 // in units of 4 samples
				pos := (r*8>>sy)*p.stride + c*8>>sx
				if at > 0 && (at&(int(wide[size])-1) == 0 || inside && edge&(1<<tx-1) == 0) {
					taps := 4 << min(tx, tx16x16)
					if taps == 4 && edge&7 == 0 || taps == 16 && sub == 1 && at == last {
						taps = 8
					}
					filter(p.pix, pos, p.stride, taps, &limits[lvl&63])
				}
				if !inside || tx != tx4x4 || sub == 1 && at == last {
					continue
				}
				if pass == 1 && sx == 1 && c == f.miCols-1 {
					continue // the specification leaves this one out
				}
				filter(p.pix, pos+inner, p.stride, 4, &limits[lvl&63])
			}
		}
	}
}
