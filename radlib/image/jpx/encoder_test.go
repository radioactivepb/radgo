package jpx

import (
	"context"
	"encoding/binary"
	"math/bits"
	"slices"
)

// An encoder for the tests, for what the tools that wrote the files in
// testdata do not write: components of any size and depth, packet headers
// apart from their packets. It is reversible, and takes the places of the
// blocks from the decoder's layout. OpenJPEG decodes what it writes to the
// same samples (testdata/README.md).

type testComp struct {
	depth  int
	signed bool
	dx, dy int
	v      []int32 // its samples
}

type testCoding struct {
	x0, y0, x1, y1 int
	tw, th         int // 0 for one tile
	comps          []testComp
	levels, layers int
	style          int
	block          byte // its sides are 1<<(block+4); at most 2
	precinct       byte // of all resolutions, or 0
	mct            bool
	marks          bool // SOP and EPH
	ppm, ppt       bool
	extra          []byte // more marker segments of the main header
}

// mark makes a marker segment.
func mark(m int, parts ...[]byte) []byte {
	b := slices.Concat(parts...)
	return slices.Concat(u16(m), u16(len(b)+2), b)
}

func u16(v int) []byte { return []byte{byte(v >> 8), byte(v)} }
func u32(v int) []byte { return binary.BigEndian.AppendUint32(nil, uint32(v)) }

func (e *testCoding) encode() []byte {
	tw, th := e.tw, e.th
	if tw == 0 {
		tw, th = e.x1, e.y1
	}
	var comps []byte
	deepest := 0
	for _, c := range e.comps {
		comps = append(comps, byte(c.depth-1|b2i(c.signed)<<7), byte(c.dx), byte(c.dy))
		deepest = max(deepest, c.depth)
	}
	deepest += b2i(e.mct)
	cod := []byte{byte(b2i(e.precinct != 0) | b2i(e.marks)*6), 0, byte(e.layers >> 8), byte(e.layers), byte(b2i(e.mct)), byte(e.levels), e.block + 2, e.block + 2, byte(e.style), 1}
	if e.precinct != 0 {
		for range e.levels + 1 {
			cod = append(cod, e.precinct)
		}
	}
	qcd := []byte{2 << 5, byte(deepest) << 3}
	for range e.levels {
		qcd = append(qcd, byte(deepest+1)<<3, byte(deepest+1)<<3, byte(deepest+2)<<3)
	}
	head := slices.Concat(u16(mSOC),
		mark(mSIZ, u16(0), u32(e.x1), u32(e.y1), u32(e.x0), u32(e.y0), u32(tw), u32(th), u32(0), u32(0), u16(len(e.comps)), comps),
		mark(mCOD, cod), mark(mQCD, qcd), e.extra)
	d := &decoder{ctx: context.Background(), workMax: 1 << 40, room: 1 << 40}
	d.header(d.start(slices.Concat(head, u16(mEOC))))
	var tiles, packed []byte
	for i := range d.cols * d.rows {
		t := d.newTile(i)
		d.layOut(t)
		headers, bodies := e.tile(d, t)
		var part, body []byte
		if e.ppt {
			// In pieces, the numbers of which tell their order.
			half := len(headers) / 3
			part = slices.Concat(mark(mPPT, []byte{1}, headers[half:]), mark(mPPT, []byte{0}, headers[:half]))
		}
		if e.ppm {
			packed = append(append(packed, u32(len(headers))...), headers...)
		}
		body = slices.Concat(u16(mSOD), bodies)
		tiles = slices.Concat(tiles, u16(mSOT), u16(10), u16(i), u32(12+len(part)+len(body)), []byte{0, 1}, part, body)
	}
	if e.ppm {
		// A tile-part goes on in the next segment, A.7.4.
		head = slices.Concat(head, mark(mPPM, []byte{0}, packed[:4]), mark(mPPM, []byte{1}, packed[4:]))
	}
	return slices.Concat(head, tiles, u16(mEOC))
}

