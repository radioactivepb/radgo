package fuzzy

import (
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// charClass is fzf's character class of a candidate rune.
type charClass uint8

const (
	charWhite charClass = iota
	charNonWord
	charDelimiter
	charLower
	charUpper
	charLetter
	charNumber
	numClasses
)

// Score constants, fzf v0.76.0 (src/algo/algo.go).
const (
	scoreMatch        = 16
	scoreGapStart     = -3
	scoreGapExtension = -1
	bonusBoundary     = scoreMatch / 2
	bonusNonWord      = scoreMatch / 2
	bonusCamel123     = bonusBoundary + scoreGapExtension
	bonusConsecutive  = -(scoreGapStart + scoreGapExtension)
	bonusFirstCharMul = 2

	// maxTermRunesV2 is the longest fuzzy term the table algorithm
	// handles; longer ones use the greedy algorithm (int16 scores).
	maxTermRunesV2 = 1000
)

// invalidBase is added to an invalid UTF-8 byte to get a value outside
// Unicode that only the same byte in a pattern produces.
const invalidBase = utf8.MaxRune + 1

// scheme holds the per-scheme tables. They are built once and never
// modified.
type scheme struct {
	bonusWhite int16
	initial    charClass
	ascii      [utf8.RuneSelf]charClass
	matrix     [numClasses][numClasses]int16
	tiebreak   []Tiebreak
}

var schemes = [...]*scheme{
	SchemeDefault: newScheme(bonusBoundary+2, bonusBoundary+1, "/,:;|", charWhite, []Tiebreak{ByLength}),
	SchemePath:    newScheme(bonusBoundary, bonusBoundary+1, "/\\", charDelimiter, []Tiebreak{ByPathname, ByLength}),
	SchemeHistory: newScheme(bonusBoundary, bonusBoundary, "/,:;|", charWhite, nil),
}

func newScheme(white, delim int16, delims string, initial charClass, tb []Tiebreak) *scheme {
	s := &scheme{bonusWhite: white, initial: initial, tiebreak: tb}
	for i := range s.ascii {
		c := rune(i)
		cl := charNonWord
		switch {
		case c >= 'a' && c <= 'z':
			cl = charLower
		case c >= 'A' && c <= 'Z':
			cl = charUpper
		case c >= '0' && c <= '9':
			cl = charNumber
		case c == ' ' || c >= '\t' && c <= '\r':
			cl = charWhite
		default:
			for _, d := range delims {
				if c == d {
					cl = charDelimiter
				}
			}
		}
		s.ascii[i] = cl
	}
	for p := charClass(0); p < numClasses; p++ {
		for c := charClass(0); c < numClasses; c++ {
			s.matrix[p][c] = bonusFor(p, c, white, delim)
		}
	}
	return s
}

// bonusFor is fzf's bonusFor.
func bonusFor(prev, class charClass, white, delim int16) int16 {
	if class >= charNonWord {
		switch prev {
		case charWhite:
			return white
		case charDelimiter:
			return delim
		case charNonWord:
			return bonusBoundary
		}
	}
	if prev == charLower && class == charUpper || prev != charNumber && class == charNumber {
		return bonusCamel123
	}
	switch class {
	case charNonWord, charDelimiter:
		return bonusNonWord
	case charWhite:
		return white
	}
	return 0
}

// class returns the class of a source rune (or invalid byte value).
func (s *scheme) class(r rune) charClass {
	if r < utf8.RuneSelf {
		return s.ascii[r]
	}
	switch {
	case r >= invalidBase:
		return charNonWord
	case unicode.IsLower(r):
		return charLower
	case unicode.IsUpper(r):
		return charUpper
	case unicode.IsNumber(r):
		return charNumber
	case unicode.IsLetter(r):
		return charLetter
	case unicode.IsSpace(r):
		return charWhite
	}
	// Every delimiter of every scheme is ASCII.
	return charNonWord
}

// foldCase maps r to one representative of its simple case folding
// orbit: the ASCII lower-case letter if the orbit has an ASCII member
// (so K, k and the Kelvin sign all give k), otherwise the smallest
// member (so σ, ς and Σ all give Σ).
func foldCase(r rune) rune {
	if r < utf8.RuneSelf {
		if r >= 'A' && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}
	if r >= invalidBase {
		return r
	}
	best := r
	for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
		if f < utf8.RuneSelf {
			return foldCase(f)
		}
		if f < best {
			best = f
		}
	}
	return best
}

