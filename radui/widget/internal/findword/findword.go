// Package findword matches whole words in any script for the find bar
// and what searches with its pattern. regexp's \b knows only ASCII word
// characters, so it never finds "été" standing alone.
//
// Pattern makes a regexp that still uses \b but is marked, and All,
// AllSubmatch and Match run a marked one with the wider word characters
// over lines that are not all ASCII. Other regexps they run as they are.
//
// For such a line regexp still does all the matching, in linear time and
// with its own choice among matches, on a copy of the line that shows \b
// where the words are: before each character stands a tag, wordTag where
// a word may start or end and otherTag elsewhere, and ASCII characters
// are moved up to asciiAt, so that the tags alone are word characters or
// not. The pattern is rewritten to take each character with its tag.
package findword

import (
	"bytes"
	"regexp"
	"regexp/syntax"
	"sort"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"
)

// The marked pattern is flags, head, the query, tail. The tail's group
// is empty, and last so that the query's groups keep their numbers.
const (
	head = `\b(?:`
	tail = `)\b(?P<radgoWholeWord>)`
)

// Pattern returns query, a regular expression, limited to whole words,
// with flags such as "(?i)" before it.
func Pattern(flags, query string) string { return flags + head + query + tail }

const (
	wordTag  = 'w'
	otherTag = ' '
	asciiAt  = 0x10FF00 // private use, at the far end of Unicode
)

// matcher is a marked regexp for lines that are not all ASCII.
type matcher struct {
	bare *regexp.Regexp // the query without its word boundaries
	// tagged match a tagged line: [1] one that ends at a word boundary,
	// which has no tag to show it, [0] another.
	tagged [2]*regexp.Regexp
}

// cache holds the matchers in use, by pattern: a search asks for the
// same one for every line. It is emptied when full, as each letter typed
// into a find field makes a pattern.
var (
	mu    sync.Mutex
	cache = map[string]*matcher{}
)

const cacheSize = 16

// wide returns re's matcher for a line it must search itself: nil when
// re is not marked, or for an ASCII line, where \b is right.
func wide(re *regexp.Regexp, line []byte) *matcher {
	src := re.String()
	if !strings.HasSuffix(src, tail) || ascii(line) {
		return nil
	}
	mu.Lock()
	defer mu.Unlock()
	if m := cache[src]; m != nil {
		return m
	}
	flags, query, ok := strings.Cut(strings.TrimSuffix(src, tail), head)
	if !ok {
		return nil
	}
	m := newMatcher(flags + "(?:" + query + ")")
	if m == nil {
		return nil
	}
	if len(cache) >= cacheSize {
		clear(cache)
	}
	cache[src] = m
	return m
}

func newMatcher(query string) *matcher {
	compile := func(before, after string, change func(*syntax.Regexp)) *regexp.Regexp {
		tree, err := syntax.Parse(query, syntax.Perl)
		if err != nil {
			return nil
		}
		change(tree)
		re, err := regexp.Compile(before + tree.String() + after)
		if err != nil {
			return nil // too large with the tags
		}
		return re
	}
	m := &matcher{bare: compile("", "", unbound)}
	m.tagged[0] = compile(head, tail, func(t *syntax.Regexp) { tag(t, false) })
	m.tagged[1] = compile(head, `)(?:\b|\z)(?P<radgoWholeWord>)`, func(t *syntax.Regexp) { tag(t, true) })
	if m.bare == nil || m.tagged[0] == nil || m.tagged[1] == nil {
		return nil
	}
	return m
}

// unbound takes the word boundaries out of re.
func unbound(re *syntax.Regexp) {
	if re.Op == syntax.OpWordBoundary || re.Op == syntax.OpNoWordBoundary {
		*re = syntax.Regexp{Op: syntax.OpEmptyMatch}
	}
	for _, s := range re.Sub {
		unbound(s)
	}
}

// tag makes re match a tagged line. The query's own \b then goes by the
// wider word characters too; atEnd says that a word may end at the line's
// end. (A \B there still holds, which only a query that ends in one, at
// odds with whole words, can tell.)
func tag(re *syntax.Regexp, atEnd bool) {
	class := func(r ...rune) *syntax.Regexp { return &syntax.Regexp{Op: syntax.OpCharClass, Rune: r} }
	tagged := func(r []rune) []*syntax.Regexp {
		return []*syntax.Regexp{class(otherTag, otherTag, wordTag, wordTag), class(moveASCII(r)...)}
	}
	switch re.Op {
	case syntax.OpLiteral:
		var sub []*syntax.Regexp
		for _, r := range re.Rune {
			rs := []rune{r, r}
			if re.Flags&syntax.FoldCase != 0 {
				for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
					rs = append(rs, f, f)
				}
			}
			sub = append(sub, tagged(rs)...)
		}
		*re = syntax.Regexp{Op: syntax.OpConcat, Sub: sub}
	case syntax.OpCharClass:
		*re = syntax.Regexp{Op: syntax.OpConcat, Sub: tagged(re.Rune)}
	case syntax.OpAnyChar:
		*re = syntax.Regexp{Op: syntax.OpConcat, Sub: tagged([]rune{0, unicode.MaxRune})}
	case syntax.OpAnyCharNotNL:
		*re = syntax.Regexp{Op: syntax.OpConcat, Sub: tagged([]rune{0, '\n' - 1, '\n' + 1, unicode.MaxRune})}
	case syntax.OpWordBoundary:
		if atEnd {
			*re = syntax.Regexp{Op: syntax.OpAlternate, Sub: []*syntax.Regexp{
				{Op: syntax.OpWordBoundary}, {Op: syntax.OpEndText},
			}}
		}
	default:
		for _, s := range re.Sub {
			tag(s, atEnd)
		}
	}
}

