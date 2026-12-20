package css

import (
	"errors"
	"strings"
)

// A Value is a component value: a preserved token, a function or a
// simple block.
//
// A function has Type [Function], its name in Value and its arguments in
// Children. A simple block has Type [LeftBrace], [LeftBracket] or
// [LeftParen] and its contents in Children. Every other token stands for
// itself and has no children. Pos and EndPos span the whole construct,
// closing bracket included.
type Value struct {
	Token
	Children []Value
}

// IsBlock reports whether v is a simple block opened by the given token
// type ([LeftBrace], [LeftBracket] or [LeftParen]).
func (v Value) IsBlock(open TokenType) bool { return v.Type == open }

// IsFunction reports whether v is a function whose name is an ASCII
// case-insensitive match for name.
func (v Value) IsFunction(name string) bool {
	return v.Type == Function && asciiEqualFold(v.Value, name)
}

// RuleKind tells the three kinds of [Rule] apart.
type RuleKind uint8

const (
	// QualifiedRule is a rule with a prelude and a {}-block, such as a
	// style rule ("a > b { color: red }").
	QualifiedRule RuleKind = iota
	// AtRule is a rule introduced by an at-keyword ("@media", "@import").
	AtRule
	// NestedDeclarations holds declarations that follow a nested rule
	// inside a block; they keep their place in rule order.
	NestedDeclarations
)

// String returns the kind as a lowercase name, such as "qualified-rule".
func (k RuleKind) String() string {
	switch k {
	case QualifiedRule:
		return "qualified-rule"
	case AtRule:
		return "at-rule"
	case NestedDeclarations:
		return "nested-declarations"
	}
	return "RuleKind(?)"
}

// A Rule is a parsed CSS rule (CSS Syntax 5.1). The parser checks only
// syntax: it keeps unknown at-rules, unknown properties and preludes that
// are not valid selectors, leaving their interpretation to the caller.
type Rule struct {
	Kind RuleKind
	// Name is an at-rule's name, without the "@".
	Name string
	// Prelude is everything before the block or the ending semicolon.
	Prelude []Value
	// HasBlock reports whether the rule ends in a {}-block (always true
	// for qualified rules); Block holds that block's raw contents.
	HasBlock bool
	Block    []Value
	// Decls are the declarations at the start of the block, before any
	// child rule. For NestedDeclarations, all of its declarations.
	Decls []Declaration
	// Rules are the child rules in the block, in order. Declarations
	// that follow a child rule appear as NestedDeclarations rules.
	Rules []*Rule
	// Pos is the byte offset of the rule in the preprocessed source.
	Pos int
}

// A Declaration is a name: value pair, optionally !important.
type Declaration struct {
	// Name is the property or descriptor name as written (custom
	// property names are case-sensitive, others are usually compared
	// ASCII case-insensitively).
	Name string
	// Value has leading and trailing whitespace and !important removed.
	Value     []Value
	Important bool
	// OriginalText is the source text of the value of a custom property
	// ("--x"), which CSS keeps as written. It is set only when parsing
	// from text.
	OriginalText string
	// Pos is the byte offset of the declaration in the preprocessed
	// source.
	Pos int
}

// IsCustomProperty reports whether d declares a custom property: its
// name starts with "--".
func (d Declaration) IsCustomProperty() bool { return strings.HasPrefix(d.Name, "--") }

// Errors returned by the single-item entry points.
var (
	ErrEmpty      = errors.New("css: empty input")
	ErrInvalid    = errors.New("css: invalid syntax")
	ErrExtraInput = errors.New("css: unexpected input after the item")
)

// group turns source text into a list of component values: functions
// and simple blocks gather their contents, so the parser works on one
// tree.
func group(src string, unicodeRanges bool) []Value {
	z := &Tokenizer{src: src, UnicodeRanges: unicodeRanges}
	vs, _ := groupUntil(z, EOF, 0)
	return vs
}

// MaxNesting is the deepest nesting of functions and blocks the parser
// builds. Opening tokens deeper than this stay plain tokens, so hostile
// input cannot exhaust the stack; real stylesheets nest a few dozen
// levels at most.
const MaxNesting = 2048

