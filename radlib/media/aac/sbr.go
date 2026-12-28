package aac

import (
	"cmp"
	"errors"
	"math"
	"math/bits"
	"slices"
)

// Spectral band replication makes the upper half of the spectrum, which the
// core leaves out, from the lower half: it is copied up and its level set in
// bands to what the stream says. The output has twice the rate of the core.

var (
	errSBRHeader = errors.New("wrong bands of SBR")
	errSBRGrid   = errors.New("wrong times of SBR")
	errSBRLevel  = errors.New("a level of SBR out of range")
)

const (
	maxEnvelopes = 5
	maxPatches   = 6
	// slots is how many rows of the filter banks a packet has. The
	// envelopes can go on for some of the next one.
	slots     = 32
	moreSlots = 6
	// rowDelay is how many rows the output is behind the analysis, and
	// oldRows how many of the last packet are kept.
	rowDelay = 2
	oldRows  = rowDelay + moreSlots
)

// sbrHeader is the part that says how the high band is divided. It comes
// now and then.
type sbrHeader struct {
	start, stop, cross      int
	freqScale, alterScale   int
	noiseBands              int
	fine                    bool // levels in steps of 1.5 dB, not 3
	limiterBands, limiterGa int
	interpolate             bool
	smooth                  bool
}

func (h *sbrHeader) read(r *bitReader) {
	*h = sbrHeader{freqScale: 2, alterScale: 1, noiseBands: 2, limiterBands: 2, limiterGa: 2, interpolate: true}
	h.fine = !r.bit()
	h.start, h.stop, h.cross = r.read(4), r.read(4), r.read(3)
	r.skip(2)
	more, evenMore := r.bit(), r.bit()
	if more {
		h.freqScale, h.alterScale, h.noiseBands = r.read(2), r.read(1), r.read(2)
	}
	if evenMore {
		h.limiterBands, h.limiterGa = r.read(2), r.read(2)
		h.interpolate, h.smooth = r.bit(), !r.bit()
	}
}

// sameBands says whether two headers divide the high band alike.
func (h *sbrHeader) sameBands(o *sbrHeader) bool {
	return h.start == o.start && h.stop == o.stop && h.cross == o.cross &&
		h.freqScale == o.freqScale && h.alterScale == o.alterScale && h.noiseBands == o.noiseBands
}

// sbrBands is how a header divides the high band. The numbers are those of
// the bands of the filter bank, of which 64 make the whole spectrum.
type sbrBands struct {
	low, high int
	from      int       // where the bands are that patches can take from
	res       [2][]int  // the borders of the levels, coarse and fine
	noise     []int     // the borders of the noise
	patches   []patch   // what is copied where
	limits    [4][]int  // the borders of the limiter
	hf        [64]uint8 // the band of noise for each one
	space     [5][64]int
	patchMem  [maxPatches]patch
}

// patch copies n bands from one place to another.
type patch struct{ from, to, n int }

