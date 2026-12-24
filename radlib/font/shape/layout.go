package shape

import (
	"sync/atomic"

	"git.radon.win/radon/radgo/radlib/font/internal/varstore"
)

// Lookup flags.
const (
	lookupRightToLeft         = 0x0001
	lookupIgnoreBaseGlyphs    = 0x0002
	lookupIgnoreLigatures     = 0x0004
	lookupIgnoreMarks         = 0x0008
	lookupIgnoreFlags         = 0x000E
	lookupUseMarkFilteringSet = 0x0010
	lookupMarkAttachmentType  = 0xFF00
)

const (
	noScriptIndex   = 0xFFFF
	defaultLangSys  = 0xFFFF
	noFeatureIndex  = 0xFFFF
	tagDFLT         = 'D'<<24 | 'F'<<16 | 'L'<<8 | 'T'
	tagDflt         = 'd'<<24 | 'f'<<16 | 'l'<<8 | 't'
	tagLatn         = 'l'<<24 | 'a'<<16 | 't'<<8 | 'n'
	maxNestingLevel = 64
	maxContextLen   = 64
)

// lookup is one parsed Lookup table.
type lookup struct {
	typ       uint16 // with Extension resolved
	props     uint32 // flag | markFilteringSet<<16
	subtables []data
	// digest is the union of subDigests; subDigests[i] filters the glyphs
	// subtables[i] can apply at.
	digest     digest
	subDigests []digest
}

// layoutTable is a GSUB or GPOS table. Lookups are parsed on first use:
// a hostile table can declare tens of thousands of lookups with tens of
// thousands of subtables each, and only the ones a plan uses should cost.
type layoutTable struct {
	d        data
	scripts  data
	features data
	ll       data // LookupList
	n        int  // number of lookups
	cache    []atomic.Pointer[lookup]
	synth    []lookup // synthesized lookups (Arabic fallback); replaces ll
	isGPOS   bool
	// fvSubst is the FeatureTableSubstitution table that FeatureVariations
	// selects at the font's instance, or nil (see selectVariations).
	fvSubst data
	// budget bounds the subtable references parsed over all lookups, as
	// HarfBuzz's sanitizer bounds its work to 8 operations per table byte:
	// lookups may share one long subtable array.
	budget atomic.Int64
	// digestBudget bounds the coverage entries read to build digests:
	// many subtables can share one large coverage table.
	digestBudget atomic.Int64
}

func parseLayout(d data, isGPOS bool) *layoutTable {
	if len(d) < 10 || d.u16(0) != 1 {
		return nil
	}
	t := &layoutTable{d: d, scripts: d.off16(4), features: d.off16(6), isGPOS: isGPOS}
	t.ll = d.off16(8)
	t.n = int(t.ll.u16(0))
	if 2+2*t.n > len(t.ll) {
		t.n = max(0, (len(t.ll)-2)/2)
	}
	t.cache = make([]atomic.Pointer[lookup], t.n)
	t.budget.Store(int64(max(8*len(d), 16384)))
	t.digestBudget.Store(int64(max(8*len(d), 1<<20)))
	return t
}

func (t *layoutTable) numLookups() int {
	if t.synth != nil {
		return len(t.synth)
	}
	return t.n
}

// lookupAt returns lookup i, which must be below numLookups.
func (t *layoutTable) lookupAt(i int) *lookup {
	if t.synth != nil {
		return &t.synth[i]
	}
	if l := t.cache[i].Load(); l != nil {
		return l
	}
	l := t.parseLookup(i)
	t.cache[i].Store(l)
	return l
}

