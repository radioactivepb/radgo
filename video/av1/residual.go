//go:build av1wip

package av1

// planeResidualSize is get_plane_residual_size.
func (t *frameState) planeResidualSize(subSize, plane int) int {
	if plane == 0 {
		return subSize
	}
	return int(subsampledSize[subSize][t.subX][t.subY])
}

func (t *frameState) planeSub(plane int) (int, int) {
	if plane == 0 {
		return 0, 0
	}
	return t.subX, t.subY
}

// residual is residual().
func (t *frameState) residual() {
	bw, bh := blockWidth(t.miSize), blockHeight(t.miSize)
	widthChunks := max(1, bw>>6)
	heightChunks := max(1, bh>>6)
	miSizeChunk := t.miSize
	if widthChunks > 1 || heightChunks > 1 {
		miSizeChunk = block64x64
	}
	nplanes := 1
	if t.hasChroma {
		nplanes = 3
	}
	for chunkY := 0; chunkY < heightChunks; chunkY++ {
		for chunkX := 0; chunkX < widthChunks; chunkX++ {
			miRowChunk := t.miRow + chunkY<<4
			miColChunk := t.miCol + chunkX<<4
			for plane := 0; plane < nplanes; plane++ {
				txSz := tx4x4
				if !t.lossless {
					txSz = t.getTxSize(plane, t.txSize)
				}
				stepX := int(txWidth[txSz]) >> 2
				stepY := int(txHeight[txSz]) >> 2
				planeSz := t.planeResidualSize(miSizeChunk, plane)
				num4x4W := int(num4x4BlocksWide[planeSz])
				num4x4H := int(num4x4BlocksHigh[planeSz])
				subX, subY := t.planeSub(plane)
				baseX := (miColChunk >> subX) * miSize
				baseY := (miRowChunk >> subY) * miSize
				if t.isInter && !t.lossless && plane == 0 {
					t.transformTree(baseX, baseY, num4x4W*4, num4x4H*4)
				} else {
					baseXBlock := (t.miCol >> subX) * miSize
					baseYBlock := (t.miRow >> subY) * miSize
					for y := 0; y < num4x4H; y += stepY {
						for x := 0; x < num4x4W; x += stepX {
							t.transformBlock(plane, baseXBlock, baseYBlock, txSz,
								x+((chunkX<<4)>>subX), y+((chunkY<<4)>>subY))
						}
					}
				}
			}
		}
	}
}

// transformBlock is transform_block.
func (t *frameState) transformBlock(plane, baseX, baseY, txSz, x, y int) {
	startX := baseX + 4*x
	startY := baseY + 4*y
	subX, subY := t.planeSub(plane)
	row := (startY << subY) >> miSizeLog2
	col := (startX << subX) >> miSizeLog2
	sbMask := 15
	if t.seq.use128 {
		sbMask = 31
	}
	sbRow := row & sbMask
	sbCol := col & sbMask
	stepX := int(txWidth[txSz]) >> miSizeLog2
	stepY := int(txHeight[txSz]) >> miSizeLog2
	maxX := (t.miCols * miSize) >> subX
	maxY := (t.miRows * miSize) >> subY
	if startX >= maxX || startY >= maxY {
		return
	}
	if !t.isInter {
		if (plane == 0 && t.paletteSizeY != 0) || (plane != 0 && t.paletteSizeUV != 0) {
			t.predictPalette(plane, startX, startY, x, y, txSz)
		} else {
			isCfl := plane > 0 && t.uvMode == uvCflPred
			var mode int
			if plane == 0 {
				mode = t.yMode
			} else if isCfl {
				mode = dcPred
			} else {
				mode = t.uvMode
			}
			log2W := int(txWidthLog2[txSz])
			log2H := int(txHeightLog2[txSz])
			availL, availU := t.availL, t.availU
			if plane > 0 {
				availL, availU = t.availLChroma, t.availUChroma
			}
			t.predictIntra(plane, startX, startY,
				availL || x > 0,
				availU || y > 0,
				t.bd(plane, (sbRow>>subY)-1, (sbCol>>subX)+stepX),
				t.bd(plane, (sbRow>>subY)+stepY, (sbCol>>subX)-1),
				mode, log2W, log2H)
			if isCfl {
				t.predictChromaFromLuma(plane, startX, startY, txSz)
			}
		}
		if plane == 0 {
			t.maxLumaW = startX + stepX*4
			t.maxLumaH = startY + stepY*4
		}
	}
	if !t.skip {
		eob := t.coeffs(plane, startX, startY, txSz)
		if eob > 0 {
			t.reconstruct(plane, startX, startY, txSz)
		}
	}
	lf := t.lfTxSizes[plane]
	bd := &t.blockDecoded[plane]
	for i := 0; i < stepY; i++ {
		rr := (row >> subY) + i
		for j := 0; j < stepX; j++ {
			cc := (col >> subX) + j
			if rr < t.miRows && cc < t.miCols {
				lf[rr*t.miCols+cc] = uint8(txSz)
			}
			bd[((sbRow>>subY)+i+1)*bdStride+(sbCol>>subX)+j+1] = true
		}
	}
}