// testBlock is a coded code-block.
type testBlock struct {
	planes int      // that are not empty
	passes [][]byte // all of them, or one for each with styleTermAll
	count  int
}

// tile gives the headers and the bodies of the packets of t; the headers are
// empty if they are among the bodies.
func (e *testCoding) tile(d *decoder, t *tile) (headers, bodies []byte) {
	planes := make([][]int32, len(t.comps))
	for i := range t.comps {
		c, from := &t.comps[i], &e.comps[i]
		x0, y0, w := ceilDiv(e.x0, from.dx), ceilDiv(e.y0, from.dy), ceilDiv(e.x1, from.dx)-ceilDiv(e.x0, from.dx)
		for y := c.y0; y < c.y1; y++ {
			for x := c.x0; x < c.x1; x++ {
				v := from.v[(y-y0)*w+x-x0]
				if !from.signed {
					v -= 1 << (from.depth - 1)
				}
				planes[i] = append(planes[i], v)
			}
		}
	}
	if e.mct {
		a, b, c := planes[0], planes[1], planes[2]
		for i := range a {
			r, g, bl := a[i], b[i], c[i]
			a[i], b[i], c[i] = (r+2*g+bl)>>2, bl-g, r-g
		}
	}
	for i := range t.comps {
		c := &t.comps[i]
		for r := len(c.res) - 1; r > 0; r-- {
			q, low := c.res[r], c.res[r-1]
			split(planes[i], c.x1-c.x0, q.x1-q.x0, q.y1-q.y0, low.x1-low.x0, low.y1-low.y0, q.x0&1, q.y0&1)
		}
	}
	number := 0
	done := map[*bandPrecinct]*bandCoder{}
	for layer := range e.layers {
		for r := range e.levels + 1 {
			for i := range t.comps {
				c := &t.comps[i]
				res := &c.res[r]
				for k := range res.precincts {
					if layer == 0 {
						d.blocks(c, res, k)
					}
					w := &headerWriter{}
					w.bit(1)
					var data []byte
					for n := range res.bands {
						b, band := &res.bands[n], &res.precincts[k].bands[n]
						e.packet(w, &data, planes[i], c, r, b, band, layer, done)
					}
					head := w.end()
					if e.marks {
						bodies = slices.Concat(bodies, u16(mSOP), u16(4), u16(number&0xFFFF))
						head = append(head, u16(mEPH)...)
					}
					number++
					if e.ppm || e.ppt {
						headers = append(headers, head...)
					} else {
						bodies = append(bodies, head...)
					}
					bodies = append(bodies, data...)
				}
			}
		}
	}
	return headers, bodies
}

// bandCoder is what is coded of a precinct of a sub-band.
type bandCoder struct {
	blocks           []*testBlock
	inclusion, zeros testTree
}

// share is which passes of a block a layer has.
func (e *testCoding) share(count, layer int) (from, to int) {
	if e.style&styleTermAll == 0 {
		return 0, count * b2i(layer == 0)
	}
	return count * layer / e.layers, count * (layer + 1) / e.layers
}

