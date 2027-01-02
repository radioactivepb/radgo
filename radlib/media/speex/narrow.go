package speex

import "math"

// Narrowband CELP: 20 ms frames of 160 samples at 8 kHz in four subframes.
const (
	maxOrder   = 10
	nbOrder    = 10
	nbFrame    = 160
	nbSub      = 40
	pitchStart = 17
	pitchEnd   = 144
	// The excitation buffer holds two periods of the longest pitch before the
	// frame, and six samples after it, which stay zero.
	excBefore = 2*pitchEnd + nbSub + 6
	excSize   = excBefore + nbFrame + 6
)

// The kinds of quantizer for the line spectral frequencies.
const (
	lspNarrow = iota // 30 bits
	lspLow           // 18 bits
)

// book is a codebook of the fixed excitation: count pieces of size samples,
// each chosen with bits bits, and a sign bit if signed.
type book struct {
	size, count, bits int
	signed            bool
	shapes            []int8
}

// pitchBook is the quantizer of the three-tap pitch predictor.
type pitchBook struct {
	gains               []int8
	gainBits, pitchBits int
}

type submode struct {
	openPitch   int  // -1: none; else the reach around the open-loop pitch
	forcedGain  bool // a pitch gain for the frame, and no pitch per subframe
	subGainBits int  // of the gain correction of a subframe
	double      bool // two innovations are added
	lsp         int
	pitch       *pitchBook // nil with forcedGain
	innovation  *book      // nil: noise
	enhancement float32
}

var (
	pitchNB      = &pitchBook{gainBookNB[:], 7, 7}
	pitchVeryLow = &pitchBook{gainBookLBR[:], 5, 0}
	pitchLow     = &pitchBook{gainBookLBR[:], 5, 7}
)

// nbModes are the narrowband modes 1 to 8; 0 sends nothing.
var nbModes = [9]*submode{
	// 2,150 bit/s: noise with a pitch, for background sound.
	1: {openPitch: 0, forcedGain: true, lsp: lspLow, enhancement: -1},
	// 5,950 bit/s.
	2: {openPitch: 0, lsp: lspLow, pitch: pitchVeryLow, innovation: &book{10, 4, 4, false, exc10x16[:]}, enhancement: .6},
	// 8,000 bit/s.
	3: {openPitch: -1, subGainBits: 1, lsp: lspLow, pitch: pitchLow, innovation: &book{10, 4, 5, false, exc10x32[:]}, enhancement: .55},
	// 11,000 bit/s.
	4: {openPitch: -1, subGainBits: 1, lsp: lspLow, pitch: pitchLow, innovation: &book{8, 5, 7, false, exc8x128[:]}, enhancement: .45},
	// 15,000 bit/s.
	5: {openPitch: -1, subGainBits: 3, lsp: lspNarrow, pitch: pitchNB, innovation: &book{5, 8, 6, false, exc5x64[:]}, enhancement: .25},
	// 18,200 bit/s.
	6: {openPitch: -1, subGainBits: 3, lsp: lspNarrow, pitch: pitchNB, innovation: &book{5, 8, 8, false, exc5x256[:]}, enhancement: .15},
	// 24,600 bit/s.
	7: {openPitch: -1, subGainBits: 3, double: true, lsp: lspNarrow, pitch: pitchNB, innovation: &book{5, 8, 6, false, exc5x64[:]}, enhancement: .05},
	// 3,950 bit/s.
	8: {openPitch: 0, forcedGain: true, lsp: lspLow, innovation: &book{20, 2, 5, false, exc20x32[:]}, enhancement: .5},
}

var (
	gainCorrection1 = [2]float32{0.70469, 1.05127}
	gainCorrection3 = [8]float32{0.061130, 0.163546, 0.310413, 0.428220, 0.555887, 0.719055, 0.938694, 1.326874}
)

// Results of decoding a frame.
type result int

const (
	frameOK      result = iota
	frameEnd            // the packet holds no further frame
	frameCorrupt        // the bits are not Speex
)

