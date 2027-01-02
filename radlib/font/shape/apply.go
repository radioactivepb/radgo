package shape

// applyCtx carries the state of applying GSUB or GPOS lookups, as
// HarfBuzz's hb_ot_apply_context_t.
type applyCtx struct {
	table             int // 0 GSUB, 1 GPOS
	font              *Font
	b                 *buffer
	lt                *layoutTable
	gdef              *gdefTable
	dir               Direction
	lookupMask        uint32
	featureMaskStarts uint32
	lookupIndex       int
	lookupProps       uint32
	nestingLeft       int
	autoZWNJ, autoZWJ bool
	perSyllable       bool
	randomShift       uint8
	newSyllables      int
	lastBase          int
	lastBaseUntil     int
}

// posBuf returns an empty slice with capacity maxContextLen for matched
// positions, valid until the matching releasePosBuf. Nested lookups take
// the next one, so rules don't allocate or zero a fresh array each time.
func (c *applyCtx) posBuf() []int {
	b := c.b
	if b.posDepth == len(b.posBufs) {
		b.posBufs = append(b.posBufs, make([]int, 0, maxContextLen))
	}
	b.posDepth++
	return b.posBufs[b.posDepth-1][:0]
}

func (c *applyCtx) releasePosBuf() { c.b.posDepth-- }

func newApplyCtx(table int, f *Font, b *buffer) *applyCtx {
	c := &applyCtx{table: table, font: f, b: b, gdef: f.gdef, dir: b.dir,
		lookupMask: 1, nestingLeft: maxNestingLevel, autoZWNJ: true, autoZWJ: true,
		randomShift: 0xFF, newSyllables: -1, lastBase: -1}
	if table == 0 {
		c.lt = f.gsub
	} else {
		c.lt = f.gpos
	}
	return c
}

func (c *applyCtx) setLookupProps(p uint32) { c.lookupProps = c.gdef.sanitizeLookupProps(p) }

func (c *applyCtx) setLookupMask(m uint32) {
	c.lookupMask = m
	c.lastBase = -1
	c.lastBaseUntil = 0
}

func (c *applyCtx) checkGlyphProperty(gi *glyphInfo, props uint32) bool {
	gp := uint32(gi.gprops)
	if gp&props&lookupIgnoreFlags != 0 {
		return false
	}
	if gp&glyphPropsMark != 0 {
		if props&lookupUseMarkFilteringSet != 0 {
			return c.gdef.markSetCovers(int(props>>16), gi.cp)
		}
		if props&lookupMarkAttachmentType != 0 {
			return props&lookupMarkAttachmentType == gp&lookupMarkAttachmentType
		}
	}
	return true
}

func (c *applyCtx) randomNumber() uint32 {
	c.b.randomState = c.b.randomState * 48271 % 2147483647 // wraps in 32 bits, as in HarfBuzz
	return c.b.randomState
}

// setGlyphClass updates the current glyph's properties for a new glyph.
func (c *applyCtx) setGlyphClass(g uint32, classGuess uint16, ligature, component bool) {
	cur := c.b.cur()
	if c.newSyllables >= 0 {
		cur.syllable = uint8(c.newSyllables)
	}
	props := cur.gprops | glyphPropsSubstituted
	if ligature {
		props |= glyphPropsLigated
		props &^= glyphPropsMultiplied
	}
	if component {
		props |= glyphPropsMultiplied
	}
	switch {
	case c.gdef.hasClasses:
		cur.gprops = props&glyphPropsPreserve | c.gdef.glyphProps(g)
	case classGuess != 0:
		cur.gprops = props&glyphPropsPreserve | classGuess
	default:
		cur.gprops = props
	}
}

func (c *applyCtx) replaceGlyph(g uint32) {
	c.setGlyphClass(g, 0, false, false)
	c.b.replaceGlyph(g)
}

func (c *applyCtx) replaceGlyphInplace(g uint32) {
	c.setGlyphClass(g, 0, false, false)
	c.b.cur().cp = g
}