func (e *testCoding) packet(w *headerWriter, data *[]byte, plane []int32, c *tileComp, r int, b *subBand, band *bandPrecinct, layer int, done map[*bandPrecinct]*bandCoder) {
	if len(band.blocks) == 0 {
		return
	}
	bc := done[band]
	if bc == nil {
		stride := c.x1 - c.x0
		x, y := 0, 0
		if b.orient&1 != 0 {
			x = c.res[r-1].x1 - c.res[r-1].x0
		}
		if b.orient&2 != 0 {
			y = c.res[r-1].y1 - c.res[r-1].y0
		}
		bc = &bandCoder{inclusion: testTree{cols: band.cols, nodes: map[[3]int]*testNode{}}, zeros: testTree{cols: band.cols, nodes: map[[3]int]*testNode{}}}
		for _, cb := range band.blocks {
			t := encodeBlock(plane[(y+int(cb.y0)-b.y0)*stride+x+int(cb.x0)-b.x0:], stride, int(cb.x1-cb.x0), int(cb.y1-cb.y0), b.orient, e.style)
			first := 0
			for ; first < e.layers; first++ {
				if from, to := e.share(t.count, first); to > from {
					break
				}
			}
			bc.blocks = append(bc.blocks, t)
			bc.inclusion.values = append(bc.inclusion.values, first)
			bc.zeros.values = append(bc.zeros.values, b.planes-t.planes)
		}
		done[band] = bc
	}
	for k, t := range bc.blocks {
		cb := &band.blocks[k]
		from, to := e.share(t.count, layer)
		if cb.included {
			w.bit(b2i(to > from))
		} else {
			bc.inclusion.code(w, k, layer+1)
		}
		if to == from {
			continue
		}
		if !cb.included {
			cb.included, cb.lblock = true, 3
			for z := range bc.zeros.values[k] + 1 {
				bc.zeros.code(w, k, z+1)
			}
		}
		w.passes(to - from)
		pieces, log := t.passes, bits.Len(uint(to-from))-1
		if e.style&styleTermAll != 0 {
			pieces, log = t.passes[from:to], 0
		}
		more := 0
		for _, p := range pieces {
			more = max(more, bits.Len(uint(len(p)))-int(cb.lblock)-log)
		}
		for range more {
			w.bit(1)
		}
		w.bit(0)
		cb.lblock += uint8(more)
		for _, p := range pieces {
			w.bits(len(p), int(cb.lblock)+log)
			*data = append(*data, p...)
		}
	}
}

// testTree codes a tag tree, B.10.2.
type testTree struct {
	cols   int
	values []int
	nodes  map[[3]int]*testNode
}

type testNode struct {
	low   int
	known bool
}

// code codes whether the value of leaf k is less than limit.
func (t *testTree) code(w *headerWriter, k, limit int) {
	rows, top := len(t.values)/t.cols, 0
	for a, b := t.cols, rows; a*b > 1; a, b = (a+1)/2, (b+1)/2 {
		top++
	}
	low := 0
	for level := top; level >= 0; level-- {
		x, y := k%t.cols>>level, k/t.cols>>level
		least := 1 << 30
		for j := y << level; j < min(rows, (y+1)<<level); j++ {
			for i := x << level; i < min(t.cols, (x+1)<<level); i++ {
				least = min(least, t.values[j*t.cols+i])
			}
		}
		node := t.nodes[[3]int{level, x, y}]
		if node == nil {
			node = &testNode{}
			t.nodes[[3]int{level, x, y}] = node
		}
		node.low = max(node.low, low)
		for !node.known && node.low < limit {
			if node.known = node.low == least; node.known {
				w.bit(1)
			} else {
				w.bit(0)
				node.low++
			}
		}
		if low = node.low; low >= limit {
			return
		}
	}
}

// headerWriter writes the bits of a packet header, B.10.1.
type headerWriter struct {
	b   []byte
	cur int
	n   int // bits in cur
}

func (w *headerWriter) bit(v int) {
	w.cur, w.n = w.cur<<1|v, w.n+1
	room := 8
	if len(w.b) > 0 && w.b[len(w.b)-1] == 0xFF {
		room = 7
	}
	if w.n == room {
		w.b, w.cur, w.n = append(w.b, byte(w.cur)), 0, 0
	}
}

func (w *headerWriter) bits(v, n int) {
	for i := n - 1; i >= 0; i-- {
		w.bit(v >> i & 1)
	}
}

func (w *headerWriter) end() []byte {
	for w.n > 0 || len(w.b) > 0 && w.b[len(w.b)-1] == 0xFF {
		w.bit(0)
	}
	return w.b
}

// passes codes a number of coding passes, table B.4.
func (w *headerWriter) passes(n int) {
	switch {
	case n == 1:
		w.bit(0)
	case n == 2:
		w.bits(2, 2)
	case n < 6:
		w.bits(3<<2|(n-3), 4)
	case n < 37:
		w.bits(15<<5|(n-6), 9)
	default:
		w.bits(511<<7|(n-37), 16)
	}
}

