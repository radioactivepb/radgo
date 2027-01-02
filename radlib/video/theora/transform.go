package theora

import (
	"encoding/binary"

	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// The inverse transform (7.9.3). Each product fits into 32 bits, because one
// factor has 16 bits with its sign and the other is below 1<<16; where the
// specification cuts a number to 16 bits, so does this.
const (
	c1 = 64277
	c2 = 60547
	c3 = 54491
	c4 = 46341
	c5 = 36410
	c6 = 25080
	c7 = 12785
)

// idctRow transforms the 8 numbers of t that are step apart, for the rows of a
// block.
func idctRow(t []int32, step int) {
	_ = t[7*step]
	y0, y1, y2, y3 := t[0], t[step], t[2*step], t[3*step]
	y4, y5, y6, y7 := t[4*step], t[5*step], t[6*step], t[7*step]
	a0 := (c4 * ((y0 + y4) << 16 >> 16)) >> 16
	a1 := (c4 * ((y0 - y4) << 16 >> 16)) >> 16
	a2 := (c6*y2)>>16 - (c2*y6)>>16
	a3 := (c2*y2)>>16 + (c6*y6)>>16
	b4 := (c7*y1)>>16 - (c1*y7)>>16
	b5 := (c3*y5)>>16 - (c5*y3)>>16
	b6 := (c5*y5)>>16 + (c3*y3)>>16
	b7 := (c1*y1)>>16 + (c7*y7)>>16
	d4, d7 := b4+b5, b7+b6
	e5 := (c4 * ((b4 - b5) << 16 >> 16)) >> 16
	e6 := (c4 * ((b7 - b6) << 16 >> 16)) >> 16
	e0, e3 := a0+a3, a0-a3
	e1, e2 := a1+a2, a1-a2
	d6, d5 := e6+e5, e6-e5
	t[0], t[7*step] = (e0+d7)<<16>>16, (e0-d7)<<16>>16
	t[step], t[6*step] = (e1+d6)<<16>>16, (e1-d6)<<16>>16
	t[2*step], t[5*step] = (e2+d5)<<16>>16, (e2-d5)<<16>>16
	t[3*step], t[4*step] = (e3+d4)<<16>>16, (e3-d4)<<16>>16
}

// idctColumn is idctRow for the columns. It turns them over, because the
// specification counts rows from the bottom.
func idctColumn(t []int32, step int) {
	_ = t[7*step]
	y0, y1, y2, y3 := t[0], t[step], t[2*step], t[3*step]
	y4, y5, y6, y7 := t[4*step], t[5*step], t[6*step], t[7*step]
	a0 := (c4 * ((y0 + y4) << 16 >> 16)) >> 16
	a1 := (c4 * ((y0 - y4) << 16 >> 16)) >> 16
	a2 := (c6*y2)>>16 - (c2*y6)>>16
	a3 := (c2*y2)>>16 + (c6*y6)>>16
	b4 := (c7*y1)>>16 - (c1*y7)>>16
	b5 := (c3*y5)>>16 - (c5*y3)>>16
	b6 := (c5*y5)>>16 + (c3*y3)>>16
	b7 := (c1*y1)>>16 + (c7*y7)>>16
	d4, d7 := b4+b5, b7+b6
	e5 := (c4 * ((b4 - b5) << 16 >> 16)) >> 16
	e6 := (c4 * ((b7 - b6) << 16 >> 16)) >> 16
	e0, e3 := a0+a3, a0-a3
	e1, e2 := a1+a2, a1-a2
	d6, d5 := e6+e5, e6-e5
	t[7*step], t[0] = ((e0+d7)<<16>>16+8)>>4, ((e0-d7)<<16>>16+8)>>4
	t[6*step], t[step] = ((e1+d6)<<16>>16+8)>>4, ((e1-d6)<<16>>16+8)>>4
	t[5*step], t[2*step] = ((e2+d5)<<16>>16+8)>>4, ((e2-d5)<<16>>16+8)>>4
	t[4*step], t[3*step] = ((e3+d4)<<16>>16+8)>>4, ((e3-d4)<<16>>16+8)>>4
}

// addResidual adds the transform of the coefficients, which have rows and
// columns exchanged, to the samples of a block. used is the number of rows that
// aren't all zero, 4 or 8. The coefficients are zero afterwards.
func addResidual(dst []byte, stride int, coefs, samples *[64]int32, used int) {
	if codec.HaveTransforms {
		codec.Inverse(coefs[:], samples[:], 8, used, codec.TheoraRows, codec.TheoraColumns)
		codec.AddBytes(dst, stride, samples)
		return
	}
	addResidualGo(dst, stride, coefs, used)
}

func addResidualGo(dst []byte, stride int, coefs *[64]int32, used int) {
	for y := range used {
		idctRow(coefs[y:], 8)
	}
	for x := range 8 {
		idctColumn(coefs[8*x:], 1)
	}
	for y := range 8 {
		d := dst[y*stride:][:8]
		for x, v := range d {
			d[x] = uint8(max(0, min(255, int32(v)+coefs[8*x+y])))
		}
	}
	clear(coefs[:])
}

const (
	ones  = 0x0101_0101_0101_0101
	highs = 0x8080_8080_8080_8080
)

// addConstant adds v to all samples of a block.
func addConstant(dst []byte, stride int, v int) {
	if v == 0 {
		return
	}
	flip := uint64(0)
	if v < 0 {
		flip, v = ^flip, -v // 255 less the sample goes up
	}
	w := uint64(min(v, 255)) * ones
	for y := range 8 {
		d := dst[y*stride:][:8]
		s := binary.LittleEndian.Uint64(d) ^ flip
		// Eight sums without what each carries to the next, then 255 for
		// those that carry.
		sum := (s&^highs + w&^highs) ^ (s^w)&highs
		carry := (s&w | (s|w)&^sum) & highs >> 7
		binary.LittleEndian.PutUint64(d, (sum|carry*255)^flip)
	}
}
