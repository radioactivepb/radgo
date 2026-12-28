package opus

import (
	"math"
	"math/bits"
)

// silkMaxLag is how much sound a channel keeps. The long-term filter needs 306
// samples: a pitch lag of 18 ms, two more taps and the short-term filter. A
// frame of 20 ms has 320.
const silkMaxLag = 320

// silkFrame holds the symbols of a SILK frame.
type silkFrame struct {
	typ     int  // 0 inactive, 1 unvoiced, 2 voiced
	high    int  // the quantization offset type
	single  bool // the first gain does not build on the one before
	gains   [4]int
	lsf1    int
	lsf2    [16]int8
	interp  int
	rel     bool // lag is relative to that of the frame before
	lag     int
	contour int
	book    int
	filters [4]int
	scale   int
	seed    uint32
	exc     [320]int32
}

// silkChannel is what one channel keeps from frame to frame. The arithmetic
// is that of the encoder to the last bit: the long-term filter can have a gain
// over 1 for some time, so other rounding can grow until it is heard.
type silkChannel struct {
	ready   bool                    // the values below come from a decoded frame
	voiced  bool                    // the last frame of this packet was
	coded   bool                    // there was one before in this packet
	index   int                     // of the last gain
	lost    bool                    // the last frame was filled in
	lag     int                     // the last primary pitch lag
	gain    int32                   // that lpc and res are divided by, in Q16
	lsf     [16]int32               // Q15
	filters [2][16]int32            // Q12, for each half of the frame
	lpc     [16]int32               // the last output of the short-term filter, Q14
	out     [silkMaxLag + 320]int16 // the last sound, up to silkMaxLag
	res     [silkMaxLag + 320]int32 // the residual, Q15
	exc     [320]int32              // the excitation, Q14
	syn     [16 + 320]int32         // of the short-term filter, Q14
	hide    concealment
}

// concealment is what a channel needs to fill in for a lost frame.
type concealment struct {
	voiced bool
	lag    int
	taps   [5]int32
	level  float32 // the root mean square of the excitation
	fade   float32
	seed   uint32
}

// silkDecoder is the SILK layer (RFC 6716, section 4.2).
type silkDecoder struct {
	khz     int // the internal sample rate: 8, 12 or 16, or 0 after a reset
	stereo  bool
	ch      [2]silkChannel
	weights [2]int32 // of the last frame, Q13
	mid     [2]int16 // the last two samples
	side    int16    // the last one
	f       silkFrame
	pcm     [2][2 + 320]int16
}

func (s *silkDecoder) reset() {
	s.khz = 0
	s.stereo = false
	s.ch[0].reset()
	s.ch[1].reset()
	s.weights = [2]int32{}
	s.mid = [2]int16{}
	s.side = 0
}

func (c *silkChannel) reset() {
	c.ready = false
	c.lost = false
	c.gain = 1 << 16
	clear(c.lpc[:])
	clear(c.out[:])
	c.hide = concealment{}
}

// decode reads the SILK part of an Opus frame and hands each 10 or 20 ms of
// it to emit, which must not keep the slices. right is nil for a mono frame,
// and also for a stereo one if the right channel is not wanted; then left is
// the middle.
func (s *silkDecoder) decode(d *rangeDecoder, bandwidth, size int, stereo, both bool, emit func(left, right []int16)) {
	khz := 8 + 4*min(bandwidth, wideband)
	if khz != s.khz {
		s.khz = khz
		s.ch[0].reset()
		s.ch[1].reset()
	}
	channels := 1
	if stereo {
		channels = 2
		if !s.stereo {
			s.ch[1].reset()
			s.weights = [2]int32{}
		}
	}
	s.stereo = stereo

	frames, subframes := max(size/960, 1), 4
	if size < 960 {
		subframes = 2
	}
	var active, extra [2][3]bool
	var any [2]bool
	for c := range channels {
		for i := range frames {
			active[c][i] = d.bit(1)
		}
		any[c] = d.bit(1)
	}
	for c := range channels {
		if !any[c] {
			continue
		}
		flags := 1
		switch frames {
		case 2:
			flags = d.icdf(lbrrICDF2, 8) + 1
		case 3:
			flags = d.icdf(lbrrICDF3, 8) + 1
		}
		for i := range frames {
			extra[c][i] = flags>>i&1 != 0
		}
	}
	// A second, coarser coding of the frames before, for when they were
	// lost. It is only read to get past it.
	var w [2]int32
	s.ch[0].coded, s.ch[1].coded = false, false
	for i := range frames {
		for c := range channels {
			ch := &s.ch[c]
			if !extra[c][i] {
				ch.coded = false
				continue
			}
			if c == 0 && stereo {
				stereoWeights2(d)
				if !extra[1][i] {
					d.icdf(midOnlyICDF, 8)
				}
			}
			s.f.read(d, khz, subframes, true, ch, !ch.coded)
			ch.voiced, ch.coded = s.f.typ == 2, true
		}
	}

	s.ch[0].coded, s.ch[1].coded = false, false
	n := subframes * 5 * khz
	for i := range frames {
		midOnly := false
		if stereo {
			w = stereoWeights2(d)
			midOnly = !active[1][i] && d.icdf(midOnlyICDF, 8) == 1
		}
		for c := range channels {
			ch := &s.ch[c]
			if c == 1 && midOnly {
				ch.coded = false
				ch.reset()
				clear(s.pcm[1][2:])
				continue
			}
			s.f.read(d, khz, subframes, active[c][i], ch, i == 0)
			if c == 0 || both {
				ch.synthesize(&s.f, khz, subframes)
				copy(s.pcm[c][2:], ch.out[silkMaxLag-n:silkMaxLag])
			} else {
				ch.ready = false
			}
			ch.voiced, ch.coded = s.f.typ == 2, true
		}
		s.unmix(n, w, stereo && both, emit)
	}
}

