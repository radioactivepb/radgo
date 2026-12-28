package av1

// Inter frame mode info syntax (spec 5.11.7 and 5.11.18 to 5.11.32) and the
// CDF selection for its syntax elements (8.3.2).

// interFrameModeInfo is inter_frame_mode_info.
func (t *tileState) interFrameModeInfo() {
	h := t.fh
	s := &t.inter
	t.useIntrabc = false
	s.leftRefFrame = [2]int{intraFrame, none}
	s.aboveRefFrame = [2]int{intraFrame, none}
	if t.availL {
		rf := t.refFrames[t.mi(t.miRow, t.miCol-1)]
		s.leftRefFrame = [2]int{int(rf[0]), int(rf[1])}
	}
	if t.availU {
		rf := t.refFrames[t.mi(t.miRow-1, t.miCol)]
		s.aboveRefFrame = [2]int{int(rf[0]), int(rf[1])}
	}
	s.leftIntra = s.leftRefFrame[0] <= intraFrame
	s.aboveIntra = s.aboveRefFrame[0] <= intraFrame
	s.leftSingle = s.leftRefFrame[1] <= intraFrame
	s.aboveSingle = s.aboveRefFrame[1] <= intraFrame
	t.skip = false
	t.interSegmentID(true)
	t.readSkipMode()
	if t.skipMode {
		t.skip = true
	} else {
		t.readSkip()
	}
	if !h.segIDPreSkip {
		t.interSegmentID(false)
	}
	t.lossless = h.losslessArray[t.segmentID]
	t.readCdef()
	t.readDeltaQIndex()
	t.readDeltaLf()
	t.readDeltas = false
	t.readIsInter()
	if t.isInter {
		t.interBlockModeInfo()
	} else {
		t.intraBlockModeInfo()
	}
}

// interSegmentID is inter_segment_id.
func (t *tileState) interSegmentID(preSkip bool) {
	h := t.fh
	if !h.segmentationEnabled {
		t.segmentID = 0
		return
	}
	predicted := t.getSegmentID()
	if !h.segmentationUpdateMap {
		t.segmentID = predicted
		return
	}
	if preSkip && !h.segIDPreSkip {
		t.segmentID = 0
		return
	}
	if !preSkip {
		if t.skip {
			t.setSegPred(0)
			t.readSegmentID()
			return
		}
	}
	if h.segmentationTemporalUpdate {
		ctx := int(t.leftSegPred[t.miRow&31]) + int(t.aboveSegPred[t.miCol])
		p := t.sym(t.cdf.segmentIdPredicted[ctx][:])
		if p != 0 {
			t.segmentID = predicted
		} else {
			t.readSegmentID()
		}
		t.setSegPred(uint8(p))
	} else {
		t.readSegmentID()
	}
}

func (t *tileState) setSegPred(v uint8) {
	for i := 0; i < t.bw4; i++ {
		t.aboveSegPred[t.miCol+i] = v
	}
	for i := 0; i < t.bh4; i++ {
		t.leftSegPred[t.miRow&31+i] = v
	}
}

// getSegmentID is get_segment_id.
func (t *tileState) getSegmentID() int {
	if !t.d.prevSegmentIDsValid {
		return 0
	}
	xMis := min(t.miCols-t.miCol, t.bw4)
	yMis := min(t.miRows-t.miRow, t.bh4)
	seg := 7
	for y := 0; y < yMis; y++ {
		for x := 0; x < xMis; x++ {
			seg = min(seg, int(t.d.prevSegmentIDs[t.mi(t.miRow+y, t.miCol+x)]))
		}
	}
	return seg
}

// readSkipMode is read_skip_mode.
func (t *tileState) readSkipMode() {
	if t.segFeatureActive(segLvlSkip) || t.segFeatureActive(segLvlRefFrame) || t.segFeatureActive(segLvlGlobalmv) ||
		!t.fh.skipModePresent || blockWidth(t.miSize) < 8 || blockHeight(t.miSize) < 8 {
		t.skipMode = false
		return
	}
	ctx := 0
	if t.availU && t.skipModes[t.mi(t.miRow-1, t.miCol)] {
		ctx++
	}
	if t.availL && t.skipModes[t.mi(t.miRow, t.miCol-1)] {
		ctx++
	}
	t.skipMode = t.sym(t.cdf.skipMode[ctx][:]) != 0
}

