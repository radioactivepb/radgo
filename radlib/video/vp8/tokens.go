package vp8

import (
	"git.radon.win/radon/radgo/radlib/internal/vp8data"
	"git.radon.win/radon/radgo/radlib/video/internal/codec"
)

// mbRow is what the first step of decoding passes to the second for a row of
// macroblocks.
type mbRow struct {
	row    int
	blocks []blockSet
	// The coefficients of those blocks that have some, one after the other:
	// all 16 of a block, or the first alone.
	coefs []int16
}

// blockSet says which blocks of a macroblock have coefficients, and which of
// them others than the first. The lowest bits are for the 16 blocks of Y;
// those of U and V follow.
type blockSet struct{ some, more uint32 }

// nonzero says which blocks above or to the left have coefficients: four of
// Y, two of U and of V, and the block of the first coefficients of Y.
type nonzero [9]uint8

// quantizers are the steps of the first coefficient and the others.
type quantizers struct{ y1, y2, uv [2]int32 }

// setQuantizers makes the table of steps by segment (section 14.1).
func (f *frame) setQuantizers() {
	h := &f.hdr
	clip := func(q int) int { return max(0, min(127, q)) }
	for i := range f.quantizers {
		q := h.quantizer
		if h.segments.enabled {
			q = h.segments.quantizer[i]
			if !h.segments.absolute {
				q += h.quantizer
			}
		}
		dc := func(delta int) int32 { return int32(vp8data.DC[clip(q+delta)]) }
		ac := func(delta int) int32 { return int32(vp8data.AC[clip(q+delta)]) }
		f.quantizers[i] = quantizers{
			y1: [2]int32{dc(h.y1DC), ac(0)},
			y2: [2]int32{2 * dc(h.y2DC), max(8, ac(h.y2AC)*155/100)},
			uv: [2]int32{min(132, dc(h.uvDC)), ac(h.uvAC)},
		}
	}
}

// readRow reads the coefficients of a row of macroblocks. b is at them in
// their partition.
func (f *frame) readRow(b *codec.BoolDecoder, row int, r *mbRow) {
	r.row = row
	r.blocks = sized(r.blocks, f.mbCols)
	r.coefs = r.coefs[:0]
	probs := &f.hdr.probs.coef
	mbs := f.mbs[f.mb(0, row):][:f.mbCols]
	var left nonzero
	for col := range mbs {
		m := &mbs[col]
		above := &f.above[col]
		whole := m.mode != bPred && m.mode != splitMV // it has a block of first coefficients
		if m.empty {
			y2, y2Left := above[8], left[8]
			*above, left = nonzero{}, nonzero{}
			if !whole {
				above[8], left[8] = y2, y2Left
			}
			continue
		}
		// Room for all of them, zero.
		n := len(r.coefs)
		if cap(r.coefs) < n+24*16 {
			r.coefs = append(make([]int16, 0, 2*n+16*24*16), r.coefs...)
		}
		coefs := r.coefs[n : n+24*16]
		n = 0
		q := &f.quantizers[m.segment&3]
		var set blockSet

		var firsts [16]int16
		first, table := 0, &probs[3]
		if whole {
			var y2 [16]int16
			end := readBlock(b, &probs[1], int(above[8]+left[8]), 0, &q.y2, &y2)
			v := uint8(0)
			if end > 0 {
				v = 1
				inverseWHT(&y2, &firsts)
			}
			above[8], left[8] = v, v
			first, table = 1, &probs[0]
		}
		for i := range 24 {
			var a, l *uint8
			steps := &q.y1
			if i < 16 {
				a, l = &above[i&3], &left[i>>2]
			} else {
				a, l = &above[4+(i-16)>>2*2+i&1], &left[4+(i-16)>>2*2+i>>1&1]
				first, table, steps = 0, &probs[2], &q.uv
			}
			c := (*[16]int16)(coefs[n:])
			*c = [16]int16{}
			end := readBlock(b, table, int(*a+*l), first, steps, c)
			v := uint8(0)
			if end > first {
				v = 1
			}
			*a, *l = v, v
			if first > 0 {
				c[0] = firsts[i]
			}
			switch {
			case end > 1:
				set.some |= 1 << i
				set.more |= 1 << i
				n += 16
			case c[0] != 0:
				set.some |= 1 << i
				n++
			}
		}
		r.blocks[col] = set
		r.coefs = r.coefs[:len(r.coefs)+n]
		m.empty = set.some == 0
	}
}

