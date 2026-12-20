package shape

// Variable fonts: FeatureVariations in GSUB and GPOS (OpenType 1.8,
// "FeatureVariations table" in the OpenType layout common table formats).
// Deltas for GPOS values and anchors are in gpos.go (Font.varDelta).
//
// As HarfBuzz does, the record chosen is the first whose condition set
// holds at the font's normalized coordinates; it is chosen once per Font,
// since a Font is one instance. Condition formats 1 (axis range), 2
// (value), 3 (and), 4 (or) and 5 (negate) are read. The FeatureVariations
// version 1.1 draft's lookup variation records are not.

// maxConditionDepth bounds the nesting of and, or and negate conditions.
const maxConditionDepth = 64

// condEval evaluates conditions within a work budget: a hostile table can
// share one large condition set between many records, or nest and/or
// conditions so that a naive walk is exponential.
type condEval struct {
	f      *Font
	budget int
}

// selectVariations picks the FeatureTableSubstitution in effect at f's
// instance. It must run before the table is used.
func (t *layoutTable) selectVariations(f *Font) {
	if t == nil || t.d.u16(0) != 1 || t.d.u16(2) < 1 || len(t.d) < 14 {
		return
	}
	fv := t.d.off32(10)
	if fv == nil || fv.u16(0) != 1 {
		return
	}
	n := clampCount(fv.u32(4), len(fv)-8, 8)
	e := &condEval{f: f, budget: max(8*len(t.d), 16384)}
	for i := 0; i < n && e.budget > 0; i++ {
		rec := 8 + 8*i
		// A null offset (or one past the table, which HarfBuzz's
		// sanitizer nulls) is the empty set, which always holds.
		ok := e.set(fv.off32(rec))
		if e.budget <= 0 {
			return
		}
		if ok {
			if s := fv.off32(rec + 4); s.u16(0) == 1 {
				t.fvSubst = s
			}
			return
		}
	}
}

// set evaluates a ConditionSet: every condition must hold.
func (e *condEval) set(cs data) bool {
	n := clampCount(uint32(cs.u16(0)), len(cs)-2, 4)
	for i := 0; i < n; i++ {
		c := cs.off32(2 + 4*i)
		if !e.cond(c, maxConditionDepth) {
			return false
		}
	}
	return true
}

// cond evaluates one Condition. Unknown formats are false; a missing
// condition (format 0) is true, as in HarfBuzz.
func (e *condEval) cond(c data, depth int) bool {
	e.budget--
	if e.budget <= 0 || depth <= 0 {
		return false
	}
	switch c.u16(0) {
	case 0:
		return true
	case 1: // axis range
		if len(c) < 8 {
			return false
		}
		var coord int16
		if a := int(c.u16(2)); a < len(e.f.coords) {
			coord = e.f.coords[a]
		}
		return c.i16(4) <= coord && coord <= c.i16(6)
	case 2: // value
		if len(c) < 8 {
			return false
		}
		return float32(c.i16(2))+e.f.varDelta(c.u32(4)) > 0
	case 3, 4: // and, or
		if len(c) < 3 {
			return false
		}
		and := c.u16(0) == 3
		n := clampCount(uint32(c.u8(2)), len(c)-3, 3)
		for i := 0; i < n; i++ {
			sub := c.from(int(c.u24(3 + 3*i)))
			if e.cond(sub, depth-1) != and {
				return !and
			}
			if e.budget <= 0 {
				return false
			}
		}
		return and
	case 5: // negate
		if len(c) < 5 {
			return false
		}
		return !e.cond(c.from(int(c.u24(2))), depth-1)
	}
	return false
}

// substituteFeature returns the Feature table that replaces feature i at
// the font's instance; ok is false when none does. A substitute with a
// null or out-of-range offset is a feature with no lookups (f is nil), as
// in HarfBuzz.
func (t *layoutTable) substituteFeature(i int) (f data, ok bool) {
	s := t.fvSubst
	if s == nil {
		return nil, false
	}
	n := clampCount(uint32(s.u16(4)), len(s)-6, 6)
	for k := 0; k < n; k++ {
		if int(s.u16(6+6*k)) == i {
			return s.off32(6 + 6*k + 2), true
		}
	}
	return nil, false
}