func (t *layoutTable) parseLookup(i int) *lookup {
	extType := uint16(7)
	if t.isGPOS {
		extType = 9
	}
	l := t.ll.off16(2 + 2*i)
	typ := l.u16(0)
	flag := uint32(l.u16(2))
	cnt := int(l.u16(4))
	if 6+2*cnt > len(l) {
		cnt = max(0, (len(l)-6)/2)
	}
	if flag&lookupUseMarkFilteringSet != 0 {
		flag |= uint32(l.u16(6+2*cnt)) << 16
	}
	lk := &lookup{typ: typ, props: flag}
	if t.budget.Add(-int64(cnt)) < 0 {
		return lk // over budget: the lookup does nothing
	}
	for j := 0; j < cnt; j++ {
		st := l.off16(6 + 2*j)
		if typ == extType {
			if st.u16(0) != 1 {
				continue
			}
			et := st.u16(2)
			if lk.typ == extType {
				lk.typ = et
			} else if et != lk.typ {
				continue // extension subtables must agree
			}
			st = st.off32(4)
		}
		if st != nil {
			lk.subtables = append(lk.subtables, st)
		}
	}
	lk.setDigests(t.isGPOS, &t.digestBudget)
	return lk
}

func (t *layoutTable) scriptCount() int {
	if t == nil {
		return 0
	}
	return int(t.scripts.u16(0))
}

// findTagged binary-searches a tag/offset record list (as HarfBuzz does).
func findTagged(list data, tag uint32) (int, bool) {
	n := int(list.u16(0))
	lo, hi := 0, n
	for lo < hi {
		m := int(uint(lo+hi) >> 1)
		v := list.u32(2 + 6*m)
		if tag < v {
			hi = m
		} else if tag > v {
			lo = m + 1
		} else {
			return m, true
		}
	}
	return 0, false
}

// selectScript returns the script index for the first tag found, else
// the DFLT, dflt or latn script as a fallback (found is then false).
func (t *layoutTable) selectScript(tags []uint32) (index int, chosen uint32, found bool) {
	if t == nil {
		return noScriptIndex, 0, false
	}
	for _, tag := range tags {
		if i, ok := findTagged(t.scripts, tag); ok {
			return i, tag, true
		}
	}
	for _, tag := range []uint32{tagDFLT, tagDflt, tagLatn} {
		if i, ok := findTagged(t.scripts, tag); ok {
			return i, tag, false
		}
	}
	return noScriptIndex, 0, false
}

func (t *layoutTable) script(i int) data {
	if t == nil || i == noScriptIndex || i >= t.scriptCount() {
		return nil
	}
	return t.scripts.off16(2 + 6*i + 4)
}

func (t *layoutTable) selectLanguage(scriptIndex int, tags []uint32) int {
	s := t.script(scriptIndex)
	if s == nil {
		return defaultLangSys
	}
	for _, tag := range tags {
		if i, ok := findTagged(s.from(2), tag); ok {
			return i
		}
	}
	if i, ok := findTagged(s.from(2), tagDflt); ok {
		return i
	}
	return defaultLangSys
}

func (t *layoutTable) langSys(scriptIndex, langIndex int) data {
	s := t.script(scriptIndex)
	if s == nil {
		return nil
	}
	if langIndex == defaultLangSys {
		return s.off16(0)
	}
	if langIndex >= int(s.u16(2)) {
		return nil
	}
	return s.off16(4 + 6*langIndex + 4)
}

// requiredFeature returns the required feature index of a language
// system, or noFeatureIndex.
func (t *layoutTable) requiredFeature(scriptIndex, langIndex int) int {
	ls := t.langSys(scriptIndex, langIndex)
	if ls == nil {
		return noFeatureIndex
	}
	return int(ls.u16(2))
}

func (t *layoutTable) featureCount() int {
	if t == nil {
		return 0
	}
	return int(t.features.u16(0))
}

func (t *layoutTable) featureTag(i int) uint32 {
	if i < 0 || i >= t.featureCount() {
		return 0
	}
	return t.features.u32(2 + 6*i)
}

