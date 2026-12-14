package sfnt

import (
	"fmt"
	"math"
)

// Font variations: the fvar, avar, gvar, HVAR and MVAR tables of variable
// fonts, and the CFF2 blend. A Font from Parse is the default instance;
// Instance returns another Font at chosen axis values, whose LoadGlyph,
// GlyphAdvance, AdvanceWidth, Metrics and Style give that instance's
// outlines and metrics. The coordinate pipeline (normalization, avar,
// F2Dot14 rounding) and the gvar, HVAR and MVAR arithmetic follow
// HarfBuzz (hb-ot-var-*.hh), whose results the tests compare against.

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

// varFont holds the variation tables of a variable font, parsed once by
// Parse and shared by all its instances.
type varFont struct {
	axes []Axis // without names; see Axes
	avar data
	// avar version 2's variation store and its delta-set index map
	// (nil: identity), or a nil store when avar has none.
	avar2    *varStore
	avar2Map *deltaSetMap
	gvar     *gvarTable
	hvar     *hvarTable
	mvar     *mvarTable
}

// instance is a Font's position in a variable font's design space. A
// Font at the default instance has none.
type instance struct {
	user       []float64 // user-space value of each axis, clamped
	coords     []int16   // normalized coordinates, F2Dot14, after avar; not all 0
	gvarShared []float32 // scalar of each gvar shared tuple
	cff        []float32 // region scalars of the CFF2 store
	hvar, mvar []float32 // region scalars of the HVAR and MVAR stores
}

func parseVariations(f *Font) *varFont {
	axes := f.axes()
	if len(axes) == 0 {
		return nil
	}
	v := &varFont{axes: axes}
	if a := f.tables[tag("avar")]; len(a) >= 8 && (a.u16(0) == 1 || a.u16(0) == 2) {
		v.avar = a
		v.parseAvar2()
	}
	if f.glyf != nil {
		v.gvar = parseGvar(f.tables[tag("gvar")], len(axes))
	}
	if h := f.tables[tag("HVAR")]; h != nil {
		v.hvar = parseHVAR(h)
	}
	if m := f.tables[tag("MVAR")]; m != nil {
		v.mvar = parseMVAR(m)
	}
	return v
}

// Axes returns the variation axes of a variable font, in fvar order, or
// nil for a font that is not variable. A font that declares more than 64
// axes is treated as not variable.
func (f *Font) Axes() []Axis {
	if f.vf == nil {
		return nil
	}
	out := append([]Axis(nil), f.vf.axes...)
	for i := range out {
		out[i].Name = f.Name(f.axisNameID(i))
	}
	return out
}

// axes reads the fvar axis records without their names (Axes adds
// them).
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
		// The specification requires Min <= Default <= Max; widen a
		// range that leaves out the default, as FreeType and HarfBuzz
		// do, so that normalizing never divides by a negative range.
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
// axis's range are clamped to it, NaN values and tags the font has no
// axis for are ignored, and axes not given take their defaults (not f's
// values, when f is itself an instance). f itself is not changed, and
// both may be used at once. On a font that is not variable Instance
// returns a copy of f.
//
// At an instance, LoadGlyph applies the gvar deltas (TrueType) or the
// CFF2 blend; GlyphAdvance and AdvanceWidth apply the HVAR deltas or,
// for a TrueType font without HVAR, use the gvar phantom points; Metrics
// applies the MVAR deltas; Style reports the wght, ital and slnt values;
// NormalizedCoords reports the coordinates. Kern, the names, Subset and
// SubsetRenumbered keep the default instance's values. Instance does its
// set-up in time proportional to the variation tables' header sizes, so
// call it once per instance, not per glyph.
func (f *Font) Instance(loc map[string]float64) *Font {
	g := *f
	g.inst = nil
	v := f.vf
	if v == nil {
		return &g
	}
	user := make([]float64, len(v.axes))
	c := make([]int32, len(v.axes))
	for i, a := range v.axes {
		user[i] = a.Default
		if x, ok := loc[a.Tag]; ok && !math.IsNaN(x) {
			user[i] = min(max(x, a.Min), a.Max)
		}
		c[i] = normalizeAxis(a, user[i])
	}
	v.applyAvar(c)
	coords := make([]int16, len(c))
	moved := false
	for i, x := range c {
		coords[i] = int16((x + 2) >> 2) // 16.16 to F2Dot14, as HarfBuzz rounds
		moved = moved || coords[i] != 0
	}
	if !moved {
		// The default instance draws exactly as the font does.
		return &g
	}
	in := &instance{user: user, coords: coords}
	if gv := v.gvar; gv != nil {
		in.gvarShared = make([]float32, gv.nShared)
		for i := range in.gvarShared {
			in.gvarShared[i] = tupleScalar(coords, gv.shared[2*gv.nAxes*i:], nil, nil)
		}
	}
	if f.cff != nil && f.cff.vstore != nil {
		in.cff = f.cff.vstore.regionScalars(coords)
	}
	if v.hvar != nil {
		in.hvar = v.hvar.store.regionScalars(coords)
	}
	if v.mvar != nil {
		in.mvar = v.mvar.store.regionScalars(coords)
	}
	g.inst = in
	return &g
}

