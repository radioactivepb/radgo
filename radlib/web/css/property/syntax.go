package property

import (
	"errors"
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A Syntax is a parsed CSS value definition (CSS Values 4, section 2),
// such as "[ <length-percentage> | auto ]{1,4}" or "<color> || <line-style>".
type Syntax struct {
	root *node
	src  string
}

// String returns the definition the syntax was parsed from.
func (s *Syntax) String() string { return s.src }

type nodeKind uint8

const (
	kwNode      nodeKind = iota // keyword
	litNode                     // literal character: , / ; : etc.
	typeNode                    // <type> or <type [min,max]>
	propNode                    // <'property'>
	fnNode                      // name( ... )
	parenNode                   // ( ... ), a parenthesized block
	bracketNode                 // '[' ... ']', a [] block
	seqNode                     // a b c
	allNode                     // a && b
	anyNode                     // a || b
	oneNode                     // a | b
	multNode                    // a* a+ a? a{m,n} a# a#{m,n}
)

type node struct {
	kind     nodeKind
	name     string // keyword, type, property or function name; literal text
	min, max float64
	hasRange bool
	kids     []*node
	// multNode
	lo, hi int // hi < 0: unbounded
	hash   bool
	// a group followed by "!" must match at least one token
	required bool
}

// ErrSyntaxDefinition reports an unparsable value definition.
var ErrSyntaxDefinition = errors.New("property: invalid value definition syntax")

// ParseSyntax parses a CSS value definition.
func ParseSyntax(def string) (*Syntax, error) {
	p := &synParser{s: def}
	n, err := p.parseOne()
	if err != nil {
		return nil, err
	}
	p.skipSpace()
	if p.i != len(p.s) {
		return nil, ErrSyntaxDefinition
	}
	return &Syntax{root: n, src: def}, nil
}

// MustParseSyntax is ParseSyntax that panics on error.
func MustParseSyntax(def string) *Syntax {
	s, err := ParseSyntax(def)
	if err != nil {
		panic(err.Error() + ": " + def)
	}
	return s
}

type synParser struct {
	s     string
	i     int
	depth int
}

func (p *synParser) skipSpace() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n') {
		p.i++
	}
}

func (p *synParser) peek(tok string) bool {
	p.skipSpace()
	return strings.HasPrefix(p.s[p.i:], tok)
}

// parseOne parses alternatives joined by "|" (lowest precedence).
func (p *synParser) parseOne() (*node, error) {
	return p.parseBinary(oneNode, "|", func() (*node, error) {
		return p.parseBinary(anyNode, "||", func() (*node, error) {
			return p.parseBinary(allNode, "&&", p.parseSeq)
		})
	})
}

func (p *synParser) parseBinary(kind nodeKind, op string, sub func() (*node, error)) (*node, error) {
	first, err := sub()
	if err != nil {
		return nil, err
	}
	kids := []*node{first}
	for {
		p.skipSpace()
		if !strings.HasPrefix(p.s[p.i:], op) {
			break
		}
		// "|" must not take the first half of "||".
		if op == "|" && strings.HasPrefix(p.s[p.i:], "||") {
			break
		}
		if op == "&&" || op == "||" || op == "|" {
			p.i += len(op)
		}
		n, err := sub()
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
	}
	if len(kids) == 1 {
		return first, nil
	}
	return &node{kind: kind, kids: kids}, nil
}

func (p *synParser) parseSeq() (*node, error) {
	var kids []*node
	for {
		p.skipSpace()
		if p.i >= len(p.s) || p.peek("|") || p.peek("&&") || p.peek("]") || p.peek(")") {
			break
		}
		n, err := p.parseTerm()
		if err != nil {
			return nil, err
		}
		kids = append(kids, n)
	}
	kids = groupBrackets(kids)
	switch len(kids) {
	case 0:
		return nil, ErrSyntaxDefinition
	case 1:
		return kids[0], nil
	}
	return &node{kind: seqNode, kids: kids}, nil
}

