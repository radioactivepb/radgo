package opus

import "math"

const (
	// historySize is how much sound the CELT layer keeps, for the
	// post-filter (1,024 samples) and to fill in for lost frames.
	historySize = 2048
	silent      = -28 // the energy of silence, as a log2
)

// celtDecoder is the CELT layer (RFC 6716, section 4.3). What the text
// leaves out is from celt.c and quant_bands.c of appendix A.
type celtDecoder struct {
	channels int // to give out: 1 or 2

	energy [2][bands]float32 // log2 of the amplitude, less energyMean
	before [2][bands]float32 // of the last frame that was no transient
	older  [2][bands]float32 // and of the one before that
	seed   uint32

	// The energies are coded as differences, so after a loss they are
	// wrong for some frames, sometimes by a factor of 30. doubt is how much
	// of such an error is left, and top the highest energy of late, which
	// the sound may not go over by much as long as there is doubt.
	doubt float32
	top   [2][bands]float32

	comb, combOld combFilter
	sound         [2][historySize + 960]float32 // before the de-emphasis
	overlap       [2][overlap]float32
	last          [2]float32 // of the de-emphasis
	lost          int        // frames in a row
	period        int        // of the repetition while frames are lost

	alloc allocator
	bands bandCoder
	shape [2][960]float32
	added [960 + overlap]float32
	tmp   scratch
}

// combFilter is the post-filter of a frame.
type combFilter struct {
	period int
	gain   float32
	taps   int
}

func (c *celtDecoder) reset() {
	c.energy = [2][bands]float32{}
	for ch := range c.before {
		for i := range c.before[ch] {
			c.before[ch][i], c.older[ch][i] = silent, silent
			c.top[ch][i] = silent
		}
	}
	c.doubt = 0
	c.seed = 0
	c.comb, c.combOld = combFilter{}, combFilter{}
	for ch := range c.sound {
		clear(c.sound[ch][:])
		clear(c.overlap[ch][:])
	}
	c.last = [2]float32{}
	c.lost = 0
}

// endBand is the last band of each bandwidth and one more.
var endBand = [5]int{13, 17, 17, 19, 21}

