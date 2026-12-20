package collate

import "git.radon.win/radon/radgo/radlib/unicode/norm"

// table is the mapping data a collator uses: tailored mappings, with the
// root table behind them.
type table struct {
	m    map[rune]*mapping
	root *rootData
}

func (t *table) get(c rune) *mapping {
	if t.m != nil {
		if m := t.m[c]; m != nil {
			return m
		}
	}
	return t.root.m[c]
}

// ctxGroup holds the contextual mappings of one code point that share a
// prefix: the contraction suffixes, and what applies when none matches.
type ctxGroup struct {
	prefix []rune
	def    []uint64  // CEs when no suffix matches, unless fallback is set
	fb     *ctxGroup // ICU's CONTRACT_SINGLE_CP_NO_MATCH: no mapping for prefix|c
	trie   *trieNode // nil without contraction suffixes
	// trailingCCC is set when some suffix ends with a combining mark,
	// which allows discontiguous matches.
	trailingCCC bool
}

type trieNode struct {
	next     map[rune]*trieNode
	ces      []uint64
	hasValue bool
}

func (n *trieNode) child(c rune) *trieNode {
	if n == nil || n.next == nil {
		return nil
	}
	return n.next[c]
}

// contextGroups builds (once) the context groups of a mapping: groups[0] has no
// prefix, the others are sorted by prefix length.
func (m *mapping) contextGroups(c rune, r *rootData) []*ctxGroup {
	if m.groups != nil {
		return m.groups
	}
	def := m.ces
	if def == nil {
		def = []uint64{r.implicitCE(c)}
	}
	head := &ctxGroup{def: def}
	groups := []*ctxGroup{head}
	for i := 0; i < len(m.ctx); {
		j := i
		for j < len(m.ctx) && equalRunes(m.ctx[j].prefix, m.ctx[i].prefix) {
			j++
		}
		var g *ctxGroup
		if len(m.ctx[i].prefix) == 0 {
			g = head
		} else {
			g = &ctxGroup{prefix: m.ctx[i].prefix}
			groups = append(groups, g)
		}
		for k := i; k < j; k++ {
			e := m.ctx[k]
			if len(e.suffix) == 0 {
				g.def = e.ces
				continue
			}
			if g.trie == nil {
				g.trie = &trieNode{}
			}
			n := g.trie
			for _, s := range e.suffix {
				if n.next == nil {
					n.next = map[rune]*trieNode{}
				}
				nn := n.next[s]
				if nn == nil {
					nn = &trieNode{}
					n.next[s] = nn
				}
				n = nn
			}
			n.ces, n.hasValue = e.ces, true
			if norm.CombiningClass(e.suffix[len(e.suffix)-1]) != 0 {
				g.trailingCCC = true
			}
		}
		if g != head && g.def == nil {
			// No prefix|c mapping: fall back to the longest shorter
			// prefix that the text could also match.
			g.fb = head
			for _, h := range groups[1 : len(groups)-1] {
				if len(h.prefix) < len(g.prefix) && hasSuffix(g.prefix, h.prefix) {
					g.fb = h
				}
			}
		}
		i = j
	}
	m.groups = groups
	return groups
}

func equalRunes(a, b []rune) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func hasSuffix(s, suffix []rune) bool {
	return len(s) >= len(suffix) && equalRunes(s[len(s)-len(suffix):], suffix)
}

// iter turns NFD text into collation elements.
type iter struct {
	t       *table
	numeric bool
	ces     []uint64
	text    []rune
}

// appendCEs appends the CEs of text[start:]; text[:start] is visible to
// prefix matching only.
func (it *iter) appendCEs(text []rune, start int) {
	it.text = text
	for i := start; i < len(it.text); {
		i = it.next(i)
	}
}

func (it *iter) next(i int) int {
	text := it.text
	c := text[i]
	r := it.t.root
	if it.numeric {
		if _, ok := r.digits[c]; ok {
			return it.appendNumeric(i)
		}
	}
	m := it.t.get(c)
	if m == nil {
		it.ces = append(it.ces, r.implicitCE(c))
		return i + 1
	}
	if len(m.ctx) == 0 {
		if m.ces == nil {
			it.ces = append(it.ces, r.implicitCE(c))
		} else {
			it.ces = append(it.ces, m.ces...)
		}
		return i + 1
	}
	groups := m.contextGroups(c, r)
	g := groups[0]
	// The longest prefix that precedes c in the text wins.
	for k := len(groups) - 1; k > 0; k-- {
		if hasSuffix(text[:i], groups[k].prefix) {
			g = groups[k]
			break
		}
	}
	return it.matchGroup(g, i)
}

