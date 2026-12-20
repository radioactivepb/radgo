package collate

import (
	"errors"
	"slices"
	"sort"
)

// The builder turns tailoring rules into CEs. It is a port of ICU's
// CollationBuilder: every reset and relation inserts nodes into lists
// that hang off the root primaries; when all rules are read, the
// tailored nodes get weights in the gaps between root weights, and the
// temporary CEs in the tailored mappings are replaced by them.
//
// ICU also adds the canonical closure of each mapping (precomposed
// forms of tailored strings). This package always compares NFD text,
// so it maps only the NFD forms.

// Builder strengths (ICU's UColAttributeValue order).
const (
	bPrimary    = 0
	bSecondary  = 1
	bTertiary   = 2
	bQuaternary = 3
	bIdentical  = 15
)

type node struct {
	weight     uint32 // primary for root primary nodes, else weight16
	prev, next int
	strength   int
	tailored   bool
	before2    bool // has explicit below-common secondary nodes
	before3    bool // has explicit below-common tertiary nodes
	ce         uint64
}

type builder struct {
	root  *rootData
	elems rootElements
	t     *table
	set   *settings

	nodes              []node
	rootPrimaryIndexes []int // node indexes of root primaries, by primary

	ces         []uint64 // CEs of the current reset position
	variableTop uint32
}

// Temporary CEs point at nodes before their weights are known. Their
// secondary lead byte is 06..45, which no real CE has.
func tempCE(index, strength int) uint64 {
	return 0x4040000006002000 +
		uint64(index&0xfe000)<<43 +
		uint64(index&0x1fc0)<<42 +
		uint64(index&0x3f)<<24 +
		uint64(strength)<<8
}

func tempIndex(ce uint64) int {
	ce -= 0x4040000006002000
	return int(ce>>43)&0xfe000 | int(ce>>42)&0x1fc0 | int(ce>>24)&0x3f
}

func tempStrength(ce uint64) int { return int(uint32(ce)>>8) & 3 }

func isTempCE(ce uint64) bool {
	sec := uint32(ce) >> 24
	return 6 <= sec && sec <= 0x45
}

func ceStrength(ce uint64) int {
	switch {
	case isTempCE(ce):
		return tempStrength(ce)
	case ce&0xff00000000000000 != 0:
		return bPrimary
	case uint32(ce)&0xff000000 != 0:
		return bSecondary
	case ce != 0:
		return bTertiary
	}
	return bIdentical
}

func newBuilder(r *rootData, s *settings) *builder {
	b := &builder{
		root:        r,
		elems:       rootElements{e: r.elements, r: r},
		t:           &table{m: map[rune]*mapping{}, root: r},
		set:         s,
		nodes:       []node{{}}, // node 0: root primary 0
		variableTop: r.groupTop("punct"),
	}
	b.rootPrimaryIndexes = []int{0}
	return b
}

// ruleError is a tailoring that ICU rejects.
type ruleError string

func (e ruleError) Error() string { return "collate: " + string(e) }

func (b *builder) fail(msg string) { panic(ruleError(msg)) }

func (b *builder) getCEs(s []rune, ces []uint64) []uint64 {
	it := iter{t: b.t, ces: ces}
	it.appendCEs(s, 0)
	return it.ces
}

