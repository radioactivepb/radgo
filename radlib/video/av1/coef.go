package av1

// Reading the coefficients of a transform block (coeffs(), 5.11.39).

// levelPad is the number of zeros after each row of the levels, and of
// rows of zeros after the last, which the contexts may read.
const levelPad = 4

// The offsets of the neighbours that make up the contexts of a level, in
// rows and columns, are in the tables of the specification.

// coeffCtxOffset is Coeff_Base_Ctx_Offset by position, for the transform
// sizes that txSz is read as.
var coeffCtxOffset = func() (t [txSizesAll][]uint8) {
	for txSz := range t {
		adj := adjustedTxSize[txSz]
		bwl := int(txWidthLog2[adj])
		n := int(txWidth[adj]) * int(txHeight[adj])
		t[txSz] = make([]uint8, n)
		for pos := range t[txSz] {
			row, col := pos>>bwl, pos&(1<<bwl-1)
			t[txSz][pos] = uint8(coeffBaseCtxOffset[txSz][min(row, 4)][min(col, 4)])
		}
	}
	return
}()

// setTxType writes TxTypes for a luma transform block.
func (t *tileState) setTxType(x4, y4, txSz, typ int) {
	w := min(int(txWidth[txSz])>>2, t.miCols-x4)
	h := min(int(txHeight[txSz])>>2, t.miRows-y4)
	fillRows(t.txTypes, t.mi(y4, x4), t.miCols, w, h, uint8(typ))
}

