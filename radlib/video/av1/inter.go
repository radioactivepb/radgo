package av1

import "sync"

// Inter prediction (spec 5.11.33 compute_prediction and 7.11.3).

// interPredState holds the scratch buffers and per-block variables of the
// inter prediction process.
type interPredState struct {
	interRound0, interRound1, interPostRound int

	fwdWeight int
	bckWeight int

	preds        [2][maxSbSize * maxSbSize]uint16
	obmcPred     [maxSbSize * maxSbSize]uint16
	intermediate [(2*maxSbSize + 16 + 8) * maxSbSize]uint16 // rows of maxSbSize
	mask         [maxSbSize * maxSbSize]uint16              // rows of maxSbSize
	maskC        [maxSbSize * maxSbSize]uint16              // mask at the size of a chroma block
	edge         [(maxSbSize + 8) * (maxSbSize + 8)]uint16
}

// computePrediction is compute_prediction.
func (t *tileState) computePrediction() {
	sbMask := 15
	if t.seq.use128 {
		sbMask = 31
	}
	subBlockMiRow := t.miRow & sbMask
	subBlockMiCol := t.miCol & sbMask
	numPlanes := 1
	if t.hasChroma {
		numPlanes = 3
	}
	isInterIntra := t.isInter && t.refFrame[1] == intraFrame
	for plane := 0; plane < numPlanes; plane++ {
		planeSz := t.planeResidualSize(t.miSize, plane)
		num4x4W := int(num4x4BlocksWide[planeSz])
		num4x4H := int(num4x4BlocksHigh[planeSz])
		log2W := miSizeLog2 + int(miWidthLog2[planeSz])
		log2H := miSizeLog2 + int(miHeightLog2[planeSz])
		subX, subY := t.planeSub(plane)
		baseX := (t.miCol >> subX) * 4
		baseY := (t.miRow >> subY) * 4
		candRow := (t.miRow >> subY) << subY
		candCol := (t.miCol >> subX) << subX
		if isInterIntra {
			var mode int
			switch t.interintraMode {
			case iiDcPred:
				mode = dcPred
			case iiVPred:
				mode = vPred
			case iiHPred:
				mode = hPred
			default:
				mode = smoothPred
			}
			haveL, haveU := t.availL, t.availU
			if plane > 0 {
				haveL, haveU = t.availLChroma, t.availUChroma
			}
			t.predictIntra(plane, baseX, baseY, haveL, haveU,
				t.bd(plane, (subBlockMiRow>>subY)-1, (subBlockMiCol>>subX)+num4x4W),
				t.bd(plane, (subBlockMiRow>>subY)+num4x4H, (subBlockMiCol>>subX)-1),
				mode, log2W, log2H)
		}
		if !t.isInter {
			continue
		}
		predW := blockWidth(t.miSize) >> subX
		predH := blockHeight(t.miSize) >> subY
		someUseIntra := false
		// Positions outside the frame belong to the current block (the
		// specification's arrays are written for the whole block), so
		// they cannot change the answer.
		for r := 0; r < min(num4x4H<<subY, t.miRows-candRow); r++ {
			for c := 0; c < min(num4x4W<<subX, t.miCols-candCol); c++ {
				if t.refFrames[t.mi(candRow+r, candCol+c)][0] == intraFrame {
					someUseIntra = true
				}
			}
		}
		if someUseIntra {
			predW, predH = num4x4W*4, num4x4H*4
			candRow, candCol = t.miRow, t.miCol
		}
		r := 0
		for y := 0; y < num4x4H*4; y += predH {
			c := 0
			for x := 0; x < num4x4W*4; x += predW {
				t.predictInter(plane, baseX+x, baseY+y, predW, predH, candRow+r, candCol+c)
				c++
			}
			r++
		}
	}
}

// roundingVariables is the rounding variables derivation process (7.11.3.2).
func (t *tileState) roundingVariables(isCompound bool) {
	p := t.pred
	p.interRound0 = 3
	p.interRound1 = 11
	if isCompound {
		p.interRound1 = 7
	}
	if t.bitDepth == 12 {
		p.interRound0 += 2
		if !isCompound {
			p.interRound1 -= 2
		}
	}
	p.interPostRound = 2*7 - (p.interRound0 + p.interRound1)
}

// refDims gives RefUpscaledWidth, RefFrameHeight and the samples of a
// reference (refIdx -1 is the current frame, for intrabc).
type refDims struct {
	upscaledWidth, frameWidth, frameHeight int
	pic                                    *picture
}