// composesBackward reports whether r may combine with the rune before
// it under canonical composition although its combining class is 0:
// Hangul vowel and trailing jamo and the starters listed in the
// second place of a canonical decomposition (checked by
// TestComposesBackward against the whole of Unicode).
func composesBackward(r rune) bool {
	if r >= 0x1161 && r <= 0x1175 || r >= 0x11A8 && r <= 0x11C2 {
		return true
	}
	switch r {
	case 0x09BE, 0x09D7, 0x0B3E, 0x0B56, 0x0B57, 0x0BBE, 0x0BD7, 0x0CC2,
		0x0CD5, 0x0CD6, 0x0D3E, 0x0D57, 0x0DCF, 0x0DDF, 0x0FB5, 0x0FB7,
		0x102E, 0x1B35, 0x11127, 0x1133E, 0x11357, 0x113B8, 0x113BB,
		0x113C2, 0x113C9, 0x114B0, 0x114BA, 0x114BD, 0x115AF, 0x11930,
		0x1611E, 0x1611F, 0x16120, 0x16129, 0x16D67:
		return true
	}
	return false
}

// mode is a resolved (case, diacritics) pair.
type mode struct {
	ignoreCase bool
	fold       bool
}

// text is a candidate (or pattern) after folding: one entry per folded
// rune, with the source rune's class and position.
type text struct {
	r      []rune
	c      []charClass
	off    []int32 // byte offset of the source rune (or segment)
	offEnd []int32 // byte offset just past it
	ri     []int32 // rune index of the source rune (or segment) start
	riEnd  []int32 // rune index just past it

	srcRunes  int  // source runes searched
	srcBytes  int  // source bytes searched
	truncated bool // the candidate was cut at the limit
}

func (t *text) reset() {
	t.r, t.c, t.off, t.offEnd, t.ri, t.riEnd = t.r[:0], t.c[:0], t.off[:0], t.offEnd[:0], t.ri[:0], t.riEnd[:0]
	t.srcRunes, t.srcBytes, t.truncated = 0, 0, false
}

func (t *text) add(r rune, c charClass, off, offEnd, ri, riEnd int) {
	t.r = append(t.r, r)
	t.c = append(t.c, c)
	t.off = append(t.off, int32(off))
	t.offEnd = append(t.offEnd, int32(offEnd))
	t.ri = append(t.ri, int32(ri))
	t.riEnd = append(t.riEnd, int32(riEnd))
}

// folder folds text. It keeps a small cache of decompositions so that
// repeated non-ASCII runes cost no allocation.
type folder struct {
	decomp map[rune][]rune
	seg    []byte
}

const maxDecompCache = 4096

// decompose returns the compatibility decomposition of r, or nil.
func (f *folder) decompose(r rune) []rune {
	if d, ok := f.decomp[r]; ok {
		return d
	}
	d := norm.Decomposition(r, true)
	if f.decomp == nil {
		f.decomp = make(map[rune][]rune)
	}
	if len(f.decomp) < maxDecompCache {
		f.decomp[r] = d
	}
	return d
}

// decodeAt decodes s at i, mapping an invalid byte to invalidBase+b.
func decodeAt(s string, i int) (rune, int) {
	b := s[i]
	if b < utf8.RuneSelf {
		return rune(b), 1
	}
	r, n := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && n == 1 {
		return invalidBase + rune(b), 1
	}
	return r, n
}

// isFoldMark reports whether a combining mark after base is dropped by
// diacritic folding.
func isFoldMark(r, base rune) bool {
	return unicode.IsMark(r) && (unicode.Is(unicode.Latin, base) || unicode.Is(unicode.Greek, base) || unicode.Is(unicode.Cyrillic, base))
}