type narrow struct {
	excBuf     [excSize]float32
	oldLSP     [nbOrder]float32
	lpc        [nbOrder]float32 // of the subframe before
	mem        [nbOrder]float32
	memHP      [2]float32
	piGain     [4]float32
	first      bool
	mode       int
	enhancing  bool
	inWideband bool
	dtx        bool
	seed       uint32

	// Of the 2,150 bit/s mode.
	vocM1, vocM2, vocMean float32
	vocOffset             int

	// innovation, when not nil, gets the fixed excitation of the frame, for
	// the high band of wideband.
	innovation []float32
	stereo     *stereo // nil for mono
}

func newNarrow(enhancing, inWideband bool) *narrow {
	return &narrow{first: true, mode: 5, enhancing: enhancing, inWideband: inWideband, seed: 1000}
}

func readLSP(b *bitReader, kind int, lsp []float32) {
	for i := range lsp {
		lsp[i] = float32(.25*float64(i) + .25)
	}
	add := func(book []int8, from, n int, scale float64) {
		id := b.get(6)
		for i := range n {
			lsp[from+i] = float32(float64(lsp[from+i]) + float64(scale*float64(book[id*n+i])))
		}
	}
	const div256, div512, div1024 = 0.0039062, 0.0019531, 0.00097656
	add(lspNB[:], 0, 10, div256)
	add(lspLow1[:], 0, 5, div512)
	if kind == lspLow {
		add(lspHigh1[:], 5, 5, div512)
		return
	}
	add(lspLow2[:], 0, 5, div1024)
	add(lspHigh1[:], 5, 5, div512)
	add(lspHigh2[:], 5, 5, div1024)
}

// readExcitation adds the shapes that the bits choose to exc.
func readExcitation(b *bitReader, bk *book, exc []float32) {
	var ind, sign [8]int
	for i := range bk.count {
		if bk.signed {
			sign[i] = b.get(1)
		}
		ind[i] = b.get(bk.bits)
	}
	for i := range bk.count {
		s := 0.03125
		if sign[i] != 0 {
			s = -s
		}
		shape := bk.shapes[ind[i]*bk.size:][:bk.size]
		for j, v := range shape {
			exc[i*bk.size+j] = float32(float64(exc[i*bk.size+j]) + float64(s*float64(v)))
		}
	}
}

// header reads up to the mode of the next narrowband frame, passing over
// requests and wideband parts.
func (d *narrow) header(b *bitReader) result {
	skipHigh := func() bool {
		sizes := [5]int{0, 36, 112, 192, 352}
		mode := b.get(3)
		if mode < 1 || mode >= len(sizes) {
			return mode == 0 // an empty layer is its 4 bits
		}
		b.skip(sizes[mode] - 4)
		return true
	}
	for {
		if b.remaining() < 5 {
			return frameEnd
		}
		if b.get(1) != 0 {
			// The high band of a wideband frame, or of both higher bands.
			if !skipHigh() {
				return frameCorrupt
			}
			if b.remaining() < 5 {
				return frameEnd
			}
			if b.get(1) != 0 {
				if !skipHigh() || b.get(1) != 0 {
					return frameCorrupt
				}
			}
		}
		if b.remaining() < 4 {
			return frameEnd
		}
		switch m := b.get(4); {
		case m == 15:
			return frameEnd
		case m == 14:
			d.request(b)
		case m == 13:
			size := b.get(4)
			b.skip(5 + 8*size)
		case m > 8:
			return frameCorrupt
		default:
			d.mode = m
			return frameOK
		}
	}
}

// request reads a request that is sent along with the sound. Only the one
// for stereo matters to a decoder.
func (d *narrow) request(b *bitReader) {
	id := b.get(4)
	if id == 9 && d.stereo != nil {
		d.stereo.read(b)
		return
	}
	switch {
	case id < 2:
		b.skip(1)
	case id < 8:
		b.skip(4)
	case id < 10:
		b.skip(8)
	case id < 12:
		b.skip(16)
	case id < 14:
		b.skip(32)
	default:
		b.skip(64)
	}
}