// matchGroup matches the contraction suffixes of g after text[i] and
// appends the CEs; it returns the index after the consumed text. This
// follows ICU's CollationIterator::nextCE32FromContraction, including
// UCA's discontiguous matching of combining marks (S2.1.1-S2.1.3).
func (it *iter) matchGroup(g *ctxGroup, i int) int {
	for {
		if g.trie == nil {
			if g.fb != nil {
				g = g.fb
				continue
			}
			it.ces = append(it.ces, g.def...)
			return i + 1
		}
		text := it.text
		ces := g.def // nil when g.fb is set and nothing matched yet
		end := i + 1
		matchNode := g.trie // trie state at the last match
		node := g.trie
		pos := i + 1
		lookAhead, sinceMatch := 1, 1
		if pos < len(text) {
			c := text[pos]
			n := node.child(c)
			for {
				if n != nil && n.hasValue {
					ces, end, matchNode = n.ces, pos+1, n
					if n.next == nil || pos+1 >= len(text) {
						break
					}
					sinceMatch = 1
					node = n
					pos++
					c = text[pos]
				} else if n == nil || pos+1 >= len(text) {
					if g.trailingCCC && (g.fb == nil || sinceMatch < lookAhead) {
						// Back up to after the last match and try a
						// discontiguous contraction from there.
						if end < len(text) && norm.CombiningClass(text[end]) != 0 {
							if nc, nend, ok := it.discontiguous(matchNode, ces, end); ok {
								it.ces = append(it.ces, nc...)
								return nend
							}
						}
					}
					break
				} else {
					node = n
					pos++
					c = text[pos]
					sinceMatch++
				}
				lookAhead++
				n = node.child(c)
			}
		}
		if ces == nil {
			// Nothing matched in a group without a prefix|c mapping.
			g = g.fb
			continue
		}
		it.ces = append(it.ces, ces...)
		return end
	}
}

// discontiguous tries to extend the match ending before text[end] (a
// combining mark that did not match) with later unblocked combining
// marks. On success it appends the contraction's CEs, then rewrites the
// text so that the skipped marks are processed next, and returns the
// index to continue at.
func (it *iter) discontiguous(state *trieNode, ces []uint64, end int) ([]uint64, int, bool) {
	text := it.text
	c := text[end]
	if end+1 >= len(text) {
		return nil, 0, false
	}
	next := text[end+1]
	if norm.CombiningClass(next) == 0 {
		return nil, 0, false
	}
	prevCC := norm.CombiningClass(c)
	skipped := []rune{c}
	var skippedAtMatch []rune
	matched := false
	lastEnd := end
	pos := end + 1
	c = next
	for {
		cc := norm.CombiningClass(c)
		if n := state.child(c); prevCC < cc && n != nil && n.hasValue {
			ces = n.ces
			matched = true
			skippedAtMatch = append(skippedAtMatch[:0], skipped...)
			lastEnd = pos + 1
			if n.next == nil {
				break
			}
			state = n
		} else {
			skipped = append(skipped, c)
			prevCC = cc
		}
		pos++
		if pos >= len(text) {
			break
		}
		c = text[pos]
		if norm.CombiningClass(c) == 0 {
			break
		}
	}
	if !matched {
		return nil, 0, false
	}
	// Continue with the skipped marks, then the text after the last
	// consumed mark.
	nt := make([]rune, 0, len(text)-(lastEnd-end)+len(skippedAtMatch))
	nt = append(nt, text[:end]...)
	nt = append(nt, skippedAtMatch...)
	nt = append(nt, text[lastEnd:]...)
	it.text = nt
	return ces, end, true
}

// appendNumeric collects a run of decimal digits starting at text[i] and
// appends numeric-collation CEs (ICU's CollationIterator::appendNumericCEs).
func (it *iter) appendNumeric(i int) int {
	r := it.t.root
	var digits []byte
	j := i
	for ; j < len(it.text); j++ {
		d, ok := r.digits[it.text[j]]
		if !ok {
			break
		}
		digits = append(digits, byte(d))
	}
	pos := 0
	for {
		for pos < len(digits)-1 && digits[pos] == 0 {
			pos++
		}
		n := len(digits) - pos
		if n > 254 {
			n = 254
		}
		it.appendNumericSegment(digits[pos : pos+n])
		pos += n
		if pos >= len(digits) {
			break
		}
	}
	return j
}

const numericPrimary = 0x10000000 // FractionalUCA: "lead byte for numeric sorting"

func (it *iter) appendNumericSegment(digits []byte) {
	length := len(digits)
	if length <= 7 {
		value := int(digits[0])
		for _, d := range digits[1:] {
			value = value*10 + int(d)
		}
		firstByte, numBytes := 2, 74
		if value < numBytes {
			it.ces = append(it.ces, makeCE(numericPrimary|uint32(firstByte+value)<<16))
			return
		}
		value -= numBytes
		firstByte += numBytes
		numBytes = 40
		if value < numBytes*254 {
			it.ces = append(it.ces, makeCE(numericPrimary|uint32(firstByte+value/254)<<16|uint32(2+value%254)<<8))
			return
		}
		value -= numBytes * 254
		firstByte += numBytes
		numBytes = 16
		if value < numBytes*254*254 {
			p := numericPrimary | uint32(2+value%254)
			value /= 254
			p |= uint32(2+value%254) << 8
			value /= 254
			p |= uint32(firstByte+value%254) << 16
			it.ces = append(it.ces, makeCE(p))
			return
		}
	}
	numPairs := (length + 1) / 2
	p := numericPrimary | uint32(132-4+numPairs)<<16
	for digits[length-1] == 0 && digits[length-2] == 0 {
		length -= 2
	}
	var pair uint32
	var pos int
	if length&1 != 0 {
		pair = uint32(digits[0])
		pos = 1
	} else {
		pair = uint32(digits[0])*10 + uint32(digits[1])
		pos = 2
	}
	pair = 11 + 2*pair
	shift := 8
	for pos < length {
		if shift == 0 {
			p |= pair
			it.ces = append(it.ces, makeCE(p))
			p = numericPrimary
			shift = 16
		} else {
			p |= pair << uint(shift)
			shift -= 8
		}
		pair = 11 + 2*(uint32(digits[pos])*10+uint32(digits[pos+1]))
		pos += 2
	}
	p |= (pair - 1) << uint(shift)
	it.ces = append(it.ces, makeCE(p))
}
