package shape

func (c *applyCtx) applyGSUB(typ uint16, st data) bool {
	b := c.b
	g := b.cur().cp
	switch typ {
	case 1: // single
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered {
			return false
		}
		switch st.u16(0) {
		case 1:
			c.replaceGlyph((g + uint32(st.u16(4))) & 0xFFFF)
			return true
		case 2:
			if idx >= int(st.u16(4)) {
				return false
			}
			c.replaceGlyph(uint32(st.u16(6 + 2*idx)))
			return true
		}
	case 2: // multiple
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || st.u16(0) != 1 || idx >= int(st.u16(4)) {
			return false
		}
		seq := st.off16(6 + 2*idx)
		n := int(seq.u16(0))
		switch n {
		case 1:
			c.replaceGlyph(uint32(seq.u16(2)))
			return true
		case 0:
			b.deleteGlyph()
			return true
		}
		var klass uint16
		if b.cur().isLigature() {
			klass = glyphPropsBase
		}
		ligID := b.cur().ligID()
		// Past the length limit the output is dropped, so the rest of a
		// long sequence is not written.
		for i := 0; i < n && b.successful; i++ {
			if ligID == 0 {
				b.cur().setLigPropsForComponent(uint8(i))
			}
			c.outputGlyphForComponent(uint32(seq.u16(2+2*i)), klass)
		}
		b.skipGlyph()
		return true
	case 3: // alternate
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || st.u16(0) != 1 || idx >= int(st.u16(4)) {
			return false
		}
		set := st.off16(6 + 2*idx)
		count := uint32(set.u16(0))
		if count == 0 {
			return false
		}
		glyphMask := b.cur().mask
		value := c.lookupMask & glyphMask
		shift := ctz(c.lookupMask)
		starts := c.lookupMask & c.featureMaskStarts
		for {
			starts &= starts - 1
			if starts == 0 {
				break
			}
			next := ctz(starts)
			below := uint32(1)<<next - 1
			if value&below != 0 {
				value &= below
				break
			}
			shift = next
		}
		alt := value >> shift
		if alt == mapMaxValue && shift == uint(c.randomShift) {
			alt = c.randomNumber()%count + 1
		}
		if alt > count || alt == 0 {
			return false
		}
		c.replaceGlyph(uint32(set.u16(2 + 2*int(alt-1))))
		return true
	case 4: // ligature
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || st.u16(0) != 1 || idx >= int(st.u16(4)) {
			return false
		}
		set := st.off16(6 + 2*idx)
		n := int(set.u16(0))
		// Most text has few ligatures: find the next glyph once and try
		// only those it can belong to, as HarfBuzz does.
		second, known := uint32(0), false
		if n > ligatureScan {
			second, known = c.nextInput()
		}
		for i := 0; i < n; i++ {
			lig := set.off16(2 + 2*i)
			if known && lig.u16(2) > 1 && uint32(lig.u16(4)) != second {
				continue
			}
			if c.applyLigature(lig) {
				return true
			}
		}
	case 5:
		return c.applyContext(st)
	case 6:
		return c.applyChainContext(st)
	case 8: // reverse chaining single
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || st.u16(0) != 1 {
			return false
		}
		if c.nestingLeft != maxNestingLevel {
			return false
		}
		bc := int(st.u16(4))
		o := 6 + 2*bc
		ac := int(st.u16(o))
		ao := o + 2
		o = ao + 2*ac
		n := int(st.u16(o))
		if idx >= n {
			return false
		}
		if c.matchBacktrack(bc, matchCoverage(st, 6)) && c.matchLookahead(ac, matchCoverage(st, ao), b.idx+1) {
			c.replaceGlyphInplace(uint32(st.u16(o + 2 + 2*idx)))
			return true
		}
	}
	return false
}

// ligatureScan is how many ligatures of a set are tried one after the other
// without looking at the next glyph first. A variable for tests.
var ligatureScan = 4

// nextInput returns the glyph that matchInput would try next to the current
// one. ok is false when there is none, or when matching may skip it or not
// depending on what it is matched with.
func (c *applyCtx) nextInput() (g uint32, ok bool) {
	s := c.newSkippy(false)
	s.match = matcher{kind: matchKindAny} // don't pass over a joiner, which can be part of a ligature
	s.reset(c.b.idx)
	if !s.next(0) {
		return 0, false
	}
	gi := &c.b.info[s.idx]
	return gi.cp, s.mayskip(gi) == skipNo
}

func (c *applyCtx) applyLigature(lig data) bool {
	b := c.b
	if !b.successful {
		return false
	}
	ligGlyph := uint32(lig.u16(0))
	count := int(lig.u16(2))
	if count == 0 {
		return false
	}
	if count == 1 {
		c.replaceGlyph(ligGlyph)
		return true
	}
	if count > maxContextLen {
		return false
	}
	pos, end, total, ok := c.matchInput(count, matchGlyph(lig, 4), true, c.posBuf())
	defer c.releasePosBuf()
	if !ok {
		return false
	}
	c.ligateInput(count, pos, end, ligGlyph, total)
	return true
}