func (c *applyCtx) replaceGlyphWithLigature(g uint32, classGuess uint16) {
	c.setGlyphClass(g, classGuess, true, false)
	c.b.replaceGlyph(g)
}

func (c *applyCtx) outputGlyphForComponent(g uint32, classGuess uint16) {
	c.setGlyphClass(g, classGuess, false, true)
	c.b.outputGlyph(g)
}

// recurse applies lookup li at the current position.
func (c *applyCtx) recurse(li int) bool {
	if c.nestingLeft == 0 {
		c.b.successful = false
		return false
	}
	c.b.maxOps--
	if c.b.maxOps < 0 {
		c.b.successful = false
		return false
	}
	if li >= c.lt.numLookups() {
		return false
	}
	c.nestingLeft--
	savedProps, savedIndex := c.lookupProps, c.lookupIndex
	c.lookupIndex = li
	l := c.lt.lookupAt(li)
	c.setLookupProps(l.props)
	ret := c.applyLookupAt(l)
	c.lookupIndex = savedIndex
	c.lookupProps = savedProps
	c.nestingLeft++
	return ret
}

// applyLookupAt tries each subtable of l at the current glyph.
func (c *applyCtx) applyLookupAt(l *lookup) bool {
	g := c.b.cur().cp
	for i, st := range l.subtables {
		if !l.subDigests[i].mayHave(g) {
			continue
		}
		var ok bool
		if c.table == 0 {
			ok = c.applyGSUB(l.typ, st)
		} else {
			ok = c.applyGPOS(l.typ, st)
		}
		if ok {
			return true
		}
	}
	return false
}

// Matching.

// matcher tests the k-th glyph of a context sequence against a rule: a
// glyph ID, a class or a coverage table read from the font at d[off+2k].
// It is a value, not a closure, so matching allocates nothing.
type matcher struct {
	kind uint8
	d    data
	off  int
	cd   data // ClassDef for matchKindClass
}

const (
	matchKindNone = iota
	matchKindGlyph
	matchKindClass
	matchKindCoverage
	matchKindAny // every glyph
)

func (m *matcher) match(gi *glyphInfo, k int) bool {
	switch m.kind {
	case matchKindGlyph:
		return gi.cp == uint32(m.d.u16(m.off+2*k))
	case matchKindClass:
		return classOf(m.cd, gi.cp) == uint32(m.d.u16(m.off+2*k))
	case matchKindCoverage:
		return coverageIndex(m.d.off16(m.off+2*k), gi.cp) != notCovered
	case matchKindAny:
		return true
	}
	return false
}

const (
	skipNo = iota
	skipYes
	skipMaybe
)

const (
	matchMatch = iota
	matchNotMatch
	matchSkip
)

type skippy struct {
	c            *applyCtx
	props        uint32
	mask         uint32
	ignoreZWNJ   bool
	ignoreZWJ    bool
	ignoreHidden bool
	perSyllable  bool
	syllable     uint8
	match        matcher
	idx, end     int
	unsafeTo     int // after a failed next: where matching may resume
}

func (c *applyCtx) newSkippy(contextMatch bool) skippy {
	s := skippy{c: c, props: c.lookupProps, end: len(c.b.info)}
	s.ignoreZWNJ = c.table == 1 || (contextMatch && c.autoZWNJ)
	s.ignoreZWJ = contextMatch || c.autoZWJ
	s.ignoreHidden = c.table == 1
	if contextMatch {
		s.mask = 0xFFFFFFFF
	} else {
		s.mask = c.lookupMask
	}
	s.perSyllable = c.table == 0 && c.perSyllable
	return s
}

func (s *skippy) reset(start int) {
	s.idx = start
	s.end = len(s.c.b.info)
	if s.c.b.idx < len(s.c.b.info) {
		s.syllable = s.c.b.cur().syllable
	}
}

