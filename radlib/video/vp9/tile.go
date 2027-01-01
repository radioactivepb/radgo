package vp9

import (
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
	hdr "git.radon.win/radon/radgo/radlib/video/internal/vp9"
)

// tileReader is the first step of decoding: it reads the symbols of a tile.
type tileReader struct {
	*frame
	b                    codec.BoolDecoder
	probs                *probTables
	counts               counters
	counting             bool
	miColStart, miColEnd int
	out                  *sbRow

	leftNonzero   [3][16]uint8
	leftPartition [8]uint8
	leftSegPred   [8]uint8
	leftModes     [16]uint8 // sub_modes at the right of the blocks to the left

	// The current block.
	miRow, miCol    int
	size            int
	above, left     *modeInfo // nil when not available
	blk             blockRec
	seg             int
	subMvs          [2][4]mv // BlockMvs
	nearest, near   [2]mv
	best            [2]mv
	refList         [2]mv
	refCount        int
	tokenCache      [1024]uint8
	segFeatures     uint8
	leftIntra       bool
	aboveIntra      bool
	leftSingle      bool
	aboveSingle     bool
	leftRef         [2]int8
	aboveRef        [2]int8
	foundContext    int // of findMvRefs
	modeContext     int
	dequant         *[2][2]int32 // of the segment: by plane > 0, then DC and AC
	width8, height8 int          // of the block, in units of 8 samples
}

// start prepares the reader for a tile.
func (t *tileReader) start(data []byte, miColStart, miColEnd int) {
	t.miColStart, t.miColEnd = miColStart, miColEnd
	if err := initBool(&t.b, data); err != nil {
		panic(decodeError{err})
	}
}

// readRow reads the row of superblocks at miRow of the tile.
func (t *tileReader) readRow(miRow int, r *sbRow) {
	r.reset()
	r.miRow, r.miCol, r.miColEnd = miRow, t.miColStart, t.miColEnd
	t.out = r
	t.leftNonzero = [3][16]uint8{}
	t.leftPartition = [8]uint8{}
	t.leftSegPred = [8]uint8{}
	t.leftModes = [16]uint8{}
	for c := t.miColStart; c < t.miColEnd; c += 8 {
		t.partition(miRow, c, block64x64)
		r.sbEnd = append(r.sbEnd, int32(len(r.blocks)))
	}
}

// partition is decode_partition.
func (t *tileReader) partition(r, c, bsize int) {
	if r >= t.miRows || c >= t.miCols {
		return
	}
	num8x8 := int(num8x8BlocksWide[bsize])
	half := num8x8 >> 1
	hasRows := r+half < t.miRows
	hasCols := c+half < t.miCols

	above, left := uint8(0), uint8(0)
	aboveCtx, leftCtx := t.abovePartition[c:c+num8x8], t.leftPartition[r&7:r&7+num8x8]
	for i, v := range aboveCtx {
		above |= v
		left |= leftCtx[i]
	}
	bsl := miWidthLog2[bsize]
	offset := 3 - bsl
	ctx := bsl*4 + (left>>offset&1)*2 + above>>offset&1
	probs := &t.probs.partition[ctx]
	if t.intra {
		probs = &kfPartitionProbs[ctx]
	}
	var part int
	switch {
	case hasRows && hasCols:
		part = t.b.Tree(partitionTree[:], probs[:])
	case hasCols:
		part = partitionHorz
		if t.b.Read(probs[1]) != 0 {
			part = partitionSplit
		}
	case hasRows:
		part = partitionVert
		if t.b.Read(probs[2]) != 0 {
			part = partitionSplit
		}
	default:
		part = partitionSplit
	}
	if t.counting {
		t.counts.partition[ctx][part]++
	}
	size := int(subsize[part][bsize])
	switch {
	case size < block8x8 || part == partitionNone:
		t.block(r, c, size)
	case part == partitionHorz:
		t.block(r, c, size)
		if hasRows {
			t.block(r+half, c, size)
		}
	case part == partitionVert:
		t.block(r, c, size)
		if hasCols {
			t.block(r, c+half, size)
		}
	default:
		t.partition(r, c, size)
		t.partition(r, c+half, size)
		t.partition(r+half, c, size)
		t.partition(r+half, c+half, size)
	}
	if bsize == block8x8 || part != partitionSplit {
		a, l := uint8(15)>>bWidthLog2[size], uint8(15)>>bHeightLog2[size]
		for i := range aboveCtx {
			aboveCtx[i] = a
			leftCtx[i] = l
		}
	}
}

