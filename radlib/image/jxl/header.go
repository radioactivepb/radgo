package jxl

import "math/bits"

// maxSide bounds width and height where only the format does. Positions fit
// into 32 bits.
const maxSide = 1 << 30

// bitDepth says what the samples are: integers, or floating point numbers if
// exponent isn't 0.
type bitDepth struct {
	bits     int
	exponent int
}

type extraType uint8

const (
	extraAlpha extraType = iota
	extraDepth
	extraSpot
	extraMask
	extraBlack
	extraCFA
	extraThermal
	extraUnknown  = 15
	extraOptional = 16
)

type extraChannel struct {
	kind       extraType
	depth      bitDepth
	shift      uint // it is smaller than the picture by this power of 2
	associated bool // alpha: the colors are multiplied with it
	spot       [4]float32
}

type transferFunction uint8

const (
	transferGamma   transferFunction = 0 // colorEncoding.gamma
	transfer709     transferFunction = 1
	transferUnknown transferFunction = 2
	transferLinear  transferFunction = 8
	transferSRGB    transferFunction = 13
	transferPQ      transferFunction = 16
	transferDCI     transferFunction = 17
	transferHLG     transferFunction = 18
)

const (
	primariesSRGB   = 1
	primariesCustom = 2
	primaries2100   = 9
	primariesP3     = 11
	whiteD65        = 1
	whiteCustom     = 2
	whiteE          = 10
	whiteDCI        = 11

	spaceRGB     = 0
	spaceGray    = 1
	spaceXYB     = 2
	spaceUnknown = 3
)

type xy struct{ x, y float64 }

// colorEncoding says what the numbers of a picture mean. If icc is set, the
// profile says that, and only space counts.
type colorEncoding struct {
	icc       bool
	space     uint8
	white     uint8
	whiteXY   xy
	primaries uint8
	rgb       [3]xy
	transfer  transferFunction
	gamma     float64
	intent    uint8
}

type imageHeader struct {
	width, height int
	orientation   int
	preview       [2]int
	animated      bool
	ticks         [2]uint32 // in a second, as a fraction
	loops         uint32
	timecodes     bool
	depth         bitDepth
	extra         []extraChannel
	xyb           bool
	color         colorEncoding
	intensity     float32 // of white, in cd/m2
	minNits       float32
	linearBelow   float32
	relative      bool // linearBelow is a part of the brightest

	opsin     [9]float32
	opsinBias [3]float32
	quantBias [4]float32
	weights2  [15]float32
	weights4  [55]float32
	weights8  [210]float32

	profile []byte
}

func (h *imageHeader) colors() int {
	if h.color.space == spaceGray {
		return 1
	}
	return 3
}

func (h *imageHeader) alpha() int {
	for i := range h.extra {
		if h.extra[i].kind == extraAlpha {
			return i
		}
	}
	return -1
}

func aspect(ratio uint32, height int) int {
	r := [8][2]int64{{0, 1}, {1, 1}, {12, 10}, {4, 3}, {3, 2}, {16, 9}, {5, 4}, {2, 1}}[ratio]
	return int(int64(height) * r[0] / r[1])
}

func readSize(r *bitReader) (width, height int) {
	small := r.bool()
	side := func() int {
		if small {
			return 8 * int(r.bits(5)+1)
		}
		return int(r.u32(dist{9, 1}, dist{13, 1}, dist{18, 1}, dist{30, 1}))
	}
	height = side()
	if ratio := r.bits(3); ratio != 0 {
		width = aspect(ratio, height)
	} else {
		width = side()
	}
	if width > maxSide || height > maxSide || width == 0 {
		tooLarge("%d x %d", width, height)
	}
	return
}

func readPreviewSize(r *bitReader) (width, height int) {
	div8 := r.bool()
	side := func() int {
		if div8 {
			return 8 * int(r.u32(dist{0, 16}, dist{0, 32}, dist{5, 1}, dist{9, 33}))
		}
		return int(r.u32(dist{6, 1}, dist{8, 65}, dist{10, 321}, dist{12, 1345}))
	}
	height = side()
	if ratio := r.bits(3); ratio != 0 {
		return aspect(ratio, height), height
	}
	return side(), height
}

