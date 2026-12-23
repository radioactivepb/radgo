package editorconfig

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
	"unicode/utf8"
)

// maxSectionName is the longest section name, in UTF-8 bytes, that can
// match a file. Longer sections are kept but never match, as in the
// EditorConfig cores (the spec's minimum supported length is 4096).
const maxSectionName = 4096

// numRange is a {num1..num2} group: the file's number must lie in
// [lo, hi].
type numRange struct{ lo, hi *big.Int }

// matcher is a compiled section glob. A nil re never matches.
type matcher struct {
	re     *regexp.Regexp
	ranges []numRange // one per capturing group, in order
	slash  bool       // match "/" + name (a glob without '/')
}

var numRangeRE = regexp.MustCompile(`^([+-]?[0-9]+)\.\.([+-]?[0-9]+)$`)

// Match reports whether the section name glob of an .editorconfig file
// matches name, a slash-separated path relative to the directory that
// holds the .editorconfig file ("main.go", "src/a/b.c"). It applies the
// rules Find uses: a glob without '/' matches the file name at any
// depth ("*.go" matches "src/x.go"); a glob with a '/' is relative to
// the .editorconfig file's directory, and a leading '/' only anchors
// it ("/src/*.go" and "src/*.go" both match "src/x.go" but not
// "lib/src/x.go"). See the package documentation for the glob syntax.
//
// A glob longer than 4096 bytes, or one that no reference
// implementation can compile either (such as a reversed range
// "[z-a]"), matches nothing.
func Match(glob, name string) bool {
	return compileSection(glob).match(name)
}

// compileSection compiles a section name for matching relative paths.
func compileSection(glob string) *matcher {
	if len(glob) > maxSectionName {
		return &matcher{}
	}
	// The cores remove the backslash of "\#" and "\;" before anything
	// else (a section name cannot hold an unescaped '#' or ';').
	glob = strings.NewReplacer(`\#`, "#", `\;`, ";").Replace(glob)
	slash := !strings.Contains(glob, "/")
	if slash {
		// The cores match "<dir>" + translate("**/" + glob) against
		// "<dir>/<name>", so match the same against "/" + name.
		glob = "**/" + glob
	} else {
		glob = strings.TrimPrefix(glob, "/")
	}
	expr, ranges := translate([]rune(glob))
	re, err := regexp.Compile("(?s)^" + expr + "$")
	if err != nil {
		return &matcher{}
	}
	return &matcher{re: re, ranges: ranges, slash: slash}
}

func (m *matcher) match(name string) bool {
	if m.re == nil {
		return false
	}
	if m.slash {
		name = "/" + name
	}
	sub := m.re.FindStringSubmatchIndex(name)
	if sub == nil {
		return false
	}
	for i, r := range m.ranges {
		s, e := sub[2+2*i], sub[3+2*i]
		if s < 0 {
			continue // inside a brace alternative that did not match
		}
		num := name[s:e]
		if num[0] == '0' {
			return false // the cores reject leading zeros ("060")
		}
		n, ok := new(big.Int).SetString(num, 10)
		if !ok || n.Cmp(r.lo) < 0 || n.Cmp(r.hi) > 0 {
			return false
		}
	}
	return true
}

// quote returns a regular expression matching the rune c literally,
// usable both inside and outside a character class.
func quote(c rune) string {
	if c < utf8.RuneSelf && (c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z') {
		return string(c)
	}
	return fmt.Sprintf(`\x{%x}`, c)
}

// countBraces reports whether pat has as many '{' as '}', counting only
// braces not right after a backslash (the cores' LEFT_BRACE and
// RIGHT_BRACE expressions).
func countBraces(pat []rune) bool {
	n := 0
	for i, c := range pat {
		if i > 0 && pat[i-1] == '\\' {
			continue
		}
		switch c {
		case '{':
			n++
		case '}':
			n--
		}
	}
	return n == 0
}