func (t *tileState) refDims(refIdx int) refDims {
	if refIdx < 0 {
		return refDims{t.fh.upscaledWidth, t.fh.frameWidth, t.fh.frameHeight, t.frame}
	}
	r := &t.d.ref[refIdx]
	return refDims{r.upscaledWidth, r.frameWidth, r.frameHeight, r.frame}
}

// mvScaling is the motion vector scaling process (7.11.3.3).
func (t *tileState) mvScaling(plane int, rd refDims, x, y int, m mv) (startX, startY, stepX, stepY int) {
	fh := t.fh
	if 2*fh.frameWidth < rd.upscaledWidth || 2*fh.frameHeight < rd.frameHeight ||
		fh.frameWidth > 16*rd.upscaledWidth || fh.frameHeight > 16*rd.frameHeight {
		t.d.failf("reference frame scale out of range")
	}
	xScale := ((rd.upscaledWidth << refScaleShift) + fh.frameWidth/2) / fh.frameWidth
	yScale := ((rd.frameHeight << refScaleShift) + fh.frameHeight/2) / fh.frameHeight
	subX, subY := t.planeSub(plane)
	const halfSample = 1 << (subpelBits - 1)
	origX := (x << subpelBits) + ((2 * m[1]) >> subX) + halfSample
	origY := (y << subpelBits) + ((2 * m[0]) >> subY) + halfSample
	baseX := int64(origX)*int64(xScale) - (halfSample << refScaleShift)
	baseY := int64(origY)*int64(yScale) - (halfSample << refScaleShift)
	const off = (1 << (scaleSubpelBits - subpelBits)) / 2
	startX = int(round2Signedw(baseX, refScaleShift+subpelBits-scaleSubpelBits)) + off
	startY = int(round2Signedw(baseY, refScaleShift+subpelBits-scaleSubpelBits)) + off
	stepX = round2Signed(xScale, refScaleShift-scaleSubpelBits)
	stepY = round2Signed(yScale, refScaleShift-scaleSubpelBits)
	return
}

// setupShear is the setup shear process (7.11.3.6).
func setupShear(wp *[6]int) (valid bool, alpha, beta, gamma, delta int) {
	alpha0 := clip3(-32768, 32767, wp[2]-(1<<warpedmodelPrecBits))
	beta0 := clip3(-32768, 32767, wp[3])
	divShift, divFactor := resolveDivisor(int64(wp[2]))
	v := int64(wp[4]) << warpedmodelPrecBits
	gamma0 := clip64(-32768, 32767, round2Signedw(v*divFactor, uint(divShift)))
	w := int64(wp[3]) * int64(wp[4])
	delta0 := clip64(-32768, 32767, int64(wp[5])-round2Signedw(w*divFactor, uint(divShift))-(1<<warpedmodelPrecBits))
	r := func(v int64) int { return int(round2Signedw(v, warpParamReduceBits)) << warpParamReduceBits }
	alpha, beta, gamma, delta = r(int64(alpha0)), r(int64(beta0)), r(gamma0), r(delta0)
	valid = 4*abs(alpha)+7*abs(beta) < 1<<warpedmodelPrecBits && 4*abs(gamma)+4*abs(delta) < 1<<warpedmodelPrecBits
	return
}

func clip64(lo, hi, x int64) int64 {
	if x < lo {
		return lo
	}
	if x > hi {
		return hi
	}
	return x
}

// resolveDivisor is the resolve divisor process (7.11.3.7).
func resolveDivisor(d int64) (divShift int, divFactor int64) {
	ad := d
	if ad < 0 {
		ad = -ad
	}
	n := 0
	for ad>>(n+1) != 0 {
		n++
	}
	e := ad - 1<<n
	var f int64
	if n > divLutBits {
		f = round2w(e, uint(n-divLutBits))
	} else {
		f = e << (divLutBits - n)
	}
	divShift = n + divLutPrecBits
	divFactor = int64(divLut[f])
	if d < 0 {
		divFactor = -divFactor
	}
	return
}

