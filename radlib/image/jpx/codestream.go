package jpx

import (
	"bytes"
	"encoding/binary"
	"maps"
	"math"
	"slices"
)

// The codestream and its markers, T.800 annex A.

// reader reads whole bytes.
type reader struct {
	b []byte
	p int
}

func (r *reader) left() int { return len(r.b) - r.p }

func (r *reader) u8() int {
	if r.p >= len(r.b) {
		fail("the data ends too early")
	}
	r.p++
	return int(r.b[r.p-1])
}

func (r *reader) u16() int { return r.u8()<<8 | r.u8() }

// u32 gives numbers over 2^31-1 as that: all of them are too large anyway.
func (r *reader) u32() int {
	hi, lo := r.u16(), r.u16()
	return int(min(uint32(hi)<<16|uint32(lo), math.MaxInt32))
}

// segment reads the length of a marker segment and takes what follows.
func (r *reader) segment() *reader {
	n := r.u16() - 2
	if n < 0 || n > r.left() {
		fail("a marker is damaged")
	}
	r.p += n
	return &reader{b: r.b[r.p-n : r.p]}
}

// Markers, table A.2.
const (
	mSOC = 0xFF4F
	mCAP = 0xFF50 // of part 15
	mSIZ = 0xFF51
	mCOD = 0xFF52
	mCOC = 0xFF53
	mQCD = 0xFF5C
	mQCC = 0xFF5D
	mRGN = 0xFF5E
	mPOC = 0xFF5F
	mPPM = 0xFF60
	mPPT = 0xFF61
	mSOT = 0xFF90
	mSOP = 0xFF91
	mEPH = 0xFF92
	mSOD = 0xFF93
	mEOC = 0xFFD9
	// Those of part 2 that change how the samples are coded.
	mPart2First = 0xFF70
	mPart2Last  = 0xFF7F
	// These stand alone, without a length, A.1.
	mAloneFirst = 0xFF30
	mAloneLast  = 0xFF3F
)

const (
	maxSide      = 1 << 29 // of the reference grid
	maxLevels    = 32
	maxDepth     = 24
	maxTiles     = 65535
	maxTileComps = 1 << 19 // tiles times components
)

// coding holds the parameters of a tile-component, A.6.1 to A.6.4.
type coding struct {
	levels     int
	cbw, cbh   int // the sides of a code-block are 1<<cbw and 1<<cbh
	style      int
	reversible bool
	ppx, ppy   []int // the same for the precincts of each resolution

	quant int // the style of the quantization
	guard int
	steps []int
	shift int // of a region of interest

	// Where they came from: one for the component goes before one for all,
	// and one of the tile before one of the main header.
	codFrom, qcdFrom origin
}

type origin uint8

const (
	fromCOD origin = iota // of the main header, or QCD
	fromCOC               // or QCC
	fromTileCOD
	fromTileCOC
)

type tile struct {
	index          int
	x0, y0, x1, y1 int
	order, layers  int
	mct            bool
	codings        []coding // shared with the main header until one changes
	own            bool
	changes        []progression
	ownChanges     bool
	data           []byte
	heads          []byte // the packet headers, if they are apart
	apart          bool
	seen, want     int  // tile-parts; want is 0 if that is not said
	cut            bool // its last one ends before its length
	comps          []tileComp
}

// size reads SIZ, A.5.1.
func (d *decoder) size(r *reader) {
	if caps := r.u16(); caps&0x4000 != 0 {
		refuse("high-throughput blocks")
	}
	d.x1, d.y1, d.x0, d.y0 = r.u32(), r.u32(), r.u32(), r.u32()
	d.tw, d.th, d.tx0, d.ty0 = r.u32(), r.u32(), r.u32(), r.u32()
	n := r.u16()
	if d.x0 >= d.x1 || d.y0 >= d.y1 || d.tw < 1 || d.th < 1 || d.tx0 > d.x0 || d.ty0 > d.y0 || n < 1 {
		fail("the size is wrong")
	}
	if d.x1 > maxSide || d.y1 > maxSide {
		tooLarge("the reference grid")
	}
	d.tw, d.th = min(d.tw, maxSide), min(d.th, maxSide) // one tile either way
	if d.tx0+d.tw <= d.x0 || d.ty0+d.th <= d.y0 {
		fail("the size is wrong")
	}
	if n > maxChannels {
		refuse("more than 64 components")
	}
	for range n {
		s := r.u8()
		c := component{s&127 + 1, s&128 != 0, r.u8(), r.u8()}
		if c.dx < 1 || c.dy < 1 || c.depth > 38 {
			fail("a component is wrong")
		}
		if c.depth > maxDepth {
			refuse("samples of more than 24 bits")
		}
		if ceilDiv(d.x1, c.dx) == ceilDiv(d.x0, c.dx) || ceilDiv(d.y1, c.dy) == ceilDiv(d.y0, c.dy) {
			fail("a component has no samples")
		}
		d.comps = append(d.comps, c)
	}
	d.Width, d.Height = d.x1-d.x0, d.y1-d.y0
	d.cols, d.rows = ceilDiv(d.x1-d.tx0, d.tw), ceilDiv(d.y1-d.ty0, d.th)
}