// readIsInter is read_is_inter.
func (t *tileState) readIsInter() {
	s := &t.inter
	switch {
	case t.skipMode:
		t.isInter = true
	case t.segFeatureActive(segLvlRefFrame):
		t.isInter = t.fh.featureData[t.segmentID][segLvlRefFrame] != intraFrame
	case t.segFeatureActive(segLvlGlobalmv):
		t.isInter = true
	default:
		ctx := 0
		if t.availU && t.availL {
			if s.leftIntra && s.aboveIntra {
				ctx = 3
			} else {
				ctx = b2i(s.leftIntra || s.aboveIntra)
			}
		} else if t.availU {
			ctx = 2 * b2i(s.aboveIntra)
		} else if t.availL {
			ctx = 2 * b2i(s.leftIntra)
		}
		t.isInter = t.sym(t.cdf.isInter[ctx][:]) != 0
	}
}

// interBlockModeInfo is inter_block_mode_info.
func (t *tileState) interBlockModeInfo() {
	h := t.fh
	s := &t.inter
	t.paletteSizeY, t.paletteSizeUV = 0, 0
	t.readRefFrames()
	isCompound := t.refFrame[1] > intraFrame
	t.findMvStack(isCompound)
	switch {
	case t.skipMode:
		t.yMode = nearestNearestmv
	case t.segFeatureActive(segLvlSkip) || t.segFeatureActive(segLvlGlobalmv):
		t.yMode = globalmv
	case isCompound:
		ctx := int(compoundModeCtxMap[s.refMvContext>>1][min(s.newMvContext, compNewmvCtxs-1)])
		t.yMode = nearestNearestmv + t.sym(t.cdf.compoundMode[ctx][:])
	default:
		if t.sym(t.cdf.newMv[s.newMvContext][:]) == 0 {
			t.yMode = newmv
		} else if t.sym(t.cdf.zeroMv[s.zeroMvContext][:]) == 0 {
			t.yMode = globalmv
		} else if t.sym(t.cdf.refMv[s.refMvContext][:]) == 0 {
			t.yMode = nearestmv
		} else {
			t.yMode = nearmv
		}
	}
	s.refMvIdx = 0
	if t.yMode == newmv || t.yMode == newNewmv {
		for idx := 0; idx < 2; idx++ {
			if s.numMvFound > idx+1 {
				if t.sym(t.cdf.drlMode[s.drlCtxStack[idx]][:]) == 0 {
					s.refMvIdx = idx
					break
				}
				s.refMvIdx = idx + 1
			}
		}
	} else if t.hasNearmv() {
		s.refMvIdx = 1
		for idx := 1; idx < 3; idx++ {
			if s.numMvFound > idx+1 {
				if t.sym(t.cdf.drlMode[s.drlCtxStack[idx]][:]) == 0 {
					s.refMvIdx = idx
					break
				}
				s.refMvIdx = idx + 1
			}
		}
	}
	t.assignMv(isCompound)
	t.readInterintraMode(isCompound)
	t.readMotionMode(isCompound)
	t.readCompoundType(isCompound)
	if h.interpFilter == switchable {
		n := 1
		if t.seq.enableDualFilter {
			n = 2
		}
		for dir := 0; dir < n; dir++ {
			if t.needsInterpFilter() {
				t.interpFilter[dir] = t.sym(t.cdf.interpFilter[t.interpFilterCtx(dir)][:])
			} else {
				t.interpFilter[dir] = eighttap
			}
		}
		if !t.seq.enableDualFilter {
			t.interpFilter[1] = t.interpFilter[0]
		}
	} else {
		t.interpFilter = [2]int{h.interpFilter, h.interpFilter}
	}
}

func (t *tileState) hasNearmv() bool {
	switch t.yMode {
	case nearmv, nearNearmv, nearNewmv, newNearmv:
		return true
	}
	return false
}

func (t *tileState) needsInterpFilter() bool {
	large := min(blockWidth(t.miSize), blockHeight(t.miSize)) >= 8
	switch {
	case t.skipMode || t.motionMode == localwarp:
		return false
	case large && t.yMode == globalmv:
		return t.fh.gmType[t.refFrame[0]] == translation
	case large && t.yMode == globalGlobalmv:
		return t.fh.gmType[t.refFrame[0]] == translation || t.fh.gmType[t.refFrame[1]] == translation
	}
	return true
}