// decode decodes a frame of 120<<lm samples and adds them to out, which has
// the channels interleaved. Bands before start are not coded. stereo says
// that the frame has two channels.
func (c *celtDecoder) decode(d *rangeDecoder, lm, start, end int, stereo bool, out []float32) {
	n := 120 << lm
	channels := 1
	if stereo {
		channels = 2
	} else {
		for i, v := range c.energy[1] {
			c.energy[0][i] = max(c.energy[0][i], v)
		}
	}

	total := 8 * len(d.buf)
	quiet := d.tell() >= total
	if d.tell() == 1 {
		quiet = d.bit(15)
	}
	if quiet {
		d.total += total - d.tell()
	}
	var comb combFilter
	if start == 0 && d.tell()+16 <= total && d.bit(1) {
		octave := int(d.uint(6))
		comb.period = 16<<octave + int(d.bits(4+octave)) - 1
		comb.gain = 0.09375 * float32(d.bits(3)+1)
		if d.tell()+2 <= total {
			comb.taps = d.icdf(tapsetICDF, 2)
		}
	}
	transient := lm > 0 && d.tell()+3 <= total && d.bit(3)
	intra := d.tell()+3 <= total && d.bit(3)
	c.coarseEnergy(d, start, end, channels, lm, intra)
	if c.doubt *= energyTime[lm]; intra || c.doubt < 0.05 {
		c.doubt = 0
	}

	var adjust [bands]int
	readAdjust(d, start, end, lm, transient, &adjust)
	c.bands.spread = 2
	if d.tell()+4 <= total {
		c.bands.spread = d.icdf(spreadICDF, 5)
	}

	a := &c.alloc
	for i := range bands {
		width := (bandEdge[i+1] - bandEdge[i]) << lm
		a.limit[i] = (int(capTable[bands*(2*lm+channels-1)+i]) + 64) * channels * width >> 2
	}
	room := total << eighths
	cost := 6
	tell := d.tellFrac()
	for i := start; i < end; i++ {
		width := channels * (bandEdge[i+1] - bandEdge[i]) << lm
		step := min(width<<eighths, max(6<<eighths, width))
		a.boost[i] = 0
		for now := cost; tell+now<<eighths < room && a.boost[i] < a.limit[i]; now = 1 {
			more := d.bit(now)
			tell = d.tellFrac()
			if !more {
				break
			}
			a.boost[i] += step
			room -= step
		}
		if a.boost[i] > 0 {
			cost = max(2, cost-1)
		}
	}
	trim := 5
	if tell+6<<eighths <= room {
		trim = d.icdf(trimICDF, 7)
	}
	left := total<<eighths - d.tellFrac() - 1
	collapse := 0 // the bit for the anti-collapse
	if transient && lm >= 2 && left >= (lm+2)<<eighths {
		collapse = 1 << eighths
	}
	a.run(d, start, end, lm, channels, trim, left-collapse)

	for i := start; i < end; i++ {
		if a.fine[i] <= 0 {
			continue
		}
		for ch := range channels {
			v := float32(d.bits(a.fine[i])) + 0.5
			c.energy[ch][i] += v/float32(int(1)<<a.fine[i]) - 0.5
		}
	}

	x, y := c.shape[0][:n], c.shape[1][:n]
	b := &c.bands
	b.d, b.seed, b.flat = d, c.seed, c.channels == 1
	right := y
	if !stereo {
		right = nil
	}
	b.run(x, right, start, end, lm, transient, a, &adjust, total<<eighths-collapse)
	fill := collapse > 0 && d.bits(1) == 1

	// The last bits go to the energy.
	unused := total - d.tell()
	for _, later := range [2]bool{false, true} {
		for i := start; i < end && unused >= channels; i++ {
			if a.fine[i] >= maxFineBits || a.later[i] != later {
				continue
			}
			for ch := range channels {
				v := float32(d.bits(1)) - 0.5
				c.energy[ch][i] += v / float32(int(2)<<a.fine[i])
			}
			unused -= channels
		}
	}
	if fill {
		c.fillBlocks(start, end, lm, channels)
	}

	// Give the bands their energy.
	for ch := range channels {
		s := c.shape[ch][:n]
		clear(s[:bandEdge[start]<<lm])
		clear(s[bandEdge[end]<<lm:])
		for i := start; i < end; i++ {
			g := float32(0)
			if !quiet {
				g = amplitude(c.limit(ch, i, lm), i)
			}
			for j := bandEdge[i] << lm; j < bandEdge[i+1]<<lm; j++ {
				s[j] *= g
			}
		}
		if quiet {
			for i := range c.energy[ch] {
				c.energy[ch][i] = silent
			}
		}
	}
	switch {
	case c.channels == 2 && !stereo:
		copy(y, x)
	case c.channels == 1 && stereo:
		for i, v := range y {
			x[i] = 0.5 * (x[i] + v)
		}
	}
	c.synthesize(lm, transient, comb, out)

	if !stereo {
		c.energy[1] = c.energy[0]
		c.top[1] = c.top[0]
	}
	for ch := range c.energy {
		e := &c.energy[ch]
		if transient {
			for i, v := range e {
				c.before[ch][i] = min(c.before[ch][i], v)
			}
		} else {
			c.older[ch] = c.before[ch]
			c.before[ch] = *e
		}
		for i := range e {
			if i < start || i >= end {
				e[i] = 0
				c.before[ch][i], c.older[ch][i] = silent, silent
			}
		}
	}
	c.seed = d.rng
	c.lost = 0
}

// limit returns the energy of a band, or what it may be after a loss. That
// rises as the doubt gets less: by 3 dB while a half is left, 27 dB for a
// tenth. top falls by 30 dB in a second. An energy of 3 is quiet enough to be
// let through always.
func (c *celtDecoder) limit(ch, band, lm int) float32 {
	e, top := c.energy[ch][band], &c.top[ch][band]
	if c.doubt > 0 {
		e = min(e, max(*top, 3)+0.5*(1/c.doubt-1))
	}
	*top = max(e, *top-float32(int(120)<<lm)/9600)
	return e
}

