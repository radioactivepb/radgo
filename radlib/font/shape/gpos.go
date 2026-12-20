package shape

import "math"

// Value format bits.
const (
	vfXPlacement = 0x0001
	vfYPlacement = 0x0002
	vfXAdvance   = 0x0004
	vfYAdvance   = 0x0008
	vfXPlaDevice = 0x0010
	vfYPlaDevice = 0x0020
	vfXAdvDevice = 0x0040
	vfYAdvDevice = 0x0080
	vfDevices    = 0x00F0
)

func valueLen(f uint16) int {
	n := 0
	for f != 0 {
		n += int(f & 1)
		f >>= 1
	}
	return n
}

func satAdd(a, b int32) int32 {
	s := int64(a) + int64(b)
	return int32(max(math.MinInt32, min(math.MaxInt32, s)))
}

func satSub(a, b int32) int32 { return satAdd(a, -b) }

// applyValue adds a ValueRecord whose offsets are from v; it reports
// whether any value was non-zero. Positions are in font units with no
// hinting, so device tables apply only at an instance of a variable font,
// where VariationIndex tables add their GDEF deltas, as in HarfBuzz.
func (c *applyCtx) applyValue(f uint16, v data, off int, p *glyphPos) bool {
	ret := false
	horizontal := c.dir.IsHorizontal()
	get := func() int32 {
		x := int32(v.i16(off))
		off += 2
		if x != 0 {
			ret = true
		}
		return x
	}
	if f&vfXPlacement != 0 {
		p.xOff = satAdd(p.xOff, get())
	}
	if f&vfYPlacement != 0 {
		p.yOff = satAdd(p.yOff, get())
	}
	if f&vfXAdvance != 0 {
		x := get()
		if horizontal {
			p.xAdv = satAdd(p.xAdv, x)
		}
	}
	if f&vfYAdvance != 0 {
		y := get()
		if !horizontal {
			p.yAdv = satSub(p.yAdv, y)
		}
	}
	if f&vfDevices == 0 || !c.font.varied {
		return ret
	}
	dev := func() int32 {
		o := v.u16(off)
		off += 2
		if o != 0 {
			ret = true
		}
		return roundf(float64(c.font.deviceDelta(v.off16(off - 2))))
	}
	if f&vfXPlaDevice != 0 {
		p.xOff = satAdd(p.xOff, dev())
	}
	if f&vfYPlaDevice != 0 {
		p.yOff = satAdd(p.yOff, dev())
	}
	if f&vfXAdvDevice != 0 {
		x := dev()
		if horizontal {
			p.xAdv = satAdd(p.xAdv, x)
		}
	}
	if f&vfYAdvDevice != 0 {
		y := dev()
		if !horizontal {
			p.yAdv = satSub(p.yAdv, y)
		}
	}
	return ret
}

// deviceDelta returns the delta of a Device or VariationIndex table at
// the font's instance, unrounded. Hinting device tables (formats 1 to 3)
// apply only at a pixel size, which shaping in font units never has.
func (f *Font) deviceDelta(d data) float32 {
	if !f.varied || len(d) < 6 || d.u16(4) != 0x8000 {
		return 0
	}
	return f.varDelta(d.u32(0))
}

// anchor returns an Anchor table's point, with the deltas of a format 3
// anchor's VariationIndex tables at the font's instance. Format 2's
// contour point applies only at a pixel size, as for device tables.
// The arithmetic is float32, as HarfBuzz's, so that rounding agrees.
func (c *applyCtx) anchor(a data) (float32, float32) {
	x, y := float32(a.i16(2)), float32(a.i16(4))
	if a.u16(0) == 3 && c.font.varied {
		x += c.font.deviceDelta(a.off16(6))
		y += c.font.deviceDelta(a.off16(8))
	}
	return x, y
}

// roundf rounds as HarfBuzz's roundf does, half toward +infinity
// (hb-algs.hh defines it as floor(x + 0.5)), and saturates.
func roundf(x float64) int32 {
	r := math.Floor(x + 0.5)
	return int32(max(math.MinInt32, min(math.MaxInt32, r)))
}

