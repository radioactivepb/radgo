package sfnt

// Item variation stores (OpenType "Item variation store" in the
// OpenType font variations common table formats), delta-set index maps,
// and the HVAR and MVAR tables built on them. Everything reads lazily
// from the table bytes; per instance only the region scalars are
// computed, once, so a lookup costs one row read and a short dot product.

// ivs is an item variation store.
type ivs struct {
	d       data
	regions data // the variation region list
	nAxes   int  // axes per region
	nReg    int  // regions
	nData   int  // item variation data subtables
}

// fits reports whether n records of size bytes fit in d from off,
// without overflowing int on 32-bit platforms.
func fits(d data, off, n, size int) bool {
	if off < 0 || off > len(d) || n < 0 || size < 0 {
		return false
	}
	return size == 0 || n <= (len(d)-off)/size
}

func parseIVS(d data) *ivs {
	if len(d) < 8 || d.u16(0) != 1 {
		return nil
	}
	s := &ivs{d: d, nData: int(d.u16(6))}
	if 8+4*s.nData > len(d) {
		return nil
	}
	if off := int(d.u32(2)); off != 0 {
		r := d.from(off)
		s.nAxes, s.nReg = int(r.u16(0)), int(r.u16(2))
		if !fits(r, 4, s.nReg, 6*s.nAxes) {
			s.nAxes, s.nReg = 0, 0
		} else {
			s.regions = r
		}
	}
	return s
}

// scalars returns the scalar of every region at the normalized
// coordinates c.
func (s *ivs) scalars(c []int16) []float32 {
	if s == nil || s.nReg == 0 {
		return nil
	}
	out := make([]float32, s.nReg)
	for r := range out {
		v := float32(1)
		for a := 0; a < s.nAxes && v != 0; a++ {
			o := 4 + 6*(r*s.nAxes+a)
			var coord int16
			if a < len(c) {
				coord = c[a]
			}
			v *= regionAxisScalar(int(coord), int(s.regions.i16(o)), int(s.regions.i16(o+2)), int(s.regions.i16(o+4)))
		}
		out[r] = v
	}
	return out
}

// regionAxisScalar is one axis's factor of a variation region's scalar,
// as HarfBuzz's VarRegionAxis::evaluate computes it: invalid regions
// count as 1, as the specification asks.
func regionAxisScalar(coord, start, peak, end int) float32 {
	switch {
	case peak == 0 || coord == peak:
		return 1
	case coord == 0:
		return 0
	case start > peak || peak > end:
		return 1
	case start < 0 && end > 0:
		return 1
	case coord <= start || end <= coord:
		return 0
	case coord < peak:
		return float32(coord-start) / float32(peak-start)
	default:
		return float32(end-coord) / float32(end-peak)
	}
}

// delta returns the delta of item (outer, inner) given the region scalars
// sc from scalars. A missing item has no delta.
func (s *ivs) delta(outer, inner int, sc []float32) float32 {
	if s == nil || outer >= s.nData {
		return 0
	}
	v := s.d.from(int(s.d.u32(8 + 4*outer)))
	if len(v) < 6 {
		return 0
	}
	items, wc, nIdx := int(v.u16(0)), int(v.u16(2)), int(v.u16(4))
	long := wc&0x8000 != 0
	wc &= 0x7FFF
	if inner >= items || wc > nIdx {
		return 0
	}
	// A row holds wc words then nIdx-wc bytes, or with LONG_WORDS wc
	// 32-bit values then 16-bit ones.
	big, small := 2, 1
	if long {
		big, small = 4, 2
	}
	rowSize := wc*big + (nIdx-wc)*small
	idx := v.slice(6, 2*nIdx)
	if idx == nil || !fits(v, 6+2*nIdx, inner+1, rowSize) {
		return 0
	}
	row := v.slice(6+2*nIdx+inner*rowSize, rowSize)
	var sum float32
	off := 0
	for i := 0; i < nIdx; i++ {
		var d int32
		switch {
		case i < wc && long:
			d = int32(row.u32(off))
			off += 4
		case i < wc || long:
			d = int32(row.i16(off))
			off += 2
		default:
			d = int32(int8(row[off]))
			off++
		}
		if r := int(idx.u16(2 * i)); r < len(sc) {
			sum += sc[r] * float32(d)
		}
	}
	return sum
}