// transformTree is transform_tree.
func (t *frameState) transformTree(startX, startY, w, h int) {
	maxX := t.miCols * miSize
	maxY := t.miRows * miSize
	if startX >= maxX || startY >= maxY {
		return
	}
	row := startY >> miSizeLog2
	col := startX >> miSizeLog2
	lumaTxSz := int(t.interTxSizes[t.mi(row, col)])
	lumaW := int(txWidth[lumaTxSz])
	lumaH := int(txHeight[lumaTxSz])
	if w <= lumaW && h <= lumaH {
		txSz := findTxSize(w, h)
		t.transformBlock(0, startX, startY, txSz, 0, 0)
		return
	}
	switch {
	case w > h:
		t.transformTree(startX, startY, w/2, h)
		t.transformTree(startX+w/2, startY, w/2, h)
	case w < h:
		t.transformTree(startX, startY, w, h/2)
		t.transformTree(startX, startY+h/2, w, h/2)
	default:
		t.transformTree(startX, startY, w/2, h/2)
		t.transformTree(startX+w/2, startY, w/2, h/2)
		t.transformTree(startX, startY+h/2, w/2, h/2)
		t.transformTree(startX+w/2, startY+h/2, w/2, h/2)
	}
}

// getTxSize is get_tx_size.
func (t *frameState) getTxSize(plane, txSz int) int {
	if plane == 0 {
		return txSz
	}
	uvTx := int(maxTxSizeRect[t.planeResidualSize(t.miSize, plane)])
	if txWidth[uvTx] == 64 || txHeight[uvTx] == 64 {
		if txWidth[uvTx] == 16 {
			return tx16x32
		}
		if txHeight[uvTx] == 16 {
			return tx32x16
		}
		return tx32x32
	}
	return uvTx
}

// getTxSet is get_tx_set.
func (t *frameState) getTxSet(txSz int) int {
	sqr := int(txSizeSqr[txSz])
	sqrUp := int(txSizeSqrUp[txSz])
	if sqrUp > tx32x32 {
		return txSetDctOnly
	}
	if t.isInter {
		if t.fh.reducedTxSet || sqrUp == tx32x32 {
			return txSetInter3
		} else if sqr == tx16x16 {
			return txSetInter2
		}
		return txSetInter1
	}
	if sqrUp == tx32x32 {
		return txSetDctOnly
	} else if t.fh.reducedTxSet {
		return txSetIntra2
	} else if sqr == tx16x16 {
		return txSetIntra2
	}
	return txSetIntra1
}

func (t *frameState) isTxTypeInSet(set, txType int) bool {
	if t.isInter {
		return txTypeInSetInter[set][txType] != 0
	}
	return txTypeInSetIntra[set][txType] != 0
}

// computeTxType is compute_tx_type.
func (t *frameState) computeTxType(plane, txSz, blockX, blockY int) int {
	sqrUp := int(txSizeSqrUp[txSz])
	if t.lossless || sqrUp > tx32x32 {
		return dctDct
	}
	set := t.getTxSet(txSz)
	if plane == 0 {
		return int(t.txTypes[t.mi(blockY, blockX)])
	}
	var txType int
	if t.isInter {
		x4 := max(t.miCol, blockX<<t.subX)
		y4 := max(t.miRow, blockY<<t.subY)
		txType = int(t.txTypes[t.mi(y4, x4)])
	} else {
		txType = int(modeToTxfm[t.uvMode])
	}
	if !t.isTxTypeInSet(set, txType) {
		return dctDct
	}
	return txType
}

