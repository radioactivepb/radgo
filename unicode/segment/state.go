package segment

import "unicode/utf8"

// GraphemeState is what must be remembered of the text so far to tell
// whether the next code point starts a new extended grapheme cluster or
// continues the one before it. It segments text one code point at a time,
// for input that arrives piece by piece (a terminal, a stream decoder)
// where the string functions cannot be used:
//
//	var st segment.GraphemeState
//	for _, r := range text {
//		var boundary bool
//		st, boundary = st.Next(r)
//		// boundary: r starts a new cluster
//	}
//
// The zero value is the start of text. A GraphemeState is a small value:
// copy it, store it, compare it with ==. Its bit layout is unspecified
// and may change with [UnicodeVersion]: only the zero value,
// [GraphemePlain] and values returned by Next are meaningful, so do not
// build, inspect or persist other values. Fed the code points of a string
// in order, Next reports a boundary before exactly the code points at
// which [FirstGrapheme] and [Graphemes] start a cluster, for every rule
// (GB3 to GB13, GB9c conjuncts, GB11 emoji ZWJ sequences, GB12 and GB13
// regional indicator pairs) and the same [UnicodeVersion].
type GraphemeState uint32

// The bits of a GraphemeState.
const (
	gsClass   GraphemeState = 0x0F // Grapheme_Cluster_Break of the last code point, plus one; 0 at the start
	gsPict    GraphemeState = 0x10 // the text ends in Extended_Pictographic Extend*
	gsPictZWJ GraphemeState = 0x20 // the text ends in Extended_Pictographic Extend* ZWJ
	gsLinker  GraphemeState = 0x40 // the text ends in InCB=Linker InCB=Extend* (GB9c)
	gsRIOdd   GraphemeState = 0x80 // the text ends in an odd number of regional indicators
)

// GraphemePlain is the state after an ordinary code point such as an
// ASCII letter, digit or punctuation mark: one that only an Extend,
// ZWJ or SpacingMark code point continues. From GraphemePlain, Next
// reports a boundary before every code point of Grapheme_Cluster_Break
// Other. In particular, for every printable ASCII r (U+0020 to U+007E),
// GraphemePlain.Next(r) returns (GraphemePlain, true), so a caller can
// skip Next for a run of printable ASCII while the state is
// GraphemePlain.
const GraphemePlain = GraphemeState(gOther + 1)

// Next takes the next code point of the text. It returns the state after
// r and whether a grapheme cluster boundary lies before r; false means r
// belongs to the cluster of the code point before it. The first code
// point after the zero state always reports a boundary.
//
// A value that is not a valid code point (a surrogate, a negative value
// or one past U+10FFFF) is taken as U+FFFD, as the string functions take
// a byte of invalid UTF-8.
func (s GraphemeState) Next(r rune) (next GraphemeState, boundary bool) {
	if !utf8.ValidRune(r) {
		r = utf8.RuneError
	}
	return s.next(graphemeTable.Lookup(r))
}

// next is Next given the graphemeTable value of the code point.
func (s GraphemeState) next(v uint8) (next GraphemeState, boundary bool) {
	cur := v & 0xF
	pict := v&gExtPict != 0
	incb := v >> 5

	// What the code point leaves for the one after it.
	next = GraphemeState(cur + 1)
	switch {
	case pict:
		next |= gsPict
	case cur == gExtend:
		next |= s & gsPict
	case cur == gZWJ && s&gsPict != 0:
		next |= gsPictZWJ
	}
	switch {
	case incb == incbLinker:
		next |= gsLinker
	case incb == incbExtend:
		next |= s & gsLinker
	}
	if cur == gRI && s&gsRIOdd == 0 {
		next |= gsRIOdd
	}

	if s&gsClass == 0 {
		return next, true // GB1
	}
	prev := uint8(s&gsClass) - 1
	switch {
	case prev == gCR && cur == gLF: // GB3
		return next, false
	case prev == gCR || prev == gLF || prev == gControl, // GB4
		cur == gCR || cur == gLF || cur == gControl: // GB5
		return next, true
	case prev == gL && (cur == gL || cur == gV || cur == gLV || cur == gLVT), // GB6
		(prev == gLV || prev == gV) && (cur == gV || cur == gT),                  // GB7
		(prev == gLVT || prev == gT) && cur == gT,                                // GB8
		cur == gExtend || cur == gZWJ || cur == gSpacingMark || prev == gPrepend, // GB9, GB9a, GB9b
		s&gsLinker != 0 && incb == incbConsonant,                                 // GB9c
		s&gsPictZWJ != 0 && pict,                                                 // GB11
		s&gsRIOdd != 0 && cur == gRI:                                             // GB12, GB13
		return next, false
	}
	return next, true // GB999
}
