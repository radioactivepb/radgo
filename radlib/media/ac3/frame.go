package ac3

import "errors"

// Exponent strategies: how many values share an exponent.
const (
	reuse = iota // the exponents of the block before
	d15          // one
	d25          // two
	d45          // four
)

// The coupling channel comes behind the coded ones where it is told with them.
const coupling = maxCoded

var (
	errStrategy  = errors.New("the first block repeats what is not there")
	errCoupling  = errors.New("the coupling channel has no width")
	errExtension = errors.New("the spectral extension has no width")
	errBandwidth = errors.New("the bandwidth is out of range")
	errExponent  = errors.New("an exponent is out of range")
	errDelta     = errors.New("a change of the bit allocation is out of range")
	errReserved  = errors.New("a reserved value is used")
	errEnd       = errors.New("the frame ends too early")
	errChecksum  = errors.New("the checksum is wrong")
	errRate      = errors.New("the sample rate changes")
	errLoud      = errors.New("far too loud")
	errPacket    = errors.New("the packet holds too many frames")
)

// frame reads the blocks of a frame. The fields up to coef are the state
// that a block can take over from the one before.
type frame struct {
	header
	r bitReader
	m *mantissas

	// Coupling: one channel in place of the high notes of several.
	coupled     bool
	enhancedCpl bool
	inCoupling  [maxFull]bool
	phases      bool // the bands of the right channel have a sign
	cplStart    int
	cplEnd      int
	cplBands    bands
	joinedCpl   [2][22]bool // the parts of coupling and enhanced coupling
	cplGain     [maxFull][22]float32
	cplFlip     [22]bool
	cplFirst    [maxFull]bool // gains have to follow
	leakFirst   bool

	extension
	rematrix [4]bool

	strategy [maxBlocks][coupling + 1]uint8 // of the exponents
	width    [maxFull]int                   // the end of a channel by itself
	exp      [coupling + 1][256]uint8
	quant    [coupling + 1][256]uint8
	alloc    [coupling + 1]allocation // that quant is for
	next     allocation               // the parameters all channels share
	coarse   int
	fine     [coupling + 1]int
	fast     [coupling + 1]int
	delta    [coupling + 1][50]int8
	fastLeak int32
	slowLeak int32

	audioFrame
	dithersAt func(pos int) // for tests: where a block says who gets noise

	cpl       [256]float32
	cplHybrid *[maxBlocks][256]float32

	coef   [maxCoded][maxBlocks][256]float32
	short  [maxBlocks][maxFull]bool // two transforms of half the size
	dither [maxFull]bool
	gain   [maxBlocks][2]float32 // the dynamic range; the second for channel 2 of two programs
}

// audioFrame is what E-AC-3 tells for all blocks, clause E.1.2.3.
type audioFrame struct {
	offsets      int // the strategy of the signal-to-noise ratios
	switches     bool
	dithers      bool
	allocModel   bool
	fastGains    bool
	deltas       bool
	skips        bool
	newCoupling  [maxBlocks]bool
	hasCoupling  [maxBlocks]bool
	hybrid       [coupling + 1]bool
	extAttenuate [maxFull]int // the code plus one
}

// bands are neighboring values that share something.
type bands struct {
	n    int
	size [22]int
}

// makeBands joins the parts from first to last-1 that have a mark to the one
// before.
func makeBands(first, last int, joined *[22]bool, size func(part int) int) (b bands) {
	for i := first; i < last; i++ {
		if i == first || !joined[i] {
			b.n++
		}
		b.size[b.n-1] += size(i)
	}
	return b
}

func twelve(int) int { return 12 }

// The bands of coupling and of the extension that hold when a frame tells no
// others, tables E.1.10, E.1.12 and E.1.13.
var (
	defaultCoupling = [22]bool{8: true, 10: true, 11: true, 13: true, 14: true, 15: true, 16: true, 17: true}
	defaultEnhanced = [22]bool{9: true, 11: true, 13: true, 15: true, 16: true, 17: true, 19: true, 20: true, 21: true}
	defaultSpectral = [22]bool{8: true, 10: true, 12: true, 14: true, 16: true}
)

// enhancedStart is table E.2.9, the first value of each part of the enhanced
// coupling channel.
func enhancedStart(part int) int {
	if part < 4 {
		return 13 + 6*part
	}
	return 37 + 12*(part-4)
}

