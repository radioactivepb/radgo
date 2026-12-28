package mpeg2

import "encoding/binary"

// vector reads vector n of a direction, which also becomes the one that the
// next is predicted from. fields says that its rows are those of a field
// while the predictions are those of a frame. The differences for dual prime
// go to dual, if there is one.
func (s *slice) vector(n, dir int, fields bool, dual *[2]int32) bool {
	b := &s.bits
	for i := range 2 {
		b.fill()
		c := s.tables.motion[b.cache>>(64-motionBits)]
		f := s.fcode[dir][i]
		if c.size == 0 || f == 0 || f > 9 {
			return false
		}
		b.skip(int(c.size))
		d := int32(c.value)
		if d != 0 {
			negative := b.flag()
			if f > 1 {
				d = (d-1)<<(f-1) + int32(b.get(f-1)) + 1
			}
			if negative {
				d = -d
			}
		}
		if dual != nil {
			if dual[i] = 0; b.flag() {
				dual[i] = 1
				if b.flag() {
					dual[i] = -1
				}
			}
		}
		v := &s.vectors[n][dir][i]
		half := fields && i == 1
		p := *v
		if half {
			p >>= 1
		}
		// The sum wraps around at 16 << (f-1).
		shift := 32 - 4 - f
		p = (p + d) << shift >> shift
		if half {
			p <<= 1
		}
		*v = p
	}
	return true
}

// inter reads the vectors of a macroblock and predicts it.
func (s *slice) inter(typ uint8, motion int) bool {
	frame := s.structure == wholeFrame
	if motion == 0 {
		return false
	}
	// All vectors are read before the first prediction, as the standard has
	// them in that order.
	var vectors [2][2][2]int32
	var from [2][2]int // the fields they refer to
	var dual [2]int32
	for dir, has := range [2]uint8{mbForward, mbBackward} {
		if typ&has == 0 {
			continue
		}
		two := motion == motionFields && frame || motion == motionFrame && !frame
		switch {
		case two:
			for i := range 2 {
				from[i][dir] = int(s.bits.get(1))
				if !s.vector(i, dir, frame, nil) {
					return false
				}
				vectors[i][dir] = s.vectors[i][dir]
			}
		case motion == motionDual:
			if s.typ != pictureP || !s.vector(0, dir, frame, &dual) {
				return false
			}
			s.vectors[1][dir] = s.vectors[0][dir]
			vectors[0][dir] = s.vectors[0][dir]
		default:
			if !frame {
				from[0][dir] = int(s.bits.get(1))
			}
			if !s.vector(0, dir, false, nil) {
				return false
			}
			s.vectors[1][dir] = s.vectors[0][dir]
			vectors[0][dir] = s.vectors[0][dir]
		}
	}
	if motion == motionDual {
		s.dual(vectors[0][0], dual)
		return true
	}
	second := false
	for dir, has := range [2]uint8{mbForward, mbBackward} {
		if typ&has == 0 {
			continue
		}
		v0, v1 := vectors[0][dir], vectors[1][dir]
		switch {
		case frame && motion == motionFrame:
			s.predictFrame(dir, v0, second)
		case frame:
			// Rows of a field in a frame: the predictions are kept doubled.
			for i, v := range [2][2]int32{v0, v1} {
				v[1] >>= 1
				s.predict(s.refs[dir], from[i][dir], i, 8*s.mbY, 8, v, second)
			}
		case motion == motionFields:
			s.predict(s.field(dir, from[0][dir]), from[0][dir], s.structure-1, 16*s.mbY, 16, v0, second)
		default:
			for i, v := range [2][2]int32{v0, v1} {
				s.predict(s.field(dir, from[i][dir]), from[i][dir], s.structure-1, 16*s.mbY+8*i, 8, v, second)
			}
		}
		second = true
	}
	return true
}

// field returns the frame that a field picture refers to for a field: the
// second field of a frame may refer to the first.
func (s *slice) field(dir, parity int) *picture {
	if s.second && s.typ != pictureB && parity != s.structure-1 {
		return s.pic
	}
	return s.refs[dir]
}