// transformType is transform_type.
func (t *frameState) transformType(x4, y4, txSz int) {
	set := t.getTxSet(txSz)
	q := t.fh.baseQIdx
	if t.fh.segmentationEnabled {
		q = t.d.getQIndex(true, t.segmentID, t.currentQIndex)
	}
	txType := dctDct
	if set > 0 && q > 0 {
		sqr := txSizeSqr[txSz]
		if t.isInter {
			switch set {
			case txSetInter1:
				txType = int(txTypeInterInvSet1[t.sym(t.cdf.interTxTypeSet1[sqr][:])])
			case txSetInter2:
				txType = int(txTypeInterInvSet2[t.sym(t.cdf.interTxTypeSet2[:])])
			default:
				txType = int(txTypeInterInvSet3[t.sym(t.cdf.interTxTypeSet3[sqr][:])])
			}
		} else {
			intraDir := t.yMode
			if t.useFilterIntra {
				intraDir = int(filterIntraModeToIntraDir[t.filterIntraMode])
			}
			if set == txSetIntra1 {
				txType = int(txTypeIntraInvSet1[t.sym(t.cdf.intraTxTypeSet1[sqr][intraDir][:])])
			} else {
				txType = int(txTypeIntraInvSet2[t.sym(t.cdf.intraTxTypeSet2[sqr][intraDir][:])])
			}
		}
	}
	w4 := int(txWidth[txSz]) >> 2
	h4 := int(txHeight[txSz]) >> 2
	for j := 0; j < h4; j++ {
		if y4+j >= t.miRows {
			break
		}
		for i := 0; i < w4; i++ {
			if x4+i < t.miCols {
				t.txTypes[t.mi(y4+j, x4+i)] = uint8(txType)
			}
		}
	}
}

// getQIndex is get_qindex.
func (d *Decoder) getQIndex(ignoreDeltaQ bool, segmentID, currentQIndex int) int {
	h := &d.fh
	if h.segmentationEnabled && h.featureEnabled[segmentID][segLvlAltQ] {
		data := h.featureData[segmentID][segLvlAltQ]
		q := h.baseQIdx + data
		if !ignoreDeltaQ && h.deltaQPresent {
			q = currentQIndex + data
		}
		return clip3(0, 255, q)
	}
	if !ignoreDeltaQ && h.deltaQPresent {
		return currentQIndex
	}
	return h.baseQIdx
}

func getTxClass(txType int) int {
	switch txType {
	case vDct, vAdst, vFlipadst:
		return txClassVert
	case hDct, hAdst, hFlipadst:
		return txClassHoriz
	}
	return txClass2d
}

func getMrowScan(txSz int) []uint16 {
	switch txSz {
	case tx4x4:
		return mrowScan4x4[:]
	case tx4x8:
		return mrowScan4x8[:]
	case tx8x4:
		return mrowScan8x4[:]
	case tx8x8:
		return mrowScan8x8[:]
	case tx8x16:
		return mrowScan8x16[:]
	case tx16x8:
		return mrowScan16x8[:]
	case tx16x16:
		return mrowScan16x16[:]
	case tx4x16:
		return mrowScan4x16[:]
	}
	return mrowScan16x4[:]
}

func getMcolScan(txSz int) []uint16 {
	switch txSz {
	case tx4x4:
		return mcolScan4x4[:]
	case tx4x8:
		return mcolScan4x8[:]
	case tx8x4:
		return mcolScan8x4[:]
	case tx8x8:
		return mcolScan8x8[:]
	case tx8x16:
		return mcolScan8x16[:]
	case tx16x8:
		return mcolScan16x8[:]
	case tx16x16:
		return mcolScan16x16[:]
	case tx4x16:
		return mcolScan4x16[:]
	}
	return mcolScan16x4[:]
}

