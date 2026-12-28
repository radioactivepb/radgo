package vp8

import (
	"git.radon.win/radon/radgo/radlib/internal/vp8data"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// mv is a motion vector, in quarters of a luma sample.
type mv struct{ x, y int16 }

// mbInfo is what is known of a macroblock before its coefficients.
type mbInfo struct {
	mode, uvMode uint8
	ref          uint8
	segment      uint8
	split        uint8 // the index of partitions with splitMV
	empty        bool  // it has no coefficients
	mv           mv    // with splitMV that of the last block
}

// The macroblocks have a column to the left of the frame and a row above it,
// which stay zero: they are intra predicted with DC.

// mb is the index of the macroblock at a column and row.
func (f *frame) mb(col, row int) int { return (row+1)*f.mbStride + col + 1 }

// readModes reads the modes and vectors of all macroblocks, the rest of the
// first partition.
func (f *frame) readModes(segmentMap []uint8) {
	h := &f.hdr
	b := h.modes
	for row := range f.mbRows {
		at := f.mb(0, row)
		for col := range f.mbCols {
			m := &f.mbs[at+col]
			*m = mbInfo{}
			segment := &segmentMap[row*f.mbCols+col]
			if h.segments.updateMap {
				*segment = uint8(b.Tree(segmentTree[:], h.segments.probs[:]))
			} else if h.key {
				*segment = 0
			}
			m.segment = *segment & 3
			if h.skipping {
				m.empty = b.Read(h.skipProb) != 0
			}
			switch {
			case h.key:
				f.readKeyModes(&b, m, at+col)
			case b.Read(h.interProb) != 0:
				f.readVectors(&b, m, at+col, col, row)
			default:
				m.mode = uint8(b.Tree(modeTree[:], h.probs.mode[:]))
				if m.mode == bPred {
					modes := &f.blockModes[at+col]
					for i := range modes {
						modes[i] = uint8(b.Tree(blockModeTree[:], blockModeProbs[:]))
					}
				}
				m.uvMode = uint8(b.Tree(uvModeTree[:], h.probs.uvMode[:]))
			}
		}
	}
	h.modes = codec.BoolDecoder{}
}

// readKeyModes reads the modes of a macroblock of a key frame.
func (f *frame) readKeyModes(b *codec.BoolDecoder, m *mbInfo, at int) {
	m.mode = uint8(b.Tree(keyModeTree[:], keyModeProbs[:]))
	if m.mode == bPred {
		modes := &f.blockModes[at]
		above, left := f.modesOf(at-f.mbStride), f.modesOf(at-1)
		for i := range modes {
			a, l := above[(i+12)&15], left[(i+3)&15]
			if i >= 4 {
				a = modes[i-4]
			}
			if i&3 != 0 {
				l = modes[i-1]
			}
			modes[i] = uint8(b.Tree(blockModeTree[:], vp8data.BlockModes[a][l][:]))
		}
	}
	m.uvMode = uint8(b.Tree(uvModeTree[:], keyUVModeProbs[:]))
}

// modesOf returns the modes of the blocks of a macroblock.
func (f *frame) modesOf(at int) (modes [16]uint8) {
	m := &f.mbs[at]
	if m.mode == bPred {
		return f.blockModes[at]
	}
	for i := range modes {
		modes[i] = blockMode[m.mode]
	}
	return
}

// readVectors reads the reference frame, the mode and the vectors of a
// macroblock (sections 16.2 to 16.4).
func (f *frame) readVectors(b *codec.BoolDecoder, m *mbInfo, at, col, row int) {
	h := &f.hdr
	m.ref = lastFrame
	if b.Read(h.lastProb) != 0 {
		m.ref = goldenFrame + uint8(b.Read(h.goldProb))
	}

	// The vectors of the neighbors, and how much each weighs: that of none,
	// then the nearest and the near one.
	var near [4]mv
	var weights [4]int
	n := 0
	aboveMB, leftMB, cornerMB := &f.mbs[at-f.mbStride], &f.mbs[at-1], &f.mbs[at-f.mbStride-1]
	for i, o := range [3]*mbInfo{aboveMB, leftMB, cornerMB} {
		weight := 2 - i>>1
		switch {
		case o.ref == intraFrame:
		case o.mv == mv{}:
			weights[0] += weight
		default:
			v := o.mv
			if h.signBias[o.ref&3] != h.signBias[m.ref&3] {
				v = mv{-v.x, -v.y}
			}
			if n == 0 || v != near[n] {
				n++
				near[n] = v
			}
			weights[n] += weight
		}
	}
	if weights[3] > 0 && near[3] == near[1] {
		weights[1]++
	}
	count := func(o *mbInfo) int {
		if o.mode == splitMV {
			return 1
		}
		return 0
	}
	weights[3] = (count(aboveMB)+count(leftMB))*2 + count(cornerMB)
	if weights[2] > weights[1] {
		weights[1], weights[2] = weights[2], weights[1]
		near[1], near[2] = near[2], near[1]
	}
	if weights[1] >= weights[0] {
		near[0] = near[1]
	}

	// Vectors that are taken over may go one macroblock and some samples
	// beyond the frame.
	clamp := func(v mv) mv {
		clip := func(v int16, at, n int) int16 {
			return int16(max(-(at+1)<<6, min((n-at)<<6, int(v))))
		}
		return mv{clip(v.x, col, f.mbCols), clip(v.y, row, f.mbRows)}
	}
	best := clamp(near[0])

	var probs [4]uint8
	for i := range probs {
		probs[i] = mvModeProbs[weights[i]][i]
	}
	m.mode = uint8(b.Tree(mvModeTree[:], probs[:]))
	switch m.mode {
	case nearestMV:
		m.mv = clamp(near[1])
	case nearMV:
		m.mv = clamp(near[2])
	case newMV:
		m.mv = f.readVector(b, best)
	case splitMV:
		m.split = uint8(b.Tree(splitTree[:], splitProbs[:]))
		f.readSplit(b, m, at, best)
	}
}

// readSplit reads the vectors of the parts of a macroblock.
func (f *frame) readSplit(b *codec.BoolDecoder, m *mbInfo, at int, best mv) {
	mvs := &f.vectors[at]
	above, left := f.vectorsOf(at-f.mbStride), f.vectorsOf(at-1)
	p := &partitions[m.split&3]
	for part := range p.n {
		first := 0
		for int(p.part[first]) != part {
			first++
		}
		a, l := above[(first+12)&15], left[(first+3)&15]
		if first >= 4 {
			a = mvs[first-4]
		}
		if first&3 != 0 {
			l = mvs[first-1]
		}
		ctx := 0
		switch {
		case a == l && a == mv{}:
			ctx = 4
		case a == l:
			ctx = 3
		case a == mv{}:
			ctx = 2
		case l == mv{}:
			ctx = 1
		}
		var v mv
		switch b.Tree(blockMvTree[:], blockMvProbs[ctx][:]) {
		case left4x4:
			v = l
		case above4x4:
			v = a
		case new4x4:
			v = f.readVector(b, best)
		}
		for i := first; i < 16; i++ {
			if int(p.part[i]) == part {
				mvs[i] = v
			}
		}
	}
	m.mv = mvs[15]
}

// vectorsOf returns the vectors of the blocks of a macroblock.
func (f *frame) vectorsOf(at int) (mvs [16]mv) {
	m := &f.mbs[at]
	if m.mode == splitMV {
		return f.vectors[at]
	}
	for i := range mvs {
		mvs[i] = m.mv
	}
	return
}

// readVector reads a vector as its difference to another one (section 17).
func (f *frame) readVector(b *codec.BoolDecoder, from mv) mv {
	p := &f.hdr.probs.mv
	y := readComponent(b, &p[0])
	x := readComponent(b, &p[1])
	return mv{from.x + x, from.y + y}
}

func readComponent(b *codec.BoolDecoder, p *[mvProbs]uint8) int16 {
	v := 0
	if b.Read(p[mvLong]) != 0 {
		for i := range 3 {
			v += b.Read(p[mvBits+i]) << i
		}
		for i := longBits - 1; i > 3; i-- {
			v += b.Read(p[mvBits+i]) << i
		}
		// A long one has 8 at least, so this bit may be known.
		if v&0xfff0 == 0 || b.Read(p[mvBits+3]) != 0 {
			v += 8
		}
	} else {
		v = b.Tree(smallMvTree[:], p[mvShort:mvBits])
	}
	if v != 0 && b.Read(p[mvSign]) != 0 {
		v = -v
	}
	return int16(v)
}
