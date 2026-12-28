package av1

// Motion vector prediction (spec 7.10.2 to 7.10.4) and the motion field
// estimation and storage processes (7.9, 7.19).

// interBlockState holds the per-block variables of the inter syntax and the
// motion vector prediction processes.
type interBlockState struct {
	refStackMv    [maxRefMvStackSize + 1][2]mv
	weightStack   [maxRefMvStackSize + 1]int
	numMvFound    int
	newMvCount    int
	globalMvs     [2]mv
	foundMatch    bool
	closeMatches  int
	totalMatches  int
	zeroMvContext int
	refMvContext  int
	newMvContext  int
	drlCtxStack   [maxRefMvStackSize + 1]int
	refIdCount    [2]int
	refDiffCount  [2]int
	refIdMvs      [2][2]mv
	refDiffMvs    [2][2]mv
	predMv        [2]mv
	refMvIdx      int

	numSamples        int
	numSamplesScanned int
	candList          [leastSquaresSamplesMax][4]int

	leftRefFrame, aboveRefFrame [2]int
	leftIntra, aboveIntra       bool
	leftSingle, aboveSingle     bool
}

// smv is a motion vector as the frame's arrays store it. Valid vectors
// have at most 15 bits.
type smv [2]int16

func (m smv) mv() mv { return mv{int(m[0]), int(m[1])} }

// motionFieldState holds the projected motion of the reference frames, by
// 8x8 block. MotionFieldMvs[ref] of the specification is the vector scaled
// to the distance of ref, which is done when it is read.
type motionFieldState struct {
	w8, h8 int
	mvs    []smv
	dist   []int8                 // the frames that the vector spans, 0 where there is none
	refs   [totalRefsPerFrame]int // the distance of each reference frame from this one
}

func (mf *motionFieldState) at(ref, i int) (mv, bool) {
	d := mf.dist[i]
	if d == 0 {
		return mv{}, false
	}
	return getMvProjection(mf.mvs[i].mv(), mf.refs[ref], int(d)), true
}

