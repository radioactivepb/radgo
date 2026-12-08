//go:build av1wip

package av1

// Inverse transforms (spec 7.13) and the reconstruct process (7.12.3).

func brev(numBits, x int) int {
	t := 0
	for i := 0; i < numBits; i++ {
		bit := (x >> i) & 1
		t += bit << (numBits - 1 - i)
	}
	return t
}

func cos128(angle int) int {
	a := angle & 255
	switch {
	case a <= 64:
		return int(cos128Lookup[a])
	case a <= 128:
		return -int(cos128Lookup[128-a])
	case a <= 192:
		return -int(cos128Lookup[a-128])
	}
	return int(cos128Lookup[256-a])
}

func sin128(angle int) int { return cos128(angle - 64) }

// itx holds the transform array T.
type itx struct {
	T [64]int
}

func (x *itx) B(a, b, angle int, flip bool) {
	ta, tb := x.T[a], x.T[b]
	c, s := cos128(angle), sin128(angle)
	u := int64(ta)*int64(c) - int64(tb)*int64(s)
	v := int64(ta)*int64(s) + int64(tb)*int64(c)
	x.T[a] = int(round2w(u, 12))
	x.T[b] = int(round2w(v, 12))
	if flip {
		x.T[a], x.T[b] = x.T[b], x.T[a]
	}
}

func (x *itx) H(a, b int, flip bool, r int) {
	if flip {
		a, b = b, a
	}
	lo := -(1 << (r - 1))
	hi := 1<<(r-1) - 1
	p, q := x.T[a], x.T[b]
	x.T[a] = clip3(lo, hi, p+q)
	x.T[b] = clip3(lo, hi, p-q)
}

func (x *itx) dct(n, r int) {
	var cp [64]int
	n0 := 1 << n
	copy(cp[:n0], x.T[:n0])
	for i := 0; i < n0; i++ {
		x.T[i] = cp[brev(n, i)]
	}
	if n == 6 {
		for i := 0; i < 16; i++ {
			x.B(32+i, 63-i, 63-4*brev(4, i), false)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			x.B(16+i, 31-i, 6+(brev(3, 7-i)<<3), false)
		}
	}
	if n == 6 {
		for i := 0; i < 16; i++ {
			x.H(32+i*2, 33+i*2, i&1 != 0, r)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			x.B(8+i, 15-i, 12+(brev(2, 3-i)<<4), false)
		}
	}
	if n >= 5 {
		for i := 0; i < 8; i++ {
			x.H(16+2*i, 17+2*i, i&1 != 0, r)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				x.B(62-i*4-j, 33+i*4+j, 60-16*brev(2, i)+64*j, true)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			x.B(4+i, 7-i, 56-32*i, false)
		}
	}
	if n >= 4 {
		for i := 0; i < 4; i++ {
			x.H(8+2*i, 9+2*i, i&1 != 0, r)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				x.B(30-4*i-j, 17+4*i+j, 24+(j<<6)+((1-i)<<5), true)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			for j := 0; j < 2; j++ {
				x.H(32+i*4+j, 35+i*4-j, i&1 != 0, r)
			}
		}
	}
	for i := 0; i < 2; i++ {
		x.B(2*i, 2*i+1, 32+16*i, i == 0)
	}
	if n >= 3 {
		for i := 0; i < 2; i++ {
			x.H(4+2*i, 5+2*i, i != 0, r)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			x.B(14-i, 9+i, 48+64*i, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 2; j++ {
				x.H(16+4*i+j, 19+4*i-j, i&1 != 0, r)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				x.B(61-i*8-j, 34+i*8+j, 56-i*32+(j>>1)*64, true)
			}
		}
	}
	for i := 0; i < 2; i++ {
		x.H(i, 3-i, false, r)
	}
	if n >= 3 {
		x.B(6, 5, 32, true)
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 2; j++ {
				x.H(8+4*i+j, 11+4*i-j, i != 0, r)
			}
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			x.B(29-i, 18+i, 48+(i>>1)*64, true)
		}
	}
	if n == 6 {
		for i := 0; i < 4; i++ {
			for j := 0; j < 4; j++ {
				x.H(32+8*i+j, 39+8*i-j, i&1 != 0, r)
			}
		}
	}
	if n >= 3 {
		for i := 0; i < 4; i++ {
			x.H(i, 7-i, false, r)
		}
	}
	if n >= 4 {
		for i := 0; i < 2; i++ {
			x.B(13-i, 10+i, 32, true)
		}
	}
	if n >= 5 {
		for i := 0; i < 2; i++ {
			for j := 0; j < 4; j++ {
				x.H(16+i*8+j, 23+i*8-j, i != 0, r)
			}
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			a := 112
			if i < 4 {
				a = 48
			}
			x.B(59-i, 36+i, a, true)
		}
	}
	if n >= 4 {
		for i := 0; i < 8; i++ {
			x.H(i, 15-i, false, r)
		}
	}
	if n >= 5 {
		for i := 0; i < 4; i++ {
			x.B(27-i, 20+i, 32, true)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			x.H(32+i, 47-i, false, r)
			x.H(48+i, 63-i, true, r)
		}
	}
	if n >= 5 {
		for i := 0; i < 16; i++ {
			x.H(i, 31-i, false, r)
		}
	}
	if n == 6 {
		for i := 0; i < 8; i++ {
			x.B(55-i, 40+i, 32, true)
		}
	}
	if n == 6 {
		for i := 0; i < 32; i++ {
			x.H(i, 63-i, false, r)
		}
	}
}

