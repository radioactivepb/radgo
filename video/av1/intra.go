//go:build av1wip

package av1

// Edge arrays (AboveRow, LeftCol) are stored with an offset so that the
// specification's negative indices (down to -2) are valid.
const eo = 16

type edgeBuf [eo + 288]int

// predictIntra is the intra prediction process (7.11.2).
func (t *frameState) predictIntra(plane, x, y int, haveLeft, haveAbove, haveAboveRight, haveBelowLeft bool, mode, log2W, log2H int) {
	w := 1 << log2W
	h := 1 << log2H
	maxX := t.miCols*miSize - 1
	maxY := t.miRows*miSize - 1
	if plane > 0 {
		maxX = ((t.miCols * miSize) >> t.subX) - 1
		maxY = ((t.miRows * miSize) >> t.subY) - 1
	}
	pb := &t.frame.planes[plane]
	pix := pb.pix
	stride := pb.stride
	bd := t.bitDepth
	var above, left edgeBuf
	n := w + h
	switch {
	case !haveAbove && haveLeft:
		v := int(pix[y*stride+x-1])
		for i := 0; i < n; i++ {
			above[eo+i] = v
		}
	case !haveAbove && !haveLeft:
		v := 1<<(bd-1) - 1
		for i := 0; i < n; i++ {
			above[eo+i] = v
		}
	default:
		aw := w
		if haveAboveRight {
			aw = 2 * w
		}
		limit := min(maxX, x+aw-1)
		row := (y - 1) * stride
		for i := 0; i < n; i++ {
			above[eo+i] = int(pix[row+min(limit, x+i)])
		}
	}
	switch {
	case !haveLeft && haveAbove:
		v := int(pix[(y-1)*stride+x])
		for i := 0; i < n; i++ {
			left[eo+i] = v
		}
	case !haveLeft && !haveAbove:
		v := 1<<(bd-1) + 1
		for i := 0; i < n; i++ {
			left[eo+i] = v
		}
	default:
		lh := h
		if haveBelowLeft {
			lh = 2 * h
		}
		limit := min(maxY, y+lh-1)
		for i := 0; i < n; i++ {
			left[eo+i] = int(pix[min(limit, y+i)*stride+x-1])
		}
	}
	var corner int
	switch {
	case haveAbove && haveLeft:
		corner = int(pix[(y-1)*stride+x-1])
	case haveAbove:
		corner = int(pix[(y-1)*stride+x])
	case haveLeft:
		corner = int(pix[y*stride+x-1])
	default:
		corner = 1 << (bd - 1)
	}
	above[eo-1] = corner
	left[eo-1] = corner

	pred := t.predBuf[0][:w*h]
	switch {
	case plane == 0 && t.useFilterIntra:
		t.recursiveIntra(pred, &above, &left, w, h)
	case isDirectionalMode(mode):
		t.directionalIntra(pred, &above, &left, plane, x, y, haveLeft, haveAbove, mode, w, h, maxX, maxY)
	case mode == smoothPred || mode == smoothVPred || mode == smoothHPred:
		smoothIntra(pred, &above, &left, mode, log2W, log2H, w, h)
	case mode == dcPred:
		t.dcIntra(pred, &above, &left, haveLeft, haveAbove, log2W, log2H, w, h)
	default: // PAETH_PRED
		tl := above[eo-1]
		for i := 0; i < h; i++ {
			l := left[eo+i]
			for j := 0; j < w; j++ {
				a := above[eo+j]
				base := a + l - tl
				pLeft := abs(base - l)
				pTop := abs(base - a)
				pTopLeft := abs(base - tl)
				v := tl
				if pLeft <= pTop && pLeft <= pTopLeft {
					v = l
				} else if pTop <= pTopLeft {
					v = a
				}
				pred[i*w+j] = int32(v)
			}
		}
	}
	for i := 0; i < h; i++ {
		row := pix[(y+i)*stride+x : (y+i)*stride+x+w]
		pr := pred[i*w : i*w+w]
		for j := range row {
			row[j] = uint16(pr[j])
		}
	}
}

