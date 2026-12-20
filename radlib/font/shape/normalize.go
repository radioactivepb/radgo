package shape

// Normalization, after HarfBuzz's hb-ot-shape-normalize.cc: decompose to
// what the font supports, reorder marks, then recompose diacritics.

const maxCombiningMarks = 32

type normCtx struct {
	plan      *plan
	b         *buffer
	font      *Font
	decompose func(c *normCtx, ab rune) (a, b rune, ok bool)
	compose   func(c *normCtx, a, b rune) (rune, bool)
}

func decomposeUnicode(_ *normCtx, ab rune) (rune, rune, bool) { return decompose(ab) }
func composeUnicode(_ *normCtx, a, b rune) (rune, bool)       { return compose(a, b) }

func (c *normCtx) outputChar(u rune, glyph uint32) {
	c.b.cur().normGlyph = glyph
	c.b.outputGlyph(uint32(u))
	c.b.setUnicodeProps(c.b.prev())
}

func (c *normCtx) nextChar(glyph uint32) {
	c.b.cur().normGlyph = glyph
	c.b.nextGlyph()
}

// glyphOr returns the nominal glyph for u, or notFound.
func (c *normCtx) glyphOr(u rune) (uint32, bool) {
	if g, ok := c.font.nominalGlyph(u); ok {
		return g, true
	}
	return c.b.notFound, false
}

func (c *normCtx) decomposeChar(shortest bool, ab rune) int {
	a, b, ok := c.decompose(c, ab)
	if !ok {
		return 0
	}
	var bGlyph uint32
	if b != 0 {
		if bGlyph, ok = c.font.nominalGlyph(b); !ok {
			return 0
		}
	}
	aGlyph, hasA := c.font.nominalGlyph(a)
	if shortest && hasA {
		c.outputChar(a, aGlyph)
		if b != 0 {
			c.outputChar(b, bGlyph)
			return 2
		}
		return 1
	}
	if ret := c.decomposeChar(shortest, a); ret != 0 {
		if b != 0 {
			c.outputChar(b, bGlyph)
			return ret + 1
		}
		return ret
	}
	if hasA {
		c.outputChar(a, aGlyph)
		if b != 0 {
			c.outputChar(b, bGlyph)
			return 2
		}
		return 1
	}
	return 0
}

func (c *normCtx) decomposeCurrent(shortest bool) {
	b := c.b
	u := rune(b.cur().cp)
	var glyph uint32
	var ok bool
	if shortest {
		if glyph, ok = c.glyphOr(u); ok {
			c.nextChar(glyph)
			return
		}
	}
	if c.decomposeChar(shortest, u) != 0 {
		b.skipGlyph()
		return
	}
	if !shortest {
		if glyph, ok = c.glyphOr(u); ok {
			c.nextChar(glyph)
			return
		}
	}
	if b.cur().isUnicodeSpace() {
		if st := spaceFallbackType(u); st != notSpace {
			sg, ok := c.font.nominalGlyph(' ')
			if !ok {
				sg = b.invisible
			}
			if ok || sg != 0 {
				cur := b.cur()
				cur.uprops = uint16(st)<<8 | cur.uprops&0xFF
				c.nextChar(sg)
				b.scratch |= scratchHasSpaceFallback
				return
			}
		}
	}
	if u == 0x2011 {
		if g, ok := c.font.nominalGlyph(0x2010); ok {
			c.nextChar(g)
			return
		}
	}
	c.nextChar(glyph)
}

func (c *normCtx) setGlyph(gi *glyphInfo) {
	gi.normGlyph, _ = c.glyphOr(rune(gi.cp))
}

func (c *normCtx) handleVSCluster(end int) {
	b := c.b
	for b.idx < end-1 && b.successful {
		if isVariationSelector(rune(b.info[b.idx+1].cp)) {
			if g, ok := c.font.variationGlyph(rune(b.cur().cp), rune(b.info[b.idx+1].cp)); ok {
				b.cur().normGlyph = g
				b.replaceGlyphs(2, []uint32{b.cur().cp})
			} else {
				c.setGlyph(b.cur())
				b.nextGlyph()
				b.scratch |= scratchHasVSFallback
				b.cur().setVariationSelector(true)
				if b.notFoundVS >= 0 {
					b.cur().uprops &^= upropsIgnorable
				}
				c.setGlyph(b.cur())
				b.nextGlyph()
			}
			for b.idx < end && b.successful && isVariationSelector(rune(b.cur().cp)) {
				c.setGlyph(b.cur())
				b.nextGlyph()
			}
		} else {
			c.setGlyph(b.cur())
			b.nextGlyph()
		}
	}
	if b.idx < end {
		c.setGlyph(b.cur())
		b.nextGlyph()
	}
}