// warpEstimation is the warp estimation process (7.11.3.8).
func (t *tileState) warpEstimation() {
	s := &t.inter
	var A [2][2]int64
	var Bx, By [2]int64
	midY := t.miRow*4 + t.bh4*2 - 1
	midX := t.miCol*4 + t.bw4*2 - 1
	suy, sux := midY*8, midX*8
	duy, dux := suy+t.mvv[0][0], sux+t.mvv[0][1]
	ls := func(a, b int) int64 { return int64((a*b)>>2) + int64(a+b) }
	for i := 0; i < s.numSamples; i++ {
		c := &s.candList[i]
		sy, sx := c[0]-suy, c[1]-sux
		dy, dx := c[2]-duy, c[3]-dux
		if abs(sx-dx) < lsMvMax && abs(sy-dy) < lsMvMax {
			A[0][0] += ls(sx, sx) + 8
			A[0][1] += ls(sx, sy) + 4
			A[1][1] += ls(sy, sy) + 8
			Bx[0] += ls(sx, dx) + 8
			Bx[1] += ls(sy, dx) + 4
			By[0] += ls(sx, dy) + 4
			By[1] += ls(sy, dy) + 8
		}
	}
	det := A[0][0]*A[1][1] - A[0][1]*A[0][1]
	t.localValid = det != 0
	if det == 0 {
		return
	}
	divShift, divFactor := resolveDivisor(det)
	divShift -= warpedmodelPrecBits
	if divShift < 0 {
		divFactor <<= -divShift
		divShift = 0
	}
	nondiag := func(v int64) int {
		return int(clip64(-warpedmodelNondiagaffineClamp+1, warpedmodelNondiagaffineClamp-1, round2Signedw(v*divFactor, uint(divShift))))
	}
	diag := func(v int64) int {
		return int(clip64(1<<warpedmodelPrecBits-warpedmodelNondiagaffineClamp+1, 1<<warpedmodelPrecBits+warpedmodelNondiagaffineClamp-1,
			round2Signedw(v*divFactor, uint(divShift))))
	}
	lw := &t.localWarpParams
	lw[2] = diag(A[1][1]*Bx[0] - A[0][1]*Bx[1])
	lw[3] = nondiag(-A[0][1]*Bx[0] + A[0][0]*Bx[1])
	lw[4] = nondiag(A[1][1]*By[0] - A[0][1]*By[1])
	lw[5] = diag(-A[0][1]*By[0] + A[0][0]*By[1])
	mvx, mvy := int64(t.mvv[0][1]), int64(t.mvv[0][0])
	mx, my := int64(midX), int64(midY)
	vx := mvx*(1<<(warpedmodelPrecBits-3)) - (mx*int64(lw[2]-(1<<warpedmodelPrecBits)) + my*int64(lw[3]))
	vy := mvy*(1<<(warpedmodelPrecBits-3)) - (mx*int64(lw[4]) + my*int64(lw[5]-(1<<warpedmodelPrecBits)))
	lw[0] = int(clip64(-warpedmodelTransClamp, warpedmodelTransClamp-1, vx))
	lw[1] = int(clip64(-warpedmodelTransClamp, warpedmodelTransClamp-1, vy))
	t.localValid, _, _, _, _ = setupShear(lw)
}

// overlappedMotionCompensation is the overlapped motion compensation
// process (7.11.3.9).
func (t *tileState) overlappedMotionCompensation(plane, w, h int) {
	subX, subY := t.planeSub(plane)
	if t.availU && t.planeResidualSize(t.miSize, plane) >= block8x8 {
		x4, y4 := t.miCol, t.miRow
		nCount := 0
		nLimit := min(4, int(miWidthLog2[t.miSize]))
		for nCount < nLimit && x4 < min(t.miCols, t.miCol+t.bw4) {
			candRow, candCol := t.miRow-1, x4|1
			candSz := int(t.miSizes[t.mi(candRow, candCol)])
			step4 := clip3(2, 16, int(num4x4BlocksWide[candSz]))
			if t.refFrames[t.mi(candRow, candCol)][0] > intraFrame {
				nCount++
				predW := min(w, (step4*4)>>subX)
				predH := min(h>>1, 32>>subY)
				t.predictOverlap(plane, candRow, candCol, x4, y4, predW, predH, 0, obmcMask(predH))
			}
			x4 += step4
		}
	}
	if t.availL {
		x4, y4 := t.miCol, t.miRow
		nCount := 0
		nLimit := min(4, int(miHeightLog2[t.miSize]))
		for nCount < nLimit && y4 < min(t.miRows, t.miRow+t.bh4) {
			candCol, candRow := t.miCol-1, y4|1
			candSz := int(t.miSizes[t.mi(candRow, candCol)])
			step4 := clip3(2, 16, int(num4x4BlocksHigh[candSz]))
			if t.refFrames[t.mi(candRow, candCol)][0] > intraFrame {
				nCount++
				predW := min(w>>1, 32>>subX)
				predH := min(h, (step4*4)>>subY)
				t.predictOverlap(plane, candRow, candCol, x4, y4, predW, predH, 1, obmcMask(predW))
			}
			y4 += step4
		}
	}
}

