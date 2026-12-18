package textenc

import (
	"math"
	"strconv"
	"unicode"
	"unicode/utf8"
)

// DefaultMaxDetectBytes is how many bytes Detect examines for its
// UTF-16, binary and legacy-encoding checks when DetectOptions.MaxBytes
// is zero.
const DefaultMaxDetectBytes = 64 << 10

// DetectOptions adjust Detect. A nil *DetectOptions means the defaults.
type DetectOptions struct {
	// MaxBytes bounds the work of the UTF-16, binary and legacy-encoding
	// checks: they look at the first MaxBytes bytes (UTF-16 and binary)
	// or at up to MaxBytes bytes of the lines that hold non-ASCII bytes
	// (legacy encodings). Zero or less means DefaultMaxDetectBytes. The
	// byte order mark, UTF-8 and line-ending checks always read all of
	// the input; they are linear and do not allocate.
	MaxBytes int
	// Prefer is a legacy encoding to favour when the text fits it about
	// as well as the best guess, such as the legacy encoding of the
	// user's locale. It has an effect only when it is one of the
	// encodings Detect guesses among (see Detect). nil for none.
	Prefer *Encoding
}

// Detection is the result of Detect.
type Detection struct {
	// Encoding is the detected encoding, or nil when Binary is set.
	Encoding *Encoding
	// Confidence is an estimate, from 0 to 1, that decoding the input
	// with Encoding gives the text its author wrote. Input that is
	// empty or plain ASCII, or that starts with a byte order mark, has
	// confidence 1. When Binary is set it is the confidence that the
	// input is not text.
	Confidence float64
	// BOM is the length in bytes of the byte order mark at the start of
	// the input, or 0. Decode input[BOM:] with Encoding, or the whole
	// input with Decode.
	BOM int
	// Binary reports that the input does not look like text: it holds
	// NUL bytes (outside UTF-16) or many other control bytes.
	Binary bool
	// LineEndings counts the line breaks in the whole input, read in
	// Encoding (see CountLineEndings).
	LineEndings LineEndingCounts
}

// LineEnding is a kind of line break.
type LineEnding int

// The line endings.
const (
	NoLineEnding     LineEnding = iota // no line break
	LF                                 // "\n", as on Linux and macOS
	CRLF                               // "\r\n", as on Windows
	CR                                 // "\r" alone, as on classic Mac OS
	MixedLineEndings                   // more than one of LF, CRLF and CR
)

// String returns "none", "LF", "CRLF", "CR" or "mixed".
func (l LineEnding) String() string {
	switch l {
	case NoLineEnding:
		return "none"
	case LF:
		return "LF"
	case CRLF:
		return "CRLF"
	case CR:
		return "CR"
	case MixedLineEndings:
		return "mixed"
	}
	return "LineEnding(" + strconv.Itoa(int(l)) + ")"
}

// LineEndingCounts counts each kind of line break in a text. A CR
// followed by LF counts once, as CRLF. Other line separators (U+0085,
// U+2028) are not counted.
type LineEndingCounts struct {
	LF, CRLF, CR int
}

// Kind returns NoLineEnding when there is no line break, the one kind
// used when there is only one, and MixedLineEndings otherwise.
func (c LineEndingCounts) Kind() LineEnding {
	kinds, k := 0, NoLineEnding
	if c.LF > 0 {
		kinds, k = kinds+1, LF
	}
	if c.CRLF > 0 {
		kinds, k = kinds+1, CRLF
	}
	if c.CR > 0 {
		kinds, k = kinds+1, CR
	}
	if kinds > 1 {
		return MixedLineEndings
	}
	return k
}

// Most returns the most common line ending, preferring LF, then CRLF,
// then CR on a tie; NoLineEnding when there is none. An editor that
// keeps a file's line endings writes new lines with it.
func (c LineEndingCounts) Most() LineEnding {
	switch {
	case c.LF == 0 && c.CRLF == 0 && c.CR == 0:
		return NoLineEnding
	case c.LF >= c.CRLF && c.LF >= c.CR:
		return LF
	case c.CRLF >= c.CR:
		return CRLF
	}
	return CR
}

