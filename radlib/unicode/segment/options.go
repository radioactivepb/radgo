package segment

import (
	"iter"

	"git.radon.win/radon/radgo/radlib/internal/sarun"
	"git.radon.win/radon/radgo/radlib/internal/utf8g"
)

// Dictionary finds word boundaries inside a run of complex-context text
// (Line_Break class SA: Thai, Lao, Khmer, Myanmar and similar scripts),
// which UAX #29 leaves to the implementation. It has the method of
// linebreak.Dictionary, so one value serves both packages. A Dictionary
// must be safe for concurrent use.
//
// Experimental: new in 0.4.
type Dictionary interface {
	// WordBreaks appends to dst the indexes into run (counted in runes)
	// where a new word starts, excluding 0 and len(run), in increasing
	// order, and returns dst. run is one run of SA characters with the
	// combining marks attached to them, without format characters (such
	// as U+2060) that stand between them, at most 1024 runes long
	// (longer runs are passed in overlapping pieces). A run starts with
	// a character that is not a mark, but a piece of a long run may
	// start with marks when the run holds hundreds of them. WordBreaks
	// must not keep run or modify it. A Dictionary that does not know
	// the script appends nothing, and the run is one word.
	//
	// The result is not trusted: indexes out of range or not
	// increasing, and indexes inside a grapheme cluster, are ignored, so
	// no Dictionary can split a character. ICU's word lists do: they
	// break some stacked Burmese consonants apart.
	WordBreaks(dst []int, run []rune) []int
}

// Options adjusts word segmentation. A nil *Options means all defaults,
// the behaviour of [Words].
//
// Experimental: new in 0.4.
type Options struct {
	// Dictionary, if not nil, splits runs of SA characters into words
	// at the boundaries it reports. Nil means none: each SA character,
	// with its marks, is a segment, as UAX #29's default rules say. All
	// other boundaries are the same either way.
	// git.radon.win/radon/radgo/radlib/unicode/linebreak/dict has a
	// Dictionary for Thai, Lao, Khmer and Myanmar.
	Dictionary Dictionary
}

// WordsOptions is [Words] with options. A nil o is the same as Words.
//
// With a Dictionary, start at a place where a word must start, such as the
// start of the line: from the middle of a Thai word, the words found are
// not those of the whole text. Segments are found as the loop asks for
// them, so stopping early saves the rest of the work.
//
// Experimental: new in 0.4.
func WordsOptions[T Text](s T, o *Options) iter.Seq[T] {
	if o == nil || o.Dictionary == nil {
		return Words(s)
	}
	return func(yield func(T) bool) {
		var run *sarun.Run
		for pos := 0; pos < len(s); {
			if r, _ := utf8g.DecodeRune(s[pos:]); wordTable.Lookup(r) != wSA {
				n := FirstWord(s[pos:])
				if !yield(s[pos : pos+n]) {
					return
				}
				pos += n
				continue
			}
			if run == nil {
				run = sarun.New(len(s) - pos)
			}
			// base is the last character of the run that is not a mark.
			base := pos
			g := pos // start of a grapheme cluster of the run
			for from := pos; ; from = run.End {
				if b := fillRun(run, s, from, o.Dictionary); b >= 0 {
					base = b
				}
				for {
					p, ok := run.Next()
					if !ok {
						break
					}
					for g < p {
						g += FirstGrapheme(s[g:])
					}
					if g != p {
						continue
					}
					if !yield(s[pos:p]) {
						return
					}
					pos = p
				}
				if !run.Cont {
					break
				}
			}
			// The default rules say what else belongs to the last word:
			// marks, and an emoji after a ZWJ.
			end := base + FirstWord(s[base:])
			if !yield(s[pos:end]) {
				return
			}
			pos = end
		}
	}
}

// fillRun reads the SA run, or the rest of a cut one, at byte offset from,
// at most sarun.MaxWindow characters, and splits it with d. It returns the
// offset of the last character read that is not a mark, or -1.
func fillRun[T Text](run *sarun.Run, s T, from int, d Dictionary) (base int) {
	run.Reset()
	base = -1
	p, next := from, rune(0)
	for p < len(s) {
		r, n := utf8g.DecodeRune(s[p:])
		c := wordTable.Lookup(r)
		if c != wSA && !ignorableW(c) {
			break
		}
		if c != wFormat {
			if !run.Add(r, p) {
				next = r
				break
			}
			if c == wSA {
				base = p
			}
		}
		p += n
	}
	if run.Len() == 0 {
		run.End = p
		return base
	}
	run.Split(d, p, next, isMarkW)
	return base
}

// isMarkW reports whether r is a combining mark or ZWJ to word
// segmentation.
func isMarkW(r rune) bool {
	c := wordTable.Lookup(r)
	return c == wExtend || c == wZWJ
}
