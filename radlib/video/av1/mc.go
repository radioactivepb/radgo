package av1

// Motion compensation kernels and the block inter prediction process
// (7.11.3.4) built from them.
//
// Every buffer is []uint16. Samples have at most 12 bits; intermediate
// values are signed 16-bit numbers kept in the same type. The predictions of
// a compound block are stored minus prepBias, which keeps them in 16 bits
// at every bit depth.

const prepBias = 8192

// subpel is subpelFilters in 16 bits.
var subpel = func() (t [6][16][8]int16) {
	for i := range subpelFilters {
		for j := range subpelFilters[i] {
			for k, v := range subpelFilters[i][j] {
				t[i][j][k] = int16(v)
			}
		}
	}
	return
}()

// filterHGo computes, for w x h samples,
//
//	dst[x] = clip(lo, hi, (sum of f[k]*src[x+k] + rnd) >> shift)
//
// where the samples of src are signed 16-bit numbers.
func filterHGo(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	shift &= 31
	f0, f1, f2, f3 := int32(f[0]), int32(f[1]), int32(f[2]), int32(f[3])
	f4, f5, f6, f7 := int32(f[4]), int32(f[5]), int32(f[6]), int32(f[7])
	for y := 0; y < h; y++ {
		s := src[y*ss : y*ss+w+7]
		d := dst[y*ds : y*ds+w]
		for x := range d {
			q := s[x : x+8 : x+8]
			v := f0*int32(int16(q[0])) + f1*int32(int16(q[1])) + f2*int32(int16(q[2])) + f3*int32(int16(q[3])) +
				f4*int32(int16(q[4])) + f5*int32(int16(q[5])) + f6*int32(int16(q[6])) + f7*int32(int16(q[7]))
			d[x] = uint16(max(lo, min(hi, (v+rnd)>>shift)))
		}
	}
}

// filterVGo is filterHGo down the columns: tap k reads src[k*ss+x].
func filterVGo(dst []uint16, ds int, src []uint16, ss, w, h int, f *[8]int16, rnd int32, shift uint, lo, hi int32) {
	shift &= 31
	f0, f1, f2, f3 := int32(f[0]), int32(f[1]), int32(f[2]), int32(f[3])
	f4, f5, f6, f7 := int32(f[4]), int32(f[5]), int32(f[6]), int32(f[7])
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		s0 := src[(y+0)*ss:][:len(d)]
		s1 := src[(y+1)*ss:][:len(d)]
		s2 := src[(y+2)*ss:][:len(d)]
		s3 := src[(y+3)*ss:][:len(d)]
		s4 := src[(y+4)*ss:][:len(d)]
		s5 := src[(y+5)*ss:][:len(d)]
		s6 := src[(y+6)*ss:][:len(d)]
		s7 := src[(y+7)*ss:][:len(d)]
		for x := range d {
			v := f0*int32(int16(s0[x])) + f1*int32(int16(s1[x])) + f2*int32(int16(s2[x])) + f3*int32(int16(s3[x])) +
				f4*int32(int16(s4[x])) + f5*int32(int16(s5[x])) + f6*int32(int16(s6[x])) + f7*int32(int16(s7[x]))
			d[x] = uint16(max(lo, min(hi, (v+rnd)>>shift)))
		}
	}
}

// weighGo computes dst = clip(0, hi, (w0*a + w1*b + rnd) >> shift) for w x h
// samples; a and b have rows of as and bs signed 16-bit numbers.
func weighGo(dst []uint16, ds int, a []uint16, as int, b []uint16, bs, w, h int, w0, w1, rnd int32, shift uint, hi int32) {
	shift &= 31
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		p := a[y*as:][:len(d)]
		q := b[y*bs:][:len(d)]
		for x := range d {
			v := w0*int32(int16(p[x])) + w1*int32(int16(q[x]))
			d[x] = uint16(max(0, min(hi, (v+rnd)>>shift)))
		}
	}
}

// blendGo computes dst = clip(0, hi, (m*a + (64-m)*b + rnd) >> shift) for
// w x h samples; the mask m has rows of ms samples.
func blendGo(dst []uint16, ds int, a []uint16, as int, b []uint16, bs int, m []uint16, ms, w, h int, rnd int32, shift uint, hi int32) {
	shift &= 31
	for y := 0; y < h; y++ {
		d := dst[y*ds:][:w]
		p := a[y*as:][:len(d)]
		q := b[y*bs:][:len(d)]
		k := m[y*ms:][:len(d)]
		for x := range d {
			c := int32(k[x])
			v := c*int32(int16(p[x])) + (64-c)*int32(int16(q[x]))
			d[x] = uint16(max(0, min(hi, (v+rnd)>>shift)))
		}
	}
}

func filterIndex(filt, n int) int {
	if n <= 4 {
		if filt == eighttap || filt == eighttapSharp {
			return 4
		} else if filt == eighttapSmooth {
			return 5
		}
	}
	return filt
}