func (b *builder) addReset(strength int, str []rune) {
	if len(str) > 0 && str[0] == posLead {
		b.ces = append(b.ces[:0], b.specialResetPosition(str))
	} else {
		b.ces = b.getCEs(nfd(str), b.ces[:0])
		if len(b.ces) > maxExpansion {
			b.fail("reset position maps to too many collation elements (more than 31)")
		}
	}
	if strength == bIdentical {
		return
	}
	// &[before strength]position
	index := b.findOrInsertNodeForCEs(strength)
	n := b.nodes[index]
	for n.strength > strength {
		index = n.prev
		n = b.nodes[index]
	}
	switch {
	case n.strength == strength && n.tailored:
		index = n.prev
	case strength == bPrimary:
		p := n.weight
		if p == 0 {
			b.fail("reset primary-before ignorable not possible")
		}
		if p <= b.elems.firstPrimary() {
			b.fail("reset primary-before first non-ignorable not supported")
		}
		if p == firstTrailingPrimary {
			b.fail("reset primary-before [first trailing] not supported")
		}
		p = b.elems.primaryBefore(p, b.root.isCompressible(p))
		index = b.findOrInsertNodeForPrimary(p)
		for b.nodes[index].next != 0 {
			index = b.nodes[index].next
		}
	default:
		index = b.findCommonNode(index, bSecondary)
		if strength >= bTertiary {
			index = b.findCommonNode(index, bTertiary)
		}
		n = b.nodes[index]
		if n.strength == strength {
			w16 := n.weight
			if w16 == 0 {
				if strength == bSecondary {
					b.fail("reset secondary-before secondary ignorable not possible")
				}
				b.fail("reset tertiary-before completely ignorable not possible")
			}
			w16 = b.weight16Before(index, n, strength)
			var prevW16 uint32
			previousIndex := n.prev
			for i := previousIndex; ; i = n.prev {
				n = b.nodes[i]
				if n.strength < strength {
					prevW16 = commonWeight16
					break
				} else if n.strength == strength && !n.tailored {
					prevW16 = n.weight
					break
				}
			}
			if prevW16 == w16 {
				index = previousIndex
			} else {
				index = b.insertNodeBetween(previousIndex, index, node{weight: w16, strength: strength})
			}
		} else {
			w16 := b.weight16Before(index, n, strength)
			index = b.findOrInsertWeakNode(index, w16, strength)
		}
		strength = ceStrength(b.ces[len(b.ces)-1])
	}
	b.ces[len(b.ces)-1] = tempCE(index, strength)
}

func (b *builder) weight16Before(index int, n node, level int) uint32 {
	t := uint32(commonWeight16)
	if n.strength == bTertiary {
		t = n.weight
	}
	for n.strength > bSecondary {
		index = n.prev
		n = b.nodes[index]
	}
	if n.tailored {
		return beforeWeight16
	}
	s := uint32(commonWeight16)
	if n.strength == bSecondary {
		s = n.weight
	}
	for n.strength > bPrimary {
		index = n.prev
		n = b.nodes[index]
	}
	if n.tailored {
		return beforeWeight16
	}
	p := n.weight
	if level == bSecondary {
		return b.elems.secondaryBefore(p, s)
	}
	return b.elems.tertiaryBefore(p, s, t)
}

// Special reset positions, as the parser encodes them: posLead followed
// by posBase+position.
const (
	posLead = 0xfffe
	posBase = 0x2800

	posFirstTertiaryIgnorable = iota - 2
	posLastTertiaryIgnorable
	posFirstSecondaryIgnorable
	posLastSecondaryIgnorable
	posFirstPrimaryIgnorable
	posLastPrimaryIgnorable
	posFirstVariable
	posLastVariable
	posFirstRegular
	posLastRegular
	posFirstImplicit
	posLastImplicit
	posFirstTrailing
	posLastTrailing
)

var positionNames = []string{
	"first tertiary ignorable",
	"last tertiary ignorable",
	"first secondary ignorable",
	"last secondary ignorable",
	"first primary ignorable",
	"last primary ignorable",
	"first variable",
	"last variable",
	"first regular",
	"last regular",
	"first implicit",
	"last implicit",
	"first trailing",
	"last trailing",
}