// findMvStack is the find MV stack process (7.10.2).
func (t *tileState) findMvStack(isCompound bool) {
	s := &t.inter
	bw4, bh4 := t.bw4, t.bh4
	s.numMvFound = 0
	s.newMvCount = 0
	s.globalMvs[1] = mv{}
	s.globalMvs[0] = t.setupGlobalMv(0)
	if isCompound {
		s.globalMvs[1] = t.setupGlobalMv(1)
	}
	s.foundMatch = false
	t.scanRow(-1, isCompound)
	foundAboveMatch := s.foundMatch
	s.foundMatch = false
	t.scanCol(-1, isCompound)
	foundLeftMatch := s.foundMatch
	s.foundMatch = false
	if max(bw4, bh4) <= 16 {
		t.scanPoint(-1, bw4, isCompound)
	}
	if s.foundMatch {
		foundAboveMatch = true
	}
	s.closeMatches = b2i(foundAboveMatch) + b2i(foundLeftMatch)
	numNearest := s.numMvFound
	numNew := s.newMvCount
	for i := 0; i < numNearest; i++ {
		s.weightStack[i] += refCatLevel
	}
	s.zeroMvContext = 0
	if t.fh.useRefFrameMvs {
		t.temporalScan(isCompound)
	}
	t.scanPoint(-1, -1, isCompound)
	if s.foundMatch {
		foundAboveMatch = true
	}
	s.foundMatch = false
	t.scanRow(-3, isCompound)
	if s.foundMatch {
		foundAboveMatch = true
	}
	s.foundMatch = false
	t.scanCol(-3, isCompound)
	if s.foundMatch {
		foundLeftMatch = true
	}
	s.foundMatch = false
	if bh4 > 1 {
		t.scanRow(-5, isCompound)
	}
	if s.foundMatch {
		foundAboveMatch = true
	}
	s.foundMatch = false
	if bw4 > 1 {
		t.scanCol(-5, isCompound)
	}
	if s.foundMatch {
		foundLeftMatch = true
	}
	s.totalMatches = b2i(foundAboveMatch) + b2i(foundLeftMatch)
	t.sortStack(0, numNearest, isCompound)
	t.sortStack(numNearest, s.numMvFound, isCompound)
	if s.numMvFound < 2 {
		t.extraSearch(isCompound)
	}
	t.contextAndClamping(isCompound, numNew)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// setupGlobalMv is the setup global MV process (7.10.2.1).
func (t *tileState) setupGlobalMv(refList int) mv {
	h := t.fh
	ref := t.refFrame[refList]
	var m mv
	typ := identity
	if ref != intraFrame {
		typ = h.gmType[ref]
	}
	switch {
	case ref == intraFrame || typ == identity:
	case typ == translation:
		m[0] = h.gmParams[ref][0] >> (warpedmodelPrecBits - 3)
		m[1] = h.gmParams[ref][1] >> (warpedmodelPrecBits - 3)
	default:
		x := t.miCol*4 + blockWidth(t.miSize)/2 - 1
		y := t.miRow*4 + blockHeight(t.miSize)/2 - 1
		g := &h.gmParams[ref]
		x64, y64 := int64(x), int64(y)
		xc := int64(g[2]-(1<<warpedmodelPrecBits))*x64 + int64(g[3])*y64 + int64(g[0])
		yc := int64(g[4])*x64 + int64(g[5]-(1<<warpedmodelPrecBits))*y64 + int64(g[1])
		if h.allowHighPrecisionM {
			m[0] = int(round2Signedw(yc, warpedmodelPrecBits-3))
			m[1] = int(round2Signedw(xc, warpedmodelPrecBits-3))
		} else {
			m[0] = int(round2Signedw(yc, warpedmodelPrecBits-2)) * 2
			m[1] = int(round2Signedw(xc, warpedmodelPrecBits-2)) * 2
		}
	}
	t.lowerMvPrecision(&m)
	return m
}

// scanRow is the scan row process (7.10.2.2).
func (t *tileState) scanRow(deltaRow int, isCompound bool) {
	bw4 := t.bw4
	end4 := min(bw4, t.miCols-t.miCol, 16)
	deltaCol := 0
	useStep16 := bw4 >= 16
	if abs(deltaRow) > 1 {
		deltaRow += t.miRow & 1
		deltaCol = 1 - (t.miCol & 1)
	}
	for i := 0; i < end4; {
		mvRow := t.miRow + deltaRow
		mvCol := t.miCol + deltaCol + i
		if !t.isInside(mvRow, mvCol) {
			break
		}
		l := min(bw4, int(num4x4BlocksWide[t.miSizes[t.mi(mvRow, mvCol)]]))
		if abs(deltaRow) > 1 {
			l = max(2, l)
		}
		if useStep16 {
			l = max(4, l)
		}
		t.addRefMvCandidate(mvRow, mvCol, isCompound, l*2)
		i += l
	}
}

// scanCol is the scan col process (7.10.2.3).
func (t *tileState) scanCol(deltaCol int, isCompound bool) {
	bh4 := t.bh4
	end4 := min(bh4, t.miRows-t.miRow, 16)
	deltaRow := 0
	useStep16 := bh4 >= 16
	if abs(deltaCol) > 1 {
		deltaRow = 1 - (t.miRow & 1)
		deltaCol += t.miCol & 1
	}
	for i := 0; i < end4; {
		mvRow := t.miRow + deltaRow + i
		mvCol := t.miCol + deltaCol
		if !t.isInside(mvRow, mvCol) {
			break
		}
		l := min(bh4, int(num4x4BlocksHigh[t.miSizes[t.mi(mvRow, mvCol)]]))
		if abs(deltaCol) > 1 {
			l = max(2, l)
		}
		if useStep16 {
			l = max(4, l)
		}
		t.addRefMvCandidate(mvRow, mvCol, isCompound, l*2)
		i += l
	}
}

// written reports whether RefFrames[r][c] has been written for this frame.
func (t *tileState) written(r, c int) bool { return t.refFrames[t.mi(r, c)][0] != unwritten }

// unwritten marks RefFrames entries not yet written for this frame (a real
// RefFrame[0] is never NONE).
const unwritten = none

// scanPoint is the scan point process (7.10.2.4).
func (t *tileState) scanPoint(deltaRow, deltaCol int, isCompound bool) {
	mvRow := t.miRow + deltaRow
	mvCol := t.miCol + deltaCol
	if t.isInside(mvRow, mvCol) && t.written(mvRow, mvCol) {
		t.addRefMvCandidate(mvRow, mvCol, isCompound, 4)
	}
}

// temporalScan is the temporal scan process (7.10.2.5).
func (t *tileState) temporalScan(isCompound bool) {
	bw4, bh4 := t.bw4, t.bh4
	stepW4 := 2
	if bw4 >= 16 {
		stepW4 = 4
	}
	stepH4 := 2
	if bh4 >= 16 {
		stepH4 = 4
	}
	for dr := 0; dr < min(bh4, 16); dr += stepH4 {
		for dc := 0; dc < min(bw4, 16); dc += stepW4 {
			t.addTplRefMv(dr, dc, isCompound)
		}
	}
	allowExtension := bh4 >= int(num4x4BlocksHigh[block8x8]) && bh4 < int(num4x4BlocksHigh[block64x64]) &&
		bw4 >= int(num4x4BlocksWide[block8x8]) && bw4 < int(num4x4BlocksWide[block64x64])
	if allowExtension {
		pos := [3][2]int{{bh4, -2}, {bh4, bw4}, {bh4 - 2, bw4}}
		for _, p := range pos {
			row := (t.miRow & 15) + p[0]
			col := (t.miCol & 15) + p[1]
			if row >= 0 && row < 16 && col >= 0 && col < 16 {
				t.addTplRefMv(p[0], p[1], isCompound)
			}
		}
	}
}

// addTplRefMv is the temporal sample process (7.10.2.6).
func (t *tileState) addTplRefMv(deltaRow, deltaCol int, isCompound bool) {
	s := &t.inter
	mvRow := (t.miRow + deltaRow) | 1
	mvCol := (t.miCol + deltaCol) | 1
	if !t.isInside(mvRow, mvCol) {
		return
	}
	mf := &t.motionField
	i8 := (mvRow>>1)*mf.w8 + mvCol>>1
	if deltaRow == 0 && deltaCol == 0 {
		s.zeroMvContext = 1
	}
	if !isCompound {
		cand, ok := mf.at(t.refFrame[0], i8)
		if !ok {
			return
		}
		t.lowerMvPrecision(&cand)
		if deltaRow == 0 && deltaCol == 0 {
			if abs(cand[0]-s.globalMvs[0][0]) >= 16 || abs(cand[1]-s.globalMvs[0][1]) >= 16 {
				s.zeroMvContext = 1
			} else {
				s.zeroMvContext = 0
			}
		}
		idx := 0
		for idx < s.numMvFound && cand != s.refStackMv[idx][0] {
			idx++
		}
		if idx < s.numMvFound {
			s.weightStack[idx] += 2
		} else if s.numMvFound < maxRefMvStackSize {
			s.refStackMv[s.numMvFound][0] = cand
			s.weightStack[s.numMvFound] = 2
			s.numMvFound++
		}
		return
	}
	c0, ok := mf.at(t.refFrame[0], i8)
	if !ok {
		return
	}
	c1, _ := mf.at(t.refFrame[1], i8)
	t.lowerMvPrecision(&c0)
	t.lowerMvPrecision(&c1)
	if deltaRow == 0 && deltaCol == 0 {
		g := &s.globalMvs
		if abs(c0[0]-g[0][0]) >= 16 || abs(c0[1]-g[0][1]) >= 16 ||
			abs(c1[0]-g[1][0]) >= 16 || abs(c1[1]-g[1][1]) >= 16 {
			s.zeroMvContext = 1
		} else {
			s.zeroMvContext = 0
		}
	}
	idx := 0
	for idx < s.numMvFound && (c0 != s.refStackMv[idx][0] || c1 != s.refStackMv[idx][1]) {
		idx++
	}
	if idx < s.numMvFound {
		s.weightStack[idx] += 2
	} else if s.numMvFound < maxRefMvStackSize {
		s.refStackMv[s.numMvFound] = [2]mv{c0, c1}
		s.weightStack[s.numMvFound] = 2
		s.numMvFound++
	}
}

// addRefMvCandidate is the add reference motion vector process (7.10.2.7).
func (t *tileState) addRefMvCandidate(mvRow, mvCol int, isCompound bool, weight int) {
	i := t.mi(mvRow, mvCol)
	if !t.isInters[i] {
		return
	}
	rf := t.refFrames[i]
	if !isCompound {
		for candList := 0; candList < 2; candList++ {
			if int(rf[candList]) == t.refFrame[0] {
				t.searchStack(i, candList, weight)
			}
		}
		return
	}
	if int(rf[0]) == t.refFrame[0] && int(rf[1]) == t.refFrame[1] {
		t.compoundSearchStack(i, weight)
	}
}

func hasNewmv(mode int) bool {
	switch mode {
	case newmv, newNewmv, nearNewmv, newNearmv, nearestNewmv, newNearestmv:
		return true
	}
	return false
}

// searchStack is the search stack process (7.10.2.8).
func (t *tileState) searchStack(i, candList, weight int) {
	s := &t.inter
	candMode := int(t.yModes[i])
	candSize := int(t.miSizes[i])
	large := min(blockWidth(candSize), blockHeight(candSize)) >= 8
	var cand mv
	if (candMode == globalmv || candMode == globalGlobalmv) && t.fh.gmType[t.refFrame[0]] > translation && large {
		cand = s.globalMvs[0]
	} else {
		cand = t.mvs[i][candList].mv()
	}
	t.lowerMvPrecision(&cand)
	if hasNewmv(candMode) {
		s.newMvCount++
	}
	s.foundMatch = true
	idx := 0
	for idx < s.numMvFound && cand != s.refStackMv[idx][0] {
		idx++
	}
	if idx < s.numMvFound {
		s.weightStack[idx] += weight
	} else if s.numMvFound < maxRefMvStackSize {
		s.refStackMv[s.numMvFound][0] = cand
		s.weightStack[s.numMvFound] = weight
		s.numMvFound++
	}
}

// compoundSearchStack is the compound search stack process (7.10.2.9).
func (t *tileState) compoundSearchStack(i, weight int) {
	s := &t.inter
	cand := [2]mv{t.mvs[i][0].mv(), t.mvs[i][1].mv()}
	candMode := int(t.yModes[i])
	if candMode == globalGlobalmv {
		for l := 0; l < 2; l++ {
			if t.fh.gmType[t.refFrame[l]] > translation {
				cand[l] = s.globalMvs[l]
			}
		}
	}
	t.lowerMvPrecision(&cand[0])
	t.lowerMvPrecision(&cand[1])
	s.foundMatch = true
	idx := 0
	for idx < s.numMvFound && cand != s.refStackMv[idx] {
		idx++
	}
	if idx < s.numMvFound {
		s.weightStack[idx] += weight
	} else if s.numMvFound < maxRefMvStackSize {
		s.refStackMv[s.numMvFound] = cand
		s.weightStack[s.numMvFound] = weight
		s.numMvFound++
	}
	if hasNewmv(candMode) {
		s.newMvCount++
	}
}

// lowerMvPrecision is the lower precision process (7.10.2.10).
func (t *tileState) lowerMvPrecision(m *mv) {
	h := t.fh
	if h.allowHighPrecisionM {
		return
	}
	for i := 0; i < 2; i++ {
		if h.forceIntegerMv {
			a := abs(m[i])
			aInt := (a + 3) >> 3
			if m[i] > 0 {
				m[i] = aInt << 3
			} else {
				m[i] = -(aInt << 3)
			}
		} else if m[i]&1 != 0 {
			if m[i] > 0 {
				m[i]--
			} else {
				m[i]++
			}
		}
	}
}

// sortStack is the sorting process (7.10.2.11).
func (t *tileState) sortStack(start, end int, isCompound bool) {
	s := &t.inter
	for end > start {
		newEnd := start
		for idx := start + 1; idx < end; idx++ {
			if s.weightStack[idx-1] < s.weightStack[idx] {
				s.weightStack[idx-1], s.weightStack[idx] = s.weightStack[idx], s.weightStack[idx-1]
				s.refStackMv[idx-1][0], s.refStackMv[idx][0] = s.refStackMv[idx][0], s.refStackMv[idx-1][0]
				if isCompound {
					s.refStackMv[idx-1][1], s.refStackMv[idx][1] = s.refStackMv[idx][1], s.refStackMv[idx-1][1]
				}
				newEnd = idx
			}
		}
		end = newEnd
	}
}

// extraSearch is the extra search process (7.10.2.12).
func (t *tileState) extraSearch(isCompound bool) {
	s := &t.inter
	s.refIdCount = [2]int{}
	s.refDiffCount = [2]int{}
	w4 := min(16, t.bw4, t.miCols-t.miCol)
	h4 := min(16, t.bh4, t.miRows-t.miRow)
	num4x4 := min(w4, h4)
	for pass := 0; pass < 2; pass++ {
		idx := 0
		for idx < num4x4 && s.numMvFound < 2 {
			var mvRow, mvCol int
			if pass == 0 {
				mvRow, mvCol = t.miRow-1, t.miCol+idx
			} else {
				mvRow, mvCol = t.miRow+idx, t.miCol-1
			}
			if !t.isInside(mvRow, mvCol) {
				break
			}
			t.addExtraMvCandidate(mvRow, mvCol, isCompound)
			if pass == 0 {
				idx += int(num4x4BlocksWide[t.miSizes[t.mi(mvRow, mvCol)]])
			} else {
				idx += int(num4x4BlocksHigh[t.miSizes[t.mi(mvRow, mvCol)]])
			}
		}
	}
	if isCompound {
		var combined [2][2]mv
		for list := 0; list < 2; list++ {
			n := 0
			for idx := 0; idx < s.refIdCount[list]; idx++ {
				combined[n][list] = s.refIdMvs[list][idx]
				n++
			}
			for idx := 0; idx < s.refDiffCount[list] && n < 2; idx++ {
				combined[n][list] = s.refDiffMvs[list][idx]
				n++
			}
			for n < 2 {
				combined[n][list] = s.globalMvs[list]
				n++
			}
		}
		if s.numMvFound == 1 {
			if combined[0][0] == s.refStackMv[0][0] && combined[0][1] == s.refStackMv[0][1] {
				s.refStackMv[s.numMvFound] = combined[1]
			} else {
				s.refStackMv[s.numMvFound] = combined[0]
			}
			s.weightStack[s.numMvFound] = 2
			s.numMvFound++
		} else {
			for idx := 0; idx < 2; idx++ {
				s.refStackMv[s.numMvFound] = combined[idx]
				s.weightStack[s.numMvFound] = 2
				s.numMvFound++
			}
		}
		return
	}
	for idx := s.numMvFound; idx < 2; idx++ {
		s.refStackMv[idx][0] = s.globalMvs[0]
	}
}

// addExtraMvCandidate is the add extra MV candidate process (7.10.2.13).
func (t *tileState) addExtraMvCandidate(mvRow, mvCol int, isCompound bool) {
	s := &t.inter
	h := t.fh
	i := t.mi(mvRow, mvCol)
	if isCompound {
		for candList := 0; candList < 2; candList++ {
			candRef := int(t.refFrames[i][candList])
			if candRef <= intraFrame {
				continue
			}
			for list := 0; list < 2; list++ {
				cand := t.mvs[i][candList].mv()
				if candRef == t.refFrame[list] && s.refIdCount[list] < 2 {
					s.refIdMvs[list][s.refIdCount[list]] = cand
					s.refIdCount[list]++
				} else if s.refDiffCount[list] < 2 {
					if h.refFrameSignBias[candRef] != h.refFrameSignBias[t.refFrame[list]] {
						cand[0] *= -1
						cand[1] *= -1
					}
					s.refDiffMvs[list][s.refDiffCount[list]] = cand
					s.refDiffCount[list]++
				}
			}
		}
		return
	}
	for candList := 0; candList < 2; candList++ {
		candRef := int(t.refFrames[i][candList])
		if candRef <= intraFrame {
			continue
		}
		cand := t.mvs[i][candList].mv()
		if h.refFrameSignBias[candRef] != h.refFrameSignBias[t.refFrame[0]] {
			cand[0] *= -1
			cand[1] *= -1
		}
		idx := 0
		for idx < s.numMvFound && cand != s.refStackMv[idx][0] {
			idx++
		}
		if idx == s.numMvFound {
			s.refStackMv[idx][0] = cand
			s.weightStack[idx] = 2
			s.numMvFound++
		}
	}
}

func (t *tileState) clampMvRow(v, border int) int {
	top := -(t.miRow * 4 * 8)
	bottom := (t.miRows - t.bh4 - t.miRow) * 4 * 8
	return clip3(top-border, bottom+border, v)
}

func (t *tileState) clampMvCol(v, border int) int {
	left := -(t.miCol * 4 * 8)
	right := (t.miCols - t.bw4 - t.miCol) * 4 * 8
	return clip3(left-border, right+border, v)
}

// contextAndClamping is the context and clamping process (7.10.2.14).
func (t *tileState) contextAndClamping(isCompound bool, numNew int) {
	s := &t.inter
	bw, bh := blockWidth(t.miSize), blockHeight(t.miSize)
	for idx := 0; idx < s.numMvFound; idx++ {
		z := 0
		if idx+1 < s.numMvFound {
			w0, w1 := s.weightStack[idx], s.weightStack[idx+1]
			if w0 >= refCatLevel {
				if w1 < refCatLevel {
					z = 1
				}
			} else {
				z = 2
			}
		}
		s.drlCtxStack[idx] = z
	}
	for list := 0; list < 1+b2i(isCompound); list++ {
		for idx := 0; idx < s.numMvFound; idx++ {
			m := &s.refStackMv[idx][list]
			m[0] = t.clampMvRow(m[0], mvBorder+bh*8)
			m[1] = t.clampMvCol(m[1], mvBorder+bw*8)
		}
	}
	switch s.closeMatches {
	case 0:
		s.newMvContext = min(s.totalMatches, 1)
		s.refMvContext = s.totalMatches
	case 1:
		s.newMvContext = 3 - min(numNew, 1)
		s.refMvContext = 2 + s.totalMatches
	default:
		s.newMvContext = 5 - min(numNew, 1)
		s.refMvContext = 5
	}
}

// hasOverlappableCandidates is 7.10.3.
func (t *tileState) hasOverlappableCandidates() bool {
	if t.availU {
		for x4 := t.miCol; x4 < min(t.miCols, t.miCol+t.bw4); x4 += 2 {
			if t.refFrames[t.mi(t.miRow-1, x4|1)][0] > intraFrame {
				return true
			}
		}
	}
	if t.availL {
		for y4 := t.miRow; y4 < min(t.miRows, t.miRow+t.bh4); y4 += 2 {
			if t.refFrames[t.mi(y4|1, t.miCol-1)][0] > intraFrame {
				return true
			}
		}
	}
	return false
}

// findWarpSamples is the find warp samples process (7.10.4).
func (t *tileState) findWarpSamples() {
	s := &t.inter
	s.numSamples = 0
	s.numSamplesScanned = 0
	w4, h4 := t.bw4, t.bh4
	doTopLeft, doTopRight := true, true
	if t.availU {
		srcW := int(num4x4BlocksWide[t.miSizes[t.mi(t.miRow-1, t.miCol)]])
		if w4 <= srcW {
			colOffset := -(t.miCol & (srcW - 1))
			if colOffset < 0 {
				doTopLeft = false
			}
			if colOffset+srcW > w4 {
				doTopRight = false
			}
			t.addSample(-1, 0)
		} else {
			for i, step := 0, 0; i < min(w4, t.miCols-t.miCol); i += step {
				srcW = int(num4x4BlocksWide[t.miSizes[t.mi(t.miRow-1, t.miCol+i)]])
				step = min(w4, srcW)
				t.addSample(-1, i)
			}
		}
	}
	if t.availL {
		srcH := int(num4x4BlocksHigh[t.miSizes[t.mi(t.miRow, t.miCol-1)]])
		if h4 <= srcH {
			rowOffset := -(t.miRow & (srcH - 1))
			if rowOffset < 0 {
				doTopLeft = false
			}
			t.addSample(0, -1)
		} else {
			for i, step := 0, 0; i < min(h4, t.miRows-t.miRow); i += step {
				srcH = int(num4x4BlocksHigh[t.miSizes[t.mi(t.miRow+i, t.miCol-1)]])
				step = min(h4, srcH)
				t.addSample(i, -1)
			}
		}
	}
	if doTopLeft {
		t.addSample(-1, -1)
	}
	if doTopRight && max(w4, h4) <= 16 {
		t.addSample(-1, w4)
	}
	if s.numSamples == 0 && s.numSamplesScanned > 0 {
		s.numSamples = 1
	}
}

// addSample is the add sample process (7.10.4.2).
func (t *tileState) addSample(deltaRow, deltaCol int) {
	s := &t.inter
	if s.numSamplesScanned >= leastSquaresSamplesMax {
		return
	}
	mvRow := t.miRow + deltaRow
	mvCol := t.miCol + deltaCol
	if !t.isInside(mvRow, mvCol) || !t.written(mvRow, mvCol) {
		return
	}
	rf := t.refFrames[t.mi(mvRow, mvCol)]
	if int(rf[0]) != t.refFrame[0] || int(rf[1]) != none {
		return
	}
	candSz := int(t.miSizes[t.mi(mvRow, mvCol)])
	candW4 := int(num4x4BlocksWide[candSz])
	candH4 := int(num4x4BlocksHigh[candSz])
	candRow := mvRow &^ (candH4 - 1)
	candCol := mvCol &^ (candW4 - 1)
	midY := candRow*4 + candH4*2 - 1
	midX := candCol*4 + candW4*2 - 1
	threshold := clip3(16, 112, max(blockWidth(t.miSize), blockHeight(t.miSize)))
	cm := t.mvs[t.mi(candRow, candCol)][0].mv()
	mvDiffRow := abs(cm[0] - t.mvv[0][0])
	mvDiffCol := abs(cm[1] - t.mvv[0][1])
	valid := mvDiffRow+mvDiffCol <= threshold
	s.numSamplesScanned++
	if !valid && s.numSamplesScanned > 1 {
		return
	}
	s.candList[s.numSamples] = [4]int{midY * 8, midX * 8, midY*8 + cm[0], midX*8 + cm[1]}
	if valid {
		s.numSamples++
	}
}

// getMvProjection is the get MV projection process (7.9.3).
func getMvProjection(m mv, numerator, denominator int) mv {
	cd := min(maxFrameDistance, denominator)
	cn := clip3(-maxFrameDistance, maxFrameDistance, numerator)
	var p mv
	for i := 0; i < 2; i++ {
		scaled := round2Signedw(int64(m[i])*int64(cn)*int64(divMult[cd]), 14)
		p[i] = int(max(-(1<<14)+1, min((1<<14)-1, scaled)))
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

// motionFieldEstimation is the motion field estimation process (7.9).
func (d *Decoder) motionFieldEstimation() {
	t := d.cur
	h := &d.fh
	mf := &t.motionField
	mf.w8, mf.h8 = t.miCols>>1, t.miRows>>1
	n := mf.w8 * mf.h8 // MiCols and MiRows are even
	mf.mvs = grow(mf.mvs, n)
	mf.dist = grow(mf.dist, n)
	clear(mf.dist)
	for ref := lastFrame; ref <= altrefFrame; ref++ {
		mf.refs[ref] = d.seq.relativeDist(h.orderHint, h.orderHints[ref])
	}
	lastIdx := h.refFrameIdx[0]
	curGoldOrderHint := h.orderHints[goldenFrame]
	lastAltOrderHint := d.ref[lastIdx].savedOrderHints[altrefFrame]
	if lastAltOrderHint != curGoldOrderHint {
		d.projection(lastFrame, -1)
	}
	refStamp := mfmvStackSize - 2
	if d.seq.relativeDist(h.orderHints[bwdrefFrame], h.orderHint) > 0 {
		if d.projection(bwdrefFrame, 1) {
			refStamp--
		}
	}
	if d.seq.relativeDist(h.orderHints[altref2Frame], h.orderHint) > 0 {
		if d.projection(altref2Frame, 1) {
			refStamp--
		}
	}
	if d.seq.relativeDist(h.orderHints[altrefFrame], h.orderHint) > 0 && refStamp >= 0 {
		if d.projection(altrefFrame, 1) {
			refStamp--
		}
	}
	if refStamp >= 0 {
		d.projection(last2Frame, -1)
	}
}

// projection is the projection process (7.9.2).
func (d *Decoder) projection(src, dstSign int) bool {
	t := d.cur
	h := &d.fh
	mf := &t.motionField
	srcIdx := h.refFrameIdx[src-lastFrame]
	ref := &d.ref[srcIdx]
	if ref.miRows != t.miRows || ref.miCols != t.miCols || ref.frameType == intraOnlyFrame || ref.frameType == keyFrame {
		return false
	}
	w8, h8 := mf.w8, mf.h8
	refToCur := d.seq.relativeDist(h.orderHints[src], h.orderHint)
	if abs(refToCur) > maxFrameDistance {
		return true
	}
	var refOffsets [totalRefsPerFrame]int
	for r := lastFrame; r <= altrefFrame; r++ {
		refOffsets[r] = d.seq.relativeDist(h.orderHints[src], ref.savedOrderHints[r])
	}
	for y8 := 0; y8 < h8; y8++ {
		refs := ref.savedRefFrames[y8*w8:][:w8]
		mvs := ref.savedMvs[y8*w8:][:len(refs)]
		for x8, r := range refs {
			if r <= intraFrame {
				continue
			}
			refOffset := refOffsets[r&7]
			if refOffset > maxFrameDistance || refOffset <= 0 {
				continue
			}
			m := mvs[x8]
			proj := getMvProjection(m.mv(), refToCur*dstSign, refOffset)
			posY8, ok := project(y8, proj[0], dstSign, h8, maxOffsetHeight)
			if !ok {
				continue
			}
			posX8, ok := project(x8, proj[1], dstSign, w8, maxOffsetWidth)
			if !ok {
				continue
			}
			mf.mvs[posY8*w8+posX8] = m
			mf.dist[posY8*w8+posX8] = int8(refOffset)
		}
	}
	return true
}

// motionFieldStorage is the motion field motion vector storage process
// (7.19). Only the vectors that the projection reads are kept: those of the
// bottom right 4x4 block of each 8x8 block.
func (d *Decoder) motionFieldStorage() {
	t := d.cur
	h := &d.fh
	var use [totalRefsPerFrame]bool
	for r := lastFrame; r <= altrefFrame; r++ {
		if h.frameIsIntra {
			break
		}
		use[r] = d.seq.relativeDist(d.ref[h.refFrameIdx[r-lastFrame]].orderHint, h.orderHint) < 0
	}
	w8 := t.miCols >> 1
	for y8 := 0; y8 < t.miRows>>1; y8++ {
		base := (2*y8+1)*t.miCols + 1
		for x8 := 0; x8 < w8; x8++ {
			i := base + 2*x8
			ref, m := int8(none), smv{}
			for list, r := range t.refFrames[i] {
				if r <= intraFrame || !use[r&7] {
					continue
				}
				v := t.mvs[i][list]
				if abs(int(v[0])) <= refmvsLimit && abs(int(v[1])) <= refmvsLimit {
					ref, m = r, v
				}
			}
			t.mfRefFrames[y8*w8+x8] = ref
			t.mfMvs[y8*w8+x8] = m
		}
	}
}