func (c *applyCtx) applyGPOS(typ uint16, st data) bool {
	b := c.b
	g := b.cur().cp
	switch typ {
	case 1: // single
		idx := coverageIndex(st.off16(2), g)
		if idx == notCovered {
			return false
		}
		vf := st.u16(4)
		switch st.u16(0) {
		case 1:
			c.applyValue(vf, st, 6, &b.pos[b.idx])
		case 2:
			if idx >= int(st.u16(6)) {
				return false
			}
			c.applyValue(vf, st, 8+2*valueLen(vf)*idx, &b.pos[b.idx])
		default:
			return false
		}
		b.idx++
		return true
	case 2:
		return c.applyPair(st)
	case 3:
		return c.applyCursive(st)
	case 4:
		return c.applyMarkBase(st)
	case 5:
		return c.applyMarkLig(st)
	case 6:
		return c.applyMarkMark(st)
	case 7:
		return c.applyContext(st)
	case 8:
		return c.applyChainContext(st)
	}
	return false
}

func (c *applyCtx) applyPair(st data) bool {
	b := c.b
	idx := coverageIndex(st.off16(2), b.cur().cp)
	if idx == notCovered {
		return false
	}
	s := c.newSkippy(false)
	s.idx = b.idx
	if !s.next(0) {
		return false
	}
	second := s.idx
	vf1, vf2 := st.u16(4), st.u16(6)
	len1, len2 := valueLen(vf1), valueLen(vf2)
	switch st.u16(0) {
	case 1:
		if idx >= int(st.u16(8)) {
			return false
		}
		ps := st.off16(10 + 2*idx)
		n := int(ps.u16(0))
		size := 2 + 2*(len1+len2)
		g2 := b.info[second].cp
		lo, hi := 0, n
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			r := 2 + size*m
			v := uint32(ps.u16(r))
			if g2 < v {
				hi = m
			} else if g2 > v {
				lo = m + 1
			} else {
				if len1 != 0 {
					c.applyPairValue(vf1, ps, r+2, &b.pos[b.idx])
				}
				if len2 != 0 {
					c.applyValue(vf2, ps, r+2+2*len1, &b.pos[second])
					second++
				}
				b.idx = second
				return true
			}
		}
		return false
	case 2:
		k1 := int(classOf(st.off16(8), b.cur().cp))
		k2 := int(classOf(st.off16(10), b.info[second].cp))
		c1, c2 := int(st.u16(12)), int(st.u16(14))
		if k1 >= c1 || k2 >= c2 {
			return false
		}
		r := 16 + 2*(len1+len2)*(k1*c2+k2)
		c.applyValue(vf1, st, r, &b.pos[b.idx])
		c.applyValue(vf2, st, r+2*len1, &b.pos[second])
		if len2 != 0 {
			second++
		}
		b.idx = second
		return true
	}
	return false
}

func (c *applyCtx) applyPairValue(f uint16, v data, off int, p *glyphPos) bool {
	if f == vfXAdvance {
		x := int32(v.i16(off))
		if c.dir.IsHorizontal() {
			p.xAdv = satAdd(p.xAdv, x)
		}
		return x != 0
	}
	return c.applyValue(f, v, off, p)
}

func reverseCursiveMinorOffset(pos []glyphPos, i int, dir Direction, newParent int, level int) {
	if level > maxNestingLevel {
		return
	}
	chain, typ := pos[i].chain, pos[i].attachType
	if chain == 0 || typ&attachTypeCursive == 0 {
		return
	}
	pos[i].chain = 0
	j := i + int(chain)
	if j < 0 || j >= len(pos) || j == newParent {
		return
	}
	reverseCursiveMinorOffset(pos, j, dir, newParent, level+1)
	if dir.IsHorizontal() {
		pos[j].yOff = -pos[i].yOff
	} else {
		pos[j].xOff = -pos[i].xOff
	}
	pos[j].chain = -chain
	pos[j].attachType = typ
}