// stereoWeights2 reads the weights that predict the side channel from the
// middle, in Q13 (section 4.2.7.1).
func stereoWeights2(d *rangeDecoder) [2]int32 {
	n := d.icdf(stereoICDF1, 8)
	var w [2]int32
	for i, at := range [2]int{n / 5, n % 5} {
		at = 3*at + d.icdf(stereoICDF2, 8)
		step := (stereoWeights[at+1] - stereoWeights[at]) * 6554 >> 16
		w[i] = stereoWeights[at] + step*int32(2*d.icdf(stereoICDF3, 8)+1)
	}
	return [2]int32{w[0] - w[1], w[1]}
}

// unmix gives the n samples of s.pcm to emit, as left and right if both is
// set (section 4.2.8). Mono sound gets the same delay of one sample.
func (s *silkDecoder) unmix(n int, w [2]int32, both bool, emit func(left, right []int16)) {
	mid, side := s.pcm[0][:2+n], s.pcm[1][:2+n]
	mid[0], mid[1], side[1] = s.mid[0], s.mid[1], s.side
	s.mid = [2]int16{mid[n], mid[n+1]}
	if !both {
		s.side = 0
		emit(mid[1:1+n], nil)
		return
	}
	s.side = side[n+1]
	ramp := 8 * s.khz
	w0, w1 := s.weights[0], s.weights[1]
	step := int32(65536 / ramp)
	d0, d1 := ((w[0]-w0)*step+32768)>>16, ((w[1]-w1)*step+32768)>>16
	for i := range n {
		if i < ramp {
			w0 += d0
			w1 += d1
		} else if i == ramp {
			w0, w1 = w[0], w[1]
		}
		m := int32(mid[i+1])
		x := int32(side[i+1])<<8 + mulQ16((int32(mid[i])+2*m+int32(mid[i+2]))<<9, w0) + mulQ16(m<<11, w1)
		x = int32(clamp16((x + 128) >> 8))
		mid[i], side[i] = clamp16(m+x), clamp16(m-x)
	}
	s.weights = w
	emit(mid[:n], side[:n])
}

func clamp16(v int32) int16 { return int16(min(max(v, -32768), 32767)) }

// mulQ16 is a*b/2^16, rounded down.
func mulQ16(a, b int32) int32 { return int32(int64(a) * int64(b) >> 16) }

