package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// edgeAt is the index of the first sample of an edge, since those before it are
// used too: the corner, and what vectors read before the first that counts.
const edgeAt = 32

// intraEdge is the samples above or left of a block. Where they have to be twice
// as close, half has those in the middle between the one of the same index and
// the one before it.
type intraEdge struct {
	samples, half [edgeAt + 3*64 + codec.EdgeSlack]uint16
	log2Closer    int // 1 with half
}

// intraState is what the prediction of a block needs, and the buffers for it.
type intraState struct {
	above, left intraEdge
	columns     [64 * (64 + codec.EdgeSlack)]uint16
	pred        [64*64 + codec.EdgeSlack]uint16
}

// extend sets the samples from the one at have to the one before n to the last
// before them.
func (e *intraEdge) extend(have, n int) {
	if have < n {
		fillSamples(e.samples[edgeAt+have:edgeAt+n], e.samples[edgeAt+have-1])
	}
}

func fillSamples(s []uint16, v uint16) {
	for i := range s {
		s[i] = v
	}
}

// predictIntra is the intra prediction process (7.11.2).
func (t *tileState) predictIntra(plane, x, y int, haveLeft, haveAbove, haveAboveRight, haveBelowLeft bool, mode, log2W, log2H int) {
	w := 1 << log2W
	h := 1 << log2H
	maxX := t.miCols*miSize - 1
	maxY := t.miRows*miSize - 1
	if plane > 0 {
		maxX = ((t.miCols * miSize) >> t.subX) - 1
		maxY = ((t.miRows * miSize) >> t.subY) - 1
	}
	pb := &t.frame.planes[plane]
	stride := pb.stride
	at := y*stride + x
	dst := pb.pix[at:]
	angle := 0
	nAbove, nLeft := w, h
	if isDirectionalMode(mode) {
		angleDelta := t.angleDeltaY
		if plane > 0 {
			angleDelta = t.angleDeltaUV
		}
		angle = int(modeToAngle[mode]) + angleDelta*angleStep
		if angle < 90 {
			nAbove += h
		} else if angle > 180 {
			nLeft += w
		}
	}

	in := &t.intra
	above, left := &in.above, &in.left
	above.log2Closer, left.log2Closer = 0, 0
	a, l := above.samples[edgeAt:], left.samples[edgeAt:]
	half := uint16(1) << (t.bitDepth - 1)
	corner := half
	switch {
	case haveAbove:
		n := w
		if haveAboveRight {
			n = 2 * w
		}
		n = min(n, maxX-x+1, nAbove)
		copy(a[:n], pb.pix[at-stride:])
		above.extend(n, nAbove)
		corner = a[0]
	case haveLeft:
		fillSamples(a[:nAbove], pb.pix[at-1])
	default:
		fillSamples(a[:nAbove], half-1)
	}
	switch {
	case haveLeft:
		n := h
		if haveBelowLeft {
			n = 2 * h
		}
		n = min(n, maxY-y+1, nLeft)
		column := pb.pix[at-1:]
		for i := range l[:n] {
			l[i] = column[i*stride]
		}
		left.extend(n, nLeft)
		corner = l[0]
		if haveAbove {
			corner = pb.pix[at-stride-1]
		}
	case haveAbove:
		fillSamples(l[:nLeft], a[0])
	default:
		fillSamples(l[:nLeft], half+1)
	}

	switch {
	case plane == 0 && t.useFilterIntra:
		in.recursive(dst, stride, corner, w, h, recursiveTaps[t.filterIntraMode], t.bitDepth)
	case angle == 90:
		for i := range h {
			copy(dst[i*stride:][:w], a)
		}
	case angle == 180:
		codec.SpreadLeft(dst, stride, l, w, h)
	case angle != 0:
		above.samples[edgeAt-1], left.samples[edgeAt-1] = corner, corner
		if t.seq.enableIntraEdgeFilter {
			t.prepareEdges(plane, angle, w, h, haveLeft, haveAbove, min(w, maxX-x+1), min(h, maxY-y+1))
		}
		in.directional(dst, stride, angle, w, h)
	case mode == smoothPred:
		codec.Smooth(dst, stride, a, l, smWeights(log2W), smWeights(log2H), l[h-1], a[w-1], w, h)
	case mode == smoothVPred:
		codec.SmoothDown(dst, stride, a, smWeights(log2H), l[h-1], w, h)
	case mode == smoothHPred:
		codec.SmoothAcross(dst, stride, l, smWeights(log2W), a[w-1], w, h)
	case mode == dcPred:
		sum, n := 0, 0
		if haveAbove {
			for _, v := range a[:w] {
				sum += int(v)
			}
			n = w
		}
		if haveLeft {
			for _, v := range l[:h] {
				sum += int(v)
			}
			n += h
		}
		v := half
		if n > 0 {
			v = uint16((sum + n>>1) / n)
		}
		codec.Fill(dst, stride, w, h, v)
	default:
		codec.Paeth(dst, stride, a, l, corner, w, h)
	}
}