func (t *tileState) interpFilterCtx(dir int) int {
	ctx := ((dir&1)*2 + b2i(t.refFrame[1] > intraFrame)) * 4
	leftType, aboveType := 3, 3
	if t.availL {
		i := t.mi(t.miRow, t.miCol-1)
		if int(t.refFrames[i][0]) == t.refFrame[0] || int(t.refFrames[i][1]) == t.refFrame[0] {
			leftType = int(t.interpFilters[i][dir])
		}
	}
	if t.availU {
		i := t.mi(t.miRow-1, t.miCol)
		if int(t.refFrames[i][0]) == t.refFrame[0] || int(t.refFrames[i][1]) == t.refFrame[0] {
			aboveType = int(t.interpFilters[i][dir])
		}
	}
	switch {
	case leftType == aboveType:
		ctx += leftType
	case leftType == 3:
		ctx += aboveType
	case aboveType == 3:
		ctx += leftType
	default:
		ctx += 3
	}
	return ctx
}

// countRefs is count_refs.
func (t *tileState) countRefs(frameType int) int {
	s := &t.inter
	c := 0
	if t.availU {
		c += b2i(s.aboveRefFrame[0] == frameType) + b2i(s.aboveRefFrame[1] == frameType)
	}
	if t.availL {
		c += b2i(s.leftRefFrame[0] == frameType) + b2i(s.leftRefFrame[1] == frameType)
	}
	return c
}

func refCountCtx(c0, c1 int) int {
	switch {
	case c0 < c1:
		return 0
	case c0 == c1:
		return 1
	}
	return 2
}

func checkBackward(ref int) bool { return ref >= bwdrefFrame && ref <= altrefFrame }

// Contexts shared by several reference frame syntax elements.
func (t *tileState) ctxCompRef() int {
	return refCountCtx(t.countRefs(lastFrame)+t.countRefs(last2Frame), t.countRefs(last3Frame)+t.countRefs(goldenFrame))
}
func (t *tileState) ctxCompRefP1() int {
	return refCountCtx(t.countRefs(lastFrame), t.countRefs(last2Frame))
}
func (t *tileState) ctxCompRefP2() int {
	return refCountCtx(t.countRefs(last3Frame), t.countRefs(goldenFrame))
}
func (t *tileState) ctxCompBwdref() int {
	return refCountCtx(t.countRefs(bwdrefFrame)+t.countRefs(altref2Frame), t.countRefs(altrefFrame))
}
func (t *tileState) ctxCompBwdrefP1() int {
	return refCountCtx(t.countRefs(bwdrefFrame), t.countRefs(altref2Frame))
}
func (t *tileState) ctxSingleRefP1() int {
	fwd := t.countRefs(lastFrame) + t.countRefs(last2Frame) + t.countRefs(last3Frame) + t.countRefs(goldenFrame)
	bwd := t.countRefs(bwdrefFrame) + t.countRefs(altref2Frame) + t.countRefs(altrefFrame)
	return refCountCtx(fwd, bwd)
}
func (t *tileState) ctxUniCompRefP1() int {
	return refCountCtx(t.countRefs(last2Frame), t.countRefs(last3Frame)+t.countRefs(goldenFrame))
}

func (t *tileState) ctxCompMode() int {
	s := &t.inter
	switch {
	case t.availU && t.availL:
		switch {
		case s.aboveSingle && s.leftSingle:
			return b2i(checkBackward(s.aboveRefFrame[0])) ^ b2i(checkBackward(s.leftRefFrame[0]))
		case s.aboveSingle:
			return 2 + b2i(checkBackward(s.aboveRefFrame[0]) || s.aboveIntra)
		case s.leftSingle:
			return 2 + b2i(checkBackward(s.leftRefFrame[0]) || s.leftIntra)
		}
		return 4
	case t.availU:
		if s.aboveSingle {
			return b2i(checkBackward(s.aboveRefFrame[0]))
		}
		return 3
	case t.availL:
		if s.leftSingle {
			return b2i(checkBackward(s.leftRefFrame[0]))
		}
		return 3
	}
	return 1
}

func isSamedirRefPair(r0, r1 int) bool { return (r0 >= bwdrefFrame) == (r1 >= bwdrefFrame) }

