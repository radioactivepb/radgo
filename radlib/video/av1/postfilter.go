package av1

func (p *picture) clone() *picture {
	c := *p
	for i := 0; i < p.nplanes; i++ {
		c.planes[i].pix = append([]uint16(nil), p.planes[i].pix...)
	}
	return &c
}

// postFilter runs CDEF, superres upscaling and loop restoration (steps 2-5
// of the decode frame wrapup process) and returns LrFrame.
func (d *Decoder) postFilter() *picture {
	t := d.cur
	h := &d.fh
	cur := t.frame
	cdefFrame := cur
	if d.seq.enableCdef && !h.codedLossless && !h.allowIntrabc {
		cdefFrame = cur.clone()
		t.cdefFrame(cdefFrame)
	}
	upCdef, upCur := cdefFrame, cur
	if h.useSuperres {
		upCdef = t.upscale(cdefFrame)
		if cdefFrame == cur {
			upCur = upCdef
		} else {
			upCur = t.upscale(cur)
		}
	}
	if !h.usesLr {
		return upCdef
	}
	lr := upCdef.clone()
	t.loopRestoration(lr, upCur, upCdef)
	return lr
}

// cdefFrame is the CDEF process (7.15) writing into out (a copy of CurrFrame).
func (t *frameState) cdefFrame(out *picture) {
	for r := 0; r < t.miRows; r += 2 {
		for c := 0; c < t.miCols; c += 2 {
			idx := int(t.cdefIdx[(r>>4)*t.cdefStride+(c>>4)])
			t.cdefBlock(out, r, c, idx)
		}
	}
}

func (t *frameState) cdefBlock(out *picture, r, c, idx int) {
	if idx == -1 {
		return
	}
	h := t.fh
	coeffShift := uint(t.bitDepth - 8)
	skip := t.skips[t.mi(r, c)] && t.skips[t.mi(r+1, c)] && t.skips[t.mi(r, c+1)] && t.skips[t.mi(r+1, c+1)]
	if skip {
		return
	}
	yDir, variance := t.cdefDirection(r, c)
	priStr := h.cdefYPri[idx] << coeffShift
	secStr := h.cdefYSec[idx] << coeffShift
	dir := 0
	if priStr != 0 {
		dir = yDir
	}
	varStr := 0
	if variance>>6 != 0 {
		varStr = min(floorLog2(variance>>6), 12)
	}
	if variance != 0 {
		priStr = (priStr*(4+varStr) + 8) >> 4
	} else {
		priStr = 0
	}
	damping := h.cdefDamping + int(coeffShift)
	t.cdefFilter(out, 0, r, c, priStr, secStr, damping, dir)
	if t.numPlanes == 1 {
		return
	}
	priStr = h.cdefUVPri[idx] << coeffShift
	secStr = h.cdefUVSec[idx] << coeffShift
	dir = 0
	if priStr != 0 {
		dir = int(cdefUvDir[t.subX][t.subY][yDir])
	}
	damping = h.cdefDamping + int(coeffShift) - 1
	t.cdefFilter(out, 1, r, c, priStr, secStr, damping, dir)
	t.cdefFilter(out, 2, r, c, priStr, secStr, damping, dir)
}

func (t *frameState) cdefDirection(r, c int) (int, int) {
	var cost [8]int
	var partial [8][15]int
	x0 := c << miSizeLog2
	y0 := r << miSizeLog2
	pb := &t.frame.planes[0]
	sh := uint(t.bitDepth - 8)
	for i := 0; i < 8; i++ {
		row := pb.pix[(y0+i)*pb.stride+x0:]
		for j := 0; j < 8; j++ {
			x := int(row[j]>>sh) - 128
			partial[0][i+j] += x
			partial[1][i+j/2] += x
			partial[2][i] += x
			partial[3][3+i-j/2] += x
			partial[4][7+i-j] += x
			partial[5][3-i/2+j] += x
			partial[6][j] += x
			partial[7][i/2+j] += x
		}
	}
	for i := 0; i < 8; i++ {
		cost[2] += partial[2][i] * partial[2][i]
		cost[6] += partial[6][i] * partial[6][i]
	}
	cost[2] *= int(divTable[8])
	cost[6] *= int(divTable[8])
	for i := 0; i < 7; i++ {
		cost[0] += (partial[0][i]*partial[0][i] + partial[0][14-i]*partial[0][14-i]) * int(divTable[i+1])
		cost[4] += (partial[4][i]*partial[4][i] + partial[4][14-i]*partial[4][14-i]) * int(divTable[i+1])
	}
	cost[0] += partial[0][7] * partial[0][7] * int(divTable[8])
	cost[4] += partial[4][7] * partial[4][7] * int(divTable[8])
	for i := 1; i < 8; i += 2 {
		for j := 0; j < 5; j++ {
			cost[i] += partial[i][3+j] * partial[i][3+j]
		}
		cost[i] *= int(divTable[8])
		for j := 0; j < 3; j++ {
			cost[i] += (partial[i][j]*partial[i][j] + partial[i][10-j]*partial[i][10-j]) * int(divTable[2*j+2])
		}
	}
	bestCost, yDir := 0, 0
	for i := 0; i < 8; i++ {
		if cost[i] > bestCost {
			bestCost = cost[i]
			yDir = i
		}
	}
	return yDir, (bestCost - cost[(yDir+4)&7]) >> 10
}

