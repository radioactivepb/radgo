package sfnt

import "fmt"

// The glyph variations table (gvar): per-glyph deltas for the points of
// glyf outlines, including the four phantom points that carry the glyph's
// horizontal and vertical metrics. The deltas are applied as HarfBuzz
// applies them (hb-ot-var-gvar-table.hh), in floating point and without
// rounding, with untouched points inferred by interpolation (IUP).

const (
	gvarSharedPoints = 0x8000
	gvarCountMask    = 0x0FFF
	tupleEmbedded    = 0x8000
	tupleIntermed    = 0x4000
	tuplePrivPoints  = 0x2000
	tupleIndexMask   = 0x0FFF

	// maxGvarWork bounds the work of the glyph variations of one glyph
	// load, composites included: points times tuples applied, plus every
	// tuple header times the axes it is evaluated over, plus every point
	// number decoded. It is charged before the work is done. Real glyphs
	// need well under 100,000 (500 points with 100 tuples over a dozen
	// axes is a lot); a hostile font could otherwise ask for 4095 tuples
	// of 65,539 points, or 4095 tuple headers over 64 axes, for each of
	// thousands of components.
	maxGvarWork = 1 << 20
)

var (
	errGvarPoints = fmt.Errorf("%w: gvar point numbers", ErrMalformed)
	errGvarDeltas = fmt.Errorf("%w: gvar deltas", ErrMalformed)
	errGvarWork   = fmt.Errorf("%w: glyph variations too large", ErrMalformed)
)

// charge adds n to the work counter and reports whether it stays within
// maxGvarWork.
func charge(work *int, n int) bool {
	*work += n
	return *work <= maxGvarWork
}

// pointCount returns the number of point numbers that packed point data
// declares, before decoding them.
func pointCount(d data) int {
	if len(d) < 1 {
		return 0
	}
	if d[0]&0x80 != 0 {
		return int(d[0]&0x7F)<<8 | int(d.u8(1))
	}
	return int(d[0])
}

// gvarTable is a parsed gvar header.
type gvarTable struct {
	d         data
	nAxes     int
	nShared   int
	shared    data // nShared tuples of nAxes F2Dot14 values
	nGlyphs   int
	long      bool
	offsets   data
	dataStart uint64 // uint64 so that offsets of 2^31 and up do not wrap on 386
}

func parseGvar(d data, nAxes int) *gvarTable {
	if len(d) < 20 || d.u16(0) != 1 {
		return nil
	}
	t := &gvarTable{
		d:         d,
		nAxes:     int(d.u16(4)),
		nShared:   int(d.u16(6)),
		nGlyphs:   int(d.u16(12)),
		long:      d.u16(14)&1 != 0,
		dataStart: uint64(d.u32(16)),
	}
	if t.nAxes != nAxes {
		return nil // HarfBuzz ignores a gvar that disagrees with fvar
	}
	t.shared = d.slice(int(d.u32(8)), 2*t.nAxes*t.nShared)
	if t.shared == nil {
		t.nShared = 0
	}
	size := 2
	if t.long {
		size = 4
	}
	if t.offsets = d.slice(20, size*(t.nGlyphs+1)); t.offsets == nil {
		return nil
	}
	return t
}

// glyph returns the GlyphVariationData of glyph g, or nil.
func (t *gvarTable) glyph(g int) data {
	if g >= t.nGlyphs {
		return nil
	}
	var start, end uint64
	if t.long {
		start, end = uint64(t.offsets.u32(4*g)), uint64(t.offsets.u32(4*g+4))
	} else {
		start, end = 2*uint64(t.offsets.u16(2*g)), 2*uint64(t.offsets.u16(2*g+2))
	}
	if end <= start {
		return nil
	}
	// 64-bit arithmetic: on 386 an int would wrap for offsets of 2^31 and
	// up and resolve to bytes inside the table.
	first, n := t.dataStart+start, end-start
	if first > uint64(len(t.d)) || n > uint64(len(t.d))-first {
		return nil
	}
	return t.d.slice(int(first), int(n))
}

// tupleScalar is HarfBuzz's TupleVariationHeader::calculate_scalar. peak,
// start and end hold nAxes F2Dot14 values; start is nil for a tuple
// without an intermediate region.
func tupleScalar(c []int16, peak, start, end data) float32 {
	v := float32(1)
	for i, coord := range c {
		x, p := int(coord), int(peak.i16(2*i))
		if p == 0 || x == p {
			continue
		}
		if start != nil {
			s, e := int(start.i16(2*i)), int(end.i16(2*i))
			if s > p || p > e || (s < 0 && e > 0) {
				continue
			}
			if x < s || x > e {
				return 0
			}
			if x < p {
				if p != s {
					v *= float32(x-s) / float32(p-s)
				}
			} else if p != e {
				v *= float32(e-x) / float32(e-p)
			}
			continue
		}
		if x == 0 || x < min(0, p) || x > max(0, p) {
			return 0
		}
		v *= float32(x) / float32(p)
	}
	return v
}