func getDefaultScan(txSz int) []uint16 {
	switch txSz {
	case tx4x4:
		return defaultScan4x4[:]
	case tx4x8:
		return defaultScan4x8[:]
	case tx8x4:
		return defaultScan8x4[:]
	case tx8x8:
		return defaultScan8x8[:]
	case tx8x16:
		return defaultScan8x16[:]
	case tx16x8:
		return defaultScan16x8[:]
	case tx16x16:
		return defaultScan16x16[:]
	case tx16x32:
		return defaultScan16x32[:]
	case tx32x16:
		return defaultScan32x16[:]
	case tx4x16:
		return defaultScan4x16[:]
	case tx16x4:
		return defaultScan16x4[:]
	case tx8x32:
		return defaultScan8x32[:]
	case tx32x8:
		return defaultScan32x8[:]
	}
	return defaultScan32x32[:]
}

func (t *frameState) getScan(txSz int) []uint16 {
	if txSz == tx16x64 {
		return defaultScan16x32[:]
	}
	if txSz == tx64x16 {
		return defaultScan32x16[:]
	}
	if txSizeSqrUp[txSz] == tx64x64 {
		return defaultScan32x32[:]
	}
	switch t.planeTxType {
	case idtx:
		return getDefaultScan(txSz)
	case vDct, vAdst, vFlipadst:
		return getMrowScan(txSz)
	case hDct, hAdst, hFlipadst:
		return getMcolScan(txSz)
	}
	return getDefaultScan(txSz)
}