// header reads the rest of the main header, and returns what comes after it.
func (d *decoder) header(r *reader) []byte {
	if all := int64(d.cols) * int64(d.rows); all > maxTiles {
		fail("too many tiles")
	} else if all*int64(len(d.comps)) > maxTileComps {
		tooLarge("too many tiles")
	}
	d.base.codings = make([]coding, len(d.comps))
	d.base.own = true
	heads := map[int][]byte{}
	for {
		at := r.p
		m := r.u16()
		if m == mSOT || m == mEOC {
			r.p = at
			break
		}
		if m >= mAloneFirst && m <= mAloneLast {
			continue
		}
		s := r.segment()
		if m == mPPM {
			d.hasHeads = true
			k := s.u8()
			heads[k] = s.b[1:]
			continue
		}
		d.marker(m, s, &d.base, true)
	}
	if d.base.layers == 0 {
		fail("the header is not whole")
	}
	d.heads = inOrder(heads)
	return r.b[r.p:]
}

// inOrder joins the parts of the packed packet headers by their numbers.
func inOrder(parts map[int][]byte) (all []byte) {
	for _, i := range slices.Sorted(maps.Keys(parts)) {
		all = append(all, parts[i]...)
	}
	return all
}

// marker reads a marker segment of the main header or of a tile's. It is left
// out if it is not known.
func (d *decoder) marker(m int, r *reader, t *tile, main bool) {
	component := func() *coding {
		i := r.u8()
		if i >= len(d.comps) {
			fail("there is no such component")
		}
		return &t.codings[i]
	}
	change := func() {
		d.spend(int64(len(d.comps)))
		d.hold(16*maxLevels + 8*int64(len(r.b))) // the lists of numbers
		if !t.own {
			d.hold(codingBytes * int64(len(t.codings)))
			t.codings, t.own = slices.Clone(t.codings), true
		}
	}
	all, one := fromCOD, fromCOC
	if !main {
		all, one = fromTileCOD, fromTileCOC
	}
	switch m {
	case mCOD:
		change()
		scod := r.u8()
		t.order, t.layers = r.u8(), r.u16()
		mct := r.u8()
		if t.layers == 0 {
			fail("there are no layers")
		}
		if mct > 1 {
			refuse("a colour transform of part 2")
		}
		t.mct = mct == 1
		var c coding
		c.read(r, scod&1 != 0)
		for i := range t.codings {
			t.codings[i].take(&c, all)
		}
	case mCOC:
		change()
		k := component()
		scoc := r.u8()
		var c coding
		c.read(r, scoc&1 != 0)
		k.take(&c, one)
	case mQCD:
		change()
		var c coding
		c.readQuant(r)
		for i := range t.codings {
			t.codings[i].takeQuant(&c, all)
		}
	case mQCC:
		change()
		k := component()
		var c coding
		c.readQuant(r)
		k.takeQuant(&c, one)
	case mRGN:
		change()
		k := component()
		if r.u8() != 0 {
			refuse("a region of interest of part 2")
		}
		k.shift = r.u8()
	case mPOC:
		if !t.ownChanges { // it stands in for that of the main header
			t.changes, t.ownChanges = nil, true
		}
		d.hold(progressionBytes * int64(r.left()/7))
		for r.left() >= 7 {
			p := progression{res0: r.u8(), comp0: r.u8(), layers: r.u16(), res1: r.u8(), comp1: r.u8(), order: r.u8()}
			if p.comp1 == 0 {
				p.comp1 = 256
			}
			t.changes = append(t.changes, p)
		}
	case mCAP:
		refuse("high-throughput blocks")
	default:
		if m >= mPart2First && m <= mPart2Last {
			refuse("an extension of part 2")
		}
	}
}

// About how many bytes a coding and a progression take.
const (
	codingBytes      = 192
	progressionBytes = 48
)

func (c *coding) read(r *reader, precincts bool) {
	c.levels, c.cbw, c.cbh = r.u8(), r.u8()&15+2, r.u8()&15+2
	c.style = r.u8()
	filter := r.u8()
	if c.levels > maxLevels || c.cbw > 10 || c.cbh > 10 || c.cbw+c.cbh > 12 {
		fail("the coding is wrong")
	}
	if c.style&0xC0 != 0 {
		refuse("high-throughput blocks")
	}
	if filter > 1 {
		refuse("a wavelet filter of part 2")
	}
	c.reversible = filter == 1
	c.ppx, c.ppy = make([]int, c.levels+1), make([]int, c.levels+1)
	for i := range c.ppx {
		v := 0xFF
		if precincts {
			v = r.u8()
		}
		c.ppx[i], c.ppy[i] = v&15, v>>4
	}
}