// dual predicts from both fields with one vector and its small correction
// (7.6.3.6).
func (s *slice) dual(v, correction [2]int32) {
	scaled := func(m int32, to int) [2]int32 {
		var r [2]int32
		for i := range r {
			p := v[i] * m
			if p > 0 {
				p++
			}
			r[i] = p>>1 + correction[i]
		}
		r[1] += int32(2*to - 1) // the rows of the fields lie between each other
		return r
	}
	if s.structure != wholeFrame {
		own := s.structure - 1
		s.predict(s.field(0, own), own, own, 16*s.mbY, 16, v, false)
		s.predict(s.field(0, own^1), own^1, own, 16*s.mbY, 16, scaled(1, own), true)
		return
	}
	v[1] >>= 1
	for to := range 2 {
		s.predict(s.refs[0], to, to, 8*s.mbY, 8, v, false)
		// The time between the fields: one from the second to the first of
		// the next frame, three from the first to its second.
		m := int32(1)
		if (to == 0) != s.topFirst {
			m = 3
		}
		s.predict(s.refs[0], to^1, to, 8*s.mbY, 8, scaled(m, to), true)
	}
}

// predictFrame predicts the macroblock with one vector: from the frame, or in
// a field from the field of the same parity.
func (s *slice) predictFrame(dir int, v [2]int32, second bool) {
	if s.fullPel[dir] {
		v[0], v[1] = 2*v[0], 2*v[1]
	}
	if s.structure == wholeFrame {
		s.predict(s.refs[dir], -1, -1, 16*s.mbY, 16, v, second)
	} else {
		s.predict(s.refs[dir], s.structure-1, s.structure-1, 16*s.mbY, 16, v, second)
	}
}

// predict predicts h rows of the macroblock from row y on. from and to are
// the fields that rows are counted in, -1 for those of the frame. The
// prediction is averaged with the one before if it is the second.
func (s *slice) predict(ref *picture, from, to, y, h int, v [2]int32, second bool) {
	x := 16 * s.mbX
	w, width, height := 16, s.pic.width, s.pic.height
	for i := range s.pic.planes {
		if i == 1 {
			if s.chroma < 3 {
				w, x, width, v[0] = w/2, x/2, width/2, v[0]/2
			}
			if s.chroma < 2 {
				h, y, height, v[1] = h/2, y/2, height/2, v[1]/2
			}
		}
		stride := s.pic.strides[i]
		dst, ds := s.pic.planes[i], stride
		if to >= 0 {
			dst, ds = dst[to*stride:], 2*stride
		}
		dst = dst[y*ds+x:]
		if ref == nil {
			for r := range h {
				d := dst[r*ds:][:w]
				for i := range d {
					d[i] = 128
				}
			}
			continue
		}
		src, ss, rows := ref.planes[i], stride, height
		if from >= 0 {
			src, ss, rows = src[from*stride:], 2*stride, height/2
		}
		// Vectors out of the frame are not allowed: stay inside.
		sx, hx := inside(x, int(v[0]), width-w)
		sy, hy := inside(y, int(v[1]), rows-h)
		average(dst, ds, src[sy*ss+sx:], ss, w, h, hx, hy, second)
	}
}

// inside returns where a prediction starts, and if it is halfway to the next
// sample.
func inside(at, half2, last int) (int, bool) {
	at, half := at+half2>>1, half2&1 != 0
	switch {
	case at < 0:
		return 0, false
	case at >= last:
		return last, false
	}
	return at, half
}

const (
	low2  = 0x0303030303030303
	high6 = 0x3f3f3f3f3f3f3f3f
	low4  = 0x0f0f0f0f0f0f0f0f
	low7  = 0x7f7f7f7f7f7f7f7f
	twos  = 0x0202020202020202
)

// average2 averages eight samples of a and b, rounding up.
func average2(a, b uint64) uint64 { return a | b - (a^b)>>1&low7 }

func load(b []byte) uint64 { return binary.LittleEndian.Uint64(b) }

// average predicts w x h samples, where w is 8 or 16: the average of samples
// next to each other if the vector ends halfway between them, and if it is
// the second prediction also that with dst.
func average(dst []byte, ds int, src []byte, ss, w, h int, halfX, halfY, second bool) {
	for ; w > 0; w -= 8 {
		d, s := dst, src
		var a, b, l0, h0 uint64
		if halfY {
			a = load(s)
			if halfX {
				b = load(s[1:])
				l0 = a&low2 + b&low2 + twos
				h0 = a>>2&high6 + b>>2&high6
			}
			s = s[ss:]
		}
		for y := 0; ; y++ {
			v := load(s)
			switch {
			case halfX && halfY:
				b = load(s[1:])
				l1 := v&low2 + b&low2
				h1 := v>>2&high6 + b>>2&high6
				v = h0 + h1 + (l0+l1)>>2&low4
				l0, h0 = l1+twos, h1
			case halfY:
				v, a = average2(a, v), v
			case halfX:
				v = average2(v, load(s[1:]))
			}
			if second {
				v = average2(v, load(d))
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