// coeffs is coeffs(); it returns eob and leaves the coefficients in quant.
func (t *frameState) coeffs(plane, startX, startY, txSz int) int {
	x4 := startX >> 2
	y4 := startY >> 2
	w4 := int(txWidth[txSz]) >> 2
	h4 := int(txHeight[txSz]) >> 2
	txSzCtx := (int(txSizeSqr[txSz]) + int(txSizeSqrUp[txSz]) + 1) >> 1
	ptype := 0
	if plane > 0 {
		ptype = 1
	}
	segEob := min(1024, int(txWidth[txSz])*int(txHeight[txSz]))
	if txSz == tx16x64 || txSz == tx64x16 {
		segEob = 512
	}
	q := t.quant[:segEob]
	clear(q)
	eob := 0
	culLevel := 0
	dcCategory := 0
	c := &t.cdf
	allZero := t.sym(c.txbSkip[txSzCtx][t.allZeroCtx(plane, txSz, x4, y4, w4, h4)][:]) != 0
	if allZero {
		if plane == 0 {
			for j := 0; j < h4 && y4+j < t.miRows; j++ {
				for i := 0; i < w4 && x4+i < t.miCols; i++ {
					t.txTypes[t.mi(y4+j, x4+i)] = dctDct
				}
			}
		}
	} else {
		if plane == 0 {
			t.transformType(x4, y4, txSz)
		}
		t.planeTxType = t.computeTxType(plane, txSz, x4, y4)
		scan := t.getScan(txSz)
		eobMultisize := min(int(txWidthLog2[txSz]), 5) + min(int(txHeightLog2[txSz]), 5) - 4
		eobCtx := 1
		if getTxClass(t.planeTxType) == txClass2d {
			eobCtx = 0
		}
		var eobPt int
		switch eobMultisize {
		case 0:
			eobPt = t.sym(c.eobPt16[ptype][eobCtx][:]) + 1
		case 1:
			eobPt = t.sym(c.eobPt32[ptype][eobCtx][:]) + 1
		case 2:
			eobPt = t.sym(c.eobPt64[ptype][eobCtx][:]) + 1
		case 3:
			eobPt = t.sym(c.eobPt128[ptype][eobCtx][:]) + 1
		case 4:
			eobPt = t.sym(c.eobPt256[ptype][eobCtx][:]) + 1
		case 5:
			eobPt = t.sym(c.eobPt512[ptype][:]) + 1
		default:
			eobPt = t.sym(c.eobPt1024[ptype][:]) + 1
		}
		eob = eobPt
		if eobPt >= 2 {
			eob = 1<<(eobPt-2) + 1
		}
		eobShift := max(-1, eobPt-3)
		if eobShift >= 0 {
			if t.sym(c.eobExtra[txSzCtx][ptype][eobPt-3][:]) != 0 {
				eob += 1 << eobShift
			}
			for i := 1; i < max(0, eobPt-2); i++ {
				eobShift = max(0, eobPt-2) - 1 - i
				if t.lit(1) != 0 {
					eob += 1 << eobShift
				}
			}
		}
		if eob > segEob {
			t.d.failf("eob %d exceeds %d", eob, segEob)
		}
		adjTxSz := int(adjustedTxSize[txSz])
		bwl := int(txWidthLog2[adjTxSz])
		width := 1 << bwl
		height := int(txHeight[adjTxSz])
		txClass := getTxClass(t.planeTxType)
		for ci := eob - 1; ci >= 0; ci-- {
			pos := int(scan[ci])
			var level int
			if ci == eob-1 {
				ctx := coeffBaseEobCtx(ci, bwl, height)
				level = t.sym(c.coeffBaseEob[txSzCtx][ptype][ctx][:]) + 1
			} else {
				ctx := t.coeffBaseCtx(txSz, txClass, bwl, width, height, pos)
				level = t.sym(c.coeffBase[txSzCtx][ptype][ctx][:])
			}
			if level > numBaseLevels {
				brCtx := t.coeffBrCtx(txClass, bwl, height, pos)
				cdf := c.coeffBr[min(txSzCtx, tx32x32)][ptype][brCtx][:]
				for idx := 0; idx < coeffBaseRange/(brCdfSize-1); idx++ {
					br := t.sym(cdf)
					level += br
					if br < brCdfSize-1 {
						break
					}
				}
			}
			q[pos] = int32(level)
		}
		for ci := 0; ci < eob; ci++ {
			pos := int(scan[ci])
			sign := 0
			if q[pos] != 0 {
				if ci == 0 {
					sign = t.sym(c.dcSign[ptype][t.dcSignCtx(plane, x4, y4, w4, h4)][:])
				} else {
					sign = t.lit(1)
				}
			}
			v := int(q[pos])
			if v > numBaseLevels+coeffBaseRange {
				length := 0
				for {
					length++
					if t.lit(1) != 0 {
						break
					}
					if length > 32 {
						t.d.failf("golomb code too long")
					}
				}
				x := 1
				for i := length - 2; i >= 0; i-- {
					x = x<<1 | t.lit(1)
				}
				v = x + coeffBaseRange + numBaseLevels
			}
			if pos == 0 && v > 0 {
				dcCategory = 2
				if sign != 0 {
					dcCategory = 1
				}
			}
			v &= 0xFFFFF
			culLevel += v
			if sign != 0 {
				v = -v
			}
			q[pos] = int32(v)
		}
		culLevel = min(63, culLevel)
	}
	for i := 0; i < w4; i++ {
		t.aboveLevelCtx[plane][x4+i] = uint8(culLevel)
		t.aboveDcCtx[plane][x4+i] = uint8(dcCategory)
	}
	for i := 0; i < h4; i++ {
		t.leftLevelCtx[plane][y4+i] = uint8(culLevel)
		t.leftDcCtx[plane][y4+i] = uint8(dcCategory)
	}
	return eob
}