func (c *coding) take(o *coding, from origin) {
	if from >= c.codFrom {
		c.levels, c.cbw, c.cbh, c.style, c.reversible, c.ppx, c.ppy = o.levels, o.cbw, o.cbh, o.style, o.reversible, o.ppx, o.ppy
		c.codFrom = from
	}
}

func (c *coding) readQuant(r *reader) {
	v := r.u8()
	c.quant, c.guard = v&31, v>>5
	if c.quant > 2 {
		fail("the quantization is wrong")
	}
	for r.left() > 0 && len(c.steps) < 3*maxLevels+1 {
		if c.quant == 0 {
			c.steps = append(c.steps, r.u8()>>3<<11)
		} else {
			c.steps = append(c.steps, r.u16())
		}
	}
	if len(c.steps) == 0 {
		fail("the quantization is wrong")
	}
}

func (c *coding) takeQuant(o *coding, from origin) {
	if from >= c.qcdFrom {
		c.quant, c.guard, c.steps = o.quant, o.guard, o.steps
		c.qcdFrom = from
	}
}

// blank tells that b, which follows what should be the last of the data, is
// no part of it: it is empty, starts with the end mark, or only fills up.
func blank(b []byte) bool {
	return len(b) >= 2 && binary.BigEndian.Uint16(b) == mEOC || len(bytes.TrimRight(b, "\x00\r\n")) == 0
}

// readTiles reads the tile-parts, A.4.2. d.after is what it has not read.
func (d *decoder) readTiles(b []byte) {
	for ; len(b) >= 2 && binary.BigEndian.Uint16(b) != mEOC; d.after = b {
		d.after = b
		r := &reader{b: b}
		if r.u16() != mSOT || r.u16() != 10 {
			fail("a tile-part is damaged")
		}
		i, n := r.u16(), r.u32()
		r.u8()
		want := r.u8()
		if i >= d.cols*d.rows {
			fail("there is no such tile")
		}
		cut := n > len(b)
		if n == 0 || cut { // up to the end
			n = len(b)
			if n >= 2 && binary.BigEndian.Uint16(b[n-2:]) == mEOC {
				n -= 2
			} else {
				cut = true
			}
		}
		if n < 14 {
			fail("a tile-part is damaged")
		}
		t := d.tiles[i]
		if t == nil {
			t = d.newTile(i)
			d.tiles[i] = t
		}
		t.cut = t.cut || cut
		t.want = max(t.want, want)
		t.seen++
		r.b = b[:n]
		heads := map[int][]byte{}
		for {
			m := r.u16()
			if m == mSOD {
				break
			}
			if m >= mAloneFirst && m <= mAloneLast {
				continue
			}
			s := r.segment()
			if m == mPPT {
				t.apart = true
				k := s.u8()
				heads[k] = s.b[1:]
				continue
			}
			d.marker(m, s, t, false)
		}
		if d.hasHeads && !t.apart { // those of this tile-part come next, A.7.4
			h := &reader{b: d.heads}
			k := 0
			if h.left() >= 4 {
				k = min(h.u32(), h.left())
			}
			heads[0] = h.b[h.p : h.p+k]
			d.heads = h.b[h.p+k:]
		}
		if d.hasHeads || t.apart {
			t.apart = true
			t.heads = append(t.heads, inOrder(heads)...)
		}
		switch part := b[r.p:n]; {
		case t.data == nil:
			t.data = part[:len(part):len(part)]
		default:
			t.data = append(t.data, part...)
		}
		b = b[n:]
	}
}

// About how many bytes a tile takes before it is decoded.
const tileBytes = 320

func (d *decoder) newTile(i int) *tile {
	d.hold(tileBytes)
	t := d.base
	t.index, t.own, t.ownChanges = i, false, false
	p, q := i%d.cols, i/d.cols
	at := func(p, t0, tw, lo, hi int) int {
		return int(max(int64(lo), min(int64(t0)+int64(p)*int64(tw), int64(hi))))
	}
	t.x0, t.x1 = at(p, d.tx0, d.tw, d.x0, d.x1), at(p+1, d.tx0, d.tw, d.x0, d.x1)
	t.y0, t.y1 = at(q, d.ty0, d.th, d.y0, d.y1), at(q+1, d.ty0, d.th, d.y0, d.y1)
	return &t
}