// groupUntil consumes component values until the closing token type
// (or EOF) and returns them with the end offset of the closing token.
func groupUntil(z *Tokenizer, closing TokenType, depth int) ([]Value, int) {
	var vs []Value
	for {
		t := z.Next()
		switch t.Type {
		case EOF:
			return vs, t.EndPos
		case closing:
			return vs, t.EndPos
		case LeftBrace, LeftBracket, LeftParen, Function:
			if depth >= MaxNesting {
				vs = append(vs, Value{Token: t})
				continue
			}
			end := RightParen
			switch t.Type {
			case LeftBrace:
				end = RightBrace
			case LeftBracket:
				end = RightBracket
			}
			v := Value{Token: t}
			v.Children, v.EndPos = groupUntil(z, end, depth+1)
			vs = append(vs, v)
		default:
			vs = append(vs, Value{Token: t})
		}
	}
}

// parser carries the source text, for declaration original text, and
// the error hook used by the conformance tests.
type parser struct {
	src     string
	onError func(string)
}

func (p *parser) error(kind string) {
	if p.onError != nil {
		p.onError(kind)
	}
}

// stream is a token stream over component values.
type stream struct {
	v []Value
	i int
}

func (s *stream) empty() bool { return s.i >= len(s.v) }

func (s *stream) next() *Value {
	if s.i >= len(s.v) {
		return nil
	}
	return &s.v[s.i]
}

func (s *stream) nextType() TokenType {
	if s.i >= len(s.v) {
		return EOF
	}
	return s.v[s.i].Type
}

func (s *stream) skipWhitespace() {
	for s.i < len(s.v) && s.v[s.i].Type == Whitespace {
		s.i++
	}
}

// stylesheetContents is "consume a stylesheet's contents".
func (p *parser) stylesheetContents(s *stream) []*Rule {
	var rules []*Rule
	for {
		switch s.nextType() {
		case Whitespace, CDO, CDC:
			s.i++
		case EOF:
			return rules
		case AtKeyword:
			rules = append(rules, p.atRule(s, false))
		default:
			if r, ok := p.qualifiedRule(s, EOF, false); r != nil {
				rules = append(rules, r)
			} else if !ok {
				p.error("invalid")
			}
		}
	}
}

// atRule is "consume an at-rule". At the syntax level every at-rule is
// valid, so it always returns a rule.
func (p *parser) atRule(s *stream, nested bool) *Rule {
	t := s.next()
	r := &Rule{Kind: AtRule, Name: t.Value, Pos: t.Pos}
	s.i++
	start := s.i
	for {
		switch s.nextType() {
		case Semicolon:
			r.Prelude = s.v[start:s.i]
			s.i++
			return r
		case EOF:
			r.Prelude = s.v[start:s.i]
			return r
		case RightBrace:
			if nested {
				r.Prelude = s.v[start:s.i]
				return r
			}
			s.i++
		case LeftBrace:
			r.Prelude = s.v[start:s.i]
			p.fillBlock(r, s.v[s.i].Children)
			s.i++
			return r
		default:
			s.i++
		}
	}
}

// qualifiedRule is "consume a qualified rule". It returns the rule, or
// nil with ok true for "nothing" and nil with ok false for an invalid
// rule error (which the syntax level never produces) .
func (p *parser) qualifiedRule(s *stream, stop TokenType, nested bool) (r *Rule, ok bool) {
	start := s.i
	pos := 0
	if v := s.next(); v != nil {
		pos = v.Pos
	}
	for {
		tt := s.nextType()
		switch {
		case tt == EOF || (stop != EOF && tt == stop):
			p.error("invalid")
			return nil, true
		case tt == RightBrace:
			if nested {
				p.error("invalid")
				return nil, true
			}
			s.i++
		case tt == LeftBrace:
			prelude := s.v[start:s.i]
			if looksLikeCustomProperty(prelude) {
				if nested {
					p.badDeclarationRemnants(s, true)
				} else {
					s.i++
				}
				p.error("invalid")
				return nil, true
			}
			r := &Rule{Kind: QualifiedRule, Prelude: prelude, Pos: pos}
			p.fillBlock(r, s.v[s.i].Children)
			s.i++
			return r, true
		default:
			s.i++
		}
	}
}

