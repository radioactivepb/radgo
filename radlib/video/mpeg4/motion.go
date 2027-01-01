package mpeg4

import "encoding/binary"

// motion reads a part of a vector, as a difference to its prediction.
func (s *state) motion(predicted int32, fcode int) (int32, bool) {
	b := &s.bits
	v, ok := b.next(s.tables.motion[:], motionBits)
	if !ok {
		return 0, false
	}
	d := int32(v)
	if d != 0 {
		negative := b.flag()
		if fcode > 1 {
			d = (d-1)<<(fcode-1) + int32(b.get(fcode-1)) + 1
		}
		if negative {
			d = -d
		}
	}
	// The sum wraps around at 32 << (fcode-1).
	shift := 32 - 5 - fcode
	return (predicted + d) << shift >> shift, true
}

// readVectors reads the vectors of a macroblock of a P picture.
func (s *state) readVectors(m *macroblock) bool {
	if m.global {
		return true
	}
	n := 1
	switch {
	case m.four:
		n = 4
	case m.fields:
		n = 2
	}
	info := &s.pic.blocks[s.at]
	if m.four {
		*info = blockInfo{flags: infoFour}
	}
	var p [2]int32
	for i := range n {
		if i == 0 || m.four {
			p = s.predictVector(i)
			if m.fields {
				p[1] /= 2
			}
		}
		x, ok := s.motion(p[0], s.fcode[0])
		if !ok {
			return false
		}
		y, ok := s.motion(p[1], s.fcode[0])
		if !ok {
			return false
		}
		m.vectors[0][i] = [2]int16{int16(x), int16(y)}
		info.vectors[i] = m.vectors[0][i] // for the next ones
	}
	s.keepVectors(m)
	return true
}

// predictVector returns the median of the vectors of three blocks around a
// block: to the left, above, and above to the right (7.6.5).
func (s *state) predictVector(block int) [2]int32 {
	blocks := s.pic.blocks
	at := s.at
	var v [3][2]int16
	known, last := 0, 0
	take := func(i int, from *[2]int16) {
		v[i] = *from
		known, last = known+1, i
	}
	if block&1 != 0 {
		take(0, &blocks[at].vectors[block-1])
	} else if s.mbX > 0 && at > s.first {
		take(0, &blocks[at-1].vectors[block+1])
	}
	if block >= 2 {
		take(1, &blocks[at].vectors[0])
		take(2, &blocks[at].vectors[1])
	} else {
		if up := at - s.mbW; up >= s.first {
			take(1, &blocks[up].vectors[block+2])
		}
		if right := at - s.mbW + 1; right >= s.first && s.mbX+1 < s.mbW {
			take(2, &blocks[right].vectors[2])
		}
	}
	// One that is missing counts as zero, but not if there is only one.
	if known == 1 {
		return [2]int32{int32(v[last][0]), int32(v[last][1])}
	}
	median := func(a, b, c int16) int32 { return int32(max(min(a, b), min(max(a, b), c))) }
	return [2]int32{median(v[0][0], v[1][0], v[2][0]), median(v[0][1], v[1][1], v[2][1])}
}

// halfOf returns half a vector for the chroma samples, which are half as many:
// what lies between two halves goes to the one in the middle of samples.
func halfOf(v int) int { return v>>1 | v&1 }

// predictWhole predicts the macroblock with one vector.
func (s *state) predictWhole(dir int, v [2]int16, second bool) {
	ref := s.refs[dir]
	x, y := int(v[0]), int(v[1])
	s.luma(ref, 0, 0, 16, 16, x, y, second)
	if s.quarter {
		x, y = s.encoder.chroma(x), s.encoder.chroma(y)
	}
	s.chroma(ref, halfOf(x), halfOf(y), second)
}

// predictFour predicts it with a vector for each quarter.
func (s *state) predictFour(dir int, v *[4][2]int16, second bool) {
	ref := s.refs[dir]
	sumX, sumY := 0, 0
	for i, v := range v {
		x, y := int(v[0]), int(v[1])
		s.luma(ref, i&1*8, i>>1*8, 8, 8, x, y, second)
		if s.quarter {
			x, y = x/2, y/2
		}
		sumX += x
		sumY += y
	}
	s.chroma(ref, averageOf(sumX), averageOf(sumY), second)
}

// averageOf returns the vector for chroma from the sum of four (table 7-9).
func averageOf(sum int) int {
	whole, rest := sum>>4*2, sum&15
	switch {
	case rest >= 14:
		return whole + 2
	case rest >= 3:
		return whole + 1
	}
	return whole
}

// rows are those of a plane that samples are taken from or go to: all of them,
// or every second one, for a field.
type rows struct {
	samples []byte
	stride  int
	width   int
	height  int // of the whole plane
	from    int // the first row
	step    int // from one to the next
	lumas   int // that stand for a row of the plane
}

// plane returns a plane of a picture as far as it is known to encoders.
func (s *state) plane(p *picture, i int) rows {
	r := rows{samples: p.planes[i], stride: p.strides[i], width: p.width, height: p.height, step: 1, lumas: 1}
	if s.trueEdges {
		r.width, r.height = s.width, s.height
	}
	if i > 0 {
		r.width, r.height, r.lumas = max(1, r.width/2), max(1, r.height/2), 2
	}
	return r
}

// field returns the rows of one field.
func (r rows) field(parity int) rows {
	r.from, r.step = parity, 2
	return r
}

// at returns the samples from a place on, and how far it is to the next row.
func (r *rows) at(x, y int) ([]byte, int) {
	return r.samples[(y*r.step+r.from)*r.stride+x:], r.step * r.stride
}

