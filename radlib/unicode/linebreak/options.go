package linebreak

import (
	"git.radon.win/radon/radgo/radlib/internal/sarun"
	"git.radon.win/radon/radgo/radlib/internal/utf8g"
)

// Dictionary finds word boundaries inside a run of complex-context text
// (Line_Break class SA: Thai, Lao, Khmer, Myanmar and similar scripts),
// which UAX #14 leaves to the implementation. A Dictionary must be safe
// for concurrent use.
//
// Experimental: new in 0.3.
type Dictionary interface {
	// WordBreaks appends to dst the indexes into run (counted in runes)
	// where a new word starts, excluding 0 and len(run), in increasing
	// order, and returns dst. run is one run of SA characters with the
	// combining marks attached to them, at most 1024 runes long (longer
	// runs are passed in overlapping pieces). A run starts with an SA
	// mark only when the mark has nothing to attach to (at the start of
	// the text or after a space), and a piece of a long run may start
	// with marks when the run holds hundreds of them. WordBreaks must not
	// keep run or modify it. A Dictionary that does not know the script
	// appends nothing.
	//
	// The breaker does not trust the result: it ignores indexes out of
	// range or not increasing, and indexes before a combining mark or
	// ZWJ or just after a ZWJ, so a faulty Dictionary cannot split a
	// character from its marks.
	WordBreaks(dst []int, run []rune) []int
}

// Options adjusts line breaking. A nil *Options means all defaults, the
// behaviour of [Segments], [Breaks] and [NewBreaker].
//
// Experimental: new in 0.3.
type Options struct {
	// Dictionary, if not nil, adds break opportunities inside runs of
	// SA characters at the word boundaries it reports. Breaks at the
	// edges of a run, and all other breaks, are unchanged, so the
	// result is always a superset of the breaks without a Dictionary.
	// Nil means none: SA characters are treated as AL (or CM for marks),
	// as UAX #14's default rule LB1 says.
	// git.radon.win/radon/radgo/radlib/unicode/linebreak/dict has a
	// Dictionary for Thai, Lao, Khmer and Myanmar.
	Dictionary Dictionary
}

func markClass(c uint8) bool { return c == clCM || c == clZWJ }

// saStart reports whether u, coming after the unit prev, can start an SA
// run: an SA character that is not a mark, or an SA mark that does not
// attach to prev (at the start of the text, after a space or a hard
// break: LB10 treats it as AL). An SA mark after other text attaches to
// that text (LB9) and is not part of the run.
func saStart(u unit, prev uint8) bool {
	if u.flags&flagSA == 0 {
		return false
	}
	return !markClass(u.cl) || prev == clSOT || hard(prev) || prev == clSP || prev == clZW
}

// isMark reports whether r is a combining mark or ZWJ to line breaking.
func isMark(r rune) bool { return markClass(lookup(r).cl) }

// startRun reads the SA run (or the rest of a cut one) starting at byte
// offset start, at most sarun.MaxWindow runes, and asks b.dict for its word
// breaks.
func startRun[T Text](b *Breaker[T], start int) {
	s := b.s
	if b.sa == nil {
		b.sa = sarun.New(len(s) - start)
	}
	sa := b.sa
	// A continued run may restart at a mark (when a long stretch of
	// marks has no base to restart at); it belongs to the run.
	marksOK := sa.Cont && start == sa.End
	sa.Reset()
	p, next := start, rune(0)
	for p < len(s) {
		r, n := utf8g.DecodeRune(s[p:])
		u := lookup(r)
		if u.flags&flagSA == 0 && !(markClass(u.cl) && (marksOK || sa.Len() > 0)) {
			break
		}
		if !sa.Add(r, p) {
			next = r
			break
		}
		p += n
	}
	if sa.Len() == 0 {
		sa.End = start
		return
	}
	sa.Split(b.dict, p, next, isMark)
}
