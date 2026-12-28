package ac3

import "math"

// scales has 2^-i for each exponent i.
var scales = func() (t [32]float32) {
	for i := range t {
		t[i] = float32(math.Ldexp(1, -i))
	}
	return
}()

// The quantizers with few levels, tables 6.19 to 6.23. Where one code stands
// for several values the table has them all.
var (
	levels3  [32][3]float32
	levels5  [128][3]float32
	levels11 [128][2]float32
	levels7  [8]float32
	levels15 [16]float32
)

func init() {
	level := func(i, n int) float32 { return float32(2*i-n+1) / float32(n) }
	for i := range 27 {
		levels3[i] = [3]float32{level(i/9, 3), level(i/3%3, 3), level(i%3, 3)}
	}
	for i := range 125 {
		levels5[i] = [3]float32{level(i/25, 5), level(i/5%5, 5), level(i%5, 5)}
	}
	for i := range 121 {
		levels11[i] = [2]float32{level(i/11, 11), level(i%11, 11)}
	}
	for i := range 7 {
		levels7[i] = level(i, 7)
	}
	for i := range 15 {
		levels15[i] = level(i, 15)
	}
}

// mantissaBits is how many bits a mantissa of the other quantizers has.
var mantissaBits = [16]uint8{6: 5, 7: 6, 8: 7, 9: 8, 10: 9, 11: 10, 12: 11, 13: 12, 14: 14, 15: 16}

// mantissas reads the values of a block. Groups go on from one channel to the
// next.
type mantissas struct {
	three       [3]float32
	five        [3]float32
	eleven      [2]float32
	n3, n5, n11 int // used of them
	random      uint32
}

func (m *mantissas) begin() { m.n3, m.n5, m.n11 = 3, 3, 2 }

// noise returns the next random value, between -1/sqrt 2 and 1/sqrt 2.
func (m *mantissas) noise() float32 {
	m.random = m.random*1664525 + 1013904223
	return float32(int32(m.random)) * (math.Sqrt2 / 2 / (1 << 31))
}

// read sets the values from start to end. Those without bits become 0, or
// noise.
func (m *mantissas) read(r *bitReader, start, end int, exp, quant *[256]uint8, out *[256]float32, noise bool) {
	for i := start; i < end; i++ {
		v := float32(0)
		switch q := quant[i]; q {
		case 0:
			if noise {
				v = m.noise()
			}
		case 1:
			if m.n3 == 3 {
				m.three, m.n3 = levels3[r.read(5)], 0
			}
			v = m.three[m.n3]
			m.n3++
		case 2:
			if m.n5 == 3 {
				m.five, m.n5 = levels5[r.read(7)], 0
			}
			v = m.five[m.n5]
			m.n5++
		case 3:
			v = levels7[r.read(3)]
		case 4:
			if m.n11 == 2 {
				m.eleven, m.n11 = levels11[r.read(7)], 0
			}
			v = m.eleven[m.n11]
			m.n11++
		case 5:
			v = levels15[r.read(4)]
		default:
			n := mantissaBits[q&15]
			v = float32(int64(r.word())>>(64-n)) * scales[n-1]
			r.pos += int(n)
		}
		out[i] = v * scales[exp[i]&31]
	}
}

// The adaptive hybrid transform of E-AC-3, clause E.2.4: the values of six
// blocks are transformed once more and read together.

var (
	vectorBits = [8]uint8{1: 2, 2: 3, 3: 4, 4: 5, 5: 7, 6: 8, 7: 9}
	hybridBits = [20]uint8{8: 3, 9: 4, 10: 5, 11: 6, 12: 7, 13: 8, 14: 9, 15: 10, 16: 11, 17: 12, 18: 14, 19: 16}
)

// readHybrid sets the values from start to end of six blocks.
func readHybrid(r *bitReader, start, end int, exp, quant *[256]uint8, out *[maxBlocks][256]float32) {
	// Values of some quantizers can have a gain.
	mode := r.read(2)
	limit := uint8(12)
	if mode >= 2 {
		limit = 17
	}
	var gains [256]uint8 // as a power of 2
	var three [3]uint8
	used := 3
	for i := start; i < end; i++ {
		if mode == 0 || quant[i] < 8 || quant[i] >= limit {
			continue
		}
		if mode < 3 {
			gains[i] = uint8(r.read(1) * mode)
			continue
		}
		if used == 3 {
			g := uint8(r.read(5))
			three, used = [3]uint8{min(g/9, 2), g / 3 % 3, g % 3}, 0
		}
		gains[i] = three[used]
		used++
	}
	for i := start; i < end; i++ {
		var x [6]float32
		q := quant[i]
		switch {
		case q == 0:
			for b := range out {
				out[b][i] = 0
			}
			continue
		case q < 8:
			for j, v := range vectors[q][r.read(int(vectorBits[q]))] {
				x[j] = float32(v) * (1.0 / (1 << 15))
			}
		default:
			n := int(hybridBits[q])
			for j := range x {
				x[j] = gained(r, n, gains[i])
			}
		}
		scale := scales[exp[i]&31]
		for b, v := range spread(&x) {
			out[b][i] = v * scale
		}
	}
}

// gained reads a mantissa of n bits with a gain of 2^gain, clause
// E.2.4.4.2. With a gain, small ones are shorter, and a code that they don't
// use is in front of a large one.
func gained(r *bitReader, n int, gain uint8) float32 {
	if gain == 0 {
		return float32(r.signed(n)) * (2 / float32(int(1)<<n-1))
	}
	short := n - int(gain)
	v := r.signed(short)
	if v != -1<<(short-1) {
		return float32(v) * scales[n-1]
	}
	from, step := float32(0.5), 1/float32(int(1)<<(n-1)-1)
	if gain == 1 {
		n--
	} else {
		from, step = 0.25, 1.5/float32(int(1)<<n-1)
	}
	v = r.signed(n)
	if v < 0 {
		return float32(v+1)*step - from
	}
	return float32(v)*step + from
}

// spread is the inverse of the second transform, clause E.2.4.5.
func spread(x *[6]float32) (y [6]float32) {
	const (
		half = math.Sqrt2 / 2
		s3   = 1.2247448713915890  // sqrt 1.5
		c1   = 1.3660254037844386  // sqrt 2 cos(pi/12)
		c5   = 0.36602540378443865 // sqrt 2 cos(5 pi/12)
	)
	a, b := x[0]+half*x[4], s3*x[2]
	even := [3]float32{a + b, x[0] - math.Sqrt2*x[4], a - b}
	odd := [3]float32{c1*x[1] + x[3] + c5*x[5], x[1] - x[3] - x[5], c5*x[1] - x[3] + c1*x[5]}
	for i := range 3 {
		y[i], y[5-i] = even[i]+odd[i], even[i]-odd[i]
	}
	return y
}
