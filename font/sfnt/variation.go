package sfnt

import (
	"math"

	"git.radon.win/radon/radlib-go/font/internal/varstore"
)

// Font variations: the fvar, avar, gvar, HVAR and MVAR tables of variable
// TrueType fonts. A Font from Parse is the default instance; Instance
// returns another Font at chosen axis coordinates, whose LoadGlyph,
// GlyphAdvance, Metrics and Style give that instance's outlines and
// metrics. The results match HarfBuzz's hb_font_draw_glyph and
// hb_font_get_glyph_h_advance with the same variations set.

// maxAxes bounds the axes of a variable font. Real fonts have at most a
// dozen or so; a font that declares more than this is treated as static.
const maxAxes = 64

// Axis is one design axis of a variable font, from its fvar table. Values
// are in user space: the units of the axis, such as a weight of 100 to
// 900 for "wght" or degrees for "slnt".
type Axis struct {
	Tag               string // such as "wght", "wdth", "opsz", "ital", "slnt"
	Min, Default, Max float64
	Name              NameID // the axis name in the name table
	Hidden            bool   // the font asks applications not to show the axis
}

// Variation sets one axis to a user-space value, such as {"wght", 700}.
type Variation struct {
	Tag   string
	Value float64
}

// NamedInstance is a predefined instance of a variable font, such as
// "Bold" or "Condensed Light". Pass its Variations to Font.Instance.
type NamedInstance struct {
	Subfamily  NameID      // its style name, such as "Bold"
	PostScript NameID      // its PostScript name, or 0 when the font gives none
	Variations []Variation // one per axis, in fvar order
}

// varFont holds the variation tables of a variable font, shared by all
// its instances.
type varFont struct {
	fvar     data
	nAxes    int
	axesOff  int
	nInst    int
	instSize int
	axes     []Axis
	avar     data
	gvar     *gvarTable
	hvar     *hvarTable
	mvar     *mvarTable
}

// instance is a Font's position in a variable font's design space.
type instance struct {
	user       []float64 // user-space value of each axis, clamped
	coords     []int16   // normalized coordinates, F2Dot14, after avar
	gvarShared []float32 // scalar of each gvar shared tuple
	hvar, mvar []float32 // region scalars of the HVAR and MVAR stores
}

func parseVariations(f *Font) *varFont {
	fv := f.tables[tag("fvar")]
	if len(fv) < 16 || fv.u16(0) != 1 {
		return nil
	}
	v := &varFont{
		fvar:     fv,
		axesOff:  int(fv.u16(4)),
		nAxes:    int(fv.u16(8)),
		nInst:    int(fv.u16(12)),
		instSize: int(fv.u16(14)),
	}
	if v.nAxes == 0 || v.nAxes > maxAxes || fv.u16(10) != 20 ||
		fv.slice(v.axesOff, 20*v.nAxes) == nil {
		return nil
	}
	if v.instSize < 4+4*v.nAxes || !fits(fv, v.axesOff+20*v.nAxes, v.nInst, v.instSize) {
		v.nInst = 0
	}
	v.axes = make([]Axis, v.nAxes)
	for i := range v.axes {
		r := v.axesOff + 20*i
		fixed := func(o int) float64 { return float64(int32(fv.u32(r+o))) / 65536 }
		a := Axis{
			Tag:     tagString(fv.u32(r)),
			Min:     fixed(4),
			Default: fixed(8),
			Max:     fixed(12),
			Hidden:  fv.u16(r+16)&1 != 0,
			Name:    NameID(fv.u16(r + 18)),
		}
		// As HarfBuzz does, widen a range that leaves out the default.
		a.Min, a.Max = min(a.Min, a.Default), max(a.Max, a.Default)
		v.axes[i] = a
	}
	if a := f.tables[tag("avar")]; len(a) >= 8 && (a.u16(0) == 1 || a.u16(0) == 2) {
		v.avar = a
	}
	if f.glyf != nil {
		v.gvar = parseGvar(f.tables[tag("gvar")], v.nAxes)
	}
	if h := f.tables[tag("HVAR")]; h != nil {
		v.hvar = parseHVAR(h)
	}
	if m := f.tables[tag("MVAR")]; m != nil {
		v.mvar = parseMVAR(m)
	}
	return v
}

// IsVariable reports whether the font has design axes (an fvar table).
// CFF2 variable fonts are refused by Parse, so a variable font here always
// has glyf outlines (or none).
func (f *Font) IsVariable() bool { return f.vf != nil }

// Axes returns the font's design axes, or nil for a static font. The
// slice is a copy.
func (f *Font) Axes() []Axis {
	if f.vf == nil {
		return nil
	}
	return append([]Axis(nil), f.vf.axes...)
}

