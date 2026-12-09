package diff

import "strconv"

// A Unit says what Text compares.
type Unit uint8

// The units. The zero Unit is Lines.
const (
	// Lines compares lines, each with its terminator ("\n"; a final line
	// may have none). See SplitLines.
	Lines Unit = iota

	// Words compares UAX #29 word segments: words, runs of white space,
	// and punctuation, each its own token (see SplitWords). This is the
	// granularity of word-level change highlighting in editors and review
	// tools.
	Words

	// Graphemes compares extended grapheme clusters (UAX #29), so a
	// change never splits an accented letter or an emoji sequence.
	Graphemes

	// Runes compares Unicode code points. Each byte of invalid UTF-8 is
	// its own token.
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

// SplitLines splits s after each "\n". Every line keeps its terminator
// ("\r\n" lines keep both bytes); the last line has none if s does not
// end in "\n". An empty s gives no lines, and joining the lines gives s
// back. The lines are substrings of s.
//
// The result can be passed to Slices to diff lines, since strings are
// comparable.
func SplitLines(s string) []string {
	panic("unimplemented")
}

// SplitWords splits s into UAX #29 word segments (unicode/segment):
// words, single punctuation characters and runs of white space. Joining
// the tokens gives s back. The tokens are substrings of s.
func SplitWords(s string) []string {
	panic("unimplemented")
}

// SplitGraphemes splits s into extended grapheme clusters. The tokens are
// substrings of s.
func SplitGraphemes(s string) []string {
	panic("unimplemented")
}

// Text compares a and b split into the given unit and returns the edit
// script with byte offsets into a and b, so the edits can be used to
// highlight the inputs directly. The comparison follows opt's Algorithm,
// IgnoreCase, Space and StripCR; equal edits may then cover text that
// differs only in ways opt ignores.
//
// A typical use is two passes: Lines to find changed lines, then Words
// on each replaced block to highlight what changed within it.
//
// Text does not retain a or b. It returns an error wrapping ErrTooLarge
// if either input has more than opt.MaxElements tokens.
func Text(a, b []byte, unit Unit, opt *Options) (Script, error) {
	return Script{}, errUnimplemented
}
