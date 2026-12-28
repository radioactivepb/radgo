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

// getTxSize is get_tx_size.
func (t *tileState) getTxSize(plane, txSz int) int {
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
func (t *tileState) getTxSet(txSz int) int {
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

func (t *tileState) isTxTypeInSet(set, txType int) bool {
	if t.isInter {
		return txTypeInSetInter[set][txType] != 0
	}
	return txTypeInSetIntra[set][txType] != 0
}

// computeTxType is compute_tx_type.
func (t *tileState) computeTxType(plane, txSz, blockX, blockY int) int {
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

// getScan is get_scan; its length is the largest eob.
func getScan(txSz, txType int) []uint16 {
	if txSz == tx16x64 {
		return defaultScan16x32[:]
	}
	if txSz == tx64x16 {
		return defaultScan32x16[:]
	}
	if txSizeSqrUp[txSz] == tx64x64 {
		return defaultScan32x32[:]
	}
	switch txType {
	case vDct, vAdst, vFlipadst:
		return getMrowScan(txSz)
	case hDct, hAdst, hFlipadst:
		return getMcolScan(txSz)
	}
	return getDefaultScan(txSz)
}

// residual is residual(). In the first step of decoding (read) it reads the
// coefficients, in the second it predicts intra blocks and adds the
// residual.
func (t *tileState) residual(read bool) {
	if read && t.skip {
		t.setLfTxSizes()
		return
	}
	if !read && t.skip && t.isInter {
		t.markDecoded()
		return
	}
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
				if t.isInter && !t.lossless && plane == 0 {
					t.transformTree(read, miColChunk*miSize, miRowChunk*miSize, num4x4W*4, num4x4H*4)
					continue
				}
				baseX := (t.miCol >> subX) * miSize
				baseY := (t.miRow >> subY) * miSize
				for y := 0; y < num4x4H; y += stepY {
					for x := 0; x < num4x4W; x += stepX {
						t.transformBlock(read, plane, baseX, baseY, txSz,
							x+((chunkX<<4)>>subX), y+((chunkY<<4)>>subY))
					}
				}
			}
		}
	}
}

// setLfTxSizes does the work of transform_block for LoopfilterTxSizes in a
// block without coefficients, whose transform size is the same everywhere.
func (t *tileState) setLfTxSizes() {
	nplanes := 1
	if t.hasChroma {
		nplanes = 3
	}
	for plane := 0; plane < nplanes; plane++ {
		txSz := tx4x4
		if !t.lossless {
			txSz = t.getTxSize(plane, t.txSize)
		}
		subX, subY := t.planeSub(plane)
		planeSz := t.planeResidualSize(t.miSize, plane)
		x4, y4 := t.miCol>>subX, t.miRow>>subY
		w := min(int(num4x4BlocksWide[planeSz]), t.miCols-x4)
		h := min(int(num4x4BlocksHigh[planeSz]), t.miRows-y4)
		fillRows(t.lfTxSizes[plane], y4*t.miCols+x4, t.miCols, w, h, uint8(txSz))
	}
}

func (t *tileState) setLfTxSize(plane, txSz, x4, y4 int) {
	w := min(int(txWidth[txSz])>>2, t.miCols-x4)
	h := min(int(txHeight[txSz])>>2, t.miRows-y4)
	if w > 0 && h > 0 {
		fillRows(t.lfTxSizes[plane], y4*t.miCols+x4, t.miCols, w, h, uint8(txSz))
	}
}

// markDecoded sets BlockDecoded for the whole block.
func (t *tileState) markDecoded() {
	nplanes := 1
	if t.hasChroma {
		nplanes = 3
	}
	mask := int(num4x4BlocksWide[t.sbSize()]) - 1
	for plane := 0; plane < nplanes; plane++ {
		subX, subY := t.planeSub(plane)
		planeSz := t.planeResidualSize(t.miSize, plane)
		w, h := int(num4x4BlocksWide[planeSz]), int(num4x4BlocksHigh[planeSz])
		x, y := (t.miCol&mask)>>subX, (t.miRow&mask)>>subY
		// Transform blocks outside the frame are not decoded.
		w = min(w, (t.miCols-(t.miCol&^mask)+subX)>>subX-x)
		h = min(h, (t.miRows-(t.miRow&^mask)+subY)>>subY-y)
		fillRows(t.blockDecoded[plane][:], (y+1)*bdStride+x+1, bdStride, w, h, true)
	}
}

// transformBlock is transform_block.
func (t *tileState) transformBlock(read bool, plane, baseX, baseY, txSz, x, y int) {
	startX := baseX + 4*x
	startY := baseY + 4*y
	subX, subY := t.planeSub(plane)
	maxX := (t.miCols * miSize) >> subX
	maxY := (t.miRows * miSize) >> subY
	if startX >= maxX || startY >= maxY {
		return
	}
	if read {
		t.coeffs(plane, startX, startY, txSz)
		t.setLfTxSize(plane, txSz, startX>>2, startY>>2)
		return
	}
	row := (startY << subY) >> miSizeLog2
	col := (startX << subX) >> miSizeLog2
	sbMask := 15
	if t.seq.use128 {
		sbMask = 31
	}
	sbRow := (row & sbMask) >> subY
	sbCol := (col & sbMask) >> subX
	stepX := int(txWidth[txSz]) >> miSizeLog2
	stepY := int(txHeight[txSz]) >> miSizeLog2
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
				t.bd(plane, sbRow-1, sbCol+stepX),
				t.bd(plane, sbRow+stepY, sbCol-1),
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
		tx := t.in.txs[t.next.tx]
		t.next.tx++
		if tx.n > 0 {
			c := t.in.coefs[t.next.coef:][:tx.n]
			t.next.coef += int(tx.n)
			t.reconstruct(plane, startX, startY, txSz, int(tx.typ), c)
		}
	}
	fillRows(t.blockDecoded[plane][:], (sbRow+1)*bdStride+sbCol+1, bdStride, stepX, stepY, true)
}

// transformTree is transform_tree.
func (t *tileState) transformTree(read bool, startX, startY, w, h int) {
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
		t.transformBlock(read, 0, startX, startY, txSz, 0, 0)
		return
	}
	switch {
	case w > h:
		t.transformTree(read, startX, startY, w/2, h)
		t.transformTree(read, startX+w/2, startY, w/2, h)
	case w < h:
		t.transformTree(read, startX, startY, w, h/2)
		t.transformTree(read, startX, startY+h/2, w, h/2)
	default:
		t.transformTree(read, startX, startY, w/2, h/2)
		t.transformTree(read, startX+w/2, startY, w/2, h/2)
		t.transformTree(read, startX, startY+h/2, w/2, h/2)
		t.transformTree(read, startX+w/2, startY+h/2, w/2, h/2)
	}
}