// parse reads the frame in b, which has the header h.
func (f *frame) parse(b []byte, h *header) error {
	if err := f.begin(b, h); err != nil {
		return err
	}
	for blk := range h.blocks {
		if err := f.block(blk); err != nil {
			return err
		}
		f.readMantissas(blk)
		if f.r.over() {
			return errEnd
		}
	}
	return nil
}

// begin reads what is before the blocks.
func (f *frame) begin(b []byte, h *header) error {
	f.header = *h
	f.r = bitReader{b: b, pos: h.at, end: 8 * h.size}
	f.coupled, f.enhancedCpl, f.phases = false, false, false
	f.inCoupling = [maxFull]bool{}
	f.extension.used, f.extension.on = false, [maxFull]bool{}
	f.rematrix = [4]bool{}
	f.delta = [coupling + 1][50]int8{}
	f.coarse, f.fine, f.fast = 0, [coupling + 1]int{}, [coupling + 1]int{}
	f.audioFrame = audioFrame{offsets: -1, switches: true, dithers: true, allocModel: true, deltas: true, skips: true}
	f.next = allocation{rate: int8(h.rateCode), halvings: int8(h.halvings)}
	for ch := range maxFull {
		f.cplFirst[ch], f.extension.first[ch] = true, true
		f.width[ch] = 0
	}
	// Nothing of the frame before is left, whatever this one leaves out.
	clear(f.exp[:])
	clear(f.cplGain[:])
	clear(f.cplFlip[:])
	clear(f.extension.signal[:])
	clear(f.extension.noise[:])
	f.leakFirst = true
	f.joinedCpl = [2][22]bool{defaultCoupling, defaultEnhanced}
	if h.enhanced {
		f.extension.joined = defaultSpectral
		return f.readAudioFrame()
	}
	return nil
}

func (f *frame) readAudioFrame() error {
	r := &f.r
	n := f.blocks
	each, hybrid := true, false
	if n == maxBlocks {
		each, hybrid = r.bit(), r.bit()
	}
	f.offsets = r.read(2)
	if f.offsets == 3 {
		return errReserved
	}
	transients := r.bit()
	f.switches, f.dithers, f.allocModel, f.fastGains = r.bit(), r.bit(), r.bit(), r.bit()
	f.deltas, f.skips = r.bit(), r.bit()
	attenuate := r.bit()

	couplings := 0
	if f.mode > 1 {
		for b := range n {
			f.newCoupling[b] = b == 0 || r.bit()
			if f.newCoupling[b] {
				f.hasCoupling[b] = r.bit()
			} else {
				f.hasCoupling[b] = f.hasCoupling[b-1]
			}
			if f.hasCoupling[b] {
				couplings++
			}
		}
	}
	if each {
		for b := range n {
			if f.hasCoupling[b] {
				f.strategy[b][coupling] = uint8(r.read(2))
			}
			for ch := range f.full {
				f.strategy[b][ch] = uint8(r.read(2))
			}
		}
	} else {
		set := func(ch int) {
			for b, s := range frameStrategies[r.read(5)] {
				f.strategy[b][ch] = s
			}
		}
		if couplings > 0 {
			set(coupling)
		}
		for ch := range f.full {
			set(ch)
		}
	}
	if f.lfe {
		for b := range n {
			f.strategy[b][f.full] = uint8(r.read(1))
		}
	}
	if f.kind == independent && (n == maxBlocks || r.bit()) {
		r.pos += 5 * f.full // for a converter to AC-3
	}
	if hybrid {
		once := func(ch int) bool { // the exponents come only in the first block
			for b := 1; b < n; b++ {
				if f.strategy[b][ch] != reuse || ch == coupling && f.newCoupling[b] {
					return false
				}
			}
			return f.strategy[0][ch] != reuse
		}
		if couplings == maxBlocks && once(coupling) {
			f.hybrid[coupling] = r.bit()
		}
		for ch := range f.coded() {
			if once(ch) {
				f.hybrid[ch] = r.bit()
			}
		}
	}
	if f.offsets == 0 {
		f.coarse = r.read(6)
		fine := r.read(4)
		for ch := range f.fine {
			f.fine[ch] = fine
		}
	}
	if transients {
		for range f.full {
			r.skipIf(18)
		}
	}
	if attenuate {
		for ch := range f.full {
			if r.bit() {
				f.extAttenuate[ch] = r.read(5) + 1
			}
		}
	}
	if n > 1 && r.bit() {
		bits := 4
		for 1<<(bits-4) < f.size/2 {
			bits++
		}
		r.pos += (n - 1) * bits
	}
	return nil
}

