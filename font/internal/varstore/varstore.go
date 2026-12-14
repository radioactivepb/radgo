// Package varstore reads the OpenType item variation store and
// delta-set index map ("OpenType font variations common table formats"),
// which CFF2, HVAR, MVAR, avar version 2, GDEF and COLR share. It is
// internal to radlib's font packages: font/sfnt, font/shape and
// font/color evaluate the same structures the same way, as HarfBuzz does
// (VarRegionAxis::evaluate, ItemVariationStore::get_delta).
//
// A store is parsed once (Parse) and then read lazily from the table
// bytes; every accessor tolerates truncated or hostile data, and a
// missing or malformed item has no delta. Per instance only the region
// scalars are computed, once (Store.Scalars), so a lookup costs one row
// read and a short dot product.
package varstore

import (
	"errors"
	"fmt"
	"sync"
)

// Errors returned by Parse. Callers wrap them in their own package's
// sentinel errors.
var (
	ErrMalformed   = errors.New("varstore: malformed item variation store")
	ErrUnsupported = errors.New("varstore: unsupported item variation store format")
)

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

// slice returns d[off:off+n], or nil when that is out of range.
func (d data) slice(off, n int) data {
	if off < 0 || n < 0 || off > len(d) || n > len(d)-off {
		return nil
	}
	return d[off : off+n]
}

// from returns d[off:], or nil when off is out of range (a u32 offset
// that is negative as an int on 32-bit platforms included).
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

// Store is an ItemVariationStore. A nil *Store is valid and has no
// deltas.
type Store struct {
	axisCount   int
	regionCount int
	regions     data   // regionCount records of axisCount (start, peak, end)
	items       []data // each ItemVariationData
}

// Parse parses an ItemVariationStore that starts at b[0]. The error
// wraps ErrUnsupported for a format other than 1 and ErrMalformed for a
// region list or data offset that does not fit.
func Parse(b []byte) (*Store, error) {
	d := data(b)
	if d.u16(0) != 1 {
		return nil, fmt.Errorf("%w: format %d", ErrUnsupported, d.u16(0))
	}
	v := &Store{}
	rl := d.from(int(d.u32(2)))
	v.axisCount, v.regionCount = int(rl.u16(0)), int(rl.u16(2))
	// Compare before multiplying: 6*axisCount*regionCount reaches 2.6e10
	// and wraps on 32-bit platforms.
	if len(rl) < 4 || v.regionCount > 0 && (v.axisCount == 0 || v.regionCount > (len(rl)-4)/(6*v.axisCount)) {
		return nil, fmt.Errorf("%w: VariationRegionList", ErrMalformed)
	}
	v.regions = rl.slice(4, 6*v.axisCount*v.regionCount)
	if v.regions == nil {
		return nil, fmt.Errorf("%w: VariationRegionList", ErrMalformed)
	}
	n := int(d.u16(6))
	if !Fits(d, 8, n, 4) {
		return nil, fmt.Errorf("%w: ItemVariationData", ErrMalformed)
	}
	v.items = make([]data, n)
	for i := range v.items {
		it := d.from(int(d.u32(8 + 4*i)))
		if len(it) < 6 {
			return nil, fmt.Errorf("%w: ItemVariationData", ErrMalformed)
		}
		v.items[i] = it
	}
	return v, nil
}

// NumRegions returns the number of variation regions, the length of the
// slice Scalars returns.
func (v *Store) NumRegions() int {
	if v == nil {
		return 0
	}
	return v.regionCount
}

// DataRegions returns the region indexes of ItemVariationData i (16 bits
// each, big-endian) and their count, or -1 when there is no such data.
func (v *Store) DataRegions(i int) ([]byte, int) {
	if v == nil || i < 0 || i >= len(v.items) {
		return nil, -1
	}
	it := v.items[i]
	k := int(it.u16(4))
	r := it.slice(6, 2*k)
	if r == nil {
		return nil, -1
	}
	return r, k
}

