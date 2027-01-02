package jxl

import (
	"math"
	"sync"
)

// dctFrame is what a frame of cosine transforms has besides its planes.
type dctFrame struct {
	fr     *frame
	planes [3]plane
	dc     [3]plane // the averages of 8 x 8 pixels

	scale, inverseScale float32    // of all coefficients
	step                [3]float32 // of the averages

	// Contexts of a block.
	thresholds      [3][]int32 // of the averages
	quantThresholds []uint32
	blockContexts   []uint8
	contexts        int
	dcContexts      int

	// How much of the luma is in the other colors, besides what the frame has.
	factor       float32
	dcX, dcB     float32
	partX, partB []int8 // for each 64 x 64 pixels
	tilesX       int

	// For each block. A kind is doubled, and has 1 added in the first block.
	kind      []uint8
	quant     []uint8 // less 1
	dcContext []uint8 // or nil

	steps      [quantTables][]float32
	tables     [quantTables]quantTable
	histograms int
	codes      []*code
	orders     [][3 * coefficientOrders][]uint32
	largest    int // block, in coefficients
	pool       sync.Pool
}

const (
	coefficientOrders = 13
	unset             = 0xff

	nonzeroBuckets  = 37
	densityContexts = 458
)

// defaultBlockContexts is for a file that does not say otherwise.
var defaultBlockContexts = []uint8{
	0, 1, 2, 2, 3, 3, 4, 5, 6, 6, 6, 6, 6,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
	7, 8, 9, 9, 10, 11, 12, 13, 14, 14, 14, 14, 14,
}

// newDCT reads what comes before the sections.
func (fr *frame) newDCT(r *bitReader) *dctFrame {
	f := fr.f
	d := &dctFrame{fr: fr}
	global := r.u32(dist{11, 1}, dist{11, 2049}, dist{12, 4097}, dist{16, 8193})
	quantDC := r.u32(dist{0, 16}, dist{5, 1}, dist{8, 1}, dist{16, 1})
	d.scale = float32(global) / 65536
	d.inverseScale = 65536 / float32(global)
	for c := range d.step {
		if d.step[c] = d.inverseScale / float32(quantDC) * fr.dcQuant[c]; fr.jpeg != nil {
			d.step[c] = 1
		}
	}

	d.dcContexts, d.contexts, d.blockContexts = 1, 15, defaultBlockContexts
	if !r.bool() {
		for i := range d.thresholds {
			t := make([]int32, r.bits(4))
			for k := range t {
				t[k] = unpackSigned(r.u32(dist{4, 0}, dist{8, 16}, dist{16, 272}, dist{32, 65808}))
			}
			d.thresholds[i] = t
			d.dcContexts *= len(t) + 1
		}
		d.quantThresholds = make([]uint32, r.bits(4))
		for i := range d.quantThresholds {
			d.quantThresholds[i] = r.u32(dist{2, 0}, dist{3, 4}, dist{5, 12}, dist{8, 44}) + 1
		}
		n := d.dcContexts * (len(d.quantThresholds) + 1)
		if n > 64 {
			fail("contexts of blocks")
		}
		d.blockContexts = make([]uint8, 3*coefficientOrders*n)
		if d.contexts = readContextMap(r, d.blockContexts); d.contexts > 16 {
			fail("contexts of blocks")
		}
	}

	d.factor = 1. / 84
	dcX, dcB := 0, 0
	if !r.bool() {
		d.factor = 1 / float32(r.u32(dist{0, 84}, dist{0, 256}, dist{8, 2}, dist{16, 258}))
		fr.baseX = r.f16()
		fr.baseB = r.f16()
		if abs(fr.baseX) > 4 || abs(fr.baseB) > 4 {
			fail("colors from luma")
		}
		dcX, dcB = int(r.bits(8))-128, int(r.bits(8))-128
	}
	d.dcX, d.dcB = fr.baseX+float32(dcX)*d.factor, fr.baseB+float32(dcB)*d.factor
	r.check()

	for c := range d.planes {
		h, v := f.shiftH[c], f.shiftV[c]
		p := newPlane(f.blocksX*8>>h, f.blocksY*8>>v)
		p.w, p.h = divCeil(f.width, 1<<h), divCeil(f.height, 1<<v)
		d.planes[c] = p
		if f.flags&flagUseDC == 0 {
			d.dc[c] = newPlane(f.blocksX>>h, f.blocksY>>v)
		}
	}
	if f.flags&flagUseDC != 0 {
		if f.dcLevel >= len(fr.dcs) || fr.dcs[f.dcLevel] == nil {
			fail("no frame with averages")
		}
		d.dc = fr.dcs[f.dcLevel].color
		for _, p := range d.dc {
			if p.w < f.blocksX || p.h < f.blocksY {
				fail("size of the averages")
			}
		}
	}
	blocks := f.blocksX * f.blocksY
	d.kind, d.quant = make([]uint8, blocks), make([]uint8, blocks)
	for i := range d.kind {
		d.kind[i] = unset
	}
	if d.dcContexts > 1 {
		d.dcContext = make([]uint8, blocks)
	}
	d.tilesX = divCeil(f.blocksX, 8)
	tiles := d.tilesX * divCeil(f.blocksY, 8)
	d.partX, d.partB = make([]int8, tiles), make([]int8, tiles)
	if f.filter.epf > 0 {
		fr.sigma = make([]float32, blocks)
	}
	return d
}

