package regex

import (
	"math/bits"
	"sync"
)

// ctx carries the flags that apply at a point of the pattern.
type ctx struct {
	icase, multiline, dotAll, unicode bool
	onig                              bool        // Oniguruma: '\n' is the only line terminator, \w and \b are Unicode
	dir                               int         // 1 forward, -1 backward (lookbehind)
	memo                              *setMemo    // interns case-fold closures while compiling; nil in the contexts a program keeps
	words                             *wordBitmap // Oniguruma's \w, for opWordB; set only in the contexts a program keeps
}

// kept returns cx without the compile-time memo, for a program to keep.
func (cx ctx) kept() ctx {
	cx.memo = nil
	return cx
}

func isLineTerminator(c rune) bool { return c == '\n' || c == '\r' || c == 0x2028 || c == 0x2029 }

// read returns the character at i in direction dir and the index after
// it, or ok=false at the edge of the input.
func (cx *ctx) read(in []uint16, i int) (c rune, next int, ok bool) {
	if cx.dir > 0 {
		if i >= len(in) {
			return 0, 0, false
		}
		c = rune(in[i])
		if cx.unicode && c >= 0xD800 && c <= 0xDBFF && i+1 < len(in) && in[i+1] >= 0xDC00 && in[i+1] <= 0xDFFF {
			return (c-0xD800)<<10 + rune(in[i+1]) - 0xDC00 + 0x10000, i + 2, true
		}
		return c, i + 1, true
	}
	if i <= 0 {
		return 0, 0, false
	}
	c = rune(in[i-1])
	if cx.unicode && c >= 0xDC00 && c <= 0xDFFF && i-2 >= 0 && in[i-2] >= 0xD800 && in[i-2] <= 0xDBFF {
		return (rune(in[i-2])-0xD800)<<10 + c - 0xDC00 + 0x10000, i - 2, true
	}
	return c, i - 1, true
}

func (cx *ctx) canon(c rune) rune {
	if !cx.icase {
		return c
	}
	if cx.unicode {
		return simpleFold(c)
	}
	return legacyCanon(c)
}

// charTest is a single-character matcher, used for fast loops.
type charTest func(c rune) bool

type compiler struct {
	ncap int
	prog *prog
	caps map[*node][2]int // see capRange
}

func (cx *ctx) isWordChar(c rune) bool {
	if cx.onig {
		return onigWordTest(c)
	}
	basic := func(c rune) bool {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
	}
	if basic(c) {
		return true
	}
	// With u (or v) and i, characters that fold into the basic set count.
	return cx.unicode && cx.icase && (c == 0x017F || c == 0x212A)
}

var (
	onigWordOnce sync.Once
	onigWordBMP  *wordBitmap // \w in the Basic Multilingual Plane
	onigWordFn   charTest    // \w above it
)

// wordBitmap has a bit for each character of the Basic Multilingual
// Plane. Its words have 32 bits because 32-bit machines shift 64-bit ones
// in several steps.
type wordBitmap [0x10000 / 32]uint32

func (b *wordBitmap) has(c uint16) bool { return b[c>>5]>>(c&31)&1 != 0 }

// onigWords returns the bitmap of Oniguruma's \w, building it and
// onigWordFn (8 KB, once) when first asked.
func onigWords() *wordBitmap {
	onigWordOnce.Do(func() {
		s := onigWordSet()
		s.norm()
		bmp := new(wordBitmap)
		for _, x := range s.r {
			for c := x[0]; c <= min(x[1], 0xFFFF); c++ {
				bmp[c>>5] |= 1 << (c & 31)
			}
		}
		onigWordBMP = bmp
		onigWordFn, _ = rangeTest(s.r, false)
	})
	return onigWordBMP
}

// onigWordTest reports whether c is in Oniguruma's \w.
func onigWordTest(c rune) bool {
	if c < 0x80 {
		return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
	}
	words := onigWords()
	if c <= 0xFFFF {
		return words.has(uint16(c))
	}
	return onigWordFn(c)
}

// charTest returns the test of a node that matches one character, and
// its cost beyond a call for a character outside ASCII in the units of
// vm.scanned (see compiler.test). Matching only reads tables built here: case
// equivalents are folded into the set at compile time, so a test is a
// comparison, a case-map lookup or a binary search (security R6: a class
// under the i flag looked up the equivalents of every character tested
// outside ASCII, 100 to 190 ns each).
func (cm *compiler) charTest(n *node, cx ctx) (charTest, int) {
	switch n.kind {
	case nChar:
		want := n.c
		if !cx.icase {
			return func(c rune) bool { return c == want }, 0
		}
		cw := cx.canon(want)
		cxv := cx.kept()
		return func(c rune) bool { return c == want || cxv.canon(c) == cw }, 0
	case nAny:
		if cx.dotAll {
			return func(c rune) bool { return true }, 0
		}
		if cx.onig {
			return func(c rune) bool { return c != '\n' }, 0
		}
		return func(c rune) bool { return !isLineTerminator(c) }, 0
	}
	set, invert := n.set, n.invert
	set.norm() // matching must only read it
	if cx.icase && len(set.r) > 0 {
		// c matches when some member has the canonical value of c,
		// which is when c is in the set closed under case equivalence
		// (canonicalization is idempotent; TestCanonIdempotent). The
		// closure of a large set is interned for the compile.
		set = set.foldClosure(cx.unicode, cx.memo)
	}
	return rangeTest(set.r, invert)
}

// linearRanges is the number of ranges up to which rangeTest scans
// instead of searching.
const linearRanges = 8

// rangeTest returns a test for membership in the normalized ranges r
// (for not being in them if invert), which it shares and never writes,
// and its cost beyond a call (see charTest): none for a short scan, then
// a unit for every four halvings of a binary search.
func rangeTest(r [][2]rune, invert bool) (charTest, int) {
	switch {
	case len(r) == 0:
		return func(rune) bool { return invert }, 0
	case len(r) == 1:
		lo, hi := r[0][0], r[0][1]
		return func(c rune) bool { return (c >= lo && c <= hi) != invert }, 0
	case len(r) <= linearRanges:
		return func(c rune) bool {
			for _, x := range r {
				if c <= x[1] {
					return (c >= x[0]) != invert
				}
			}
			return invert
		}, 0
	}
	return func(c rune) bool {
		lo, hi := 0, len(r)
		for lo < hi {
			m := int(uint(lo+hi) >> 1)
			if r[m][1] < c {
				lo = m + 1
			} else {
				hi = m
			}
		}
		return (lo < len(r) && r[lo][0] <= c) != invert
	}, rangeCost(len(r))
}

// rangeCost is the extra cost rangeTest charges for a binary search over
// n ranges.
func rangeCost(n int) int { return bits.Len(uint(n)) / 4 }
