// Package norm implements the Unicode normalization forms NFC, NFD, NFKC
// and NFKD (UAX #15).
//
// The same visible text can be stored as different code point sequences:
// "é" is either U+00E9 or "e" followed by U+0301 COMBINING ACUTE ACCENT.
// Normalize text before comparing, hashing, indexing or storing it so that
// equivalent strings get equal bytes. Pick the form by purpose:
//   - [NFC] (composed) for storage and interchange; most text already is.
//   - [NFD] (decomposed) when processing accents separately.
//   - [NFKC] and [NFKD] also fold compatibility variants (the "ﬁ"
//     ligature to "fi", full-width "Ａ" to "A", "①" to "1"). They change
//     meaning and lose formatting: use them for search keys and identifiers,
//     never to rewrite a user's document.
//
// Normalization is not case folding: "A" and "a" stay different (fold case
// with [strings.ToLower] or a collator first). It is not enough to secure
// identifiers either: for IDNA host names use
// [git.radon.win/radon/radlib-go/v2/net/idna], which normalizes as part of its
// own mapping.
//
// # Quick start
//
//	a := "caf\u00e9"  // é as one code point
//	b := "cafe\u0301" // e + combining acute accent
//	fmt.Println(a == b)                                 // false
//	fmt.Println(norm.NFC.String(a) == norm.NFC.String(b)) // true
//
// # Input, units and ownership
//
// Input is UTF-8 (string or []byte). Invalid UTF-8 bytes are copied through
// unchanged and are never an error; each acts as a starter that never
// composes. All lengths are in bytes; [Decomposition] works in code points.
// The forms are values (a [Form] is an int), and every method is safe for
// concurrent use; the composition table is built once on first use.
//
// When the input is already normal, [Form.String] returns s itself and
// [Form.Bytes] returns b itself (same backing array): copy the result
// before modifying b if you need both. The Append methods follow the
// [append] convention: they return the extended dst, which may have been
// reallocated.
//
// # Conformance
//
// The tables are built from Unicode [UnicodeVersion] (gen.go). The tests run
// all 403,420 checks of NormalizationTest.txt of that version with no
// failures. Time is linear in the input for realistic text; a run of n
// combining marks is sorted in O(n log n). There is no stream-safe limit on
// the length of a run of combining marks (UAX #15 section 13), so memory for
// one run grows with it.
//
// # Status
//
// Stable: inside the v1 compatibility promise (API.md, "Stability and
// experimental packages").
package norm

import (
	"slices"
	"sync"
	"unicode/utf8"
)

// Form is a Unicode normalization form. Use one of the four constants;
// other values are not valid forms and give unspecified (but non-panicking)
// results. The zero value is [NFC].
type Form int

// The normalization forms.
const (
	// NFC is canonical decomposition followed by canonical composition.
	NFC Form = iota
	// NFD is canonical decomposition.
	NFD
	// NFKC is compatibility decomposition followed by canonical
	// composition.
	NFKC
	// NFKD is compatibility decomposition.
	NFKD
)

const (
	qcNFCNo     = 1
	qcNFCMaybe  = 2
	qcNFKCNo    = 4
	qcNFKCMaybe = 8
)

const (
	sBase  = 0xAC00
	lBase  = 0x1100
	vBase  = 0x1161
	tBase  = 0x11A7
	lCount = 19
	vCount = 21
	tCount = 28
	nCount = vCount * tCount
	sCount = lCount * nCount
)

func (f Form) compat() bool  { return f == NFKC || f == NFKD }
func (f Form) compose() bool { return f == NFC || f == NFKC }

// CombiningClass returns the Canonical_Combining_Class of r, 0 for starters
// (most characters, including invalid code points) and 1 to 254 for
// combining marks, such as 230 for marks drawn above.
func CombiningClass(r rune) uint8 { return cccTable.Lookup(r) }

// Decomposition returns the full canonical (or, if compat is true,
// compatibility) decomposition of r as code points, applied recursively,
// or nil if r does not decompose. Hangul syllables decompose
// algorithmically into their jamo. The marks in the result are in canonical
// order. The slice is newly allocated on each call.
func Decomposition(r rune, compat bool) []rune {
	var b [4]rune
	out := appendDecomp(b[:0], r, compat)
	if len(out) == 1 && out[0] == r {
		return nil
	}
	return append([]rune(nil), out...)
}

