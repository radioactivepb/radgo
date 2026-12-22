// Package segment finds grapheme cluster, word and sentence boundaries in
// UTF-8 text, following UAX #29 (Unicode Text Segmentation).
//
// Use it whenever "a character" should mean what a user sees, not a byte
// or a rune: moving a cursor, deleting with backspace, truncating with an
// ellipsis, counting characters for a limit, selecting a word on double
// click, or splitting text into sentences. A grapheme cluster is one
// user-perceived character, such as "e" plus a combining accent, a flag
// made of two regional indicators, or an emoji ZWJ sequence; it may be many
// code points and many bytes.
//
// Do not use it to find where lines may wrap: that is
// [git.radon.win/radon/radgo/radlib/unicode/linebreak]. For the display width
// of a cluster in terminal columns use
// [git.radon.win/radon/radgo/radlib/unicode/width]. Word segments here are
// the Unicode default rules: Thai, Lao, Khmer, Myanmar, Chinese and
// Japanese text is not split into words; each ideograph, and each Thai
// character with its marks, is its own segment. [WordsOptions] takes a
// dictionary for Thai, Lao, Khmer and Myanmar words, such as the one of
// [git.radon.win/radon/radgo/radlib/unicode/linebreak/dict].
//
// # Quick start
//
//	s := "e\u0301!" // e + combining acute accent, then "!"
//	fmt.Println(len(s), segment.GraphemeCount(s)) // 4 bytes, 2 graphemes
//	for g := range segment.Graphemes(s) {
//		fmt.Printf("%q\n", g) // "é", then "!"
//	}
//	for w := range segment.Words("Don't stop, 3.14!") {
//		if segment.IsWordLike(w) {
//			fmt.Println(w) // Don't, stop, 3.14
//		}
//	}
//
// # Units and ownership
//
// Every function accepts a string or a byte slice ([Text]). The First*
// functions return the byte length of the first segment (0 only for empty
// input; at least one code point otherwise); the iterator functions yield
// successive segments as subslices of the input, which alias a []byte
// input rather than copy it. Segments are never empty and concatenated they
// give the input exactly. Invalid UTF-8 is not an error: each invalid byte
// counts as one code point of class Other. It starts its own grapheme
// cluster, but combining marks after it still attach to it (rule GB9), so
// "a\xff\u0301b" is the clusters "a", "\xff\u0301" and "b".
//
// To step backwards (for backspace), segment from a known boundary, such as
// the start of the line, and keep the last cluster before the cursor.
//
// # One code point at a time
//
// When text arrives a code point at a time (a terminal, a stream) keep a
// [GraphemeState] and call its Next method for each code point; it
// reports the same boundaries as the string functions.
//
// # Concurrency
//
// All functions are pure and safe for concurrent use. Time is linear in the
// length of the input.
//
// # Conformance
//
// The tables are built from Unicode [UnicodeVersion] (gen.go). The tests run
// GraphemeBreakTest.txt (853 cases), WordBreakTest.txt (1,944) and
// SentenceBreakTest.txt (512) of that version with no failures. Grapheme
// clusters are the extended clusters (with rule GB9c for Indic conjuncts).
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package segment

import (
	"iter"
	"unicode"

	"git.radon.win/radon/radgo/radlib/internal/utf8g"
)

// Text is the input type of the functions here: a string or a byte slice
// holding UTF-8 text (any type whose underlying type is string or []byte).
type Text = utf8g.Text

// Grapheme_Cluster_Break values.
const (
	gOther = iota
	gCR
	gLF
	gControl
	gExtend
	gZWJ
	gRI
	gPrepend
	gSpacingMark
	gL
	gV
	gT
	gLV
	gLVT
)

const (
	gExtPict = 1 << 4

	incbNone      = 0
	incbLinker    = 1
	incbConsonant = 2
	incbExtend    = 3
)

// IsExtendedPictographic reports whether r has the Extended_Pictographic
// property (emoji and similar symbols, including unassigned code points
// reserved for future emoji), as used by grapheme rule GB11.
func IsExtendedPictographic(r rune) bool { return graphemeTable.Lookup(r)&gExtPict != 0 }

