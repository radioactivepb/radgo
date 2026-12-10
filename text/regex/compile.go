package regex

// ctx carries the flags that apply at a point of the pattern.
type ctx struct {
	icase, multiline, dotAll, unicode bool
	onig                              bool     // Oniguruma: '\n' is the only line terminator, \w and \b are Unicode
	dir                               int      // 1 forward, -1 backward (lookbehind)
	memo                              *setMemo // interns case-fold closures while compiling; nil in the contexts a program keeps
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
		return onigWordSet().contains(c)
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

func (cm *compiler) charTest(n *node, cx ctx) charTest {
	switch n.kind {
	case nChar:
		want := n.c
		if !cx.icase {
			return func(c rune) bool { return c == want }
		}
		cw := cx.canon(want)
		cxv := cx.kept()
		return func(c rune) bool { return c == want || cxv.canon(c) == cw }
	case nAny:
		if cx.dotAll {
			return func(c rune) bool { return true }
		}
		if cx.onig {
			return func(c rune) bool { return c != '\n' }
		}
		return func(c rune) bool { return !isLineTerminator(c) }
	}
	set, invert := n.set, n.invert
	set.norm() // matching must only read it
	if cx.icase && cx.unicode && len(set.r) > 0 && !invert {
		// Fold the set once so a single lookup suffices for most input.
		set = set.foldClosure(true, cx.memo)
		return func(c rune) bool { return set.contains(c) }
	}
	if !cx.icase {
		return func(c rune) bool { return set.contains(c) != invert }
	}
	u := cx.unicode
	return func(c rune) bool {
		found := set.contains(c)
		if !found {
			for _, e := range equivalents(c, u) {
				if set.contains(e) {
					found = true
					break
				}
			}
		}
		return found != invert
	}
}
