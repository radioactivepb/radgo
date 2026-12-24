package vt

import (
	"fmt"
	"regexp"
	"unicode"
	"unicode/utf8"

	"git.radon.win/radon/radgo/radlib/unicode/norm"
)

// Search over the history and the screen. Lines that were soft-wrapped are
// joined, so a match can run from the end of one row onto the next, and
// trailing blanks of a line that wasn't wrapped are left out, as Text does.

// Query is what to search for.
type Query struct {
	Text          string
	Regex         bool // Text is a Go regular expression (RE2 syntax)
	CaseSensitive bool
}

// Matcher is a compiled Query.
type Matcher struct {
	re   *regexp.Regexp
	lit  []rune // the folded literal, without Regex
	fold bool
}

// NewMatcher compiles q. It fails only for an invalid regular expression,
// with an error that wraps the *regexp/syntax.Error.
// An empty query matches nothing.
func NewMatcher(q Query) (*Matcher, error) {
	m := &Matcher{fold: !q.CaseSensitive}
	if q.Regex {
		src := string(compose(q.Text))
		if m.fold {
			src = "(?i)" + src
		}
		re, err := regexp.Compile(src)
		if err != nil {
			return nil, fmt.Errorf("vt: %w", err)
		}
		m.re, m.fold = re, false // (?i) does the folding
		return m, nil
	}
	for _, r := range compose(q.Text) {
		if m.fold {
			r = foldRune(r)
		}
		m.lit = append(m.lit, r)
	}
	return m, nil
}

// compose joins a letter and a following combining mark into the
// precomposed character, as the screen does when they are printed (see
// combine), so that "e" + U+0301 typed in a query finds the é on screen.
func compose(text string) []rune {
	var out []rune
	for _, r := range text {
		if n := len(out); n > 0 {
			if c, ok := norm.Compose(out[n-1], r); ok {
				out[n-1] = c
				continue
			}
		}
		out = append(out, r)
	}
	return out
}

// foldRune maps r to a canonical case for case-insensitive comparison.
func foldRune(r rune) rune {
	if r < utf8.RuneSelf {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}
	return unicode.ToLower(unicode.ToUpper(r))
}

// Match is a found run of text: the cells from Start to End inclusive.
// End is the last column the match covers (the right half of a wide
// character included).
type Match struct{ Start, End Pos }

// lineText is one logical line (a row and the rows it wrapped onto),
// decoded for matching. pos[i] and end[i] are the first and last cells of
// rune i.
type lineText struct {
	runes []rune
	pos   []Pos
	end   []int
	str   []byte // the runes as UTF-8, for regexp
	boff  []int  // rune index of each byte of str
	found []Match
}

// FirstLine and LastLine are the stable numbers (see Pos) of the oldest
// line that can be searched and of the bottom screen row.
func (s *Screen) FirstLine() int64 {
	if s.buf != s.primary {
		return s.hist.total
	}
	return s.hist.total - int64(s.hist.n)
}

func (s *Screen) LastLine() int64 { return s.hist.total + int64(s.rows) - 1 }

func wrappedLine(l []Cell) bool { return len(l) > 0 && l[len(l)-1].Wrapped }

// logical returns the first and last line of the logical line around n.
func (s *Screen) logical(n int64) (int64, int64) {
	first, last := s.FirstLine(), s.LastLine()
	a := n
	for a > first && s.lineWrapped(a-1) {
		a--
	}
	b := n
	for b < last && s.lineWrapped(b) {
		b++
	}
	return a, b
}

