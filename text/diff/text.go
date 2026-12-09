package diff

import "strconv"

// A Unit says what Text compares: the pieces (tokens) a text is cut into
// before the comparison.
type Unit uint8

// The units. The zero Unit is Lines.
const (
	// Lines compares whole lines. See SplitLines.
	Lines Unit = iota

	// Words compares words, single punctuation characters and runs of
	// white space, cut at word boundaries as defined by Unicode
	// (UAX #29). See SplitWords. This is the granularity for showing
	// which words changed inside a changed line.
	Words

	// Graphemes compares user-perceived characters (UAX #29 extended
	// grapheme clusters), so a change never splits an accented letter,
	// a flag or an emoji sequence. See SplitGraphemes.
	Graphemes

	// Runes compares Unicode code points. Each byte that is not part of
	// valid UTF-8 is its own token.
	Runes

	// Bytes compares bytes.
	Bytes
)

// String returns "lines", "words", "graphemes", "runes" or "bytes", or
// "Unit(n)".
func (u Unit) String() string {
	switch u {
	case Lines:
		return "lines"
	case Words:
		return "words"
	case Graphemes:
		return "graphemes"
	case Runes:
		return "runes"
	case Bytes:
		return "bytes"
	}
	return "Unit(" + strconv.Itoa(int(u)) + ")"
}

// SplitLines cuts s after each "\n". Every line keeps its line end (a
// "\r\n" line keeps both bytes); the last line has no line end if s does
// not end in "\n". An empty s gives no lines; joining the lines gives s
// back.
//
// The lines are substrings of s and share its memory. Since strings are
// comparable, the result can be passed straight to Slices.
//
// Not implemented yet: it panics with "diff: unimplemented".
func SplitLines(s string) []string {
	panic(unimplemented)
}

// SplitWords cuts s at Unicode word boundaries (UAX #29): each word,
// each punctuation character and each run of white space is one token.
// Joining the tokens gives s back. The tokens are substrings of s.
//
// Not implemented yet: it panics with "diff: unimplemented".
func SplitWords(s string) []string {
	panic(unimplemented)
}

// SplitGraphemes cuts s into user-perceived characters (UAX #29 extended
// grapheme clusters). Joining the tokens gives s back. The tokens are
// substrings of s.
//
// Not implemented yet: it panics with "diff: unimplemented".
func SplitGraphemes(s string) []string {
	panic(unimplemented)
}

// Text compares two texts cut into the given unit and returns the edit
// script with byte offsets into a and b, so the edits can be used to
// slice or highlight the texts directly.
//
// The comparison uses opt's Algorithm, IgnoreCase, Space and StripCR. With
// any of the last three set, an Equal edit may cover text that differs in
// a way the options ignore; its two ranges then have different lengths.
// Text is meant for display. Use Unified to make a patch.
//
// A common use is two passes: Lines to find the changed lines, then Words
// on each replaced block to show which words changed.
//
// Text returns a *LimitError (ErrTooLarge) if either text has more than
// MaxElements tokens, and ErrInvalid for an invalid unit or option. It
// does not keep or modify a and b, and is safe to call from several
// goroutines at once.
//
// Not implemented yet: it returns an error matching errors.ErrUnsupported.
func Text(a, b []byte, unit Unit, opt *Options) (Script, error) {
	return Script{}, errUnimplemented
}
