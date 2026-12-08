//go:build av1wip

package av1

const (
	txSetDctOnly = 0
	txSetIntra1  = 1
	txSetIntra2  = 2
	txSetInter1  = 1
	txSetInter2  = 2
	txSetInter3  = 3
)

func blockWidth(bs int) int  { return int(num4x4BlocksWide[bs]) * 4 }
func blockHeight(bs int) int { return int(num4x4BlocksHigh[bs]) * 4 }

// Symbol helpers.
func (t *frameState) sym(cdf []uint16) int { return t.sd.symbol(cdf) }
func (t *frameState) lit(n int) int        { return t.sd.literal(n) }

// nsSym is NS(n) read with the symbol decoder.
func (t *frameState) nsSym(n int) int {
	w := floorLog2(n) + 1
	m := 1<<w - n
	v := t.lit(w - 1)
	if v < m {
		return v
	}
	return v<<1 - m + t.lit(1)
}

func (t *frameState) isInside(r, c int) bool {
	return c >= t.miColStart && c < t.miColEnd && r >= t.miRowStart && r < t.miRowEnd
}

// decodeTile is decode_tile.
func (d *Decoder) decodeTile() {
	t := d.cur
	h := &d.fh
	// clear_above_context
	for p := 0; p < t.numPlanes; p++ {
		clear(t.aboveLevelCtx[p])
		clear(t.aboveDcCtx[p])
	}
	clear(t.aboveSegPred)
	for i := range t.deltaLF {
		t.deltaLF[i] = 0
	}
	for p := 0; p < t.numPlanes; p++ {
		for pass := 0; pass < 2; pass++ {
			t.refSgrXqd[p][pass] = int(sgrprojXqdMid[pass])
			for i := 0; i < wienerCoeffs; i++ {
				t.refLrWiener[p][pass][i] = int(wienerTapsMid[i])
			}
		}
	}
	sbSize := block64x64
	if d.seq.use128 {
		sbSize = block128x128
	}
	sbSize4 := int(num4x4BlocksWide[sbSize])
	for r := t.miRowStart; r < t.miRowEnd; r += sbSize4 {
		// clear_left_context
		for p := 0; p < t.numPlanes; p++ {
			clear(t.leftLevelCtx[p])
			clear(t.leftDcCtx[p])
		}
		clear(t.leftSegPred)
		for c := t.miColStart; c < t.miColEnd; c += sbSize4 {
			t.readDeltas = h.deltaQPresent
			t.clearCdef(r, c)
			t.clearBlockDecodedFlags(r, c, sbSize4)
			t.readLr(r, c, sbSize)
			t.decodePartition(r, c, sbSize)
		}
	}
}

func (t *frameState) clearBlockDecodedFlags(r, c, sbSize4 int) {
	for p := 0; p < t.numPlanes; p++ {
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = t.subX, t.subY
		}
		sbWidth4 := (t.miColEnd - c) >> subX
		sbHeight4 := (t.miRowEnd - r) >> subY
		bd := &t.blockDecoded[p]
		for y := -1; y <= sbSize4>>subY; y++ {
			for x := -1; x <= sbSize4>>subX; x++ {
				v := false
				if y < 0 && x < sbWidth4 {
					v = true
				} else if x < 0 && y < sbHeight4 {
					v = true
				}
				bd[(y+1)*bdStride+x+1] = v
			}
		}
		bd[((sbSize4>>subY)+1)*bdStride] = false
	}
}

func (t *frameState) bd(p, y, x int) bool { return t.blockDecoded[p][(y+1)*bdStride+x+1] }

func (t *frameState) clearCdef(r, c int) {
	t.cdefIdx[(r>>4)*t.cdefStride+(c>>4)] = -1
	if t.seq.use128 {
		t.cdefIdx[(r>>4)*t.cdefStride+(c>>4)+1] = -1
		t.cdefIdx[((r>>4)+1)*t.cdefStride+(c>>4)] = -1
		t.cdefIdx[((r>>4)+1)*t.cdefStride+(c>>4)+1] = -1
	}
}