// CountLineEndings counts the line breaks in b, which is text in e
// without its byte order mark. For UTF-16LE and UTF-16BE it counts
// 16-bit code units (a trailing odd byte is ignored); for every other
// encoding, including nil, it counts bytes, since every other encoding
// of the standard writes CR and LF as the single bytes 0x0D and 0x0A,
// which no multi-byte sequence contains. A CR at the very end of b
// counts as CR even if b was cut just before an LF.
func CountLineEndings(b []byte, e *Encoding) LineEndingCounts {
	var c LineEndingCounts
	if e == UTF16LE || e == UTF16BE {
		lo := 0
		if e == UTF16BE {
			lo = 1
		}
		n := len(b) / 2
		unit := func(i int) int { return int(b[2*i+lo]) | int(b[2*i+1-lo])<<8 }
		for i := 0; i < n; i++ {
			switch unit(i) {
			case '\n':
				c.LF++
			case '\r':
				if i+1 < n && unit(i+1) == '\n' {
					c.CRLF++
					i++
				} else {
					c.CR++
				}
			}
		}
		return c
	}
	for i := 0; i < len(b); i++ {
		switch b[i] {
		case '\n':
			c.LF++
		case '\r':
			if i+1 < len(b) && b[i+1] == '\n' {
				c.CRLF++
				i++
			} else {
				c.CR++
			}
		}
	}
	return c
}

// Detect guesses the encoding of b, text of unknown origin such as a
// file opened in an editor, and counts its line endings. It checks, in
// order:
//
//  1. a byte order mark (UTF-8, UTF-16LE, UTF-16BE): confidence 1. The
//     UTF-32LE mark (FF FE 00 00) is not taken as UTF-16LE: UTF-32 is
//     not in the Encoding Standard, so such input is reported Binary.
//  2. UTF-16 without a byte order mark, when the text has NUL bytes in
//     the high half of most ASCII-range code units (letters, digits,
//     spaces, line breaks) and decodes to text in one or two scripts.
//     UTF-16 text with no ASCII-range characters at all is not found.
//  3. binary data: a NUL byte, or more than 1% control bytes other than
//     tab, line feed, vertical tab, form feed, carriage return and
//     escape. Encoding is then nil.
//  4. plain ASCII (or empty input): UTF-8, confidence 1. ASCII with
//     ISO-2022-JP escape sequences that decode cleanly: ISO-2022-JP.
//  5. strict UTF-8 (an incomplete sequence at the very end is allowed,
//     so b may be the start of a longer file): UTF-8, with confidence
//     0.9 for one multi-byte character, rising to 0.9999 for four or
//     more. ASCII followed only by an incomplete sequence, such as
//     "abc\xC3", gets 0.5: it is as likely cut UTF-8 as one legacy
//     character.
//  6. otherwise a statistical guess among the legacy encodings
//     windows-1252, ISO-8859-15, windows-1250, ISO-8859-2, windows-1257,
//     windows-1254, windows-1251, KOI8-R, KOI8-U, IBM866, windows-1253,
//     ISO-8859-7, windows-1255, windows-1256, windows-874, Shift_JIS,
//     EUC-JP, GBK, gb18030, Big5 and EUC-KR. Each is scored on how
//     plausible the decoded text is for the languages written in it
//     (which letters appear and how often, whether scripts and letter
//     case change inside words, control characters and rare symbols,
//     and for the CJK encodings how much of the text falls in the
//     frequently used part of the character set), in the manner of
//     chardetng and ICU's detector but with hand-written models.
//     windows-1252 wins ties. Confidence is the guess's share of the
//     scores' softmax, so it grows with the length of the text.
//
// Detect never fails: text it cannot place gets a low confidence. It
// examines a bounded part of b (see DetectOptions.MaxBytes) for steps 2,
// 3 and 6, so its cost is linear in len(b) with a small constant. opt
// may be nil.
//
// The guesses and confidence values are heuristic and may improve
// between releases: the same input can get a better guess or a
// different confidence from a later version. The legacy-encoding models
// are hand-written, and were checked against the Vim tutors and Vim
// message catalogs (1,603 samples of 59 bytes to 3.3 KB in 29
// languages, re-encoded into 17 legacy encodings; the tutors were also
// used to tune the weights), where 11 samples, all under 400 bytes,
// decoded wrongly (charset_normalizer 3.5.1 got 423 wrong on the same
// files), and against the hand-written samples in the tests, the only
// check for Hebrew, Arabic and Thai.
func Detect(b []byte, opt *DetectOptions) Detection {
	max := DefaultMaxDetectBytes
	var prefer *Encoding
	if opt != nil {
		if opt.MaxBytes > 0 {
			max = opt.MaxBytes
		}
		prefer = opt.Prefer
	}
	if len(b) >= 4 && b[0] == 0xFF && b[1] == 0xFE && b[2] == 0 && b[3] == 0 {
		return Detection{Binary: true, Confidence: 0.9, LineEndings: CountLineEndings(b, nil)}
	}
	if e, n := BOMSniff(b); e != nil {
		return Detection{Encoding: e, Confidence: 1, BOM: n, LineEndings: CountLineEndings(b[n:], e)}
	}
	head := b
	if len(head) > max {
		head = head[:max]
	}
	if e, conf := detectUTF16(head); e != nil {
		return Detection{Encoding: e, Confidence: conf, LineEndings: CountLineEndings(b, e)}
	}
	lines := CountLineEndings(b, nil)
	if conf, bin := detectBinary(head); bin {
		return Detection{Binary: true, Confidence: conf, LineEndings: lines}
	}
	if isASCII7(b) {
		if hasISO2022JPEscape(b) {
			if _, err := byName["ISO-2022-JP"].DecodeFatal(b); err == nil {
				return Detection{Encoding: byName["ISO-2022-JP"], Confidence: 0.99, LineEndings: lines}
			}
		}
		return Detection{Encoding: UTF8, Confidence: 1, LineEndings: lines}
	}
	if n, ok := validUTF8Prefix(b); ok {
		conf := 1 - math.Pow(0.1, float64(min(n, 4)))
		if n == 0 {
			conf = 0.5 // only a cut sequence at the end
		}
		return Detection{Encoding: UTF8, Confidence: conf, LineEndings: lines}
	}
	e, conf := guessLegacy(nonASCIILines(b, max), prefer)
	return Detection{Encoding: e, Confidence: conf, LineEndings: lines}
}