// varScratch holds the buffers glyph variation needs, kept in an Outline
// so that loading many glyphs allocates nothing after the first few.
type varScratch struct {
	orig   []Point // unvaried points of the glyph being varied
	dx, dy []float32
	tx, ty []float32 // one tuple's deltas, for IUP
	touch  []bool
	shared []uint16
	priv   []uint16
	rx, ry []int32
}

func grow[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n, max(n, 2*cap(s)))
	}
	s = s[:n]
	clear(s)
	return s
}

// applyGvar adds glyph g's deltas at instance in to pts, whose last four
// entries are the phantom points. ends are the contour end points for
// interpolating untouched points, nil for a composite glyph. work counts
// against maxGvarWork.
func (f *Font) applyGvar(g int, pts []Point, ends []int, s *varScratch, work *int) error {
	gv, in := f.vf.gvar, f.inst
	gd := gv.glyph(g)
	if gd == nil {
		return nil
	}
	n := len(pts)
	if len(gd) < 4 {
		return fmt.Errorf("%w: gvar glyph %d", ErrMalformed, g)
	}
	count := int(gd.u16(0))
	ser := gd.from(int(gd.u16(2)))
	if ser == nil {
		return fmt.Errorf("%w: gvar glyph %d", ErrMalformed, g)
	}
	axes := gv.nAxes
	// Charge the tuple headers (each is evaluated over every axis) and
	// the points copied and summed below before any of it is done.
	if !charge(work, (count&gvarCountMask)*(1+axes)+n) {
		return errGvarWork
	}
	var err error
	s.shared = s.shared[:0]
	if count&gvarSharedPoints != 0 {
		if !charge(work, pointCount(ser)) {
			return errGvarWork
		}
		var used int
		s.shared, used, err = packedPoints(ser, s.shared)
		if err != nil {
			return err
		}
		ser = ser[used:]
	}
	count &= gvarCountMask
	s.orig = append(s.orig[:0], pts...)
	s.dx, s.dy = grow(s.dx, n), grow(s.dy, n)
	hdr := 4
	for range count {
		if hdr+4 > len(gd) {
			return fmt.Errorf("%w: gvar glyph %d tuple header", ErrMalformed, g)
		}
		size, idx := int(gd.u16(hdr)), int(gd.u16(hdr+2))
		hlen := 4
		if idx&tupleEmbedded != 0 {
			hlen += 2 * axes
		}
		if idx&tupleIntermed != 0 {
			hlen += 4 * axes
		}
		h := gd.slice(hdr, hlen)
		if h == nil {
			return fmt.Errorf("%w: gvar glyph %d tuple header", ErrMalformed, g)
		}
		hdr += hlen
		tuple := ser.slice(0, size)
		if tuple == nil {
			return fmt.Errorf("%w: gvar glyph %d tuple data", ErrMalformed, g)
		}
		ser = ser[size:]

		var scalar float32
		var peak data
		if idx&tupleEmbedded != 0 {
			peak = h[4 : 4+2*axes]
		} else {
			i := idx & tupleIndexMask
			if i >= gv.nShared {
				continue
			}
			peak = gv.shared[2*axes*i : 2*axes*(i+1)]
		}
		switch {
		case idx&tupleIntermed != 0:
			o := len(h) - 4*axes
			scalar = tupleScalar(in.coords, peak, h[o:o+2*axes], h[o+2*axes:])
		case idx&tupleEmbedded == 0:
			scalar = in.gvarShared[idx&tupleIndexMask]
		default:
			scalar = tupleScalar(in.coords, peak, nil, nil)
		}
		if scalar == 0 {
			continue
		}

		points := s.shared
		if idx&tuplePrivPoints != 0 {
			if !charge(work, pointCount(tuple)) {
				return errGvarWork
			}
			var used int
			if s.priv, used, err = packedPoints(tuple, s.priv[:0]); err != nil {
				return err
			}
			tuple = tuple[used:]
			points = s.priv
		}
		// No point numbers, shared or private, means every point.
		all := len(points) == 0
		nd := len(points)
		if all {
			nd = n
		}
		if !charge(work, max(nd, n)) {
			return errGvarWork
		}
		var used int
		if s.rx, used, err = packedDeltas(tuple, s.rx[:0], nd); err != nil {
			return err
		}
		if s.ry, _, err = packedDeltas(tuple[used:], s.ry[:0], nd); err != nil {
			return err
		}
		if all {
			for i := range n {
				s.dx[i] += scalar * float32(s.rx[i])
				s.dy[i] += scalar * float32(s.ry[i])
			}
			continue
		}
		s.tx, s.ty, s.touch = grow(s.tx, n), grow(s.ty, n), grow(s.touch, n)
		for i, p := range points {
			if int(p) >= n {
				continue
			}
			s.touch[p] = true
			s.tx[p] += scalar * float32(s.rx[i])
			s.ty[p] += scalar * float32(s.ry[i])
		}
		if ends != nil {
			iup(s.orig, s.tx, s.ty, s.touch, ends)
		}
		for i := range n {
			s.dx[i] += s.tx[i]
			s.dy[i] += s.ty[i]
		}
	}
	for i := range pts {
		pts[i].X += s.dx[i]
		pts[i].Y += s.dy[i]
	}
	return nil
}