func constrain(diff, threshold, damping int) int {
	if threshold == 0 {
		return 0
	}
	dampingAdj := max(0, damping-floorLog2(threshold))
	v := clip3(0, abs(diff), threshold-(abs(diff)>>dampingAdj))
	if diff < 0 {
		return -v
	}
	return v
}

func (t *frameState) cdefFilter(out *picture, plane, r, c, priStr, secStr, damping, dir int) {
	coeffShift := uint(t.bitDepth - 8)
	subX, subY := t.planeSub(plane)
	x0 := (c * miSize) >> subX
	y0 := (r * miSize) >> subY
	w := 8 >> subX
	h := 8 >> subY
	src := &t.frame.planes[plane]
	dst := &out.planes[plane]
	priTap := &cdefPriTaps[(priStr>>coeffShift)&1]
	secTap := &cdefSecTaps[(priStr>>coeffShift)&1]
	// is_inside_filter_region covers the whole frame.
	maxY := t.miRows * miSize >> subY
	maxX := t.miCols * miSize >> subX
	get := func(i, j, d, k, sign int) (int, bool) {
		y := y0 + i + sign*int(cdefDirections[d][k][0])
		x := x0 + j + sign*int(cdefDirections[d][k][1])
		if y < 0 || x < 0 || y >= maxY || x >= maxX {
			return 0, false
		}
		return int(src.pix[y*src.stride+x]), true
	}
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			sum := 0
			x := int(src.pix[(y0+i)*src.stride+x0+j])
			mx, mn := x, x
			for k := 0; k < 2; k++ {
				for sign := -1; sign <= 1; sign += 2 {
					if p, ok := get(i, j, dir, k, sign); ok {
						sum += int(priTap[k]) * constrain(p-x, priStr, damping)
						mx = max(p, mx)
						mn = min(p, mn)
					}
					for dirOff := -2; dirOff <= 2; dirOff += 4 {
						if s, ok := get(i, j, (dir+dirOff)&7, k, sign); ok {
							sum += int(secTap[k]) * constrain(s-x, secStr, damping)
							mx = max(s, mx)
							mn = min(s, mn)
						}
					}
				}
			}
			neg := 0
			if sum < 0 {
				neg = 1
			}
			dst.pix[(y0+i)*dst.stride+x0+j] = uint16(clip3(mn, mx, x+((8+sum-neg)>>4)))
		}
	}
}

// upscale is the upscaling process (7.16).
func (t *frameState) upscale(in *picture) *picture {
	h := t.fh
	padW := (h.upscaledWidth + 127) &^ 127
	padH := (t.miRows*4 + 127) &^ 127
	out := newPicture(h.upscaledWidth, h.frameHeight, padW, padH, t.subX, t.subY, t.numPlanes, t.bitDepth)
	mxv := 1<<t.bitDepth - 1
	for plane := 0; plane < t.numPlanes; plane++ {
		subX, subY := t.planeSub(plane)
		downW := round2(h.frameWidth, uint(subX))
		upW := round2(h.upscaledWidth, uint(subX))
		planeH := round2(h.frameHeight, uint(subY))
		stepX := ((downW << superresScaleBits) + upW/2) / upW
		err := upW*stepX - downW<<superresScaleBits
		initialSubpelX := (-((upW-downW)<<(superresScaleBits-1))+upW/2)/upW + 1<<(superresExtraBits-1) - err/2
		initialSubpelX &= superresScaleMask
		miW := t.miCols >> subX
		maxX := miW*miSize - 1
		src := &in.planes[plane]
		dst := &out.planes[plane]
		for y := 0; y < planeH; y++ {
			srow := src.pix[y*src.stride:]
			drow := dst.pix[y*dst.stride:]
			for x := 0; x < upW; x++ {
				srcX := -(1 << superresScaleBits) + initialSubpelX + x*stepX
				srcXPx := srcX >> superresScaleBits
				srcXSubpel := (srcX & superresScaleMask) >> superresExtraBits
				sum := 0
				f := &upscaleFilter[srcXSubpel]
				for k := 0; k < superresFilterTaps; k++ {
					sx := clip3(0, maxX, srcXPx+k-superresFilterOffset)
					sum += int(srow[sx]) * int(f[k])
				}
				drow[x] = uint16(clip3(0, mxv, round2(sum, filterBits)))
			}
		}
	}
	return out
}

