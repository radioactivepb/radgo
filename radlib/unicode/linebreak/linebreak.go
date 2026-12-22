// Package linebreak finds line break opportunities in UTF-8 text, following
// UAX #14 (Unicode Line Breaking Algorithm) with its default rules.
//
// A break opportunity is a byte offset where a line may end when text is
// wrapped: after "Hello, " or "world-", but not inside "word" or before a
// closing parenthesis. Use it to wrap paragraphs: measure each segment and
// put as many as fit on a line. It does not measure text or choose where to
// wrap: measure with your font, or with
// [git.radon.win/radon/radgo/radlib/unicode/width] for terminal columns. For
// cursor movement or counting user-perceived characters use
// [git.radon.win/radon/radgo/radlib/unicode/segment] (grapheme clusters, words,
// sentences) instead; a line break opportunity is not a word boundary.
//
// # Quick start
//
//	for seg := range linebreak.Segments("Hello, world-wide web.\nNext") {
//		// seg.Text is "Hello, ", "world-", "wide ", "web.\n", "Next".
//		// seg.Mandatory is true after "\n" and at the end: the line
//		// must end there; elsewhere it may.
//		fmt.Printf("%q %v\n", seg.Text, seg.Mandatory)
//	}
//
// # Units and ownership
//
// All positions are byte offsets into the input (a string or []byte). A
// break offset is always at a code point boundary; offset 0 is never a
// break, and len(s) always is (for non-empty s). Segment texts are
// subslices of the input, not copies: for a []byte input they alias it.
// Invalid UTF-8 is not an error: each invalid byte is one code point
// treated like U+FFFD (class AL).
//
// Trailing spaces stay on the segment before the break ("Hello, " above);
// a renderer usually lets them hang past the right margin.
//
// # Tailoring
//
// Conditional Japanese starters (CJ) are treated as NS, which corresponds
// to CSS line-break: strict. Complex-context scripts (Thai, Lao, Khmer,
// Myanmar and similar) are treated as alphabetic, so they only break at
// spaces and punctuation; a dictionary-based breaker is out of scope.
// To break inside them at word boundaries, pass [Options] with a
// [Dictionary] to [NewBreakerOptions], [SegmentsOptions] or
// [BreaksOptions] (experimental, new in 0.3);
// [git.radon.win/radon/radgo/radlib/unicode/linebreak/dict] has one for
// Thai, Lao, Khmer and Myanmar.
// Nothing else is tailored: there is no hyphenation and no locale option.
//
// # Conformance
//
// The tables are built from Unicode [UnicodeVersion] (gen.go). The tests run
// the full LineBreakTest.txt of that version (19,346 cases) with no
// failures. Breaking is linear in the length of the text.
//
// # Concurrency
//
// [Segments], [Breaks], [Class] and the ...Options functions are safe for
// concurrent use (when the Dictionary is, as it must be). A [Breaker]
// holds scanning state and must be used by one goroutine at a time.
//
// # Status
//
// Stable: inside the compatibility promise (API.md, "Stability and
// experimental packages").
package linebreak

import (
	"iter"

	"git.radon.win/radon/radgo/radlib/internal/sarun"
	"git.radon.win/radon/radgo/radlib/internal/utf8g"
)

// Text is the input type of the functions here: a string or a byte slice
// holding UTF-8 text (any type whose underlying type is string or []byte).
type Text = utf8g.Text

// Line_Break classes, in table order (see gen.go).
const (
	clAL = iota
	clBK
	clCR
	clLF
	clNL
	clSP
	clZW
	clZWJ
	clCM
	clWJ
	clGL
	clBA
	clHH
	clHY
	clBB
	clB2
	clCB
	clCL
	clCP
	clEX
	clIN
	clNS
	clCJ
	clOP
	clQU
	clIS
	clNU
	clPO
	clPR
	clSY
	clID
	clEB
	clEM
	clH2
	clH3
	clJL
	clJV
	clJT
	clHL
	clRI
	clAK
	clAP
	clAS
	clVF
	clVI
	clSOT = 0x3F // start of text, never a table value
)