func (t *frameState) allZeroCtx(plane, txSz, x4, y4, w4, h4 int) int {
	maxX4, maxY4 := t.miCols, t.miRows
	if plane > 0 {
		maxX4 >>= t.subX
		maxY4 >>= t.subY
	}
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	bsize := t.planeResidualSize(t.miSize, plane)
	bw := blockWidth(bsize)
	bh := blockHeight(bsize)
	if plane == 0 {
		top, left := 0, 0
		for k := 0; k < w4; k++ {
			if x4+k < maxX4 {
				top = max(top, int(t.aboveLevelCtx[plane][x4+k]))
			}
		}
		for k := 0; k < h4; k++ {
			if y4+k < maxY4 {
				left = max(left, int(t.leftLevelCtx[plane][y4+k]))
			}
		}
		top = min(top, 255)
		left = min(left, 255)
		switch {
		case bw == w && bh == h:
			return 0
		case top == 0 && left == 0:
			return 1
		case top == 0 || left == 0:
			if max(top, left) > 3 {
				return 3
			}
			return 2
		case max(top, left) <= 3:
			return 4
		case min(top, left) <= 3:
			return 5
		}
		return 6
	}
	above, left := 0, 0
	for i := 0; i < w4; i++ {
		if x4+i < maxX4 {
			above |= int(t.aboveLevelCtx[plane][x4+i]) | int(t.aboveDcCtx[plane][x4+i])
		}
	}
	for i := 0; i < h4; i++ {
		if y4+i < maxY4 {
			left |= int(t.leftLevelCtx[plane][y4+i]) | int(t.leftDcCtx[plane][y4+i])
		}
	}
	ctx := 7
	if above != 0 {
		ctx++
	}
	if left != 0 {
		ctx++
	}
	if bw*bh > w*h {
		ctx += 3
	}
	return ctx
}

func coeffBaseEobCtx(c, bwl, height int) int {
	// get_coeff_base_ctx(..., isEob=1) - SIG_COEF_CONTEXTS + SIG_COEF_CONTEXTS_EOB
	if c == 0 {
		return 0
	}
	if c <= (height<<bwl)/8 {
		return 1
	}
	if c <= (height<<bwl)/4 {
		return 2
	}
	return 3
}

func (t *frameState) coeffBaseCtx(txSz, txClass, bwl, width, height, pos int) int {
	row := pos >> bwl
	col := pos - row<<bwl
	mag := 0
	q := t.quant[:]
	for idx := 0; idx < sigRefDiffOffsetNum; idx++ {
		refRow := row + int(sigRefDiffOffset[txClass][idx][0])
		refCol := col + int(sigRefDiffOffset[txClass][idx][1])
		if refRow >= 0 && refCol >= 0 && refRow < height && refCol < width {
			mag += min(abs(int(q[refRow<<bwl+refCol])), 3)
		}
	}
	ctx := min((mag+1)>>1, 4)
	if txClass == txClass2d {
		if row == 0 && col == 0 {
			return 0
		}
		return ctx + int(coeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)])
	}
	idx := col
	if txClass == txClassVert {
		idx = row
	}
	return ctx + int(coeffBasePosCtxOffset[min(idx, 2)])
}

func (t *frameState) coeffBrCtx(txClass, bwl, txh, pos int) int {
	txw := 1 << bwl
	row := pos >> bwl
	col := pos - row<<bwl
	mag := 0
	q := t.quant[:]
	for idx := 0; idx < 3; idx++ {
		refRow := row + int(magRefOffsetWithTxClass[txClass][idx][0])
		refCol := col + int(magRefOffsetWithTxClass[txClass][idx][1])
		if refRow >= 0 && refCol >= 0 && refRow < txh && refCol < txw {
			mag += min(int(q[refRow*txw+refCol]), coeffBaseRange+numBaseLevels+1)
		}
	}
	mag = min((mag+1)>>1, 6)
	if pos == 0 {
		return mag
	}
	switch txClass {
	case txClass2d:
		if row < 2 && col < 2 {
			return mag + 7
		}
	case txClassHoriz:
		if col == 0 {
			return mag + 7
		}
	default:
		if row == 0 {
			return mag + 7
		}
	}
	return mag + 14
}

func (t *frameState) dcSignCtx(plane, x4, y4, w4, h4 int) int {
	maxX4, maxY4 := t.miCols, t.miRows
	if plane > 0 {
		maxX4 >>= t.subX
		maxY4 >>= t.subY
	}
	dcSign := 0
	for k := 0; k < w4; k++ {
		if x4+k < maxX4 {
			switch t.aboveDcCtx[plane][x4+k] {
			case 1:
				dcSign--
			case 2:
				dcSign++
			}
		}
	}
	for k := 0; k < h4; k++ {
		if y4+k < maxY4 {
			switch t.leftDcCtx[plane][y4+k] {
			case 1:
				dcSign--
			case 2:
				dcSign++
			}
		}
	}
	if dcSign < 0 {
		return 1
	}
	if dcSign > 0 {
		return 2
	}
	return 0
}