// full reports whether the chroma planes are as large as the luma.
func (f *frameHeader) full() bool { return f.maxH == 0 && f.maxV == 0 }

// dcRect returns the place of a group of averages, in blocks.
func (f *frameHeader) dcRect(g int) (x0, y0, w, h int) {
	x0, y0 = g%f.dcGroupsX*f.groupSize, g/f.dcGroupsX*f.groupSize
	return x0, y0, min(f.groupSize, f.blocksX-x0), min(f.groupSize, f.blocksY-y0)
}

// lumaFirst is how the colors are stored.
var lumaFirst = [3]int{1, 0, 2}

func (d *dctFrame) dcGroup(g int, r *bitReader) {
	fr, f := d.fr, d.fr.f
	x0, y0, w, h := f.dcRect(g)
	mul := 1 / float32(uint(1)<<r.bits(2))
	p := planes{depth: fr.modular.depth}
	for _, c := range lumaFirst {
		p.channels = append(p.channels, channel{w: w >> f.shiftH[c], h: h >> f.shiftV[c]})
	}
	p.decode(r, 1+g, math.MaxInt32, fr.tree)
	p.undo()
	channels := [3]*channel{&p.channels[1], &p.channels[0], &p.channels[2]}
	for c, ch := range channels {
		step := d.step[c] * mul
		for y := range ch.h {
			out := d.dc[c].row(y0>>f.shiftV[c] + y)[x0>>f.shiftH[c]:][:ch.w]
			for x, v := range ch.row(y) {
				out[x] = float32(v) * step
			}
		}
	}
	if f.full() {
		for y := range h {
			xs, ys, bs := d.dc[0].row(y0 + y)[x0:][:w], d.dc[1].row(y0 + y)[x0:][:w], d.dc[2].row(y0 + y)[x0:][:w]
			for i, v := range ys {
				xs[i] += v * d.dcX
				bs[i] += v * d.dcB
			}
		}
	}
	if d.dcContext == nil {
		return
	}
	for y := range h {
		out := d.dcContext[(y0+y)*f.blocksX+x0:][:w]
		for x := range out {
			context := 0
			for _, c := range [3]int{0, 2, 1} {
				ch := channels[c]
				v := ch.row(y >> f.shiftV[c])[x>>f.shiftH[c]]
				context *= len(d.thresholds[c]) + 1
				for _, t := range d.thresholds[c] {
					if v > t {
						context++
					}
				}
			}
			out[x] = uint8(context)
		}
	}
}