func readBitDepth(r *bitReader) (d bitDepth) {
	if !r.bool() {
		d.bits = int(r.u32(dist{0, 8}, dist{0, 10}, dist{0, 12}, dist{6, 1}))
		if d.bits > 31 {
			fail("samples of %d bits", d.bits)
		}
		return d
	}
	d.bits = int(r.u32(dist{0, 32}, dist{0, 16}, dist{0, 24}, dist{6, 1}))
	d.exponent = int(r.bits(4)) + 1
	if m := d.bits - d.exponent - 1; d.exponent < 2 || d.exponent > 8 || m < 2 || m > 23 {
		fail("numbers of %d bits with an exponent of %d", d.bits, d.exponent)
	}
	return d
}

func skipName(r *bitReader) {
	n := r.u32(dist{0, 0}, dist{4, 0}, dist{5, 16}, dist{10, 48})
	for range n {
		r.bits(8)
	}
}

func readExtra(r *bitReader) (e extraChannel) {
	if r.bool() {
		e.depth.bits = 8
		return e
	}
	kind := r.enum()
	e.depth = readBitDepth(r)
	if e.shift = uint(r.u32(dist{0, 0}, dist{0, 3}, dist{0, 4}, dist{3, 1})); e.shift > 3 {
		fail("extra channel is too small")
	}
	skipName(r)
	switch kind {
	case uint32(extraAlpha):
		e.associated = r.bool()
	case uint32(extraSpot):
		for i := range e.spot {
			e.spot[i] = r.f16()
		}
	case uint32(extraCFA):
		r.u32(dist{0, 1}, dist{2, 0}, dist{4, 3}, dist{8, 19})
	case uint32(extraDepth), uint32(extraMask), uint32(extraBlack), uint32(extraThermal), extraOptional:
	default:
		refuse("extra channel of an unknown type")
	}
	e.kind = extraType(kind)
	return e
}

func readXY(r *bitReader) xy {
	v := func() float64 {
		return float64(unpackSigned(r.u32(dist{19, 0}, dist{19, 1 << 19}, dist{20, 1 << 20}, dist{21, 1 << 21}))) / 1e6
	}
	x := v()
	return xy{x, v()}
}

func readColor(r *bitReader) colorEncoding {
	c := colorEncoding{white: whiteD65, primaries: primariesSRGB, transfer: transferSRGB, intent: 1}
	if r.bool() {
		return c
	}
	c.icc = r.bool()
	space := r.enum()
	if space > spaceUnknown {
		fail("color space %d", space)
	}
	c.space = uint8(space)
	if c.icc {
		return c
	}
	if c.space != spaceXYB {
		switch white := r.enum(); white {
		case whiteCustom:
			c.whiteXY = readXY(r)
			fallthrough
		case whiteD65, whiteE, whiteDCI:
			c.white = uint8(white)
		default:
			fail("white point %d", white)
		}
	}
	if c.space != spaceXYB && c.space != spaceGray {
		switch p := r.enum(); p {
		case primariesCustom:
			for i := range c.rgb {
				c.rgb[i] = readXY(r)
			}
			fallthrough
		case primariesSRGB, primaries2100, primariesP3:
			c.primaries = uint8(p)
		default:
			fail("primaries %d", p)
		}
	}
	if c.space == spaceXYB {
		c.transfer, c.gamma = transferGamma, 1./3
	} else if r.bool() {
		g := r.bits(24)
		if g > 1e7 || uint64(g)*8192 < 1e7 {
			fail("gamma")
		}
		c.transfer, c.gamma = transferGamma, float64(g)/1e7
	} else {
		switch t := r.enum(); transferFunction(t) {
		case transfer709, transferLinear, transferSRGB, transferPQ, transferDCI, transferHLG:
			c.transfer = transferFunction(t)
		default:
			fail("transfer function %d", t)
		}
	}
	intent := r.enum()
	if intent > 3 || c.space == spaceUnknown {
		fail("color space")
	}
	c.intent = uint8(intent)
	return c
}

