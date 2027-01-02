// Package mpegdct is the inverse transform of the decoders of MPEG-1, MPEG-2 and
// MPEG-4 Part 2.
package mpegdct

import (
	"encoding/binary"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The inverse transform. The standard leaves its rounding open, within
// limits; this one rounds as FFmpeg's does by default, so that its frames are
// the same bit for bit.
//
// The factors are 2^14 * sqrt(2) * cos(i*pi/16).
const (
	w1 = 22725
	w2 = 21407
	w3 = 19266
	w4 = 16383
	w5 = 12873
	w6 = 8867
	w7 = 4520

	rowShift = 11
	colShift = 20
)

// idctRow transforms the 8 numbers of t that are step apart, for the rows of a
// block.
func idctRow(t []int32, step int) {
	_ = t[7*step]
	r0, r1, r2, r3 := t[0], t[step], t[2*step], t[3*step]
	r4, r5, r6, r7 := t[4*step], t[5*step], t[6*step], t[7*step]
	// w4 is one too small, but not for a row that has only its first number:
	// then nothing is lost to rounding.
	rest := r1 | r2 | r3 | r4 | r5 | r6 | r7
	p := w4*r0 + 1<<(rowShift-1) + r0&^((rest|-rest)>>31)
	q := w4 * r4
	e0, e1 := p+q, p-q
	f0, f1 := w2*r2+w6*r6, w6*r2-w2*r6
	a0, a3 := e0+f0, e0-f0
	a1, a2 := e1+f1, e1-f1
	b0 := w1*r1 + w3*r3 + w5*r5 + w7*r7
	b1 := w3*r1 - w7*r3 - w1*r5 - w5*r7
	b2 := w5*r1 - w1*r3 + w7*r5 + w3*r7
	b3 := w7*r1 - w5*r3 + w3*r5 - w1*r7
	t[0], t[7*step] = (a0+b0)>>rowShift, (a0-b0)>>rowShift
	t[step], t[6*step] = (a1+b1)>>rowShift, (a1-b1)>>rowShift
	t[2*step], t[5*step] = (a2+b2)>>rowShift, (a2-b2)>>rowShift
	t[3*step], t[4*step] = (a3+b3)>>rowShift, (a3-b3)>>rowShift
}

// idctColumn is idctRow for the columns.
func idctColumn(t []int32, step int) {
	_ = t[7*step]
	r0, r1, r2, r3 := t[0], t[step], t[2*step], t[3*step]
	r4, r5, r6, r7 := t[4*step], t[5*step], t[6*step], t[7*step]
	p := w4 * (r0 + 1<<(colShift-1)/w4)
	q := w4 * r4
	e0, e1 := p+q, p-q
	f0, f1 := w2*r2+w6*r6, w6*r2-w2*r6
	a0, a3 := e0+f0, e0-f0
	a1, a2 := e1+f1, e1-f1
	b0 := w1*r1 + w3*r3 + w5*r5 + w7*r7
	b1 := w3*r1 - w7*r3 - w1*r5 - w5*r7
	b2 := w5*r1 - w1*r3 + w7*r5 + w3*r7
	b3 := w7*r1 - w5*r3 + w3*r5 - w1*r7
	t[0], t[7*step] = (a0+b0)>>colShift, (a0-b0)>>colShift
	t[step], t[6*step] = (a1+b1)>>colShift, (a1-b1)>>colShift
	t[2*step], t[5*step] = (a2+b2)>>colShift, (a2-b2)>>colShift
	t[3*step], t[4*step] = (a3+b3)>>colShift, (a3-b3)>>colShift
}

// Block is a block of 8 x 8 coefficients, with rows and columns exchanged, and
// room for its transform.
type Block struct {
	Coefs   [64]int32
	samples [64]int32
}

// Residual transforms b.Coefs, which it clears, and puts
// the result in place of the samples of a block, or adds it to them. rows has
// a bit for each row that isn't zero; the first always counts.
func (b *Block) Residual(dst []byte, stride int, rows uint8, add bool) {
	t := &b.Coefs
	if rows == 1 && t[8]|t[16]|t[24]|t[32]|t[40]|t[48]|t[56] == 0 {
		v := w4 * (t[0]<<3 + 1<<(colShift-1)/w4) >> colShift
		t[0] = 0
		if !add {
			all := uint64(max(0, min(255, v))) * 0x0101010101010101
			for y := range 8 {
				binary.LittleEndian.PutUint64(dst[y*stride:], all)
			}
			return
		}
		for y := range 8 {
			d := dst[y*stride:][:8]
			for x, p := range d {
				d[x] = uint8(max(0, min(255, int32(p)+v)))
			}
		}
		return
	}
	if codec.HaveTransforms {
		b.vectorTransform(dst, stride, rows, add)
	} else {
		b.transform(dst, stride, rows, add)
	}
}

func (b *Block) vectorTransform(dst []byte, stride int, rows uint8, add bool) {
	used := 8
	if rows < 1<<4 {
		used = 4
	}
	codec.Inverse(b.Coefs[:], b.samples[:], 8, used, codec.MPEG2Rows, codec.MPEG2Columns)
	if add {
		codec.AddBytes(dst, stride, &b.samples)
	} else {
		codec.PutBytes(dst, stride, &b.samples)
	}
}

func (b *Block) transform(dst []byte, stride int, rows uint8, add bool) {
	t := &b.Coefs
	for y := range 8 {
		if rows>>y&1 != 0 {
			idctRow(t[y:], 8)
		}
	}
	for x := range 8 {
		idctColumn(t[8*x:], 1)
	}
	for y := range 8 {
		d := dst[y*stride:][:8]
		for x, p := range d {
			if !add {
				p = 0
			}
			d[x] = uint8(max(0, min(255, int32(p)+t[8*x+y])))
		}
	}
	*t = [64]int32{}
}