func (b *builder) specialResetPosition(str []rune) uint64 {
	var ce uint64
	strength := bPrimary
	isBoundary := false
	pos := int(str[1] - posBase)
	switch pos {
	case posFirstTertiaryIgnorable, posLastTertiaryIgnorable:
		return 0
	case posFirstSecondaryIgnorable:
		index := b.findOrInsertNodeForRootCE(0, bTertiary)
		if next := b.nodes[index].next; next != 0 {
			n := b.nodes[next]
			if n.tailored && n.strength == bTertiary {
				return tempCE(next, bTertiary)
			}
		}
		return uint64(b.elems.firstTertiaryCE())
	case posLastSecondaryIgnorable:
		ce = uint64(b.elems.lastTertiaryCE())
		strength = bTertiary
	case posFirstPrimaryIgnorable:
		index := b.findOrInsertNodeForRootCE(0, bSecondary)
		n := b.nodes[index]
		for {
			index = n.next
			if index == 0 {
				break
			}
			n = b.nodes[index]
			strength = n.strength
			if strength < bSecondary {
				break
			}
			if strength == bSecondary {
				if n.tailored {
					if n.before3 {
						index = b.nodes[b.nodes[n.next].next].next
					}
					return tempCE(index, bSecondary)
				}
				break
			}
		}
		ce = uint64(b.elems.firstSecondaryCE())
		strength = bSecondary
	case posLastPrimaryIgnorable:
		ce = uint64(b.elems.lastSecondaryCE())
		strength = bSecondary
	case posFirstVariable:
		ce = b.elems.firstPrimaryCE()
		isBoundary = true
	case posLastVariable:
		ce = b.elems.lastCEWithPrimaryBefore(b.variableTop + 1)
	case posFirstRegular:
		ce = b.elems.firstCEWithPrimaryAtLeast(b.variableTop + 1)
		isBoundary = true
	case posLastRegular:
		// The Hani first primary, for compatibility with ICU before
		// script-first primaries existed.
		ce = b.elems.firstCEWithPrimaryAtLeast(b.root.groups[b.root.findGroup("Hani")].start << 16)
	case posFirstImplicit:
		ce = b.root.implicitCE(0x4e00)
	case posLastImplicit:
		b.fail("reset to [last implicit] not supported")
	case posFirstTrailing:
		ce = makeCE(firstTrailingPrimary)
		isBoundary = true
	case posLastTrailing:
		b.fail("LDML forbids tailoring to U+FFFF")
	default:
		b.fail("not a valid special reset position")
	}
	index := b.findOrInsertNodeForRootCE(ce, strength)
	n := b.nodes[index]
	if pos&1 == 0 {
		// [first xyz]
		if !n.before2 && !n.before3 && isBoundary {
			// Script-group boundary primaries are not used by real
			// characters: go to the first node after it.
			if next := n.next; next != 0 {
				index = next
				n = b.nodes[index]
				ce = tempCE(index, strength)
			} else {
				p := uint32(ce >> 32)
				pIndex := b.elems.findPrimary(p)
				p = b.elems.primaryAfter(p, pIndex, b.root.isCompressible(p))
				ce = makeCE(p)
				index = b.findOrInsertNodeForRootCE(ce, bPrimary)
				n = b.nodes[index]
			}
		}
		if n.before2 || n.before3 {
			if n.before2 {
				index = b.nodes[b.nodes[n.next].next].next
				n = b.nodes[index]
			}
			if n.before3 {
				index = b.nodes[b.nodes[n.next].next].next
			}
			ce = tempCE(index, strength)
		}
	} else {
		// [last xyz]: the last node tailored after it at no stronger
		// a level.
		for {
			next := n.next
			if next == 0 {
				break
			}
			nn := b.nodes[next]
			if nn.strength < strength {
				break
			}
			index, n = next, nn
		}
		if n.tailored {
			ce = tempCE(index, strength)
		}
	}
	return ce
}

func isJamoL(c rune) bool { return 0x1100 <= c && c < 0x1113 }
func isJamoV(c rune) bool { return 0x1161 <= c && c < 0x1176 }

func (b *builder) addRelation(strength int, prefix, str, extension []rune) {
	nfdPrefix := nfd(prefix)
	nfdStr := nfd(str)
	if n := len(nfdStr); n >= 2 {
		if c := nfdStr[0]; isJamoL(c) || isJamoV(c) {
			b.fail("contractions starting with conjoining Jamo L or V not supported")
		}
		if c := nfdStr[n-1]; isJamoL(c) || isJamoV(c) && isJamoL(nfdStr[n-2]) {
			b.fail("contractions ending with conjoining Jamo L or L+V not supported")
		}
	}
	if strength != bIdentical {
		index := b.findOrInsertNodeForCEs(strength)
		ce := b.ces[len(b.ces)-1]
		if strength == bPrimary && !isTempCE(ce) && ce>>32 == 0 {
			b.fail("tailoring primary after ignorables not supported")
		}
		if strength == bQuaternary && ce == 0 {
			b.fail("tailoring quaternary after tertiary ignorables not supported")
		}
		index = b.insertTailoredNodeAfter(index, strength)
		ts := ceStrength(ce)
		if strength < ts {
			ts = strength
		}
		b.ces[len(b.ces)-1] = tempCE(index, ts)
	}
	b.setCaseBits(nfdStr)
	n := len(b.ces)
	ces := b.ces
	if len(extension) > 0 {
		ces = b.getCEs(nfd(extension), ces)
		if len(ces) > maxExpansion {
			b.fail("extension string adds too many collation elements (more than 31 total)")
		}
	}
	b.addIfDifferent(nfdPrefix, nfdStr, ces)
	b.ces = ces[:n]
}