// readImageHeader reads what comes before the first frame.
func readImageHeader(r *bitReader) *imageHeader {
	if r.bits(16) != 0x0aff {
		fail("no JPEG XL signature")
	}
	h := &imageHeader{
		orientation: 1, intensity: 255, xyb: true,
		depth:     bitDepth{bits: 8},
		color:     colorEncoding{white: whiteD65, primaries: primariesSRGB, transfer: transferSRGB, intent: 1},
		opsin:     [9]float32{11.031566901960783, -9.866943921568629, -0.16462299647058826, -3.254147380392157, 4.418770392156863, -0.16462299647058826, -3.6588512862745097, 2.7129230470588235, 1.9459282392156863},
		quantBias: [4]float32{1 - 0.05465007330715401, 1 - 0.07005449891748593, 1 - 0.049935103337343655, 0.145},
		weights2:  upsampling2,
		weights4:  upsampling4,
		weights8:  upsampling8,
	}
	for i := range h.opsinBias {
		h.opsinBias[i] = -0.0037930732552754493
	}
	h.width, h.height = readSize(r)
	if !r.bool() {
		more := r.bool()
		if more {
			h.orientation = int(r.bits(3)) + 1
			if r.bool() {
				readSize(r) // the size to show it at
			}
			if r.bool() {
				h.preview[0], h.preview[1] = readPreviewSize(r)
			}
			if h.animated = r.bool(); h.animated {
				h.ticks[0] = r.u32(dist{0, 100}, dist{0, 1000}, dist{10, 1}, dist{30, 1})
				h.ticks[1] = r.u32(dist{0, 1}, dist{0, 1001}, dist{8, 1}, dist{10, 1})
				h.loops = r.u32(dist{0, 0}, dist{3, 0}, dist{16, 0}, dist{32, 0})
				h.timecodes = r.bool()
			}
		}
		h.depth = readBitDepth(r)
		r.bool() // 16 bits are enough for the modular mode
		n := int(r.u32(dist{0, 0}, dist{0, 1}, dist{4, 2}, dist{12, 1}))
		for range n {
			h.extra = append(h.extra, readExtra(r))
			r.check()
		}
		h.xyb = r.bool()
		h.color = readColor(r)
		if more && !r.bool() {
			h.intensity = r.f16()
			h.minNits = r.f16()
			h.relative = r.bool()
			h.linearBelow = r.f16()
			if h.intensity <= 0 || h.minNits < 0 || h.minNits > h.intensity || h.linearBelow < 0 || h.relative && h.linearBelow > 1 {
				fail("tone mapping")
			}
		}
		r.extensions()
	}
	if !r.bool() {
		if h.xyb && !r.bool() {
			for _, v := range [][]float32{h.opsin[:], h.opsinBias[:], h.quantBias[:]} {
				for i := range v {
					v[i] = r.f16()
				}
			}
		}
		custom := r.bits(3)
		for i, v := range [][]float32{h.weights2[:], h.weights4[:], h.weights8[:]} {
			if custom>>i&1 != 0 {
				for k := range v {
					v[k] = r.f16()
				}
			}
		}
	}
	r.check()
	if h.color.icc {
		if h.profile = readICC(r); len(h.profile) == 0 {
			fail("color profile is empty")
		}
	}
	r.align()
	r.check()
	return h
}

type frameType uint8

const (
	frameRegular frameType = iota
	frameDC                // an eighth of a later frame
	frameReference
	frameSkipProgressive
)

const (
	flagNoise           = 1
	flagPatches         = 2
	flagSplines         = 16
	flagUseDC           = 32
	flagNoDCSmoothing   = 128
	maxPasses           = 11
	blendReplace        = 0
	blendAdd            = 1
	blendBlend          = 2
	blendMulAdd         = 3
	blendMul            = 4
	transformXYB        = 0
	transformNone       = 1
	transformYCbCr      = 2
	groupDim            = 256
	maxSections         = 1 << 16
	maxChannels         = 1 << 14
	epfSharpnessEntries = 8
)

type blending struct {
	mode   uint8
	alpha  int
	clamp  bool
	source int
}