func (s *skippy) mayskip(gi *glyphInfo) int {
	if !s.c.checkGlyphProperty(gi, s.props) {
		return skipYes
	}
	if gi.isDefaultIgnorable() && (s.ignoreZWNJ || !gi.isZWNJ()) &&
		(s.ignoreZWJ || !gi.isZWJ()) && (s.ignoreHidden || !gi.isHidden()) {
		return skipMaybe
	}
	return skipNo
}

func (s *skippy) test(gi *glyphInfo, k int) int {
	if s.perSyllable && s.syllable != 0 && s.syllable != gi.syllable {
		return matchNotMatch
	}
	skip := s.mayskip(gi)
	if skip == skipYes {
		return matchSkip
	}
	// may_match
	m := 2 // maybe
	if gi.mask&s.mask == 0 {
		m = 0
	} else if s.match.kind != matchKindNone {
		if s.match.match(gi, k) {
			m = 1
		} else {
			m = 0
		}
	}
	if m == 1 || (m == 2 && skip == skipNo) {
		return matchMatch
	}
	if skip == skipNo {
		return matchNotMatch
	}
	return matchSkip
}

// next advances to the next matching glyph; k is passed to the match
// function.
func (s *skippy) next(k int) bool {
	info := s.c.b.info
	start := s.idx
	for s.idx < s.end-1 {
		s.idx++
		switch s.test(&info[s.idx], k) {
		case matchMatch:
			s.chargeSkipped(s.idx - start - 1)
			return true
		case matchNotMatch:
			s.chargeSkipped(s.idx - start - 1)
			s.unsafeTo = s.idx + 1
			return false
		}
	}
	s.chargeSkipped(s.idx - start)
	s.unsafeTo = s.end
	return false
}

func (s *skippy) prev(k int) bool {
	out := s.c.b.outInfo()
	start := s.idx
	for s.idx > 0 {
		s.idx--
		switch s.test(&out[s.idx], k) {
		case matchMatch:
			s.chargeSkipped(start - s.idx - 1)
			return true
		case matchNotMatch:
			s.chargeSkipped(start - s.idx - 1)
			return false
		}
	}
	s.chargeSkipped(start - s.idx)
	return false
}

// chargeSkipped charges a run of skipped glyphs to the work budget, as
// HarfBuzz's charge_skipped does: a unit of the budget stands for about a
// hundred nanoseconds of shaping and skipping a glyph costs a few, so
// short runs are free. Without it a lookup whose matching skips a long
// run at every position is not bounded by the budget (#424).
func (s *skippy) chargeSkipped(count int) {
	if count < 32 {
		return
	}
	b := s.c.b
	b.maxOps -= count / 32
	if b.maxOps < 0 {
		b.successful = false
	}
}

// matchInput matches count-1 glyphs after the current one. It returns
// the positions of all count glyphs and the end of the match.
// matchInput matches count input glyphs starting at the current one. pos
// receives their positions and should have capacity maxContextLen, so
// that nested lookups can grow it without allocating.
func (c *applyCtx) matchInput(count int, match matcher, wantComponents bool, pos []int) (_ []int, end int, total int, ok bool) {
	b := c.b
	if count > maxContextLen {
		return nil, 0, 0, false
	}
	pos = pos[:max(count, 1)]
	pos[0] = b.idx
	if count <= 1 { // a zero-length input matches like HarfBuzz: a no-op rule
		return pos, b.idx + 1, int(b.cur().ligNumComps()), true
	}
	s := c.newSkippy(false)
	s.reset(b.idx)
	s.match = match
	firstLigID := b.cur().ligID()
	firstLigComp := b.cur().ligComp()
	const (
		ligbaseNotChecked = iota
		ligbaseMayNotSkip
		ligbaseMaySkip
	)
	ligbase := ligbaseNotChecked
	for i := 1; i < count; i++ {
		if !s.next(i - 1) {
			return nil, 0, 0, false
		}
		pos[i] = s.idx
		gi := &b.info[s.idx]
		thisLigID := gi.ligID()
		thisLigComp := gi.ligComp()
		if firstLigID != 0 && firstLigComp != 0 {
			if firstLigID != thisLigID || firstLigComp != thisLigComp {
				if ligbase == ligbaseNotChecked {
					found := false
					out := b.outInfo()
					j := b.backtrackLen()
					for j > 0 && out[j-1].ligID() == firstLigID {
						if out[j-1].ligComp() == 0 {
							j--
							found = true
							break
						}
						j--
					}
					if found && s.mayskip(&out[j]) == skipYes {
						ligbase = ligbaseMaySkip
					} else {
						ligbase = ligbaseMayNotSkip
					}
				}
				if ligbase == ligbaseMayNotSkip {
					return nil, 0, 0, false
				}
			}
		} else if thisLigID != 0 && thisLigComp != 0 && thisLigID != firstLigID {
			return nil, 0, 0, false
		}
		total += int(gi.ligNumCompsInLigation())
	}
	if wantComponents {
		total += int(b.cur().ligNumComps())
	}
	return pos, s.idx + 1, total, true
}