// metadata reads the kinds and quantizers of the blocks.
func (d *dctFrame) metadata(g int, r *bitReader) {
	fr, f := d.fr, d.fr.f
	x0, y0, w, h := f.dcRect(g)
	count := int(r.bits(uint(log2Ceil(w*h)))) + 1
	p := planes{depth: fr.modular.depth, channels: []channel{
		{w: divCeil(w, 8), h: divCeil(h, 8), shiftH: 3, shiftV: 3},
		{w: divCeil(w, 8), h: divCeil(h, 8), shiftH: 3, shiftV: 3},
		{w: count, h: 2},
		{w: w, h: h},
	}}
	p.decode(r, 1+2*f.dcGroups()+g, math.MaxInt32, fr.tree)
	p.undo()
	for i, to := range [2][]int8{d.partX, d.partB} {
		c := &p.channels[i]
		for y := range c.h {
			out := to[(y0>>3+y)*d.tilesX+x0>>3:][:c.w]
			for x, v := range c.row(y) {
				out[x] = int8(max(-128, min(v, 127)))
			}
		}
	}
	list, quants := p.channels[2].row(0), p.channels[2].row(1)
	limit := min(f.groupSize, 256) / 8
	next := 0
	for y := range h {
		sharp := p.channels[3].row(y)
		for x := range w {
			if sharp[x] < 0 || sharp[x] >= epfSharpnessEntries {
				fail("sharpness")
			}
			at := (y0+y)*f.blocksX + x0 + x
			if d.kind[at] != unset {
				continue
			}
			if next == count {
				fail("number of blocks")
			}
			kind := list[next]
			if kind < 0 || kind >= blockKinds {
				fail("kind of a block")
			}
			k := &kinds[kind]
			if k.log > 0 && !f.full() {
				fail("large block with small chroma planes")
			}
			if x&(limit-1)+k.cols > limit || x+k.cols > w || y&(limit-1)+k.rows > limit || y+k.rows > h {
				fail("block across a border")
			}
			for by := range k.rows {
				row := d.kind[at+by*f.blocksX:][:k.cols]
				for bx := range row {
					if row[bx] != unset {
						fail("blocks on each other")
					}
					row[bx] = uint8(kind) << 1
				}
			}
			d.kind[at] |= 1
			d.quant[at] = uint8(max(0, min(quants[next], 255)))
			next++
		}
	}
	if fr.sigma == nil {
		return
	}
	for y := range h {
		for x := range w {
			at := (y0+y)*f.blocksX + x0 + x
			if d.kind[at]&1 == 0 {
				continue
			}
			k := &kinds[d.kind[at]>>1]
			sigma := f.filter.quantMul / (d.scale * (float32(d.quant[at]) + 1) * sigmaUnit)
			for by := range k.rows {
				for bx := range k.cols {
					s := sigma * f.filter.sharpness[p.channels[3].row(y + by)[x+bx]]
					fr.sigma[at+by*f.blocksX+bx] = 1 / min(-1e-4, s)
				}
			}
		}
	}
}

// finishDC smooths the averages, where that stays within what was rounded.
func (d *dctFrame) finishDC() {
	f := d.fr.f
	if f.flags&(flagNoDCSmoothing|flagUseDC) != 0 || d.fr.jpeg != nil {
		return
	}
	if f.full() {
		d.smoothDC(0, 1, 2)
		return
	}
	for c := range d.dc {
		d.smoothDC(c)
	}
}

// smoothDC does so for some colors together.
func (d *dctFrame) smoothDC(colors ...int) {
	const (
		side   = 0.20345139757231578
		corner = 0.0334829185968739
		center = 1 - 4*(side+corner)
	)
	w, h := d.dc[colors[0]].w, d.dc[colors[0]].h
	if w <= 2 || h <= 2 {
		return
	}
	var out [3]plane
	for _, c := range colors {
		out[c] = newPlane(w, h)
		copy(out[c].row(0), d.dc[c].row(0))
		copy(out[c].row(h-1), d.dc[c].row(h-1))
	}
	bands(h-2, func(y0, y1 int) {
		gaps := make([]float32, w)
		for y := y0 + 1; y < y1+1; y++ {
			for x := range gaps {
				gaps[x] = 0.5
			}
			for _, c := range colors {
				in := &d.dc[c]
				a, b, e, to := in.row(y - 1)[:w], in.row(y)[:w], in.row(y + 1)[:w], out[c].row(y)[:w]
				inverse := 1 / d.step[c]
				to[0], to[w-1] = b[0], b[w-1]
				for x := 1; x < w-1; x++ {
					v := b[x]*center + (b[x-1]+b[x+1]+a[x]+e[x])*side + (a[x-1]+a[x+1]+e[x-1]+e[x+1])*corner
					to[x] = v
					gaps[x] = max(gaps[x], abs(b[x]-v)*inverse)
				}
			}
			for _, c := range colors {
				b, to := d.dc[c].row(y)[:w], out[c].row(y)[:w]
				for x := 1; x < w-1; x++ {
					to[x] = b[x] + (to[x]-b[x])*max(0, 3-4*gaps[x])
				}
			}
		}
	})
	for _, c := range colors {
		d.dc[c] = out[c]
	}
}