// decode reads a frame and writes 160 samples to out.
func (d *narrow) decode(b *bitReader, out []float32) result {
	if r := d.header(b); r != frameOK {
		return r
	}
	out = out[:nbFrame]
	copy(d.excBuf[:], d.excBuf[nbFrame:])
	exc := d.excBuf[excBefore : excBefore+nbFrame]

	sm := nbModes[d.mode]
	if sm == nil {
		// Nothing was sent: noise as loud as the frame before, through the
		// last filter, flattened.
		const gamma float32 = 0.93
		var lpc [nbOrder]float32
		g := gamma
		for i, a := range d.lpc {
			lpc[i] = g * a
			g *= gamma
		}
		level := rms(exc)
		for i := range exc {
			exc[i] = noise(level, &d.seed)
		}
		d.first = true
		synthesis(exc, lpc[:], out, d.mem[:])
		return frameOK
	}

	var lsp [nbOrder]float32
	readLSP(b, sm.lsp, lsp[:])
	if d.first {
		d.oldLSP = lsp
	}

	openPitch := 0
	if sm.openPitch != -1 {
		openPitch = pitchStart + b.get(7)
	}
	var openCoef float32
	if sm.forcedGain {
		openCoef = float32(0.066667 * float64(b.get(4)))
	}
	openGain := float32(math.Exp(float64(b.get(5)) / 3.5))
	if d.mode == 1 {
		d.dtx = b.get(4) == 15
	} else {
		d.dtx = false
	}

	bestPitch := 40
	var bestGain float32
	var innov, innov2, adaptive [nbSub]float32
	for sub := range 4 {
		at := excBefore + sub*nbSub
		cur := d.excBuf[at : at+nbSub]
		clear(cur)
		clear(adaptive[:])

		// The adaptive codebook: what the excitation did a pitch period ago.
		var pitch int
		var gain [3]float32
		if sm.forcedGain {
			coef := openCoef
			if float64(coef) > .99 {
				coef = .99
			}
			for i := range cur {
				adaptive[i] = d.excBuf[at+i-openPitch] * coef
				cur[i] = adaptive[i]
			}
			pitch, gain = openPitch, [3]float32{0, coef, 0}
		} else {
			pb := sm.pitch
			low := pitchStart
			if sm.openPitch != -1 {
				low = openPitch
			}
			pitch = low + b.get(pb.pitchBits)
			index := b.get(pb.gainBits)
			for i := range gain {
				gain[i] = float32(0.015625*float64(pb.gains[4*index+i]) + .5)
			}
			for i := range 3 {
				period := pitch + 1 - i
				g := gain[2-i]
				n := min(nbSub, period)
				for j := range n {
					adaptive[j] += float32(g * d.excBuf[at+j-period])
				}
				for j := n; j < min(nbSub, period+pitch); j++ {
					adaptive[j] += float32(g * d.excBuf[at+j-period-pitch])
				}
			}
		}
		for i, v := range adaptive {
			// Damaged streams must not blow the excitation up.
			switch {
			case v >= -32000 && v <= 32000:
			case v < -32000:
				adaptive[i] = -32000
			case v > 32000:
				adaptive[i] = 32000
			default:
				adaptive[i] = 0
			}
		}

		total := gainAbs(gain[1], false) + gainAbs(gain[0], true) + gainAbs(gain[2], true)
		tmp := float32(total)
		d2, d3, d4 := abs(2*bestPitch-pitch), abs(3*bestPitch-pitch), abs(4*bestPitch-pitch)
		h2, h3, h4 := abs(bestPitch-2*pitch), abs(bestPitch-3*pitch), abs(bestPitch-4*pitch)
		if tmp > bestGain && d2 >= 3 && d3 >= 4 && d4 >= 5 ||
			float64(tmp) > .6*float64(bestGain) && (h2 < 3 || h3 < 4 || h4 < 5) ||
			.67*float64(tmp) > float64(bestGain) && (d2 < 3 || d3 < 4 || d4 < 5) {
			bestPitch = pitch
			bestGain = max(bestGain, tmp)
		}

		// The fixed codebook.
		clear(innov[:])
		energy := openGain
		switch sm.subGainBits {
		case 3:
			energy = gainCorrection3[b.get(3)] * openGain
		case 1:
			energy = gainCorrection1[b.get(1)] * openGain
		}
		d.excite(b, sm, innov[:])
		for i := range innov {
			innov[i] = energy * innov[i]
		}
		if sm.double {
			clear(innov2[:])
			d.excite(b, sm, innov2[:])
			scale := 0.454545 * energy
			for i, v := range innov2 {
				innov[i] += float32(scale * v)
			}
		}
		for i := range cur {
			cur[i] = adaptive[i] + innov[i]
		}
		if d.innovation != nil {
			copy(d.innovation[sub*nbSub:], innov[:])
		}

		if d.mode == 1 {
			d.vocode(cur, innov[:], openCoef, openGain, openPitch)
		}
	}

	if d.enhancing && sm.enhancement > 0 {
		enhance(d.excBuf[:], excBefore-nbSub, out, bestPitch, sm.enhancement)
		enhance(d.excBuf[:], excBefore+nbSub, out[2*nbSub:], bestPitch, sm.enhancement)
	} else {
		copy(out, d.excBuf[excBefore-nbSub:])
	}

	// Each subframe is filtered with the coefficients of the one before,
	// since the output lags a subframe behind the excitation.
	var between [nbOrder]float32
	var ak [nbOrder]float32
	for sub := range 4 {
		sp := out[sub*nbSub:][:nbSub]
		interpolate(d.oldLSP[:], lsp[:], between[:], sub, 4, .002)
		lspToLPC(between[:], ak[:])
		pi := float32(1)
		for i := 0; i < nbOrder; i += 2 {
			pi += ak[i+1] - ak[i]
		}
		d.piGain[sub] = pi
		synthesis(sp, d.lpc[:], sp, d.mem[:])
		d.lpc = ak
	}
	highpass(out, d.inWideband, &d.memHP)
	d.oldLSP = lsp
	d.first = false
	return frameOK
}