// decodePartition is decode_partition.
func (t *frameState) decodePartition(r, c, bSize int) {
	if r >= t.miRows || c >= t.miCols {
		return
	}
	availU := t.isInside(r-1, c)
	availL := t.isInside(r, c-1)
	num4x4 := int(num4x4BlocksWide[bSize])
	half := num4x4 >> 1
	quarter := half >> 1
	hasRows := r+half < t.miRows
	hasCols := c+half < t.miCols
	var partition int
	switch {
	case bSize < block8x8:
		partition = partitionNone
	case hasRows && hasCols:
		partition = t.sym(t.partitionCdf(r, c, bSize, availU, availL))
	case hasCols:
		pc := t.partitionCdf(r, c, bSize, availU, availL)
		psum := cdfProb(pc, partitionVert) + cdfProb(pc, partitionSplit) + cdfProb(pc, partitionHorzA) +
			cdfProb(pc, partitionVertA) + cdfProb(pc, partitionVertB)
		if bSize != block128x128 {
			psum += cdfProb(pc, partitionVert4)
		}
		if t.boolCdf(psum) {
			partition = partitionSplit
		} else {
			partition = partitionHorz
		}
	case hasRows:
		pc := t.partitionCdf(r, c, bSize, availU, availL)
		psum := cdfProb(pc, partitionHorz) + cdfProb(pc, partitionSplit) + cdfProb(pc, partitionHorzA) +
			cdfProb(pc, partitionHorzB) + cdfProb(pc, partitionVertA)
		if bSize != block128x128 {
			psum += cdfProb(pc, partitionHorz4)
		}
		if t.boolCdf(psum) {
			partition = partitionSplit
		} else {
			partition = partitionVert
		}
	default:
		partition = partitionSplit
	}
	subSize := int(partitionSubsize[partition][bSize])
	splitSize := int(partitionSubsize[partitionSplit][bSize])
	if subSize == blockInvalid || subsampledSize[subSize][t.subX][t.subY] == blockInvalid {
		t.d.failf("partition gives an invalid chroma block size")
	}
	switch partition {
	case partitionNone:
		t.decodeBlock(r, c, subSize)
	case partitionHorz:
		t.decodeBlock(r, c, subSize)
		if hasRows {
			t.decodeBlock(r+half, c, subSize)
		}
	case partitionVert:
		t.decodeBlock(r, c, subSize)
		if hasCols {
			t.decodeBlock(r, c+half, subSize)
		}
	case partitionSplit:
		t.decodePartition(r, c, subSize)
		t.decodePartition(r, c+half, subSize)
		t.decodePartition(r+half, c, subSize)
		t.decodePartition(r+half, c+half, subSize)
	case partitionHorzA:
		t.decodeBlock(r, c, splitSize)
		t.decodeBlock(r, c+half, splitSize)
		t.decodeBlock(r+half, c, subSize)
	case partitionHorzB:
		t.decodeBlock(r, c, subSize)
		t.decodeBlock(r+half, c, splitSize)
		t.decodeBlock(r+half, c+half, splitSize)
	case partitionVertA:
		t.decodeBlock(r, c, splitSize)
		t.decodeBlock(r+half, c, splitSize)
		t.decodeBlock(r, c+half, subSize)
	case partitionVertB:
		t.decodeBlock(r, c, subSize)
		t.decodeBlock(r, c+half, splitSize)
		t.decodeBlock(r+half, c+half, splitSize)
	case partitionHorz4:
		t.decodeBlock(r, c, subSize)
		t.decodeBlock(r+quarter, c, subSize)
		t.decodeBlock(r+quarter*2, c, subSize)
		if r+quarter*3 < t.miRows {
			t.decodeBlock(r+quarter*3, c, subSize)
		}
	default:
		t.decodeBlock(r, c, subSize)
		t.decodeBlock(r, c+quarter, subSize)
		t.decodeBlock(r, c+quarter*2, subSize)
		if c+quarter*3 < t.miCols {
			t.decodeBlock(r, c+quarter*3, subSize)
		}
	}
}

// cdfProb is partitionCdf[s] - partitionCdf[s-1]: the probability (out
// of 32768) of symbol s.
func cdfProb(cdf []uint16, s int) int {
	prev := 0
	if s > 0 {
		prev = int(cdf[s-1])
	}
	return int(cdf[s]) - prev
}

// boolCdf reads a symbol from the synthesised cdf {(1<<15)-psum, 1<<15, 0}
// of split_or_horz/split_or_vert and returns whether it is 1. The
// temporary CDF is discarded, so adaptation does not matter.
func (t *frameState) boolCdf(psum int) bool {
	cdf := [3]uint16{uint16(1<<15 - psum), 1 << 15, 0}
	return t.sym(cdf[:]) == 1
}

func (t *frameState) partitionCdf(r, c, bSize int, availU, availL bool) []uint16 {
	bsl := int(miWidthLog2[bSize])
	ctx := 0
	if availU && int(miWidthLog2[t.miSizes[t.mi(r-1, c)]]) < bsl {
		ctx |= 1
	}
	if availL && int(miHeightLog2[t.miSizes[t.mi(r, c-1)]]) < bsl {
		ctx |= 2
	}
	switch bsl {
	case 1:
		return t.cdf.partitionW8[ctx][:]
	case 2:
		return t.cdf.partitionW16[ctx][:]
	case 3:
		return t.cdf.partitionW32[ctx][:]
	case 4:
		return t.cdf.partitionW64[ctx][:]
	}
	return t.cdf.partitionW128[ctx][:]
}

// decodeBlock is decode_block.
// blockHook, when set (by tests), sees every block after prediction.
var blockHook func(*frameState)