// block is decode_block.
func (t *tileReader) block(r, c, size int) {
	t.miRow, t.miCol, t.size = r, c, size
	t.width8, t.height8 = int(num8x8BlocksWide[size]), int(num8x8BlocksHigh[size])
	at := r*t.miCols + c
	t.above, t.left = nil, nil
	if r > 0 {
		t.above = &t.mis[at-t.miCols]
	}
	if c > t.miColStart {
		t.left = &t.mis[at-1]
	}
	if size >= block8x8 && ssSize[size][t.subX][t.subY] == blockInvalid {
		t.failf("a block with chroma of an unknown shape")
	}
	t.blk = blockRec{miRow: int32(r), miCol: int32(c), size: uint8(size)}
	if t.intra {
		t.intraFrameModes()
	} else {
		t.interFrameModes()
	}
	b := &t.blk
	inter := b.ref[0] > intraFrame
	if b.skip {
		t.clearNonzero()
	} else {
		before := len(t.out.txs)
		if !t.residual(inter) && inter && size >= block8x8 {
			// So it counts as skipped for the blocks to come and the
			// loop filter.
			b.skip = true
			t.out.txs = t.out.txs[:before]
		}
	}
	mi := modeInfo{
		mv: b.mv, ref: b.ref, size: b.size, mode: b.mode, tx: b.tx,
		filter: b.filter, seg: uint8(t.seg), skip: b.skip,
	}
	w, h := min(t.width8, t.miCols-c), min(t.height8, t.miRows-r)
	for y := 0; y < h; y++ {
		row := t.mis[at+y*t.miCols:][:w]
		for x := range row {
			row[x] = mi
		}
	}
	if inter && size < block8x8 {
		t.out.mvs = append(t.out.mvs, t.subMvs)
		t.sub8x8[at] = [2][2]mv{{t.subMvs[0][1], t.subMvs[0][2]}, {t.subMvs[1][1], t.subMvs[1][2]}}
	}
	t.out.blocks = append(t.out.blocks, *b)
}

func (t *tileReader) feature(f int) bool { return t.segFeatures>>f&1 != 0 }

// setSegment makes a segment the one of the current block.
func (t *tileReader) setSegment(id int) {
	t.seg = id
	t.segFeatures = 0
	if t.hdr.Segmentation.Enabled {
		t.segFeatures = t.hdr.Segmentation.FeatureEnabled[id]
	}
	t.dequant = &t.dequants[id]
}

func (t *tileReader) setSegmentMap(id int) {
	w, h := min(t.width8, t.miCols-t.miCol), min(t.height8, t.miRows-t.miRow)
	for y := 0; y < h; y++ {
		row := t.segMap[(t.miRow+y)*t.miCols+t.miCol:][:w]
		for x := range row {
			row[x] = uint8(id)
		}
	}
}

// readSkip is read_skip.
func (t *tileReader) readSkip() {
	if t.feature(segLvlSkip) {
		t.blk.skip = true
		return
	}
	ctx := 0
	if t.above != nil && t.above.skip {
		ctx++
	}
	if t.left != nil && t.left.skip {
		ctx++
	}
	v := t.b.Read(t.probs.skip[ctx])
	if t.counting {
		t.counts.skip[ctx][v]++
	}
	t.blk.skip = v != 0
}

// readTxSize is read_tx_size.
func (t *tileReader) readTxSize(allowSelect bool) {
	largest := int(maxTxsize[t.size])
	if !allowSelect || t.comp.txMode != txModeSelect || t.size < block8x8 {
		t.blk.tx = uint8(min(largest, t.comp.txMode)) // TX_MODE_SELECT is above every size
		return
	}
	above, left := largest, largest
	if t.above != nil && !t.above.skip {
		above = int(t.above.tx)
	}
	if t.left != nil && !t.left.skip {
		left = int(t.left.tx)
	}
	if t.left == nil {
		left = above
	}
	if t.above == nil {
		above = left
	}
	ctx := 0
	if above+left > largest {
		ctx = 1
	}
	v := t.b.Tree(txSizeTrees[largest], t.probs.tx[largest][ctx][:])
	if t.counting {
		t.counts.tx[largest][ctx][v]++
	}
	t.blk.tx = uint8(v)
}