// Scalars returns how much each region applies at the normalized
// coordinates (F2Dot14, one per fvar axis; missing axes are 0): the
// product over its axes of the tent function each (start, peak, end)
// describes.
func (v *Store) Scalars(coords []int16) []float32 {
	if v == nil {
		return nil
	}
	out := make([]float32, v.regionCount)
	for r := range out {
		s := float32(1)
		for a := 0; a < v.axisCount && s != 0; a++ {
			p := 6 * (r*v.axisCount + a)
			var c int16
			if a < len(coords) {
				c = coords[a]
			}
			s *= RegionAxisScalar(int(c), int(v.regions.i16(p)), int(v.regions.i16(p+2)), int(v.regions.i16(p+4)))
		}
		out[r] = s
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

// Delta returns the delta of item (outer, inner) at the region scalars
// sc from Scalars, summed in float32 in the store's order as HarfBuzz
// does. A missing item has no delta.
func (v *Store) Delta(outer, inner int, sc []float32) float32 {
	if v == nil || outer < 0 || outer >= len(v.items) {
		return 0
	}
	it := v.items[outer]
	words := int(it.u16(2))
	long := words&0x8000 != 0
	words &= 0x7FFF
	regions, k := v.DataRegions(outer)
	if k <= 0 || inner < 0 || inner >= int(it.u16(0)) || words > k {
		return 0
	}
	big, small := 2, 1
	if long {
		big, small = 4, 2
	}
	rowSize := words*big + (k-words)*small
	if inner > len(it)/rowSize {
		return 0 // and inner*rowSize cannot overflow
	}
	row := it.slice(6+2*k+inner*rowSize, rowSize)
	if row == nil {
		return 0
	}
	rd := data(regions)
	var sum float32
	for j := 0; j < k; j++ {
		var d int32
		switch {
		case j < words && long:
			d = int32(row.u32(4 * j))
		case j < words:
			d = int32(row.i16(2 * j))
		case long:
			d = int32(row.i16(words*4 + 2*(j-words)))
		default:
			d = int32(int8(row.u8(words*2 + (j - words))))
		}
		if r := int(rd.u16(2 * j)); r < len(sc) {
			sum += float32(d) * sc[r]
		}
	}
	return sum
}

// DeltaIndex is Delta for a 32-bit variation index: outer in the high
// 16 bits, inner in the low 16. The index 0xFFFFFFFF (NO_VARIATION_INDEX)
// has no delta.
func (v *Store) DeltaIndex(idx uint32, sc []float32) float32 {
	if idx == 0xFFFFFFFF {
		return 0
	}
	return v.Delta(int(idx>>16), int(idx&0xFFFF), sc)
}

// memoRegions is the region count above which Instance remembers an
// item's delta. Real fonts use a few dozen regions per item; a hostile
// one can use 65,535, about 80 µs a delta, and ask for the same few items
// from every glyph and paint.
const memoRegions = 64

// Instance is a Store evaluated at one instance's region scalars. It
// remembers the deltas of items with more than memoRegions regions, so
// that, however often they are asked for, the work of computing them is
// bounded by the store's size: each such row holds at least that many
// bytes, and so is the memo's memory. Smaller items cost at most
// memoRegions steps each. It is safe
// for concurrent use. A nil *Instance has no deltas.
type Instance struct {
	s  *Store
	sc []float32

	mu       sync.Mutex
	memo     map[uint32]float32
	computed int // memoized items computed; for tests
}

// NewInstance returns s evaluated at the normalized coordinates coords
// (as Scalars takes them), or nil when s is nil.
func NewInstance(s *Store, coords []int16) *Instance {
	if s == nil {
		return nil
	}
	return &Instance{s: s, sc: s.Scalars(coords)}
}

// Delta returns the delta of item (outer, inner), as Store.Delta does.
func (in *Instance) Delta(outer, inner int) float32 {
	if in == nil {
		return 0
	}
	// Only items that exist are remembered, so the memo holds at most one
	// entry per row of the store.
	if _, k := in.s.DataRegions(outer); k <= memoRegions || inner < 0 || inner >= int(in.s.items[outer].u16(0)) {
		return in.s.Delta(outer, inner, in.sc)
	}
	// outer and inner are below 65,536: both counts are 16-bit.
	key := uint32(outer)<<16 | uint32(inner)
	in.mu.Lock()
	defer in.mu.Unlock()
	if d, ok := in.memo[key]; ok {
		return d
	}
	if in.memo == nil {
		in.memo = map[uint32]float32{}
	}
	d := in.s.Delta(outer, inner, in.sc)
	in.memo[key] = d
	in.computed++
	return d
}

// DeltaIndex is Delta for a 32-bit variation index, as Store.DeltaIndex.
func (in *Instance) DeltaIndex(idx uint32) float32 {
	if idx == 0xFFFFFFFF {
		return 0
	}
	return in.Delta(int(idx>>16), int(idx&0xFFFF))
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

// Lookup maps i, clamping it to the map's entries as the specification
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