// deltaSetMap is a DeltaSetIndexMap: it maps an index (a glyph ID, an
// axis) to an (outer, inner) item.
type deltaSetMap struct {
	d         data // the entries
	n         int  // map count
	size      int  // bytes per entry
	innerBits int
}

func parseDeltaSetMap(d data) *deltaSetMap {
	if len(d) < 4 {
		return nil
	}
	ef := d.u8(1)
	m := &deltaSetMap{size: int(ef>>4&3) + 1, innerBits: int(ef&0xF) + 1}
	var hdr int
	switch d.u8(0) {
	case 0:
		m.n, hdr = int(d.u16(2)), 4
	case 1:
		if len(d) < 6 {
			return nil
		}
		m.n, hdr = int(d.u32(2)), 6
	default:
		return nil
	}
	if m.n < 0 || m.n > (len(d)-hdr)/m.size {
		return nil
	}
	m.d = d.slice(hdr, m.n*m.size)
	return m
}

// lookup maps i, clamping it to the last entry as the specification
// says. A missing or empty map is the identity, which HarfBuzz takes as
// outer 0, inner i.
func (m *deltaSetMap) lookup(i int) (outer, inner int) {
	if m == nil || m.n == 0 {
		return i >> 16, i & 0xFFFF
	}
	i = min(i, m.n-1)
	var v uint32
	for k := range m.size {
		v = v<<8 | uint32(m.d[i*m.size+k])
	}
	return int(v >> m.innerBits), int(v & (1<<m.innerBits - 1))
}

// hvarTable is a parsed HVAR table.
type hvarTable struct {
	store  *ivs
	advMap *deltaSetMap // nil: glyph g is item (0, g)
	lsbMap *deltaSetMap // nil: no left side bearing deltas
}

func parseHVAR(d data) *hvarTable {
	if len(d) < 20 || d.u16(0) != 1 {
		return nil
	}
	h := &hvarTable{store: parseIVS(d.from(int(d.u32(4))))}
	if h.store == nil {
		return nil
	}
	if o := int(d.u32(8)); o != 0 {
		if h.advMap = parseDeltaSetMap(d.from(o)); h.advMap == nil {
			return nil
		}
	}
	if o := int(d.u32(12)); o != 0 {
		h.lsbMap = parseDeltaSetMap(d.from(o))
	}
	return h
}

// mvarTable is a parsed MVAR table.
type mvarTable struct {
	store   *ivs
	records data
	recSize int
	n       int
}

func parseMVAR(d data) *mvarTable {
	if len(d) < 12 || d.u16(0) != 1 {
		return nil
	}
	m := &mvarTable{recSize: int(d.u16(6)), n: int(d.u16(8))}
	if m.recSize < 8 || !fits(d, 12, m.n, m.recSize) {
		return nil
	}
	m.records = d.slice(12, m.recSize*m.n)
	if o := int(d.u16(10)); o != 0 {
		m.store = parseIVS(d.from(o))
	}
	if m.store == nil {
		return nil
	}
	return m
}

// delta returns the delta for a metric tag such as "xhgt". Records are
// sorted by tag; a binary search finds it.
func (m *mvarTable) delta(t uint32, sc []float32) float32 {
	if m == nil {
		return 0
	}
	lo, hi := 0, m.n
	for lo < hi {
		mid := (lo + hi) / 2
		r := mid * m.recSize
		switch rt := m.records.u32(r); {
		case rt < t:
			lo = mid + 1
		case rt > t:
			hi = mid
		default:
			return m.store.delta(int(m.records.u16(r+4)), int(m.records.u16(r+6)), sc)
		}
	}
	return 0
}
