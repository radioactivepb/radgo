package shape

import "git.radon.win/radon/radgo/radlib/unicode/segment"

// The OpenType shaping pipeline, after HarfBuzz's hb-ot-shape.cc.

type shapeCtx struct {
	plan      *plan
	font      *Font
	b         *buffer
	user      []Feature
	targetDir Direction
}

func setUnicodeProps(b *buffer, globalMask uint32) {
	info := b.info
	for i := 0; i < len(info); i++ {
		info[i].mask = globalMask
		b.setUnicodeProps(&info[i])
		u := rune(info[i].cp)
		if u < 0x80 {
			continue
		}
		gc := info[i].genCat()
		if flag(gc)&(flag(gcLowercaseLetter)|flag(gcUppercaseLetter)|flag(gcTitlecaseLetter)|
			flag(gcOtherLetter)|flag(gcSpaceSeparator)) != 0 {
			continue
		}
		switch {
		case gc == gcModifierSymbol && u >= 0x1F3FB && u <= 0x1F3FF:
			b.setContinuation(&info[i])
		case i > 0 && isRegionalIndicator(u):
			if isRegionalIndicator(rune(info[i-1].cp)) && !info[i-1].isContinuation() {
				b.setContinuation(&info[i])
			}
		case info[i].isZWJ():
			b.setContinuation(&info[i])
			if i+1 < len(info) && segment.IsExtendedPictographic(rune(info[i+1].cp)) {
				i++
				info[i].mask = globalMask
				b.setUnicodeProps(&info[i])
				b.setContinuation(&info[i])
			}
		case (u >= 0xFF9E && u <= 0xFF9F) || (u >= 0xE0020 && u <= 0xE007F):
			b.setContinuation(&info[i])
		case u == 0x2044:
			b.scratch |= scratchHasFractionSlash
		}
	}
}

func insertDottedCircle(b *buffer, f *Font) {
	if b.noDotted || !b.bot || len(b.context[0]) != 0 || len(b.info) == 0 || !b.info[0].isUnicodeMark() {
		return
	}
	if !f.hasGlyph(0x25CC) {
		return
	}
	dc := glyphInfo{cp: 0x25CC}
	b.setUnicodeProps(&dc)
	b.clearOutput()
	b.idx = 0
	dc.cluster = b.cur().cluster
	dc.mask = b.cur().mask
	b.outputInfo(dc)
	b.sync()
}

func graphemeGroup(_, c *glyphInfo) bool { return c.isContinuation() }

func formClusters(b *buffer) {
	if b.scratch&scratchHasContinuations == 0 {
		return
	}
	for start := 0; start < len(b.info); {
		end := b.groupEnd(start, graphemeGroup)
		b.mergeGraphemeClusters(start, end)
		start = end
	}
}

func ensureNativeDirection(b *buffer) {
	dir := b.dir
	horiz := horizontalDirection(b.script)
	if horiz == RTL && dir == LTR {
		foundNumber, foundLetter, foundRI := false, false, false
		for i := range b.info {
			gc := b.info[i].genCat()
			if isLetterGC(gc) {
				foundLetter = true
				break
			} else if gc == gcDecimalNumber {
				foundNumber = true
			} else if isRegionalIndicator(rune(b.info[i].cp)) {
				foundRI = true
			}
		}
		if (foundNumber || foundRI) && !foundLetter {
			horiz = LTR
		}
	}
	if (dir.IsHorizontal() && dir != horiz && horiz.valid()) || (dir.IsVertical() && dir != TTB) {
		b.reverseGroups(graphemeGroup, b.clusterLevel == ClusterMonotoneCharacters)
		b.dir = dir.Reverse()
	}
}

func (c *shapeCtx) rotateChars() {
	b := c.b
	if c.targetDir.IsBackward() {
		for i := range b.info {
			u := rune(b.info[i].cp)
			if m := mirror(u); m != u && c.font.hasGlyph(m) {
				b.info[i].cp = uint32(m)
			} else {
				b.info[i].mask |= c.plan.rtlmMask
			}
		}
	}
	if c.targetDir.IsVertical() && !c.plan.hasVert {
		for i := range b.info {
			u := rune(b.info[i].cp)
			if v := verticalCharFor(u); v != u && c.font.hasGlyph(v) {
				b.info[i].cp = uint32(v)
			}
		}
	}
}

func (c *shapeCtx) setupMasksFraction() {
	b, p := c.b, c.plan
	if b.scratch&scratchHasFractionSlash == 0 || !p.hasFrac {
		return
	}
	var pre, post uint32
	if b.dir.IsForward() {
		pre = p.numrMask | p.fracMask
		post = p.fracMask | p.dnomMask
	} else {
		pre = p.fracMask | p.dnomMask
		post = p.numrMask | p.fracMask
	}
	const maxDigits = 126
	info := b.info
	for i := 0; i < len(info); i++ {
		if info[i].cp != 0x2044 {
			continue
		}
		start, end := i, i+1
		for start > 0 && i-start < maxDigits && info[start-1].genCat() == gcDecimalNumber {
			start--
		}
		for end < len(info) && end-(i+1) < maxDigits && info[end].genCat() == gcDecimalNumber {
			end++
		}
		if start == i || end == i+1 {
			continue
		}
		for j := start; j < i; j++ {
			info[j].mask |= pre
		}
		info[i].mask |= p.fracMask
		for j := i + 1; j < end; j++ {
			info[j].mask |= post
		}
		i = end - 1
	}
}