// lrCtx holds the per-block state of the loop restoration process.
type lrCtx struct {
	t            *frameState
	cur, cdef    *planeBuf
	stripeStartY int
	stripeEndY   int
	planeEndX    int
	planeEndY    int
}

func (l *lrCtx) sample(x, y int) int {
	x = max(0, min(l.planeEndX, x))
	y = max(0, min(l.planeEndY, y))
	if y < l.stripeStartY {
		y = max(l.stripeStartY-2, y)
		return int(l.cur.pix[y*l.cur.stride+x])
	} else if y > l.stripeEndY {
		y = min(l.stripeEndY+2, y)
		return int(l.cur.pix[y*l.cur.stride+x])
	}
	return int(l.cdef.pix[y*l.cdef.stride+x])
}

// loopRestoration is the loop restoration process (7.17).
func (t *frameState) loopRestoration(lr, upCur, upCdef *picture) {
	h := t.fh
	for y := 0; y < h.frameHeight; y += miSize {
		for x := 0; x < h.upscaledWidth; x += miSize {
			for plane := 0; plane < t.numPlanes; plane++ {
				if h.frameRestorationType[plane] != restoreNone {
					t.loopRestoreBlock(lr, upCur, upCdef, plane, y>>miSizeLog2, x>>miSizeLog2)
				}
			}
		}
	}
}

func (t *frameState) loopRestoreBlock(lr, upCur, upCdef *picture, plane, row, col int) {
	h := t.fh
	lumaY := row * miSize
	stripeNum := (lumaY + 8) / 64
	subX, subY := t.planeSub(plane)
	l := lrCtx{t: t, cur: &upCur.planes[plane], cdef: &upCdef.planes[plane]}
	l.stripeStartY = (-8 + stripeNum*64) >> subY
	l.stripeEndY = l.stripeStartY + (64 >> subY) - 1
	unitSize := h.loopRestorationSize[plane]
	unitRows := t.lrUnitRows[plane]
	unitCols := t.lrUnitCols[plane]
	unitRow := min(unitRows-1, ((row*miSize+8)>>subY)/unitSize)
	unitCol := min(unitCols-1, ((col*miSize)>>subX)/unitSize)
	l.planeEndX = round2(h.upscaledWidth, uint(subX)) - 1
	l.planeEndY = round2(h.frameHeight, uint(subY)) - 1
	x := (col * miSize) >> subX
	y := (row * miSize) >> subY
	w := min(miSize>>subX, l.planeEndX-x+1)
	hh := min(miSize>>subY, l.planeEndY-y+1)
	if w <= 0 || hh <= 0 {
		return
	}
	u := unitRow*unitCols + unitCol
	switch t.lrType[plane][u] {
	case restoreWiener:
		t.wienerFilter(&l, &lr.planes[plane], plane, u, x, y, w, hh)
	case restoreSgrproj:
		t.selfGuidedFilter(&l, &lr.planes[plane], plane, u, x, y, w, hh)
	}
}

func (t *frameState) wienerFilter(l *lrCtx, dst *planeBuf, plane, u, x, y, w, h int) {
	round0, round1 := uint(3), uint(11)
	if t.bitDepth == 12 {
		round0, round1 = 5, 9
	}
	var vf, hf [7]int
	wienerCoeff(t.lrWiener[plane][u][0], &vf)
	wienerCoeff(t.lrWiener[plane][u][1], &hf)
	bd := t.bitDepth
	offset := 1 << (uint(bd) + filterBits - round0 - 1)
	limit := 1<<(uint(bd)+1+filterBits-round0) - 1
	var inter [10][4]int
	for r := 0; r < h+6; r++ {
		for c := 0; c < w; c++ {
			s := 0
			for k := 0; k < 7; k++ {
				s += hf[k] * l.sample(x+c+k-3, y+r-3)
			}
			v := round2(s, round0)
			inter[r][c] = clip3(-offset, limit-offset, v)
		}
	}
	mx := 1<<bd - 1
	for r := 0; r < h; r++ {
		for c := 0; c < w; c++ {
			s := 0
			for k := 0; k < 7; k++ {
				s += vf[k] * inter[r+k][c]
			}
			dst.pix[(y+r)*dst.stride+x+c] = uint16(clip3(0, mx, round2(s, round1)))
		}
	}
}