// block reads all of a block but its values.
func (f *frame) block(blk int) error {
	r := &f.r
	for ch := range f.full {
		f.short[blk][ch] = f.switches && r.bit()
	}
	if f.dithersAt != nil {
		f.dithersAt(r.pos)
	}
	for ch := range f.full {
		f.dither[ch] = !f.dithers || r.bit()
	}
	f.readGains(blk)
	if f.enhanced {
		if err := f.extension.read(r, blk, f.mode, f.full); err != nil {
			return err
		}
	}
	if err := f.readCoupling(blk); err != nil {
		return err
	}
	f.readRematrix(blk)
	fresh, err := f.readExponents(blk)
	if err != nil {
		return err
	}
	if err := f.readAllocation(blk); err != nil {
		return err
	}
	if f.skips && r.bit() {
		n := r.read(9)
		r.pos += 8 * n
	}
	f.allocate(fresh)
	return nil
}

// readGains reads the dynamic range, clause 6.7.2.
func (f *frame) readGains(blk int) {
	programs := 1
	if f.mode == 0 {
		programs = 2
	}
	for i := range programs {
		g := float32(1)
		if blk > 0 {
			g = f.gain[blk-1][i]
		}
		if f.r.bit() {
			v := f.r.read(8)
			g = float32(32+v&31) * scales[5] * 16 * scales[4-int8(v)>>5]
		}
		f.gain[blk][i] = g
	}
	if programs == 1 {
		f.gain[blk][1] = f.gain[blk][0]
	}
}

func (f *frame) readCoupling(blk int) error {
	r := &f.r
	news := f.newCoupling[blk]
	on := f.hasCoupling[blk]
	if !f.enhanced {
		if news = r.bit(); news {
			on = r.bit()
		} else if blk == 0 {
			return errStrategy
		} else {
			on = f.coupled
		}
	}
	switch {
	case news && on:
		if err := f.couplingStrategy(); err != nil {
			return err
		}
	case news:
		f.coupled, f.enhancedCpl, f.phases = false, false, false
		f.inCoupling = [maxFull]bool{}
		f.cplFirst = [maxFull]bool{true, true, true, true, true}
		f.leakFirst = true
	}
	if !f.coupled {
		return nil
	}
	if f.enhancedCpl {
		f.enhancedGains()
		return nil
	}
	told := false
	for ch := range f.full {
		if !f.inCoupling[ch] {
			f.cplFirst[ch] = true
			continue
		}
		if f.enhanced && f.cplFirst[ch] || r.bit() {
			told = true
			master := 3 * r.read(2)
			for b := range f.cplBands.n {
				e, m := r.read(4), r.read(4)
				if e == 15 {
					m *= 2
				} else {
					m += 16
				}
				// In units of 1/32, and 8 times that.
				f.cplGain[ch][b] = float32(m) * 0.25 * scales[e+master]
			}
		} else if f.cplFirst[ch] {
			return errStrategy
		}
		f.cplFirst[ch] = false
	}
	if f.mode == 2 && f.phases && told {
		for b := range f.cplBands.n {
			f.cplFlip[b] = r.bit()
		}
	}
	return nil
}

func (f *frame) couplingStrategy() error {
	r := &f.r
	f.coupled = true
	f.enhancedCpl = f.enhanced && r.bit()
	if f.enhanced && f.mode == 2 {
		f.inCoupling[0], f.inCoupling[1] = true, true
	} else {
		for ch := range f.full {
			f.inCoupling[ch] = r.bit()
		}
	}
	if f.enhancedCpl {
		first := r.read(4)
		switch {
		case first < 3:
			first *= 2
		case first < 13:
			first += 2
		default:
			first = 2*first - 10
		}
		last := 0
		if f.extension.used {
			last = f.extension.begin + 3
		} else {
			last = r.read(4) + 7
		}
		if last <= first {
			return errCoupling
		}
		if r.bit() {
			for i := max(9, first+1); i < last; i++ {
				f.joinedCpl[1][i] = r.bit()
			}
		}
		f.cplStart, f.cplEnd = enhancedStart(first), enhancedStart(last)
		f.cplBands = makeBands(first, last, &f.joinedCpl[1], func(i int) int { return enhancedStart(i+1) - enhancedStart(i) })
		return nil
	}
	f.phases = f.mode == 2 && r.bit()
	if !f.phases {
		f.cplFlip = [22]bool{}
	}
	first := r.read(4)
	last := 0 // behind the last
	if f.enhanced && f.extension.used {
		last = f.extension.begin - 1
	} else {
		last = r.read(4) + 3
	}
	if last <= first {
		return errCoupling
	}
	if !f.enhanced || r.bit() {
		for i := first + 1; i < last; i++ {
			f.joinedCpl[0][i] = r.bit()
		}
	}
	f.cplStart, f.cplEnd = 37+12*first, 37+12*last
	f.cplBands = makeBands(first, last, &f.joinedCpl[0], twelve)
	return nil
}

