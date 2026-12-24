package sfnt

import (
	"errors"
	"fmt"
	"math"
	"strings"

	"git.radon.win/radon/radgo/radlib/font/internal/varstore"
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
	Name    string  // the axis's name from the name table, "" when absent; cut to 256 characters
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
	avar2    *varstore.Store
	avar2Map *varstore.DeltaSetMap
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

// maxAxisName caps an axis's Name, in characters.
const maxAxisName = 256

// Axes returns the variation axes of a variable font, in fvar order, or
// nil for a font that is not variable. A font that declares more than 64
// axes is treated as not variable.
func (f *Font) Axes() []Axis {
	if f.vf == nil {
		return nil
	}
	out := append([]Axis(nil), f.vf.axes...)
	// One pass over the name table, each name cut short: all the axes of a
	// hostile font can name one 64 KB string.
	names := make(map[NameID]string, len(out))
	for i := range out {
		names[f.axisNameID(i)] = ""
	}
	f.namesCapped(names, maxAxisName)
	for i := range out {
		out[i].Name = names[f.axisNameID(i)]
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

// NamedInstance is a style a variable font offers by name, from its fvar
// table: a point in its design space such as "Bold" or "Condensed
// Light".
type NamedInstance struct {
	Name           string             // subfamily name from the name table, such as "Bold"; "" when absent
	PostScriptName string             // "" when the font gives none
	Coords         map[string]float64 // axis values by tag, in design units, ready for Instance
}

// maxNamedInstances caps NamedInstances: real fonts name fewer than 200,
// and fvar may declare 65,535 with an axis map each.
const maxNamedInstances = 1024

// maxInstanceName caps an instance's Name and PostScriptName, in
// characters: real ones are short ("Condensed SemiBold Italic"), and
// PostScript names are at most 63.
const maxInstanceName = 256

// NamedInstances returns the named instances of a variable font, in fvar
// order, or nil for a font that is not variable (see Axes). A font that
// declares more than 1024 lists its first 1024, records past the
// end of the table are dropped, and names are cut to 256 characters.
// Pass an instance's Coords to Instance to draw it.
func (f *Font) NamedInstances() []NamedInstance {
	if f.vf == nil {
		return nil
	}
	fv := f.tables[tag("fvar")]
	nAxes, axisSize, off := int(fv.u16(8)), int(fv.u16(10)), int(fv.u16(4))
	count, size := int(fv.u16(12)), int(fv.u16(14))
	coords := 4 + 4*nAxes
	if size < coords {
		return nil
	}
	// Only records that fit in the table count, whatever fvar declares.
	base := off + nAxes*axisSize
	n := min(count, maxNamedInstances, max(0, len(fv)-base)/size)
	if n == 0 {
		return nil
	}
	out := make([]NamedInstance, n)
	ids := make([][2]NameID, n) // subfamily and PostScript name IDs
	names := make(map[NameID]string)
	for i := range out {
		r := fv.slice(base+i*size, size)
		ids[i] = [2]NameID{NameID(r.u16(0)), 0xFFFF}
		if size >= coords+2 {
			ids[i][1] = NameID(r.u16(coords))
		}
		for _, id := range ids[i] {
			if id != 0xFFFF {
				names[id] = ""
			}
		}
		out[i].Coords = make(map[string]float64, nAxes)
		for j, a := range f.vf.axes {
			out[i].Coords[a.Tag] = fixed(r.u32(4 + 4*j))
		}
	}
	// One pass over the name table for all the IDs, each name cut short:
	// a hostile font can give each instance its own ID, all aliasing one
	// 64 KB string, and calling Name per instance cost 448 MB from a
	// 76 KB font.
	f.namesCapped(names, maxInstanceName)
	for i, id := range ids {
		out[i].Name, out[i].PostScriptName = names[id[0]], names[id[1]]
	}
	return out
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
		in.cff = f.cff.vstore.Scalars(coords)
	}
	if v.hvar != nil {
		in.hvar = v.hvar.store.Scalars(coords)
	}
	if v.mvar != nil {
		in.mvar = v.mvar.store.Scalars(coords)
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
	sc := store.Scalars(c214)
	for i := range c {
		outer, inner := m.Lookup(i)
		d := min(max(store.Delta(outer, inner, sc)*4, -1<<17), 1<<17)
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

// parseVarStore parses an ItemVariationStore (shared with font/shape
// and font/color through font/internal/varstore), wrapping its errors in
// sfnt's.
func parseVarStore(d data) (*varstore.Store, error) {
	v, err := varstore.Parse(d)
	switch {
	case errors.Is(err, varstore.ErrUnsupported):
		return nil, fmt.Errorf("%w: ItemVariationStore format %d", ErrUnsupported, d.u16(0))
	case err != nil:
		// The part (VariationRegionList, ItemVariationData), as main's
		// text had it, without varstore's own prefix.
		return nil, fmt.Errorf("%w: %s", ErrMalformed, strings.TrimPrefix(err.Error(), varstore.ErrMalformed.Error()+": "))
	}
	return v, nil
}
