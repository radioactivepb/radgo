package vp9

import "git.radon.win/radon/radgo/radlib/video/internal/codec"

// The inverse transforms (8.7) and the reconstruct process (8.6.2).

//go:generate go run gen_itx.go

func iadst4[T int32 | int64](t []T, step int) {
	const sinpi1, sinpi2, sinpi3, sinpi4 = 5283, 9929, 13377, 15212
	t0, t1, t2, t3 := t[0], t[step], t[2*step], t[3*step]
	s0 := sinpi1*t0 + sinpi4*t2 + sinpi2*t3
	s1 := sinpi2*t0 - sinpi1*t2 - sinpi4*t3
	s2 := sinpi3 * (t0 - t2 + t3)
	s3 := sinpi3 * t1
	t[0] = (s0 + s3 + 8192) >> 14
	t[step] = (s1 + s3 + 8192) >> 14
	t[2*step] = (s2 + 8192) >> 14
	t[3*step] = (s0 + s1 - s3 + 8192) >> 14
}

func iwht4[T int32 | int64](t []T, step int, shift uint) {
	a, c, d, b := t[0]>>shift, t[step]>>shift, t[2*step]>>shift, t[3*step]>>shift
	a += c
	d -= b
	e := (a - d) >> 1
	b = e - b
	c = e - c
	t[0], t[step], t[2*step], t[3*step] = a-b, b, c, d+c
}

// transform1d is an inverse DCT or ADST of 4<<tx numbers.
func transform1d[T int32 | int64](t []T, step, tx int, adst bool) {
	switch {
	case tx == tx4x4 && adst:
		iadst4(t, step)
	case tx == tx4x4:
		idct4(t, step)
	case tx == tx8x8 && adst:
		iadst8(t, step)
	case tx == tx8x8:
		idct8(t, step)
	case tx == tx16x16 && adst:
		iadst16(t, step)
	case tx == tx16x16:
		idct16(t, step)
	default:
		idct32(t, step)
	}
}

// itxState holds the numbers of a transform, zero between transforms. Those
// of samples with more than 8 bits need 64.
type itxState struct {
	narrow [32 * 32]int32
	wide   [32 * 32]int64
	words  codec.Residual
}

// transforms are the inverse transforms by size and type, and how large the
// sum of the coefficients may be for the vector code.
var transforms = func() (t [4][4]struct {
	codec.Transform2D
	limit int
}) {
	for tx := range t {
		for typ := range t[tx] {
			k := &t[tx][typ]
			k.W, k.H, k.Shift = 4<<tx, 4<<tx, uint(min(6, 4+tx))
			k.Row, k.Column = codec.VP9DCT[tx], codec.VP9DCT[tx]
			if typ&dctAdst != 0 && tx < tx32x32 {
				k.Row = codec.VP9ADST[tx]
			}
			if typ&adstDct != 0 && tx < tx32x32 {
				k.Column = codec.VP9ADST[tx]
			}
			k.limit = k.Limit()
		}
	}
	return
}()

// reconstruct adds the inverse transform of coefs to the samples of dst.
func (b *builder) reconstruct(dst []uint16, stride, tx, typ int, coefs []uint32) {
	lossless := b.hdr.Lossless
	if codec.HaveTransforms && !lossless && (len(coefs) > 1 || coefs[0]>>20 != 0 || typ != dctDct) &&
		b.transform(dst, stride, tx, typ, coefs) {
		return
	}
	if b.bitDepth == 8 {
		reconstruct(b.itx.narrow[:], dst, stride, tx, typ, coefs, lossless, 255)
	} else {
		reconstruct(b.itx.wide[:], dst, stride, tx, typ, coefs, lossless, 1<<b.bitDepth-1)
	}
}

// transform is reconstruct in vector code. It reports false if the
// coefficients are too large for that.
func (b *builder) transform(dst []uint16, stride, tx, typ int, coefs []uint32) bool {
	t := &transforms[tx][typ]
	sum := 0
	for _, c := range coefs {
		_, v := unpackCoef(c)
		sum += int(max(v, -v))
	}
	if sum > t.limit {
		return false
	}
	rows, columns := 0, 0
	for _, c := range coefs {
		pos, v := unpackCoef(c)
		row, column := pos>>(2+tx), pos&(t.W-1)
		b.itx.words.Put(row, column, int16(v))
		rows, columns = max(rows, row), max(columns, column)
	}
	b.itx.words.Add(&t.Transform2D, rows+1, columns+1, dst, stride, 1<<b.bitDepth-1)
	return true
}

// reconstruct does so in Go, with t for the coefficients, which is zero before
// and after.
func reconstruct[T int32 | int64](t []T, dst []uint16, stride, tx, typ int, coefs []uint32, lossless bool, hi T) {
	n := 4 << tx
	shift := uint(min(6, 4+tx))
	rnd := T(1) << shift >> 1
	t = t[:n*n]
	if len(coefs) == 1 && coefs[0]>>20 == 0 && typ == dctDct && !lossless {
		// Only the DC coefficient: every sample gets the same.
		_, c := unpackCoef(coefs[0])
		v := (T(c)*11585 + 8192) >> 14
		v = ((v*11585+8192)>>14 + rnd) >> shift
		codec.AddFlat(dst, stride, n, n, int(v), int(hi))
		return
	}
	rows := 0
	for _, c := range coefs {
		pos, v := unpackCoef(c)
		t[pos] = T(v)
		rows = max(rows, pos)
	}
	rows = rows>>(2+tx) + 1
	if lossless {
		for i := range rows {
			iwht4(t[4*i:], 1, 2)
		}
		for i := range n {
			iwht4(t[i:], 4, 0)
		}
		shift, rnd = 0, 0
	} else {
		for i := range rows {
			transform1d(t[n*i:], 1, tx, typ&dctAdst != 0)
		}
		for i := range n {
			transform1d(t[i:], n, tx, typ&adstDct != 0)
		}
	}
	for y := range n {
		d, r := dst[y*stride:][:n], t[y*n:][:n]
		for x, v := range r {
			d[x] = uint16(max(0, min(hi, T(d[x])+(v+rnd)>>shift)))
		}
		clear(r)
	}
}