func isASCII7(b []byte) bool {
	for _, c := range b {
		if c >= 0x80 {
			return false
		}
	}
	return true
}

func hasISO2022JPEscape(b []byte) bool {
	for i := 0; i+2 < len(b); i++ {
		if b[i] != 0x1B {
			continue
		}
		switch {
		case b[i+1] == '$' && (b[i+2] == 'B' || b[i+2] == '@'),
			b[i+1] == '(' && (b[i+2] == 'J' || b[i+2] == 'I'):
			return true
		}
	}
	return false
}

// validUTF8Prefix reports whether b is UTF-8, allowing an incomplete
// sequence at the end, and how many multi-byte sequences it holds.
func validUTF8Prefix(b []byte) (int, bool) {
	n := 0
	for i := 0; i < len(b); {
		c := b[i]
		if c < 0x80 {
			i++
			continue
		}
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size <= 1 {
			// Allow a sequence cut short by the end of b.
			return n, len(b)-i < 4 && !utf8.FullRune(b[i:]) && validUTF8Start(b[i:])
		}
		n++
		i += size
	}
	return n, true
}

// validUTF8Start reports whether p (shorter than a full sequence) can
// begin a valid UTF-8 sequence.
func validUTF8Start(p []byte) bool {
	c := p[0]
	var need int
	lo, hi := byte(0x80), byte(0xBF)
	switch {
	case c >= 0xC2 && c <= 0xDF:
		need = 1
	case c >= 0xE0 && c <= 0xEF:
		need = 2
		if c == 0xE0 {
			lo = 0xA0
		} else if c == 0xED {
			hi = 0x9F
		}
	case c >= 0xF0 && c <= 0xF4:
		need = 3
		if c == 0xF0 {
			lo = 0x90
		} else if c == 0xF4 {
			hi = 0x8F
		}
	default:
		return false
	}
	if len(p) > need {
		return false
	}
	for i, t := range p[1:] {
		if i == 0 && (t < lo || t > hi) || i > 0 && (t < 0x80 || t > 0xBF) {
			return false
		}
	}
	return true
}

func isControlByte(c byte) bool {
	return c <= 0x08 || c >= 0x0E && c <= 0x1A || c >= 0x1C && c <= 0x1F
}

func detectBinary(b []byte) (float64, bool) {
	ctl := 0
	for _, c := range b {
		if c == 0 {
			return 0.99, true
		}
		if isControlByte(c) {
			ctl++
		}
	}
	if ctl > 0 && ctl*100 > len(b) {
		return 0.9, true
	}
	return 0, false
}