// split is the forward 5-3 transform of a level, F.4: the first w x h samples
// of v, whose lines are stride apart, become four sub-bands in its corners.
func split(v []int32, stride, w, h, lw, lh, oddX, oddY int) {
	for x := range w {
		splitLine(v[x:], stride, h, lh, oddY)
	}
	for y := range h {
		splitLine(v[y*stride:], 1, w, lw, oddX)
	}
}

func splitLine(v []int32, step, n, low, first int) {
	line := make([]int32, n+2*pad)
	for i := range n {
		line[pad+i] = v[i*step]
	}
	if n == 1 {
		v[0] <<= first
		return
	}
	if n == 0 {
		return
	}
	mirror(line, n)
	for i := pad - 1; i <= pad+n; i++ {
		if (i+first)&1 == 1 {
			line[i] -= (line[i-1] + line[i+1]) >> 1
		}
	}
	for i := pad; i < pad+n; i++ {
		if (i+first)&1 == 0 {
			line[i] += (line[i-1] + line[i+1] + 2) >> 2
		}
	}
	l, h := 0, low
	for i, x := range line[pad : pad+n] {
		if (i+first)&1 == 0 {
			v[l*step] = x
			l++
		} else {
			v[h*step] = x
			h++
		}
	}
}

// encodeBlock codes the w x h coefficients of a block, annex D.
func encodeBlock(v []int32, stride, w, h, orient, style int) *testBlock {
	b := &blockDecoder{w: w, h: h, stride: w + 2, zero: &zeroContexts[[4]int{0, 1, 0, 2}[orient]], causal: style&styleCausal != 0}
	n := b.stride * (h + 2)
	b.flags, b.near, b.val, b.low = make([]uint8, n), make([]uint8, n), make([]uint32, n), make([]uint8, n)
	size := make([]uint32, n)
	sign := make([]uint8, n)
	all := uint32(0)
	for y := range h {
		for x := range w {
			i := (y+1)*b.stride + x + 1
			if c := v[y*stride+x]; c < 0 {
				size[i], sign[i] = uint32(-c), 1
			} else {
				size[i] = uint32(c)
			}
			all |= size[i]
		}
	}
	out := &testBlock{planes: bits.Len32(all)}
	b.resetContexts()
	mq := newTestArith()
	each := func(f func(i int, near uint8, below bool, x, y, j int)) {
		for y := 0; y < h; y += 4 {
			for x := range w {
				for j := y; j < min(y+4, h); j++ {
					i := (j+1)*b.stride + x + 1
					near, below := b.near[i], true
					if b.causal && j == y+3 {
						near, below = near&^nearBelow, false
					}
					f(i, near, below, x, y, j)
				}
			}
		}
	}
	codeSign := func(i, plane int, below bool) {
		hz, vt := signPart(b.flags[i-1])+signPart(b.flags[i+1]), signPart(b.flags[i-b.stride])
		if below {
			vt += signPart(b.flags[i+b.stride])
		}
		hz, vt = max(-1, min(hz, 1)), max(-1, min(vt, 1))
		flip := uint8(0)
		if hz < 0 || hz == 0 && vt < 0 {
			hz, vt, flip = -hz, -vt, 1
		}
		mq.bit(&b.cx[ctxSign+3*hz+vt], sign[i]^flip)
		b.become(i, plane, sign[i])
	}
	finish := func() {
		out.count++
		if style&styleReset != 0 {
			b.resetContexts()
		}
		if style&styleTermAll != 0 {
			out.passes = append(out.passes, mq.flush())
			mq = newTestArith()
		}
	}
	for plane := out.planes - 1; plane >= 0; plane-- {
		at := func(i int) uint8 { return uint8(size[i] >> plane & 1) }
		if plane < out.planes-1 {
			each(func(i int, near uint8, below bool, _, _, _ int) {
				if near == 0 || b.flags[i]&sig != 0 {
					return
				}
				b.flags[i] |= visited
				if mq.bit(&b.cx[b.zero[near]], at(i)); at(i) == 1 {
					codeSign(i, plane, below)
				}
			})
			finish()
			each(func(i int, near uint8, _ bool, _, _, _ int) {
				if b.flags[i]&(sig|visited) != sig {
					return
				}
				c := ctxRefine + 2
				if b.flags[i]&refined == 0 {
					c = ctxRefine + b2i(near != 0)
				}
				mq.bit(&b.cx[c], at(i))
				b.flags[i] |= refined
			})
			finish()
		}
		skip := 0 // so many more are coded already
		each(func(i int, near uint8, below bool, _, y, j int) {
			if skip > 0 {
				skip--
				return
			}
			if j == y && y+4 <= h {
				quiet, run := true, 4
				for k := 3; k >= 0; k-- {
					q := i + k*b.stride
					near := b.near[q]
					if b.causal && k == 3 {
						near &^= nearBelow
					}
					quiet = quiet && near == 0 && b.flags[q]&(sig|visited) == 0
					if at(q) == 1 {
						run = k
					}
				}
				if quiet {
					if run == 4 {
						mq.bit(&b.cx[ctxRun], 0)
						skip = 3
						return
					}
					mq.bit(&b.cx[ctxRun], 1)
					mq.bit(&b.cx[ctxUniform], uint8(run>>1))
					mq.bit(&b.cx[ctxUniform], uint8(run&1))
					codeSign(i+run*b.stride, plane, !(b.causal && run == 3))
					skip = run
					return
				}
			}
			if b.flags[i]&(sig|visited) != 0 {
				return
			}
			if mq.bit(&b.cx[b.zero[near]], at(i)); at(i) == 1 {
				codeSign(i, plane, below)
			}
		})
		for i := range b.flags {
			b.flags[i] &^= visited
		}
		if style&styleSegments != 0 {
			for _, v := range []uint8{1, 0, 1, 0} {
				mq.bit(&b.cx[ctxUniform], v)
			}
		}
		finish()
	}
	if style&styleTermAll == 0 && out.count > 0 {
		out.passes = [][]byte{mq.flush()}
	}
	return out
}