// looksLikeCustomProperty reports whether a prelude starts with an ident
// beginning with "--" followed by a colon (ignoring whitespace).
func looksLikeCustomProperty(prelude []Value) bool {
	i := 0
	for i < len(prelude) && prelude[i].Type == Whitespace {
		i++
	}
	if i >= len(prelude) || prelude[i].Type != Ident || !strings.HasPrefix(prelude[i].Value, "--") {
		return false
	}
	i++
	for i < len(prelude) && prelude[i].Type == Whitespace {
		i++
	}
	return i < len(prelude) && prelude[i].Type == Colon
}

// fillBlock parses a {}-block's contents into r.
func (p *parser) fillBlock(r *Rule, block []Value) {
	hook := p.onError
	p.onError = nil // the test hook reports top-level errors only
	defer func() { p.onError = hook }()
	r.HasBlock = true
	if block == nil {
		block = []Value{}
	}
	r.Block = block
	r.Decls, r.Rules = p.blockContents(&stream{v: block})
}

// blockContents is "consume a block's contents", returning the leading
// declarations and the child rules (later declaration runs become
// NestedDeclarations rules).
func (p *parser) blockContents(s *stream) ([]Declaration, []*Rule) {
	var (
		first []Declaration
		rules []*Rule
		decls []Declaration
		any   bool // a rule or declaration list has been emitted
	)
	flush := func() {
		if len(decls) == 0 {
			return
		}
		if !any {
			first = decls
		} else {
			rules = append(rules, &Rule{Kind: NestedDeclarations, Decls: decls, Pos: decls[0].Pos})
		}
		any = true
		decls = nil
	}
	for {
		switch s.nextType() {
		case Whitespace, Semicolon:
			s.i++
		case EOF, RightBrace:
			flush()
			return first, rules
		case AtKeyword:
			flush()
			rules = append(rules, p.atRule(s, true))
			any = true
		default:
			mark := s.i
			if d, ok := p.declaration(s, true, true); ok {
				decls = append(decls, d)
				continue
			}
			s.i = mark
			r, ok := p.qualifiedRule(s, Semicolon, true)
			switch {
			case r != nil:
				flush()
				rules = append(rules, r)
				any = true
			case !ok:
				flush()
			}
		}
	}
}