// detectUTF16 looks for UTF-16 without a byte order mark.
func detectUTF16(b []byte) (*Encoding, float64) {
	n := len(b) / 2
	if n < 2 {
		return nil, 0
	}
	var z [2]int // zero bytes at even and odd offsets
	for i := 0; i < 2*n; i++ {
		if b[i] == 0 {
			z[i&1]++
		}
	}
	var e *Encoding
	var hiZero int
	switch {
	case z[1] > 3*z[0]:
		e, hiZero = UTF16LE, z[1]
	case z[0] > 3*z[1]:
		e, hiZero = UTF16BE, z[0]
	default:
		return nil, 0
	}
	if !utf16TextLike(b[:2*n], e == UTF16BE) {
		return nil, 0
	}
	if hiZero*2 >= n {
		return e, 0.95
	}
	return e, 0.8
}

// utf16TextLike reports whether b, as UTF-16, reads as text: no control
// characters but whitespace, no unpaired surrogates or noncharacters,
// little private use, and most letters from one or two script groups.
func utf16TextLike(b []byte, be bool) bool {
	n := len(b) / 2
	unit := func(i int) rune {
		if be {
			return rune(b[2*i])<<8 | rune(b[2*i+1])
		}
		return rune(b[2*i]) | rune(b[2*i+1])<<8
	}
	var bad, pua, textish, letters int
	groups := map[int]int{}
	for i := 0; i < n; i++ {
		r := unit(i)
		switch {
		case r >= 0xD800 && r <= 0xDBFF:
			if i+1 < n {
				if r2 := unit(i + 1); r2 >= 0xDC00 && r2 <= 0xDFFF {
					i++
					textish++
					continue
				}
				bad++
			}
			continue // a high surrogate cut by the end is fine
		case r >= 0xDC00 && r <= 0xDFFF, r == 0xFFFE, r == 0xFFFF,
			r < 0x20 && r != '\t' && r != '\n' && r != '\r' && r != '\f',
			r >= 0x7F && r <= 0x9F:
			bad++
			continue
		case r >= 0xE000 && r <= 0xF8FF:
			pua++
			continue
		}
		if r < 0x80 || unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsSpace(r) ||
			unicode.IsDigit(r) || unicode.IsPunct(r) {
			textish++
		}
		if r >= 0x80 && (unicode.IsLetter(r) || unicode.IsMark(r)) {
			letters++
			groups[scriptGroup(r)]++
		}
	}
	if bad*200 > n || pua*100 > n || textish*10 < n*9 {
		return false
	}
	if letters > 0 {
		first, second := 0, 0
		for _, c := range groups {
			if c > first {
				first, second = c, first
			} else if c > second {
				second = c
			}
		}
		if (first+second)*10 < letters*8 {
			return false
		}
	}
	return true
}

// Script groups for detectUTF16; Han and kana count as one group.
const (
	sgOther = iota
	sgLatin
	sgCyrillic
	sgGreek
	sgHebrew
	sgArabic
	sgThai
	sgCJK
	sgHangul
	sgIndic
)

func scriptGroup(r rune) int {
	switch {
	case unicode.Is(unicode.Latin, r):
		return sgLatin
	case unicode.Is(unicode.Cyrillic, r):
		return sgCyrillic
	case unicode.Is(unicode.Greek, r):
		return sgGreek
	case unicode.Is(unicode.Hebrew, r):
		return sgHebrew
	case unicode.Is(unicode.Arabic, r):
		return sgArabic
	case unicode.Is(unicode.Thai, r):
		return sgThai
	case unicode.Is(unicode.Han, r), unicode.Is(unicode.Hiragana, r), unicode.Is(unicode.Katakana, r):
		return sgCJK
	case unicode.Is(unicode.Hangul, r):
		return sgHangul
	case r >= 0x0900 && r <= 0x0DFF:
		return sgIndic
	}
	return sgOther
}

// nonASCIILines returns up to max bytes made of the lines of b that hold
// a non-ASCII byte, each ending in '\n' (but the last line of b keeps
// its missing newline, so an incomplete character there stays at the
// end). A line cut by the budget is cut
// after an ASCII byte below '0', which ends a character in every legacy
// encoding Detect guesses among.
func nonASCIILines(b []byte, max int) []byte {
	var out []byte
	for start := 0; start < len(b) && len(out) < max; {
		end := start
		high := false
		for end < len(b) && b[end] != '\n' {
			if b[end] >= 0x80 {
				high = true
			}
			end++
		}
		if high {
			line, nl := b[start:end], end < len(b)
			if room := max - len(out) - 1; len(line) > room {
				cut := room
				for cut > 0 && line[cut-1] >= '0' {
					cut--
				}
				if cut == 0 {
					cut = room
				}
				line, nl = line[:cut], true
			}
			out = append(out, line...)
			if nl {
				out = append(out, '\n')
			}
		}
		start = end + 1
	}
	return out
}