// featureLookups returns the lookup indices of feature i, two bytes
// each, with the feature table that FeatureVariations substitutes at the
// font's instance, if any. The list ends where the table does, however
// many it claims.
func (t *layoutTable) featureLookups(i int) data {
	if i < 0 || i >= t.featureCount() {
		return nil
	}
	f, ok := t.substituteFeature(i)
	if !ok {
		f = t.features.off16(2 + 6*i + 4)
	}
	n := clampCount(uint32(f.u16(2)), len(f)-4, 2)
	if n == 0 {
		return nil
	}
	return f[4 : 4+2*n]
}

// featuresMap maps each feature tag of a language system to its index;
// earlier entries win, as with HarfBuzz.
func (t *layoutTable) featuresMap(scriptIndex, langIndex int) map[uint32]int {
	m := map[uint32]int{}
	ls := t.langSys(scriptIndex, langIndex)
	if ls == nil {
		return m
	}
	n := clampCount(uint32(ls.u16(4)), len(ls)-6, 2)
	for i := n - 1; i >= 0; i-- {
		fi := int(ls.u16(6 + 2*i))
		if fi < t.featureCount() {
			m[t.featureTag(fi)] = fi
		}
	}
	return m
}

// findFeature searches the whole feature list for tag.
func (t *layoutTable) findFeature(tag uint32) (int, bool) {
	for i := 0; i < t.featureCount(); i++ {
		if t.featureTag(i) == tag {
			return i, true
		}
	}
	return noFeatureIndex, false
}

// hasFeature reports whether a language system lists tag.
func (t *layoutTable) hasFeature(scriptIndex, langIndex int, tag uint32) bool {
	if t == nil {
		return false
	}
	_, ok := t.featuresMap(scriptIndex, langIndex)[tag]
	return ok
}

// Glyph classes.
const (
	glyphPropsBase        = 0x02
	glyphPropsLigature    = 0x04
	glyphPropsMark        = 0x08
	glyphPropsSubstituted = 0x10
	glyphPropsLigated     = 0x20
	glyphPropsMultiplied  = 0x40
	glyphPropsPreserve    = glyphPropsSubstituted | glyphPropsLigated | glyphPropsMultiplied
)

type gdefTable struct {
	classDef     data
	markAttach   data
	markSets     data
	hasClasses   bool
	markSetCount int
	propsCache   dmCache
	store        *varstore.Store // the item variation store (version 1.3); nil without
}

func parseGDEF(d data) *gdefTable {
	g := &gdefTable{}
	if len(d) < 12 || d.u16(0) != 1 {
		return g
	}
	g.classDef = d.off16(4)
	g.hasClasses = g.classDef != nil
	g.markAttach = d.off16(10)
	if d.u16(2) >= 2 && len(d) >= 14 {
		g.markSets = d.off16(12)
		if g.markSets.u16(0) == 1 {
			g.markSetCount = int(g.markSets.u16(2))
		}
	}
	if d.u16(2) >= 3 && len(d) >= 18 {
		// A store that does not parse has no deltas, as HarfBuzz's sanitizer
		// neuters it.
		g.store, _ = varstore.Parse(d.off32(14))
	}
	return g
}

func (g *gdefTable) glyphProps(gid uint32) uint16 {
	if p, ok := g.propsCache.get(gid); ok {
		return uint16(p)
	}
	var p uint16
	switch classOf(g.classDef, gid) {
	case 1:
		p = glyphPropsBase
	case 2:
		p = glyphPropsLigature
	case 3:
		p = glyphPropsMark | uint16(classOf(g.markAttach, gid))<<8
	}
	g.propsCache.set(gid, uint32(p))
	return p
}

func (g *gdefTable) markSetCovers(set int, gid uint32) bool {
	if set >= g.markSetCount {
		return false
	}
	return coverageIndex(g.markSets.off32(4+4*set), gid) != notCovered
}

func (g *gdefTable) sanitizeLookupProps(p uint32) uint32 {
	if p&lookupUseMarkFilteringSet != 0 && int(p>>16) >= g.markSetCount {
		p &^= lookupUseMarkFilteringSet
	}
	return p
}