func (c *applyCtx) applyCursive(st data) bool {
	b := c.b
	if st.u16(0) != 1 {
		return false
	}
	cov := st.off16(2)
	n := int(st.u16(4))
	idx := coverageIndex(cov, b.cur().cp)
	if idx == notCovered || idx >= n {
		return false
	}
	entry := st.off16(6 + 4*idx)
	if entry == nil {
		return false
	}
	s := c.newSkippy(false)
	s.idx = b.idx
	if !s.prev(0) {
		return false
	}
	pidx := coverageIndex(cov, b.info[s.idx].cp)
	if pidx == notCovered || pidx >= n {
		return false
	}
	exit := st.off16(6 + 4*pidx + 2)
	if exit == nil {
		return false
	}
	i, j := s.idx, b.idx
	exitX, exitY := c.anchor(exit)
	entryX, entryY := c.anchor(entry)
	pos := b.pos
	switch c.dir {
	case LTR:
		pos[i].xAdv = satAdd(roundf(float64(exitX)), pos[i].xOff)
		d := satAdd(roundf(float64(entryX)), pos[j].xOff)
		pos[j].xAdv = satSub(pos[j].xAdv, d)
		pos[j].xOff = satSub(pos[j].xOff, d)
	case RTL:
		d := satAdd(roundf(float64(exitX)), pos[i].xOff)
		pos[i].xAdv = satSub(pos[i].xAdv, d)
		pos[i].xOff = satSub(pos[i].xOff, d)
		pos[j].xAdv = satAdd(roundf(float64(entryX)), pos[j].xOff)
	case TTB:
		pos[i].yAdv = satAdd(roundf(float64(exitY)), pos[i].yOff)
		d := satAdd(roundf(float64(entryY)), pos[j].yOff)
		pos[j].yAdv = satSub(pos[j].yAdv, d)
		pos[j].yOff = satSub(pos[j].yOff, d)
	case BTT:
		d := satAdd(roundf(float64(exitY)), pos[i].yOff)
		pos[i].yAdv = satSub(pos[i].yAdv, d)
		pos[i].yOff = satSub(pos[i].yOff, d)
		pos[j].yAdv = roundf(float64(entryY))
	}
	child, parent := i, j
	xOff := roundf(float64(entryX - exitX))
	yOff := roundf(float64(entryY - exitY))
	if c.lookupProps&lookupRightToLeft == 0 {
		child, parent = parent, child
		xOff, yOff = -xOff, -yOff
	}
	reverseCursiveMinorOffset(pos, child, c.dir, parent, 0)
	d := parent - child
	if d < math.MinInt16 || d > math.MaxInt16 {
		pos[child].chain = 0
	} else {
		pos[child].chain = int16(d)
		pos[child].attachType = attachTypeCursive
		b.scratch |= scratchHasGPOSAttachment
		if c.dir.IsHorizontal() {
			pos[child].yOff = yOff
		} else {
			pos[child].xOff = xOff
		}
		if pos[parent].chain == -pos[child].chain {
			pos[parent].chain = 0
			if c.dir.IsHorizontal() {
				pos[parent].yOff = 0
			} else {
				pos[parent].xOff = 0
			}
		}
	}
	b.idx++
	return true
}

// resolveCrossOffset sums the cross-stream offsets along a cursive chain.
// The walk is charged to the work budget, as in HarfBuzz: it runs once
// per attached mark and a chain can be as long as the buffer (#424).
// Over budget, it fails the buffer and returns 0.
func (b *buffer) resolveCrossOffset(i int) int32 {
	pos := b.pos
	horizontal := b.dir.IsHorizontal()
	off := pos[i].xOff
	if horizontal {
		off = pos[i].yOff
	}
	count := 0
	for ; count+1 < len(pos) && pos[i].attachType&attachTypeCursive != 0; count++ {
		chain := int(pos[i].chain)
		if chain == 0 {
			break
		}
		p := i + chain
		if p < 0 || p >= len(pos) {
			break
		}
		i = p
		if horizontal {
			off = satAdd(off, pos[i].yOff)
		} else {
			off = satAdd(off, pos[i].xOff)
		}
	}
	if b.maxOps < count {
		b.successful = false
		b.maxOps = -1
		return 0
	}
	b.maxOps -= count
	return off
}