func obmcMask(n int) []int32 {
	switch n {
	case 2:
		return obmcMask2[:]
	case 4:
		return obmcMask4[:]
	case 8:
		return obmcMask8[:]
	case 16:
		return obmcMask16[:]
	}
	return obmcMask32[:]
}

// wedgeMasks is WedgeMasks[bsize][flipSign][wedge], each a w*h array.
var (
	wedgeOnce  sync.Once
	wedgeMasks [blockSizes][2][wedgeTypes][]uint8
)

// initWedgeMasks is initialise_wedge_mask_table.
func initWedgeMasks() {
	const n = maskMasterSize
	var master [6][n][n]int
	for j := 0; j < n; j++ {
		shift := n / 4
		for i := 0; i < n; i += 2 {
			master[wedgeOblique63][i][j] = int(wedgeMasterObliqueEven[clip3(0, n-1, j-shift)])
			shift--
			master[wedgeOblique63][i+1][j] = int(wedgeMasterObliqueOdd[clip3(0, n-1, j-shift)])
			master[wedgeVertical][i][j] = int(wedgeMasterVertical[j])
			master[wedgeVertical][i+1][j] = int(wedgeMasterVertical[j])
		}
	}
	for i := 0; i < n; i++ {
		for j := 0; j < n; j++ {
			msk := master[wedgeOblique63][i][j]
			master[wedgeOblique27][j][i] = msk
			master[wedgeOblique117][i][n-1-j] = 64 - msk
			master[wedgeOblique153][n-1-j][i] = 64 - msk
			master[wedgeHorizontal][j][i] = master[wedgeVertical][i][j]
		}
	}
	for bs := block8x8; bs < blockSizes; bs++ {
		if wedgeBits[bs] == 0 {
			continue
		}
		w, h := blockWidth(bs), blockHeight(bs)
		shape := 2
		if h > w {
			shape = 0
		} else if h < w {
			shape = 1
		}
		for wedge := 0; wedge < wedgeTypes; wedge++ {
			cb := &wedgeCodebook[shape][wedge]
			dir := int(cb[0])
			xoff := n/2 - ((int(cb[1]) * w) >> 3)
			yoff := n/2 - ((int(cb[2]) * h) >> 3)
			sum := 0
			for i := 0; i < w; i++ {
				sum += master[dir][yoff][xoff+i]
			}
			for i := 1; i < h; i++ {
				sum += master[dir][yoff+i][xoff]
			}
			avg := (sum + (w+h-1)/2) / (w + h - 1)
			flip := b2i(avg < 32)
			a := make([]uint8, w*h)
			b := make([]uint8, w*h)
			for i := 0; i < h; i++ {
				for j := 0; j < w; j++ {
					v := master[dir][yoff+i][xoff+j]
					a[i*w+j] = uint8(v)
					b[i*w+j] = uint8(64 - v)
				}
			}
			wedgeMasks[bs][flip][wedge] = a
			wedgeMasks[bs][1-flip][wedge] = b
		}
	}
}

// distanceWeights is the distance weights process (7.11.3.15).
func (t *tileState) distanceWeights(candRow, candCol int) {
	p := t.pred
	fh := t.fh
	var dist [2]int
	ci := t.mi(candRow, candCol)
	for l := 0; l < 2; l++ {
		h := fh.orderHints[t.refFrames[ci][l]]
		dist[l] = clip3(0, maxFrameDistance, abs(t.d.getRelativeDist(h, fh.orderHint)))
	}
	d0, d1 := dist[1], dist[0]
	order := b2i(d0 <= d1)
	if d0 == 0 || d1 == 0 {
		p.fwdWeight = int(quantDistLookup[3][order])
		p.bckWeight = int(quantDistLookup[3][1-order])
		return
	}
	i := 0
	for ; i < 3; i++ {
		c0 := int(quantDistWeight[i][order])
		c1 := int(quantDistWeight[i][1-order])
		if order != 0 {
			if d0*c0 > d1*c1 {
				break
			}
		} else if d0*c0 < d1*c1 {
			break
		}
	}
	p.fwdWeight = int(quantDistLookup[i][order])
	p.bckWeight = int(quantDistLookup[i][1-order])
}

