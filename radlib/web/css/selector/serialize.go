package selector

import (
	"strconv"
	"strings"

	"git.radon.win/radon/radgo/radlib/web/css"
)

// String serializes the list as CSSOM selectorText does: "a > b, .c".
func (l List) String() string {
	var b strings.Builder
	l.write(&b)
	return b.String()
}

func (l List) write(b *strings.Builder) {
	for i, c := range l {
		if i > 0 {
			b.WriteString(", ")
		}
		c.write(b)
	}
}

// String serializes the complex selector.
func (c *Complex) String() string {
	var b strings.Builder
	c.write(&b)
	return b.String()
}

func (c *Complex) write(b *strings.Builder) {
	if c.Leading != NoCombinator {
		b.WriteString(strings.TrimLeft(c.Leading.String(), " "))
	}
	for i := range c.Compounds {
		if i > 0 {
			b.WriteString(c.Combinators[i-1].String())
		}
		last := i == len(c.Compounds)-1
		c.Compounds[i].write(b, last && c.PseudoElement != "")
	}
	if c.PseudoElement != "" {
		b.WriteString("::")
		b.WriteString(css.EscapeIdent(c.PseudoElement))
		if c.PseudoArgs != nil {
			b.WriteByte('(')
			b.WriteString(css.Serialize(c.PseudoArgs))
			b.WriteByte(')')
		}
		for i := range c.PseudoState {
			c.PseudoState[i].write(b)
		}
	}
}

// String serializes the compound selector.
func (cp *Compound) String() string {
	var b strings.Builder
	cp.write(&b, false)
	return b.String()
}

func (cp *Compound) write(b *strings.Builder, pseudo bool) {
	switch {
	case cp.Namespace == NoNamespace:
		b.WriteByte('|')
	case cp.Prefix == "*":
		b.WriteString("*|")
	case cp.Prefix != "":
		b.WriteString(css.EscapeIdent(cp.Prefix))
		b.WriteByte('|')
	}
	explicitNS := cp.Namespace == NoNamespace || cp.Prefix != ""
	switch {
	case cp.Type != "" && cp.Type != "*":
		b.WriteString(css.EscapeIdent(cp.Type))
	case explicitNS || (len(cp.Simples) == 0 && !pseudo):
		b.WriteByte('*')
	}
	for i := range cp.Simples {
		cp.Simples[i].write(b)
	}
}

// String serializes the simple selector.
func (s *Simple) String() string {
	var b strings.Builder
	s.write(&b)
	return b.String()
}

func (s *Simple) write(b *strings.Builder) {
	switch s.Kind {
	case ID:
		b.WriteByte('#')
		b.WriteString(css.EscapeIdent(s.Name))
	case Class:
		b.WriteByte('.')
		b.WriteString(css.EscapeIdent(s.Name))
	case Nesting:
		b.WriteByte('&')
	case Attribute:
		b.WriteByte('[')
		switch {
		case s.Prefix == "*":
			b.WriteString("*|")
		case s.Prefix != "":
			b.WriteString(css.EscapeIdent(s.Prefix))
			b.WriteByte('|')
		}
		b.WriteString(css.EscapeIdent(s.Name))
		if s.Op != AttrExists {
			b.WriteString(attrOpText[s.Op])
			b.WriteString(css.SerializeString(s.Value))
			if s.Flag != 0 {
				b.WriteByte(' ')
				b.WriteByte(s.Flag)
			}
		}
		b.WriteByte(']')
	case PseudoClass:
		b.WriteByte(':')
		b.WriteString(css.EscapeIdent(s.Name))
		switch s.Name {
		case "is", "where", "-webkit-any", "not", "has":
			b.WriteByte('(')
			s.Args.write(b)
			b.WriteByte(')')
		case "nth-child", "nth-last-child", "nth-of-type", "nth-last-of-type":
			b.WriteByte('(')
			b.WriteString(FormatAnB(s.A, s.B))
			if s.Args != nil {
				b.WriteString(" of ")
				s.Args.write(b)
			}
			b.WriteByte(')')
		default:
			if s.Raw != nil {
				b.WriteByte('(')
				b.WriteString(css.Serialize(s.Raw))
				b.WriteByte(')')
			}
		}
	}
}

// FormatAnB serializes An+B as CSSOM does: "2n+1", "-n+3", "5", "n".
func FormatAnB(a, b int) string {
	if a == 0 {
		return strconv.Itoa(b)
	}
	var s string
	switch a {
	case 1:
		s = "n"
	case -1:
		s = "-n"
	default:
		s = strconv.Itoa(a) + "n"
	}
	switch {
	case b > 0:
		s += "+" + strconv.Itoa(b)
	case b < 0:
		s += strconv.Itoa(b)
	}
	return s
}

// Specificity is a selector's specificity (Selectors 4, section 17):
// counts of ID selectors (A), of class, attribute and pseudo-class
// selectors (B), and of type selectors and pseudo-elements (C).
type Specificity struct{ A, B, C int }

// Compare returns -1, 0 or +1 as s is lower than, equal to or higher
// than o.
func (s Specificity) Compare(o Specificity) int {
	switch {
	case s.A != o.A:
		return cmp(s.A, o.A)
	case s.B != o.B:
		return cmp(s.B, o.B)
	}
	return cmp(s.C, o.C)
}

func cmp(a, b int) int {
	if a < b {
		return -1
	}
	if a > b {
		return 1
	}
	return 0
}

func (s Specificity) add(o Specificity) Specificity {
	return Specificity{s.A + o.A, s.B + o.B, s.C + o.C}
}

// String formats the specificity as "(a,b,c)".
func (s Specificity) String() string {
	return "(" + strconv.Itoa(s.A) + "," + strconv.Itoa(s.B) + "," + strconv.Itoa(s.C) + ")"
}

// Specificity returns the highest specificity of the list's selectors,
// which is what :is(list) and "&" contribute.
func (l List) Specificity() Specificity {
	var max Specificity
	for _, c := range l {
		if s := c.Specificity(); s.Compare(max) > 0 {
			max = s
		}
	}
	return max
}

// Specificity returns the selector's specificity. :is(), :not(), :has()
// and "&" count as their most specific argument, :where() as zero, and
// :nth-child(An+B of S) as a pseudo-class plus the most specific
// selector in S.
func (c *Complex) Specificity() Specificity {
	var sp Specificity
	for _, cp := range c.Compounds {
		if cp.Type != "" && cp.Type != "*" {
			sp.C++
		}
		for i := range cp.Simples {
			sp = sp.add(cp.Simples[i].specificity())
		}
	}
	if c.PseudoElement != "" {
		sp.C++
		for i := range c.PseudoState {
			sp = sp.add(c.PseudoState[i].specificity())
		}
	}
	return sp
}

func (s *Simple) specificity() Specificity {
	switch s.Kind {
	case ID:
		return Specificity{A: 1}
	case Class, Attribute:
		return Specificity{B: 1}
	case Nesting:
		if s.Parent == nil {
			return Specificity{B: 1} // :scope
		}
		return s.Parent.Specificity()
	}
	switch s.Name {
	case "where":
		return Specificity{}
	case "is", "not", "has":
		return s.Args.Specificity()
	case "-webkit-any":
		return Specificity{B: 1}
	}
	sp := Specificity{B: 1}
	if s.Args != nil {
		sp = sp.add(s.Args.Specificity())
	}
	return sp
}