// read reads the symbols of a frame (sections 4.2.7.3 to 4.2.7.8). ch tells
// about the frame before it. scaled says that the frame can have an LTP
// scaling.
func (f *silkFrame) read(d *rangeDecoder, khz, subframes int, active bool, ch *silkChannel, scaled bool) {
	t := 0
	if active {
		t = 2 + d.icdf(typeActiveICDF, 8)
	} else {
		t = d.icdf(typeInactiveICDF, 8)
	}
	f.typ, f.high = t>>1, t&1
	voiced, wide := 0, 0
	if f.typ == 2 {
		voiced = 1
	}
	if khz == 16 {
		wide = 1
	}

	f.single = !ch.coded
	for i := range subframes {
		if i == 0 && f.single {
			f.gains[0] = d.icdf(gainMSBICDF[f.typ], 8)<<3 | d.icdf(uniform8ICDF, 8)
		} else {
			f.gains[i] = d.icdf(gainDeltaICDF, 8)
		}
	}

	f.lsf1 = d.icdf(lsf1ICDF[wide][voiced], 8)
	books := lsf2Books[wide][f.lsf1]
	for k := range len(books) {
		v := d.icdf(lsf2ICDF[books[k]-'a'], 8) - 4
		switch v {
		case -4:
			v -= d.icdf(lsfExtICDF, 8)
		case 4:
			v += d.icdf(lsfExtICDF, 8)
		}
		f.lsf2[k] = int8(v)
	}
	f.interp = 4
	if subframes == 4 {
		f.interp = d.icdf(lsfInterpICDF, 8)
	}

	f.scale = 0
	if voiced == 1 {
		f.rel = false
		if ch.coded && ch.voiced {
			f.lag = d.icdf(lagDeltaICDF, 8)
			f.rel = f.lag > 0
			f.lag -= 9
		}
		if !f.rel {
			f.lag = d.icdf(lagHighICDF, 8) * khz / 2
			f.lag += d.icdf(lagLowICDF[khz/4-2], 8) + 2*khz
		}
		f.contour = d.icdf(contourICDF[contourIndex(khz, subframes)], 8)
		f.book = d.icdf(ltpBookICDF, 8)
		for i := range subframes {
			f.filters[i] = d.icdf(ltpICDF[f.book], 8)
		}
		if scaled {
			f.scale = d.icdf(ltpScaleICDF, 8)
		}
	}
	f.seed = uint32(d.icdf(uniform4ICDF, 8))
	f.readExcitation(d, (subframes*5*khz+15)/16, voiced)
}

// contourIndex returns which entry of contourICDF and contourBook to use.
func contourIndex(khz, subframes int) int {
	i := 0
	if khz > 8 {
		i = 2
	}
	return i + subframes/4
}

// readExcitation reads the pulses (section 4.2.7.8).
func (f *silkFrame) readExcitation(d *rangeDecoder, blocks, voiced int) {
	rate := d.icdf(rateICDF[voiced], 8)
	var pulses, low [20]int
	for i := range blocks {
		n := d.icdf(pulsesICDF[rate], 8)
		for n == 17 {
			low[i]++
			level := 9
			if low[i] == 10 {
				level = 10
			}
			n = d.icdf(pulsesICDF[level], 8)
		}
		pulses[i] = n
	}
	for i := range blocks {
		splitPulses(d, f.exc[16*i:16*i+16], pulses[i], 0)
	}
	for i := range blocks {
		if low[i] == 0 {
			continue
		}
		for k, v := range f.exc[16*i : 16*i+16] {
			for range low[i] {
				v = v<<1 | int32(d.icdf(lsbICDF, 8))
			}
			f.exc[16*i+k] = v
		}
	}
	for i := range blocks {
		if pulses[i]+low[i] == 0 {
			continue
		}
		sign := [2]uint8{uint8(-int(signProb[f.typ][f.high][min(pulses[i], 6)]))}
		for k, v := range f.exc[16*i : 16*i+16] {
			if v != 0 && d.icdf(sign[:], 8) == 0 {
				f.exc[16*i+k] = -v
			}
		}
	}
}

// splitPulses reads how n pulses are spread over dst, by halves.
func splitPulses(d *rangeDecoder, dst []int32, n, depth int) {
	if n == 0 {
		clear(dst)
		return
	}
	if len(dst) == 1 {
		dst[0] = int32(n)
		return
	}
	left := d.icdf(splitICDF[depth][n-1], 8)
	half := len(dst) / 2
	splitPulses(d, dst[:half], left, depth+1)
	splitPulses(d, dst[half:], n-left, depth+1)
}

// excOffset is the quantization offset in Q10, by signal type and offset
// type (Table 53).
var excOffset = [3][2]int32{{100, 240}, {100, 240}, {32, 100}}

// ltpScales are the factors in Q14 for the sound from before the frame.
var ltpScales = [3]int32{15565, 12288, 8192}