func (t *frameState) recursiveIntra(pred []int32, above, left *edgeBuf, w, h int) {
	w4 := w >> 2
	h2 := h >> 1
	mx := 1<<t.bitDepth - 1
	taps := &intraFilterTaps[t.filterIntraMode]
	var p [7]int
	for i2 := 0; i2 < h2; i2++ {
		for j4 := 0; j4 < w4; j4++ {
			for i := 0; i < 7; i++ {
				if i < 5 {
					switch {
					case i2 == 0:
						p[i] = above[eo+(j4<<2)+i-1]
					case j4 == 0 && i == 0:
						p[i] = left[eo+(i2<<1)-1]
					default:
						p[i] = int(pred[((i2<<1)-1)*w+(j4<<2)+i-1])
					}
				} else if j4 == 0 {
					p[i] = left[eo+(i2<<1)+i-5]
				} else {
					p[i] = int(pred[((i2<<1)+i-5)*w+(j4<<2)-1])
				}
			}
			for i1 := 0; i1 < 2; i1++ {
				for j1 := 0; j1 < 4; j1++ {
					pr := 0
					for i := 0; i < 7; i++ {
						pr += int(taps[(i1<<2)+j1][i]) * p[i]
					}
					pred[((i2<<1)+i1)*w+(j4<<2)+j1] = int32(clip3(0, mx, round2Signed(pr, intraFilterScaleBits)))
				}
			}
		}
	}
}

func (t *frameState) directionalIntra(pred []int32, above, left *edgeBuf, plane, x, y int, haveLeft, haveAbove bool, mode, w, h, maxX, maxY int) {
	angleDelta := t.angleDeltaY
	if plane > 0 {
		angleDelta = t.angleDeltaUV
	}
	pAngle := int(modeToAngle[mode]) + angleDelta*angleStep
	upsampleAbove, upsampleLeft := 0, 0
	if t.seq.enableIntraEdgeFilter {
		if pAngle != 90 && pAngle != 180 {
			if pAngle > 90 && pAngle < 180 && w+h >= 24 {
				s := left[eo]*5 + above[eo-1]*6 + above[eo]*5
				v := round2(s, 4)
				left[eo-1] = v
				above[eo-1] = v
			}
			filterType := t.intraFilterType(plane)
			if haveAbove {
				strength := intraEdgeFilterStrength(w, h, filterType, pAngle-90)
				numPx := min(w, maxX-x+1) + 1
				if pAngle < 90 {
					numPx += h
				}
				intraEdgeFilter(above, numPx, strength)
			}
			if haveLeft {
				strength := intraEdgeFilterStrength(w, h, filterType, pAngle-180)
				numPx := min(h, maxY-y+1) + 1
				if pAngle > 180 {
					numPx += w
				}
				intraEdgeFilter(left, numPx, strength)
			}
		}
		filterType := t.intraFilterType(plane)
		if intraEdgeUpsample(w, h, filterType, pAngle-90) {
			upsampleAbove = 1
			numPx := w
			if pAngle < 90 {
				numPx += h
			}
			t.intraEdgeUpsampleProc(above, numPx)
		}
		if intraEdgeUpsample(w, h, filterType, pAngle-180) {
			upsampleLeft = 1
			numPx := h
			if pAngle > 180 {
				numPx += w
			}
			t.intraEdgeUpsampleProc(left, numPx)
		}
	}
	var dx, dy int
	if pAngle < 90 {
		dx = int(drIntraDerivative[pAngle])
	} else if pAngle > 90 && pAngle < 180 {
		dx = int(drIntraDerivative[180-pAngle])
	}
	if pAngle > 90 && pAngle < 180 {
		dy = int(drIntraDerivative[pAngle-90])
	} else if pAngle > 180 {
		dy = int(drIntraDerivative[270-pAngle])
	}
	switch {
	case pAngle < 90:
		maxBaseX := (w + h - 1) << upsampleAbove
		for i := 0; i < h; i++ {
			idx := (i + 1) * dx
			shift := ((idx << upsampleAbove) >> 1) & 0x1f
			for j := 0; j < w; j++ {
				base := (idx >> (6 - upsampleAbove)) + (j << upsampleAbove)
				if base < maxBaseX {
					pred[i*w+j] = int32(round2(above[eo+base]*(32-shift)+above[eo+base+1]*shift, 5))
				} else {
					pred[i*w+j] = int32(above[eo+maxBaseX])
				}
			}
		}
	case pAngle > 90 && pAngle < 180:
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				idx := (j << 6) - (i+1)*dx
				base := idx >> (6 - upsampleAbove)
				if base >= -(1 << upsampleAbove) {
					shift := ((idx << upsampleAbove) >> 1) & 0x1f
					pred[i*w+j] = int32(round2(above[eo+base]*(32-shift)+above[eo+base+1]*shift, 5))
				} else {
					idx = (i << 6) - (j+1)*dy
					base = idx >> (6 - upsampleLeft)
					shift := ((idx << upsampleLeft) >> 1) & 0x1f
					pred[i*w+j] = int32(round2(left[eo+base]*(32-shift)+left[eo+base+1]*shift, 5))
				}
			}
		}
	case pAngle > 180:
		for j := 0; j < w; j++ {
			idx := (j + 1) * dy
			shift := ((idx << upsampleLeft) >> 1) & 0x1f
			for i := 0; i < h; i++ {
				base := (idx >> (6 - upsampleLeft)) + (i << upsampleLeft)
				pred[i*w+j] = int32(round2(left[eo+base]*(32-shift)+left[eo+base+1]*shift, 5))
			}
		}
	case pAngle == 90:
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				pred[i*w+j] = int32(above[eo+j])
			}
		}
	default: // 180
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				pred[i*w+j] = int32(left[eo+i])
			}
		}
	}
}