// declaration is "consume a declaration". When retry is set the caller
// restores the stream on failure and reparses as a rule, so the
// remnants of a bad declaration need not be consumed, and a non-custom
// value that mixes a {}-block with anything else fails as soon as that
// is certain (the early exits of the specification's implementation
// note). Both keep block parsing linear.
func (p *parser) declaration(s *stream, nested, retry bool) (Declaration, bool) {
	fail := func() (Declaration, bool) {
		if !retry {
			p.badDeclarationRemnants(s, nested)
		}
		return Declaration{}, false
	}
	v := s.next()
	if v.Type != Ident {
		return fail()
	}
	d := Declaration{Name: v.Value, Pos: v.Pos}
	s.i++
	s.skipWhitespace()
	if s.nextType() != Colon {
		return fail()
	}
	s.i++
	s.skipWhitespace()
	start := s.i
	if retry && !d.IsCustomProperty() {
		brace, other := false, false
		for {
			tt := s.nextType()
			if tt == EOF || tt == Semicolon || tt == RightBrace {
				break
			}
			switch v := &s.v[s.i]; {
			case tt == LeftBrace:
				if brace {
					other = true
				}
				brace = true
			case tt == Whitespace, v.IsDelim('!'), v.IsIdent("important"):
			default:
				other = true
			}
			if brace && other {
				return Declaration{}, false
			}
			s.i++
		}
	} else {
		p.componentValues(s, Semicolon, nested)
	}
	val := s.v[start:s.i]

	// !important: the last two non-whitespace values.
	end := len(val)
	for end > 0 && val[end-1].Type == Whitespace {
		end--
	}
	if end > 0 && val[end-1].IsIdent("important") {
		j := end - 1
		for j > 0 && val[j-1].Type == Whitespace {
			j--
		}
		if j > 0 && val[j-1].IsDelim('!') {
			d.Important = true
			val = val[:j-1]
		}
	}
	for len(val) > 0 && val[len(val)-1].Type == Whitespace {
		val = val[:len(val)-1]
	}
	if len(val) == 0 {
		val = []Value{}
	}
	d.Value = val

	switch {
	case d.IsCustomProperty():
		if p.src != "" && len(val) > 0 {
			d.OriginalText = p.src[val[0].Pos:val[len(val)-1].EndPos]
		}
	case hasBraceBlockAndMore(val):
		return Declaration{}, false
	case asciiEqualFold(d.Name, "unicode-range") && p.src != "" && s.i > start:
		// Re-tokenize the value's source with unicode ranges allowed.
		z := &Tokenizer{src: p.src[:s.v[s.i-1].EndPos], pos: s.v[start].Pos, UnicodeRanges: true}
		vs, _ := groupUntil(z, EOF, 0)
		for len(vs) > 0 && vs[len(vs)-1].Type == Whitespace {
			vs = vs[:len(vs)-1]
		}
		if d.Important && len(vs) > 0 {
			// Drop "!important" again from the re-tokenized value.
			e := len(vs)
			if vs[e-1].IsIdent("important") {
				e--
				for e > 0 && vs[e-1].Type == Whitespace {
					e--
				}
				if e > 0 && vs[e-1].IsDelim('!') {
					vs = vs[:e-1]
				}
			}
			for len(vs) > 0 && vs[len(vs)-1].Type == Whitespace {
				vs = vs[:len(vs)-1]
			}
		}
		d.Value = vs
	}
	return d, true
}

// hasBraceBlockAndMore reports whether a declaration value contains a
// top-level {}-block together with any other non-whitespace value.
func hasBraceBlockAndMore(val []Value) bool {
	brace, other := false, false
	for i := range val {
		switch val[i].Type {
		case LeftBrace:
			brace = true
		case Whitespace:
		default:
			other = true
		}
	}
	return brace && (other || countType(val, LeftBrace) > 1)
}

func countType(val []Value, t TokenType) int {
	n := 0
	for i := range val {
		if val[i].Type == t {
			n++
		}
	}
	return n
}

// badDeclarationRemnants is "consume the remnants of a bad declaration".
func (p *parser) badDeclarationRemnants(s *stream, nested bool) {
	for {
		switch s.nextType() {
		case EOF:
			return
		case Semicolon:
			s.i++
			return
		case RightBrace:
			if nested {
				return
			}
			s.i++
		default:
			s.i++
		}
	}
}

// componentValues is "consume a list of component values": it advances
// s to the stop token, EOF, or (when nested) a "}".
func (p *parser) componentValues(s *stream, stop TokenType, nested bool) {
	for {
		tt := s.nextType()
		switch {
		case tt == EOF || (stop != EOF && tt == stop):
			return
		case tt == RightBrace && nested:
			return
		default:
			s.i++
		}
	}
}

// ParseStylesheet parses a stylesheet from text ("parse a stylesheet",
// CSS Syntax 5.4.3). It never fails: invalid parts are dropped as the
// specification's error recovery requires.
func ParseStylesheet(src string) []*Rule {
	src = Preprocess(src)
	p := &parser{src: src}
	return p.stylesheetContents(&stream{v: group(src, false)})
}

// ParseRule parses a single rule ("parse a rule"), as insertRule() does.
// It returns [ErrEmpty] for blank input, [ErrInvalid] when no rule could
// be parsed and [ErrExtraInput] when something follows the rule.
func ParseRule(src string) (*Rule, error) {
	src = Preprocess(src)
	p := &parser{src: src}
	s := &stream{v: group(src, false)}
	s.skipWhitespace()
	if s.empty() {
		return nil, ErrEmpty
	}
	var r *Rule
	if s.nextType() == AtKeyword {
		r = p.atRule(s, false)
	} else {
		r, _ = p.qualifiedRule(s, EOF, false)
		if r == nil {
			return nil, ErrInvalid
		}
	}
	s.skipWhitespace()
	if !s.empty() {
		return nil, ErrExtraInput
	}
	return r, nil
}