var naturalOrders [coefficientOrders]func() []uint32

func init() {
	for i := range naturalOrders {
		naturalOrders[i] = sync.OnceValue(func() []uint32 {
			for k := range kinds {
				if int(kinds[k].order) == i {
					return naturalOrder(k)
				}
			}
			panic("no such order")
		})
	}
}

// global reads what the groups of coefficients have in common.
func (d *dctFrame) global(r *bitReader) {
	fr, f := d.fr, d.fr.f
	for i := range d.tables {
		d.tables[i] = quantTable{mode: quantLibrary}
	}
	if !r.bool() {
		for i := range d.tables {
			d.tables[i] = readQuantTable(r, i, func(w, h int) []channel {
				p := planes{depth: 8, channels: []channel{{w: w, h: h}, {w: w, h: h}, {w: w, h: h}}}
				p.decode(r, 1+3*f.dcGroups()+i, math.MaxInt32, fr.tree)
				p.undo()
				return p.channels
			})
		}
	}
	d.histograms = 1 + int(r.bits(uint(log2Ceil(f.groups()))))
	if n := int64(d.histograms) * int64(d.contexts) * (nonzeroBuckets + densityContexts); n > 1<<20+4*int64(f.width)*int64(f.height) {
		tooLarge("%d contexts", n)
	}

	var used [blockKinds]bool
	var usedOrders [coefficientOrders]bool
	for _, k := range d.kind {
		used[k>>1] = true
	}
	for i, u := range used {
		if !u {
			continue
		}
		k := &kinds[i]
		usedOrders[k.order] = true
		d.largest = max(d.largest, 64<<k.log)
		if t := k.table; d.steps[t] == nil {
			if d.tables[t].mode == quantLibrary {
				d.steps[t] = librarySteps[t]()
			} else {
				d.steps[t] = d.tables[t].steps(int(t))
			}
		}
	}

	if fr.jpeg != nil {
		if usedOrders != [coefficientOrders]bool{true} {
			fail("blocks are not of a JPEG")
		}
		fr.jpeg.tables(d)
	}
	d.orders = make([][3 * coefficientOrders][]uint32, f.passes)
	d.codes = make([]*code, f.passes)
	for pass := range d.codes {
		own := r.u32(dist{0, 0x5f}, dist{0, 0x13}, dist{0, 0}, dist{coefficientOrders, 0})
		var s *symbols
		if own != 0 {
			s = newSymbols(readCode(r, 8, false), r, 0)
		}
		for o := range usedOrders {
			for c := range 3 {
				to := &d.orders[pass][3*o+c]
				if own>>o&1 == 0 {
					if usedOrders[o] {
						*to = naturalOrders[o]()
					}
					continue
				}
				natural := naturalOrders[o]()
				order := readPermutation(s, len(natural)/64, len(natural))
				if !usedOrders[o] {
					continue
				}
				for i, v := range order {
					order[i] = natural[v]
				}
				*to = order
			}
		}
		if s != nil {
			s.end()
		}
		d.codes[pass] = readCode(r, d.histograms*d.contexts*(nonzeroBuckets+densityContexts), false)
		r.check()
	}
}

// frequencyContext and countContext are where the contexts of a coefficient
// begin, by its place and by how many are left that are not 0.
var frequencyContext, countContext [64]uint16

func init() {
	for i := 1; i < 64; i++ {
		switch {
		case i < 16:
			frequencyContext[i] = uint16(i - 1)
		case i < 32:
			frequencyContext[i] = uint16(15 + (i-16)/2)
		default:
			frequencyContext[i] = uint16(23 + (i-32)/4)
		}
		countContext[i] = [...]uint16{0, 31, 62, 93, 123, 152, 180, 206}[bucket(i)]
	}
}

// bucket sorts the numbers from 1 to 63 into 8 parts.
func bucket(i int) int {
	for k, last := range [...]int{1, 2, 4, 8, 12, 20, 32} {
		if i <= last {
			return k
		}
	}
	return 7
}

