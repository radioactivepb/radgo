package message

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// SyntaxError is a pattern that is not valid ICU MessageFormat.
type SyntaxError struct {
	Pos     int // byte offset in the pattern
	Pattern string
	Msg     string
}

// Error implements error.
func (e *SyntaxError) Error() string {
	return fmt.Sprintf("message: %s at offset %d in %q", e.Msg, e.Pos, trunc(e.Pattern, 60))
}

func trunc(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

type node interface{}

type textNode string

type poundNode struct{}

// argNode is {name}, {name, number}, {name, date, short} and the like.
type argNode struct {
	name  string
	kind  string // "", "number", "date", "time"
	style string
	pos   int
}

type selCase struct {
	key string
	msg []node
}

// selectNode is {name, select, ...}.
type selectNode struct {
	name  string
	cases []selCase
	other []node
	pos   int
}

type explicitCase struct {
	num string // the number as written after =
	msg []node
}

// pluralNode is {name, plural, ...} or {name, selectordinal, ...}.
type pluralNode struct {
	name     string
	ordinal  bool
	offset   int64
	explicit []explicitCase
	keywords []selCase // zero, one, two, few, many, in pattern order
	other    []node
	pos      int
}

// Message is a parsed pattern. It is immutable and safe for concurrent use.
type Message struct {
	pattern string
	nodes   []node
}

// Pattern returns the source text.
func (m *Message) Pattern() string { return m.pattern }

const maxNesting = 64

type parser struct {
	s     string
	i     int
	depth int
}

func (p *parser) fail(pos int, format string, a ...any) error {
	return &SyntaxError{Pos: pos, Pattern: p.s, Msg: fmt.Sprintf(format, a...)}
}

// Parse reads an ICU MessageFormat pattern (as in ICU4C/ICU4J, with the
// default ApostropheMode DOUBLE_OPTIONAL): literal text, {arg},
// {arg, number|date|time[, style]}, and the plural, selectordinal and select
// forms with nested messages.
func Parse(pattern string) (*Message, error) {
	if !utf8.ValidString(pattern) {
		return nil, &SyntaxError{Pattern: pattern, Msg: "pattern is not valid UTF-8"}
	}
	p := &parser{s: pattern}
	nodes, err := p.message(ctxTop)
	if err != nil {
		return nil, err
	}
	return &Message{pattern: pattern, nodes: nodes}, nil
}

// MustParse is Parse that panics on a bad pattern, for patterns in source.
func MustParse(pattern string) *Message {
	m, err := Parse(pattern)
	if err != nil {
		panic(err)
	}
	return m
}

type ctxKind int

const (
	ctxTop ctxKind = iota
	ctxPlural
	ctxSelect
)

// message parses text and arguments up to the closing brace of a nested
// message (not consumed by this call's caller before return: it is consumed
// here) or the end of the pattern at top level.
func (p *parser) message(ctx ctxKind) ([]node, error) {
	p.depth++
	defer func() { p.depth-- }()
	if p.depth > maxNesting {
		return nil, p.fail(p.i, "messages are nested more than %d levels", maxNesting)
	}
	var nodes []node
	var lit strings.Builder
	flush := func() {
		if lit.Len() > 0 {
			nodes = append(nodes, textNode(lit.String()))
			lit.Reset()
		}
	}
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\'':
			p.quote(&lit, ctx == ctxPlural)
		case c == '{':
			flush()
			n, err := p.argument()
			if err != nil {
				return nil, err
			}
			nodes = append(nodes, n)
		case c == '}' && ctx != ctxTop:
			p.i++
			flush()
			return nodes, nil
		case c == '#' && ctx == ctxPlural:
			flush()
			nodes = append(nodes, poundNode{})
			p.i++
		default:
			_, w := utf8.DecodeRuneInString(p.s[p.i:])
			lit.WriteString(p.s[p.i : p.i+w])
			p.i += w
		}
	}
	if ctx != ctxTop {
		return nil, p.fail(p.i, "missing closing }")
	}
	flush()
	return nodes, nil
}

// quote handles an apostrophe at p.i. Two make one; one before {, } (or #
// in a plural) starts quoted text up to the next single apostrophe; any
// other is a literal apostrophe.
func (p *parser) quote(lit *strings.Builder, inPlural bool) {
	p.i++ // the apostrophe
	if p.i >= len(p.s) {
		lit.WriteByte('\'')
		return
	}
	switch c := p.s[p.i]; {
	case c == '\'':
		lit.WriteByte('\'')
		p.i++
	case c == '{' || c == '}' || (c == '#' && inPlural):
		for p.i < len(p.s) {
			if p.s[p.i] == '\'' {
				if p.i+1 < len(p.s) && p.s[p.i+1] == '\'' {
					lit.WriteByte('\'')
					p.i += 2
					continue
				}
				p.i++
				return
			}
			lit.WriteByte(p.s[p.i])
			p.i++
		}
	default:
		lit.WriteByte('\'')
	}
}

func isSpace(r rune) bool { return unicode.Is(unicode.Pattern_White_Space, r) }

func (p *parser) skipSpace() {
	for p.i < len(p.s) {
		r, w := utf8.DecodeRuneInString(p.s[p.i:])
		if !isSpace(r) {
			return
		}
		p.i += w
	}
}

// word reads an identifier: anything that is neither pattern whitespace nor
// pattern syntax.
func (p *parser) word() string {
	start := p.i
	for p.i < len(p.s) {
		r, w := utf8.DecodeRuneInString(p.s[p.i:])
		if isSpace(r) || unicode.Is(unicode.Pattern_Syntax, r) {
			break
		}
		p.i += w
	}
	return p.s[start:p.i]
}