// markAttach attaches the current mark using the anchor at (row, col)
// of an anchor matrix; it reports false when the matrix has no anchor.
func (c *applyCtx) markAttach(markArray data, markIndex int, matrix data, row, classCount, glyphPos int) bool {
	b := c.b
	if markIndex >= int(markArray.u16(0)) {
		return false
	}
	rec := 2 + 4*markIndex
	class := int(markArray.u16(rec))
	markAnchor := markArray.off16(rec + 2)
	rows := int(matrix.u16(0))
	if row >= rows || class >= classCount {
		return false
	}
	o := 2 + 2*(row*classCount+class)
	if matrix.u16(o) == 0 {
		return false
	}
	baseAnchor := matrix.off16(o)
	mx, my := c.anchor(markAnchor)
	bx, by := c.anchor(baseAnchor)
	baseOffset := b.resolveCrossOffset(glyphPos)
	p := &b.pos[b.idx]
	d := glyphPos - b.idx
	if d >= math.MinInt16 && d <= math.MaxInt16 {
		p.chain = int16(d)
		p.attachType = attachTypeMark
		p.xOff = roundf(float64(bx - mx))
		p.yOff = roundf(float64(by - my))
		if b.dir.IsHorizontal() {
			p.yOff = satAdd(p.yOff, baseOffset)
		} else {
			p.xOff = satAdd(p.xOff, baseOffset)
		}
		b.scratch |= scratchHasGPOSAttachment
	}
	b.idx++
	return true
}

// acceptBase is HarfBuzz's rule for attaching only to the first glyph of
// a multiple substitution.
func acceptBase(info []glyphInfo, i int) bool {
	return !info[i].multiplied() || info[i].ligComp() == 0 ||
		(i == 0 || info[i-1].isMark() || !info[i-1].multiplied() ||
			info[i].ligID() != info[i-1].ligID() ||
			info[i].ligComp() != info[i-1].ligComp()+1)
}

// acceptLigature is MarkLigPos's version: a mark after the later glyphs
// of a multiple substitution attaches to the ligature they joined.
func acceptLigature(info []glyphInfo, i int) bool {
	return !info[i].multiplied() || info[i].ligComp() == 0
}

// findBase searches backwards for the glyph a mark attaches to.
func (c *applyCtx) findBase(cov data, accept func([]glyphInfo, int) bool) int {
	b := c.b
	s := c.newSkippy(false)
	s.props = lookupIgnoreMarks
	if c.lastBaseUntil > b.idx {
		c.lastBaseUntil = 0
		c.lastBase = -1
	}
	for j := b.idx; j > c.lastBaseUntil; j-- {
		m := s.test(&b.info[j-1], 0)
		if m == matchMatch && !accept(b.info, j-1) && coverageIndex(cov, b.info[j-1].cp) == notCovered {
			m = matchSkip
		}
		if m != matchSkip {
			if m == matchMatch {
				c.lastBase = j - 1
			} else {
				c.lastBase = -1
			}
			break
		}
	}
	c.lastBaseUntil = b.idx
	return c.lastBase
}

func (c *applyCtx) applyMarkBase(st data) bool {
	b := c.b
	mi := coverageIndex(st.off16(2), b.cur().cp)
	if mi == notCovered {
		return false
	}
	baseCov := st.off16(4)
	base := c.findBase(baseCov, acceptBase)
	if base < 0 {
		return false
	}
	bi := coverageIndex(baseCov, b.info[base].cp)
	if bi == notCovered {
		return false
	}
	return c.markAttach(st.off16(8), mi, st.off16(10), bi, int(st.u16(6)), base)
}

func (c *applyCtx) applyMarkLig(st data) bool {
	b := c.b
	mi := coverageIndex(st.off16(2), b.cur().cp)
	if mi == notCovered {
		return false
	}
	ligCov := st.off16(4)
	base := c.findBase(ligCov, acceptLigature)
	if base < 0 {
		return false
	}
	li := coverageIndex(ligCov, b.info[base].cp)
	if li == notCovered {
		return false
	}
	ligArray := st.off16(10)
	if li >= int(ligArray.u16(0)) {
		return false
	}
	attach := ligArray.off16(2 + 2*li)
	compCount := int(attach.u16(0))
	if compCount == 0 {
		return false
	}
	ligID := b.info[base].ligID()
	markID := b.cur().ligID()
	markComp := int(b.cur().ligComp())
	comp := compCount - 1
	if ligID != 0 && ligID == markID && markComp > 0 {
		comp = min(compCount, markComp) - 1
	}
	return c.markAttach(st.off16(8), mi, attach, comp, int(st.u16(6)), base)
}

