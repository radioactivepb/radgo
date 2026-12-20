package markdown

import (
	"math"
	"sort"
)

// A Text's Literal is not always a copy of its source: entities and
// backslash escapes are decoded, Smart punctuation replaces quotes and
// dashes, and mergeText joins several such pieces into one Text. Code
// that splits a Text after the inline phase (markTasks, the GFM
// autolinks) needs the source offset of a Literal offset, so mergeText
// records where each piece came from (radlib-go #212: the autolinks
// used Start plus the Literal offset, which pointed past the end of the
// source after a curly quote and at the wrong bytes after an entity).
//
// Only joined Texts whose pieces are not one verbatim run get a litMap.
// Its pieces are allocated at their exact count and the maps in chunks
// of fixed size, so recording adds at most one litSeg per Text piece
// (bounded by Options.MaxNodes) and no reallocation; a Text finds its
// map through Node.textMap, which fits in padding of the Node struct on
// 64-bit systems.

// litSeg is one piece of a Text's Literal.
type litSeg struct {
	lit        int  // Literal offset where the piece starts
	start, end int  // the piece's source range
	verbatim   bool // its Literal bytes are source bytes from start on
}

// litMap maps offsets in a Text's Literal back to the source.
type litMap struct {
	segs []litSeg
	n    int // length of the Literal segs describe
	// base is the offset in that Literal of the Text's current Literal,
	// which markTasks and the autolinks shorten from the front.
	base int
}

// litChunk is the number of litMaps in one chunk of blockParser.maps.
const litChunk = 1024

// seg describes Text t, whose Literal is one piece, as a litSeg at
// Literal offset lit. The piece is verbatim when its Literal is the
// source from t.Start on, followed in the source by nothing but the
// spaces parseNewline trimmed.
func (p *blockParser) seg(t *Node, lit int) litSeg {
	s := litSeg{lit: lit, start: t.Start, end: t.End}
	if t.Start < 0 || t.End > len(p.src) || t.Start+len(t.Literal) > t.End {
		return s
	}
	if string(p.src[t.Start:t.Start+len(t.Literal)]) != t.Literal {
		return s
	}
	for _, c := range p.src[t.Start+len(t.Literal) : t.End] {
		if c != ' ' {
			return s
		}
	}
	s.verbatim = true
	return s
}

// joinSeg joins s to the piece last before it when both are verbatim and
// adjoin in the source, so a Text joined from plain pieces (emphasis
// delimiters left as text, say) needs no litMap.
func joinSeg(last *litSeg, s litSeg) bool {
	if last.verbatim && s.verbatim && last.end == s.start && s.lit-last.lit == last.end-last.start {
		last.end = s.end
		return true
	}
	return false
}

// appendSeg appends s to segs unless joinSeg joins it to the last piece.
func appendSeg(segs []litSeg, s litSeg) []litSeg {
	if n := len(segs); n > 0 && joinSeg(&segs[n-1], s) {
		return segs
	}
	return append(segs, s)
}

// addLitMap records segs as the litMap of the joined Text t.
func (p *blockParser) addLitMap(t *Node, segs []litSeg) {
	if p.nmaps >= math.MaxInt32 {
		return // past 2^31-1 maps, which no input in memory reaches, t maps as one piece
	}
	if p.nmaps%litChunk == 0 {
		p.maps = append(p.maps, make([]litMap, 0, litChunk))
	}
	c := &p.maps[len(p.maps)-1]
	*c = append(*c, litMap{segs: segs, n: len(t.Literal)})
	p.nmaps++
	t.textMap = int32(p.nmaps)
}

// litMapOf returns the litMap of Text t: the one mergeText recorded, or
// one that maps t as one piece. The latter is shared scratch, valid
// until the next call; t's Literal and Start describe it, so changes to
// its base need not be kept.
func (p *blockParser) litMapOf(t *Node) *litMap {
	if t.textMap > 0 {
		i := int(t.textMap) - 1
		return &p.maps[i/litChunk][i%litChunk]
	}
	p.oneSeg[0] = p.seg(t, 0)
	p.oneMap = litMap{segs: p.oneSeg[:], n: len(t.Literal)}
	return &p.oneMap
}

// src returns the source offset of offset i in the current Literal, as
// the start of what follows i or, when end is set, as the end of what
// precedes it. An offset inside a piece that is not verbatim (an entity,
// an escape, a curly quote) maps to that piece's start or end, so a
// range never splits one. The result is within the pieces' source.
func (m *litMap) src(i int, end bool) int {
	i += m.base
	// The piece holding the byte at i, or for an end the byte before i.
	j := sort.Search(len(m.segs), func(j int) bool {
		if end {
			return m.segs[j].lit >= i
		}
		return m.segs[j].lit > i
	}) - 1
	if j < 0 {
		return m.segs[0].start
	}
	s := m.segs[j]
	litEnd := m.n
	if j+1 < len(m.segs) {
		litEnd = m.segs[j+1].lit
	}
	switch {
	case s.verbatim:
		return min(s.start+i-s.lit, s.end)
	case end || i >= litEnd:
		return s.end
	default:
		return s.start
	}
}
