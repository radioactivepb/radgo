package jxl

import "math"

// decoder goes through the frames of a picture.
type decoder struct {
	h      *imageHeader
	r      *bitReader
	colors *colorOut
	pixels int // the most in a frame
	left   int // in all further frames
	index  int // of the frame that is to be seen next, for the noise
	hidden int // frames since then
	refs   [4]*picture
	dcs    [4]*picture
}

// frame is one in the making.
type frame struct {
	*decoder
	f        *frameHeader
	sections [][]byte
	dcQuant  [3]float32
	modular  planes // of the whole frame
	tree     *tree
	pic      *picture
	patches  []patch
	splines  *splines
	noise    *noise
	dct      *dctFrame // or nil
	jpeg     *jpegFile // to fill in instead of making a picture, or nil
	baseX    float32   // how much of the luma is in X and B
	baseB    float32
	sigma    []float32 // for the edge-preserving filter, or nil: for each block, 1 over the strength
}

// newDecoder begins with the data after the image header.
func newDecoder(h *imageHeader, r *bitReader, pixels, total int) *decoder {
	d := &decoder{h: h, r: r, pixels: pixels, left: total}
	d.colors = h.colorOut()
	if h.preview[0] > 0 {
		readSections(r, readFrameHeader(r, h, true))
		r.check()
	}
	return d
}

// next returns the next picture to show and its frame header, or nil after the
// last.
func (d *decoder) next() (*picture, *frameHeader) {
	for {
		f := readFrameHeader(d.r, d.h, false)
		p := d.decode(f)
		if f.shown() && (f.last || f.duration > 0) {
			return p, f
		}
		if f.last {
			fail("no picture")
		}
	}
}

// A picture can have 5 numbers for each allowed pixel, such as colors and two
// more channels, and the frames that are kept for later ones 12.
const (
	maxNumbers = 5
	maxKept    = 12
)

// charge checks the size of a frame before anything is made for it.
func (d *decoder) charge(f *frameHeader) {
	n := int64(f.fullWidth) * int64(f.fullHeight)
	if n > int64(d.pixels) {
		tooLarge("frame of %d x %d", f.fullWidth, f.fullHeight)
	}
	if f.shown() && !f.replaces() {
		n = max(n, int64(d.h.width)*int64(d.h.height)) // blend makes a whole picture
	}
	// Each channel costs about as much as a color, and something even if it is
	// small.
	if channels := 3 + int64(len(d.h.extra)); channels > maxNumbers {
		if n = max(n, 256) * channels / maxNumbers; n > int64(d.pixels) {
			tooLarge("frame of %d x %d with %d channels", f.fullWidth, f.fullHeight, channels)
		}
	}
	if n > int64(d.left) {
		tooLarge("frames together")
	}
	d.left -= int(n)
}

func (d *decoder) decode(f *frameHeader) *picture {
	fr := d.begin(f)
	fr.read()
	pic := fr.finish()
	kept := int64(0)
	for _, p := range append(d.refs[:], d.dcs[:]...) {
		if p != nil {
			kept += int64(p.w) * int64(p.h) * int64(3+len(p.extra))
		}
	}
	if kept > maxKept*int64(d.pixels) {
		tooLarge("frames that are kept")
	}
	return pic
}

// begin reads the sizes of the parts of a frame.
func (d *decoder) begin(f *frameHeader) *frame {
	d.charge(f)
	fr := &frame{decoder: d, f: f, baseB: 1, dcQuant: [3]float32{1. / 4096, 1. / 512, 1. / 256}}
	fr.sections = readSections(d.r, f)
	if f.shown() && (f.last || f.duration > 0) {
		d.index++
		d.hidden = 0
	} else {
		d.hidden++
	}
	return fr
}

// read decodes the sections.
func (fr *frame) read() {
	f := fr.f
	whole := len(fr.sections) == 1
	r := newBitReader(fr.sections[0])
	fr.global(r)
	section := func(i int) *bitReader {
		if whole {
			return r
		}
		return newBitReader(fr.sections[i])
	}
	dcGroups, groups := f.dcGroups(), f.groups()
	parallel(dcGroups, func(g int) { fr.dcGroup(g, section(1+g)) })
	if fr.dct != nil {
		fr.dct.finishDC()
		fr.dct.global(section(1 + dcGroups))
	}
	parallel(groups, func(g int) {
		r := make([]*bitReader, f.passes)
		for pass := range r {
			r[pass] = section(2 + dcGroups + pass*groups + g)
		}
		if fr.dct != nil {
			fr.dct.group(g, r)
		}
		for pass := range r {
			low, high := f.shifts(pass)
			fr.modularGroup(r[pass], g%f.groupsX*f.groupSize, g/f.groupsX*f.groupSize, f.groupSize, low, high,
				1+3*dcGroups+quantTables+groups*pass+g)
			r[pass].check()
		}
	})
	fr.sections = nil
}