// set works out the bands for the output rate.
func (b *sbrBands) set(h *sbrHeader, rate int) error {
	k0, k2 := startBand(rate, h.start), 0
	switch h.stop {
	case 14:
		k2 = 2 * k0
	case 15:
		k2 = 3 * k0
	default:
		k2 = stopBand(rate, h.stop)
	}
	k2 = min(k2, 64)
	most := 48
	if rate >= 46009 {
		most = 32
	} else if rate >= 37566 {
		most = 35
	}
	if k0 <= 0 || k2 <= k0 || k2-k0 > most {
		return errSBRHeader
	}
	var mem [64]int
	master := mem[:0]
	if h.freqScale == 0 {
		master = linearBands(master, k0, k2, h.alterScale)
	} else {
		master = barkBands(master, k0, k2, 14-2*h.freqScale, h.alterScale)
	}
	for i := range len(master) - 1 {
		if master[i] >= master[i+1] {
			return errSBRHeader
		}
	}
	if h.cross >= len(master)-1 {
		return errSBRHeader
	}
	fine := append(b.space[0][:0], master[h.cross:]...)
	n := len(fine) - 1
	coarse := append(b.space[1][:0], fine[0])
	for i := 2 - n&1; i <= n; i += 2 {
		coarse = append(coarse, fine[i])
	}
	b.res = [2][]int{coarse, fine}
	b.low, b.high = fine[0], fine[n]
	b.from = k0
	if b.low > 32 {
		return errSBRHeader
	}
	count := max(1, int(math.Round(float64(h.noiseBands)*math.Log2(float64(b.high)/float64(b.low)))))
	if count > 5 {
		return errSBRHeader
	}
	b.noise = append(b.space[2][:0], b.low)
	for at, left := 0, len(coarse)-1; count > 0; count-- {
		step := left / count
		at, left = at+step, left-step
		b.noise = append(b.noise, coarse[at])
	}
	for i := range len(b.noise) - 1 {
		for k := b.noise[i]; k < b.noise[i+1]; k++ {
			b.hf[k] = uint8(i)
		}
	}
	if err := b.setPatches(master, rate); err != nil {
		return err
	}
	b.setLimits()
	return nil
}

func startBand(rate, i int) int {
	from, row := 3000, 0
	switch {
	case rate >= 64000:
		from = 5000
	case rate >= 32000:
		from = 4000
	}
	switch {
	case rate > 64000:
		row = 5
	case rate >= 44100:
		row = 4
	case rate >= 32000:
		row = 3
	case rate >= 24000:
		row = 2
	case rate >= 22050:
		row = 1
	}
	return int(math.Round(float64(from*128)/float64(rate))) + int(startOffsets[row][i])
}

func stopBand(rate, i int) int {
	from := 6000
	switch {
	case rate >= 64000:
		from = 10000
	case rate >= 32000:
		from = 8000
	}
	k := int(math.Round(float64(from*128) / float64(rate)))
	var mem [16]int
	for _, d := range geometric(mem[:0], k, 64, 13)[:i] {
		k += d
	}
	return k
}

// geometric appends the widths of n bands from a to b, each a little wider
// than the last.
func geometric(d []int, a, b, n int) []int {
	last := a
	from := len(d)
	for i := range n {
		next := int(math.Round(float64(a) * math.Pow(float64(b)/float64(a), float64(i+1)/float64(n))))
		d = append(d, next-last)
		last = next
	}
	slices.Sort(d[from:])
	return d
}

// barkBands makes the borders for perOctave bands an octave, fewer above the
// second one with wide.
func barkBands(k []int, k0, k2, perOctave, wide int) []int {
	k1, two := k2, float64(k2)/float64(k0) > 2.2449
	if two {
		k1 = 2 * k0
	}
	count := func(a, b int, w float64) int {
		return 2 * int(math.Round(float64(perOctave)*math.Log2(float64(b)/float64(a))/(2*w)))
	}
	var mem [2][64]int
	n := count(k0, k1, 1)
	if n <= 0 || n > 63 {
		return k
	}
	first := geometric(mem[0][:0], k0, k1, n)
	k = append(k, k0)
	for _, d := range first {
		k = append(k, k[len(k)-1]+d)
	}
	if !two {
		return k
	}
	w := 1.0
	if wide != 0 {
		w = 1.3
	}
	n = count(k1, k2, w)
	if n <= 0 || n > 63 {
		return k[:0]
	}
	second := geometric(mem[1][:0], k1, k2, n)
	if most := first[len(first)-1]; most > second[0] {
		d := min(most-second[0], (second[n-1]-second[0])/2)
		second[0] += d
		second[n-1] -= d
		slices.Sort(second)
	}
	for _, d := range second {
		k = append(k, k[len(k)-1]+d)
	}
	return k
}

