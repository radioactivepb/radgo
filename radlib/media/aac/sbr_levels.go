package aac

import "math"

// The codebooks of SBR: [balance][steps of 3 dB][over frequency].
var (
	levelTables [2][2][2]table
	noiseTables [2]table
)

// readLevels reads the levels of the envelopes. It returns false when they
// can't be told, since they state a difference to levels that are not known,
// or are wrong; the bits are read anyway. known says whether those of the
// last packet are.
func (c *sbrChannel) readLevels(r *bitReader, b *sbrBands, balance, known bool) bool {
	f := &c.frame
	first, step, books := 6, int16(1), &levelTables[0]
	if balance {
		first, step, books = 5, 2, &levelTables[1]
	}
	coarse := 1
	if f.fineSteps {
		first++
		coarse = 0
	}
	count := len(b.res[1]) - 1
	bad, most := false, int16(63)
	if f.fineSteps {
		most = 127
	}
	for i := range f.n {
		res := f.fine[i]
		n := len(b.res[res]) - 1
		level := f.level[i][:n]
		if f.byTime[i] {
			t := books[coarse][0]
			for j := range level {
				at := j
				if res == 0 {
					at = fineBand(j, count)
				}
				level[j] = c.lastLevel[at] + int16(r.symbol(t))*step
			}
		} else {
			t := books[coarse][1]
			v := int16(r.read(first)) * step
			level[0] = v
			for j := 1; j < n; j++ {
				v += int16(r.symbol(t)) * step
				level[j] = v
			}
			known = true
		}
		if !known {
			return c.skipLevels(r, b, i+1, books, coarse, first)
		}
		for _, v := range level {
			bad = bad || v < 0 || v > most
		}
		if res == 1 {
			copy(c.lastLevel[:], level)
			continue
		}
		at := 0
		for j, v := range level {
			for end := fineBand(j+1, count); at < end; at++ {
				c.lastLevel[at] = v
			}
		}
	}
	return !bad
}

// skipLevels reads the envelopes from i on without a use for them.
func (c *sbrChannel) skipLevels(r *bitReader, b *sbrBands, i int, books *[2][2]table, coarse, first int) bool {
	f := &c.frame
	for ; i < f.n; i++ {
		n, t := len(b.res[f.fine[i]])-1, books[coarse][0]
		if !f.byTime[i] {
			t = books[coarse][1]
			r.skip(first)
			n--
		}
		for range n {
			r.symbol(t)
		}
	}
	return false
}

// fineBand returns the first of the count fine bands in a coarse one.
func fineBand(coarse, count int) int {
	if coarse == 0 {
		return 0
	}
	return min(2*coarse-count&1, count)
}

// readNoise is readLevels for the noise.
func (c *sbrChannel) readNoise(r *bitReader, b *sbrBands, balance, known bool) bool {
	f := &c.frame
	n := len(b.noise) - 1
	known = known || !f.noiseTime[0]
	step, byTime, byFreq := int16(1), noiseTables[0], levelTables[0][1][1]
	if balance {
		step, byTime, byFreq = 2, noiseTables[1], levelTables[1][1][1]
	}
	bad := false
	for i := range f.noises {
		noise := f.noise[i][:n]
		if f.noiseTime[i] {
			for j := range noise {
				noise[j] = c.lastNoise[j] + int16(r.symbol(byTime))*step
			}
		} else {
			v := int16(r.read(5)) * step
			noise[0] = v
			for j := 1; j < n; j++ {
				v += int16(r.symbol(byFreq)) * step
				noise[j] = v
			}
		}
		for _, v := range noise {
			bad = bad || v < 0 || v > 62
		}
		copy(c.lastNoise[:], noise)
	}
	return known && !bad
}

// dequantize makes energies of the levels, and ratios of noise.
func (f *sbrFrame) dequantize(b *sbrBands) {
	steps := 1.0
	if f.fineSteps {
		steps = .5
	}
	for i := range f.n {
		for j, v := range f.level[i][:len(b.res[f.fine[i]])-1] {
			f.energy[i][j] = float32(math.Exp2(float64(v)*steps + 6))
		}
	}
	for i := range f.noises {
		for j, v := range f.noise[i][:len(b.noise)-1] {
			f.noiseRatio[i][j] = float32(math.Exp2(6 - float64(v)))
		}
	}
}

// uncouple does so for two channels of which f has the levels of both
// together and g the balance.
func (f *sbrFrame) uncouple(g *sbrFrame, b *sbrBands) {
	steps := 1.0
	if f.fineSteps {
		steps = .5
	}
	split := func(sum, pan float64) (float32, float32) {
		q := math.Exp2(pan)
		return float32(sum * q / (1 + q)), float32(sum / (1 + q))
	}
	for i := range f.n {
		for j, v := range f.level[i][:len(b.res[f.fine[i]])-1] {
			f.energy[i][j], g.energy[i][j] = split(math.Exp2(float64(v)*steps+7), float64(g.level[i][j])*steps-12)
		}
	}
	for i := range f.noises {
		for j, v := range f.noise[i][:len(b.noise)-1] {
			f.noiseRatio[i][j], g.noiseRatio[i][j] = split(math.Exp2(7-float64(v)), float64(g.noise[i][j])-12)
		}
	}
}
