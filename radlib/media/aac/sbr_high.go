package aac

import (
	"math"
	"math/bits"
)

// noiseTable is sbrNoise as numbers up to 1.
var noiseTable [512]cpx

// predict works out, for the band k of the analysis, the factors for the last
// row and the one before that tell a row best.
func (c *sbrChannel) predict(k int) (a0, a1 cpx) {
	const n = slots + moreSlots
	at := func(i int) (float64, float64) {
		v := &c.rows[i&63][k&31]
		return float64(v.Re), float64(v.Im)
	}
	// Sums of rows times rows earlier: r01 is of each with the last, r02
	// with the one before.
	var r01r, r01i, r02r, r02i, r11 float64
	pr, pi := at(1)
	qr, qi := at(0)
	for i := rowDelay; i < rowDelay+n; i++ {
		x, y := at(i)
		r11 += pr*pr + pi*pi
		r01r += x*pr + y*pi
		r01i += y*pr - x*pi
		r02r += x*qr + y*qi
		r02i += y*qr - x*qi
		qr, qi, pr, pi = pr, pi, x, y
	}
	// The same sums one row earlier: a row more at the start, one less at
	// the end.
	x0, y0 := at(0)
	x1, y1 := at(1)
	r22 := r11 - (qr*qr + qi*qi) + x0*x0 + y0*y0
	r12r := r01r - (pr*qr + pi*qi) + x1*x0 + y1*y0
	r12i := r01i - (pi*qr - pr*qi) + y1*x0 - x1*y0
	det := r11*r22 - (r12r*r12r+r12i*r12i)/(1+1e-6)
	var a1r, a1i, a0r, a0i float64
	if det > 0 {
		a1r = (r01r*r12r - r01i*r12i - r02r*r11) / det
		a1i = (r01i*r12r + r01r*r12i - r02i*r11) / det
	}
	if r11 > 0 {
		a0r = -(r01r + a1r*r12r + a1i*r12i) / r11
		a0i = -(r01i + a1i*r12r - a1r*r12i) / r11
	}
	// Not finite counts as too large.
	if !(a0r*a0r+a0i*a0i < 16) || !(a1r*a1r+a1i*a1i < 16) {
		return cpx{}, cpx{}
	}
	return cpx{Re: float32(a0r), Im: float32(a0i)}, cpx{Re: float32(a1r), Im: float32(a1i)}
}

// setChirp sets how much of the tones in the copied bands is taken away.
func (c *sbrChannel) setChirp(bands int) {
	for i := range bands {
		now, last := c.frame.filter[i], c.lastFilter[i]
		v := [...]float32{0, .75, .9, .98}[now&3]
		if now+last == 1 {
			v = .6
		}
		if old := c.chirp[i]; v < old {
			v = .75*v + .25*old
		} else {
			v = .90625*v + .09375*old
		}
		if v < .015625 {
			v = 0
		}
		c.chirp[i] = min(v, .99609375)
		c.lastFilter[i] = now
	}
}

// copyUp makes the high band of the rows from to end out of the low one.
func (c *sbrChannel) copyUp(b *sbrBands, from, end int) {
	for i := from; i < end; i++ {
		clear(c.high[i][:])
	}
	for _, p := range b.patches {
		for k := range p.n {
			src, dst := p.from+k, p.to+k
			chirp := c.chirp[b.hf[dst&63]]
			if chirp == 0 {
				for i := from; i < end; i++ {
					c.high[i][dst&63] = c.rows[i+rowDelay][src&31]
				}
				continue
			}
			a0, a1 := c.predict(src)
			a0.Re, a0.Im = a0.Re*chirp, a0.Im*chirp
			chirp *= chirp
			a1.Re, a1.Im = a1.Re*chirp, a1.Im*chirp
			y, z := c.rows[from+rowDelay-1][src&31], c.rows[from+rowDelay-2][src&31]
			for i := from; i < end; i++ {
				x := c.rows[i+rowDelay][src&31]
				c.high[i][dst&63] = cpx{
					Re: x.Re + (a0.Re*y.Re - a0.Im*y.Im) + (a1.Re*z.Re - a1.Im*z.Im),
					Im: x.Im + (a0.Re*y.Im + a0.Im*y.Re) + (a1.Re*z.Im + a1.Im*z.Re),
				}
				y, z = x, y
			}
		}
	}
}