// NamedInstances returns the font's predefined instances, in fvar order.
func (f *Font) NamedInstances() []NamedInstance {
	v := f.vf
	if v == nil || v.nInst == 0 {
		return nil
	}
	out := make([]NamedInstance, v.nInst)
	base := v.axesOff + 20*v.nAxes
	for i := range out {
		r := base + i*v.instSize
		ni := NamedInstance{Subfamily: NameID(v.fvar.u16(r)), Variations: make([]Variation, v.nAxes)}
		for a := range ni.Variations {
			ni.Variations[a] = Variation{v.axes[a].Tag, float64(int32(v.fvar.u32(r+4+4*a))) / 65536}
		}
		if v.instSize >= 6+4*v.nAxes {
			if id := v.fvar.u16(r + 4 + 4*v.nAxes); id != 0xFFFF {
				ni.PostScript = NameID(id)
			}
		}
		out[i] = ni
	}
	return out
}

// Instance returns the font at the given axis values. Axes left out take
// their default; values are clamped to the axis range; tags the font has
// no axis for are ignored, and when one tag is given twice the last
// value wins. The coordinates replace any that f already has, so
// f.Instance() is the default instance. On a static font Instance
// returns a copy of f.
//
// The returned Font shares f's data and is, like f, safe for concurrent
// use. Its LoadGlyph applies gvar deltas, GlyphAdvance applies HVAR
// deltas (or the gvar phantom point deltas when the font has no HVAR),
// Metrics applies MVAR deltas, and Style reports the wght and slnt
// values. Kern, Subset and SubsetRenumbered still give the default
// instance's kerning and glyph data. Instance does its parsing up front,
// in time proportional to the variation tables' header sizes, so call it
// once per instance, not per glyph.
func (f *Font) Instance(vs ...Variation) *Font {
	g := *f
	g.inst = nil
	v := f.vf
	if v == nil {
		return &g
	}
	in := &instance{user: make([]float64, v.nAxes), coords: make([]int16, v.nAxes)}
	c := make([]int32, v.nAxes)
	for i, a := range v.axes {
		in.user[i] = a.Default
		for _, x := range vs {
			if x.Tag == a.Tag && !math.IsNaN(x.Value) {
				in.user[i] = min(max(x.Value, a.Min), a.Max)
			}
		}
		c[i] = normalizeAxis(a, in.user[i])
	}
	v.applyAvar(c)
	for i, x := range c {
		in.coords[i] = int16((x + 2) >> 2) // 16.16 to F2Dot14, as HarfBuzz rounds
	}
	zero := true
	for _, c := range in.coords {
		zero = zero && c == 0
	}
	if gv := v.gvar; gv != nil && !zero {
		in.gvarShared = make([]float32, gv.nShared)
		for i := range in.gvarShared {
			in.gvarShared[i] = tupleScalar(in.coords, gv.shared[2*gv.nAxes*i:], nil, nil)
		}
	}
	if !zero && v.hvar != nil {
		in.hvar = v.hvar.store.Scalars(in.coords)
	}
	if !zero && v.mvar != nil {
		in.mvar = v.mvar.store.Scalars(in.coords)
	}
	if zero {
		// The default instance draws exactly as the font does
		// without variations; keep only the user values for Style.
		in.coords = nil
	}
	g.inst = in
	return &g
}

// varied reports whether f is at a non-default instance.
func (f *Font) varied() bool { return f.inst != nil && f.inst.coords != nil }

// Variations returns the user-space value of each axis of f, in fvar
// order (the default instance's for a Font from Parse), or nil for a
// static font.
func (f *Font) Variations() []Variation {
	v := f.vf
	if v == nil {
		return nil
	}
	out := make([]Variation, v.nAxes)
	for i, a := range v.axes {
		out[i] = Variation{a.Tag, a.Default}
		if f.inst != nil {
			out[i].Value = f.inst.user[i]
		}
	}
	return out
}

// NormalizedCoords returns f's normalized design coordinates, one per
// axis in fvar order, after avar: -1 to 1, 0 at the default, each an exact
// multiple of 1/16384 (F2Dot14) as the item variation stores of GDEF,
// GPOS and COLR expect. It returns nil for a static font or the default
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
	if a.u16(0) != 2 || off+8 > len(a) || a.u32(off+4) == 0 {
		return
	}
	store := varstore.Parse(a.from(int(a.u32(off + 4))))
	if store == nil {
		return
	}
	var m *varstore.DeltaSetMap
	if o := int(a.u32(off)); o != 0 {
		m = varstore.ParseDeltaSetMap(a.from(o))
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
