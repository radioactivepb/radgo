//go:build av1wip

package av1

// loopFilterFrame is the loop filter process (7.14) over CurrFrame.
func (d *Decoder) loopFilterFrame() {
	t := d.cur
	h := &d.fh
	for plane := 0; plane < t.numPlanes; plane++ {
		if plane != 0 && h.loopFilterLevel[1+plane] == 0 {
			continue
		}
		rowStep, colStep := 1, 1
		if plane > 0 {
			rowStep, colStep = 1<<t.subY, 1<<t.subX
		}
		for pass := 0; pass < 2; pass++ {
			for row := 0; row < t.miRows; row += rowStep {
				for col := 0; col < t.miCols; col += colStep {
					t.loopFilterEdge(plane, pass, row, col)
				}
			}
		}
	}
}

func (t *frameState) loopFilterEdge(plane, pass, row, col int) {
	h := t.fh
	subX, subY := t.planeSub(plane)
	dx, dy := 1, 0
	if pass == 1 {
		dx, dy = 0, 1
	}
	x := col * miSize
	y := row * miSize
	row |= subY
	col |= subX
	switch {
	case x >= h.frameWidth, y >= h.frameHeight:
		return
	case pass == 0 && x == 0, pass == 1 && y == 0:
		return
	}
	xP := x >> subX
	yP := y >> subY
	prevRow := row - (dy << subY)
	prevCol := col - (dx << subX)
	i := t.mi(row, col)
	ms := int(t.miSizes[i])
	txSz := int(t.lfTxSizes[plane][(row>>subY)*t.miCols+(col>>subX)])
	planeSize := t.planeResidualSize(ms, plane)
	skip := t.skips[i]
	isIntra := t.refFrames[i][0] <= intraFrame
	prevTxSz := int(t.lfTxSizes[plane][(prevRow>>subY)*t.miCols+(prevCol>>subX)])
	isBlockEdge := false
	isTxEdge := false
	if pass == 0 {
		isBlockEdge = xP%blockWidth(planeSize) == 0
		isTxEdge = xP%int(txWidth[txSz]) == 0
	} else {
		isBlockEdge = yP%blockHeight(planeSize) == 0
		isTxEdge = yP%int(txHeight[txSz]) == 0
	}
	if !isTxEdge || !(isBlockEdge || !skip || isIntra) {
		return
	}
	var baseSize int
	if pass == 0 {
		baseSize = min(int(txWidth[prevTxSz]), int(txWidth[txSz]))
	} else {
		baseSize = min(int(txHeight[prevTxSz]), int(txHeight[txSz]))
	}
	filterSize := min(16, baseSize)
	if plane > 0 {
		filterSize = min(8, baseSize)
	}
	lvl, limit, blimit, thresh := t.filterStrength(row, col, plane, pass)
	if lvl == 0 {
		lvl, limit, blimit, thresh = t.filterStrength(prevRow, prevCol, plane, pass)
	}
	if lvl == 0 {
		return
	}
	pb := &t.frame.planes[plane]
	step := dx + dy*pb.stride // offset across the edge
	along := dy + dx*pb.stride
	base := yP*pb.stride + xP
	for k := 0; k < miSize; k++ {
		t.sampleFilter(pb.pix, base+k*along, step, plane, limit, blimit, thresh, filterSize)
	}
}

func (t *frameState) filterStrength(row, col, plane, pass int) (lvl, limit, blimit, thresh int) {
	h := t.fh
	i := t.mi(row, col)
	segment := int(t.segmentIDs[i])
	ref := int(t.refFrames[i][0])
	mode := int(t.yModes[i])
	modeType := 0
	if mode >= nearestmv && mode != globalmv && mode != globalGlobalmv {
		modeType = 1
	}
	idx := pass
	if plane > 0 {
		idx = plane + 1
	}
	deltaLF := int(t.deltaLFs[i][0])
	if h.deltaLfMulti {
		deltaLF = int(t.deltaLFs[i][idx])
	}
	lvlSeg := clip3(0, maxLoopFilter, deltaLF+h.loopFilterLevel[idx])
	feature := segLvlAltLfYV + idx
	if h.segmentationEnabled && h.featureEnabled[segment][feature] {
		lvlSeg = clip3(0, maxLoopFilter, h.featureData[segment][feature]+lvlSeg)
	}
	if h.loopFilterDeltaEnabled {
		nShift := uint(lvlSeg >> 5)
		if ref == intraFrame {
			lvlSeg += h.loopFilterRefDeltas[intraFrame] << nShift
		} else if ref > intraFrame {
			lvlSeg += h.loopFilterRefDeltas[ref]<<nShift + h.loopFilterModeDeltas[modeType]<<nShift
		}
		lvlSeg = clip3(0, maxLoopFilter, lvlSeg)
	}
	lvl = lvlSeg
	shift := uint(0)
	if h.loopFilterSharpness > 4 {
		shift = 2
	} else if h.loopFilterSharpness > 0 {
		shift = 1
	}
	if h.loopFilterSharpness > 0 {
		limit = clip3(1, 9-h.loopFilterSharpness, lvl>>shift)
	} else {
		limit = max(1, lvl>>shift)
	}
	blimit = 2*(lvl+2) + limit
	thresh = lvl >> 4
	return
}