func (b *builder) findOrInsertNodeForCEs(strength int) int {
	var ce uint64
	for ; ; b.ces = b.ces[:len(b.ces)-1] {
		if len(b.ces) == 0 {
			b.ces = append(b.ces, 0)
			ce = 0
			break
		}
		ce = b.ces[len(b.ces)-1]
		if ceStrength(ce) <= strength {
			break
		}
	}
	if isTempCE(ce) {
		return tempIndex(ce)
	}
	if ce>>56 == unassignedImplicitByte {
		b.fail("tailoring relative to an unassigned code point not supported")
	}
	return b.findOrInsertNodeForRootCE(ce, strength)
}

func (b *builder) findOrInsertNodeForRootCE(ce uint64, strength int) int {
	index := b.findOrInsertNodeForPrimary(uint32(ce >> 32))
	if strength >= bSecondary {
		lower := uint32(ce)
		index = b.findOrInsertWeakNode(index, lower>>16, bSecondary)
		if strength >= bTertiary {
			index = b.findOrInsertWeakNode(index, lower&onlyTertiaryMask, bTertiary)
		}
	}
	return index
}

func (b *builder) findOrInsertNodeForPrimary(p uint32) int {
	i := sort.Search(len(b.rootPrimaryIndexes), func(i int) bool {
		return b.nodes[b.rootPrimaryIndexes[i]].weight >= p
	})
	if i < len(b.rootPrimaryIndexes) && b.nodes[b.rootPrimaryIndexes[i]].weight == p {
		return b.rootPrimaryIndexes[i]
	}
	index := len(b.nodes)
	b.nodes = append(b.nodes, node{weight: p})
	b.rootPrimaryIndexes = append(b.rootPrimaryIndexes, 0)
	copy(b.rootPrimaryIndexes[i+1:], b.rootPrimaryIndexes[i:])
	b.rootPrimaryIndexes[i] = index
	return index
}

func (b *builder) findOrInsertWeakNode(index int, w16 uint32, level int) int {
	if w16 == commonWeight16 {
		return b.findCommonNode(index, level)
	}
	n := b.nodes[index]
	if w16 != 0 && w16 < commonWeight16 {
		has := n.before2
		if level == bTertiary {
			has = n.before3
		}
		if !has {
			// The parent's implied common weight becomes explicit.
			common := node{weight: commonWeight16, strength: level}
			if level == bSecondary {
				common.before3 = n.before3
				b.nodes[index].before3 = false
				b.nodes[index].before2 = true
			} else {
				b.nodes[index].before3 = true
			}
			next := n.next
			index = b.insertNodeBetween(index, next, node{weight: w16, strength: level})
			b.insertNodeBetween(index, next, common)
			return index
		}
	}
	// Find the root node for this weight, or the place to insert it:
	// before the next stronger node, or the next root node with the
	// same strength and a larger weight.
	var next int
	for {
		next = n.next
		if next == 0 {
			break
		}
		n = b.nodes[next]
		if n.strength <= level {
			if n.strength < level {
				break
			}
			if !n.tailored {
				if n.weight == w16 {
					return next
				}
				if n.weight > w16 {
					break
				}
			}
		}
		index = next
	}
	return b.insertNodeBetween(index, next, node{weight: w16, strength: level})
}

func (b *builder) insertTailoredNodeAfter(index, strength int) int {
	if strength >= bSecondary {
		index = b.findCommonNode(index, bSecondary)
		if strength >= bTertiary {
			index = b.findCommonNode(index, bTertiary)
		}
	}
	n := b.nodes[index]
	var next int
	for {
		next = n.next
		if next == 0 {
			break
		}
		n = b.nodes[next]
		if n.strength <= strength {
			break
		}
		index = next
	}
	return b.insertNodeBetween(index, next, node{tailored: true, strength: strength})
}

