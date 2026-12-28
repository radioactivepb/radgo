package jpx

import (
	"math"
	"math/bits"
	"slices"
)

// The packets, T.800 annex B.

// headerBits reads the bits of packet headers: after a byte of ones the next
// has only seven, B.10.1.
type headerBits struct {
	b    []byte
	p    int
	cur  byte
	left int
}

func (r *headerBits) bit() int {
	if r.left == 0 {
		was := r.cur
		if r.p >= len(r.b) {
			fail("the data ends too early")
		}
		r.cur = r.b[r.p]
		r.p++
		r.left = 8
		if was == 0xFF {
			r.left = 7
		}
	}
	r.left--
	return int(r.cur >> r.left & 1)
}

// bits reads n bits. Numbers over 2^31-1 are given as that.
func (r *headerBits) bits(n int) int {
	v := uint64(0)
	for range n {
		v = v<<1 | uint64(r.bit())
	}
	return int(min(v, math.MaxInt32))
}

// end goes to the next whole byte, and gives what comes after it.
func (r *headerBits) end() []byte {
	if r.cur == 0xFF {
		r.p++ // the byte with the stuffed bit
	}
	return r.b[min(r.p, len(r.b)):]
}

// tagTree is that of B.10.2.
type tagTree struct {
	levels []treeLevel // the leaves first
}

type treeLevel struct {
	w     int
	nodes []uint32 // twice the lowest value that is possible, plus 1 if it is known
}

func newTagTree(w, h int) tagTree {
	n := 0
	for a, b := w, h; ; a, b = (a+1)/2, (b+1)/2 {
		n++
		if a*b <= 1 {
			break
		}
	}
	t := tagTree{make([]treeLevel, 0, n)}
	for {
		t.levels = append(t.levels, treeLevel{w, make([]uint32, w*h)})
		if w*h <= 1 {
			return t
		}
		w, h = (w+1)/2, (h+1)/2
	}
}

// below decodes whether the value of leaf x, y is less than limit.
func (t *tagTree) below(r *headerBits, x, y int, limit uint32) bool {
	low := uint32(0)
	for k := len(t.levels) - 1; k >= 0; k-- {
		l := &t.levels[k]
		node := &l.nodes[y>>k*l.w+x>>k]
		v, known := *node>>1, *node&1
		if known == 0 {
			v = max(v, low)
			for v < limit {
				if r.bit() == 1 {
					known = 1
					break
				}
				v++
			}
			*node = v<<1 | known
		}
		if low = v; low >= limit {
			return false // and so are all below it
		}
	}
	return true
}

// part is what a packet has for a segment of a code-block.
type part struct {
	block *codeBlock
	seg   int
	n     int
}

// packets reads the data of the packets of a tile, one after the other.
type packets struct {
	d     *decoder
	t     *tile
	b     []byte
	heads []byte // if they are apart
}

// done tells that there are no more packets.
func (s *packets) done() bool {
	if s.t.apart {
		return len(s.heads) == 0
	}
	return len(s.b) == 0
}

// read reads the next packet, B.9 and B.10, which is of layer layer and
// precinct k of res.
func (s *packets) read(c *tileComp, res *resolution, k, layer int, needed bool) {
	d, p := s.d, &res.precincts[k]
	if len(s.b) >= 6 && s.b[0] == 0xFF && s.b[1] == mSOP&0xFF {
		s.b = s.b[6:]
	}
	r := &headerBits{b: s.b}
	if s.t.apart {
		r.b = s.heads
	}
	d.parts = d.parts[:0]
	if r.bit() == 1 {
		if p.bands == nil {
			d.blocks(c, res, k)
		}
		for i := range p.bands {
			band := &p.bands[i]
			d.spend(packetSteps * int64(len(band.blocks)))
			for k := range band.blocks {
				d.blockHeader(r, c, band, k, layer, res.bands[i].planes+c.shift, needed)
			}
		}
	}
	rest := r.end()
	if len(rest) >= 2 && rest[0] == 0xFF && rest[1] == mEPH&0xFF {
		rest = rest[2:]
	}
	if s.t.apart {
		s.heads = rest
	} else {
		s.b = rest
	}
	for _, q := range d.parts {
		g := &q.block.segments[q.seg]
		n := min(q.n, len(s.b))
		if g.data == nil {
			g.data = s.b[:n:n]
		} else if n > 0 {
			d.hold(int64(n))
			g.data = append(g.data, s.b[:n]...)
		}
		s.b = s.b[n:]
		g.cut = n < q.n
	}
	for _, q := range d.parts {
		if q.block.segments[q.seg].cut {
			fail("the data ends too early")
		}
	}
}

// blockHeader reads what a packet header says about code-block k of band, which
// has at most planes bit-planes.
func (d *decoder) blockHeader(r *headerBits, c *tileComp, band *bandPrecinct, k, layer, planes int, needed bool) {
	cb := &band.blocks[k]
	x, y := k%band.cols, k/band.cols
	if cb.included {
		if r.bit() == 0 {
			return
		}
	} else {
		if !band.inclusion.below(r, x, y, uint32(layer)+1) {
			return
		}
		cb.included, cb.lblock = true, 3
		zero := uint32(0)
		for !band.zeros.below(r, x, y, zero+1) {
			if zero++; zero > 80 {
				fail("too many empty bit-planes")
			}
		}
		cb.zeroPlanes = uint8(zero)
		if needed && planes-int(zero) > maxPlanes {
			refuse("more than 31 bit-planes")
		}
	}
	n := passCount(r)
	for r.bit() == 1 {
		if cb.lblock++; cb.lblock > 32 {
			fail("a code-block is too long")
		}
	}
	if needed { // more passes than there can be are not decoded
		d.spend(int64(max(0, min(n, maxPasses-int(cb.passes)))) * int64(cb.x1-cb.x0) * int64(cb.y1-cb.y0))
	}
	for n > 0 {
		if k := len(cb.segments); k == 0 || cb.segments[k-1].room == 0 {
			d.hold(segmentBytes)
			cb.segments = append(cb.segments, segment{room: segmentRoom(c.style, int(cb.passes))})
		}
		g := &cb.segments[len(cb.segments)-1]
		take := min(n, int(g.room))
		length := r.bits(int(cb.lblock) + bits.Len(uint(take)) - 1)
		g.passes += int32(take)
		g.room -= int32(take)
		cb.passes += int32(take)
		n -= take
		d.parts = append(d.parts, part{cb, len(cb.segments) - 1, length})
	}
}