// FirstGrapheme returns the length in bytes of the first extended grapheme
// cluster in s, or 0 if s is empty. "\r\n" is one cluster.
func FirstGrapheme[T Text](s T) int {
	r, n := utf8g.DecodeRune(s)
	if n == 0 {
		return 0
	}
	v := graphemeTable.Lookup(r)
	prev := v & 0xF
	// emoji: 0 none, 1 ExtPict Extend*, 2 ExtPict Extend* ZWJ
	emoji := 0
	if v&gExtPict != 0 {
		emoji = 1
	}
	// incb: 1 after InCB=Linker InCB=Extend* (rule GB9c from Unicode 18:
	// Linker Extend* × Consonant), else 0.
	incb := 0
	if v>>5 == incbLinker {
		incb = 1
	}
	ri := 0
	if prev == gRI {
		ri = 1
	}
	pos := n
	for pos < len(s) {
		r, n = utf8g.DecodeRune(s[pos:])
		v = graphemeTable.Lookup(r)
		cur := v & 0xF
		c := v >> 5
		brk := true
		switch {
		case prev == gCR && cur == gLF: // GB3
			brk = false
		case prev == gCR || prev == gLF || prev == gControl: // GB4
		case cur == gCR || cur == gLF || cur == gControl: // GB5
		case prev == gL && (cur == gL || cur == gV || cur == gLV || cur == gLVT): // GB6
			brk = false
		case (prev == gLV || prev == gV) && (cur == gV || cur == gT): // GB7
			brk = false
		case (prev == gLVT || prev == gT) && cur == gT: // GB8
			brk = false
		case cur == gExtend || cur == gZWJ || cur == gSpacingMark || prev == gPrepend: // GB9, GB9a, GB9b
			brk = false
		case incb == 1 && c == incbConsonant: // GB9c
			brk = false
		case prev == gZWJ && emoji == 2 && v&gExtPict != 0: // GB11
			brk = false
		case prev == gRI && cur == gRI && ri%2 == 1: // GB12, GB13
			brk = false
		}
		if brk {
			return pos
		}
		// Update state.
		switch {
		case v&gExtPict != 0:
			emoji = 1
		case cur == gExtend && emoji == 1:
		case cur == gZWJ && emoji == 1:
			emoji = 2
		default:
			emoji = 0
		}
		switch {
		case c == incbLinker:
			incb = 1
		case c == incbExtend && incb == 1:
		default:
			incb = 0
		}
		if cur == gRI {
			ri++
		} else {
			ri = 0
		}
		prev = cur
		pos += n
	}
	return pos
}

// Word_Break values.
const (
	wOther = iota
	wCR
	wLF
	wNewline
	wExtend
	wZWJ
	wRI
	wFormat
	wKatakana
	wHebrewLetter
	wALetter
	wSingleQuote
	wDoubleQuote
	wMidNumLet
	wMidLetter
	wMidNum
	wNumeric
	wExtendNumLet
	wWSegSpace
	wSA          // Other to UAX #29, with Line_Break SA (Thai, Lao, ...)
	wNone = 0xFF // start or end of text
)

func ignorableW(p uint8) bool { return p == wExtend || p == wFormat || p == wZWJ }
func ahLetter(p uint8) bool   { return p == wALetter || p == wHebrewLetter }
func midNumLetQ(p uint8) bool {
	return p == wMidNumLet || p == wSingleQuote
}

// nextWordProp returns the Word_Break value of the first rune at or after
// pos that is not Extend, Format or ZWJ, or wNone at the end of s.
func nextWordProp[T Text](s T, pos int) uint8 {
	for pos < len(s) {
		r, n := utf8g.DecodeRune(s[pos:])
		p := wordTable.Lookup(r)
		if !ignorableW(p) {
			return p
		}
		pos += n
	}
	return wNone
}

