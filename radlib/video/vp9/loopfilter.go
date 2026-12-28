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

// filterLimit is how strong an edge is filtered (8.8.4), for samples of the
// frame's bit depth.
type filterLimit struct{ limit, blimit, thresh int32 }

// filterLimits returns the limits by filter level.
func (f *frame) filterLimits() *[64]filterLimit {
	t := new([64]filterLimit)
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
		up := f.bitDepth - 8
		t[lvl] = filterLimit{int32(limit << up), int32((2*(lvl+2) + limit) << up), int32(lvl >> 4 << up)}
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
func (f *frame) filterSuperblock(plane, miRow, miCol int, limits *[64]filterLimit) {
	sx, sy := f.planeSub(plane)
	p := &f.pic.planes[plane]
	// Squares of 8x8 samples are at a time; each belongs to the block at its
	// top left.
	rows, cols := min(miRow+8, f.miRows), min(miCol+8, f.miCols)
	for pass := range 2 {
		sub, last, wide := sx, f.miCols-1, &num8x8BlocksWide
		step, along := 1, p.stride
		if pass == 1 {
			sub, last, wide = sy, f.miRows-1, &num8x8BlocksHigh
			step, along = p.stride, 1
		}
		for r := miRow; r < rows; r += 1 << sy {
			for c := miCol; c < cols; c += 1 << sx {
				m := &f.mis[r*f.miCols+c]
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
				// Across the edge and along it, in units of 8 luma samples.
				at, count := c, min(8, (f.miRows-r)*8>>sy)
				if pass == 1 {
					at, count = r, min(8, (f.miCols-c)*8>>sx)
				}
				inside := m.ref[0] <= intraFrame || !m.skip
				edge := (at & 7) >> sub * 2 // in units of 4 samples
				lim := &limits[lvl&63]
				pos := (r*8>>sy)*p.stride + c*8>>sx
				if at > 0 && (at&(int(wide[size])-1) == 0 || inside && edge&(1<<tx-1) == 0) {
					filter := min(tx, tx16x16)
					if filter == tx4x4 && edge&7 == 0 || filter == tx16x16 && sub == 1 && at == last {
						filter = tx8x8
					}
					filterEdge(p.pix, pos, step, along, count, filter, lim, f.bitDepth)
				}
				if inside && tx == tx4x4 {
					if pass == 1 && sx == 1 && f.miCols&1 != 0 && c == f.miCols-1 {
						continue
					}
					if at+sub > last && sub == 1 {
						continue // outside the frame
					}
					filterEdge(p.pix, pos+4*step, step, along, count, tx4x4, lim, f.bitDepth)
				}
			}
		}
	}
}

func abs32(x int32) int32 {
	m := x >> 31
	return (x ^ m) - m
}

// filterEdge is the sample filtering process (8.8.5) for count samples along
// an edge; pix[pos] is the first q0, pix[pos-step] its p0. size is the
// largest filter that may be used.
func filterEdge(pix []uint16, pos, step, along, count int, size uint8, l *filterLimit, bitDepth int) {
	one := int32(1) << uint(bitDepth-8)
	for ; count > 0; count, pos = count-1, pos+along {
		p3, p2, p1, p0 := int32(pix[pos-4*step]), int32(pix[pos-3*step]), int32(pix[pos-2*step]), int32(pix[pos-step])
		q0, q1, q2, q3 := int32(pix[pos]), int32(pix[pos+step]), int32(pix[pos+2*step]), int32(pix[pos+3*step])
		dp, dq := abs32(p1-p0), abs32(q1-q0)
		if max(dp, dq, abs32(p3-p2), abs32(p2-p1), abs32(q2-q1), abs32(q3-q2)) > l.limit ||
			abs32(p0-q0)*2+abs32(p1-q1)>>1 > l.blimit {
			continue
		}
		if size == tx4x4 || max(dp, dq, abs32(p2-p0), abs32(q2-q0), abs32(p3-p0), abs32(q3-q0)) > one {
			narrowFilter(pix, pos, step, bitDepth, dp > l.thresh || dq > l.thresh)
			continue
		}
		if size == tx16x16 {
			p7, p6, p5, p4 := int32(pix[pos-8*step]), int32(pix[pos-7*step]), int32(pix[pos-6*step]), int32(pix[pos-5*step])
			q4, q5, q6, q7 := int32(pix[pos+4*step]), int32(pix[pos+5*step]), int32(pix[pos+6*step]), int32(pix[pos+7*step])
			if max(abs32(p7-p0), abs32(p6-p0), abs32(p5-p0), abs32(p4-p0),
				abs32(q4-q0), abs32(q5-q0), abs32(q6-q0), abs32(q7-q0)) <= one {
				// Each step moves the window of the sum by one sample.
				s := p7*7 + p6*2 + p5 + p4 + p3 + p2 + p1 + p0 + q0 + 8
				pix[pos-7*step] = uint16(s >> 4)
				s += p5 + q1 - p7 - p6
				pix[pos-6*step] = uint16(s >> 4)
				s += p4 + q2 - p7 - p5
				pix[pos-5*step] = uint16(s >> 4)
				s += p3 + q3 - p7 - p4
				pix[pos-4*step] = uint16(s >> 4)
				s += p2 + q4 - p7 - p3
				pix[pos-3*step] = uint16(s >> 4)
				s += p1 + q5 - p7 - p2
				pix[pos-2*step] = uint16(s >> 4)
				s += p0 + q6 - p7 - p1
				pix[pos-step] = uint16(s >> 4)
				s += q0 + q7 - p7 - p0
				pix[pos] = uint16(s >> 4)
				s += q1 + q7 - p6 - q0
				pix[pos+step] = uint16(s >> 4)
				s += q2 + q7 - p5 - q1
				pix[pos+2*step] = uint16(s >> 4)
				s += q3 + q7 - p4 - q2
				pix[pos+3*step] = uint16(s >> 4)
				s += q4 + q7 - p3 - q3
				pix[pos+4*step] = uint16(s >> 4)
				s += q5 + q7 - p2 - q4
				pix[pos+5*step] = uint16(s >> 4)
				s += q6 + q7 - p1 - q5
				pix[pos+6*step] = uint16(s >> 4)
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

// narrowFilter is the narrow filter process (8.8.5.2).
func narrowFilter(pix []uint16, pos, step, bitDepth int, hev bool) {
	hi := int32(1)<<uint(bitDepth-1) - 1
	lo := -hi - 1
	ps1, ps0 := int32(pix[pos-2*step])+lo, int32(pix[pos-step])+lo
	qs0, qs1 := int32(pix[pos])+lo, int32(pix[pos+step])+lo
	filter := int32(0)
	if hev {
		filter = max(lo, min(hi, ps1-qs1))
	}
	filter = max(lo, min(hi, filter+3*(qs0-ps0)))
	filter1 := min(hi, filter+4) >> 3
	filter2 := min(hi, filter+3) >> 3
	pix[pos] = uint16(max(lo, min(hi, qs0-filter1)) - lo)
	pix[pos-step] = uint16(max(lo, min(hi, ps0+filter2)) - lo)
	if !hev {
		filter = (filter1 + 1) >> 1
		pix[pos+step] = uint16(max(lo, min(hi, qs1-filter)) - lo)
		pix[pos-2*step] = uint16(max(lo, min(hi, ps1+filter)) - lo)
	}
}