func (t *frameState) isSmooth(row, col, plane int) bool {
	var mode int
	i := t.mi(row, col)
	if plane == 0 {
		mode = int(t.yModes[i])
	} else {
		if t.refFrames[i][0] > intraFrame {
			return false
		}
		mode = int(t.uvModes[i])
	}
	return mode == smoothPred || mode == smoothVPred || mode == smoothHPred
}

func (t *frameState) intraFilterType(plane int) int {
	aboveSmooth, leftSmooth := false, false
	availU, availL := t.availU, t.availL
	if plane > 0 {
		availU, availL = t.availUChroma, t.availLChroma
	}
	if availU {
		r, c := t.miRow-1, t.miCol
		if plane > 0 {
			if t.subX != 0 && t.miCol&1 == 0 {
				c++
			}
			if t.subY != 0 && t.miRow&1 != 0 {
				r--
			}
		}
		aboveSmooth = t.isSmooth(r, c, plane)
	}
	if availL {
		r, c := t.miRow, t.miCol-1
		if plane > 0 {
			if t.subX != 0 && t.miCol&1 != 0 {
				c--
			}
			if t.subY != 0 && t.miRow&1 == 0 {
				r++
			}
		}
		leftSmooth = t.isSmooth(r, c, plane)
	}
	if aboveSmooth || leftSmooth {
		return 1
	}
	return 0
}

func intraEdgeFilterStrength(w, h, filterType, delta int) int {
	d := abs(delta)
	blkWh := w + h
	strength := 0
	if filterType == 0 {
		switch {
		case blkWh <= 8:
			if d >= 56 {
				strength = 1
			}
		case blkWh <= 12:
			if d >= 40 {
				strength = 1
			}
		case blkWh <= 16:
			if d >= 40 {
				strength = 1
			}
		case blkWh <= 24:
			if d >= 8 {
				strength = 1
			}
			if d >= 16 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		case blkWh <= 32:
			strength = 1
			if d >= 4 {
				strength = 2
			}
			if d >= 32 {
				strength = 3
			}
		default:
			strength = 3
		}
	} else {
		switch {
		case blkWh <= 8:
			if d >= 40 {
				strength = 1
			}
			if d >= 64 {
				strength = 2
			}
		case blkWh <= 16:
			if d >= 20 {
				strength = 1
			}
			if d >= 48 {
				strength = 2
			}
		case blkWh <= 24:
			if d >= 4 {
				strength = 3
			}
		default:
			strength = 3
		}
	}
	return strength
}

func intraEdgeUpsample(w, h, filterType, delta int) bool {
	d := abs(delta)
	blkWh := w + h
	if d <= 0 || d >= 40 {
		return false
	}
	if filterType == 0 {
		return blkWh <= 16
	}
	return blkWh <= 8
}

// intraEdgeFilter is the intra edge filter process over buf[-1..sz-2].
func intraEdgeFilter(buf *edgeBuf, sz, strength int) {
	if strength == 0 {
		return
	}
	var edge [300]int
	for i := 0; i < sz; i++ {
		edge[i] = buf[eo+i-1]
	}
	k := &intraEdgeKernel[strength-1]
	for i := 1; i < sz; i++ {
		s := 0
		for j := 0; j < intraEdgeTaps; j++ {
			kk := clip3(0, sz-1, i-2+j)
			s += int(k[j]) * edge[kk]
		}
		buf[eo+i-1] = (s + 8) >> 4
	}
}

func (t *frameState) intraEdgeUpsampleProc(buf *edgeBuf, numPx int) {
	var dup [80]int
	dup[0] = buf[eo-1]
	for i := -1; i < numPx; i++ {
		dup[i+2] = buf[eo+i]
	}
	dup[numPx+2] = buf[eo+numPx-1]
	mx := 1<<t.bitDepth - 1
	buf[eo-2] = dup[0]
	for i := 0; i < numPx; i++ {
		s := -dup[i] + 9*dup[i+1] + 9*dup[i+2] - dup[i+3]
		buf[eo+2*i-1] = clip3(0, mx, round2Signed(s, 4))
		buf[eo+2*i] = dup[i+2]
	}
}