// gainAbs is the size of a pitch gain; a negative side tap counts for half.
func gainAbs(g float32, side bool) float64 {
	switch {
	case g > 0:
		return float64(g)
	case side:
		return -.5 * float64(g)
	}
	return -float64(g)
}

func abs(x int) int { return max(x, -x) }

func (d *narrow) excite(b *bitReader, sm *submode, exc []float32) {
	if sm.innovation != nil {
		readExcitation(b, sm.innovation, exc)
		return
	}
	for i := range exc {
		exc[i] = noise(1, &d.seed)
	}
}

// vocode replaces the excitation of the 2,150 bit/s mode by pulses at the
// pitch mixed with noise.
func (d *narrow) vocode(exc, innov []float32, coef, gain float32, pitch int) {
	g := 1.5 * (coef - .2)
	g = min(max(g, 0), 1)
	clear(exc)
	pulse := sqrt32(float32(2*pitch)) * float32(g*gain)
	for d.vocOffset < nbSub {
		if d.vocOffset >= 0 {
			exc[d.vocOffset] = pulse
		}
		d.vocOffset += pitch
	}
	d.vocOffset -= nbSub
	for i := range exc {
		v := exc[i]
		mixed := (float32(.7*v) + float32(.3*d.vocM1)) +
			(float32((1-float32(.85*g))*innov[i]) - float32(float32(.15*g)*d.vocM2))
		d.vocM1 = v
		d.vocM2 = innov[i]
		d.vocMean = float32(.8*d.vocMean) + float32(.2*mixed)
		exc[i] = mixed - d.vocMean
	}
}

// excitationLevels are the levels of the excitation in the four subframes.
func (d *narrow) excitationLevels(out *[4]float32) {
	for i := range out {
		out[i] = rms(d.excBuf[excBefore+i*nbSub:][:nbSub])
	}
}