func (c *shapeCtx) setupMasks() {
	m := &c.plan.m
	b := c.b
	c.setupMasksFraction()
	if c.plan.shaper.setupMasks != nil {
		c.plan.shaper.setupMasks(c.plan, b, c.font)
	}
	features := c.user
	for len(features) > 0 && features[0].global() {
		features = features[1:]
	}
	if len(features) == 0 {
		return
	}
	var lastGlobal [32]int
	for i := 1; i < len(features); i++ {
		if features[i].global() {
			if mask, shift, _ := m.getMask(tagOf(features[i].Tag)); mask != 0 {
				lastGlobal[shift] = i
			}
		}
	}
	for i, f := range features {
		if f.global() {
			continue
		}
		mask, shift, global := m.getMask(tagOf(f.Tag))
		if !global && mask != 0 && i >= lastGlobal[shift] {
			end := f.End
			if end <= 0 {
				end = int(^uint(0) >> 1)
			}
			b.setMasks(featureValue(f)<<shift, mask, f.Start, end)
		}
	}
}

func zeroWidthDefaultIgnorables(b *buffer) {
	if b.scratch&scratchHasDefaultIgnorables == 0 || b.preserveDI || b.removeDI {
		return
	}
	for i := range b.info {
		if b.info[i].isDefaultIgnorable() {
			p := &b.pos[i]
			p.xAdv, p.yAdv = 0, 0
			if b.dir.IsHorizontal() {
				p.xOff = 0
			} else {
				p.yOff = 0
			}
		}
	}
}

func dealWithVariationSelectors(b *buffer) {
	if b.scratch&scratchHasVSFallback == 0 || b.notFoundVS < 0 {
		return
	}
	for i := range b.info {
		if b.info[i].isVariationSelector() {
			b.info[i].cp = uint32(b.notFoundVS)
			b.pos[i] = glyphPos{chain: b.pos[i].chain, attachType: b.pos[i].attachType}
			b.info[i].setVariationSelector(false)
		}
	}
}

func hideDefaultIgnorables(b *buffer, f *Font) {
	if b.scratch&scratchHasDefaultIgnorables == 0 || b.preserveDI {
		return
	}
	invisible := b.invisible
	ok := invisible != 0
	if !ok {
		invisible, ok = f.nominalGlyph(' ')
	}
	if !b.removeDI && ok {
		for i := range b.info {
			if b.info[i].isDefaultIgnorable() {
				b.info[i].cp = invisible
			}
		}
		return
	}
	b.deleteGlyphsInplace(func(gi *glyphInfo) bool { return gi.isDefaultIgnorable() })
}

func synthesizeGlyphClasses(b *buffer) {
	for i := range b.info {
		gi := &b.info[i]
		if gi.genCat() != gcNonSpacingMark || gi.isDefaultIgnorable() {
			gi.gprops = glyphPropsBase
		} else {
			gi.gprops = glyphPropsMark
		}
	}
}

func setGlyphProps(f *Font, b *buffer) {
	for i := range b.info {
		b.info[i].gprops = f.gdef.glyphProps(b.info[i].cp)
		b.info[i].lprops = 0
	}
}

func (c *shapeCtx) substituteDefault() {
	b := c.b
	c.rotateChars()
	normalize(c.plan, b, c.font)
	c.setupMasks()
	if c.plan.fallbackMarkPositioning {
		recategorizeMarks(b)
	}
	for i := range b.info {
		b.info[i].cp = b.info[i].normGlyph
	}
}

func (c *shapeCtx) substitutePre() {
	c.substituteDefault()
	setGlyphProps(c.font, c.b)
	if c.plan.fallbackGlyphClasses {
		synthesizeGlyphClasses(c.b)
	}
	if m := c.font.morx; m != nil {
		m.apply(c.plan.morxFlags, c.font, c.b)
		removeDeleted(c.b)
		return
	}
	c.plan.m.apply(0, c.plan, c.font, c.b)
}

func (c *shapeCtx) substitutePost() {
	dealWithVariationSelectors(c.b)
	hideDefaultIgnorables(c.b, c.font)
	if c.plan.shaper.postprocessGlyphs != nil {
		c.plan.shaper.postprocessGlyphs(c.plan, c.b, c.font)
	}
}