// passCount reads the number of new coding passes, table B.4.
func passCount(r *headerBits) int {
	if r.bit() == 0 {
		return 1
	}
	if r.bit() == 0 {
		return 2
	}
	if v := r.bits(2); v < 3 {
		return 3 + v
	}
	if v := r.bits(5); v < 31 {
		return 6 + v
	}
	return 37 + r.bits(7)
}

// segmentRoom is how many passes the segment takes that starts with pass n,
// table D.9.
func segmentRoom(style, n int) int32 {
	switch {
	case style&styleTermAll != 0:
		return 1
	case style&styleBypass == 0:
		return math.MaxInt32
	case n < 10:
		return int32(10 - n)
	case n%3 == 1:
		return 2
	}
	return 1
}

// Progression orders, table A.16.
const (
	orderLRCP = iota
	orderRLCP
	orderRPCL
	orderPCRL
	orderCPRL
)

// progression is a volume of packets, A.6.6.
type progression struct {
	order        int
	res0, res1   int
	comp0, comp1 int
	layers       int
}

// packet stands for the packets of a precinct.
type packet struct {
	res, comp uint8
	k         int32
	p         *precinct
}

// compare gives the order of two precincts in one of the last three orders,
// B.12.1.3 to B.12.1.5.
func (a *packet) compare(b *packet, order int) int {
	by := func(x, y int64) int {
		switch {
		case x < y:
			return -1
		case x > y:
			return 1
		}
		return 0
	}
	res, comp := by(int64(a.res), int64(b.res)), by(int64(a.comp), int64(b.comp))
	place := by(a.p.y, b.p.y)
	if place == 0 {
		place = by(a.p.x, b.p.x)
	}
	var keys [3]int
	switch order {
	case orderRPCL:
		keys = [3]int{res, place, comp}
	case orderPCRL:
		keys = [3]int{place, comp, res}
	default:
		keys = [3]int{comp, place, res}
	}
	for _, k := range keys {
		if k != 0 {
			return k
		}
	}
	return 0
}

// readPackets reads the packets of a tile. If some are missing at its end, it
// is damage only if something was cut off there: a coder may leave them out.
func (d *decoder) readPackets(t *tile) {
	s := &packets{d, t, t.data, t.heads}
	orders := t.changes
	if len(orders) == 0 {
		orders = []progression{{t.order, 0, maxLevels + 1, 0, len(t.comps), t.layers}}
	}
	for _, o := range orders {
		if o.order > orderCPRL {
			fail("an unknown order of the packets")
		}
		d.spend(packetSteps)
		// The precincts of the volume, by resolution and component.
		ps := d.order[:0]
		for r := o.res0; r < min(o.res1, maxLevels+1); r++ {
			d.spend(int64(max(0, min(o.comp1, len(t.comps))-o.comp0)))
			for c := o.comp0; c < min(o.comp1, len(t.comps)); c++ {
				if r >= len(t.comps[c].res) {
					continue
				}
				all := t.comps[c].res[r].precincts
				d.spend(packetSteps * int64(len(all)))
				if more := len(ps) + len(all) - cap(ps); more > 0 {
					grown := max(len(ps)+len(all), 2*cap(ps))
					d.hold(packetBytes * int64(grown-cap(ps)))
					ps = append(make([]packet, 0, grown), ps...)
				}
				for i := range all {
					ps = append(ps, packet{uint8(r), uint8(c), int32(i), &all[i]})
				}
			}
		}
		d.order = ps
		if o.order > orderRLCP {
			d.spend(int64(len(ps)) * int64(bits.Len(uint(len(ps)))))
			slices.SortFunc(ps, func(a, b packet) int { return a.compare(&b, o.order) })
		}
		// read reads one packet, and returns false at the end.
		read := func(p *packet, l int) bool {
			d.spend(1)
			if int(p.p.layer) != l {
				return true // it came before
			}
			if s.done() {
				if t.cut || d.tail != nil || t.seen < t.want {
					fail("the data ends too early")
				}
				return false
			}
			c := &t.comps[p.comp]
			s.read(c, &c.res[p.res], int(p.k), l, d.decodes(t, int(p.comp)))
			p.p.layer++
			return true
		}
		layers := min(o.layers, t.layers)
		// In the first two orders all precincts of a group are read for one
		// layer after another, in the others all layers of a precinct.
		for i := 0; i < len(ps); {
			j := i + 1
			switch o.order {
			case orderLRCP:
				j = len(ps)
			case orderRLCP:
				for j < len(ps) && ps[j].res == ps[i].res {
					j++
				}
			}
			for l := range layers {
				for k := i; k < j; k++ {
					if !read(&ps[k], l) {
						return
					}
				}
			}
			i = j
		}
	}
	if !blank(s.b) || !blank(s.heads) {
		fail("there is data that belongs to no packet")
	}
}