func (b *builder) insertNodeBetween(index, next int, n node) int {
	if len(b.nodes) >= 1<<20 {
		b.fail("too many tailoring nodes")
	}
	newIndex := len(b.nodes)
	n.prev, n.next = index, next
	b.nodes = append(b.nodes, n)
	b.nodes[index].next = newIndex
	if next != 0 {
		b.nodes[next].prev = newIndex
	}
	return newIndex
}

func (b *builder) findCommonNode(index, strength int) int {
	n := b.nodes[index]
	if n.strength >= strength {
		return index
	}
	if strength == bSecondary && !n.before2 || strength == bTertiary && !n.before3 {
		return index
	}
	index = n.next
	n = b.nodes[index]
	for {
		index = n.next
		n = b.nodes[index]
		if !(n.tailored || n.strength > strength || n.weight < commonWeight16) {
			return index
		}
	}
}

func (b *builder) setCaseBits(nfdStr []rune) {
	numTailored := 0
	for _, ce := range b.ces {
		if ceStrength(ce) == bPrimary {
			numTailored++
		}
	}
	var cases uint64
	if numTailored > 0 {
		it := iter{t: &table{root: b.root}}
		it.appendCEs(nfdStr, 0)
		var lastCase uint32
		numBase := 0
		for _, ce := range it.ces {
			if ce>>32 == 0 {
				continue
			}
			numBase++
			c := uint32(ce) >> 14 & 3
			if numBase < numTailored {
				cases |= uint64(c) << ((numBase - 1) * 2)
			} else if numBase == numTailored {
				lastCase = c
			} else if c != lastCase {
				lastCase = 1
				break
			}
		}
		if numBase >= numTailored {
			cases |= uint64(lastCase) << ((numTailored - 1) * 2)
		}
	}
	for i, ce := range b.ces {
		ce &^= caseMask
		switch ceStrength(ce) {
		case bPrimary:
			ce |= (cases & 3) << 14
			cases >>= 2
		case bTertiary:
			ce |= 0x8000
		}
		b.ces[i] = ce
	}
}

// addIfDifferent maps prefix|s to ces unless they already map to them
// (a needless contraction could hide others).
func (b *builder) addIfDifferent(prefix, s []rune, ces []uint64) {
	it := iter{t: b.t}
	it.appendCEs(append(append([]rune(nil), prefix...), s...), len(prefix))
	if !slices.Equal(it.ces, ces) {
		b.add(prefix, s, ces)
	}
}

// add maps prefix|s to ces (ICU's CollationDataBuilder::addCE32). The
// first tailoring of a character copies the root's contextual mappings
// for it, when either the root or the new mapping has context.
func (b *builder) add(prefix, s []rune, ces []uint64) {
	ces = append([]uint64(nil), ces...)
	c := s[0]
	hasContext := len(prefix) > 0 || len(s) > 1
	m := b.t.m[c]
	if m == nil {
		m = &mapping{}
		if rm := b.root.m[c]; rm != nil {
			m.ces = rm.ces
			if hasContext || len(rm.ctx) > 0 {
				m.ctx = append([]context(nil), rm.ctx...)
			}
		}
		b.t.m[c] = m
	}
	m.groups = nil
	if !hasContext {
		m.ces = ces
		return
	}
	nc := context{prefix: prefix, suffix: s[1:], ces: ces}
	for i := range m.ctx {
		if equalRunes(m.ctx[i].prefix, prefix) && equalRunes(m.ctx[i].suffix, nc.suffix) {
			m.ctx[i].ces = ces
			return
		}
	}
	m.ctx = append(m.ctx, nc)
	sortContexts(m.ctx)
}

func (b *builder) suppressContractions(cps []rune) {
	for _, c := range cps {
		m := b.t.m[c]
		if m == nil {
			rm := b.root.m[c]
			if rm == nil || len(rm.ctx) == 0 {
				continue
			}
			b.t.m[c] = &mapping{ces: rm.ces}
			continue
		}
		m.ctx = nil
		m.groups = nil
	}
}