// shifts says which channels a pass has: those that are smaller than the picture
// by these powers of 2.
func (f *frameHeader) shifts(pass int) (low, high int) {
	low, high = 3, 2
	for i := 0; ; i++ {
		for j, last := range f.lastPass {
			if i == last {
				low = log2Ceil(f.downsample[j])
			}
		}
		if i == f.passes-1 {
			low = 0
		}
		if i == pass {
			return low, high
		}
		high = low - 1
	}
}

// global reads what the whole frame needs.
func (fr *frame) global(r *bitReader) {
	f, h := fr.f, fr.h
	if f.flags&flagPatches != 0 {
		fr.readPatches(r)
	}
	if f.flags&flagSplines != 0 {
		fr.readSplines(r)
	}
	if f.flags&flagNoise != 0 {
		fr.noise = readNoise(r)
	}
	if !r.bool() {
		for i := range fr.dcQuant {
			if fr.dcQuant[i] = r.f16() / 128; fr.dcQuant[i] < 1e-8 {
				fail("quantizer")
			}
		}
	}
	if !f.modular {
		fr.dct = fr.newDCT(r)
	}
	r.check()

	p := &fr.modular
	p.depth = h.depth.bits
	colors := 0
	if f.modular {
		if colors = 3; h.color.space == spaceGray && f.transform == transformNone {
			colors = 1
		}
		if f.transform != transformXYB && (h.depth.bits > 32 || h.depth.bits == 32 && h.depth.exponent == 0) {
			refuse("samples of 32 bits")
		}
	}
	for c := range colors {
		ch := channel{w: f.width, h: f.height}
		if f.transform == transformYCbCr {
			ch.shiftH, ch.shiftV = int(f.shiftH[c]), int(f.shiftV[c])
			ch.w, ch.h = divCeil(f.width, 1<<ch.shiftH), divCeil(f.height, 1<<ch.shiftV)
		}
		p.channels = append(p.channels, ch)
	}
	for _, up := range f.extraUp {
		shift := log2Ceil(up) - log2Ceil(f.upsampling)
		p.channels = append(p.channels, channel{
			w: divCeil(f.fullWidth, up), h: divCeil(f.fullHeight, up), shiftH: shift, shiftV: shift,
		})
	}
	if r.bool() {
		all := colors
		if !f.modular {
			all = 3
		}
		all += len(h.extra)
		fr.tree = readTree(r, int(min(maxGlobalTree, 1024+int64(f.width)*int64(f.height)*int64(all)/16)),
			int64(f.width)*int64(f.height)*int64(all))
	}
	p.decode(r, 0, f.groupSize, fr.tree)
	r.check()
	for i := range p.channels {
		if c := &p.channels[i]; c.pix == nil {
			c.alloc()
		}
	}
}

func (fr *frame) dcGroup(g int, r *bitReader) {
	f := fr.f
	if fr.dct != nil && f.flags&flagUseDC == 0 {
		fr.dct.dcGroup(g, r)
	}
	size := f.groupSize * 8
	fr.modularGroup(r, g%f.dcGroupsX*size, g/f.dcGroupsX*size, size, 3, 1000, 1+f.dcGroups()+g)
	if fr.dct != nil {
		fr.dct.metadata(g, r)
	}
	r.check()
}

// modularGroup reads the part of a group at x0, y0 of the channels that are
// large, and smaller than the picture by between low and high powers of 2.
func (fr *frame) modularGroup(r *bitReader, x0, y0, size, low, high, stream int) {
	all := &fr.modular
	first := all.meta
	for first < len(all.channels) && all.channels[first].w <= fr.f.groupSize && all.channels[first].h <= fr.f.groupSize {
		first++
	}
	part := planes{depth: all.depth}
	type place struct{ c, x, y int }
	var places []place
	for i := first; i < len(all.channels); i++ {
		c := &all.channels[i]
		if s := min(c.shiftH, c.shiftV); s < low || s > high {
			continue
		}
		x, y := x0>>c.shiftH, y0>>c.shiftV
		w, h := min(size>>c.shiftH, c.w-x), min(size>>c.shiftV, c.h-y)
		if w <= 0 || h <= 0 {
			continue
		}
		part.channels = append(part.channels, channel{w: w, h: h, shiftH: c.shiftH, shiftV: c.shiftV})
		places = append(places, place{i, x, y})
	}
	if len(places) == 0 {
		return
	}
	part.decode(r, stream, math.MaxInt32, fr.tree)
	part.undo()
	for i, p := range places {
		from, to := &part.channels[i], &all.channels[p.c]
		for y := range from.h {
			copy(to.row(p.y + y)[p.x:], from.row(y))
		}
	}
}