func (t *frameState) decodeBlock(r, c, subSize int) {
	t.miRow, t.miCol, t.miSize = r, c, subSize
	bw4 := int(num4x4BlocksWide[subSize])
	bh4 := int(num4x4BlocksHigh[subSize])
	t.bw4, t.bh4 = bw4, bh4
	if bh4 == 1 && t.subY != 0 && r&1 == 0 {
		t.hasChroma = false
	} else if bw4 == 1 && t.subX != 0 && c&1 == 0 {
		t.hasChroma = false
	} else {
		t.hasChroma = t.numPlanes > 1
	}
	t.availU = t.isInside(r-1, c)
	t.availL = t.isInside(r, c-1)
	t.availUChroma = t.availU
	t.availLChroma = t.availL
	if t.hasChroma {
		if t.subY != 0 && bh4 == 1 {
			t.availUChroma = t.isInside(r-2, c)
		}
		if t.subX != 0 && bw4 == 1 {
			t.availLChroma = t.isInside(r, c-2)
		}
	} else {
		t.availUChroma = false
		t.availLChroma = false
	}
	// Reset per-block state that later stages read.
	t.useIntrabc = false
	t.useFilterIntra = false
	t.paletteSizeY, t.paletteSizeUV = 0, 0
	t.interintra = false
	t.motionMode = simple
	t.compoundType = compoundAverage
	t.compGroupIdx, t.compoundIdx = 0, 0
	t.interpFilter = [2]int{}
	t.skipMode = false
	t.angleDeltaY, t.angleDeltaUV = 0, 0
	t.yMode, t.uvMode = dcPred, dcPred

	if t.fh.frameIsIntra {
		t.intraFrameModeInfo()
	} else {
		t.interFrameModeInfo()
	}
	t.paletteTokens()
	t.readBlockTxSize()
	if t.skip {
		t.resetBlockContext(bw4, bh4)
	}
	isCompound := t.refFrame[1] > intraFrame
	rEnd := min(r+bh4, t.miRows)
	cEnd := min(c+bw4, t.miCols)
	for y := r; y < rEnd; y++ {
		for x := c; x < cEnd; x++ {
			i := t.mi(y, x)
			t.yModes[i] = uint8(t.yMode)
			if t.refFrame[0] == intraFrame && t.hasChroma {
				t.uvModes[i] = uint8(t.uvMode)
			}
			t.refFrames[i] = [2]int8{int8(t.refFrame[0]), int8(t.refFrame[1])}
			if t.isInter {
				if !t.useIntrabc {
					t.compGroupIdxs[i] = uint8(t.compGroupIdx)
					t.compoundIdxs[i] = uint8(t.compoundIdx)
				}
				t.interpFilters[i] = [2]uint8{uint8(t.interpFilter[0]), uint8(t.interpFilter[1])}
				t.mvs[i][0] = t.mvv[0]
				if isCompound {
					t.mvs[i][1] = t.mvv[1]
				}
			}
			t.motionModes[i] = uint8(t.motionMode)
			t.isInterIntras[i] = t.isInter && t.refFrame[1] == intraFrame
		}
	}
	t.computePrediction()
	if blockHook != nil {
		blockHook(t)
	}
	t.residual()
	for y := r; y < rEnd; y++ {
		for x := c; x < cEnd; x++ {
			i := t.mi(y, x)
			t.isInters[i] = t.isInter
			t.skipModes[i] = t.skipMode
			t.skips[i] = t.skip
			t.txSizes[i] = uint8(t.txSize)
			t.miSizes[i] = uint8(t.miSize)
			t.segmentIDs[i] = uint8(t.segmentID)
			t.paletteSizes[0][i] = uint8(t.paletteSizeY)
			t.paletteSizes[1][i] = uint8(t.paletteSizeUV)
			for k := 0; k < t.paletteSizeY; k++ {
				t.paletteColors[0][i][k] = t.paletteColorsY[k]
			}
			for k := 0; k < t.paletteSizeUV; k++ {
				t.paletteColors[1][i][k] = t.paletteColorsU[k]
			}
			for k := 0; k < frameLfCount; k++ {
				t.deltaLFs[i][k] = int8(t.deltaLF[k])
			}
		}
	}
}

func (t *frameState) resetBlockContext(bw4, bh4 int) {
	n := 1
	if t.hasChroma {
		n = 3
	}
	for p := 0; p < n; p++ {
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = t.subX, t.subY
		}
		for i := t.miCol >> subX; i < (t.miCol+bw4)>>subX; i++ {
			t.aboveLevelCtx[p][i] = 0
			t.aboveDcCtx[p][i] = 0
		}
		for i := t.miRow >> subY; i < (t.miRow+bh4)>>subY; i++ {
			t.leftLevelCtx[p][i] = 0
			t.leftDcCtx[p][i] = 0
		}
	}
}

// intraFrameModeInfo is intra_frame_mode_info.
func (t *frameState) intraFrameModeInfo() {
	h := t.fh
	t.skip = false
	if h.segIDPreSkip {
		t.intraSegmentID()
	}
	t.skipMode = false
	t.readSkip()
	if !h.segIDPreSkip {
		t.intraSegmentID()
	}
	t.readCdef()
	t.readDeltaQIndex()
	t.readDeltaLf()
	t.readDeltas = false
	t.refFrame = [2]int{intraFrame, none}
	if h.allowIntrabc {
		t.useIntrabc = t.sym(t.cdf.intrabc[:]) != 0
	} else {
		t.useIntrabc = false
	}
	if t.useIntrabc {
		t.isInter = true
		t.yMode = dcPred
		t.uvMode = dcPred
		t.motionMode = simple
		t.compoundType = compoundAverage
		t.paletteSizeY, t.paletteSizeUV = 0, 0
		t.interpFilter = [2]int{bilinear, bilinear}
		t.findMvStack(false)
		t.assignMv(false)
		return
	}
	t.isInter = false
	above, left := dcPred, dcPred
	if t.availU {
		above = int(t.yModes[t.mi(t.miRow-1, t.miCol)])
	}
	if t.availL {
		left = int(t.yModes[t.mi(t.miRow, t.miCol-1)])
	}
	t.yMode = t.sym(t.intraFrameYModeCdf[intraModeContext[above]][intraModeContext[left]][:])
	t.intraAngleInfoY()
	if t.hasChroma {
		t.uvMode = t.sym(t.uvModeCdf())
		if t.uvMode == uvCflPred {
			t.readCflAlphas()
		}
		t.intraAngleInfoUV()
	}
	t.paletteSizeY, t.paletteSizeUV = 0, 0
	if t.miSize >= block8x8 && blockWidth(t.miSize) <= 64 && blockHeight(t.miSize) <= 64 && h.allowScreenContent {
		t.paletteModeInfo()
	}
	t.filterIntraModeInfo()
}

func (t *frameState) uvModeCdf() []uint16 {
	cflAllowed := false
	if t.lossless && subsampledSize[t.miSize][t.subX][t.subY] == block4x4 {
		cflAllowed = true
	} else if !t.lossless && max(blockWidth(t.miSize), blockHeight(t.miSize)) <= 32 {
		cflAllowed = true
	}
	if cflAllowed {
		return t.cdf.uvModeCflAllowed[t.yMode][:]
	}
	return t.cdf.uvModeCflNotAllowed[t.yMode][:]
}