func (x *itx) adstInPerm(n int) {
	n0 := 1 << n
	var cp [16]int
	copy(cp[:n0], x.T[:n0])
	for i := 0; i < n0; i++ {
		idx := n0 - i - 1
		if i&1 != 0 {
			idx = i - 1
		}
		x.T[i] = cp[idx]
	}
}

func (x *itx) adstOutPerm(n int) {
	n0 := 1 << n
	var cp [16]int
	copy(cp[:n0], x.T[:n0])
	for i := 0; i < n0; i++ {
		a := (i >> 3) & 1
		b := ((i >> 2) & 1) ^ ((i >> 3) & 1)
		c := ((i >> 1) & 1) ^ ((i >> 2) & 1)
		d := (i & 1) ^ ((i >> 1) & 1)
		idx := ((d << 3) | (c << 2) | (b << 1) | a) >> (4 - n)
		if i&1 != 0 {
			x.T[i] = -cp[idx]
		} else {
			x.T[i] = cp[idx]
		}
	}
}

func (x *itx) adst4() {
	T := &x.T
	var s [7]int64
	s[0] = sinpi19 * int64(T[0])
	s[1] = sinpi29 * int64(T[0])
	s[2] = sinpi39 * int64(T[1])
	s[3] = sinpi49 * int64(T[2])
	s[4] = sinpi19 * int64(T[2])
	s[5] = sinpi29 * int64(T[3])
	s[6] = sinpi49 * int64(T[3])
	a7 := int64(T[0] - T[2])
	b7 := a7 + int64(T[3])
	s[0] = s[0] + s[3]
	s[1] = s[1] - s[4]
	s[3] = s[2]
	s[2] = sinpi39 * b7
	s[0] = s[0] + s[5]
	s[1] = s[1] - s[6]
	x0 := s[0] + s[3]
	x1 := s[1] + s[3]
	x2 := s[2]
	x3 := s[0] + s[1]
	x3 = x3 - s[3]
	T[0] = int(round2w(x0, 12))
	T[1] = int(round2w(x1, 12))
	T[2] = int(round2w(x2, 12))
	T[3] = int(round2w(x3, 12))
}

func (x *itx) adst8(r int) {
	x.adstInPerm(3)
	for i := 0; i < 4; i++ {
		x.B(2*i, 2*i+1, 60-16*i, true)
	}
	for i := 0; i < 4; i++ {
		x.H(i, 4+i, false, r)
	}
	for i := 0; i < 2; i++ {
		x.B(4+3*i, 5+i, 48-32*i, true)
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			x.H(4*j+i, 2+4*j+i, false, r)
		}
	}
	for i := 0; i < 2; i++ {
		x.B(2+4*i, 3+4*i, 32, true)
	}
	x.adstOutPerm(3)
}