type loopFilter struct {
	gab        bool
	gabWeights [3][2]float32

	epf          int // iterations
	sharpness    [epfSharpnessEntries]float32
	channelScale [3]float32
	quantMul     float32
	pass0Scale   float32
	pass2Scale   float32
	borderMul    float32
	sigmaModular float32
}

type frameHeader struct {
	kind       frameType
	modular    bool
	flags      uint64
	transform  uint8
	shiftH     [3]uint // how much smaller the planes are: Cb, Y, Cr
	shiftV     [3]uint
	maxH, maxV uint
	samplingH  [3]uint // what those are made of
	samplingV  [3]uint
	upsampling int
	extraUp    []int
	groupShift uint
	xqm, bqm   int
	passes     int
	downsample []int // pairs: the factor, and the last pass for it
	lastPass   []int
	shift      [maxPasses]uint
	dcLevel    int
	x0, y0     int
	customSize bool
	blend      blending
	extraBlend []blending
	duration   uint32
	last       bool
	saveAs     int
	saveBefore bool // the color transform
	filter     loopFilter

	// What follows from the rest.
	fullWidth, fullHeight int // with upsampling
	width, height         int
	blocksX, blocksY      int
	groupSize             int
	groupsX, groupsY      int
	dcGroupsX, dcGroupsY  int
}

func readBlending(r *bitReader, extra int, partial bool) (b blending) {
	b.mode = uint8(r.u32(dist{0, blendReplace}, dist{0, blendAdd}, dist{0, blendBlend}, dist{2, 3}))
	if b.mode > blendMul {
		fail("blend mode %d", b.mode)
	}
	alpha := extra > 0 && (b.mode == blendBlend || b.mode == blendMulAdd)
	if alpha {
		if b.alpha = int(r.u32(dist{0, 0}, dist{0, 1}, dist{0, 2}, dist{3, 3})); b.alpha >= extra {
			fail("alpha channel of a blend")
		}
	}
	if alpha || b.mode == blendMul {
		b.clamp = r.bool()
	}
	if b.mode != blendReplace || partial {
		b.source = int(r.bits(2))
	}
	return b
}

func readPasses(r *bitReader, f *frameHeader) {
	f.passes = int(r.u32(dist{0, 1}, dist{0, 2}, dist{0, 3}, dist{3, 4}))
	if f.passes == 1 {
		return
	}
	n := int(r.u32(dist{0, 0}, dist{0, 1}, dist{0, 2}, dist{1, 3}))
	if n >= f.passes {
		fail("passes")
	}
	for i := range f.passes - 1 {
		f.shift[i] = uint(r.bits(2))
	}
	for i := range n {
		f.downsample = append(f.downsample, 1<<r.bits(2))
		if i > 0 && f.downsample[i] >= f.downsample[i-1] {
			fail("passes")
		}
	}
	for i := range n {
		f.lastPass = append(f.lastPass, int(r.u32(dist{0, 0}, dist{0, 1}, dist{0, 2}, dist{3, 0})))
		if i > 0 && f.lastPass[i] <= f.lastPass[i-1] || f.lastPass[i] >= f.passes {
			fail("passes")
		}
	}
}

func readLoopFilter(r *bitReader, modular bool) loopFilter {
	l := loopFilter{
		gab: true, epf: 2, channelScale: [3]float32{40, 5, 3.5},
		quantMul: 0.46, pass0Scale: 0.9, pass2Scale: 6.5, borderMul: 2. / 3, sigmaModular: 1,
	}
	for i := range l.gabWeights {
		l.gabWeights[i] = [2]float32{1.1 * 0.104699568, 1.1 * 0.055680538}
	}
	for i := range l.sharpness {
		l.sharpness[i] = float32(i) / (epfSharpnessEntries - 1)
	}
	if r.bool() {
		return l
	}
	if l.gab = r.bool(); l.gab && r.bool() {
		for i := range l.gabWeights {
			w := [2]float32{r.f16(), r.f16()}
			if s := 1 + 4*(w[0]+w[1]); s > -1e-8 && s < 1e-8 {
				fail("weights of the smoothing filter")
			}
			l.gabWeights[i] = w
		}
	}
	if l.epf = int(r.bits(2)); l.epf > 0 {
		if !modular && r.bool() {
			for i := range l.sharpness {
				l.sharpness[i] = r.f16()
			}
		}
		if r.bool() {
			for i := range l.channelScale {
				l.channelScale[i] = r.f16()
			}
			r.f16()
			r.f16()
		}
		if r.bool() {
			if !modular {
				l.quantMul = r.f16()
			}
			l.pass0Scale = r.f16()
			l.pass2Scale = r.f16()
			l.borderMul = r.f16()
		}
		if modular {
			if l.sigmaModular = r.f16(); l.sigmaModular < 1e-8 {
				fail("strength of the edge-preserving filter")
			}
		}
	}
	r.extensions()
	return l
}

