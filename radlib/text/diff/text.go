package diff

import (
	"bytes"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/segment"
)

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
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := make([]string, 0, strings.Count(s, "\n")+1)
	for s != "" {
		i := strings.IndexByte(s, '\n') + 1
		if i == 0 {
			i = len(s)
		}
		lines = append(lines, s[:i])
		s = s[i:]
	}
	return lines
}

// SplitWords cuts s at Unicode word boundaries (UAX #29): each word,
// each punctuation character and each run of white space is one token.
// Joining the tokens gives s back. The tokens are substrings of s.
func SplitWords(s string) []string {
	var t []string
	for w := range segment.Words(s) {
		t = append(t, w)
	}
	return t
}

// SplitGraphemes cuts s into user-perceived characters (UAX #29 extended
// grapheme clusters). Joining the tokens gives s back. The tokens are
// substrings of s.
func SplitGraphemes(s string) []string {
	var t []string
	for g := range segment.Graphemes(s) {
		t = append(t, g)
	}
	return t
}

// splitRunes cuts s into code points; each byte of invalid UTF-8 is its
// own token.
func splitRunes(s string) []string {
	t := make([]string, 0, len(s))
	for s != "" {
		_, n := utf8.DecodeRuneInString(s)
		t = append(t, s[:n])
		s = s[n:]
	}
	return t
}

func splitBytes(s string) []string {
	t := make([]string, len(s))
	for i := range len(s) {
		t[i] = s[i : i+1]
	}
	return t
}

// split cuts s into tokens of the given unit.
func split(s string, u Unit) []string {
	switch u {
	case Words:
		return SplitWords(s)
	case Graphemes:
		return SplitGraphemes(s)
	case Runes:
		return splitRunes(s)
	case Bytes:
		return splitBytes(s)
	}
	return SplitLines(s)
}

// loose reports whether o ignores some differences, so tokens must be
// normalised before they are compared.
func (o *Options) loose() bool {
	return o.IgnoreCase || o.Space != SpaceExact || o.StripCR
}

// isSpace reports whether c is white space as Options.Space means it.
func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\v' || c == '\f' || c == '\r'
}

// key returns the form of token t that is compared under o's ignore
// options. A final "\n" is kept, so a last line without one still differs
// from the same line with one, as diff shows it.
func (o *Options) key(t string) string {
	body, nl := t, ""
	if strings.HasSuffix(body, "\n") {
		body, nl = body[:len(body)-1], "\n"
		if o.StripCR && strings.HasSuffix(body, "\r") {
			body = body[:len(body)-1]
		}
	}
	var sb strings.Builder
	sb.Grow(len(t))
	switch o.Space {
	case SpaceAtEOL:
		sb.WriteString(strings.TrimRightFunc(body, func(r rune) bool { return r < utf8.RuneSelf && isSpace(byte(r)) }))
	case SpaceChange:
		blank := false
		for i := 0; i < len(body); i++ {
			if isSpace(body[i]) {
				blank = true
				continue
			}
			if blank {
				sb.WriteByte(' ')
				blank = false
			}
			sb.WriteByte(body[i])
		}
		if blank && nl == "" && len(t) > 0 && sb.Len() == 0 {
			// A token that is all white space (Words) stays distinct
			// from an empty one.
			sb.WriteByte(' ')
		}
	case SpaceAll:
		for i := 0; i < len(body); i++ {
			if !isSpace(body[i]) {
				sb.WriteByte(body[i])
			}
		}
	default:
		sb.WriteString(body)
	}
	k := sb.String()
	if o.IgnoreCase {
		k = foldString(k)
	}
	return k + nl
}

// foldString folds the case of every letter in s. Bytes that are not
// valid UTF-8 are kept as they are: strings.Map would turn each into
// U+FFFD, so text in an 8-bit encoding that differs only in such bytes
// would compare equal (#565).
func foldString(s string) string {
	var sb strings.Builder
	sb.Grow(len(s))
	for i := 0; i < len(s); {
		r, size := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && size <= 1 {
			sb.WriteByte(s[i])
			i++
			continue
		}
		sb.WriteRune(foldRune(r))
		i += size
	}
	return sb.String()
}

// foldRune maps r to the smallest rune of its simple case folding orbit,
// so runes that differ only in case map to the same rune.
func foldRune(r rune) rune {
	m := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < m {
			m = f
		}
	}
	return m
}

// tokenScript compares two token lists under o and returns the script in
// token indices.
func tokenScript(ta, tb []string, o Options) Script {
	if !o.loose() {
		ia, ib, work := intern(ta, tb, o.MaxWork)
		return compare(ia, ib, o, work)
	}
	ka := make([]string, len(ta))
	for i, t := range ta {
		ka[i] = o.key(t)
	}
	kb := make([]string, len(tb))
	for i, t := range tb {
		kb[i] = o.key(t)
	}
	ia, ib, work := intern(ka, kb, o.MaxWork)
	return compare(ia, ib, o, work)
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
// For units other than Lines the ignore options work per token: with
// SpaceChange every white space token equals every other, with SpaceAll
// white space tokens compare as empty (but still count as tokens), and
// StripCR only affects tokens that end in "\r\n".
func Text(a, b []byte, unit Unit, opt *Options) (Script, error) {
	o, err := opt.resolve()
	if err != nil {
		return Script{}, err
	}
	if unit > Bytes {
		return Script{}, fmt.Errorf("%w: unknown Unit %d", ErrInvalid, unit)
	}
	if count(a, unit) > o.MaxElements || count(b, unit) > o.MaxElements {
		return Script{}, &LimitError{Limit: "Options.MaxElements", Max: int64(o.MaxElements)}
	}
	ta, tb := split(string(a), unit), split(string(b), unit)
	if len(ta) > o.MaxElements || len(tb) > o.MaxElements {
		return Script{}, &LimitError{Limit: "Options.MaxElements", Max: int64(o.MaxElements)}
	}
	s := tokenScript(ta, tb, o)
	pa, pb := offsets(ta), offsets(tb)
	for i := range s.Edits {
		e := &s.Edits[i]
		e.AStart, e.AEnd = pa[e.AStart], pa[e.AEnd]
		e.BStart, e.BEnd = pb[e.BStart], pb[e.BEnd]
	}
	return s, nil
}

// count returns the number of tokens of s without splitting it, or zero
// for Words and Graphemes, which are checked after splitting (their
// count is at most the number of code points, so the split is bounded
// by the input size).
func count(s []byte, u Unit) int {
	switch u {
	case Lines:
		n := bytes.Count(s, []byte{'\n'})
		if len(s) > 0 && s[len(s)-1] != '\n' {
			n++
		}
		return n
	case Bytes:
		return len(s)
	case Runes:
		return utf8.RuneCount(s)
	}
	return 0
}

// offsets returns the byte offset of each token and, last, the total.
func offsets(t []string) []int {
	p := make([]int, len(t)+1)
	for i, s := range t {
		p[i+1] = p[i] + len(s)
	}
	return p
}