// finish makes a picture of what was read.
func (fr *frame) finish() *picture {
	f, h := fr.f, fr.h
	fr.modular.undo()
	pic := &picture{w: f.fullWidth, h: f.fullHeight, extra: make([]plane, len(h.extra))}
	fr.pic = pic
	channels := fr.modular.channels
	if fr.dct != nil {
		pic.color = fr.dct.planes
	} else {
		fr.fillColors(channels)
		channels = channels[len(channels)-len(h.extra):]
	}
	for i := range pic.extra {
		pic.extra[i] = channels[i].plane(h.extra[i].depth)
	}
	fr.modular, fr.dct = planes{}, nil

	for c := range pic.color {
		p := &pic.color[c]
		if f.shiftH[c] > 0 {
			*p = doubleH(*p, f.width)
		}
		if f.shiftV[c] > 0 {
			*p = doubleV(*p, f.height)
		}
	}
	if f.filter.gab {
		fr.sharpen()
	}
	if f.filter.epf > 0 {
		fr.smooth()
	}
	late := f.upsampling > 1
	for _, up := range f.extraUp {
		late = late && up == f.upsampling
	}
	enlarge := func(p *plane, n int) { *p = h.enlarge(*p, n, f.fullWidth, f.fullHeight) }
	if !late {
		for i, up := range f.extraUp {
			enlarge(&pic.extra[i], up)
		}
	}
	if len(fr.patches) > 0 {
		fr.drawPatches()
	}
	if fr.splines != nil {
		fr.drawSplines()
	}
	if f.upsampling > 1 {
		for i := range pic.color {
			enlarge(&pic.color[i], f.upsampling)
		}
		if late {
			for i := range pic.extra {
				enlarge(&pic.extra[i], f.upsampling)
			}
		}
	}
	if fr.noise != nil {
		fr.addNoise()
	}
	if f.dcLevel > 0 {
		fr.dcs[f.dcLevel-1] = pic
		return pic
	}
	if f.saveBefore && f.referenced() {
		kept := *pic
		kept.xyb = true
		for i := range kept.color {
			kept.color[i].pix = append([]float32(nil), kept.color[i].pix...)
		}
		kept.extra = append([]plane(nil), kept.extra...)
		for i := range kept.extra {
			kept.extra[i].pix = append([]float32(nil), kept.extra[i].pix...)
		}
		fr.refs[f.saveAs] = &kept
		if !f.shown() {
			return pic
		}
	}
	switch f.transform {
	case transformYCbCr:
		pic.eachRow(ycbcrRows)
	case transformXYB:
		pic.eachRow(func(rows *[3][]float32) {
			fr.colors.xybRows(rows)
			if fr.colors.encode != nil {
				fr.colors.encode(rows)
			}
		})
	}
	if f.shown() {
		pic = fr.blend(pic)
	}
	if f.referenced() && !f.saveBefore {
		fr.refs[f.saveAs] = pic
	}
	return pic
}

// fillColors makes the colors of the channels of the modular mode.
func (fr *frame) fillColors(channels []channel) {
	h, pic := fr.h, fr.pic
	if fr.f.transform == transformXYB {
		if len(channels) < 3 {
			fail("channels")
		}
		y, x, b := &channels[0], &channels[1], &channels[2]
		for c := range pic.color {
			pic.color[c] = newPlane(y.w, y.h)
		}
		if len(x.pix) != len(y.pix) || len(b.pix) != len(y.pix) {
			fail("channels")
		}
		bands(y.h, func(y0, y1 int) {
			for i := y0 * y.w; i < y1*y.w; i++ {
				pic.color[0].pix[i] = float32(x.pix[i]) * fr.dcQuant[0]
				pic.color[1].pix[i] = float32(y.pix[i]) * fr.dcQuant[1]
				pic.color[2].pix[i] = float32(b.pix[i]+y.pix[i]) * fr.dcQuant[2]
			}
		})
		return
	}
	for c := range pic.color {
		if c > 0 && h.color.space == spaceGray && fr.f.transform == transformNone {
			pic.color[c] = pic.color[0]
			pic.color[c].pix = append([]float32(nil), pic.color[0].pix...)
			continue
		}
		pic.color[c] = channels[c].plane(h.depth)
	}
}