// linearBands makes the borders for bands that are all as wide.
func linearBands(k []int, k0, k2, wide int) []int {
	n, width := (k2-k0)&^1, 1
	if wide != 0 {
		n, width = (k2-k0+2)>>2<<1, 2
	}
	if n <= 0 {
		return k
	}
	var mem [64]int
	d := mem[:n]
	for i := range d {
		d[i] = width
	}
	switch rest := k2 - k0 - n*width; {
	case rest > 0:
		for i := n - 1; rest > 0; i-- {
			d[i]++
			rest--
		}
	case rest < 0:
		for i := 0; rest < 0; i++ {
			d[i]--
			rest++
		}
	}
	k = append(k, k0)
	for _, v := range d {
		k = append(k, k[len(k)-1]+v)
	}
	return k
}

// setPatches says from where each part of the high band is copied.
func (b *sbrBands) setPatches(master []int, rate int) error {
	k0 := b.from
	msb, usb := k0, b.low
	n := len(master) - 1
	goal := int(math.Round(2.048e6 / float64(rate)))
	k := n
	if goal < b.high {
		k = 0
		for master[k] < goal {
			k++
		}
	}
	b.patches = b.patchMem[:0]
	for range 4 * maxPatches {
		j := k
		odd := (master[j] + k0) & 1
		for j > 0 && master[j] > k0-1+msb-odd {
			j--
			odd = (master[j] + k0) & 1
		}
		top := master[j]
		p := patch{to: usb, n: max(top-usb, 0)}
		p.from = k0 - odd - p.n
		if p.n > 0 {
			if len(b.patches) == maxPatches || p.from < 0 {
				return errSBRHeader
			}
			usb, msb = top, top
			b.patches = append(b.patches, p)
		} else {
			msb = b.low
		}
		if master[k]-top < 3 {
			k = n
		}
		if top == b.high {
			if last := len(b.patches) - 1; last > 0 && b.patches[last].n < 3 {
				b.patches = b.patches[:last]
			}
			if len(b.patches) == maxPatches {
				return errSBRHeader
			}
			return nil
		}
	}
	return errSBRHeader
}

// setLimits makes the bands in which the limiter compares levels: one for
// all, or the coarse ones and the borders of the patches joined to so many
// for an octave.
func (b *sbrBands) setLimits() {
	coarse := b.res[0]
	mem := b.space[3][:0]
	mem = append(mem, b.low, b.high)
	b.limits[0] = mem
	isBorder := func(k int) bool {
		if p := b.patches[len(b.patches)-1]; k == p.to+p.n {
			return true
		}
		return slices.ContainsFunc(b.patches, func(p patch) bool { return p.to == k })
	}
	for i, perOctave := range [...]float64{1.2, 2, 3} {
		at := len(mem)
		mem = append(mem, coarse...)
		for _, p := range b.patches[1:] {
			mem = append(mem, p.to)
		}
		l := mem[at:]
		slices.SortFunc(l, cmp.Compare[int])
		for k := 1; k < len(l); {
			switch {
			case math.Log2(float64(l[k])/float64(l[k-1]))*perOctave >= .49:
				k++
			case l[k] == l[k-1] || !isBorder(l[k]):
				l = slices.Delete(l, k, k+1)
			case !isBorder(l[k-1]):
				l = slices.Delete(l, k-1, k)
			default:
				k++
			}
		}
		mem = mem[:at+len(l)]
		b.limits[i+1] = l
	}
}

// grid says when the levels of a packet hold, in pairs of rows.
type grid struct {
	n          int
	at         [maxEnvelopes + 1]int
	fine       [maxEnvelopes]int // the index in sbrBands.res
	transient  int               // the envelope that begins with one, or -1
	noises     int
	noiseAt    [3]int
	fixed      bool // both ends at those of the packet
	start, end int
}

