// Package varstore reads the OpenType item variation store and
// delta-set index map ("OpenType font variations common table formats"),
// which HVAR, MVAR, avar version 2, GDEF and COLR share. It is internal to
// radlib's font packages: font/sfnt, font/shape and font/color evaluate
// the same structures the same way, as HarfBuzz does.
//
// Everything reads lazily from the table bytes, and every accessor
// tolerates truncated or hostile data: a missing or malformed item has no
// delta. Per instance only the region scalars are computed, once (see
// Store.Scalars), so a lookup costs one row read and a short dot product.
package varstore

// data is a byte slice whose accessors return zero instead of panicking
// when an offset is out of range.
type data []byte

func (d data) u8(off int) uint8 {
	if off < 0 || off >= len(d) {
		return 0
	}
	return d[off]
}

func (d data) u16(off int) uint16 {
	if off < 0 || off > len(d)-2 {
		return 0
	}
	return uint16(d[off])<<8 | uint16(d[off+1])
}

func (d data) i16(off int) int16 { return int16(d.u16(off)) }

func (d data) u32(off int) uint32 {
	if off < 0 || off > len(d)-4 {
		return 0
	}
	return uint32(d[off])<<24 | uint32(d[off+1])<<16 | uint32(d[off+2])<<8 | uint32(d[off+3])
}

func (d data) slice(off, n int) data {
	if off < 0 || n < 0 || off > len(d) || n > len(d)-off {
		return nil
	}
	return d[off : off+n]
}

func (d data) from(off int) data {
	if off < 0 || off > len(d) {
		return nil
	}
	return d[off:]
}

// Fits reports whether n records of size bytes fit in d from off,
// without overflowing int on 32-bit platforms.
func Fits(d []byte, off, n, size int) bool {
	if off < 0 || off > len(d) || n < 0 || size < 0 {
		return false
	}
	return size == 0 || n <= (len(d)-off)/size
}

// Store is an item variation store. A nil *Store is valid and has no
// deltas.
type Store struct {
	d       data
	regions data // the variation region list
	nAxes   int  // axes per region
	nReg    int  // regions
	nData   int  // item variation data subtables
}

// Parse parses an item variation store that starts at b[0]. It returns
// nil when b does not hold one (format other than 1, or a header that
// does not fit).
func Parse(b []byte) *Store {
	d := data(b)
	if len(d) < 8 || d.u16(0) != 1 {
		return nil
	}
	s := &Store{d: d, nData: int(d.u16(6))}
	if 8+4*s.nData > len(d) {
		return nil
	}
	if off := int(d.u32(2)); off != 0 {
		r := d.from(off)
		s.nAxes, s.nReg = int(r.u16(0)), int(r.u16(2))
		if !Fits(r, 4, s.nReg, 6*s.nAxes) {
			s.nAxes, s.nReg = 0, 0
		} else {
			s.regions = r
		}
	}
	return s
}

// NumRegions returns the number of variation regions, the length of the
// slice Scalars returns.
func (s *Store) NumRegions() int {
	if s == nil {
		return 0
	}
	return s.nReg
}

// Scalars returns the scalar of every region at the normalized
// coordinates c (F2Dot14, one per axis in fvar order; missing axes are
// 0). It returns nil when the store has no regions.
func (s *Store) Scalars(c []int16) []float32 {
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
			v *= RegionAxisScalar(int(coord), int(s.regions.i16(o)), int(s.regions.i16(o+2)), int(s.regions.i16(o+4)))
		}
		out[r] = v
	}
	return out
}

// RegionAxisScalar is one axis's factor of a variation region's scalar,
// as HarfBuzz's VarRegionAxis::evaluate computes it: invalid regions
// count as 1, as the specification asks. All values are F2Dot14.
func RegionAxisScalar(coord, start, peak, end int) float32 {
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

// Delta returns the delta of item (outer, inner) given the region
// scalars sc from Scalars, summed in float32 in the store's order as
// HarfBuzz does. A missing item has no delta.
func (s *Store) Delta(outer, inner int, sc []float32) float32 {
	if s == nil || outer < 0 || inner < 0 || outer >= s.nData || len(sc) == 0 {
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
	if idx == nil || !Fits(v, 6+2*nIdx, inner+1, rowSize) {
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

// DeltaIndex is Delta for a 32-bit variation index: outer in the high
// 16 bits, inner in the low 16. The index 0xFFFFFFFF (NO_VARIATION_INDEX)
// has no delta.
func (s *Store) DeltaIndex(idx uint32, sc []float32) float32 {
	if idx == 0xFFFFFFFF {
		return 0
	}
	return s.Delta(int(idx>>16), int(idx&0xFFFF), sc)
}

// DeltaSetMap is a DeltaSetIndexMap: it maps an index (a glyph ID, an
// axis, a COLR VarIndex) to an (outer, inner) item. A nil *DeltaSetMap
// is the identity map.
type DeltaSetMap struct {
	d         data // the entries
	n         int  // map count
	size      int  // bytes per entry
	innerBits int
}

// ParseDeltaSetMap parses a DeltaSetIndexMap that starts at b[0], or
// returns nil when b does not hold one.
func ParseDeltaSetMap(b []byte) *DeltaSetMap {
	d := data(b)
	if len(d) < 4 {
		return nil
	}
	ef := d.u8(1)
	m := &DeltaSetMap{size: int(ef>>4&3) + 1, innerBits: int(ef&0xF) + 1}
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

// Lookup maps i, clamping it to the last entry as the specification
// says. A missing or empty map is the identity, which HarfBuzz takes as
// outer i>>16, inner i&0xFFFF.
func (m *DeltaSetMap) Lookup(i int) (outer, inner int) {
	if m == nil || m.n == 0 {
		return i >> 16, i & 0xFFFF
	}
	i = min(max(i, 0), m.n-1)
	var v uint32
	for k := range m.size {
		v = v<<8 | uint32(m.d[i*m.size+k])
	}
	return int(v >> m.innerBits), int(v & (1<<m.innerBits - 1))
}