// ParseDeclaration parses a single declaration ("parse a declaration"),
// as @supports conditions do. It returns ErrEmpty for blank input,
// ErrInvalid when no declaration could be parsed and ErrExtraInput when
// something follows it.
func ParseDeclaration(src string) (Declaration, error) {
	src = Preprocess(src)
	p := &parser{src: src}
	s := &stream{v: group(src, false)}
	s.skipWhitespace()
	if s.empty() {
		return Declaration{}, ErrEmpty
	}
	d, ok := p.declaration(s, false, false)
	if !ok {
		return Declaration{}, ErrInvalid
	}
	s.skipWhitespace()
	if !s.empty() {
		return Declaration{}, ErrExtraInput
	}
	return d, nil
}

// ParseDeclarations parses a list of declarations, such as the contents
// of an HTML style attribute ("parse a list of declarations"). At-rules
// and invalid declarations are skipped.
func ParseDeclarations(src string) []Declaration {
	src = Preprocess(src)
	p := &parser{src: src}
	s := &stream{v: group(src, false)}
	var decls []Declaration
	for !s.empty() {
		s.skipWhitespace()
		switch s.nextType() {
		case EOF:
		case Semicolon:
			s.i++
		case AtKeyword:
			p.atRule(s, false)
		default:
			if d, ok := p.declaration(s, false, false); ok {
				decls = append(decls, d)
			}
		}
	}
	return decls
}

// ParseBlockContents parses text as the inside of a {}-block, where
// declarations and nested rules mix (CSS Nesting). It returns the
// leading declarations and the rules that follow, with later
// declarations wrapped in NestedDeclarations rules.
func ParseBlockContents(src string) ([]Declaration, []*Rule) {
	src = Preprocess(src)
	p := &parser{src: src}
	return p.blockContents(&stream{v: group(src, false)})
}

// ParseComponentValue parses exactly one component value, surrounded by
// optional whitespace ("parse a component value"). It returns ErrEmpty
// for blank input and ErrExtraInput when more than one value follows.
func ParseComponentValue(src string) (Value, error) {
	s := &stream{v: group(Preprocess(src), false)}
	s.skipWhitespace()
	if s.empty() {
		return Value{}, ErrEmpty
	}
	v := *s.next()
	s.i++
	s.skipWhitespace()
	if !s.empty() {
		return Value{}, ErrExtraInput
	}
	return v, nil
}

// ParseComponentValues parses text into a list of component values
// ("parse a list of component values"), as for a selector, a media query
// list or a presentational attribute.
func ParseComponentValues(src string) []Value {
	return group(Preprocess(src), false)
}

// ParseCommaList parses text into comma-separated groups of component
// values ("parse a comma-separated list of component values").
func ParseCommaList(src string) [][]Value {
	return SplitCommas(group(Preprocess(src), false))
}

// SplitCommas splits a list of component values at its top-level commas.
// The groups alias vs. An empty list gives no groups; a trailing comma
// gives a final empty group.
func SplitCommas(vs []Value) [][]Value {
	var groups [][]Value
	if len(vs) == 0 {
		return nil
	}
	start := 0
	for i := range vs {
		if vs[i].Type == Comma {
			groups = append(groups, vs[start:i])
			start = i + 1
		}
	}
	return append(groups, vs[start:])
}

// ParseBlock parses already-grouped component values, such as a rule's
// raw Block, as block contents. Custom property declarations have no
// OriginalText, since the source is not known.
func ParseBlock(block []Value) ([]Declaration, []*Rule) {
	p := &parser{}
	return p.blockContents(&stream{v: block})
}

// TrimWhitespace returns vs without leading and trailing whitespace
// tokens.
func TrimWhitespace(vs []Value) []Value {
	for len(vs) > 0 && vs[0].Type == Whitespace {
		vs = vs[1:]
	}
	for len(vs) > 0 && vs[len(vs)-1].Type == Whitespace {
		vs = vs[:len(vs)-1]
	}
	return vs
}