// enhancedGains reads the gains of enhanced coupling, clause E.2.5.
func (f *frame) enhancedGains() {
	r := &f.r
	r.pos++
	first := true
	for ch := range f.full {
		if !f.inCoupling[ch] {
			f.cplFirst[ch] = true
			continue
		}
		gains, more := true, !first
		if !f.cplFirst[ch] {
			gains = r.bit()
			more = !first && r.bit()
		}
		f.cplFirst[ch] = false
		if gains {
			for b := range f.cplBands.n {
				v := r.read(5)
				g := float32(0)
				if v == 0 {
					g = 1
				} else if v < 31 {
					g = [4]float32{27. / 32, 23. / 32, 19. / 32, 0.5}[(v-1)&3] * scales[(v-1)>>2]
				}
				f.cplGain[ch][b] = g
			}
		}
		if more {
			r.pos += 9 * (f.cplBands.n - 1)
		}
		if !first {
			r.pos++
		}
		first = false
	}
}

// readRematrix reads which bands of stereo are sum and difference, clause
// 6.5.
func (f *frame) readRematrix(blk int) {
	if f.mode != 2 {
		return
	}
	n := 4
	switch {
	case f.coupled:
		n = 0
		for _, start := range [4]int{13, 25, 37, 61} {
			if f.cplStart > start {
				n++
			}
		}
	case f.extension.used && f.extension.begin < 4:
		n = 3
	}
	clear(f.rematrix[n:])
	if f.enhanced && blk == 0 || f.r.bit() {
		for i := range n {
			f.rematrix[i] = f.r.bit()
		}
	}
}

// ends returns where the values of a channel end that it has by itself.
func (f *frame) ends(ch int) int {
	switch {
	case ch == f.full && f.lfe:
		return 7
	case f.inCoupling[ch]:
		return f.cplStart
	case f.extension.on[ch]:
		return f.extension.start()
	}
	return f.width[ch]
}

// readExponents returns which channels have new ones.
func (f *frame) readExponents(blk int) (fresh [coupling + 1]bool, err error) {
	r := &f.r
	s := &f.strategy[blk]
	if !f.enhanced {
		s[coupling] = reuse
		if f.coupled {
			s[coupling] = uint8(r.read(2))
		}
		for ch := range f.full {
			s[ch] = uint8(r.read(2))
		}
		if f.lfe {
			s[f.full] = uint8(r.read(1))
		}
	}
	for ch := range f.full {
		if s[ch] != reuse && !f.inCoupling[ch] && !f.extension.on[ch] {
			code := r.read(6)
			if code > 60 {
				return fresh, errBandwidth
			}
			f.width[ch] = 37 + 3*(code+12)
		}
	}
	if f.coupled && s[coupling] != reuse {
		fresh[coupling] = true
		first := r.read(4) << 1
		groups := (f.cplEnd - f.cplStart) / (3 << (s[coupling] - 1))
		if !readExponents(r, f.exp[coupling][f.cplStart:], first, groups, 1<<(s[coupling]-1)) {
			return fresh, errExponent
		}
	}
	for ch := range f.coded() {
		if s[ch] == reuse {
			if blk == 0 {
				return fresh, errStrategy
			}
			continue
		}
		fresh[ch] = true
		first := r.read(4)
		size := 1 << (s[ch] - 1)
		groups := (f.ends(ch) - 1 + 3*(size-1)) / (3 * size)
		f.exp[ch][0] = uint8(first)
		if !readExponents(r, f.exp[ch][1:], first, groups, size) {
			return fresh, errExponent
		}
		if ch < f.full {
			r.pos += 2 // the largest value, for decoders with few bits
		}
	}
	return fresh, nil
}