// synthesize turns the symbols of a frame into sound, at the end of the
// first silkMaxLag samples of c.out (sections 4.2.7.4 to 4.2.7.9).
func (c *silkChannel) synthesize(f *silkFrame, khz, subframes int) {
	n := 5 * khz
	total := subframes * n
	wide, order := 0, 10
	if khz == 16 {
		wide, order = 1, 16
	}

	// Gains.
	var gains [4]int32
	for i := range subframes {
		g := f.gains[i]
		if i == 0 && f.single {
			if c.ready {
				g = max(g, c.index-16)
			}
		} else {
			g = min(max(2*g-16, c.index+g-4, 0), 63)
		}
		c.index = g
		gains[i] = log2lin(int32(0x1D1C71*g>>16) + 2090)
	}

	// Short-term filters, for each half of the frame.
	var lsf [16]int32
	lsfs(&lsf, wide, f.lsf1, &f.lsf2)
	lpc(&c.filters[1], lsf[:order], wide)
	split := f.interp < 4 && c.ready
	if split {
		for k := range order {
			c.lsf[k] += int32(f.interp) * (lsf[k] - c.lsf[k]) >> 2
		}
		lpc(&c.filters[0], c.lsf[:order], wide)
	} else {
		c.filters[0] = c.filters[1]
	}
	c.lsf = lsf
	if c.lost {
		// A sharp filter that starts from sound other than the encoder had
		// can make it many times louder. A channel that was reset since
		// the loss starts from silence and needs no change.
		soften(c.filters[0][:order])
		soften(c.filters[1][:order])
		c.lost = false
	}

	// Excitation (section 4.2.7.8.6).
	seed := f.seed
	offset := excOffset[f.typ][f.high]
	for i, raw := range f.exc[:total] {
		v := raw<<10 + offset
		if raw > 0 {
			v -= 80
		} else if raw < 0 {
			v += 80
		}
		seed = 196314165*seed + 907633515
		if seed&(1<<31) != 0 {
			v = -v
		}
		seed += uint32(raw)
		c.exc[i] = v << 4
	}

	lag := 0
	var taps [5]int32
	var contour []int8
	if f.typ == 2 {
		if f.rel {
			f.lag += c.lag
		}
		c.lag = f.lag
		contour = contourBook[contourIndex(khz, subframes)][f.contour]
	}
	copy(c.syn[:16], c.lpc[:])
	for s := range subframes {
		at := s * n
		a := c.filters[s/2][:order]
		if f.typ == 2 {
			lag = min(max(f.lag+int(contour[s]), 2*khz), 18*khz)
			for k, t := range ltpBook[f.book][f.filters[s]] {
				taps[k] = int32(t) << 7
			}
		}
		inverse := c.scale(at, lag, gains[s])
		if f.typ == 2 {
			if s == 0 {
				c.whiten(at, lag, a, mulQ16(inverse, ltpScales[f.scale])<<2)
			} else if s == 2 && split {
				c.whiten(at, lag, a, inverse)
			}
		}
		c.filter(at, n, lag, a, &taps)
	}
	c.keep(total)
	c.ready = true

	h := &c.hide
	h.voiced, h.lag, h.taps = f.typ == 2, lag, taps
	h.level = rms(c.exc[total-n : total])
	h.fade = 1
	h.seed = seed
}

// soften makes the peaks of the filter a wider and lower, as appendix A does
// after a loss.
func soften(a []int32) {
	const factor = 63570 // about 0.97, in Q16
	f := int32(factor)
	for k, v := range a {
		a[k] = int32((int64(v)*int64(f) + 1<<15) >> 16)
		f += (f*(factor-1<<16) + 1<<15) >> 16
	}
}

// scale makes gain that of the sound from at on, and returns 2^47/gain. The
// residual is changed as far back as lag needs it, if that is not 0.
func (c *silkChannel) scale(at, lag int, gain int32) (inverse int32) {
	inverse = invert(gain)
	if gain == c.gain {
		return inverse
	}
	g := divide(c.gain, gain, 16)
	for i, v := range c.syn[at : at+16] {
		c.syn[at+i] = mulQ16(v, g)
	}
	if lag > 0 {
		from := silkMaxLag + at - lag - 2
		for i, v := range c.res[from : silkMaxLag+at] {
			c.res[from+i] = mulQ16(v, g)
		}
	}
	c.gain = gain
	return inverse
}

// divide returns about a*2^q/b, for a and b over 0. The approximation is that
// of appendix A.
func divide(a, b int32, q int) int32 {
	sa, sb := bits.LeadingZeros32(uint32(a))-1, bits.LeadingZeros32(uint32(b))-1
	a <<= sa
	b <<= sb
	inv := (math.MaxInt32 >> 2) / (b >> 16)
	v := mulQ16(a, inv)
	a -= int32(int64(b)*int64(v)>>32) << 3
	v += mulQ16(a, inv)
	shift := 29 + sa - sb - q
	if shift < 0 {
		return int32(min(int64(v)<<-shift, math.MaxInt32))
	}
	return v >> shift
}