// recursiveTaps are intraFilterTaps for the kernels.
var recursiveTaps = func() (taps [5]*codec.RecursiveTaps) {
	for i := range taps {
		taps[i] = codec.NewRecursiveTaps(&intraFilterTaps[i])
	}
	return taps
}()

// recursive is the recursive intra prediction process (7.11.2.3).
func (in *intraState) recursive(dst []uint16, stride int, corner uint16, w, h int, taps *codec.RecursiveTaps, bitDepth int) {
	pred, n := in.pred[:], w+1
	pred[0] = corner
	copy(pred[1:n], in.above.samples[edgeAt:])
	for i, v := range in.left.samples[edgeAt:][:h] {
		pred[(i+1)*n] = v
	}
	codec.Recursive(pred, n, w, h, taps, 1<<bitDepth-1)
	for i := range h {
		copy(dst[i*stride:][:w], pred[(i+1)*n+1:])
	}
}

// prepareEdges smooths the edges for a direction, or puts samples between
// theirs. Of the block, aboveW x leftH samples are in the frame.
func (t *tileState) prepareEdges(plane, angle, w, h int, haveLeft, haveAbove bool, aboveW, leftH int) {
	in := &t.intra
	above, left := &in.above, &in.left
	filterType := t.intraFilterType(plane)
	if angle > 90 && angle < 180 && w+h >= 24 {
		v := (int(left.samples[edgeAt])*5 + int(above.samples[edgeAt-1])*6 + int(above.samples[edgeAt])*5 + 8) >> 4
		left.samples[edgeAt-1] = uint16(v)
		above.samples[edgeAt-1] = uint16(v)
	}
	nAbove, nLeft := w, h
	if angle < 90 {
		aboveW += h
		nAbove += h
	} else if angle > 180 {
		leftH += w
		nLeft += w
	}
	if haveAbove {
		in.soften(above, aboveW, intraEdgeFilterStrength(w, h, filterType, angle-90))
	}
	if haveLeft {
		in.soften(left, leftH, intraEdgeFilterStrength(w, h, filterType, angle-180))
	}
	if intraEdgeUpsample(w, h, filterType, angle-90) {
		above.closer(nAbove, 1<<t.bitDepth-1)
	}
	if intraEdgeUpsample(w, h, filterType, angle-180) {
		left.closer(nLeft, 1<<t.bitDepth-1)
	}
}

// soften is the intra edge filter process (7.11.2.12) for n samples. The corner
// stays as it is.
func (in *intraState) soften(e *intraEdge, n, strength int) {
	if strength == 0 {
		return
	}
	from, to := in.columns[:], in.pred[:]
	s := e.samples[edgeAt-1:]
	from[0] = s[0]
	copy(from[1:n+2], s)
	from[n+2], from[n+3] = s[n], s[n]
	k := &intraEdgeKernel[strength-1]
	codec.Soften(to, from, n, k[0], k[1], k[2])
	copy(s[1:n+1], to)
}

// closer is the intra edge upsample process (7.11.2.11) for n samples.
func (e *intraEdge) closer(n int, hi int32) {
	s := e.samples[edgeAt-2:][:n+3]
	s[0], s[n+2] = s[1], s[n+1]
	for i := range n {
		v := 9*(int32(s[i+1])+int32(s[i+2])) - int32(s[i]) - int32(s[i+3])
		e.half[edgeAt+i] = uint16(max(0, min(hi, (v+8)>>4)))
	}
	e.log2Closer = 1
}