// readExponents reads groups of three exponents, clause 6.1.3. Each is for
// size values. It reports whether they are in range.
func readExponents(r *bitReader, dst []uint8, last, groups, size int) bool {
	bad := 0
	for range groups {
		g := r.read(7)
		bad |= 124 - g
		for _, d := range [3]int{g / 25, g / 5 % 5, g % 5} {
			last += d - 2
			bad |= last | (24 - last)
			n := min(size, len(dst))
			for i := range dst[:n] {
				dst[i] = uint8(last)
			}
			dst = dst[n:]
		}
	}
	return bad >= 0
}

func (f *frame) readAllocation(blk int) error {
	r := &f.r
	p := &f.next
	if f.allocModel && r.bit() {
		p.model(r.read(2), r.read(2), r.read(2), r.read(2), r.read(3))
		p.slowDecay >>= f.halvings
		p.fastDecay >>= f.halvings
	} else if f.allocModel && blk == 0 {
		return errStrategy
	} else if !f.allocModel {
		p.model(2, 1, 1, 2, 7)
	}
	if err := f.readOffsets(blk); err != nil {
		return err
	}
	if f.coupled {
		if f.enhanced && f.leakFirst || r.bit() {
			f.fastLeak = int32(r.read(3))<<8 + 768
			f.slowLeak = int32(r.read(3))<<8 + 768
		} else if f.leakFirst {
			return errStrategy
		}
		f.leakFirst = false
	}
	if !f.deltas || !r.bit() {
		return nil
	}
	// Changes that the encoder asks for, clause 6.2.2.6.
	var how [coupling + 1]int
	if f.coupled {
		how[coupling] = r.read(2)
	}
	for ch := range f.full {
		how[ch] = r.read(2)
	}
	first := func(ch int) int {
		if ch == coupling {
			return int(bandOf[f.cplStart])
		}
		return 0
	}
	change := func(ch int) bool {
		if how[ch] == 0 {
			return true
		}
		f.delta[ch] = [50]int8{}
		if how[ch] == 2 {
			return true
		}
		band := 0 // from the first of the channel, also when coupling moves later
		for range r.read(3) + 1 {
			band += r.read(5)
			n, v := r.read(4), r.read(3)
			if v >= 4 {
				v++
			}
			if first(ch)+band+n > 50 {
				return false
			}
			for range n {
				f.delta[ch][band] = int8(v - 4)
				band++
			}
		}
		return how[ch] == 1
	}
	if f.coupled && !change(coupling) {
		return errDelta
	}
	for ch := range f.full {
		if !change(ch) {
			return errDelta
		}
	}
	return nil
}

// model sets what tables 6.6 to 6.10 have for the codes.
func (a *allocation) model(slowDecay, fastDecay, slowGain, knee, floor int) {
	a.slowDecay = int32(0x0f + 2*slowDecay)
	a.fastDecay = int32(0x3f + 20*fastDecay)
	a.slowGain = [4]int32{0x540, 0x4d8, 0x478, 0x410}[slowGain]
	a.knee = [4]int32{0, 0x700, 0x900, 0xb00}[knee]
	a.floor = [8]int32{0x2f0, 0x2b0, 0x270, 0x230, 0x1f0, 0x170, 0xf0, -0x800}[floor]
}

// readOffsets reads how many bits the channels get.
func (f *frame) readOffsets(blk int) error {
	r := &f.r
	if !f.enhanced {
		if !r.bit() {
			if blk == 0 {
				return errStrategy
			}
			return nil
		}
		f.coarse = r.read(6)
		if f.coupled {
			f.fine[coupling], f.fast[coupling] = r.read(4), r.read(3)
		}
		for ch := range f.coded() {
			f.fine[ch], f.fast[ch] = r.read(4), r.read(3)
		}
		return nil
	}
	if f.offsets > 0 && (blk == 0 || r.bit()) {
		f.coarse = r.read(6)
		if f.offsets == 1 {
			fine := r.read(4)
			for ch := range f.fine {
				f.fine[ch] = fine
			}
		} else {
			if f.coupled {
				f.fine[coupling] = r.read(4)
			}
			for ch := range f.coded() {
				f.fine[ch] = r.read(4)
			}
		}
	}
	told := f.fastGains && r.bit()
	read := func() int {
		if told {
			return r.read(3)
		}
		return 4
	}
	if f.coupled {
		f.fast[coupling] = read()
	}
	for ch := range f.coded() {
		f.fast[ch] = read()
	}
	if f.kind == independent {
		r.skipIf(10) // for a converter to AC-3
	}
	return nil
}

