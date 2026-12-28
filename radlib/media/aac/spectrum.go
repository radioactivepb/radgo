package aac

import (
	"math"
	"math/bits"
)

// scaleOffset is the place in quarter of a scale factor of 0: a factor of 100
// means 1, and the scale of the transform and of 16-bit samples is 2^-25.
// Short blocks have shortOffset more, since their transform is an eighth as
// long.
const (
	scaleOffset = 256 - 100 - 100
	noiseOffset = 256 - 100
	shortOffset = 12
)

// readSpectrum reads spectral_data and sets coef. The blocks of a group are
// interleaved, band by band.
func (c *channel) readSpectrum(d *decoder, r *bitReader) {
	clear(c.coef[:])
	offset, start := 0, 0
	if c.block == shortBlock {
		offset = shortOffset
	}
	for g := range c.n {
		blocks := int(c.groups[g])
		for b := range c.bands {
			i := g*c.bands + b
			book := int(c.book[i])
			if book == bookZero || book >= bookIntensity-1 {
				continue
			}
			from, to := int(c.table[b]), int(c.table[b+1])
			for w := range blocks {
				x := c.coef[start+w*128+from : start+w*128+to]
				switch {
				case book == bookNoise:
					d.noise(x, quarter[int(c.scale[i])+noiseOffset+offset])
				case book <= 2:
					readSigned4(r, spectrumTables[book], x, quarter[int(c.scale[i])+scaleOffset+offset])
				case book <= 4:
					readFours(r, spectrumTables[book], x, quarter[int(c.scale[i])+scaleOffset+offset])
				case book <= 6:
					readSigned2(r, spectrumTables[book], x, quarter[int(c.scale[i])+scaleOffset+offset])
				case book <= 10:
					readPairs(r, spectrumTables[book], x, quarter[int(c.scale[i])+scaleOffset+offset])
				default:
					readEscapes(r, spectrumTables[book], x, quarter[int(c.scale[i])+scaleOffset+offset])
				}
			}
		}
		start += blocks * 128
	}
}

// The readers of one band. The number of values is a multiple of four.

func readSigned4(r *bitReader, t table, x []float32, scale float32) {
	of := [4]float32{-scale, 0, scale}
	for ; len(x) >= 4; x = x[4:] {
		e := t.find(r.word())
		r.pos += int(e & (further - 1))
		x[0], x[1], x[2], x[3] = of[e>>8&3], of[e>>10&3], of[e>>12&3], of[e>>14&3]
	}
}

func readFours(r *bitReader, t table, x []float32, scale float32) {
	of := [4]uint32{0, math.Float32bits(scale), math.Float32bits(scale * power[2])}
	for ; len(x) >= 4; x = x[4:] {
		w := r.word()
		e := t.find(w)
		n := e & (further - 1)
		w <<= n
		r.pos += int(n + e>>24)
		for i := range 4 {
			m := of[e>>(8+2*i)&3]
			// A sign follows for each that is not 0.
			set := min(m, 1)
			x[i&3] = math.Float32frombits(m | uint32(w>>63)<<31&-set)
			w <<= set
		}
	}
}

func readSigned2(r *bitReader, t table, x []float32, scale float32) {
	var of [16]float32
	for i := 1; i <= 4; i++ {
		of[4+i], of[4-i] = power[i]*scale, -power[i]*scale
	}
	for ; len(x) >= 2; x = x[2:] {
		e := t.find(r.word())
		r.pos += int(e & (further - 1))
		x[0], x[1] = of[e>>8&15], of[e>>16&15]
	}
}

func readPairs(r *bitReader, t table, x []float32, scale float32) {
	small := (*[16]float32)(power[:16])
	for ; len(x) >= 2; x = x[2:] {
		w := r.word()
		e := t.find(w)
		n := e & (further - 1)
		w <<= n
		r.pos += int(n + e>>24)
		a, b := math.Float32bits(small[e>>8&15]*scale), math.Float32bits(small[e>>16&15]*scale)
		set := min(e>>8&15, 1)
		x[0] = math.Float32frombits(a | uint32(w>>63)<<31&-set)
		w <<= set
		x[1] = math.Float32frombits(b | uint32(w>>63)<<31&-min(e>>16&15, 1))
	}
}

func readEscapes(r *bitReader, t table, x []float32, scale float32) {
	small := (*[32]float32)(power[:32])
	for ; len(x) >= 2; x = x[2:] {
		w := r.word()
		e := t.find(w)
		n := e & (further - 1)
		w <<= n
		used := n + e>>24
		p, q := e>>8&31, e>>16&31
		set := min(p, 1)
		signA := uint32(w>>63) << 31 & -set
		w <<= set
		set = min(q, 1)
		signB := uint32(w>>63) << 31 & -set
		w <<= set
		a, b := small[p], small[q]
		if p == 16 {
			var k uint32
			a, k = escape(w)
			w <<= k
			used += k
		}
		if q == 16 {
			var k uint32
			b, k = escape(w)
			used += k
		}
		r.pos += int(used)
		x[0] = math.Float32frombits(math.Float32bits(a*scale) | signA)
		x[1] = math.Float32frombits(math.Float32bits(b*scale) | signB)
	}
}

// escape reads a number from 16 on: ones, a zero and four bits more than
// there are ones. It returns its power and how many bits it took.
func escape(w uint64) (float32, uint32) {
	ones := min(uint32(bits.LeadingZeros64(^w)), 8) // more is damage
	w <<= ones + 1
	n := ones + 4
	return power[1<<n|w>>(64-n)], ones + 1 + n
}

// noise fills x with noise of an energy of scale^2.
func (d *decoder) noise(x []float32, scale float32) {
	seed, energy := d.seed, float32(0)
	for i := range x {
		seed = seed*1664525 + 1013904223
		v := float32(int32(seed)) * (1. / (1 << 31))
		x[i] = v
		energy += v * v
	}
	d.seed = seed
	if energy > 0 {
		scale /= float32(math.Sqrt(float64(energy)))
	}
	for i := range x {
		x[i] *= scale
	}
}

// stereo undoes what a pair of channels has in common. used says for each
// band whether its channels are middle and side; invert whether that turns
// the sign of intensity stereo around.
func stereo(l, r *channel, used *[maxBands]bool, any, invert bool) {
	start := 0
	for g := range r.n {
		blocks := int(r.groups[g])
		for b := range r.bands {
			i := g*r.bands + b
			from, to := int(r.table[b]), int(r.table[b+1])
			book := r.book[i]
			same, factor := false, float32(0)
			switch {
			case book >= bookIntensity-1:
				same = true
				factor = quarter[256-int(r.scale[i])]
				if (book != bookIntensity) != (invert && used[i]) {
					factor = -factor
				}
			case !any || !used[i]:
				continue
			case book == bookNoise:
				if l.book[i] != bookNoise {
					continue
				}
				same = true // the noise of both is the same
				factor = quarter[256+int(r.scale[i])-int(l.scale[i])]
			case l.book[i] >= bookNoise:
				continue
			}
			for w := range blocks {
				at := start + w*128
				x, y := l.coef[at+from:at+to], r.coef[at+from:at+to]
				y = y[:len(x)]
				if same {
					for k, v := range x {
						y[k] = v * factor
					}
					continue
				}
				for k, m := range x {
					s := y[k]
					x[k], y[k] = m+s, m-s
				}
			}
		}
		start += blocks * 128
	}
}