// testArith is the arithmetic coder, C.2.
type testArith struct {
	b    []byte // the first is made up
	c, a uint32
	ct   int
}

func newTestArith() *testArith { return &testArith{b: []byte{0}, a: 0x8000, ct: 12} }

func (e *testArith) bit(cx *mqState, v uint8) {
	s := &qeStates[*cx>>1]
	mps := uint8(*cx & 1)
	e.a -= s.qe
	if v == mps {
		if e.a&0x8000 != 0 {
			e.c += s.qe
			return
		}
		if e.a < s.qe {
			e.a = s.qe
		} else {
			e.c += s.qe
		}
		*cx = mqState(s.nmps<<1 | mps)
	} else {
		if e.a < s.qe {
			e.c += s.qe
		} else {
			e.a = s.qe
		}
		*cx = mqState(s.nlps<<1 | mps ^ s.swap)
	}
	for {
		e.a <<= 1
		e.c <<= 1
		if e.ct--; e.ct == 0 {
			e.byteOut()
		}
		if e.a&0x8000 != 0 {
			return
		}
	}
}

func (e *testArith) byteOut() {
	last := &e.b[len(e.b)-1]
	if *last != 0xFF && e.c >= 0x8000000 {
		if *last++; *last == 0xFF {
			e.c &= 0x7FFFFFF
		}
	}
	if *last == 0xFF {
		e.b, e.c, e.ct = append(e.b, byte(e.c>>20)), e.c&0xFFFFF, 7
	} else {
		e.b, e.c, e.ct = append(e.b, byte(e.c>>19)), e.c&0x7FFFF, 8
	}
}

func (e *testArith) flush() []byte {
	top := e.c + e.a
	if e.c |= 0xFFFF; e.c >= top {
		e.c -= 0x8000
	}
	for range 2 {
		e.c <<= e.ct
		e.byteOut()
	}
	if e.b[len(e.b)-1] == 0xFF {
		e.b = e.b[:len(e.b)-1]
	}
	return e.b[1:]
}