func (c *applyCtx) applyMarkMark(st data) bool {
	b := c.b
	m1 := coverageIndex(st.off16(2), b.cur().cp)
	if m1 == notCovered {
		return false
	}
	s := c.newSkippy(false)
	s.idx = b.idx
	s.props = c.lookupProps &^ lookupIgnoreFlags
	if !s.prev(0) {
		return false
	}
	j := s.idx
	if !b.info[j].isMark() {
		return false
	}
	id1, id2 := b.cur().ligID(), b.info[j].ligID()
	comp1, comp2 := b.cur().ligComp(), b.info[j].ligComp()
	good := false
	if id1 == id2 {
		good = id1 == 0 || comp1 == comp2
	} else {
		good = (id1 > 0 && comp1 == 0) || (id2 > 0 && comp2 == 0)
	}
	if !good {
		return false
	}
	m2 := coverageIndex(st.off16(4), b.info[j].cp)
	if m2 == notCovered {
		return false
	}
	return c.markAttach(st.off16(8), m1, st.off16(10), m2, int(st.u16(6)), j)
}

// propagateAttachmentOffsets accumulates the offsets of glyphs that
// attached glyphs hang from.
func (b *buffer) propagateAttachmentOffsets(i int, level int) {
	pos := b.pos
	chain, typ := int(pos[i].chain), pos[i].attachType
	pos[i].chain = 0
	j := i + chain
	if j < 0 || j >= len(pos) || level == 0 {
		return
	}
	if pos[j].chain != 0 {
		b.propagateAttachmentOffsets(j, level-1)
	}
	horizontal := b.dir.IsHorizontal()
	if typ&attachTypeCursive != 0 {
		if horizontal {
			pos[i].yOff = satAdd(pos[i].yOff, pos[j].yOff)
		} else {
			pos[i].xOff = satAdd(pos[i].xOff, pos[j].xOff)
		}
		return
	}
	if horizontal {
		pos[i].xOff = satAdd(pos[i].xOff, pos[j].xOff)
	} else {
		pos[i].yOff = satAdd(pos[i].yOff, pos[j].yOff)
	}
	// i is the mark and j its base, up to 32767 glyphs away (the range
	// of chain), and this runs once per mark, so the font does not bound
	// the total: charge the walk to the work budget, as HarfBuzz does
	// (#424).
	if j < i {
		b.maxOps -= i - j
	} else {
		b.maxOps -= j - i
	}
	if b.maxOps < 0 {
		b.successful = false
		return
	}
	forward := b.dir.IsForward()
	if j < i {
		if forward {
			for k := j; k < i; k++ {
				pos[i].xOff = satSub(pos[i].xOff, pos[k].xAdv)
				pos[i].yOff = satSub(pos[i].yOff, pos[k].yAdv)
			}
		} else {
			for k := j + 1; k < i+1; k++ {
				pos[i].xOff = satAdd(pos[i].xOff, pos[k].xAdv)
				pos[i].yOff = satAdd(pos[i].yOff, pos[k].yAdv)
			}
		}
	} else {
		if forward {
			for k := i; k < j; k++ {
				pos[i].xOff = satAdd(pos[i].xOff, pos[k].xAdv)
				pos[i].yOff = satAdd(pos[i].yOff, pos[k].yAdv)
			}
		} else {
			for k := i + 1; k < j+1; k++ {
				pos[i].xOff = satSub(pos[i].xOff, pos[k].xAdv)
				pos[i].yOff = satSub(pos[i].yOff, pos[k].yAdv)
			}
		}
	}
}

func (b *buffer) positionFinishOffsets() {
	if b.scratch&scratchHasGPOSAttachment == 0 {
		return
	}
	if b.dir.IsForward() {
		for i := 0; i < len(b.pos) && b.successful; i++ {
			if b.pos[i].chain != 0 {
				b.propagateAttachmentOffsets(i, maxNestingLevel)
			}
		}
	} else {
		for i := len(b.pos) - 1; i >= 0 && b.successful; i-- {
			if b.pos[i].chain != 0 {
				b.propagateAttachmentOffsets(i, maxNestingLevel)
			}
		}
	}
}