func appendDecomp(dst []rune, r rune, compat bool) []rune {
	if r < 0xA0 {
		return append(dst, r)
	}
	if s := r - sBase; s >= 0 && s < sCount {
		l := lBase + s/nCount
		v := vBase + (s%nCount)/tCount
		dst = append(dst, l, v)
		if t := s % tCount; t != 0 {
			dst = append(dst, tBase+t)
		}
		return dst
	}
	var o uint16
	if compat {
		o = compatTable.Lookup(r)
	} else {
		o = canonTable.Lookup(r)
	}
	if o == 0 {
		return append(dst, r)
	}
	n := int(decompData[o])
	s := decompData[int(o)+1 : int(o)+1+n]
	for _, c := range s {
		dst = append(dst, c)
	}
	return dst
}

var (
	compOnce sync.Once
	compMap  map[uint64]rune
)

// Compose returns the primary composite of the pair a, b: the single code
// point canonically equivalent to a followed by b that form NFC writes in
// their place. "e" and U+0301 COMBINING ACUTE ACCENT give U+00E9 "é"; a
// Hangul leading consonant and vowel give an LV syllable, and an LV
// syllable and a trailing consonant give an LVT syllable. ok is false when
// the pair has no primary composite, which includes the composites that
// NFC never produces (Full_Composition_Exclusion, such as U+0958 DEVANAGARI
// LETTER QA from U+0915 U+093C). Invalid code points never compose.
//
// Compose is one step of composition, for callers that build text a code
// point at a time (a terminal joining a combining mark to the character
// before it). It does not normalize: NFC also decomposes, puts marks into
// canonical order and composes a starter with a mark that follows marks
// of other classes. So "e", U+0302, U+0323 normalizes to U+1EC7 "ệ",
// while Compose('e', 0x0302) gives U+00EA "ê" and Compose(0x00EA, 0x0323)
// finds nothing. Use [Form.String] to normalize text.
func Compose(a, b rune) (composite rune, ok bool) { return composePair(a, b) }

func composePair(a, b rune) (rune, bool) {
	// Hangul LV and LVT.
	if li := a - lBase; li >= 0 && li < lCount {
		if vi := b - vBase; vi >= 0 && vi < vCount {
			return sBase + (li*vCount+vi)*tCount, true
		}
		return 0, false
	}
	if si := a - sBase; si >= 0 && si < sCount && si%tCount == 0 {
		if ti := b - tBase; ti > 0 && ti < tCount {
			return a + ti, true
		}
		return 0, false
	}
	compOnce.Do(func() {
		compMap = make(map[uint64]rune, len(compData)/12)
		g := func(i int) rune {
			return rune(compData[i])<<24 | rune(compData[i+1])<<16 | rune(compData[i+2])<<8 | rune(compData[i+3])
		}
		for i := 0; i < len(compData); i += 12 {
			compMap[uint64(g(i))<<32|uint64(g(i+4))] = g(i + 8)
		}
	})
	c, ok := compMap[uint64(a)<<32|uint64(b)]
	return c, ok
}

type qcResult int

const (
	qcYes qcResult = iota
	qcMaybe
	qcNo
)

func (f Form) quickCheck(s string) qcResult {
	var last uint8
	res := qcYes
	for i := 0; i < len(s); {
		c := s[i]
		if c < 0x80 {
			last = 0
			i++
			continue
		}
		r, n := utf8.DecodeRuneInString(s[i:])
		i += n
		if r == utf8.RuneError && n == 1 {
			last = 0
			continue
		}
		cc := cccTable.Lookup(r)
		if cc != 0 && last > cc {
			return qcNo
		}
		last = cc
		switch f {
		case NFD, NFKD:
			if r-sBase >= 0 && r-sBase < sCount {
				return qcNo
			}
			if f == NFD && canonTable.Lookup(r) != 0 || f == NFKD && compatTable.Lookup(r) != 0 {
				return qcNo
			}
		case NFC, NFKC:
			q := qcTable.Lookup(r)
			no, maybe := uint8(qcNFCNo), uint8(qcNFCMaybe)
			if f == NFKC {
				no, maybe = qcNFKCNo, qcNFKCMaybe
			}
			if q&no != 0 {
				return qcNo
			}
			if q&maybe != 0 {
				res = qcMaybe
			}
		}
	}
	return res
}

// IsNormalString reports whether s is already in form f, that is, whether
// f.String(s) == s. Most inputs are decided by a quick check without
// allocating; ambiguous ones (NFC_Quick_Check Maybe) are normalized and
// compared.
func (f Form) IsNormalString(s string) bool {
	switch f.quickCheck(s) {
	case qcYes:
		return true
	case qcNo:
		return false
	}
	return string(f.normalize(nil, s)) == s
}

// IsNormal reports whether b is already in form f; see
// [Form.IsNormalString]. It copies b to a string first.
func (f Form) IsNormal(b []byte) bool { return f.IsNormalString(string(b)) }