// intraFrameModes is intra_frame_mode_info.
func (t *tileReader) intraFrameModes() {
	s := &t.hdr.Segmentation
	id := 0
	if s.Enabled && s.UpdateMap {
		id = t.b.Tree(segmentTree[:], s.TreeProbs[:])
		t.setSegmentMap(id)
	}
	t.setSegment(id)
	t.readSkip()
	t.readTxSize(true)
	b := &t.blk
	above := t.aboveModes[2*t.miCol:][:2*t.width8]
	left := t.leftModes[2*(t.miRow&7):][:2*t.height8]
	if t.size >= block8x8 {
		m := uint8(t.b.Tree(intraModeTree[:], kfYModeProbs[above[0]][left[0]][:]))
		b.mode = m
		b.subModes = [4]uint8{m, m, m, m}
		for i := range above {
			above[i] = m
		}
		for i := range left {
			left[i] = m
		}
	} else {
		w, h := int(num4x4BlocksWide[t.size]), int(num4x4BlocksHigh[t.size])
		for y := 0; y < 2; y += h {
			for x := 0; x < 2; x += w {
				m := uint8(t.b.Tree(intraModeTree[:], kfYModeProbs[above[x]][left[y]][:]))
				t.setSubModes(x, y, w, h, m)
				above[x], above[x+w-1] = m, m
				left[y], left[y+h-1] = m, m
				b.mode = m
			}
		}
	}
	b.uvMode = uint8(t.b.Tree(intraModeTree[:], kfUvModeProbs[b.mode][:]))
}

func (t *tileReader) setSubModes(x, y, w, h int, m uint8) {
	for j := y; j < y+h; j++ {
		for i := x; i < x+w; i++ {
			t.blk.subModes[2*j+i] = m
		}
	}
}

// interSegment is inter_segment_id.
func (t *tileReader) interSegment() {
	s := &t.hdr.Segmentation
	id := 0
	if s.Enabled {
		if s.UpdateMap && !s.TemporalUpdate {
			id = t.b.Tree(segmentTree[:], s.TreeProbs[:])
			t.setSegmentMap(id)
		} else {
			// get_segment_id
			w, h := min(t.width8, t.miCols-t.miCol), min(t.height8, t.miRows-t.miRow)
			id = 7
			for y := 0; y < h; y++ {
				for _, v := range t.prevSegMap[(t.miRow+y)*t.miCols+t.miCol:][:w] {
					id = min(id, int(v))
				}
			}
		}
		if s.UpdateMap && s.TemporalUpdate {
			above, left := t.aboveSegPred[t.miCol:][:t.width8], t.leftSegPred[t.miRow&7:][:t.height8]
			predicted := uint8(t.b.Read(s.PredProbs[above[0]+left[0]]))
			if predicted == 0 {
				id = t.b.Tree(segmentTree[:], s.TreeProbs[:])
			}
			for i := range above {
				above[i] = predicted
			}
			for i := range left {
				left[i] = predicted
			}
			t.setSegmentMap(id)
		}
	}
	t.setSegment(id)
}

// interFrameModes is inter_frame_mode_info.
func (t *tileReader) interFrameModes() {
	t.leftRef, t.aboveRef = [2]int8{}, [2]int8{}
	if t.left != nil {
		t.leftRef = t.left.ref
	}
	if t.above != nil {
		t.aboveRef = t.above.ref
	}
	t.leftIntra, t.aboveIntra = t.leftRef[0] <= intraFrame, t.aboveRef[0] <= intraFrame
	t.leftSingle, t.aboveSingle = t.leftRef[1] <= intraFrame, t.aboveRef[1] <= intraFrame
	t.interSegment()
	t.readSkip()
	inter := t.readIsInter()
	t.readTxSize(!t.blk.skip || !inter)
	if inter {
		t.interModes()
	} else {
		t.intraModes()
	}
}

