package av1

import "sync"

// The motion field estimation process (7.9), and what it needs of the frames
// before. Nothing of it crosses the rows of 64x64 blocks, so each row of
// superblocks is done when it is read, as soon as those frames are read so far.

// motionFieldState holds the projected motion of the reference frames, by
// 8x8 block. MotionFieldMvs[ref] of the specification is the vector scaled
// to the distance of ref, which is done when it is read.
type motionFieldState struct {
	w8, h8  int
	mvs     []smv
	dist    []int8                                         // the frames that the vector spans, 0 where there is none
	scales  [totalRefsPerFrame][maxFrameDistance + 1]int32 // for each reference frame and dist, see projectionScale
	sources []motionSource
	rows    []sync.Once // by row of superblocks
}

// motionSource is a reference frame whose vectors are projected, the later
// ones over those before.
type motionSource struct {
	read    *readState
	dstSign int
	scales  [totalRefsPerFrame]int32 // for vectors to each frame that it refers to
	dist    [totalRefsPerFrame]int8  // how far that is, 0 if they don't count
}

func (mf *motionFieldState) at(ref, i int) (mv, bool) {
	d := mf.dist[i]
	if d == 0 {
		return mv{}, false
	}
	return projectMv(mf.mvs[i], mf.scales[ref&7][d&maxFrameDistance]), true
}

// projectionScale is the factor of the get MV projection process (7.9.3).
func projectionScale(numerator, denominator int) int32 {
	return int32(clip3(-maxFrameDistance, maxFrameDistance, numerator)) * divMult[min(maxFrameDistance, denominator)]
}

// projectMv is the get MV projection process for a vector as it is stored.
func projectMv(m smv, scale int32) mv {
	var p mv
	for i, v := range m {
		// A vector of 13 bits times 20. Half is rounded away from zero.
		s := int32(v) * scale
		s = (s + 1<<13 + s>>31) >> 14
		p[i] = int(max(-(1<<14)+1, min(1<<14-1, s)))
	}
	return p
}

// project is the project function of the get block position process (7.9.4).
func project(v8, delta, dstSign, max8, maxOff8 int) (int, bool) {
	base8 := (v8 >> 3) << 3
	var offset8 int
	if delta >= 0 {
		offset8 = delta >> (3 + 1 + miSizeLog2)
	} else {
		offset8 = -((-delta) >> (3 + 1 + miSizeLog2))
	}
	v8 += dstSign * offset8
	if v8 < 0 || v8 >= max8 || v8 < base8-maxOff8 || v8 >= base8+8+maxOff8 {
		return v8, false
	}
	return v8, true
}

// prepareMotionField finds the sources of the motion field of a new frame.
func (d *Decoder) prepareMotionField(t *frameState) {
	h, mf := t.fh, &t.motionField
	mf.sources = mf.sources[:0]
	if !h.useRefFrameMvs {
		return
	}
	mf.w8, mf.h8 = t.miCols>>1, t.miRows>>1
	n := mf.w8 * mf.h8 // MiCols and MiRows are even
	mf.mvs = grow(mf.mvs, n)
	mf.dist = grow(mf.dist, n)
	mf.rows = make([]sync.Once, t.sbRows())
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		dist := t.seq.relativeDist(h.orderHint, h.orderHints[ref])
		for i := range mf.scales[ref] {
			mf.scales[ref][i] = projectionScale(dist, i)
		}
	}
	add := func(src, dstSign int) bool {
		ref := &d.ref[h.refFrameIdx[src-lastFrame]]
		if ref.miRows != t.miRows || ref.miCols != t.miCols || ref.frameType == intraOnlyFrame || ref.frameType == keyFrame {
			return false
		}
		refToCur := t.seq.relativeDist(h.orderHints[src], h.orderHint)
		if abs(refToCur) > maxFrameDistance {
			return true
		}
		s := motionSource{read: ref.read, dstSign: dstSign}
		for r := lastFrame; r <= altrefFrame; r++ {
			if dist := t.seq.relativeDist(h.orderHints[src], ref.savedOrderHints[r]); dist > 0 && dist <= maxFrameDistance {
				s.dist[r] = int8(dist)
				s.scales[r] = projectionScale(refToCur*dstSign, dist)
			}
		}
		mf.sources = append(mf.sources, s)
		return true
	}
	if d.ref[h.refFrameIdx[0]].savedOrderHints[altrefFrame] != h.orderHints[goldenFrame] {
		add(lastFrame, -1)
	}
	left := mfmvStackSize - 2
	for _, src := range [3]int{bwdrefFrame, altref2Frame, altrefFrame} {
		if t.seq.relativeDist(h.orderHints[src], h.orderHint) > 0 && left >= 0 && add(src, 1) {
			left--
		}
	}
	if left >= 0 {
		add(last2Frame, -1)
	}
}

// projectRow makes the motion field of a row of superblocks, unless another
// tile has done it.
func (t *frameState) projectRow(row int) {
	mf := &t.motionField
	mf.rows[row].Do(func() {
		n8 := t.sbSize4() >> 1
		from, to := row*n8, min((row+1)*n8, mf.h8)
		clear(mf.dist[from*mf.w8 : to*mf.w8])
		for i := range mf.sources {
			s := &mf.sources[i]
			s.read.waitRow(row)
			for y8 := from; y8 < to; y8++ {
				mf.project(s, y8)
			}
		}
	})
}

// project is the projection process (7.9.2) for a row of 8x8 blocks.
func (mf *motionFieldState) project(s *motionSource, y8 int) {
	refs := s.read.refFrames[y8*mf.w8:][:mf.w8]
	mvs := s.read.mvs[y8*mf.w8:][:len(refs)]
	for x8, r := range refs {
		if r <= intraFrame || s.dist[r&7] == 0 {
			continue
		}
		m := mvs[x8]
		proj := projectMv(m, s.scales[r&7])
		posY8, ok := project(y8, proj[0], s.dstSign, mf.h8, maxOffsetHeight)
		if !ok {
			continue
		}
		posX8, ok := project(x8, proj[1], s.dstSign, mf.w8, maxOffsetWidth)
		if !ok {
			continue
		}
		mf.mvs[posY8*mf.w8+posX8] = m
		mf.dist[posY8*mf.w8+posX8] = s.dist[r&7]
	}
}

// storeMotion is the motion field motion vector storage process (7.19) for a
// row of superblocks of the tile. Only the vectors that the projection reads
// are kept: those of the bottom right 4x4 block of each 8x8 block.
func (t *tileState) storeMotion(miRow int) {
	out := t.read
	w8 := t.miCols >> 1
	for y8 := miRow >> 1; y8 < min(miRow+t.sbSize4(), t.miRowEnd)>>1; y8++ {
		base := (2*y8+1)*t.miCols + 1
		for x8 := t.miColStart >> 1; x8 < t.miColEnd>>1; x8++ {
			i := base + 2*x8
			ref, m := int8(none), smv{}
			for list, r := range t.refFrames[i] {
				if r <= intraFrame || !out.before[r&7] {
					continue
				}
				v := t.mvs[i][list]
				if abs(int(v[0])) <= refmvsLimit && abs(int(v[1])) <= refmvsLimit {
					ref, m = r, v
				}
			}
			out.refFrames[y8*w8+x8] = ref
			out.mvs[y8*w8+x8] = m
		}
	}
}