const (
	flagEA        = 1 << 6
	flagPi        = 1 << 7
	flagPf        = 1 << 8
	flagExtPictCn = 1 << 9
	flagDotted    = 1 << 10
	flagSA        = 1 << 11 // Line_Break SA before LB1 resolution
)

// Class returns the Line_Break property of r as its two- or three-letter
// alias (for example "AL", "NU", "ZWJ"), after the default resolution of
// AI, SG, XX and SA described in rule LB1 (AI, SG and XX become AL; SA
// becomes CM for combining marks and AL otherwise). CJ is reported as
// "CJ", although the breaking rules treat it as NS (see Tailoring in the
// package doc). It is safe for concurrent use.
func Class(r rune) string { return classNames[lbTable.Lookup(r)&0x3F] }

type unit struct {
	cl    uint8
	flags uint16
}

func lookup(r rune) unit {
	v := lbTable.Lookup(r)
	c := uint8(v & 0x3F)
	if c == clCJ {
		c = clNS
	}
	return unit{c, v}
}

func (u unit) ea() bool { return u.flags&flagEA != 0 }
func (u unit) isQU(f uint16) bool {
	return u.cl == clQU && u.flags&f != 0
}
func (u unit) aksara() bool { return u.cl == clAK || u.cl == clAS || u.flags&flagDotted != 0 }
func (u unit) alOrHL() bool { return u.cl == clAL || u.cl == clHL }

func hard(c uint8) bool { return c == clBK || c == clCR || c == clLF || c == clNL }

// state is the context carried from one position to the next.
type state struct {
	prev, prevPrev unit  // effective units after LB9/LB10
	rawPrev        uint8 // class of the previous code point
	zwSp           bool  // ZW SP*
	opSp           bool  // OP SP*
	piSp           bool  // (sot|BK|CR|LF|NL|OP|QU|GL|SP|ZW) QU_Pi SP*
	clSp           bool  // (CL|CP) SP*
	b2Sp           bool  // B2 SP*
	num            uint8 // LB25: 1 in NU (NU|SY|IS)*, 2 after a following CL|CP
	ri             int   // RIs in the current run
}

// peek returns the unit of the first code point at or after pos that is
// not CM or ZWJ, and false at end of text.
func peek[T Text](s T, pos int) (unit, bool) {
	for pos < len(s) {
		r, n := utf8g.DecodeRune(s[pos:])
		u := lookup(r)
		if u.cl != clCM && u.cl != clZWJ {
			return u, true
		}
		pos += n
	}
	return unit{}, false
}

type result int

const (
	noBreak result = iota
	allowBreak
	mustBreak
)

