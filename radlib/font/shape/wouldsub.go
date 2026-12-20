package shape

// wouldSubstitute reports whether GSUB lookup li would substitute the
// glyph sequence gs as a whole, as HarfBuzz's
// hb_ot_layout_lookup_would_substitute does. zeroContext rejects chaining
// rules that need backtrack or lookahead glyphs.
func (f *Font) wouldSubstitute(b *buffer, li int, gs []uint32, zeroContext bool) bool {
	lt := f.gsub
	if lt == nil || li >= lt.numLookups() || len(gs) == 0 {
		return false
	}
	l := lt.lookupAt(li)
	// HarfBuzz first asks the lookup's glyph digest; ask the coverages.
	covered := false
	for _, st := range l.subtables {
		if coverageIndex(substCoverage(l.typ, st), gs[0]) != notCovered {
			covered = true
			break
		}
	}
	if !covered {
		return false
	}
	n := 1 + len(l.subtables)
	if b.maxOps < n {
		b.successful = false
		return false
	}
	b.maxOps -= n
	for _, st := range l.subtables {
		if wouldApplySubtable(l.typ, st, gs, zeroContext) {
			return true
		}
	}
	return false
}

// substCoverage returns a GSUB subtable's primary coverage.
func substCoverage(typ uint16, st data) data {
	switch {
	case typ == 5 && st.u16(0) == 3:
		return st.off16(6)
	case typ == 6 && st.u16(0) == 3:
		bc := int(st.u16(2))
		return st.off16(4 + 2*bc + 2)
	}
	return st.off16(2)
}

func wouldApplySubtable(typ uint16, st data, gs []uint32, zeroContext bool) bool {
	g := gs[0]
	switch typ {
	case 1, 2, 3, 8:
		return len(gs) == 1 && coverageIndex(st.off16(2), g) != notCovered
	case 4:
		if st.u16(0) != 1 {
			return false
		}
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || idx >= int(st.u16(4)) {
			return false
		}
		set := st.off16(6 + 2*idx)
		for i := 0; i < int(set.u16(0)); i++ {
			lig := set.off16(2 + 2*i)
			if int(lig.u16(2)) != len(gs) {
				continue
			}
			ok := true
			for k := 1; k < len(gs); k++ {
				if uint32(lig.u16(4+2*(k-1))) != gs[k] {
					ok = false
					break
				}
			}
			if ok {
				return true
			}
		}
	case 5:
		switch st.u16(0) {
		case 1:
			idx := coverageIndex(st.off16(2), g)
			if idx == notCovered || idx >= int(st.u16(4)) {
				return false
			}
			return wouldApplyRuleSet(st.off16(6+2*idx), gs, func(k int, v uint16) bool { return uint32(v) == gs[k] })
		case 2:
			cd := st.off16(4)
			idx := int(classOf(cd, g))
			if idx >= int(st.u16(6)) {
				return false
			}
			return wouldApplyRuleSet(st.off16(8+2*idx), gs, func(k int, v uint16) bool { return classOf(cd, gs[k]) == uint32(v) })
		case 3:
			n := int(st.u16(2))
			if n != len(gs) {
				return false
			}
			for k := 1; k < n; k++ {
				if coverageIndex(st.off16(6+2*k), gs[k]) == notCovered {
					return false
				}
			}
			return true
		}
	case 6:
		switch st.u16(0) {
		case 1:
			idx := coverageIndex(st.off16(2), g)
			if idx == notCovered || idx >= int(st.u16(4)) {
				return false
			}
			return wouldApplyChainRuleSet(st.off16(6+2*idx), gs, zeroContext, func(k int, v uint16) bool { return uint32(v) == gs[k] })
		case 2:
			icd := st.off16(6)
			idx := int(classOf(icd, g))
			if idx >= int(st.u16(10)) {
				return false
			}
			return wouldApplyChainRuleSet(st.off16(12+2*idx), gs, zeroContext, func(k int, v uint16) bool { return classOf(icd, gs[k]) == uint32(v) })
		case 3:
			bc := int(st.u16(2))
			o := 4 + 2*bc
			ic := int(st.u16(o))
			io := o + 2
			ac := int(st.u16(io + 2*ic))
			if zeroContext && (bc != 0 || ac != 0) {
				return false
			}
			if ic != len(gs) {
				return false
			}
			for k := 1; k < ic; k++ {
				if coverageIndex(st.off16(io+2*k), gs[k]) == notCovered {
					return false
				}
			}
			return true
		}
	}
	return false
}

// wouldApplyRuleSet matches the input of each Rule (glyphCount,
// seqLookupCount, input values) against gs.
func wouldApplyRuleSet(rs data, gs []uint32, match func(k int, v uint16) bool) bool {
	for i := 0; i < int(rs.u16(0)); i++ {
		r := rs.off16(2 + 2*i)
		if wouldMatchInput(r, 4, int(r.u16(0)), gs, match) {
			return true
		}
	}
	return false
}

func wouldApplyChainRuleSet(rs data, gs []uint32, zeroContext bool, match func(k int, v uint16) bool) bool {
	for i := 0; i < int(rs.u16(0)); i++ {
		r := rs.off16(2 + 2*i)
		bc := int(r.u16(0))
		o := 2 + 2*bc
		ic := int(r.u16(o))
		io := o + 2
		ac := int(r.u16(io + 2*max(ic-1, 0)))
		if zeroContext && (bc != 0 || ac != 0) {
			continue
		}
		if wouldMatchInput(r, io, ic, gs, match) {
			return true
		}
	}
	return false
}

// wouldMatchInput checks count glyphs (the first is not matched) against
// the values stored from off.
func wouldMatchInput(r data, off, count int, gs []uint32, match func(k int, v uint16) bool) bool {
	if count != len(gs) {
		return false
	}
	for k := 1; k < count; k++ {
		if !match(k, r.u16(off+2*(k-1))) {
			return false
		}
	}
	return true
}