// smoothing are the weights of the gains of the last four rows and the one at
// hand.
var smoothing = [5]float32{.03183050093751, .11516383427084, .21816949906249, .30150283239582, 1. / 3}

// limitGains are what the limiter lets a gain be, times the mean one.
var limitGains = [4]float64{.70795, 1, 1.41254, 1e10}

// gains are what the rows of an envelope are changed by.
type gains struct {
	gain, noise, sine [64]float32
	hasSine           bool
}

// adjust sets the level of the high band to that of the packet, and adds
// noise and sines. noiseAt is where in the table of noise the packet begins.
func (c *sbrChannel) adjust(h *sbrHeader, b *sbrBands, noiseAt int) {
	f := &c.frame
	var sines uint64
	fine := b.res[1]
	for s := f.sines; s != 0; s &= s - 1 {
		if j := bits.TrailingZeros64(s); j+1 < len(fine) {
			sines |= 1 << ((fine[j] + fine[j+1]) / 2)
		}
	}
	was := c.sines
	c.sines = sines
	noiseBand := 0
	var g gains
	for i := range f.n {
		if noiseBand+1 < f.noises && f.at[i] >= f.noiseAt[noiseBand+1] {
			noiseBand++
		}
		// Around a transient there is no noise.
		dry := i == f.transient || i == 0 && c.ended
		on := sines
		if i < f.transient {
			on &= was
		}
		from, end := 2*f.at[i], 2*f.at[i+1]
		c.gains(&g, h, b, i, noiseBand, on, dry, from, end)
		if c.fresh {
			for j := range c.smoothed {
				c.smoothed[j], c.noises[j] = g.gain, g.noise
			}
			c.fresh = false
		}
		c.apply(&g, b, from, end, h.smooth && !dry, dry, noiseAt)
	}
	c.ended = f.transient == f.n
}

func (c *sbrChannel) gains(g *gains, h *sbrHeader, b *sbrBands, i, noise int, on uint64, dry bool, from, end int) {
	f := &c.frame
	borders := b.res[f.fine[i]]
	var est, ref [64]float32
	for l := from; l < end; l++ {
		row := &c.high[l]
		for k := b.low; k < b.high; k++ {
			v := row[k&63]
			est[k&63] += v.Re*v.Re + v.Im*v.Im
		}
	}
	mean := 1 / float32(end-from)
	g.hasSine = on != 0
	for j := range len(borders) - 1 {
		lo, hi := borders[j], borders[j+1]
		if h.interpolate {
			for k := lo; k < hi; k++ {
				est[k&63] *= mean
			}
		} else {
			sum := float32(0)
			for k := lo; k < hi; k++ {
				sum += est[k&63]
			}
			sum *= mean / float32(hi-lo)
			for k := lo; k < hi; k++ {
				est[k&63] = sum
			}
		}
		e := f.energy[i][j]
		inBand := on>>lo&(1<<(hi-lo)-1) != 0
		for k := lo; k < hi; k++ {
			k := k & 63
			q := f.noiseRatio[noise][b.hf[k]]
			part := e / (1 + q)
			ref[k] = e
			g.sine[k] = 0
			switch {
			case inBand:
				g.gain[k] = sqrt(part * q / (1 + est[k]))
				if on>>k&1 != 0 {
					g.sine[k] = sqrt(part)
				}
			case dry:
				g.gain[k] = sqrt(e / (1 + est[k]))
			default:
				g.gain[k] = sqrt(part / (1 + est[k]))
			}
			g.noise[k] = sqrt(part * q)
		}
	}
	limits := b.limits[h.limiterBands]
	for j := range len(limits) - 1 {
		lo, hi := limits[j], min(limits[j+1], 64)
		var sumRef, sumEst float64
		for k := lo; k < hi; k++ {
			sumRef += float64(ref[k])
			sumEst += float64(est[k])
		}
		most := float32(1e5)
		if sumEst > 0 {
			most = float32(min(math.Sqrt(sumRef/sumEst)*limitGains[h.limiterGa], 1e5))
		}
		sum := 0.0
		for k := lo; k < hi; k++ {
			if g.gain[k] > most {
				g.noise[k] *= most / g.gain[k]
				g.gain[k] = most
			}
			sum += float64(est[k]) * float64(g.gain[k]) * float64(g.gain[k])
			if g.sine[k] != 0 {
				sum += float64(g.sine[k]) * float64(g.sine[k])
			} else if !dry {
				sum += float64(g.noise[k]) * float64(g.noise[k])
			}
		}
		boost := float32(1.584893192)
		if sum > 0 {
			boost = float32(min(math.Sqrt(sumRef/sum), 1.584893192))
		}
		for k := lo; k < hi; k++ {
			g.gain[k] *= boost
			g.noise[k] *= boost
			g.sine[k] *= boost
		}
	}
}