func (g *grid) read(r *bitReader) error {
	kind := r.read(2)
	*g = grid{transient: -1, fixed: kind == 0}
	if g.fixed {
		g.n = 1 << r.read(2)
		if g.n > 4 {
			return errSBRGrid
		}
		fine := r.read(1)
		for i := range g.n {
			g.fine[i] = fine
			g.at[i+1] = 16 / g.n * (i + 1)
		}
		g.setNoise(g.n / 2)
		return nil
	}
	// The borders are counted from the start, from the end or both.
	fromStart, fromEnd := kind&2 != 0, kind&1 != 0
	begin, end, before, after := 0, 16, 0, 0
	if fromStart {
		begin = r.read(2)
	}
	if fromEnd {
		end += r.read(2)
	}
	if fromStart {
		before = r.read(2)
	}
	if fromEnd {
		after = r.read(2)
	}
	g.n = before + after + 1
	if g.n > maxEnvelopes {
		return errSBRGrid
	}
	g.at[0], g.at[g.n] = begin, end
	for i := range before {
		g.at[i+1] = g.at[i] + 2*r.read(2) + 2
	}
	for i := range after {
		g.at[g.n-1-i] = g.at[g.n-i] - 2*r.read(2) - 2
	}
	pointer := r.read(bits.Len(uint(g.n)))
	if pointer > g.n+1 {
		return errSBRGrid
	}
	for i := range g.n {
		if !fromStart {
			i = g.n - 1 - i
		}
		g.fine[i] = r.read(1)
	}
	for i := range g.n {
		if g.at[i] >= g.at[i+1] {
			return errSBRGrid
		}
	}
	middle := g.n - 1
	if fromEnd {
		if pointer > 1 {
			middle = g.n + 1 - pointer
		}
		if pointer > 0 {
			g.transient = g.n + 1 - pointer
		}
	} else if pointer == 0 {
		middle = 1
	} else if pointer > 1 {
		middle = pointer - 1
		g.transient = pointer - 1
	}
	if g.n > 1 && (middle < 1 || middle >= g.n) {
		// A border at an end: one of the two noises has no time.
		middle = min(max(middle, 0), g.n)
	}
	g.setNoise(middle)
	return nil
}

func (g *grid) setNoise(middle int) {
	g.noises = 1
	g.noiseAt[0], g.noiseAt[1] = g.at[0], g.at[g.n]
	if g.n > 1 {
		g.noises = 2
		g.noiseAt[1], g.noiseAt[2] = g.at[middle], g.at[g.n]
	}
}

// sbrFrame is what a packet says about a channel.
type sbrFrame struct {
	grid
	fineSteps  bool // steps of 1.5 dB
	byTime     [maxEnvelopes]bool
	noiseTime  [2]bool
	filter     [5]uint8
	level      [maxEnvelopes][49]int16
	noise      [2][5]int16
	sines      uint64 // the fine bands with a sine
	energy     [maxEnvelopes][49]float32
	noiseRatio [2][5]float32
}

// sbrChannel is one channel's state.
type sbrChannel struct {
	frame sbrFrame

	lastLevel  [49]int16
	lastNoise  [5]int16
	lastFilter [5]uint8
	known      bool // lastLevel and lastNoise are

	in       [288 + 1024]float32
	rows     [oldRows + slots][32]cpx // of the analysis
	high     [slots + moreSlots][64]cpx
	out      [slots][64]cpx
	synth    synthesisState
	smoothed [4][64]float32 // the gains of the last four rows
	noises   [4][64]float32
	fresh    bool // smoothed holds nothing
	chirp    [5]float32
	sines    uint64 // the bands of the filter bank with a sine
	ended    bool   // the last packet ended with a transient
	low      int    // where the high band of the last packet began
	top      int
}

// sbrElement is the state of an element.
type sbrElement struct {
	header    sbrHeader
	bands     sbrBands
	hasHeader bool
	present   bool // in this packet
	coupled   bool
	ch        [2]sbrChannel
}