// intraBlockModeInfo is intra_block_mode_info (intra blocks in inter frames).
func (t *frameState) intraBlockModeInfo() {
	h := t.fh
	t.refFrame = [2]int{intraFrame, none}
	t.yMode = t.sym(t.cdf.yMode[sizeGroup[t.miSize]][:])
	t.intraAngleInfoY()
	if t.hasChroma {
		t.uvMode = t.sym(t.uvModeCdf())
		if t.uvMode == uvCflPred {
			t.readCflAlphas()
		}
		t.intraAngleInfoUV()
	}
	t.paletteSizeY, t.paletteSizeUV = 0, 0
	if t.miSize >= block8x8 && blockWidth(t.miSize) <= 64 && blockHeight(t.miSize) <= 64 && h.allowScreenContent {
		t.paletteModeInfo()
	}
	t.filterIntraModeInfo()
}

func (t *frameState) intraSegmentID() {
	if t.fh.segmentationEnabled {
		t.readSegmentID()
	} else {
		t.segmentID = 0
	}
	t.lossless = t.fh.losslessArray[t.segmentID]
}

func (t *frameState) readSegmentID() {
	prevUL, prevU, prevL := -1, -1, -1
	if t.availU && t.availL {
		prevUL = int(t.segmentIDs[t.mi(t.miRow-1, t.miCol-1)])
	}
	if t.availU {
		prevU = int(t.segmentIDs[t.mi(t.miRow-1, t.miCol)])
	}
	if t.availL {
		prevL = int(t.segmentIDs[t.mi(t.miRow, t.miCol-1)])
	}
	var pred int
	if prevU == -1 {
		pred = 0
		if prevL != -1 {
			pred = prevL
		}
	} else if prevL == -1 {
		pred = prevU
	} else if prevUL == prevU {
		pred = prevU
	} else {
		pred = prevL
	}
	if t.skip {
		t.segmentID = pred
		return
	}
	ctx := 0
	if prevUL < 0 {
		ctx = 0
	} else if prevUL == prevU && prevUL == prevL {
		ctx = 2
	} else if prevUL == prevU || prevUL == prevL || prevU == prevL {
		ctx = 1
	}
	v := t.sym(t.cdf.segmentId[ctx][:])
	t.segmentID = negDeinterleave(v, pred, t.fh.lastActiveSegID+1)
	if t.segmentID < 0 || t.segmentID > t.fh.lastActiveSegID {
		t.d.failf("segment_id %d out of range", t.segmentID)
	}
}

func negDeinterleave(diff, ref, mx int) int {
	if ref == 0 {
		return diff
	}
	if ref >= mx-1 {
		return mx - diff - 1
	}
	if 2*ref < mx {
		if diff <= 2*ref {
			if diff&1 != 0 {
				return ref + ((diff + 1) >> 1)
			}
			return ref - (diff >> 1)
		}
		return diff
	}
	if diff <= 2*(mx-ref-1) {
		if diff&1 != 0 {
			return ref + ((diff + 1) >> 1)
		}
		return ref - (diff >> 1)
	}
	return mx - (diff + 1)
}

func (t *frameState) segFeatureActive(feature int) bool {
	return t.fh.segmentationEnabled && t.fh.featureEnabled[t.segmentID][feature]
}

func (t *frameState) readSkip() {
	if t.fh.segIDPreSkip && t.segFeatureActive(segLvlSkip) {
		t.skip = true
		return
	}
	ctx := 0
	if t.availU && t.skips[t.mi(t.miRow-1, t.miCol)] {
		ctx++
	}
	if t.availL && t.skips[t.mi(t.miRow, t.miCol-1)] {
		ctx++
	}
	t.skip = t.sym(t.cdf.skip[ctx][:]) != 0
}

func (t *frameState) readCdef() {
	h := t.fh
	if t.skip || h.codedLossless || !t.seq.enableCdef || h.allowIntrabc {
		return
	}
	r := t.miRow &^ 15
	c := t.miCol &^ 15
	idx := (r>>4)*t.cdefStride + (c >> 4)
	if t.cdefIdx[idx] == -1 {
		v := int8(t.lit(h.cdefBits))
		t.cdefIdx[idx] = v
		w4 := t.bw4
		h4 := t.bh4
		for i := r; i < r+h4; i += 16 {
			for j := c; j < c+w4; j += 16 {
				t.cdefIdx[(i>>4)*t.cdefStride+(j>>4)] = v
			}
		}
	}
}

func (t *frameState) sbSize() int {
	if t.seq.use128 {
		return block128x128
	}
	return block64x64
}

func (t *frameState) readDeltaQIndex() {
	if t.miSize == t.sbSize() && t.skip {
		return
	}
	if t.readDeltas {
		abs := t.sym(t.cdf.deltaQ[:])
		if abs == deltaQSmall {
			rem := t.lit(3) + 1
			abs = t.lit(rem) + 1<<rem + 1
		}
		if abs != 0 {
			if t.lit(1) != 0 {
				abs = -abs
			}
			t.currentQIndex = clip3(1, 255, t.currentQIndex+(abs<<t.fh.deltaQRes))
		}
	}
}

