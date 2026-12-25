package po

import (
	"fmt"
	"strconv"
	"strings"
)

// Bounds on a Plural-Forms header. They are fixed, not options: real
// expressions are a few dozen bytes and a handful of forms.
const (
	// MaxPlurals is the largest nplurals a Plural-Forms header may
	// declare, and the most msgstr[N] forms an entry may have.
	MaxPlurals = 32
	// MaxPluralExprLength is the longest plural expression accepted, in
	// bytes.
	MaxPluralExprLength = 4096
	// maxPluralDepth bounds the parser's recursion (and so the tree's
	// depth): parentheses, unary ! and the ?: chain each count.
	maxPluralDepth = 64
)

// PluralForms is a parsed Plural-Forms header: the number of forms and the
// C expression that picks one for a count n. Use ParsePluralForms; the
// zero PluralForms has one form and picks it for every n.
type PluralForms struct {
	// N is nplurals, from 1 to MaxPlurals.
	N int
	// Expr is the plural expression as written in the header.
	Expr string

	root *pnode
}

// germanic is the rule gettext uses when a file has no Plural-Forms.
const germanic = "nplurals=2; plural=(n != 1);"

// ParsePluralForms parses a Plural-Forms header value such as
// "nplurals=3; plural=(n%10==1 && n%100!=11 ? 0 : n != 0 ? 1 : 2);".
// The expression is GNU gettext's C subset: the variable n, decimal
// constants, parentheses, ! (unary), * / %, + -, < > <= >=, == !=, &&, ||
// and ?:, with C precedence. What follows once both nplurals and plural
// have been read is ignored, as gettext ignores it (real headers end in
// a stray "\n" written out as two characters). An invalid header returns
// an error wrapping ErrPluralForms.
func ParsePluralForms(s string) (*PluralForms, error) {
	var nplurals, expr string
	var haveN, haveE bool
	for _, part := range strings.Split(s, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, ok := strings.Cut(part, "=")
		if !ok {
			return nil, pluralErr("%q has no =", part)
		}
		switch strings.TrimSpace(k) {
		case "nplurals":
			nplurals, haveN = strings.TrimSpace(v), true
		case "plural":
			expr, haveE = strings.TrimSpace(v), true
		}
		if haveN && haveE {
			break
		}
	}
	if !haveN || !haveE {
		return nil, pluralErr("nplurals or plural missing in %q", s)
	}
	n, err := strconv.Atoi(nplurals)
	if err != nil || n < 1 || n > MaxPlurals {
		return nil, pluralErr("nplurals %q is not 1 to %d", nplurals, MaxPlurals)
	}
	root, err := parsePluralExpr(expr)
	if err != nil {
		return nil, err
	}
	return &PluralForms{N: n, Expr: expr, root: root}, nil
}

// Index returns the form for count n, from 0 to N-1. Arithmetic is
// unsigned 64-bit, as GNU gettext's on 64-bit systems; division or
// remainder by zero gives 0, and a result outside 0 to N-1 gives 0, as
// gettext does.
func (p *PluralForms) Index(n uint64) int {
	if p == nil || p.root == nil {
		return 0
	}
	v := p.root.eval(n)
	if v >= uint64(p.N) {
		return 0
	}
	return int(v)
}

func pluralErr(format string, a ...any) error {
	return fmt.Errorf("po: plural forms: "+format+": %w", append(a, ErrPluralForms)...)
}

type pop uint8

const (
	opNum pop = iota
	opVar
	opNot
	opMul
	opDiv
	opMod
	opAdd
	opSub
	opLT
	opGT
	opLE
	opGE
	opEQ
	opNE
	opAnd
	opOr
	opCond
)

type pnode struct {
	op      pop
	val     uint64
	a, b, c *pnode
}

func b2u(b bool) uint64 {
	if b {
		return 1
	}
	return 0
}

// eval is recursive, bounded by maxPluralDepth through the parser.
func (x *pnode) eval(n uint64) uint64 {
	switch x.op {
	case opNum:
		return x.val
	case opVar:
		return n
	case opNot:
		return b2u(x.a.eval(n) == 0)
	case opAnd:
		return b2u(x.a.eval(n) != 0 && x.b.eval(n) != 0)
	case opOr:
		return b2u(x.a.eval(n) != 0 || x.b.eval(n) != 0)
	case opCond:
		if x.a.eval(n) != 0 {
			return x.b.eval(n)
		}
		return x.c.eval(n)
	}
	l, r := x.a.eval(n), x.b.eval(n)
	switch x.op {
	case opMul:
		return l * r
	case opDiv:
		if r == 0 {
			return 0
		}
		return l / r
	case opMod:
		if r == 0 {
			return 0
		}
		return l % r
	case opAdd:
		return l + r
	case opSub:
		return l - r
	case opLT:
		return b2u(l < r)
	case opGT:
		return b2u(l > r)
	case opLE:
		return b2u(l <= r)
	case opGE:
		return b2u(l >= r)
	case opEQ:
		return b2u(l == r)
	default: // opNE
		return b2u(l != r)
	}
}