func (c *applyCtx) ligateInput(count int, pos []int, matchEnd int, ligGlyph uint32, totalComponents int) {
	b := c.b
	b.mergeClusters(b.idx, matchEnd)
	isBaseLig := b.info[pos[0]].isBaseGlyph()
	isMarkLig := b.info[pos[0]].isMark()
	for i := 1; i < count; i++ {
		if !b.info[pos[i]].isMark() {
			isBaseLig = false
			isMarkLig = false
			break
		}
	}
	isLig := !isBaseLig && !isMarkLig
	var klass uint16
	var ligID uint8
	if isLig {
		klass = glyphPropsLigature
		ligID = b.allocateLigID()
	}
	lastLigID := b.cur().ligID()
	lastNumComps := int(b.cur().ligNumComps())
	compsSoFar := lastNumComps
	if isLig {
		b.cur().setLigPropsForLigature(ligID, uint8(totalComponents))
		if b.cur().genCat() == gcNonSpacingMark {
			b.cur().setGenCat(gcOtherLetter)
		}
	}
	c.replaceGlyphWithLigature(ligGlyph, klass)
	for i := 1; i < count; i++ {
		for b.idx < pos[i] && b.successful {
			if isLig {
				thisComp := int(b.cur().ligComp())
				if thisComp == 0 {
					thisComp = lastNumComps
				}
				newComp := compsSoFar - lastNumComps + min(thisComp, lastNumComps)
				b.cur().setLigPropsForMark(ligID, uint8(newComp))
			}
			b.nextGlyph()
		}
		lastLigID = b.cur().ligID()
		lastNumComps = int(b.cur().ligNumCompsInLigation())
		compsSoFar += lastNumComps
		b.idx++ // skip the component
	}
	if !isMarkLig && lastLigID != 0 {
		i := b.idx
		for ; i < len(b.info); i++ {
			if lastLigID != b.info[i].ligID() {
				break
			}
			thisComp := int(b.info[i].ligComp())
			if thisComp == 0 {
				break
			}
			newComp := compsSoFar - lastNumComps + min(thisComp, lastNumComps)
			b.info[i].setLigPropsForMark(ligID, uint8(newComp))
		}
		// The marks are rewritten again by the next ligation, so a run
		// of ligatures over the same marks is quadratic: charge the
		// walk, as HarfBuzz does.
		b.maxOps -= i - b.idx
		if b.maxOps < 0 {
			b.successful = false
		}
	}
}

func (c *applyCtx) matchBacktrack(count int, match matcher) bool {
	if count == 0 {
		return true
	}
	s := c.newSkippy(true)
	s.reset(c.b.backtrackLen())
	s.match = match
	for i := 0; i < count; i++ {
		if !s.prev(i) {
			return false
		}
	}
	return true
}