// predictInter is the inter prediction process (7.11.3.1).
func (t *tileState) predictInter(plane, x, y, w, h, candRow, candCol int) {
	p := t.pred
	fh := t.fh
	ci := t.mi(candRow, candCol)
	isCompound := t.refFrames[ci][1] > intraFrame
	isInterIntra := t.isInter && t.refFrame[1] == intraFrame
	t.roundingVariables(isCompound)
	cur := &t.frame.planes[plane]
	dst, ds := cur.pix[y*cur.stride+x:], cur.stride
	isGlobal := t.yMode == globalmv || t.yMode == globalGlobalmv
	for refList := 0; refList < 1+b2i(isCompound); refList++ {
		refFrame := int(t.refFrames[ci][refList])
		globalValid := false
		if isGlobal && fh.gmType[refFrame] > translation {
			globalValid, _, _, _, _ = setupShear(&fh.gmParams[refFrame])
		}
		var warp *[6]int
		switch {
		case w < 8 || h < 8:
		case fh.forceIntegerMv:
		case t.motionMode == localwarp && t.localValid:
			warp = &t.localWarpParams
		case isGlobal && fh.gmType[refFrame] > translation && !t.isScaled(refFrame) && globalValid:
			warp = &fh.gmParams[refFrame]
		}
		m := t.mvs[ci][refList].mv()
		var rd refDims
		if !t.useIntrabc {
			rd = t.refDims(fh.refFrameIdx[refFrame-lastFrame])
		} else {
			rd = t.refDims(-1)
		}
		startX, startY, stepX, stepY := t.mvScaling(plane, rd, x, y, m)
		if t.useIntrabc {
			rd.frameWidth = t.miCols * 4
			rd.frameHeight = t.miRows * 4
			rd.upscaledWidth = t.miCols * 4
		}
		pd, ps := dst, ds
		if isCompound || isInterIntra {
			pd, ps = p.preds[refList][:], w
		}
		if warp != nil {
			for i8 := 0; i8 <= (h-1)>>3; i8++ {
				for j8 := 0; j8 <= (w-1)>>3; j8++ {
					t.blockWarp(warp, rd, plane, x, y, i8, j8, w, h, pd, ps, isCompound)
				}
			}
		} else {
			t.blockInterPrediction(plane, rd, startX, startY, stepX, stepY, w, h, candRow, candCol, pd, ps, isCompound)
		}
	}
	hi := int32(1)<<t.bitDepth - 1
	a, b := p.preds[0][:], p.preds[1][:]
	post := uint(p.interPostRound)
	switch {
	case isInterIntra:
		var m []uint16
		ms := maxSbSize
		if t.compoundType == compoundWedge {
			if plane == 0 {
				t.wedgeMask(w, h)
			}
			m = t.planeMask(plane, w, h)
		} else {
			t.intraModeVariantMask(w, h)
			m = p.mask[:]
		}
		// The intra prediction is in the frame already.
		blend(dst, ds, dst, ds, a, w, m, ms, w, h, 32, 6, hi)
	case !isCompound:
	case t.compoundType == compoundAverage:
		weigh(dst, ds, a, w, b, w, w, h, 1, 1, 1<<post+2*prepBias, 1+post, hi)
	case t.compoundType == compoundDistance:
		t.distanceWeights(candRow, candCol)
		weigh(dst, ds, a, w, b, w, w, h, int32(p.fwdWeight), int32(p.bckWeight), 1<<(3+post)+16*prepBias, 4+post, hi)
	default:
		if plane == 0 {
			if t.compoundType == compoundWedge {
				t.wedgeMask(w, h)
			} else {
				t.differenceWeightMask(w, h)
			}
		}
		blend(dst, ds, a, w, b, w, t.planeMask(plane, w, h), maxSbSize, w, h, 1<<(5+post)+64*prepBias, 6+post, hi)
	}
	if t.motionMode == obmc {
		t.overlappedMotionCompensation(plane, w, h)
	}
}