// translate turns an EditorConfig glob into a Go regular expression
// (without anchors) and the numeric ranges of its capturing groups. It
// follows the translate function of editorconfig-core-py and the
// editorconfig-vim core (which pass the EditorConfig core tests), with
// these deliberate differences, all where the spec is clear and those
// cores are not:
//   - a backslash makes any next character literal ("\*", "\{");
//   - inside a bracket expression every character but ']', '-' and '\'
//     is a member ("[*?]" is a set of two), and a negated set never
//     matches '/';
//   - a '[' with no ']' after it, or with an empty set ("[]", "[!]"),
//     is literal;
//   - {num1..num2} must be the whole brace content.
func translate(pat []rune) (string, []numRange) {
	var b strings.Builder
	var ranges []numRange
	matching := countBraces(pat)
	level := 0
	escaped := false
	n := len(pat)
	var stops []int // braceStops(pat), made at the first '{'
	for i := 0; i < n; i++ {
		c := pat[i]
		if escaped {
			b.WriteString(quote(c))
			escaped = false
			continue
		}
		switch c {
		case '\\':
			escaped = true // a '\' at the end is dropped, as in the cores
		case '*':
			if i+1 < n && pat[i+1] == '*' {
				b.WriteString(".*")
				i++
			} else {
				b.WriteString("[^/]*")
			}
		case '?':
			b.WriteString("[^/]")
		case '[':
			cls, next, kind := bracket(pat, i+1)
			switch kind {
			case bracketClass:
				b.WriteString(cls)
				i = next - 1
			case bracketSlash:
				// As in the cores, "[" up to an unescaped '/' before
				// the ']' is literal ("ab[e/]cd" matches itself).
				for _, r := range pat[i:next] {
					b.WriteString(quote(r))
				}
				i = next - 1
			default:
				b.WriteString(quote('['))
			}
		case '{':
			if stops == nil {
				stops = braceStops(pat)
			}
			pos := stops[i+1]
			comma := pos < n && pat[pos] == ','
			switch {
			case !comma && pos < n:
				inner := pat[i+1 : pos]
				if m := numRangeRE.FindStringSubmatch(string(inner)); m != nil {
					lo, _ := new(big.Int).SetString(m[1], 10)
					hi, _ := new(big.Int).SetString(m[2], 10)
					ranges = append(ranges, numRange{lo, hi})
					b.WriteString(`([+-]?[0-9]+)`)
				} else {
					expr, rs := translate(inner)
					b.WriteString(quote('{') + expr + quote('}'))
					ranges = append(ranges, rs...)
				}
				i = pos
			case matching:
				b.WriteString("(?:")
				level++
			default:
				b.WriteString(quote('{'))
			}
		case ',':
			if level > 0 {
				b.WriteString("|")
			} else {
				b.WriteString(quote(','))
			}
		case '}':
			if level > 0 {
				b.WriteString(")")
				level--
			} else {
				b.WriteString(quote('}'))
			}
		case '/':
			if i+3 < n && pat[i+1] == '*' && pat[i+2] == '*' && pat[i+3] == '/' {
				b.WriteString("(?:/|/.*/)")
				i += 3
			} else {
				b.WriteString("/")
			}
		default:
			b.WriteString(quote(c))
		}
	}
	// A brace left open (the counts match but the order does not, as
	// in "}{a,b") leaves an expression that does not compile, so the
	// section matches nothing; the cores' regular expression fails too.
	return b.String(), ranges
}

// braceStops returns, for each position k of pat, the position of the
// first ',' or '}' at or after k not escaped by a backslash, or
// len(pat). Where a brace starts (just after a '{', never a backslash)
// the escapes read the same as from the start of pat, so one pass
// serves every '{' and a run of them is not quadratic.
func braceStops(pat []rune) []int {
	n := len(pat)
	escaped := make([]bool, n)
	for j := 1; j < n; j++ {
		escaped[j] = pat[j-1] == '\\' && !escaped[j-1]
	}
	stops := make([]int, n+1)
	stops[n] = n
	for k := n - 1; k >= 0; k-- {
		if !escaped[k] && (pat[k] == ',' || pat[k] == '}') {
			stops[k] = k
		} else {
			stops[k] = stops[k+1]
		}
	}
	return stops
}

// negatedExcludesSlash keeps '/' out of "[!...]"; only TestVimOracle
// turns it off, to compare with editorconfig-vim, which lets it match.
var negatedExcludesSlash = true

// Results of bracket.
const (
	bracketLiteral = iota // the '[' is an ordinary character
	bracketClass          // a character class
	bracketSlash          // '[' to an unescaped '/' is literal
)

// bracket translates the bracket expression starting at i (just after
// its '['). It returns the class and the index after its ']'; or
// bracketSlash and the index after a '/' that comes before any ']'; or
// bracketLiteral when no ']' follows or the set is empty ("[]", "[!]").
func bracket(pat []rune, i int) (string, int, int) {
	n := len(pat)
	for j := i; j < n && pat[j] != ']'; j++ {
		if pat[j] == '/' && (j == i || pat[j-1] != '\\') {
			return "", j + 1, bracketSlash
		}
	}
	neg := false
	if i < n && (pat[i] == '!' || pat[i] == '^') {
		neg = true
		i++
	}
	// next reads one member at i, with its escape; ok is false at the
	// end of the pattern.
	next := func(i int) (rune, int, bool) {
		if i >= n {
			return 0, i, false
		}
		if pat[i] == '\\' {
			if i+1 >= n {
				return 0, i, false
			}
			return pat[i+1], i + 2, true
		}
		return pat[i], i + 1, true
	}
	type item struct{ lo, hi rune }
	var items []item
	for i < n && pat[i] != ']' {
		lo, j, ok := next(i)
		if !ok {
			return "", 0, bracketLiteral
		}
		i = j
		// A range "lo-hi" unless the '-' is last before the ']'.
		if i+1 < n && pat[i] == '-' && pat[i+1] != ']' {
			hi, j, ok := next(i + 1)
			if !ok {
				return "", 0, bracketLiteral
			}
			items = append(items, item{lo, hi})
			i = j
			continue
		}
		items = append(items, item{lo, lo})
	}
	if i >= n || len(items) == 0 {
		return "", 0, bracketLiteral
	}
	var b strings.Builder
	b.WriteString("[")
	if neg {
		b.WriteString("^")
		if negatedExcludesSlash {
			b.WriteString("/")
		}
	}
	for _, it := range items {
		if it.lo > it.hi {
			// A reversed range: Python's re and Go's regexp both
			// refuse it. Make the whole glob fail to compile.
			return "[z-a]", i + 1, bracketClass
		}
		b.WriteString(quote(it.lo))
		if it.hi != it.lo {
			b.WriteString("-" + quote(it.hi))
		}
	}
	b.WriteString("]")
	return b.String(), i + 1, bracketClass
}