func (e *sbrElement) reset() {
	for i := range e.ch {
		e.ch[i].reset()
	}
	e.present = false
}

func (c *sbrChannel) reset() {
	clear(c.in[:])
	clear(c.rows[:])
	clear(c.high[:])
	clear(c.synth[:])
	c.known, c.fresh, c.ended = false, true, false
	c.chirp = [5]float32{}
	c.lastFilter = [5]uint8{}
	c.sines, c.low, c.top = 0, 32, 32
}

// read reads the SBR part of an element, whose payload the reader is at the
// start of and that ends at end.
func (e *sbrElement) read(r *bitReader, crc bool, channels, rate int, stereo *parametric) error {
	if crc {
		r.skip(10)
	}
	if r.bit() {
		var h sbrHeader
		h.read(r)
		if !e.hasHeader || !h.sameBands(&e.header) {
			e.hasHeader = false
			if err := e.bands.set(&h, rate); err != nil {
				return err
			}
			e.hasHeader = true
			for i := range e.ch {
				c := &e.ch[i]
				c.known, c.fresh = false, true
			}
		}
		e.header = h
	}
	if !e.hasHeader {
		return nil
	}
	n := 1
	if r.bit() {
		r.skip(4 * channels)
	}
	a, b := &e.ch[0], &e.ch[1]
	f, g := &a.frame, &b.frame
	e.coupled = channels == 2 && r.bit()
	if err := f.grid.read(r); err != nil {
		return err
	}
	if channels == 2 {
		n = 2
		if e.coupled {
			g.grid = f.grid
		} else if err := g.grid.read(r); err != nil {
			return err
		}
	}
	for i := range n {
		f := &e.ch[i].frame
		f.fineSteps = e.header.fine || f.fixed && f.n == 1
		for j := range f.n {
			f.byTime[j] = r.bit()
		}
		for j := range f.noises {
			f.noiseTime[j] = r.bit()
		}
	}
	for i := range n {
		c := &e.ch[i]
		if i == 1 && e.coupled {
			c.frame.filter = f.filter
			break
		}
		for j := range len(e.bands.noise) - 1 {
			c.frame.filter[j] = uint8(r.read(2))
		}
	}
	// An error from here on leaves the levels unknown.
	knownA, knownB := a.known, b.known
	a.known, b.known = false, false
	ok := a.readLevels(r, &e.bands, false, knownA)
	switch {
	case n == 1:
		ok = a.readNoise(r, &e.bands, false, knownA) && ok
	case e.coupled:
		ok = a.readNoise(r, &e.bands, false, knownA) && ok
		ok = b.readLevels(r, &e.bands, true, knownB) && ok
		ok = b.readNoise(r, &e.bands, true, knownB) && ok
	default:
		ok = b.readLevels(r, &e.bands, false, knownB) && ok
		ok = a.readNoise(r, &e.bands, false, knownA) && ok
		ok = b.readNoise(r, &e.bands, false, knownB) && ok
	}
	for i := range n {
		f := &e.ch[i].frame
		f.sines = 0
		if r.bit() {
			for j := range len(e.bands.res[1]) - 1 {
				f.sines |= uint64(r.read(1)) << j
			}
		}
	}
	if r.bit() {
		n := r.read(4)
		if n == 15 {
			n += r.read(8)
		}
		// Parametric stereo is the only thing that ever came here.
		if t := *r; 8*n <= r.left() && t.read(2) == 2 && stereo != nil {
			t.end = r.pos + 8*n
			stereo.read(&t)
		}
		r.skip(8 * n)
	}
	if r.over() {
		return errEnd
	}
	if !ok {
		return nil
	}
	a.known = true
	if n == 2 {
		b.known = true
	}
	e.present = true
	if e.coupled {
		f.uncouple(g, &e.bands)
	} else {
		for i := range n {
			e.ch[i].frame.dequantize(&e.bands)
		}
	}
	return nil
}
