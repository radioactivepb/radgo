package vp8

import (
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// setLevels makes the table of filter levels (section 9.3 and 9.6).
func (f *frame) setLevels() {
	h := &f.hdr
	clip := func(v int) uint8 { return uint8(max(0, min(63, v))) }
	for segment := range f.levels {
		level := h.filter.level
		if h.segments.enabled {
			level = h.segments.level[segment]
			if !h.segments.absolute {
				level += h.filter.level
			}
		}
		level = int(clip(level))
		for ref := range f.levels[segment] {
			for class := range f.levels[segment][ref] {
				v := level
				if h.filter.deltaEnabled {
					v += h.filter.refDeltas[ref]
					if ref != intraFrame || class == 0 {
						v += h.filter.modeDeltas[class]
					}
				}
				f.levels[segment][ref][class] = clip(v)
			}
		}
	}
}

// level is the filter level of a macroblock.
func (f *frame) level(m *mbInfo) uint8 {
	class := 2 // the index of its delta
	switch m.mode {
	case bPred:
		class = 0
	case zeroMV:
		class = 1
	case splitMV:
		class = 3
	}
	return f.levels[m.segment&3][m.ref&3][class]
}

// edgeLimits are how strong the edges between macroblocks and those inside
// them are filtered.
type edgeLimits struct{ outer, inner codec.DeblockLimits }

// setLimits makes the table of limits by filter level (section 15.2 to 15.4).
func (f *frame) setLimits() *[64]edgeLimits {
	h := &f.hdr
	t := new([64]edgeLimits)
	sharpness := h.filter.sharpness
	for level := range t {
		limit := level
		if sharpness > 0 {
			limit >>= 1
			if sharpness > 4 {
				limit >>= 1
			}
			limit = min(limit, 9-sharpness)
		}
		limit = max(1, limit)
		outer, inner := 2*(level+2)+limit, 2*level+limit
		variance := 0
		switch {
		case level >= 40:
			variance = 2
		case level >= 15:
			variance = 1
		}
		if !h.key && level >= 20 {
			variance++
		}
		if h.filter.simple {
			// The simple filter is the narrow one where everything counts as
			// of high variance.
			limit, variance = 255, -1
		}
		t[level].outer = codec.NewDeblockLimits(limit, outer, variance, 8)
		t[level].inner = codec.NewDeblockLimits(limit, inner, variance, 8)
	}
	return t
}

// loopFilter filters the whole frame. A macroblock is filtered after the one
// to its left and the one above to its right, so rows can be filtered at
// once, each two macroblocks behind the one above.
func (f *frame) loopFilter() {
	limits := f.setLimits()
	progress := make([]codec.Progress, f.mbRows)
	job := codec.NewJob()
	var next atomic.Int32
	none := func() struct{} { return struct{}{} }
	codec.Parallel(f.threads, min(f.threads, f.mbRows), none, func(struct{}) {}, func(int, struct{}) {
		job.Run(func() {
			for {
				row := int(next.Add(1)) - 1
				if row >= f.mbRows {
					return
				}
				const step = 4 // macroblocks at a time
				for col := 0; col < f.mbCols; col += step {
					end := min(col+step, f.mbCols)
					if row > 0 {
						job.Wait(&progress[row-1], min(end+1, f.mbCols))
					}
					for c := col; c < end; c++ {
						f.filterMacroblock(c, row, limits)
					}
					job.Done(&progress[row], end)
				}
			}
		})
	})
	if failure := job.Failure(); failure != nil {
		panic(failure)
	}
}

func (f *frame) filterMacroblock(col, row int, limits *[64]edgeLimits) {
	m := &f.mbs[f.mb(col, row)]
	level := f.level(m)
	if level == 0 {
		return
	}
	l := &limits[level&63]
	inner := !m.empty || m.mode == bPred || m.mode == splitMV
	planes, size := 3, 6
	if f.hdr.filter.simple {
		planes, size = 1, 4
	}
	for i := range planes {
		p := &f.pic.planes[i]
		width := 16
		if i > 0 {
			width = 8
		}
		at := p.at(col*width, row*width)
		for along := 0; along < width; along += 8 {
			pos := at + along*p.stride
			if col > 0 {
				codec.DeblockV(p.pix, pos, p.stride, size, &l.outer)
			}
			if inner {
				for x := 4; x < width; x += 4 {
					codec.DeblockV(p.pix, pos+x, p.stride, 4, &l.inner)
				}
			}
		}
		for along := 0; along < width; along += 8 {
			pos := at + along
			if row > 0 {
				codec.DeblockH(p.pix, pos, p.stride, size, &l.outer)
			}
			if inner {
				for y := 4; y < width; y += 4 {
					codec.DeblockH(p.pix, pos+y*p.stride, p.stride, 4, &l.inner)
				}
			}
		}
	}
}