func (t *tileState) ctxCompRefType() int {
	s := &t.inter
	above0, above1 := s.aboveRefFrame[0], s.aboveRefFrame[1]
	left0, left1 := s.leftRefFrame[0], s.leftRefFrame[1]
	aboveCompInter := t.availU && !s.aboveIntra && !s.aboveSingle
	leftCompInter := t.availL && !s.leftIntra && !s.leftSingle
	aboveUniComp := aboveCompInter && isSamedirRefPair(above0, above1)
	leftUniComp := leftCompInter && isSamedirRefPair(left0, left1)
	switch {
	case t.availU && !s.aboveIntra && t.availL && !s.leftIntra:
		samedir := b2i(isSamedirRefPair(above0, left0))
		switch {
		case !aboveCompInter && !leftCompInter:
			return 1 + 2*samedir
		case !aboveCompInter:
			if !leftUniComp {
				return 1
			}
			return 3 + samedir
		case !leftCompInter:
			if !aboveUniComp {
				return 1
			}
			return 3 + samedir
		default:
			if !aboveUniComp && !leftUniComp {
				return 0
			}
			if !aboveUniComp || !leftUniComp {
				return 2
			}
			return 3 + b2i((above0 == bwdrefFrame) == (left0 == bwdrefFrame))
		}
	case t.availU && t.availL:
		if aboveCompInter {
			return 1 + 2*b2i(aboveUniComp)
		}
		if leftCompInter {
			return 1 + 2*b2i(leftUniComp)
		}
		return 2
	case aboveCompInter:
		return 4 * b2i(aboveUniComp)
	case leftCompInter:
		return 4 * b2i(leftUniComp)
	}
	return 2
}

// readRefFrames is read_ref_frames.
func (t *tileState) readRefFrames() {
	h := t.fh
	c := &t.cdf
	switch {
	case t.skipMode:
		t.refFrame = [2]int{h.skipModeFrame[0], h.skipModeFrame[1]}
		return
	case t.segFeatureActive(segLvlRefFrame):
		t.refFrame = [2]int{h.featureData[t.segmentID][segLvlRefFrame], none}
		return
	case t.segFeatureActive(segLvlSkip) || t.segFeatureActive(segLvlGlobalmv):
		t.refFrame = [2]int{lastFrame, none}
		return
	}
	compMode := singleReference
	if h.referenceSelect && min(t.bw4, t.bh4) >= 2 {
		compMode = t.sym(c.compMode[t.ctxCompMode()][:])
	}
	bit := func(cdf []uint16) bool { return t.sym(cdf) != 0 }
	if compMode == compoundReference {
		compRefType := t.sym(c.compRefType[t.ctxCompRefType()][:])
		if compRefType == unidirCompReference {
			if bit(c.uniCompRef[t.ctxSingleRefP1()][0][:]) {
				t.refFrame = [2]int{bwdrefFrame, altrefFrame}
			} else if bit(c.uniCompRef[t.ctxUniCompRefP1()][1][:]) {
				if bit(c.uniCompRef[t.ctxCompRefP2()][2][:]) {
					t.refFrame = [2]int{lastFrame, goldenFrame}
				} else {
					t.refFrame = [2]int{lastFrame, last3Frame}
				}
			} else {
				t.refFrame = [2]int{lastFrame, last2Frame}
			}
			return
		}
		if !bit(c.compRef[t.ctxCompRef()][0][:]) {
			if bit(c.compRef[t.ctxCompRefP1()][1][:]) {
				t.refFrame[0] = last2Frame
			} else {
				t.refFrame[0] = lastFrame
			}
		} else {
			if bit(c.compRef[t.ctxCompRefP2()][2][:]) {
				t.refFrame[0] = goldenFrame
			} else {
				t.refFrame[0] = last3Frame
			}
		}
		if !bit(c.compBwdRef[t.ctxCompBwdref()][0][:]) {
			if bit(c.compBwdRef[t.ctxCompBwdrefP1()][1][:]) {
				t.refFrame[1] = altref2Frame
			} else {
				t.refFrame[1] = bwdrefFrame
			}
		} else {
			t.refFrame[1] = altrefFrame
		}
		return
	}
	if bit(c.singleRef[t.ctxSingleRefP1()][0][:]) {
		if !bit(c.singleRef[t.ctxCompBwdref()][1][:]) {
			if bit(c.singleRef[t.ctxCompBwdrefP1()][5][:]) {
				t.refFrame[0] = altref2Frame
			} else {
				t.refFrame[0] = bwdrefFrame
			}
		} else {
			t.refFrame[0] = altrefFrame
		}
	} else {
		if bit(c.singleRef[t.ctxCompRef()][2][:]) {
			if bit(c.singleRef[t.ctxCompRefP2()][4][:]) {
				t.refFrame[0] = goldenFrame
			} else {
				t.refFrame[0] = last3Frame
			}
		} else {
			if bit(c.singleRef[t.ctxCompRefP1()][3][:]) {
				t.refFrame[0] = last2Frame
			} else {
				t.refFrame[0] = lastFrame
			}
		}
	}
	t.refFrame[1] = none
}