func (t *tileReader) readIsInter() bool {
	if t.feature(segLvlRefFrame) {
		return t.hdr.Segmentation.FeatureData[t.seg][segLvlRefFrame] != intraFrame
	}
	ctx := 0
	switch {
	case t.above != nil && t.left != nil:
		if t.leftIntra && t.aboveIntra {
			ctx = 3
		} else if t.leftIntra || t.aboveIntra {
			ctx = 1
		}
	case t.above != nil && t.aboveIntra, t.left != nil && t.leftIntra:
		ctx = 2
	}
	v := t.b.Read(t.probs.isInter[ctx])
	if t.counting {
		t.counts.isInter[ctx][v]++
	}
	return v != 0
}

// intraModes is intra_block_mode_info.
func (t *tileReader) intraModes() {
	b := &t.blk
	read := func(ctx int) uint8 {
		m := t.b.Tree(intraModeTree[:], t.probs.yMode[ctx][:])
		if t.counting {
			t.counts.yMode[ctx][m]++
		}
		return uint8(m)
	}
	if t.size >= block8x8 {
		b.mode = read(int(sizeGroup[t.size]))
		b.subModes = [4]uint8{b.mode, b.mode, b.mode, b.mode}
	} else {
		w, h := int(num4x4BlocksWide[t.size]), int(num4x4BlocksHigh[t.size])
		for y := 0; y < 2; y += h {
			for x := 0; x < 2; x += w {
				b.mode = read(0)
				t.setSubModes(x, y, w, h, b.mode)
			}
		}
	}
	m := t.b.Tree(intraModeTree[:], t.probs.uvMode[b.mode][:])
	if t.counting {
		t.counts.uvMode[b.mode][m]++
	}
	b.uvMode = uint8(m)
}

// interModes is inter_block_mode_info.
func (t *tileReader) interModes() {
	b := &t.blk
	t.readRefFrames()
	refs := 1
	if b.ref[1] > intraFrame {
		refs = 2
	}
	for j := 0; j < refs; j++ {
		if !t.refs[b.ref[j]-1].usable {
			t.failf("a reference frame of an unusable size")
		}
		t.findMvRefs(b.ref[j], -1)
		if j == 0 {
			// inter_mode has the context of the first reference.
			t.modeContext = t.foundContext
		}
		t.findBestRefMvs(j)
	}
	if t.feature(segLvlSkip) {
		b.mode = zeroMV
		if t.size < block8x8 {
			t.failf("a skipped segment with a block smaller than 8x8")
		}
	} else if t.size >= block8x8 {
		b.mode = t.readInterMode()
	}
	b.filter = t.hdr.InterpolationFilter
	if b.filter == hdr.Switchable {
		b.filter = t.readInterpFilter()
	}
	if t.size >= block8x8 {
		b.mv = t.assignMv(refs)
		return
	}
	w, h := int(num4x4BlocksWide[t.size]), int(num4x4BlocksHigh[t.size])
	t.subMvs = [2][4]mv{}
	for y := 0; y < 2; y += h {
		for x := 0; x < 2; x += w {
			b.mode = t.readInterMode()
			if b.mode == nearestMV || b.mode == nearMV {
				for j := 0; j < refs; j++ {
					t.appendSub8x8Mvs(2*y+x, j)
				}
			}
			m := t.assignMv(refs)
			for j := y; j < y+h; j++ {
				for i := x; i < x+w; i++ {
					t.subMvs[0][2*j+i], t.subMvs[1][2*j+i] = m[0], m[1]
				}
			}
		}
	}
	b.mv = [2]mv{t.subMvs[0][3], t.subMvs[1][3]}
}

func (t *tileReader) readInterMode() uint8 {
	v := t.b.Tree(interModeTree[:], t.probs.interMode[t.modeContext][:])
	if t.counting {
		t.counts.interMode[t.modeContext][v]++
	}
	return uint8(nearestMV + v)
}

func (t *tileReader) readInterpFilter() uint8 {
	left, above := uint8(3), uint8(3)
	if t.left != nil && !t.leftIntra {
		left = t.left.filter
	}
	if t.above != nil && !t.aboveIntra {
		above = t.above.filter
	}
	ctx := uint8(3)
	switch {
	case left == above || above == 3:
		ctx = left
	case left == 3:
		ctx = above
	}
	v := t.b.Tree(interpFilterTree[:], t.probs.interpFilter[ctx&3][:])
	if t.counting {
		t.counts.interpFilter[ctx&3][v]++
	}
	return uint8(v)
}

func (t *tileReader) signBias(ref int8) int { return int(t.hdr.RefFrameSignBias >> uint(ref&3) & 1) }