func (t *frameState) readDeltaLf() {
	h := t.fh
	if t.miSize == t.sbSize() && t.skip {
		return
	}
	if t.readDeltas && h.deltaLfPresent {
		n := 1
		if h.deltaLfMulti {
			n = frameLfCount
			if t.numPlanes == 1 {
				n = frameLfCount - 2
			}
		}
		for i := 0; i < n; i++ {
			var abs int
			if h.deltaLfMulti {
				abs = t.sym(t.cdf.deltaLfMulti[i][:])
			} else {
				abs = t.sym(t.cdf.deltaLf[:])
			}
			if abs == deltaLfSmall {
				rem := t.lit(3) + 1
				abs = t.lit(rem) + 1<<rem + 1
			}
			if abs != 0 {
				if t.lit(1) != 0 {
					abs = -abs
				}
				t.deltaLF[i] = clip3(-maxLoopFilter, maxLoopFilter, t.deltaLF[i]+(abs<<h.deltaLfRes))
			}
		}
	}
}

// readTxSize is read_tx_size.
func (t *frameState) readTxSize(allowSelect bool) {
	if t.lossless {
		t.txSize = tx4x4
		return
	}
	maxRect := int(maxTxSizeRect[t.miSize])
	maxDepth := int(maxTxDepthTable[t.miSize])
	t.txSize = maxRect
	if t.miSize > block4x4 && allowSelect && t.fh.txMode == txModeSelect {
		depth := t.sym(t.txDepthCdf(maxRect, maxDepth))
		for i := 0; i < depth; i++ {
			t.txSize = int(splitTxSize[t.txSize])
		}
	}
}

func (t *frameState) txDepthCdf(maxRect, maxDepth int) []uint16 {
	maxW := int(txWidth[maxRect])
	maxH := int(txHeight[maxRect])
	aboveW, leftH := 0, 0
	if t.availU {
		i := t.mi(t.miRow-1, t.miCol)
		if t.isInters[i] {
			aboveW = blockWidth(int(t.miSizes[i]))
		} else {
			aboveW = t.aboveTxWidth(t.miRow, t.miCol)
		}
	}
	if t.availL {
		i := t.mi(t.miRow, t.miCol-1)
		if t.isInters[i] {
			leftH = blockHeight(int(t.miSizes[i]))
		} else {
			leftH = t.leftTxHeight(t.miRow, t.miCol)
		}
	}
	ctx := 0
	if aboveW >= maxW {
		ctx++
	}
	if leftH >= maxH {
		ctx++
	}
	switch maxDepth {
	case 4:
		return t.cdf.tx64x64[ctx][:]
	case 3:
		return t.cdf.tx32x32[ctx][:]
	case 2:
		return t.cdf.tx16x16[ctx][:]
	}
	return t.cdf.tx8x8[ctx][:]
}

func (t *frameState) aboveTxWidth(row, col int) int {
	if row == t.miRow {
		if !t.availU {
			return 64
		}
		i := t.mi(row-1, col)
		if t.skips[i] && t.isInters[i] {
			return blockWidth(int(t.miSizes[i]))
		}
	}
	return int(txWidth[t.interTxSizes[t.mi(row-1, col)]])
}

func (t *frameState) leftTxHeight(row, col int) int {
	if col == t.miCol {
		if !t.availL {
			return 64
		}
		i := t.mi(row, col-1)
		if t.skips[i] && t.isInters[i] {
			return blockHeight(int(t.miSizes[i]))
		}
	}
	return int(txHeight[t.interTxSizes[t.mi(row, col-1)]])
}

// readBlockTxSize is read_block_tx_size.
func (t *frameState) readBlockTxSize() {
	bw4, bh4 := t.bw4, t.bh4
	if t.fh.txMode == txModeSelect && t.miSize > block4x4 && t.isInter && !t.skip && !t.lossless {
		maxTx := int(maxTxSizeRect[t.miSize])
		txW4 := int(txWidth[maxTx]) / miSize
		txH4 := int(txHeight[maxTx]) / miSize
		for row := t.miRow; row < t.miRow+bh4; row += txH4 {
			for col := t.miCol; col < t.miCol+bw4; col += txW4 {
				t.readVarTxSize(row, col, maxTx, 0)
			}
		}
		return
	}
	t.readTxSize(!t.skip || !t.isInter)
	for row := t.miRow; row < min(t.miRow+bh4, t.miRows); row++ {
		for col := t.miCol; col < min(t.miCol+bw4, t.miCols); col++ {
			t.interTxSizes[t.mi(row, col)] = uint8(t.txSize)
		}
	}
}

func findTxSize(w, h int) int {
	for tx := 0; tx < txSizesAll; tx++ {
		if int(txWidth[tx]) == w && int(txHeight[tx]) == h {
			return tx
		}
	}
	return txSizesAll
}

func (t *frameState) readVarTxSize(row, col, txSz, depth int) {
	if row >= t.miRows || col >= t.miCols {
		return
	}
	split := false
	if txSz != tx4x4 && depth != maxVartxDepth {
		above := 0
		if t.aboveTxWidth(row, col) < int(txWidth[txSz]) {
			above = 1
		}
		left := 0
		if t.leftTxHeight(row, col) < int(txHeight[txSz]) {
			left = 1
		}
		size := min(64, max(blockWidth(t.miSize), blockHeight(t.miSize)))
		maxTxSz := findTxSize(size, size)
		sqrUp := int(txSizeSqrUp[txSz])
		ctx := (txSizes-1-maxTxSz)*6 + above + left
		if sqrUp != maxTxSz {
			ctx += 3
		}
		split = t.sym(t.cdf.txfmSplit[ctx][:]) != 0
	}
	w4 := int(txWidth[txSz]) / miSize
	h4 := int(txHeight[txSz]) / miSize
	if split {
		sub := int(splitTxSize[txSz])
		stepW := int(txWidth[sub]) / miSize
		stepH := int(txHeight[sub]) / miSize
		for i := 0; i < h4; i += stepH {
			for j := 0; j < w4; j += stepW {
				t.readVarTxSize(row+i, col+j, sub, depth+1)
			}
		}
		return
	}
	for i := 0; i < h4; i++ {
		for j := 0; j < w4; j++ {
			if row+i < t.miRows && col+j < t.miCols {
				t.interTxSizes[t.mi(row+i, col+j)] = uint8(txSz)
			}
		}
	}
	t.txSize = txSz
}

