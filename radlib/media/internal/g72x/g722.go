package g72x

// band is the decoder of one half of the spectrum.
type band struct {
	s, sp, sz int32    // the sample that is expected, by poles and by zeros
	r, a, p   [3]int32 // samples, coefficients of the poles, partial sums
	d, b      [7]int32 // differences and coefficients of the zeros
	nb, det   int32    // the scale factor, as a logarithm and as it is
}

// g722 is the state of a G.722 decoder at 64 kbit/s.
type g722 struct {
	low, high band
	x         [24]int32 // what the filter that joins the halves holds
}

func newG722() g722 {
	var s g722
	s.low.det, s.high.det = 32, 8
	return s
}

// The tables of the Recommendation: the scale factors, their steps by the
// code, and the differences that the codes stand for, of 6 and 4 bits for
// the low band and of 2 for the high one.
var (
	ilb = [32]int32{
		2048, 2093, 2139, 2186, 2233, 2282, 2332, 2383, 2435, 2489, 2543, 2599, 2656, 2714, 2774, 2834,
		2896, 2960, 3025, 3091, 3158, 3228, 3298, 3371, 3444, 3520, 3597, 3676, 3756, 3838, 3922, 4008,
	}
	wl  = [16]int32{-60, 3042, 1198, 538, 334, 172, 58, -30, 3042, 1198, 538, 334, 172, 58, -30, -60}
	wh  = [4]int32{798, -214, 798, -214}
	qm2 = [4]int32{-7408, -1616, 7408, 1616}
	qm4 = [16]int32{0, -20456, -12896, -8968, -6288, -4240, -2584, -1200, 20456, 12896, 8968, 6288, 4240, 2584, 1200, 0}
	qm6 = [64]int32{
		-136, -136, -136, -136, -24808, -21904, -19008, -16704, -14984, -13512, -12280, -11192, -10232, -9360, -8576, -7856,
		-7192, -6576, -6000, -5456, -4944, -4464, -4008, -3576, -3168, -2776, -2400, -2032, -1688, -1360, -1040, -728,
		24808, 21904, 19008, 16704, 14984, 13512, 12280, 11192, 10232, 9360, 8576, 7856, 7192, 6576, 6000, 5456,
		4944, 4464, 4008, 3576, 3168, 2776, 2400, 2032, 1688, 1360, 1040, 728, 432, 136, -432, -136,
	}
	// The filter's coefficients, read forwards for one sample and backwards
	// for the other.
	qmf = [12]int32{3, -11, 12, 32, -210, 951, 3876, -805, 362, -156, 53, -11}
)

func saturate(v int32) int32 { return min(max(v, -32768), 32767) }

// decode takes one octet and returns two samples.
func (s *g722) decode(code byte) (int16, int16) {
	low, high := int32(code&0x3f), int(code>>6)

	// The low band: the sample takes all 6 bits, the adaptation the 4 that
	// every rate has.
	rlow := min(max(s.low.s+(s.low.det*qm6[low])>>15, -16384), 16383)
	four := low >> 2
	dlow := (s.low.det * qm4[four]) >> 15
	s.low.adapt(wl[four], 18432, 8)
	s.low.predict(dlow)

	dhigh := (s.high.det * qm2[high]) >> 15
	rhigh := min(max(dhigh+s.high.s, -16384), 16383)
	s.high.adapt(wh[high], 22528, 10)
	s.high.predict(dhigh)

	copy(s.x[:], s.x[2:])
	s.x[22], s.x[23] = rlow+rhigh, rlow-rhigh
	var even, odd int32
	for i, c := range qmf {
		even += s.x[2*i] * c
		odd += s.x[2*i+1] * qmf[11-i]
	}
	return int16(saturate(odd >> 11)), int16(saturate(even >> 11))
}

// adapt moves the scale factor by a step.
func (b *band) adapt(step, most, shift int32) {
	b.nb = min(max((b.nb*127)>>7+step, 0), most)
	i, n := (b.nb>>6)&31, shift-b.nb>>11
	v := int32(0)
	if n < 0 {
		v = ilb[i] << -n
	} else {
		v = ilb[i] >> n
	}
	b.det = v << 2
}

// predict adapts the predictor to the difference d and makes the next
// expected sample.
func (b *band) predict(d int32) {
	b.d[0] = d
	b.r[0] = saturate(b.s + d)
	b.p[0] = saturate(b.sz + d)

	// The poles.
	sg0, sg1, sg2 := b.p[0]>>15, b.p[1]>>15, b.p[2]>>15
	w := saturate(b.a[1] << 2)
	if sg0 == sg1 {
		w = min(-w, 32767)
	}
	v := w >> 7
	if sg0 == sg2 {
		v += 128
	} else {
		v -= 128
	}
	a2 := min(max(v+(b.a[2]*32512)>>15, -12288), 12288)
	w = -192
	if sg0 == sg1 {
		w = 192
	}
	limit := saturate(15360 - a2)
	a1 := min(max(saturate(w+(b.a[1]*32640)>>15), -limit), limit)

	// The zeros: each coefficient goes up where the signs of its difference
	// and of d agree and down where not, unless d is 0, and the differences
	// move on by one. The sum is that of the new ones.
	step := int32(128)
	if d == 0 {
		step = 0
	}
	var sz int32
	for i := 6; i > 0; i-- {
		neg := (b.d[i] ^ d) >> 31
		c := (step ^ neg) - neg + (b.b[i]*32640)>>15
		next := b.d[i-1]
		b.b[i], b.d[i] = c, next
		sz += (c * saturate(2*next)) >> 15
	}
	b.r[2], b.r[1] = b.r[1], b.r[0]
	b.p[2], b.p[1] = b.p[1], b.p[0]
	b.a[1], b.a[2] = a1, a2

	b.sp = saturate((b.a[1]*saturate(2*b.r[1]))>>15 + (b.a[2]*saturate(2*b.r[2]))>>15)
	b.sz = saturate(sz)
	b.s = saturate(b.sp + b.sz)
}