func (x *itx) adst16(r int) {
	x.adstInPerm(4)
	for i := 0; i < 8; i++ {
		x.B(2*i, 2*i+1, 62-8*i, true)
	}
	for i := 0; i < 8; i++ {
		x.H(i, 8+i, false, r)
	}
	for i := 0; i < 2; i++ {
		x.B(8+2*i, 9+2*i, 56-32*i, true)
		x.B(13+2*i, 12+2*i, 8+32*i, true)
	}
	for i := 0; i < 4; i++ {
		for j := 0; j < 2; j++ {
			x.H(8*j+i, 4+8*j+i, false, r)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 2; j++ {
			x.B(4+8*j+3*i, 5+8*j+i, 48-32*i, true)
		}
	}
	for i := 0; i < 2; i++ {
		for j := 0; j < 4; j++ {
			x.H(4*j+i, 2+4*j+i, false, r)
		}
	}
	for i := 0; i < 4; i++ {
		x.B(2+4*i, 3+4*i, 32, true)
	}
	x.adstOutPerm(4)
}

func (x *itx) adst(n, r int) {
	switch n {
	case 2:
		x.adst4()
	case 3:
		x.adst8(r)
	default:
		x.adst16(r)
	}
}

func (x *itx) wht(shift uint) {
	T := &x.T
	a := T[0] >> shift
	c := T[1] >> shift
	d := T[2] >> shift
	b := T[3] >> shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	T[0], T[1], T[2], T[3] = a, b, c, d
}

func (x *itx) identity(n int) {
	n0 := 1 << n
	for i := 0; i < n0; i++ {
		switch n {
		case 2:
			x.T[i] = int(round2w(int64(x.T[i])*5793, 12))
		case 3:
			x.T[i] *= 2
		case 4:
			x.T[i] = int(round2w(int64(x.T[i])*11586, 12))
		default:
			x.T[i] *= 4
		}
	}
}

func rowIsDct(t int) bool {
	return t == dctDct || t == adstDct || t == flipadstDct || t == hDct
}

func rowIsAdst(t int) bool {
	switch t {
	case dctAdst, adstAdst, dctFlipadst, flipadstFlipadst, adstFlipadst, flipadstAdst, hAdst, hFlipadst:
		return true
	}
	return false
}

func colIsDct(t int) bool {
	return t == dctDct || t == dctAdst || t == dctFlipadst || t == vDct
}

func colIsAdst(t int) bool {
	switch t {
	case adstDct, adstAdst, flipadstDct, flipadstFlipadst, adstFlipadst, flipadstAdst, vAdst, vFlipadst:
		return true
	}
	return false
}

// inverseTransform2D is the 2D inverse transform process: Dequant to
// Residual (both stored with stride w).
func (t *frameState) inverseTransform2D(txSz int) {
	log2W := int(txWidthLog2[txSz])
	log2H := int(txHeightLog2[txSz])
	w := 1 << log2W
	h := 1 << log2H
	rowShift := uint(transformRowShift[txSz])
	colShift := uint(4)
	if t.lossless {
		rowShift, colShift = 0, 0
	}
	rowClamp := t.bitDepth + 8
	colClamp := max(t.bitDepth+6, 16)
	typ := t.planeTxType
	res := t.residue[:w*h]
	dq := t.dequant[:]
	var x itx
	lo := -(1 << (colClamp - 1))
	hi := 1<<(colClamp-1) - 1
	rect := abs(log2W-log2H) == 1
	for i := 0; i < h; i++ {
		if i >= 32 {
			// Rows beyond 32 have only zero coefficients.
			for j := 0; j < w; j++ {
				x.T[j] = 0
			}
		} else {
			for j := 0; j < w; j++ {
				if j < 32 {
					x.T[j] = int(dq[i*64+j])
				} else {
					x.T[j] = 0
				}
			}
		}
		if rect {
			for j := 0; j < w; j++ {
				x.T[j] = int(round2w(int64(x.T[j])*2896, 12))
			}
		}
		switch {
		case t.lossless:
			x.wht(2)
		case rowIsDct(typ):
			x.dct(log2W, rowClamp)
		case rowIsAdst(typ):
			x.adst(log2W, rowClamp)
		default:
			x.identity(log2W)
		}
		for j := 0; j < w; j++ {
			res[i*w+j] = int32(clip3(lo, hi, round2(x.T[j], rowShift)))
		}
	}
	for j := 0; j < w; j++ {
		for i := 0; i < h; i++ {
			x.T[i] = int(res[i*w+j])
		}
		switch {
		case t.lossless:
			x.wht(0)
		case colIsDct(typ):
			x.dct(log2H, colClamp)
		case colIsAdst(typ):
			x.adst(log2H, colClamp)
		default:
			x.identity(log2H)
		}
		for i := 0; i < h; i++ {
			res[i*w+j] = int32(round2(x.T[i], colShift))
		}
	}
}

func dcQ(bitDepth, b int) int { return int(dcQlookup[(bitDepth-8)>>1][clip3(0, 255, b)]) }
func acQ(bitDepth, b int) int { return int(acQlookup[(bitDepth-8)>>1][clip3(0, 255, b)]) }

// reconstruct is the reconstruct process (7.12.3).
func (t *frameState) reconstruct(plane, x, y, txSz int) {
	h := t.fh
	dqDenom := 1
	switch txSz {
	case tx32x32, tx16x32, tx32x16, tx16x64, tx64x16:
		dqDenom = 2
	case tx64x64, tx32x64, tx64x32:
		dqDenom = 4
	}
	log2W := int(txWidthLog2[txSz])
	log2H := int(txHeightLog2[txSz])
	w := 1 << log2W
	hh := 1 << log2H
	tw := min(32, w)
	th := min(32, hh)
	typ := t.planeTxType
	flipUD := typ == flipadstDct || typ == flipadstAdst || typ == vFlipadst || typ == flipadstFlipadst
	flipLR := typ == dctFlipadst || typ == adstFlipadst || typ == hFlipadst || typ == flipadstFlipadst

	qidx := t.d.getQIndex(false, t.segmentID, t.currentQIndex)
	var dcq, acq int
	switch plane {
	case 0:
		dcq = dcQ(t.bitDepth, qidx+h.deltaQYDc)
		acq = acQ(t.bitDepth, qidx)
	case 1:
		dcq = dcQ(t.bitDepth, qidx+h.deltaQUDc)
		acq = acQ(t.bitDepth, qidx+h.deltaQUAc)
	default:
		dcq = dcQ(t.bitDepth, qidx+h.deltaQVDc)
		acq = acQ(t.bitDepth, qidx+h.deltaQVAc)
	}
	useQm := h.usingQmatrix && typ < idtx && h.segQMLevel[plane][t.segmentID] < 15
	var qm []uint8
	if useQm {
		pt := 0
		if plane > 0 {
			pt = 1
		}
		off := int(qmOffset[txSz])
		qm = quantizerMatrix[h.segQMLevel[plane][t.segmentID]][pt][off:]
	}
	lim := 1 << (7 + t.bitDepth)
	dq := t.dequant[:]
	for i := 0; i < th; i++ {
		for j := 0; j < tw; j++ {
			q := acq
			if i == 0 && j == 0 {
				q = dcq
			}
			if useQm {
				q = round2(q*int(qm[i*tw+j]), 5)
			}
			v64 := int64(t.quant[i*tw+j]) * int64(q)
			neg := v64 < 0
			if neg {
				v64 = -v64
			}
			v := int(v64&0xFFFFFF) / dqDenom
			if neg {
				v = -v
			}
			dq[i*64+j] = int32(clip3(-lim, lim-1, v))
		}
	}
	t.inverseTransform2D(txSz)
	pb := &t.frame.planes[plane]
	mx := 1<<t.bitDepth - 1
	res := t.residue[:]
	for i := 0; i < hh; i++ {
		yy := i
		if flipUD {
			yy = hh - i - 1
		}
		row := pb.pix[(y+yy)*pb.stride+x:]
		for j := 0; j < w; j++ {
			xx := j
			if flipLR {
				xx = w - j - 1
			}
			row[xx] = uint16(clip3(0, mx, int(row[xx])+int(res[i*w+j])))
		}
	}
}
