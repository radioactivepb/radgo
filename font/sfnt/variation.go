package sfnt

import (
	"fmt"
	"math"
)

// Axis is one design axis of a variable font, from its fvar table.
type Axis struct {
	Tag     string  // such as "wght" (weight) or "wdth" (width)
	Min     float64 // smallest value, in the axis's design units
	Default float64 // the value the font draws at unless Instance says otherwise
	Max     float64 // largest value
	Hidden  bool    // the font asks applications not to offer the axis in menus
	Name    string  // the axis's name from the name table, "" when absent
}

// maxAxes caps the axes of a variable font: real fonts have fewer than
// 20, and fvar may declare 65,535. A font with more is treated as not
// variable, so that Axes and Instance stay linear in the file size.
const maxAxes = 64

// Axes returns the variation axes of a variable font, in fvar order, or
// nil for a font that is not variable. A font that declares more than 64
// axes is treated as not variable.
func (f *Font) Axes() []Axis {
	out := f.axes()
	for i := range out {
		out[i].Name = f.Name(f.axisNameID(i))
	}
	return out
}

// axes reads the fvar axis records without their names (Axes adds
// them), so that Instance does not scan the name table.
func (f *Font) axes() []Axis {
	fv := f.tables[tag("fvar")]
	n, size, off := int(fv.u16(8)), int(fv.u16(10)), int(fv.u16(4))
	if len(fv) < 16 || size < 20 || n == 0 || n > maxAxes {
		return nil
	}
	var out []Axis
	for i := 0; i < n; i++ {
		r := fv.slice(off+i*size, 20)
		if r == nil {
			break
		}
		a := Axis{
			Tag:     tagString(r.u32(0)),
			Min:     fixed(r.u32(4)),
			Default: fixed(r.u32(8)),
			Max:     fixed(r.u32(12)),
			Hidden:  r.u16(16)&1 != 0,
		}
		// The specification requires Min <= Default <= Max; clamp a
		// font that breaks it, as FreeType does, so that normalizing
		// never divides by a negative range.
		a.Min = math.Min(a.Min, a.Default)
		a.Max = math.Max(a.Max, a.Default)
		out = append(out, a)
	}
	return out
}

// axisNameID returns the name ID of fvar axis i, which axes has read.
func (f *Font) axisNameID(i int) NameID {
	fv := f.tables[tag("fvar")]
	return NameID(fv.u16(int(fv.u16(4)) + i*int(fv.u16(10)) + 18))
}

func fixed(v uint32) float64 { return float64(int32(v)) / 65536 }

// Instance returns a copy of f that draws at the given axis values, keyed
// by axis tag (such as {"wght": 700}) in design units; values outside an
// axis's range are clamped to it, and axes not given keep their defaults.
// f itself is not changed, and both may be used at once.
//
// Instance varies the outlines of CFF2 fonts and, through the HVAR
// table, their advance widths. Metrics variations (MVAR), side bearings
// and kerning keep the default instance's values, as do Style, Metrics
// and the names. TrueType outline variations (gvar) are not supported
// yet (a later version may vary them): for such a font, as for one that
// is not variable or a tag it has no axis for, the result draws the
// default instance, advances included. A Font does not report the axis
// values it draws at.
func (f *Font) Instance(loc map[string]float64) *Font {
	g := *f
	g.cffScalars, g.hvar, g.hvarScalars = nil, nil, nil
	axes := f.axes()
	if len(axes) == 0 {
		return &g
	}
	coords := make([]float32, len(axes))
	for i, a := range axes {
		v, ok := loc[a.Tag]
		if !ok || math.IsNaN(v) {
			continue
		}
		v = math.Max(a.Min, math.Min(a.Max, v))
		var n float64
		switch {
		case v < a.Default:
			n = (v - a.Default) / (a.Default - a.Min)
		case v > a.Default:
			n = (v - a.Default) / (a.Max - a.Default)
		}
		coords[i] = f2dot14(n)
	}
	f.avarMap(coords)
	moved := false
	for _, c := range coords {
		moved = moved || c != 0
	}
	if !moved {
		return &g
	}
	if f.cff == nil || !f.cff.v2 {
		// TrueType outline variations (gvar) are not supported: such a
		// font keeps its default instance, advances included, so that
		// its advances match its outlines.
		return &g
	}
	if f.cff.vstore != nil {
		g.cffScalars = f.cff.vstore.regionScalars(coords)
	}
	if h := f.hvarStore(); h != nil {
		g.hvar, g.hvarScalars = h, h.regionScalars(coords)
	}
	return &g
}

// f2dot14 rounds a normalized coordinate to the 2.14 fixed point the
// variation tables are computed in.
func f2dot14(v float64) float32 {
	return float32(math.Round(math.Max(-1, math.Min(1, v))*16384) / 16384)
}

// avarMap applies the avar segment maps to normalized coordinates.
func (f *Font) avarMap(coords []float32) {
	av := f.tables[tag("avar")]
	// avar version 2 starts with the same segment maps.
	if len(av) < 8 || av.u16(0) < 1 || av.u16(0) > 2 || int(av.u16(6)) != len(coords) {
		return
	}
	p := 8
	for i := range coords {
		n := int(av.u16(p))
		m := av.slice(p+2, 4*n)
		if m == nil {
			return
		}
		p += 2 + 4*n
		coords[i] = segmentMap(m, n, coords[i])
	}
}

