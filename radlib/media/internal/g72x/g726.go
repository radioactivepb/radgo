package g72x

import "math/bits"

// The tables of each size of code, by the code: the logarithm of the
// difference it stands for, the step of the scale factor, and how much the
// code says that the signal is changing.
type table struct {
	dql []int16
	w   []int
	f   []int
}

var tables = [4]table{
	// 16 kbit/s.
	{[]int16{116, 365, 365, 116}, []int{-704, 14048, 14048, -704}, []int{0, 0xe00, 0xe00, 0}},
	// 24 kbit/s.
	{
		[]int16{-2048, 135, 273, 373, 373, 273, 135, -2048},
		[]int{-128, 960, 4384, 18624, 18624, 4384, 960, -128},
		[]int{0, 0x200, 0x400, 0xe00, 0xe00, 0x400, 0x200, 0},
	},
	// 32 kbit/s, G.721.
	{
		[]int16{-2048, 4, 135, 213, 273, 323, 373, 425, 425, 373, 323, 273, 213, 135, 4, -2048},
		[]int{-384, 576, 1312, 2048, 3584, 6336, 11360, 35904, 35904, 11360, 6336, 3584, 2048, 1312, 576, -384},
		[]int{0, 0, 0, 0x200, 0x200, 0x200, 0x600, 0xe00, 0xe00, 0x600, 0x200, 0x200, 0x200, 0, 0, 0},
	},
	// 40 kbit/s.
	{
		[]int16{-2048, -66, 28, 104, 169, 224, 274, 318, 358, 395, 429, 459, 488, 514, 539, 566,
			566, 539, 514, 488, 459, 429, 395, 358, 318, 274, 224, 169, 104, 28, -66, -2048},
		[]int{448, 448, 768, 1248, 1280, 1312, 1856, 3200, 4512, 5728, 7008, 8960, 11456, 14080, 16928, 22272,
			22272, 16928, 14080, 11456, 8960, 7008, 5728, 4512, 3200, 1856, 1312, 1280, 1248, 768, 448, 448},
		[]int{0, 0, 0, 0, 0, 0x200, 0x200, 0x200, 0x200, 0x200, 0x400, 0x600, 0x800, 0xa00, 0xc00, 0xc00,
			0xc00, 0xc00, 0xa00, 0x800, 0x600, 0x400, 0x200, 0x200, 0x200, 0x200, 0x200, 0, 0, 0, 0, 0},
	},
}

// g726 is the state of a G.726 decoder. The sizes of its numbers are those
// of the Recommendation, whose sums wrap around.
type g726 struct {
	yl          int // the scale factor that follows slowly
	yu          int16
	dms, dml    int16
	ap          int16
	a           [2]int16 // the two poles of the predictor
	b           [6]int16 // and its six zeros
	pk          [2]int16
	dq          [6]int16 // differences, as small floating-point numbers
	sr          [2]int16 // samples, the same way
	tone        bool
	size        uint8 // bits of a code, 2 to 5
	initialized bool
}

func newG726(size int) g726 {
	s := g726{yl: 34816, yu: 544, size: uint8(size), initialized: true}
	for i := range s.sr {
		s.sr[i] = 32
	}
	for i := range s.dq {
		s.dq[i] = 32
	}
	return s
}

// exponent is how many bits n takes, at most 15.
func exponent(n int) int {
	return min(bits.Len(uint(max(n, 0))), 15)
}

// fmult multiplies a coefficient of the predictor with a sample in its
// floating-point form. It runs eight times a sample and the signs are as
// good as random, so it does not branch.
func fmult(an, srn int) int {
	const sign = bits.UintSize - 1
	neg := an >> sign
	mag := ((an ^ neg) - neg) & 0x1fff
	n := bits.Len(uint(mag))
	// The 6 bits from the top one of mag, and 32 for 0.
	mant := (mag<<6)>>(n&31) | 32
	wmant := (mant*(srn&0o77) + 0x30) >> 4
	// Shifted by the sum of the exponents, which is -19 to 9.
	v := int(uint64(wmant)<<((n+(srn>>6)&0xf)&63)>>19) & 0x7fff
	neg = (an ^ srn) >> sign
	return (v ^ neg) - neg
}