// getMode is get_mode.
func (t *tileState) getMode(refList int) int {
	y := t.yMode
	if refList == 0 {
		switch {
		case y < nearestNearestmv:
			return y
		case y == newNewmv || y == newNearestmv || y == newNearmv:
			return newmv
		case y == nearestNearestmv || y == nearestNewmv:
			return nearestmv
		case y == nearNearmv || y == nearNewmv:
			return nearmv
		}
		return globalmv
	}
	switch y {
	case newNewmv, nearestNewmv, nearNewmv:
		return newmv
	case nearestNearestmv, newNearestmv:
		return nearestmv
	case nearNearmv, newNearmv:
		return nearmv
	}
	return globalmv
}

// assignMv is assign_mv.
func (t *tileState) assignMv(isCompound bool) {
	s := &t.inter
	for i := 0; i < 1+b2i(isCompound); i++ {
		compMode := newmv
		if !t.useIntrabc {
			compMode = t.getMode(i)
		}
		if t.useIntrabc {
			s.predMv[0] = s.refStackMv[0][0]
			if s.predMv[0] == (mv{}) {
				s.predMv[0] = s.refStackMv[1][0]
			}
			if s.predMv[0] == (mv{}) {
				sbSize4 := 16
				if t.seq.use128 {
					sbSize4 = 32
				}
				if t.miRow-sbSize4 < t.miRowStart {
					s.predMv[0] = mv{0, -(sbSize4*4 + intrabcDelayPixels) * 8}
				} else {
					s.predMv[0] = mv{-(sbSize4 * 4 * 8), 0}
				}
			}
		} else if compMode == globalmv {
			s.predMv[i] = s.globalMvs[i]
		} else {
			pos := s.refMvIdx
			if compMode == nearestmv {
				pos = 0
			}
			if compMode == newmv && s.numMvFound <= 1 {
				pos = 0
			}
			s.predMv[i] = s.refStackMv[pos][i]
		}
		if compMode == newmv {
			t.readMv(i)
		} else {
			t.mvv[i] = s.predMv[i]
		}
	}
	if !t.isMvValid(isCompound) {
		t.d.failf("invalid motion vector")
	}
}

// isMvValid is is_mv_valid (a bitstream conformance requirement; checking it
// keeps intrabc from reading samples that are not yet decoded).
func (t *tileState) isMvValid(isCompound bool) bool {
	for i := 0; i < 1+b2i(isCompound); i++ {
		for comp := 0; comp < 2; comp++ {
			if abs(t.mvv[i][comp]) >= 1<<14 {
				return false
			}
		}
	}
	if !t.useIntrabc {
		return true
	}
	bw, bh := blockWidth(t.miSize), blockHeight(t.miSize)
	m := t.mvv[0]
	if m[0]&7 != 0 || m[1]&7 != 0 {
		return false
	}
	deltaRow, deltaCol := m[0]>>3, m[1]>>3
	srcTopEdge := t.miRow*4 + deltaRow
	srcLeftEdge := t.miCol*4 + deltaCol
	srcBottomEdge := srcTopEdge + bh
	srcRightEdge := srcLeftEdge + bw
	if t.hasChroma {
		if bw < 8 && t.subX != 0 {
			srcLeftEdge -= 4
		}
		if bh < 8 && t.subY != 0 {
			srcTopEdge -= 4
		}
	}
	if srcTopEdge < t.miRowStart*4 || srcLeftEdge < t.miColStart*4 ||
		srcBottomEdge > t.miRowEnd*4 || srcRightEdge > t.miColEnd*4 {
		return false
	}
	sbH := 64
	use128 := b2i(t.seq.use128)
	if use128 != 0 {
		sbH = 128
	}
	activeSbRow := t.miRow * 4 / sbH
	activeSb64Col := (t.miCol * 4) >> 6
	srcSbRow := (srcBottomEdge - 1) / sbH
	srcSb64Col := (srcRightEdge - 1) >> 6
	totalSb64PerRow := ((t.miColEnd - t.miColStart - 1) >> 4) + 1
	activeSb64 := activeSbRow*totalSb64PerRow + activeSb64Col
	srcSb64 := srcSbRow*totalSb64PerRow + srcSb64Col
	if srcSb64 >= activeSb64-intrabcDelaySb64 {
		return false
	}
	gradient := 1 + intrabcDelaySb64 + use128
	wfOffset := gradient * (activeSbRow - srcSbRow)
	if srcSbRow > activeSbRow || srcSb64Col >= activeSb64Col-intrabcDelaySb64+wfOffset {
		return false
	}
	return true
}