func isDirectionalMode(mode int) bool { return mode >= vPred && mode <= d67Pred }

func (t *frameState) intraAngleInfoY() {
	t.angleDeltaY = 0
	if t.miSize >= block8x8 && isDirectionalMode(t.yMode) {
		t.angleDeltaY = t.sym(t.cdf.angleDelta[t.yMode-vPred][:]) - maxAngleDelta
	}
}

func (t *frameState) intraAngleInfoUV() {
	t.angleDeltaUV = 0
	if t.miSize >= block8x8 && isDirectionalMode(t.uvMode) {
		t.angleDeltaUV = t.sym(t.cdf.angleDelta[t.uvMode-vPred][:]) - maxAngleDelta
	}
}

func (t *frameState) readCflAlphas() {
	signs := t.sym(t.cdf.cflSign[:])
	signU := (signs + 1) / 3
	signV := (signs + 1) % 3
	t.cflAlphaU, t.cflAlphaV = 0, 0
	if signU != cflSignZero {
		ctx := (signU-1)*3 + signV
		t.cflAlphaU = 1 + t.sym(t.cdf.cflAlpha[ctx][:])
		if signU == cflSignNeg {
			t.cflAlphaU = -t.cflAlphaU
		}
	}
	if signV != cflSignZero {
		ctx := (signV-1)*3 + signU
		t.cflAlphaV = 1 + t.sym(t.cdf.cflAlpha[ctx][:])
		if signV == cflSignNeg {
			t.cflAlphaV = -t.cflAlphaV
		}
	}
}

func (t *frameState) filterIntraModeInfo() {
	t.useFilterIntra = false
	if t.seq.enableFilterIntra && t.yMode == dcPred && t.paletteSizeY == 0 &&
		max(blockWidth(t.miSize), blockHeight(t.miSize)) <= 32 {
		t.useFilterIntra = t.sym(t.cdf.filterIntra[t.miSize][:]) != 0
		if t.useFilterIntra {
			t.filterIntraMode = t.sym(t.cdf.filterIntraMode[:])
		}
	}
}

func (t *frameState) clip1(v int) int { return clip3(0, 1<<t.bitDepth-1, v) }

// paletteModeInfo is palette_mode_info.
func (t *frameState) paletteModeInfo() {
	bd := t.bitDepth
	bsizeCtx := int(miWidthLog2[t.miSize]) + int(miHeightLog2[t.miSize]) - 2
	if t.yMode == dcPred {
		ctx := 0
		if t.availU && t.paletteSizes[0][t.mi(t.miRow-1, t.miCol)] > 0 {
			ctx++
		}
		if t.availL && t.paletteSizes[0][t.mi(t.miRow, t.miCol-1)] > 0 {
			ctx++
		}
		if t.sym(t.cdf.paletteYMode[bsizeCtx][ctx][:]) != 0 {
			t.paletteSizeY = t.sym(t.cdf.paletteYSize[bsizeCtx][:]) + 2
			var cache [16]uint16
			cacheN := t.getPaletteCache(0, &cache)
			idx := 0
			for i := 0; i < cacheN && idx < t.paletteSizeY; i++ {
				if t.lit(1) != 0 {
					t.paletteColorsY[idx] = cache[i]
					idx++
				}
			}
			if idx < t.paletteSizeY {
				t.paletteColorsY[idx] = uint16(t.lit(bd))
				idx++
			}
			paletteBits := 0
			if idx < t.paletteSizeY {
				paletteBits = bd - 3 + t.lit(2)
			}
			for idx < t.paletteSizeY {
				delta := t.lit(paletteBits) + 1
				t.paletteColorsY[idx] = uint16(t.clip1(int(t.paletteColorsY[idx-1]) + delta))
				rng := 1<<bd - int(t.paletteColorsY[idx]) - 1
				paletteBits = min(paletteBits, ceilLog2(rng))
				idx++
			}
			sortColors(t.paletteColorsY[:t.paletteSizeY])
		}
	}
	if t.hasChroma && t.uvMode == dcPred {
		ctx := 0
		if t.paletteSizeY > 0 {
			ctx = 1
		}
		if t.sym(t.cdf.paletteUvMode[ctx][:]) != 0 {
			t.paletteSizeUV = t.sym(t.cdf.paletteUvSize[bsizeCtx][:]) + 2
			var cache [16]uint16
			cacheN := t.getPaletteCache(1, &cache)
			idx := 0
			for i := 0; i < cacheN && idx < t.paletteSizeUV; i++ {
				if t.lit(1) != 0 {
					t.paletteColorsU[idx] = cache[i]
					idx++
				}
			}
			if idx < t.paletteSizeUV {
				t.paletteColorsU[idx] = uint16(t.lit(bd))
				idx++
			}
			paletteBits := 0
			if idx < t.paletteSizeUV {
				paletteBits = bd - 3 + t.lit(2)
			}
			for idx < t.paletteSizeUV {
				delta := t.lit(paletteBits)
				t.paletteColorsU[idx] = uint16(t.clip1(int(t.paletteColorsU[idx-1]) + delta))
				rng := 1<<bd - int(t.paletteColorsU[idx])
				paletteBits = min(paletteBits, ceilLog2(rng))
				idx++
			}
			sortColors(t.paletteColorsU[:t.paletteSizeUV])
			if t.lit(1) != 0 { // delta_encode_palette_colors_v
				minBits := bd - 4
				maxVal := 1 << bd
				bits := minBits + t.lit(2)
				t.paletteColorsV[0] = uint16(t.lit(bd))
				for idx := 1; idx < t.paletteSizeUV; idx++ {
					delta := t.lit(bits)
					if delta != 0 && t.lit(1) != 0 {
						delta = -delta
					}
					val := int(t.paletteColorsV[idx-1]) + delta
					if val < 0 {
						val += maxVal
					}
					if val >= maxVal {
						val -= maxVal
					}
					t.paletteColorsV[idx] = uint16(t.clip1(val))
				}
			} else {
				for idx := 0; idx < t.paletteSizeUV; idx++ {
					t.paletteColorsV[idx] = uint16(t.lit(bd))
				}
			}
		}
	}
}

