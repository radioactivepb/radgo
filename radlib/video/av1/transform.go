package av1

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// Inverse transforms (spec 7.13) and the reconstruct process (7.12.3).

//go:generate go run gen_itx.go

func iadst4(t *[64]int32) {
	t0, t1, t2, t3 := int64(t[0]), int64(t[1]), int64(t[2]), int64(t[3])
	s0 := sinpi19*t0 + sinpi49*t2 + sinpi29*t3
	s1 := sinpi29*t0 - sinpi19*t2 - sinpi49*t3
	s2 := sinpi39 * (t0 - t2 + t3)
	s3 := sinpi39 * t1
	t[0] = int32((s0 + s3 + 2048) >> 12)
	t[1] = int32((s1 + s3 + 2048) >> 12)
	t[2] = int32((s2 + 2048) >> 12)
	t[3] = int32((s0 + s1 - s3 + 2048) >> 12)
}

func iwht4(t *[64]int32, shift uint) {
	a := t[0] >> shift
	c := t[1] >> shift
	d := t[2] >> shift
	b := t[3] >> shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	a -= b
	d += c
	t[0], t[1], t[2], t[3] = a, b, c, d
}

func identity1d(t *[64]int32, n int) {
	x := t[:1<<n]
	switch n {
	case 2:
		for i, v := range x {
			x[i] = int32((int64(v)*5793 + 2048) >> 12)
		}
	case 3:
		for i := range x {
			x[i] *= 2
		}
	case 4:
		for i, v := range x {
			x[i] = int32((int64(v)*11586 + 2048) >> 12)
		}
	default:
		for i := range x {
			x[i] *= 4
		}
	}
}

// The kinds of 1D transform.
const (
	kindIdentity = iota
	kindDct
	kindAdst
	kindWht
)

// transform1d transforms the 1<<n numbers of t, with intermediate sums of
// at most bits bits.
func transform1d(t *[64]int32, kind, n, bits int) {
	hi := int64(1)<<uint(bits-1) - 1
	lo := -hi - 1
	switch kind {
	case kindDct:
		switch n {
		case 2:
			idct4(t, lo, hi)
		case 3:
			idct8(t, lo, hi)
		case 4:
			idct16(t, lo, hi)
		case 5:
			idct32(t, lo, hi)
		default:
			idct64(t, lo, hi)
		}
	case kindAdst:
		switch n {
		case 2:
			iadst4(t)
		case 3:
			iadst8(t, lo, hi)
		default:
			iadst16(t, lo, hi)
		}
	default:
		identity1d(t, n)
	}
}

// txKinds gives the row and column transforms of each transform type, and
// whether their output is reversed.
var txKinds = [16]struct {
	row, col       uint8
	flipLR, flipUD bool
}{
	dctDct:           {row: kindDct, col: kindDct},
	adstDct:          {row: kindDct, col: kindAdst},
	dctAdst:          {row: kindAdst, col: kindDct},
	adstAdst:         {row: kindAdst, col: kindAdst},
	flipadstDct:      {row: kindDct, col: kindAdst, flipUD: true},
	dctFlipadst:      {row: kindAdst, col: kindDct, flipLR: true},
	flipadstFlipadst: {row: kindAdst, col: kindAdst, flipLR: true, flipUD: true},
	adstFlipadst:     {row: kindAdst, col: kindAdst, flipLR: true},
	flipadstAdst:     {row: kindAdst, col: kindAdst, flipUD: true},
	idtx:             {},
	vDct:             {col: kindDct},
	hDct:             {row: kindDct},
	vAdst:            {col: kindAdst},
	hAdst:            {row: kindAdst},
	vFlipadst:        {col: kindAdst, flipUD: true},
	hFlipadst:        {row: kindAdst, flipLR: true},
}

func dcQ(bitDepth, b int) int { return int(dcQlookup[(bitDepth-8)>>1][clip3(0, 255, b)]) }
func acQ(bitDepth, b int) int { return int(acQlookup[(bitDepth-8)>>1][clip3(0, 255, b)]) }

// itxState holds the buffers of the inverse transform.
type itxState struct {
	coef  [32 * 32]int32 // zero between transforms
	res   [64 * 64]int32
	words codec.Residual
}

// wordTransforms are the inverse transforms by size and type, and how large
// the sum of the coefficients may be for the vector code.
var wordTransforms = func() (t [txSizesAll][16]struct {
	codec.Transform2D
	limit int
}) {
	if !codec.HaveTransforms {
		return
	}
	for txSz := range t {
		log2W, log2H := int(txWidthLog2[txSz]), int(txHeightLog2[txSz])
		pass := func(kind uint8, log2 int) (p codec.Pass, ok bool) {
			list := [...][]codec.Pass{kindIdentity: codec.AV1Identity, kindDct: codec.AV1DCT, kindAdst: codec.AV1ADST}[kind]
			if log2-2 >= len(list) {
				return p, false
			}
			return list[log2-2], true
		}
		for typ := range t[txSz] {
			k, kinds := &t[txSz][typ], &txKinds[typ]
			var ok, ok2 bool
			k.Row, ok = pass(kinds.row, log2W)
			k.Column, ok2 = pass(kinds.col, log2H)
			if !ok || !ok2 {
				continue // there is no such block
			}
			k.W, k.H = 1<<log2W, 1<<log2H
			k.Rect = abs(log2W-log2H) == 1
			k.RowShift, k.Shift = uint(transformRowShift[txSz]), 4
			k.FlipLR, k.FlipUD = kinds.flipLR, kinds.flipUD
			k.limit = k.Limit()
		}
	}
	return
}()

