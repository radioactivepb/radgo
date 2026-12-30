package fts

import (
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A Query is a parsed search query. Make one with ParseQuery; it can be
// used with any number of Search, Count and Highlight calls, from any
// goroutine.
type Query struct {
	root *qnode
}

type qop uint8

const (
	opLeaf qop = iota
	opAnd
	opOr
)

// qnode is a query tree node. A leaf matches the tokens of text in order
// (one word or a quoted phrase).
type qnode struct {
	op   qop
	neg  bool // excluded from its AND parent
	kids []*qnode

	text   string // leaf: the words, before tokenizing
	field  string // leaf: only this field ("" for all)
	prefix bool   // leaf: the last token matches as a prefix
	fuzzy  int    // leaf: edit distance allowed per token
	bare   bool   // leaf: a plain word, which PrefixLast may extend
	whole  string // leaf with a field: the text to match if the index has no such field
}

// ParseQuery parses a query. The syntax is the one search boxes use, and
// every string is a valid query; stray quotes, parentheses and operators
// are read as well as they can be.
//
//	apple pie         documents with both words (in any field)
//	apple OR pear     either word
//	"apple pie"       the phrase: words next to each other, in order
//	-pie, NOT pie     without the word
//	(apple OR pear) pie
//	app*              words starting with "app"
//	"apple pi"*       a phrase whose last word is a prefix
//	aple~, aple~2     words within one (or two) edits: typos
//	title:apple       the word in the title field; also title:"apple pie"
//
// Words are normalized by the index's Tokenizer, so case and accents do
// not matter with DefaultTokenizer, and a word that tokenizes to several
// terms ("don't", "東京") is matched as a phrase. A query of only
// excluded words matches every other document. A field name the index
// has never seen is read as ordinary text. Parentheses nest at most
// 1000 deep; deeper pairs are ignored.
func ParseQuery(s string) *Query {
	p := &qparser{src: s}
	p.next()
	root := &qnode{op: opAnd}
	for p.tok.kind != tkEOF {
		n := p.parseOr()
		if n != nil {
			root.kids = append(root.kids, n)
		}
		if p.tok.kind == tkRParen { // stray ")"
			p.next()
		}
	}
	return &Query{root: simplify(root)}
}

// PrefixLast returns a copy of q in which the last word, if it is a plain
// word typed at the end of the query, also matches as a prefix: what a
// search-as-you-type box wants while the user is still typing it.
// query is the text q was parsed from; a trailing space means the word is
// complete and nothing changes.
func (q *Query) PrefixLast(query string) *Query {
	if query == "" || strings.TrimRightFunc(query, unicode.IsSpace) != query {
		return q
	}
	root := clone(q.root)
	var last *qnode
	var walk func(n *qnode)
	walk = func(n *qnode) {
		if n.op == opLeaf {
			last = n
		}
		for _, k := range n.kids {
			walk(k)
		}
	}
	walk(root)
	if last != nil && last.bare && !last.neg {
		last.prefix = true
	}
	return &Query{root: root}
}

func clone(n *qnode) *qnode {
	c := *n
	c.kids = make([]*qnode, len(n.kids))
	for i, k := range n.kids {
		c.kids[i] = clone(k)
	}
	return &c
}

// simplify removes AND and OR nodes with one child and empty groups.
func simplify(n *qnode) *qnode {
	if n.op == opLeaf {
		return n
	}
	kids := n.kids[:0]
	for _, k := range n.kids {
		if k = simplify(k); k != nil {
			kids = append(kids, k)
		}
	}
	n.kids = kids
	if len(kids) == 1 && !kids[0].neg {
		k := kids[0]
		k.neg = k.neg != n.neg
		return k
	}
	if len(kids) == 0 && n.op == opOr {
		return nil
	}
	return n
}

// String returns the query in a canonical form, for debugging.
func (q *Query) String() string {
	var b strings.Builder
	var write func(n *qnode, top bool)
	write = func(n *qnode, top bool) {
		if n.neg {
			b.WriteByte('-')
		}
		switch n.op {
		case opLeaf:
			if n.field != "" {
				b.WriteString(n.field)
				b.WriteByte(':')
			}
			b.WriteString(strconv.Quote(n.text))
			if n.prefix {
				b.WriteByte('*')
			}
			if n.fuzzy > 0 {
				b.WriteByte('~')
				b.WriteString(strconv.Itoa(n.fuzzy))
			}
		default:
			if !top || n.neg {
				b.WriteByte('(')
			}
			sep := " "
			if n.op == opOr {
				sep = " OR "
			}
			for i, k := range n.kids {
				if i > 0 {
					b.WriteString(sep)
				}
				write(k, false)
			}
			if !top || n.neg {
				b.WriteByte(')')
			}
		}
	}
	write(q.root, true)
	return b.String()
}

type tkind uint8

const (
	tkEOF tkind = iota
	tkWord
	tkPhrase
	tkLParen
	tkRParen
	tkOr
	tkAnd
	tkNot
	tkMinus
)

type qtoken struct {
	kind   tkind
	text   string
	field  string
	prefix bool
	fuzzy  int
	whole  string
}

// maxQueryDepth bounds how deep parentheses nest in a parsed query, so a
// hostile query cannot exhaust the stack (#259). Parentheses deeper than
// this are ignored, together with their matching ")".
const maxQueryDepth = 1000

type qparser struct {
	src   string
	pos   int
	tok   qtoken
	depth int // open groups
	skip  int // ignored "(" whose ")" is still to come
}

func isQuerySpace(r rune) bool { return unicode.IsSpace(r) }

func (p *qparser) next() {
	s := p.src
	for p.pos < len(s) {
		r, n := utf8.DecodeRuneInString(s[p.pos:])
		if r == ')' && p.skip > 0 { // closes an ignored "("
			p.skip--
		} else if !isQuerySpace(r) {
			break
		}
		p.pos += n
	}
	if p.pos >= len(s) {
		p.tok = qtoken{kind: tkEOF}
		return
	}
	switch s[p.pos] {
	case '(':
		p.pos++
		p.tok = qtoken{kind: tkLParen}
		return
	case ')':
		p.pos++
		p.tok = qtoken{kind: tkRParen}
		return
	case '"':
		p.tok = p.phrase("")
		return
	case '-':
		// A minus starts an exclusion when a word follows directly.
		r, n := utf8.DecodeRuneInString(s[p.pos+1:])
		if n != 0 && !isQuerySpace(r) && r != ')' {
			p.pos++
			p.tok = qtoken{kind: tkMinus}
			return
		}
	}
	start := p.pos
	for p.pos < len(s) {
		r, n := utf8.DecodeRuneInString(s[p.pos:])
		if isQuerySpace(r) || r == '(' || r == ')' || r == '"' {
			break
		}
		p.pos += n
	}
	w := s[start:p.pos]
	switch w {
	case "OR", "|":
		p.tok = qtoken{kind: tkOr}
		return
	case "AND", "&":
		p.tok = qtoken{kind: tkAnd}
		return
	case "NOT":
		p.tok = qtoken{kind: tkNot}
		return
	}
	// field:word or field:"phrase"
	if i := strings.IndexByte(w, ':'); i > 0 && strings.IndexByte(w[i+1:], ':') < 0 {
		field := w[:i]
		if i == len(w)-1 && p.pos < len(s) && s[p.pos] == '"' {
			p.tok = p.phrase(field)
			p.tok.whole = field + " " + p.tok.text
			return
		}
		if i < len(w)-1 {
			t := wordToken(w[i+1:])
			t.field = field
			t.whole = w // in case the field is unknown
			p.tok = t
			return
		}
	}
	p.tok = wordToken(w)
}

// wordToken reads the * and ~N suffixes of a word.
func wordToken(w string) qtoken {
	t := qtoken{kind: tkWord}
	if strings.HasSuffix(w, "*") {
		t.prefix = true
		w = strings.TrimRight(w, "*")
	} else if i := strings.LastIndexByte(w, '~'); i > 0 {
		switch w[i+1:] {
		case "", "1":
			t.fuzzy = 1
			w = w[:i]
		case "2":
			t.fuzzy = 2
			w = w[:i]
		}
	}
	t.text = w
	return t
}

// phrase reads a quoted phrase at p.pos (an unclosed quote runs to the
// end) and a following "*".
func (p *qparser) phrase(field string) qtoken {
	s := p.src
	p.pos++ // opening quote
	end := strings.IndexByte(s[p.pos:], '"')
	var text string
	if end < 0 {
		text = s[p.pos:]
		p.pos = len(s)
	} else {
		text = s[p.pos : p.pos+end]
		p.pos += end + 1
	}
	t := qtoken{kind: tkPhrase, text: text, field: field}
	if p.pos < len(s) && s[p.pos] == '*' {
		t.prefix = true
		for p.pos < len(s) && s[p.pos] == '*' {
			p.pos++
		}
	}
	return t
}

func (p *qparser) parseOr() *qnode {
	first := p.parseAnd()
	if p.tok.kind != tkOr {
		return first
	}
	or := &qnode{op: opOr}
	if first != nil {
		or.kids = append(or.kids, first)
	}
	for p.tok.kind == tkOr {
		p.next()
		if n := p.parseAnd(); n != nil {
			or.kids = append(or.kids, n)
		}
	}
	return or
}

func (p *qparser) parseAnd() *qnode {
	and := &qnode{op: opAnd}
	for {
		switch p.tok.kind {
		case tkEOF, tkRParen, tkOr:
			if len(and.kids) == 0 {
				return nil
			}
			return and
		case tkAnd:
			p.next()
			continue
		}
		if n := p.parseUnary(); n != nil {
			and.kids = append(and.kids, n)
		}
	}
}

func (p *qparser) parseUnary() *qnode {
	neg := false
	for p.tok.kind == tkMinus || p.tok.kind == tkNot {
		neg = !neg
		p.next()
	}
	n := p.parsePrimary()
	if n != nil && neg {
		n.neg = !n.neg
	}
	return n
}

func (p *qparser) parsePrimary() *qnode {
	switch p.tok.kind {
	case tkLParen:
		if p.depth >= maxQueryDepth {
			p.skip++
			p.next()
			return nil
		}
		p.depth++
		p.next()
		n := p.parseOr()
		p.depth--
		if p.tok.kind == tkRParen {
			p.next()
		}
		if n != nil && n.op == opAnd {
			// Keep a group as a unit so a leading "-" applies to all of it.
			return &qnode{op: opAnd, kids: []*qnode{n}}
		}
		return n
	case tkWord, tkPhrase:
		t := p.tok
		// PrefixLast must not extend the previous word when simplification
		// drops a trailing operator or closing parenthesis.
		atEnd := p.pos == len(p.src)
		p.next()
		return &qnode{op: opLeaf, text: t.text, field: t.field, whole: t.whole, prefix: t.prefix, fuzzy: t.fuzzy,
			bare: atEnd && t.kind == tkWord && !t.prefix && t.fuzzy == 0}
	case tkEOF, tkRParen, tkOr:
		return nil
	default: // a lone operator: skip it
		p.next()
		return nil
	}
}