// invert returns about 2^47/b in the same way.
func invert(b int32) int32 {
	sb := bits.LeadingZeros32(uint32(b)) - 1
	b <<= sb
	inv := (math.MaxInt32 >> 2) / (b >> 16)
	v := inv<<16 + mulQ16((1<<29-mulQ16(b, inv))<<3, inv)
	if shift := 14 - sb; shift > 0 {
		return v >> shift
	}
	return int32(min(int64(v)<<(sb-14), math.MaxInt32))
}

// whiten takes the short-term prediction from the sound before at again, for
// the long-term filter, and multiplies the rest with g in Q31.
func (c *silkChannel) whiten(at, lag int, a []int32, g int32) {
	end := silkMaxLag + at
	for i := end - lag - 2; i < end; i++ {
		sum := int32(c.out[i]) << 12
		for k, t := range a {
			sum -= t * int32(c.out[i-1-k])
		}
		c.res[i] = mulQ16(g, int32(clamp16((sum>>11+1)>>1)))
	}
}

// filter turns n samples of the excitation from at on into sound. The
// long-term filter is only used if lag is not 0.
func (c *silkChannel) filter(at, n, lag int, a []int32, taps *[5]int32) {
	exc := c.exc[at : at+n]
	if lag > 0 {
		res := c.res[silkMaxLag+at-lag-2:]
		for i, e := range exc {
			p := res[i:][:5]
			v := 2 + mulQ16(p[4], taps[0]) + mulQ16(p[3], taps[1]) + mulQ16(p[2], taps[2]) +
				mulQ16(p[1], taps[3]) + mulQ16(p[0], taps[4])
			exc[i] = e + v<<1
			res[lag+2+i] = exc[i] << 1
		}
	}
	c.shortTerm(at, n, a)
}

// shortTerm runs the excitation from at on through the linear predictor a,
// of 10 or 16 taps, and applies the gain. Every sample needs the one before
// it, which the loops keep in a register and weigh last. The order of the
// terms of the sum does not change it, since each is rounded on its own.
func (c *silkChannel) shortTerm(at, n int, a []int32) {
	out := c.out[silkMaxLag+at:][:n]
	gain := c.gain >> 6
	exc := c.exc[at : at+n][:len(out)]
	order := len(a)
	syn := c.syn[16+at-order:][:order+n]
	prev := syn[order-1]
	if order == 16 {
		t := (*[16]int32)(a)
		for i, r := range exc {
			h := (*[17]int32)(syn[i:])
			v := 8 + mulQ16(h[14], t[1]) + mulQ16(h[13], t[2]) + mulQ16(h[12], t[3]) +
				mulQ16(h[11], t[4]) + mulQ16(h[10], t[5]) + mulQ16(h[9], t[6]) +
				mulQ16(h[8], t[7]) + mulQ16(h[7], t[8]) + mulQ16(h[6], t[9]) +
				mulQ16(h[5], t[10]) + mulQ16(h[4], t[11]) + mulQ16(h[3], t[12]) +
				mulQ16(h[2], t[13]) + mulQ16(h[1], t[14]) + mulQ16(h[0], t[15])
			prev = r + (v+mulQ16(prev, t[0]))<<4
			h[16] = prev
			out[i] = clamp16((mulQ16(prev, gain)>>7 + 1) >> 1)
		}
		return
	}
	t := (*[10]int32)(a)
	for i, r := range exc {
		h := (*[11]int32)(syn[i:])
		v := 5 + mulQ16(h[8], t[1]) + mulQ16(h[7], t[2]) + mulQ16(h[6], t[3]) +
			mulQ16(h[5], t[4]) + mulQ16(h[4], t[5]) + mulQ16(h[3], t[6]) +
			mulQ16(h[2], t[7]) + mulQ16(h[1], t[8]) + mulQ16(h[0], t[9])
		prev = r + (v+mulQ16(prev, t[0]))<<4
		h[10] = prev
		out[i] = clamp16((mulQ16(prev, gain)>>7 + 1) >> 1)
	}
}

// keep moves the end of the last total samples to where the next frame
// looks for them.
func (c *silkChannel) keep(total int) {
	copy(c.lpc[:], c.syn[total:])
	copy(c.out[:silkMaxLag], c.out[total:])
}

// log2lin returns about 2^(v/128) (section 4.2.7.4).
func log2lin(v int32) int32 {
	i, f := v>>7, v&127
	return 1<<i + (-174*f*(128-f)>>16+f)*(1<<i>>7)
}