// groupBrackets turns the literals '[' ... ']' in a sequence into a
// node that matches a [] block, since the tokenizer groups brackets.
func groupBrackets(kids []*node) []*node {
	for i, k := range kids {
		if k.kind != litNode || k.name != "[" {
			continue
		}
		for j := i + 1; j < len(kids); j++ {
			if kids[j].kind == litNode && kids[j].name == "]" {
				inner := &node{kind: seqNode, kids: groupBrackets(kids[i+1 : j])}
				b := &node{kind: bracketNode, kids: []*node{inner}}
				if len(inner.kids) == 0 {
					b.kids = nil
				}
				out := append(append(append([]*node{}, kids[:i]...), b), groupBrackets(kids[j+1:])...)
				return out
			}
		}
	}
	return kids
}

func (p *synParser) parseTerm() (*node, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > 100 {
		return nil, ErrSyntaxDefinition
	}
	p.skipSpace()
	var n *node
	c := p.s[p.i]
	switch {
	case c == '[':
		p.i++
		inner, err := p.parseOne()
		if err != nil {
			return nil, err
		}
		if !p.peek("]") {
			return nil, ErrSyntaxDefinition
		}
		p.i++
		n = &node{kind: seqNode, kids: []*node{inner}}
		if p.i < len(p.s) && p.s[p.i] == '!' {
			p.i++
			n.required = true
		}
	case c == '(':
		p.i++
		pn := &node{kind: parenNode}
		if !p.peek(")") {
			inner, err := p.parseOne()
			if err != nil {
				return nil, err
			}
			pn.kids = []*node{inner}
		}
		if !p.peek(")") {
			return nil, ErrSyntaxDefinition
		}
		p.i++
		n = pn
	case c == '<':
		// Find the matching '>' (generic types nest: <boolean-expr[ <x> ]>).
		end, level := -1, 0
		for j := p.i; j < len(p.s); j++ {
			if p.s[j] == '<' {
				level++
			} else if p.s[j] == '>' {
				level--
				if level == 0 {
					end = j - p.i
					break
				}
			}
		}
		if end < 0 {
			return nil, ErrSyntaxDefinition
		}
		body := strings.TrimSpace(p.s[p.i+1 : p.i+end])
		p.i += end + 1
		var err error
		n, err = parseTypeRef(body)
		if err != nil {
			return nil, err
		}
	case c == '\'':
		// Quoted literal such as '[' or ','.
		end := strings.IndexByte(p.s[p.i+1:], '\'')
		if end < 0 {
			return nil, ErrSyntaxDefinition
		}
		n = &node{kind: litNode, name: p.s[p.i+1 : p.i+1+end]}
		p.i += end + 2
	case c == ',' || c == '/' || c == ':' || c == ';':
		n = &node{kind: litNode, name: string(c)}
		p.i++
	case isNameByte(c) || c == '-' || c >= 0x80:
		start := p.i
		for p.i < len(p.s) && (isNameByte(p.s[p.i]) || p.s[p.i] == '-' || p.s[p.i] >= 0x80) {
			p.i++
		}
		name := p.s[start:p.i]
		if p.i < len(p.s) && p.s[p.i] == '(' {
			p.i++
			fn := &node{kind: fnNode, name: strings.ToLower(name)}
			p.skipSpace()
			if !p.peek(")") {
				inner, err := p.parseOne()
				if err != nil {
					return nil, err
				}
				fn.kids = []*node{inner}
			}
			if !p.peek(")") {
				return nil, ErrSyntaxDefinition
			}
			p.i++
			n = fn
		} else {
			n = &node{kind: kwNode, name: strings.ToLower(name)}
		}
	default:
		// Other single characters are literals ("%" in some legacy
		// grammars, "(" in functional notations written out).
		_, size := utf8.DecodeRuneInString(p.s[p.i:])
		n = &node{kind: litNode, name: p.s[p.i : p.i+size]}
		p.i += size
	}
	return p.parseMultipliers(n)
}

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_'
}

