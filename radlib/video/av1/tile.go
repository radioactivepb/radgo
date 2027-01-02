package av1

// The first step of decoding a tile: reading its symbols.

// startTile is the start of decode_tile, with the CDFs of the frame.
func (t *tileState) startTile(data []byte, tileRow, tileCol int) {
	h := t.fh
	t.miRowStart = h.miRowStarts[tileRow]
	t.miRowEnd = h.miRowStarts[tileRow+1]
	t.miColStart = h.miColStarts[tileCol]
	t.miColEnd = h.miColStarts[tileCol+1]
	t.currentQIndex = h.baseQIdx
	t.cdf = t.frameState.cdf
	t.sd.init(data, h.disableCdfUpdate)
	// clear_above_context
	for p := 0; p < t.numPlanes; p++ {
		t.aboveLevelCtx[p] = zeroed(t.aboveLevelCtx[p], t.miCols+32)
		t.aboveDcCtx[p] = zeroed(t.aboveDcCtx[p], t.miCols+32)
	}
	t.aboveSegPred = zeroed(t.aboveSegPred, t.miCols+32)
	t.deltaLF = [frameLfCount]int{}
	for p := 0; p < t.numPlanes; p++ {
		for pass := 0; pass < 2; pass++ {
			t.refSgrXqd[p][pass] = int(sgrprojXqdMid[pass])
			for i := 0; i < wienerCoeffs; i++ {
				t.refLrWiener[p][pass][i] = int(wienerTapsMid[i])
			}
		}
	}
}

// readRow reads the row of superblocks at mode info row r into out.
func (t *tileState) readRow(r int, out *sbRow) {
	out.reset()
	out.miRow = r
	out.miRowStart, out.miRowEnd = t.miRowStart, t.miRowEnd
	out.miColStart, out.miColEnd = t.miColStart, t.miColEnd
	t.out = out
	// clear_left_context
	t.leftLevelCtx = [3][64]uint8{}
	t.leftDcCtx = [3][64]uint8{}
	t.leftSegPred = [64]uint8{}
	sbSize := t.sbSize()
	sbSize4 := int(num4x4BlocksWide[sbSize])
	for c := t.miColStart; c < t.miColEnd; c += sbSize4 {
		t.readDeltas = t.fh.deltaQPresent
		t.clearCdef(r, c)
		t.readLr(r, c, sbSize)
		t.decodePartition(r, c, sbSize)
		out.sbEnd = append(out.sbEnd, int32(len(out.blocks)))
	}
}

// fillRows sets the w x h elements of a that start at i, in rows of stride.
func fillRows[T any](a []T, i, stride, w, h int, v T) {
	for ; h > 0; h-- {
		row := a[i : i+w]
		for j := range row {
			row[j] = v
		}
		i += stride
	}
}

// blockHook, when set (by tests), sees every block after its mode info.
var blockHook func(*tileState)

// decodeBlock is decode_block, without its prediction and reconstruction.
func (t *tileState) decodeBlock(r, c, subSize int) {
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
	if t.isInter && !t.useIntrabc {
		for _, ref := range t.refFrame {
			if ref > intraFrame && !t.refs[ref].usable {
				t.d.failf("reference frame that is missing or of an unsuitable size")
			}
		}
	}
	t.paletteTokens()
	t.readBlockTxSize()
	if t.skip {
		t.resetBlockContext(bw4, bh4)
	}
	i := t.mi(r, c)
	n := t.miCols
	h := min(bh4, t.miRows-r)
	w := min(bw4, t.miCols-c)
	fillRows(t.miSizes, i, n, w, h, uint8(t.miSize))
	fillRows(t.yModes, i, n, w, h, uint8(t.yMode))
	fillRows(t.uvModes, i, n, w, h, uint8(t.uvMode))
	fillRows(t.refFrames, i, n, w, h, [2]int8{int8(t.refFrame[0]), int8(t.refFrame[1])})
	fillRows(t.isInters, i, n, w, h, t.isInter)
	fillRows(t.skips, i, n, w, h, t.skip)
	fillRows(t.segmentIDs, i, n, w, h, uint8(t.segmentID))
	if !t.fh.frameIsIntra {
		fillRows(t.skipModes, i, n, w, h, t.skipMode)
	}
	if t.isInter {
		var m [2]smv
		m[0] = smv{int16(t.mvv[0][0]), int16(t.mvv[0][1])}
		if t.refFrame[1] > intraFrame {
			m[1] = smv{int16(t.mvv[1][0]), int16(t.mvv[1][1])}
		}
		fillRows(t.mvs, i, n, w, h, m)
		fillRows(t.interpFilters, i, n, w, h, [2]uint8{uint8(t.interpFilter[0]), uint8(t.interpFilter[1])})
		if !t.useIntrabc {
			fillRows(t.compGroupIdxs, i, n, w, h, uint8(t.compGroupIdx))
			fillRows(t.compoundIdxs, i, n, w, h, uint8(t.compoundIdx))
		}
	}
	if t.fh.allowScreenContent {
		fillRows(t.paletteSizes[0], i, n, w, h, uint8(t.paletteSizeY))
		fillRows(t.paletteSizes[1], i, n, w, h, uint8(t.paletteSizeUV))
		if t.paletteSizeY > 0 {
			fillRows(t.paletteColors[0], i, n, w, h, t.paletteColorsY)
		}
		if t.paletteSizeUV > 0 {
			fillRows(t.paletteColors[1], i, n, w, h, t.paletteColorsU)
		}
	}
	if t.fh.deltaLfPresent {
		var v [frameLfCount]int8
		for k := range v {
			v[k] = int8(t.deltaLF[k])
		}
		fillRows(t.deltaLFs, i, n, w, h, v)
	}
	t.putBlock()
	if blockHook != nil {
		blockHook(t)
	}
	t.residual(true)
}