// makeTailoredCEs gives every tailored node its CE.
func (b *builder) makeTailoredCEs() {
	var primaries, secondaries, tertiaries weightAllocator
	for _, ri := range b.rootPrimaryIndexes {
		i := ri
		n := b.nodes[i]
		p := n.weight
		var s, t, q uint32
		if p != 0 {
			s, t = commonWeight16, commonWeight16
		}
		pTailored, sTailored, tTailored := false, false, false
		pIndex := 0
		if p != 0 {
			pIndex = b.elems.findPrimary(p)
		}
		next := n.next
		for next != 0 {
			i = next
			n = b.nodes[i]
			next = n.next
			switch n.strength {
			case bQuaternary:
				if q == 3 {
					b.fail("quaternary tailoring gap too small")
				}
				q++
				goto set
			case bTertiary:
				if n.tailored {
					if !tTailored {
						count := b.countTailoredNodes(next, bTertiary) + 1
						var limit uint32
						switch {
						case t == 0:
							t = b.elems.tertiaryBoundary() - 0x100
							limit = b.elems.firstTertiaryCE() & onlyTertiaryMask
						case !pTailored && !sTailored:
							limit = b.elems.tertiaryAfter(pIndex, s, t)
						case t == beforeWeight16:
							limit = commonWeight16
						default:
							limit = b.elems.tertiaryBoundary()
						}
						tertiaries.initForTertiary()
						if !tertiaries.allocWeights(t, limit, count) {
							b.fail("tertiary tailoring gap too small")
						}
						tTailored = true
					}
					t = tertiaries.nextWeight()
				} else {
					t = n.weight
					tTailored = false
				}
			default:
				if n.strength == bSecondary {
					if n.tailored {
						if !sTailored {
							count := b.countTailoredNodes(next, bSecondary) + 1
							var limit uint32
							switch {
							case s == 0:
								s = b.elems.secondaryBoundary() - 0x100
								limit = b.elems.firstSecondaryCE() >> 16
							case !pTailored:
								limit = b.elems.secondaryAfter(pIndex, s)
							case s == beforeWeight16:
								limit = commonWeight16
							default:
								limit = b.elems.secondaryBoundary()
							}
							if s == commonWeight16 {
								s = b.elems.lastCommonSecondary()
							}
							secondaries.initForSecondary()
							if !secondaries.allocWeights(s, limit, count) {
								b.fail("secondary tailoring gap too small")
							}
							sTailored = true
						}
						s = secondaries.nextWeight()
					} else {
						s = n.weight
						sTailored = false
					}
				} else {
					if !pTailored {
						count := b.countTailoredNodes(next, bPrimary) + 1
						compressible := b.root.isCompressible(p)
						limit := b.elems.primaryAfter(p, pIndex, compressible)
						primaries.initForPrimary(compressible)
						if !primaries.allocWeights(p, limit, count) {
							b.fail("primary tailoring gap too small")
						}
						pTailored = true
					}
					p = primaries.nextWeight()
					s = commonWeight16
					sTailored = false
				}
				if s == 0 {
					t = 0
				} else {
					t = commonWeight16
				}
				tTailored = false
			}
			q = 0
		set:
			if n.tailored {
				b.nodes[i].ce = makeCE4(p, s, t, int(q))
			}
		}
	}
}

func (b *builder) countTailoredNodes(i, strength int) int {
	count := 0
	for i != 0 {
		n := b.nodes[i]
		if n.strength < strength {
			break
		}
		if n.strength == strength {
			if !n.tailored {
				break
			}
			count++
		}
		i = n.next
	}
	return count
}

// finalize replaces the temporary CEs in the tailored mappings and
// builds their context groups.
func (b *builder) finalize() {
	fix := func(ces []uint64) []uint64 {
		var out []uint64
		for i, ce := range ces {
			if isTempCE(ce) {
				if out == nil {
					out = append([]uint64(nil), ces...)
				}
				out[i] = b.nodes[tempIndex(ce)].ce | ce&caseMask
			}
		}
		if out == nil {
			return ces
		}
		return out
	}
	for c, m := range b.t.m {
		m.ces = fix(m.ces)
		for i := range m.ctx {
			m.ctx[i].ces = fix(m.ctx[i].ces)
		}
		m.groups = nil
		m.contextGroups(c, b.root)
	}
}

var errNoRules = errors.New("collate: no rules")
