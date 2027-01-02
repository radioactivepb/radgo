package speex

import "math"

// Wideband (16 kHz) and ultra-wideband (32 kHz) split the band in two. The
// low half is coded as a signal of its own, by the layer below, and the high
// half by a filter of order 8 and an excitation that is either folded from
// the low band's or coded.
const highOrder = 8

type highMode struct {
	innovation *book // nil: folded from the low band
	double     bool
}

var (
	highFolded = &highMode{}
	highModes  = [8]*highMode{
		1: highFolded,
		2: {innovation: &book{10, 4, 5, false, highExc10x32[:]}},
		3: {innovation: &book{8, 5, 7, true, highExc8x128[:]}},
		4: {innovation: &book{8, 5, 7, true, highExc8x128[:]}, double: true},
	}
	// Ultra-wideband codes its highest band by folding only.
	topModes = [8]*highMode{1: highFolded}
)

var stochasticGains = [16]float32{
	0.97979, 1.28384, 1.68223, 2.20426, 2.88829, 3.78458, 4.95900, 6.49787,
	8.51428, 11.15642, 14.61846, 19.15484, 25.09895, 32.88761, 43.09325, 56.46588,
}

// lower is what a layer asks of the one below it.
type lower interface {
	decode(b *bitReader, out []float32) result
	// gains and levels are those of the subframes of the last frame.
	gains(*[4]float32)
	levels(*[4]float32)
	quiet() bool // the encoder stopped sending
	setInnovation([]float32)
}

func (d *narrow) gains(out *[4]float32)     { *out = d.piGain }
func (d *narrow) levels(out *[4]float32)    { d.excitationLevels(out) }
func (d *narrow) quiet() bool               { return d.dtx }
func (d *narrow) setInnovation(s []float32) { d.innovation = s }

type wide struct {
	low     lower
	frame   int // samples of each half
	modes   *[8]*highMode
	folding float32

	oldLSP     [highOrder]float32
	lpc        [highOrder]float32
	mem        [highOrder]float32
	g0, g1     [64]float32
	exc        [maxBand / 4]float32 // of the subframe before
	piGain     [4]float32
	excLevel   [4]float32
	lastEnergy float32
	first      bool
	mode       int
	seed       uint32

	innovation []float32
}

func (d *wide) gains(out *[4]float32)     { *out = d.piGain }
func (d *wide) levels(out *[4]float32)    { *out = d.excLevel }
func (d *wide) quiet() bool               { return d.low.quiet() }
func (d *wide) setInnovation(s []float32) { d.innovation = s }

// newWide makes the 16 kHz layer.
func newWide(enhancing bool, st *stereo) *wide {
	low := newNarrow(enhancing, true)
	low.stereo = st
	return &wide{low: low, frame: nbFrame, modes: &highModes, folding: 0.9, first: true, mode: 3, seed: 1000}
}

// newUltraWide makes the 32 kHz layer over a wideband one.
func newUltraWide(enhancing bool, st *stereo) *wide {
	return &wide{low: newWide(enhancing, st), frame: 2 * nbFrame, modes: &topModes, folding: 0.7, first: true, mode: 1, seed: 1000}
}

// decode reads a frame and writes twice d.frame samples to out.
func (d *wide) decode(b *bitReader, out []float32) result {
	n := d.frame
	out = out[:2*n]
	low, high := out[:n], out[n:]
	// The layer below leaves its fixed excitation where the high band will be
	// made from it.
	clear(high)
	d.low.setInnovation(high)
	if r := d.low.decode(b, low); r != frameOK {
		return r
	}

	d.mode = 0
	if b.remaining() > 0 && b.peek() != 0 {
		b.get(1)
		d.mode = b.get(3)
	}
	sm := d.modes[d.mode]
	if sm == nil && d.mode != 0 {
		return frameCorrupt
	}
	if sm == nil {
		// Only the low band was sent.
		if d.low.quiet() {
			for i := range high {
				high[i] = noise(d.lastEnergy, &d.seed)
			}
		} else {
			for i := range high {
				high[i] = 1e-15
			}
		}
		d.first = true
		synthesis(high, d.lpc[:], high, d.mem[:])
		synthesizeBands(low, high, out, &d.g0, &d.g1)
		return frameOK
	}

	var lowGain, lowLevel [4]float32
	d.low.gains(&lowGain)
	d.low.levels(&lowLevel)

	var lsp [highOrder]float32
	for i := range lsp {
		lsp[i] = float32(.3125*float64(i) + .75)
	}
	for _, t := range [2]struct {
		shapes []int8
		scale  float64
	}{{highLSP1[:], 0.0039062}, {highLSP2[:], 0.0019531}} {
		id := b.get(6)
		for i := range lsp {
			lsp[i] = float32(float64(lsp[i]) + float64(t.scale*float64(t.shapes[id*highOrder+i])))
		}
	}
	if d.first {
		d.oldLSP = lsp
	}

	sub := n / 4
	var between, ak [highOrder]float32
	var exc, exc2 [maxBand / 4]float32
	var sum float32
	for s := range 4 {
		sp := high[s*sub:][:sub]
		interpolate(d.oldLSP[:], lsp[:], between[:], s, 4, .05)
		lspToLPC(between[:], ak[:])

		// How the two halves' filters compare where they meet.
		pi, rh := float32(1), float32(1)
		for i := 0; i < highOrder; i += 2 {
			rh += ak[i+1] - ak[i]
			pi += ak[i] + ak[i+1]
		}
		d.piGain[s] = pi
		ratio := float32((float64(lowGain[s]) + .01) / (float64(rh) + .01))

		cur := exc[:sub]
		clear(cur)
		if sm.innovation == nil {
			g := float32(math.Exp(float64(.125 * float32(b.get(5)-10))))
			g /= ratio
			// sp still holds the low band's fixed excitation.
			for i := 0; i < sub; i += 2 {
				cur[i] = float32(d.folding*sp[i]) * g
				cur[i+1] = -(float32(d.folding*sp[i+1]) * g)
			}
		} else {
			gc := float32(0.87360 * float64(stochasticGains[b.get(4)]))
			if sub == 80 {
				gc = 1.4142 * gc
			}
			scale := float32(gc*lowLevel[s]) / ratio
			readExcitation(b, sm.innovation, cur)
			for i := range cur {
				cur[i] = scale * cur[i]
			}
			if sm.double {
				second := exc2[:sub]
				clear(second)
				readExcitation(b, sm.innovation, second)
				half := 0.4 * scale
				for i, v := range second {
					cur[i] += float32(half * v)
				}
			}
		}
		if d.innovation != nil {
			// For the band above: every second sample.
			to := d.innovation[2*s*sub:][:2*sub]
			clear(to)
			for i, v := range cur {
				to[2*i] = v
			}
		}

		// The output lags a subframe behind.
		synthesis(d.exc[:sub], d.lpc[:], sp, d.mem[:])
		copy(d.exc[:], cur)
		d.lpc = ak
		d.excLevel[s] = rms(d.exc[:sub])
		sum += float32(d.excLevel[s]*d.excLevel[s]) / 4
	}
	d.lastEnergy = sqrt32(sum)
	synthesizeBands(low, high, out, &d.g0, &d.g1)
	d.oldLSP = lsp
	d.first = false
	return frameOK
}