// allocate brings the bit allocation up to date.
func (f *frame) allocate(fresh [coupling + 1]bool) {
	none := f.coarse == 0
	each := func(do func(ch int)) {
		for ch := range f.coded() {
			do(ch)
		}
		if f.coupled {
			do(coupling)
		}
	}
	each(func(ch int) { none = none && f.fine[ch] == 0 })
	each(func(ch int) {
		a := f.next
		a.none = none
		a.hybrid = f.hybrid[ch]
		a.fastGain = int32(f.fast[ch]+1) * 0x80
		a.offset = int32((f.coarse-15)<<4+f.fine[ch]) << 2
		a.delta = f.delta[ch]
		if ch == coupling {
			a.start, a.end = int16(f.cplStart), int16(f.cplEnd)
			a.fastLeak, a.slowLeak = f.fastLeak, f.slowLeak
		} else {
			a.end = int16(f.ends(ch))
		}
		if fresh[ch] || a != f.alloc[ch] {
			f.alloc[ch] = a
			a.run(&f.quant[ch], &f.exp[ch])
		}
	})
}

// readMantissas reads the values of a block and makes the spectra of all
// channels.
func (f *frame) readMantissas(blk int) {
	f.m.begin()
	coupled := false
	for ch := range f.coded() {
		dither := ch < f.full && f.dither[ch]
		f.values(blk, ch, &f.coef[ch], &f.coef[ch][blk], dither)
		if ch < f.full && f.inCoupling[ch] {
			if !coupled {
				coupled = true
				f.values(blk, coupling, f.hybridCoupling(), &f.cpl, false)
			}
			f.decouple(blk, ch)
		}
	}
	if f.mode == 2 {
		f.unmatrix(blk)
	}
	for ch := range f.coded() {
		out := &f.coef[ch][blk]
		end := f.ends(ch)
		if ch < f.full && f.inCoupling[ch] {
			end = f.cplEnd
		}
		if ch < f.full && f.extension.on[ch] {
			end = f.extension.apply(out, ch, f.extAttenuate[ch], f.m)
		}
		clear(out[end:])
	}
}

func (f *frame) hybridCoupling() *[maxBlocks][256]float32 {
	if f.hybrid[coupling] && f.cplHybrid == nil {
		f.cplHybrid = new([maxBlocks][256]float32)
	}
	return f.cplHybrid
}

// values reads those of a channel into out, or in the first block those of
// all blocks into six.
func (f *frame) values(blk, ch int, six *[maxBlocks][256]float32, out *[256]float32, dither bool) {
	start, end := int(f.alloc[ch].start), int(f.alloc[ch].end)
	exp, quant := &f.exp[ch], &f.quant[ch]
	if !f.hybrid[ch] {
		f.m.read(&f.r, start, end, exp, quant, out, dither)
		return
	}
	if blk == 0 {
		readHybrid(&f.r, start, end, exp, quant, six)
	}
	if &six[blk] != out {
		copy(out[start:end], six[blk][start:end])
	}
	if dither {
		for i := start; i < end; i++ {
			if quant[i] == 0 {
				out[i] = f.m.noise() * scales[exp[i]&31]
			}
		}
	}
}

// decouple makes the high notes of a channel, clause 6.4. Values without bits
// are noise of its own.
func (f *frame) decouple(blk, ch int) {
	out := &f.coef[ch][blk]
	exp, quant := &f.exp[coupling], &f.quant[coupling]
	at := f.cplStart
	for b, n := range f.cplBands.size[:f.cplBands.n] {
		g := f.cplGain[ch][b]
		if ch == 1 && f.phases && f.cplFlip[b] {
			g = -g
		}
		for i := at; i < at+n; i++ {
			out[i] = f.cpl[i] * g
			if quant[i] == 0 && f.dither[ch] {
				out[i] = f.m.noise() * scales[exp[i]&31] * g
			}
		}
		at += n
	}
}

// unmatrix makes left and right of sum and difference.
func (f *frame) unmatrix(blk int) {
	l, r := &f.coef[0][blk], &f.coef[1][blk]
	end := min(f.ends(0), f.ends(1))
	for i, on := range f.rematrix {
		if !on {
			continue
		}
		from := [5]int{13, 25, 37, 61, 253}
		for j := from[i]; j < min(from[i+1], end); j++ {
			l[j], r[j] = l[j]+r[j], l[j]-r[j]
		}
	}
}