// groupDecoder is what a goroutine needs for the coefficients.
type groupDecoder struct {
	workspace
	quantized [3][]int32
	places    [3][]uint32 // of the coefficients that are not 0
	luma      []coefficient
	coef      []float32
	counts    []uint8 // of coefficients, for each pass, color and block
}

type coefficient struct {
	at uint32
	v  float32
}

// group decodes a group of blocks. It has a reader for each pass.
func (d *dctFrame) group(g int, readers []*bitReader) {
	f := d.fr.f
	w, _ := d.pool.Get().(*groupDecoder)
	if w == nil {
		w = &groupDecoder{coef: make([]float32, d.largest)}
		for c := range w.quantized {
			w.quantized[c] = make([]int32, d.largest)
		}
		w.counts = make([]uint8, len(readers)*3*f.groupSize*f.groupSize/64)
	}
	size := f.groupSize / 8
	x0, y0 := g%f.groupsX*size, g/f.groupsX*size
	width, height := min(size, f.blocksX-x0), min(size, f.blocksY-y0)

	streams := make([]*symbols, len(readers))
	contexts := make([][]uint8, len(readers))
	all := d.contexts * (nonzeroBuckets + densityContexts)
	for i, r := range readers {
		h := int(r.bits(uint(log2Ceil(d.histograms))))
		if h >= d.histograms {
			fail("set of codes")
		}
		contexts[i] = d.codes[i].contexts[h*all:][:all]
		streams[i] = newSymbols(d.codes[i], r, 0)
	}
	biases := &d.fr.h.quantBias
	mulX := float32(math.Pow(1.25, float64(2-f.xqm)))
	mulB := float32(math.Pow(1.25, float64(2-f.bqm)))

	for by := range height {
		y := y0 + by
		row := y*f.blocksX + x0
		for bx := range width {
			x := x0 + bx
			at := row + bx
			if d.kind[at]&1 == 0 {
				continue
			}
			kind := int(d.kind[at] >> 1)
			k := &kinds[kind]
			n := 64 << k.log
			for _, c := range lumaFirst {
				sx, sy := bx>>f.shiftH[c], by>>f.shiftV[c]
				if sx<<f.shiftH[c] != bx || sy<<f.shiftV[c] != by {
					continue
				}
				dcContext := 0
				if d.dcContext != nil {
					dcContext = int(d.dcContext[at])
				}
				context := c ^ 1
				if c == 2 {
					context = 2
				}
				context = context*coefficientOrders + int(k.order)
				context *= len(d.quantThresholds) + 1
				for _, t := range d.quantThresholds {
					// The reference program looks at the position in the chroma plane.
					if uint32(d.quant[row+sx])+1 > t {
						context++
					}
				}
				context = int(d.blockContexts[context*d.dcContexts+dcContext])
				for pass, s := range streams {
					counts := w.counts[(3*pass+c)*size*size:][:size*size]
					w.block(s, contexts[pass], counts, size, sx, sy, k, context, d.contexts,
						d.orders[pass][3*int(k.order)+c], c, f.shift[pass])
				}
			}

			if j := d.fr.jpeg; j != nil {
				luma := (*[64]int32)(w.quantized[1])
				for _, c := range [3]int{0, 2, 1} {
					sx, sy := bx>>f.shiftH[c], by>>f.shiftV[c]
					if sx<<f.shiftH[c] != bx || sy<<f.shiftV[c] != by {
						continue
					}
					part, from := int8(0), luma
					if tile := y>>3*d.tilesX + x>>3; c == 0 {
						part = d.partX[tile]
					} else if c == 2 {
						part = d.partB[tile]
					}
					if c == 1 || !f.full() {
						from = nil
					}
					sx, sy = x0>>f.shiftH[c]+sx, y0>>f.shiftV[c]+sy
					j.block(c, sx, sy, (*[64]int32)(w.quantized[c]), from, part, d.dc[c].row(sy)[sx])
				}
				for c := range w.quantized {
					clear(w.quantized[c][:64])
					w.places[c] = w.places[c][:0]
				}
				continue
			}

			scale := d.inverseScale / (float32(d.quant[at]) + 1)
			steps := d.steps[k.table]
			tile := y>>3*d.tilesX + x>>3
			w.luma = w.luma[:0]
			for _, i := range w.places[1] {
				if v := w.quantized[1][i]; v != 0 {
					w.quantized[1][i] = 0
					v := unquantize(v, biases[1], biases[3]) * steps[n+int(i)] * scale
					w.luma = append(w.luma, coefficient{i, v})
				}
			}
			w.places[1] = w.places[1][:0]
			for c := range 3 {
				sx, sy := bx>>f.shiftH[c], by>>f.shiftV[c]
				if sx<<f.shiftH[c] != bx || sy<<f.shiftV[c] != by {
					continue
				}
				coef := w.coef[:n]
				q := w.quantized[c]
				mul := steps[c*n:][:n]
				s, part := scale, float32(1)
				switch c {
				case 0:
					s *= mulX
					part = d.fr.baseX + float32(d.partX[tile])*d.factor
				case 2:
					s *= mulB
					part = d.fr.baseB + float32(d.partB[tile])*d.factor
				}
				flat := true
				for _, i := range w.places[c] {
					if v := q[i]; v != 0 {
						q[i] = 0
						coef[i] = unquantize(v, biases[c], biases[3]) * mul[i] * s
						flat = false
					}
				}
				w.places[c] = w.places[c][:0]
				if part != 0 && len(w.luma) > 0 {
					for _, l := range w.luma {
						coef[l.at] += part * l.v
					}
					flat = false
				}
				p := &d.planes[c]
				out := p.pix[((y0>>f.shiftV[c]+sy)*p.stride+x0>>f.shiftH[c]+sx)*8:]
				dc := &d.dc[c]
				averages := dc.pix[(y0>>f.shiftV[c]+sy)*dc.stride+x0>>f.shiftH[c]+sx:]
				if flat && k.log == 0 {
					v := averages[0]
					for i := range 8 {
						line := out[i*p.stride:][:8]
						for j := range line {
							line[j] = v
						}
					}
					continue
				}
				w.lowest(kind, averages, dc.stride, coef)
				w.pixels(kind, coef, out, p.stride)
				clear(coef)
			}
		}
	}
	for _, s := range streams {
		s.end()
	}
	d.pool.Put(w)
}