func (c *applyCtx) matchLookahead(count int, match matcher, start int) bool {
	if count == 0 {
		return true
	}
	s := c.newSkippy(true)
	s.reset(start - 1)
	s.match = match
	for i := 0; i < count; i++ {
		if !s.next(i) {
			return false
		}
	}
	return true
}

// lookupRecords is an array of SequenceLookupRecords read in place.
type lookupRecords struct {
	d      data
	off, n int
}

func readLookupRecords(d data, off, n int) lookupRecords { return lookupRecords{d, off, n} }

func (r lookupRecords) at(i int) (seq, lookup int) {
	return int(r.d.u16(r.off + 4*i)), int(r.d.u16(r.off + 4*i + 2))
}

// applyLookups runs nested lookups over a matched input sequence.
func (c *applyCtx) applyLookups(count int, pos []int, records lookupRecords, matchEnd int) {
	b := c.b
	bl := b.backtrackLen()
	end := bl + matchEnd - b.idx
	delta := bl - b.idx
	for j := 0; j < count; j++ {
		pos[j] += delta
	}
	for ri := 0; ri < records.n; ri++ {
		if !b.successful {
			break
		}
		idx, recLookup := records.at(ri)
		if idx >= count {
			b.maxOps--
			if b.maxOps < 0 {
				b.successful = false
			}
			continue
		}
		origLen := b.backtrackLen() + b.lookaheadLen()
		if pos[idx] >= origLen {
			b.maxOps--
			if b.maxOps < 0 {
				b.successful = false
			}
			continue
		}
		if !b.moveTo(pos[idx]) {
			break
		}
		if b.maxOps <= 0 {
			break
		}
		if !c.recurse(recLookup) {
			continue
		}
		newLen := b.backtrackLen() + b.lookaheadLen()
		delta := newLen - origLen
		if delta == 0 {
			continue
		}
		end += delta
		if end < pos[idx] {
			delta += pos[idx] - end
			end = pos[idx]
		}
		next := idx + 1
		if delta > 0 {
			if delta+count > maxContextLen {
				break
			}
			pos = append(pos, make([]int, delta)...)
		} else {
			delta = max(delta, next-count)
			next -= delta
		}
		copy(pos[next+delta:], pos[next:count])
		next += delta
		count += delta
		pos = pos[:count]
		for j := idx + 1; j < next; j++ {
			pos[j] = pos[j-1] + 1
		}
		for ; next < count; next++ {
			pos[next] += delta
		}
	}
	b.moveTo(end)
}

// Contextual lookups, shared by GSUB (types 5, 6) and GPOS (7, 8).

func matchGlyph(values data, off int) matcher {
	return matcher{kind: matchKindGlyph, d: values, off: off}
}

func matchClass(values data, off int, cd data) matcher {
	return matcher{kind: matchKindClass, d: values, off: off, cd: cd}
}

func matchCoverage(st data, off int) matcher {
	return matcher{kind: matchKindCoverage, d: st, off: off}
}

func (c *applyCtx) contextApplyLookup(inputCount int, input matcher, records lookupRecords) bool {
	if inputCount > maxContextLen || !c.b.successful {
		return false
	}
	pos, end, _, ok := c.matchInput(inputCount, input, false, c.posBuf())
	defer c.releasePosBuf()
	if !ok {
		return false
	}
	c.applyLookups(inputCount, pos, records, end)
	return true
}

func (c *applyCtx) chainContextApplyLookup(backCount int, back matcher, inputCount int, input matcher,
	aheadCount int, ahead matcher, records lookupRecords) bool {
	if inputCount > maxContextLen || !c.b.successful {
		return false
	}
	pos, end, _, ok := c.matchInput(inputCount, input, false, c.posBuf())
	defer c.releasePosBuf()
	if !ok || !c.matchLookahead(aheadCount, ahead, end) {
		return false
	}
	if !c.matchBacktrack(backCount, back) {
		return false
	}
	c.applyLookups(inputCount, pos, records, end)
	return true
}

