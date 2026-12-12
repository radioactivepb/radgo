package sfnt

import "git.radon.win/radon/radlib-go/font/internal/varstore"

// The HVAR and MVAR tables, built on the item variation stores and
// delta-set index maps of font/internal/varstore (shared with font/shape
// and font/color).

// fits reports whether n records of size bytes fit in d from off,
// without overflowing int on 32-bit platforms.
func fits(d data, off, n, size int) bool { return varstore.Fits(d, off, n, size) }

// hvarTable is a parsed HVAR table.
type hvarTable struct {
	store  *varstore.Store
	advMap *varstore.DeltaSetMap // nil: glyph g is item (0, g)
	lsbMap *varstore.DeltaSetMap // nil: no left side bearing deltas
}

func parseHVAR(d data) *hvarTable {
	if len(d) < 20 || d.u16(0) != 1 {
		return nil
	}
	h := &hvarTable{store: varstore.Parse(d.from(int(d.u32(4))))}
	if h.store == nil {
		return nil
	}
	if o := int(d.u32(8)); o != 0 {
		if h.advMap = varstore.ParseDeltaSetMap(d.from(o)); h.advMap == nil {
			return nil
		}
	}
	if o := int(d.u32(12)); o != 0 {
		h.lsbMap = varstore.ParseDeltaSetMap(d.from(o))
	}
	return h
}

// mvarTable is a parsed MVAR table.
type mvarTable struct {
	store   *varstore.Store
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
		m.store = varstore.Parse(d.from(o))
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
			return m.store.Delta(int(m.records.u16(r+4)), int(m.records.u16(r+6)), sc)
		}
	}
	return 0
}