// varied reports whether f is at a non-default instance.
func (f *Font) varied() bool { return f.inst != nil }

// NormalizedCoords returns the normalized design coordinates f draws at,
// one per axis in fvar order, after avar: from -1 to 1, 0 at an axis's
// default, each an exact multiple of 1/16384 (the F2Dot14 values that
// the item variation stores of GDEF, GPOS, COLR and HVAR are evaluated
// at, as HarfBuzz's hb_font_get_var_coords_normalized gives them). It
// returns nil for a font that is not variable and at the default
// instance.
func (f *Font) NormalizedCoords() []float64 {
	if !f.varied() {
		return nil
	}
	out := make([]float64, len(f.inst.coords))
	for i, c := range f.inst.coords {
		out[i] = float64(c) / 16384
	}
	return out
}

// normalizeAxis maps a user value to a normalized coordinate in 16.16
// fixed point, as HarfBuzz's hb_ot_var_normalize_coords does, in float32
// like it so that the results agree to the last bit.
func normalizeAxis(a Axis, x float64) int32 {
	v, lo, def, hi := float32(x), float32(a.Min), float32(a.Default), float32(a.Max)
	v = min(max(v, lo), hi)
	var n float32
	switch {
	case v == def:
		return 0
	case v < def:
		n = (v - def) / (def - lo)
	default:
		n = (v - def) / (hi - def)
	}
	return int32(roundf(n * 65536))
}

// roundf rounds as HarfBuzz's roundf does: half toward +infinity
// (floor(x + 0.5) in float64; hb-algs.hh replaces C's roundf with it), so
// that a delta of exactly -22.5 rounds to -22 as in HarfBuzz, not -23.
func roundf(x float32) float32 { return float32(math.Floor(float64(x) + 0.5)) }

// roundClamp rounds x as roundf does and clamps it to lo..hi before
// converting, so that every platform gives the same int (a float to int
// conversion out of range or of NaN is implementation-defined in Go).
// NaN gives 0 clamped to lo..hi; infinities clamp like any other value.
func roundClamp(x float32, lo, hi int) int {
	r := math.Floor(float64(x) + 0.5)
	if r != r { // NaN: min and max would pass it through
		r = 0
	}
	return int(min(max(r, float64(lo)), float64(hi)))
}

// addDelta adds a variation delta to a table value as HarfBuzz does,
// v + roundf(delta) in integers, and clamps the sum to lo..hi. Rounding
// the float32 sum instead would first lose the delta's low bits to the
// value's (600 + 0.49998 rounds to 601 in float32; HarfBuzz gives 600).
func addDelta(v int, delta float32, lo, hi int) int {
	d := math.Floor(float64(delta) + 0.5)
	if d != d {
		d = 0
	}
	// v and d are integers below 2^53 in magnitude (|delta| is at most
	// 65,535 x 2^31 for an item store), so the float64 sum is exact.
	s := float64(v) + d
	return int(min(max(s, float64(lo)), float64(hi)))
}