func rules[T Text](st *state, s T, cur unit, next int) result {
	prev, c := st.prev, cur.cl
	raw := st.rawPrev
	switch {
	case raw == clBK: // LB4
		return mustBreak
	case raw == clCR && c == clLF: // LB5
		return noBreak
	case raw == clCR || raw == clLF || raw == clNL:
		return mustBreak
	case hard(c): // LB6
		return noBreak
	case c == clSP || c == clZW: // LB7
		return noBreak
	case st.zwSp: // LB8
		return allowBreak
	case raw == clZWJ: // LB8a
		return noBreak
	}
	if c == clCM || c == clZWJ {
		if !(hard(prev.cl) || prev.cl == clSP || prev.cl == clZW) { // LB9
			return noBreak
		}
		c = clAL // LB10
		cur = unit{clAL, cur.flags}
	}
	pc := prev.cl
	switch {
	case c == clWJ || pc == clWJ: // LB11
		return noBreak
	case pc == clGL: // LB12
		return noBreak
	case c == clGL && pc != clSP && pc != clHY && pc != clHH: // LB12a
		return noBreak
	case c == clCL || c == clCP || c == clEX || c == clSY: // LB13
		return noBreak
	case st.opSp: // LB14
		return noBreak
	case st.piSp: // LB15a
		return noBreak
	}
	if cur.isQU(flagPf) { // LB15b
		u, ok := peek(s, next)
		if !ok {
			return noBreak
		}
		switch u.cl {
		case clSP, clGL, clWJ, clCL, clQU, clCP, clEX, clIS, clSY, clBK, clCR, clLF, clNL, clZW:
			return noBreak
		}
	}
	if c == clIS {
		if pc == clSP { // LB15c
			if u, ok := peek(s, next); ok && u.cl == clNU {
				return allowBreak
			}
		}
		return noBreak // LB15d
	}
	switch {
	case st.clSp && c == clNS: // LB16
		return noBreak
	case st.b2Sp && c == clB2: // LB17
		return noBreak
	case pc == clSP: // LB18
		return allowBreak
	}
	// LB19
	if c == clQU && cur.flags&flagPi == 0 {
		return noBreak
	}
	if pc == clQU && prev.flags&flagPf == 0 {
		return noBreak
	}
	// LB19a
	if c == clQU {
		if !prev.ea() {
			return noBreak
		}
		if u, ok := peek(s, next); !ok || !u.ea() {
			return noBreak
		}
	}
	if pc == clQU {
		if !cur.ea() {
			return noBreak
		}
		if st.prevPrev.cl == clSOT || !st.prevPrev.ea() {
			return noBreak
		}
	}
	switch {
	case c == clCB || pc == clCB: // LB20
		return allowBreak
	case (pc == clHY || pc == clHH) && cur.alOrHL(): // LB20a
		switch st.prevPrev.cl {
		case clSOT, clBK, clCR, clLF, clNL, clSP, clZW, clCB, clGL:
			return noBreak
		}
	}
	switch {
	case c == clBA || c == clHH || c == clHY || c == clNS || pc == clBB: // LB21
		return noBreak
	case st.prevPrev.cl == clHL && (pc == clHY || pc == clHH) && c != clHL: // LB21a
		return noBreak
	case pc == clSY && c == clHL: // LB21b
		return noBreak
	case c == clIN: // LB22
		return noBreak
	case prev.alOrHL() && c == clNU, pc == clNU && cur.alOrHL(): // LB23
		return noBreak
	case pc == clPR && (c == clID || c == clEB || c == clEM), (pc == clID || pc == clEB || pc == clEM) && c == clPO: // LB23a
		return noBreak
	case (pc == clPR || pc == clPO) && cur.alOrHL(), prev.alOrHL() && (c == clPR || c == clPO): // LB24
		return noBreak
	}
	// LB25
	if pc == clPR || pc == clPO {
		if numberAhead(s, cur, next, true) {
			return noBreak
		}
	}
	if pc == clOP || pc == clHY {
		if numberAhead(s, cur, next, false) {
			return noBreak
		}
	}
	switch {
	case pc == clIS && c == clNU:
		return noBreak
	case st.num == 1 && (c == clNU || c == clSY || c == clIS || c == clCL || c == clCP):
		return noBreak
	case st.num >= 1 && (c == clPO || c == clPR):
		return noBreak
	}
	switch {
	case pc == clJL && (c == clJL || c == clJV || c == clH2 || c == clH3): // LB26
		return noBreak
	case (pc == clJV || pc == clH2) && (c == clJV || c == clJT):
		return noBreak
	case (pc == clJT || pc == clH3) && c == clJT:
		return noBreak
	case korean(pc) && c == clPO, pc == clPR && korean(c): // LB27
		return noBreak
	case prev.alOrHL() && cur.alOrHL(): // LB28
		return noBreak
	}
	// LB28a
	switch {
	case pc == clAP && (cur.aksara()):
		return noBreak
	case prev.aksara() && (c == clVF || c == clVI):
		return noBreak
	case st.prevPrev.aksara() && pc == clVI && (c == clAK || cur.flags&flagDotted != 0):
		return noBreak
	case prev.aksara() && cur.aksara():
		if u, ok := peek(s, next); ok && u.cl == clVF {
			return noBreak
		}
	}
	switch {
	case pc == clIS && cur.alOrHL(): // LB29
		return noBreak
	case (prev.alOrHL() || pc == clNU) && c == clOP && !cur.ea(): // LB30
		return noBreak
	case pc == clCP && !prev.ea() && (cur.alOrHL() || c == clNU):
		return noBreak
	case pc == clRI && c == clRI && st.ri%2 == 1: // LB30a
		return noBreak
	case c == clEM && (pc == clEB || prev.flags&flagExtPictCn != 0): // LB30b
		return noBreak
	}
	return allowBreak // LB31
}

