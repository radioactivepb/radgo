package mpeg2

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

// idct transforms a block. rows has a bit for each row that isn't zero; the
// first always counts.
func idct(b *[64]int16, rows uint8) {
	if rows == 1 && b[1]|b[2]|b[3]|b[4]|b[5]|b[6]|b[7] == 0 {
		v := int16(w4 * (int32(b[0])<<3 + 1<<(colShift-1)/w4) >> colShift)
		for i := range b {
			b[i] = v
		}
		return
	}
	for y := range 8 {
		if rows>>y&1 == 0 {
			continue
		}
		r := (*[8]int16)(b[8*y:])
		if r[1]|r[2]|r[3]|r[4]|r[5]|r[6]|r[7] == 0 {
			v := r[0] << 3
			*r = [8]int16{v, v, v, v, v, v, v, v}
			continue
		}
		r0, r1, r2, r3 := int32(r[0]), int32(r[1]), int32(r[2]), int32(r[3])
		r4, r5, r6, r7 := int32(r[4]), int32(r[5]), int32(r[6]), int32(r[7])
		p := w4*r0 + 1<<(rowShift-1)
		a0 := p + w2*r2 + w4*r4 + w6*r6
		a1 := p + w6*r2 - w4*r4 - w2*r6
		a2 := p - w6*r2 - w4*r4 + w2*r6
		a3 := p - w2*r2 + w4*r4 - w6*r6
		b0 := w1*r1 + w3*r3 + w5*r5 + w7*r7
		b1 := w3*r1 - w7*r3 - w1*r5 - w5*r7
		b2 := w5*r1 - w1*r3 + w7*r5 + w3*r7
		b3 := w7*r1 - w5*r3 + w3*r5 - w1*r7
		r[0], r[7] = int16((a0+b0)>>rowShift), int16((a0-b0)>>rowShift)
		r[1], r[6] = int16((a1+b1)>>rowShift), int16((a1-b1)>>rowShift)
		r[2], r[5] = int16((a2+b2)>>rowShift), int16((a2-b2)>>rowShift)
		r[3], r[4] = int16((a3+b3)>>rowShift), int16((a3-b3)>>rowShift)
	}
	for x := range 8 {
		r0, r1, r2, r3 := int32(b[x]), int32(b[8+x]), int32(b[16+x]), int32(b[24+x])
		p := w4 * (r0 + 1<<(colShift-1)/w4)
		a0, a1, a2, a3 := p+w2*r2, p+w6*r2, p-w6*r2, p-w2*r2
		b0, b1, b2, b3 := w1*r1+w3*r3, w3*r1-w7*r3, w5*r1-w1*r3, w7*r1-w5*r3
		if rows>>4 != 0 {
			r4, r5, r6, r7 := int32(b[32+x]), int32(b[40+x]), int32(b[48+x]), int32(b[56+x])
			a0 += w4*r4 + w6*r6
			a1 -= w4*r4 + w2*r6
			a2 -= w4*r4 - w2*r6
			a3 += w4*r4 - w6*r6
			b0 += w5*r5 + w7*r7
			b1 -= w1*r5 + w5*r7
			b2 += w7*r5 + w3*r7
			b3 += w3*r5 - w1*r7
		}
		b[x], b[56+x] = int16((a0+b0)>>colShift), int16((a0-b0)>>colShift)
		b[8+x], b[48+x] = int16((a1+b1)>>colShift), int16((a1-b1)>>colShift)
		b[16+x], b[40+x] = int16((a2+b2)>>colShift), int16((a2-b2)>>colShift)
		b[24+x], b[32+x] = int16((a3+b3)>>colShift), int16((a3-b3)>>colShift)
	}
}

// putBlock sets samples to those of a block, which it clears.
func putBlock(dst []byte, stride int, b *[64]int16) {
	for y := range 8 {
		d := dst[y*stride:][:8]
		r := b[8*y:][:8]
		for x, v := range r {
			d[x] = uint8(max(0, min(255, v)))
		}
	}
	*b = [64]int16{}
}

// addBlock adds a block to samples and clears it.
func addBlock(dst []byte, stride int, b *[64]int16) {
	for y := range 8 {
		d := dst[y*stride:][:8]
		r := b[8*y:][:8]
		for x, v := range r {
			d[x] = uint8(max(0, min(255, int32(d[x])+int32(v))))
		}
	}
	*b = [64]int16{}
}