// readBlock reads the coefficients of a block from the one at first in the
// scan on, times their steps, and returns where they end (section 13).
func readBlock(d *codec.BoolDecoder, table *[8][3][11]uint8, ctx, first int, steps *[2]int32, out *[16]int16) int {
	n := first
	p := &table[bands[n]&7][ctx]
	if d.Read(p[0]) == 0 {
		return n
	}
	// The reads that all coefficients have are written out, on copies that
	// needn't be in memory: this loop is what high bit rates take most time
	// for.
	b := *d
	value, rng := b.Value, b.Range
	for {
		if b.Count < 4*7 {
			// Enough for the four reads of a coefficient without a large
			// token.
			b.Value = value
			b.Fill()
			value = b.Value
		}
		split := 1 + ((rng-1)*uint32(p[1]))>>8
		if big := uint64(split) << 56; value < big {
			s := codec.Norm[uint8(split)] & 7
			rng = split << s
			value <<= s
			b.Count -= int(s)
			if n++; n == 16 {
				break
			}
			p = &table[bands[n]&7][0]
			continue
		} else {
			rng -= split
			value -= big
		}
		s := codec.Norm[uint8(rng)] & 7
		rng <<= s
		value <<= s
		b.Count -= int(s)

		v := int32(1)
		ctx = 1
		split = 1 + ((rng-1)*uint32(p[2]))>>8
		if big := uint64(split) << 56; value < big {
			s := codec.Norm[uint8(split)] & 7
			rng = split << s
			value <<= s
			b.Count -= int(s)
		} else {
			rng -= split
			s := codec.Norm[uint8(rng)] & 7
			b.Range = rng << s
			b.Value = (value - big) << s
			b.Count -= int(s)
			v = int32(largeToken(&b, p))
			ctx = 2
			if b.Count < 2*7 {
				b.Fill()
			}
			value, rng = b.Value, b.Range
		}

		// The sign, with a probability of a half.
		split = (rng + 1) >> 1
		if big := uint64(split) << 56; value >= big {
			v = -v
			value -= big
			split = rng - split
		}
		s = codec.Norm[uint8(split)] & 7
		rng = split << s
		value <<= s
		b.Count -= int(s)

		step := steps[1]
		if n == 0 {
			step = steps[0]
		}
		out[zigzag[n]&15] = int16(v * step)
		if n++; n == 16 {
			break
		}
		p = &table[bands[n]&7][ctx]
		split = 1 + ((rng-1)*uint32(p[0]))>>8
		if big := uint64(split) << 56; value < big {
			s := codec.Norm[uint8(split)] & 7
			rng = split << s
			value <<= s
			b.Count -= int(s)
			break
		} else {
			rng -= split
			value -= big
		}
		s = codec.Norm[uint8(rng)] & 7
		rng <<= s
		value <<= s
		b.Count -= int(s)
	}
	b.Value, b.Range = value, rng
	if b.Count < 0 {
		b.Fill()
	}
	*d = b
	return n
}

// largeToken reads the rest of a token for 2 or more, and its extra bits.
func largeToken(b *codec.BoolDecoder, p *[11]uint8) int {
	if b.Read(p[3]) == 0 {
		if b.Read(p[4]) == 0 {
			return 2
		}
		return 3 + b.Read(p[5])
	}
	if b.Read(p[6]) == 0 {
		if b.Read(p[7]) == 0 {
			return 5 + b.Read(159)
		}
		v := 7 + 2*b.Read(165)
		return v + b.Read(145)
	}
	extra := func(from int, probs []uint8) int {
		v := 0
		for _, p := range probs {
			v = 2*v + b.Read(p)
		}
		return from + v
	}
	if b.Read(p[8]) == 0 {
		if b.Read(p[9]) == 0 {
			return extra(11, cat3[:])
		}
		return extra(19, cat4[:])
	}
	if b.Read(p[10]) == 0 {
		return extra(35, cat5[:])
	}
	return extra(67, cat6[:])
}

// inverseWHT is the inverse Walsh-Hadamard transform (section 14.3). It gives
// the first coefficient of each block of Y.
func inverseWHT(in, out *[16]int16) {
	var t [16]int32
	for i := range 4 {
		a, b := int32(in[i])+int32(in[12+i]), int32(in[4+i])+int32(in[8+i])
		c, d := int32(in[4+i])-int32(in[8+i]), int32(in[i])-int32(in[12+i])
		t[i], t[4+i], t[8+i], t[12+i] = a+b, c+d, a-b, d-c
	}
	for i := 0; i < 16; i += 4 {
		a, b := t[i]+t[i+3], t[i+1]+t[i+2]
		c, d := t[i+1]-t[i+2], t[i]-t[i+3]
		out[i] = int16((a + b + 3) >> 3)
		out[i+1] = int16((c + d + 3) >> 3)
		out[i+2] = int16((a - b + 3) >> 3)
		out[i+3] = int16((d - c + 3) >> 3)
	}
}
