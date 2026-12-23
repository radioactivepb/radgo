package glob

import (
	"regexp"
	"strconv"
	"unicode/utf8"
)

// Item kinds of a parsed pattern.
const (
	itemChar  = iota // one literal character
	itemAny          // '?'
	itemClass        // a bracket expression
	itemStar         // one '*'
	itemSlash        // '/', or the escaped "\/"
)

// item is one matching element of a pattern, with its source span.
type item struct {
	kind       uint8
	lit        string // itemChar: the character's bytes
	r          rune   // itemChar: the character, see charAt
	cls        *class // itemClass
	esc        bool   // itemSlash: written "\/"
	start, end int    // the source text of the item
}

// node is an item or a brace alternation.
type node struct {
	alt  bool
	it   item
	alts [][]node
}

// class is a bracket expression.
type class struct {
	negate bool
	ranges []rune // pairs lo, hi
	named  []string
}

// limitError is an error over a limit; it matches ErrTooLarge and, for
// patterns, ErrBadPattern.
type limitError struct {
	msg string
	bad bool
}

func (e *limitError) Error() string { return "glob: limit exceeded: " + e.msg }

func (e *limitError) Unwrap() []error {
	if e.bad {
		return []error{ErrTooLarge, ErrBadPattern}
	}
	return []error{ErrTooLarge}
}

// parser reads a pattern into nodes.
type parser struct {
	src      string
	bytes    bool // characters are bytes (Ignore), not UTF-8 runes
	braces   bool
	maxDepth int
}

// charAt returns the character at s[i]: its value, which for a byte that
// is not valid UTF-8 (or any byte above 0x7F in byte mode) is 0x110000
// plus the byte, out of Unicode's range, and its length.
func charAt(s string, i int, bytes bool) (rune, int) {
	c := s[i]
	if c < utf8.RuneSelf {
		return rune(c), 1
	}
	if bytes {
		return 0x110000 + rune(c), 1
	}
	r, n := utf8.DecodeRuneInString(s[i:])
	if r == utf8.RuneError && n == 1 {
		return 0x110000 + rune(c), 1
	}
	return r, n
}

func (p *parser) syntax(pos int, msg string) error {
	return &SyntaxError{Offset: pos, Pattern: p.src, Msg: msg}
}

// parse parses the whole pattern.
func (p *parser) parse() ([]node, error) {
	nodes, _, err := p.seq(0, 0, false)
	return nodes, err
}

// seq parses items from s[i] up to the end, or, inside braces, up to a
// ',' or '}' at this level. It returns the nodes and where it stopped.
func (p *parser) seq(i, depth int, inBrace bool) ([]node, int, error) {
	s := p.src
	var nodes []node
	add := func(it item) { nodes = append(nodes, node{it: it}) }
	for i < len(s) {
		c := s[i]
		switch {
		case inBrace && (c == ',' || c == '}'):
			return nodes, i, nil
		case c == '\\':
			if i+1 == len(s) {
				return nil, 0, p.syntax(i, "trailing backslash")
			}
			r, n := charAt(s, i+1, p.bytes)
			if r == '/' {
				add(item{kind: itemSlash, esc: true, start: i, end: i + 2})
			} else {
				add(item{kind: itemChar, lit: s[i+1 : i+1+n], r: r, start: i, end: i + 1 + n})
			}
			i += 1 + n
		case c == '*':
			add(item{kind: itemStar, start: i, end: i + 1})
			i++
		case c == '?':
			add(item{kind: itemAny, start: i, end: i + 1})
			i++
		case c == '/':
			add(item{kind: itemSlash, start: i, end: i + 1})
			i++
		case c == '[':
			cls, j, err := p.bracket(i)
			if err != nil {
				return nil, 0, err
			}
			add(item{kind: itemClass, cls: cls, start: i, end: j})
			i = j
		case c == '{' && p.braces:
			if depth+1 > p.maxDepth {
				return nil, 0, &limitError{"braces nested deeper than " + strconv.Itoa(p.maxDepth), true}
			}
			var alts [][]node
			j := i + 1
			for {
				alt, k, err := p.seq(j, depth+1, true)
				if err != nil {
					return nil, 0, err
				}
				alts = append(alts, alt)
				if k == len(s) {
					return nil, 0, p.syntax(i, "unclosed '{'")
				}
				j = k + 1
				if s[k] == '}' {
					break
				}
			}
			if len(alts) > 1 {
				nodes = append(nodes, node{alt: true, alts: alts})
			} else {
				if reSequence.MatchString(s[i+1 : j-1]) {
					return nil, 0, p.syntax(i, "brace sequence expressions are not supported")
				}
				// No comma: the braces are literal, as in bash.
				add(item{kind: itemChar, lit: "{", r: '{', start: i, end: i + 1})
				nodes = append(nodes, alts[0]...)
				add(item{kind: itemChar, lit: "}", r: '}', start: j - 1, end: j})
			}
			i = j
		default:
			r, n := charAt(s, i, p.bytes)
			add(item{kind: itemChar, lit: s[i : i+n], r: r, start: i, end: i + n})
			i += n
		}
	}
	return nodes, i, nil
}