// decode fills t with the text of lines a..b.
func (s *Screen) decode(a, b int64, t *lineText, regex, fold bool) {
	t.runes, t.pos, t.end = t.runes[:0], t.pos[:0], t.end[:0]
	for n := a; n <= b; n++ {
		line := s.AbsLine(n)
		for x := 0; x < len(line); x++ {
			c := &line[x]
			if c.Width == 0 || x == len(line)-1 && n < b && isSpacer(*c) {
				continue // a spacer is not part of the wrapped text
			}
			p, end := Pos{n, x}, x+int(c.Width)-1
			r := c.Rune
			if IsCluster(r) {
				for _, r := range s.ClusterText(r) {
					if fold {
						r = foldRune(r)
					}
					t.runes, t.pos, t.end = append(t.runes, r), append(t.pos, p), append(t.end, end)
				}
				continue
			}
			if r == 0 {
				r = ' '
			} else if fold {
				r = foldRune(r)
			}
			t.runes, t.pos, t.end = append(t.runes, r), append(t.pos, p), append(t.end, end)
		}
	}
	if !wrappedLine(s.AbsLine(b)) {
		i := len(t.runes)
		for i > 0 && t.runes[i-1] == ' ' {
			i--
		}
		t.runes, t.pos, t.end = t.runes[:i], t.pos[:i], t.end[:i]
	}
	if regex {
		t.str, t.boff = t.str[:0], t.boff[:0]
		for i, r := range t.runes {
			n := len(t.str)
			t.str = utf8.AppendRune(t.str, r)
			for range len(t.str) - n {
				t.boff = append(t.boff, i)
			}
		}
		t.boff = append(t.boff, len(t.runes))
	}
}

// eachInASCII is each on a single row n that is a whole
// logical line and holds only single-cell ASCII characters, given as the
// bytes of the history line (see asciiLine): column x is byte x.
func (m *Matcher) eachInASCII(txt string, n int64, fn func(Match) bool) {
	// Trailing blanks aren't text.
	end := len(txt)
	for end > 0 && txt[end-1] == ' ' {
		end--
	}
	if m.re != nil {
		for _, loc := range m.re.FindAllStringIndex(txt[:end], -1) {
			if loc[1] > loc[0] && !fn(Match{Pos{n, loc[0]}, Pos{n, loc[1] - 1}}) {
				return
			}
		}
		return
	}
	lit := m.lit
	for x := 0; x+len(lit) <= end; x++ {
		j := 0
		for ; j < len(lit); j++ {
			r := rune(txt[x+j])
			if m.fold && 'A' <= r && r <= 'Z' {
				r += 'a' - 'A'
			}
			if r != lit[j] {
				break
			}
		}
		if j < len(lit) {
			continue
		}
		if !fn(Match{Pos{n, x}, Pos{n, x + len(lit) - 1}}) {
			return
		}
		x += len(lit) - 1
	}
}

// eachInRow is each for a literal on a single row n that is a whole
// logical line, reading the cells directly instead of decoding them: most
// of a long history is lines like this, and a search over it is bound by
// how fast memory can be read, so it is one pass. It reports false, having
// called nothing, when the row holds a cluster and has to be decoded.
func (m *Matcher) eachInRow(line []Cell, n int64, buf *[]Match, fn func(Match) bool) bool {
	lit := m.lit
	first := lit[0]
	// A cell matches the first rune if it is that rune, or with folding
	// the same ASCII letter in upper case; other runes take the slow path.
	firstUp := first
	if m.fold && 'a' <= first && first <= 'z' {
		firstUp = first - 'a' + 'A'
	}
	found := (*buf)[:0]
	for x := 0; x < len(line); x++ {
		r := line[x].Rune
		if r != first && r != firstUp {
			if r < utf8.RuneSelf {
				if r != 0 || first != ' ' {
					continue
				}
			} else if IsCluster(r) {
				return false
			} else if !m.fold || foldRune(r) != first {
				continue
			}
		}
		if line[x].Width == 0 {
			continue
		}
		last, j := x, 1
		for y := x + 1; j < len(lit) && y < len(line); y++ {
			if line[y].Width == 0 {
				continue
			}
			if IsCluster(line[y].Rune) {
				return false
			}
			if m.cellRune(line[y].Rune) != lit[j] {
				break
			}
			last, j = y, j+1
		}
		if j < len(lit) {
			continue
		}
		found = append(found, Match{Pos{n, x}, Pos{n, last + int(line[last].Width) - 1}})
		x = last
	}
	*buf = found
	if len(found) > 0 && lit[len(lit)-1] == ' ' {
		// Trailing blanks aren't text: drop a match that ends in them.
		end := len(line)
		for end > 0 && line[end-1].Width != 0 && (line[end-1].Rune == ' ' || line[end-1].Rune == 0) {
			end--
		}
		for len(found) > 0 && found[len(found)-1].End.Col >= end {
			found = found[:len(found)-1]
		}
	}
	for _, mt := range found {
		if !fn(mt) {
			break
		}
	}
	return true
}