// amplitude turns an energy into a factor.
func amplitude(e float32, band int) float32 {
	// The limit is from RFC 8251, section 8.
	return exp2(min(e+float32(energyMean[band])/16, 32))
}

func exp2(v float32) float32 { return float32(math.Exp2(float64(v))) }

// coarseEnergy reads the energy of each band in steps of 6 dB (section
// 4.3.2.1).
func (c *celtDecoder) coarseEnergy(d *rangeDecoder, start, end, channels, lm int, intra bool) {
	time, freq, prob := energyTime[lm], energyFreq[lm], &energyProb[lm][0]
	if intra {
		time, freq, prob = 0, energyFreqIntra, &energyProb[lm][1]
	}
	total := 8 * len(d.buf)
	var below [2]float32
	for i := start; i < end; i++ {
		for ch := range channels {
			v := -1
			switch left := total - d.tell(); {
			case left >= 15:
				v = laplace(d, uint32(prob[2*i])<<7, uint32(prob[2*i+1])<<6)
			case left >= 2:
				v = d.icdf(tapsetICDF, 2) // 0, -1, 1
				v = v>>1 ^ -(v & 1)
			case left >= 1:
				v = 0
				if d.bit(1) {
					v = -1
				}
			}
			e := &c.energy[ch][i]
			*e = time*max(*e, -9) + below[ch] + float32(v)
			below[ch] += float32(v) - freq*float32(v)
		}
	}
}

// laplace reads a number with the probability zero/2^15 of 0, which falls by
// decay/2^14 with each step from there, in both directions (appendix A,
// laplace.c).
func laplace(d *rangeDecoder, zero, decay uint32) int {
	at := d.find(1 << 15)
	lo, p := uint32(0), zero
	v := 0
	if at >= zero {
		v = 1
		lo = zero
		// Each of 16 numbers in both directions has at least 1.
		p = (1<<15-32-zero)*(1<<14-decay)>>15 + 1
		for p > 1 && at >= lo+2*p {
			p *= 2
			lo += p
			p = (p-2)*decay>>15 + 1
			v++
		}
		if p <= 1 {
			more := (at - lo) / 2
			v += int(more)
			lo += 2 * more
		}
		if at < lo+p {
			v = -v
		} else {
			lo += p
		}
	}
	d.update(lo, min(lo+p, 1<<15), 1<<15)
	return v
}

// readAdjust reads the time-frequency resolution of each band (section
// 4.3.4.5).
func readAdjust(d *rangeDecoder, start, end, lm int, transient bool, adjust *[bands]int) {
	first, next, kind := 4, 5, 0
	if transient {
		first, next, kind = 2, 4, 1
	}
	total := 8 * len(d.buf)
	sel := lm > 0 && d.tell()+first+1 <= total
	if sel {
		total--
	}
	change, any := 0, 0
	cost := first
	for i := start; i < end; i++ {
		if d.tell()+cost <= total {
			if d.bit(cost) {
				change ^= 1
			}
			any |= change
		}
		adjust[i] = change
		cost = next
	}
	table := &tfAdjust[kind][lm]
	row := &table[0]
	if sel && table[0][any] != table[1][any] && d.bit(1) {
		row = &table[1]
	}
	for i := start; i < end; i++ {
		adjust[i] = int(row[adjust[i]])
	}
}

// fillBlocks puts noise in the short blocks that are empty (section 4.3.5).
func (c *celtDecoder) fillBlocks(start, end, lm, channels int) {
	for i := start; i < end; i++ {
		width := bandEdge[i+1] - bandEdge[i]
		n := width << lm
		depth := (1 + c.alloc.pulses[i]) / n
		most := 0.5 * exp2(-0.125*float32(depth))
		for ch := range channels {
			e1, e2 := c.before[ch][i], c.older[ch][i]
			if channels == 1 {
				e1, e2 = max(e1, c.before[1][i]), max(e2, c.older[1][i])
			}
			g := 2 * exp2(-max(0, c.energy[ch][i]-min(e1, e2)))
			if lm == 3 {
				g *= math.Sqrt2
			}
			g = min(most, g) * inverseRoot(float32(n))
			x := c.shape[ch][bandEdge[i]<<lm:][:n]
			filled := false
			for k := range 1 << lm {
				if c.bands.masks[ch][i]>>k&1 != 0 {
					continue
				}
				filled = true
				for j := k; j < n; j += 1 << lm {
					if c.bands.random()&0x8000 != 0 {
						x[j] = g
					} else {
						x[j] = -g
					}
				}
			}
			if filled {
				normalize(x, 1)
			}
		}
	}
}