func (p *synParser) parseMultipliers(n *node) (*node, error) {
	for p.i < len(p.s) {
		m := &node{kind: multNode, kids: []*node{n}}
		switch p.s[p.i] {
		case '*':
			m.lo, m.hi = 0, -1
			p.i++
		case '+':
			m.lo, m.hi = 1, -1
			p.i++
		case '?':
			m.lo, m.hi = 0, 1
			p.i++
		case '#':
			m.lo, m.hi, m.hash = 1, -1, true
			p.i++
			if p.i < len(p.s) && p.s[p.i] == '{' {
				lo, hi, err := p.braces()
				if err != nil {
					return nil, err
				}
				m.lo, m.hi = lo, hi
			}
		case '{':
			lo, hi, err := p.braces()
			if err != nil {
				return nil, err
			}
			m.lo, m.hi = lo, hi
		case '!':
			n.required = true
			p.i++
			continue
		default:
			return n, nil
		}
		n = m
	}
	return n, nil
}

// braces parses {A}, {A,} or {A,B}.
func (p *synParser) braces() (int, int, error) {
	end := strings.IndexByte(p.s[p.i:], '}')
	if end < 0 {
		return 0, 0, ErrSyntaxDefinition
	}
	body := p.s[p.i+1 : p.i+end]
	p.i += end + 1
	a, b, comma := strings.Cut(body, ",")
	lo, err := strconv.Atoi(strings.TrimSpace(a))
	if err != nil {
		return 0, 0, ErrSyntaxDefinition
	}
	if !comma {
		return lo, lo, nil
	}
	if strings.TrimSpace(b) == "" {
		return lo, -1, nil
	}
	hi, err := strconv.Atoi(strings.TrimSpace(b))
	if err != nil || hi < lo {
		return 0, 0, ErrSyntaxDefinition
	}
	return lo, hi, nil
}

// parseTypeRef parses the inside of <...>: a type, a type with a range,
// or a quoted property name.
func parseTypeRef(body string) (*node, error) {
	if strings.HasPrefix(body, "'") && strings.HasSuffix(body, "'") && len(body) >= 2 {
		return &node{kind: propNode, name: strings.ToLower(body[1 : len(body)-1])}, nil
	}
	name, rng, has := strings.Cut(body, "[")
	n := &node{kind: typeNode, name: strings.ToLower(strings.TrimSpace(name))}
	if has && strings.Contains(rng, "<") {
		// A generic type such as <boolean-expr[ <if-test> ]>: keep the
		// name; such types are resolved by overrides or not at all.
		return n, nil
	}
	if has {
		rng = strings.TrimSuffix(strings.TrimSpace(rng), "]")
		a, b, ok := strings.Cut(rng, ",")
		if !ok {
			return nil, ErrSyntaxDefinition
		}
		lo, ok1 := rangeBound(a)
		hi, ok2 := rangeBound(b)
		if !ok1 || !ok2 {
			return nil, ErrSyntaxDefinition
		}
		n.min, n.max, n.hasRange = lo, hi, true
	}
	return n, nil
}

// rangeBound parses a range bound: a number with an optional unit (the
// unit is ignored; bounds are 0 or infinite in practice), "∞" or "-∞".
func rangeBound(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	switch s {
	case "∞", "+∞", "inf":
		return math.Inf(1), true
	case "-∞", "−∞":
		return math.Inf(-1), true
	}
	end := 0
	for end < len(s) && (s[end] == '-' || s[end] == '+' || s[end] == '.' || s[end] >= '0' && s[end] <= '9') {
		end++
	}
	v, err := strconv.ParseFloat(s[:end], 64)
	return v, err == nil
}
