package sfnt

// Delta-set index maps and the HVAR and MVAR tables, built on the item
// variation store (varStore, in variation.go). Everything reads lazily
// from the table bytes; per instance only the region scalars are
// computed, once, so a lookup costs one row read and a short dot product.

// fits reports whether n records of size bytes fit in d from off,
// without overflowing int on 32-bit platforms.
func fits(d data, off, n, size int) bool {
	if off < 0 || off > len(d) || n < 0 || size < 0 {
		return false
	}
	return size == 0 || n <= (len(d)-off)/size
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
	store  *varStore
	advMap *deltaSetMap // nil: glyph g is item (0, g)
	lsbMap *deltaSetMap // nil: no left side bearing deltas
}

func parseHVAR(d data) *hvarTable {
	if len(d) < 20 || d.u16(0) != 1 {
		return nil
	}
	store, err := parseVarStore(d.from(int(d.u32(4))))
	if err != nil {
		return nil
	}
	h := &hvarTable{store: store}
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
	store   *varStore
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
	o := int(d.u16(10))
	if o == 0 {
		return nil
	}
	var err error
	if m.store, err = parseVarStore(d.from(o)); err != nil {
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