func zeroMarkWidthsByGDEF(b *buffer, adjust bool) {
	for i := range b.info {
		if b.info[i].isMark() {
			p := &b.pos[i]
			if adjust {
				p.xOff = satSub(p.xOff, p.xAdv)
				p.yOff = satSub(p.yOff, p.yAdv)
			}
			p.xAdv, p.yAdv = 0, 0
		}
	}
}

func (c *shapeCtx) positionDefault() {
	b, f := c.b, c.font
	if b.dir.IsHorizontal() {
		for i := range b.info {
			b.pos[i].xAdv = f.hAdvance(b.info[i].cp)
		}
	} else {
		for i := range b.info {
			g := b.info[i].cp
			b.pos[i].yAdv = f.vAdvance(g)
			x, y := f.vOrigin(g)
			b.pos[i].xOff = satSub(b.pos[i].xOff, x)
			b.pos[i].yOff = satSub(b.pos[i].yOff, y)
		}
	}
	if b.scratch&scratchHasSpaceFallback != 0 {
		fallbackSpaces(f, b)
	}
}

func (c *shapeCtx) positionPlan() {
	b, p, f := c.b, c.plan, c.font
	adjust := p.adjustMarkPositioningWhenZeroing && b.dir.IsForward()
	for i := range b.pos {
		b.pos[i].chain, b.pos[i].attachType = 0, 0
	}
	if p.zeroMarks && p.shaper.zeroWidthMarks == zeroMarksByGDEFEarly {
		zeroMarkWidthsByGDEF(b, adjust)
	}
	if p.applyGPOS {
		p.m.apply(1, p, f, b)
	}
	if p.applyKern {
		applyKern(p, f, b)
	}
	if p.zeroMarks && p.shaper.zeroWidthMarks == zeroMarksByGDEFLate {
		zeroMarkWidthsByGDEF(b, adjust)
	}
	zeroWidthDefaultIgnorables(b)
	b.positionFinishOffsets()
	if p.fallbackMarkPositioning {
		fallbackMarkPosition(p, f, b, adjust)
	}
}

func (c *shapeCtx) position() {
	c.b.clearPositions()
	c.positionDefault()
	c.positionPlan()
	if c.b.dir.IsBackward() {
		c.b.reverse()
	}
}

func (c *shapeCtx) shape() {
	b := c.b
	c.targetDir = b.dir
	setUnicodeProps(b, c.plan.m.globalMask)
	insertDottedCircle(b, c.font)
	formClusters(b)
	ensureNativeDirection(b)
	if c.plan.shaper.preprocessText != nil {
		c.plan.shaper.preprocessText(c.plan, b, c.font)
	}
	c.substitutePre()
	c.position()
	c.substitutePost()
	b.dir = c.targetDir
}

// apply runs the GSUB (table 0) or GPOS (table 1) lookups of the map.
func (m *otMap) apply(table int, p *plan, f *Font, b *buffer) {
	c := newApplyCtx(table, f, b)
	c.featureMaskStarts = m.featureMaskStarts
	i := 0
	for _, st := range m.stages[table] {
		for ; i < st.lastLookup && b.successful; i++ {
			lm := &m.lookups[table][i]
			if c.lt == nil || lm.index >= c.lt.numLookups() {
				continue
			}
			c.lookupIndex = lm.index
			c.setLookupMask(lm.mask)
			c.autoZWJ, c.autoZWNJ = lm.autoZWJ, lm.autoZWNJ
			c.randomShift = lm.randomShift
			c.perSyllable = lm.perSyllable
			c.applyString(c.lt.lookupAt(lm.index))
		}
		if st.pause != nil {
			st.pause(p, f, b)
		}
	}
}

func (c *applyCtx) applyString(l *lookup) {
	b := c.b
	if len(b.info) == 0 || c.lookupMask == 0 {
		return
	}
	b.maxOps -= len(b.info) / 16
	if b.maxOps < 0 {
		b.successful = false
		return
	}
	c.setLookupProps(l.props)
	if c.table == 0 && l.typ == 8 {
		b.idx = len(b.info) - 1
		for {
			cur := b.cur()
			if l.digest.mayHave(cur.cp) && cur.mask&c.lookupMask != 0 && c.checkGlyphProperty(cur, c.lookupProps) {
				c.applyLookupAt(l)
			}
			b.idx--
			if b.idx < 0 || !b.successful {
				break
			}
		}
		return
	}
	if c.table == 0 {
		b.clearOutput()
	}
	b.idx = 0
	for b.successful {
		j := b.idx
		for j < len(b.info) && !(l.digest.mayHave(b.info[j].cp) && b.info[j].mask&c.lookupMask != 0 && c.checkGlyphProperty(&b.info[j], c.lookupProps)) {
			j++
		}
		if j > b.idx {
			b.nextGlyphs(j - b.idx)
		}
		if b.idx >= len(b.info) {
			break
		}
		if !c.applyLookupAt(l) {
			b.nextGlyph()
		}
	}
	if c.table == 0 {
		b.sync()
	}
}