// readMv is read_mv.
func (t *tileState) readMv(ref int) {
	s := &t.inter
	var diff mv
	ctx := 0
	if t.useIntrabc {
		ctx = mvIntrabcContext
	}
	joint := t.sym(t.cdf.mvJoint[ctx][:])
	if joint == mvJointHzvnz || joint == mvJointHnzvnz {
		diff[0] = t.readMvComponent(ctx, 0)
	}
	if joint == mvJointHnzvz || joint == mvJointHnzvnz {
		diff[1] = t.readMvComponent(ctx, 1)
	}
	t.mvv[ref] = mv{s.predMv[ref][0] + diff[0], s.predMv[ref][1] + diff[1]}
}

// readMvComponent is read_mv_component.
func (t *tileState) readMvComponent(ctx, comp int) int {
	h := t.fh
	c := &t.cdf
	sign := t.sym(c.mvSign[ctx][comp][:])
	class := t.sym(c.mvClass[ctx][comp][:])
	var mag int
	if class == mvClass0 {
		c0bit := t.sym(c.mvClass0Bit[ctx][comp][:])
		fr, hp := 3, 1
		if !h.forceIntegerMv {
			fr = t.sym(c.mvClass0Fr[ctx][comp][c0bit][:])
		}
		if h.allowHighPrecisionM {
			hp = t.sym(c.mvClass0Hp[ctx][comp][:])
		}
		mag = (c0bit<<3 | fr<<1 | hp) + 1
	} else {
		d := 0
		for i := 0; i < class; i++ {
			d |= t.sym(c.mvBit[ctx][comp][i][:]) << i
		}
		mag = class0Size << (class + 2)
		fr, hp := 3, 1
		if !h.forceIntegerMv {
			fr = t.sym(c.mvFr[ctx][comp][:])
		}
		if h.allowHighPrecisionM {
			hp = t.sym(c.mvHp[ctx][comp][:])
		}
		mag += (d<<3 | fr<<1 | hp) + 1
	}
	if sign != 0 {
		return -mag
	}
	return mag
}

// readInterintraMode is read_interintra_mode.
func (t *tileState) readInterintraMode(isCompound bool) {
	if !t.skipMode && t.seq.enableInterintraCompound && !isCompound && t.miSize >= block8x8 && t.miSize <= block32x32 {
		ctx := int(sizeGroup[t.miSize]) - 1
		t.interintra = t.sym(t.cdf.interIntra[ctx][:]) != 0
		if t.interintra {
			t.interintraMode = t.sym(t.cdf.interIntraMode[ctx][:])
			t.refFrame[1] = intraFrame
			t.angleDeltaY, t.angleDeltaUV = 0, 0
			t.useFilterIntra = false
			t.wedgeInterintra = t.sym(t.cdf.wedgeInterIntra[t.miSize][:]) != 0
			if t.wedgeInterintra {
				t.wedgeIndex = t.sym(t.cdf.wedgeIndex[t.miSize][:])
				t.wedgeSign = 0
			}
		}
		return
	}
	t.interintra = false
}

// isScaled is is_scaled.
func (t *tileState) isScaled(refFrame int) bool {
	h := t.fh
	ref := &t.d.ref[h.refFrameIdx[refFrame-lastFrame]]
	xScale := ((ref.upscaledWidth << refScaleShift) + h.frameWidth/2) / h.frameWidth
	yScale := ((ref.frameHeight << refScaleShift) + h.frameHeight/2) / h.frameHeight
	return xScale != 1<<refScaleShift || yScale != 1<<refScaleShift
}