// run writes n samples that are at one after the other: position counts 64ths
// of the distance between samples, and is rounded down to a 32nd of that
// between the closer ones. It may write up to RunLength samples.
func (e *intraEdge) run(dst []uint16, position, n int) {
	n = codec.RunLength(n)
	if e.log2Closer == 0 {
		a := e.samples[edgeAt+position>>6:]
		codec.Between(dst, a, a[1:], n, position>>1&31)
		return
	}
	i, weight := position>>6, position&31
	if position&32 == 0 {
		codec.Between(dst, e.samples[edgeAt+i:], e.half[edgeAt+i+1:], n, weight)
	} else {
		codec.Between(dst, e.half[edgeAt+i+1:], e.samples[edgeAt+i+1:], n, weight)
	}
}

// directional is the directional intra prediction process (7.11.2.4) for the
// angles between the axes.
func (in *intraState) directional(dst []uint16, stride, angle, w, h int) {
	above, left := &in.above, &in.left
	switch {
	case angle < 90:
		dx := int(drIntraDerivative[angle])
		n := w + h
		last := above.samples[edgeAt+n-1]
		fillSamples(above.samples[edgeAt+n:][:w+1], last)
		if above.log2Closer == 1 {
			fillSamples(above.half[edgeAt+n:][:w+1], last)
		}
		for i := range h {
			above.run(dst[i*stride:], min((i+1)*dx, (n-1)<<6), w)
		}
	case angle > 180:
		dy := int(drIntraDerivative[270-angle])
		for j := range w {
			left.run(in.columns[j*h:], (j+1)*dy, h)
		}
		codec.Transpose(dst, stride, in.columns[:], h, h, w)
	default:
		dx, dy := int(drIntraDerivative[180-angle]), int(drIntraDerivative[angle-90])
		// The first samples of a row are beyond the corner and come from the
		// left, where a column begins as far down.
		beyond := func(i, d int) int { return max(0, ((i+1)*d+63)>>6-1) }
		const height = 64 + codec.EdgeSlack
		n := min(w, beyond(h-1, dx))
		for j := range n {
			if first := beyond(j, dy); first < h {
				left.run(in.columns[j*height+first:], first<<6-(j+1)*dy, h-first)
			}
		}
		n = min(w, (n+7)&^7)
		codec.Transpose(in.pred[:], w, in.columns[:], height, h, n)
		for i := range h {
			row := dst[i*stride:][:w]
			n := min(w, beyond(i, dx))
			if n < w {
				from := w - codec.RunLength(w-n)
				above.run(row[from:], from<<6-(i+1)*dx, w-from)
			}
			copy(row[:n], in.pred[i*w:])
		}
	}
}

func (t *tileState) isSmooth(row, col, plane int) bool {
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

func (t *tileState) intraFilterType(plane int) int {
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

func smWeights(log2 int) []uint16 {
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

// predictPalette is the palette prediction process.
func (t *tileState) predictPalette(plane, startX, startY, x, y, txSz int) {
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

// predictChromaFromLuma is the CfL process (7.11.5).
func (t *tileState) predictChromaFromLuma(plane, startX, startY, txSz int) {
	w := int(txWidth[txSz])
	h := int(txHeight[txSz])
	subX, subY := t.subX, t.subY
	alpha := t.cflAlphaU
	if plane == 2 {
		alpha = t.cflAlphaV
	}
	const stride = codec.LumaStride
	luma := t.intra.pred[:stride*stride]
	from := &t.frame.planes[0]
	// Where no luma was predicted, that before it counts.
	haveW, haveH := min(w, t.maxLumaW>>subX-startX), min(h, t.maxLumaH>>subY-startY)
	codec.ChromaLuma(luma, from.pix[startY<<subY*from.stride+startX<<subX:], from.stride, haveW, haveH, subX, subY)
	sum := 0
	for i := range h {
		row := luma[i*stride:][:w]
		if i >= haveH {
			copy(row, luma[(haveH-1)*stride:])
		} else if haveW < w {
			fillSamples(row[haveW:], row[haveW-1])
		}
		for _, v := range row {
			sum += int(v)
		}
	}
	mean := round2(sum, uint(txWidthLog2[txSz]+txHeightLog2[txSz]))
	pb := &t.frame.planes[plane]
	codec.AddLuma(pb.pix[startY*pb.stride+startX:], pb.stride, luma, w, h, mean, alpha, 1<<t.bitDepth-1)
}