// unquantize returns the most likely number that was rounded to v, which is
// not 0.
func unquantize(v int32, one, rest float32) float32 {
	switch v {
	case 1:
		return one
	case -1:
		return -one
	}
	f := float32(v)
	return f - rest/f
}

// block reads the coefficients of a color of a block.
func (w *groupDecoder) block(s *symbols, contexts, counts []uint8, stride, x, y int, k *blockKind,
	context, blockContexts int, order []uint32, c int, shift uint) {
	predicted := 32
	at := y*stride + x
	switch {
	case x == 0 && y > 0:
		predicted = int(counts[at-stride])
	case x > 0 && y == 0:
		predicted = int(counts[at-1])
	case x > 0:
		predicted = (int(counts[at-stride]) + int(counts[at-1]) + 1) / 2
	}
	if predicted >= 8 {
		predicted = 4 + predicted/2
	}
	first := 1 << k.log
	left := int(s.readCode(int(contexts[predicted*blockContexts+context])))
	n := len(order)
	if left > n-first {
		fail("number of coefficients")
	}
	rounded := uint8((left + first - 1) >> k.log)
	for by := range k.rows {
		row := counts[at+by*stride:][:k.cols]
		for bx := range row {
			row[bx] = rounded
		}
	}
	if left == 0 {
		return
	}
	densities := contexts[blockContexts*nonzeroBuckets+densityContexts*context:][:densityContexts]
	previous := 1
	if left > n/16 {
		previous = 0
	}
	q, places := w.quantized[c][:n], w.places[c]
	for i := first; i < n; i++ {
		ctx := int(countContext[(left+first-1)>>k.log&63]+frequencyContext[i>>k.log&63])*2 + previous
		v := s.readCode(int(densities[ctx]))
		previous = 0
		if v == 0 {
			if left >= n-i {
				fail("number of coefficients") // no room for those that are left
			}
			continue
		}
		at := order[i]
		q[at] += unpackSigned(v) << shift
		places = append(places, at)
		previous = 1
		if left--; left == 0 {
			break
		}
	}
	w.places[c] = places
	if left != 0 {
		fail("number of coefficients")
	}
}