func korean(c uint8) bool { return c >= clH2 && c <= clJT }

// numberAhead matches (OP|HY)? IS? NU starting at cur (LB25). The optional
// OP|HY is only allowed when allowOpen is set.
func numberAhead[T Text](s T, cur unit, next int, allowOpen bool) bool {
	u := cur
	pos := next
	advance := func() bool {
		v, n, ok := peekAt(s, pos)
		if !ok {
			return false
		}
		u, pos = v, n
		return true
	}
	if allowOpen && (u.cl == clOP || u.cl == clHY) {
		if !advance() {
			return false
		}
	}
	if u.cl == clIS {
		if !advance() {
			return false
		}
	}
	return u.cl == clNU
}

// peekAt is peek that also returns the offset just past the unit and any
// combining marks attached to it.
func peekAt[T Text](s T, pos int) (unit, int, bool) {
	for pos < len(s) {
		r, n := utf8g.DecodeRune(s[pos:])
		u := lookup(r)
		pos += n
		if u.cl != clCM && u.cl != clZWJ {
			return u, pos, true
		}
	}
	return unit{}, pos, false
}

// advance updates st after cur has been consumed as a new unit (not a
// combining mark attached to the previous unit).
func (st *state) advance(cur unit) {
	c := cur.cl
	p := st.prev.cl
	st.piSp = cur.isQU(flagPi) && (p == clSOT || hard(p) || p == clOP || p == clQU || p == clGL || p == clSP || p == clZW) ||
		c == clSP && st.piSp
	st.zwSp = c == clZW || c == clSP && st.zwSp
	st.opSp = c == clOP || c == clSP && st.opSp
	st.clSp = c == clCL || c == clCP || c == clSP && st.clSp
	st.b2Sp = c == clB2 || c == clSP && st.b2Sp
	switch {
	case c == clNU:
		st.num = 1
	case st.num == 1 && (c == clSY || c == clIS):
	case st.num == 1 && (c == clCL || c == clCP):
		st.num = 2
	default:
		st.num = 0
	}
	if c == clRI {
		st.ri++
	} else {
		st.ri = 0
	}
	st.prevPrev, st.prev = st.prev, cur
}

// Breaker scans text for break opportunities one at a time, carrying
// context across calls so that rules looking before the previous break
// still apply. Use it to stop early (for example after the first line);
// [Segments] and [Breaks] are simpler when you want them all.
//
// A Breaker keeps a reference to its text: for a []byte input do not
// modify the bytes while scanning. It is not safe for concurrent use. The
// zero value is a Breaker over empty text: Next returns -1, false at once.
type Breaker[T Text] struct {
	s    T
	pos  int // next code point to examine
	st   state
	done bool
	dict Dictionary // nil: SA runs follow LB1
	sa   *sarun.Run // scratch for dict, allocated at the first SA run
}

// NewBreaker returns a Breaker positioned at the start of s.
func NewBreaker[T Text](s T) *Breaker[T] {
	return NewBreakerOptions(s, nil)
}

// NewBreakerOptions is [NewBreaker] with options. A nil o is the same as
// NewBreaker.
//
// Experimental: new in 0.3.
func NewBreakerOptions[T Text](s T, o *Options) *Breaker[T] {
	b := &Breaker[T]{s: s}
	if o != nil {
		b.dict = o.Dictionary
	}
	b.st = state{prev: unit{cl: clSOT}, prevPrev: unit{cl: clSOT}, rawPrev: clSOT}
	if len(s) > 0 {
		r, n := utf8g.DecodeRune(s)
		u := lookup(r)
		if b.dict != nil && saStart(u, clSOT) {
			startRun(b, 0)
		}
		b.consume(u)
		b.pos = n
	}
	return b
}