type pparser struct {
	s     string
	i     int
	depth int
}

func parsePluralExpr(s string) (*pnode, error) {
	if len(s) > MaxPluralExprLength {
		return nil, pluralErr("expression longer than %d bytes", MaxPluralExprLength)
	}
	p := &pparser{s: s}
	x, err := p.cond()
	if err != nil {
		return nil, err
	}
	p.space()
	if p.i != len(p.s) {
		return nil, p.fail("unexpected %q", p.s[p.i:])
	}
	return x, nil
}

func (p *pparser) fail(format string, a ...any) error {
	return pluralErr("offset %d in %q: "+format, append([]any{p.i, p.s}, a...)...)
}

func (p *pparser) space() {
	for p.i < len(p.s) && (p.s[p.i] == ' ' || p.s[p.i] == '\t' || p.s[p.i] == '\n' || p.s[p.i] == '\r') {
		p.i++
	}
}

// accept consumes tok if it is next (after spaces). A one-byte token
// that is the prefix of a two-byte one ("<" of "<=", "!" of "!=", "&"
// of "&&") is not accepted when the longer one is there.
func (p *pparser) accept(tok string) bool {
	p.space()
	if !strings.HasPrefix(p.s[p.i:], tok) {
		return false
	}
	if len(tok) == 1 && p.i+1 < len(p.s) {
		next := p.s[p.i+1]
		if (tok == "<" || tok == ">" || tok == "!" || tok == "=") && next == '=' {
			return false
		}
	}
	p.i += len(tok)
	return true
}

func (p *pparser) enter() error {
	p.depth++
	if p.depth > maxPluralDepth {
		return p.fail("nested more than %d levels", maxPluralDepth)
	}
	return nil
}

// cond: or ('?' cond ':' cond)?
func (p *pparser) cond() (*pnode, error) {
	if err := p.enter(); err != nil {
		return nil, err
	}
	defer func() { p.depth-- }()
	c, err := p.binary(0)
	if err != nil {
		return nil, err
	}
	if !p.accept("?") {
		return c, nil
	}
	a, err := p.cond()
	if err != nil {
		return nil, err
	}
	if !p.accept(":") {
		return nil, p.fail("expected :")
	}
	b, err := p.cond()
	if err != nil {
		return nil, err
	}
	return &pnode{op: opCond, a: c, b: a, c: b}, nil
}

// levels lists the binary operators from loosest to tightest; all are
// left-associative.
var levels = [][]struct {
	tok string
	op  pop
}{
	{{"||", opOr}},
	{{"&&", opAnd}},
	{{"==", opEQ}, {"!=", opNE}},
	{{"<=", opLE}, {">=", opGE}, {"<", opLT}, {">", opGT}},
	{{"+", opAdd}, {"-", opSub}},
	{{"*", opMul}, {"/", opDiv}, {"%", opMod}},
}

func (p *pparser) binary(level int) (*pnode, error) {
	if level == len(levels) {
		return p.unary()
	}
	x, err := p.binary(level + 1)
	if err != nil {
		return nil, err
	}
	for {
		matched := false
		for _, o := range levels[level] {
			if p.accept(o.tok) {
				y, err := p.binary(level + 1)
				if err != nil {
					return nil, err
				}
				x = &pnode{op: o.op, a: x, b: y}
				matched = true
				break
			}
		}
		if !matched {
			return x, nil
		}
	}
}

func (p *pparser) unary() (*pnode, error) {
	if p.accept("!") {
		if err := p.enter(); err != nil {
			return nil, err
		}
		defer func() { p.depth-- }()
		x, err := p.unary()
		if err != nil {
			return nil, err
		}
		return &pnode{op: opNot, a: x}, nil
	}
	p.space()
	if p.i >= len(p.s) {
		return nil, p.fail("unexpected end")
	}
	switch c := p.s[p.i]; {
	case c == 'n':
		p.i++
		return &pnode{op: opVar}, nil
	case c >= '0' && c <= '9':
		j := p.i
		for j < len(p.s) && p.s[j] >= '0' && p.s[j] <= '9' {
			j++
		}
		v, err := strconv.ParseUint(p.s[p.i:j], 10, 64)
		if err != nil {
			return nil, p.fail("number %q out of range", p.s[p.i:j])
		}
		p.i = j
		return &pnode{op: opNum, val: v}, nil
	case c == '(':
		p.i++
		x, err := p.cond()
		if err != nil {
			return nil, err
		}
		if !p.accept(")") {
			return nil, p.fail("expected )")
		}
		return x, nil
	}
	return nil, p.fail("unexpected %q", p.s[p.i:p.i+1])
}