func (m *Matcher) cellRune(r rune) rune {
	if r == 0 {
		return ' '
	}
	if m.fold {
		return foldRune(r)
	}
	return r
}

// scan calls fn for each match on the logical line a..b.
func (s *Screen) scan(m *Matcher, a, b int64, t *lineText, fn func(Match) bool) {
	if m.re == nil && len(m.lit) == 0 {
		return
	}
	if a == b {
		if txt, ok := s.asciiLine(a); ok {
			m.eachInASCII(txt, a, fn)
			return
		}
		if m.re == nil && m.eachInRow(s.AbsLine(a), a, &t.found, fn) {
			return
		}
	}
	s.decode(a, b, t, m.re != nil, m.fold)
	m.each(t, fn)
}

// each calls fn for each match in t, in order, until fn returns false.
func (m *Matcher) each(t *lineText, fn func(Match) bool) {
	emit := func(a, b int) bool { // runes [a, b)
		return fn(Match{t.pos[a], Pos{t.pos[b-1].Line, t.end[b-1]}})
	}
	if m.re != nil {
		for _, loc := range m.re.FindAllIndex(t.str, -1) {
			a, b := t.boff[loc[0]], t.boff[loc[1]]
			if b > a && !emit(a, b) {
				return
			}
		}
		return
	}
	n := len(m.lit)
	if n == 0 {
		return
	}
	first := m.lit[0]
	rs := t.runes
outer:
	for i := 0; i+n <= len(rs); i++ {
		if rs[i] != first {
			continue
		}
		for j := 1; j < n; j++ {
			if rs[i+j] != m.lit[j] {
				continue outer
			}
		}
		if !emit(i, i+n) {
			return
		}
		i += n - 1
	}
}

// findSettle is how many lines Find goes through before it has the history
// laid out for good, as the next Find is likely to go through them too.
const findSettle = 1000

// Find returns the match nearest to from in direction dir: with dir > 0
// the first one starting at or after from, otherwise the last one starting
// at or before it. It wraps around the ends once.
func (s *Screen) Find(m *Matcher, from Pos, dir int) (Match, bool) {
	first, last := s.FirstLine(), s.LastLine()
	if m == nil || first > last {
		return Match{}, false
	}
	start := min(max(from.Line, first), last)
	var t lineText
	a, b := s.logical(start)
	for i := range int(last-first) + 2 {
		if i == findSettle {
			s.hist.settle()
		}
		var found Match
		ok := false
		s.scan(m, a, b, &t, func(mt Match) bool {
			if dir > 0 {
				if !mt.Start.Less(from) {
					found, ok = mt, true
					return false
				}
				return true
			}
			if from.Less(mt.Start) {
				return false
			}
			found, ok = mt, true
			return true
		})
		if ok {
			return found, true
		}
		// Past this logical line, every match qualifies until we come
		// back around to where we started.
		if dir > 0 {
			from = Pos{Line: first - 1}
			if b >= last {
				a, b = s.logical(first)
			} else {
				a, b = s.logical(b + 1)
			}
		} else {
			from = Pos{Line: last + 1}
			if a <= first {
				a, b = s.logical(last)
			} else {
				a, b = s.logical(a - 1)
			}
		}
	}
	return Match{}, false
}

// FindIn returns the matches that touch lines a..b, in order, appended to
// buf. A match on a logical line that starts above a is included.
func (s *Screen) FindIn(m *Matcher, a, b int64, buf []Match) []Match {
	if m == nil {
		return buf
	}
	a, b = max(a, s.FirstLine()), min(b, s.LastLine())
	var t lineText
	for n := a; n <= b; {
		la, lb := s.logical(n)
		s.scan(m, la, lb, &t, func(mt Match) bool {
			if mt.End.Line >= a && mt.Start.Line <= b {
				buf = append(buf, mt)
			}
			return mt.Start.Line <= b
		})
		n = lb + 1
	}
	return buf
}