// predictFields predicts each of its fields with a vector from one of the
// fields of the reference picture.
func (s *state) predictFields(dir int, v *[4][2]int16, refs [2]uint8, second bool) {
	ref := s.refs[dir]
	for to := range 2 {
		from := int(refs[to])
		x, y := int(v[to][0]), int(v[to][1])
		w := 16
		if s.quarter && s.encoder.halves() {
			w = 8
		}
		for at := 0; at < 16; at += w {
			s.predictLuma(ref, s.plane(ref.pic, 0).field(from), s.plane(s.pic, 0).field(to), 16*s.mbX+at, 8*s.mbY, w, 8, x, y, second)
		}
		if s.quarter {
			x, y = x/2, y>>1
		}
		x = halfOf(x)
		if s.encoder.fieldChroma() {
			y >>= 1
		} else {
			y = halfOf(y)
		}
		for i := 1; i < 3; i++ {
			s.predictHalf(ref, s.plane(ref.pic, i).field(from), s.plane(s.pic, i).field(to), 8*s.mbX, 4*s.mbY, 8, 4, x, y, second)
		}
	}
}

// luma predicts w x h samples of luma at a place in the macroblock.
func (s *state) luma(ref *decoded, dx, dy, w, h, vx, vy int, second bool) {
	s.predictLuma(ref, s.plane(ref.pic, 0), s.plane(s.pic, 0), 16*s.mbX+dx, 16*s.mbY+dy, w, h, vx, vy, second)
}

func (s *state) predictLuma(ref *decoded, from, to rows, x, y, w, h, vx, vy int, second bool) {
	if !s.quarter {
		s.predictHalf(ref, from, to, x, y, w, h, vx, vy, second)
		return
	}
	qx, qy := vx&3, vy&3
	src, ss := s.fetch(ref, &from, x+vx>>2, y+vy>>2, w+min(qx, 1), h+min(qy, 1))
	dst, ds := to.at(x, y)
	s.quarterSamples(dst, ds, src, ss, w, h, qx, qy, second)
}

// chroma predicts both blocks of chroma with a vector in halves of a sample.
func (s *state) chroma(ref *decoded, vx, vy int, second bool) {
	for i := 1; i < 3; i++ {
		s.predictHalf(ref, s.plane(ref.pic, i), s.plane(s.pic, i), 8*s.mbX, 8*s.mbY, 8, 8, vx, vy, second)
	}
}

func (s *state) predictHalf(ref *decoded, from, to rows, x, y, w, h, vx, vy int, second bool) {
	hx, hy := vx&1, vy&1
	src, ss := s.fetch(ref, &from, x+vx>>1, y+vy>>1, w+hx, h+hy)
	dst, ds := to.at(x, y)
	average(dst, ds, src, ss, w, h, hx != 0, hy != 0, s.down, second)
}

// fetch returns w x h samples of a plane from x, y on, once they are ready.
// Outside the plane there are those at its edges. For a field these are the
// edges of the whole picture, as in other decoders.
func (s *state) fetch(ref *decoded, p *rows, x, y, w, h int) ([]byte, int) {
	first := y*p.step + p.from
	last := first + (h-1)*p.step
	ref.job.Wait(&ref.rows, max(0, min(last, p.height-1))*p.lumas>>4+1)
	if x >= 0 && first >= 0 && x+w <= p.width && last < p.height {
		return p.samples[first*p.stride+x:], p.step * p.stride
	}
	const to = 24
	for r := range h {
		row := p.samples[max(0, min(p.height-1, first+r*p.step))*p.stride:][:p.width]
		dst := s.outside[r*to:][:w]
		if x >= 0 && x+w <= p.width {
			copy(dst, row[x:])
			continue
		}
		for i := range dst {
			dst[i] = row[max(0, min(p.width-1, x+i))]
		}
	}
	return s.outside[:], to
}

const (
	low1  = 0x0101010101010101
	low2  = 0x0303030303030303
	high6 = 0x3f3f3f3f3f3f3f3f
	low4  = 0x0f0f0f0f0f0f0f0f
	low7  = 0x7f7f7f7f7f7f7f7f
)

// average2 averages eight samples of a and b, rounding up, or down if down is
// all ones and not zero.
func average2(a, b, down uint64) uint64 {
	half := (a ^ b) >> 1 & low7
	return (a|b)&^down - half&^down + (a&b+half)&down
}

func load(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

// average predicts w x h samples, where w is 8 or 16: the average of samples
// next to each other if the vector ends halfway between them, and if it is
// the second prediction also that with dst.
func average(dst []byte, ds int, src []byte, ss, w, h int, halfX, halfY, down, second bool) {
	round, mask := uint64(2*low1), uint64(0)
	if down {
		round, mask = low1, ^mask
	}
	for ; w > 0; w -= 8 {
		d, s := dst, src
		var a, l0, h0 uint64
		if halfY {
			a = load(s)
			if halfX {
				b := load(s[1:])
				l0 = a&low2 + b&low2 + round
				h0 = a>>2&high6 + b>>2&high6
			}
			s = s[ss:]
		}
		for y := 0; ; y++ {
			v := load(s)
			switch {
			case halfX && halfY:
				b := load(s[1:])
				l1 := v&low2 + b&low2
				h1 := v>>2&high6 + b>>2&high6
				v = h0 + h1 + (l0+l1)>>2&low4
				l0, h0 = l1+round, h1
			case halfY:
				v, a = average2(a, v, mask), v
			case halfX:
				v = average2(v, load(s[1:]), mask)
			}
			if second {
				v = average2(v, load(d), 0)
			}
			binary.LittleEndian.PutUint64(d, v)
			if y == h-1 {
				break
			}
			d, s = d[ds:], s[ss:]
		}
		if w > 8 {
			dst, src = dst[8:], src[8:]
		}
	}
}