func sortColors(a []uint16) {
	for i := 1; i < len(a); i++ {
		for j := i; j > 0 && a[j] < a[j-1]; j-- {
			a[j], a[j-1] = a[j-1], a[j]
		}
	}
}

func (t *frameState) getPaletteCache(plane int, cache *[16]uint16) int {
	aboveN, leftN := 0, 0
	var above, left []uint16
	if (t.miRow*miSize)%64 != 0 {
		i := t.mi(t.miRow-1, t.miCol)
		aboveN = int(t.paletteSizes[plane][i])
		above = t.paletteColors[plane][i][:]
	}
	if t.availL {
		i := t.mi(t.miRow, t.miCol-1)
		leftN = int(t.paletteSizes[plane][i])
		left = t.paletteColors[plane][i][:]
	}
	ai, li, n := 0, 0, 0
	for ai < aboveN && li < leftN {
		aboveC, leftC := above[ai], left[li]
		if leftC < aboveC {
			if n == 0 || leftC != cache[n-1] {
				cache[n] = leftC
				n++
			}
			li++
		} else {
			if n == 0 || aboveC != cache[n-1] {
				cache[n] = aboveC
				n++
			}
			ai++
			if leftC == aboveC {
				li++
			}
		}
	}
	for ; ai < aboveN; ai++ {
		if v := above[ai]; n == 0 || v != cache[n-1] {
			cache[n] = v
			n++
		}
	}
	for ; li < leftN; li++ {
		if v := left[li]; n == 0 || v != cache[n-1] {
			cache[n] = v
			n++
		}
	}
	return n
}

// paletteTokens is palette_tokens.
func (t *frameState) paletteTokens() {
	bh := blockHeight(t.miSize)
	bw := blockWidth(t.miSize)
	onH := min(bh, (t.miRows-t.miRow)*miSize)
	onW := min(bw, (t.miCols-t.miCol)*miSize)
	if t.paletteSizeY != 0 {
		t.readColorMap(t.colorMapY[:], bw, bh, onW, onH, t.paletteSizeY, 0)
	}
	if t.paletteSizeUV != 0 {
		bh >>= t.subY
		bw >>= t.subX
		onH >>= t.subY
		onW >>= t.subX
		if bw < 4 {
			bw += 2
			onW += 2
		}
		if bh < 4 {
			bh += 2
			onH += 2
		}
		t.readColorMap(t.colorMapUV[:], bw, bh, onW, onH, t.paletteSizeUV, 1)
	}
}

// readColorMap reads a colour index map into m (stride 64).
func (t *frameState) readColorMap(m []uint8, bw, bh, onW, onH, n, plane int) {
	m[0] = uint8(t.nsSym(n))
	for i := 1; i < onH+onW-1; i++ {
		for j := min(i, onW-1); j >= max(0, i-onH+1); j-- {
			var order [paletteColors]uint8
			hash := paletteColorCtx(m, i-j, j, n, &order)
			ctx := int(paletteColorContext[hash])
			var cdf []uint16
			c := &t.cdf
			if plane == 0 {
				switch n {
				case 2:
					cdf = c.paletteSize2YColor[ctx][:]
				case 3:
					cdf = c.paletteSize3YColor[ctx][:]
				case 4:
					cdf = c.paletteSize4YColor[ctx][:]
				case 5:
					cdf = c.paletteSize5YColor[ctx][:]
				case 6:
					cdf = c.paletteSize6YColor[ctx][:]
				case 7:
					cdf = c.paletteSize7YColor[ctx][:]
				default:
					cdf = c.paletteSize8YColor[ctx][:]
				}
			} else {
				switch n {
				case 2:
					cdf = c.paletteSize2UvColor[ctx][:]
				case 3:
					cdf = c.paletteSize3UvColor[ctx][:]
				case 4:
					cdf = c.paletteSize4UvColor[ctx][:]
				case 5:
					cdf = c.paletteSize5UvColor[ctx][:]
				case 6:
					cdf = c.paletteSize6UvColor[ctx][:]
				case 7:
					cdf = c.paletteSize7UvColor[ctx][:]
				default:
					cdf = c.paletteSize8UvColor[ctx][:]
				}
			}
			m[(i-j)*64+j] = order[t.sym(cdf)]
		}
	}
	for i := 0; i < onH; i++ {
		for j := onW; j < bw; j++ {
			m[i*64+j] = m[i*64+onW-1]
		}
	}
	for i := onH; i < bh; i++ {
		copy(m[i*64:i*64+bw], m[(onH-1)*64:(onH-1)*64+bw])
	}
}