func (c *applyCtx) applyContext(st data) bool {
	g := c.b.cur().cp
	switch st.u16(0) {
	case 1:
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || idx >= int(st.u16(4)) {
			return false
		}
		rs := st.off16(6 + 2*idx)
		for i := 0; i < int(rs.u16(0)); i++ {
			r := rs.off16(2 + 2*i)
			n, lc := int(r.u16(0)), int(r.u16(2))
			if c.contextApplyLookup(n, matchGlyph(r, 4), readLookupRecords(r, 4+2*max(n-1, 0), lc)) {
				return true
			}
		}
	case 2:
		if coverageIndex(st.off16(2), g) == notCovered {
			return false
		}
		cd := st.off16(4)
		klass := int(classOf(cd, g))
		if klass >= int(st.u16(6)) {
			return false
		}
		rs := st.off16(8 + 2*klass)
		for i := 0; i < int(rs.u16(0)); i++ {
			r := rs.off16(2 + 2*i)
			n, lc := int(r.u16(0)), int(r.u16(2))
			if c.contextApplyLookup(n, matchClass(r, 4, cd), readLookupRecords(r, 4+2*max(n-1, 0), lc)) {
				return true
			}
		}
	case 3:
		n, lc := int(st.u16(2)), int(st.u16(4))
		if n == 0 || coverageIndex(st.off16(6), g) == notCovered {
			return false
		}
		return c.contextApplyLookup(n, matchCoverage(st, 6+2), readLookupRecords(st, 6+2*n, lc))
	}
	return false
}

// chainRule applies a ChainRule; kind and the three ClassDefs (unused for
// glyph rules) say how its sequences match.
func (c *applyCtx) chainRule(r data, kind uint8, bcd, icd, acd data) bool {
	bc := int(r.u16(0))
	o := 2 + 2*bc
	ic := int(r.u16(o))
	io := o + 2
	o = io + 2*max(ic-1, 0)
	ac := int(r.u16(o))
	ao := o + 2
	o = ao + 2*ac
	lc := int(r.u16(o))
	return c.chainContextApplyLookup(bc, matcher{kind, r, 2, bcd}, ic, matcher{kind, r, io, icd}, ac, matcher{kind, r, ao, acd}, readLookupRecords(r, o+2, lc))
}

func (c *applyCtx) applyChainContext(st data) bool {
	g := c.b.cur().cp
	switch st.u16(0) {
	case 1:
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered || idx >= int(st.u16(4)) {
			return false
		}
		rs := st.off16(6 + 2*idx)
		for i := 0; i < int(rs.u16(0)); i++ {
			if c.chainRule(rs.off16(2+2*i), matchKindGlyph, nil, nil, nil) {
				return true
			}
		}
	case 2:
		if coverageIndex(st.off16(2), g) == notCovered {
			return false
		}
		bcd, icd, acd := st.off16(4), st.off16(6), st.off16(8)
		klass := int(classOf(icd, g))
		if klass >= int(st.u16(10)) {
			return false
		}
		rs := st.off16(12 + 2*klass)
		for i := 0; i < int(rs.u16(0)); i++ {
			if c.chainRule(rs.off16(2+2*i), matchKindClass, bcd, icd, acd) {
				return true
			}
		}
	case 3:
		bc := int(st.u16(2))
		o := 4 + 2*bc
		ic := int(st.u16(o))
		io := o + 2
		if ic == 0 || coverageIndex(st.off16(io), g) == notCovered {
			return false
		}
		o = io + 2*ic
		ac := int(st.u16(o))
		ao := o + 2
		o = ao + 2*ac
		lc := int(st.u16(o))
		return c.chainContextApplyLookup(bc, matchCoverage(st, 4), ic, matchCoverage(st, io+2),
			ac, matchCoverage(st, ao), readLookupRecords(st, o+2, lc))
	}
	return false
}