func readFrameHeader(r *bitReader, h *imageHeader, preview bool) *frameHeader {
	f := &frameHeader{passes: 1, upsampling: 1, groupShift: 1, xqm: 2, bqm: 2, last: true, transform: transformXYB}
	width, height := h.width, h.height
	if preview {
		width, height = h.preview[0], h.preview[1]
	}
	f.extraUp = make([]int, len(h.extra))
	f.extraBlend = make([]blending, len(h.extra))
	for i := range f.extraUp {
		f.extraUp[i] = 1 << h.extra[i].shift
	}
	if r.bool() { // all as usual
		if f.xqm = 3; !h.xyb {
			f.transform = transformNone
		}
		f.filter = readLoopFilter(newBitReader([]byte{1}), false)
		f.layout(width, height)
		return f
	}
	f.kind = frameType(r.bits(2))
	if preview && f.kind != frameRegular {
		fail("preview")
	}
	f.modular = r.bool()
	f.flags = r.u64()
	if !h.xyb {
		f.transform = transformNone
		if r.bool() {
			f.transform = transformYCbCr
		}
	}
	if f.transform == transformYCbCr && f.flags&flagUseDC == 0 {
		var ch, cv [3]uint
		for i := range 3 {
			mode := r.bits(2)
			ch[i] = uint(mode&1 ^ mode>>1) // 1 and 2
			cv[i] = uint(mode & 1)         // 1 and 3
			f.maxH, f.maxV = max(f.maxH, ch[i]), max(f.maxV, cv[i])
		}
		for i := range 3 {
			f.shiftH[i], f.shiftV[i] = f.maxH-ch[i], f.maxV-cv[i]
		}
		f.samplingH, f.samplingV = ch, cv
	}
	if f.flags&flagUseDC == 0 {
		f.upsampling = 1 << r.bits(2)
		for i := range f.extraUp {
			if f.extraUp[i] = 1 << r.bits(2) << h.extra[i].shift; f.extraUp[i] < f.upsampling || f.extraUp[i] > 8 {
				fail("size of an extra channel")
			}
		}
	}
	if f.modular {
		f.groupShift = uint(r.bits(2))
	} else if h.xyb {
		f.xqm, f.bqm = int(r.bits(3)), int(r.bits(3))
	}
	if f.kind != frameReference {
		readPasses(r, f)
	}
	partial := false
	shown := f.kind == frameRegular || f.kind == frameSkipProgressive
	if f.kind == frameDC {
		f.dcLevel = int(r.bits(2)) + 1
	} else if f.customSize = r.bool(); f.customSize {
		side := func() uint32 { return r.u32(dist{8, 0}, dist{11, 256}, dist{14, 2304}, dist{30, 18688}) }
		if shown {
			f.x0 = int(unpackSigned(side()))
			f.y0 = int(unpackSigned(side()))
		}
		w, ht := int(side()), int(side())
		if w == 0 || ht == 0 {
			fail("frame without a size")
		}
		if w > maxSide || ht > maxSide {
			tooLarge("frame of %d x %d", w, ht)
		}
		partial = shown && (f.x0 > 0 || f.y0 > 0 || w+f.x0 < width || ht+f.y0 < height)
		width, height = w, ht
	}
	if shown {
		f.blend = readBlending(r, len(h.extra), partial)
		all := f.blend.mode == blendReplace
		for i := range f.extraBlend {
			f.extraBlend[i] = readBlending(r, len(h.extra), partial)
			all = all && f.extraBlend[i].mode == blendReplace
		}
		if preview && (!all || f.customSize) {
			fail("preview")
		}
		if h.animated {
			f.duration = r.u32(dist{0, 0}, dist{0, 1}, dist{8, 0}, dist{32, 0})
			if h.timecodes {
				r.bits(32)
			}
		}
		f.last = r.bool()
	} else {
		f.last = false
	}
	if f.kind != frameDC && !f.last {
		f.saveAs = int(r.bits(2))
	}
	switch {
	case f.kind == frameDC:
		f.saveBefore = true
	case f.kind == frameReference:
		if f.saveBefore = r.bool(); !f.saveBefore && (width < h.width || height < h.height) {
			fail("size of a reference frame")
		}
	case f.referenced() && f.blend.mode == blendReplace && !partial:
		f.saveBefore = r.bool()
	}
	skipName(r)
	f.filter = readLoopFilter(r, f.modular)
	r.extensions()
	r.check()
	f.layout(width, height)
	return f
}