func paletteColorCtx(m []uint8, r, c, n int, order *[paletteColors]uint8) int {
	var scores [paletteColors]int
	for i := range order {
		order[i] = uint8(i)
	}
	if c > 0 {
		scores[m[r*64+c-1]] += 2
	}
	if r > 0 && c > 0 {
		scores[m[(r-1)*64+c-1]]++
	}
	if r > 0 {
		scores[m[(r-1)*64+c]] += 2
	}
	for i := 0; i < paletteNumNeighbors; i++ {
		maxScore := scores[i]
		maxIdx := i
		for j := i + 1; j < n; j++ {
			if scores[j] > maxScore {
				maxScore = scores[j]
				maxIdx = j
			}
		}
		if maxIdx != i {
			maxScore = scores[maxIdx]
			mo := order[maxIdx]
			for k := maxIdx; k > i; k-- {
				scores[k] = scores[k-1]
				order[k] = order[k-1]
			}
			scores[i] = maxScore
			order[i] = mo
		}
	}
	hash := 0
	for i := 0; i < paletteNumNeighbors; i++ {
		hash += scores[i] * int(paletteColorHashMultipliers[i])
	}
	return hash
}

// readLr is read_lr.
func (t *frameState) readLr(r, c, bSize int) {
	h := t.fh
	if h.allowIntrabc {
		return
	}
	w := int(num4x4BlocksWide[bSize])
	hh := int(num4x4BlocksHigh[bSize])
	for p := 0; p < t.numPlanes; p++ {
		if h.frameRestorationType[p] == restoreNone {
			continue
		}
		subX, subY := 0, 0
		if p > 0 {
			subX, subY = t.subX, t.subY
		}
		unitSize := h.loopRestorationSize[p]
		unitRows := t.lrUnitRows[p]
		unitCols := t.lrUnitCols[p]
		rowStart := (r*(miSize>>subY) + unitSize - 1) / unitSize
		rowEnd := min(unitRows, ((r+hh)*(miSize>>subY)+unitSize-1)/unitSize)
		var num, den int
		if h.useSuperres {
			num = (miSize >> subX) * h.superresDenom
			den = unitSize * superresNum
		} else {
			num = miSize >> subX
			den = unitSize
		}
		colStart := (c*num + den - 1) / den
		colEnd := min(unitCols, ((c+w)*num+den-1)/den)
		for ur := rowStart; ur < rowEnd; ur++ {
			for uc := colStart; uc < colEnd; uc++ {
				t.readLrUnit(p, ur, uc)
			}
		}
	}
}

func (t *frameState) readLrUnit(p, ur, uc int) {
	h := t.fh
	var typ int
	switch h.frameRestorationType[p] {
	case restoreWiener:
		typ = restoreNone
		if t.sym(t.cdf.useWiener[:]) != 0 {
			typ = restoreWiener
		}
	case restoreSgrproj:
		typ = restoreNone
		if t.sym(t.cdf.useSgrproj[:]) != 0 {
			typ = restoreSgrproj
		}
	default:
		typ = t.sym(t.cdf.restorationType[:])
	}
	u := ur*t.lrUnitCols[p] + uc
	t.lrType[p][u] = uint8(typ)
	switch typ {
	case restoreWiener:
		for pass := 0; pass < 2; pass++ {
			first := 0
			if p > 0 {
				first = 1
				t.lrWiener[p][u][pass][0] = 0
			}
			for j := first; j < 3; j++ {
				mn := int(wienerTapsMin[j])
				mx := int(wienerTapsMax[j])
				k := int(wienerTapsK[j])
				v := t.decodeSignedSubexpWithRefBool(mn, mx+1, k, t.refLrWiener[p][pass][j])
				t.lrWiener[p][u][pass][j] = int8(v)
				t.refLrWiener[p][pass][j] = v
			}
		}
	case restoreSgrproj:
		set := t.lit(sgrprojParamsBits)
		t.lrSgrSet[p][u] = uint8(set)
		for i := 0; i < 2; i++ {
			radius := sgrParams[set][i*2]
			mn := int(sgrprojXqdMin[i])
			mx := int(sgrprojXqdMax[i])
			v := 0
			if radius != 0 {
				v = t.decodeSignedSubexpWithRefBool(mn, mx+1, sgrprojPrjSubexpK, t.refSgrXqd[p][i])
			} else if i == 1 {
				v = clip3(mn, mx, (1<<sgrprojPrjBits)-t.refSgrXqd[p][0])
			}
			t.lrSgrXqd[p][u][i] = int8(v)
			t.refSgrXqd[p][i] = v
		}
	}
}

func (t *frameState) decodeSignedSubexpWithRefBool(low, high, k, r int) int {
	return t.decodeUnsignedSubexpWithRefBool(high-low, k, r-low) + low
}

func (t *frameState) decodeUnsignedSubexpWithRefBool(mx, k, r int) int {
	v := t.decodeSubexpBool(mx, k)
	if r<<1 <= mx {
		return inverseRecenter(r, v)
	}
	return mx - 1 - inverseRecenter(mx-1-r, v)
}

func (t *frameState) decodeSubexpBool(numSyms, k int) int {
	i, mk := 0, 0
	for {
		b2 := k
		if i != 0 {
			b2 = k + i - 1
		}
		a := 1 << b2
		if numSyms <= mk+3*a {
			return t.nsSym(numSyms-mk) + mk
		}
		if t.lit(1) != 0 {
			i++
			mk += a
		} else {
			return t.lit(b2) + mk
		}
	}
}