// moveASCII returns the ranges of runes rs, sorted, with the ASCII ones
// moved to asciiAt.
func moveASCII(rs []rune) []rune {
	var ranges [][2]rune
	add := func(lo, hi rune) {
		if lo <= hi {
			ranges = append(ranges, [2]rune{lo, hi})
		}
	}
	for i := 0; i+1 < len(rs); i += 2 {
		lo, hi := rs[i], rs[i+1]
		add(asciiAt+lo, asciiAt+min(hi, unicode.MaxASCII))
		// Not what stands at asciiAt now ("." or \S would take a space).
		add(max(lo, utf8.RuneSelf), min(hi, asciiAt-1))
		add(max(lo, asciiAt+utf8.RuneSelf), hi)
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i][0] < ranges[j][0] })
	var out []rune
	for _, r := range ranges {
		if n := len(out); n > 0 && r[0] <= out[n-1]+1 {
			out[n-1] = max(out[n-1], r[1])
			continue
		}
		out = append(out, r[0], r[1])
	}
	return out
}

func ascii(line []byte) bool {
	for _, c := range line {
		if c >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// Match reports whether re may match in line, for skipping lines without
// a match quickly.
func Match(re *regexp.Regexp, line []byte) bool {
	if m := wide(re, line); m != nil {
		re = m.bare
	}
	if lit, whole := re.LiteralPrefix(); whole {
		return lit != "" && bytes.Contains(line, []byte(lit))
	}
	return re.Match(line)
}

// All is re.FindAllIndex(line, n) with whole words in any script for a
// marked re.
func All(re *regexp.Regexp, line []byte, n int) [][]int {
	if m := wide(re, line); m != nil {
		out := m.all(line, n)
		for i := range out {
			out[i] = out[i][:2]
		}
		return out
	}
	return re.FindAllIndex(line, n)
}

// AllSubmatch is re.FindAllSubmatchIndex(line, -1) likewise. re.Expand
// takes the matches.
func AllSubmatch(re *regexp.Regexp, line []byte) [][]int {
	if m := wide(re, line); m != nil {
		return m.all(line, -1)
	}
	return re.FindAllSubmatchIndex(line, -1)
}

// all returns up to n (negative: all) non-empty matches that begin and
// end at word boundaries.
func (m *matcher) all(line []byte, n int) (out [][]int) {
	if n == 0 || !m.bare.Match(line) {
		return nil
	}
	// The tagged line, and where its characters start in it and in line.
	enc := make([]byte, 0, len(line)*3)
	var at, from []int
	for i := 0; i < len(line); {
		at, from = append(at, len(enc)), append(from, i)
		t := byte(otherTag)
		if boundary(line, i) {
			t = wordTag
		}
		r, size := utf8.DecodeRune(line[i:])
		if r < utf8.RuneSelf {
			r += asciiAt
		}
		enc = utf8.AppendRune(append(enc, t), r)
		i += size
	}
	at, from = append(at, len(enc)), append(from, len(line))
	re := m.tagged[0]
	if boundary(line, len(line)) {
		re = m.tagged[1]
	}
	for _, loc := range re.FindAllSubmatchIndex(enc, -1) {
		if loc[0] == loc[1] {
			continue
		}
		for i, v := range loc {
			if v >= 0 {
				loc[i] = from[sort.SearchInts(at, v)]
			}
		}
		if out = append(out, loc); len(out) == n {
			break
		}
	}
	return out
}

// boundary reports whether a word may start or end at byte i of line: a
// word character on one side only, or a script written without spaces on
// either, where any character may be a word.
func boundary(line []byte, i int) bool {
	var prev, next rune
	if i > 0 {
		prev, _ = utf8.DecodeLastRune(line[:i])
	}
	if i < len(line) {
		next, _ = utf8.DecodeRune(line[i:])
	}
	if i > 0 && i < len(line) && (unspaced(prev) || unspaced(next)) && !unicode.IsMark(next) {
		return true
	}
	return word(prev) != word(next)
}

func word(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsMark(r) ||
		unicode.Is(unicode.Join_Control, r)
}

// unspaced reports a character of a script that puts no spaces between
// words.
func unspaced(r rune) bool {
	return r >= 0x0E00 && unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Thai, unicode.Lao,
		unicode.Khmer, unicode.Myanmar)
}