// plane turns samples into numbers from 0 to 1, and frees them.
func (c *channel) plane(depth bitDepth) plane {
	p := newPlane(c.w, c.h)
	pix := c.pix
	c.pix = nil
	bands(c.h, func(y0, y1 int) {
		in := pix[y0*c.w : y1*c.w]
		out := p.pix[y0*c.w:][:len(in)]
		switch {
		case depth.exponent > 0:
			for i, v := range in {
				out[i] = depth.float(uint32(v))
			}
		case depth.bits < 23:
			f := float32(1 / float64(uint32(1)<<depth.bits-1))
			for i, v := range in {
				out[i] = float32(v) * f
			}
		default:
			f := 1 / float64(uint32(1)<<depth.bits-1)
			for i, v := range in {
				out[i] = float32(float64(v) * f)
			}
		}
	})
	return p
}

// float turns the bits of a small floating point number into a number.
func (d bitDepth) float(v uint32) float32 {
	if d.bits == 32 {
		return math.Float32frombits(v)
	}
	mantissaBits := d.bits - d.exponent - 1
	sign := v >> (d.bits - 1) & 1 << 31
	v &= 1<<(d.bits-1) - 1
	exp, mantissa := int(v>>mantissaBits), v&(1<<mantissaBits-1)
	bias := 1<<(d.exponent-1) - 1
	switch {
	case exp == 1<<d.exponent-1:
		return math.Float32frombits(sign | 0xff<<23 | mantissa<<(23-mantissaBits))
	case exp == 0:
		f := math.Ldexp(float64(mantissa), 1-bias-mantissaBits)
		if sign != 0 {
			f = math.Copysign(f, -1)
		}
		return float32(f)
	}
	return math.Float32frombits(sign | uint32(exp-bias+127)<<23 | mantissa<<(23-mantissaBits))
}

// replaces reports whether a frame is all of a picture by itself.
func (f *frameHeader) replaces() bool {
	all := f.blend.mode == blendReplace && !f.customSize
	for i := range f.extraBlend {
		all = all && f.extraBlend[i].mode == blendReplace
	}
	return all
}

// blend puts a frame on what was there before.
func (fr *frame) blend(pic *picture) *picture {
	f, h := fr.f, fr.h
	modes := make([]mix, 1+len(h.extra))
	sources := make([]*picture, 1+len(h.extra))
	for i := range modes {
		b := &f.blend
		if i > 0 {
			b = &f.extraBlend[i-1]
		}
		modes[i] = mix{mode: [...]int{mixReplace, mixAdd, mixBlendAbove, mixAddAbove, mixMul}[b.mode], alpha: b.alpha, clamp: b.clamp}
		sources[i] = fr.refs[b.source]
	}
	if f.replaces() {
		return pic
	}
	out := &picture{w: h.width, h: h.height, extra: make([]plane, len(h.extra))}
	old := make([]*plane, 3+len(h.extra))
	base := make([]plane, len(old))
	for c := range old {
		base[c] = newPlane(h.width, h.height)
		if c < 3 {
			out.color[c] = base[c]
		} else {
			out.extra[c-3] = base[c]
		}
		src := sources[max(0, c-2)]
		if src == nil {
			continue
		}
		if c == 0 && src.xyb {
			fail("blending with a frame in other colors")
		}
		if src.w < h.width || src.h < h.height {
			fail("blending with a part")
		}
		if c < 3 {
			old[c] = &src.color[c]
		} else {
			old[c] = &src.extra[c-3]
		}
	}
	x0, x1 := max(0, f.x0), min(h.width, f.x0+pic.w)
	zero := make([]float32, h.width)
	bands(h.height, func(top, end int) {
		fresh := make([][]float32, len(old))
		before := make([][]float32, len(old))
		tmp := scratch(len(old), max(0, x1-x0))
		for y := top; y < end; y++ {
			for c := range old {
				row := zero
				if old[c] != nil {
					row = old[c].row(y)
				}
				copy(base[c].row(y), row[:h.width])
				before[c] = row
			}
			if y < f.y0 || y >= f.y0+pic.h || x0 >= x1 {
				continue
			}
			fresh = pic.rows(y-f.y0, x0-f.x0, x1-f.x0, fresh)
			for c := range before {
				before[c] = before[c][x0:x1]
			}
			h.blendRow(before, fresh, tmp, modes[0], modes[1:])
			for c := range base {
				copy(base[c].row(y)[x0:x1], fresh[c])
			}
		}
	})
	return out
}