// reconstruct is the reconstruct process (7.12.3) after dequantization: it
// adds the inverse transform of the coefficients to the frame.
func (t *tileState) reconstruct(plane, x, y, txSz, typ int, coefs []uint32) {
	log2W := int(txWidthLog2[txSz])
	log2H := int(txHeightLog2[txSz])
	w, h := 1<<log2W, 1<<log2H
	bwl := min(log2W, 5)
	s := &t.itx
	pb := &t.frame.planes[plane]
	dst := pb.pix[y*pb.stride+x:]
	rows, cols, sum := 0, 0, 0
	for _, c := range coefs {
		pos, v := unpackCoef(c)
		rows = max(rows, pos>>bwl)
		cols = max(cols, pos&(1<<bwl-1))
		sum += int(max(v, -v))
	}
	rows++
	flat := rows == 1 && cols == 0 && typ == dctDct && !t.lossless // only the DC coefficient
	if k := &wordTransforms[txSz][typ]; sum <= k.limit && !flat && !t.lossless {
		for _, c := range coefs {
			pos, v := unpackCoef(c)
			s.words.Put(pos>>bwl, pos&(1<<bwl-1), int16(v))
		}
		s.words.Add(&k.Transform2D, rows, cols+1, dst, pb.stride, 1<<t.bitDepth-1)
		return
	}
	for _, c := range coefs {
		pos, v := unpackCoef(c)
		s.coef[pos] = v
	}
	mx := int32(1)<<t.bitDepth - 1
	k := &txKinds[typ]
	rowShift, colShift := uint(transformRowShift[txSz]), uint(4)
	rowClamp := t.bitDepth + 8
	colClamp := max(t.bitDepth+6, 16)
	rect := abs(log2W-log2H) == 1

	if flat { // every sample gets the same
		v := s.coef[0]
		s.coef[0] = 0
		if rect {
			v = int32((int64(v)*2896 + 2048) >> 12)
		}
		v = int32((int64(v)*2896 + 2048) >> 12)
		v = clamp32(v, rowClamp)
		v = clamp32((v+1<<rowShift>>1)>>rowShift, colClamp)
		v = int32((int64(v)*2896 + 2048) >> 12)
		v = clamp32(v, colClamp)
		codec.AddFlat(dst, pb.stride, w, h, int(v+8)>>4, int(mx))
		return
	}

	rowKind, colKind := int(k.row), int(k.col)
	if t.lossless {
		rowShift, colShift = 0, 0
		rowKind, colKind = kindWht, kindWht
	}
	lo, hi := int32(-1)<<uint(colClamp-1), int32(1)<<uint(colClamp-1)-1
	var v [64]int32
	stride := 1 << bwl
	for i := 0; i < rows; i++ {
		c := s.coef[i*stride:][:stride]
		if rect {
			for j, e := range c {
				v[j] = int32((int64(e)*2896 + 2048) >> 12)
			}
		} else {
			copy(v[:], c)
		}
		clear(c)
		clear(v[stride:w])
		if rowKind == kindWht {
			iwht4(&v, 2)
		} else {
			transform1d(&v, rowKind, log2W, rowClamp)
		}
		r := s.res[i*w:][:w]
		rnd := int32(1) << rowShift >> 1
		for j := range r {
			r[j] = max(lo, min(hi, (v[j]+rnd)>>rowShift))
		}
	}
	ds := pb.stride
	step := ds
	start := 0
	if k.flipUD && !t.lossless {
		start, step = (h-1)*ds, -ds
	}
	rnd := int32(1) << colShift >> 1
	for j := 0; j < w; j++ {
		for i := 0; i < rows; i++ {
			v[i] = s.res[i*w+j]
		}
		clear(v[rows:h])
		if colKind == kindWht {
			iwht4(&v, 0)
		} else {
			transform1d(&v, colKind, log2H, colClamp)
		}
		at := start + j
		if k.flipLR && !t.lossless {
			at = start + w - 1 - j
		}
		for i := 0; i < h; i++ {
			dst[at] = uint16(max(0, min(mx, int32(dst[at])+(v[i]+rnd)>>colShift)))
			at += step
		}
	}
}

func clamp32(v int32, bits int) int32 {
	hi := int32(1)<<uint(bits-1) - 1
	return max(-hi-1, min(hi, v))
}