// segmentMap maps v through n (from, to) pairs of 2.14 values,
// piecewise linearly; an empty map is the identity.
func segmentMap(m data, n int, v float32) float32 {
	if n < 1 {
		return v
	}
	from := func(i int) float32 { return float32(m.i16(4*i)) / 16384 }
	to := func(i int) float32 { return float32(m.i16(4*i+2)) / 16384 }
	if v <= from(0) {
		return to(0)
	}
	for i := 1; i < n; i++ {
		if v < from(i) {
			f0, f1 := from(i-1), from(i)
			if f1 <= f0 {
				return to(i)
			}
			r := to(i-1) + (v-f0)*(to(i)-to(i-1))/(f1-f0)
			return f2dot14(float64(r))
		}
		if v == from(i) {
			return to(i)
		}
	}
	return to(n - 1)
}

// varStore is an ItemVariationStore (OpenType "OTVarCommonFormats").
type varStore struct {
	d           data
	axisCount   int
	regionCount int
	regions     data   // regionCount records of axisCount (start, peak, end)
	items       []data // each ItemVariationData
}

func parseVarStore(d data) (*varStore, error) {
	if d.u16(0) != 1 {
		return nil, fmt.Errorf("%w: ItemVariationStore format %d", ErrUnsupported, d.u16(0))
	}
	v := &varStore{d: d}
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
	for i := 0; i < n; i++ {
		it := d.from(int(d.u32(8 + 4*i)))
		if len(it) < 6 || 8+4*i+4 > len(d) {
			return nil, fmt.Errorf("%w: ItemVariationData", ErrMalformed)
		}
		v.items = append(v.items, it)
	}
	return v, nil
}

// dataRegions returns the region indexes of ItemVariationData i (16 bits
// each) and their count, or -1 when there is no such data.
func (v *varStore) dataRegions(i int) (data, int) {
	if i < 0 || i >= len(v.items) {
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

// regionScalars returns how much each region applies at the normalized
// coordinates (one per fvar axis): the product over its axes of the tent
// function each (start, peak, end) describes.
func (v *varStore) regionScalars(coords []float32) []float32 {
	out := make([]float32, v.regionCount)
	for r := range out {
		s := float32(1)
		for a := 0; a < v.axisCount && s != 0; a++ {
			p := 6 * (r*v.axisCount + a)
			start := float32(v.regions.i16(p)) / 16384
			peak := float32(v.regions.i16(p+2)) / 16384
			end := float32(v.regions.i16(p+4)) / 16384
			var c float32
			if a < len(coords) {
				c = coords[a]
			}
			switch {
			case peak == 0, start > peak, peak > end, start < 0 && end > 0:
				// The axis does not limit the region.
			case c == peak:
			case c <= start, c >= end:
				s = 0
			case c < peak:
				s *= (c - start) / (peak - start)
			default:
				s *= (end - c) / (end - peak)
			}
		}
		out[r] = s
	}
	return out
}

// delta returns the delta of item (outer, inner) at the region scalars sc.
func (v *varStore) delta(outer, inner int, sc []float32) float32 {
	if outer < 0 || outer >= len(v.items) {
		return 0
	}
	it := v.items[outer]
	words := int(it.u16(2))
	long := words&0x8000 != 0
	words &= 0x7FFF
	regions, k := v.dataRegions(outer)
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
		if r := int(regions.u16(2 * j)); r < len(sc) {
			sum += float32(d) * sc[r]
		}
	}
	return sum
}

// hvarStore returns the HVAR table's ItemVariationStore, or nil.
func (f *Font) hvarStore() *varStore {
	h := f.tables[tag("HVAR")]
	if len(h) < 20 || h.u16(0) != 1 {
		return nil
	}
	vs, err := parseVarStore(h.from(int(h.u32(4))))
	if err != nil {
		return nil
	}
	return vs
}

// advanceDelta returns the HVAR change to glyph g's advance in this
// instance.
func (f *Font) advanceDelta(g int) float32 {
	if f.hvar == nil {
		return 0
	}
	h, vs := f.tables[tag("HVAR")], f.hvar
	outer, inner := 0, g
	if mo := int(h.u32(8)); mo != 0 {
		var ok bool
		if outer, inner, ok = deltaSetIndex(h.from(mo), g); !ok {
			return 0
		}
	}
	return vs.delta(outer, inner, f.hvarScalars)
}

// deltaSetIndex looks glyph g up in a DeltaSetIndexMap; a glyph past
// its end uses the last entry.
func deltaSetIndex(m data, g int) (outer, inner int, ok bool) {
	format, entry := m.u8(0), int(m.u8(1))
	var count, p int
	switch format {
	case 0:
		count, p = int(m.u16(2)), 4
	case 1:
		count, p = int(m.u32(2)), 6
	default:
		return 0, 0, false
	}
	if count <= 0 {
		return 0, 0, false
	}
	g = min(g, count-1)
	size := (entry>>4)&3 + 1
	bits := entry&15 + 1
	e := m.slice(p+g*size, size)
	if e == nil {
		return 0, 0, false
	}
	var v uint32
	for _, b := range e {
		v = v<<8 | uint32(b)
	}
	return int(v >> bits), int(v & (1<<bits - 1)), true
}