// FirstWord returns the length in bytes of the first word segment in s, or
// 0 if s is empty. Word segments include runs of spaces and punctuation;
// use [IsWordLike] on a segment to keep only words. Rule WB3d keeps a run
// of spaces (Word_Break WSegSpace, not tabs) together as one segment.
func FirstWord[T Text](s T) int {
	r, n := utf8g.DecodeRune(s)
	if n == 0 {
		return 0
	}
	raw := wordTable.Lookup(r) // previous rune, raw
	eff := raw                 // previous rune after WB4
	effPrev := uint8(wNone)    // the one before eff
	ri := 0
	if raw == wRI {
		ri = 1
	}
	pos := n
	for pos < len(s) {
		r, n = utf8g.DecodeRune(s[pos:])
		cur := wordTable.Lookup(r)
		brk := true
		switch {
		case raw == wCR && cur == wLF: // WB3
			brk = false
		case raw == wNewline || raw == wCR || raw == wLF: // WB3a
		case cur == wNewline || cur == wCR || cur == wLF: // WB3b
		case raw == wZWJ && graphemeTable.Lookup(r)&gExtPict != 0: // WB3c
			brk = false
		case raw == wWSegSpace && cur == wWSegSpace: // WB3d
			brk = false
		case ignorableW(cur): // WB4
			brk = false
		case ahLetter(eff) && ahLetter(cur): // WB5
			brk = false
		case ahLetter(eff) && (cur == wMidLetter || midNumLetQ(cur)) && ahLetter(nextWordProp(s, pos+n)): // WB6
			brk = false
		case ahLetter(effPrev) && (eff == wMidLetter || midNumLetQ(eff)) && ahLetter(cur): // WB7
			brk = false
		case eff == wHebrewLetter && cur == wSingleQuote: // WB7a
			brk = false
		case eff == wHebrewLetter && cur == wDoubleQuote && nextWordProp(s, pos+n) == wHebrewLetter: // WB7b
			brk = false
		case effPrev == wHebrewLetter && eff == wDoubleQuote && cur == wHebrewLetter: // WB7c
			brk = false
		case eff == wNumeric && cur == wNumeric: // WB8
			brk = false
		case ahLetter(eff) && cur == wNumeric: // WB9
			brk = false
		case eff == wNumeric && ahLetter(cur): // WB10
			brk = false
		case effPrev == wNumeric && (eff == wMidNum || midNumLetQ(eff)) && cur == wNumeric: // WB11
			brk = false
		case eff == wNumeric && (cur == wMidNum || midNumLetQ(cur)) && nextWordProp(s, pos+n) == wNumeric: // WB12
			brk = false
		case eff == wKatakana && cur == wKatakana: // WB13
			brk = false
		case (ahLetter(eff) || eff == wNumeric || eff == wKatakana || eff == wExtendNumLet) && cur == wExtendNumLet: // WB13a
			brk = false
		case eff == wExtendNumLet && (ahLetter(cur) || cur == wNumeric || cur == wKatakana): // WB13b
			brk = false
		case eff == wRI && cur == wRI && ri%2 == 1: // WB15, WB16
			brk = false
		}
		if brk {
			return pos
		}
		// WB4: X (Extend | Format | ZWJ)* -> X, except after sot or a newline.
		if !ignorableW(cur) || eff == wCR || eff == wLF || eff == wNewline {
			effPrev, eff = eff, cur
			if cur == wRI {
				ri++
			} else {
				ri = 0
			}
		}
		raw = cur
		pos += n
	}
	return pos
}

// IsWordLike reports whether a word segment contains a letter, digit,
// ideograph or other word character, as opposed to only spaces, symbols
// and punctuation. It accepts any text, not only a segment from [Words]:
// it reports whether any code point has Word_Break ALetter, Hebrew_Letter,
// Numeric, Katakana or ExtendNumLet ("_"), or is a letter or number by
// Go's [unicode.IsLetter] / [unicode.IsNumber] (which covers ideographs,
// Hiragana and Thai). Empty input gives false.
func IsWordLike[T Text](seg T) bool {
	for i := 0; i < len(seg); {
		r, n := utf8g.DecodeRune(seg[i:])
		switch wordTable.Lookup(r) {
		case wALetter, wHebrewLetter, wNumeric, wKatakana, wExtendNumLet:
			return true
		case wOther, wSA:
			if isIdeographicOrLetter(r) {
				return true
			}
		}
		i += n
	}
	return false
}

// Sentence_Break values.
const (
	sOther = iota
	sCR
	sLF
	sExtend
	sSep
	sFormat
	sSp
	sLower
	sUpper
	sOLetter
	sNumeric
	sATerm
	sSContinue
	sSTerm
	sClose
	sNone = 0xFF
)

func paraSep(p uint8) bool { return p == sSep || p == sCR || p == sLF }
func saTerm(p uint8) bool  { return p == sATerm || p == sSTerm }