func sqrt(x float32) float32 { return float32(math.Sqrt(float64(x))) }

// apply changes the rows from to end.
func (c *sbrChannel) apply(g *gains, b *sbrBands, from, end int, smooth, dry bool, noiseAt int) {
	lo, hi := b.low, min(b.high, 64)
	width := hi - lo
	for l := from; l < end; l++ {
		row := &c.high[l]
		gain, noise := &g.gain, &g.noise
		if smooth {
			var s, n [64]float32
			// The last four rows, the oldest first.
			for j, w := range smoothing[:4] {
				a, b := &c.smoothed[(l+j)&3], &c.noises[(l+j)&3]
				for k := lo; k < hi; k++ {
					s[k&63] += w * a[k&63]
					n[k&63] += w * b[k&63]
				}
			}
			w := smoothing[4]
			for k := lo; k < hi; k++ {
				s[k&63] += w * g.gain[k&63]
				n[k&63] += w * g.noise[k&63]
			}
			gain, noise = &s, &n
		}
		c.smoothed[l&3], c.noises[l&3] = g.gain, g.noise
		at := noiseAt + l*width + 1 - lo
		if dry {
			for k := lo; k < hi; k++ {
				v := &row[k&63]
				v.Re *= gain[k&63]
				v.Im *= gain[k&63]
			}
		} else {
			for k := lo; k < hi; k++ {
				v := &row[k&63]
				n := float32(0)
				if g.sine[k&63] == 0 {
					n = noise[k&63]
				}
				r := noiseTable[(at+k)&511]
				v.Re = v.Re*gain[k&63] + r.Re*n
				v.Im = v.Im*gain[k&63] + r.Im*n
			}
		}
		if !g.hasSine {
			continue
		}
		// The sines go a quarter round with every row, and since rows have
		// a number that is a multiple of four from packet to packet, l says
		// how far.
		for k := lo; k < hi; k++ {
			v, s := &row[k&63], g.sine[k&63]
			if l&2 != 0 {
				s = -s
			}
			if l&1 == 0 {
				v.Re += s
			} else if k&1 == 0 {
				v.Im += s
			} else {
				v.Im -= s
			}
		}
	}
}

// process makes the rows of the output out of the core's samples.
func (c *sbrChannel) process(core []float32, e *sbrElement, noiseAt int) {
	copy(c.in[:288], c.in[1024:])
	copy(c.in[288:], core)
	copy(c.rows[:oldRows], c.rows[slots:])
	analyze(c.rows[oldRows:], &c.in)
	copy(c.high[:moreSlots], c.high[slots:])
	first := 0 // the row where this packet's high band begins
	low, top := 32, 32
	if e != nil && e.present {
		b, f := &e.bands, &c.frame
		// Where the last packet had its high band there is nothing yet to
		// go by.
		if c.low < b.low {
			for l := range c.rows[:oldRows] {
				clear(c.rows[l][c.low:])
			}
		}
		first = 2 * f.at[0]
		end := 2 * f.at[f.n]
		c.setChirp(len(b.noise) - 1)
		c.copyUp(b, first, end)
		c.adjust(&e.header, b, noiseAt)
		low, top = b.low, b.high
	} else {
		c.ended, c.fresh, c.sines = false, true, 0
	}
	for l := range c.out {
		lo, hi := low, top
		if l < first {
			lo, hi = c.low, c.top
		}
		row := &c.out[l]
		copy(row[:lo], c.rows[l+rowDelay][:lo])
		copy(row[lo:hi], c.high[l][lo:hi])
		clear(row[hi:])
	}
	c.low, c.top = low, top
}