func (b *Breaker[T]) consume(cur unit) {
	p := b.st.prev.cl
	attached := (cur.cl == clCM || cur.cl == clZWJ) && p != clSOT &&
		!(hard(p) || p == clSP || p == clZW)
	if !attached {
		u := cur
		if u.cl == clCM || u.cl == clZWJ {
			u.cl = clAL // LB10
		}
		b.st.advance(u)
	}
	b.st.rawPrev = cur.cl
}

// Next returns the byte offset of the next break opportunity, and whether
// it is mandatory (after a hard line break character: LF, CR not followed
// by LF, NEL, U+2028, U+2029 or another BK; or at the end of the text). A
// break at offset p means a line may end after s[:p]. Offsets strictly
// increase. After the break at len(s) it returns -1, false, and so it does
// at once for empty text.
func (b *Breaker[T]) Next() (pos int, mandatory bool) {
	s := b.s
	if b.done || len(s) == 0 {
		return -1, false
	}
	for b.pos < len(s) {
		pos := b.pos
		r, n := utf8g.DecodeRune(s[pos:])
		cur := lookup(r)
		res := rules(&b.st, s, cur, pos+n)
		if b.dict != nil {
			// A queued dictionary break turns "no break" inside an SA
			// run into an opportunity. It is checked before a new
			// window starts here, which clears the queue.
			// Only a break between two SA units can be queued, so
			// only LB28 (AL × AL) and LB9 are overridden.
			if b.sa != nil && b.sa.At(pos) && res == noBreak && b.st.prev.flags&flagSA != 0 && cur.flags&flagSA != 0 {
				res = allowBreak
			}
			if b.sa == nil || pos >= b.sa.End {
				if (b.sa != nil && b.sa.Cont && pos == b.sa.End) || saStart(cur, b.st.prev.cl) {
					startRun(b, pos)
				}
			}
		}
		b.consume(cur)
		b.pos = pos + n
		if res != noBreak {
			return pos, res == mustBreak
		}
	}
	b.done = true
	return len(s), true
}

// Segment is a run of text ending at a break opportunity, as yielded by
// [Segments].
type Segment[T Text] struct {
	// Text is the segment, a subslice of the input (it aliases a []byte
	// input). It includes trailing spaces and any hard line break
	// characters that end it.
	Text T
	// Mandatory reports that the segment ends with a hard line break or
	// the end of the text, so the line must end here.
	Mandatory bool
}

// Segments yields the line segments of s in order: each ends at a break
// opportunity, including any trailing spaces. Concatenated they give s
// exactly. Empty s yields nothing. Breaking stops when the loop body
// returns early.
func Segments[T Text](s T) iter.Seq[Segment[T]] {
	return SegmentsOptions(s, nil)
}

// SegmentsOptions is [Segments] with options. A nil o is the same as
// Segments.
//
// Experimental: new in 0.3.
func SegmentsOptions[T Text](s T, o *Options) iter.Seq[Segment[T]] {
	return func(yield func(Segment[T]) bool) {
		b := NewBreakerOptions(s, o)
		last := 0
		for {
			p, m := b.Next()
			if p < 0 {
				return
			}
			if !yield(Segment[T]{s[last:p], m}) {
				return
			}
			last = p
		}
	}
}

// Breaks returns the byte offsets of every break opportunity in s, in
// increasing order, ending with len(s) when s is not empty, or nil for
// empty s. The slice is newly allocated.
func Breaks[T Text](s T) []int {
	return BreaksOptions(s, nil)
}

// BreaksOptions is [Breaks] with options. A nil o is the same as Breaks.
//
// Experimental: new in 0.3.
func BreaksOptions[T Text](s T, o *Options) []int {
	var out []int
	b := NewBreakerOptions(s, o)
	for {
		p, _ := b.Next()
		if p < 0 {
			return out
		}
		out = append(out, p)
	}
}
