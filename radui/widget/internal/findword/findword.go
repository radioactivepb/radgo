// Package findword matches whole words in any script for the find bar
// and what searches with its pattern. regexp's \b knows only ASCII word
// characters, so it never finds "été" standing alone.
//
// Pattern makes a regexp that still uses \b but is marked, and All,
// AllSubmatch and Match run a marked one with the wider word characters
// over lines that are not all ASCII. Other regexps they run as they are.
package findword

import (
	"bytes"
	"regexp"
	"regexp/syntax"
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

// matcher is a marked regexp without its \b.
type matcher struct {
	first         *regexp.Regexp // leftmost-first, as the pattern
	longest       *regexp.Regexp
	startAnchored bool // ^ or \A: a match is only looked for from the start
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
	bare := flags + "(?:" + query + ")(?P<radgoWholeWord>)"
	first, err := regexp.Compile(bare)
	if err != nil {
		return nil
	}
	longest := regexp.MustCompile(bare)
	longest.Longest()
	m := &matcher{first: first, longest: longest}
	if tree, err := syntax.Parse(bare, syntax.Perl); err == nil {
		m.startAnchored = anchored(tree)
	}
	if len(cache) >= cacheSize {
		clear(cache)
	}
	cache[src] = m
	return m
}

func anchored(re *syntax.Regexp) bool {
	if re.Op == syntax.OpBeginText || re.Op == syntax.OpBeginLine {
		return true
	}
	for _, s := range re.Sub {
		if anchored(s) {
			return true
		}
	}
	return false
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
		re = m.first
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
	if n == 0 {
		return nil
	}
	if m.startAnchored {
		// Searching on from inside the line would take that place for
		// its start.
		for _, loc := range m.first.FindAllSubmatchIndex(line, -1) {
			if loc[0] < loc[1] && boundary(line, loc[0]) && boundary(line, loc[1]) {
				if out = append(out, loc); len(out) == n {
					break
				}
			}
		}
		return out
	}
	for pos := 0; pos < len(line) && len(out) != n; {
		loc := m.first.FindSubmatchIndex(line[pos:])
		if loc == nil {
			break
		}
		shift(loc, pos)
		s, e := loc[0], loc[1]
		if s < e && boundary(line, s) {
			if !boundary(line, e) {
				// A longer alternative may end the word ("cat|category").
				if l := m.longest.FindSubmatchIndex(line[s:]); l != nil && l[0] == 0 {
					shift(l, s)
					loc, e = l, l[1]
				}
			}
			if boundary(line, e) {
				out = append(out, loc)
				pos = e
				continue
			}
		}
		// A match starts at a boundary, so the next one is where to
		// look on: one that overlaps the match refused is still found.
		pos = s
		for pos < len(line) {
			_, size := utf8.DecodeRune(line[pos:])
			pos += size
			if boundary(line, pos) {
				break
			}
		}
	}
	return out
}

func shift(loc []int, by int) {
	for i, v := range loc {
		if v >= 0 {
			loc[i] = v + by
		}
	}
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