func wienerCoeff(coeff [3]int8, f *[7]int) {
	f[3] = 128
	for i := 0; i < 3; i++ {
		c := int(coeff[i])
		f[i] = c
		f[6-i] = c
		f[3] -= 2 * c
	}
}

func (t *frameState) selfGuidedFilter(l *lrCtx, dst *planeBuf, plane, u, x, y, w, h int) {
	set := int(t.lrSgrSet[plane][u])
	var flt0, flt1 [4][4]int
	t.boxFilter(l, &flt0, x, y, w, h, set, 0)
	t.boxFilter(l, &flt1, x, y, w, h, set, 1)
	w0 := int(t.lrSgrXqd[plane][u][0])
	w1 := int(t.lrSgrXqd[plane][u][1])
	w2 := (1 << sgrprojPrjBits) - w0 - w1
	r0 := sgrParams[set][0]
	r1 := sgrParams[set][2]
	mx := 1<<t.bitDepth - 1
	for i := 0; i < h; i++ {
		for j := 0; j < w; j++ {
			uu := int(l.cdef.pix[(y+i)*l.cdef.stride+x+j]) << sgrprojRstBits
			v := w1 * uu
			if r0 != 0 {
				v += w0 * flt0[i][j]
			} else {
				v += w0 * uu
			}
			if r1 != 0 {
				v += w2 * flt1[i][j]
			} else {
				v += w2 * uu
			}
			s := round2(v, sgrprojRstBits+sgrprojPrjBits)
			dst.pix[(y+i)*dst.stride+x+j] = uint16(clip3(0, mx, s))
		}
	}
}

func (t *frameState) boxFilter(l *lrCtx, F *[4][4]int, x, y, w, h, set, pass int) {
	r := int(sgrParams[set][pass*2])
	if r == 0 {
		return
	}
	eps := int(sgrParams[set][pass*2+1])
	bd := t.bitDepth
	n := (2*r + 1) * (2*r + 1)
	n2e := n * n * eps
	s := ((1 << sgrprojMtableBits) + n2e/2) / n2e
	oneOverN := ((1 << sgrprojRecipBits) + n/2) / n
	var A, B [6][6]int
	for i := -1; i < h+1; i++ {
		for j := -1; j < w+1; j++ {
			a, b := 0, 0
			for dy := -r; dy <= r; dy++ {
				for dx := -r; dx <= r; dx++ {
					c := l.sample(x+j+dx, y+i+dy)
					a += c * c
					b += c
				}
			}
			a = round2(a, uint(2*(bd-8)))
			d := round2(b, uint(bd-8))
			p := max(0, a*n-d*d)
			// p*s and b2 need 32 unsigned bits; use 64 so that 32-bit
			// platforms do not overflow.
			z := int(round2w(int64(p)*int64(s), sgrprojMtableBits))
			var a2 int
			switch {
			case z >= 255:
				a2 = 256
			case z == 0:
				a2 = 1
			default:
				a2 = ((z << sgrprojSgrBits) + z/2) / (z + 1)
			}
			b2 := int64((1<<sgrprojSgrBits)-a2) * int64(b) * int64(oneOverN)
			A[i+1][j+1] = a2
			B[i+1][j+1] = int(round2w(b2, sgrprojRecipBits))
		}
	}
	for i := 0; i < h; i++ {
		shift := uint(5)
		if pass == 0 && i&1 != 0 {
			shift = 4
		}
		for j := 0; j < w; j++ {
			a, b := 0, 0
			for dy := -1; dy <= 1; dy++ {
				for dx := -1; dx <= 1; dx++ {
					var weight int
					if pass == 0 {
						if (i+dy)&1 != 0 {
							weight = 5
							if dx == 0 {
								weight = 6
							}
						}
					} else {
						weight = 3
						if dx == 0 || dy == 0 {
							weight = 4
						}
					}
					a += weight * A[i+dy+1][j+dx+1]
					b += weight * B[i+dy+1][j+dx+1]
				}
			}
			v := a*int(l.cdef.pix[(y+i)*l.cdef.stride+x+j]) + b
			F[i][j] = round2(v, sgrprojSgrBits+shift-sgrprojRstBits)
		}
	}
}