// synthesize turns the spectrum in c.shape into sound and adds it to out
// (section 4.3.7).
func (c *celtDecoder) synthesize(lm int, short bool, comb combFilter, out []float32) {
	n := 120 << lm
	t, blocks := &transforms()[lm], 1
	if short {
		t, blocks = &transforms()[0], 1<<lm
	}
	for ch := range c.channels {
		added := c.added[:n+overlap]
		clear(added)
		copy(added, c.overlap[ch][:])
		for b := range blocks {
			t.imdct(added[b*t.n:][:t.n+overlap], c.shape[ch][b:], blocks, &c.tmp)
		}
		copy(c.sound[ch][historySize:], added[:n])
		copy(c.overlap[ch][:], added[n:])
	}
	c.finish(lm, comb, out)
}

// finish applies the post-filter and the de-emphasis to the n new samples in
// c.sound.
func (c *celtDecoder) finish(lm int, comb combFilter, out []float32) {
	n := 120 << lm
	for ch := range c.channels {
		s := c.sound[ch][:]
		filter(s, historySize, 120, c.combOld, c.comb)
		if lm > 0 {
			filter(s, historySize+120, n-120, c.comb, comb)
		}
	}
	// The de-emphasis takes each sample from the one before, so two
	// channels go side by side and fill the time the processor would wait.
	if c.channels == 2 {
		l, r := c.sound[0][historySize:][:n], c.sound[1][historySize:][:n]
		r, out := r[:len(l)], out[:2*len(l)]
		v, w := c.last[0], c.last[1]
		for i, x := range l {
			v = x + 0.8500061035*v
			w = r[i] + 0.8500061035*w
			o := out[2*i : 2*i+2 : 2*i+2]
			o[0] += v * (1.0 / 32768)
			o[1] += w * (1.0 / 32768)
		}
		c.last[0], c.last[1] = v, w
	} else {
		v := c.last[0]
		for i, x := range c.sound[0][historySize:][:n] {
			v = x + 0.8500061035*v
			out[i] += v * (1.0 / 32768)
		}
		c.last[0] = v
	}
	for ch := range c.channels {
		s := c.sound[ch][:]
		copy(s, s[n:historySize+n])
	}
	c.combOld = c.comb
	c.comb = comb
	if lm > 0 {
		c.combOld = comb
	}
}

// filter applies the post-filter to n samples of s from at, with a change
// from the filter a to b (section 4.3.7.1).
func filter(s []float32, at, n int, a, b combFilter) {
	if a.gain == 0 && b.gain == 0 {
		return
	}
	pa, pb := max(a.period, 15), max(b.period, 15)
	ta, tb := &combGains[a.taps], &combGains[b.taps]
	a0, a1, a2 := a.gain*ta[0], a.gain*ta[1], a.gain*ta[2]
	b0, b1, b2 := b.gain*tb[0], b.gain*tb[1], b.gain*tb[2]
	w := &window()[1]
	for i := range overlap {
		f := w[i]
		x := s[at+i-pa-2:][:5]
		y := s[at+i-pb-2:][:5]
		s[at+i] += (1-f)*(a0*x[2]+a1*(x[1]+x[3])+a2*(x[0]+x[4])) +
			f*(b0*y[2]+b1*(y[1]+y[3])+b2*(y[0]+y[4]))
	}
	if b.gain == 0 {
		return
	}
	// From here the filter stays the same. past runs a period behind out.
	out := s[at+overlap : at+n]
	past := s[at+overlap-pb-2:]
	for i := range out {
		y := (*[5]float32)(past[i:])
		out[i] += b0*y[2] + b1*(y[1]+y[3]) + b2*(y[0]+y[4])
	}
}