// packedPoints decodes packed point numbers into out. An empty result
// means every point. It returns the bytes used.
func packedPoints(d data, out []uint16) ([]uint16, int, error) {
	bad := errGvarPoints
	if len(d) < 1 {
		return out, 0, bad
	}
	count, off := int(d[0]), 1
	if count&0x80 != 0 {
		if len(d) < 2 {
			return out, 0, bad
		}
		count, off = (count&0x7F)<<8|int(d[1]), 2
	}
	var p uint16
	for len(out) < count {
		if off >= len(d) {
			return out, 0, bad
		}
		ctl := d[off]
		off++
		run := int(ctl&0x7F) + 1
		if len(out)+run > count {
			return out, 0, bad
		}
		words := ctl&0x80 != 0
		if words && off+2*run > len(d) || !words && off+run > len(d) {
			return out, 0, bad
		}
		for range run {
			if words {
				p += d.u16(off)
				off += 2
			} else {
				p += uint16(d[off])
				off++
			}
			out = append(out, p)
		}
	}
	return out, off, nil
}

// packedDeltas decodes n packed deltas into out and returns the bytes
// used.
func packedDeltas(d data, out []int32, n int) ([]int32, int, error) {
	bad := errGvarDeltas
	off := 0
	for len(out) < n {
		if off >= len(d) {
			return out, 0, bad
		}
		ctl := d[off]
		off++
		run := int(ctl&0x3F) + 1
		if len(out)+run > n {
			return out, 0, bad
		}
		var size int
		switch ctl & 0xC0 {
		case 0x80: // zero
		case 0x40:
			size = 2
		case 0xC0:
			size = 4
		default:
			size = 1
		}
		if off+size*run > len(d) {
			return out, 0, bad
		}
		for range run {
			var v int32
			switch size {
			case 1:
				v = int32(int8(d[off]))
			case 2:
				v = int32(d.i16(off))
			case 4:
				v = int32(d.u32(off))
			}
			off += size
			out = append(out, v)
		}
	}
	return out, off, nil
}

// iup infers the deltas of untouched points of each contour from its
// touched neighbours, as the gvar specification's "Inferred deltas for
// un-referenced point numbers" describes.
func iup(orig []Point, dx, dy []float32, touch []bool, ends []int) {
	start := 0
	for _, end := range ends {
		if end >= len(orig) {
			break
		}
		if end < start {
			continue // an empty contour (a repeated end point)
		}
		first := -1
		for i := start; i <= end; i++ {
			if touch[i] {
				first = i
				break
			}
		}
		if first < 0 {
			start = end + 1
			continue
		}
		n := end - start + 1
		next := func(i int) int {
			if i == end {
				return start
			}
			return i + 1
		}
		// Walk the touched points from first around the contour; fill
		// the gap after each one up to the next touched point.
		prev := first
		for k := 0; k < n; {
			q := next(prev)
			k++
			for !touch[q] {
				q = next(q)
				k++
			}
			for i := next(prev); i != q; i = next(i) {
				dx[i] = inferDelta(orig[i].X, orig[prev].X, orig[q].X, dx[prev], dx[q])
				dy[i] = inferDelta(orig[i].Y, orig[prev].Y, orig[q].Y, dy[prev], dy[q])
			}
			prev = q
		}
		start = end + 1
	}
}

func inferDelta(t, p, q float32, dp, dq float32) float32 {
	switch {
	case p == q:
		if dp == dq {
			return dp
		}
		return 0
	case t <= min(p, q):
		if p < q {
			return dp
		}
		return dq
	case t >= max(p, q):
		if p > q {
			return dp
		}
		return dq
	}
	return dp + (t-p)/(q-p)*(dq-dp)
}