// applyAvar maps 16.16 normalized coordinates through avar's segment
// maps and, for avar version 2, its variation deltas, as HarfBuzz's
// avar::map_coords_16_16 does.
func (v *varFont) applyAvar(c []int32) {
	a := v.avar
	if a == nil {
		return
	}
	axes := int(a.u16(6))
	n := min(axes, len(c))
	off := 8
	for i := 0; i < axes; i++ {
		cnt := int(a.u16(off))
		seg := a.slice(off+2, 4*cnt)
		if seg == nil {
			return // a broken avar maps nothing, from this axis on
		}
		if i < n {
			// HarfBuzz leaves a broken map's result unclamped; sfnt
			// keeps coordinates in [-1, 1], where every valid map
			// lands, so that they fit F2Dot14.
			m := min(max(mapSegments(seg, cnt, float32(c[i])/65536), -1), 1)
			c[i] = int32(roundf(m * 65536))
		}
		off += 2 + 4*cnt
	}
	store, m := v.avar2, v.avar2Map
	if store == nil {
		return
	}
	c214 := make([]int16, len(c))
	for i, x := range c {
		c214[i] = int16(roundf(float32(x) / 4))
	}
	sc := store.regionScalars(c214)
	for i := range c {
		outer, inner := m.lookup(i)
		d := min(max(store.delta(outer, inner, sc)*4, -1<<17), 1<<17)
		c[i] = min(max(c[i]+int32(roundf(d)), -1<<16), 1<<16)
	}
}

// parseAvar2 parses avar version 2's variation store and index map once,
// for all instances. They follow the segment maps; a broken segment map
// stops applyAvar before it reaches them, so they are left out then.
func (v *varFont) parseAvar2() {
	a := v.avar
	off := 8
	for range int(a.u16(6)) {
		cnt := int(a.u16(off))
		if a.slice(off+2, 4*cnt) == nil {
			return
		}
		off += 2 + 4*cnt
	}
	if a.u16(0) != 2 || off+8 > len(a) || a.u32(off+4) == 0 {
		return
	}
	store, err := parseVarStore(a.from(int(a.u32(off + 4))))
	if err != nil {
		return
	}
	v.avar2 = store
	if o := int(a.u32(off)); o != 0 {
		v.avar2Map = parseDeltaSetMap(a.from(o))
	}
}

// mapSegments is HarfBuzz's SegmentMaps::map_float, including its
// recovery for maps that lack the required -1, 0 and 1 entries or repeat
// them.
func mapSegments(seg data, n int, x float32) float32 {
	from := func(i int) float32 { return float32(seg.i16(4*i)) / 16384 }
	to := func(i int) float32 { return float32(seg.i16(4*i+2)) / 16384 }
	if n == 0 {
		return x
	}
	if n == 1 {
		return x - from(0) + to(0)
	}
	start, end := 0, n
	if from(0) == -1 && to(0) == -1 && from(1) == -1 {
		start++
	}
	if from(end-1) == 1 && to(end-1) == 1 && from(end-2) == 1 {
		end--
	}
	i := start
	for i < end && x != from(i) {
		i++
	}
	if i < end {
		j := i
		for j+1 < end && x == from(j+1) {
			j++
		}
		switch {
		case i == j:
			return to(i)
		case i+2 == j:
			return to(i + 1)
		case x < 0:
			return to(j)
		case x > 0:
			return to(i)
		case math.Abs(float64(to(i))) < math.Abs(float64(to(j))):
			return to(i)
		default:
			return to(j)
		}
	}
	for i = start; i < end && !(x < from(i)); i++ {
	}
	switch i {
	case start:
		return x - from(start) + to(start)
	case end:
		return x - from(end-1) + to(end-1)
	}
	b0, b1, a0, a1 := from(i-1), to(i-1), from(i), to(i)
	return b1 + ((a1-b1)*(x-b0))/(a0-b0)
}

// varStore is an ItemVariationStore (OpenType "OTVarCommonFormats"),
// shared by CFF2, HVAR, MVAR and avar version 2.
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
// coordinates (F2Dot14, one per fvar axis; missing axes are 0): the
// product over its axes of the tent function each (start, peak, end)
// describes.
func (v *varStore) regionScalars(coords []int16) []float32 {
	out := make([]float32, v.regionCount)
	for r := range out {
		s := float32(1)
		for a := 0; a < v.axisCount && s != 0; a++ {
			p := 6 * (r*v.axisCount + a)
			var c int16
			if a < len(coords) {
				c = coords[a]
			}
			s *= regionAxisScalar(int(c), int(v.regions.i16(p)), int(v.regions.i16(p+2)), int(v.regions.i16(p+4)))
		}
		out[r] = s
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

// delta returns the delta of item (outer, inner) at the region scalars
// sc. A missing item has no delta.
func (v *varStore) delta(outer, inner int, sc []float32) float32 {
	if v == nil || outer < 0 || outer >= len(v.items) {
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