// String returns s in form f. It returns s itself, without allocating,
// when s passes the quick check for f.
func (f Form) String(s string) string {
	if f.quickCheck(s) == qcYes {
		return s
	}
	return string(f.normalize(nil, s))
}

// Bytes returns b in form f. When b passes the quick check for f it
// returns b itself (the same slice, sharing storage), so modifying the
// result modifies b; otherwise the result is newly allocated.
func (f Form) Bytes(b []byte) []byte {
	if f.quickCheck(string(b)) == qcYes {
		return b
	}
	return f.normalize(nil, string(b))
}

// AppendString appends s in form f to dst and returns the extended slice.
// dst is never inspected for context: the result equals
// append(dst, f.String(s)...), and a combining mark at the start of s does
// not compose with the end of dst. To normalize text that arrives in
// pieces, join the pieces first.
func (f Form) AppendString(dst []byte, s string) []byte {
	if f.quickCheck(s) == qcYes {
		return append(dst, s...)
	}
	return f.normalize(dst, s)
}

// Append appends b in form f to dst and returns the extended slice; see
// [Form.AppendString].
func (f Form) Append(dst, b []byte) []byte { return f.AppendString(dst, string(b)) }

// safeStart reports whether a decomposed segment beginning with r can be
// processed without looking at what comes before it.
func (f Form) safeStart(r rune) bool {
	if cccTable.Lookup(r) != 0 {
		return false
	}
	if !f.compose() {
		return true
	}
	q := qcTable.Lookup(r)
	if f == NFC {
		return q&qcNFCMaybe == 0
	}
	return q&qcNFKCMaybe == 0
}

func (f Form) normalize(dst []byte, s string) []byte {
	var stack [64]rune
	buf := stack[:0]
	var tmp [32]rune
	for i := 0; i < len(s); {
		r, n := utf8.DecodeRuneInString(s[i:])
		if r == utf8.RuneError && n == 1 {
			dst = f.flush(dst, buf)
			buf = buf[:0]
			dst = append(dst, s[i])
			i++
			continue
		}
		i += n
		d := appendDecomp(tmp[:0], r, f.compat())
		if len(buf) > 0 && f.safeStart(d[0]) {
			dst = f.flush(dst, buf)
			buf = buf[:0]
		}
		buf = append(buf, d...)
	}
	return f.flush(dst, buf)
}

// reorder puts each run of non-starters into canonical order: a stable
// sort by combining class.
func reorder(buf []rune) {
	for i := 0; i < len(buf); {
		if cccTable.Lookup(buf[i]) == 0 {
			i++
			continue
		}
		j := i + 1
		for j < len(buf) && cccTable.Lookup(buf[j]) != 0 {
			j++
		}
		run := buf[i:j]
		i = j
		if len(run) <= 16 {
			// Nearly every run is a mark or two; insertion sort is
			// fastest for those.
			for a := 1; a < len(run); a++ {
				c, cc := run[a], cccTable.Lookup(run[a])
				b := a
				for ; b > 0 && cccTable.Lookup(run[b-1]) > cc; b-- {
					run[b] = run[b-1]
				}
				run[b] = c
			}
			continue
		}
		// Text can pile thousands of marks on one base ("zalgo"), and
		// insertion sort is quadratic there.
		slices.SortStableFunc(run, func(a, b rune) int {
			return int(cccTable.Lookup(a)) - int(cccTable.Lookup(b))
		})
	}
}

func (f Form) flush(dst []byte, buf []rune) []byte {
	if len(buf) == 0 {
		return dst
	}
	reorder(buf)
	if f.compose() {
		buf = composeRunes(buf)
	}
	for _, r := range buf {
		dst = utf8.AppendRune(dst, r)
	}
	return dst
}

// composeRunes applies canonical composition in place to a decomposed,
// canonically ordered sequence.
func composeRunes(b []rune) []rune {
	starter := -1
	if cccTable.Lookup(b[0]) == 0 {
		starter = 0
	}
	out := 1
	var lastCC uint8 // class of the last rune kept after the starter
	for i := 1; i < len(b); i++ {
		c := b[i]
		cc := cccTable.Lookup(c)
		if starter >= 0 {
			adjacent := out-1 == starter
			if adjacent || (lastCC != 0 && lastCC < cc) {
				if comp, ok := composePair(b[starter], c); ok {
					b[starter] = comp
					continue
				}
			}
		}
		if cc == 0 {
			starter = out
			lastCC = 0
		} else {
			lastCC = cc
		}
		b[out] = c
		out++
	}
	return b[:out]
}