// predictOverlap is predict_overlap followed by the overlap blending
// process (7.11.3.10).
func (t *tileState) predictOverlap(plane, candRow, candCol, x4, y4, predW, predH, pass int, mask []int32) {
	p := t.pred
	ci := t.mi(candRow, candCol)
	m := t.mvs[ci][0].mv()
	refIdx := t.fh.refFrameIdx[int(t.refFrames[ci][0])-lastFrame]
	subX, subY := t.planeSub(plane)
	predX := (x4 * 4) >> subX
	predY := (y4 * 4) >> subY
	rd := t.refDims(refIdx)
	startX, startY, stepX, stepY := t.mvScaling(plane, rd, predX, predY, m)
	t.blockInterPrediction(plane, rd, startX, startY, stepX, stepY, predW, predH, candRow, candCol, p.obmcPred[:], predW, false)
	cur := &t.frame.planes[plane]
	for i := 0; i < predH; i++ {
		row := cur.pix[(predY+i)*cur.stride+predX:][:predW]
		o := p.obmcPred[i*predW:][:len(row)]
		if pass == 0 {
			mm := uint32(mask[i])
			for j := range row {
				row[j] = uint16((mm*uint32(row[j]) + (64-mm)*uint32(o[j]) + 32) >> 6)
			}
			continue
		}
		mk := mask[:len(row)]
		for j := range row {
			mm := uint32(mk[j])
			row[j] = uint16((mm*uint32(row[j]) + (64-mm)*uint32(o[j]) + 32) >> 6)
		}
	}
}

// wedgeMask is the wedge mask process (7.11.3.11).
func (t *tileState) wedgeMask(w, h int) {
	wedgeOnce.Do(initWedgeMasks)
	src := wedgeMasks[t.miSize][t.wedgeSign][t.wedgeIndex]
	bw := blockWidth(t.miSize)
	if src == nil {
		t.d.failf("wedge mask for block size %d", t.miSize)
	}
	for i := 0; i < h; i++ {
		m := t.pred.mask[i*maxSbSize:][:w]
		for j, v := range src[i*bw:][:w] {
			m[j] = uint16(v)
		}
	}
}

// differenceWeightMask is the difference weight mask process (7.11.3.12).
func (t *tileState) differenceWeightMask(w, h int) {
	p := t.pred
	// Rounding and the division by 16 at once: floor(floor(x/a)/b) is
	// floor(x/(a*b)).
	sh := uint(t.bitDepth-8+p.interPostRound) & 31
	rnd := int32(1) << (sh - 1)
	for i := 0; i < h; i++ {
		m := p.mask[i*maxSbSize:][:w]
		a := p.preds[0][i*w:][:len(m)]
		b := p.preds[1][i*w:][:len(m)]
		for j := range m {
			d := int32(int16(a[j])) - int32(int16(b[j]))
			if d < 0 {
				d = -d
			}
			v := min(64, 38+(d+rnd)>>(sh+4))
			if t.maskType != 0 {
				v = 64 - v
			}
			m[j] = uint16(v)
		}
	}
}

// intraModeVariantMask is the intra mode variant mask process (7.11.3.13).
func (t *tileState) intraModeVariantMask(w, h int) {
	sizeScale := maxSbSize / max(h, w)
	for i := 0; i < h; i++ {
		row := t.pred.mask[i*maxSbSize:][:w]
		for j := range row {
			var m int32
			switch t.interintraMode {
			case iiVPred:
				m = iiWeights1d[i*sizeScale]
			case iiHPred:
				m = iiWeights1d[j*sizeScale]
			case iiSmoothPred:
				m = iiWeights1d[min(i, j)*sizeScale]
			default:
				m = 32
			}
			row[j] = uint16(m)
		}
	}
}

// planeMask returns the mask for a w x h block of the plane, in rows of
// maxSbSize: the luma mask, or its average over the luma samples of each
// chroma sample.
func (t *tileState) planeMask(plane, w, h int) []uint16 {
	p := t.pred
	subX, subY := t.planeSub(plane)
	if subX == 0 {
		return p.mask[:]
	}
	if plane == 2 {
		return p.maskC[:] // made for plane 1
	}
	for y := 0; y < h; y++ {
		d := p.maskC[y*maxSbSize:][:w]
		if subY == 0 {
			m := p.mask[y*maxSbSize:][:2*w]
			for x := range d {
				d[x] = (m[2*x] + m[2*x+1] + 1) >> 1
			}
			continue
		}
		m0 := p.mask[2*y*maxSbSize:][:2*w]
		m1 := p.mask[(2*y+1)*maxSbSize:][:2*w]
		for x := range d {
			d[x] = (m0[2*x] + m0[2*x+1] + m1[2*x] + m1[2*x+1] + 2) >> 2
		}
	}
	return p.maskC[:]
}