// transformType is transform_type.
func (t *tileState) transformType(x4, y4, txSz int) {
	set := t.getTxSet(txSz)
	q := t.fh.baseQIdx
	if t.fh.segmentationEnabled {
		q = t.fh.getQIndex(true, t.segmentID, t.currentQIndex)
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
	t.setTxType(x4, y4, txSz, txType)
}

// quantizers returns the DC and AC quantizer of a plane for the current
// block.
func (t *tileState) quantizers(plane int) (dcq, acq int) {
	h := t.fh
	qidx := t.fh.getQIndex(false, t.segmentID, t.currentQIndex)
	switch plane {
	case 0:
		return dcQ(t.bitDepth, qidx+h.deltaQYDc), acQ(t.bitDepth, qidx)
	case 1:
		return dcQ(t.bitDepth, qidx+h.deltaQUDc), acQ(t.bitDepth, qidx+h.deltaQUAc)
	}
	return dcQ(t.bitDepth, qidx+h.deltaQVDc), acQ(t.bitDepth, qidx+h.deltaQVAc)
}

// coeffs is coeffs() with the dequantization of 7.12.3: it adds the
// transform block to the row.
func (t *tileState) coeffs(plane, startX, startY, txSz int) {
	x4 := startX >> 2
	y4 := startY >> 2
	w4 := int(txWidth[txSz]) >> 2
	h4 := int(txHeight[txSz]) >> 2
	txSzCtx := (int(txSizeSqr[txSz]) + int(txSizeSqrUp[txSz]) + 1) >> 1
	ptype := 0
	if plane > 0 {
		ptype = 1
	}
	c := &t.cdf
	aboveLevel, aboveDc := t.aboveLevelCtx[plane][x4:][:w4], t.aboveDcCtx[plane][x4:][:w4]
	_, subY := t.planeSub(plane)
	ly := y4 & (31 >> subY)
	leftLevel, leftDc := t.leftLevelCtx[plane][ly:][:h4], t.leftDcCtx[plane][ly:][:h4]
	maxX4, maxY4 := t.miCols, t.miRows
	if plane > 0 {
		maxX4 >>= t.subX
		maxY4 >>= t.subY
	}
	// The contexts leave out what is outside the frame.
	inW, inH := min(w4, maxX4-x4), min(h4, maxY4-y4)
	ctx := t.allZeroCtx(plane, txSz, aboveLevel[:inW], aboveDc[:inW], leftLevel[:inH], leftDc[:inH])
	if t.sym(c.txbSkip[txSzCtx][ctx][:]) != 0 {
		if plane == 0 {
			t.setTxType(x4, y4, txSz, dctDct)
		}
		clear(aboveLevel)
		clear(aboveDc)
		clear(leftLevel)
		clear(leftDc)
		t.out.txs = append(t.out.txs, txRec{})
		return
	}
	if plane == 0 {
		t.transformType(x4, y4, txSz)
	}
	txType := t.computeTxType(plane, txSz, x4, y4)
	txClass := getTxClass(txType)
	scan := getScan(txSz, txType)
	eobCtx := 1
	if txClass == txClass2d {
		eobCtx = 0
	}
	var eobPt int
	switch min(int(txWidthLog2[txSz]), 5) + min(int(txHeightLog2[txSz]), 5) - 4 {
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
	eob := eobPt
	if eobPt >= 3 {
		eob = 1<<(eobPt-2) + 1
		if t.sym(c.eobExtra[txSzCtx][ptype][eobPt-3][:]) != 0 {
			eob += 1 << (eobPt - 3)
		}
		for i := eobPt - 4; i >= 0; i-- {
			eob += t.lit(1) << i
		}
	}
	if eob > len(scan) {
		t.d.failf("eob %d exceeds %d", eob, len(scan))
	}
	adjTxSz := int(adjustedTxSize[txSz])
	bwl := uint(txWidthLog2[adjTxSz])
	height := int(txHeight[adjTxSz])
	stride := 1<<bwl + levelPad

	// The levels, last to first.
	levels := t.levels[:]
	area := levels[:stride*(height+levelPad)]
	so := &sigRefDiffOffset[txClass]
	s0 := int(so[0][0])*stride + int(so[0][1])
	s1 := int(so[1][0])*stride + int(so[1][1])
	s2 := int(so[2][0])*stride + int(so[2][1])
	s3 := int(so[3][0])*stride + int(so[3][1])
	s4 := int(so[4][0])*stride + int(so[4][1])
	// The neighbours for coeff_br are the first two of these and one more.
	mo := &magRefOffsetWithTxClass[txClass]
	m2 := int(mo[2][0])*stride + int(mo[2][1])
	baseCdf := &c.coeffBase[txSzCtx][ptype]
	brCdf := &c.coeffBr[min(txSzCtx, tx32x32)][ptype]
	ctxOffset := coeffCtxOffset[txSz]
	for ci := eob - 1; ci >= 0; ci-- {
		pos := int(scan[ci])
		row, col := pos>>bwl, pos&(1<<bwl-1)
		at := area[pos+row*levelPad:]
		var level int
		if ci == eob-1 {
			ctx := 0
			if n := height << bwl; ci == 0 {
			} else if ci <= n/8 {
				ctx = 1
			} else if ci <= n/4 {
				ctx = 2
			} else {
				ctx = 3
			}
			level = t.sym(c.coeffBaseEob[txSzCtx][ptype][ctx][:]) + 1
		} else {
			mag := min(at[s0], 3) + min(at[s1], 3) + min(at[s2], 3) + min(at[s3], 3) + min(at[s4], 3)
			ctx := min(int(mag+1)>>1, 4)
			switch {
			case txClass != txClass2d:
				idx := col
				if txClass == txClassVert {
					idx = row
				}
				ctx += int(coeffBasePosCtxOffset[min(idx, 2)])
			case pos == 0:
				ctx = 0
			default:
				ctx += int(ctxOffset[pos])
			}
			level = t.sd.symbol4(&baseCdf[ctx])
		}
		if level > numBaseLevels {
			ctx := min(int(at[s0]+at[s1]+at[m2]+1)>>1, 6)
			if pos != 0 {
				near := false
				switch txClass {
				case txClass2d:
					near = row < 2 && col < 2
				case txClassHoriz:
					near = col == 0
				default:
					near = row == 0
				}
				if near {
					ctx += 7
				} else {
					ctx += 14
				}
			}
			cdf := &brCdf[ctx]
			for idx := 0; idx < coeffBaseRange/(brCdfSize-1); idx++ {
				br := t.sd.symbol4(cdf)
				level += br
				if br < brCdfSize-1 {
					break
				}
			}
		}
		at[0] = uint8(level)
	}

	// The signs and the rest of large levels, first to last.
	dcq, acq := t.quantizers(plane)
	h := t.fh
	var qm []uint8
	if h.usingQmatrix && txType < idtx && h.segQMLevel[plane][t.segmentID] < 15 {
		qm = quantizerMatrix[h.segQMLevel[plane][t.segmentID]][ptype][int(qmOffset[txSz]):]
	}
	dqShift := uint(0)
	switch txSz {
	case tx32x32, tx16x32, tx32x16, tx16x64, tx64x16:
		dqShift = 1
	case tx64x64, tx32x64, tx64x32:
		dqShift = 2
	}
	lim := 1 << (7 + t.bitDepth)
	culLevel := 0
	dcCategory := uint8(0)
	coefs := t.out.coefs
	first := len(coefs)
	for ci := 0; ci < eob; ci++ {
		pos := int(scan[ci])
		v := int(area[pos+(pos>>bwl)*levelPad])
		if v == 0 {
			continue
		}
		var sign int
		if ci == 0 {
			sign = t.sym(c.dcSign[ptype][dcSignCtx(aboveDc[:inW], leftDc[:inH])][:])
		} else {
			sign = t.sd.bool()
		}
		if v > numBaseLevels+coeffBaseRange {
			v = t.golomb() + coeffBaseRange + numBaseLevels
		}
		q := acq
		if pos == 0 {
			if v > 0 {
				dcCategory = 2 - uint8(sign)
			}
			q = dcq
		}
		v &= 0xFFFFF
		culLevel += v
		if qm != nil {
			q = round2(q*int(qm[pos]), 5)
		}
		v = int((int64(v)*int64(q))&0xFFFFFF) >> dqShift
		if sign != 0 {
			v = max(-lim, -v)
		} else {
			v = min(lim-1, v)
		}
		if v != 0 {
			coefs = append(coefs, packCoef(pos, v))
		}
	}
	t.out.coefs = coefs
	t.out.txs = append(t.out.txs, txRec{n: uint16(len(coefs) - first), typ: uint8(txType)})
	clear(area)
	cul := uint8(min(63, culLevel))
	for i := range aboveLevel {
		aboveLevel[i] = cul
		aboveDc[i] = dcCategory
	}
	for i := range leftLevel {
		leftLevel[i] = cul
		leftDc[i] = dcCategory
	}
}

// golomb is read_golomb plus one.
func (t *tileState) golomb() int {
	length := 0
	for {
		length++
		if t.sd.bool() != 0 {
			break
		}
		if length > 32 {
			t.d.failf("golomb code too long")
		}
	}
	x := 1
	for i := length - 2; i >= 0; i-- {
		x = x<<1 | t.sd.bool()
	}
	return x
}

func (t *tileState) allZeroCtx(plane, txSz int, aboveLevel, aboveDc, leftLevel, leftDc []uint8) int {
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	bsize := t.planeResidualSize(t.miSize, plane)
	bw := blockWidth(bsize)
	bh := blockHeight(bsize)
	if plane == 0 {
		if bw == w && bh == h {
			return 0
		}
		top, left := uint8(0), uint8(0)
		for _, v := range aboveLevel {
			top = max(top, v)
		}
		for _, v := range leftLevel {
			left = max(left, v)
		}
		switch {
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
	above, left := uint8(0), uint8(0)
	for i, v := range aboveLevel {
		above |= v | aboveDc[i]
	}
	for i, v := range leftLevel {
		left |= v | leftDc[i]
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

func dcSignCtx(above, left []uint8) int {
	dcSign := 0
	for _, s := range [2][]uint8{above, left} {
		for _, v := range s {
			switch v {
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