// reSequence matches bash's brace sequence expressions, "1..9",
// "a..z", "1..9..2".
var reSequence = regexp.MustCompile(`^(?:-?[0-9]+\.\.-?[0-9]+|[a-zA-Z]\.\.[a-zA-Z])(?:\.\.-?[0-9]+)?$`)

var classNames = map[string]bool{
	"alnum": true, "alpha": true, "blank": true, "cntrl": true, "digit": true, "graph": true,
	"lower": true, "print": true, "punct": true, "space": true, "upper": true, "xdigit": true,
}

// bracket parses the bracket expression starting at s[i] == '['.
func (p *parser) bracket(i int) (*class, int, error) {
	s := p.src
	cls := &class{}
	j := i + 1
	if j < len(s) && (s[j] == '!' || s[j] == '^') {
		cls.negate = true
		j++
	}
	first, afterRange := true, false
	// char reads one member character at s[j], unescaping.
	char := func() (rune, bool) {
		if s[j] == '\\' {
			if j+1 == len(s) {
				return 0, false
			}
			j++
		}
		r, n := charAt(s, j, p.bytes)
		j += n
		return r, true
	}
	for {
		if j >= len(s) {
			return nil, 0, p.syntax(i, "unclosed '['")
		}
		if s[j] == ']' && !first {
			return cls, j + 1, nil
		}
		first = false
		if s[j] == '[' && j+1 < len(s) && s[j+1] == ':' {
			// As git's wildmatch: the name runs to the first ']', which
			// must follow a ':'; otherwise '[' is an ordinary member.
			if k := indexFrom(s, j+2, "]"); k > j+2 && s[k-1] == ':' {
				name := s[j+2 : k-1]
				if !classNames[name] {
					return nil, 0, p.syntax(j, "unknown class [:"+name+":]")
				}
				cls.named = append(cls.named, name)
				j = k + 1
				afterRange = false
				continue
			}
		}
		if s[j] == '-' && afterRange {
			cls.ranges = append(cls.ranges, '-', '-')
			j++
			afterRange = false
			continue
		}
		lo, ok := char()
		if !ok {
			return nil, 0, p.syntax(i, "unclosed '['")
		}
		hi := lo
		afterRange = false
		if j+1 < len(s) && s[j] == '-' && s[j+1] != ']' {
			j++
			if hi, ok = char(); !ok {
				return nil, 0, p.syntax(i, "unclosed '['")
			}
			afterRange = true
		}
		if hi < lo {
			// git compares the first character before it sees the
			// '-', so a reversed range matches just that character.
			hi = lo
		}
		cls.ranges = append(cls.ranges, lo, hi)
	}
}

func indexFrom(s string, i int, sub string) int {
	for k := i; k+len(sub) <= len(s); k++ {
		if s[k:k+len(sub)] == sub {
			return k
		}
	}
	return -1
}

// expansions counts the brace expansions of nodes, saturating at limit+1.
func expansions(nodes []node, limit int) int64 {
	// In int64, so that limit+1 does not overflow an int on 32-bit
	// platforms, where limit may be MaxInt32.
	over := int64(limit) + 1
	n := int64(1)
	for _, nd := range nodes {
		if !nd.alt {
			continue
		}
		sum := int64(0)
		for _, a := range nd.alts {
			sum = min(sum+expansions(a, limit), over)
		}
		n = min(n*sum, over)
	}
	return n
}

// expand returns the brace expansions of nodes as source text.
func expand(src string, nodes []node) []string {
	out := []string{""}
	for _, nd := range nodes {
		if !nd.alt {
			for k := range out {
				out[k] += src[nd.it.start:nd.it.end]
			}
			continue
		}
		var alts []string
		for _, a := range nd.alts {
			alts = append(alts, expand(src, a)...)
		}
		next := make([]string, 0, len(out)*len(alts))
		for _, o := range out {
			for _, a := range alts {
				next = append(next, o+a)
			}
		}
		out = next
	}
	return out
}