// argument parses {name...} at p.i.
func (p *parser) argument() (node, error) {
	start := p.i
	p.i++ // {
	p.skipSpace()
	name := p.word()
	if name == "" {
		return nil, p.fail(p.i, "missing argument name")
	}
	if allDigits(name) && len(name) > 1 && name[0] == '0' {
		return nil, p.fail(p.i, "argument number %q has a leading zero", name)
	}
	p.skipSpace()
	if p.i >= len(p.s) {
		return nil, p.fail(p.i, "unterminated argument")
	}
	if p.s[p.i] == '}' {
		p.i++
		return &argNode{name: name, pos: start}, nil
	}
	if p.s[p.i] != ',' {
		return nil, p.fail(p.i, "expected , or } after the argument name")
	}
	p.i++
	p.skipSpace()
	kind := p.word()
	p.skipSpace()
	if p.i >= len(p.s) {
		return nil, p.fail(p.i, "unterminated argument")
	}
	switch kind {
	case "number", "date", "time":
		a := &argNode{name: name, kind: kind, pos: start}
		switch p.s[p.i] {
		case '}':
			p.i++
			return a, nil
		case ',':
			p.i++
			style, err := p.rawStyle()
			if err != nil {
				return nil, err
			}
			a.style = style
			return a, nil
		}
		return nil, p.fail(p.i, "expected , or } after the argument type")
	case "plural", "selectordinal":
		return p.plural(name, kind == "selectordinal", start)
	case "select":
		return p.selectArg(name, start)
	case "":
		return nil, p.fail(p.i, "missing argument type")
	}
	return nil, p.fail(p.i, "unsupported argument type %q", kind)
}

func allDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return s != ""
}

// rawStyle reads a style up to the argument's closing brace, which it
// consumes. Braces nest and apostrophes quote.
func (p *parser) rawStyle() (string, error) {
	var b strings.Builder
	depth := 0
	for p.i < len(p.s) {
		c := p.s[p.i]
		switch {
		case c == '\'':
			p.quote(&b, false)
			continue
		case c == '{':
			depth++
		case c == '}':
			if depth == 0 {
				p.i++
				return strings.TrimFunc(b.String(), isSpace), nil
			}
			depth--
		}
		b.WriteByte(c)
		p.i++
	}
	return "", p.fail(p.i, "unterminated argument style")
}

func (p *parser) selectArg(name string, start int) (node, error) {
	if p.s[p.i] != ',' {
		return nil, p.fail(p.i, "expected , after select")
	}
	p.i++
	n := &selectNode{name: name, pos: start}
	haveOther := false
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, p.fail(p.i, "unterminated select")
		}
		if p.s[p.i] == '}' {
			p.i++
			break
		}
		key := p.word()
		if key == "" {
			return nil, p.fail(p.i, "expected a selector")
		}
		msg, err := p.subMessage(ctxSelect)
		if err != nil {
			return nil, err
		}
		if key == "other" {
			if haveOther {
				return nil, p.fail(p.i, "duplicate other selector")
			}
			haveOther = true
			n.other = msg
		} else {
			n.cases = append(n.cases, selCase{key, msg})
		}
	}
	if !haveOther {
		return nil, p.fail(p.i, "select has no other case")
	}
	return n, nil
}

func (p *parser) subMessage(ctx ctxKind) ([]node, error) {
	p.skipSpace()
	if p.i >= len(p.s) || p.s[p.i] != '{' {
		return nil, p.fail(p.i, "expected { to start a message")
	}
	p.i++
	return p.message(ctx)
}

func (p *parser) plural(name string, ordinal bool, start int) (node, error) {
	if p.s[p.i] != ',' {
		return nil, p.fail(p.i, "expected , after plural")
	}
	p.i++
	n := &pluralNode{name: name, ordinal: ordinal, pos: start}
	p.skipSpace()
	if strings.HasPrefix(p.s[p.i:], "offset:") {
		p.i += len("offset:")
		p.skipSpace()
		ns := p.i
		for p.i < len(p.s) && p.s[p.i] >= '0' && p.s[p.i] <= '9' {
			p.i++
		}
		v, err := strconv.ParseInt(p.s[ns:p.i], 10, 32)
		if err != nil {
			return nil, p.fail(ns, "invalid plural offset")
		}
		n.offset = v
	}
	haveOther := false
	for {
		p.skipSpace()
		if p.i >= len(p.s) {
			return nil, p.fail(p.i, "unterminated plural")
		}
		if p.s[p.i] == '}' {
			p.i++
			break
		}
		if p.s[p.i] == '=' {
			p.i++
			ns := p.i
			for p.i < len(p.s) && (p.s[p.i] >= '0' && p.s[p.i] <= '9' || p.s[p.i] == '.' || p.s[p.i] == '-') {
				p.i++
			}
			num := p.s[ns:p.i]
			if _, ok := parseDecimal(num); !ok {
				return nil, p.fail(ns, "invalid number after =")
			}
			msg, err := p.subMessage(ctxPlural)
			if err != nil {
				return nil, err
			}
			n.explicit = append(n.explicit, explicitCase{num, msg})
			continue
		}
		key := p.word()
		if key == "" {
			return nil, p.fail(p.i, "expected a plural keyword or =number")
		}
		msg, err := p.subMessage(ctxPlural)
		if err != nil {
			return nil, err
		}
		if key == "other" {
			if haveOther {
				return nil, p.fail(p.i, "duplicate other keyword")
			}
			haveOther = true
			n.other = msg
		} else {
			n.keywords = append(n.keywords, selCase{key, msg})
		}
	}
	if !haveOther {
		return nil, p.fail(p.i, "plural has no other case")
	}
	return n, nil
}