// readMotionMode is read_motion_mode.
func (t *tileState) readMotionMode(isCompound bool) {
	h := t.fh
	t.motionMode = simple
	if t.skipMode || !h.isMotionModeSwitch || min(blockWidth(t.miSize), blockHeight(t.miSize)) < 8 {
		return
	}
	if !h.forceIntegerMv && (t.yMode == globalmv || t.yMode == globalGlobalmv) && h.gmType[t.refFrame[0]] > translation {
		return
	}
	if isCompound || t.refFrame[1] == intraFrame || !t.hasOverlappableCandidates() {
		return
	}
	t.findWarpSamples()
	if h.forceIntegerMv || t.inter.numSamples == 0 || !h.allowWarpedMotion || t.isScaled(t.refFrame[0]) {
		if t.sym(t.cdf.useObmc[t.miSize][:]) != 0 {
			t.motionMode = obmc
		}
		return
	}
	t.motionMode = t.sym(t.cdf.motionMode[t.miSize][:])
	if t.motionMode == localwarp {
		t.warpEstimation()
	}
}

// readCompoundType is read_compound_type.
func (t *tileState) readCompoundType(isCompound bool) {
	s := t.seq
	t.compGroupIdx = 0
	t.compoundIdx = 1
	if t.skipMode {
		t.compoundType = compoundAverage
		return
	}
	if isCompound {
		n := wedgeBits[t.miSize]
		if s.enableMaskedCompound {
			t.compGroupIdx = t.sym(t.cdf.compGroupIdx[t.ctxCompGroupIdx()][:])
		}
		if t.compGroupIdx == 0 {
			if s.enableJntComp {
				t.compoundIdx = t.sym(t.cdf.compoundIdx[t.ctxCompoundIdx()][:])
				if t.compoundIdx != 0 {
					t.compoundType = compoundAverage
				} else {
					t.compoundType = compoundDistance
				}
			} else {
				t.compoundType = compoundAverage
			}
		} else if n == 0 {
			t.compoundType = compoundDiffwtd
		} else {
			t.compoundType = t.sym(t.cdf.compoundType[t.miSize][:])
		}
		if t.compoundType == compoundWedge {
			t.wedgeIndex = t.sym(t.cdf.wedgeIndex[t.miSize][:])
			t.wedgeSign = t.lit(1)
		} else if t.compoundType == compoundDiffwtd {
			t.maskType = t.lit(1)
		}
		return
	}
	if t.interintra {
		if t.wedgeInterintra {
			t.compoundType = compoundWedge
		} else {
			t.compoundType = compoundIntra
		}
	} else {
		t.compoundType = compoundAverage
	}
}

func (t *tileState) ctxCompGroupIdx() int {
	s := &t.inter
	ctx := 0
	if t.availU {
		if !s.aboveSingle {
			ctx += int(t.compGroupIdxs[t.mi(t.miRow-1, t.miCol)])
		} else if s.aboveRefFrame[0] == altrefFrame {
			ctx += 3
		}
	}
	if t.availL {
		if !s.leftSingle {
			ctx += int(t.compGroupIdxs[t.mi(t.miRow, t.miCol-1)])
		} else if s.leftRefFrame[0] == altrefFrame {
			ctx += 3
		}
	}
	return min(5, ctx)
}

func (t *tileState) ctxCompoundIdx() int {
	s := &t.inter
	h := t.fh
	fwd := abs(t.d.getRelativeDist(h.orderHints[t.refFrame[0]], h.orderHint))
	bck := abs(t.d.getRelativeDist(h.orderHints[t.refFrame[1]], h.orderHint))
	ctx := 0
	if fwd == bck {
		ctx = 3
	}
	if t.availU {
		if !s.aboveSingle {
			ctx += int(t.compoundIdxs[t.mi(t.miRow-1, t.miCol)])
		} else if s.aboveRefFrame[0] == altrefFrame {
			ctx++
		}
	}
	if t.availL {
		if !s.leftSingle {
			ctx += int(t.compoundIdxs[t.mi(t.miRow, t.miCol-1)])
		} else if s.leftRefFrame[0] == altrefFrame {
			ctx++
		}
	}
	return ctx
}