// build folds s into t under m, searching at most maxBytes bytes of s
// and producing at most maxBytes folded runes. sc gives the classes;
// it may be nil for patterns.
func (f *folder) build(t *text, s string, m mode, sc *scheme, maxBytes int) {
	t.reset()
	if sc == nil {
		sc = schemes[SchemeDefault]
	}
	var base rune // last non-mark rune produced, for diacritic folding
	ri, i := 0, 0
	for i < len(s) {
		b := s[i]
		if b < utf8.RuneSelf && (i+1 == len(s) || s[i+1] < utf8.RuneSelf || m.fold) {
			// ASCII rune not followed by a possible combining mark
			// (under NFC an ASCII letter may compose with the next rune).
			if i+1 > maxBytes || len(t.r)+1 > maxBytes {
				t.truncated = true
				break
			}
			r := rune(b)
			if m.ignoreCase && r >= 'A' && r <= 'Z' {
				r += 'a' - 'A'
			}
			t.add(r, sc.ascii[b], i, i+1, ri, ri+1)
			base = r
			i++
			ri++
			continue
		}
		if m.fold {
			r, n := decodeAt(s, i)
			if i+n > maxBytes {
				t.truncated = true
				break
			}
			if !f.foldRune(t, r, &base, m, sc.class(r), i, i+n, ri, maxBytes) {
				t.truncated = true
				break
			}
			i += n
			ri++
			continue
		}
		// NFC: take a segment of a starter and the runes that may
		// combine with it.
		r, n := decodeAt(s, i)
		j, rj := i+n, ri+1
		for j < len(s) {
			r2, n2 := decodeAt(s, j)
			if r2 >= invalidBase || norm.CombiningClass(r2) == 0 && !composesBackward(r2) {
				break
			}
			j += n2
			rj++
		}
		if j > maxBytes {
			// Keep the part of the segment that fits, uncomposed.
			if i+n > maxBytes {
				t.truncated = true
				break
			}
			j, rj = i+n, ri+1
		}
		seg := s[i:j]
		if rj == ri+1 && r < invalidBase && norm.NFC.IsNormalString(seg) || r >= invalidBase {
			if len(t.r)+1 > maxBytes {
				t.truncated = true
				break
			}
			if m.ignoreCase {
				t.add(foldCase(r), sc.class(r), i, j, ri, rj)
			} else {
				t.add(r, sc.class(r), i, j, ri, rj)
			}
		} else {
			f.seg = norm.NFC.AppendString(f.seg[:0], seg)
			cnt := utf8.RuneCount(f.seg)
			if len(t.r)+cnt > maxBytes {
				t.truncated = true
				break
			}
			for k := 0; k < len(f.seg); {
				r2, n2 := utf8.DecodeRune(f.seg[k:])
				c := sc.class(r2)
				if m.ignoreCase {
					r2 = foldCase(r2)
				}
				t.add(r2, c, i, j, ri, rj)
				k += n2
			}
		}
		i, ri = j, rj
	}
	t.srcRunes = ri
	t.srcBytes = i
}

// foldRune appends the diacritic-folded form of the source rune r. It
// returns false, adding nothing, when the result would pass maxRunes.
func (f *folder) foldRune(t *text, r rune, base *rune, m mode, c charClass, off, offEnd, ri, maxRunes int) bool {
	var one [1]rune
	d := one[:]
	one[0] = r
	if r < invalidBase {
		if dd := f.decompose(r); dd != nil {
			d = dd
		}
	}
	n := len(t.r)
	for _, x := range d {
		if isFoldMark(x, *base) {
			continue
		}
		if !unicode.IsMark(x) {
			*base = x
		}
		switch x {
		case 'ß', 'ẞ':
			if len(t.r)+2 > maxRunes {
				t.truncate(n)
				return false
			}
			t.add('s', c, off, offEnd, ri, ri+1)
			t.add('s', c, off, offEnd, ri, ri+1)
			continue
		case 'ſ':
			x = 's'
		case 'ς':
			x = 'σ'
		default:
			if s, ok := stroke[x]; ok {
				x = s
			}
		}
		if m.ignoreCase {
			x = foldCase(x)
		}
		if len(t.r)+1 > maxRunes {
			t.truncate(n)
			return false
		}
		t.add(x, c, off, offEnd, ri, ri+1)
	}
	return true
}

func (t *text) truncate(n int) {
	t.r, t.c, t.off, t.offEnd, t.ri, t.riEnd = t.r[:n], t.c[:n], t.off[:n], t.offEnd[:n], t.ri[:n], t.riEnd[:n]
}