// referenced reports whether later frames can use this one.
func (f *frameHeader) referenced() bool {
	return !f.last && f.kind != frameDC && (f.duration == 0 || f.saveAs != 0)
}

func (f *frameHeader) shown() bool { return f.kind == frameRegular || f.kind == frameSkipProgressive }

func divCeil(a, b int) int { return (a + b - 1) / b }

func (f *frameHeader) layout(width, height int) {
	if f.dcLevel > 0 {
		width, height = divCeil(width, 1<<(3*f.dcLevel)), divCeil(height, 1<<(3*f.dcLevel))
	}
	f.fullWidth, f.fullHeight = width, height
	f.width, f.height = divCeil(width, f.upsampling), divCeil(height, f.upsampling)
	f.blocksX = divCeil(f.width, 8<<f.maxH) << f.maxH
	f.blocksY = divCeil(f.height, 8<<f.maxV) << f.maxV
	f.groupSize = groupDim / 2 << f.groupShift
	f.groupsX, f.groupsY = divCeil(f.width, f.groupSize), divCeil(f.height, f.groupSize)
	f.dcGroupsX, f.dcGroupsY = divCeil(f.blocksX, f.groupSize), divCeil(f.blocksY, f.groupSize)
}

func (f *frameHeader) groups() int   { return f.groupsX * f.groupsY }
func (f *frameHeader) dcGroups() int { return f.dcGroupsX * f.dcGroupsY }

// readSections reads the table of contents: where each section of the frame is.
// The sections follow.
func readSections(r *bitReader, f *frameHeader) [][]byte {
	n := 1
	if groups := int64(f.groupsX) * int64(f.groupsY); groups > maxSections {
		tooLarge("%d groups", groups)
	} else if groups > 1 || f.passes > 1 {
		n = 2 + f.dcGroups() + f.groups()*f.passes
	}
	if n > maxSections {
		tooLarge("%d sections", n)
	}
	if 12*n > 8*len(r.data)-r.consumed() {
		fail("unexpected end")
	}
	var order []uint32
	if r.bool() {
		s := newSymbols(readCode(r, 8, false), r, 0)
		order = readPermutation(s, 0, n)
		s.end()
	}
	r.align()
	sizes := make([]int, n)
	for i := range sizes {
		sizes[i] = int(r.u32(dist{10, 0}, dist{14, 1024}, dist{22, 17408}, dist{30, 4211712}))
	}
	r.align()
	r.check()
	at := r.consumed() / 8
	rest := r.data[at:]
	stored := make([][]byte, n)
	for i, size := range sizes {
		if size > len(rest) {
			fail("unexpected end")
		}
		stored[i], rest = rest[:size:size], rest[size:]
		at += size
	}
	*r = bitReader{data: r.data, at: at}
	if order == nil {
		return stored
	}
	sections := make([][]byte, n)
	for i, k := range order {
		sections[i] = stored[k]
	}
	return sections
}

func log2Ceil(n int) int { return bits.Len(uint(n - 1)) }

func log2Floor(n int) int { return bits.Len(uint(n)) - 1 }