// decode takes one code and returns the sample, of 14 bits.
func (s *g726) decode(code int) int16 {
	t := &tables[s.size-2]
	code &= 1<<s.size - 1
	negative := code>>(s.size-1) != 0

	zeros := 0
	for i := range s.b {
		zeros += fmult(int(s.b[i]>>2), int(s.dq[i]))
	}
	sezi := int16(zeros)
	sez := sezi >> 1
	sei := int16(int(sezi) + fmult(int(s.a[1]>>2), int(s.sr[1])) + fmult(int(s.a[0]>>2), int(s.sr[0])))
	se := sei >> 1

	// The step of the quantizer, between the fast and the slow factor.
	y := int(s.yu)
	if s.ap < 256 {
		y = s.yl >> 6
		dif, al := int(s.yu)-y, int(s.ap>>2)
		if dif > 0 {
			y += (dif * al) >> 6
		} else if dif < 0 {
			y += (dif*al + 0x3f) >> 6
		}
	}

	// The difference that the code stands for, its sign kept apart in the
	// top bit.
	dq := int16(0)
	if log := int16(int(t.dql[code]) + y>>2); log >= 0 {
		exp, mant := int(log>>7)&15, 128+int(log&127)
		dq = int16((mant << 7) >> (14 - exp))
	}
	if negative {
		dq = int16(int(dq) - 0x8000)
	}
	mask := 0x3fff
	if s.size == 5 {
		mask = 0x7fff
	}
	var sr int16
	if dq < 0 {
		sr = int16(int(se) - int(dq)&mask)
	} else {
		sr = int16(int(se) + int(dq))
	}
	s.update(y, t.w[code], t.f[code], dq, sr, int16(int(sr)-int(se)+int(sez)))
	return sr
}

// update adapts the scale factor and the predictor to a sample.
func (s *g726) update(y, wi, fi int, dq, sr, dqsez int16) {
	pk0 := int16(0)
	if dqsez < 0 {
		pk0 = 1
	}
	mag := int(dq) & 0x7fff

	// A tone that ends: the signal of a modem.
	ylint, ylfrac := s.yl>>15, (s.yl>>10)&0x1f
	limit := 31 << 10
	if ylint <= 9 {
		limit = int(int16((32 + ylfrac) << ylint))
	}
	jump := s.tone && mag > int(int16((limit+limit>>1)>>1))

	s.yu = int16(min(max(y+(wi-y)>>5, 544), 5120))
	s.yl += int(s.yu) + (-s.yl)>>6

	var a2 int16
	if jump {
		s.a, s.b = [2]int16{}, [6]int16{}
	} else {
		pks1 := pk0 ^ s.pk[0]
		a2 = s.a[1] - s.a[1]>>7
		if dqsez != 0 {
			fa1 := s.a[0]
			if pks1 == 0 {
				fa1 = -fa1
			}
			switch {
			case fa1 < -8191:
				a2 -= 0x100
			case fa1 > 8191:
				a2 += 0xff
			default:
				a2 += fa1 >> 5
			}
			if pk0^s.pk[1] != 0 {
				switch {
				case a2 <= -12160:
					a2 = -12288
				case a2 >= 12416:
					a2 = 12288
				default:
					a2 -= 0x80
				}
			} else {
				switch {
				case a2 <= -12416:
					a2 = -12288
				case a2 >= 12160:
					a2 = 12288
				default:
					a2 += 0x80
				}
			}
		}
		s.a[1] = a2

		s.a[0] -= s.a[0] >> 8
		if dqsez != 0 {
			if pks1 == 0 {
				s.a[0] += 192
			} else {
				s.a[0] -= 192
			}
		}
		bound := 15360 - a2
		s.a[0] = min(max(s.a[0], -bound), bound)

		leak, step := 8, int16(128)
		if s.size == 5 {
			leak = 9
		}
		if mag == 0 {
			step = 0
		}
		for i := range s.b {
			// Up where the signs of the differences agree, down where not.
			neg := (dq ^ s.dq[i]) >> 15
			s.b[i] += (step ^ neg) - neg - s.b[i]>>leak
		}
	}

	s.dq[5], s.dq[4], s.dq[3], s.dq[2], s.dq[1] = s.dq[4], s.dq[3], s.dq[2], s.dq[1], s.dq[0]
	switch {
	case mag == 0 && dq >= 0:
		s.dq[0] = 0x20
	case mag == 0:
		s.dq[0] = -0x3e0 // 0xfc20
	default:
		exp := exponent(mag)
		v := exp<<6 + (mag<<6)>>exp
		if dq < 0 {
			v -= 0x400
		}
		s.dq[0] = int16(v)
	}

	s.sr[1] = s.sr[0]
	switch {
	case sr == 0:
		s.sr[0] = 0x20
	case sr > 0:
		exp := exponent(int(sr))
		s.sr[0] = int16(exp<<6 + (int(sr)<<6)>>exp)
	case sr > -32768:
		m := -int(sr)
		exp := exponent(m)
		s.sr[0] = int16(exp<<6 + (m<<6)>>exp - 0x400)
	default:
		s.sr[0] = -0x3e0
	}

	s.pk[1], s.pk[0] = s.pk[0], pk0
	s.tone = !jump && a2 < -11776

	// How fast the scale factor should follow.
	s.dms += int16((fi - int(s.dms)) >> 5)
	s.dml += int16(((fi << 2) - int(s.dml)) >> 7)
	change := int(s.dms)<<2 - int(s.dml)
	switch {
	case jump:
		s.ap = 256
	case y < 1536 || s.tone || max(change, -change) >= int(s.dml>>3):
		s.ap += (0x200 - s.ap) >> 4
	default:
		s.ap += (-s.ap) >> 4
	}
}