func (c *normCtx) decomposeMultiCharCluster(end int, shortCircuit bool) {
	b := c.b
	for i := b.idx; i < end && b.successful; i++ {
		if isVariationSelector(rune(b.info[i].cp)) {
			c.handleVSCluster(end)
			return
		}
	}
	for b.idx < end && b.successful {
		c.decomposeCurrent(shortCircuit)
	}
}

func normalize(p *plan, b *buffer, f *Font) {
	if len(b.info) == 0 {
		return
	}
	mode := p.shaper.normPref
	if mode == normAuto {
		mode = normComposedDiacritics
	}
	c := &normCtx{plan: p, b: b, font: f, decompose: decomposeUnicode, compose: composeUnicode}
	if p.shaper.decompose != nil {
		c.decompose = p.shaper.decompose
	}
	if p.shaper.compose != nil {
		c.compose = p.shaper.compose
	}
	alwaysShortCircuit := mode == normNone
	mightShortCircuit := alwaysShortCircuit ||
		(mode != normDecomposed && mode != normComposedDiacriticsNoShortCircuit)

	// First round: decompose.
	allSimple := true
	b.clearOutput()
	count := len(b.info)
	b.idx = 0
	for {
		end := b.idx + 1
		for ; end < count; end++ {
			if b.info[end].isUnicodeMark() {
				break
			}
		}
		if end < count {
			end-- // leave one base for the marks to cluster with
		}
		if mightShortCircuit {
			done := 0
			for i := b.idx; i < end; i++ {
				g, ok := f.nominalGlyph(rune(b.info[i].cp))
				if !ok {
					break
				}
				b.info[i].normGlyph = g
				done++
			}
			b.nextGlyphs(done)
		}
		for b.idx < end && b.successful {
			c.decomposeCurrent(mightShortCircuit)
		}
		if b.idx == count || !b.successful {
			break
		}
		allSimple = false
		for end = b.idx + 1; end < count; end++ {
			if !b.info[end].isUnicodeMark() {
				break
			}
		}
		c.decomposeMultiCharCluster(end, alwaysShortCircuit)
		if b.idx >= count || !b.successful {
			break
		}
	}
	if b.successful && len(b.out) != count {
		allSimple = false
	}
	b.sync()

	// Second round: reorder marks by combining class.
	if !allSimple {
		count = len(b.info)
		info := b.info
		for i := 0; i < count; i++ {
			if info[i].modifiedCCC() == 0 {
				continue
			}
			end := i + 1
			for ; end < count; end++ {
				if info[end].modifiedCCC() == 0 {
					break
				}
			}
			if end-i > maxCombiningMarks {
				i = end
				continue
			}
			b.sort(i, end, func(a, c *glyphInfo) bool { return a.modifiedCCC() < c.modifiedCCC() })
			if p.shaper.reorderMarks != nil {
				p.shaper.reorderMarks(p, b, i, end)
			}
			i = end
		}
	}
	if b.scratch&scratchHasCGJ != 0 {
		info := b.info
		for i := 1; i+1 < len(info); i++ {
			if info[i].cp == 0x034F && (info[i+1].modifiedCCC() == 0 || info[i-1].modifiedCCC() <= info[i+1].modifiedCCC()) {
				info[i].unhide()
			}
		}
	}

	// Third round: recompose.
	if !allSimple && b.successful && (mode == normComposedDiacritics || mode == normComposedDiacriticsNoShortCircuit) {
		b.clearOutput()
		count = len(b.info)
		starter := 0
		b.nextGlyph()
		for b.idx < count {
			cur := b.cur()
			if cur.isUnicodeMark() {
				if starter == len(b.out)-1 || b.prev().modifiedCCC() < cur.modifiedCCC() {
					if composed, ok := c.compose(c, rune(b.out[starter].cp), rune(cur.cp)); ok {
						if g, ok := f.nominalGlyph(composed); ok {
							b.nextGlyph()
							b.mergeOutClusters(starter, len(b.out))
							b.out = b.out[:len(b.out)-1]
							b.out[starter].cp = uint32(composed)
							b.out[starter].normGlyph = g
							b.setUnicodeProps(&b.out[starter])
							continue
						}
					}
				}
			}
			b.nextGlyph()
			if b.prev().modifiedCCC() == 0 {
				starter = len(b.out) - 1
			}
		}
		b.sync()
	}
}