// readRefFrames is read_ref_frames.
func (t *tileReader) readRefFrames() {
	b := &t.blk
	if t.feature(segLvlRefFrame) {
		b.ref = [2]int8{int8(t.hdr.Segmentation.FeatureData[t.seg][segLvlRefFrame]), 0}
		return
	}
	compound := t.comp.referenceMode == compoundReference
	if t.comp.referenceMode == referenceModeSelect {
		ctx := t.compModeContext()
		v := t.b.Read(t.probs.compMode[ctx])
		if t.counting {
			t.counts.compMode[ctx][v]++
		}
		compound = v != 0
	}
	if compound {
		idx := t.signBias(t.comp.compFixedRef)
		ctx := t.compRefContext()
		v := t.b.Read(t.probs.compRef[ctx])
		if t.counting {
			t.counts.compRef[ctx][v]++
		}
		b.ref[idx] = t.comp.compFixedRef
		b.ref[1-idx] = t.comp.compVarRef[v]
		return
	}
	ctx := t.singleRefContext1()
	v := t.b.Read(t.probs.singleRef[ctx][0])
	if t.counting {
		t.counts.singleRef[ctx][0][v]++
	}
	if v == 0 {
		b.ref[0] = lastFrame
		return
	}
	ctx = t.singleRefContext2()
	v = t.b.Read(t.probs.singleRef[ctx][1])
	if t.counting {
		t.counts.singleRef[ctx][1][v]++
	}
	b.ref[0] = int8(goldenFrame + v)
}

// assignMv is assign_mv.
func (t *tileReader) assignMv(refs int) (m [2]mv) {
	for i := 0; i < refs; i++ {
		switch t.blk.mode {
		case newMV:
			m[i] = t.readMv(t.best[i])
		case nearestMV:
			m[i] = t.nearest[i]
		case nearMV:
			m[i] = t.near[i]
		}
	}
	return
}

// readMv is read_mv.
func (t *tileReader) readMv(best mv) mv {
	hp := t.hdr.AllowHighPrecisionMV && useMvHp(best)
	joint := t.b.Tree(mvJointTree[:], t.probs.mvJoint[:])
	if t.counting {
		t.counts.mvJoint[joint]++
	}
	row, col := int(best.row), int(best.col)
	if joint == mvJointHzvnz || joint == mvJointHnzvnz {
		row += t.readMvComponent(0, hp)
	}
	if joint == mvJointHnzvz || joint == mvJointHnzvnz {
		col += t.readMvComponent(1, hp)
	}
	const limit = 1 << 14
	if row <= -limit || row >= limit-1 || col <= -limit || col >= limit-1 {
		t.failf("a motion vector is too long")
	}
	return mv{int16(row), int16(col)}
}

// readMvComponent is read_mv_component.
func (t *tileReader) readMvComponent(comp int, useHp bool) int {
	p, b := t.probs, &t.b
	sign := b.Read(p.mvSign[comp])
	class := b.Tree(mvClassTree[:], p.mvClass[comp][:])
	var d, fr, mag int
	hp := 1
	if class == 0 {
		d = b.Read(p.mvClass0Bit[comp])
		fr = b.Tree(mvFrTree[:], p.mvClass0Fr[comp][d][:])
		if useHp {
			hp = b.Read(p.mvClass0Hp[comp])
		}
	} else {
		for i := 0; i < class; i++ {
			d |= b.Read(p.mvBits[comp][i]) << i
		}
		mag = 2 << (class + 2)
		fr = b.Tree(mvFrTree[:], p.mvFr[comp][:])
		if useHp {
			hp = b.Read(p.mvHp[comp])
		}
	}
	mag += (d<<3 | fr<<1 | hp) + 1
	if t.counting {
		c := &t.counts
		c.mvSign[comp][sign]++
		c.mvClass[comp][class]++
		if class == 0 {
			c.mvClass0Bit[comp][d]++
			c.mvClass0Fr[comp][d][fr]++
			c.mvClass0Hp[comp][hp]++
		} else {
			for i := 0; i < class; i++ {
				c.mvBits[comp][i][d>>i&1]++
			}
			c.mvFr[comp][fr]++
			c.mvHp[comp][hp]++
		}
	}
	if sign != 0 {
		return -mag
	}
	return mag
}