// blockInterPrediction is the block inter prediction process (7.11.3.4).
// The output goes to dst with row stride ds: finished samples, or, for a
// compound block, intermediate values minus prepBias.
func (t *tileState) blockInterPrediction(plane int, rd refDims, x, y, xStep, yStep, w, h, candRow, candCol int, dst []uint16, ds int, compound bool) {
	p := t.pred
	if rd.pic == nil || plane >= rd.pic.nplanes {
		t.d.failf("missing reference frame")
	}
	ref := &rd.pic.planes[plane]
	subX, subY := t.planeSub(plane)
	lastX := ((rd.upscaledWidth + subX) >> subX) - 1
	lastY := ((rd.frameHeight + subY) >> subY) - 1
	// The reference planes may be smaller than the clamped area when the
	// reference frame is malformed; guard reads against the allocation.
	lastX = min(lastX, ref.stride-1)
	lastY = min(lastY, len(ref.pix)/ref.stride-1)
	ip := t.interpFilters[t.mi(candRow, candCol)]
	fh := &subpel[filterIndex(int(ip[1]), w)]
	fv := &subpel[filterIndex(int(ip[0]), h)]
	r0, r1 := uint(p.interRound0), uint(p.interRound1)
	hi := int32(1)<<t.bitDepth - 1
	if xStep != 1<<scaleSubpelBits || yStep != 1<<scaleSubpelBits {
		t.scaledPrediction(ref, lastX, lastY, x, y, xStep, yStep, w, h, fh, fv, dst, ds, compound)
		return
	}
	fx := (x >> 6) & subpelMask
	fy := (y >> 6) & subpelMask
	ix, iy := x>>scaleSubpelBits, y>>scaleSubpelBits

	// src starts 3 samples above and to the left of the block.
	src, ss := ref.pix, ref.stride
	if ix >= 3 && iy >= 3 && ix+w+4 <= lastX && iy+h+4 <= lastY {
		src = src[(iy-3)*ss+ix-3:]
	} else {
		padBlock(p.edge[:], w+8, src, ss, ix-3, iy-3, w+8, h+8, lastX, lastY)
		src, ss = p.edge[:], w+8
	}
	const lo16, hi16 = -1 << 15, 1<<15 - 1
	switch {
	case fx == 0 && fy == 0:
		src = src[3*ss+3:]
		if !compound {
			for i := 0; i < h; i++ {
				copy(dst[i*ds:i*ds+w], src[i*ss:i*ss+w])
			}
			return
		}
		sh := 7 - r0
		for i := 0; i < h; i++ {
			d := dst[i*ds:][:w]
			s := src[i*ss:][:len(d)]
			for j := range d {
				d[j] = s[j]<<(sh&15) - prepBias
			}
		}
	case fy == 0:
		if compound {
			filterH(dst, ds, src[3*ss:], ss, w, h, &fh[fx], 1<<(r0-1)-prepBias<<r0, r0, lo16, hi16)
		} else {
			// The rounding of both passes at once.
			filterH(dst, ds, src[3*ss:], ss, w, h, &fh[fx], 1<<(r0-1)+64, 7, 0, hi)
		}
	case fx == 0:
		sh := r1 + r0 - 7
		if compound {
			filterV(dst, ds, src[3:], ss, w, h, &fv[fy], 1<<(sh-1)-prepBias<<sh, sh, lo16, hi16)
		} else {
			filterV(dst, ds, src[3:], ss, w, h, &fv[fy], 1<<(sh-1), sh, 0, hi)
		}
	default:
		im := p.intermediate[:]
		filterH(im, maxSbSize, src, ss, w, h+7, &fh[fx], 1<<(r0-1), r0, lo16, hi16)
		if compound {
			filterV(dst, ds, im, maxSbSize, w, h, &fv[fy], 1<<(r1-1)-prepBias<<r1, r1, lo16, hi16)
		} else {
			filterV(dst, ds, im, maxSbSize, w, h, &fv[fy], 1<<(r1-1), r1, 0, hi)
		}
	}
}

// padBlock copies the w x h samples at (x, y) of src to dst, repeating the
// samples of the edges for positions outside (0, 0) to (lastX, lastY).
func padBlock(dst []uint16, ds int, src []uint16, ss, x, y, w, h, lastX, lastY int) {
	left := min(w, max(0, -x))
	right := min(w, max(0, x+w-1-lastX))
	for i := 0; i < h; i++ {
		row := src[clip3(0, lastY, y+i)*ss:][:lastX+1]
		d := dst[i*ds:][:w]
		if left > 0 {
			for j := range d[:left] {
				d[j] = row[0]
			}
		}
		if n := w - right; n > left {
			copy(d[left:n], row[x+left:])
		}
		for j := max(left, w-right); j < w; j++ {
			d[j] = row[lastX]
		}
	}
}

