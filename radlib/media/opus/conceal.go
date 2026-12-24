package opus

import "math"

// The RFC leaves open how lost frames are filled in (section 4.4). Both
// layers go on with the last pitch period and fade out; without a period they
// go on with noise of the same sound color.

func rms(x []int32) float32 {
	sum := 0.0
	for _, v := range x {
		sum += float64(v) * float64(v)
	}
	return float32(math.Sqrt(sum / float64(len(x))))
}

// conceal makes up n samples at the internal rate, at most 320.
func (s *silkDecoder) conceal(n int, both bool, emit func(left, right []int16)) {
	both = both && s.stereo
	s.ch[0].conceal(n, s.khz)
	copy(s.pcm[0][2:], s.ch[0].out[silkMaxLag-n:silkMaxLag])
	if both {
		clear(s.pcm[1][2:])
		if s.ch[1].ready {
			s.ch[1].conceal(n, s.khz)
			copy(s.pcm[1][2:], s.ch[1].out[silkMaxLag-n:silkMaxLag])
		}
	}
	s.unmix(n, s.weights, both, emit)
}

func (c *silkChannel) conceal(total, khz int) {
	c.lost = true
	c.index = 10 // no limit for the next gain, as in appendix A
	order := 10
	if khz == 16 {
		order = 16
	}
	h := &c.hide
	// A filter that is a little less sharp does not whistle.
	a := c.filters[1][:order]
	for k, g := 0, 0.99; k < order; k, g = k+1, g*0.99 {
		a[k] = int32(math.Round(float64(a[k]) * g))
	}
	loss := 0.7 // in 20 ms
	noise := h.level
	lag := 0
	if h.voiced {
		loss = 0.85
		noise *= 0.1
		lag = h.lag
		// Some sound may be louder with each period at some frequencies,
		// which is only right for a short time.
		sum, most := int32(0), int32(0)
		for _, t := range h.taps {
			sum += t
			most += max(t, -t)
		}
		if sum < 1600 {
			h.taps = [5]int32{2: 11469} // 0.7
		} else if want := min(max(sum, 11469), sum*15565/most); want != sum { // up to 0.95
			for k, t := range h.taps {
				h.taps[k] = t * want / sum
			}
		}
	}
	copy(c.syn[:16], c.lpc[:])
	if lag > 0 {
		c.whiten(0, lag, a, invert(c.gain))
	}
	for at := 0; at < total; {
		n := min(total-at, 5*khz)
		step := float32(math.Pow(loss, float64(n)/float64(20*khz)))
		h.fade *= step
		for i := range n {
			h.seed = 196314165*h.seed + 907633515
			c.exc[at+i] = int32(noise * h.fade * float32(int32(h.seed)) / (1 << 31) * 1.73)
		}
		taps := h.taps
		for k, t := range taps {
			taps[k] = int32(float32(t) * step)
		}
		c.filter(at, n, lag, a, &taps)
		at += n
	}
	c.keep(total)
}

// conceal makes up a frame of 120<<lm samples and adds it to out.
func (c *celtDecoder) conceal(lm, start, end int, out []float32) {
	c.lost++
	c.doubt = 1
	if start > 0 || c.lost > 5 {
		c.concealNoise(lm, start, end, out)
		return
	}
	n := 120 << lm
	if c.lost == 1 {
		c.period = c.findPeriod()
	}
	w := &window()[0]
	fade := float32(math.Pow(0.8, float64(n)/960))
	if c.lost == 1 {
		fade = 1
	}
	step := float32(math.Pow(float64(fade), 1/float64(n)))
	var tail [overlap]float32
	for ch := range c.channels {
		s := c.sound[ch][:]
		g := float32(1)
		for i := range n {
			g *= step
			s[historySize+i] = g * s[historySize+i-c.period]
		}
		// What the next frame overlaps with, folded as the MDCT does.
		for i := range tail {
			from := historySize + n + i
			for from >= historySize+n {
				from -= c.period
			}
			tail[i] = s[from] * w[overlap-1-i]
		}
		for i := range tail {
			c.overlap[ch][i] = (tail[i] + tail[overlap-1-i]) * w[overlap-1-i]
		}
	}
	c.comb, c.combOld = combFilter{}, combFilter{}
	c.finish(lm, combFilter{}, out)
}

// concealNoise goes on with noise that has the energy of the last frame.
func (c *celtDecoder) concealNoise(lm, start, end int, out []float32) {
	n := 120 << lm
	for ch := range c.channels {
		s := c.shape[ch][:n]
		clear(s)
		for i := start; i < end; i++ {
			x := s[bandEdge[i]<<lm : bandEdge[i+1]<<lm]
			for j := range x {
				c.seed = 1664525*c.seed + 1013904223
				x[j] = float32(int32(c.seed) >> 20)
			}
			e := &c.energy[ch][i]
			*e = max(*e-0.25*float32(n)/960, silent)
			normalize(x, amplitude(*e, i))
		}
	}
	c.synthesize(lm, false, combFilter{}, out)
}

// findPeriod returns after how many samples the last sound repeats best.
func (c *celtDecoder) findPeriod() int {
	// Search at 12 kHz first, then around the result.
	const (
		most  = 1024
		least = 96
	)
	var low [historySize / 4]float32
	for ch := range c.channels {
		for i := range low {
			s := c.sound[ch][4*i:][:4]
			low[i] += s[0] + s[1] + s[2] + s[3]
		}
	}
	best := 4 * bestPeriod(low[:], least/4, most/4)
	sum := c.sound[0][:historySize]
	return bestPeriod(sum, max(best-4, least), min(best+4, most))
}

func bestPeriod(x []float32, least, most int) int {
	n := len(x) / 2
	now := x[len(x)-n:]
	best, at := float32(-1), least
	for p := least; p <= most; p++ {
		then := x[len(x)-n-p:][:n]
		var xy, yy float32
		for i, v := range then {
			xy += v * now[i]
			yy += v * v
		}
		if xy <= 0 {
			continue
		}
		if q := xy * xy / (yy + 1); q > best {
			best, at = q, p
		}
	}
	return at
}