func smWeights(log2 int) []int32 {
	switch log2 {
	case 2:
		return smWeightsTx4x4[:]
	case 3:
		return smWeightsTx8x8[:]
	case 4:
		return smWeightsTx16x16[:]
	case 5:
		return smWeightsTx32x32[:]
	}
	return smWeightsTx64x64[:]
}

func smoothIntra(pred []int32, above, left *edgeBuf, mode, log2W, log2H, w, h int) {
	switch mode {
	case smoothPred:
		wx := smWeights(log2W)
		wy := smWeights(log2H)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				s := int(wy[i])*above[eo+j] + (256-int(wy[i]))*left[eo+h-1] +
					int(wx[j])*left[eo+i] + (256-int(wx[j]))*above[eo+w-1]
				pred[i*w+j] = int32(round2(s, 9))
			}
		}
	case smoothVPred:
		wy := smWeights(log2H)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				s := int(wy[i])*above[eo+j] + (256-int(wy[i]))*left[eo+h-1]
				pred[i*w+j] = int32(round2(s, 8))
			}
		}
	default:
		wx := smWeights(log2W)
		for i := 0; i < h; i++ {
			for j := 0; j < w; j++ {
				s := int(wx[j])*left[eo+i] + (256-int(wx[j]))*above[eo+w-1]
				pred[i*w+j] = int32(round2(s, 8))
			}
		}
	}
}

func (t *frameState) dcIntra(pred []int32, above, left *edgeBuf, haveLeft, haveAbove bool, log2W, log2H, w, h int) {
	mx := 1<<t.bitDepth - 1
	var v int
	switch {
	case haveLeft && haveAbove:
		sum := 0
		for k := 0; k < h; k++ {
			sum += left[eo+k]
		}
		for k := 0; k < w; k++ {
			sum += above[eo+k]
		}
		sum += (w + h) >> 1
		v = sum / (w + h)
	case haveLeft:
		sum := 0
		for k := 0; k < h; k++ {
			sum += left[eo+k]
		}
		v = clip3(0, mx, (sum+(h>>1))>>log2H)
	case haveAbove:
		sum := 0
		for k := 0; k < w; k++ {
			sum += above[eo+k]
		}
		v = clip3(0, mx, (sum+(w>>1))>>log2W)
	default:
		v = 1 << (t.bitDepth - 1)
	}
	for i := range pred {
		pred[i] = int32(v)
	}
}

// predictPalette is the palette prediction process.
func (t *frameState) predictPalette(plane, startX, startY, x, y, txSz int) {
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	var palette []uint16
	var m []uint8
	switch plane {
	case 0:
		palette = t.paletteColorsY[:]
		m = t.colorMapY[:]
	case 1:
		palette = t.paletteColorsU[:]
		m = t.colorMapUV[:]
	default:
		palette = t.paletteColorsV[:]
		m = t.colorMapUV[:]
	}
	pb := &t.frame.planes[plane]
	for i := 0; i < h; i++ {
		row := pb.pix[(startY+i)*pb.stride+startX:]
		mr := m[(y*4+i)*64+x*4:]
		for j := 0; j < w; j++ {
			row[j] = palette[mr[j]]
		}
	}
}

// predictChromaFromLuma is the CfL process.
func (t *frameState) predictChromaFromLuma(plane, startX, startY, txSz int) {
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	subX, subY := t.subX, t.subY
	alpha := t.cflAlphaU
	if plane == 2 {
		alpha = t.cflAlphaV
	}
	luma := &t.frame.planes[0]
	L := t.predBuf[1][:w*h]
	lumaAvg := 0
	for i := 0; i < h; i++ {
		lumaY := min((startY+i)<<subY, t.maxLumaH-(1<<subY))
		for j := 0; j < w; j++ {
			lumaX := min((startX+j)<<subX, t.maxLumaW-(1<<subX))
			s := 0
			for dy := 0; dy <= subY; dy++ {
				for dx := 0; dx <= subX; dx++ {
					s += int(luma.pix[(lumaY+dy)*luma.stride+lumaX+dx])
				}
			}
			v := s << (3 - subX - subY)
			L[i*w+j] = int32(v)
			lumaAvg += v
		}
	}
	lumaAvg = round2(lumaAvg, uint(txWidthLog2[txSz]+txHeightLog2[txSz]))
	mx := 1<<t.bitDepth - 1
	pb := &t.frame.planes[plane]
	for i := 0; i < h; i++ {
		row := pb.pix[(startY+i)*pb.stride+startX:]
		for j := 0; j < w; j++ {
			dc := int(row[j])
			scaled := round2Signed(alpha*(int(L[i*w+j])-lumaAvg), 6)
			row[j] = uint16(clip3(0, mx, dc+scaled))
		}
	}
}