// scaledPrediction is the block inter prediction process for a reference
// of another size, where each sample has its own filter.
func (t *tileState) scaledPrediction(ref *planeBuf, lastX, lastY, x, y, xStep, yStep, w, h int, fh, fv *[16][8]int16, dst []uint16, ds int, compound bool) {
	p := t.pred
	interH := (((h-1)*yStep + (1 << scaleSubpelBits) - 1) >> scaleSubpelBits) + 8
	im := p.intermediate[:]
	r0, r1 := uint(p.interRound0), uint(p.interRound1)
	for r := 0; r < interH; r++ {
		row := ref.pix[clip3(0, lastY, (y>>10)+r-3)*ref.stride:]
		for c := 0; c < w; c++ {
			pos := x + xStep*c
			f := &fh[(pos>>6)&subpelMask]
			s := 0
			for k := 0; k < 8; k++ {
				s += int(f[k]) * int(row[clip3(0, lastX, (pos>>10)+k-3)])
			}
			im[r*maxSbSize+c] = uint16(round2(s, r0))
		}
	}
	for r := 0; r < h; r++ {
		pos := (y & 1023) + yStep*r
		f := &fv[(pos>>6)&subpelMask]
		base := (pos >> 10) * maxSbSize
		for c := 0; c < w; c++ {
			s := 0
			for k := 0; k < 8; k++ {
				s += int(f[k]) * int(int16(im[base+k*maxSbSize+c]))
			}
			v := round2(s, r1)
			if compound {
				dst[r*ds+c] = uint16(v - prepBias)
			} else {
				dst[r*ds+c] = uint16(t.clip1(v))
			}
		}
	}
}

// warpFilters is warpedFilters in 16 bits.
var warpFilters = func() (t [193][8]int16) {
	for i := range warpedFilters {
		for k, v := range warpedFilters[i] {
			t[i][k] = int16(v)
		}
	}
	return
}()

// blockWarp is the block warp process (7.11.3.5) for one 8x8 block. Its
// output is that of blockInterPrediction.
func (t *tileState) blockWarp(params *[6]int, rd refDims, plane, x, y, i8, j8, w, h int, dst []uint16, ds int, compound bool) {
	p := t.pred
	if rd.pic == nil || plane >= rd.pic.nplanes {
		t.d.failf("missing reference frame")
	}
	ref := &rd.pic.planes[plane]
	subX, subY := t.planeSub(plane)
	lastX := min(((rd.upscaledWidth+subX)>>subX)-1, ref.stride-1)
	lastY := min(((rd.frameHeight+subY)>>subY)-1, len(ref.pix)/ref.stride-1)
	srcX := (x + j8*8 + 4) << subX
	srcY := (y + i8*8 + 4) << subY
	sx64, sy64 := int64(srcX), int64(srcY)
	dstX := int64(params[2])*sx64 + int64(params[3])*sy64 + int64(params[0])
	dstY := int64(params[4])*sx64 + int64(params[5])*sy64 + int64(params[1])
	_, alpha, beta, gamma, delta := setupShear(params)
	x4 := dstX >> subX
	y4 := dstY >> subY
	ix4 := int(x4 >> warpedmodelPrecBits)
	sx4 := int(x4 & (1<<warpedmodelPrecBits - 1))
	iy4 := int(y4 >> warpedmodelPrecBits)
	sy4 := int(y4 & (1<<warpedmodelPrecBits - 1))
	r0, r1 := uint(p.interRound0), uint(p.interRound1)
	src, ss := ref.pix, ref.stride
	if ix4 >= 7 && iy4 >= 7 && ix4+8 <= lastX && iy4+7 <= lastY {
		src = src[(iy4-7)*ss+ix4-7:]
	} else {
		padBlock(p.edge[:], 16, src, ss, ix4-7, iy4-7, 16, 15, lastX, lastY)
		src, ss = p.edge[:], 16
	}
	var im [15][8]int32
	for i1 := range im {
		row := src[i1*ss:][:15]
		sx := sx4 - 4*alpha + beta*(i1-7)
		for i2 := range im[i1] {
			f := &warpFilters[round2(sx, warpeddiffPrecBits)+warpedpixelPrecShifts]
			sx += alpha
			q := row[i2:][:8]
			s := int32(f[0])*int32(q[0]) + int32(f[1])*int32(q[1]) + int32(f[2])*int32(q[2]) + int32(f[3])*int32(q[3]) +
				int32(f[4])*int32(q[4]) + int32(f[5])*int32(q[5]) + int32(f[6])*int32(q[6]) + int32(f[7])*int32(q[7])
			im[i1][i2] = (s + 1<<(r0-1)) >> r0
		}
	}
	hi := int32(1)<<t.bitDepth - 1
	for i1 := 0; i1 < min(8, h-i8*8); i1++ {
		d := dst[(i8*8+i1)*ds+j8*8:][:8]
		sy := sy4 - 4*gamma + delta*(i1-4)
		for i2 := 0; i2 < min(8, w-j8*8); i2++ {
			f := &warpFilters[round2(sy, warpeddiffPrecBits)+warpedpixelPrecShifts]
			sy += gamma
			s := int32(0)
			for k := range f {
				s += int32(f[k]) * im[i1+k][i2]
			}
			v := (s + 1<<(r1-1)) >> r1
			if compound {
				d[i2] = uint16(v - prepBias)
			} else {
				d[i2] = uint16(max(0, min(hi, v)))
			}
		}
	}
}