// sampleFilter filters across one sample position; pix[pos] is q0 and
// pix[pos-step] is p0.
func (t *frameState) sampleFilter(pix []uint16, pos, step, plane, limit, blimit, thresh, filterSize int) {
	bd := t.bitDepth
	s := func(k int) int { return int(pix[pos+k*step]) }
	q0, q1, q2, q3 := s(0), s(1), s(2), s(3)
	p0, p1, p2, p3 := s(-1), s(-2), s(-3), s(-4)
	sh := uint(bd - 8)
	threshBd := thresh << sh
	hev := abs(p1-p0) > threshBd || abs(q1-q0) > threshBd
	filterLen := 16
	switch {
	case filterSize == 4:
		filterLen = 4
	case plane != 0:
		filterLen = 6
	case filterSize == 8:
		filterLen = 8
	}
	limitBd := limit << sh
	blimitBd := blimit << sh
	mask := abs(p1-p0) > limitBd || abs(q1-q0) > limitBd || abs(p0-q0)*2+abs(p1-q1)/2 > blimitBd
	if filterLen >= 6 {
		mask = mask || abs(p2-p1) > limitBd || abs(q2-q1) > limitBd
	}
	if filterLen >= 8 {
		mask = mask || abs(p3-p2) > limitBd || abs(q3-q2) > limitBd
	}
	if mask {
		return
	}
	one := 1 << sh
	flat := false
	if filterSize >= 8 {
		m := abs(p1-p0) > one || abs(q1-q0) > one || abs(p2-p0) > one || abs(q2-q0) > one
		if filterLen >= 8 {
			m = m || abs(p3-p0) > one || abs(q3-q0) > one
		}
		flat = !m
	}
	flat2 := false
	if filterSize >= 16 {
		q4, q5, q6 := s(4), s(5), s(6)
		p4, p5, p6 := s(-5), s(-6), s(-7)
		m := abs(p6-p0) > one || abs(q6-q0) > one || abs(p5-p0) > one || abs(q5-q0) > one ||
			abs(p4-p0) > one || abs(q4-q0) > one
		flat2 = !m
	}
	switch {
	case filterSize == 4 || !flat:
		narrowFilter(pix, pos, step, bd, hev)
	case filterSize == 8 || !flat2:
		wideFilter(pix, pos, step, plane, 3)
	default:
		wideFilter(pix, pos, step, plane, 4)
	}
}

func narrowFilter(pix []uint16, pos, step, bd int, hev bool) {
	lo := -(1 << (bd - 1))
	hi := 1<<(bd-1) - 1
	c := func(v int) int { return clip3(lo, hi, v) }
	off := 0x80 << (bd - 8)
	ps1 := int(pix[pos-2*step]) - off
	ps0 := int(pix[pos-step]) - off
	qs0 := int(pix[pos]) - off
	qs1 := int(pix[pos+step]) - off
	filter := 0
	if hev {
		filter = c(ps1 - qs1)
	}
	filter = c(filter + 3*(qs0-ps0))
	filter1 := c(filter+4) >> 3
	filter2 := c(filter+3) >> 3
	pix[pos] = uint16(c(qs0-filter1) + off)
	pix[pos-step] = uint16(c(ps0+filter2) + off)
	if !hev {
		f := round2(filter1, 1)
		pix[pos+step] = uint16(c(qs1-f) + off)
		pix[pos-2*step] = uint16(c(ps1+f) + off)
	}
}

func wideFilter(pix []uint16, pos, step, plane int, log2Size uint) {
	var n, n2 int
	switch {
	case log2Size == 4:
		n = 6
	case plane == 0:
		n = 3
	default:
		n = 2
	}
	if log2Size == 3 && plane == 0 {
		n2 = 0
	} else {
		n2 = 1
	}
	var F [12]int
	for i := -n; i < n; i++ {
		t := 0
		for j := -n; j <= n; j++ {
			p := clip3(-(n + 1), n, i+j)
			tap := 1
			if abs(j) <= n2 {
				tap = 2
			}
			t += int(pix[pos+p*step]) * tap
		}
		F[i+n] = round2(t, log2Size)
	}
	for i := -n; i < n; i++ {
		pix[pos+i*step] = uint16(F[i+n])
	}
}