// FirstSentence returns the length in bytes of the first sentence in s, or
// 0 if s is empty. A sentence includes the spaces after its terminator and
// any paragraph separator that ends it.
func FirstSentence[T Text](s T) int {
	r, n := utf8g.DecodeRune(s)
	if n == 0 {
		return 0
	}
	raw := sentenceTable.Lookup(r)
	eff := raw
	effPrev := uint8(sNone)
	// term context: termType is ATerm/STerm or sNone; phase 0 just after
	// the terminator, 1 in Close*, 2 in Sp*.
	termType, phase := uint8(sNone), 0
	// SB8's lookahead result, reused while pos has not passed the code
	// point that decided it (without this, ". " followed by many Close or
	// Sp scans the rest of the text at every position).
	lowerUntil, lowerVal := -1, false
	if saTerm(eff) {
		termType = eff
	}
	pos := n
	for pos < len(s) {
		r, n = utf8g.DecodeRune(s[pos:])
		cur := sentenceTable.Lookup(r)
		brk := true
		switch {
		case raw == sCR && cur == sLF: // SB3
			brk = false
		case paraSep(raw): // SB4
		case cur == sExtend || cur == sFormat: // SB5
			brk = false
		case eff == sATerm && cur == sNumeric: // SB6
			brk = false
		case (effPrev == sUpper || effPrev == sLower) && eff == sATerm && cur == sUpper: // SB7
			brk = false
		case termType == sATerm && func() bool {
			if pos > lowerUntil {
				lowerUntil, lowerVal = lowerFollows(s, pos)
			}
			return lowerVal
		}(): // SB8
			brk = false
		case termType != sNone && (cur == sSContinue || saTerm(cur)): // SB8a
			brk = false
		case termType != sNone && phase <= 1 && (cur == sClose || cur == sSp || paraSep(cur)): // SB9
			brk = false
		case termType != sNone && (cur == sSp || paraSep(cur)): // SB10
			brk = false
		case termType != sNone: // SB11
		default: // SB998
			brk = false
		}
		if brk {
			return pos
		}
		if !(cur == sExtend || cur == sFormat) || paraSep(eff) {
			effPrev, eff = eff, cur
			switch {
			case saTerm(cur):
				termType, phase = cur, 0
			case termType == sNone:
			case cur == sClose && phase <= 1:
				phase = 1
			case cur == sSp:
				phase = 2
			default:
				termType = sNone
			}
		}
		raw = cur
		pos += n
	}
	return pos
}

// lowerFollows implements the lookahead of SB8: from pos, skip runes that
// are not OLetter, Upper, Lower, ParaSep or SATerm, and report whether the
// first one that is, is Lower. It also returns the byte offset of that rune
// (len(s) if there is none): the answer is the same from any position up
// to it.
func lowerFollows[T Text](s T, pos int) (until int, lower bool) {
	for pos < len(s) {
		r, n := utf8g.DecodeRune(s[pos:])
		switch p := sentenceTable.Lookup(r); {
		case p == sLower:
			return pos, true
		case p == sOLetter || p == sUpper || paraSep(p) || saTerm(p):
			return pos, false
		}
		pos += n
	}
	return len(s), false
}

// Graphemes yields the extended grapheme clusters of s in order, as
// subslices of s. Empty s yields nothing.
func Graphemes[T Text](s T) iter.Seq[T] { return split(s, FirstGrapheme[T]) }

// Words yields the word segments of s in order, as subslices of s,
// including segments of spaces and punctuation (filter them with
// [IsWordLike]). Empty s yields nothing.
func Words[T Text](s T) iter.Seq[T] { return split(s, FirstWord[T]) }

// Sentences yields the sentences of s in order, as subslices of s; see
// [FirstSentence]. Empty s yields nothing.
func Sentences[T Text](s T) iter.Seq[T] { return split(s, FirstSentence[T]) }

func split[T Text](s T, first func(T) int) iter.Seq[T] {
	return func(yield func(T) bool) {
		for len(s) > 0 {
			n := first(s)
			if !yield(s[:n]) {
				return
			}
			s = s[n:]
		}
	}
}

// GraphemeCount returns the number of extended grapheme clusters in s (0
// for empty s), without allocating.
func GraphemeCount[T Text](s T) int {
	c := 0
	for len(s) > 0 {
		s = s[FirstGrapheme(s):]
		c++
	}
	return c
}

func isIdeographicOrLetter(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) }
